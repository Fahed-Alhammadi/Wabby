package engine

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/http/httputil"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"

	"github.com/fahed-alhammadi/wabby/internal/config"
	"github.com/fahed-alhammadi/wabby/internal/door"
)

const attemptKey ctxKey = 2

// loopHeader marks requests this engine has already forwarded, so a route that points back at
// the gateway is cut off instead of spinning.
const loopHeader = door.LoopHeader

const loopText = "This route points back at the gateway"

type attempt struct {
	up     *upstreamRT
	err    error
	status int
	failed bool      // the app is to blame for err, see appTransport
	body   *sentBody // nil when the request has none
}

// sentBody knows whether the visitor's body was read to its end. The transport may still read it
// after the attempt has ended.
type sentBody struct {
	io.ReadCloser
	complete atomic.Bool
}

func (b *sentBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err == io.EOF {
		b.complete.Store(true)
	}
	return n, err
}

// appTransport decides whether an attempt without an answer is the app's failure. A few of those in
// a row pause the app for everybody, so a visitor must not be able to cause one. Only two things
// count, and every other error is ignored:
//   - there is no connection to the app, or no TLS on it
//   - the app has the whole request and does not answer within the time limit of the route. Only
//     over HTTP/1: all visitors share an HTTP/2 connection to the app, and one of them can fill it
//     with cancelled requests, so that the others wait in a queue.
//
// A connection that breaks does not count, however it looks: healthy apps close it on requests they
// do not want, and visitors can choose such requests. An app that crashes on every request is found
// by a health check. The time limit is the owner's promise that every address of the app is faster.
type appTransport struct {
	http.RoundTripper
	h2c bool // speaks HTTP/2 without TLS
}

func (t appTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	att, ok := r.Context().Value(attemptKey).(*attempt)
	if !ok {
		return t.RoundTripper.RoundTrip(r)
	}
	var connected, noTLS, shared atomic.Bool // the transport sets them from other goroutines
	resp, err := t.RoundTripper.RoundTrip(r.WithContext(httptrace.WithClientTrace(r.Context(), &httptrace.ClientTrace{
		GotConn: func(i httptrace.GotConnInfo) {
			c, ok := i.Conn.(*tls.Conn)
			shared.Store(t.h2c || ok && c.ConnectionState().NegotiatedProtocol == "h2")
			connected.Store(true)
		},
		TLSHandshakeDone: func(_ tls.ConnectionState, err error) { noTLS.Store(err != nil) },
	})))
	var ne net.Error
	switch {
	case err == nil, r.Context().Err() != nil: // answered, or the visitor hung up
	case !connected.Load():
		att.failed = (isDialError(err) || noTLS.Load()) && !isOwnShortage(err)
	case errors.As(err, &ne) && ne.Timeout():
		// Reading the visitor's body can time out too, and then it is not complete. Over HTTP/2 a request
		// without a body still seems to have one here, but it is not sent on: r.Body is nil.
		att.failed = !shared.Load() && (r.Body == nil || att.body == nil || att.body.complete.Load()) && r.Header.Get("Upgrade") == ""
	}
	return resp, err
}

// isOwnShortage says that this machine, not the app, had no room for another connection.
func isOwnShortage(err error) bool {
	for _, e := range []error{syscall.EMFILE, syscall.ENFILE, syscall.EADDRNOTAVAIL, syscall.ENOBUFS, syscall.ENOMEM} {
		// The text too: a failed lookup of the app's name keeps nothing else.
		if errors.Is(err, e) || strings.HasSuffix(err.Error(), e.Error()) {
			return true
		}
	}
	return false
}

type proxyHandler struct {
	pool     *poolRT
	cfg      *config.ProxyAction
	route    *config.Route
	rp       *httputil.ReverseProxy
	tr       *http.Transport
	instance string
	cache    *respCache // nil unless the route asks for caching
	gen      string     // stamp of the website's configuration, for the cache
}

type bufPool struct{ p sync.Pool }

func (b *bufPool) Get() []byte  { return b.p.Get().([]byte) }
func (b *bufPool) Put(x []byte) { b.p.Put(x) } //nolint:staticcheck // slices of fixed size

var proxyBuffers = &bufPool{p: sync.Pool{New: func() any { return make([]byte, 32<<10) }}}

func newProxyHandler(pool *poolRT, route *config.Route, instance string) *proxyHandler {
	h := &proxyHandler{pool: pool, cfg: route.Action.Proxy, route: route, instance: instance}
	h.tr = pool.transport(h.cfg)
	h.rp = &httputil.ReverseProxy{
		Transport:  appTransport{h.tr, pool.cfg.H2C},
		BufferPool: proxyBuffers,
		ErrorLog:   log.New(io.Discard, "", 0),
		Rewrite:    h.rewrite,
		ModifyResponse: func(resp *http.Response) error {
			if att, ok := resp.Request.Context().Value(attemptKey).(*attempt); ok {
				att.status = resp.StatusCode
				if s := pool.cfg.Sticky; s != nil {
					if c, err := resp.Request.Cookie(s.CookieName); err != nil || c.Value != att.up.cookie {
						ck := &http.Cookie{Name: s.CookieName, Value: att.up.cookie, Path: "/", HttpOnly: true,
							SameSite: http.SameSiteLaxMode, MaxAge: s.TTLSec,
							Secure: resp.Request.Header.Get("X-Forwarded-Proto") == "https"}
						resp.Header.Add("Set-Cookie", ck.String())
					}
				}
			}
			return nil
		},
		ErrorHandler: func(_ http.ResponseWriter, r *http.Request, err error) {
			if att, ok := r.Context().Value(attemptKey).(*attempt); ok {
				att.err = err
			}
		},
	}
	return h
}

func (h *proxyHandler) rewrite(pr *httputil.ProxyRequest) {
	in, out := pr.In, pr.Out
	info := infoFrom(in)
	att := in.Context().Value(attemptKey).(*attempt)

	if h.cfg.StripPrefix && h.route.Match.PathType == config.PathPrefix {
		prefix := strings.TrimSuffix(h.route.Match.Path, "/")
		if prefix != "" {
			p := strings.TrimPrefix(in.URL.Path, prefix)
			raw := strings.TrimPrefix(in.URL.EscapedPath(), prefix)
			if !strings.HasPrefix(p, "/") {
				p, raw = "/"+p, "/"+raw
			}
			out.URL.Path, out.URL.RawPath = p, raw
		}
	}
	pr.SetURL(att.up.url)
	switch h.cfg.HostPolicy {
	case "upstream":
		out.Host = att.up.url.Host
	case "custom":
		out.Host = h.cfg.CustomHost
	default:
		out.Host = in.Host
	}

	// The transport removed any client-supplied forwarding headers before calling Rewrite.
	// Rebuild them from what the engine itself knows.
	peer := peerAddr(in.RemoteAddr).String()
	if info.PeerTrusted {
		if prior := in.Header.Values("X-Forwarded-For"); len(prior) > 0 {
			out.Header.Set("X-Forwarded-For", strings.Join(prior, ", ")+", "+peer)
		} else {
			out.Header.Set("X-Forwarded-For", peer)
		}
	} else {
		out.Header.Set("X-Forwarded-For", peer)
	}
	proto := "http"
	if info.HTTPS {
		proto = "https"
	}
	out.Header.Set("X-Forwarded-Proto", proto)
	out.Header.Set("X-Forwarded-Host", in.Host)
	if info.ClientIP.IsValid() {
		out.Header.Set("X-Real-IP", info.ClientIP.String())
	} else {
		out.Header.Del("X-Real-IP")
	}
	out.Header.Set("X-Request-ID", info.ID)
	out.Header.Set(loopHeader, h.instance)
	if ops := h.route.RequestHeaders; ops != nil {
		for _, name := range ops.Remove {
			out.Header.Del(name)
		}
		for name, val := range ops.Set {
			out.Header.Set(name, val)
		}
	}
	if _, ok := out.Header["User-Agent"]; !ok {
		out.Header.Set("User-Agent", "") // do not let the transport add its own
	}
}

func (h *proxyHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	info := infoFrom(r)
	if r.Header.Get(loopHeader) == h.instance {
		w.Header().Set(loopHeader, h.instance) // for the first pass, see guardWriter
		ownError(w, r, http.StatusLoopDetected, loopText)
		return
	}
	var cw *cacheWriter
	var key string
	if h.cache != nil {
		key = cacheKey(h.route.ID, r, info)
		switch {
		case cacheLookupOK(r):
			if e := h.cache.get(key, r); e != nil {
				if body, done, err := e.open(); err == nil {
					info.Upstream = "cache"
					e.serve(w, r, body)
					done()
					return
				}
				h.cache.drop(key) // its file is gone
			}
		case r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions:
			// A change made through this address makes the stored answer for it old.
			h.cache.drop(key)
		}
		if cacheStoreOK(r) {
			cw = &cacheWriter{ResponseWriter: w, cache: h.cache}
			defer cw.release()
			w.Header().Set("X-Cache", "MISS")
		}
	}
	replayable := (r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions) &&
		(r.Body == nil || r.Body == http.NoBody || r.ContentLength == 0) && r.Header.Get("Upgrade") == ""
	var body *sentBody
	if r.Body != nil && r.Body != http.NoBody {
		body = &sentBody{ReadCloser: r.Body}
		r.Body = body
	}
	tried := map[*upstreamRT]bool{}
	for i := 0; ; i++ {
		up := h.pool.pick(r, info, tried)
		if up == nil {
			if i == 0 {
				ownError(w, r, http.StatusServiceUnavailable, "No upstream server is available")
			} else {
				ownError(w, r, http.StatusBadGateway, "")
			}
			return
		}
		tried[up] = true
		att := &attempt{up: up, body: body}
		if cw != nil {
			h.serveOnce(cw, r, att)
			// The answer check comes first: what it stops must not be stored.
			g, guarded := w.(*guardWriter)
			if guarded && att.err == nil {
				g.finish()
			}
			if att.err == nil && (!guarded || g.mode != guardReplaced) {
				if e := cw.entry(h.cfg.Cache, key, r, info, h.gen); e != nil {
					h.cache.put(e)
				}
			}
		} else {
			h.serveOnce(w, r, att)
		}
		h.pool.reportResult(up, att.err, att.failed)
		if att.err == nil {
			return
		}
		if r.Context().Err() != nil {
			return // the client went away; there is nobody to answer
		}
		if replayable && i < h.cfg.Retries && isDialError(att.err) {
			continue
		}
		code := http.StatusBadGateway
		var ne net.Error
		if errors.Is(att.err, context.DeadlineExceeded) || (errors.As(att.err, &ne) && ne.Timeout()) {
			code = http.StatusGatewayTimeout
		}
		var mbe *http.MaxBytesError
		if errors.As(att.err, &mbe) {
			code = http.StatusRequestEntityTooLarge
		}
		ownError(w, r, code, "")
		return
	}
}

func (h *proxyHandler) serveOnce(w http.ResponseWriter, r *http.Request, att *attempt) {
	att.up.state.active.Add(1)
	defer func() { // also when the app breaks its answer off, which ends in a panic
		att.up.state.active.Add(-1)
		info := infoFrom(r)
		info.Upstream, info.UpstreamStatus = att.up.cfg.URL, att.status
	}()
	ctx := context.WithValue(r.Context(), attemptKey, att)
	if ctx.Value(http.ServerContextKey) == nil {
		// Without a server in the context (HTTP/3 has a key of its own) the reverse proxy keeps quiet
		// about an answer that the app broke off, and half of it would pass for all of it.
		ctx = context.WithValue(ctx, http.ServerContextKey, &http.Server{})
	}
	h.rp.ServeHTTP(w, r.WithContext(ctx))
}

func isDialError(err error) bool {
	var op *net.OpError
	return errors.As(err, &op) && op.Op == "dial"
}

func (h *proxyHandler) close() { h.tr.CloseIdleConnections() }

package engine

import (
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"strings"
	"sync"

	"github.com/fahed-alhammadi/wabby/internal/config"
)

const attemptKey ctxKey = 2

// loopHeader marks requests this engine has already forwarded, so a route that points back at
// the gateway is cut off instead of spinning.
const loopHeader = "X-Wabby-Loop"

type attempt struct {
	up     *upstreamRT
	err    error
	status int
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
		Transport:  h.tr,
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
		plainError(w, r, http.StatusLoopDetected, "This route points back at the gateway")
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
	tried := map[*upstreamRT]bool{}
	for i := 0; ; i++ {
		up := h.pool.pick(r, info, tried)
		if up == nil {
			if i == 0 {
				plainError(w, r, http.StatusServiceUnavailable, "No upstream server is available")
			} else {
				plainError(w, r, http.StatusBadGateway, "")
			}
			return
		}
		tried[up] = true
		att := &attempt{up: up}
		if cw != nil {
			h.serveOnce(cw, r, att)
			if att.err == nil {
				if e := cw.entry(h.cfg.Cache, key, r, info, h.gen); e != nil {
					h.cache.put(e)
				}
			}
		} else {
			h.serveOnce(w, r, att)
		}
		info.Upstream, info.UpstreamStatus = up.cfg.URL, att.status
		h.pool.reportResult(up, att.err)
		if att.err == nil {
			return
		}
		if r.Context().Err() != nil {
			// The client went away; there is nobody to answer.
			if rec, ok := w.(*recorder); ok && !rec.wrote {
				rec.status = 499
			}
			return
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
		plainError(w, r, code, "")
		return
	}
}

func (h *proxyHandler) serveOnce(w http.ResponseWriter, r *http.Request, att *attempt) {
	att.up.state.active.Add(1)
	defer att.up.state.active.Add(-1)
	h.rp.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), attemptKey, att)))
}

func isDialError(err error) bool {
	var op *net.OpError
	return errors.As(err, &op) && op.Op == "dial"
}

func (h *proxyHandler) close() { h.tr.CloseIdleConnections() }

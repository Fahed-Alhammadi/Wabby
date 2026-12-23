package engine

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/config"
	"github.com/fahed-alhammadi/wabby/internal/control"
	"github.com/fahed-alhammadi/wabby/internal/signin"
)

const acmeChallengePrefix = "/.well-known/acme-challenge/"

// ServeHTTP is the single entry point for every public request.
func (e *Engine) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	rt := e.rt.Load()
	e.inFlight.Add(1)
	defer e.inFlight.Add(-1)

	// A header name with an underscore is dropped. PHP, CGI and WSGI turn "-" into "_", so
	// "X_Forwarded_User" would reach an app as the same variable as "X-Forwarded-User" and slip
	// past every check made on the real name.
	for name := range r.Header {
		if strings.Contains(name, "_") {
			delete(r.Header, name)
		}
	}
	info := &reqInfo{HTTPS: r.TLS != nil}
	header := rt.headerFor(peerAddr(r.RemoteAddr))
	info.ClientIP, info.PeerTrusted = clientAddr(r, rt.isTrusted, header)
	// Only the header of the proxy that sent the request is passed on. From anyone else, and
	// the headers of other CDNs, it is a claim of the visitor that the app may believe.
	for _, h := range rt.headers {
		if !info.PeerTrusted || h != header {
			r.Header.Del(h)
		}
	}
	if id := r.Header.Get("X-Request-ID"); info.PeerTrusted && validRequestID(id) {
		info.ID = id
	} else {
		info.ID = newRequestID()
	}
	if info.PeerTrusted && r.TLS == nil {
		if p := r.Header.Get("X-Forwarded-Proto"); p == "https" {
			info.HTTPS = true
		}
	}
	info.errPage = rt.snap.Global.ErrorPage // until the request is known to belong to a site
	r = withInfo(r, info)
	rec := &recorder{ResponseWriter: w}
	if r.Body != nil && r.Body != http.NoBody {
		r.Body = countingBody{ReadCloser: r.Body, n: &info.BytesIn}
	}
	defer e.finish(rec, r, info, start)

	if r.Method == http.MethodConnect || r.URL.Path == "" || r.RequestURI == "*" {
		plainError(rec, r, http.StatusBadRequest, "")
		return
	}
	host, err := parseHost(r.Host)
	if err != nil {
		plainError(rec, r, http.StatusBadRequest, "Malformed Host header")
		return
	}
	info.Host = host

	// ACME HTTP-01 answers come before any redirect or site lookup, for the exact host and token.
	if r.TLS == nil && strings.HasPrefix(r.URL.Path, acmeChallengePrefix) && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
		token := r.URL.Path[len(acmeChallengePrefix):]
		if keyAuth, ok := e.challenges.getHTTP(host, token); ok {
			rec.Header().Set("Content-Type", "text/plain; charset=utf-8")
			rec.Header().Set("Cache-Control", "no-store")
			rec.WriteHeader(http.StatusOK)
			if r.Method != http.MethodHead {
				rec.Write([]byte(keyAuth))
			}
			return
		}
	}

	site := rt.findSite(host)
	if site == nil {
		// An unknown host never falls through to some configured site.
		code := http.StatusNotFound
		if r.TLS != nil {
			code = http.StatusMisdirectedRequest
		}
		plainError(rec, r, code, "")
		return
	}
	if r.TLS != nil {
		// The name in the TLS handshake and the Host header must lead to the same site, unless the
		// connection may be reused for this one (see mayReuse).
		if sni := strings.ToLower(r.TLS.ServerName); sni != host && rt.findSite(sni) != site && !e.mayReuse(sni, host, site) {
			plainError(rec, r, http.StatusMisdirectedRequest, "")
			return
		}
		if !site.cfg.TLS.Enabled {
			plainError(rec, r, http.StatusMisdirectedRequest, "")
			return
		}
		if ca := site.cfg.TLS.ClientAuth; ca != nil && ca.Mode == "require" && len(r.TLS.PeerCertificates) == 0 {
			plainError(rec, r, http.StatusForbidden, "A client certificate is required")
			return
		}
	}
	info.SiteID = site.cfg.ID

	if !info.HTTPS && site.cfg.TLS.Enabled && site.cfg.TLS.RedirectHTTP {
		target := "https://" + host
		if p := e.opt.PublicHTTPSPort; p != 0 && p != 443 {
			target += ":" + strconv.Itoa(p)
		}
		target += r.URL.RequestURI()
		rec.Header().Set("Location", target)
		rec.Header().Set("Cache-Control", "no-store")
		rec.WriteHeader(http.StatusPermanentRedirect)
		return
	}
	info.errPage = site.cfg.ErrorPage
	// The deploy webhook works also while the website is in maintenance.
	if h := site.hook; h != nil && r.URL.Path == h.path {
		e.serveDeployHook(rec, r, info, site, h)
		return
	}
	if site.ticket != nil && rt.signIn != nil && r.URL.Path == signin.Path {
		e.serveSignIn(rec, r, info, site, rt.signIn)
		return
	}
	if m := site.maint; m != nil && !m.open(info.ClientIP) {
		info.Shield = "maintenance"
		m.serve(rec, r, site.cfg.ErrorPage)
		return
	}
	if err := checkPath(r, site.cfg.AllowEncodedSlashes); err != nil {
		plainError(rec, r, http.StatusBadRequest, "The request path is not allowed")
		return
	}

	route := site.match(r)
	if route == nil {
		plainError(rec, r, http.StatusNotFound, "")
		return
	}
	info.RouteID = route.cfg.ID
	also, ok := site.others(route, r)
	if !ok {
		info.Shield = "auth"
		route.policy.emit(r, info, "auth", "block", "warning", "", "A path written so that it could pass by an access policy", true)
		plainError(rec, r, http.StatusBadRequest, "The request path is not allowed")
		return
	}
	info.also = also
	if site.guarded {
		keepHeaders(r)
		site.dropClaims(r)
	}
	if route.hideIdentity {
		for _, h := range identityHeaders {
			r.Header.Del(h)
		}
	}
	// The cookies of the sign-in are for the engine and the sign-in page, never for an app. When
	// the sign-in of another route is asked for as well, they go right after that (shield.go).
	if a := route.policy.access; len(also) == 0 && (a == nil || a.cfg.Type != config.PolicySignIn) && route.cfg.Action.Type != config.ActionSignIn {
		dropSignInCookies(r)
	}

	// Response headers are applied when the header is written, so they also cover responses
	// that come from an upstream.
	rec.before = append(rec.before, func(h http.Header, code int) {
		h.Set("X-Request-ID", info.ID)
		if site.hsts != "" && info.HTTPS {
			h.Set("Strict-Transport-Security", site.hsts)
		}
		if alt := e.altSvc.Load(); alt != nil && r.TLS != nil && rt.snap.Global.HTTP3 {
			h.Set("Alt-Svc", *alt)
		}
		route.policy.headers(h, r)
		for name, val := range site.cfg.ResponseHeaders {
			h.Set(name, val)
		}
		if ops := route.cfg.ResponseHeaders; ops != nil {
			for _, name := range ops.Remove {
				h.Del(name)
			}
			for name, val := range ops.Set {
				h.Set(name, val)
			}
		}
		h.Del("X-Powered-By")
		if route.policy.hideServer() {
			for _, name := range serverHeaders {
				h.Del(name)
			}
		}
	})

	if route.maxBody > 0 && r.Body != nil && r.Body != http.NoBody {
		if r.ContentLength > route.maxBody {
			plainError(rec, r, http.StatusRequestEntityTooLarge, "")
			return
		}
		r.Body = http.MaxBytesReader(rec, r.Body, route.maxBody)
	}
	if !route.policy.check(rec, r, info) {
		return
	}
	if g := route.policy.guard(rec, r, info, route.cfg.Action.Type); g != nil {
		route.handler.ServeHTTP(g, r)
		g.finish()
		return
	}
	route.handler.ServeHTTP(rec, r)
}

// finish writes the access log entry and the metrics for one request. It runs even when the
// handler aborts.
func (e *Engine) finish(rec *recorder, r *http.Request, info *reqInfo, start time.Time) {
	for _, f := range info.done {
		f()
	}
	status := rec.status
	if info.closed {
		status = 444
	} else if status == 0 {
		status = http.StatusOK
	}
	dur := time.Since(start)
	upErr := info.Upstream != "" && (status == http.StatusBadGateway || status == http.StatusGatewayTimeout)
	e.stats.record(info, status, rec.bytes, dur, upErr)

	rt := e.rt.Load()
	if !rt.snap.Global.AccessLog.Enabled {
		return
	}
	if site := rt.findSite(info.Host); site != nil && !site.cfg.AccessLog {
		return
	}
	ip := info.ClientIP.String()
	if !info.ClientIP.IsValid() {
		ip = ""
	} else if rt.snap.Global.AccessLog.MaskIPs {
		ip = maskIP(info.ClientIP)
	}
	entry := control.LogEntry{
		Time: start.UTC(), ID: info.ID, SiteID: info.SiteID, RouteID: info.RouteID, Host: clip(info.Host, 255),
		Method: clip(r.Method, 16), Path: clip(r.URL.Path, 1024), Status: status, BytesIn: info.BytesIn.Load(),
		BytesOut: rec.bytes, DurationMs: float64(dur.Microseconds()) / 1000, ClientIP: ip,
		UserAgent: clip(r.UserAgent(), 256), Referer: clip(stripQuery(r.Referer()), 256), Proto: r.Proto,
		Upstream: info.Upstream, UpstreamStatus: info.UpstreamStatus, Shield: info.Shield, Country: info.Country,
	}
	if info.Host == "" {
		entry.Host = clip(r.Host, 255)
	}
	if r.TLS != nil {
		entry.TLS = tlsVersionName(r.TLS.Version)
	}
	e.logs.log(entry)
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// stripQuery removes the query and fragment of a URL: they can hold tokens.
func stripQuery(u string) string {
	if i := strings.IndexAny(u, "?#"); i >= 0 {
		return u[:i]
	}
	return u
}

func tlsVersionName(v uint16) string {
	switch v {
	case 0x0303:
		return "TLS1.2"
	case 0x0304:
		return "TLS1.3"
	}
	return "TLS"
}

// mayReuse says whether a TLS connection opened for the name sni may carry a request for host,
// which belongs to another website. Browsers reuse one HTTP/2 or HTTP/3 connection for every name
// the certificate covers when the address is the same, and not all of them retry after a 421.
// This is allowed only when the certificate served for sni covers host too and the website of
// host has no TLS settings of its own (client certificates, TLS 1.3 only): those need a handshake
// made for that website.
func (e *Engine) mayReuse(sni, host string, site *siteRT) bool {
	if site.tlsOverride != nil || sni == "" {
		return false
	}
	ce := e.certs.lookup(sni)
	return ce != nil && ce.leaf.VerifyHostname(host) == nil
}

package engine

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net/http"
	"net/netip"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/config"
)

// runtime is everything built from one snapshot. It is immutable: a configuration change
// builds a new runtime and swaps the pointer, and requests already running keep the one they
// started with.
type runtime struct {
	signIn    *signInRT // Wabby's own sign-in page, if there is one
	snap      *config.Snapshot
	hash      string
	appliedAt time.Time
	exact     map[string]*siteRT
	wildcard  map[string]*siteRT
	trusted   []netip.Prefix
	// clientHeader is the header a trusted proxy gives the visitor's address in, when it is not
	// X-Forwarded-For. Empty otherwise.
	clientHeader string
	// cdnGroups are CDNs with a header of their own, matched by the address that connects.
	cdnGroups []cdnGroup
	// lists is the engine's IP list store; trustedLists are the lists of every CDN group.
	lists        *listStore
	trustedLists []string
	// headers are all the headers named above. Only the one of the proxy that sent the request
	// reaches the app; the others are claims the app might believe.
	headers []string
	pools   map[string]*poolRT
	closers []func()
	// gens stamps each website's configuration, for the response cache.
	gens map[string]string
}

// cdnGroup is a CDN or proxy that gives the visitor's address in a header of its own.
type cdnGroup struct {
	prefixes []netip.Prefix
	lists    []string // IP lists whose addresses belong to the CDN too
	header   string   // canonical; empty: X-Forwarded-For
}

// headerName is the canonical form of a configured header, or empty for X-Forwarded-For.
func headerName(h string) string {
	if h == "" || strings.EqualFold(h, "X-Forwarded-For") {
		return ""
	}
	return http.CanonicalHeaderKey(h)
}

// headerFor is the header in which the proxy at peer gives the visitor's address: the one of its
// own CDN group, else the general one.
func (rt *runtime) headerFor(peer netip.Addr) string {
	for _, g := range rt.cdnGroups {
		if inPrefixes(peer, g.prefixes) || rt.inLists(peer, g.lists) {
			return g.header
		}
	}
	return rt.clientHeader
}

func (rt *runtime) inLists(a netip.Addr, ids []string) bool {
	if rt.lists == nil {
		return false
	}
	for _, id := range ids {
		if rt.lists.ListContains(id, a) {
			return true
		}
	}
	return false
}

// isTrusted says whether an address is a proxy whose forwarding headers are believed.
func (rt *runtime) isTrusted(a netip.Addr) bool {
	return inPrefixes(a, rt.trusted) || rt.inLists(a, rt.trustedLists)
}

type siteRT struct {
	// guarded: some route has an access policy, so paths are read with care (pathguard.go).
	guarded bool
	claims  []string // headers that name the visitor, see dropClaims
	// ticket is the policy of the address that takes a sign-in ticket. Nil: no route of this
	// website is behind the sign-in page.
	ticket      *policyRT
	cfg         *config.Site
	routes      []*routeRT
	tlsOverride *tls.Config
	hsts        string
	maint       *maintenanceRT
	hook        *deployHookRT
	// toConsole: some route leads to the console or its sign-in page.
	toConsole bool
}

type routeRT struct {
	cfg     *config.Route
	site    *siteRT
	re      *regexp.Regexp
	plain   string         // the path as tidy leaves it, in lower case
	anyCase *regexp.Regexp // re without regard to upper and lower case
	methods map[string]bool
	handler http.Handler
	policy  *policyRT
	maxBody int64
	// hideIdentity: the app is behind the sign-in page somewhere, so what a visitor says about
	// who they are is taken out.
	hideIdentity bool
	// toConsole: the route leads to the console, so its cookies are for it.
	toConsole bool
}

// compile validates a snapshot and builds every handler it needs. Nothing that is live is
// touched; on any error the caller simply drops the result.
func (e *Engine) compile(snap *config.Snapshot) (rt *runtime, err error) {
	if err := config.Validate(snap, config.Options{SiteRoots: e.opt.SiteRoots}); err != nil {
		return nil, err
	}
	hash, err := snap.Hash()
	if err != nil {
		return nil, err
	}
	rt = &runtime{snap: snap, hash: hash, appliedAt: time.Now(), exact: map[string]*siteRT{},
		wildcard: map[string]*siteRT{}, pools: map[string]*poolRT{}, gens: siteGens(snap)}
	defer func() {
		if err != nil {
			rt.retire()
			rt = nil
		}
	}()
	rt.lists = e.lists
	rt.clientHeader = headerName(snap.Global.ClientIPHeader)
	for _, c := range snap.Global.TrustedProxies {
		p, _ := config.ParseCIDR(c)
		rt.trusted = append(rt.trusted, p)
	}
	addHeader := func(h string) {
		if h != "" && !slices.Contains(rt.headers, h) {
			rt.headers = append(rt.headers, h)
		}
	}
	addHeader(rt.clientHeader)
	for _, pg := range snap.Global.Proxies {
		g := cdnGroup{header: headerName(pg.Header), lists: pg.Lists}
		rt.trustedLists = append(rt.trustedLists, pg.Lists...)
		for _, c := range pg.Ranges {
			p, _ := config.ParseCIDR(c)
			g.prefixes = append(g.prefixes, p)
		}
		rt.trusted = append(rt.trusted, g.prefixes...)
		rt.cdnGroups = append(rt.cdnGroups, g)
		addHeader(g.header)
	}
	for i := range snap.Pools {
		p, err := buildPool(&snap.Pools[i], e.health, e.events)
		if err != nil {
			return rt, err
		}
		p.console, p.consoleAt = slices.Contains(snap.Global.ConsolePools, p.cfg.ID), snap.Global.ConsoleAddresses
		rt.pools[p.cfg.ID] = p
		rt.closers = append(rt.closers, p.close)
	}
	shield, err := e.buildShield(snap)
	if err != nil {
		return rt, err
	}
	rt.closers = append(rt.closers, shield.close)

	rt.signIn = newSignInRT(snap.Global.SignIn)
	behind := behindSignIn(snap)
	for i := range snap.Sites {
		sc := &snap.Sites[i]
		site := &siteRT{cfg: sc, maint: newMaintenance(sc.Maintenance), toConsole: slices.Contains(snap.Global.ConsoleSites, sc.ID)}
		site.toConsole = site.toConsole || slices.ContainsFunc(sc.Routes, func(r config.Route) bool {
			return r.Action.Type == config.ActionConsole || r.Action.Type == config.ActionSignIn
		})
		if h := sc.TLS.HSTS; h != nil && sc.TLS.Enabled {
			site.hsts = fmt.Sprintf("max-age=%d", h.MaxAgeSec)
			if h.IncludeSubdomains {
				site.hsts += "; includeSubDomains"
			}
			if h.Preload {
				site.hsts += "; preload"
			}
		}
		if sc.TLS.MinVersion == "1.3" || sc.TLS.ClientAuth != nil {
			tc := &tls.Config{MinVersion: tls.VersionTLS12, CipherSuites: tls12Suites, NextProtos: []string{"h2", "http/1.1"}}
			if sc.TLS.MinVersion == "1.3" {
				tc.MinVersion = tls.VersionTLS13
			}
			if ca := sc.TLS.ClientAuth; ca != nil {
				pool := x509.NewCertPool()
				if !pool.AppendCertsFromPEM([]byte(ca.CAPEM)) {
					return rt, fmt.Errorf("site %s: no usable client CA certificate", sc.ID)
				}
				tc.ClientCAs = pool
				tc.ClientAuth = tls.RequireAndVerifyClientCert
				if ca.Mode == "optional" {
					tc.ClientAuth = tls.VerifyClientCertIfGiven
				}
			}
			site.tlsOverride = tc
		}
		for j := range sc.Routes {
			rc := &sc.Routes[j]
			r := &routeRT{cfg: rc, site: site, maxBody: rc.MaxBodyBytes}
			if r.maxBody == 0 {
				r.maxBody = snap.Global.DefaultMaxBodyBytes
			}
			if rc.Match.PathType == config.PathRegex {
				r.re = regexp.MustCompile(rc.Match.Path)
				if r.anyCase, err = regexp.Compile("(?i)" + rc.Match.Path); err != nil {
					r.anyCase = r.re
				}
			}
			if r.re == nil {
				clean, _, _ := tidy(rc.Match.Path)
				r.plain = strings.ToLower(clean)
			}
			if len(rc.Match.Methods) > 0 {
				r.methods = map[string]bool{}
				for _, m := range rc.Match.Methods {
					r.methods[m] = true
				}
			}
			switch rc.Action.Type {
			case config.ActionStatic:
				h, err := newStaticHandler(rc.Action.Static, rc)
				if err != nil {
					return rt, fmt.Errorf("site %s route %s: %v", sc.ID, rc.ID, err)
				}
				rt.closers = append(rt.closers, h.close)
				r.handler = h
			case config.ActionProxy:
				h := newProxyHandler(rt.pools[rc.Action.Proxy.PoolID], rc, e.instance)
				// The same pool may lead other websites to other apps, by their names.
				r.toConsole = rt.pools[rc.Action.Proxy.PoolID].console && slices.Contains(snap.Global.ConsoleSites, sc.ID)
				if rc.Action.Proxy.Cache != nil {
					h.cache, h.gen = e.cache, rt.gens[sc.ID]
				}
				rt.closers = append(rt.closers, h.close)
				r.handler = h
			case config.ActionConsole:
				h := newConsoleHandler(e.consoleSocket())
				rt.closers = append(rt.closers, h.close)
				r.handler = h
				r.toConsole = true
				r.maxBody = 0 // the console has its own limits, which the settings change
			case config.ActionSignIn:
				h := newSignInHandler(e.signInSocket())
				h.policy = shield.policyFor(sc, rc)
				rt.closers = append(rt.closers, h.close)
				r.handler = h
				r.maxBody = 64 << 10 // names, passwords and passkeys are small
			case config.ActionRedirect:
				r.handler = &redirectHandler{cfg: rc.Action.Redirect}
			case config.ActionFixed:
				r.handler = &fixedHandler{cfg: rc.Action.Fixed}
			case config.ActionFastCGI:
				h, err := newFastCGIHandler(rc.Action.FastCGI, rc, e.uploads)
				if err != nil {
					return rt, fmt.Errorf("site %s route %s: %v", sc.ID, rc.ID, err)
				}
				h.allow(r.maxBody) // which may come from the default limit
				h.full = func(req *http.Request, info *reqInfo, msg string) {
					if e.eventGate.allow("uploads", 1.0/60, 1) { // one a minute for all visitors
						r.policy.emit(req, info, "ratelimit", "block", "warning", "uploads", msg, false)
					}
				}
				rt.closers = append(rt.closers, h.close)
				r.handler = h
			}
			r.policy = shield.policyFor(sc, rc)
			if a := r.policy.access; a != nil && a.cfg.Type == config.PolicySignIn && site.ticket == nil {
				site.ticket = shield.policyFor(sc, &config.Route{})
				site.ticket.access, site.ticket.hook = nil, true
			}
			for _, a := range config.AppAddresses(snap, rc) {
				r.hideIdentity = r.hideIdentity || behind[a]
			}
			site.guarded = site.guarded || r.policy.access != nil
			if a := r.policy.access; a != nil && a.cfg.Forward != nil {
				for _, h := range a.cfg.Forward.CopyResponseHeaders {
					if h = http.CanonicalHeaderKey(h); h != "Authorization" && h != "Cookie" {
						site.claims = append(site.claims, h)
					}
				}
			}
			site.routes = append(site.routes, r)
		}
		sortRoutes(site.routes)
		if sc.DeployHook != nil {
			site.hook = newDeployHook(e, shield, sc)
			rt.closers = append(rt.closers, site.hook.handler.close)
		}
		for _, d := range sc.Domains {
			if strings.HasPrefix(d, "*.") {
				rt.wildcard[d[2:]] = site
			} else {
				rt.exact[d] = site
			}
		}
	}
	return rt, nil
}

// sortRoutes puts routes in matching order: higher priority first, then an exact path before a
// regular expression before a prefix, then the longer path, then the more specific match.
func sortRoutes(routes []*routeRT) {
	rank := func(t string) int {
		switch t {
		case config.PathExact:
			return 0
		case config.PathRegex:
			return 1
		}
		return 2
	}
	sort.SliceStable(routes, func(i, j int) bool {
		a, b := routes[i].cfg, routes[j].cfg
		if a.Priority != b.Priority {
			return a.Priority > b.Priority
		}
		if ra, rb := rank(a.Match.PathType), rank(b.Match.PathType); ra != rb {
			return ra < rb
		}
		if len(a.Match.Path) != len(b.Match.Path) {
			return len(a.Match.Path) > len(b.Match.Path)
		}
		sa := len(a.Match.Methods) + len(a.Match.Headers)
		sb := len(b.Match.Methods) + len(b.Match.Headers)
		if sa != sb {
			return sa > sb
		}
		return a.ID < b.ID
	})
}

// findSite looks a host up: the exact name first, then a wildcard for exactly one extra label.
func (rt *runtime) findSite(host string) *siteRT {
	if s, ok := rt.exact[host]; ok {
		return s
	}
	if i := strings.IndexByte(host, '.'); i > 0 {
		if s, ok := rt.wildcard[host[i+1:]]; ok {
			return s
		}
	}
	return nil
}

// match returns the first route that accepts the request, or nil.
func (s *siteRT) match(r *http.Request) *routeRT {
	for _, rt := range s.routes {
		if rt.matchPath(r.URL.Path) && rt.accepts(r) {
			return rt
		}
	}
	return nil
}

// accepts checks everything a route asks for besides the path.
func (rt *routeRT) accepts(r *http.Request) bool {
	if rt.methods != nil && !rt.methods[r.Method] {
		return false
	}
	for _, h := range rt.cfg.Match.Headers {
		vals := r.Header.Values(h.Name)
		if len(vals) == 0 || h.Value != "" && !slices.Contains(vals, h.Value) {
			return false
		}
	}
	return true
}

// prefixMatch matches on whole path segments: "/api" matches "/api" and "/api/x", not "/apix".
func prefixMatch(p, prefix string) bool {
	if prefix == "/" {
		return true
	}
	if !strings.HasPrefix(p, prefix) {
		return false
	}
	return len(p) == len(prefix) || strings.HasSuffix(prefix, "/") || p[len(prefix)] == '/'
}

// retire releases what a runtime holds once no new request can reach it. Requests still running
// keep their open files and connections until they finish.
func (rt *runtime) retire() {
	for _, c := range rt.closers {
		c()
	}
	rt.closers = nil
}

type redirectHandler struct{ cfg *config.RedirectAction }

func (h *redirectHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	target := h.cfg.To
	if h.cfg.PreservePath {
		base, query, _ := strings.Cut(target, "?")
		base = strings.TrimSuffix(base, "/") + r.URL.EscapedPath()
		target = base
		if query != "" {
			target += "?" + query
		}
	}
	if h.cfg.PreserveQuery && r.URL.RawQuery != "" {
		if strings.Contains(target, "?") {
			target += "&" + r.URL.RawQuery
		} else {
			target += "?" + r.URL.RawQuery
		}
	}
	// A relative target must stay on this host: "//evil.example" would be read as another host.
	if strings.HasPrefix(h.cfg.To, "/") || h.cfg.To == "" {
		for strings.HasPrefix(target, "//") {
			target = target[1:]
		}
		if !strings.HasPrefix(target, "/") {
			target = "/" + target
		}
	}
	if strings.ContainsAny(target, "\r\n") {
		plainError(w, r, http.StatusBadRequest, "")
		return
	}
	w.Header().Set("Location", target)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(h.cfg.Code)
}

type fixedHandler struct{ cfg *config.FixedAction }

func (h *fixedHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ct := h.cfg.ContentType
	if ct == "" {
		ct = "text/plain; charset=utf-8"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(h.cfg.Status)
	if r.Method != http.MethodHead {
		w.Write([]byte(h.cfg.Body))
	}
}

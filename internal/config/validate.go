package config

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"

	"golang.org/x/net/idna"
)

// FieldError is one validation problem, addressed by a JSON-style path.
type FieldError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

// Errors is a list of validation problems.
type Errors []FieldError

func (e Errors) Error() string {
	if len(e) == 0 {
		return "no errors"
	}
	parts := make([]string, 0, len(e))
	for _, fe := range e {
		parts = append(parts, fe.Field+": "+fe.Message)
	}
	return strings.Join(parts, "; ")
}

type validator struct{ errs Errors }

func (v *validator) add(field, format string, args ...any) {
	v.errs = append(v.errs, FieldError{Field: field, Message: fmt.Sprintf(format, args...)})
}

// Options narrow validation to the environment of the engine.
type Options struct {
	// SiteRoots are the folders static and FastCGI roots must be inside. Empty skips the check
	// (used by the console, which knows roots only by alias).
	SiteRoots []string
}

var idRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)
var headerNameRe = regexp.MustCompile("^[A-Za-z0-9!#$%&'*+.^_`|~-]+$")
var methodRe = regexp.MustCompile(`^[A-Z]{1,16}$`)

// NormalizeDomain lower-cases a domain and converts it to its ASCII (punycode) form.
// A leading "*." wildcard label is kept.
func NormalizeDomain(d string) (string, error) {
	d = strings.TrimSpace(strings.ToLower(d))
	d = strings.TrimSuffix(d, ".")
	if d == "" {
		return "", fmt.Errorf("empty domain")
	}
	wild := false
	if strings.HasPrefix(d, "*.") {
		wild = true
		d = d[2:]
	}
	if strings.ContainsAny(d, "*/:@ \t") {
		return "", fmt.Errorf("invalid domain")
	}
	if ip := net.ParseIP(d); ip != nil {
		return "", fmt.Errorf("an IP address is not a domain")
	}
	a, err := idna.Lookup.ToASCII(d)
	if err != nil {
		return "", fmt.Errorf("invalid domain: %v", err)
	}
	if len(a) > 253 {
		return "", fmt.Errorf("domain too long")
	}
	for _, label := range strings.Split(a, ".") {
		if label == "" || len(label) > 63 {
			return "", fmt.Errorf("invalid domain label")
		}
	}
	if wild {
		if !strings.Contains(a, ".") {
			return "", fmt.Errorf("wildcard needs at least two labels after it")
		}
		a = "*." + a
	}
	return a, nil
}

// Validate checks a snapshot completely. It returns nil or an Errors value.
func Validate(s *Snapshot, opt Options) error {
	v := &validator{}
	if s.SchemaVersion != SchemaVersion {
		v.add("schemaVersion", "unsupported schema version %d (this build reads %d)", s.SchemaVersion, SchemaVersion)
		return v.errs
	}
	if s.Revision == "" {
		v.add("revision", "required")
	}
	v.global(&s.Global)

	pools := map[string]bool{}
	for i := range s.Pools {
		p := &s.Pools[i]
		f := fmt.Sprintf("pools[%d]", i)
		v.id(f+".id", p.ID)
		if pools[p.ID] {
			v.add(f+".id", "duplicate pool id %q", p.ID)
		}
		pools[p.ID] = true
		v.pool(f, p)
	}
	profiles := map[string]bool{}
	for i := range s.Profiles {
		p := &s.Profiles[i]
		f := fmt.Sprintf("profiles[%d]", i)
		v.id(f+".id", p.ID)
		if profiles[p.ID] {
			v.add(f+".id", "duplicate profile id %q", p.ID)
		}
		profiles[p.ID] = true
		v.profile(f, p)
		v.customRules(f+".customRules", p.CustomRules)
	}
	policies := map[string]bool{}
	signIn := map[string]bool{} // policies that use the sign-in page
	for i := range s.AccessPolicies {
		p := &s.AccessPolicies[i]
		f := fmt.Sprintf("accessPolicies[%d]", i)
		v.id(f+".id", p.ID)
		if policies[p.ID] {
			v.add(f+".id", "duplicate access policy id %q", p.ID)
		}
		policies[p.ID] = true
		signIn[p.ID] = p.Type == PolicySignIn
		v.accessPolicy(f, p)
	}

	domains := map[string]string{}
	siteIDs := map[string]bool{}
	signInSite := ""
	for i := range s.Sites {
		site := &s.Sites[i]
		f := fmt.Sprintf("sites[%d]", i)
		v.id(f+".id", site.ID)
		if siteIDs[site.ID] {
			v.add(f+".id", "duplicate site id %q", site.ID)
		}
		siteIDs[site.ID] = true
		if len(site.Domains) == 0 {
			v.add(f+".domains", "at least one domain is required")
		}
		for j, d := range site.Domains {
			df := fmt.Sprintf("%s.domains[%d]", f, j)
			n, err := NormalizeDomain(d)
			if err != nil {
				v.add(df, "%v", err)
				continue
			}
			if n != d {
				v.add(df, "must be in normalized form %q", n)
			}
			if other, ok := domains[n]; ok {
				v.add(df, "domain %q is already used by site %q", n, other)
			}
			domains[n] = site.ID
		}
		if site.ProfileID != "" && !profiles[site.ProfileID] {
			v.add(f+".profileId", "unknown security profile %q", site.ProfileID)
		}
		if site.AccessPolicyID != "" && !policies[site.AccessPolicyID] {
			v.add(f+".accessPolicyId", "unknown access policy %q", site.AccessPolicyID)
		}
		v.siteTLS(f+".tls", &site.TLS)
		if m := site.Maintenance; m != nil {
			if len(m.Message) > 500 {
				v.add(f+".maintenance.message", "must be at most 500 characters")
			}
			for j, c := range m.AllowCIDRs {
				if _, err := ParseCIDR(c); err != nil {
					v.add(fmt.Sprintf("%s.maintenance.allowCidrs[%d]", f, j), "%q is not an address or network", c)
				}
			}
		}
		if h := site.DeployHook; h != nil && !deployTokenRe.MatchString(h.Token) {
			v.add(f+".deployHook.token", "must be 16 to 64 lowercase hex characters")
		}
		if p := site.ErrorPage; p != nil && len(p.HTML) > MaxErrorPageBytes {
			v.add(f+".errorPage.html", "must be at most 64 KB")
		}
		for name := range site.ResponseHeaders {
			if !headerNameRe.MatchString(name) {
				v.add(f+".responseHeaders", "invalid header name %q", name)
			}
		}
		v.customRules(f+".customRules", site.CustomRules)
		v.routes(f, site, pools, profiles, policies, opt)
		v.signIn(f, s, site, signIn, &signInSite)
	}

	listens := map[string]bool{}
	for i := range s.Streams {
		st := &s.Streams[i]
		f := fmt.Sprintf("streams[%d]", i)
		v.id(f+".id", st.ID)
		v.stream(f, st)
		key := st.Protocol + "/" + st.Listen
		if listens[key] {
			v.add(f+".listen", "listener %s is used twice", key)
		}
		listens[key] = true
	}
	if len(v.errs) > 0 {
		return v.errs
	}
	return nil
}

func (v *validator) id(field, id string) {
	if !idRe.MatchString(id) {
		v.add(field, "must be 1-64 characters of letters, digits, '.', '_' or '-'")
	}
}

func (v *validator) global(g *Global) {
	if p := g.SignIn; p != nil {
		if u, err := url.Parse(p.URL); err != nil || u.Scheme != "https" || u.Host == "" || u.Path != "" || u.User != nil || u.RawQuery != "" {
			v.add("global.signIn.url", "must be an https address without a path")
		}
		if k, err := base64.StdEncoding.DecodeString(p.PublicKey); err != nil || len(k) != ed25519.PublicKeySize {
			v.add("global.signIn.publicKey", "is not a key")
		}
	}
	for i, c := range g.TrustedProxies {
		if _, err := ParseCIDR(c); err != nil {
			v.add(fmt.Sprintf("global.trustedProxies[%d]", i), "%v", err)
		}
	}
	if err := CheckClientIPHeader(g.ClientIPHeader); err != nil {
		v.add("global.clientIPHeader", "%v", err)
	}
	if len(g.Proxies) > MaxProxyGroups {
		v.add("global.proxies", "at most %d", MaxProxyGroups)
	}
	for i, p := range g.Proxies {
		f := fmt.Sprintf("global.proxies[%d]", i)
		if len(p.Name) > 64 {
			v.add(f+".name", "must be at most 64 characters")
		}
		if len(p.Ranges) == 0 && len(p.Lists) == 0 {
			v.add(f+".ranges", "needs at least one address, range or IP list")
		}
		for j, id := range p.Lists {
			if !idRe.MatchString(id) {
				v.add(fmt.Sprintf("%s.lists[%d]", f, j), "is not a list id")
			}
		}
		for j, c := range p.Ranges {
			if _, err := ParseCIDR(c); err != nil {
				v.add(fmt.Sprintf("%s.ranges[%d]", f, j), "%v", err)
			}
		}
		if err := CheckClientIPHeader(p.Header); err != nil {
			v.add(f+".header", "%v", err)
		}
	}
	if p := g.ErrorPage; p != nil && len(p.HTML) > MaxErrorPageBytes {
		v.add("global.errorPage.html", "must be at most 64 KB")
	}
	if g.MaxHeaderBytes < 4096 || g.MaxHeaderBytes > 1<<20 {
		v.add("global.maxHeaderBytes", "must be between 4096 and 1048576")
	}
	if g.ReadHeaderTimeoutSec < 1 || g.ReadHeaderTimeoutSec > 300 {
		v.add("global.readHeaderTimeoutSec", "must be between 1 and 300")
	}
	if g.IdleTimeoutSec < 1 || g.IdleTimeoutSec > 3600 {
		v.add("global.idleTimeoutSec", "must be between 1 and 3600")
	}
	if g.MaxConnections < 0 {
		v.add("global.maxConnections", "must not be negative")
	}
	if g.CacheBytes < 0 || g.CacheBytes > 16<<30 {
		v.add("global.cacheBytes", "must be between 0 and 16 GB")
	}
	if g.CacheDiskBytes < 0 || g.CacheDiskBytes > 4<<40 {
		v.add("global.cacheDiskBytes", "must be between 0 and 4 TB")
	}
	if g.CacheMaxObjectBytes < 0 || g.CacheMaxObjectBytes > 4<<30 {
		v.add("global.cacheMaxObjectBytes", "must be between 0 and 4 GB")
	}
	if g.CacheMaxTTLSec < 0 || g.CacheMaxTTLSec > MaxCacheTTLSec {
		v.add("global.cacheMaxTtlSec", "must be between 0 and %d", MaxCacheTTLSec)
	}
	if g.DefaultMaxBodyBytes < 0 {
		v.add("global.defaultMaxBodyBytes", "must not be negative")
	}
	if n := g.PHPUploadSpaceBytes; n != 0 && (n < 1<<30 || n > 1<<40) {
		v.add("global.phpUploadSpaceBytes", "must be between 1 GB and 1 TB")
	}
	if g.AccessLog.MaxSizeMB < 1 || g.AccessLog.MaxSizeMB > 10240 {
		v.add("global.accessLog.maxSizeMB", "must be between 1 and 10240")
	}
	if g.AccessLog.MaxAgeDays < 0 || g.AccessLog.MaxAgeDays > 3650 {
		v.add("global.accessLog.maxAgeDays", "must be between 0 and 3650")
	}
	if g.AccessLog.MaxFiles < 1 || g.AccessLog.MaxFiles > 1000 {
		v.add("global.accessLog.maxFiles", "must be between 1 and 1000")
	}
	if g.CrowdSec != nil {
		u, err := url.Parse(g.CrowdSec.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			v.add("global.crowdsec.url", "must be an http or https URL")
		}
		if g.CrowdSec.APIKey == "" {
			v.add("global.crowdsec.apiKey", "required")
		}
	}
}

// ParseCIDR accepts a CIDR range or a single address.
func ParseCIDR(s string) (netip.Prefix, error) {
	s = strings.TrimSpace(s)
	if p, err := netip.ParsePrefix(s); err == nil {
		return p.Masked(), nil
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Prefix{}, fmt.Errorf("%q is not an IP address or CIDR range", s)
	}
	a = a.Unmap()
	return netip.PrefixFrom(a, a.BitLen()), nil
}

var deployTokenRe = regexp.MustCompile(`^[0-9a-f]{16,64}$`)

func (v *validator) siteTLS(f string, t *SiteTLS) {
	switch t.MinVersion {
	case "", "1.2", "1.3":
	default:
		v.add(f+".minVersion", "must be 1.2 or 1.3")
	}
	if t.HSTS != nil {
		if !t.Enabled {
			v.add(f+".hsts", "HSTS needs TLS to be enabled")
		}
		if t.HSTS.MaxAgeSec < 0 || t.HSTS.MaxAgeSec > 63072000 {
			v.add(f+".hsts.maxAgeSec", "must be between 0 and 63072000")
		}
		// The browsers' preload list only takes a policy of a year or more that covers subdomains.
		if t.HSTS.Preload && (!t.HSTS.IncludeSubdomains || t.HSTS.MaxAgeSec < 31536000) {
			v.add(f+".hsts.preload", "preload needs subdomains included and at least 365 days")
		}
	}
	if t.RedirectHTTP && !t.Enabled {
		v.add(f+".redirectHttp", "redirect to HTTPS needs TLS to be enabled")
	}
	if t.ClientAuth != nil {
		if !t.Enabled {
			v.add(f+".clientAuth", "client certificates need TLS to be enabled")
		}
		if t.ClientAuth.Mode != "require" && t.ClientAuth.Mode != "optional" {
			v.add(f+".clientAuth.mode", "must be require or optional")
		}
		if err := checkCertPool(t.ClientAuth.CAPEM); err != nil {
			v.add(f+".clientAuth.caPem", "%v", err)
		}
	}
}

func checkCertPool(pemData string) error {
	rest := []byte(pemData)
	n := 0
	for {
		var b *pem.Block
		b, rest = pem.Decode(rest)
		if b == nil {
			break
		}
		if b.Type != "CERTIFICATE" {
			return fmt.Errorf("only CERTIFICATE blocks are allowed")
		}
		if _, err := x509.ParseCertificate(b.Bytes); err != nil {
			return fmt.Errorf("invalid certificate: %v", err)
		}
		n++
	}
	if n == 0 {
		return fmt.Errorf("no certificate found")
	}
	return nil
}

func (v *validator) routes(f string, site *Site, pools, profiles, policies map[string]bool, opt Options) {
	if len(site.Routes) == 0 {
		v.add(f+".routes", "at least one route is required")
	}
	ids := map[string]bool{}
	type key struct {
		prio             int
		ptype, p, method string
		headers          string
	}
	seen := map[key]string{}
	for i := range site.Routes {
		r := &site.Routes[i]
		rf := fmt.Sprintf("%s.routes[%d]", f, i)
		v.id(rf+".id", r.ID)
		if ids[r.ID] {
			v.add(rf+".id", "duplicate route id %q", r.ID)
		}
		ids[r.ID] = true
		if r.Priority < -1000 || r.Priority > 1000 {
			v.add(rf+".priority", "must be between -1000 and 1000")
		}
		v.match(rf+".match", &r.Match)
		methods := append([]string(nil), r.Match.Methods...)
		sort.Strings(methods)
		hs := make([]string, 0, len(r.Match.Headers))
		for _, h := range r.Match.Headers {
			hs = append(hs, strings.ToLower(h.Name)+"="+h.Value)
		}
		sort.Strings(hs)
		k := key{r.Priority, r.Match.PathType, r.Match.Path, strings.Join(methods, ","), strings.Join(hs, "&")}
		if other, ok := seen[k]; ok {
			v.add(rf+".match", "ambiguous: same priority and match as route %q", other)
		}
		seen[k] = r.ID
		if r.ProfileID != "" && !profiles[r.ProfileID] {
			v.add(rf+".profileId", "unknown security profile %q", r.ProfileID)
		}
		if r.AccessPolicyID != "" && r.AccessPolicyID != "none" && !policies[r.AccessPolicyID] {
			v.add(rf+".accessPolicyId", "unknown access policy %q", r.AccessPolicyID)
		}
		if r.MaxBodyBytes < 0 {
			v.add(rf+".maxBodyBytes", "must not be negative")
		}
		v.headerOps(rf+".requestHeaders", r.RequestHeaders)
		v.headerOps(rf+".responseHeaders", r.ResponseHeaders)
		v.action(rf+".action", &r.Action, pools, opt)
	}
}

func (v *validator) headerOps(f string, h *HeaderOps) {
	if h == nil {
		return
	}
	for name, val := range h.Set {
		if !headerNameRe.MatchString(name) {
			v.add(f+".set", "invalid header name %q", name)
		}
		if strings.ContainsAny(val, "\r\n\x00") {
			v.add(f+".set", "header %q has an invalid value", name)
		}
		if isHopHeader(name) {
			v.add(f+".set", "header %q cannot be set", name)
		}
	}
	for _, name := range h.Remove {
		if !headerNameRe.MatchString(name) {
			v.add(f+".remove", "invalid header name %q", name)
		}
	}
}

func isHopHeader(name string) bool {
	switch strings.ToLower(name) {
	case "connection", "keep-alive", "proxy-authenticate", "proxy-authorization", "te", "trailer",
		"transfer-encoding", "upgrade", "content-length", "host":
		return true
	}
	return false
}

func (v *validator) match(f string, m *Match) {
	switch m.PathType {
	case PathPrefix, PathExact:
		if !strings.HasPrefix(m.Path, "/") {
			v.add(f+".path", "must start with /")
		} else if strings.ContainsAny(m.Path, "?#\x00") || hasDotSegment(m.Path) {
			v.add(f+".path", "must be a plain path without query, fragment or dot segments")
		}
	case PathRegex:
		if len(m.Path) > 512 {
			v.add(f+".path", "regular expression is too long (512 characters at most)")
		} else if _, err := regexp.Compile(m.Path); err != nil {
			v.add(f+".path", "invalid regular expression: %v", err)
		}
	default:
		v.add(f+".pathType", "must be prefix, exact or regex")
	}
	for i, me := range m.Methods {
		if !methodRe.MatchString(me) {
			v.add(fmt.Sprintf("%s.methods[%d]", f, i), "invalid method %q", me)
		}
	}
	for i, h := range m.Headers {
		if !headerNameRe.MatchString(h.Name) {
			v.add(fmt.Sprintf("%s.headers[%d].name", f, i), "invalid header name")
		}
	}
}

func hasDotSegment(p string) bool {
	for _, seg := range strings.Split(p, "/") {
		if seg == "." || seg == ".." {
			return true
		}
	}
	return false
}

func (v *validator) root(f, root string, opt Options) {
	if root == "" {
		v.add(f, "required")
		return
	}
	if !path.IsAbs(root) || path.Clean(root) != root {
		v.add(f, "must be a clean absolute path")
		return
	}
	if len(opt.SiteRoots) == 0 {
		return
	}
	for _, base := range opt.SiteRoots {
		base = path.Clean(base)
		if root == base || strings.HasPrefix(root, base+"/") {
			return
		}
	}
	v.add(f, "must be inside one of the site folders (%s)", strings.Join(opt.SiteRoots, ", "))
}

func (v *validator) action(f string, a *Action, pools map[string]bool, opt Options) {
	set := 0
	for _, ok := range []bool{a.Static != nil, a.Proxy != nil, a.Redirect != nil, a.Fixed != nil, a.FastCGI != nil, a.Console != nil, a.SignIn != nil} {
		if ok {
			set++
		}
	}
	if set != 1 {
		v.add(f, "exactly one action must be configured")
		return
	}
	switch a.Type {
	case ActionStatic:
		if a.Static == nil {
			v.add(f+".static", "required for type static")
			return
		}
		v.root(f+".static.root", a.Static.Root, opt)
		for i, ix := range a.Static.Index {
			if ix == "" || strings.ContainsAny(ix, "/\\") || strings.HasPrefix(ix, ".") {
				v.add(fmt.Sprintf("%s.static.index[%d]", f, i), "must be a plain file name")
			}
		}
		if e := a.Static.ErrorDocument; e != "" && (!strings.HasPrefix(e, "/") || hasDotSegment(e)) {
			v.add(f+".static.errorDocument", "must be a path inside the site, starting with /")
		}
		if strings.ContainsAny(a.Static.CacheControl, "\r\n") {
			v.add(f+".static.cacheControl", "invalid value")
		}
	case ActionProxy:
		if a.Proxy == nil {
			v.add(f+".proxy", "required for type proxy")
			return
		}
		if !pools[a.Proxy.PoolID] {
			v.add(f+".proxy.poolId", "unknown pool %q", a.Proxy.PoolID)
		}
		switch a.Proxy.HostPolicy {
		case "", "preserve", "upstream":
		case "custom":
			if _, err := NormalizeDomain(a.Proxy.CustomHost); err != nil {
				v.add(f+".proxy.customHost", "%v", err)
			}
		default:
			v.add(f+".proxy.hostPolicy", "must be preserve, upstream or custom")
		}
		if a.Proxy.Retries < 0 || a.Proxy.Retries > 5 {
			v.add(f+".proxy.retries", "must be between 0 and 5")
		}
		if c := a.Proxy.Cache; c != nil && (c.TTLSec < 0 || c.TTLSec > MaxCacheTTLSec) {
			v.add(f+".proxy.cache.ttlSec", "must be between 0 and %d", MaxCacheTTLSec)
		}
		for name, val := range map[string]int{"connectTimeoutSec": a.Proxy.ConnectTimeoutSec,
			"responseHeaderTimeoutSec": a.Proxy.ResponseHeaderTimeoutSec, "idleTimeoutSec": a.Proxy.IdleTimeoutSec} {
			if val < 0 || val > 86400 {
				v.add(f+".proxy."+name, "must be between 0 and 86400")
			}
		}
	case ActionRedirect:
		if a.Redirect == nil {
			v.add(f+".redirect", "required for type redirect")
			return
		}
		switch a.Redirect.Code {
		case 301, 302, 303, 307, 308:
		default:
			v.add(f+".redirect.code", "must be 301, 302, 303, 307 or 308")
		}
		to := a.Redirect.To
		if strings.HasPrefix(to, "/") && !strings.HasPrefix(to, "//") {
			if strings.ContainsAny(to, "\r\n\\") {
				v.add(f+".redirect.to", "invalid target")
			}
		} else {
			u, err := url.Parse(to)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
				v.add(f+".redirect.to", "must be a path starting with / or an http(s) URL")
			}
		}
	case ActionFixed:
		if a.Fixed == nil {
			v.add(f+".fixed", "required for type fixed")
			return
		}
		if a.Fixed.Status < 200 || a.Fixed.Status > 599 {
			v.add(f+".fixed.status", "must be between 200 and 599")
		}
		if len(a.Fixed.Body) > 64<<10 {
			v.add(f+".fixed.body", "must be at most 64 KiB")
		}
		if strings.ContainsAny(a.Fixed.ContentType, "\r\n") {
			v.add(f+".fixed.contentType", "invalid value")
		}
	case ActionFastCGI:
		if a.FastCGI == nil {
			v.add(f+".fastcgi", "required for type fastcgi")
			return
		}
		v.root(f+".fastcgi.root", a.FastCGI.Root, opt)
		if !path.IsAbs(a.FastCGI.ScriptRoot) {
			v.add(f+".fastcgi.scriptRoot", "must be an absolute path")
		}
		addr := a.FastCGI.Address
		if strings.HasPrefix(addr, "unix:") {
			if !path.IsAbs(strings.TrimPrefix(addr, "unix:")) {
				v.add(f+".fastcgi.address", "unix socket path must be absolute")
			}
		} else if _, _, err := net.SplitHostPort(addr); err != nil {
			v.add(f+".fastcgi.address", "must be host:port or unix:/path")
		}
	case ActionConsole:
		if a.Console == nil {
			v.add(f+".console", "required for type console")
		}
	case ActionSignIn:
		if a.SignIn == nil {
			v.add(f+".signIn", "required for type signin")
		}
	default:
		v.add(f+".type", "must be static, proxy, redirect, fixed, fastcgi, console or signin")
	}
}

func (v *validator) pool(f string, p *Pool) {
	switch p.Strategy {
	case "round_robin", "weighted", "least_conn", "ip_hash":
	default:
		v.add(f+".strategy", "must be round_robin, weighted, least_conn or ip_hash")
	}
	if len(p.Upstreams) == 0 {
		v.add(f+".upstreams", "at least one upstream is required")
	}
	ids := map[string]bool{}
	scheme := ""
	for i, u := range p.Upstreams {
		uf := fmt.Sprintf("%s.upstreams[%d]", f, i)
		v.id(uf+".id", u.ID)
		if ids[u.ID] {
			v.add(uf+".id", "duplicate upstream id")
		}
		ids[u.ID] = true
		pu, err := url.Parse(u.URL)
		switch {
		case err != nil || pu.Host == "":
			v.add(uf+".url", "must be a URL like http://host:port")
		case pu.Scheme != "http" && pu.Scheme != "https":
			v.add(uf+".url", "scheme must be http or https")
		case pu.User != nil:
			v.add(uf+".url", "must not contain credentials")
		case pu.RawQuery != "" || pu.Fragment != "":
			v.add(uf+".url", "must not contain a query or fragment")
		default:
			if scheme != "" && scheme != pu.Scheme {
				v.add(uf+".url", "all upstreams of a pool must use the same scheme")
			}
			scheme = pu.Scheme
		}
		if u.Weight < 0 || u.Weight > 1000 {
			v.add(uf+".weight", "must be between 0 and 1000")
		}
	}
	if p.H2C && scheme == "https" {
		v.add(f+".h2c", "cleartext HTTP/2 applies to http upstreams only")
	}
	if h := p.Health; h != nil {
		if !strings.HasPrefix(h.Path, "/") {
			v.add(f+".health.path", "must start with /")
		}
		if h.IntervalSec < 1 || h.IntervalSec > 3600 {
			v.add(f+".health.intervalSec", "must be between 1 and 3600")
		}
		if h.TimeoutSec < 1 || h.TimeoutSec > 60 {
			v.add(f+".health.timeoutSec", "must be between 1 and 60")
		}
		if h.ExpectMin < 100 || h.ExpectMax > 599 || h.ExpectMin > h.ExpectMax {
			v.add(f+".health.expectMin", "expected status range must be within 100-599")
		}
		if h.UnhealthyThreshold < 1 || h.HealthyThreshold < 1 {
			v.add(f+".health.unhealthyThreshold", "thresholds must be at least 1")
		}
	}
	if p.Passive != nil && (p.Passive.MaxFails < 1 || p.Passive.CooldownSec < 1) {
		v.add(f+".passive", "maxFails and cooldownSec must be at least 1")
	}
	if t := p.TLS; t != nil {
		if t.CAPEM != "" {
			if err := checkCertPool(t.CAPEM); err != nil {
				v.add(f+".tls.caPem", "%v", err)
			}
		}
		if (t.ClientCertPEM == "") != (t.ClientKeyPEM == "") {
			v.add(f+".tls.clientCertPem", "client certificate and key must be given together")
		}
	}
	if s := p.Sticky; s != nil {
		if !headerNameRe.MatchString(s.CookieName) {
			v.add(f+".sticky.cookieName", "invalid cookie name")
		}
		if s.TTLSec < 0 {
			v.add(f+".sticky.ttlSec", "must not be negative")
		}
	}
}

func (v *validator) profile(f string, p *SecurityProfile) {
	switch p.Responses.Inspect {
	case "", "off", "detect", "block":
	default:
		v.add(f+".responses.inspect", "must be off, detect or block")
	}
	if l := p.Responses.InspectLimitBytes; l != 0 && (l < 4<<10 || l > 16<<20) {
		v.add(f+".responses.inspectLimitBytes", "must be between 4 KiB and 16 MiB")
	}
	switch p.WAF.Mode {
	case "off", "detect", "block":
	default:
		v.add(f+".waf.mode", "must be off, detect or block")
	}
	if p.WAF.Mode != "off" {
		if p.WAF.ParanoiaLevel < 1 || p.WAF.ParanoiaLevel > 4 {
			v.add(f+".waf.paranoiaLevel", "must be between 1 and 4")
		}
		if p.WAF.InboundThreshold < 1 || p.WAF.InboundThreshold > 10000 {
			v.add(f+".waf.inboundThreshold", "must be between 1 and 10000")
		}
		if p.WAF.BodyLimitBytes < 1024 || p.WAF.BodyLimitBytes > 64<<20 {
			v.add(f+".waf.bodyLimitBytes", "must be between 1 KiB and 64 MiB")
		}
		if p.WAF.OversizeAction != "reject" && p.WAF.OversizeAction != "skip" {
			v.add(f+".waf.oversizeAction", "must be reject or skip")
		}
	}
	for i, id := range p.WAF.DisabledRules {
		if id < 1 {
			v.add(fmt.Sprintf("%s.waf.disabledRules[%d]", f, i), "invalid rule id")
		}
	}
	for i, e := range p.WAF.Exclusions {
		if e.RuleID < 1 {
			v.add(fmt.Sprintf("%s.waf.exclusions[%d].ruleId", f, i), "invalid rule id")
		}
		if !strings.HasPrefix(e.PathPrefix, "/") || strings.ContainsAny(e.PathPrefix, "\"'\\\r\n ") {
			v.add(fmt.Sprintf("%s.waf.exclusions[%d].pathPrefix", f, i), "must be a plain path starting with /")
		}
	}
	ids := map[string]bool{}
	for i, r := range p.RateLimits {
		rf := fmt.Sprintf("%s.rateLimits[%d]", f, i)
		v.id(rf+".id", r.ID)
		if ids[r.ID] {
			v.add(rf+".id", "duplicate rate limit id")
		}
		ids[r.ID] = true
		switch r.Key {
		case "ip", "ip_path", "site":
		default:
			v.add(rf+".key", "must be ip, ip_path or site")
		}
		if r.Requests < 1 || r.Requests > 1_000_000 {
			v.add(rf+".requests", "must be between 1 and 1000000")
		}
		if r.WindowSec < 1 || r.WindowSec > 86400 {
			v.add(rf+".windowSec", "must be between 1 and 86400")
		}
		if r.Burst < 0 || r.Burst > 1_000_000 {
			v.add(rf+".burst", "must be between 0 and 1000000")
		}
		if r.PathPrefix != "" && !strings.HasPrefix(r.PathPrefix, "/") {
			v.add(rf+".pathPrefix", "must start with /")
		}
		if r.Action != "reject" && r.Action != "log" {
			v.add(rf+".action", "must be reject or log")
		}
	}
	if p.MaxConnsPerIP < 0 {
		v.add(f+".maxConnsPerIp", "must not be negative")
	}
	switch p.Bots.Mode {
	case "off", "detect", "block":
	default:
		v.add(f+".bots.mode", "must be off, detect or block")
	}
	switch p.Geo.Mode {
	case "off", "allow", "deny":
	default:
		v.add(f+".geo.mode", "must be off, allow or deny")
	}
	for i, c := range p.Geo.Countries {
		if len(c) != 2 || strings.ToUpper(c) != c {
			v.add(fmt.Sprintf("%s.geo.countries[%d]", f, i), "must be a two-letter upper-case country code")
		}
	}
	switch p.Geo.Unknown {
	case "", "allow", "deny":
	default:
		v.add(f+".geo.unknown", "must be allow or deny")
	}
	h := &p.Headers
	for name, val := range map[string]string{"referrerPolicy": h.ReferrerPolicy, "frameOptions": h.FrameOptions,
		"csp": h.CSP, "permissionsPolicy": h.PermissionsPolicy} {
		if strings.ContainsAny(val, "\r\n\x00") {
			v.add(f+".headers."+name, "invalid value")
		}
	}
	switch strings.ToUpper(h.FrameOptions) {
	case "", "DENY", "SAMEORIGIN":
	default:
		v.add(f+".headers.frameOptions", "must be DENY or SAMEORIGIN")
	}
	if c := h.CORS; c != nil {
		if len(c.AllowOrigins) == 0 {
			v.add(f+".headers.cors.allowOrigins", "at least one origin is required")
		}
		for i, o := range c.AllowOrigins {
			if o == "*" {
				if c.AllowCredentials {
					v.add(f+".headers.cors.allowCredentials", "credentials cannot be combined with the * origin")
				}
				continue
			}
			u, err := url.Parse(o)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.Path != "" {
				v.add(fmt.Sprintf("%s.headers.cors.allowOrigins[%d]", f, i), "must be * or an origin like https://app.example.com")
			}
		}
	}
	if a := p.AutoBan; a != nil {
		if a.Threshold < 1 || a.WindowSec < 1 || a.BanSec < 1 {
			v.add(f+".autoBan", "threshold, windowSec and banSec must be at least 1")
		}
	}
}

func (v *validator) accessPolicy(f string, p *AccessPolicy) {
	switch p.Type {
	case "basic":
		if len(p.Users) == 0 {
			v.add(f+".users", "at least one user is required")
		}
		names := map[string]bool{}
		for i, u := range p.Users {
			uf := fmt.Sprintf("%s.users[%d]", f, i)
			if u.Username == "" || strings.ContainsAny(u.Username, ":\r\n") {
				v.add(uf+".username", "must not be empty or contain ':'")
			}
			if names[u.Username] {
				v.add(uf+".username", "duplicate user")
			}
			names[u.Username] = true
			if !strings.HasPrefix(u.Hash, "$2") {
				v.add(uf+".hash", "must be a bcrypt hash")
			}
		}
		if strings.ContainsAny(p.Realm, "\"\r\n") {
			v.add(f+".realm", "invalid realm")
		}
	case "forward":
		if p.Forward == nil {
			v.add(f+".forward", "required for type forward")
			return
		}
		u, err := url.Parse(p.Forward.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
			v.add(f+".forward.url", "must be an http or https URL")
		}
		for i, h := range p.Forward.CopyResponseHeaders {
			if !headerNameRe.MatchString(h) {
				v.add(fmt.Sprintf("%s.forward.copyResponseHeaders[%d]", f, i), "invalid header name")
			}
		}
		if p.Forward.TimeoutSec < 0 || p.Forward.TimeoutSec > 60 {
			v.add(f+".forward.timeoutSec", "must be between 0 and 60")
		}
	case PolicySignIn:
		if p.SignIn == nil {
			v.add(f+".signIn", "required for type signin")
			return
		}
		if !p.SignIn.Everyone && len(p.SignIn.Groups) == 0 && len(p.SignIn.Visitors) == 0 {
			v.add(f+".signIn", "choose who may pass: everybody who signs in, groups or people")
		}
		for i, o := range p.SignIn.OpenPaths {
			if !strings.HasPrefix(o, "/") || path.Clean(o) != strings.TrimSuffix(o, "/") || strings.ContainsAny(o, "\\?#%") {
				v.add(fmt.Sprintf("%s.signIn.openPaths[%d]", f, i), "must be a plain path such as /api, not the whole website")
			}
		}
	default:
		v.add(f+".type", "must be basic, forward or signin")
	}
}

// signIn checks what the sign-in page needs of a website, whether it is the page or is behind it.
func (v *validator) signIn(f string, s *Snapshot, site *Site, policies map[string]bool, page *string) {
	behind := false
	for i := range site.Routes {
		r := &site.Routes[i]
		id := site.AccessPolicyID
		if r.AccessPolicyID != "" {
			id = r.AccessPolicyID
		}
		behind = behind || policies[id]
		if policies[id] && (r.Action.Type == ActionSignIn || r.Action.Type == ActionConsole) {
			v.add(f+".accessPolicyId", "the sign-in page and the console cannot be behind the sign-in page")
		}
		if r.Action.Type != ActionSignIn {
			continue
		}
		if *page != "" && *page != site.ID {
			v.add(f+".routes", "there is a sign-in page already, and there can be only one")
		}
		*page = site.ID
		if !site.TLS.Enabled {
			v.add(f+".tls", "the sign-in page needs HTTPS")
		} else if !site.TLS.RedirectHTTP {
			v.add(f+".tls.redirectHttp", "the sign-in page must send people from HTTP to HTTPS")
		}
		// Whatever shares the address with the page could read what is typed there.
		if len(site.Routes) != 1 || r.Match.Path != "/" || r.Match.PathType != PathPrefix || len(r.Match.Methods) > 0 || len(r.Match.Headers) > 0 {
			v.add(f+".routes", "the website of the sign-in page can have nothing else: one route, /, for the page")
		}
	}
	if !behind {
		return
	}
	if s.Global.SignIn == nil {
		v.add(f+".accessPolicyId", "uses the sign-in page, but there is none (or it is switched off)")
	}
	if !site.TLS.Enabled {
		v.add(f+".tls", "a website behind the sign-in page needs HTTPS")
	}
}

func (v *validator) stream(f string, s *Stream) {
	if s.Protocol != "tcp" && s.Protocol != "udp" {
		v.add(f+".protocol", "must be tcp or udp")
	}
	if !validHostPort(s.Listen, true) {
		v.add(f+".listen", "must be :port or ip:port")
	}
	if len(s.Upstreams) == 0 && len(s.SNIRoutes) == 0 {
		v.add(f+".upstreams", "at least one upstream is required")
	}
	for i, u := range s.Upstreams {
		if !validHostPort(u, false) {
			v.add(fmt.Sprintf("%s.upstreams[%d]", f, i), "must be host:port")
		}
	}
	for i, r := range s.SNIRoutes {
		rf := fmt.Sprintf("%s.sniRoutes[%d]", f, i)
		if s.Protocol != "tcp" {
			v.add(rf, "server-name routing applies to tcp only")
		}
		if _, err := NormalizeDomain(r.ServerName); err != nil {
			v.add(rf+".serverName", "%v", err)
		}
		if len(r.Upstreams) == 0 {
			v.add(rf+".upstreams", "at least one upstream is required")
		}
		for j, u := range r.Upstreams {
			if !validHostPort(u, false) {
				v.add(fmt.Sprintf("%s.upstreams[%d]", rf, j), "must be host:port")
			}
		}
	}
	switch s.ProxyProtocol {
	case "", "v1", "v2":
	default:
		v.add(f+".proxyProtocol", "must be empty, v1 or v2")
	}
	if s.ProxyProtocol != "" && s.Protocol != "tcp" {
		v.add(f+".proxyProtocol", "PROXY protocol applies to tcp only")
	}
	if s.IdleTimeoutSec < 0 || s.IdleTimeoutSec > 86400 {
		v.add(f+".idleTimeoutSec", "must be between 0 and 86400")
	}
	if s.MaxConnections < 0 {
		v.add(f+".maxConnections", "must not be negative")
	}
	for i, c := range s.AllowCIDRs {
		if _, err := ParseCIDR(c); err != nil {
			v.add(fmt.Sprintf("%s.allowCidrs[%d]", f, i), "%v", err)
		}
	}
}

func validHostPort(s string, allowEmptyHost bool) bool {
	host, port, err := net.SplitHostPort(s)
	if err != nil {
		return false
	}
	if host == "" && !allowEmptyHost {
		return false
	}
	n := 0
	for _, c := range port {
		if c < '0' || c > '9' {
			return false
		}
		n = n*10 + int(c-'0')
		if n > 65535 {
			return false
		}
	}
	return port != "" && n > 0
}

var clientIPHeaderRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]{0,63}$`)

// CheckClientIPHeader says whether name can be the header that carries the visitor's address.
// Empty is allowed and means X-Forwarded-For.
func CheckClientIPHeader(name string) error {
	if name == "" {
		return nil
	}
	if !clientIPHeaderRe.MatchString(name) {
		return errors.New("must be a header name: letters, digits and '-', starting with a letter, at most 64 characters")
	}
	switch strings.ToLower(name) {
	case "host", "cookie", "authorization", "content-length", "content-type", "connection", "user-agent", "referer", "origin":
		return errors.New("this header has another meaning and cannot carry the visitor's address")
	}
	return nil
}

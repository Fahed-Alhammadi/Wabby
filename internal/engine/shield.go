package engine

import (
	"fmt"
	"math"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/config"
	"github.com/fahed-alhammadi/wabby/internal/control"
	"github.com/fahed-alhammadi/wabby/internal/door"
	"github.com/fahed-alhammadi/wabby/internal/rules"
)

// shieldRT is the security machinery built from one snapshot.
type shieldRT struct {
	e         *Engine
	profiles  map[string]*profileRT
	siteRules map[string]*rules.Set // custom rules of each website
	access    map[string]*accessRT
	aiBots    []string
	scanners  []string
	consoleID string // names the cookies of the console
}

type profileRT struct {
	cfg       *config.SecurityProfile
	waf       *wafRT
	resp      *respWAF // nil unless answers are checked
	botDeny   []string
	botAllow  []string
	countries map[string]bool
	custom    *rules.Set
}

// policyRT is the chain of checks one route runs before its handler.
type policyRT struct {
	s       *shieldRT
	siteID  string
	routeID string
	profile *profileRT
	access  *accessRT
	hook    bool // the deploy webhook: no bot rules, no firewall (see deployhook.go)
	// siteRules are the custom rules of the website; the profile's come after them.
	siteRules *rules.Set
}

func lowerAll(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s = strings.ToLower(strings.TrimSpace(s)); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func (e *Engine) buildShield(snap *config.Snapshot) (*shieldRT, error) {
	s := &shieldRT{e: e, profiles: map[string]*profileRT{}, siteRules: map[string]*rules.Set{}, access: map[string]*accessRT{},
		aiBots: lowerAll(snap.Global.BotLists.AICrawlers), scanners: lowerAll(snap.Global.BotLists.Scanners),
		consoleID: snap.Global.ConsoleID}
	for i := range snap.Profiles {
		pc := &snap.Profiles[i]
		p := &profileRT{cfg: pc, botDeny: lowerAll(pc.Bots.Deny), botAllow: lowerAll(pc.Bots.Allow)}
		if pc.Geo.Mode != "off" {
			p.countries = map[string]bool{}
			for _, c := range pc.Geo.Countries {
				p.countries[c] = true
			}
		}
		if pc.WAF.Mode != "off" {
			w, err := buildWAF(pc)
			if err != nil {
				return nil, fmt.Errorf("security profile %s: %v", pc.Name, err)
			}
			p.waf = w
		}
		if pc.Responses.Inspect == "detect" || pc.Responses.Inspect == "block" {
			w, err := buildRespWAF(pc)
			if err != nil {
				return nil, fmt.Errorf("security profile %s: %v", pc.Name, err)
			}
			p.resp = w
		}
		if len(pc.CustomRules) > 0 {
			set, err := rules.Compile(pc.CustomRules)
			if err != nil {
				return nil, fmt.Errorf("security profile %s: %v", pc.Name, err)
			}
			p.custom = set
		}
		s.profiles[pc.ID] = p
	}
	for i := range snap.Sites {
		sc := &snap.Sites[i]
		if len(sc.CustomRules) == 0 {
			continue
		}
		set, err := rules.Compile(sc.CustomRules)
		if err != nil {
			return nil, fmt.Errorf("website %s: %v", sc.Name, err)
		}
		s.siteRules[sc.ID] = set
	}
	page := newSignInRT(snap.Global.SignIn)
	for i := range snap.AccessPolicies {
		ac := &snap.AccessPolicies[i]
		s.access[ac.ID] = newAccessRT(ac, e, snap.Global.ConsoleID)
		s.access[ac.ID].page = page
	}
	return s, nil
}

func (s *shieldRT) close() {}

func (s *shieldRT) policyFor(site *config.Site, route *config.Route) *policyRT {
	p := &policyRT{s: s, siteID: site.ID, routeID: route.ID}
	pid := site.ProfileID
	if route.ProfileID != "" {
		pid = route.ProfileID
	}
	p.profile = s.profiles[pid]
	p.siteRules = s.siteRules[site.ID]
	aid := site.AccessPolicyID
	if route.AccessPolicyID != "" {
		aid = route.AccessPolicyID
	}
	if aid != "none" {
		p.access = s.access[aid]
	}
	return p
}

// emit raises a security event. Events that repeat for the same client are limited to one per
// 30 seconds so an attack cannot fill the log; the metrics still count every request.
func (p *policyRT) emit(r *http.Request, info *reqInfo, typ, action, severity, ruleID, msg string, dedupe bool) {
	e := p.s.e
	key := typ + "\x00" + info.ClientIP.String() + "\x00" + p.siteID
	if typ == "rule" { // each custom rule on its own, so one rule does not hide another
		key += "\x00" + ruleID
	}
	if dedupe && !e.eventGate.allow(key, 1.0/30, 1) {
		return
	}
	ip := info.ClientIP.String()
	if !info.ClientIP.IsValid() {
		ip = ""
	} else if e.logs.maskIPs.Load() {
		ip = maskIP(info.ClientIP)
	}
	e.events.add(control.Event{Type: typ, Action: action, Severity: severity, SiteID: p.siteID, RouteID: p.routeID,
		Host: info.Host, Path: r.URL.Path, Method: r.Method, RequestID: info.ID, ClientIP: ip, Country: info.Country,
		RuleID: ruleID, Message: msg})
}

// deny answers a blocked request and counts it toward an automatic ban.
func (p *policyRT) deny(w http.ResponseWriter, r *http.Request, info *reqInfo, shield string, code int, msg string) {
	info.Shield = shield
	if shield != "auth" {
		p.strike(r, info)
	}
	plainError(w, r, code, msg)
}

// strike counts a blocked request towards the automatic ban of the profile. An address with an
// allow rule is exempt from bans, so it does not collect one for later either.
func (p *policyRT) strike(r *http.Request, info *reqInfo) {
	if info.ipAllowed {
		return
	}
	if p.profile != nil && p.profile.cfg.AutoBan != nil && info.ClientIP.IsValid() {
		ab := p.profile.cfg.AutoBan
		if d := p.s.e.bans.offence(info.ClientIP, ab); d > 0 {
			p.emit(r, info, "ban", "block", "warning", "",
				fmt.Sprintf("Client banned for %d seconds after %d blocked requests", int64(d.Seconds()), ab.Threshold), false)
		}
	}
}

// check runs the chain. It returns false when it has already answered the request.
func (p *policyRT) check(w http.ResponseWriter, r *http.Request, info *reqInfo) bool {
	e := p.s.e
	ip := info.ClientIP
	if !info.PeerTrusted {
		r.Header.Del("X-Forwarded-User")
	}
	info.Country = e.geo.country(ip)

	// 1. Manual IP rules, then automatic bans and the CrowdSec list. An allow rule exempts the
	// client from the address-based checks below. It skips the firewall only when the rule says
	// so (skipFirewall), and never the sign-in.
	allowed := false
	profileID := ""
	if p.profile != nil {
		profileID = p.profile.cfg.Original()
	}
	verdict, trusted := e.ipRules.verdict(ip, p.siteID, profileID)
	switch verdict {
	case "deny":
		p.emit(r, info, "ip", "block", "notice", "", "Blocked by an IP rule", true)
		info.Shield = "ip"
		plainError(w, r, http.StatusForbidden, "")
		return false
	case "allow":
		allowed = true
		info.ipAllowed = true
	}
	if !allowed {
		if e.bans.banned(ip) {
			info.Shield = "ban"
			plainError(w, r, http.StatusForbidden, "")
			return false
		}
		if cs := e.crowdsec.Load(); cs != nil && cs.blocked(ip) {
			p.emit(r, info, "ip", "block", "notice", "crowdsec", "Blocked by a CrowdSec decision", true)
			info.Shield = "ip"
			plainError(w, r, http.StatusForbidden, "")
			return false
		}
	}

	// 2. Custom rules: the website's, then the profile's. An allow rule lets the request past
	// the country, bot, rate limit and firewall checks (never the sign-in). Not for an address
	// an IP rule trusts with "skip the firewall", nor for the deploy webhook.
	if !trusted && !p.hook {
		switch p.customRules(w, r, info) {
		case ruleAnswered:
			return false
		case ruleAllowed:
			allowed, trusted = true, true
		}
	}

	if prof := p.profile; prof != nil {
		// 2. Country.
		if g := prof.cfg.Geo; g.Mode != "off" && !allowed && e.geo.loaded() {
			blocked := false
			switch {
			case info.Country == "":
				blocked = g.Unknown == "deny"
			case g.Mode == "deny":
				blocked = prof.countries[info.Country]
			case g.Mode == "allow":
				blocked = !prof.countries[info.Country]
			}
			if blocked {
				p.emit(r, info, "geo", "block", "notice", info.Country, "Blocked by the country policy", true)
				p.deny(w, r, info, "geo", http.StatusForbidden, "")
				return false
			}
		}
		// 3. Bots, by User-Agent. This is a courtesy filter: the header is trivially forged.
		if b := prof.cfg.Bots; b.Mode != "off" && !allowed && !p.hook {
			if why := p.botMatch(r.UserAgent()); why != "" {
				if b.Mode == "block" {
					p.emit(r, info, "bot", "block", "notice", why, "Blocked by the bot policy: "+why, true)
					p.deny(w, r, info, "bot", http.StatusForbidden, "")
					return false
				}
				p.emit(r, info, "bot", "detect", "info", why, "Matched the bot policy: "+why, true)
			}
		}
		// 4. Rate limits and concurrent requests.
		if !allowed {
			if n := prof.cfg.MaxConnsPerIP; n > 0 && ip.IsValid() {
				if !e.perIP.acquire(ip, n) {
					p.emit(r, info, "ratelimit", "block", "notice", "concurrency", "Too many concurrent requests from one client", true)
					w.Header().Set("Retry-After", "1")
					p.deny(w, r, info, "ratelimit", http.StatusTooManyRequests, "")
					return false
				}
				info.done = append(info.done, func() { e.perIP.release(ip) })
			}
			for i := range prof.cfg.RateLimits {
				rl := &prof.cfg.RateLimits[i]
				if rl.PathPrefix != "" && !prefixMatch(r.URL.Path, rl.PathPrefix) {
					continue
				}
				if len(rl.Methods) > 0 && !contains(rl.Methods, r.Method) {
					continue
				}
				key := prof.cfg.ID + "\x00" + rl.ID + "\x00" + p.siteID
				switch rl.Key {
				case "ip":
					key += "\x00" + limitKeyIP(ip)
				case "ip_path":
					key += "\x00" + limitKeyIP(ip) + "\x00" + clip(r.URL.Path, 128)
				}
				rate := float64(rl.Requests) / float64(rl.WindowSec)
				burst := float64(rl.Burst)
				if burst <= 0 {
					burst = float64(rl.Requests)
				}
				ok, wait := e.limiter.take(key, rate, burst)
				if ok {
					continue
				}
				name := rl.Name
				if name == "" {
					name = rl.ID
				}
				if rl.Action == "log" {
					p.emit(r, info, "ratelimit", "detect", "info", rl.ID, "Rate limit exceeded (log only): "+name, true)
					continue
				}
				p.emit(r, info, "ratelimit", "block", "notice", rl.ID, "Rate limit exceeded: "+name, true)
				w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
				p.deny(w, r, info, "ratelimit", http.StatusTooManyRequests, "")
				return false
			}
		}
		// 5. Cross-origin preflight is answered here, before any sign-in is asked for.
		if c := prof.cfg.Headers.CORS; c != nil && !p.hook && r.Method == http.MethodOptions &&
			r.Header.Get("Origin") != "" && r.Header.Get("Access-Control-Request-Method") != "" {
			h := w.Header()
			if corsOrigin(c, r.Header.Get("Origin")) != "" {
				methods := c.AllowMethods
				if len(methods) == 0 {
					methods = []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"}
				}
				h.Set("Access-Control-Allow-Methods", strings.Join(methods, ", "))
				if len(c.AllowHeaders) > 0 {
					h.Set("Access-Control-Allow-Headers", strings.Join(c.AllowHeaders, ", "))
				} else if req := r.Header.Get("Access-Control-Request-Headers"); req != "" {
					h.Set("Access-Control-Allow-Headers", req)
				}
				if c.MaxAgeSec > 0 {
					h.Set("Access-Control-Max-Age", strconv.Itoa(c.MaxAgeSec))
				}
			}
			w.WriteHeader(http.StatusNoContent)
			return false
		}
	}

	// 6. Sign-in protection.
	for _, q := range info.also {
		// On a copy: what this check tells the app about the visitor is not for this route.
		if !q.access.check(w, withInfo(r.Clone(r.Context()), info), info, p) {
			return false
		}
	}
	if len(info.also) > 0 && (p.access == nil || p.access.cfg.Type != config.PolicySignIn) {
		dropSignInCookies(r)
	}
	if p.access != nil && !p.access.check(w, r, info, p) {
		return false
	}
	// Whoever got here had to say who they are, so the answer is for them only. The sign-in page
	// does this itself, because it also has paths that are open to everybody.
	asked := func(q *policyRT) bool { return q.access != nil && q.access.cfg.Type != config.PolicySignIn }
	if rec, ok := w.(*recorder); ok && (asked(p) || slices.ContainsFunc(info.also, asked)) {
		rec.before = append(rec.before, func(h http.Header, _ int) { keepPrivate(h) })
	}

	// 7. Web application firewall.
	if p.profile != nil && p.profile.waf != nil && !trusted && !p.hook {
		if !p.profile.waf.check(w, r, info, p) {
			return false
		}
	}
	return true
}

type ruleOutcome int

const (
	ruleNone ruleOutcome = iota
	ruleAllowed
	ruleAnswered
)

// apiTokenPrefix begins every API token of the console.
const apiTokenPrefix = "wby_"

// ruleRequest is what custom rules may see of a request. Operators write the rules and see how often each one
// matched, so a rule on a secret could find it out piece by piece: the sessions of the console and of the
// sign-in page, and what else signs somebody in there.
func (p *policyRT) ruleRequest(r *http.Request, info *reqInfo) *rules.Request {
	req := rules.FromHTTP(r, info.Host, info.ClientIP, info.Country)
	h := r.Header.Clone()
	req.Header = h
	dropConsoleCookies(h, p.s.consoleID)
	dropCookies(h, signInCookies, door.SignInCookie)
	// A website can lead to the console by a way that Wabby does not know.
	if info.toConsole || slices.ContainsFunc(h["Authorization"], func(v string) bool { return strings.Contains(v, apiTokenPrefix) }) {
		h.Del("Authorization")
	}
	if info.toConsole {
		h.Del("X-Csrf-Token")
	}
	if info.toConsole || signInReturn(r.URL.Path) {
		req.Query, req.URI = "", stripQuery(req.URI)
	}
	for i, ref := range h["Referer"] {
		if u, err := url.Parse(ref); info.toConsole || err != nil || signInReturn(u.Path) {
			h["Referer"][i] = stripQuery(ref)
		}
	}
	return req
}

// signInReturn says whether a path is where single sign-on of the console ends, however it is written.
func signInReturn(p string) bool { return strings.HasSuffix(path.Clean(p), door.SignInReturn) }

// customRules runs the website's custom rules, then the profile's. The first allow, block or
// redirect that matches ends them; a log rule records the match and goes on.
func (p *policyRT) customRules(w http.ResponseWriter, r *http.Request, info *reqInfo) ruleOutcome {
	var prof *rules.Set
	profileID := ""
	if p.profile != nil {
		prof, profileID = p.profile.custom, p.profile.cfg.Original()
	}
	if p.siteRules.Len() == 0 && prof.Len() == 0 {
		return ruleNone
	}
	e := p.s.e
	req := p.ruleRequest(r, info)
	out := ruleNone
	run := func(set *rules.Set, scope, owner string) {
		set.Each(req, e.lists, func(cr *config.CustomRule) bool {
			e.ruleHits.add(scope + ":" + owner + ":" + cr.ID)
			msg := "Custom rule: " + cr.Name
			switch cr.Action {
			case "log":
				p.emit(r, info, "rule", "detect", "info", cr.ID, msg, true)
				return false
			case "allow":
				p.emit(r, info, "rule", "allow", "info", cr.ID, msg, true)
				out = ruleAllowed
			case "redirect":
				p.emit(r, info, "rule", "redirect", "info", cr.ID, msg, true)
				code := cr.RedirectCode
				if code == 0 {
					code = http.StatusFound
				}
				info.Shield = "rule"
				w.Header().Set("Cache-Control", "no-store")
				http.Redirect(w, r, cr.RedirectTo, code)
				out = ruleAnswered
			default: // block
				p.emit(r, info, "rule", "block", "notice", cr.ID, msg, true)
				code := cr.Status
				if code == 0 {
					code = http.StatusForbidden
				}
				if code == 444 {
					// Close without an answer. The server treats this panic as "drop the
					// connection" (HTTP/1) or "reset the stream" (HTTP/2 and 3).
					info.Shield, info.closed = "rule", true
					p.strike(r, info)
					panic(http.ErrAbortHandler)
				}
				p.deny(w, r, info, "rule", code, "")
				out = ruleAnswered
			}
			return true
		})
	}
	run(p.siteRules, "site", p.siteID)
	if out == ruleNone {
		run(prof, "profile", profileID)
	}
	return out
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// botMatch returns the reason a User-Agent matches the policy, or "".
func (p *policyRT) botMatch(ua string) string {
	b := p.profile.cfg.Bots
	if ua == "" {
		if b.BlockEmptyUA {
			return "empty user agent"
		}
		return ""
	}
	low := strings.ToLower(ua)
	for _, a := range p.profile.botAllow {
		if strings.Contains(low, a) {
			return ""
		}
	}
	for _, d := range p.profile.botDeny {
		if strings.Contains(low, d) {
			return "custom rule " + d
		}
	}
	if b.BlockAICrawlers {
		for _, d := range p.s.aiBots {
			if strings.Contains(low, d) {
				return "AI crawler " + d
			}
		}
	}
	if b.BlockScanners {
		for _, d := range p.s.scanners {
			if strings.Contains(low, d) {
				return "scanner " + d
			}
		}
	}
	return ""
}

func corsOrigin(c *config.CORS, origin string) string {
	for _, o := range c.AllowOrigins {
		if o == "*" {
			if c.AllowCredentials {
				return ""
			}
			return "*"
		}
		if strings.EqualFold(o, origin) {
			return origin
		}
	}
	return ""
}

// headers adds the policy's response headers. Security headers are only added when the
// application did not set its own.
func (p *policyRT) headers(h http.Header, r *http.Request) {
	if p.profile == nil {
		return
	}
	hp := &p.profile.cfg.Headers
	setIfAbsent := func(name, val string) {
		if val != "" && h.Get(name) == "" {
			h.Set(name, val)
		}
	}
	if hp.ContentTypeOptions {
		setIfAbsent("X-Content-Type-Options", "nosniff")
	}
	setIfAbsent("Referrer-Policy", hp.ReferrerPolicy)
	setIfAbsent("X-Frame-Options", strings.ToUpper(hp.FrameOptions))
	setIfAbsent("Permissions-Policy", hp.PermissionsPolicy)
	if hp.CSP != "" && h.Get("Content-Security-Policy") == "" {
		if hp.CSPReportOnly {
			setIfAbsent("Content-Security-Policy-Report-Only", hp.CSP)
		} else {
			h.Set("Content-Security-Policy", hp.CSP)
		}
	}
	if c := hp.CORS; c != nil {
		if origin := r.Header.Get("Origin"); origin != "" {
			if allow := corsOrigin(c, origin); allow != "" {
				h.Set("Access-Control-Allow-Origin", allow)
				if allow != "*" {
					h.Add("Vary", "Origin")
					if c.AllowCredentials {
						h.Set("Access-Control-Allow-Credentials", "true")
					}
				}
			}
		}
	}
}

// limitKeyIP groups IPv6 clients by /64: one subscriber usually owns the whole range.
func limitKeyIP(ip netip.Addr) string {
	if ip.Is6() {
		if p, err := ip.Prefix(64); err == nil {
			return p.Addr().String()
		}
	}
	return ip.String()
}

// tokenLimiter is a set of token buckets with a hard bound on memory.
type tokenLimiter struct {
	shards [32]limiterShard
}

type limiterShard struct {
	mu sync.Mutex
	m  map[string]*bucket
}

type bucket struct {
	tokens float64
	last   time.Time
	rate   float64
	burst  float64
}

const limiterShardMax = 8192

func newTokenLimiter() *tokenLimiter {
	l := &tokenLimiter{}
	for i := range l.shards {
		l.shards[i].m = map[string]*bucket{}
	}
	return l
}

func (l *tokenLimiter) shard(key string) *limiterShard {
	h := uint32(2166136261)
	for i := 0; i < len(key); i++ {
		h = (h ^ uint32(key[i])) * 16777619
	}
	return &l.shards[h%uint32(len(l.shards))]
}

// take removes one token from the bucket for key. When the bucket is empty it reports how long
// until the next token.
func (l *tokenLimiter) take(key string, rate, burst float64) (bool, time.Duration) {
	now := time.Now()
	s := l.shard(key)
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.m[key]
	if b == nil {
		if len(s.m) >= limiterShardMax {
			// Drop buckets that have refilled; if the shard is still full, drop arbitrary ones.
			for k, v := range s.m {
				if v.tokens+now.Sub(v.last).Seconds()*v.rate >= v.burst {
					delete(s.m, k)
				}
			}
			for k := range s.m {
				if len(s.m) < limiterShardMax*9/10 {
					break
				}
				delete(s.m, k)
			}
		}
		b = &bucket{tokens: burst, last: now}
		s.m[key] = b
	}
	b.rate, b.burst = rate, burst
	b.tokens = math.Min(burst, b.tokens+now.Sub(b.last).Seconds()*rate)
	b.last = now
	if b.tokens >= 1 {
		b.tokens--
		return true, 0
	}
	return false, time.Duration((1 - b.tokens) / rate * float64(time.Second))
}

// refund gives back a token that take removed.
func (l *tokenLimiter) refund(key string) {
	s := l.shard(key)
	s.mu.Lock()
	defer s.mu.Unlock()
	if b := s.m[key]; b != nil {
		b.tokens = math.Min(b.burst, b.tokens+1)
	}
}

// allow is take without the wait time.
func (l *tokenLimiter) allow(key string, rate, burst float64) bool {
	ok, _ := l.take(key, rate, burst)
	return ok
}

// perIPCounter counts requests in progress per client.
type perIPCounter struct {
	mu sync.Mutex
	m  map[netip.Addr]int
}

func newPerIPCounter() *perIPCounter { return &perIPCounter{m: map[netip.Addr]int{}} }

func (c *perIPCounter) acquire(ip netip.Addr, max int) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m[ip] >= max {
		return false
	}
	c.m[ip]++
	return true
}

func (c *perIPCounter) release(ip netip.Addr) {
	c.mu.Lock()
	if c.m[ip] <= 1 {
		delete(c.m, ip)
	} else {
		c.m[ip]--
	}
	c.mu.Unlock()
}

// ipRuleStore holds the manual allow and deny rules pushed by the console.
type ipRuleStore struct {
	lists *listStore
	mu    sync.RWMutex
	rules []ipRule
	drops bool // some rule drops connections
}

type ipRule struct {
	prefix    netip.Prefix // zero for a list rule
	listID    string
	allow     bool
	skipWAF   bool
	drop      bool
	siteID    string
	profileID string
	expires   time.Time
}

func newIPRuleStore(lists *listStore) *ipRuleStore { return &ipRuleStore{lists: lists} }

func (s *ipRuleStore) set(rules []config.IPRule) error {
	out := make([]ipRule, 0, len(rules))
	drops := false
	for _, r := range rules {
		ir := ipRule{listID: r.ListID, allow: r.Action == "allow", skipWAF: r.Action == "allow" && r.SkipFirewall,
			siteID: r.SiteID, profileID: r.ProfileID}
		if r.ListID == "" {
			p, err := config.ParseCIDR(r.CIDR)
			if err != nil {
				return err
			}
			ir.prefix = p
		} else if r.CIDR != "" {
			return fmt.Errorf("IP rule %s: give a range or a list, not both", r.ID)
		}
		if r.Action != "allow" && r.Action != "deny" {
			return fmt.Errorf("IP rule %s: action must be allow or deny", r.ID)
		}
		ir.drop = r.Drop && !ir.allow && ir.siteID == "" && ir.profileID == ""
		drops = drops || ir.drop
		if r.ExpiresAt != nil {
			ir.expires = *r.ExpiresAt
		}
		out = append(out, ir)
	}
	s.mu.Lock()
	s.rules, s.drops = out, drops
	s.mu.Unlock()
	return nil
}

func (r *ipRule) scope() int {
	switch {
	case r.siteID != "":
		return 2
	case r.profileID != "":
		return 1
	}
	return 0
}

func (s *ipRuleStore) matches(r *ipRule, ip netip.Addr) bool {
	if r.listID != "" {
		return s.lists != nil && s.lists.ListContains(r.listID, ip)
	}
	return r.prefix.Contains(ip)
}

// verdict returns "allow", "deny" or "" for a client, and whether the winning allow rule also
// skips the firewall. Addresses and ranges typed into a rule come before lists:
//   - among ranges the narrowest wins; on a tie a rule for this website beats one for its
//     security profile, which beats one for every website; then deny beats allow.
//   - among lists a rule for this website beats one for its profile, which beats one for every
//     website; then allow beats deny (an allow list is short and chosen with care, a block
//     feed is long and catches shared addresses).
func (s *ipRuleStore) verdict(ip netip.Addr, siteID, profileID string) (string, bool) {
	if !ip.IsValid() {
		return "", false
	}
	now := time.Now()
	s.mu.RLock()
	defer s.mu.RUnlock()
	var best, bestList *ipRule
	for i := range s.rules {
		r := &s.rules[i]
		if r.siteID != "" && r.siteID != siteID || r.profileID != "" && r.profileID != profileID {
			continue
		}
		if !r.expires.IsZero() && now.After(r.expires) {
			continue
		}
		if r.listID != "" {
			if bestList != nil && (r.scope() < bestList.scope() || r.scope() == bestList.scope() && (bestList.allow || !r.allow)) {
				continue // cannot beat the list rule already found
			}
			if s.matches(r, ip) {
				bestList = r
			}
			continue
		}
		if !r.prefix.Contains(ip) {
			continue
		}
		switch {
		case best == nil, r.prefix.Bits() > best.prefix.Bits():
			best = r
		case r.prefix.Bits() == best.prefix.Bits():
			if r.scope() != best.scope() {
				if r.scope() > best.scope() {
					best = r
				}
			} else if !r.allow {
				best = r
			}
		}
	}
	if best == nil {
		best = bestList
	}
	switch {
	case best == nil:
		return "", false
	case best.allow:
		return "allow", best.skipWAF
	}
	return "deny", false
}

// dropped says whether a connection from ip is closed at once: a deny rule for every website
// with "drop" matches, and no allow rule of any scope does (that website could not be told
// apart before the request is read).
func (s *ipRuleStore) dropped(ip netip.Addr) bool {
	if !ip.IsValid() {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if !s.drops {
		return false
	}
	now := time.Now()
	hit := false
	for i := range s.rules {
		r := &s.rules[i]
		if !r.drop && !r.allow || !r.expires.IsZero() && now.After(r.expires) {
			continue
		}
		if s.matches(r, ip) {
			if r.allow {
				return false
			}
			hit = true
		}
	}
	return hit
}

// connDropped records a connection closed by a drop rule, at most once a minute per address.
func (e *Engine) connDropped(ip netip.Addr) {
	if !e.eventGate.allow("drop\x00"+ip.String(), 1.0/60, 1) {
		return
	}
	shown := ip.String()
	if e.logs.maskIPs.Load() {
		shown = maskIP(ip)
	}
	e.events.add(control.Event{Type: "ip", Action: "block", Severity: "notice", ClientIP: shown, RuleID: "drop",
		Message: "Connection dropped by an IP rule"})
}

func (e *Engine) controlExtra(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/bans", func(w http.ResponseWriter, r *http.Request) {
		bans := e.bans.list()
		for i := range bans {
			// Looked up now and not kept: a newer country database counts at once.
			if p, err := parseBan(bans[i].IP); err == nil {
				bans[i].Country = e.geo.country(p.Addr())
			}
		}
		writeJSON(w, 200, bans)
	})
	mux.HandleFunc("POST /v1/countries", func(w http.ResponseWriter, r *http.Request) {
		var ips []string
		if !readBody(w, r, &ips) {
			return
		}
		out := map[string]string{}
		for _, s := range ips[:min(len(ips), 1000)] {
			if ip, err := netip.ParseAddr(s); err == nil {
				if code := e.geo.country(ip); code != "" {
					out[s] = code
				}
			}
		}
		writeJSON(w, 200, out)
	})
	mux.HandleFunc("POST /v1/cache/purge", func(w http.ResponseWriter, r *http.Request) {
		var p control.CachePurge
		if !readBody(w, r, &p) {
			return
		}
		n := e.cache.purge(purgeMatch(p.SiteID, p.Host, p.Path))
		writeJSON(w, 200, map[string]int{"removed": n})
	})
	mux.HandleFunc("DELETE /v1/bans", func(w http.ResponseWriter, r *http.Request) {
		var b control.Ban
		if !readBody(w, r, &b) {
			return
		}
		p, err := parseBan(b.IP)
		if err != nil {
			writeJSON(w, http.StatusUnprocessableEntity, control.ErrorResponse{Error: "invalid address"})
			return
		}
		e.bans.unban(p.Addr())
		writeJSON(w, 200, map[string]bool{"ok": true})
	})
}

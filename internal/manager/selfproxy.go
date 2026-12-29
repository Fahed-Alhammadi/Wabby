package manager

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/config"
	"github.com/fahed-alhammadi/wabby/internal/door"
)

// consoleProfileSuffix marks the copy of a security profile made for a website that leads to
// this console.
const consoleProfileSuffix = "-console"

// exemptConsole prepares a configuration for the websites that lead to this console. It turns the firewall
// of their security profile off, and says which pools and websites may have the console's cookies.
//
// The console's own forms carry addresses, folder paths and rules, which the firewall reads as
// attacks: with a security profile on such a website nothing could be saved through it, not even
// the change that removes the profile. The console checks its own input, sign-in and origin, so
// the firewall adds little there. The rest of the profile (rate limits, bots, countries, automatic
// bans) stays, but not what forConsole takes out.
func (m *Manager) exemptConsole(s *config.Snapshot, d *Dump) {
	s.Global.ConsoleID = m.instance
	for _, p := range s.Pools {
		var away []string // servers of the console that are not on this machine
		// The cookies of the console go there only when no other server can get them.
		all := len(p.Upstreams) > 0
		for _, u := range p.Upstreams {
			switch {
			case m.isOwnPort(u.URL):
			case m.isConsoleAddress(u.URL):
				away = append(away, serverOf(u.URL))
			default:
				all = false
			}
		}
		if all {
			s.Global.ConsolePools = append(s.Global.ConsolePools, p.ID)
			s.Global.ConsoleAddresses = append(s.Global.ConsoleAddresses, away...)
		}
	}
	slices.Sort(s.Global.ConsoleAddresses)
	s.Global.ConsoleAddresses = slices.Compact(s.Global.ConsoleAddresses)
	w := m.waysOf(d, nil)
	for i := range s.Sites {
		site := &s.Sites[i]
		stored := w.sites[site.ID]
		if stored == nil || !w.opens(stored) {
			continue
		}
		s.Global.ConsoleSites = append(s.Global.ConsoleSites, site.ID)
		for j := range site.Routes {
			rt := &site.Routes[j]
			if w.leads(stored, rt) {
				copyProfile(s, &site.ProfileID, consoleProfileSuffix, " (console)", forConsole)
				copyProfile(s, &rt.ProfileID, consoleProfileSuffix, " (console)", forConsole)
			}
		}
	}
}

// ownPort is the console's own port on this machine.
func (m *Manager) ownPort() string {
	_, port, err := net.SplitHostPort(m.Addr())
	if err != nil {
		_, port, _ = net.SplitHostPort(m.opt.Addr)
	}
	return port
}

// isOwnPort says whether the address of a server is the console's own port on this machine.
func (m *Manager) isOwnPort(raw string) bool {
	port := m.ownPort()
	u, err := url.Parse(tidyServer(raw))
	if err != nil || port == "" || u.Scheme != "http" || u.Port() != port {
		return false
	}
	yes, known := isThisMachine(u.Hostname())
	if !known {
		m.poolsUnsure.Store(time.Now().Add(unsureFor).UnixNano()) // syncEngine asks again
	}
	return yes
}

// unsureFor is how long to wait before the name of a server is looked up again. After that the
// configuration is compiled once more: the pool may lead to this console.
const unsureFor = 10 * time.Second

// poolsDue says once that it is time for that.
func (m *Manager) poolsDue() bool {
	at := m.poolsUnsure.Load()
	return at != 0 && time.Now().UnixNano() >= at && m.poolsUnsure.CompareAndSwap(at, 0)
}

// ---- the console at an address outside this machine ----

// A website can lead to this console by a way that cannot be seen from here: through the port that the
// host publishes, http://host.docker.internal:8090, or through another proxy. The engine keeps the
// cookies of the console from every other server, so nobody could stay signed in there. Asking the
// server who it is proves nothing, because somebody else's could pass the question on to this
// console. But when an administrator signs in through it, it has seen how they do that and gets their
// session with the answer, whatever it is. So from then on it may have the cookies too, and only
// administrators can change the websites and pools that lead there.
//
// Behind the same server there can be other apps, which a proxy there chooses by the name. So an address
// counts only together with the name at which somebody signed in.

// consolePlace is such an address: the name of the website, and its server as scheme://host:port.
type consolePlace struct {
	Name   string `json:"name"`
	Server string `json:"server"`
}

const consolePlacesKey = "consolePlaces"

// tidyServer writes the port of a server's address in the usual way: 08090 is 8090.
func tidyServer(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	port := u.Port()
	short := strings.TrimLeft(port, "0")
	if short == "" || short == port {
		return raw
	}
	u.Host = strings.TrimSuffix(u.Host, port) + short
	return u.String()
}

// serverOf is host:port of a server's address, as the engine connects to it.
func serverOf(raw string) string {
	u, err := url.Parse(tidyServer(raw))
	if err != nil || u.Hostname() == "" {
		return ""
	}
	port := u.Port()
	if port == "" {
		if port = "80"; u.Scheme == "https" {
			port = "443"
		}
	}
	return net.JoinHostPort(u.Hostname(), port)
}

func addressOf(raw string) string {
	scheme, _, _ := strings.Cut(raw, "://")
	return strings.ToLower(scheme) + "://" + strings.ToLower(serverOf(raw))
}

// isConsoleAddress says whether an administrator signed in through this server, at whatever name.
func (m *Manager) isConsoleAddress(raw string) bool {
	return slices.ContainsFunc(*m.consolePlaces.Load(), func(p consolePlace) bool { return p.Server == addressOf(raw) })
}

// isConsoleAt says the same for the names of one website.
func (m *Manager) isConsoleAt(domains []string, raw string) bool {
	return slices.ContainsFunc(*m.consolePlaces.Load(), func(p consolePlace) bool { return p.Server == addressOf(raw) && hasName(domains, p.Name) })
}

func (m *Manager) setConsolePlaces(ctx context.Context, list []consolePlace) error {
	if err := m.saveSetting(ctx, m.db, consolePlacesKey, list); err != nil {
		return err
	}
	m.consolePlaces.Store(&list)
	return nil
}

// cookiesArrive makes sure that a browser in which somebody is about to be signed in can send the session
// back to this console. Without that every sign-in would end at the sign-in page again.
func (m *Manager) cookiesArrive(ctx context.Context, r *http.Request, u *User) error {
	word := r.Header.Get(door.LoopHeader)
	if word == "" || viaEngine(r) {
		return nil
	}
	if st, err := m.engine.Status(ctx); err != nil || st.Instance == "" || !constEq(st.Instance, word) {
		return nil // another Wabby in front of this one: it lets these cookies pass
	}
	m.publishMu.Lock()
	defer m.publishMu.Unlock()
	d, err := m.runningDump(ctx)
	if err != nil {
		return err
	}
	name := cookieHost(r)
	site, w := siteAt(d, name), m.waysOf(d, nil)
	var servers, fresh []string
	for _, rt := range site.Routes {
		if rt.Action.Proxy == nil || !routeHits(rt.Match, r.URL.Path) || w.pools[rt.Action.Proxy.PoolID] == nil {
			continue
		}
		for _, up := range w.pools[rt.Action.Proxy.PoolID].Upstreams {
			servers = append(servers, addressOf(up.URL))
			if !m.isOwnPort(up.URL) && !m.isConsoleAt([]string{name}, up.URL) {
				fresh = append(fresh, addressOf(up.URL))
			}
		}
	}
	slices.Sort(servers)
	servers = slices.Compact(servers)
	own := "http://127.0.0.1:" + m.ownPort() // known without a sign-in, whatever else the website does
	const other = " Until then, open the console on its own port, or with the command \"" + door.OpenCommand + "\" on the server."
	switch {
	case len(fresh) == 0:
		return nil
	case len(servers) > 1:
		return errForbidden("This website leads to the console and to other servers too, so nobody can stay signed in here. An administrator must give it a pool with %s as its only server, and publish."+other, own)
	case u.Role != roleAdmin:
		return errForbidden("This website leads to the console at %s, which Wabby does not know as its own yet. An administrator must change the server in its pool to %s and publish, or sign in here first."+other, fresh[0], own)
	}
	if why := m.notPlain(d, &site, w, fresh[0]); why != "" {
		return errForbidden("This website leads to the console at %s, but %s. Change the server in the pool of the website %s to %s and publish. If other people have the role Operator, look at the whole website first: before 1.6 they could change it, and what it does can use the console in your name."+other, fresh[0], why, site.Name, own)
	}
	old := *m.consolePlaces.Load()
	if err := m.setConsolePlaces(ctx, append(slices.Clone(old), consolePlace{name, fresh[0]})); err != nil {
		return err
	}
	if err := m.reapplyLocked(ctx); err != nil {
		m.setConsolePlaces(ctx, old) // so that the next try does it again
		m.log.Error("the engine could not be told how a website leads to the console", "server", fresh[0], "error", err.Error())
		return errUnavailable("Wabby could not finish the sign-in at this address. Try again in a moment.")
	}
	m.auditRaw(ctx, u.Username, u.ID, m.consoleIP(r), "auth.console", "console", "", name, "ok",
		"An administrator signed in at "+name+", which leads to this console through "+fresh[0]+". Only administrators can change that website and its pool from now on")
	return nil
}

// notPlain says what a website does besides leading to one server. Before an administrator signs in at it,
// nobody knows who set that up. Its security profiles do not matter: from this sign-in on they hold without
// what forConsole takes out, and the engine has that before the session is made.
func (m *Manager) notPlain(d *Dump, site *SiteRes, w *ways, server string) string {
	policies := []string{site.AccessPolicyID}
	if len(site.ResponseHeaders) > 0 {
		return "it adds headers to the answers"
	}
	if slices.ContainsFunc(site.CustomRules, func(r config.CustomRule) bool { return r.Action == "redirect" }) {
		return "one of its rules leads elsewhere"
	}
	for _, rt := range site.Routes {
		here := rt.Action.Type == config.ActionConsole
		if a := rt.Action.Proxy; rt.Action.Type == config.ActionProxy && a != nil && w.pools[a.PoolID] != nil {
			here = !slices.ContainsFunc(w.pools[a.PoolID].Upstreams, func(u config.Upstream) bool {
				return addressOf(u.URL) != server && !m.isOwnPort(u.URL)
			})
		}
		switch {
		case !here:
			return "its route " + rt.Match.Path + " leads elsewhere"
		case rt.RequestHeaders != nil || rt.ResponseHeaders != nil:
			return "its route " + rt.Match.Path + " changes headers"
		}
		policies = append(policies, rt.AccessPolicyID)
	}
	for _, r := range d.Resources[kindPolicy] {
		var p AccessPolicyRes
		if slices.Contains(policies, r.ID) && (json.Unmarshal(r.Data, &p) != nil || p.Type == "forward") {
			return "its access policy asks another server, which can show pages of its own here"
		}
	}
	return ""
}

// forgetConsolePlaces drops the addresses that a configuration does not use any more at their name:
// something else may stand there later.
func (m *Manager) forgetConsolePlaces(ctx context.Context, d *Dump) error {
	old := *m.consolePlaces.Load()
	if len(old) == 0 {
		return nil
	}
	w := m.waysOf(d, nil)
	list := slices.DeleteFunc(slices.Clone(old), func(p consolePlace) bool {
		for _, s := range w.sites {
			if hasName(s.Domains, p.Name) && slices.ContainsFunc(s.Routes, func(rt config.Route) bool {
				return slices.ContainsFunc(w.servers(&rt), func(u config.Upstream) bool { return addressOf(u.URL) == p.Server })
			}) {
				return false
			}
		}
		return true
	})
	if len(list) == len(old) {
		return nil
	}
	return m.setConsolePlaces(ctx, list)
}

// ---- which websites lead here ----

// ways finds the websites of a configuration that lead to this console or are its sign-in page, and the
// pools and access policies they use. Whoever can change one of these can put a page at a name of the
// console, and a page there can use the console in the name of whoever is signed in.
type ways struct {
	m     *Manager
	pools map[string]*config.Pool
	sites map[string]*SiteRes
	here  map[question]bool // the servers that were asked (ask), and whether they lead here
}

// question is whether a server, as scheme://host:port, leads to this console when it is asked for a name.
type question struct{ server, name string }

// waysOf reads a configuration. here has the answers to earlier questions, or is nil.
func (m *Manager) waysOf(d *Dump, here map[question]bool) *ways {
	w := &ways{m: m, pools: map[string]*config.Pool{}, sites: map[string]*SiteRes{}, here: here}
	for _, r := range d.Resources[kindPool] {
		p := &config.Pool{}
		json.Unmarshal(r.Data, p)
		w.pools[r.ID] = p
	}
	for _, r := range d.Resources[kindSite] {
		s := &SiteRes{}
		json.Unmarshal(r.Data, s)
		w.sites[r.ID] = s
	}
	return w
}

// servers are those a route passes requests on to.
func (w *ways) servers(rt *config.Route) []config.Upstream {
	if a := rt.Action.Proxy; a != nil && w.pools[a.PoolID] != nil {
		return w.pools[a.PoolID].Upstreams
	}
	return nil
}

// questionsFor are the names with which a route asks one of its servers.
func questionsFor(s *SiteRes, rt *config.Route, server string) (out []question) {
	at := addressOf(server)
	switch a := rt.Action.Proxy; a.HostPolicy {
	case "upstream":
		return []question{{at, serverOf(server)}}
	case "custom":
		return []question{{at, a.CustomHost}}
	}
	for _, name := range s.Domains {
		if rest, ok := strings.CutPrefix(name, "*."); ok {
			name = "wabby." + rest
		}
		out = append(out, question{at, name})
	}
	return out
}

// leads says whether a route of a website leads to this console.
func (w *ways) leads(s *SiteRes, rt *config.Route) bool {
	return rt.Action.Type == config.ActionConsole || slices.ContainsFunc(w.servers(rt), func(u config.Upstream) bool {
		return w.m.isOwnPort(u.URL) || w.m.isConsoleAt(s.Domains, u.URL) ||
			slices.ContainsFunc(questionsFor(s, rt, u.URL), func(q question) bool { return w.here[q] })
	})
}

// opens says whether a website leads to this console or is its sign-in page. Only an administrator may
// set that up: it puts the sign-in page on a public name.
func (w *ways) opens(s *SiteRes) bool {
	return slices.ContainsFunc(s.Routes, func(rt config.Route) bool { return rt.Action.Type == config.ActionSignIn || w.leads(s, &rt) })
}

// uses says whether a website has a pool or an access policy.
func (s *SiteRes) uses(kind, id string) bool {
	return kind == kindPolicy && s.AccessPolicyID == id || slices.ContainsFunc(s.Routes, func(rt config.Route) bool {
		return kind == kindPolicy && rt.AccessPolicyID == id || kind == kindPool && rt.Action.Proxy != nil && rt.Action.Proxy.PoolID == id
	})
}

// keeps says whether an object is only for administrators to change: a website that opens the console,
// or a pool or an access policy of one. A pool with the console in it counts also without a website.
func (w *ways) keeps(kind, id string) bool {
	switch kind {
	case kindSite:
		return w.sites[id] != nil && w.opens(w.sites[id])
	case kindPool, kindPolicy:
		for _, s := range w.sites {
			if s.uses(kind, id) && w.opens(s) {
				return true
			}
		}
		return kind == kindPool && w.pools[id] != nil && slices.ContainsFunc(w.pools[id].Upstreams, func(u config.Upstream) bool {
			return w.m.isOwnPort(u.URL) || w.m.isConsoleAddress(u.URL) || w.here[question{addressOf(u.URL), serverOf(u.URL)}]
		})
	}
	return false
}

// ask finds out which servers lead here, as far as keeps needs it for one object, or for all when kind
// is empty. It is for changes by somebody who is no administrator, who could otherwise prepare
// a website of the console before an administrator signs in there for the first time. A server that passes
// the question on without need keeps only its own pool to the administrators.
func (w *ways) ask(ctx context.Context, kind, id string) {
	want := map[question]*config.Pool{}
	add := func(p *config.Pool, u config.Upstream, qs ...question) {
		for _, q := range qs {
			if _, known := w.here[q]; !known && !w.m.isOwnPort(u.URL) && httpURL(u.URL) {
				want[q] = p
			}
		}
	}
	for sid, s := range w.sites {
		if kind != "" && !(kind == kindSite && sid == id) && !s.uses(kind, id) {
			continue
		}
		for _, rt := range s.Routes {
			for _, u := range w.servers(&rt) {
				add(w.pools[rt.Action.Proxy.PoolID], u, questionsFor(s, &rt, u.URL)...)
			}
		}
	}
	for pid, p := range w.pools {
		if kind == "" || kind == kindPool && pid == id {
			for _, u := range p.Upstreams {
				add(p, u, question{addressOf(u.URL), serverOf(u.URL)})
			}
		}
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	gate := make(chan struct{}, 256)
	for q, p := range want {
		wg.Add(1)
		gate <- struct{}{}
		go func() {
			defer func() { <-gate; wg.Done() }()
			yes := w.m.askServer(ctx, q, p)
			mu.Lock()
			w.here[q] = yes
			mu.Unlock()
		}()
	}
	wg.Wait()
}

// askHeader carries a word that only this console knows, so that it recognises its own question.
const askHeader = "X-Wabby-Is-It-You"

// askTimeout is long for a way that ends at this machine.
const askTimeout = 2 * time.Second

func (m *Manager) askServer(ctx context.Context, q question, p *config.Pool) bool {
	ctx, cancel := context.WithTimeout(ctx, askTimeout)
	defer cancel()
	word, came := randomToken(32), &atomic.Bool{}
	m.asking.Store(word, came)
	defer m.asking.Delete(word)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, q.server+"/api/healthz", nil)
	if err != nil {
		return false
	}
	req.Host = q.name
	req.Header.Set(askHeader, word)
	req.Header.Set("User-Agent", "Wabby")
	tc := &tls.Config{InsecureSkipVerify: true} // nothing but the word is sent, and it is worth nothing to others
	if p.TLS != nil {
		tc.ServerName = p.TLS.ServerName
	}
	tr := &http.Transport{TLSClientConfig: tc, DisableKeepAlives: true, MaxResponseHeaderBytes: 64 << 10}
	defer tr.CloseIdleConnections()
	resp, err := tr.RoundTrip(req) // follows no redirect
	if err != nil {
		// One that led here before does so until it is known better.
		return came.Load() || m.isConsoleAddress(q.server)
	}
	resp.Body.Close()
	return came.Load()
}

// wasAsked answers a question of askServer. It says nothing else, so it holds for every way in.
func (m *Manager) wasAsked(w http.ResponseWriter, r *http.Request) bool {
	came, ok := m.asking.Load(r.Header.Get(askHeader))
	if !ok {
		return false
	}
	came.(*atomic.Bool).Store(true)
	w.WriteHeader(http.StatusNoContent)
	return true
}

// forConsole takes out of a security profile what does not belong in front of the console: the firewall
// (see exemptConsole), and what an operator, who can change profiles, could use against whoever is signed
// in: redirects, and headers such as those that let another website read the answers. The console
// sends its own headers.
func forConsole(p *config.SecurityProfile) bool {
	rules, firewall := withoutRedirects(p.CustomRules), p.WAF.Mode != "off" && p.WAF.Mode != ""
	if !firewall && len(rules) == len(p.CustomRules) && p.Headers == (config.HeaderPolicy{}) {
		return false
	}
	if firewall {
		p.WAF.Mode = "off"
	}
	p.CustomRules, p.Headers = rules, config.HeaderPolicy{}
	return true
}

func withoutRedirects(rules []config.CustomRule) []config.CustomRule {
	return slices.DeleteFunc(slices.Clone(rules), func(r config.CustomRule) bool { return r.Action == "redirect" })
}

// copyProfile puts a changed copy of a security profile in its place. change says whether there
// is anything to change.
func copyProfile(s *config.Snapshot, id *string, suffix, name string, change func(*config.SecurityProfile) bool) {
	if *id == "" || strings.HasSuffix(*id, suffix) {
		return
	}
	i := slices.IndexFunc(s.Profiles, func(p config.SecurityProfile) bool { return p.ID == *id })
	if i < 0 {
		return
	}
	p := s.Profiles[i]
	if !change(&p) {
		return
	}
	p.Base, p.ID, p.Name = p.ID, p.ID+suffix, p.Name+name
	if !slices.ContainsFunc(s.Profiles, func(q config.SecurityProfile) bool { return q.ID == p.ID }) {
		s.Profiles = append(s.Profiles, p)
	}
	*id = p.ID
}

// protectSignInPage takes out of the security profile of the sign-in page what could lead
// visitors elsewhere or weaken the page's own rules: redirects and browser headers. An operator
// can change profiles, and the same profile is used by other websites.
func protectSignInPage(s *config.Snapshot) {
	clean := func(p *config.SecurityProfile) bool {
		p.Headers, p.CustomRules = config.HeaderPolicy{}, withoutRedirects(p.CustomRules)
		p.WAF.Mode = "off" // see exemptConsole
		return true
	}
	for i := range s.Sites {
		site := &s.Sites[i]
		if !slices.ContainsFunc(site.Routes, func(r config.Route) bool { return r.Action.Type == config.ActionSignIn }) {
			continue
		}
		site.CustomRules = withoutRedirects(site.CustomRules)
		copyProfile(s, &site.ProfileID, "-page", " (sign-in page)", clean)
		for j := range site.Routes {
			copyProfile(s, &site.Routes[j].ProfileID, "-page", " (sign-in page)", clean)
		}
	}
}

// withoutFirewall names the websites for which exemptConsole turned the firewall off.
func withoutFirewall(s *config.Snapshot) []string {
	var out []string
	for _, site := range s.Sites {
		if base, ok := strings.CutSuffix(site.ProfileID, consoleProfileSuffix); ok && slices.ContainsFunc(s.Profiles, func(p config.SecurityProfile) bool {
			return p.ID == base && p.WAF.Mode != "off" && p.WAF.Mode != ""
		}) {
			out = append(out, site.Name)
		}
	}
	return out
}

var selfHosts = struct {
	sync.Mutex
	at     map[string]time.Time
	failed map[string]time.Time
	yes    map[string]bool
}{at: map[string]time.Time{}, failed: map[string]time.Time{}, yes: map[string]bool{}}

var lookupHost = net.DefaultResolver.LookupIPAddr // changed only by a test

// isThisMachine says whether a host name or address in an upstream means the machine (or
// container) the console runs in: loopback, one of its own addresses, its host name, or a name
// that resolves to one of those (the container's name in a Docker network). known is false when the
// name could not be looked up; then it is what it was the last time.
func isThisMachine(host string) (yes, known bool) {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "" {
		return false, true
	}
	if host == "localhost" {
		return true, true
	}
	if ip := net.ParseIP(host); ip != nil {
		return isOwnIP(ip), true
	}
	if hn, err := os.Hostname(); err == nil && strings.EqualFold(hn, host) {
		return true, true
	}
	selfHosts.Lock()
	defer selfHosts.Unlock()
	if t, ok := selfHosts.at[host]; ok && time.Since(t) < time.Minute {
		return selfHosts.yes[host], true
	}
	if time.Since(selfHosts.failed[host]) < unsureFor/2 {
		return selfHosts.yes[host], false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	addrs, err := lookupHost(ctx, host)
	if err != nil {
		selfHosts.failed[host] = time.Now()
		return selfHosts.yes[host], false
	}
	yes = slices.ContainsFunc(addrs, func(a net.IPAddr) bool { return isOwnIP(a.IP) })
	selfHosts.at[host], selfHosts.yes[host] = time.Now(), yes
	return yes, true
}

func isOwnIP(ip net.IP) bool {
	a, ok := netip.AddrFromSlice(ip)
	return ok && door.IsThisMachine(a)
}

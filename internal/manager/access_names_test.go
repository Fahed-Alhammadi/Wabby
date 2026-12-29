package manager

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/door"
)

// secondName gives the console another name, signs an administrator in there, and takes the first one away.
func (r *rig) secondName(first string) {
	r.t.Helper()
	r.create("sites", consoleSite("Second", "second.test"))
	r.publish()
	r.nameWorks("second.test")
	r.visit("https://second.test").login()
	r.call("DELETE", "/sites/"+first, nil, nil)
	r.publish()
}

// Browsers go on to send the session of the console to a name that led there before. Whoever publishes a
// website at that name must not become an administrator by it.
func TestASessionIsNotForAFormerName(t *testing.T) {
	r := newRig(t)
	r.login()
	op := r.operator()
	first := r.withConsoleSite()
	admin := r.visit(consoleName)
	admin.login()
	session := ""
	for _, c := range admin.client.Jar.Cookies(mustURL(consoleName)) {
		if c.Name == r.m.sessionCookie() {
			session = c.Value
		}
	}
	who := func(base string) int {
		code, _, _ := r.visit(base).do("GET", "/auth/me", nil, "Cookie", r.m.sessionCookie()+"="+session)
		return code
	}
	if who(consoleName) != 200 {
		t.Fatal("the session does not work where it was made")
	}
	if got := who(atIP); got == 200 {
		t.Error("the session works at another address")
	}
	r.secondName(first)
	r.wantMode(door.ModeClosed)
	if got := who("https://second.test"); got == 200 {
		t.Error("the session works at another name")
	}
	var n int
	r.m.db.QueryRow("SELECT COUNT(*) FROM sessions WHERE host = 'console.test'").Scan(&n)
	if n != 0 {
		t.Errorf("%d sessions of the former name are left", n)
	}
	if r.m.db.QueryRow("SELECT COUNT(*) FROM sessions WHERE host IN ('second.test', '127.0.0.1')").Scan(&n); n < 3 {
		t.Errorf("only %d other sessions are left", n)
	}

	// The name stays special, also for a wildcard, a redirect, an import and a website that is off at first.
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, r.Header["Cookie"]) }))
	defer app.Close()
	pool := r.create("pools", poolFor("app", app.URL))
	for _, name := range []string{"console.test", "Console.Test.", "second.test"} {
		if msg := op.fail(403, "POST", "/sites", map[string]any{"data": proxySite("App", name, pool)}); !strings.Contains(msg, "administrator") {
			t.Errorf("%s: %s", name, msg)
		}
	}
	redirect := map[string]any{"name": "Away", "enabled": true, "domains": []string{"console.test"}, "to": "https://example.com", "code": 302}
	op.fail(403, "POST", "/redirects", map[string]any{"data": redirect})
	off := proxySite("App", "console.test", pool)
	off["enabled"] = false
	id := op.create("sites", off)
	off["enabled"] = true
	op.fail(403, "PUT", "/sites/"+id, map[string]any{"data": off})
	op.call("DELETE", "/sites/"+id, nil, nil)
	op.call("POST", "/sites", map[string]any{"data": proxySite("Other", "app.example.test", pool)}, nil)
	var export map[string]any
	op.call("GET", "/config/export", nil, &export)
	res := export["config"].(map[string]any)["resources"].(map[string]any)
	res["site"] = append(res["site"].([]any), map[string]any{"id": "smuggled", "name": "App", "data": proxySite("App", "console.test", pool)})
	op.fail(403, "POST", "/config/import", export)

	// An administrator may give the name away. The app then sees no cookie of the console.
	r.create("sites", proxySite("App", "console.test", pool))
	op.publish()
	resp, body := r.edge("GET", "http://console.test/", "Cookie", "a=1; "+r.m.sessionCookie()+"="+session)
	if resp.StatusCode != 200 || body != "[a=1]" {
		t.Errorf("the app sees %d %s", resp.StatusCode, body)
	}
}

// An exact name beside a wildcard of the console wins over it.
func TestAWildcardOfTheConsoleIsKept(t *testing.T) {
	r := newRig(t)
	r.login()
	op := r.operator()
	r.create("sites", consoleSite("Console", "*.lab.example"))
	r.publish()
	op.fail(403, "POST", "/sites", map[string]any{"data": staticSite("App", "console.lab.example")})
	op.call("POST", "/sites", map[string]any{"data": staticSite("App", "lab.example")}, nil)
	// At a name that the console had, a wildcard would answer.
	if err := r.m.rememberConsoleNames(t.Context(), "wabby.old.example"); err != nil {
		t.Fatal(err)
	}
	op.fail(403, "POST", "/sites", map[string]any{"data": staticSite("Wild", "*.old.example")})
	op.call("POST", "/sites", map[string]any{"data": staticSite("Wild", "*.new.example")}, nil)
	r.create("sites", staticSite("Mine", "app.lab.example"))
	op.publish()
}

// The console behind a proxy website to its own port worked before 1.6 and goes on to do so.
func TestAProxyToTheConsolesOwnPortKeepsItsCookies(t *testing.T) {
	r := newRig(t)
	r.login()
	other := httptest.NewServer(http.NotFoundHandler())
	defer other.Close()
	r.create("sites", proxySite("Console", "old.test", r.create("pools", poolFor("console", r.base))))
	mixed := r.create("pools", poolFor("mixed", r.base, other.URL))
	r.create("sites", proxySite("Mixed", "mixed.test", mixed))
	r.publish()
	v := r.visit("http://old.test")
	v.login()
	v.call("GET", "/settings", nil, nil)
	d, _ := r.m.runningDump(t.Context())
	snap, err := r.m.compile(d, "x")
	if err != nil || len(snap.Global.ConsolePools) != 1 || slices.Contains(snap.Global.ConsolePools, mixed) {
		t.Errorf("pools of the console: %v %v", snap.Global.ConsolePools, err)
	}

	// After an update the engine has the configuration as the version before saved it.
	rev, _ := r.m.activeRevision(t.Context())
	snap, _ = r.m.compile(d, rev.Name)
	snap.Global.ConsolePools = nil
	r.stopConsole()
	if _, err := r.eng.Apply(snap, ""); err != nil {
		t.Fatal(err)
	}
	r.opt.Addr = strings.TrimPrefix(r.base, "http://") // the pool leads to this port
	r.startConsole()
	waitFor(t, "the engine to hear of the pools", func() bool {
		b, _ := os.ReadFile(filepath.Join(r.dir, "state", "snapshot.json"))
		return strings.Contains(string(b), "consolePools")
	})
}

func TestLeastConnections(t *testing.T) {
	r := newRig(t)
	r.login()
	var eng struct{ Settings map[string]any }
	set := func(n int) int {
		r.call("GET", "/settings/engine", nil, &eng)
		eng.Settings["maxConnections"] = n
		code, _, _ := r.do("PUT", "/settings/engine", eng.Settings)
		return code
	}
	for n, want := range map[int]int{1: 422, 99: 422, 100: 200, 0: 200} {
		if got := set(n); got/100 != want/100 {
			t.Errorf("%d: %d, want %d", n, got, want)
		}
	}
	for _, c := range []struct{ n, old, errs int }{{5, 5, 0}, {5, 0, 1}, {6, 5, 1}} { // one from before may stay
		if got := len(fewConnections(c.n, c.old)); got != c.errs {
			t.Errorf("%+v: %d", c, got)
		}
	}
	var export map[string]any
	r.call("GET", "/config/export", nil, &export)
	export["config"].(map[string]any)["engine"].(map[string]any)["maxConnections"] = 5
	r.fail(422, "POST", "/config/import", export)
}

func (r *rig) rulesOf(site string) (list []string) {
	r.t.Helper()
	var rules []struct{ Data IPRuleRes }
	r.call("GET", "/ip-rules", nil, &rules)
	for _, x := range rules {
		if x.Data.SiteID == site {
			list = append(list, x.Data.CIDR+" "+x.Data.Action)
		}
	}
	slices.Sort(list)
	return list
}

// IP rules act at once, a deletion only when it is published. Until then the website stays protected.
func TestRulesOfADeletedWebsiteHoldUntilItIsGone(t *testing.T) {
	r := newRig(t)
	r.login()
	id := r.withConsoleSite()
	rule := map[string]any{"cidr": "127.0.0.0/8", "action": "deny", "siteId": id}
	ruleID := r.create("ip-rules", rule)
	r.synced()
	refused := func(what string) {
		t.Helper()
		r.synced()
		if resp, _ := r.edge("GET", consoleName+"/api/healthz"); resp.StatusCode != 403 {
			t.Errorf("%s: %d, want 403", what, resp.StatusCode)
		}
	}
	refused("before")
	r.call("DELETE", "/sites/"+id, nil, nil)
	refused("deleted in the draft")
	rule["reason"] = "still needed"
	r.call("PUT", "/ip-rules/"+ruleID, map[string]any{"data": rule}, nil)
	r.call("POST", "/config/discard", nil, nil)
	refused("after the draft was discarded")
	r.call("DELETE", "/sites/"+id, nil, nil)
	r.publish()
	if left := r.rulesOf(id); len(left) != 0 {
		t.Errorf("left after publishing: %v", left)
	}
	draft := r.create("sites", staticSite("Never", "never.test"))
	r.create("ip-rules", map[string]any{"cidr": "192.0.2.1", "action": "deny", "siteId": draft})
	r.call("DELETE", "/sites/"+draft, nil, nil)
	if left := r.rulesOf(draft); len(left) != 0 {
		t.Errorf("left of a website that never ran: %v", left)
	}
}

// A new name for the console is a second website. It comes with the IP rules of the first one or not at all.
func TestAWebsiteIsSavedWithTheRulesOfAnother(t *testing.T) {
	r := newRig(t)
	r.login()
	first := r.create("sites", consoleSite("Console", "console.test"))
	for _, cidr := range []string{"192.0.2.0/24", "198.51.100.0/24"} {
		r.create("ip-rules", map[string]any{"cidr": cidr, "action": "deny", "siteId": first})
	}
	r.create("ip-rules", map[string]any{"cidr": "203.0.113.0/24", "action": "allow", "siteId": first, "expiresAt": time.Now().Add(time.Hour)})
	r.m.db.Exec(`UPDATE resources SET data = json_set(data, '$.expiresAt', '2020-01-01T00:00:00Z') WHERE kind = 'ipRule' AND name LIKE '203.%'`)
	r.fail(422, "POST", "/sites", map[string]any{"data": consoleSite("Second", "second.test"), "copyRulesFrom": "nobody"})
	var out Resource
	r.call("POST", "/sites", map[string]any{"data": consoleSite("Second", "second.test"), "copyRulesFrom": first}, &out)
	want := []string{"192.0.2.0/24 deny", "198.51.100.0/24 deny"}
	if got := r.rulesOf(out.ID); !slices.Equal(got, want) {
		t.Errorf("copied: %v, want %v", got, want)
	}
	// Another try completes what is missing.
	r.m.db.Exec("DELETE FROM resources WHERE kind = 'ipRule' AND name = ?", "192.0.2.0/24 deny "+out.ID)
	r.call("PUT", "/sites/"+out.ID, map[string]any{"data": consoleSite("Second", "second.test"), "copyRulesFrom": first}, nil)
	if got := r.rulesOf(out.ID); !slices.Equal(got, want) {
		t.Errorf("completed: %v, want %v", got, want)
	}
	if got := r.rulesOf(first); len(got) != 2 && len(got) != 3 {
		t.Errorf("of the first one: %v", got)
	}
}

// When the good certificate ends and one that browsers refuse takes its place, nobody does anything here.
func TestAddressOpensWhenTheGoodCertificateEnds(t *testing.T) {
	const name = "console.lab.test"
	old := accessEvery
	accessEvery = time.Second
	r := newRig(t)
	t.Cleanup(func() { accessEvery = old })
	r.login()
	site := consoleSite("Console", name)
	site["certMode"] = "manual"
	r.create("sites", site)
	r.publish()
	r.call("POST", "/certificates/import", ownCert(t, name, time.Now().Add(8*time.Second)), nil)
	r.synced()
	r.visit("https://" + name).login()
	r.call("POST", "/certificates/request", map[string]any{"source": "internal", "domains": []string{"*.lab.test"}}, nil)
	r.synced()
	r.wantMode(door.ModeClosed)
	if got := r.shown(name); got != "Own" {
		t.Fatalf("%s is shown", got)
	}
	r.wantMode(door.ModeClosed)
	waitFor(t, "the IP address to open", func() bool { return r.state().Mode == door.ModeSetup })
	r.atAddress(200)
}

// On an installation from before 1.6 the warning asks only whether the name leads to the console.
func TestWarningOfAnExistingInstallAfterANewCertificate(t *testing.T) {
	r := newRig(t)
	r.login()
	id := r.withConsoleSite()
	r.visit(consoleName).login()
	a := r.state()
	a.Mode = door.ModeOff
	r.setState(a)
	r.call("POST", "/certificates/import", ownCert(t, "console.test", time.Now().AddDate(1, 0, 0)), nil)
	r.synced()
	if w := r.warnings("draft"); w != "" {
		t.Errorf("a warning without a change: %s", w)
	}
	r.call("DELETE", "/sites/"+id, nil, nil)
	if w := r.warnings("draft"); !contains(w, consoleName, door.OpenCommand) {
		t.Errorf("the warning is %q", w)
	}
}

// Wabby's own certificate makes room when the website is set to one that was imported, also when that ends sooner.
func TestAnImportedCertificateTakesOver(t *testing.T) {
	r := newRig(t)
	r.login()
	id := r.withConsoleSite()
	r.call("POST", "/certificates/import", ownCert(t, "console.test", time.Now().AddDate(0, 0, 20)), nil)
	r.synced()
	if got := r.shown("console.test"); got == "Own" {
		t.Fatal("it is shown before the website uses it")
	}
	site := consoleSite("Console", "console.test")
	site["certMode"] = "manual"
	r.call("PUT", "/sites/"+id, map[string]any{"data": site}, nil)
	r.publish()
	r.m.certificateTick(t.Context()) // it lets go of its own certificate
	r.synced()
	waitFor(t, "the imported certificate", func() bool { return r.shown("console.test") == "Own" })
	var a addressResult
	if r.call("POST", "/console-access/test", map[string]string{"name": "console.test"}, &a); !strings.Contains(fmt.Sprint(a), "does not know who issued it") {
		t.Errorf("the test speaks about another certificate: %+v", a)
	}
}

// sentTo is a request that the engine passed on for a peer.
func sentTo(r *rig, peer string, hdr ...string) *ctx {
	h := http.Header{}
	for i := 0; i+1 < len(hdr); i += 2 {
		h.Set(hdr[i], hdr[i+1])
	}
	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("X-Wabby-Sent", mustJSON(door.ReadSender(netip.MustParseAddr(peer), h)))
	return &ctx{m: r.m, r: req.WithContext(context.WithValue(req.Context(), viaEngineKey{}, true))}
}

// A proxy that nobody entered as trusted looks like the visitor. Its own address must not open the console
// for everybody behind it.
func TestAProxyThatIsNotEntered(t *testing.T) {
	r := networkRig(t)
	for _, hdr := range [][]string{{"X-Forwarded-For", "10.201.3.50"}, {"X-Real-IP", "10.201.3.50"}, {"Forwarded", "for=10.201.3.50"}, {"Via", "1.1 proxy"}} {
		c := sentTo(r, "172.29.0.21", hdr...)
		if ae := c.checkOpeners([]string{"172.29.0.0/24"}, nil); ae == nil || !contains(ae.Fields[0].Message, "172.29.0.21", "not entered as a trusted proxy") {
			t.Errorf("%v: saved, or for another reason: %v", hdr, ae)
		}
	}
	if ae := sentTo(r, "172.29.0.21").checkOpeners([]string{"172.29.0.0/24"}, nil); ae != nil {
		t.Errorf("without a proxy: %v", ae)
	}
	// A list that was saved over another way in does not let its visitors in either.
	r.setState(door.Access{Mode: door.ModeSetup, KeepOpen: true, Networks: []string{"172.29.0.0/24", "192.0.2.0/24"}, Proxies: []door.ProxyRanges{{Ranges: []string{"127.0.0.1/32"}}}})
	if why := r.m.refuses(sentTo(r, "172.29.0.21", "X-Forwarded-For", "10.201.3.50").r); !strings.Contains(why, "not entered as a trusted proxy") {
		t.Errorf("a stranger behind it: %q", why)
	}
	if why := r.m.refuses(sentTo(r, "172.29.0.30").r); why != "" {
		t.Errorf("somebody in the network: %s", why)
	}
	// The same for one behind a trusted proxy.
	for ip, want := range map[string]int{"192.0.2.10": 200, "203.0.113.5, 192.0.2.10": 403} {
		for _, base := range []string{consoleName, atIP} {
			if code, raw, _ := r.from(ip, base).do("GET", "/system/state", nil); code != want {
				t.Errorf("%s at %s: %d %s", ip, base, code, raw)
			}
		}
	}
}

// A range of private addresses also has machines that are no proxy, and Docker's gateways: strangers
// arrive from those too, also at a proxy in another network.
func TestARangeOfLocalProxiesIsRefused(t *testing.T) {
	wide, _ := parseProxies([]door.ProxyRanges{{Ranges: []string{"172.16.0.0/12"}}})
	single, _ := parseProxies([]door.ProxyRanges{{Ranges: []string{"172.29.0.21/32"}}})
	forged := http.Header{"X-Forwarded-For": {"10.201.3.50, 172.30.0.1"}}
	for _, c := range []struct {
		ps   proxySets
		peer string
		h    http.Header
		want string
	}{{wide, "172.29.0.21", forged, ""}, {single, "172.29.0.21", forged, "172.30.0.1"}, {wide, "172.29.0.66", http.Header{"X-Forwarded-For": {"10.201.3.50"}}, ""},
		{wide, "172.29.0.66", http.Header{}, ""}, {single, "172.29.0.21", http.Header{"X-Forwarded-For": {"10.201.3.50"}}, "10.201.3.50"}} {
		at, known := c.ps.visitor(door.ReadSender(netip.MustParseAddr(c.peer), c.h))
		if known != (c.want != "") || known && at.String() != c.want {
			t.Errorf("%v from %s with %v: %v %v, want %q", c.ps, c.peer, c.h, at, known, c.want)
		}
	}

	r := networkRig(t)
	var eng struct{ Settings map[string]any }
	for _, c := range []string{"172.16.0.0/12", "172.0.0.0/8", "192.168.0.0/31", "fd00::/64", "127.0.0.0/8"} {
		r.call("GET", "/settings/engine", nil, &eng)
		eng.Settings["trustedProxies"] = []string{"127.0.0.1/32", c}
		r.call("PUT", "/settings/engine", eng.Settings, nil)
		r.publish()
		v := r.from("192.0.2.10", consoleName).signedIn()
		if msg := v.fail(422, "PUT", "/console-access", map[string]any{"networks": []string{"192.0.2.0/24"}, "proxyOnServer": true}); !contains(msg, c, "single address", "came through 127.0.0.1") {
			t.Errorf("%s: %s", c, msg)
		}
		var a struct{ AddressProblem, ThroughProxy string }
		if v.call("GET", "/console-access", nil, &a); !strings.Contains(a.AddressProblem, "single address") || a.ThroughProxy != "127.0.0.1" {
			t.Errorf("%s: %+v", c, a)
		}
	}
	var a struct{ ThroughProxy string }
	if r.call("GET", "/console-access", nil, &a); a.ThroughProxy != "" {
		t.Errorf("on the console's own port: %+v", a)
	}
	if localRange(netip.MustParsePrefix("2400:cb00::/32")) || localRange(netip.MustParsePrefix("172.18.0.2/32")) {
		t.Error("a CDN or a single address is refused")
	}
}

func mustURL(s string) *url.URL {
	u, err := url.Parse(s)
	if err != nil {
		panic(err)
	}
	return u
}

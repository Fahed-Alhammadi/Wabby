package engine

import (
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/config"
)

// The test client always connects from 127.0.0.1. Requests that should come from somewhere else
// go through 127.0.0.1 as a trusted proxy and name the visitor in X-Forwarded-For.
func trustLocal(s *config.Snapshot) { s.Global.TrustedProxies = []string{"127.0.0.1"} }

func TestIPRulesWithLists(t *testing.T) {
	te := newTestEngine(t)
	up := echoUpstream(t)
	prof := profile("p1", "off")
	te.apply(shieldSnapshot(te, up.URL, prof, trustLocal))
	if err := te.lists.put("feed", []byte("# a block feed\n198.51.100.0/24\n2001:db8:bad::/48\n")); err != nil {
		t.Fatal(err)
	}
	te.lists.put("good", []byte("198.51.100.7\n"))
	from := func(ip string) int {
		resp, _ := te.get("http://s.test/", "X-Forwarded-For", ip)
		return resp.StatusCode
	}

	te.SetIPRules([]config.IPRule{{ID: "feed", ListID: "feed", Action: "deny"}})
	if from("198.51.100.20") != 403 || from("2001:db8:bad::1") != 403 || from("203.0.113.1") != 200 {
		t.Fatal("a deny list must block its addresses and only those")
	}
	// Among lists an allow list wins over a block feed.
	te.SetIPRules([]config.IPRule{{ID: "feed", ListID: "feed", Action: "deny"}, {ID: "good", ListID: "good", Action: "allow"}})
	if from("198.51.100.7") != 200 || from("198.51.100.8") != 403 {
		t.Fatal("allow list over block list")
	}
	// A typed address beats any list.
	te.SetIPRules([]config.IPRule{{ID: "good", ListID: "good", Action: "allow"}, {ID: "one", CIDR: "198.51.100.7", Action: "deny"}})
	if from("198.51.100.7") != 403 {
		t.Fatal("a typed address must beat a list")
	}
	// A rule for a security profile counts only on websites with that profile.
	te.SetIPRules([]config.IPRule{{ID: "feed", ListID: "feed", Action: "deny", ProfileID: "other"}})
	if from("198.51.100.20") != 200 {
		t.Fatal("a rule for another profile must not apply")
	}
	te.SetIPRules([]config.IPRule{{ID: "feed", ListID: "feed", Action: "deny", ProfileID: "p1"}})
	if from("198.51.100.20") != 403 {
		t.Fatal("a rule for this profile must apply")
	}
	// A website rule beats a profile rule.
	te.SetIPRules([]config.IPRule{{ID: "feed", ListID: "feed", Action: "deny", ProfileID: "p1"}, {ID: "s", ListID: "feed", Action: "allow", SiteID: "s"}})
	if from("198.51.100.20") != 200 {
		t.Fatal("website rule over profile rule")
	}
	// A list that the engine does not have holds nothing.
	te.SetIPRules([]config.IPRule{{ID: "x", ListID: "missing", Action: "deny"}})
	if from("198.51.100.20") != 200 {
		t.Fatal("a missing list must hold nothing")
	}
	// A list update takes effect at once, without new rules.
	te.SetIPRules([]config.IPRule{{ID: "feed", ListID: "feed", Action: "deny"}})
	te.lists.put("feed", []byte("203.0.113.0/24\n"))
	if from("198.51.100.20") != 200 || from("203.0.113.9") != 403 {
		t.Fatal("list update")
	}
}

func TestListsSurviveARestart(t *testing.T) {
	dir := shortTempDir(t)
	te := startTestEngine(t, dir)
	te.lists.put("feed", []byte("198.51.100.0/24\n"))
	te.lists.put("gone", []byte("10.0.0.0/8\n"))
	te.lists.remove("gone")
	st := te.lists.list()
	if len(st) != 1 || st[0].ID != "feed" || st[0].Entries != 1 || len(st[0].Hash) != 64 {
		t.Fatalf("state %+v", st)
	}
	te.Shutdown(t.Context())
	te2 := startTestEngine(t, dir)
	if !te2.lists.ListContains("feed", netip.MustParseAddr("198.51.100.1")) || te2.lists.ListContains("gone", netip.MustParseAddr("10.0.0.1")) {
		t.Fatal("lists after a restart")
	}
}

func TestDropRule(t *testing.T) {
	te := newTestEngine(t)
	up := echoUpstream(t)
	te.apply(shieldSnapshot(te, up.URL, profile("p1", "off"), nil))
	te.lists.put("feed", []byte("127.0.0.0/8\n"))
	te.SetIPRules([]config.IPRule{{ID: "feed", ListID: "feed", Action: "deny", Drop: true}})
	c, err := net.DialTimeout("tcp", te.Addr("http"), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(2 * time.Second))
	c.Write([]byte("GET / HTTP/1.1\r\nHost: s.test\r\n\r\n"))
	buf := make([]byte, 64)
	if n, _ := c.Read(buf); n != 0 {
		t.Fatalf("a dropped connection got an answer: %q", buf[:n])
	}
	waitFor(t, "the drop event", func() bool { return eventsOf(te, "ip") > 0 })

	// An allow rule of any scope keeps the connection open; the request is then judged as usual.
	te.SetIPRules([]config.IPRule{{ID: "feed", ListID: "feed", Action: "deny", Drop: true}, {ID: "me", CIDR: "127.0.0.1", Action: "allow", SiteID: "s"}})
	if resp, _ := te.get("http://s.test/"); resp.StatusCode != 200 {
		t.Fatalf("status %d", resp.StatusCode)
	}
	// Drop only works on rules for every website.
	te.SetIPRules([]config.IPRule{{ID: "feed", ListID: "feed", Action: "deny", Drop: true, SiteID: "s"}})
	if te.ipRules.dropped(netip.MustParseAddr("127.0.0.1")) {
		t.Fatal("drop on a website rule")
	}
}

func TestCDNRangesFromAList(t *testing.T) {
	te := newTestEngine(t)
	up := echoUpstream(t)
	te.lists.put("cloudflare", []byte("127.0.0.0/8\n"))
	te.apply(shieldSnapshot(te, up.URL, profile("p1", "off"), func(s *config.Snapshot) {
		s.Global.Proxies = []config.ProxyGroup{{Name: "Cloudflare", Lists: []string{"cloudflare"}, Header: "CF-Connecting-IP"}}
	}))
	te.SetIPRules([]config.IPRule{{ID: "x", CIDR: "198.51.100.9", Action: "deny"}})
	if resp, _ := te.get("http://s.test/", "CF-Connecting-IP", "198.51.100.9"); resp.StatusCode != 403 {
		t.Fatalf("the visitor named by the CDN's header must be judged: %d", resp.StatusCode)
	}
	// Once the list no longer holds the connecting address, its header is not believed.
	te.lists.put("cloudflare", []byte("10.0.0.0/8\n"))
	if resp, _ := te.get("http://s.test/", "CF-Connecting-IP", "198.51.100.9"); resp.StatusCode != 200 {
		t.Fatalf("header of an address that is not a CDN: %d", resp.StatusCode)
	}
}

func cr(id, action string, conds ...config.RuleCondition) config.CustomRule {
	return config.CustomRule{ID: id, Name: "rule " + id, Enabled: true, Action: action,
		Groups: []config.RuleGroup{{Conditions: conds}}}
}

func TestCustomRules(t *testing.T) {
	te := newTestEngine(t)
	up := echoUpstream(t)
	prof := profile("p1", "block")
	prof.RateLimits = []config.RateLimit{{ID: "rl", Key: "ip", Requests: 1, WindowSec: 3600, Burst: 1, Action: "reject"}}
	prof.CustomRules = []config.CustomRule{
		cr("admin", "block", config.RuleCondition{Field: "path", Op: "startsWith", Value: "/admin"}),
		cr("gone", "block", config.RuleCondition{Field: "path", Op: "equals", Value: "/old"}),
		cr("close", "block", config.RuleCondition{Field: "method", Op: "equals", Value: "TRACE"}),
		cr("move", "redirect", config.RuleCondition{Field: "path", Op: "equals", Value: "/shop"}),
		cr("watch", "log", config.RuleCondition{Field: "header", Name: "X-Probe", Op: "exists"}),
		cr("partner", "allow", config.RuleCondition{Field: "header", Name: "X-Partner", Op: "equals", Value: "yes"}),
	}
	prof.CustomRules[1].Status = 410
	prof.CustomRules[2].Status = 444
	prof.CustomRules[3].RedirectTo, prof.CustomRules[3].RedirectCode = "https://shop.example/", 301
	te.apply(shieldSnapshot(te, up.URL, prof, func(s *config.Snapshot) {
		// The website's own rule comes first: it lets /admin/health through.
		s.Sites[0].CustomRules = []config.CustomRule{cr("health", "allow", config.RuleCondition{Field: "path", Op: "equals", Value: "/admin/health"})}
	}))
	// Allowed requests skip the rate limit (1 request an hour) and the firewall.
	if resp, body := te.get("http://s.test/admin/health?q=%3Cscript%3Ealert(1)%3C/script%3E"); resp.StatusCode != 200 {
		t.Fatalf("website allow rule: %d %s", resp.StatusCode, body)
	}
	if resp, _ := te.get("http://s.test/ADMIN//users"); resp.StatusCode != 403 {
		t.Fatalf("block: %d", resp.StatusCode)
	}
	if resp, _ := te.get("http://s.test/old"); resp.StatusCode != 410 {
		t.Fatalf("410: %d", resp.StatusCode)
	}
	if resp, _ := te.get("http://s.test/shop"); resp.StatusCode != 301 || resp.Header.Get("Location") != "https://shop.example/" {
		t.Fatalf("redirect: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	if raw := te.rawRequest("TRACE / HTTP/1.1\r\nHost: s.test\r\n\r\n"); raw != "" {
		t.Fatalf("444 must close without an answer, got %q", raw)
	}
	for i := 0; i < 3; i++ {
		if resp, _ := te.get("http://s.test/x", "X-Partner", "yes", "X-Probe", "1"); resp.StatusCode != 200 {
			t.Fatalf("allow rule must skip the rate limit: %d", resp.StatusCode)
		}
	}
	// Without the allow rule the rate limit applies (its one request was not used yet).
	te.get("http://s.test/x")
	if resp, _ := te.get("http://s.test/x"); resp.StatusCode != 429 {
		t.Fatalf("rate limit: %d", resp.StatusCode)
	}
	hits := te.ruleHits.export()
	for key, want := range map[string]int64{"site:s:health": 1, "profile:p1:admin": 1, "profile:p1:gone": 1,
		"profile:p1:move": 1, "profile:p1:close": 1, "profile:p1:watch": 3, "profile:p1:partner": 3} {
		if hits[key] != want {
			t.Errorf("hits[%s] = %d, want %d (all: %v)", key, hits[key], want, hits)
		}
	}
	waitFor(t, "rule events", func() bool { return eventsOf(te, "rule") >= 5 })
	found := false
	for _, ev := range te.events.after(0, 0) {
		found = found || ev.Type == "rule" && ev.RuleID == "admin" && strings.Contains(ev.Message, "rule admin")
	}
	if !found {
		t.Error("no event for the block")
	}
}

// A visitor an IP rule trusts with "skip the firewall" is not stopped by custom rules either.
func TestCustomRulesSkippedForTrustedAddress(t *testing.T) {
	te := newTestEngine(t)
	up := echoUpstream(t)
	prof := profile("p1", "off")
	prof.CustomRules = []config.CustomRule{cr("all", "block", config.RuleCondition{Field: "path", Op: "startsWith", Value: "/"})}
	te.apply(shieldSnapshot(te, up.URL, prof, nil))
	if resp, _ := te.get("http://s.test/"); resp.StatusCode != 403 {
		t.Fatal("rule must block")
	}
	te.SetIPRules([]config.IPRule{{ID: "lan", CIDR: "127.0.0.0/8", Action: "allow", SkipFirewall: true}})
	if resp, _ := te.get("http://s.test/"); resp.StatusCode != 200 {
		t.Fatal("trusted address must skip custom rules")
	}
}

func TestCustomRulesValidation(t *testing.T) {
	te := newTestEngine(t)
	prof := profile("p1", "off")
	prof.CustomRules = []config.CustomRule{cr("bad", "block", config.RuleCondition{Field: "path", Op: "regex", Value: "("})}
	snap := shieldSnapshot(te, "http://127.0.0.1:1", prof, nil)
	if _, err := te.Apply(snap, ""); err == nil {
		t.Fatal("a broken regular expression must be refused")
	}
}

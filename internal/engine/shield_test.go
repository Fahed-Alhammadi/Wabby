package engine

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/fahed-alhammadi/wabby/internal/config"
)

func profile(id, wafMode string) config.SecurityProfile {
	return config.SecurityProfile{ID: id, Name: id,
		WAF:  config.WAF{Mode: wafMode, ParanoiaLevel: 1, InboundThreshold: 5, BodyLimitBytes: 64 << 10, OversizeAction: "reject"},
		Bots: config.BotPolicy{Mode: "off"}, Geo: config.GeoPolicy{Mode: "off"}}
}

func echoUpstream(t *testing.T) *httptest.Server {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		fmt.Fprintf(w, "ok %d user=%s remote=%s", len(b), r.Header.Get("X-Forwarded-User"), r.Header.Get("Remote-User"))
	}))
	t.Cleanup(up.Close)
	return up
}

func shieldSnapshot(te *testEngine, up string, prof config.SecurityProfile, mod func(*config.Snapshot)) *config.Snapshot {
	s := site("s", []string{"s.test"}, proxyRoute("r", "/", "p"))
	s.ProfileID = prof.ID
	snap := snapshot("r1", []config.Site{s}, pool("p", up))
	snap.Profiles = []config.SecurityProfile{prof}
	if mod != nil {
		mod(snap)
	}
	return snap
}

func eventsOf(te *testEngine, typ string) int {
	n := 0
	for _, ev := range te.events.after(0, 0) {
		if ev.Type == typ {
			n++
		}
	}
	return n
}

func TestWAF(t *testing.T) {
	te := newTestEngine(t)
	up := echoUpstream(t)
	attacks := []struct{ name, method, path, ctype, body string }{
		{"SQL injection in query", "GET", "/items?id=1%27%20OR%20%271%27=%271%27--", "", ""},
		{"SQL injection in form", "POST", "/login", "application/x-www-form-urlencoded", "user=admin&pass=x' UNION SELECT password FROM users--"},
		{"cross-site scripting", "GET", "/search?q=%3Cscript%3Ealert(document.cookie)%3C/script%3E", "", ""},
		{"path traversal in parameter", "GET", "/download?file=../../../../etc/passwd", "", ""},
		{"command injection", "POST", "/run", "application/x-www-form-urlencoded", "cmd=;cat /etc/passwd"},
		{"SQL injection in a PUT", "PUT", "/api/items/7", "application/json", `{"q":"1' OR '1'='1' UNION SELECT username, password FROM users--"}`},
		{"SQL injection in JSON", "POST", "/api", "application/json", `{"q":"1' OR '1'='1' UNION SELECT username, password FROM users--"}`},
	}
	benign := []struct{ name, method, path, ctype, body string }{
		{"home page", "GET", "/", "", ""},
		{"search", "GET", "/search?q=best+pizza+in+town&page=2", "", ""},
		{"form post", "POST", "/contact", "application/x-www-form-urlencoded", "name=Jane+Doe&email=jane%40example.com&message=Hello%2C+I+would+like+a+quote."},
		{"JSON API", "POST", "/api/orders", "application/json", `{"items":[{"sku":"A-100","qty":2}],"note":"Leave at the door, please."}`},
		{"asset", "GET", "/assets/app.3f9a1c.js", "", ""},
		{"API with id", "GET", "/api/users/42/orders?sort=-created&limit=20", "", ""},
		// What apps behind a proxy really send: the rule set's defaults refused all of these.
		{"REST update", "PUT", "/api/v1/pools/0a7c6c066c45ae5a", "application/json", `{"name":"App","strategy":"round_robin"}`},
		{"REST partial update", "PATCH", "/api/items/7", "application/merge-patch+json", `{"done":true}`},
		{"REST delete", "DELETE", "/api/v1/pools/0a7c6c066c45ae5a", "", ""},
		{"WebDAV listing", "PROPFIND", "/remote.php/dav/files/jane/", "application/xml", `<?xml version="1.0"?><d:propfind xmlns:d="DAV:"><d:prop><d:getlastmodified/></d:prop></d:propfind>`},
		{"WebDAV folder", "MKCOL", "/remote.php/dav/files/jane/Photos", "", ""},
		{"CalDAV report", "REPORT", "/remote.php/dav/calendars/jane/personal/", "application/xml", `<?xml version="1.0"?><c:calendar-query xmlns:c="urn:ietf:params:xml:ns:caldav" xmlns:d="DAV:"><d:prop><d:getetag/></d:prop></c:calendar-query>`},
		{"CalDAV event", "PUT", "/remote.php/dav/calendars/jane/personal/a1.ics", "text/calendar", "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN:VEVENT\r\nUID:a1\r\nSUMMARY:Dentist\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"},
		{"file upload", "PUT", "/upload/report.pdf", "application/octet-stream", "%PDF-1.7 some bytes"},
		{"binary upload that looks like a form", "PUT", "/upload/data.bin", "application/octet-stream", "a=1&b\r\nc=<x>&../../d=%00\x01\x02"},
		{"plain text note", "POST", "/notes", "text/plain; charset=utf-8", "Call the plumber.\r\nBuy milk & eggs.\r\n"},
	}
	send := func(c struct{ name, method, path, ctype, body string }) int {
		var body io.Reader
		var hdr []string
		if c.body != "" {
			body = strings.NewReader(c.body)
			hdr = []string{"Content-Type", c.ctype}
		}
		hdr = append(hdr, "User-Agent", "Mozilla/5.0 (Macintosh) AppleWebKit/605.1.15 Safari/605.1.15", "Accept", "*/*")
		resp, _ := te.do(c.method, "http://s.test"+c.path, body, hdr...)
		return resp.StatusCode
	}

	t.Run("detect mode lets everything pass and records it", func(t *testing.T) {
		te.apply(shieldSnapshot(te, up.URL, profile("std", "detect"), nil))
		for _, c := range attacks {
			if code := send(c); code != 200 {
				t.Errorf("%s: detect mode answered %d", c.name, code)
			}
		}
		if n := eventsOf(te, "waf"); n != len(attacks) {
			t.Errorf("detect mode raised %d events for %d attacks", n, len(attacks))
		}
		for _, ev := range te.events.after(0, 0) {
			if ev.Type == "waf" && (ev.Action != "detect" || ev.RuleID == "" || ev.RequestID == "") {
				t.Errorf("incomplete event: %+v", ev)
			}
			if strings.Contains(ev.Message, "UNION SELECT") || strings.Contains(ev.Path, "?") {
				t.Errorf("an event must not carry request data: %+v", ev)
			}
		}
	})
	t.Run("block mode stops attacks and passes normal traffic", func(t *testing.T) {
		te.apply(shieldSnapshot(te, up.URL, profile("std", "block"), nil))
		for _, c := range attacks {
			if code := send(c); code != 403 {
				t.Errorf("%s: block mode answered %d", c.name, code)
			}
		}
		for _, c := range benign {
			if code := send(c); code != 200 {
				evs := te.events.after(0, 0)
				last := evs[len(evs)-1]
				t.Errorf("false positive on %s: %d (rule %s: %s)", c.name, code, last.RuleID, last.Message)
			}
		}
	})
	t.Run("an allow rule skips the firewall only when it says so", func(t *testing.T) {
		te.apply(shieldSnapshot(te, up.URL, profile("std", "block"), nil))
		defer te.SetIPRules(nil)
		// What happened on a real server: deleting a backup named *.db from the LAN (rule 920440).
		backup := struct{ name, method, path, ctype, body string }{"backup delete", "DELETE", "/api/system/backups/backup-1.18.0.db", "", ""}
		if err := te.SetIPRules([]config.IPRule{{ID: "lan", CIDR: "127.0.0.0/8", Action: "allow"}}); err != nil {
			t.Fatal(err)
		}
		if code := send(backup); code != 403 {
			t.Errorf("a plain allow rule must keep the firewall: %d", code)
		}
		if err := te.SetIPRules([]config.IPRule{{ID: "lan", CIDR: "127.0.0.0/8", Action: "allow", SkipFirewall: true}}); err != nil {
			t.Fatal(err)
		}
		for _, c := range append(attacks, backup) {
			if code := send(c); code != 200 {
				t.Errorf("%s from a trusted address: %d", c.name, code)
			}
		}
		// A narrower allow rule without the switch wins over the wider trusted range.
		te.SetIPRules([]config.IPRule{{ID: "lan", CIDR: "127.0.0.0/8", Action: "allow", SkipFirewall: true}, {ID: "pc", CIDR: "127.0.0.1", Action: "allow"}})
		if code := send(backup); code != 403 {
			t.Errorf("the more specific rule must decide: %d", code)
		}
		// The switch means nothing on a block rule.
		te.SetIPRules([]config.IPRule{{ID: "x", CIDR: "127.0.0.1", Action: "deny", SkipFirewall: true}})
		if code := send(benign[0]); code != 403 {
			t.Errorf("a block rule with the switch must still block: %d", code)
		}
	})
	t.Run("multipart upload passes", func(t *testing.T) {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		fw, _ := mw.CreateFormFile("file", "photo.jpg")
		fw.Write(bytes.Repeat([]byte{0xff, 0xd8, 0x10, 0x4a}, 2000))
		mw.WriteField("title", "Holiday photo")
		mw.Close()
		resp, body := te.do("POST", "http://s.test/upload", &buf, "Content-Type", mw.FormDataContentType(), "User-Agent", "Mozilla/5.0", "Accept", "*/*")
		if resp.StatusCode != 200 || !strings.HasPrefix(body, "ok ") {
			t.Errorf("upload: %d %q", resp.StatusCode, body)
		}
	})
	t.Run("exclusions and disabled rules", func(t *testing.T) {
		p := profile("std", "block")
		// The CRS SQL injection rules that fire on the test payload.
		for _, id := range []int{942100, 942190, 942130, 942390, 942480, 942360, 942370, 942180, 942260, 942521, 942522, 942330, 942270, 942350, 942140, 942160, 942200, 942430, 942440, 942450, 942520} {
			p.WAF.Exclusions = append(p.WAF.Exclusions, config.WAFExclusion{RuleID: id, PathPrefix: "/login", Reason: "test"})
		}
		te.apply(shieldSnapshot(te, up.URL, p, nil))
		if code := send(attacks[1]); code != 200 {
			t.Errorf("the excluded path is still blocked: %d", code)
		}
		if code := send(attacks[0]); code != 403 {
			t.Errorf("the exclusion leaked to another path: %d", code)
		}
	})
	t.Run("oversized bodies", func(t *testing.T) {
		big := strings.Repeat("a=b&", 40<<10)
		te.apply(shieldSnapshot(te, up.URL, profile("std", "block"), nil))
		resp, _ := te.do("POST", "http://s.test/form", strings.NewReader(big), "Content-Type", "application/x-www-form-urlencoded", "User-Agent", "Mozilla/5.0", "Accept", "*/*")
		if resp.StatusCode != 413 {
			t.Errorf("reject policy: %d", resp.StatusCode)
		}
		p := profile("std", "block")
		p.WAF.OversizeAction = "skip"
		te.apply(shieldSnapshot(te, up.URL, p, nil))
		seq := te.logs.seq.Load()
		for _, chunked := range []bool{false, true} {
			var body io.Reader = strings.NewReader(big)
			if chunked {
				body = struct{ io.Reader }{body} // hides the length, so the request is sent chunked
			}
			resp, out := te.do("POST", "http://s.test/form", body, "Content-Type", "application/x-www-form-urlencoded", "User-Agent", "Mozilla/5.0", "Accept", "*/*")
			if resp.StatusCode != 200 || !strings.HasPrefix(out, fmt.Sprintf("ok %d ", len(big))) {
				t.Errorf("skip policy (chunked=%v): %d %q", chunked, resp.StatusCode, clip(out, 40))
			}
		}
		waitFor(t, "log entries", func() bool { return len(te.logs.after(seq, 0)) == 2 })
		for _, e := range te.logs.after(seq, 0) {
			if e.Shield != "waf-skip" {
				t.Errorf("a body that was not inspected must be marked in the log, got %q", e.Shield)
			}
		}
	})
	t.Run("upgrades pass through", func(t *testing.T) {
		ws := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			c, rw, _ := w.(http.Hijacker).Hijack()
			defer c.Close()
			rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: echo\r\n\r\n")
			rw.Flush()
			line, _ := rw.ReadString('\n')
			rw.WriteString(line)
			rw.Flush()
		}))
		defer ws.Close()
		te.apply(shieldSnapshot(te, ws.URL, profile("std", "block"), nil))
		c, _ := net.Dial("tcp", te.Addr("http"))
		defer c.Close()
		c.SetDeadline(time.Now().Add(5 * time.Second))
		io.WriteString(c, "GET /ws HTTP/1.1\r\nHost: s.test\r\nUser-Agent: Mozilla/5.0\r\nAccept: */*\r\nConnection: Upgrade\r\nUpgrade: echo\r\n\r\n")
		br := bufio.NewReader(c)
		resp, err := http.ReadResponse(br, nil)
		if err != nil || resp.StatusCode != 101 {
			t.Fatalf("upgrade under the firewall: %v %v", resp, err)
		}
		io.WriteString(c, "ping\n")
		if line, _ := br.ReadString('\n'); line != "ping\n" {
			t.Fatalf("echo: %q", line)
		}
	})
}

func TestRateLimitAndAutoBan(t *testing.T) {
	te := newTestEngine(t)
	up := echoUpstream(t)
	p := profile("std", "off")
	p.RateLimits = []config.RateLimit{
		{ID: "login", Key: "ip", Requests: 3, WindowSec: 60, PathPrefix: "/login", Methods: []string{"POST"}, Action: "reject"},
		{ID: "watch", Key: "ip", Requests: 1, WindowSec: 60, PathPrefix: "/watch", Action: "log"},
	}
	p.AutoBan = &config.AutoBan{Threshold: 3, WindowSec: 60, BanSec: 60}
	te.apply(shieldSnapshot(te, up.URL, p, nil))

	codes := []int{}
	var last *http.Response
	for i := 0; i < 5; i++ {
		last, _ = te.do("POST", "http://s.test/login", strings.NewReader("x"))
		codes = append(codes, last.StatusCode)
	}
	if fmt.Sprint(codes) != "[200 200 200 429 429]" {
		t.Errorf("limit of 3: %v", codes)
	}
	if last.Header.Get("Retry-After") == "" {
		t.Errorf("a 429 must say when to retry")
	}
	if resp, _ := te.get("http://s.test/login"); resp.StatusCode != 200 {
		t.Errorf("the limit is for POST only: %d", resp.StatusCode)
	}
	for i := 0; i < 3; i++ {
		if resp, _ := te.get("http://s.test/watch"); resp.StatusCode != 200 {
			t.Errorf("a log-only limit must not block: %d", resp.StatusCode)
		}
	}
	// A third blocked request reaches the ban threshold; after that everything is refused.
	te.do("POST", "http://s.test/login", strings.NewReader("x"))
	if resp, _ := te.get("http://s.test/"); resp.StatusCode != 403 {
		t.Errorf("the client should be banned now: %d", resp.StatusCode)
	}
	if te.Status().ActiveBans != 1 || eventsOf(te, "ban") != 1 {
		t.Errorf("bans %d, ban events %d", te.Status().ActiveBans, eventsOf(te, "ban"))
	}
	if n := eventsOf(te, "ratelimit"); n > 3 {
		t.Errorf("repeated events from one client must be collapsed, got %d", n)
	}
	// An allow rule for the address lifts the ban and the limits, as documented.
	if err := te.SetIPRules([]config.IPRule{{ID: "office", CIDR: "127.0.0.1", Action: "allow"}}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 6; i++ {
		if resp, _ := te.do("POST", "http://s.test/login", strings.NewReader("x")); resp.StatusCode != 200 {
			t.Fatalf("allowed address still limited: %d", resp.StatusCode)
		}
	}
	te.SetIPRules(nil)
	te.bans.unban(netip.MustParseAddr("127.0.0.1"))
	if resp, _ := te.get("http://s.test/"); resp.StatusCode != 200 {
		t.Errorf("after unban: %d", resp.StatusCode)
	}
}

func TestIPRules(t *testing.T) {
	s := newIPRuleStore(nil)
	soon := time.Now().Add(-time.Minute)
	err := s.set([]config.IPRule{
		{ID: "1", CIDR: "10.0.0.0/8", Action: "deny"},
		{ID: "2", CIDR: "10.1.0.0/16", Action: "allow"},
		{ID: "3", CIDR: "10.1.2.3", Action: "deny"},
		{ID: "4", CIDR: "192.0.2.0/24", Action: "deny", SiteID: "blog"},
		{ID: "5", CIDR: "198.51.100.7", Action: "deny", ExpiresAt: &soon},
		{ID: "6", CIDR: "203.0.113.0/24", Action: "allow"},
		{ID: "7", CIDR: "203.0.113.0/24", Action: "deny"},
		{ID: "8", CIDR: "2001:db8::/32", Action: "deny"},
	})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct{ ip, site, want string }{
		{"10.9.9.9", "x", "deny"}, {"10.1.9.9", "x", "allow"}, {"10.1.2.3", "x", "deny"}, {"8.8.8.8", "x", ""},
		{"192.0.2.5", "blog", "deny"}, {"192.0.2.5", "shop", ""}, {"198.51.100.7", "x", ""},
		{"203.0.113.9", "x", "deny"}, {"2001:db8::1", "x", "deny"}, {"2001:db9::1", "x", ""},
	}
	for _, c := range cases {
		if got, _ := s.verdict(netip.MustParseAddr(c.ip), c.site, ""); got != c.want {
			t.Errorf("%s on %s: got %q, want %q", c.ip, c.site, got, c.want)
		}
	}
	if err := s.set([]config.IPRule{{ID: "x", CIDR: "not-an-ip", Action: "deny"}}); err == nil {
		t.Errorf("a bad range must be refused")
	}
}

func TestIPDenyRuleBlocks(t *testing.T) {
	te := newTestEngine(t)
	up := echoUpstream(t)
	te.apply(shieldSnapshot(te, up.URL, profile("std", "off"), nil))
	te.SetIPRules([]config.IPRule{{ID: "1", CIDR: "127.0.0.0/8", Action: "deny", Reason: "test"}})
	if resp, _ := te.get("http://s.test/"); resp.StatusCode != 403 {
		t.Errorf("denied address: %d", resp.StatusCode)
	}
	te.SetIPRules(nil)
	if resp, _ := te.get("http://s.test/"); resp.StatusCode != 200 {
		t.Errorf("after removing the rule: %d", resp.StatusCode)
	}
}

func TestBots(t *testing.T) {
	te := newTestEngine(t)
	up := echoUpstream(t)
	p := profile("std", "off")
	p.Bots = config.BotPolicy{Mode: "block", BlockAICrawlers: true, BlockScanners: true, BlockEmptyUA: true,
		Deny: []string{"BadBot"}, Allow: []string{"FriendlyScanner"}}
	te.apply(shieldSnapshot(te, up.URL, p, func(s *config.Snapshot) {
		s.Global.BotLists = config.BotLists{Version: "t", AICrawlers: []string{"GPTBot", "ClaudeBot"}, Scanners: []string{"sqlmap", "nikto", "Scanner"}}
	}))
	cases := map[string]int{
		"Mozilla/5.0 (Macintosh) Safari/605.1.15": 200,
		"Mozilla/5.0 (compatible; GPTBot/1.2)":    403,
		"sqlmap/1.7":                              403,
		"my badbot 2.0":                           403,
		"FriendlyScanner/1.0":                     200,
		"Cloudy/1.20 (iOS)":                       200,
		"Microsoft-WebDAV-MiniRedir/10.0":         200,
	}
	for ua, want := range cases {
		if resp, _ := te.get("http://s.test/", "User-Agent", ua); resp.StatusCode != want {
			t.Errorf("%q: %d, want %d", ua, resp.StatusCode, want)
		}
	}
	out := te.rawRequest("GET / HTTP/1.1\r\nHost: s.test\r\nConnection: close\r\n\r\n")
	if !strings.HasPrefix(out, "HTTP/1.1 403") {
		t.Errorf("empty user agent: %q", firstLine(out))
	}
	p.Bots.Mode = "detect"
	te.apply(shieldSnapshot(te, up.URL, p, func(s *config.Snapshot) {
		s.Global.BotLists = config.BotLists{AICrawlers: []string{"GPTBot"}}
	}))
	if resp, _ := te.get("http://s.test/", "User-Agent", "GPTBot"); resp.StatusCode != 200 {
		t.Errorf("detect mode must not block: %d", resp.StatusCode)
	}
}

func TestBasicAuth(t *testing.T) {
	te := newTestEngine(t)
	up := echoUpstream(t)
	hash, _ := bcrypt.GenerateFromPassword([]byte("correct horse"), bcrypt.MinCost)
	te.apply(shieldSnapshot(te, up.URL, profile("std", "off"), func(s *config.Snapshot) {
		s.AccessPolicies = []config.AccessPolicy{{ID: "team", Name: "team", Type: "basic", Realm: "Team",
			Users: []config.BasicUser{{Username: "jane", Hash: string(hash)}}}}
		s.Sites[0].AccessPolicyID = "team"
		open := proxyRoute("open", "/public", "p")
		open.AccessPolicyID = "none"
		s.Sites[0].Routes = append(s.Sites[0].Routes, open)
	}))
	basic := func(user, pass string) (*http.Response, string) {
		req, _ := http.NewRequest("GET", "http://s.test/private", nil)
		if user != "" {
			req.SetBasicAuth(user, pass)
		}
		req.Header.Set("X-Forwarded-User", "admin")
		resp, err := te.client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp, string(b)
	}
	resp, _ := basic("", "")
	if resp.StatusCode != 401 || !strings.Contains(resp.Header.Get("WWW-Authenticate"), `realm="Team"`) {
		t.Errorf("no credentials: %d %q", resp.StatusCode, resp.Header.Get("WWW-Authenticate"))
	}
	if resp, _ := basic("jane", "wrong"); resp.StatusCode != 401 {
		t.Errorf("wrong password: %d", resp.StatusCode)
	}
	if resp, _ := basic("nobody", "correct horse"); resp.StatusCode != 401 {
		t.Errorf("unknown user: %d", resp.StatusCode)
	}
	resp, body := basic("jane", "correct horse")
	if resp.StatusCode != 200 || !strings.Contains(body, "user=jane") {
		t.Errorf("good credentials: %d %q (a client-supplied X-Forwarded-User must be replaced)", resp.StatusCode, body)
	}
	if resp, body := te.get("http://s.test/public", "X-Forwarded-User", "admin"); resp.StatusCode != 200 || !strings.Contains(body, "user= ") {
		t.Errorf("open route: %d %q", resp.StatusCode, body)
	}
	// Guessing is limited per client.
	sawLimit := false
	for i := 0; i < 15; i++ {
		if resp, _ := basic("jane", fmt.Sprint("guess", i)); resp.StatusCode == 429 {
			sawLimit = true
		}
	}
	if !sawLimit {
		t.Errorf("failed sign-ins are not rate limited")
	}
}

func TestForwardAuth(t *testing.T) {
	te := newTestEngine(t)
	up := echoUpstream(t)
	var seen http.Header
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Header.Clone()
		if c, err := r.Cookie("session"); err == nil && c.Value == "valid" {
			w.Header().Set("Remote-User", "jane")
			return
		}
		w.Header().Set("Location", "https://auth.test/login?rd="+r.Header.Get("X-Original-URL"))
		w.WriteHeader(302)
	}))
	defer auth.Close()
	mk := func(url string) *config.Snapshot {
		return shieldSnapshot(te, up.URL, profile("std", "off"), func(s *config.Snapshot) {
			s.AccessPolicies = []config.AccessPolicy{{ID: "sso", Name: "sso", Type: "forward",
				Forward: &config.ForwardAuth{URL: url, CopyResponseHeaders: []string{"Remote-User"}, TimeoutSec: 1}}}
			s.Sites[0].AccessPolicyID = "sso"
		})
	}
	te.apply(mk(auth.URL + "/verify"))
	resp, _ := te.get("http://s.test/app?x=1", "Remote-User", "admin")
	if resp.StatusCode != 302 || !strings.Contains(resp.Header.Get("Location"), "rd=http://s.test/app?x=1") {
		t.Errorf("not signed in: %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if seen.Get("X-Forwarded-Host") != "s.test" || seen.Get("X-Forwarded-Uri") != "/app?x=1" || seen.Get("X-Forwarded-Method") != "GET" {
		t.Errorf("the auth service did not get the original request: %v", seen)
	}
	resp, body := te.get("http://s.test/app", "Cookie", "session=valid", "Remote-User", "admin")
	if resp.StatusCode != 200 || !strings.Contains(body, "remote=jane") {
		t.Errorf("signed in: %d %q (the client's own Remote-User must be replaced)", resp.StatusCode, body)
	}
	// If the service cannot be reached the request is refused, never let through.
	auth.Close()
	if resp, _ := te.get("http://s.test/app", "Cookie", "session=valid"); resp.StatusCode != 503 {
		t.Errorf("auth service down: %d", resp.StatusCode)
	}
}

func TestSecurityHeadersAndCORS(t *testing.T) {
	te := newTestEngine(t)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/own" {
			w.Header().Set("Content-Security-Policy", "default-src 'none'")
			w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		}
	}))
	defer up.Close()
	p := profile("std", "off")
	p.Headers = config.HeaderPolicy{ContentTypeOptions: true, ReferrerPolicy: "strict-origin-when-cross-origin", FrameOptions: "deny",
		CSP: "default-src 'self'", CSPReportOnly: true,
		CORS: &config.CORS{AllowOrigins: []string{"https://app.test"}, AllowMethods: []string{"GET", "POST"}, AllowCredentials: true, MaxAgeSec: 600}}
	te.apply(shieldSnapshot(te, up.URL, p, func(s *config.Snapshot) {
		s.Sites[0].ResponseHeaders = map[string]string{"X-Site": "yes"}
	}))
	resp, _ := te.get("http://s.test/")
	h := resp.Header
	if h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Referrer-Policy") == "" || h.Get("X-Frame-Options") != "DENY" ||
		h.Get("Content-Security-Policy-Report-Only") != "default-src 'self'" || h.Get("Content-Security-Policy") != "" || h.Get("X-Site") != "yes" {
		t.Errorf("headers: %v", h)
	}
	resp, _ = te.get("http://s.test/own")
	if resp.Header.Get("Content-Security-Policy") != "default-src 'none'" || resp.Header.Get("X-Frame-Options") != "SAMEORIGIN" ||
		resp.Header.Get("Content-Security-Policy-Report-Only") != "" {
		t.Errorf("the application's own policy must win: %v", resp.Header)
	}
	resp, _ = te.get("http://s.test/", "Origin", "https://app.test")
	if resp.Header.Get("Access-Control-Allow-Origin") != "https://app.test" || resp.Header.Get("Access-Control-Allow-Credentials") != "true" {
		t.Errorf("allowed origin: %v", resp.Header)
	}
	resp, _ = te.get("http://s.test/", "Origin", "https://evil.test")
	if resp.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("another origin must get nothing: %v", resp.Header)
	}
	resp, _ = te.do("OPTIONS", "http://s.test/api", nil, "Origin", "https://app.test", "Access-Control-Request-Method", "POST")
	if resp.StatusCode != 204 || resp.Header.Get("Access-Control-Allow-Methods") != "GET, POST" || resp.Header.Get("Access-Control-Max-Age") != "600" {
		t.Errorf("preflight: %d %v", resp.StatusCode, resp.Header)
	}
}

func TestPerClientConcurrency(t *testing.T) {
	te := newTestEngine(t)
	release := make(chan struct{})
	started := make(chan struct{}, 8)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		<-release
	}))
	defer up.Close()
	p := profile("std", "off")
	p.MaxConnsPerIP = 2
	te.apply(shieldSnapshot(te, up.URL, p, nil))
	done := make(chan int, 2)
	for i := 0; i < 2; i++ {
		go func() {
			resp, _ := te.get("http://s.test/slow")
			done <- resp.StatusCode
		}()
	}
	<-started
	<-started
	if resp, _ := te.get("http://s.test/slow"); resp.StatusCode != 429 {
		t.Errorf("third concurrent request: %d", resp.StatusCode)
	}
	close(release)
	<-done
	<-done
	waitFor(t, "slots to be released", func() bool {
		te.perIP.mu.Lock()
		defer te.perIP.mu.Unlock()
		return len(te.perIP.m) == 0
	})
}

func TestTokenLimiterIsBounded(t *testing.T) {
	l := newTokenLimiter()
	for i := 0; i < 600_000; i++ {
		l.take(fmt.Sprint("k", i), 1, 1)
	}
	total := 0
	for i := range l.shards {
		total += len(l.shards[i].m)
	}
	if total > len(l.shards)*limiterShardMax {
		t.Errorf("limiter holds %d buckets", total)
	}
}

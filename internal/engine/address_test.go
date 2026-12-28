package engine

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/config"
	"github.com/fahed-alhammadi/wabby/internal/control"
	"github.com/fahed-alhammadi/wabby/internal/door"
)

// echoConsole stands in for the console and answers with what the engine told it.
func echoConsole(t *testing.T, te *testEngine) {
	t.Helper()
	ln, err := net.Listen("unix", filepath.Join(te.dir, "ctl", "console.sock"))
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "CONSOLE host=%s real=%s proto=%s fhost=%s for=%s forwarded=%s", r.Host, r.Header.Get("X-Real-IP"),
			r.Header.Get("X-Forwarded-Proto"), r.Header.Get("X-Forwarded-Host"), r.Header.Get("X-Forwarded-For"), r.Header.Get("Forwarded"))
	})}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
}

func (te *testEngine) access(open, off bool) {
	te.t.Helper()
	if err := te.SetConsoleAccess(control.ConsoleAccess{Open: open, OffMode: off}); err != nil {
		te.t.Fatal(err)
	}
}

func fixed(id, body string, domains ...string) config.Site {
	return site(id, domains, config.Route{ID: "r", Match: config.Match{Path: "/", PathType: config.PathPrefix},
		Action: config.Action{Type: config.ActionFixed, Fixed: &config.FixedAction{Status: 200, Body: body, ContentType: "text/plain"}}})
}

func (te *testEngine) asks(host, want string, hdr ...string) {
	te.t.Helper()
	resp, body := te.get("http://"+host+"/", hdr...)
	got := fmt.Sprint(resp.StatusCode)
	if resp.StatusCode == 200 {
		got, _, _ = strings.Cut(body, " ")
	}
	if got != want {
		te.t.Errorf("http://%s %v: got %s %q, want %s", host, hdr, got, body, want)
	}
}

// The console answers at the IP address on port 80 only while that is open, and no name ever
// leads there.
func TestConsoleAtTheAddress(t *testing.T) {
	te := newTestEngine(t)
	echoConsole(t, te)
	te.ca = newTestCA(t)
	te.apply(snapshot("r1", []config.Site{fixed("a", "A", "a.test")}))

	addresses := []string{"192.168.1.20", "192.168.1.20:8080", "[fd00::6]", "[fd00::6]:8080", "localhost", "LOCALHOST:8080"}
	names := []string{"unknown.test", "192.168.1.20.nip.io", "x.localhost", "localhost.", "192.168.1.20."}
	for _, open := range []bool{false, true, false} {
		te.access(open, false)
		want := "404"
		if open {
			want = "CONSOLE"
		}
		for _, h := range addresses {
			te.asks(h, want)
		}
		for _, h := range names {
			te.asks(h, "404")
		}
		te.asks("a.test", "A")
	}

	// Never over HTTPS, also when a certificate is there for the address.
	te.access(true, false)
	if err := te.SetCertificates([]config.Certificate{te.ca.issue(t, "c", time.Now().Add(time.Hour), "a.test", "192.168.1.20")}); err != nil {
		t.Fatal(err)
	}
	if resp, body := te.do("GET", "https://a.test/", nil, "Host", "192.168.1.20"); resp.StatusCode != http.StatusMisdirectedRequest {
		t.Errorf("the address over HTTPS: %d %q", resp.StatusCode, body)
	}
}

// Nothing a visitor says about itself reaches the console.
func TestConsoleAtTheAddressBelievesNoHeader(t *testing.T) {
	te := newTestEngine(t)
	echoConsole(t, te)
	te.access(true, false)
	forged := []string{"X-Real-IP", "10.0.0.1", "X-Forwarded-For", "10.0.0.1", "X-Forwarded-Proto", "https",
		"X-Forwarded-Host", "evil.test", "Forwarded", "for=10.0.0.1;proto=https", "X_Real_IP", "10.0.0.1"}
	_, body := te.get("http://192.168.1.20/", forged...)
	if want := "CONSOLE host=192.168.1.20 real=127.0.0.1 proto=http fhost=192.168.1.20 for= forwarded="; body != want {
		t.Errorf("the console was told %q, want %q", body, want)
	}
	// A name does not become an address through a header either.
	te.asks("evil.test", "404", "X-Forwarded-Host", "192.168.1.20")

	// A trusted proxy is believed. When it says that the visitor came over HTTPS, this is not
	// the plain way in.
	snap := snapshot("r1", []config.Site{fixed("a", "A", "a.test")})
	snap.Global.TrustedProxies = []string{"127.0.0.1/32"}
	te.apply(snap)
	te.asks("192.168.1.20", "404", "X-Forwarded-Proto", "https")
	if _, body := te.get("http://192.168.1.20/", "X-Forwarded-For", "203.0.113.9"); !strings.Contains(body, " real=203.0.113.9 proto=http ") {
		t.Errorf("behind a trusted proxy the console was told %q", body)
	}
}

// Websites are not shadowed by the way in, and cannot take it over.
func TestConsoleAtTheAddressAndWebsites(t *testing.T) {
	te := newTestEngine(t)
	echoConsole(t, te)
	// The name *.168.1.20 can no longer be given, but one from before must not take all
	// websites down after an update.
	te.apply(snapshot("r1", []config.Site{fixed("w", "WILD", "*.168.1.20"), fixed("l", "LOCAL", "localhost"), fixed("a", "A", "a.test")}))
	te.access(false, true)
	te.asks("192.168.1.20", "WILD") // as before 1.6
	te.asks("localhost", "LOCAL")
	te.access(true, false)
	te.asks("192.168.1.20", "CONSOLE")
	te.asks("localhost", "LOCAL")
	te.asks("127.0.0.1", "CONSOLE")
	te.asks("a.test", "A")
}

// The answers for a certificate check come first in every state, and an unknown one never
// reaches the console.
func TestConsoleAtTheAddressAndCertificateChecks(t *testing.T) {
	te := newTestEngine(t)
	echoConsole(t, te)
	const path = "/.well-known/acme-challenge/"
	if err := te.challenges.putHTTP("a.test", "tok_en-12345", "answer", time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := te.challenges.putHTTP("192.168.1.20", "tok_en-12345", "answer", time.Minute); err != nil {
		t.Fatal(err)
	}
	for _, open := range []bool{true, false} {
		te.access(open, false)
		for _, host := range []string{"a.test", "192.168.1.20"} {
			if _, body := te.get("http://" + host + path + "tok_en-12345"); body != "answer" {
				t.Errorf("open %v, %s: %q", open, host, body)
			}
		}
		if resp, body := te.get("http://192.168.1.20" + path + "another-token"); resp.StatusCode != 404 {
			t.Errorf("open %v, unknown token: %d %q", open, resp.StatusCode, body)
		}
	}
}

// An address that is blocked for every website is blocked here too.
func TestConsoleAtTheAddressBlocksAddresses(t *testing.T) {
	te := newTestEngine(t)
	echoConsole(t, te)
	te.access(true, false)
	rule := func(action, cidr string) config.IPRule {
		return config.IPRule{ID: action, CIDR: cidr, Action: action}
	}
	set := func(rules ...config.IPRule) {
		t.Helper()
		if err := te.SetIPRules(rules); err != nil {
			t.Fatal(err)
		}
	}
	set(rule("deny", "127.0.0.0/8"))
	te.asks("192.168.1.20", "403")
	set(rule("deny", "127.0.0.0/8"), rule("allow", "127.0.0.1"))
	te.asks("192.168.1.20", "CONSOLE")
	one := rule("deny", "127.0.0.1")
	one.SiteID = "a" // for one website only
	set(one)
	te.asks("192.168.1.20", "CONSOLE")

	te.bans.mu.Lock()
	te.bans.bans[banKey(netip.MustParseAddr("127.0.0.1"))] = time.Now().Add(time.Hour)
	te.bans.mu.Unlock()
	set()
	te.asks("192.168.1.20", "403")
	set(rule("allow", "127.0.0.1"))
	te.asks("192.168.1.20", "CONSOLE")
}

func TestConsoleAccessSurvivesARestart(t *testing.T) {
	dir := shortTempDir(t)
	restart := func(te *testEngine) *testEngine {
		t.Helper()
		if te != nil {
			te.Shutdown(t.Context())
		}
		return startTestEngine(t, dir)
	}
	te := restart(nil)
	echoConsole(t, te)
	te.asks("192.168.1.20", "404") // nobody has said that it is open
	te.apply(snapshot("r1", []config.Site{fixed("a", "A", "a.test")}))
	te.access(true, false)
	te = restart(te)
	te.asks("192.168.1.20", "CONSOLE")
	te.asks("a.test", "A")
	te.access(false, false)
	te = restart(te)
	te.asks("192.168.1.20", "404")

	// Without a usable configuration no website leads to the console, so the address does,
	// except where Wabby never opened it.
	if err := os.WriteFile(filepath.Join(dir, "state", "snapshot.json"), []byte(`{"hash":"x","snapshot":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	te = restart(te)
	te.asks("192.168.1.20", "CONSOLE")
	te.asks("a.test", "404")
	te.access(false, true)
	te.asks("192.168.1.20", "404")

	// A copy that cannot be read opens nothing.
	if err := os.WriteFile(filepath.Join(dir, "state", consoleAccessFile), []byte(`{"open":true,`), 0o600); err != nil {
		t.Fatal(err)
	}
	te = restart(te)
	te.asks("192.168.1.20", "404")
}

func (te *testEngine) windowFile() string { return filepath.Join(te.dir, "ctl", door.WindowName) }

func (te *testEngine) openWindow() {
	te.t.Helper()
	if _, err := door.OpenWindow(te.windowFile()); err != nil {
		te.t.Fatal(err)
	}
	te.waitWindow(true)
}

func (te *testEngine) waitWindow(open bool) {
	te.t.Helper()
	for end := time.Now().Add(5 * time.Second); te.windowOpen() != open; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			te.t.Fatalf("the window did not become open = %v", open)
		}
	}
}

// refused says whether a request on this address gets no answer at all.
func refused(c *http.Client, url string) bool {
	resp, err := c.Get(url)
	if err == nil {
		resp.Body.Close()
	}
	return err != nil
}

// `wabby console open` leads to the console in every mode, whatever Wabby does with the address of
// the person, and to nothing else.
func TestWindowOpensTheConsole(t *testing.T) {
	te := newTestEngine(t)
	echoConsole(t, te)
	te.ca = newTestCA(t)
	if err := te.SetCertificates([]config.Certificate{te.ca.issue(t, "c", time.Now().Add(time.Hour), "a.test")}); err != nil {
		t.Fatal(err)
	}
	te.apply(snapshot("r1", []config.Site{fixed("a", "A", "a.test")}))
	te.access(false, true)
	deny := config.IPRule{ID: "d", CIDR: "127.0.0.0/8", Action: "deny"}
	drop := deny
	drop.Drop = true
	set := func(rules ...config.IPRule) {
		t.Helper()
		if err := te.SetIPRules(rules); err != nil {
			t.Fatal(err)
		}
	}
	ban := func(until time.Time) {
		te.bans.mu.Lock()
		te.bans.bans[banKey(netip.MustParseAddr("127.0.0.1"))] = until
		te.bans.mu.Unlock()
	}
	te.asks("192.168.1.20", "404")

	te.openWindow()
	for _, h := range []string{"192.168.1.20", "[fd00::6]:8080", "localhost"} {
		te.asks(h, "CONSOLE")
	}
	te.asks("unknown.test", "404")
	te.asks("a.test", "A")

	set(deny)
	te.asks("192.168.1.20", "CONSOLE")
	te.asks("a.test", "403")
	set()
	ban(time.Now().Add(time.Hour))
	te.asks("192.168.1.20", "CONSOLE")
	te.asks("a.test", "403")

	set(drop)
	te.asks("192.168.1.20", "CONSOLE")
	for _, u := range []string{"http://a.test/", "http://unknown.test/", "https://a.test/", "https://192.168.1.20/", "http://192.168.1.20" + acmeChallengePrefix + "token"} {
		if !refused(te.client(), u) {
			t.Errorf("%s got an answer in spite of the drop rule", u)
		}
	}

	// A connection from the time of the window leads nowhere after it, not even to a refusal.
	c, err := net.Dial("tcp", te.Addr("http"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(10 * time.Second))
	br := bufio.NewReader(c)
	send := func() error {
		io.WriteString(c, "GET / HTTP/1.1\r\nHost: 192.168.1.20\r\n\r\n")
		resp, err := http.ReadResponse(br, nil)
		if err == nil {
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
		}
		return err
	}
	if err := send(); err != nil {
		t.Fatal(err)
	}
	te.access(true, false) // the address stays open for others
	if err := door.CloseWindow(te.windowFile()); err != nil {
		t.Fatal(err)
	}
	te.waitWindow(false)
	if err := send(); err == nil {
		t.Error("a connection that a rule drops went on after the window")
	}
	if !refused(te.client(), "http://192.168.1.20/") {
		t.Error("the drop rule does not hold after the window")
	}
	set(deny)
	te.asks("192.168.1.20", "403")
	set()
	te.asks("192.168.1.20", "403") // the ban
	ban(time.Now().Add(-time.Second))
	te.asks("192.168.1.20", "CONSOLE")
	te.access(false, true)
	te.asks("192.168.1.20", "404")
}

// The window ends by itself, and an engine without any configuration knows it too.
func TestWindowEndsByItself(t *testing.T) {
	te := newTestEngine(t)
	echoConsole(t, te)
	w, err := door.OpenWindow(te.windowFile())
	if err != nil {
		t.Fatal(err)
	}
	w.Until = time.Now().Add(2 * time.Second)
	b, _ := json.Marshal(w)
	if err := os.WriteFile(te.windowFile(), b, 0o600); err != nil {
		t.Fatal(err)
	}
	te.waitWindow(true)
	te.asks("192.168.1.20", "CONSOLE")
	te.waitWindow(false)
	te.asks("192.168.1.20", "404")
}

// Checking or restoring a large backup takes long, so the console may; pages that strangers
// open may not hold a connection that long.
func TestAnswerLimits(t *testing.T) {
	limit := func(h *consoleHandler) time.Duration { return h.rp.Transport.(*http.Transport).ResponseHeaderTimeout }
	if got := limit(newConsoleHandler("x")); got != time.Hour {
		t.Errorf("the console may take %v", got)
	}
	if got := limit(newSignInHandler("x").consoleHandler); got != 5*time.Minute {
		t.Errorf("the sign-in page may take %v", got)
	}
}

// A website that leads back to this engine and sends an IP address as Host does not show the
// console at its own name.
func TestConsoleAtTheAddressIsNotForWebsites(t *testing.T) {
	te := newTestEngine(t)
	echoConsole(t, te)
	var sites []config.Site
	for _, policy := range []string{"upstream", "preserve"} {
		s := site(policy, []string{policy + ".test"}, proxyRoute("r", "/", "self"))
		s.Routes[0].Action.Proxy.HostPolicy = policy
		sites = append(sites, s)
	}
	te.apply(snapshot("r1", sites, pool("self", "http://"+te.Addr("http"))))
	check := func(when string) {
		t.Helper()
		for host, want := range map[string]int{"upstream.test": 404, "preserve.test": 508} {
			if resp, body := te.get("http://" + host + "/"); resp.StatusCode != want || strings.Contains(body, "CONSOLE") {
				t.Errorf("%s, %s: %d %q, want %d", when, host, resp.StatusCode, body, want)
			}
		}
	}
	te.access(false, true)
	check("closed")
	te.access(true, false)
	te.asks("192.168.1.20", "CONSOLE")
	check("open")
	te.access(false, true)
	te.openWindow()
	te.asks("192.168.1.20", "CONSOLE")
	check("window")
}

// An address with a drop rule gets nothing but the console while the window is open, also for
// requests that net/http or the first checks would answer.
func TestDroppedAddressGetsNoAnswerInTheWindow(t *testing.T) {
	te := newTestEngine(t)
	echoConsole(t, te)
	te.apply(snapshot("r1", []config.Site{fixed("a", "A", "a.test")}))
	raw := func(requests ...string) string {
		t.Helper()
		c, err := net.Dial("tcp", te.Addr("http"))
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(5 * time.Second))
		io.WriteString(c, strings.Join(requests, ""))
		b, err := io.ReadAll(c)
		if ne, ok := err.(net.Error); ok && ne.Timeout() {
			t.Errorf("%q: the connection stays open", requests)
		}
		return string(b)
	}
	const page = "GET / HTTP/1.1\r\nHost: 192.168.1.20\r\n\r\n"
	odd := map[string]string{ // and what everybody else gets
		"CONNECT a.test:443 HTTP/1.1\r\nHost: a.test:443\r\nConnection: close\r\n\r\n":           "400",
		"CONNECT 192.168.1.20:80 HTTP/1.1\r\nHost: 192.168.1.20:80\r\nConnection: close\r\n\r\n": "400",
		"GET / HTTP/1.1\r\nHost: a..test\r\nConnection: close\r\n\r\n":                           "400",
		"OPTIONS * HTTP/1.1\r\nHost: 192.168.1.20\r\nConnection: close\r\n\r\n":                  "200",
		"OPTIONS * HTTP/1.1\r\nHost: a.test\r\nConnection: close\r\n\r\n":                        "200",
		"GET * HTTP/1.1\r\nHost: 192.168.1.20\r\nConnection: close\r\n\r\n":                      "400",
		"garbage\r\n\r\n": "400",
		"GET / HTTP/1.1\r\nHost: 192.168.1.20\r\nHost: a.test\r\n\r\n": "400",
	}
	for req, want := range odd {
		if got := raw(req); !strings.HasPrefix(got, "HTTP/1.1 "+want+" ") {
			t.Errorf("without a rule, %q: %q, want %s", req, got, want)
		}
	}
	te.openWindow()
	if err := te.SetIPRules([]config.IPRule{{ID: "d", CIDR: "127.0.0.0/8", Action: "deny", Drop: true}}); err != nil {
		t.Fatal(err)
	}
	for req := range odd {
		if got := raw(req); got != "" {
			t.Errorf("%q got an answer in spite of the drop rule: %q", req, got)
		}
		// Nor after a request for the console on the same connection, which gets its own.
		if got := raw(page, page, req); strings.Count(got, "HTTP/1.1 ") != 2 || strings.Count(got, "CONSOLE") != 2 {
			t.Errorf("%q after two requests for the console: %q", req, got)
		}
	}
}

// While the engine is away, the rescue refuses the same addresses as the engine by the typed rules
// for every website.
func TestRescueFollowsTheSameRules(t *testing.T) {
	dir := t.TempDir()
	access, file := filepath.Join(dir, door.AccessName), filepath.Join(dir, "iprules.json")
	if err := os.WriteFile(access, []byte(`{"mode":"setup"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	rnd := rand.New(rand.NewPCG(1, 2))
	addr := func() netip.Addr {
		if rnd.IntN(3) == 0 {
			a := netip.MustParseAddr("2001:db8::").As16()
			a[7], a[15] = byte(rnd.IntN(2)), byte(rnd.IntN(2))
			return netip.AddrFrom16(a)
		}
		return netip.AddrFrom4([4]byte{198, 51, byte(rnd.IntN(2)), byte(rnd.IntN(2))})
	}
	denied := 0
	for range 200 {
		var rules []config.IPRule
		for i := range rnd.IntN(6) {
			ip := addr()
			p, _ := ip.Prefix(ip.BitLen() - []int{0, 1, 2, 8, 64, 128}[rnd.IntN(4)])
			r := config.IPRule{ID: fmt.Sprint(i), CIDR: p.String(), Action: []string{"allow", "deny"}[rnd.IntN(2)]}
			switch rnd.IntN(8) {
			case 0:
				r.SiteID = "a"
			case 1:
				r.ProfileID = "p"
			case 2:
				past := time.Now().Add(-time.Minute)
				r.ExpiresAt = &past
			case 3:
				r.CIDR, r.ListID = "", "list"
			case 4:
				r.Drop = r.Action == "deny"
			}
			rules = append(rules, r)
		}
		store := newIPRuleStore(nil)
		if err := store.set(rules); err != nil {
			t.Fatal(err)
		}
		if err := writeJSONAtomic(file, rules); err != nil {
			t.Fatal(err)
		}
		h := door.NewRescue(access, file, filepath.Join(dir, "window"), filepath.Join(dir, "none.sock"), slog.New(slog.DiscardHandler))
		for range 10 {
			ip := addr()
			r := httptest.NewRequest("GET", "http://192.168.1.20/", nil)
			r.RemoteAddr = netip.AddrPortFrom(ip, 4000).String()
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			want := http.StatusBadGateway // let through, but there is no console here
			if v, _ := store.verdict(ip, "", ""); v == "deny" {
				want = http.StatusServiceUnavailable
				denied++
			}
			if w.Code != want {
				t.Fatalf("%s with %s: %d, want %d", ip, mustJSON(rules), w.Code, want)
			}
		}
	}
	if denied < 100 {
		t.Errorf("only %d of the addresses were denied", denied)
	}
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

package engine

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/config"
)

// A browser goes on to send the session of the console to a name that led there before. No app may see
// it, nor a service that is asked who a visitor is.
func TestConsoleCookiesAreForTheConsole(t *testing.T) {
	te := newTestEngine(t)
	ln, err := net.Listen("unix", filepath.Join(te.dir, "ctl", "console.sock"))
	if err != nil {
		t.Fatal(err)
	}
	cookies := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, r.Header["Cookie"]) })
	console := &http.Server{Handler: cookies}
	go console.Serve(ln)
	t.Cleanup(func() { console.Close() })
	app := httptest.NewServer(cookies)
	defer app.Close()
	asked := make(chan string, 1)
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { asked <- fmt.Sprint(r.Header["Cookie"]) }))
	defer service.Close()

	toConsole := config.Route{ID: "r", Match: config.Match{Path: "/", PathType: config.PathPrefix}, Action: config.Action{Type: config.ActionConsole, Console: &config.ConsoleAction{}}}
	guarded := site("guarded", []string{"guarded.test"}, toConsole)
	guarded.AccessPolicyID = "service"
	snap := snapshot("r1", []config.Site{site("app", []string{"app.test"}, proxyRoute("r", "/", "app")), site("console", []string{"console.test"}, toConsole),
		site("own", []string{"own.test"}, proxyRoute("r", "/", "own")), guarded,
		site("beside", []string{"beside.test"}, proxyRoute("r", "/", "own"))}, pool("app", app.URL), pool("own", app.URL))
	snap.AccessPolicies = []config.AccessPolicy{{ID: "service", Name: "Service", Type: "forward", Forward: &config.ForwardAuth{URL: service.URL}}}
	snap.Global.ConsoleID = "0a1b"
	snap.Global.ConsolePools = []string{"own"} // it stands for the console's own port
	snap.Global.ConsoleSites = []string{"own"}
	te.apply(snap)

	// The app may be another Wabby, of this version or an older one. It gets its own cookies.
	const all = "a=1; wabby_session_0a1b=secret; wabby_session_0a1bc=2; wabby_session_ffff=3; wabby_browser_0a1b=mark; wabby_browser_ffff=4; wabby_session=5; b=3"
	const app1 = "[a=1; wabby_session_0a1bc=2; wabby_session_ffff=3; wabby_browser_ffff=4; wabby_session=5; b=3]"
	for host, want := range map[string]string{"app.test": app1, "beside.test": app1, "console.test": "[" + all + "]", "own.test": "[" + all + "]", "guarded.test": "[" + all + "]"} {
		if _, got := te.get("http://"+host+"/", "Cookie", all); got != want {
			t.Errorf("%s gets %q, want %q", host, got, want)
		}
	}
	if got := <-asked; got != app1 {
		t.Errorf("the service gets %q, want %q", got, app1)
	}
	if _, got := te.get("http://app.test/", "Cookie", "wabby_session_0a1b=secret"); got != "[]" {
		t.Errorf("only the session: %q", got)
	}
	// Until the console told it which cookies are its own, the engine lets none of them pass.
	snap.Revision, snap.Global.ConsoleID = "r2", ""
	te.apply(snap)
	if _, got := te.get("http://app.test/", "Cookie", "wabby_session_0a1b=secret; b=3; wabby_browser_0a1b=mark"); got != "[b=3]" {
		t.Errorf("without an ID: %q", got)
	}
}

// A pool that led to the console's own port when it was published must not lead elsewhere later.
func TestPoolOfTheConsoleStaysHere(t *testing.T) {
	for addr, here := range map[string]bool{"127.0.0.1:8090": true, "[::1]:8090": true, "0.0.0.0:8090": true, "[::]:8090": true, "192.0.2.9:8090": false, "[2001:db8::9]:8090": false, "x": false} {
		if err := onlyHere("tcp", addr, nil); (err == nil) != here {
			t.Errorf("%s: %v", addr, err)
		}
	}
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	p := &poolRT{cfg: &config.Pool{}, console: true, consoleAt: []string{"198.51.100.7:8090"}}
	tr := p.transport(&config.ProxyAction{ConnectTimeoutSec: 1})
	if _, err := tr.DialContext(t.Context(), "tcp", "198.51.100.7:8090"); err != nil && strings.Contains(err.Error(), "not at this address") {
		t.Errorf("an address of the console: %v", err)
	}
	if c, err := tr.DialContext(t.Context(), "tcp", server.Listener.Addr().String()); err != nil {
		t.Errorf("this machine: %v", err)
	} else {
		c.Close()
	}
	if _, err := tr.DialContext(t.Context(), "tcp", "192.0.2.9:8090"); err == nil || !strings.Contains(err.Error(), "not at this address") {
		t.Errorf("a connection to another machine: %v", err)
	}
}

// A limit of all connections, set too low or filled by strangers, must not take the way back in.
func TestConnectionLimitAndTheWindow(t *testing.T) {
	te := newTestEngine(t)
	echoConsole(t, te)
	snap := snapshot("r1", []config.Site{fixed("a", "A", "a.test")})
	snap.Global.MaxConnections = 1
	te.apply(snap)
	te.access(false, true)
	silent := func() net.Conn {
		c, err := net.Dial("tcp", te.Addr("http"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
	first := silent()
	waitFor(t, "the limit", func() bool { return te.conns.Load() == 1 })
	ask := func(host string) string {
		c := te.client()
		req, _ := http.NewRequest("GET", "http://"+host+"/", nil)
		resp, err := c.Do(req)
		if err != nil {
			return "closed"
		}
		resp.Body.Close()
		return fmt.Sprint(resp.StatusCode)
	}
	if got := ask("192.0.2.20"); got != "closed" {
		t.Errorf("without the command: %s", got)
	}
	te.openWindow()
	for range spareConns + 20 {
		silent()
	}
	waitFor(t, "the spare connections", func() bool { return te.spare.Len() == spareConns })
	for range 5 {
		if got := ask("192.0.2.20"); got != "200" {
			t.Errorf("with the command: %s", got)
		}
	}
	if got := ask("a.test"); got != "closed" {
		t.Errorf("a website beyond the limit: %s", got)
	}
	if n := te.spare.Len(); n > spareConns {
		t.Errorf("%d spare connections", n)
	}
	for _, e := range te.events.after(0, 100) {
		if e.RuleID == "drop" {
			t.Errorf("reported as blocked by an IP rule: %+v", e)
		}
	}
	first.Close()
	waitFor(t, "room for a website", func() bool { return ask("a.test") == "200" })
}

// While the space is full, requests do not have all stored uploads looked through again and again.
func TestFullSpaceIsNotSearchedForEveryRequest(t *testing.T) {
	const mb = 1 << 20
	s, wait := testSpace(4 * mb)
	var files []*heldFile
	for _, who := range []string{"a", "b", "c", "d"} {
		f := s.file(who, mb)
		f.since = s.now().Add(-time.Minute)
		if err := s.take(f, mb); err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	if err := s.take(s.file("new", mb), 64<<10); err != errHeldFull {
		t.Fatalf("a full space: %v", err)
	}
	files[2].recent = [3]int64{} // it is slow now
	if err := s.take(s.file("new", mb), 64<<10); err != errHeldFull || files[2].ended {
		t.Errorf("searched again at once: %v", err)
	}
	wait(searchEvery)
	if err := s.take(s.file("new", mb), 64<<10); err != nil || !files[2].ended {
		t.Errorf("a moment later: %v", err)
	}
}

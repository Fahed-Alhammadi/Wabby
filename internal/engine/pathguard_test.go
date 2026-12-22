package engine

import (
	"bufio"
	"fmt"
	"github.com/fahed-alhammadi/wabby/internal/config"
	"github.com/fahed-alhammadi/wabby/internal/control"
	"golang.org/x/crypto/bcrypt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// raw sends a request target exactly as written, which a normal client would tidy up first.
func (te *testEngine) raw(host, target string, hdr ...string) (int, string) {
	te.t.Helper()
	c, err := net.Dial("tcp", te.Addr("http"))
	if err != nil {
		te.t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(10 * time.Second))
	fmt.Fprintf(c, "GET %s HTTP/1.1\r\nHost: %s\r\n", target, host)
	for i := 0; i+1 < len(hdr); i += 2 {
		fmt.Fprintf(c, "%s: %s\r\n", hdr[i], hdr[i+1])
	}
	io.WriteString(c, "\r\n")
	resp, err := http.ReadResponse(bufio.NewReader(c), nil)
	if err != nil {
		te.t.Fatalf("%s: %v", target, err)
	}
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// detours are other spellings of /admin/secret.html that some server behind Wabby, or Wabby's
// own file server, reads as that path.
var detours = []string{"//admin/secret.html", "///admin/secret.html", "/x/..;/admin/secret.html", "/;a=b/admin/secret.html", "/admin;x/secret.html",
	"/%61dmin;/secret.html", "/ADMIN/secret.html", "/Admin/secret.html", "/%2561dmin/secret.html", "/x/%252e%252e/admin/secret.html", "/admin./secret.html",
	"/%2561dmin/%25", "/%2561dmin%253Fx", "/admin%20/secret.html", "/x%253F/%252e%252e/admin/secret.html", "/admin%3Fx", "/x/..%20/admin/secret.html",
	"//admin/index.php/%252e%252e/%252e%252e/%252e%252e/x", "/admin/%2525252525252e", "//admin/", "/admin;/", "/./admin/secret.html", "/x/../admin/secret.html"}

// A policy on a route holds however the path is written: for files, PHP and apps, with a password
// or a sign-in service, and whether the rest of the website is open or has another policy.
func TestPolicyOnARouteCannotBeWalkedAround(t *testing.T) {
	te := newTestEngine(t)
	te.writeFile("files/index.html", "public")
	te.writeFile("files/admin/secret.html", "SECRET")
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) { io.WriteString(w, "APP "+q.RequestURI) }))
	defer app.Close()
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) { w.WriteHeader(401) }))
	defer auth.Close()
	hash, _ := bcrypt.GenerateFromPassword([]byte("pw"), bcrypt.MinCost)
	user := func(n string) []config.BasicUser { return []config.BasicUser{{Username: n, Hash: string(hash)}} }
	with := func(rt config.Route, policy string) config.Route { rt.AccessPolicyID = policy; return rt }
	php := func(id, path string) config.Route {
		return config.Route{ID: id, Match: config.Match{Path: path, PathType: config.PathPrefix}, Action: config.Action{Type: config.ActionFastCGI,
			FastCGI: &config.FastCGIAction{Address: "127.0.0.1:9", ScriptRoot: "/x", Root: te.sites + "/files", Index: "index.php"}}}
	}
	var sites []config.Site
	for i, c := range [][2]string{{"", "admins"}, {"", "service"}, {"family", "admins"}} {
		sites = append(sites,
			site(fmt.Sprint("files", i), []string{fmt.Sprintf("files%d.test", i)}, with(staticRoute("r", "/", te.sites+"/files"), c[0]), with(staticRoute("a", "/admin", te.sites+"/files"), c[1])),
			site(fmt.Sprint("php", i), []string{fmt.Sprintf("php%d.test", i)}, with(php("r", "/"), c[0]), with(php("a", "/admin"), c[1])),
			site(fmt.Sprint("app", i), []string{fmt.Sprintf("app%d.test", i)}, with(proxyRoute("r", "/", "p"), c[0]), with(proxyRoute("a", "/admin", "p"), c[1])))
	}
	sites = append(sites, site("free", []string{"free.test"}, proxyRoute("r", "/", "p"), proxyRoute("a", "/admin", "p")))
	whole := site("whole", []string{"whole.test"}, with(proxyRoute("r", "/", "p"), "admins"), with(proxyRoute("open", "/public", "p"), "none"))
	snap := snapshot("r1", append(sites, whole), pool("p", app.URL))
	snap.AccessPolicies = []config.AccessPolicy{{ID: "admins", Name: "Admins", Type: "basic", Users: user("boss")}, {ID: "family", Name: "Family", Type: "basic", Users: user("jane")},
		{ID: "service", Name: "Service", Type: "forward", Forward: &config.ForwardAuth{URL: auth.URL}}}
	te.apply(snap)
	const jane = "Basic amFuZTpwdw=="
	for i := range 3 {
		for _, kind := range []string{"files", "php", "app"} {
			host := fmt.Sprintf("%s%d.test", kind, i)
			hdr := []string{"Accept", "*/*"}
			if i == 2 {
				hdr = append(hdr, "Authorization", jane)
			}
			for _, d := range append([]string{"/admin/secret.html"}, detours...) {
				if code, body := te.raw(host, d, hdr...); code < 400 || strings.Contains(body, "SECRET") || strings.Contains(body, "APP") {
					t.Errorf("%s%s: %d %.60s", host, d, code, body)
				}
			}
		}
	}
	for _, d := range []string{"/public/..;/x", "/public/%252e%252e/x", "/public;/%2e%2e/x", "/public/%252e%252e/x/%25"} {
		if code, body := te.raw("whole.test", d); code < 400 {
			t.Errorf("out of the open part with %s: %d %s", d, code, body)
		}
	}
	// Odd but harmless paths still reach the app, also on a website with a policy.
	for _, p := range []string{"/", "/proxy/https://example.com/a", "/a//b", "/a;v=1/b", "/Administration", "/100%25", "/x/administrator", "/wiki/50%25_off", "/Files/Read%20Me.TXT", "/a/b.", "/%D8%B9%D8%B1%D8%A8%D9%8A"} {
		if code, body := te.raw("app0.test", p); code != 200 {
			t.Errorf("a harmless path %s: %d %.60s", p, code, body)
		}
	}
	if code, _ := te.raw("whole.test", "/public/A//b"); code != 200 {
		t.Errorf("a path in the open part: %d", code)
	}
	if code, _ := te.raw("free.test", "//ADMIN;x//y"); code != 200 {
		t.Errorf("a website without a policy: %d", code)
	}
}

// A route can be written with capitals, with a slash at the end, as one exact path or as a
// pattern. An app may answer its page under a neighbouring path all the same.
func TestPolicyHoldsForNeighbouringPaths(t *testing.T) {
	te := newTestEngine(t)
	te.writeFile("files/secret/index.html", "SECRET")
	te.writeFile("files/report.html", "SECRET")
	te.writeFile("files/report.html.gz", "SECRET")
	te.writeFile("files/wp-login.php", "SECRET")
	te.writeFile("files/admin/index.php", "SECRET")
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		io.WriteString(w, "APP user="+q.Header.Get("X-Forwarded-User"))
	}))
	defer app.Close()
	hash, _ := bcrypt.GenerateFromPassword([]byte("pw"), bcrypt.MinCost)
	route := func(kind, id, path, pathType, policy string) config.Route {
		rt := config.Route{ID: id, Match: config.Match{Path: path, PathType: pathType}, AccessPolicyID: policy}
		switch kind {
		case "app":
			rt.Action = proxyRoute(id, path, "p").Action
		case "files":
			rt.Action = staticRoute(id, path, te.sites+"/files").Action
		case "php":
			rt.Action = config.Action{Type: config.ActionFastCGI, FastCGI: &config.FastCGIAction{Address: "127.0.0.1:9", ScriptRoot: "/x", Root: te.sites + "/files", Index: "index.php"}}
		}
		return rt
	}
	cases := []struct {
		kind, path, pathType string
		closed, open         []string
	}{
		{"app", "/System", config.PathPrefix, []string{"/system", "/system/users", "/SYSTEM/x", "/System/x"}, []string{"/", "/systems", "/other"}},
		{"app", "/admin/", config.PathPrefix, []string{"/admin", "/Admin", "/admin/", "/admin/x"}, []string{"/", "/administrator"}},
		{"app", "/admin", config.PathExact, []string{"/admin", "/admin/", "/ADMIN"}, []string{"/", "/admin/x"}},
		{"app", "^/Admin", config.PathRegex, []string{"/admin", "/ADMIN/x", "/Admin"}, []string{"/", "/x/admin"}},
		{"app", "/login.php", config.PathExact, []string{"/login.php/x", "/login.php/", "/Login.php"}, []string{"/", "/login.phpx"}},
		{"app", "/admin", config.PathPrefix, []string{"/index.php/admin/users", "/index.php/Admin", "/INDEX.PHP/admin", "/admin/x"}, []string{"/index.php/news", "/index.php"}},
		{"app", `^/(wp-login|xmlrpc)\.php$`, config.PathRegex, []string{"/wp-login.php", "/wp-login.php/x", "/xmlrpc.php/%C4%B0"}, []string{"/", "/index.php/x"}},
		{"app", `\.php$`, config.PathRegex, []string{"/x.php", "/x.php/y"}, []string{"/", "/style.css", "/api/x", "/blog/"}},
		{"app", `\.html$`, config.PathRegex, []string{"/x.html", "/x.html.gz"}, []string{"/", "/style.css", "/blog/"}},
		{"php", `^/admin/.*\.php$`, config.PathRegex, []string{"/admin/", "/admin/index.php"}, nil},
		{"php", "/admin", config.PathPrefix, []string{"/index.php/admin/x", "/admin/"}, nil},
		{"php", "/wp-login.php", config.PathExact, []string{"/wp-login.php", "/wp-login.php/", "/wp-login.php/x"}, nil},
		{"php", "/admin/index.php", config.PathExact, []string{"/admin/", "/admin/index.php/x"}, nil},
		{"files", "/secret/index.html", config.PathExact, []string{"/secret/", "/secret/index.html"}, nil},
		{"files", "/report.html", config.PathExact, []string{"/report.html.gz", "/report.html"}, nil},
	}
	var sites []config.Site
	for i, c := range cases {
		sites = append(sites, site(fmt.Sprint("s", i), []string{fmt.Sprintf("s%d.test", i)}, route(c.kind, "r", "/", config.PathPrefix, ""), route(c.kind, "a", c.path, c.pathType, "admins")))
	}
	snap := snapshot("r1", sites, pool("p", app.URL))
	snap.AccessPolicies = []config.AccessPolicy{{ID: "admins", Name: "Admins", Type: "basic", Users: []config.BasicUser{{Username: "boss", Hash: string(hash)}}}}
	te.apply(snap)
	for i, c := range cases {
		host := fmt.Sprintf("s%d.test", i)
		for _, p := range c.closed {
			if code, body := te.raw(host, p); code != 401 || strings.Contains(body, "SECRET") || strings.Contains(body, "APP") {
				t.Errorf("%s %s %s, asked for %s: %d %.60s", c.kind, c.pathType, c.path, p, code, body)
			}
			// With the right password the page opens as usual.
			if code, _ := te.raw(host, p, "Authorization", "Basic Ym9zczpwdw=="); code == 401 || code == 400 || c.kind == "app" && code != 200 {
				t.Errorf("%s %s, asked for %s with the password: %d", c.kind, c.path, p, code)
			}
		}
		for _, p := range c.open {
			if code, body := te.raw(host, p); code != 200 {
				t.Errorf("%s %s, a free path %s: %d %.60s", c.kind, c.path, p, code, body)
			}
		}
	}
}

// Open routes for some files must not open what lies behind other policies, and the order that
// somebody chose for their routes still counts.
func TestOpenPatternDoesNotOpenProtectedPages(t *testing.T) {
	te := newTestEngine(t)
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		io.WriteString(w, "APP claim="+q.Header.Get("Remote-User"))
	}))
	defer app.Close()
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) { w.WriteHeader(401) }))
	defer auth.Close()
	hash, _ := bcrypt.GenerateFromPassword([]byte("pw"), bcrypt.MinCost)
	css := config.Route{ID: "css", Match: config.Match{Path: `\.(css|js|png|gz)$`, PathType: config.PathRegex}, Action: proxyRoute("css", "/", "p").Action, AccessPolicyID: "none"}
	with := func(rt config.Route, policy string) config.Route { rt.AccessPolicyID = policy; return rt }
	snap := snapshot("r1", []config.Site{
		site("a", []string{"a.test"}, with(proxyRoute("r", "/", "p"), "family"), css, with(proxyRoute("adm", "/admin", "p"), "admins")),
		site("c", []string{"c.test"}, with(proxyRoute("r", "/", "p"), "none"), config.Route{ID: "e", Match: config.Match{Path: "/area", PathType: config.PathExact}, Action: proxyRoute("e", "/", "p").Action},
			with(proxyRoute("adm", "/area/", "p"), "admins"), config.Route{ID: "l", Match: config.Match{Path: "/login.php", PathType: config.PathExact}, Action: proxyRoute("l", "/", "p").Action, AccessPolicyID: "admins"}),
		site("d", []string{"d.test"}, with(proxyRoute("r", "/", "p"), "family"), with(proxyRoute("dav", "/remote.php", "p"), "none"), with(proxyRoute("ocs", "/ocs", "p"), "none"),
			with(proxyRoute("api", "/api", "p"), "none"), with(proxyRoute("s", "/index.php/s", "p"), "none")),
		site("b", []string{"b.test"}, with(proxyRoute("r", "/", "p"), "none"), with(proxyRoute("adm", "/admin", "p"), "service")),
	}, pool("p", app.URL))
	basic := func(id, user string) config.AccessPolicy {
		return config.AccessPolicy{ID: id, Name: id, Type: "basic", Users: []config.BasicUser{{Username: user, Hash: string(hash)}}}
	}
	snap.AccessPolicies = []config.AccessPolicy{basic("admins", "boss"), basic("family", "jane"),
		{ID: "service", Name: "Service", Type: "forward", Forward: &config.ForwardAuth{URL: auth.URL, CopyResponseHeaders: []string{"Remote-User"}}}}
	te.apply(snap)
	for _, p := range []string{"/admin/users;x.css", "/admin/users%253Bx.css", "/admin/index.php/x.css", "/users;x.css", "//admin/users"} {
		if code, body := te.raw("a.test", p); code < 400 {
			t.Errorf("%s: %d %s", p, code, body)
		}
	}
	for _, p := range []string{"/a.css", "/admin/a.css", "/admin/backup.gz", "/x//a.css", "/admin/x/A%20b.png"} {
		if code, _ := te.raw("a.test", p); code != 200 {
			t.Errorf("an open file %s: %d", p, code)
		}
	}
	// The people of each part still get in with one password.
	for p, who := range map[string]string{"/": "amFuZTpwdw==", "/photos/": "amFuZTpwdw==", "/admin": "Ym9zczpwdw==", "/admin/": "Ym9zczpwdw==", "/admin/users/1": "Ym9zczpwdw=="} {
		if code, _ := te.raw("a.test", p, "Authorization", "Basic "+who); code != 200 {
			t.Errorf("%s with its own password: %d", p, code)
		}
	}
	// An open page next to a protected area does not end the search for a policy.
	for _, p := range []string{"/area/", "/area/x"} {
		if code, _ := te.raw("c.test", p); code != 401 {
			t.Errorf("%s: %d", p, code)
		}
	}
	for _, p := range []string{"//area/", "/area;/", "/area/;", "/area/;v=1", "/index.php/area/", "/Area/", "/login.php/%252e%252e/x", "/login.php%3Fx.php", "/x/%252e%252e/y"} {
		if code, body := te.raw("c.test", p); code < 400 {
			t.Errorf("%s: %d %s", p, code, body)
		}
	}
	for _, p := range []string{"/area", "/", "/x/What%3F.mp3", "/a%3Bb.txt", "/50%25%20off/a%23b"} {
		if code, _ := te.raw("c.test", p); code != 200 {
			t.Errorf("an open page %s: %d", p, code)
		}
	}
	// Apps on a phone sign in to the app itself, through open script routes of a protected website.
	for _, p := range []string{"/remote.php/dav/files/jane/notes.txt", "/remote.php/dav/files/jane/What%3F%3B%20a//b.txt", "/remote.php/dav/x.php/y", "/ocs/v2.php/cloud/user", "/api/greader.php/accounts/ClientLogin",
		"/index.php/s/AbC123", "/index.php/s/AbC123/download/", "/remote.php"} {
		if code, body := te.raw("d.test", p); code != 200 {
			t.Errorf("an open script %s: %d %s", p, code, body)
		}
	}
	for _, p := range []string{"/", "/index.php", "/index.php/settings/admin", "/index.php/apps/files", "//remote.php/dav", "/remote.php/%252e%252e/index.php"} {
		if code, _ := te.raw("d.test", p); code != 401 && code != 400 {
			t.Errorf("the protected rest, %s: %d", p, code)
		}
	}
	// Nobody can claim a name on the open part either.
	if code, body := te.raw("b.test", "/api/x", "Remote-User", "admin"); code != 200 || body != "APP claim=" {
		t.Errorf("a made-up name reached the app: %d %s", code, body)
	}
	te.apply(func() *config.Snapshot {
		s := *snap
		s.Revision = "r2"
		s.Global.TrustedProxies = []string{"127.0.0.0/8"}
		return &s
	}())
	if code, body := te.raw("b.test", "/api/x", "Remote-User", "admin"); code != 200 || body != "APP claim=" {
		t.Errorf("a made-up name came through a trusted proxy: %d %s", code, body)
	}
	if code, _ := te.raw("a.test", "/"+strings.Repeat("a", 9000)); code != 400 {
		t.Errorf("a very long path: %d", code)
	}
}

// An app that learns the name from X-Forwarded-User must not be left without it.
func TestVisitorCannotHaveTheirNameRemoved(t *testing.T) {
	te := newTestEngine(t)
	up := echoUpstream(t)
	hash, _ := bcrypt.GenerateFromPassword([]byte("pw"), bcrypt.MinCost)
	te.apply(shieldSnapshot(te, up.URL, profile("std", "off"), func(s *config.Snapshot) {
		s.AccessPolicies = []config.AccessPolicy{{ID: "team", Name: "team", Type: "basic", Users: []config.BasicUser{{Username: "jane", Hash: string(hash)}}}}
		s.Sites[0].AccessPolicyID = "team"
	}))
	if code, body := te.raw("s.test", "/", "Authorization", "Basic amFuZTpwdw==", "Connection", "keep-alive, X-Forwarded-User"); code != 200 || !strings.Contains(body, "user=jane") {
		t.Errorf("%d %s", code, body)
	}
}

func TestOpenPathCannotBeLeft(t *testing.T) {
	r := newSignInRig(t)
	for _, p := range []string{"/api/..;/admin", "/api/;/..;/x", "/api/%252e%252e/admin", "/api/%25252e%25252e/admin", "/api;/../x", "/api/..%3b/admin", "/api/%2e%2e;x/admin", "/api/%252e%252e/admin/%25"} {
		if code, body := r.raw("app.test", p, "Accept", "*/*"); code < 400 || strings.Contains(body, "user=") {
			t.Errorf("%s: %d %.80s", p, code, body)
		}
	}
	for _, p := range []string{"/api/v3/series", "/api//v3", "/api/x%20y", "/api/a.b", "/api/Invoice%3B%20March.pdf", "/api/What%3F.mp3", "/api/100%25"} {
		if code, _ := r.raw("app.test", p); code != 200 {
			t.Errorf("%s: %d", p, code)
		}
	}
}

func TestSignInAnswersArePrivateOnTheWay(t *testing.T) {
	r := newSignInRig(t)
	jane := r.in("v-jane", "photos.test")
	for cc, want := range map[string]string{"": "private", "max-age=60": "max-age=60, private", "no-store": "no-store", "private, max-age=5": "private, max-age=5", "public, max-age=60": "max-age=60, private", "s-maxage=9": "private", "Public , max-age=60, immutable": "max-age=60, immutable, private", `private="x-a", max-age=1`: "max-age=1, private"} {
		resp, _ := r.get("https://photos.test/p.jpg?cc="+url.QueryEscape(cc), "Cookie", jane)
		if got := resp.Header.Get("Cache-Control"); got != want {
			t.Errorf("%q became %q, want %q", cc, got, want)
		}
	}
}

func TestSignInLateAndSideBySide(t *testing.T) {
	r := newSignInRig(t)
	// Two tabs restored at once: neither request carries the value yet, the last one wins.
	q1, _ := r.ask("https://app.test/one")
	q2, try2 := r.ask("https://app.test/two")
	resp := r.redeem("app.test", r.ticket("v-jane", q1, nil), try2)
	if resp.StatusCode != 302 || resp.Header.Get("Location") != "/one" || setCookie(resp, cookieIn) != nil {
		t.Errorf("the first tab: %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if resp = r.redeem("app.test", r.ticket("v-jane", q2, nil), try2); setCookie(resp, cookieIn) == nil {
		t.Error("the second tab is not signed in")
	}
	// A ticket that is late or used starts over by itself.
	resp = r.redeem("app.test", r.ticket("v-jane", q2, lateTicket), try2)
	if resp.StatusCode != 302 || resp.Header.Get("Location") != "/two" || setCookie(resp, cookieIn) != nil {
		t.Errorf("a late ticket: %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	// The value lives long enough for a tab that is left open over lunch.
	resp, _ = r.do("GET", "https://app.test/", nil, page...)
	if c := setCookie(resp, cookieTry); c.MaxAge < 8*3600 {
		t.Errorf("the value lives for %d seconds", c.MaxAge)
	}
}

func TestSignInIdentityCannotBeRemoved(t *testing.T) {
	r := newSignInRig(t)
	jane := r.in("v-jane", "photos.test")
	if code, body := r.raw("photos.test", "/x", "Cookie", jane, "Connection", "Remote-User, Remote-Groups, X-Forwarded-User"); code != 200 || !strings.HasPrefix(body, "user=jane|") || !strings.Contains(body, "groups=Family") {
		t.Errorf("%d %s", code, body)
	}
}

func TestSignInSameAppInAnotherSpelling(t *testing.T) {
	r := newSignInRig(t)
	for _, u := range [][2]string{{"http://app", "http://APP:80"}, {"https://app", "https://app:443/"}, {"http://app.:80", "http://app"}} {
		r.snap.Pools = []config.Pool{pool("p", u[0]), pool("p2", u[1])}
		b := behindSignIn(r.snap)
		a := config.AppAddresses(r.snap, &r.snap.Sites[3].Routes[0])
		if len(a) != 1 || !b[a[0]] {
			t.Errorf("%v: not seen as the same app: %v %v", u, a, b)
		}
	}
}

func TestSignInWithoutAPlaceForTheKey(t *testing.T) {
	s, err := newVisitorStore("/nonexistent/folder")
	if err != nil {
		t.Fatalf("the engine would not start: %v", err)
	}
	s.apply(control.VisitorList{Visitors: []control.Visitor{{ID: "v"}}})
	ms := time.Now().UnixMilli()
	if _, _, ok := s.identify(s.seal(claims{Visitor: "v", Host: "h", At: ms, Renewed: ms, Ends: ms + 1e6}), "h", time.Now()); !ok {
		t.Error("signing in does not work without a stored key")
	}
}

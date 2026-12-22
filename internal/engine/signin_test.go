package engine

import (
	"crypto/ed25519"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/config"
	"github.com/fahed-alhammadi/wabby/internal/control"
	"github.com/fahed-alhammadi/wabby/internal/signin"
)

// signInRig is an engine with a sign-in page at login.test and two apps behind it: app.test
// (everybody of Family, /admin only for Admins, /api open) and photos.test (every visitor).
// The same app as app.test is also reachable at open.test, without a sign-in.
type signInRig struct {
	*testEngine
	key  ed25519.PrivateKey
	snap *config.Snapshot
	page func(w http.ResponseWriter, r *http.Request) // the console's sign-in page
	stop func()                                       // the console goes away
	n    int
}

const family, admins = "g-family", "g-admins"

func newSignInRig(t *testing.T) *signInRig {
	te := newTestEngine(t)
	r := &signInRig{testEngine: te}
	pub, priv, _ := ed25519.GenerateKey(nil)
	r.key = priv
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if cc := q.URL.Query().Get("cc"); cc != "" {
			w.Header().Set("Cache-Control", cc)
		}
		fmt.Fprintf(w, "user=%s|name=%s|mail=%s|groups=%s|cookie=%s|%s", q.Header.Get("Remote-User"), q.Header.Get("Remote-Name"),
			q.Header.Get("Remote-Email"), q.Header.Get("Remote-Groups"), q.Header.Get("Cookie"), q.URL.Path)
	}))
	t.Cleanup(up.Close)
	te.ca = newTestCA(t)
	exp := time.Now().Add(time.Hour)
	names := []string{"login.test", "app.test", "photos.test", "open.test"}
	if err := te.SetCertificates([]config.Certificate{te.ca.issue(t, "c", exp, names...)}); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", te.signInSocket())
	if err != nil {
		t.Fatal(err)
	}
	r.page = func(w http.ResponseWriter, q *http.Request) { io.WriteString(w, "sign-in page "+q.URL.Path) }
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) { r.page(w, q) })}
	go srv.Serve(ln)
	r.stop = func() { srv.Close() }
	t.Cleanup(r.stop)

	cached := func(id string) config.Route {
		rt := proxyRoute(id, "/", "p")
		rt.Action.Proxy.Cache = &config.Cache{TTLSec: 60}
		return rt
	}
	admin := proxyRoute("admin", "/admin", "p")
	admin.AccessPolicyID = "admins"
	app := site("app", []string{"app.test"}, cached("r"), admin)
	app.AccessPolicyID = "family"
	photos := site("photos", []string{"photos.test"}, cached("r"))
	photos.AccessPolicyID = "all"
	login := site("login", []string{"login.test"}, config.Route{ID: "r", Match: config.Match{Path: "/", PathType: config.PathPrefix},
		Action: config.Action{Type: config.ActionSignIn, SignIn: &config.SignInAction{}}})
	open := site("open", []string{"open.test"}, proxyRoute("r", "/", "p2"))
	p := profile("std", "off")
	p.AutoBan = &config.AutoBan{Threshold: 3, WindowSec: 60, BanSec: 60}
	s := snapshot("r1", []config.Site{app, photos, login, open}, pool("p", up.URL), pool("p2", up.URL))
	for i := range s.Sites {
		s.Sites[i].TLS.Enabled = true
	}
	s.Sites[2].TLS.RedirectHTTP = true
	s.Sites[2].ProfileID = "std"
	s.Profiles = []config.SecurityProfile{p}
	s.Global.SignIn = &config.SignInPage{URL: "https://login.test", PublicKey: base64.StdEncoding.EncodeToString(pub)}
	s.AccessPolicies = []config.AccessPolicy{
		{ID: "family", Name: "Family", Type: config.PolicySignIn, SignIn: &config.SignInPolicy{Groups: []string{family}, OpenPaths: []string{"/api"}}},
		{ID: "admins", Name: "Admins", Type: config.PolicySignIn, SignIn: &config.SignInPolicy{Groups: []string{admins}}},
		{ID: "all", Name: "All", Type: config.PolicySignIn, SignIn: &config.SignInPolicy{Everyone: true}},
	}
	r.snap = s
	te.apply(s)
	r.visitors(nil)
	return r
}

func (r *signInRig) visitors(change func(*control.VisitorList)) {
	r.t.Helper()
	l := control.VisitorList{IdleSec: 7 * 86400, Groups: map[string]string{family: "Family", admins: "Admins"}, Ended: map[string]int64{},
		Visitors: []control.Visitor{{ID: "v-jane", Username: "jane", Name: "Jane Dö", Email: "jane@example.com", Groups: []string{family}},
			{ID: "v-fred", Username: "fred", Groups: []string{family, admins}}}}
	if change != nil {
		change(&l)
	}
	if err := r.Engine.visitors.set(l); err != nil {
		r.t.Fatal(err)
	}
}

var page = []string{"Accept", "text/html", "Sec-Fetch-Mode", "navigate", "Sec-Fetch-Dest", "document"}

func setCookie(resp *http.Response, name string) *http.Cookie {
	for _, c := range resp.Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// ask opens a page without being signed in and returns the redirect's query and the try cookie.
func (r *signInRig) ask(u string, hdr ...string) (url.Values, string) {
	r.t.Helper()
	resp, _ := r.do("GET", u, nil, append(append([]string{}, page...), hdr...)...)
	loc, _ := url.Parse(resp.Header.Get("Location"))
	c := setCookie(resp, cookieTry)
	if resp.StatusCode != 302 || loc.Host != "login.test" || c == nil {
		r.t.Fatalf("%s: %d to %q", u, resp.StatusCode, resp.Header.Get("Location"))
	}
	return loc.Query(), c.Value
}

func (r *signInRig) ticket(visitor string, q url.Values, change func(*signin.Ticket)) string {
	r.n++
	now := time.Now()
	t := signin.Ticket{ID: fmt.Sprint("t", r.n), Host: q.Get("to"), Path: q.Get("path"), Try: q.Get("try"), Visitor: visitor, Session: "s-" + visitor,
		At: now.UnixMilli(), Ends: now.Add(30 * 24 * time.Hour).UnixMilli(), Exp: now.Add(signin.TicketLife).UnixMilli()}
	if change != nil {
		change(&t)
	}
	return signin.Sign(r.key, t)
}

func (r *signInRig) redeem(host, ticket, try string, hdr ...string) *http.Response {
	r.t.Helper()
	h := append([]string{"Accept", "text/html"}, hdr...)
	if try != "" {
		h = append(h, "Cookie", cookieTry+"="+try)
	}
	resp, _ := r.do("GET", "https://"+host+signin.Path+"?t="+url.QueryEscape(ticket), nil, h...)
	return resp
}

// in signs a visitor in at a host and returns the cookie.
func (r *signInRig) in(visitor, host string) string {
	r.t.Helper()
	q, try := r.ask("https://" + host + "/")
	resp := r.redeem(host, r.ticket(visitor, q, nil), try)
	c := setCookie(resp, cookieIn)
	if resp.StatusCode != 302 || c == nil {
		r.t.Fatalf("%s at %s: %d", visitor, host, resp.StatusCode)
	}
	if !c.Secure || !c.HttpOnly || c.Path != "/" || c.Domain != "" || c.SameSite != http.SameSiteLaxMode {
		r.t.Fatalf("cookie: %+v", c)
	}
	return cookieIn + "=" + c.Value
}

func TestSignInTheWholeWay(t *testing.T) {
	r := newSignInRig(t)
	q, try := r.ask("https://app.test/series/7?tab=a%20b")
	if q.Get("to") != "app.test" || q.Get("path") != "/series/7?tab=a%20b" || q.Get("try") != signin.TryHash(try) {
		t.Fatalf("asked with %v", q)
	}
	resp := r.redeem("app.test", r.ticket("v-jane", q, nil), try)
	if resp.StatusCode != 302 || resp.Header.Get("Location") != "/series/7?tab=a%20b" {
		t.Fatalf("back to %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	in := cookieIn + "=" + setCookie(resp, cookieIn).Value
	resp, body := r.get("https://app.test/series/7", "Cookie", "theme=dark; "+in+"; "+cookieTry+"=x; lang=en", "Remote-User", "fred", "Remote-Groups", "Admins")
	if resp.StatusCode != 200 || body != "user=jane|name=Jane Dö|mail=jane@example.com|groups=Family|cookie=theme=dark; lang=en|/series/7" {
		t.Errorf("the app sees: %d %s", resp.StatusCode, body)
	}
	if use := r.Engine.visitors.lastUse(); use["s-v-jane"] == 0 {
		t.Error("the use of the session is not counted")
	}
	if _, body := r.get("https://login.test/anything"); body != "sign-in page /anything" {
		t.Errorf("the sign-in address: %s", body)
	}
}

func TestSignInOnlyPagesAreRedirected(t *testing.T) {
	r := newSignInRig(t)
	for name, h := range map[string][]string{
		"script":     {"Accept", "*/*", "Sec-Fetch-Mode", "cors", "Sec-Fetch-Dest", "empty"},
		"frame":      {"Accept", "text/html", "Sec-Fetch-Mode", "navigate", "Sec-Fetch-Dest", "iframe"},
		"phone app":  {"Accept", "application/json"},
		"websocket":  {"Accept", "text/html", "Connection", "Upgrade", "Upgrade", "websocket"},
		"bad cookie": {"Cookie", cookieIn + "=abc.def"},
	} {
		if resp, _ := r.get("https://app.test/", h...); resp.StatusCode != 401 || resp.Header.Get("Location") != "" {
			t.Errorf("%s: %d", name, resp.StatusCode)
		}
	}
	if resp, _ := r.do("POST", "https://app.test/", strings.NewReader("x"), page...); resp.StatusCode != 401 {
		t.Errorf("a form: %d", resp.StatusCode)
	}
	// An older browser without Sec-Fetch headers.
	if resp, _ := r.get("https://app.test/", "Accept", "text/html,*/*"); resp.StatusCode != 302 {
		t.Errorf("older browser: %d", resp.StatusCode)
	}
}

func TestSignInTicketIsForOneBrowserHostAndUse(t *testing.T) {
	r := newSignInRig(t)
	q, try := r.ask("https://app.test/x")
	_, other, _ := ed25519.GenerateKey(nil)
	refused := func(name string, resp *http.Response) {
		t.Helper()
		if setCookie(resp, cookieIn) != nil {
			t.Errorf("%s: %d", name, resp.StatusCode)
		}
	}
	refused("without the try cookie", r.redeem("app.test", r.ticket("v-jane", q, nil), ""))
	refused("in another browser", r.redeem("app.test", r.ticket("v-jane", q, nil), strings.Repeat("ab", 16)))
	refused("at another host", r.redeem("photos.test", r.ticket("v-jane", q, nil), try))
	refused("unknown visitor", r.redeem("app.test", r.ticket("v-nobody", q, nil), try))
	key := r.key
	r.key = other
	refused("signed by somebody else", r.redeem("app.test", r.ticket("v-jane", q, nil), try))
	r.key = key
	good := r.ticket("v-jane", q, nil)
	if resp := r.redeem("app.test", good, try); resp.StatusCode != 302 {
		t.Fatalf("the good one: %d", resp.StatusCode)
	}
	refused("a second time", r.redeem("app.test", good, try))
	// The path inside cannot lead away.
	resp := r.redeem("app.test", r.ticket("v-jane", q, func(t *signin.Ticket) { t.Path = "//evil.test/" }), try)
	if resp.Header.Get("Location") != "/" {
		t.Errorf("led to %q", resp.Header.Get("Location"))
	}
	// Without a cookie the page explains; it does not send the browser round in circles.
	_, body := r.get("https://app.test"+signin.Path+"?t="+r.ticket("v-jane", q, nil), "Accept", "text/html")
	if !strings.Contains(body, "allow cookies") {
		t.Errorf("no explanation: %.200s", body)
	}
}

func lateTicket(t *signin.Ticket) { t.Exp = time.Now().Add(-time.Second).UnixMilli() }

func TestSignInTwoTabs(t *testing.T) {
	r := newSignInRig(t)
	q1, try := r.ask("https://app.test/one")
	q2, try2 := r.ask("https://app.test/two", "Cookie", cookieTry+"="+try)
	if try != try2 {
		t.Fatal("the second tab makes the first one fail")
	}
	r1 := r.redeem("app.test", r.ticket("v-jane", q1, nil), try)
	r2 := r.redeem("app.test", r.ticket("v-jane", q2, nil), try)
	if r1.Header.Get("Location") != "/one" || r2.Header.Get("Location") != "/two" {
		t.Errorf("%d %d", r1.StatusCode, r2.StatusCode)
	}
	// Signed in already and an old ticket (the back button): just go on.
	in := setCookie(r1, cookieIn).Value
	resp, _ := r.get("https://app.test"+signin.Path+"?t="+r.ticket("v-jane", url.Values{"to": {"app.test"}, "path": {"/three"}, "try": {"no"}}, nil),
		"Cookie", cookieIn+"="+in)
	if resp.StatusCode != 302 || resp.Header.Get("Location") != "/three" {
		t.Errorf("back button: %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
}

func TestSignInGroupsDecideAtOnce(t *testing.T) {
	r := newSignInRig(t)
	jane, fred := r.in("v-jane", "app.test"), r.in("v-fred", "app.test")
	code := func(cookie, path string, hdr ...string) int {
		t.Helper()
		resp, _ := r.get("https://app.test"+path, append([]string{"Cookie", cookie}, hdr...)...)
		return resp.StatusCode
	}
	if a, b, c, d := code(jane, "/"), code(jane, "/admin"), code(fred, "/"), code(fred, "/admin/x"); a != 200 || b != 403 || c != 200 || d != 200 {
		t.Errorf("jane %d %d, fred %d %d", a, b, c, d)
	}
	resp, _ := r.get("https://app.test/admin", append([]string{"Cookie", jane}, page...)...)
	if resp.StatusCode != 302 || resp.Header.Get("Location") != "https://login.test/?no=app.test" {
		t.Errorf("a page that is not for jane: %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	r.visitors(func(l *control.VisitorList) { l.Visitors[0].Groups = []string{admins} })
	if a, b := code(jane, "/"), code(jane, "/admin"); a != 403 || b != 200 {
		t.Errorf("after the change of groups: %d %d", a, b)
	}
	r.visitors(func(l *control.VisitorList) { l.Visitors[1].Disabled = true })
	if a := code(fred, "/"); a != 401 {
		t.Errorf("a disabled visitor: %d", a)
	}
	r.visitors(func(l *control.VisitorList) { l.Visitors = l.Visitors[:1]; l.Ended["s-v-jane"] = 1 })
	if a, b := code(fred, "/"), code(jane, "/"); a != 401 || b != 401 {
		t.Errorf("a deleted visitor %d, a session signed out %d", a, b)
	}
}

func TestSignInCookie(t *testing.T) {
	r := newSignInRig(t)
	jane := r.in("v-jane", "app.test")
	if resp, _ := r.get("https://photos.test/", "Cookie", jane); resp.StatusCode != 401 {
		t.Errorf("the cookie of one app at another: %d", resp.StatusCode)
	}
	s, now := r.Engine.visitors, time.Now()
	ms := now.UnixMilli()
	base := claims{Visitor: "v-jane", Session: "x", Host: "app.test", At: ms, Renewed: ms, Ends: ms + 1e9}
	check := func(name string, want bool, value string) {
		t.Helper()
		if _, _, ok := s.identify(value, "app.test", now); ok != want {
			t.Errorf("%s: %v", name, ok)
		}
	}
	with := func(f func(*claims)) string { c := base; f(&c); return s.seal(c) }
	good := s.seal(base)
	check("good", true, good)
	check("changed", false, "A"+good[1:])
	foreign, _ := newVisitorStore(t.TempDir())
	check("signed with another key", false, foreign.seal(base))
	check("without a signature", false, strings.Split(good, ".")[0]+".")
	check("after its end", false, with(func(c *claims) { c.Ends = ms - 1 }))
	check("used six days ago", true, with(func(c *claims) { c.Renewed = ms - 6*86400_000 }))
	check("not used for eight days", false, with(func(c *claims) { c.Renewed = ms - 8*86400_000 }))
	// The visitor was signed out at `cut`. The news arrives late, the cookie was renewed after it.
	cut := ms - 60_000
	r.visitors(func(l *control.VisitorList) { l.Visitors[0].NotBefore = cut })
	check("signed in before the cut, renewed after it", false, with(func(c *claims) { c.At = cut - 1000 }))
	check("signed in after the cut", true, good)

	// A restart keeps the list and the key.
	again, err := newVisitorStore(filepath.Join(r.dir, "state"))
	if err != nil {
		t.Fatal(err)
	}
	if v, _, ok := again.identify(good, "app.test", now); !ok || v.Username != "jane" {
		t.Error("signed out by a restart")
	}
}

func TestSignInRenewal(t *testing.T) {
	r := newSignInRig(t)
	s, ms := r.Engine.visitors, time.Now().UnixMilli()
	old := claims{Visitor: "v-jane", Session: "x", Host: "app.test", At: ms - 7200_000, Renewed: ms - 7200_000, Ends: ms + 1e9}
	hdr := cookieIn + "=" + s.seal(old)
	resp, _ := r.get("https://app.test/a", "Cookie", hdr)
	c := setCookie(resp, cookieIn)
	if c == nil {
		t.Fatal("not renewed after two hours")
	}
	if _, got, ok := s.identify(c.Value, "app.test", time.Now()); !ok || got.At != old.At || got.Ends != old.Ends || got.Renewed <= old.Renewed {
		t.Errorf("renewed to %+v", got)
	}
	// Wabby's own cache keeps what the app calls public for everybody who may pass, but never the
	// cookie of the one who asked first.
	if resp, _ := r.get("https://app.test/b?cc=public,max-age=60", "Cookie", hdr); setCookie(resp, cookieIn) == nil || resp.Header.Get("Cache-Control") != "max-age=60, private" {
		t.Errorf("first: %v", resp.Header)
	}
	fresh := old
	fresh.Session, fresh.Renewed = "y", ms
	resp, _ = r.get("https://app.test/b?cc=public,max-age=60", "Cookie", cookieIn+"="+s.seal(fresh))
	if resp.Header.Get("X-Cache") != "HIT" || len(resp.Header.Values("Set-Cookie")) != 0 || resp.Header.Get("Cache-Control") != "max-age=60, private" {
		t.Errorf("from the cache: %v", resp.Header)
	}
	if resp, _ := r.get("https://app.test/c", "Cookie", cookieIn+"="+c.Value); setCookie(resp, cookieIn) != nil {
		t.Error("renewed at every request")
	}
}

// Identity headers and cookies cannot be brought along, wherever the app is reached.
func TestSignInIdentityCannotBeBrought(t *testing.T) {
	r := newSignInRig(t)
	lie := []string{"Remote-User", "fred", "Remote-Groups", "Admins", "Remote-Email", "x", "Remote-Name", "x", "Cookie", cookieIn + "=abc; a=b"}
	for _, u := range []string{"https://open.test/", "https://app.test/api/x"} {
		if _, body := r.get(u, lie...); !strings.HasPrefix(body, "user=|name=|mail=|groups=|cookie=a=b|") {
			t.Errorf("%s: %s", u, body)
		}
	}
	for path, want := range map[string]int{"/api": 200, "/api/v3/x": 200, "/apix": 401, "/x/api": 401, "/API": 401} {
		if resp, _ := r.get("https://app.test" + path); resp.StatusCode != want {
			t.Errorf("open path %s: %d, want %d", path, resp.StatusCode, want)
		}
	}
	for _, raw := range []string{"/api/../admin", "/api/%2e%2e/admin", "/api%2f..%2fadmin"} {
		if resp := r.rawTLS("app.test", raw); !strings.Contains(resp, " 400 ") {
			t.Errorf("%s: %.40s", raw, resp)
		}
	}
}

func TestSignInOneAppCannotWriteToAnother(t *testing.T) {
	r := newSignInRig(t)
	jane := r.in("v-jane", "photos.test")
	try := func(want int, name string, hdr ...string) {
		t.Helper()
		resp, _ := r.do("POST", "https://photos.test/delete", strings.NewReader("x"), append([]string{"Cookie", jane}, hdr...)...)
		if resp.StatusCode != want {
			t.Errorf("%s: %d, want %d", name, resp.StatusCode, want)
		}
	}
	try(200, "its own page", "Sec-Fetch-Site", "same-origin", "Origin", "https://photos.test")
	try(200, "a phone app")
	try(200, "own page, older browser", "Origin", "https://photos.test")
	try(403, "another app of the domain", "Sec-Fetch-Site", "same-site", "Origin", "https://app.test")
	try(403, "another app, older browser", "Origin", "https://app.test")
	try(403, "a hidden origin", "Origin", "null")
	try(403, "plain HTTP page", "Origin", "http://photos.test")
	resp, _ := r.get("https://photos.test/live", "Cookie", jane, "Connection", "Upgrade", "Upgrade", "websocket", "Origin", "https://app.test")
	if resp.StatusCode != 403 {
		t.Errorf("a WebSocket from another app: %d", resp.StatusCode)
	}
	if resp, _ := r.get("https://photos.test/", "Cookie", jane, "Sec-Fetch-Site", "same-site"); resp.StatusCode != 200 {
		t.Errorf("a link from another app: %d", resp.StatusCode)
	}
	r.snap.AccessPolicies[2].SignIn.AllowCrossSite, r.snap.Revision = true, "r2"
	r.apply(r.snap)
	try(200, "allowed by the policy", "Sec-Fetch-Site", "same-site", "Origin", "https://app.test")
}

func TestSignInAnswersAreNotSharedByTheCache(t *testing.T) {
	r := newSignInRig(t)
	jane, fred := r.in("v-jane", "photos.test"), r.in("v-fred", "photos.test")
	r.get("https://photos.test/me", "Cookie", jane)
	if _, body := r.get("https://photos.test/me", "Cookie", fred); !strings.HasPrefix(body, "user=fred|") {
		t.Errorf("fred sees %s", body)
	}
	r.get("https://photos.test/all?cc=public,max-age=60", "Cookie", jane)
	if resp, _ := r.get("https://photos.test/all?cc=public,max-age=60", "Cookie", fred); resp.Header.Get("X-Cache") != "HIT" {
		t.Errorf("an answer for everybody is not kept: %q", resp.Header.Get("X-Cache"))
	}
	if resp, _ := r.get("https://photos.test/all?cc=public,max-age=60"); resp.StatusCode != 401 {
		t.Errorf("kept answers are for signed-in people only: %d", resp.StatusCode)
	}
}

func TestSignInWrongPasswordsAndADownedConsole(t *testing.T) {
	r := newSignInRig(t)
	jane := r.in("v-jane", "app.test")
	r.page = func(w http.ResponseWriter, q *http.Request) {
		if q.URL.Path == "/wrong" {
			w.Header().Set(strikeHeader, "1")
		}
		w.WriteHeader(401)
	}
	for i := 0; i < 5; i++ {
		r.get("https://login.test/locked")
	}
	if n := r.Status().ActiveBans; n != 0 {
		t.Fatalf("%d bans for answers without a strike", n)
	}
	for i := 0; i < 3; i++ {
		if resp, _ := r.get("https://login.test/wrong"); resp.Header.Get(strikeHeader) != "" {
			t.Error("the mark is visible outside")
		}
	}
	if n := r.Status().ActiveBans; n != 1 {
		t.Errorf("%d bans after three wrong passwords", n)
	}
	for _, b := range r.bans.list() {
		if p, err := parseBan(b.IP); err == nil {
			r.bans.unban(p.Addr())
		}
	}
	// An allow rule never opens an app.
	r.SetIPRules([]config.IPRule{{ID: "lan", CIDR: "127.0.0.1", Action: "allow", SkipFirewall: true}})
	if resp, _ := r.get("https://app.test/"); resp.StatusCode != 401 {
		t.Errorf("an allowed address without a sign-in: %d", resp.StatusCode)
	}

	r.stop()
	if resp, body := r.get("https://login.test/", "Accept", "text/html"); resp.StatusCode != 503 || !strings.Contains(body, "Signing in is not possible right now") {
		t.Errorf("console away: %d %.100s", resp.StatusCode, body)
	}
	if resp, _ := r.get("https://app.test/", "Cookie", jane); resp.StatusCode != 200 {
		t.Errorf("signed-in people while the console is away: %d", resp.StatusCode)
	}
}

func TestVisitorListOverTheControlSocket(t *testing.T) {
	r := newSignInRig(t)
	c := control.NewClient(filepath.Join(r.dir, "ctl", "control.sock"))
	jane := r.in("v-jane", "photos.test")
	use, err := c.VisitorUse(t.Context())
	if err != nil || use["s-v-jane"] == 0 {
		t.Fatalf("%v %v", use, err)
	}
	if err := c.SetVisitors(t.Context(), &control.VisitorList{}); err != nil {
		t.Fatal(err)
	}
	if resp, _ := r.get("https://photos.test/", "Cookie", jane); resp.StatusCode != 401 {
		t.Errorf("after an empty list: %d", resp.StatusCode)
	}
}

// rawTLS sends a request line as it is and returns the start of the answer.
func (r *signInRig) rawTLS(host, target string) string {
	r.t.Helper()
	resp, err := r.client().Transport.(*http.Transport).DialContext(r.t.Context(), "tcp", host+":443")
	if err != nil {
		r.t.Fatal(err)
	}
	resp.Close()
	req, _ := http.NewRequest("GET", "https://"+host+"/", nil)
	req.URL.Opaque = "//" + host + target
	a, err := r.client().Do(req)
	if err != nil {
		r.t.Fatal(err)
	}
	defer a.Body.Close()
	return fmt.Sprintf("HTTP %d ", a.StatusCode)
}

// The way to the sign-in page starts over HTTPS, or the browser would refuse its cookie.
func TestSignInStartsOverHTTPS(t *testing.T) {
	r := newSignInRig(t)
	if code, _ := r.raw("app.test", "/series?x=1"); code != 401 {
		t.Errorf("a program over plain HTTP: %d", code)
	}
	resp, _ := r.testEngine.get("http://app.test/series?x=1", "Accept", "text/html", "Sec-Fetch-Mode", "navigate", "Sec-Fetch-Dest", "document")
	if resp.StatusCode != 302 && resp.StatusCode != 303 || !strings.HasPrefix(resp.Header.Get("Location"), "https://app.test") || !strings.HasSuffix(resp.Header.Get("Location"), "/series?x=1") || len(resp.Header.Values("Set-Cookie")) > 0 {
		t.Errorf("%d %v", resp.StatusCode, resp.Header)
	}
}

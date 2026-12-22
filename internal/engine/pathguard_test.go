package engine

import (
	"bufio"
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/fahed-alhammadi/wabby/internal/config"
	"github.com/fahed-alhammadi/wabby/internal/control"
)

// raw sends a request target exactly as written, which a normal client would tidy up first.
func (te *testEngine) raw(host, target string, hdr ...string) (int, string) {
	te.t.Helper()
	c, err := tls.Dial("tcp", te.Addr("https"), &tls.Config{ServerName: host, InsecureSkipVerify: true, NextProtos: []string{"http/1.1"}})
	if err != nil {
		te.t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(10 * time.Second))
	fmt.Fprintf(c, "GET %s HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n", target, host)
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
var detours = []string{"//admin/secret.html", "///admin/secret.html", "/admin//secret.html/..//secret.html", "/x/..;/admin/secret.html", "/;a=b/admin/secret.html",
	"/admin;x/secret.html", "/%61dmin;/secret.html", "/ADMIN/secret.html", "/Admin/secret.html", "/%2561dmin/secret.html", "/x/%252e%252e/admin/secret.html", "/admin./secret.html", "/admin%20/secret.html",
	"/./admin/secret.html", "/x/../admin/secret.html"}

// A policy on a route holds however the path is written: for files, for apps, with every kind of
// sign-in, and when the rest of the website is open.
func TestPolicyOnARouteCannotBeWalkedAround(t *testing.T) {
	r := newSignInRig(t)
	r.writeFile("files/index.html", "public")
	r.writeFile("files/admin/secret.html", "SECRET")
	r.writeFile("files/a//b.html", "two slashes")
	seen := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) { io.WriteString(w, "APP "+q.RequestURI) }))
	defer seen.Close()
	hash, _ := bcrypt.GenerateFromPassword([]byte("pw"), bcrypt.MinCost)
	r.snap.AccessPolicies = append(r.snap.AccessPolicies, config.AccessPolicy{ID: "basic", Name: "Basic", Type: "basic", Users: []config.BasicUser{{Username: "u", Hash: string(hash)}}})
	r.snap.Pools = append(r.snap.Pools, pool("seen", seen.URL))
	with := func(rt config.Route, policy string) config.Route { rt.AccessPolicyID = policy; return rt }
	for i, c := range []struct{ root, admin string }{{"", "admins"}, {"family", "admins"}, {"", "basic"}, {"basic", "admins"}} {
		files := site(fmt.Sprint("files", i), []string{fmt.Sprintf("files%d.test", i)}, with(staticRoute("r", "/", r.sites+"/files"), c.root), with(staticRoute("a", "/admin", r.sites+"/files"), c.admin))
		files.Routes[1].Action.Static.StripPrefix = false
		app := site(fmt.Sprint("prox", i), []string{fmt.Sprintf("prox%d.test", i)}, with(proxyRoute("r", "/", "seen"), c.root), with(proxyRoute("a", "/admin", "seen"), c.admin))
		files.TLS.Enabled, app.TLS.Enabled = true, true
		r.snap.Sites = append(r.snap.Sites, files, app)
	}
	names := []string{"login.test", "app.test", "photos.test", "open.test"}
	for i := range 4 {
		names = append(names, fmt.Sprintf("files%d.test", i), fmt.Sprintf("prox%d.test", i))
	}
	r.SetCertificates([]config.Certificate{r.ca.issue(t, "c2", time.Now().Add(time.Hour), names...)})
	r.snap.Revision = "r3"
	r.apply(r.snap)
	for i := range 4 {
		for _, kind := range []string{"files", "prox"} {
			host := fmt.Sprintf("%s%d.test", kind, i)
			hdr := []string{"Accept", "*/*"}
			if i == 1 {
				hdr = append(hdr, "Cookie", r.in("v-jane", host)) // Family, not Admins
			}
			if i == 3 {
				hdr = append(hdr, "Authorization", "Basic dTpwdw==")
			}
			if code, body := r.raw(host, "/", hdr...); code != 200 {
				t.Errorf("%s: the open part: %d %.60s", host, code, body)
			}
			for _, d := range append([]string{"/admin/secret.html"}, detours...) {
				if code, body := r.raw(host, d, hdr...); code < 300 || strings.Contains(body, "SECRET") || strings.Contains(body, "APP") {
					t.Errorf("%s%s: %d %.60s", host, d, code, body)
				}
			}
		}
	}
	// Odd but harmless paths still reach the app, also on a website with a policy.
	for _, p := range []string{"/proxy/https://example.com/a", "/a//b", "/a;v=1/b", "/Administration", "/100%25", "/x/administrator", "/wiki/50%25_off"} {
		if code, body := r.raw("prox0.test", p); code != 200 {
			t.Errorf("a harmless path %s: %d %.60s", p, code, body)
		}
	}
	// And a website without any policy is left alone.
	if code, _ := r.raw("open.test", "//ADMIN;x//y"); code != 200 {
		t.Errorf("a website without a policy: %d", code)
	}
}

func TestOpenPathCannotBeLeft(t *testing.T) {
	r := newSignInRig(t)
	for _, p := range []string{"/api/..;/admin", "/api/;/..;/x", "/api/%252e%252e/admin", "/api/%25252e%25252e/admin", "/api;/../x", "/api/..%3b/admin", "/api/%2e%2e;x/admin"} {
		if code, body := r.raw("app.test", p, "Accept", "*/*"); code < 400 || strings.Contains(body, "user=") {
			t.Errorf("%s: %d %.80s", p, code, body)
		}
	}
	for _, p := range []string{"/api/v3/series", "/api//v3", "/api/x%20y", "/api/a.b"} {
		if code, _ := r.raw("app.test", p); code != 200 {
			t.Errorf("%s: %d", p, code)
		}
	}
}

func TestSignInAnswersArePrivateOnTheWay(t *testing.T) {
	r := newSignInRig(t)
	jane := r.in("v-jane", "photos.test")
	for cc, want := range map[string]string{"": "private", "max-age=60": "max-age=60, private", "no-store": "no-store", "private, max-age=5": "private, max-age=5", "public, max-age=60": "public, max-age=60", "s-maxage=9": "s-maxage=9"} {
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

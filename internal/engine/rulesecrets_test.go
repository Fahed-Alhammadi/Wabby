package engine

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fahed-alhammadi/wabby/internal/config"
	"github.com/fahed-alhammadi/wabby/internal/signin"
)

// secretRules block with 410 whatever has the word "secret" in a place a custom rule can look at.
func secretRules() []config.CustomRule {
	var out []config.CustomRule
	add := func(id string, c config.RuleCondition) {
		c.Op, c.Value = "contains", "secret"
		out = append(out, config.CustomRule{ID: id, Name: id, Enabled: true, Action: "block", Status: 410,
			Groups: []config.RuleGroup{{Conditions: []config.RuleCondition{c}}}})
	}
	add("query", config.RuleCondition{Field: "query"})
	add("uri", config.RuleCondition{Field: "uri"})
	add("code", config.RuleCondition{Field: "arg", Name: "code"})
	for _, h := range []string{"Referer", "Cookie", "Authorization", "X-CSRF-Token"} {
		add(h, config.RuleCondition{Field: "header", Name: h})
	}
	return out
}

// The code of single sign-on and API tokens stay hidden from custom rules, also at a website that leads to
// the console by a way Wabby does not know.
func TestCustomRulesDoNotSeeSingleSignOn(t *testing.T) {
	te := newTestEngine(t)
	echoConsole(t, te)
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, r.URL.RequestURI()+" "+r.Referer()) }))
	defer app.Close()
	console := site("console", []string{"console.test"}, config.Route{ID: "r", Match: config.Match{Path: "/", PathType: config.PathPrefix},
		Action: config.Action{Type: config.ActionConsole, Console: &config.ConsoleAction{}}})
	apps := site("app", []string{"app.test"}, proxyRoute("r", "/", "app"))
	console.CustomRules, apps.CustomRules = secretRules(), secretRules()
	te.apply(snapshot("r1", []config.Site{console, apps}, pool("app", app.URL)))

	const back = "/api/v1/auth/oidc/callback"
	for _, c := range []struct {
		url, header, value string
		seen               bool
	}{
		{"console.test" + back + "?code=secret&state=secret", "", "", false},
		{"console.test/login?error=secret", "", "", false},
		{"console.test/", "Referer", "https://console.test/x?code=secret", false},
		{"console.test/", "Cookie", "wabby_oidc=secret", false},
		{"app.test" + back + "?code=secret&state=secret", "", "", false},
		{"app.test/api/v1/auth/oidc/%63allback?code=secret", "", "", false},
		{"app.test/api/v1/auth/oidc%2fcallback?code=secret", "", "", false},
		{"app.test//api/v1/auth/./oidc/callback/?code=secret", "", "", false},
		{"app.test/wabby" + back + "?code=secret", "", "", false},
		{"app.test/favicon.ico", "Referer", "https://app.test" + back + "?code=secret", false},
		{"app.test/favicon.ico", "Referer", "https://app.test/api/v1/auth/oidc/%63allback?code=secret", false},
		{"app.test/", "Cookie", "a=1; wabby_oidc=secret", false},
		{"app.test/", "Authorization", "Bearer wby_secret", false},
		// What belongs to an ordinary app stays visible.
		{"app.test/callback?code=secret", "", "", true},
		{"app.test" + back + "?code=1", "Referer", "https://app.test/secret", true},
		{"app.test/", "Referer", "https://app.test/x?q=secret", true},
		{"app.test/", "Cookie", "a=secret; wabby_oidc=1", true},
		{"app.test/", "Authorization", "Bearer secret", true},
		{"app.test/", "X-CSRF-Token", "secret", true},
	} {
		var hdr []string
		if c.header != "" {
			hdr = []string{c.header, c.value}
		}
		resp, body := te.get("http://"+c.url, hdr...)
		if (resp.StatusCode == 410) != c.seen {
			t.Errorf("%s %s: %s: %d, want a rule to see it: %v", c.url, c.header, c.value, resp.StatusCode, c.seen)
		}
		if c.url == "app.test"+back+"?code=secret&state=secret" && !strings.Contains(body, "code=secret") {
			t.Errorf("the app itself gets %q", body)
		}
	}
}

// Rules hold at the sign-in page too. They see neither its own token nor the page a visitor came from.
func TestCustomRulesAtTheSignInPage(t *testing.T) {
	r := newSignInRig(t)
	r.snap.Revision, r.snap.Sites[2].CustomRules = "r2", secretRules()
	r.apply(r.snap)
	for _, c := range [][]string{{"/", "X-CSRF-Token", "secret"}, {"/", "Authorization", "secret"}, {"/?to=app.test&path=%2Fx%3Fkey%3Dsecret&try=1"},
		{"/s/state", "Referer", "https://login.test/?path=secret"}} {
		if resp, _ := r.get("https://login.test"+c[0], c[1:]...); resp.StatusCode != 200 {
			t.Errorf("%v: %d", c, resp.StatusCode)
		}
	}
	if resp, _ := r.get("https://login.test/", "Cookie", "a=secret"); resp.StatusCode != 410 {
		t.Errorf("an ordinary cookie: %d", resp.StatusCode)
	}
}

// Scripts of an own error page can read the address, so none is shown where a ticket is in it.
func TestOwnErrorPageDoesNotGetATicket(t *testing.T) {
	r := newSignInRig(t)
	own := &config.ErrorPage{HTML: "<script>own page</script>"}
	r.snap.Revision, r.snap.Sites[0].ErrorPage, r.snap.Global.ErrorPage = "r2", own, own
	r.apply(r.snap)
	builtin := func(what string, resp *http.Response, body string) {
		t.Helper()
		if resp.StatusCode < 400 || strings.Contains(body, "own page") || !strings.Contains(body, "<!doctype html>") {
			t.Errorf("%s: %d %.80s", what, resp.StatusCode, body)
		}
	}
	const at = "https://app.test" + signin.Path + "?t=x"
	resp, body := r.do("GET", at, nil, page...)
	builtin("a ticket that is not valid", resp, body)
	r.SetIPRules([]config.IPRule{{ID: "me", CIDR: "127.0.0.1", Action: "deny", SiteID: "app"}})
	resp, body = r.do("GET", at, nil, page...)
	builtin("a blocked address", resp, body)
	r.SetIPRules(nil)
	if _, body := r.do("POST", "https://app.test/%2e%2e/x", nil, "Accept", "text/html"); !strings.Contains(body, "own page") {
		t.Errorf("elsewhere the own page is shown: %.80s", body)
	}
	resp, body = r.do("GET", "http://stranger.test"+signin.Path+"?t=x", nil, page...)
	builtin("before a website is found", resp, body)
}

// A path that could mean two routes is asked about at both. The service of one is not the sign-in of the other.
func TestSignInCookiesStayFromTheAuthService(t *testing.T) {
	r := newSignInRig(t)
	asked := make(chan string, 4)
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) { asked <- q.Header.Get("Cookie") }))
	defer service.Close()
	r.snap.Revision = "r2"
	r.snap.AccessPolicies = append(r.snap.AccessPolicies, config.AccessPolicy{ID: "service", Name: "Service", Type: "forward", Forward: &config.ForwardAuth{URL: service.URL}})
	private := proxyRoute("private", "/private", "p")
	private.AccessPolicyID = "service"
	r.snap.Sites[1].Routes = append(r.snap.Sites[1].Routes, private)
	r.apply(r.snap)
	cookie := r.in("v-jane", "photos.test")
	for range len(asked) {
		<-asked
	}
	for _, path := range []string{"/PRIVATE", "/private"} {
		if resp, _ := r.get("https://photos.test"+path, "Cookie", cookie+"; a=1"); resp.StatusCode != 200 {
			t.Fatalf("%s: %d", path, resp.StatusCode)
		}
		select {
		case got := <-asked:
			if got != "a=1" {
				t.Errorf("%s: the service gets %q", path, got)
			}
		default:
			t.Errorf("%s: the service was not asked", path)
		}
	}
}

// The console behind an external sign-in service: the service gets nothing that signs somebody in at the console.
func TestAuthServiceGetsNoSignInOfTheConsole(t *testing.T) {
	te := newTestEngine(t)
	echoConsole(t, te)
	asked := make(chan http.Header, 1)
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { asked <- r.Header }))
	defer service.Close()
	console := site("console", []string{"console.test"}, config.Route{ID: "r", Match: config.Match{Path: "/", PathType: config.PathPrefix},
		Action: config.Action{Type: config.ActionConsole, Console: &config.ConsoleAction{}}, AccessPolicyID: "service"})
	snap := snapshot("r1", []config.Site{console})
	snap.AccessPolicies = []config.AccessPolicy{{ID: "service", Name: "Service", Type: "forward", Forward: &config.ForwardAuth{URL: service.URL}}}
	te.apply(snap)
	for _, c := range []struct{ sent, got string }{
		{"Bearer wby_secret", ""},
		{"bearer  wby_secret", ""},
		{"Basic abc", "Basic abc"},
		{"Bearer eyJhbGwby_x", "Bearer eyJhbGwby_x"}, // a token of another kind can have these letters in it
	} {
		resp, _ := te.get("http://console.test/api/v1/auth/oidc/callback?code=x", "Cookie", "a=1; wabby_oidc=secret", "Authorization", c.sent)
		if resp.StatusCode != 200 {
			t.Fatalf("%s: %d", c.sent, resp.StatusCode)
		}
		h := <-asked
		if h.Get("Cookie") != "a=1" || h.Get("Authorization") != c.got {
			t.Errorf("%s: the service gets the cookies %q and %q", c.sent, h.Get("Cookie"), h.Get("Authorization"))
		}
	}
}

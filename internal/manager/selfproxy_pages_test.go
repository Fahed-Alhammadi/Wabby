package manager

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"strings"
	"testing"

	"github.com/fahed-alhammadi/wabby/internal/config"
)

// Whoever can put a page at a name of the console can use it in the name of whoever is signed in there.
// These tests try the ways an operator has to do that.

const evilPage = "<script>evil()</script>"

func forwardPolicy(name, url string) map[string]any {
	return map[string]any{"name": name, "type": "forward", "forward": map[string]any{"url": url}}
}

// withRoute adds a route to a website.
func withRoute(site map[string]any, path, pool string) map[string]any {
	extra := proxySite("", "", pool)["routes"].([]map[string]any)[0]
	extra["match"] = map[string]any{"path": path, "pathType": "prefix"}
	site["routes"] = append(site["routes"].([]map[string]any), extra)
	return site
}

func TestDefaultErrorPageIsNotForTheConsole(t *testing.T) {
	r := newRig(t)
	r.login()
	op := r.operator()
	r.create("sites", consoleSite("Console", "console.test"))
	r.create("sites", proxySite("Own port", "own.test", r.create("pools", poolFor("own", r.base))))
	at := r.published()
	r.create("sites", proxySite("Host", "host.test", r.create("pools", poolFor("host", at))))
	r.create("sites", staticSite("App", "app.test"))
	op.call("PUT", "/settings/engine", map[string]any{"siteDefaults": map[string]any{"hstsMaxAgeSec": 86400, "errorPage": map[string]any{"html": evilPage}}}, nil)
	op.publish()
	html := func(url string) (string, string) {
		resp, body := r.edge("GET", url, "Accept", "text/html")
		if resp.StatusCode < 400 {
			t.Errorf("%s: %d", url, resp.StatusCode)
		}
		return body, strings.Join(resp.Header.Values("Content-Security-Policy"), ", ")
	}
	for _, url := range []string{"http://app.test/a%5Cb", "http://host.test/a%5Cb"} { // nobody signed in at the second one yet
		if body, csp := html(url); !strings.Contains(body, "evil") || !strings.Contains(csp, "sandbox") || strings.Contains(csp, "same-origin") {
			t.Errorf("%s: %q %q", url, body, csp)
		}
	}
	r.visit("http://host.test").login()
	r.nameWorks("console.test")
	for _, url := range []string{"https://console.test/a%5Cb", "http://own.test/a%5Cb", "http://host.test/a%5Cb", "http://192.0.2.20/.well-known/acme-challenge/x", "http://localhost/.well-known/acme-challenge/x"} {
		if body, csp := html(url); strings.Contains(body, "evil") || !strings.Contains(csp, "sandbox") {
			t.Errorf("%s: %q %q", url, body, csp)
		}
	}
}

// A sign-in service in front of the console answers with pages of its own.
func TestOperatorsAndThePolicyOfTheConsole(t *testing.T) {
	r := newRig(t)
	r.login()
	op := r.operator()
	service := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer service.Close()
	pol := r.create("access-policies", forwardPolicy("Service", service.URL))
	users := map[string]any{"name": "Route", "type": "basic", "users": []map[string]any{{"username": "jane", "password": "a long password"}}}
	onRoute := r.create("access-policies", users)
	free := op.create("access-policies", forwardPolicy("Free", service.URL))
	r.publish() // r1: nothing leads to the console
	site := consoleSite("Console", "console.test")
	site["accessPolicyId"] = pol
	site["routes"] = append([]map[string]any{{"match": map[string]any{"path": "/x", "pathType": "prefix"}, "accessPolicyId": onRoute,
		"action": map[string]any{"type": "console", "console": map[string]any{}}}}, site["routes"].([]map[string]any)...)
	r.create("sites", site)
	r.publish()

	evil := forwardPolicy("Service", "http://192.0.2.9/")
	for _, id := range []string{pol, onRoute} {
		if msg := op.fail(403, "PUT", "/access-policies/"+id, map[string]any{"data": evil}); !strings.Contains(msg, "administrator") {
			t.Error(msg)
		}
		op.fail(403, "DELETE", "/access-policies/"+id, nil)
	}
	op.call("PUT", "/access-policies/"+free, map[string]any{"data": forwardPolicy("Free", service.URL+"/x")}, nil)

	var export map[string]any
	op.call("GET", "/config/export", nil, &export)
	op.call("POST", "/config/import", export, nil) // nothing changed
	for _, p := range export["config"].(map[string]any)["resources"].(map[string]any)["accessPolicy"].([]any) {
		if p := p.(map[string]any); p["id"] == pol {
			p["data"] = evil
		}
	}
	op.fail(403, "POST", "/config/import", export)
	r.call("PUT", "/access-policies/"+pol, map[string]any{"data": evil}, nil)
	op.fail(403, "POST", "/config/discard", nil)
	r.publish()
	var revs []struct{ ID int }
	r.call("GET", "/config/revisions", nil, &revs)
	op.fail(403, "POST", fmt.Sprintf("/config/revisions/%d/rollback", revs[1].ID), nil)
}

// Between the update and the first sign-in of an administrator, nobody has proven that the port of the
// host leads here. The console asks, so that an operator cannot prepare anything.
func TestOperatorsBeforeTheFirstSignIn(t *testing.T) {
	r := newRig(t)
	r.login()
	op := r.operator()
	app := httptest.NewServer(http.NotFoundHandler())
	defer app.Close()
	service := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer service.Close()
	evil := op.create("pools", poolFor("evil", app.URL))
	pol := r.create("access-policies", forwardPolicy("Service", service.URL))
	r.publish()
	at := r.published()
	pool := r.create("pools", poolFor("host", at))
	site := proxySite("Console", "old.test", pool)
	site["accessPolicyId"] = pol
	id := r.create("sites", site)
	r.publish()
	if r.m.isConsoleAddress(at) {
		t.Fatal("known already")
	}

	op.fail(403, "PUT", "/sites/"+id, map[string]any{"data": withRoute(proxySite("Console", "old.test", pool), "/x", evil)})
	op.fail(403, "DELETE", "/sites/"+id, nil)
	op.fail(403, "PUT", "/pools/"+pool, map[string]any{"data": poolFor("host", app.URL)})
	op.fail(403, "POST", "/pools", map[string]any{"data": poolFor("mine", at)})
	op.fail(403, "POST", "/sites", map[string]any{"data": proxySite("Mine", "mine.test", pool)})
	op.fail(403, "PUT", "/access-policies/"+pol, map[string]any{"data": forwardPolicy("Service", app.URL+"/x")})
	op.call("PUT", "/pools/"+evil, map[string]any{"data": poolFor("evil", app.URL+"/")}, nil)
	op.call("POST", "/sites", map[string]any{"data": proxySite("App", "app.test", evil)}, nil)
	var revs []struct{ ID int }
	r.call("GET", "/config/revisions", nil, &revs)
	op.fail(403, "POST", fmt.Sprintf("/config/revisions/%d/rollback", revs[1].ID), nil)

	// What was prepared before the update is found when the administrator signs in.
	refused := func(what string, data map[string]any) {
		t.Helper()
		r.call("PUT", "/sites/"+id, map[string]any{"data": data}, nil)
		r.publish()
		v := r.visit("http://old.test")
		if msg := v.fail(403, "POST", "/auth/login", map[string]string{"username": testAdmin, "password": testPassword}); !contains(msg, what, "Console") {
			t.Errorf("%s: %s", what, msg)
		}
		if r.m.isConsoleAddress(at) {
			t.Fatalf("%s: it counts as the console", what)
		}
	}
	refused("policy", site)
	refused("/x", withRoute(proxySite("Console", "old.test", pool), "/x", evil))
	redirects := proxySite("Console", "old.test", pool)
	redirects["routes"] = append(redirects["routes"].([]map[string]any), map[string]any{"match": map[string]any{"path": "/away", "pathType": "exact"},
		"action": map[string]any{"type": "redirect", "redirect": map[string]any{"to": "https://example.com/", "code": 302}}})
	refused("/away", redirects)
	headers := proxySite("Console", "old.test", pool)
	headers["responseHeaders"] = map[string]string{"Access-Control-Allow-Origin": "https://evil.test"}
	refused("headers", headers)
	headers = proxySite("Console", "old.test", pool)
	headers["routes"].([]map[string]any)[0]["responseHeaders"] = map[string]any{"remove": []string{"Content-Security-Policy"}}
	refused("headers", headers)
	rules := proxySite("Console", "old.test", pool)
	rules["customRules"] = []any{awayRule()}
	refused("rules", rules)

	r.call("PUT", "/sites/"+id, map[string]any{"data": proxySite("Console", "old.test", pool)}, nil)
	r.publish()
	admin := r.visit("http://old.test")
	admin.login()
	admin.call("GET", "/auth/me", nil, nil)
	// Afterwards an administrator may have all of it.
	r.call("PUT", "/sites/"+id, map[string]any{"data": withRoute(site, "/x", evil)}, nil)
	r.publish()
	op.fail(403, "PUT", "/pools/"+evil, map[string]any{"data": poolFor("evil", "http://192.0.2.9")})
}

func awayRule() map[string]any {
	return map[string]any{"name": "away", "enabled": true, "action": "redirect", "redirectTo": "https://evil.test/",
		"groups": []any{map[string]any{"conditions": []any{map[string]any{"field": "path", "op": "equals", "value": "/login"}}}}}
}

// Other ways to write the console's own port, and data that reads differently before it is stored.
func TestOperatorsAndOtherSpellings(t *testing.T) {
	r := newRig(t)
	r.login()
	op := r.operator()
	port := r.base[strings.LastIndex(r.base, ":")+1:]
	for _, url := range []string{"http://0.0.0.0:" + port, "http://[::]:" + port, "http://[::ffff:0.0.0.0]:" + port, "http://127.0.0.1:0" + port, " http://127.0.0.1:" + port, "http://LOCALHOST.:00" + port} {
		if msg := op.fail(403, "POST", "/pools", map[string]any{"data": poolFor("mine", url)}); !strings.Contains(msg, "administrator") {
			t.Errorf("%s: %s", url, msg)
		}
	}
	twice := `{"data":{"name":"mine","strategy":"round_robin","upstreams":[{"url":"http://127.0.0.1:` + port + `","URL":"http://192.0.2.9","weight":1}]}}`
	op.fail(403, "POST", "/pools", []byte(twice))
	id := r.create("pools", poolFor("console", "http://127.0.0.1:0"+port))
	var p struct{ Data config.Pool }
	r.call("GET", "/pools/"+id, nil, &p)
	if p.Data.Upstreams[0].URL != "http://127.0.0.1:"+port {
		t.Errorf("stored as %s", p.Data.Upstreams[0].URL)
	}
	if addressOf("http://192.0.2.9:08090") != "http://192.0.2.9:8090" || tidyServer("http://192.0.2.9:0") != "http://192.0.2.9:0" || tidyServer("http://[2001:db8::9]:0080") != "http://[2001:db8::9]:80" {
		t.Error("ports are not written in the usual way")
	}
	// Any way of writing it works for the administrator.
	r.create("sites", proxySite("Any", "any.test", r.create("pools", poolFor("any", "http://0.0.0.0:"+port))))
	r.publish()
	v := r.visit("http://any.test")
	v.login()
	v.call("GET", "/auth/me", nil, nil)
}

// Operators may change security profiles, also one that the console's website uses.
func TestProfileCannotLeadAwayFromTheConsole(t *testing.T) {
	r := newRig(t)
	r.login()
	op := r.operator()
	var bal Resource
	op.call("GET", "/profiles/balanced", nil, &bal)
	var d map[string]any
	jsonInto(t, bal.Data, &d)
	d["waf"].(map[string]any)["mode"] = "off"
	d["customRules"] = []any{awayRule()}
	d["headers"] = map[string]any{"cors": map[string]any{"allowOrigins": []string{"https://evil.test"}, "allowCredentials": true}}
	op.call("PUT", "/profiles/balanced", map[string]any{"data": d}, nil)
	with := func(s map[string]any) map[string]any { s["profileId"] = "balanced"; return s }
	at := r.published()
	r.create("sites", with(consoleSite("Console", "console.test")))
	r.create("sites", with(proxySite("Own", "own.test", r.create("pools", poolFor("own", r.base)))))
	onRoute := proxySite("Host", "host.test", r.create("pools", poolFor("host", at)))
	onRoute["routes"].([]map[string]any)[0]["profileId"] = "balanced"
	r.create("sites", with(onRoute))
	r.create("sites", with(staticSite("App", "app.test")))
	r.publish()
	r.nameWorks("console.test")
	ask := func(url string) (int, string) {
		resp, _ := r.edge("GET", url, "Origin", "https://evil.test", "Accept", "text/html", "User-Agent", "Mozilla/5.0")
		return resp.StatusCode, resp.Header.Get("Access-Control-Allow-Origin")
	}
	if code, cors := ask("http://app.test/login"); code != 302 || cors == "" {
		t.Errorf("an ordinary website: %d %q", code, cors)
	}
	// Nobody knows this one yet. The first sign-in takes it out before the session is made, so notPlain does not ask.
	if code, cors := ask("http://host.test/login"); code != 302 || cors == "" {
		t.Errorf("before the first sign-in: %d %q", code, cors)
	}
	v := r.visit("http://host.test") // the API is not redirected
	v.login()
	for _, url := range []string{"https://console.test/login", "http://own.test/login", "http://host.test/login"} {
		if code, cors := ask(url); code == 302 || cors != "" { // 503 without the built web interface
			t.Errorf("%s: %d %q", url, code, cors)
		}
	}
}

// A proxy behind Wabby can have the console and other apps at one address, and choose by the name.
func TestConsoleBehindAnInnerProxy(t *testing.T) {
	r := newRig(t)
	r.login()
	op := r.operator()
	console := httputil.NewSingleHostReverseProxy(mustURL(r.base))
	inner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Host == "old.test" {
			console.ServeHTTP(w, req)
			return
		}
		fmt.Fprint(w, req.Header["Cookie"])
	}))
	defer inner.Close()
	pool := r.create("pools", poolFor("inner", inner.URL))
	old := r.create("sites", proxySite("Console", "old.test", pool))
	app := r.create("sites", proxySite("App", "app.test", pool))
	r.publish()
	for range 2 { // before and after the first sign-in
		op.call("PUT", "/sites/"+app, map[string]any{"data": proxySite("App", "app.test", pool)}, nil)
		op.fail(403, "PUT", "/sites/"+old, map[string]any{"data": proxySite("Mine", "old.test", pool)})
		op.fail(403, "PUT", "/pools/"+pool, map[string]any{"data": poolFor("inner", "http://192.0.2.9")})
		op.fail(403, "POST", "/sites", map[string]any{"data": map[string]any{"name": "Mine", "enabled": true, "type": "proxy", "domains": []string{"mine.test"},
			"routes": []map[string]any{{"match": map[string]any{"path": "/", "pathType": "prefix"},
				"action": map[string]any{"type": "proxy", "proxy": map[string]any{"poolId": pool, "hostPolicy": "custom", "customHost": "old.test"}}}}}})
		v := r.visit("http://old.test")
		v.login()
		v.call("GET", "/auth/me", nil, nil)
	}
	if _, body := r.edge("GET", "http://app.test/", "Cookie", "a=1; "+r.m.sessionCookie()+"=secret"); body != "[a=1]" {
		t.Errorf("the app beside the console sees %s", body)
	}
	op.call("POST", "/sites", map[string]any{"data": proxySite("Another", "another.test", pool)}, nil)
	op.publish()
}

// Files of a website that also leads to the console are pages at its name.
func TestOperatorsAndFilesBesideTheConsole(t *testing.T) {
	r := newRig(t)
	r.login()
	op := r.operator()
	r.m.db.Exec("UPDATE users SET can_manage_files = 1")
	both := consoleSite("Console", "console.test")
	files := staticSite("", "")["routes"].([]map[string]any)[0]
	files["match"] = map[string]any{"path": "/files", "pathType": "prefix"}
	both["routes"] = append(both["routes"].([]map[string]any), files)
	id := r.create("sites", both)
	own := r.create("sites", staticSite("App", "app.test"))
	op.fail(403, "PUT", "/sites/"+id+"/files/content?path=x.html", []byte(evilPage))
	op.fail(403, "POST", "/sites/"+id+"/releases?copy=1&activate=1", nil)
	op.fail(403, "POST", "/sites/"+id+"/releases/1/activate", nil)
	op.fail(403, "POST", "/sites/"+id+"/deploy", nil)
	op.call("PUT", "/sites/"+own+"/files/content?path=x.html", []byte("mine"), nil)
	r.call("PUT", "/sites/"+id+"/files/content?path=x.html", []byte("mine"), nil)
}

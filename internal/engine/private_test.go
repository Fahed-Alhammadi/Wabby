package engine

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"github.com/fahed-alhammadi/wabby/internal/config"
)

// A CDN keeps pictures and documents by their ending, unless the answer forbids it, and then
// hands them out without asking Wabby. So nothing behind a password or a sign-in service may
// leave without "private", whatever the app says. The open part of a website stays as it is.
func TestProtectedAnswersArePrivateOnTheWay(t *testing.T) {
	te := newTestEngine(t)
	te.writeFile("files/files/a.jpg", "picture")
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if cc := q.URL.Query().Get("cc"); cc != "" {
			w.Header().Set("Cache-Control", cc)
			w.Header().Set("CDN-Cache-Control", "max-age=600")
		}
		io.WriteString(w, "app")
	}))
	defer app.Close()
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.Header.Get("Cookie") != "authelia=yes" {
			w.Header().Set("Location", "https://auth.test/")
			w.WriteHeader(302)
		}
	}))
	defer auth.Close()
	hash, _ := bcrypt.GenerateFromPassword([]byte("pw"), bcrypt.MinCost)
	with := func(rt config.Route, policy string) config.Route { rt.AccessPolicyID = policy; return rt }
	cached := func(rt config.Route) config.Route {
		rt.Action.Proxy.Cache = &config.Cache{TTLSec: 60}
		return rt
	}
	var sites []config.Site
	for _, p := range []string{"password", "service"} {
		sites = append(sites, site(p, []string{p + ".test"}, with(proxyRoute("r", "/", "p"), "none"), with(proxyRoute("a", "/in", "p"), p),
			with(cached(proxyRoute("c", "/cached", "p")), p), with(staticRoute("f", "/files", te.sites+"/files"), p)))
	}
	snap := snapshot("r1", sites, pool("p", app.URL))
	snap.AccessPolicies = []config.AccessPolicy{{ID: "password", Name: "Password", Type: "basic", Users: []config.BasicUser{{Username: "jane", Hash: string(hash)}}},
		{ID: "service", Name: "Service", Type: "forward", Forward: &config.ForwardAuth{URL: auth.URL}}}
	te.apply(snap)
	for host, who := range map[string][]string{"password.test": {"Authorization", "Basic amFuZTpwdw=="}, "service.test": {"Cookie", "authelia=yes"}} {
		for cc, want := range map[string]string{"": "private", "public, max-age=60": "max-age=60, private", "s-maxage=9": "private", "no-store": "no-store", "private, max-age=5": "private, max-age=5"} {
			for _, path := range []string{"/in/a.jpg", "/cached/a.jpg", "/cached/a.jpg", "/IN/a.jpg"} {
				resp, _ := te.get("http://"+host+path+"?cc="+url.QueryEscape(cc), who...)
				if got := resp.Header.Get("Cache-Control"); resp.StatusCode != 200 || got != want || resp.Header.Get("CDN-Cache-Control") != "" {
					t.Errorf("%s%s, the app says %q: %d %q, want %q", host, path, cc, resp.StatusCode, got, want)
				}
			}
			if resp, _ := te.get("http://" + host + "/open.jpg?cc=" + url.QueryEscape(cc)); resp.Header.Get("Cache-Control") != cc {
				t.Errorf("%s: the open part changed from %q to %q", host, cc, resp.Header.Get("Cache-Control"))
			}
		}
		resp, body := te.get("http://"+host+"/files/a.jpg", who...)
		if d := directives(resp.Header); resp.StatusCode != 200 || body == "" || !has(d, "private") || has(d, "public") {
			t.Errorf("%s, a file of Wabby's own server: %d %q", host, resp.StatusCode, resp.Header.Get("Cache-Control"))
		}
		again, _ := te.get("http://"+host+"/files/a.jpg", append(who, "If-None-Match", resp.Header.Get("ETag"))...)
		if d := directives(again.Header); !has(d, "private") {
			t.Errorf("%s, not modified: %d %q", host, again.StatusCode, again.Header.Get("Cache-Control"))
		}
	}
}

func has(m map[string]string, k string) bool { _, ok := m[k]; return ok }

package engine

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/config"
)

func cachedRoute(id, path, pool string, ttl int) config.Route {
	r := proxyRoute(id, path, pool)
	r.Action.Proxy.Cache = &config.Cache{TTLSec: ttl}
	return r
}

func TestProxyCache(t *testing.T) {
	te := newTestEngine(t)
	var hits atomic.Int64
	mux := http.NewServeMux()
	answer := func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "%s #%d", r.URL.Path, hits.Add(1))
	}
	mux.HandleFunc("/pub", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "max-age=60")
		w.Header().Set("ETag", `"v1"`)
		answer(w, r)
	})
	mux.HandleFunc("/everyone", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=60")
		answer(w, r)
	})
	mux.HandleFunc("/plain", answer)
	mux.HandleFunc("/private", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, max-age=60")
		answer(w, r)
	})
	mux.HandleFunc("/nostore", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		answer(w, r)
	})
	mux.HandleFunc("/login", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "max-age=60")
		http.SetCookie(w, &http.Cookie{Name: "session", Value: "abc"})
		answer(w, r)
	})
	mux.HandleFunc("/lang", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "max-age=60")
		w.Header().Set("Vary", "Accept-Language")
		fmt.Fprintf(w, "%s #%d", r.Header.Get("Accept-Language"), hits.Add(1))
	})
	mux.HandleFunc("/packed", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "max-age=60")
		w.Header().Set("Content-Encoding", "gzip") // without Vary: must not be cached
		answer(w, r)
	})
	mux.HandleFunc("/missing", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "max-age=60")
		w.WriteHeader(500)
		answer(w, r)
	})
	up := httptest.NewServer(mux)
	defer up.Close()
	sites := []config.Site{
		site("c", []string{"c.test"}, cachedRoute("r", "/", "p", 0)),
		site("d", []string{"d.test"}, cachedRoute("r", "/", "p", 30)),
		site("n", []string{"n.test"}, proxyRoute("r", "/", "p")),
	}
	te.apply(snapshot("r1", sites, pool("p", up.URL)))
	get := func(host, path string, hdr ...string) (*http.Response, string) {
		t.Helper()
		return te.do("GET", "http://"+host+path, nil, hdr...)
	}
	// same says whether two requests in a row got the same stored answer.
	same := func(host, path string, hdr ...string) bool {
		t.Helper()
		_, a := get(host, path, hdr...)
		resp, b := get(host, path, hdr...)
		return a == b && resp.Header.Get("X-Cache") == "HIT"
	}

	first, body1 := get("c.test", "/pub")
	second, body2 := get("c.test", "/pub")
	if first.Header.Get("X-Cache") != "MISS" || second.Header.Get("X-Cache") != "HIT" || body1 != body2 || second.Header.Get("Age") == "" {
		t.Fatalf("first %q %q, second %q %q", first.Header.Get("X-Cache"), body1, second.Header.Get("X-Cache"), body2)
	}
	// The engine's own headers are made for each request, not stored.
	if a, b := first.Header.Get("X-Request-ID"), second.Header.Get("X-Request-ID"); a == "" || a == b {
		t.Errorf("request IDs %q and %q", a, b)
	}
	// Conditional and range requests are answered from the stored copy.
	if resp, _ := get("c.test", "/pub", "If-None-Match", `"v1"`); resp.StatusCode != 304 {
		t.Errorf("If-None-Match: %d", resp.StatusCode)
	}
	if resp, part := get("c.test", "/pub", "Range", "bytes=0-3"); resp.StatusCode != 206 || part != "/pub" {
		t.Errorf("Range: %d %q", resp.StatusCode, part)
	}
	if resp, b := te.do("HEAD", "http://c.test/pub", nil); resp.Header.Get("X-Cache") != "HIT" || b != "" {
		t.Errorf("HEAD: %q %q", resp.Header.Get("X-Cache"), b)
	}

	for name, tc := range map[string]struct {
		host, path string
		hdr        []string
		want       bool
	}{
		"says nothing, route has no default":   {"c.test", "/plain", nil, false},
		"says nothing, route default 30 s":     {"d.test", "/plain", nil, true},
		"private":                              {"d.test", "/private", nil, false},
		"no-store":                             {"d.test", "/nostore", nil, false},
		"sets a cookie":                        {"d.test", "/login", nil, false},
		"compressed without Vary":              {"d.test", "/packed", nil, false},
		"server error":                         {"d.test", "/missing", nil, false},
		"request with a cookie":                {"c.test", "/pub?a", []string{"Cookie", "session=abc"}, false},
		"request with a cookie, public answer": {"c.test", "/everyone", []string{"Cookie", "session=abc"}, true},
		"request with Authorization":           {"c.test", "/everyone?b", []string{"Authorization", "Bearer x"}, false},
		"client asks for a fresh copy":         {"c.test", "/everyone?c", []string{"Cache-Control", "no-cache"}, false},
		"route without caching":                {"n.test", "/pub", nil, false},
		"same language":                        {"c.test", "/lang", []string{"Accept-Language", "ar"}, true},
	} {
		if got := same(tc.host, tc.path, tc.hdr...); got != tc.want {
			t.Errorf("%s: served from the cache = %v, want %v", name, got, tc.want)
		}
	}
	// Another language is another answer; another host or query never shares one.
	if _, b := get("c.test", "/lang", "Accept-Language", "en"); !strings.HasPrefix(b, "en ") {
		t.Errorf("Vary: an English visitor got %q", b)
	}
	if resp, _ := get("n.test", "/pub"); resp.Header.Get("X-Cache") != "" {
		t.Errorf("a route without caching says X-Cache: %s", resp.Header.Get("X-Cache"))
	}
	_, a := get("c.test", "/pub?x=1")
	if a == body1 {
		t.Errorf("a different query got the stored answer")
	}

	// A change through the same address drops the stored answer.
	te.do("POST", "http://c.test/pub", strings.NewReader("x"))
	if resp, b := get("c.test", "/pub"); resp.Header.Get("X-Cache") != "MISS" || b == body1 {
		t.Errorf("after POST: %q %q", resp.Header.Get("X-Cache"), b)
	}
	// A new configuration keeps the answers of websites it does not change, and drops the
	// answers of a website it changes.
	get("c.test", "/pub")
	get("d.test", "/plain")
	sites[1].Routes[0].Action.Proxy.Cache.TTLSec = 40
	te.apply(snapshot("r2", sites, pool("p", up.URL)))
	if resp, _ := get("c.test", "/pub"); resp.Header.Get("X-Cache") != "HIT" {
		t.Errorf("unchanged website after a new configuration: %q", resp.Header.Get("X-Cache"))
	}
	if resp, _ := get("d.test", "/plain"); resp.Header.Get("X-Cache") != "MISS" {
		t.Errorf("changed website after a new configuration: %q", resp.Header.Get("X-Cache"))
	}
	// A change to the pool behind a website counts as a change of the website.
	get("c.test", "/pub")
	te.apply(snapshot("r3", sites, pool("p", up.URL, up.URL)))
	if resp, _ := get("c.test", "/pub"); resp.Header.Get("X-Cache") != "MISS" {
		t.Errorf("after the pool changed: %q", resp.Header.Get("X-Cache"))
	}
}

func TestDiskCache(t *testing.T) {
	dir := shortTempDir(t)
	te := startTestEngine(t, dir)
	var hits atomic.Int64
	big := strings.Repeat("x", 9<<20) // more than memory keeps
	mux := http.NewServeMux()
	mux.HandleFunc("/small", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "max-age=600")
		fmt.Fprintf(w, "small #%d", hits.Add(1))
	})
	mux.HandleFunc("/big", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "max-age=600")
		hits.Add(1)
		io.WriteString(w, big)
	})
	mux.HandleFunc("/huge", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "max-age=600")
		hits.Add(1)
		io.WriteString(w, big+big)
	})
	up := httptest.NewServer(mux)
	defer up.Close()
	sites := []config.Site{site("c", []string{"c.test"}, cachedRoute("r", "/", "p", 0)), site("e", []string{"e.test"}, cachedRoute("r", "/", "p", 0))}
	snap := func(rev string) *config.Snapshot {
		s := snapshot(rev, sites, pool("p", up.URL))
		s.Global.CacheDiskBytes = 100 << 20
		s.Global.CacheMaxObjectBytes = 16 << 20
		return s
	}
	te.apply(snap("r1"))
	get := func(te *testEngine, host, path string) (string, string) {
		t.Helper()
		resp, b := te.do("GET", "http://"+host+path, nil)
		return resp.Header.Get("X-Cache"), b
	}
	waitDisk := func(te *testEngine, n int) {
		t.Helper()
		for i := 0; i < 200 && te.cache.status().DiskEntries < n; i++ {
			time.Sleep(10 * time.Millisecond)
		}
		if got := te.cache.status().DiskEntries; got != n {
			t.Fatalf("answers on disk: %d, want %d", got, n)
		}
	}
	_, small := get(te, "c.test", "/small")
	get(te, "e.test", "/small")
	if x, b := get(te, "c.test", "/big"); x != "MISS" || len(b) != len(big) {
		t.Fatalf("big, first: %q %d", x, len(b))
	}
	if x, b := get(te, "c.test", "/big"); x != "HIT" || b != big {
		t.Fatalf("big, second: %q %d", x, len(b))
	}
	// Larger than the largest answer set in Settings: never stored.
	get(te, "c.test", "/huge")
	if x, _ := get(te, "c.test", "/huge"); x != "MISS" {
		t.Errorf("an answer over the size limit was cached: %q", x)
	}
	waitDisk(te, 3)
	if st := te.cache.status(); st.Entries != 2 {
		t.Errorf("answers in memory: %d, want the two small ones", st.Entries)
	}
	if n, _ := os.ReadDir(filepath.Join(dir, "cache", "tmp")); len(n) != 0 {
		t.Errorf("temporary files left: %d", len(n))
	}

	// After a restart the answers come from disk, without asking the upstream.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	te.Shutdown(ctx)
	cancel()
	te = startTestEngine(t, dir)
	before := hits.Load()
	if x, b := get(te, "c.test", "/small"); x != "HIT" || b != small {
		t.Errorf("small after a restart: %q %q, want %q", x, b, small)
	}
	if x, b := get(te, "c.test", "/big"); x != "HIT" || b != big {
		t.Errorf("big after a restart: %q %d", x, len(b))
	}
	resp, part := te.do("GET", "http://c.test/big", nil, "Range", "bytes=10-19")
	if resp.StatusCode != 206 || part != "xxxxxxxxxx" {
		t.Errorf("range from disk: %d %q", resp.StatusCode, part)
	}
	if hits.Load() != before {
		t.Errorf("the upstream was asked again after the restart")
	}

	// Clear cache for one website leaves the other one.
	if n := te.cache.purge(purgeMatch("c", "", "")); n != 2 {
		t.Errorf("cleared %d answers of website c, want 2", n)
	}
	if x, _ := get(te, "e.test", "/small"); x != "HIT" {
		t.Errorf("the other website lost its answer: %q", x)
	}
	if x, _ := get(te, "c.test", "/small"); x != "MISS" {
		t.Errorf("cleared answer still served: %q", x)
	}
	// By address: one path only.
	waitDisk(te, 2)
	get(te, "e.test", "/big")
	waitDisk(te, 3)
	if n := te.cache.purge(purgeMatch("", "E.TEST", "/big")); n != 1 {
		t.Errorf("cleared %d answers for e.test/big, want 1", n)
	}

	// Switching the disk off removes the files.
	s := snap("r2")
	s.Global.CacheDiskBytes = 0
	te.apply(s)
	if st := te.cache.status(); st.DiskOn || st.DiskEntries != 0 || st.DiskBytes != 0 {
		t.Errorf("disk level after switching it off: %+v", st)
	}
	var files int
	filepath.WalkDir(filepath.Join(dir, "cache"), func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			files++
		}
		return nil
	})
	if files != 0 {
		t.Errorf("%d files left in the cache folder after switching the disk off", files)
	}
}

func TestDiskCacheLimitAndChangedWebsiteAfterRestart(t *testing.T) {
	dir := shortTempDir(t)
	te := startTestEngine(t, dir)
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "max-age=600")
		io.WriteString(w, strings.Repeat("y", 100<<10))
	})
	up := httptest.NewServer(mux)
	defer up.Close()
	sites := []config.Site{site("c", []string{"c.test"}, cachedRoute("r", "/", "p", 0))}
	s := snapshot("r1", sites, pool("p", up.URL))
	s.Global.CacheDiskBytes = 1 << 20 // room for about nine answers
	te.apply(s)
	for i := 0; i < 30; i++ {
		te.do("GET", fmt.Sprintf("http://c.test/%d", i), nil)
	}
	time.Sleep(300 * time.Millisecond)
	if st := te.cache.status(); st.DiskBytes > 1<<20 || st.DiskEntries == 0 {
		t.Errorf("disk level over its limit: %+v", st)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	te.Shutdown(ctx)
	cancel()
	// The website changed while the engine was stopped (the saved configuration is replaced):
	// its answers from disk are not served.
	te = startTestEngine(t, dir)
	if te.cache.status().DiskEntries == 0 {
		t.Fatal("nothing read back from disk")
	}
	sites[0].Routes[0].Action.Proxy.Cache.TTLSec = 5
	s = snapshot("r2", sites, pool("p", up.URL))
	s.Global.CacheDiskBytes = 1 << 20
	te.apply(s)
	if st := te.cache.status(); st.DiskEntries != 0 {
		t.Errorf("answers of a changed website kept: %+v", st)
	}
}

var timeFarAhead = time.Now().Add(time.Hour)

func TestCacheMemoryLimit(t *testing.T) {
	c := newRespCache()
	c.reset(10_000)
	put := func(key string, n int) {
		c.put(&cacheEntry{key: key, body: make([]byte, n), size: int64(n), expires: timeFarAhead})
	}
	r := httptest.NewRequest("GET", "/", nil)
	put("a", 2000)
	put("b", 2000)
	put("c", 2000)
	put("d", 2000)
	c.get("a", r) // used most recently
	put("e", 2000)
	put("f", 2000)
	if c.get("a", r) == nil || c.get("b", r) != nil || c.size > 10_000 {
		t.Errorf("after filling: a kept=%v b kept=%v size=%d", c.get("a", r) != nil, c.get("b", r) != nil, c.size)
	}
	put("big", 5000) // more than a quarter of the limit
	if c.get("big", r) != nil {
		t.Errorf("an answer larger than a quarter of the cache was stored")
	}
}

func TestMaintenanceAndErrorPages(t *testing.T) {
	te := newTestEngine(t)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "app") }))
	defer up.Close()
	gone := httptest.NewServer(http.NotFoundHandler())
	goneURL := gone.URL
	gone.Close() // nothing listens there any more

	closed := site("m", []string{"closed.test"}, proxyRoute("r", "/", "p"))
	closed.Maintenance = &config.Maintenance{Enabled: true, Message: "Back at <b>nine</b>."}
	staff := site("s", []string{"staff.test"}, proxyRoute("r", "/", "p"))
	staff.Maintenance = &config.Maintenance{Enabled: true, AllowCIDRs: []string{"127.0.0.1"}}
	off := site("o", []string{"off.test"}, proxyRoute("r", "/", "p"))
	off.Maintenance = &config.Maintenance{Enabled: false, Message: "not shown"}
	down := site("d", []string{"down.test"}, proxyRoute("r", "/", "dead"))
	down.ErrorPage = &config.ErrorPage{}
	own := site("c", []string{"own.test"}, proxyRoute("r", "/", "dead"))
	own.ErrorPage = &config.ErrorPage{HTML: "<h1>Oops {{status}}</h1><p>{{message}}</p><i>{{request_id}}</i>"}
	plain := site("p", []string{"plain.test"}, proxyRoute("r", "/", "dead"))
	te.apply(snapshot("r1", []config.Site{closed, staff, off, down, own, plain}, pool("p", up.URL), pool("dead", goneURL)))
	browser := []string{"Accept", "text/html,application/xhtml+xml"}
	get := func(host string, hdr ...string) (*http.Response, string) {
		t.Helper()
		return te.do("GET", "http://"+host+"/", nil, hdr...)
	}

	resp, body := get("closed.test", browser...)
	if resp.StatusCode != 503 || resp.Header.Get("Retry-After") == "" || !strings.Contains(body, "Down for maintenance") ||
		!strings.Contains(body, "Back at &lt;b&gt;nine&lt;/b&gt;.") || strings.Contains(body, "<b>nine") ||
		!strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") || resp.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("maintenance page: %d %v %q", resp.StatusCode, resp.Header, body)
	}
	if resp, body := get("closed.test"); resp.StatusCode != 503 || strings.Contains(body, "<html") {
		t.Errorf("maintenance for a program: %d %q", resp.StatusCode, body)
	}
	if resp, body := get("staff.test", browser...); resp.StatusCode != 200 || body != "app" {
		t.Errorf("an allowed address during maintenance: %d %q", resp.StatusCode, body)
	}
	if resp, body := get("off.test", browser...); resp.StatusCode != 200 || body != "app" {
		t.Errorf("maintenance switched off: %d %q", resp.StatusCode, body)
	}

	resp, body = get("down.test", browser...)
	if resp.StatusCode != 502 && resp.StatusCode != 503 {
		t.Fatalf("upstream down: %d", resp.StatusCode)
	}
	if !strings.Contains(body, "This site is not available right now") || !strings.Contains(body, resp.Header.Get("X-Request-ID")) || resp.Header.Get("X-Request-ID") == "" {
		t.Errorf("built-in error page: %q", body)
	}
	if _, body := get("down.test", "Accept", "application/json"); strings.Contains(body, "<html") {
		t.Errorf("a program got the page: %q", body)
	}
	if resp, body := get("own.test", browser...); !strings.HasPrefix(body, fmt.Sprintf("<h1>Oops %d</h1>", resp.StatusCode)) || !strings.Contains(body, "<i>"+resp.Header.Get("X-Request-ID")+"</i>") {
		t.Errorf("own error page: %q", body)
	}
	if _, body := get("plain.test", browser...); strings.Contains(body, "<h1>") || !strings.Contains(body, "Request ID:") {
		t.Errorf("a site without an error page: %q", body)
	}
}

// The default error page can be written by somebody who may not sign in everywhere. It must not act as the
// website at whose address it is shown, and it never shows at an address of the console.
func TestErrorPagesAreNotTheWebsite(t *testing.T) {
	te := newTestEngine(t)
	echoConsole(t, te)
	page := &config.ErrorPage{HTML: "<script>evil()</script>{{status}}"}
	route := func(typ string) config.Route {
		a := config.Action{Type: typ}
		if typ == config.ActionConsole {
			a.Console = &config.ConsoleAction{}
		} else {
			a.SignIn = &config.SignInAction{}
		}
		return config.Route{ID: "r", Match: config.Match{Path: "/", PathType: config.PathPrefix}, Action: a}
	}
	up := httptest.NewServer(http.NotFoundHandler())
	defer up.Close()
	sites := []config.Site{site("app", []string{"app.test"}, proxyRoute("r", "/", "p")), site("own", []string{"own.test"}, proxyRoute("r", "/", "p")),
		site("console", []string{"console.test"}, route(config.ActionConsole)), site("page", []string{"login.test"}, route(config.ActionSignIn)),
		site("closed", []string{"closed.test"}, route(config.ActionConsole))}
	for i := range sites {
		sites[i].ErrorPage = page
	}
	sites[0].ResponseHeaders = map[string]string{"Content-Security-Policy": "script-src *"}
	sites[3].TLS = config.SiteTLS{Enabled: true, RedirectHTTP: true}
	sites[4].Maintenance = &config.Maintenance{Enabled: true}
	snap := snapshot("r1", sites, pool("p", up.URL))
	snap.Global.ErrorPage, snap.Global.ConsoleSites = page, []string{"own"}
	te.apply(snap)
	for url, evil := range map[string]bool{
		"http://app.test/a%5Cb": true, "http://unknown.test/": true, "http://own.test/a%5Cb": false, "http://console.test/a%5Cb": false,
		"http://console.test./a%5Cb": false, "http://closed.test/": false, "http://192.0.2.20/": false, "http://localhost/": false,
		"http://192.0.2.20/.well-known/acme-challenge/x": false, "http://[2001:db8::9]/": false,
	} {
		resp, body := te.do("GET", url, nil, "Accept", "text/html")
		csp := resp.Header.Values("Content-Security-Policy")
		if resp.StatusCode < 400 || strings.Contains(body, "evil") != evil || !strings.Contains(body, "<") {
			t.Errorf("%s: %d %.80q", url, resp.StatusCode, body)
		}
		if len(csp) == 0 || !strings.Contains(csp[len(csp)-1], "sandbox") || strings.Contains(csp[len(csp)-1], "allow-same-origin") {
			t.Errorf("%s: the page may act as the website: %q", url, csp)
		}
	}
	if resp, _ := te.do("GET", "http://app.test/", nil, "Accept", "text/html"); len(resp.Header.Values("Content-Security-Policy")) != 1 {
		t.Errorf("an answer of the app: %q", resp.Header.Values("Content-Security-Policy"))
	}
}

func TestHSTSPreload(t *testing.T) {
	mk := func(h config.HSTS) *config.Snapshot {
		s := site("h", []string{"h.test"}, config.Route{ID: "r", Match: config.Match{Path: "/", PathType: config.PathPrefix},
			Action: config.Action{Type: config.ActionFixed, Fixed: &config.FixedAction{Status: 200, Body: "ok"}}})
		s.TLS = config.SiteTLS{Enabled: true, HSTS: &h}
		return snapshot("r1", []config.Site{s})
	}
	for name, h := range map[string]config.HSTS{
		"without subdomains": {MaxAgeSec: 31536000, Preload: true},
		"too short":          {MaxAgeSec: 15552000, IncludeSubdomains: true, Preload: true},
	} {
		if err := config.Validate(mk(h), config.Options{}); err == nil || !strings.Contains(err.Error(), "preload") {
			t.Errorf("%s: %v", name, err)
		}
	}
	te := newTestEngine(t)
	te.apply(mk(config.HSTS{MaxAgeSec: 31536000, IncludeSubdomains: true, Preload: true}))
	if got := te.rt.Load().findSite("h.test").hsts; got != "max-age=31536000; includeSubDomains; preload" {
		t.Errorf("header %q", got)
	}
}

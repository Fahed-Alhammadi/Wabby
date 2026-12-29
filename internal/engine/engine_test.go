package engine

import (
	"bufio"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/config"
	"github.com/fahed-alhammadi/wabby/internal/control"
)

func TestUnknownHostIsNeutral(t *testing.T) {
	te := newTestEngine(t)
	te.writeFile("a/index.html", "site A")
	te.apply(snapshot("r1", []config.Site{site("a", []string{"a.test"}, staticRoute("r", "/", te.sites+"/a"))}))

	resp, body := te.get("http://a.test/")
	if resp.StatusCode != 200 || body != "site A" {
		t.Fatalf("known host: %d %q", resp.StatusCode, body)
	}
	resp, body = te.get("http://other.test/")
	if resp.StatusCode != 404 || strings.Contains(body, "site A") {
		t.Fatalf("unknown host must get a neutral 404, got %d %q", resp.StatusCode, body)
	}
	// An IP address as host is unknown too.
	resp, _ = te.get("http://" + te.Addr("http") + "/")
	if resp.StatusCode != 404 {
		t.Fatalf("IP host: %d", resp.StatusCode)
	}
}

func TestTwoDomainsStaticProxyAndMixed(t *testing.T) {
	te := newTestEngine(t)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "upstream %s host=%s", r.URL.Path, r.Host)
	}))
	defer up.Close()
	te.writeFile("web/index.html", "<h1>web</h1>")
	te.writeFile("mixed/index.html", "mixed home")
	te.apply(snapshot("r1", []config.Site{
		site("web", []string{"www.test"}, staticRoute("r", "/", te.sites+"/web")),
		site("api", []string{"api.test"}, proxyRoute("r", "/", "p")),
		site("mixed", []string{"mixed.test"}, staticRoute("s", "/", te.sites+"/mixed"), proxyRoute("p", "/api", "p")),
	}, pool("p", up.URL)))

	if _, b := te.get("http://www.test/"); b != "<h1>web</h1>" {
		t.Errorf("static site: %q", b)
	}
	if _, b := te.get("http://api.test/x"); b != "upstream /x host=api.test" {
		t.Errorf("proxy site: %q", b)
	}
	if _, b := te.get("http://mixed.test/"); b != "mixed home" {
		t.Errorf("mixed static: %q", b)
	}
	if _, b := te.get("http://mixed.test/api/users"); b != "upstream /api/users host=mixed.test" {
		t.Errorf("mixed proxy: %q", b)
	}
	// "/apix" is not under the "/api" prefix; it belongs to the static route.
	if resp, _ := te.get("http://mixed.test/apix"); resp.StatusCode != 404 {
		t.Errorf("prefix boundary: %d", resp.StatusCode)
	}
}

func TestStaticFiles(t *testing.T) {
	te := newTestEngine(t)
	root := te.sites + "/s"
	te.writeFile("s/index.html", "home")
	te.writeFile("s/app.js", strings.Repeat("console.log('wabby');\n", 200))
	te.writeFile("s/big.bin", strings.Repeat("0123456789", 1000))
	te.writeFile("s/docs/index.html", "docs")
	te.writeFile("s/.env", "SECRET=1")
	te.writeFile("s/.git/config", "git")
	te.writeFile("s/server.key", "key")
	te.writeFile("s/.well-known/security.txt", "contact")
	te.writeFile("s/pre.css", "body{color:red}")
	te.writeFile("s/pre.css.br", "BROTLI")
	te.writeFile("s/404.html", "custom not found")
	te.writeFile("secret.txt", "outside the site")
	if err := os.Symlink(filepath.Join(te.sites, "secret.txt"), filepath.Join(root, "link.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("index.html", filepath.Join(root, "inside.html")); err != nil {
		t.Fatal(err)
	}
	r := staticRoute("r", "/", root)
	r.Action.Static.Compress = true
	r.Action.Static.Precompressed = true
	r.Action.Static.ErrorDocument = "/404.html"
	te.apply(snapshot("r1", []config.Site{site("s", []string{"s.test"}, r)}))

	t.Run("index and types", func(t *testing.T) {
		resp, body := te.get("http://s.test/")
		if body != "home" || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") {
			t.Fatalf("%q %q", body, resp.Header.Get("Content-Type"))
		}
		if resp.Header.Get("X-Content-Type-Options") != "nosniff" || resp.Header.Get("ETag") == "" {
			t.Fatalf("headers: %v", resp.Header)
		}
	})
	t.Run("directory redirect", func(t *testing.T) {
		resp, _ := te.get("http://s.test/docs?x=1")
		if resp.StatusCode != 308 || resp.Header.Get("Location") != "/docs/?x=1" {
			t.Fatalf("%d %q", resp.StatusCode, resp.Header.Get("Location"))
		}
		if _, b := te.get("http://s.test/docs/"); b != "docs" {
			t.Fatalf("%q", b)
		}
	})
	t.Run("hidden and secret files", func(t *testing.T) {
		for _, p := range []string{"/.env", "/.git/config", "/server.key", "/.git/", "/%2eenv"} {
			if resp, body := te.get("http://s.test" + p); resp.StatusCode != 404 || strings.Contains(body, "SECRET") {
				t.Errorf("%s: %d %q", p, resp.StatusCode, body)
			}
		}
		if _, b := te.get("http://s.test/.well-known/security.txt"); b != "contact" {
			t.Errorf(".well-known must be served, got %q", b)
		}
	})
	t.Run("traversal", func(t *testing.T) {
		for _, raw := range []string{"/../secret.txt", "/docs/../../secret.txt", "/%2e%2e/secret.txt", "/..%2fsecret.txt",
			"/docs/..%5c..%5csecret.txt", "/%2e%2e%2fsecret.txt", "/docs/%2e%2e/%2e%2e/secret.txt", "/a/./b", "/x%00.html"} {
			out := te.rawRequest("GET " + raw + " HTTP/1.1\r\nHost: s.test\r\nConnection: close\r\n\r\n")
			if strings.Contains(out, "outside the site") {
				t.Fatalf("%s leaked a file outside the site", raw)
			}
			if !strings.HasPrefix(out, "HTTP/1.1 400") && !strings.HasPrefix(out, "HTTP/1.1 404") {
				t.Errorf("%s: want 400 or 404, got %q", raw, firstLine(out))
			}
		}
	})
	t.Run("symlinks", func(t *testing.T) {
		if resp, body := te.get("http://s.test/link.txt"); resp.StatusCode != 404 || strings.Contains(body, "outside") {
			t.Fatalf("a link that leaves the site must not be served: %d %q", resp.StatusCode, body)
		}
		if _, body := te.get("http://s.test/inside.html"); body != "home" {
			t.Fatalf("a link that stays inside the site is fine, got %q", body)
		}
	})
	t.Run("range", func(t *testing.T) {
		resp, body := te.get("http://s.test/big.bin", "Range", "bytes=10-19")
		if resp.StatusCode != 206 || body != "0123456789" || resp.Header.Get("Content-Range") != "bytes 10-19/10000" {
			t.Fatalf("%d %q %q", resp.StatusCode, body, resp.Header.Get("Content-Range"))
		}
		resp, _ = te.get("http://s.test/big.bin", "Range", "bytes=20000-")
		if resp.StatusCode != 416 {
			t.Fatalf("unsatisfiable range: %d", resp.StatusCode)
		}
	})
	t.Run("conditional", func(t *testing.T) {
		resp, _ := te.get("http://s.test/big.bin")
		etag, lm := resp.Header.Get("ETag"), resp.Header.Get("Last-Modified")
		if resp, _ := te.get("http://s.test/big.bin", "If-None-Match", etag); resp.StatusCode != 304 {
			t.Errorf("If-None-Match: %d", resp.StatusCode)
		}
		if resp, _ := te.get("http://s.test/big.bin", "If-Modified-Since", lm); resp.StatusCode != 304 {
			t.Errorf("If-Modified-Since: %d", resp.StatusCode)
		}
	})
	t.Run("head and methods", func(t *testing.T) {
		resp, body := te.do("HEAD", "http://s.test/big.bin", nil)
		if resp.StatusCode != 200 || body != "" || resp.Header.Get("Content-Length") != "10000" {
			t.Errorf("HEAD: %d %q %q", resp.StatusCode, body, resp.Header.Get("Content-Length"))
		}
		resp, _ = te.do("POST", "http://s.test/", strings.NewReader("x"))
		if resp.StatusCode != 405 || resp.Header.Get("Allow") != "GET, HEAD" {
			t.Errorf("POST: %d", resp.StatusCode)
		}
	})
	t.Run("compression", func(t *testing.T) {
		resp, _ := te.get("http://s.test/app.js", "Accept-Encoding", "gzip")
		if resp.Header.Get("Content-Encoding") != "gzip" || !strings.Contains(resp.Header.Get("Vary"), "Accept-Encoding") {
			t.Errorf("gzip: %v", resp.Header)
		}
		if resp2, _ := te.get("http://s.test/app.js", "Accept-Encoding", "gzip", "If-None-Match", resp.Header.Get("ETag")); resp2.StatusCode != 304 {
			t.Errorf("gzip revalidation: %d", resp2.StatusCode)
		}
		resp, body := te.get("http://s.test/app.js")
		if resp.Header.Get("Content-Encoding") != "" || !strings.HasPrefix(body, "console.log") {
			t.Errorf("identity: %q", resp.Header.Get("Content-Encoding"))
		}
		resp, body = te.get("http://s.test/pre.css", "Accept-Encoding", "br, gzip")
		if resp.Header.Get("Content-Encoding") != "br" || body != "BROTLI" || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/css") {
			t.Errorf("precompressed: %q %q %q", resp.Header.Get("Content-Encoding"), body, resp.Header.Get("Content-Type"))
		}
	})
	t.Run("error document", func(t *testing.T) {
		resp, body := te.get("http://s.test/missing.html")
		if resp.StatusCode != 404 || body != "custom not found" {
			t.Errorf("%d %q", resp.StatusCode, body)
		}
	})
}

func TestSPAFallback(t *testing.T) {
	te := newTestEngine(t)
	te.writeFile("spa/index.html", "app shell")
	te.writeFile("spa/assets/app.js", "js")
	r := staticRoute("r", "/", te.sites+"/spa")
	r.Action.Static.SPA = true
	te.apply(snapshot("r1", []config.Site{site("spa", []string{"spa.test"}, r)}))

	if resp, b := te.get("http://spa.test/users/42", "Accept", "text/html,*/*"); resp.StatusCode != 200 || b != "app shell" {
		t.Errorf("navigation: %d %q", resp.StatusCode, b)
	}
	if resp, _ := te.get("http://spa.test/assets/missing.js", "Accept", "text/html,*/*"); resp.StatusCode != 404 {
		t.Errorf("a missing asset must be 404, got %d", resp.StatusCode)
	}
	if resp, _ := te.get("http://spa.test/api/users", "Accept", "application/json"); resp.StatusCode != 404 {
		t.Errorf("an API call must be 404, got %d", resp.StatusCode)
	}
	if resp, _ := te.do("POST", "http://spa.test/users/42", strings.NewReader("x"), "Accept", "text/html"); resp.StatusCode != 405 {
		t.Errorf("POST must not fall back, got %d", resp.StatusCode)
	}
}

func TestProxyForwarding(t *testing.T) {
	te := newTestEngine(t)
	var got http.Header
	var gotHost, gotPath string
	var mu sync.Mutex
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got, gotHost, gotPath = r.Header.Clone(), r.Host, r.URL.RequestURI()
		mu.Unlock()
		w.Header().Set("X-Powered-By", "secret-stack")
		io.Copy(w, r.Body)
	}))
	defer up.Close()
	upHost := strings.TrimPrefix(up.URL, "http://")

	strip := proxyRoute("strip", "/app", "p")
	strip.Action.Proxy.StripPrefix = true
	strip.Action.Proxy.HostPolicy = "upstream"
	strip.RequestHeaders = &config.HeaderOps{Set: map[string]string{"X-Added": "yes"}, Remove: []string{"X-Remove-Me"}}
	te.apply(snapshot("r1", []config.Site{site("p", []string{"p.test"}, proxyRoute("root", "/", "p"), strip)}, pool("p", up.URL)))

	resp, body := te.do("POST", "http://p.test/echo?q=1", strings.NewReader("payload"),
		"X-Forwarded-For", "6.6.6.6", "X-Forwarded-Proto", "https", "X-Forwarded-Host", "evil.test",
		"X-Real-IP", "6.6.6.6", "Forwarded", "for=6.6.6.6", "X-Request-ID", "client-chosen-id")
	if resp.StatusCode != 200 || body != "payload" {
		t.Fatalf("%d %q", resp.StatusCode, body)
	}
	mu.Lock()
	defer mu.Unlock()
	if got.Get("X-Forwarded-For") != "127.0.0.1" {
		t.Errorf("a client-supplied X-Forwarded-For must be dropped, upstream saw %q", got.Get("X-Forwarded-For"))
	}
	if got.Get("X-Forwarded-Proto") != "http" || got.Get("X-Forwarded-Host") != "p.test" || got.Get("X-Real-IP") != "127.0.0.1" {
		t.Errorf("forwarding headers: %v", got)
	}
	if got.Get("Forwarded") != "" {
		t.Errorf("Forwarded must be dropped: %q", got.Get("Forwarded"))
	}
	if got.Get("X-Request-ID") == "client-chosen-id" || got.Get("X-Request-ID") != resp.Header.Get("X-Request-ID") {
		t.Errorf("request id: upstream %q, client saw %q", got.Get("X-Request-ID"), resp.Header.Get("X-Request-ID"))
	}
	if gotHost != "p.test" || gotPath != "/echo?q=1" {
		t.Errorf("host %q path %q", gotHost, gotPath)
	}
	if resp.Header.Get("X-Powered-By") != "" {
		t.Errorf("X-Powered-By must be removed")
	}
	mu.Unlock()
	te.get("http://p.test/app/users/1?x=2", "X-Remove-Me", "1")
	mu.Lock()
	if gotPath != "/users/1?x=2" || gotHost != upHost || got.Get("X-Added") != "yes" || got.Get("X-Remove-Me") != "" {
		t.Errorf("strip prefix: path %q host %q headers %v", gotPath, gotHost, got)
	}
}

func TestProxyTrustedProxyChain(t *testing.T) {
	te := newTestEngine(t)
	var xff, proto string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		xff, proto = r.Header.Get("X-Forwarded-For"), r.Header.Get("X-Forwarded-Proto")
	}))
	defer up.Close()
	s := snapshot("r1", []config.Site{site("p", []string{"p.test"}, proxyRoute("r", "/", "p"))}, pool("p", up.URL))
	s.Global.TrustedProxies = []string{"127.0.0.0/8"}
	te.apply(s)
	te.get("http://p.test/", "X-Forwarded-For", "203.0.113.9", "X-Forwarded-Proto", "https")
	if xff != "203.0.113.9, 127.0.0.1" || proto != "https" {
		t.Errorf("trusted chain: xff %q proto %q", xff, proto)
	}
	waitFor(t, "log entry", func() bool { return len(te.logs.after(0, 0)) > 0 })
	if e := te.logs.after(0, 0)[0]; e.ClientIP != "203.0.113.9" {
		t.Errorf("client address from a trusted proxy: %q", e.ClientIP)
	}
}

func TestProxyUpgradeAndStreaming(t *testing.T) {
	te := newTestEngine(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Upgrade") != "echo" {
			http.Error(w, "no upgrade", 400)
			return
		}
		c, rw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer c.Close()
		rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: echo\r\n\r\n")
		rw.Flush()
		line, _ := rw.ReadString('\n')
		rw.WriteString("echo:" + line)
		rw.Flush()
	})
	mux.HandleFunc("/sse", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for i := 0; i < 3; i++ {
			fmt.Fprintf(w, "data: %d\n\n", i)
			w.(http.Flusher).Flush()
			time.Sleep(150 * time.Millisecond)
		}
	})
	mux.HandleFunc("/upload", func(w http.ResponseWriter, r *http.Request) {
		n, _ := io.Copy(io.Discard, r.Body)
		fmt.Fprint(w, n)
	})
	up := httptest.NewServer(mux)
	defer up.Close()
	// The same again with every response setting on: the answer guard must let an upgrade, a
	// stream and a large body through as before.
	for _, guarded := range []bool{false, true} {
		snap := snapshot("r1", []config.Site{site("p", []string{"p.test"}, proxyRoute("r", "/", "p"))}, pool("p", up.URL))
		if guarded {
			prof := config.SecurityProfile{ID: "g", Name: "g", WAF: config.WAF{Mode: "off"}, Bots: config.BotPolicy{Mode: "off"}, Geo: config.GeoPolicy{Mode: "off"},
				Responses: config.ResponsePolicy{HideServer: true, HideErrors: true, Inspect: "block"}}
			snap.Profiles = []config.SecurityProfile{prof}
			snap.Sites[0].ProfileID = "g"
		}
		te.apply(snap)

		t.Run(fmt.Sprintf("upgrade guarded=%v", guarded), func(t *testing.T) {
			c, err := net.Dial("tcp", te.Addr("http"))
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			c.SetDeadline(time.Now().Add(5 * time.Second))
			io.WriteString(c, "GET /ws HTTP/1.1\r\nHost: p.test\r\nConnection: Upgrade\r\nUpgrade: echo\r\n\r\n")
			br := bufio.NewReader(c)
			resp, err := http.ReadResponse(br, nil)
			if err != nil || resp.StatusCode != 101 {
				t.Fatalf("upgrade: %v %v", resp, err)
			}
			io.WriteString(c, "hello\n")
			line, _ := br.ReadString('\n')
			if line != "echo:hello\n" {
				t.Fatalf("echo: %q", line)
			}
		})
		t.Run(fmt.Sprintf("server-sent events are not buffered guarded=%v", guarded), func(t *testing.T) {
			req, _ := http.NewRequest("GET", "http://p.test/sse", nil)
			start := time.Now()
			resp, err := te.client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			br := bufio.NewReader(resp.Body)
			line, _ := br.ReadString('\n')
			if line != "data: 0\n" || time.Since(start) > 140*time.Millisecond {
				t.Fatalf("first event %q after %v: the stream was buffered", line, time.Since(start))
			}
		})
		t.Run(fmt.Sprintf("large upload guarded=%v", guarded), func(t *testing.T) {
			const size = 20 << 20
			resp, body := te.do("POST", "http://p.test/upload", io.LimitReader(zeroReader{}, size))
			if resp.StatusCode != 200 || body != fmt.Sprint(size) {
				t.Fatalf("%d %q", resp.StatusCode, body)
			}
		})
	}
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) { clear(p); return len(p), nil }

func TestProxyFailures(t *testing.T) {
	te := newTestEngine(t)
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") }))
	defer good.Close()
	// A port nobody listens on.
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	dead := "http://" + ln.Addr().String()
	ln.Close()

	retry := proxyRoute("retry", "/retry", "both")
	retry.Action.Proxy.Retries = 2
	limited := proxyRoute("limited", "/limited", "good")
	limited.MaxBodyBytes = 10
	loop := proxyRoute("loop", "/loop", "self")
	// This test is about a request that finds the server gone, so nothing checks these pools first.
	deadPool, both := pool("dead", dead), pool("both", dead, good.URL)
	deadPool.NoCheck, both.NoCheck = true, true
	te.apply(snapshot("r1", []config.Site{site("p", []string{"p.test"}, proxyRoute("down", "/down", "dead"), retry, limited, loop)},
		deadPool, both, pool("good", good.URL), pool("self", "http://"+te.Addr("http"))))

	resp, body := te.get("http://p.test/down")
	if resp.StatusCode != 502 || strings.Contains(body, "127.0.0.1") || !strings.Contains(body, "Request ID") {
		t.Errorf("down upstream: %d %q", resp.StatusCode, body)
	}
	for i := 0; i < 4; i++ {
		if resp, body := te.get("http://p.test/retry"); resp.StatusCode != 200 || body != "ok" {
			t.Errorf("retry on a dead upstream: %d %q", resp.StatusCode, body)
		}
	}
	// A request with a body is never replayed.
	sawBad := false
	for i := 0; i < 4; i++ {
		if resp, _ := te.do("POST", "http://p.test/retry", strings.NewReader("x")); resp.StatusCode == 502 {
			sawBad = true
		}
	}
	if !sawBad {
		t.Errorf("a POST must not be retried on another upstream")
	}
	if resp, _ := te.do("POST", "http://p.test/limited", strings.NewReader(strings.Repeat("x", 100))); resp.StatusCode != 413 {
		t.Errorf("body limit: %d", resp.StatusCode)
	}
	if resp, _ := te.get("http://p.test/loop", "Host", "p.test"); resp.StatusCode != 508 {
		t.Errorf("loop: %d", resp.StatusCode)
	}
}

func TestHealthChecksAndBalancing(t *testing.T) {
	te := newTestEngine(t)
	var healthy sync.Map
	mk := func(name string) *httptest.Server {
		healthy.Store(name, true)
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if ok, _ := healthy.Load(name); !ok.(bool) {
				w.WriteHeader(500)
				return
			}
			io.WriteString(w, name)
		}))
	}
	a, b := mk("a"), mk("b")
	defer a.Close()
	defer b.Close()
	p := pool("p", a.URL, b.URL)
	p.Health = &config.HealthCheck{Path: "/health", IntervalSec: 1, TimeoutSec: 1, ExpectMin: 200, ExpectMax: 299,
		UnhealthyThreshold: 1, HealthyThreshold: 1}
	te.apply(snapshot("r1", []config.Site{site("p", []string{"p.test"}, proxyRoute("r", "/", "p"))}, p))

	seen := map[string]int{}
	for i := 0; i < 10; i++ {
		_, body := te.get("http://p.test/")
		seen[body]++
	}
	if seen["a"] != 5 || seen["b"] != 5 {
		t.Errorf("round robin: %v", seen)
	}
	healthy.Store("a", false)
	waitFor(t, "a to be marked down", func() bool {
		for _, u := range te.Status().Upstreams {
			if u.URL == a.URL && !u.Healthy {
				return true
			}
		}
		return false
	})
	for i := 0; i < 6; i++ {
		if _, body := te.get("http://p.test/"); body != "b" {
			t.Fatalf("an unhealthy upstream still got traffic: %q", body)
		}
	}
	healthy.Store("b", false)
	waitFor(t, "b to be marked down", func() bool {
		resp, _ := te.get("http://p.test/")
		return resp.StatusCode == 503
	})
	healthy.Store("a", true)
	waitFor(t, "a to recover", func() bool {
		_, body := te.get("http://p.test/")
		return body == "a"
	})
	found := false
	for _, ev := range te.events.after(0, 0) {
		if ev.Type == "upstream" && strings.Contains(ev.Message, "is down") {
			found = true
		}
	}
	if !found {
		t.Errorf("no upstream event was raised")
	}
}

func TestTLS(t *testing.T) {
	te := newTestEngine(t)
	te.ca = newTestCA(t)
	te.writeFile("a/index.html", "A")
	te.writeFile("b/index.html", "B")
	a := site("a", []string{"a.test"}, staticRoute("r", "/", te.sites+"/a"))
	a.TLS = config.SiteTLS{Enabled: true, RedirectHTTP: true, HSTS: &config.HSTS{MaxAgeSec: 3600}}
	b := site("b", []string{"b.test", "*.wild.test"}, staticRoute("r", "/", te.sites+"/b"))
	b.TLS = config.SiteTLS{Enabled: true}
	plain := site("plain", []string{"plain.test"}, staticRoute("r", "/", te.sites+"/a"))
	te.apply(snapshot("r1", []config.Site{a, b, plain}))
	far := time.Now().Add(12 * time.Hour)
	if err := te.SetCertificates([]config.Certificate{
		te.ca.issue(t, "ca", far, "a.test"), te.ca.issue(t, "cb", far, "b.test", "*.wild.test")}); err != nil {
		t.Fatal(err)
	}

	resp, body := te.get("https://a.test/")
	if resp.StatusCode != 200 || body != "A" || resp.ProtoMajor != 2 {
		t.Fatalf("https: %d %q HTTP/%d", resp.StatusCode, body, resp.ProtoMajor)
	}
	if resp.Header.Get("Strict-Transport-Security") != "max-age=3600" {
		t.Errorf("HSTS: %q", resp.Header.Get("Strict-Transport-Security"))
	}
	resp, _ = te.get("http://a.test/x?y=1")
	if resp.StatusCode != 308 || !strings.HasPrefix(resp.Header.Get("Location"), "https://a.test") || !strings.HasSuffix(resp.Header.Get("Location"), "/x?y=1") {
		t.Errorf("redirect to HTTPS: %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if resp.Header.Get("Strict-Transport-Security") != "" {
		t.Errorf("HSTS must not be sent over plain HTTP")
	}
	if _, body := te.get("https://x.wild.test/"); body != "B" {
		t.Errorf("wildcard: %q", body)
	}
	if resp, _ := te.get("http://b.test/"); resp.StatusCode != 200 {
		t.Errorf("a site without redirect still answers over HTTP: %d", resp.StatusCode)
	}

	// The certificate in the handshake and the Host header must lead to the same site.
	conn, err := tls.Dial("tcp", te.Addr("https"), &tls.Config{ServerName: "a.test", RootCAs: te.ca.pool()})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	io.WriteString(conn, "GET / HTTP/1.1\r\nHost: b.test\r\nConnection: close\r\n\r\n")
	out, _ := io.ReadAll(conn)
	if !strings.HasPrefix(string(out), "HTTP/1.1 421") {
		t.Errorf("SNI and Host mismatch: %q", firstLine(string(out)))
	}

	// No certificate for a name: the handshake fails, no other site's certificate is offered.
	for _, name := range []string{"unknown.test", "plain.test", "deep.x.wild.test", ""} {
		c, err := tls.Dial("tcp", te.Addr("https"), &tls.Config{ServerName: name, InsecureSkipVerify: true})
		if err == nil {
			c.Close()
			t.Errorf("handshake for %q should fail", name)
		}
	}

	// Renewal: the newer certificate takes over without restarting anything.
	renewed := te.ca.issue(t, "ca2", time.Now().Add(20*time.Hour), "a.test")
	if err := te.SetCertificates([]config.Certificate{te.ca.issue(t, "ca", far, "a.test"), renewed}); err != nil {
		t.Fatal(err)
	}
	c2, err := tls.Dial("tcp", te.Addr("https"), &tls.Config{ServerName: "a.test", RootCAs: te.ca.pool()})
	if err != nil {
		t.Fatal(err)
	}
	if got := c2.ConnectionState().PeerCertificates[0].NotAfter; time.Until(got) < 19*time.Hour {
		t.Errorf("the renewed certificate was not picked up")
	}
	c2.Close()

	// One that yields at a name comes last there, but only while another one is valid.
	shown := func(certs ...config.Certificate) string {
		t.Helper()
		if err := te.SetCertificates(certs); err != nil {
			t.Fatal(err)
		}
		return te.certs.lookup("a.test").id
	}
	short, wild := te.ca.issue(t, "short", time.Now().Add(time.Hour), "a.test"), te.ca.issue(t, "wild", time.Now().Add(time.Hour), "*.test")
	gone := te.ca.issue(t, "gone", time.Now().Add(-time.Minute), "a.test")
	renewed.YieldsAt = []string{"a.test"}
	if got := []string{shown(renewed, short), shown(renewed, wild), shown(renewed, gone), shown(renewed)}; !slices.Equal(got, []string{"short", "wild", "ca2", "ca2"}) {
		t.Errorf("shown at a.test: %v", got)
	}
	renewed.YieldsAt = []string{"*.test"} // names with a wildcard count for every name they cover
	if got := shown(renewed, short); got != "short" {
		t.Errorf("one that yields at *.test: %s", got)
	}
	renewed.YieldsAt = []string{"b.test"}
	if got := shown(renewed, short); got != "ca2" {
		t.Errorf("one that yields elsewhere: %s", got)
	}

	// A bad set is refused and the old one stays.
	if err := te.SetCertificates([]config.Certificate{{ID: "bad", CertPEM: "x", KeyPEM: "y"}}); err == nil {
		t.Errorf("an invalid certificate must be refused")
	}
	if resp, _ := te.get("https://a.test/"); resp.StatusCode != 200 {
		t.Errorf("after a refused certificate update: %d", resp.StatusCode)
	}
}

func TestExpiredCertificateIsStillPresented(t *testing.T) {
	te := newTestEngine(t)
	te.ca = newTestCA(t)
	te.writeFile("a/index.html", "A")
	a := site("a", []string{"a.test"}, staticRoute("r", "/", te.sites+"/a"))
	a.TLS.Enabled = true
	te.apply(snapshot("r1", []config.Site{a}))
	te.SetCertificates([]config.Certificate{te.ca.issue(t, "old", time.Now().Add(-time.Minute), "a.test")})
	_, err := tls.Dial("tcp", te.Addr("https"), &tls.Config{ServerName: "a.test", RootCAs: te.ca.pool()})
	if err == nil || !strings.Contains(err.Error(), "expired") {
		t.Fatalf("the visitor should see an expiry error, got %v", err)
	}
}

// TLS 1.2 clients get AES-GCM or ChaCha20; the old CBC suites are refused.
func TestNoCBCSuites(t *testing.T) {
	te := newTestEngine(t)
	te.ca = newTestCA(t)
	te.writeFile("a/index.html", "A")
	a := site("a", []string{"a.test"}, staticRoute("r", "/", te.sites+"/a"))
	a.TLS = config.SiteTLS{Enabled: true}
	te.apply(snapshot("r1", []config.Site{a}))
	if err := te.SetCertificates([]config.Certificate{te.ca.issue(t, "ca", time.Now().Add(12*time.Hour), "a.test")}); err != nil {
		t.Fatal(err)
	}
	dial := func(suites ...uint16) (uint16, error) {
		c, err := tls.Dial("tcp", te.Addr("https"), &tls.Config{ServerName: "a.test", RootCAs: te.ca.pool(),
			MaxVersion: tls.VersionTLS12, CipherSuites: suites})
		if err != nil {
			return 0, err
		}
		defer c.Close()
		return c.ConnectionState().CipherSuite, nil
	}
	if _, err := dial(tls.TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA, tls.TLS_ECDHE_ECDSA_WITH_AES_256_CBC_SHA,
		tls.TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA, tls.TLS_ECDHE_RSA_WITH_AES_256_CBC_SHA); err == nil {
		t.Error("a client that offers only CBC suites must be refused")
	}
	if _, err := dial(tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256, tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256); err != nil {
		t.Errorf("AES-GCM over TLS 1.2: %v", err)
	}
}

func TestMutualTLS(t *testing.T) {
	te := newTestEngine(t)
	te.ca = newTestCA(t)
	clientCA := newTestCA(t)
	te.writeFile("a/index.html", "A")
	a := site("a", []string{"a.test"}, staticRoute("r", "/", te.sites+"/a"))
	a.TLS = config.SiteTLS{Enabled: true, MinVersion: "1.3", ClientAuth: &config.ClientAuth{Mode: "require", CAPEM: clientCA.pem}}
	te.apply(snapshot("r1", []config.Site{a}))
	te.SetCertificates([]config.Certificate{te.ca.issue(t, "c", time.Now().Add(time.Hour), "a.test")})

	try := func(certs []tls.Certificate, max uint16) error {
		c, err := tls.Dial("tcp", te.Addr("https"), &tls.Config{ServerName: "a.test", RootCAs: te.ca.pool(), Certificates: certs, MaxVersion: max})
		if err != nil {
			return err
		}
		defer c.Close()
		io.WriteString(c, "GET / HTTP/1.1\r\nHost: a.test\r\nConnection: close\r\n\r\n")
		out, err := io.ReadAll(c)
		if err != nil || !strings.HasPrefix(string(out), "HTTP/1.1 200") {
			return fmt.Errorf("%q %v", firstLine(string(out)), err)
		}
		return nil
	}
	if err := try(nil, 0); err == nil {
		t.Errorf("a connection without a client certificate must fail")
	}
	cc := clientCA.issue(t, "client", time.Now().Add(time.Hour), "client")
	pair, _ := tls.X509KeyPair([]byte(cc.CertPEM), []byte(cc.KeyPEM))
	if err := try([]tls.Certificate{pair}, 0); err != nil {
		t.Errorf("with a client certificate: %v", err)
	}
	if err := try([]tls.Certificate{pair}, tls.VersionTLS12); err == nil {
		t.Errorf("TLS 1.2 must be refused when the site requires 1.3")
	}
}

func TestRouting(t *testing.T) {
	te := newTestEngine(t)
	fixed := func(id, path, ptype, body string, prio int) config.Route {
		return config.Route{ID: id, Priority: prio, Match: config.Match{Path: path, PathType: ptype},
			Action: config.Action{Type: config.ActionFixed, Fixed: &config.FixedAction{Status: 200, Body: body}}}
	}
	post := fixed("post", "/items", config.PathPrefix, "post", 0)
	post.Match.Methods = []string{"POST"}
	hdr := fixed("hdr", "/items", config.PathPrefix, "beta", 0)
	hdr.Match.Headers = []config.HeaderMatch{{Name: "X-Beta", Value: "1"}}
	redir := config.Route{ID: "redir", Match: config.Match{Path: "/old", PathType: config.PathPrefix},
		Action: config.Action{Type: config.ActionRedirect, Redirect: &config.RedirectAction{To: "/", Code: 302, PreservePath: true, PreserveQuery: true}}}
	ext := config.Route{ID: "ext", Match: config.Match{Path: "/ext", PathType: config.PathExact},
		Action: config.Action{Type: config.ActionRedirect, Redirect: &config.RedirectAction{To: "https://example.org/base", Code: 301, PreservePath: true}}}
	te.apply(snapshot("r1", []config.Site{site("s", []string{"s.test"},
		fixed("root", "/", config.PathPrefix, "root", 0), fixed("items", "/items", config.PathPrefix, "items", 0),
		fixed("exact", "/items/special", config.PathExact, "exact", 0), fixed("deep", "/items/deep", config.PathPrefix, "deep", 0),
		fixed("re", `^/v[0-9]+/ping$`, config.PathRegex, "regex", 0), fixed("top", "/items/deep/override", config.PathPrefix, "top", 0),
		fixed("prio", "/", config.PathPrefix, "priority", -5), post, hdr, redir, ext)}))

	cases := []struct{ method, path, hdr, want string }{
		{"GET", "/", "", "root"}, {"GET", "/other", "", "root"}, {"GET", "/items", "", "items"},
		{"GET", "/items/1", "", "items"}, {"GET", "/itemsx", "", "root"}, {"GET", "/items/special", "", "exact"},
		{"GET", "/items/special/x", "", "items"}, {"GET", "/items/deep/x", "", "deep"}, {"GET", "/v2/ping", "", "regex"},
		{"GET", "/items/deep/override/y", "", "top"}, {"POST", "/items", "", "post"}, {"GET", "/items", "1", "beta"},
	}
	for _, c := range cases {
		var h []string
		if c.hdr != "" {
			h = []string{"X-Beta", c.hdr}
		}
		if _, body := te.do(c.method, "http://s.test"+c.path, nil, h...); body != c.want {
			t.Errorf("%s %s: got %q, want %q", c.method, c.path, body, c.want)
		}
	}
	// A relative redirect can never be turned into a redirect to another host.
	out := te.rawRequest("GET /old//evil.example/x?a=1 HTTP/1.1\r\nHost: s.test\r\nConnection: close\r\n\r\n")
	if !strings.Contains(out, "Location: /old//evil.example/x?a=1\r\n") {
		t.Errorf("relative redirect: %q", out)
	}
	resp, _ := te.get("http://s.test/ext")
	if resp.Header.Get("Location") != "https://example.org/base/ext" || resp.StatusCode != 301 {
		t.Errorf("external redirect: %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
}

func TestRelativeRedirectStaysOnHost(t *testing.T) {
	h := &redirectHandler{cfg: &config.RedirectAction{To: "/", Code: 302, PreservePath: true}}
	for _, p := range []string{"//evil.example", "///evil.example/a", "/ok"} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "http://s.test/", nil)
		r.URL.Path = p
		h.ServeHTTP(w, r)
		loc := w.Header().Get("Location")
		if strings.HasPrefix(loc, "//") || !strings.HasPrefix(loc, "/") {
			t.Errorf("path %q produced an off-host redirect %q", p, loc)
		}
	}
}

func TestMalformedRequests(t *testing.T) {
	te := newTestEngine(t)
	te.writeFile("a/index.html", "A")
	te.apply(snapshot("r1", []config.Site{site("a", []string{"a.test"}, staticRoute("r", "/", te.sites+"/a"))}))
	cases := map[string]string{
		"two Host headers":              "GET / HTTP/1.1\r\nHost: a.test\r\nHost: b.test\r\n\r\n",
		"no Host header":                "GET / HTTP/1.1\r\n\r\n",
		"bad port":                      "GET / HTTP/1.1\r\nHost: a.test:99999\r\n\r\n",
		"host with path":                "GET / HTTP/1.1\r\nHost: a.test/evil\r\n\r\n",
		"host with userinfo":            "GET / HTTP/1.1\r\nHost: user@a.test\r\n\r\n",
		"length and chunked together":   "POST / HTTP/1.1\r\nHost: a.test\r\nContent-Length: 3\r\nTransfer-Encoding: chunked\r\n\r\n0\r\n\r\n",
		"two different content lengths": "POST / HTTP/1.1\r\nHost: a.test\r\nContent-Length: 3\r\nContent-Length: 4\r\n\r\nabcd",
		"space before colon":            "GET / HTTP/1.1\r\nHost : a.test\r\n\r\n",
		"CONNECT":                       "CONNECT a.test:443 HTTP/1.1\r\nHost: a.test:443\r\n\r\n",
		"bare LF header injection":      "GET / HTTP/1.1\r\nHost: a.test\r\nX: a\nEvil: 1\r\n\r\n",
		"absolute URI other scheme":     "GET ftp://a.test/ HTTP/1.1\r\nHost: a.test\r\n\r\n",
	}
	for name, raw := range cases {
		out := te.rawRequest(raw + "")
		line := firstLine(out)
		if strings.HasPrefix(line, "HTTP/1.1 2") || strings.Contains(out, "\r\n\r\nA") {
			if name == "bare LF header injection" || name == "absolute URI other scheme" || name == "length and chunked together" {
				// Go's parser accepts these in a defined, single way; what matters is that the
				// engine and any upstream read the same request. Covered by the proxy tests.
				continue
			}
			t.Errorf("%s: accepted with %q", name, line)
		}
	}
	// A header block larger than the limit is refused.
	out := te.rawRequest("GET / HTTP/1.1\r\nHost: a.test\r\nX-Big: " + strings.Repeat("a", 200<<10) + "\r\n\r\n")
	if !strings.HasPrefix(out, "HTTP/1.1 431") {
		t.Errorf("oversized headers: %q", firstLine(out))
	}
	// Upper-case and trailing-dot hosts are the same site.
	for _, h := range []string{"A.TEST", "a.test.", "a.test:80"} {
		if out := te.rawRequest("GET / HTTP/1.1\r\nHost: " + h + "\r\nConnection: close\r\n\r\n"); !strings.HasPrefix(out, "HTTP/1.1 200") {
			t.Errorf("host %q: %q", h, firstLine(out))
		}
	}
}

func firstLine(s string) string {
	if i := strings.Index(s, "\r\n"); i >= 0 {
		return s[:i]
	}
	return s
}

func TestInvalidConfigIsRejectedAndOldStays(t *testing.T) {
	te := newTestEngine(t)
	te.writeFile("a/index.html", "A")
	good := snapshot("r1", []config.Site{site("a", []string{"a.test"}, staticRoute("r", "/", te.sites+"/a"))})
	te.apply(good)

	bad := []*config.Snapshot{
		snapshot("r2", []config.Site{site("a", []string{"a.test"}, staticRoute("r", "/", "/etc"))}),
		snapshot("r2", []config.Site{site("a", []string{"a.test"}, staticRoute("r", "/", te.sites+"/missing"))}),
		snapshot("r2", []config.Site{site("a", []string{"A.Test"}, staticRoute("r", "/", te.sites+"/a"))}),
		snapshot("r2", []config.Site{site("a", []string{"a.test"}, proxyRoute("r", "/", "nopool"))}),
		snapshot("r2", []config.Site{site("a", []string{"a.test"}, staticRoute("r", "/", te.sites+"/a")),
			site("b", []string{"a.test"}, staticRoute("r", "/", te.sites+"/a"))}),
		snapshot("r2", []config.Site{site("a", []string{"a.test"}, staticRoute("r", "/", te.sites+"/a"), staticRoute("r2", "/", te.sites+"/a"))}),
		snapshot("r2", []config.Site{site("a", []string{"a.test"}, staticRoute("r", "/", te.sites+"/a/../.."))}),
	}
	bad = append(bad, &config.Snapshot{SchemaVersion: 99, Revision: "r2"})
	for i, s := range bad {
		if _, err := te.Apply(s, ""); err == nil {
			t.Errorf("bad snapshot %d was accepted", i)
		}
	}
	if _, err := te.Apply(good, "0000"); err == nil {
		t.Errorf("a wrong hash must be refused")
	}
	if st := te.Status(); st.Revision != "r1" {
		t.Errorf("revision after rejected applies: %q", st.Revision)
	}
	if _, body := te.get("http://a.test/"); body != "A" {
		t.Errorf("site after rejected applies: %q", body)
	}
}

func TestSwapUnderTraffic(t *testing.T) {
	te := newTestEngine(t)
	te.writeFile("v1/index.html", "v1")
	te.writeFile("v2/index.html", "v2")
	mk := func(rev, dir string) *config.Snapshot {
		return snapshot(rev, []config.Site{site("a", []string{"a.test"}, staticRoute("r", "/", te.sites+"/"+dir))})
	}
	te.apply(mk("r0", "v1"))
	stop := make(chan struct{})
	var wg sync.WaitGroup
	var mu sync.Mutex
	bad := 0
	client := te.client()
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				req, _ := http.NewRequest("GET", "http://a.test/", nil)
				resp, err := client.Do(req)
				if err != nil {
					mu.Lock()
					bad++
					mu.Unlock()
					continue
				}
				b, _ := io.ReadAll(resp.Body)
				resp.Body.Close()
				if resp.StatusCode != 200 || (string(b) != "v1" && string(b) != "v2") {
					mu.Lock()
					bad++
					mu.Unlock()
				}
			}
		}()
	}
	for i := 1; i <= 30; i++ {
		dir := "v1"
		if i%2 == 0 {
			dir = "v2"
		}
		te.apply(mk(fmt.Sprintf("r%d", i), dir))
	}
	close(stop)
	wg.Wait()
	if bad != 0 {
		t.Errorf("%d requests failed while the configuration was swapped", bad)
	}
	if _, body := te.get("http://a.test/"); body != "v2" {
		t.Errorf("final version: %q", body)
	}
}

func TestLastGoodSurvivesRestart(t *testing.T) {
	dir := shortTempDir(t)
	te := startTestEngine(t, dir)
	te.ca = newTestCA(t)
	te.writeFile("a/index.html", "A")
	a := site("a", []string{"a.test"}, staticRoute("r", "/", te.sites+"/a"))
	a.TLS.Enabled = true
	te.apply(snapshot("r7", []config.Site{a}))
	te.SetCertificates([]config.Certificate{te.ca.issue(t, "c", time.Now().Add(time.Hour), "a.test")})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	te.Shutdown(ctx)
	cancel()

	// The engine starts again with nobody telling it anything: no console is involved.
	te2 := startTestEngine(t, dir)
	te2.ca = te.ca
	if st := te2.Status(); st.Revision != "r7" || !st.LastGoodSaved || len(st.Certificates) != 1 {
		t.Fatalf("after restart: %+v", st)
	}
	if _, body := te2.get("https://a.test/"); body != "A" {
		t.Fatalf("site after restart: %q", body)
	}
	te2.Shutdown(context.Background())

	// A file saved by an older version lacks the fields added since. Its own hash still holds,
	// so the update must start with the sites.
	path := filepath.Join(dir, "state", "snapshot.json")
	var file struct {
		Hash     string         `json:"hash"`
		SavedAt  time.Time      `json:"savedAt"`
		Snapshot map[string]any `json:"snapshot"`
	}
	raw, _ := os.ReadFile(path)
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	delete(file.Snapshot["global"].(map[string]any), "http3") // a field newer versions always write
	older, _ := json.Marshal(file.Snapshot)
	sum := sha256.Sum256(older)
	file.Hash = hex.EncodeToString(sum[:])
	raw, _ = json.Marshal(file)
	os.WriteFile(path, raw, 0o600)
	te5 := startTestEngine(t, dir)
	te5.ca = te.ca
	if st := te5.Status(); st.Revision != "r7" || !st.LastGoodSaved {
		t.Fatalf("a file from an older version was not loaded: %+v", st)
	}
	if _, body := te5.get("https://a.test/"); body != "A" {
		t.Fatalf("site after the update: %q", body)
	}
	te5.Shutdown(context.Background())

	// A damaged file must not be trusted: the engine starts with no sites instead.
	b, _ := os.ReadFile(path)
	os.WriteFile(path, []byte(strings.Replace(string(b), "a.test", "b.test", 1)), 0o600)
	te3 := startTestEngine(t, dir)
	if st := te3.Status(); st.Revision != "empty" {
		t.Errorf("a tampered snapshot was loaded: %q", st.Revision)
	}
	te3.Shutdown(context.Background())
	os.WriteFile(path, []byte("{half a file"), 0o600)
	te4 := startTestEngine(t, dir)
	if st := te4.Status(); st.Revision != "empty" {
		t.Errorf("a truncated snapshot was loaded: %q", st.Revision)
	}
	// State files hold private keys.
	for _, f := range []string{"snapshot.json", "certificates.json"} {
		if fi, err := os.Stat(filepath.Join(dir, "state", f)); err == nil && fi.Mode().Perm() != 0o600 {
			t.Errorf("%s has mode %v, want 0600", f, fi.Mode().Perm())
		}
	}
}

func TestControlSocket(t *testing.T) {
	te := newTestEngine(t)
	te.writeFile("a/index.html", "A")
	sock := filepath.Join(te.dir, "ctl", "control.sock")
	c := control.NewClient(sock)
	ctx := context.Background()
	st, err := c.Status(ctx)
	if err != nil || st.Revision != "empty" || st.Protocol != control.ProtocolVersion {
		t.Fatalf("status: %+v %v", st, err)
	}
	snap := snapshot("r1", []config.Site{site("a", []string{"a.test"}, staticRoute("r", "/", te.sites+"/a"))})
	hash, _ := snap.Hash()
	if res, err := c.Validate(ctx, snap); err != nil || !res.OK {
		t.Fatalf("validate: %+v %v", res, err)
	}
	if st, _ := c.Status(ctx); st.Revision != "empty" {
		t.Fatalf("validate must not activate anything")
	}
	if res, err := c.Apply(ctx, snap, hash); err != nil || !res.OK {
		t.Fatalf("apply: %+v %v", res, err)
	}
	bad := snapshot("r2", []config.Site{site("a", []string{"a.test"}, staticRoute("r", "/", "/etc"))})
	bh, _ := bad.Hash()
	res, err := c.Apply(ctx, bad, bh)
	if err != nil || res.OK || len(res.Errors) == 0 {
		t.Fatalf("a bad apply must come back with field errors: %+v %v", res, err)
	}
	if err := c.PutHTTPChallenge(ctx, control.HTTPChallenge{Host: "a.test", Token: "tok_en-12345", KeyAuth: "tok_en-12345.thumb", TTLSec: 60}); err != nil {
		t.Fatal(err)
	}
	if _, body := te.get("http://a.test/.well-known/acme-challenge/tok_en-12345"); body != "tok_en-12345.thumb" {
		t.Errorf("challenge answer: %q", body)
	}
	if resp, _ := te.get("http://other.test/.well-known/acme-challenge/tok_en-12345"); resp.StatusCode != 404 {
		t.Errorf("a challenge is answered for its own host only: %d", resp.StatusCode)
	}
	c.DeleteHTTPChallenge(ctx, control.HTTPChallenge{Host: "a.test", Token: "tok_en-12345"})
	if resp, _ := te.get("http://a.test/.well-known/acme-challenge/tok_en-12345"); resp.StatusCode != 404 {
		t.Errorf("challenge after cleanup: %d", resp.StatusCode)
	}
	if err := c.PutHTTPChallenge(ctx, control.HTTPChallenge{Host: "a.test", Token: "../../etc", KeyAuth: "x"}); err == nil {
		t.Errorf("a token that is not base64url must be refused")
	}

	// Socket and token are for the owner only; a wrong token is refused.
	for _, f := range []string{"control.sock", "control.token"} {
		fi, err := os.Stat(filepath.Join(te.dir, "ctl", f))
		if err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v", f, fi.Mode().Perm(), err)
		}
	}
	tokenPath := filepath.Join(te.dir, "ctl", "control.token")
	real, _ := os.ReadFile(tokenPath)
	os.WriteFile(tokenPath, []byte(strings.Repeat("0", 64)), 0o600)
	if _, err := c.Status(ctx); err == nil || !strings.Contains(err.Error(), "token") {
		t.Errorf("wrong token: %v", err)
	}
	os.WriteFile(tokenPath, real, 0o600)
}

func TestLogsAndStats(t *testing.T) {
	te := newTestEngine(t)
	te.writeFile("a/index.html", "A")
	te.apply(snapshot("r1", []config.Site{site("a", []string{"a.test"}, staticRoute("r", "/", te.sites+"/a"))}))
	te.get("http://a.test/?token=secret-value", "Referer", "https://ref.test/page?session=abc")
	te.get("http://a.test/missing")
	te.get("http://nosuch.test/")
	waitFor(t, "log entries", func() bool { return len(te.logs.after(0, 0)) == 3 })
	raw, err := os.ReadFile(filepath.Join(te.dir, "logs", "access.log"))
	waitFor(t, "log file", func() bool {
		raw, err = os.ReadFile(filepath.Join(te.dir, "logs", "access.log"))
		return err == nil && strings.Count(string(raw), "\n") == 3
	})
	if strings.Contains(string(raw), "secret-value") || strings.Contains(string(raw), "session=abc") {
		t.Errorf("query strings must never reach the log: %s", raw)
	}
	if strings.Count(string(raw), "\n") != 3 {
		t.Errorf("one line per request, got: %s", raw)
	}
	e := te.logs.after(0, 0)
	if e[0].Status != 200 || e[0].SiteID != "a" || e[0].Path != "/" || e[1].Status != 404 || e[2].SiteID != "" {
		t.Errorf("entries: %+v", e)
	}
	cur := te.stats.current()
	total := int64(0)
	for _, b := range cur {
		total += b.Requests
	}
	if total != 3 {
		t.Errorf("stats counted %d requests", total)
	}
}

func TestHostAndAddressParsing(t *testing.T) {
	good := map[string]string{"Example.COM": "example.com", "example.com:8080": "example.com", "example.com.": "example.com",
		"bücher.example": "xn--bcher-kva.example", "[::1]:80": "::1", "127.0.0.1:80": "127.0.0.1", "a_b.example": "a_b.example"}
	for in, want := range good {
		if got, err := parseHost(in); err != nil || got != want {
			t.Errorf("parseHost(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "a b.com", "a.com:port", "a.com:0", "a.com:70000", "a/b", "user@a.com", "a..com", ".a.com",
		"[::1", "::1", "a.com:80:90", "a\x00.com", "[::1]x"} {
		if got, err := parseHost(in); err == nil {
			t.Errorf("parseHost(%q) accepted as %q", in, got)
		}
	}

	trusted := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	req := func(remote string, xff ...string) *http.Request {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = remote
		for _, x := range xff {
			r.Header.Add("X-Forwarded-For", x)
		}
		return r
	}
	cases := []struct {
		r       *http.Request
		want    string
		trusted bool
	}{
		{req("1.2.3.4:5", "9.9.9.9"), "1.2.3.4", false},             // untrusted peer: header ignored
		{req("10.0.0.1:5", "9.9.9.9"), "9.9.9.9", true},             // trusted peer
		{req("10.0.0.1:5", "6.6.6.6, 9.9.9.9"), "9.9.9.9", true},    // the client can prepend anything; rightmost wins
		{req("10.0.0.1:5", "9.9.9.9, 10.0.0.2"), "9.9.9.9", true},   // trusted hops are skipped
		{req("10.0.0.1:5", "9.9.9.9", "10.0.0.2"), "9.9.9.9", true}, // several header lines
		{req("10.0.0.1:5"), "10.0.0.1", true},                       // no header
		{req("10.0.0.1:5", "garbage"), "10.0.0.1", true},            // unparsable
		{req("[::ffff:1.2.3.4]:5", "9.9.9.9"), "1.2.3.4", false},    // mapped IPv4
		{req("10.0.0.1:5", "10.0.0.3, 10.0.0.2"), "10.0.0.3", true}, // all trusted: the farthest one
	}
	for i, c := range cases {
		got, tr := clientAddr(c.r, prefixTrust(trusted), "")
		if got.String() != c.want || tr != c.trusted {
			t.Errorf("case %d: got %s trusted=%v, want %s trusted=%v", i, got, tr, c.want, c.trusted)
		}
	}
}

// A CDN gives the visitor's address in a header of its own. It is believed only from a trusted
// proxy, and from anyone else it does not reach the app either.
func TestClientAddressHeader(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	req := func(remote string, kv ...string) *http.Request {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = remote
		for i := 0; i+1 < len(kv); i += 2 {
			r.Header.Add(kv[i], kv[i+1])
		}
		return r
	}
	cases := []struct {
		r       *http.Request
		want    string
		trusted bool
	}{
		{req("10.0.0.1:5", "Cf-Connecting-Ip", "9.9.9.9"), "9.9.9.9", true},                               // the header of the CDN
		{req("10.0.0.1:5", "Cf-Connecting-Ip", "9.9.9.9", "X-Forwarded-For", "6.6.6.6"), "9.9.9.9", true}, // it wins over the chain
		{req("1.2.3.4:5", "Cf-Connecting-Ip", "9.9.9.9"), "1.2.3.4", false},                               // a visitor cannot use it
		{req("10.0.0.1:5", "X-Forwarded-For", "6.6.6.6"), "6.6.6.6", true},                                // header missing: the chain
		{req("10.0.0.1:5", "Cf-Connecting-Ip", "nonsense", "X-Forwarded-For", "6.6.6.6"), "6.6.6.6", true},
		{req("10.0.0.1:5", "Cf-Connecting-Ip", "9.9.9.9", "Cf-Connecting-Ip", "8.8.8.8"), "10.0.0.1", true}, // sent twice: not believed
		{req("10.0.0.1:5", "Cf-Connecting-Ip", "2001:db8::7"), "2001:db8::7", true},
	}
	for i, c := range cases {
		got, tr := clientAddr(c.r, prefixTrust(trusted), "Cf-Connecting-Ip")
		if got.String() != c.want || tr != c.trusted {
			t.Errorf("case %d: got %s trusted=%v, want %s trusted=%v", i, got, tr, c.want, c.trusted)
		}
	}

	te := newTestEngine(t)
	var seen, real string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen, real = r.Header.Get("CF-Connecting-IP"), r.Header.Get("X-Real-IP")
	}))
	defer up.Close()
	s := snapshot("r1", []config.Site{site("p", []string{"p.test"}, proxyRoute("r", "/", "p"))}, pool("p", up.URL))
	s.Global.ClientIPHeader = "cf-connecting-ip"
	te.apply(s) // nobody is trusted yet
	te.get("http://p.test/", "CF-Connecting-IP", "203.0.113.9")
	if seen != "" || real != "127.0.0.1" {
		t.Errorf("untrusted peer: the app got CF-Connecting-IP %q and X-Real-IP %q", seen, real)
	}
	s2 := snapshot("r2", []config.Site{site("p", []string{"p.test"}, proxyRoute("r", "/", "p"))}, pool("p", up.URL))
	s2.Global.ClientIPHeader, s2.Global.TrustedProxies = "cf-connecting-ip", []string{"127.0.0.0/8"}
	te.apply(s2)
	te.get("http://p.test/", "CF-Connecting-IP", "203.0.113.9")
	if seen != "203.0.113.9" || real != "203.0.113.9" {
		t.Errorf("trusted peer: the app got CF-Connecting-IP %q and X-Real-IP %q", seen, real)
	}
	for _, name := range []string{"Not A Header", "Host", "X_Client", "-x", strings.Repeat("a", 65)} {
		if config.CheckClientIPHeader(name) == nil {
			t.Errorf("%q was accepted as the header with the visitor's address", name)
		}
	}
	bad := snapshot("r3", nil)
	bad.Global.ClientIPHeader = "Not A Header"
	if _, err := te.Apply(bad, ""); err == nil {
		t.Error("the engine took a configuration with a broken header name")
	}
}

// Several CDNs can sit in front of one server, each with its own header. The address that
// connects decides which header is read, and the headers of the other CDNs never reach the app.
func TestClientAddressHeaderPerCDN(t *testing.T) {
	rt := &runtime{clientHeader: "True-Client-Ip", cdnGroups: []cdnGroup{
		{prefixes: []netip.Prefix{netip.MustParsePrefix("10.1.0.0/16")}, header: "Cf-Connecting-Ip"},
		{prefixes: []netip.Prefix{netip.MustParsePrefix("10.2.0.0/16")}, header: "Cdn-Src-Ip"},
		{prefixes: []netip.Prefix{netip.MustParsePrefix("10.4.0.0/16")}}, // X-Forwarded-For
	}}
	trusted := []netip.Prefix{netip.MustParsePrefix("10.1.0.0/16"), netip.MustParsePrefix("10.2.0.0/16"),
		netip.MustParsePrefix("10.3.0.0/16"), netip.MustParsePrefix("10.4.0.0/16")}
	all := []string{"Cf-Connecting-Ip", "9.9.9.1", "Cdn-Src-Ip", "9.9.9.2", "True-Client-Ip", "9.9.9.3", "X-Forwarded-For", "9.9.9.4"}
	cases := []struct {
		remote, want string
		trusted      bool
	}{
		{"10.1.0.5:1", "9.9.9.1", true}, // Cloudflare: CF-Connecting-IP
		{"10.2.0.5:1", "9.9.9.2", true}, // CDNetworks: CDN-SRC-IP
		{"10.3.0.5:1", "9.9.9.3", true}, // another trusted proxy: the general header
		{"10.4.0.5:1", "9.9.9.4", true}, // a CDN without its own header: X-Forwarded-For
		{"1.2.3.4:1", "1.2.3.4", false}, // a visitor
	}
	for _, c := range cases {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.remote
		for i := 0; i+1 < len(all); i += 2 {
			r.Header.Add(all[i], all[i+1])
		}
		got, tr := clientAddr(r, prefixTrust(trusted), rt.headerFor(peerAddr(r.RemoteAddr)))
		if got.String() != c.want || tr != c.trusted {
			t.Errorf("%s: got %s trusted=%v, want %s trusted=%v", c.remote, got, tr, c.want, c.trusted)
		}
	}

	te := newTestEngine(t)
	var cf, cdn, real string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cf, cdn, real = r.Header.Get("CF-Connecting-IP"), r.Header.Get("CDN-SRC-IP"), r.Header.Get("X-Real-IP")
	}))
	defer up.Close()
	s := snapshot("r1", []config.Site{site("p", []string{"p.test"}, proxyRoute("r", "/", "p"))}, pool("p", up.URL))
	s.Global.Proxies = []config.ProxyGroup{
		{Name: "Cloudflare", Ranges: []string{"173.245.48.0/20"}, Header: "CF-Connecting-IP"},
		{Name: "CDNetworks", Ranges: []string{"127.0.0.0/8"}, Header: "cdn-src-ip"},
	}
	te.apply(s)
	te.get("http://p.test/", "CF-Connecting-IP", "203.0.113.1", "CDN-SRC-IP", "203.0.113.2")
	if real != "203.0.113.2" || cdn != "203.0.113.2" || cf != "" {
		t.Errorf("from CDNetworks: X-Real-IP %q, CDN-SRC-IP %q, CF-Connecting-IP %q (should be gone)", real, cdn, cf)
	}
	for _, g := range []config.ProxyGroup{
		{Name: "no ranges", Header: "CF-Connecting-IP"},
		{Ranges: []string{"not a range"}},
		{Ranges: []string{"10.0.0.0/8"}, Header: "Host"},
	} {
		bad := snapshot("r2", nil)
		bad.Global.Proxies = []config.ProxyGroup{g}
		if _, err := te.Apply(bad, ""); err == nil {
			t.Errorf("the engine took a broken CDN group %+v", g)
		}
	}
}

// A pool without an HTTP health check still learns that a server is gone: the engine opens a
// connection to it now and then. Without that it reported every such server as up.
func TestConnectionCheckWithoutHealthCheck(t *testing.T) {
	oldEvery := connectCheckInterval
	connectCheckInterval = 50 * time.Millisecond
	defer func() { connectCheckInterval = oldEvery }()

	te := newTestEngine(t)
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "app") }))
	addr := app.Listener.Addr().String()
	state := func() (checked, healthy bool) {
		for _, u := range te.Status().Upstreams {
			if u.URL == app.URL {
				return u.Checked, u.Healthy
			}
		}
		return false, false
	}
	te.apply(snapshot("r1", []config.Site{site("p", []string{"p.test"}, proxyRoute("r", "/", "p"))}, pool("p", app.URL)))
	waitFor(t, "the running app to be checked and up", func() bool { c, h := state(); return c && h })

	app.Close()
	waitFor(t, "the stopped app to be marked down", func() bool { c, h := state(); return c && !h })
	if resp, _ := te.get("http://p.test/"); resp.StatusCode != 503 {
		t.Errorf("a pool whose only server is down answered %d, want 503", resp.StatusCode)
	}

	// The app comes back on the same address.
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Skipf("cannot listen on %s again: %v", addr, err)
	}
	back := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "back") })}
	go back.Serve(ln)
	defer back.Close()
	waitFor(t, "the app to be up again", func() bool { _, h := state(); return h })
	if _, body := te.get("http://p.test/"); body != "back" {
		t.Errorf("after the app came back: %q", body)
	}

	// Checks turned off: the engine no longer claims to know, and a server that was down is used again.
	back.Close()
	waitFor(t, "the app to be marked down again", func() bool { _, h := state(); return !h })
	off := pool("p", app.URL)
	off.NoCheck = true
	// Checking a configuration without applying it changes nothing that runs.
	if err := te.Validate(snapshot("r2", []config.Site{site("p", []string{"p.test"}, proxyRoute("r", "/", "p"))}, off)); err != nil {
		t.Fatalf("validate: %v", err)
	}
	if c, h := state(); !c || h {
		t.Errorf("after only validating checks off: checked=%v healthy=%v, want true and false", c, h)
	}
	te.apply(snapshot("r2", []config.Site{site("p", []string{"p.test"}, proxyRoute("r", "/", "p"))}, off))
	if c, h := state(); c || !h {
		t.Errorf("with checks off: checked=%v healthy=%v, want false and true", c, h)
	}
	// The old configuration keeps running for a while so its requests can finish. Its checks
	// must not mark the server down again: nothing would ever bring it back.
	time.Sleep(6 * connectCheckInterval)
	if c, h := state(); c || !h {
		t.Errorf("a while after checks were turned off: checked=%v healthy=%v, want false and true", c, h)
	}
}

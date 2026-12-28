package engine

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/config"
	"github.com/fahed-alhammadi/wabby/internal/control"
)

const sqlLeak = "<html><body>Warning: You have an error in your SQL syntax; check the manual that corresponds to your MySQL server version for the right syntax to use near ''1''' at line 1</body></html>"

// leakyApp answers like an app with debugging left on.
func leakyApp(t *testing.T) *httptest.Server {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Server", "Apache/2.4.29 (Ubuntu)")
		w.Header().Set("X-AspNet-Version", "4.0.30319")
		switch r.URL.Path {
		case "/error":
			w.Header().Set("Content-Type", "text/html")
			w.WriteHeader(500)
			fmt.Fprint(w, "<pre>Traceback (most recent call last):\n  File \"/srv/app/views.py\", line 42\nDB_PASSWORD=hunter2</pre>")
		case "/sql":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, sqlLeak)
		case "/sqlgz":
			w.Header().Set("Content-Type", "text/html")
			w.Header().Set("Content-Encoding", "gzip")
			zw := gzip.NewWriter(w)
			fmt.Fprint(zw, sqlLeak)
			zw.Close()
		case "/listing":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, "<html><head><title>Index of /backup</title></head><body><h1>Index of /backup</h1><a href=\"db.sql\">db.sql</a></body></html>")
		case "/big":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, sqlLeak+strings.Repeat("<p>filler</p>", 2000))
			w.(http.Flusher).Flush()
		case "/partial":
			w.Header().Set("Content-Type", "text/html")
			w.Header().Set("Content-Range", fmt.Sprintf("bytes 0-%d/%d", len(sqlLeak)-1, len(sqlLeak)+1))
			w.WriteHeader(http.StatusPartialContent)
			fmt.Fprint(w, sqlLeak)
		case "/stream":
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: "+sqlLeak+"\n\n")
		case "/json":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"items":[{"id":1,"name":"Lamp"}],"note":"select a size"}`)
		default:
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, "<html><body><h1>Welcome</h1><p>Our SQL course starts in May. Select your seat.</p></body></html>")
		}
	}))
	t.Cleanup(up.Close)
	return up
}

func TestResponseShield(t *testing.T) {
	te := newTestEngine(t)
	up := leakyApp(t)
	browser := []string{"Accept", "text/html", "User-Agent", "Mozilla/5.0"}
	apply := func(rp config.ResponsePolicy) {
		p := profile("p", "off")
		p.Responses = rp
		te.apply(shieldSnapshot(te, up.URL, p, nil))
	}

	t.Run("without the settings the app's answer goes out as it is", func(t *testing.T) {
		apply(config.ResponsePolicy{})
		resp, body := te.get("http://s.test/error", browser...)
		if resp.StatusCode != 500 || !strings.Contains(body, "Traceback") || resp.Header.Get("Server") == "" {
			t.Errorf("%d %q server=%q", resp.StatusCode, body, resp.Header.Get("Server"))
		}
		if resp.Header.Get("X-Powered-By") != "" {
			t.Errorf("X-Powered-By is always removed")
		}
	})

	t.Run("light layer: software headers and the app's error page are hidden", func(t *testing.T) {
		apply(config.ResponsePolicy{HideServer: true, HideErrors: true})
		resp, body := te.get("http://s.test/error", browser...)
		if resp.StatusCode != 500 || strings.Contains(body, "Traceback") || strings.Contains(body, "hunter2") || !strings.Contains(body, "Request ID") {
			t.Errorf("error answer: %d %q", resp.StatusCode, body)
		}
		resp, body = te.get("http://s.test/", browser...)
		if resp.StatusCode != 200 || !strings.Contains(body, "Welcome") {
			t.Errorf("a normal page changed: %d %q", resp.StatusCode, body)
		}
		for _, h := range []string{"Server", "X-AspNet-Version"} {
			if v := resp.Header.Get(h); v != "" {
				t.Errorf("%s is still sent: %q", h, v)
			}
		}
		// Without inspection, a leak in a 200 answer is not looked at.
		if resp, body := te.get("http://s.test/sql", browser...); resp.StatusCode != 200 || !strings.Contains(body, "SQL syntax") {
			t.Errorf("the light layer changed a 200 answer: %d", resp.StatusCode)
		}
	})

	t.Run("detect: leaks are recorded and pass", func(t *testing.T) {
		apply(config.ResponsePolicy{Inspect: "detect"})
		before := eventsOf(te, "waf")
		resp, body := te.get("http://s.test/sql", browser...)
		if resp.StatusCode != 200 || body != sqlLeak {
			t.Errorf("detect changed the answer: %d %q", resp.StatusCode, body)
		}
		if eventsOf(te, "waf") != before+1 {
			t.Fatalf("no event for a leak in detect mode")
		}
		ev := te.events.after(0, 0)
		if last := ev[len(ev)-1]; !strings.Contains(last.Message, "In an answer") || last.Action != "detect" {
			t.Errorf("event: %+v", last)
		}
	})

	t.Run("block: leaks are stopped, everything else passes unchanged", func(t *testing.T) {
		apply(config.ResponsePolicy{Inspect: "block", InspectLimitBytes: 8 << 10})
		for _, p := range []string{"/sql", "/sqlgz", "/listing"} {
			resp, body := te.get("http://s.test"+p, browser...)
			if resp.StatusCode != 502 || strings.Contains(body, "SQL syntax") || strings.Contains(body, "db.sql") || resp.Header.Get("Content-Encoding") != "" {
				t.Errorf("%s: %d %q", p, resp.StatusCode, body)
			}
		}
		// A request for a part does not skip the check when the app sends all of it.
		if resp, body := te.get("http://s.test/sql", append([]string{"Range", "bytes=0-"}, browser...)...); resp.StatusCode != 502 || strings.Contains(body, "SQL syntax") {
			t.Errorf("a full answer to a Range request: %d %q", resp.StatusCode, body)
		}
		for _, c := range []struct {
			path string
			hdr  []string
			want string
		}{
			{"/", browser, "Welcome"},
			{"/json", []string{"Accept", "application/json"}, `"Lamp"`},
			{"/big", browser, "filler"},                                                   // over the limit: sent unchecked
			{"/stream", browser, "SQL syntax"},                                            // a stream is never held
			{"/partial", append([]string{"Range", "bytes=0-"}, browser...), "SQL syntax"}, // a real partial answer is not held
		} {
			resp, body := te.get("http://s.test"+c.path, c.hdr...)
			if resp.StatusCode >= 300 || !strings.Contains(body, c.want) {
				t.Errorf("%s: %d %.80q", c.path, resp.StatusCode, body)
			}
		}
		// A gzip answer that passes is sent compressed, byte for byte.
		resp, body := te.get("http://s.test/", append([]string{"Accept-Encoding", "gzip"}, browser...)...)
		if resp.StatusCode != 200 || !strings.Contains(body, "Welcome") {
			t.Errorf("plain answer: %d", resp.StatusCode)
		}
	})

	t.Run("a static route is never touched", func(t *testing.T) {
		root := te.writeFile("site/index.html", sqlLeak)
		p := profile("p", "off")
		p.Responses = config.ResponsePolicy{Inspect: "block", HideErrors: true}
		s := site("st", []string{"st.test"}, staticRoute("r", "/", strings.TrimSuffix(root, "/index.html")))
		s.ProfileID = "p"
		snap := snapshot("r2", []config.Site{s})
		snap.Profiles = []config.SecurityProfile{p}
		te.apply(snap)
		if resp, body := te.get("http://st.test/", browser...); resp.StatusCode != 200 || !bytes.Contains([]byte(body), []byte("SQL syntax")) {
			t.Errorf("static: %d", resp.StatusCode)
		}
	})
}

// checked is a profile that checks answers.
func checked(mode string) config.SecurityProfile {
	p := profile("p", "off")
	p.Responses = config.ResponsePolicy{Inspect: mode}
	return p
}

// lastLog waits for the log entry of the newest request to path.
func lastLog(te *testEngine, path string) (e control.LogEntry) {
	te.t.Helper()
	waitFor(te.t, "the log entry of "+path, func() bool {
		for _, l := range te.logs.after(0, 0) {
			if l.Path == path {
				e = l
			}
		}
		return e.Path == path
	})
	return e
}

func upstreamErrors(te *testEngine) (n int64) {
	te.stats.mu.Lock()
	defer te.stats.mu.Unlock()
	for _, m := range te.stats.minutes {
		for _, b := range m {
			n += b.UpstreamErrors
		}
	}
	return n
}

// cachedLeak is an app that lets everybody cache its leak.
func cachedLeak(t *testing.T) *httptest.Server {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=600")
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, sqlLeak)
	}))
	t.Cleanup(up.Close)
	return up
}

// What the check stops must not wait in the cache, where a request for a part of it gets it unchecked.
func TestAStoppedAnswerIsNotCached(t *testing.T) {
	te := newTestEngine(t)
	up := cachedLeak(t)
	te.apply(shieldSnapshot(te, up.URL, checked("block"), func(s *config.Snapshot) {
		s.Sites[0].Routes[0] = cachedRoute("r", "/", "p", 0)
	}))
	if resp, body := te.get("http://s.test/"); resp.StatusCode != 502 || strings.Contains(body, "SQL syntax") {
		t.Fatalf("%d %q", resp.StatusCode, body)
	}
	if n := te.cache.status().Entries; n != 0 {
		t.Errorf("%d stopped answers in the cache", n)
	}
	if resp, body := te.get("http://s.test/", "Range", "bytes=0-"); resp.StatusCode != 502 || strings.Contains(body, "SQL syntax") {
		t.Errorf("a part of the stopped answer: %d %q", resp.StatusCode, body)
	}
}

func TestCachedAnswersFollowTheAnswerCheck(t *testing.T) {
	dir := shortTempDir(t)
	te := startTestEngine(t, dir)
	up := cachedLeak(t)
	snap := func(rev string, p config.SecurityProfile) *config.Snapshot {
		s := site("s", []string{"s.test"}, cachedRoute("r", "/", "p", 0))
		s.ProfileID = p.ID
		sn := snapshot(rev, []config.Site{s, site("o", []string{"o.test"}, cachedRoute("r", "/", "p", 0))}, pool("p", up.URL))
		sn.Profiles = []config.SecurityProfile{p}
		sn.Global.CacheDiskBytes = 1 << 20
		return sn
	}
	stored := func(host string) bool {
		resp, _ := te.get("http://" + host + "/")
		return resp.Header.Get("X-Cache") == "HIT"
	}
	detect, limit, rule := checked("detect"), checked("detect"), checked("detect")
	limit.Responses.InspectLimitBytes = 4 << 10
	rule.WAF.DisabledRules = []int{951230}
	request := checked("detect")
	request.WAF.DisabledRules = []int{942100} // a request rule: nothing changes for answers
	te.apply(snap("r0", checked("off")))
	stored("s.test")
	stored("o.test")
	for i, c := range []struct {
		what string
		p    config.SecurityProfile
		keep bool
	}{{"check switched on", detect, false}, {"nothing changed", detect, true}, {"a request rule", request, true}, {"other limit", limit, false},
		{"a rule switched off", rule, false}, {"block", checked("block"), false}} {
		te.apply(snap(fmt.Sprintf("r%d", i+1), c.p))
		if got := stored("s.test"); got != c.keep {
			t.Errorf("%s: stored answer used = %v, want %v", c.what, got, c.keep)
		}
		if !stored("o.test") {
			t.Errorf("%s: the website without the check lost its answer", c.what)
		}
	}

	// Version 1.5.2 did not look at the profile. What it stored goes at the first start.
	now := snap("r9", checked("block"))
	te.apply(now)
	old := *now
	old.Profiles = nil
	stamps := siteGens(&old)
	te.cache.configure(cacheLimits{mem: 1 << 20, disk: 1 << 20}, stamps)
	for _, id := range []string{"s", "o"} {
		te.cache.put(&cacheEntry{key: id, site: id, gen: stamps[id], status: 200, header: http.Header{}, body: []byte(sqlLeak), bodyLen: int64(len(sqlLeak)),
			size: 1000, stored: time.Now(), expires: time.Now().Add(time.Minute)})
	}
	onDisk := func(id string) bool {
		te.cache.mu.Lock()
		defer te.cache.mu.Unlock()
		return te.cache.ditems[id] != nil
	}
	waitFor(t, "the old answers on disk", func() bool { return onDisk("s") && onDisk("o") })
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	te.Shutdown(ctx)
	cancel()
	te = startTestEngine(t, dir)
	if onDisk("s") || !onDisk("o") {
		t.Errorf("after the update: with the check kept=%v, without kept=%v", onDisk("s"), onDisk("o"))
	}
}

func TestTheAppIsAskedForAnswersTheCheckCanRead(t *testing.T) {
	te := newTestEngine(t)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Vary", "Accept-Encoding")
		w.Header().Set("Cache-Control", "max-age=600")
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprintf(w, "asked for %q", r.Header.Values("Accept-Encoding"))
	}))
	defer up.Close()
	apply := func(p config.SecurityProfile) {
		te.apply(shieldSnapshot(te, up.URL, p, func(s *config.Snapshot) { s.Sites[0].Routes[0] = cachedRoute("r", "/", "p", 0) }))
	}
	for _, mode := range []string{"detect", "block"} {
		apply(checked(mode))
		for i, c := range []struct{ sent, want string }{
			{"br", "identity"}, {"gzip, deflate, br, zstd", "gzip"}, {"br;q=1, GZIP ; q=0.5", "gzip"}, {"zstd, deflate", "identity"},
			{"gzip;q=0, br", "identity"}, {"gzip;q=0.000, *", "identity"}, {"*, gzip;q=0", "identity"}, {"*", "gzip"}, {"*;q=0", "identity"}, {"identity", "identity"}, {"", "identity"},
		} {
			var hdr []string
			if c.sent != "" {
				hdr = []string{"Accept-Encoding", c.sent}
			}
			if _, body := te.get(fmt.Sprintf("http://s.test/%d", i), hdr...); body != fmt.Sprintf(`asked for [%q]`, c.want) {
				t.Errorf("%s, visitor %q: %s, want %s", mode, c.sent, body, c.want)
			}
		}
		// Two lines count like one, and visitors who end up with the same request share an answer.
		te.get("http://s.test/two", "Accept-Encoding", "br", "Accept-Encoding", "gzip")
		if resp, body := te.get("http://s.test/two", "Accept-Encoding", "gzip, zstd"); body != `asked for ["gzip"]` || resp.Header.Get("X-Cache") != "HIT" {
			t.Errorf("%s: %s, X-Cache %s", mode, body, resp.Header.Get("X-Cache"))
		}
		if _, body := te.get("http://s.test/two", "Accept-Encoding", "br"); body != `asked for ["identity"]` {
			t.Errorf("%s: a visitor without gzip got %s", mode, body)
		}
	}
	p := checked("off")
	p.Responses.HideErrors = true
	apply(p)
	if _, body := te.get("http://s.test/", "Accept-Encoding", "br, gzip"); body != `asked for ["br, gzip"]` {
		t.Errorf("without the check: %s", body)
	}
}

// The log and the numbers say what really happened to an answer.
func TestHowGuardedAnswersAreRecorded(t *testing.T) {
	arrived := make(chan struct{}, 1)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Header().Set("Cache-Control", "max-age=600")
		switch r.URL.Path {
		case "/slow":
			arrived <- struct{}{}
			select {
			case <-r.Context().Done():
			case <-time.After(3 * time.Second):
			}
		case "/broken":
			fmt.Fprint(w, "<p>half")
			w.(http.Flusher).Flush()
			panic(http.ErrAbortHandler)
		case "/bad":
			w.WriteHeader(502)
		default:
			fmt.Fprint(w, sqlLeak)
		}
	}))
	defer up.Close()
	p := checked("block")
	p.Responses.HideErrors = true
	p.CustomRules = []config.CustomRule{cr("close", "block", config.RuleCondition{Field: "path", Op: "equals", Value: "/close"})}
	p.CustomRules[0].Status = 444
	te := h3Engine(t, func(s *config.Snapshot) {
		s.Sites[0].ProfileID = "p"
		s.Sites[0].Routes[0] = cachedRoute("r", "/", "app", 0)
		s.Profiles = []config.SecurityProfile{p}
	}, up.URL)

	te.get("http://app.test/leak")
	if e := lastLog(te, "/leak"); e.Status != 502 || e.UpstreamStatus != 200 || e.Shield != "block" || upstreamErrors(te) != 0 {
		t.Errorf("a leak: %+v, app errors %d, want none", e, upstreamErrors(te))
	}
	te.get("http://app.test/bad")
	if e := lastLog(te, "/bad"); e.Status != 502 || upstreamErrors(te) != 1 {
		t.Errorf("the app's own 502: %+v, app errors %d, want 1", e, upstreamErrors(te))
	}
	for i, c := range []*http.Client{te.client(), h3Client(te)} {
		path := fmt.Sprintf("/broken?%d", i)
		resp, err := c.Get("https://app.test" + path)
		if err == nil {
			_, err = io.ReadAll(resp.Body)
			resp.Body.Close()
		}
		if err == nil {
			t.Errorf("client %d took a broken answer for a whole one", i)
		}
		waitFor(t, "the log", func() bool { return len(te.logs.after(0, 0)) == 3+i })
		if e := lastLog(te, "/broken"); e.Status != 502 || e.BytesOut != 0 || e.Upstream != up.URL || upstreamErrors(te) != int64(2+i) {
			t.Errorf("client %d, broken off: %+v, app errors %d", i, e, upstreamErrors(te))
		}
	}
	if n := te.cache.status().Entries; n != 0 {
		t.Errorf("%d answers in the cache", n)
	}

	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, "GET", "http://app.test/slow", nil)
	go func() {
		<-arrived
		cancel()
	}()
	if resp, err := te.client().Do(req); err == nil {
		resp.Body.Close()
	}
	if e := lastLog(te, "/slow"); e.Status != 499 {
		t.Errorf("a visitor who left: %+v", e)
	}
	te.rawRequest("GET /close HTTP/1.1\r\nHost: app.test\r\n\r\n")
	if e := lastLog(te, "/close"); e.Status != 444 {
		t.Errorf("a closed connection: %+v", e)
	}
}

// "Hide app error pages" is for what apps say. Wabby's own explanations stay.
func TestOwnErrorsKeepTheirTextBehindTheGuard(t *testing.T) {
	te := newTestEngine(t)
	loops := true
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if loops { // knows the engine's mark, because every app gets it
			w.Header().Set(loopHeader, r.Header.Get(loopHeader))
		}
		w.WriteHeader(508)
		fmt.Fprint(w, "hunter2")
	}))
	defer app.Close()
	p := checked("block")
	p.Responses.HideErrors = true
	gone := pool("gone", "http://127.0.0.1:9")
	gone.Upstreams[0].Drain = true
	snap := snapshot("r1", []config.Site{site("s", []string{"s.test"}, proxyRoute("g", "/gone", "gone"), proxyRoute("l", "/loop", "self"), proxyRoute("a", "/app", "app"))},
		gone, pool("self", "http://"+te.Addr("http")), pool("app", app.URL))
	snap.Sites[0].ProfileID = "p"
	snap.Profiles = []config.SecurityProfile{p}
	te.apply(snap)
	for path, want := range map[string]string{"/gone": "No upstream server is available", "/loop": "This route points back at the gateway"} {
		resp, body := te.get("http://s.test" + path)
		if resp.StatusCode < 500 || !strings.Contains(body, want) || resp.Header.Get(loopHeader) != "" {
			t.Errorf("%s: %d %q %v", path, resp.StatusCode, body, resp.Header)
		}
	}
	for _, loops = range []bool{true, false} {
		if resp, body := te.get("http://s.test/app", loopHeader, "guess"); resp.StatusCode != 508 || strings.Contains(body, "hunter2") || resp.Header.Get(loopHeader) != "" {
			t.Errorf("an app's text: %d %q %v", resp.StatusCode, body, resp.Header)
		}
	}
}

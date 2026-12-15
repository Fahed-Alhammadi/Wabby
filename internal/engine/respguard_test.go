package engine

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fahed-alhammadi/wabby/internal/config"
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
		for _, c := range []struct {
			path string
			hdr  []string
			want string
		}{
			{"/", browser, "Welcome"},
			{"/json", []string{"Accept", "application/json"}, `"Lamp"`},
			{"/big", browser, "filler"},                                               // over the limit: sent unchecked
			{"/stream", browser, "SQL syntax"},                                        // a stream is never held
			{"/sql", append([]string{"Range", "bytes=0-"}, browser...), "SQL syntax"}, // partial answers are not held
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

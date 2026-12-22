package manager

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/engine"
)

const testAdmin, testPassword = "admin", "correct horse battery staple"

// rig is a console and an engine running together in one test, talking over a real socket.
type rig struct {
	t      *testing.T
	dir    string
	eng    *engine.Engine
	m      *Manager
	opt    Options
	base   string
	client *http.Client
	csrf   string
	roots  *x509.CertPool
}

func newJar() http.CookieJar { jar, _ := cookiejar.New(nil); return jar }

func quietLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func (r *rig) startEngine(stateDir string) {
	r.t.Helper()
	e, err := engine.New(engine.Options{HTTPAddr: "127.0.0.1:0", HTTPSAddr: "127.0.0.1:0", StateDir: filepath.Join(r.dir, stateDir),
		LogDir: filepath.Join(r.dir, "logs"), CacheDir: filepath.Join(r.dir, "cache"), ControlSocket: filepath.Join(r.dir, "ctl", "control.sock"),
		SiteRoots: []string{filepath.Join(r.dir, "sites"), filepath.Join(r.dir, "mounts")}, Version: "test", Logger: quietLog()})
	if err != nil {
		r.t.Fatal(err)
	}
	if err := e.Start(); err != nil {
		r.t.Fatal(err)
	}
	r.eng = e
}

func (r *rig) startConsole() {
	r.t.Helper()
	m, err := New(r.opt)
	if err != nil {
		r.t.Fatal(err)
	}
	if err := m.Start(); err != nil {
		r.t.Fatal(err)
	}
	r.m = m
	r.base = "http://" + m.Addr()
	jar, _ := cookiejar.New(nil)
	r.client = &http.Client{Jar: jar, Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	r.csrf = ""
}

func newRig(t *testing.T, mod ...func(*Options)) *rig {
	t.Helper()
	// Unix socket paths are short, so the folder lives directly under /tmp.
	dir, err := os.MkdirTemp("/tmp", "wabby-m-")
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{t: t, dir: dir}
	for _, d := range []string{"state", "logs", "ctl", "sites", "mounts", "data"} {
		os.MkdirAll(filepath.Join(dir, d), 0o755)
	}
	r.startEngine("state")
	r.opt = Options{Addr: "127.0.0.1:0", DataDir: filepath.Join(dir, "data"), SitesDir: filepath.Join(dir, "sites"), MountsDir: filepath.Join(dir, "mounts"),
		ControlSocket: filepath.Join(dir, "ctl", "control.sock"), LogDir: filepath.Join(dir, "logs"),
		AdminUsername: testAdmin, AdminPassword: testPassword, Logger: quietLog()}
	for _, f := range mod {
		f(&r.opt)
	}
	r.startConsole()
	t.Cleanup(func() {
		if r.m != nil {
			r.m.Close()
		}
		if r.eng != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			r.eng.Shutdown(ctx)
			cancel()
		}
		os.RemoveAll(dir)
	})
	return r
}

// do sends an API request with the session cookie and the CSRF token.
func (r *rig) do(method, path string, body any, hdr ...string) (int, []byte, http.Header) {
	r.t.Helper()
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case []byte:
		rd = bytes.NewReader(b)
	case io.Reader:
		rd = b
	default:
		j, _ := json.Marshal(body)
		rd = bytes.NewReader(j)
	}
	req, err := http.NewRequest(method, r.base+"/api/v1"+path, rd)
	if err != nil {
		r.t.Fatal(err)
	}
	if r.csrf != "" {
		req.Header.Set("X-CSRF-Token", r.csrf)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	resp, err := r.client.Do(req)
	if err != nil {
		r.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, out, resp.Header
}

// call expects success and decodes the answer.
func (r *rig) call(method, path string, body, out any) {
	r.t.Helper()
	code, raw, _ := r.do(method, path, body)
	if code < 200 || code > 299 {
		r.t.Fatalf("%s %s: %d %s", method, path, code, raw)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			r.t.Fatalf("%s %s: %v in %s", method, path, err, raw)
		}
	}
}

// fail expects the given error status and returns the message.
func (r *rig) fail(want int, method, path string, body any) string {
	r.t.Helper()
	code, raw, _ := r.do(method, path, body)
	if code != want {
		r.t.Fatalf("%s %s: got %d, want %d: %s", method, path, code, want, raw)
	}
	var e struct {
		Error struct {
			Message string
			Fields  []fieldError
		}
	}
	json.Unmarshal(raw, &e)
	msg := e.Error.Message
	for _, f := range e.Error.Fields {
		msg += " | " + f.Field + ": " + f.Message
	}
	return msg
}

func (r *rig) loginAs(user, pass string) {
	r.t.Helper()
	var out struct{ CSRF string }
	r.csrf = ""
	r.call("POST", "/auth/login", map[string]string{"username": user, "password": pass}, &out)
	r.csrf = out.CSRF
}

func (r *rig) login() { r.t.Helper(); r.loginAs(testAdmin, testPassword) }

// create makes an object and returns its id.
func (r *rig) create(kindPath string, data any) string {
	r.t.Helper()
	var out Resource
	r.call("POST", "/"+kindPath, map[string]any{"data": data}, &out)
	return out.ID
}

func (r *rig) publish() {
	r.t.Helper()
	r.call("POST", "/config/publish", map[string]string{"comment": "test"}, nil)
}

// edge sends a request to the engine's public port, as a visitor would.
func (r *rig) edge(method, rawURL string, hdr ...string) (*http.Response, string) {
	r.t.Helper()
	u, _ := url.Parse(rawURL)
	target := r.eng.Addr("http")
	if u.Scheme == "https" {
		target = r.eng.Addr("https")
	}
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "tcp", target)
	}, TLSClientConfig: &tls.Config{RootCAs: r.roots, InsecureSkipVerify: r.roots == nil}}
	defer tr.CloseIdleConnections()
	req, _ := http.NewRequest(method, rawURL, nil)
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	c := &http.Client{Transport: tr, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := c.Do(req)
	if err != nil {
		r.t.Fatalf("%s %s: %v", method, rawURL, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp, string(body)
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func (r *rig) waitJob(id string) *Job {
	r.t.Helper()
	var j Job
	waitFor(r.t, "job "+id, func() bool {
		r.call("GET", "/jobs/"+id, nil, &j)
		return j.Status == "done" || j.Status == "failed"
	})
	return &j
}

func staticSite(name, domain string) map[string]any {
	return map[string]any{"name": name, "enabled": true, "type": "static", "domains": []string{domain}, "accessLog": true,
		"routes": []map[string]any{{"match": map[string]any{"path": "/", "pathType": "prefix"},
			"action": map[string]any{"type": "static", "static": map[string]any{"root": "@managed", "index": []string{"index.html"}}}}}}
}

func proxySite(name, domain, poolID string) map[string]any {
	return map[string]any{"name": name, "enabled": true, "type": "proxy", "domains": []string{domain}, "accessLog": true,
		"routes": []map[string]any{{"match": map[string]any{"path": "/", "pathType": "prefix"},
			"action": map[string]any{"type": "proxy", "proxy": map[string]any{"poolId": poolID}}}}}
}

func poolFor(name string, urls ...string) map[string]any {
	ups := []map[string]any{}
	for _, u := range urls {
		ups = append(ups, map[string]any{"url": u, "weight": 1})
	}
	return map[string]any{"name": name, "strategy": "round_robin", "upstreams": ups}
}

func contains(s string, subs ...string) bool {
	for _, x := range subs {
		if !strings.Contains(s, x) {
			return false
		}
	}
	return true
}

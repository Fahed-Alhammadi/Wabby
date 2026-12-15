package manager

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/control"
)

// gitServer serves one repository over HTTPS the way a forge does (git's own smart HTTP
// program), and remembers the Authorization headers it was sent.
type gitServer struct {
	*httptest.Server
	caFile string
	mu     sync.Mutex
	auth   []string
}

func newGitServer(t *testing.T, files map[string]string) *gitServer {
	t.Helper()
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not installed")
	}
	out, _ := exec.Command(gitPath, "--exec-path").Output()
	backend := filepath.Join(strings.TrimSpace(string(out)), "git-http-backend")
	if _, err := os.Stat(backend); err != nil {
		t.Skip("git-http-backend is not installed")
	}
	root := t.TempDir()
	work := filepath.Join(root, "work")
	for name, content := range files {
		p := filepath.Join(work, filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// A link out of the repository must never reach a website.
	os.Symlink("/etc/hosts", filepath.Join(work, "public", "hosts"))
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command(gitPath, args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git(work, "init", "-q", "-b", "main")
	git(work, "add", "-A")
	git(work, "commit", "-q", "-m", "first")
	git(root, "clone", "-q", "--bare", work, filepath.Join(root, "site.git"))

	g := &gitServer{}
	h := &cgi.Handler{Path: backend, Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"}}
	g.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.mu.Lock()
		g.auth = append(g.auth, r.Header.Get("Authorization"))
		g.mu.Unlock()
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(g.Close)
	g.caFile = filepath.Join(root, "ca.pem")
	os.WriteFile(g.caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: g.Certificate().Raw}), 0o644)
	return g
}

func TestGitDeploy(t *testing.T) {
	const token = "tok-3f9a1c7e5b2d"
	g := newGitServer(t, map[string]string{"public/index.html": "<h1>From Git</h1>", "public/css/site.css": "body{}", "README.md": "not served"})
	r := newRig(t, func(o *Options) { o.GitTestCA = g.caFile })
	r.login()

	site := staticSite("Blog", "blog.test")
	site["deploy"] = map[string]any{"repo": g.URL + "/site.git", "branch": "main", "subdir": "public", "token": token, "autoActivate": true}
	id := r.create("sites", site)

	var job Job
	r.call("POST", "/sites/"+id+"/deploy", nil, &job)
	done := r.waitJob(job.ID)
	if done.Status != "done" {
		t.Fatalf("deployment: %s\n%s", done.Status, done.Log)
	}
	if strings.Contains(done.Log, token) || !strings.Contains(done.Log, " is live") {
		t.Errorf("job log: %s", done.Log)
	}
	// The token reached the server as a header, and only there.
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:"+token))
	g.mu.Lock()
	sent := strings.Join(g.auth, "\n")
	g.mu.Unlock()
	if !strings.Contains(sent, want) {
		t.Errorf("the repository server never saw the token")
	}
	r.publish()
	if resp, body := r.edge("GET", "http://blog.test/"); resp.StatusCode != 200 || !strings.Contains(body, "From Git") {
		t.Errorf("the deployed page: %d %q", resp.StatusCode, body)
	}
	if resp, _ := r.edge("GET", "http://blog.test/css/site.css"); resp.StatusCode != 200 {
		t.Errorf("a file in a folder: %d", resp.StatusCode)
	}
	// Outside the chosen folder, the repository's own data, and links are not there.
	for _, p := range []string{"/README.md", "/.git/HEAD", "/hosts"} {
		if resp, _ := r.edge("GET", "http://blog.test"+p); resp.StatusCode != 404 {
			t.Errorf("%s is served: %d", p, resp.StatusCode)
		}
	}
	// The settings never give the token back.
	if _, raw, _ := r.do("GET", "/sites/"+id, nil); strings.Contains(string(raw), token) {
		t.Errorf("the site answer holds the token")
	}

	// The webhook: refused without a valid signature, accepted once with it.
	var dep struct {
		WebhookPath, WebhookSecret string
	}
	r.call("GET", "/sites/"+id+"/deploy", nil, &dep)
	body := `{"ref":"refs/heads/main","after":"abc"}`
	hook := func(sig string) int {
		t.Helper()
		req, _ := http.NewRequest("POST", r.base+dep.WebhookPath, strings.NewReader(body))
		if sig != "" {
			req.Header.Set("X-Hub-Signature-256", sig)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	mac := hmac.New(sha256.New, []byte(dep.WebhookSecret))
	mac.Write([]byte(body))
	good := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if dep.WebhookSecret == "" || hook("") != 401 || hook("sha256="+strings.Repeat("0", 64)) != 401 {
		t.Errorf("a webhook without a valid signature was not refused")
	}
	var rels []map[string]any
	r.call("GET", "/sites/"+id+"/releases", nil, &rels)
	before := len(rels)
	if code := hook(good); code != 202 {
		t.Fatalf("signed webhook: %d", code)
	}
	if code := hook(good); code != 200 {
		t.Errorf("the same delivery again: %d, want 200 (already handled)", code)
	}
	waitFor(t, "the webhook's release", func() bool {
		var rels []map[string]any
		r.call("GET", "/sites/"+id+"/releases", nil, &rels)
		return len(rels) == before+1
	})
	// A push to another branch, and GitHub's test delivery, start nothing.
	for _, other := range []struct{ event, body string }{{"push", `{"ref":"refs/heads/feature","after":"def"}`}, {"ping", `{"zen":"hi"}`}} {
		m := hmac.New(sha256.New, []byte(dep.WebhookSecret))
		m.Write([]byte(other.body))
		req, _ := http.NewRequest("POST", r.base+dep.WebhookPath, strings.NewReader(other.body))
		req.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(m.Sum(nil)))
		req.Header.Set("X-GitHub-Event", other.event)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Errorf("%s: %d, want 200 and nothing started", other.event, resp.StatusCode)
		}
	}
	time.Sleep(300 * time.Millisecond)
	r.call("GET", "/sites/"+id+"/releases", nil, &rels)
	if len(rels) != before+1 {
		t.Errorf("a push to another branch or a ping made a release: %d releases, want %d", len(rels), before+1)
	}

	// What is refused when it is saved.
	for field, d := range map[string]map[string]any{
		"deploy.repo":   {"repo": "http://example.com/site.git", "branch": "main"},
		"deploy.branch": {"repo": "https://example.com/site.git", "branch": "--upload-pack=touch /tmp/x"},
	} {
		bad := staticSite("Bad", "bad.test")
		bad["deploy"] = d
		if msg := r.fail(422, "POST", "/sites", map[string]any{"data": bad}); !strings.Contains(msg, field) {
			t.Errorf("%s: %s", field, msg)
		}
	}
	bad := staticSite("Userinfo", "userinfo.test")
	bad["deploy"] = map[string]any{"repo": "https://user:pass@example.com/site.git", "branch": "main"}
	r.fail(422, "POST", "/sites", map[string]any{"data": bad})

	// A folder that is not in the repository fails the job and creates nothing.
	other := staticSite("Docs", "docs.test")
	other["deploy"] = map[string]any{"repo": g.URL + "/site.git", "branch": "main", "subdir": "missing"}
	oid := r.create("sites", other)
	r.call("POST", "/sites/"+oid+"/deploy", nil, &job)
	if j := r.waitJob(job.ID); j.Status != "failed" || !strings.Contains(j.Message+j.Log, "missing") {
		t.Errorf("a missing folder: %s %s", j.Status, j.Message)
	}
	// A site without a repository cannot be deployed.
	plain := r.create("sites", staticSite("Plain", "plain.test"))
	r.fail(409, "POST", "/sites/"+plain+"/deploy", nil)
}

// TestReleaseFromCI covers the two ways a CI workflow hands over a built site: it uploads the
// ZIP itself with an API token, or Wabby downloads it from an HTTPS address.
func TestReleaseFromCI(t *testing.T) {
	r := newRig(t)
	r.login()
	id := r.create("sites", staticSite("App", "app.test"))
	var tok struct{ Token string }
	r.call("POST", "/tokens", map[string]any{"name": "ci", "role": "operator"}, &tok)

	// 1. Upload with a token: no session, no CSRF token, made live at once.
	req, _ := http.NewRequest("POST", r.base+"/api/v1/sites/"+id+"/releases?activate=1&note=Commit%20abc1234", bytes.NewReader(zipOf(map[string]string{"index.html": "<h1>Built by CI</h1>"})))
	req.Header.Set("Authorization", "Bearer "+tok.Token)
	req.Header.Set("Content-Type", "application/zip")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 201 || !strings.Contains(string(raw), `"active":true`) {
		t.Fatalf("upload with a token: %d %s", resp.StatusCode, raw)
	}
	r.publish()
	if resp, body := r.edge("GET", "http://app.test/"); resp.StatusCode != 200 || !strings.Contains(body, "Built by CI") {
		t.Errorf("the uploaded page: %d %q", resp.StatusCode, body)
	}

	// 2. Download from an address. The test server is on this machine, which real downloads
	// may not reach, so the test hands Wabby a client that trusts it.
	var sawAuth []string
	var mu sync.Mutex
	files := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		mu.Lock()
		sawAuth = append(sawAuth, q.Header.Get("Authorization"))
		mu.Unlock()
		switch q.URL.Path {
		case "/asset":
			http.Redirect(w, q, "/storage/site.zip", http.StatusFound)
		case "/storage/site.zip":
			w.Write(zipOf(map[string]string{"index.html": "<h1>Downloaded</h1>"}))
		case "/huge.zip":
			w.Header().Set("Content-Length", strconv.Itoa(3<<20))
			w.Write(make([]byte, 3<<20))
		default:
			http.NotFound(w, q)
		}
	}))
	defer files.Close()
	r.m.zipClient = files.Client()
	var job Job
	download := func(body map[string]any, want int) {
		t.Helper()
		code, raw, _ := r.do("POST", "/sites/"+id+"/releases", body, "Content-Type", "application/json")
		if code != want {
			t.Fatalf("download %v: %d %s", body, code, raw)
		}
		if want == 202 {
			json.Unmarshal(raw, &job)
		}
	}
	download(map[string]any{"url": files.URL + "/asset", "token": "secret-token-123", "activate": true}, 202)
	done := r.waitJob(job.ID)
	if done.Status != "done" || strings.Contains(done.Log, "secret-token-123") {
		t.Fatalf("download: %s %s\n%s", done.Status, done.Message, done.Log)
	}
	r.publish()
	if resp, body := r.edge("GET", "http://app.test/"); resp.StatusCode != 200 || !strings.Contains(body, "Downloaded") {
		t.Errorf("the downloaded page: %d %q", resp.StatusCode, body)
	}
	var rels []struct{ Source string }
	r.call("GET", "/sites/"+id+"/releases", nil, &rels)
	if len(rels) == 0 || rels[0].Source != "url" {
		t.Errorf("releases: %+v", rels)
	}
	mu.Lock()
	if len(sawAuth) < 1 || sawAuth[0] != "Bearer secret-token-123" {
		t.Errorf("the token was not sent: %q", sawAuth)
	}
	mu.Unlock()

	// A missing file and a file over the upload limit fail the job.
	r.call("PUT", "/settings", map[string]any{"uploadMaxMB": 1}, nil)
	for _, p := range []string{"/missing.zip", "/huge.zip"} {
		download(map[string]any{"url": files.URL + p}, 202)
		if j := r.waitJob(job.ID); j.Status != "failed" {
			t.Errorf("%s: %s", p, j.Status)
		}
	}
	// Only HTTPS, and without a password in the address.
	for _, u := range []string{"http://example.com/site.zip", "https://user:pass@example.com/site.zip", "file:///etc/passwd"} {
		download(map[string]any{"url": u}, 422)
	}
	// Without the test client, this machine cannot be reached.
	r.m.zipClient = nil
	download(map[string]any{"url": files.URL + "/asset"}, 202)
	if j := r.waitJob(job.ID); j.Status != "failed" || !strings.Contains(j.Message+j.Log, "may not be used") {
		t.Errorf("a download from this machine: %s %s", j.Status, j.Message)
	}
}

func TestAlerts(t *testing.T) {
	r := newRig(t)
	r.login()
	ctx := context.Background()
	type note struct{ Severity, Kind, Title string }
	notes := func() []note {
		t.Helper()
		var out struct{ Items []note }
		r.call("GET", "/notifications?limit=200", nil, &out)
		return out.Items
	}
	has := func(kind, part string) int {
		n := 0
		for _, x := range notes() {
			if x.Kind == kind && strings.Contains(x.Title, part) {
				n++
			}
		}
		return n
	}
	set := func(alerts map[string]any) {
		t.Helper()
		r.call("PUT", "/settings", map[string]any{"alerts": alerts}, nil)
	}
	quiet := map[string]any{"certExpiryDays": 0, "errorRatePct": 0, "diskFreePct": 0, "upstreamDown": false, "engineOffline": false, "securitySpike": 0}
	with := func(k string, v any) map[string]any {
		m := map[string]any{}
		for a, b := range quiet {
			m[a] = b
		}
		m[k] = v
		return m
	}
	set(quiet)
	// On a machine whose disk is nearly full the console has already warned about it at start.
	before := len(notes())
	r.m.alertTick(ctx)
	if n := len(notes()); n != before {
		t.Fatalf("%d new notifications with every alert off: %v", n-before, notes())
	}

	// Share of server errors in the last five minutes.
	ts := time.Now().Unix() / 60 * 60
	a := agg{Requests: 100}
	a.S[2], a.S[5] = 60, 40
	if err := r.m.writeAgg(ctx, r.m.insights, "stats_minute", ts, "s", "r", &a); err != nil {
		t.Fatal(err)
	}
	set(with("errorRatePct", 50))
	r.m.alertTick(ctx)
	if has("traffic", "fail with a server error") != 0 {
		t.Errorf("40%% errors raised an alert set at 50%%")
	}
	set(with("errorRatePct", 30))
	r.m.alertTick(ctx)
	r.m.alertTick(ctx) // the same condition is reported once
	if n := has("traffic", "40% of requests fail"); n != 1 {
		t.Errorf("error rate alerts: %d, want 1", n)
	}

	// Many blocked requests.
	for i := 0; i < 5; i++ {
		r.m.insights.ExecContext(ctx, `INSERT INTO events (time, type, action, severity, site, route, host, path, method, request_id, client_ip, country, rule_id, message)
			VALUES (?, 'waf', 'block', 'high', 's', 'r', 'h', '/', 'GET', '', '203.0.113.9', '', '', '')`, time.Now().Unix())
	}
	set(with("securitySpike", 6))
	r.m.alertTick(ctx)
	if has("security", "were blocked") != 0 {
		t.Errorf("5 blocked requests raised an alert set at 6")
	}
	set(with("securitySpike", 5))
	r.m.alertTick(ctx)
	if n := has("security", "5 requests were blocked"); n != 1 {
		t.Errorf("security alerts: %d, want 1", n)
	}

	// Disk space: no real disk is 101% free, so this always applies.
	set(with("diskFreePct", 100))
	r.m.alertTick(ctx)
	if has("system", "volume is almost full") == 0 {
		t.Errorf("no disk alert")
	}

	// An upstream goes down and comes back.
	set(with("upstreamDown", true))
	pid := r.create("pools", poolFor("App", "http://127.0.0.1:9"))
	real := r.m.engineStatus.Load()
	fake := func(healthy bool) {
		st := control.Status{}
		if real != nil {
			st = *real
		}
		st.Upstreams = []control.UpstreamStatus{{PoolID: pid, UpstreamID: "u1", URL: "http://127.0.0.1:9", Checked: true, Healthy: healthy, LastError: "connection refused"}}
		r.m.engineStatus.Store(&st)
		r.m.engineOnline.Store(true)
	}
	fake(false)
	r.m.alertTick(ctx)
	r.m.alertTick(ctx)
	fake(true)
	r.m.alertTick(ctx)
	if down, up := has("upstream", "is down"), has("upstream", "is healthy again"); down != 1 || up != 1 {
		t.Errorf("upstream alerts: %d down, %d up; want 1 and 1", down, up)
	}

	// The engine is away for more than a minute, then back.
	set(with("engineOffline", true))
	r.m.engineOnline.Store(false)
	r.m.alertState.Store("engine-offline", time.Now().Add(-2*time.Minute))
	r.m.alertTick(ctx)
	r.m.alertTick(ctx)
	if n := has("engine", "not reachable"); n != 1 {
		t.Errorf("engine offline alerts: %d, want 1", n)
	}
	r.m.engineOnline.Store(true)
	r.m.alertTick(ctx)
	if n := has("engine", "reachable again"); n != 1 {
		t.Errorf("engine back alerts: %d, want 1", n)
	}
}

func TestAuditAreaFilter(t *testing.T) {
	r := newRig(t)
	r.login()
	id := r.create("sites", staticSite("One", "one.test"))
	r.create("pools", poolFor("App", "http://127.0.0.1:9"))
	r.publish()
	r.call("DELETE", "/sites/"+id, nil, nil)
	actions := func(query string) map[string]int {
		t.Helper()
		var out struct {
			Items []struct{ Action string }
			Total int
		}
		r.call("GET", "/audit?limit=500&"+query, nil, &out)
		got := map[string]int{}
		for _, e := range out.Items {
			got[e.Action]++
		}
		if len(out.Items) != out.Total {
			t.Errorf("%s: %d items, total says %d", query, len(out.Items), out.Total)
		}
		return got
	}
	if got := actions("area=site"); len(got) != 2 || got["site.create"] != 1 || got["site.delete"] != 1 {
		t.Errorf("area=site: %v", got)
	}
	if got := actions("area=pool"); len(got) != 1 || got["pool.create"] != 1 {
		t.Errorf("area=pool: %v", got)
	}
	if got := actions("area=site,pool,config"); got["site.create"] != 1 || got["pool.create"] != 1 || got["config.publish"] != 1 || got["auth.login"] != 0 {
		t.Errorf("three areas: %v", got)
	}
	// Half a name, or a pattern, matches nothing.
	for _, q := range []string{"area=sit", "area=s%25", "area=_ite"} {
		if got := actions(q); len(got) != 0 {
			t.Errorf("%s: %v", q, got)
		}
	}
	if got := actions(""); got["auth.login"] == 0 || got["site.create"] != 1 {
		t.Errorf("everything: %v", got)
	}
}

func TestAboutGivesPublicPorts(t *testing.T) {
	r := newRig(t, func(o *Options) { o.PublicHTTPPort, o.PublicHTTPSPort = 8080, 8443 })
	r.login()
	var about struct{ PublicHTTPPort, PublicHTTPSPort int }
	r.call("GET", "/system/about", nil, &about)
	if about.PublicHTTPPort != 8080 || about.PublicHTTPSPort != 8443 {
		t.Errorf("ports: %+v", about)
	}
	r2 := newRig(t)
	r2.login()
	r2.call("GET", "/system/about", nil, &about)
	if about.PublicHTTPPort != 80 || about.PublicHTTPSPort != 443 {
		t.Errorf("default ports: %+v", about)
	}
}

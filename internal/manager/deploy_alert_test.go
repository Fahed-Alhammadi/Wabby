package manager

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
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

// The token is for the server in the address. A redirect there must not take it to another one.
func TestGitTokenDoesNotFollowARedirect(t *testing.T) {
	other := newGitServer(t, map[string]string{"index.html": "<h1>From Git</h1>"})
	first := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+r.URL.RequestURI(), http.StatusFound)
	}))
	defer first.Close()
	r := newRig(t, func(o *Options) { o.GitTestCA = other.caFile }) // both servers have the certificate of httptest
	r.login()
	deploy := func(name, token string) *Job {
		t.Helper()
		site := staticSite(name, name+".test")
		site["deploy"] = map[string]any{"repo": first.URL + "/site.git", "branch": "main", "token": token}
		var job Job
		r.call("POST", "/sites/"+r.create("sites", site)+"/deploy", nil, &job)
		return r.waitJob(job.ID)
	}
	j := deploy("private", "tok-3f9a1c7e5b2d")
	if j.Status != "failed" || !strings.Contains(j.Log, "Enter the address it leads to") {
		t.Errorf("with a token: %s\n%s", j.Status, j.Log)
	}
	other.mu.Lock()
	if len(other.auth) != 0 {
		t.Errorf("the other server was asked: %q", other.auth)
	}
	other.mu.Unlock()
	if j := deploy("public", ""); j.Status != "done" {
		t.Errorf("without a token: %s\n%s", j.Status, j.Log)
	}
}

// TestReleaseUploadWithToken: a script or CI job sends a ZIP file with an API token, without a
// session or a CSRF token, and makes it live in the same request.
func TestReleaseUploadWithToken(t *testing.T) {
	r := newRig(t)
	r.login()
	id := r.create("sites", staticSite("App", "app.test"))
	var tok struct{ Token string }
	r.call("POST", "/tokens", map[string]any{"name": "ci", "role": "operator"}, &tok)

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
	key := "upstream-" + pid + "-u1"
	count := func(when string, wantDown, wantUp int) {
		t.Helper()
		if down, up := has("upstream", "is down"), has("upstream", "is healthy again"); down != wantDown || up != wantUp {
			t.Errorf("%s: %d down and %d up messages, want %d and %d", when, down, up, wantDown, wantUp)
		}
	}
	// The default waits five minutes, so a restart for an update says nothing.
	fake(false)
	r.m.alertTick(ctx)
	r.m.alertTick(ctx)
	fake(true)
	r.m.alertTick(ctx)
	count("a short restart", 0, 0)
	// Still down after five minutes: one message, and one when it is back for good.
	fake(false)
	r.m.alertState.Store(key, &outage{since: time.Now().Add(-4 * time.Minute)})
	r.m.alertTick(ctx)
	count("down for four minutes", 0, 0)
	r.m.alertState.Store(key, &outage{since: time.Now().Add(-5 * time.Minute)})
	r.m.alertTick(ctx)
	r.m.alertTick(ctx)
	count("down for five minutes", 1, 0)
	fake(true)
	r.m.alertState.Store(key, &outage{since: time.Now().Add(-9 * time.Minute), upSince: time.Now().Add(-2 * time.Minute), told: true})
	r.m.alertTick(ctx)
	r.m.alertTick(ctx)
	count("back for two minutes", 1, 1)
	// 0 minutes: both messages at once.
	atOnce := with("upstreamDown", true)
	atOnce["upstreamDownMinutes"] = 0
	set(atOnce)
	fake(false)
	r.m.alertTick(ctx)
	r.m.alertTick(ctx)
	count("without a wait, down", 2, 1)
	fake(true)
	r.m.alertTick(ctx)
	count("without a wait, back", 2, 2)
	// Turning the alert off forgets what was running, so turning it on starts a new wait.
	fake(false)
	r.m.alertState.Store(key, &outage{since: time.Now().Add(-time.Hour)})
	set(quiet)
	r.m.alertTick(ctx)
	atOnce["upstreamDownMinutes"] = 5
	set(atOnce)
	r.m.alertTick(ctx)
	count("turned off and on", 2, 2)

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

// One letter is one look every 30 seconds: d is down, u is up. The result shows when a message
// went out: D for down, U for healthy again.
func TestOutage(t *testing.T) {
	for _, c := range []struct {
		name, looks, want string
		wait              time.Duration
	}{
		{"an update of two minutes", "dddduuuuuuuuuuuuuu", "..................", 5 * time.Minute},
		{"a real failure", "dddddddddddduuuuuu", "..........D.....U.", 5 * time.Minute},
		{"starts and crashes again and again", "dddudddudddudd", "..........D...", 5 * time.Minute},
		{"up for a moment after the message", "ddddddddddduddduuuuuu", "..........D........U.", 5 * time.Minute},
		{"two updates soon after each other", "dddduuuuuddddddduuuuu", ".....................", 5 * time.Minute},
		{"no wait", "ddudu", "D.UDU", 0},
	} {
		var o *outage
		at := time.Now()
		got := ""
		for _, l := range c.looks {
			var say string
			o, say = o.look(l == 'd', at, c.wait)
			got += map[string]string{"": ".", "down": "D", "up": "U"}[say]
			at = at.Add(30 * time.Second)
		}
		if got != c.want {
			t.Errorf("%s: %s gave %s, want %s", c.name, c.looks, got, c.want)
		}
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

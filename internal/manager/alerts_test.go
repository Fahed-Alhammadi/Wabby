package manager

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/control"
)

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

// TestGitDeployRemoved checks the migration that takes the old Git deploy settings, with their
// sealed token and webhook secret, out of saved websites.
func TestGitDeployRemoved(t *testing.T) {
	r := newRig(t)
	r.login()
	id := r.create("sites", staticSite("Old", "old.test"))
	ctx := context.Background()
	if _, err := r.m.db.ExecContext(ctx, `UPDATE resources SET data = json_set(data, '$.deploy', json('{"repo":"https://example.com/x.git","token":"sealed"}')) WHERE id = ?`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := r.m.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS webhook_deliveries (id TEXT PRIMARY KEY, site_id TEXT NOT NULL, time TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := r.m.db.ExecContext(ctx, migrations[len(migrations)-1]); err != nil {
		t.Fatalf("migration: %v", err)
	}
	var data string
	r.m.db.QueryRowContext(ctx, "SELECT data FROM resources WHERE id = ?", id).Scan(&data)
	if strings.Contains(data, "deploy") || !strings.Contains(data, "old.test") {
		t.Errorf("site after the migration: %s", data)
	}
	var n int
	if err := r.m.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM webhook_deliveries").Scan(&n); err == nil {
		t.Errorf("webhook_deliveries is still there")
	}
	for _, p := range []string{"/sites/" + id + "/deploy", "/hooks/deploy/" + id} {
		if code, _, _ := r.do("POST", p, nil); code != 404 && code != 405 {
			t.Errorf("%s still answers %d", p, code)
		}
	}
}

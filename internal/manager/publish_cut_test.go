package manager

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// A configuration that stops the engine also ends the connection of a browser that came through it, and the
// container may stop too. No revision may wait for the engine for good.
func TestPublishingThatIsCutOff(t *testing.T) {
	r := newRig(t)
	r.login()
	r.create("sites", staticSite("One", "one.test"))
	r.publish()

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // the browser is gone
	r.create("sites", staticSite("Two", "two.test"))
	if rev, ae := r.m.publish(ctx, "admin", ""); ae != nil || rev == nil || rev.Status != "applied" {
		t.Errorf("the browser went away: %+v %v", rev, ae)
	}

	if _, err := r.m.db.Exec("INSERT INTO revisions (created_at, author, comment, status, hash, snapshot, resources) SELECT created_at, author, 'cut off', 'pending', hash, snapshot, resources FROM revisions ORDER BY id DESC LIMIT 1"); err != nil {
		t.Fatal(err)
	}
	r.stopConsole()
	r.startConsole()
	r.login()
	var revs []Revision
	r.call("GET", "/config/revisions", nil, &revs)
	if revs[0].Comment != "cut off" || revs[0].Status != "failed" || !strings.Contains(revs[0].Error, "Wabby stopped") || revs[1].Status != "applied" || !revs[1].Active {
		t.Errorf("after the start: %+v", revs[:2])
	}
}

// goneAfterSending is a request body whose sender goes away as soon as all of it is read.
type goneAfterSending struct {
	io.Reader
	gone func()
}

func (b goneAfterSending) Read(p []byte) (int, error) {
	n, err := b.Reader.Read(p)
	if err != nil {
		b.gone()
	}
	return n, err
}

// The audit log says that a publishing or a rollback failed, also when the browser went away with the engine.
func TestFailedPublishingWithoutABrowserIsInTheAuditLog(t *testing.T) {
	r := newRig(t)
	r.login()
	r.create("sites", staticSite("One", "one.test"))
	r.publish()
	var revs []Revision
	r.call("GET", "/config/revisions", nil, &revs)
	r.create("sites", staticSite("Two", "two.test"))
	r.stopEngine()

	for action, path := range map[string]string{"config.publish": "publish", "config.rollback": "revisions/" + revs[0].Name + "/rollback"} {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		req := httptest.NewRequestWithContext(ctx, "POST", r.base+"/api/v1/config/"+path, strings.NewReader(`{"comment":"alone"}`))
		if action == "config.publish" { // a rollback does not read its body, so there the browser stays
			req.Body = io.NopCloser(goneAfterSending{req.Body, cancel})
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-CSRF-Token", r.csrf)
		for _, c := range r.client.Jar.Cookies(req.URL) {
			req.AddCookie(c)
		}
		w := httptest.NewRecorder()
		r.m.handler().ServeHTTP(w, req)
		if w.Code != http.StatusServiceUnavailable || action == "config.publish" && ctx.Err() == nil {
			t.Fatalf("%s: %d %s (%v)", action, w.Code, w.Body, ctx.Err())
		}
		var n int
		if err := r.m.db.QueryRow("SELECT COUNT(*) FROM audit_events WHERE action = ? AND result = 'failed' AND actor = ? AND detail LIKE 'The engine is not reachable%'", action, testAdmin).Scan(&n); err != nil || n != 1 {
			t.Errorf("%s: %d events in the audit log, want 1 (%v)", action, n, err)
		}
	}
}

// A safety net: no revision is applied, not even the one of the first start. The engine may have taken the last one
// already, so the reason must not say what runs, and publishing again must put it right.
func TestCutOffWithNothingApplied(t *testing.T) {
	r := newRig(t)
	r.login()
	r.create("sites", staticSite("One", "one.test"))
	r.publish()
	if _, err := r.m.db.Exec("UPDATE revisions SET status = 'pending', applied_at = ''"); err != nil {
		t.Fatal(err)
	}
	r.stopConsole()
	r.startConsole()
	r.login()
	var revs []Revision
	r.call("GET", "/config/revisions", nil, &revs)
	if revs[0].Status != "failed" || revs[0].Active || revs[0].Error != "Wabby stopped while this was published. Publish again." {
		t.Errorf("after the start: %+v", revs[0])
	}
	r.publish()
	r.call("GET", "/config/revisions", nil, &revs)
	if revs[0].Status != "applied" || !revs[0].Active {
		t.Errorf("published again: %+v", revs[0])
	}
	if resp, _ := r.edge("GET", "http://one.test/"); resp.StatusCode != 200 {
		t.Errorf("the website: %d", resp.StatusCode)
	}
}

// What ran when the console stopped has ended after the next start, and can be started again.
func TestJobsThatAreCutOff(t *testing.T) {
	r := newRig(t)
	r.login()
	r.create("sites", staticSite("One", "one.test"))
	r.m.db.Exec("DELETE FROM jobs")
	for _, q := range []string{
		`INSERT INTO certificates (id, name, domains, source, status, created_at, updated_at) VALUES ('new', 'New', '["new.test"]', 'acme', 'issuing', '', '')`,
		`INSERT INTO certificates (id, name, domains, source, status, cert_pem, created_at, updated_at) VALUES ('renewed', 'Renewed', '["old.test"]', 'acme', 'valid', 'x', '', '')`,
		`INSERT INTO certificates (id, name, domains, source, status, cert_pem, created_at, updated_at) VALUES ('other', 'Other', '["other.test"]', 'acme', 'valid', 'x', '', '')`,
		`INSERT INTO jobs (id, kind, status, target_id, created_at) VALUES ('a', 'certificate.issue', 'running', 'new', '` + now() + `'), ('b', 'certificate.issue', 'running', 'renewed', '` + now() + `'),
			('c', 'deploy.git', 'running', 'site', '` + now() + `'), ('d', 'deploy.git', 'done', 'site', '` + now() + `')`,
	} {
		if _, err := r.m.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	r.stopConsole()
	r.startConsole()
	r.login()
	for id, want := range map[string]string{"a": "failed", "b": "failed", "c": "failed", "d": "done"} {
		var j Job
		r.call("GET", "/jobs/"+id, nil, &j)
		if j.Status != want || (want == "failed") != strings.Contains(j.Message, "Wabby stopped") || (want == "failed" && j.FinishedAt == "") {
			t.Errorf("job %s: %+v", id, j)
		}
	}
	for id, want := range map[string]string{"new": "pending", "renewed": "valid", "other": "valid"} {
		c, err := r.m.getCert(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if wait := c.NextAttempt != "" && parseTime(c.NextAttempt).After(time.Now().Add(4*time.Minute)); c.Status != want || wait != (id != "other") {
			t.Errorf("certificate %s: %s, next attempt %q", id, c.Status, c.NextAttempt)
		}
	}
	// "Renew now" is not refused because of the job that was cut off.
	r.call("POST", "/certificates/new/renew", nil, nil)
}

// A Git server that does not answer holds up neither the stop of the console nor the next deployment.
func TestDeployThatIsCutOff(t *testing.T) {
	asked, end := make(chan struct{}, 8), make(chan struct{})
	slow := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		asked <- struct{}{}
		select {
		case <-end:
		case <-req.Context().Done():
		}
	}))
	defer slow.Close()
	defer close(end)
	ca := newGitServer(t, map[string]string{"index.html": "x"}).caFile // every server of httptest has the same certificate
	r := newRig(t, func(o *Options) { o.GitTestCA = ca })
	r.login()
	site := staticSite("One", "one.test")
	site["deploy"] = map[string]any{"repo": slow.URL + "/site.git", "branch": "main"}
	id := r.create("sites", site)
	r.call("POST", "/sites/"+id+"/deploy", nil, nil)
	select {
	case <-asked:
	case <-time.After(20 * time.Second):
		t.Fatal("git did not ask the server")
	}
	began := time.Now()
	r.stopConsole()
	if d := time.Since(began); d > 4*time.Second {
		t.Errorf("the console took %s to stop", d)
	}
	r.startConsole()
	r.login()
	r.call("POST", "/sites/"+id+"/deploy", nil, nil)
}

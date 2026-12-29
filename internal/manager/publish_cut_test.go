package manager

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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

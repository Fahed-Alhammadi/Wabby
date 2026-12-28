package manager

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/control"
	"github.com/fahed-alhammadi/wabby/internal/door"
)

// stopEngine ends the engine and waits until the console has noticed.
func (r *rig) stopEngine() {
	r.t.Helper()
	r.eng.Shutdown(r.t.Context())
	r.eng = nil
	waitFor(r.t, "the console to miss the engine", func() bool { return !r.m.engineOnline.Load() })
}

func (r *rig) websites() int {
	r.t.Helper()
	resp, _ := r.edge("GET", "http://one.test/")
	return resp.StatusCode
}

// synced waits until the console has looked at the engine twice, so that it did all it does by itself.
func (r *rig) synced() {
	r.t.Helper()
	for range 2 {
		r.m.syncMu.Lock()
		r.m.engineStatus.Store(nil)
		r.m.syncMu.Unlock()
		r.m.kick()
		waitFor(r.t, "the console to look at the engine", func() bool { return r.m.engineStatus.Load() != nil })
	}
}

func (r *rig) engineState() (online, without, asked bool) {
	r.t.Helper()
	var out struct {
		Online, StartsWithoutWebsites bool
		Status                        control.Status
	}
	r.call("GET", "/engine/status", nil, &out)
	return out.Online, out.Status.WithoutWebsites, out.StartsWithoutWebsites
}

func TestStartWithoutTheWebsites(t *testing.T) {
	r := newRig(t)
	r.login()
	r.create("sites", staticSite("One", "one.test"))
	r.publish()
	var good struct{ Name string }
	r.call("POST", "/config/publish", map[string]string{"comment": "good"}, &good)
	r.create("sites", staticSite("Two", "two.test"))
	r.publish()

	start := "/engine/start-without-websites"
	if msg := r.fail(409, "POST", start, nil); !strings.Contains(msg, "running") {
		t.Errorf("with the engine running: %s", msg)
	}
	r.fail(409, "POST", "/engine/start-websites", nil)

	// A normal stop: the websites are back without anybody doing anything.
	r.stopEngine()
	if online, _, asked := r.engineState(); online || asked {
		t.Errorf("engine away: online %v, asked %v", online, asked)
	}
	r.fail(503, "POST", "/engine/start-websites", nil)
	r.startEngine("state")
	if code := r.websites(); code != 200 || r.eng.Status().WithoutWebsites {
		t.Fatalf("after a normal stop: %d %+v", code, r.eng.Status())
	}

	// Only an administrator may switch the websites off.
	r.call("POST", "/users", map[string]any{"username": "op", "password": "operator password 123", "role": "operator"}, nil)
	op := *r
	op.client = &http.Client{Jar: newJar(), Timeout: 30 * time.Second}
	op.loginAs("op", "operator password 123")

	without := func() {
		t.Helper()
		r.stopEngine()
		op.fail(403, "POST", start, nil)
		r.call("POST", start, nil, nil)
		if _, _, asked := r.engineState(); !asked {
			t.Error("the console does not say that the next start is without the websites")
		}
		r.startEngine("state")
		r.synced()
		if online, off, asked := r.engineState(); !online || !off || asked {
			t.Fatalf("started without the websites: online %v, without %v, asked %v", online, off, asked)
		}
		if code := r.websites(); code != 404 {
			t.Fatalf("a website answers %d", code)
		}
		if st := r.eng.Status(); !st.LastGoodSaved || st.Sites != 0 {
			t.Fatalf("%+v", st)
		}
	}

	without()
	r.atAddress(200) // no website can lead to the console now
	// What the console does by itself with folders does not bring the websites back either.
	if err := r.m.reapply(t.Context()); err != nil {
		t.Error(err)
	}
	r.m.syncMu.Lock()
	r.m.resend = true // as after a restore
	r.m.syncMu.Unlock()
	r.synced()
	if code := r.websites(); code != 404 {
		t.Fatalf("the console sent the configuration by itself: %d", code)
	}
	r.m.syncMu.Lock()
	r.m.resend = false
	r.m.syncMu.Unlock()

	// An earlier revision.
	op.call("POST", "/config/revisions/"+good.Name+"/rollback", nil, nil)
	if code := r.websites(); code != 200 || r.eng.Status().WithoutWebsites {
		t.Fatalf("after going back: %d %+v", code, r.eng.Status())
	}
	if resp, _ := r.edge("GET", "http://two.test/"); resp.StatusCode != 404 {
		t.Errorf("the website that is not in the earlier revision: %d", resp.StatusCode)
	}

	// The same configuration again.
	without()
	op.call("POST", "/engine/start-websites", nil, nil)
	if code := r.websites(); code != 200 || r.eng.Status().WithoutWebsites {
		t.Fatalf("after trying again: %d %+v", code, r.eng.Status())
	}

	// A new publish.
	without()
	r.publish()
	if code := r.websites(); code != 200 || r.eng.Status().WithoutWebsites {
		t.Fatalf("after publishing: %d %+v", code, r.eng.Status())
	}

	// It holds for one start: the next one loads the saved configuration, with nobody's help.
	without()
	r.stopConsole()
	r.eng.Shutdown(t.Context())
	r.startEngine("state")
	if code := r.websites(); code != 200 {
		t.Fatalf("the start after it: %d", code)
	}
	r.startConsole()
	r.login()

	var n int
	r.m.db.QueryRow("SELECT COUNT(*) FROM audit_events WHERE action = 'engine.start'").Scan(&n)
	if n != 5 {
		t.Errorf("%d entries in the audit log, want 5", n)
	}
}

// Somebody asked, but the engine came back by itself: the request must not wait for a later stop.
func TestStartWithoutTheWebsitesIsForgotten(t *testing.T) {
	r := newRig(t)
	if err := control.AskWithoutWebsites(r.m.controlDir()); err != nil {
		t.Fatal(err)
	}
	r.synced()
	if !control.WithoutWebsitesAsked(r.m.controlDir()) {
		t.Fatal("forgotten while the engine may still be failing")
	}
	steady := func(d time.Duration) {
		r.m.syncMu.Lock()
		steadyEngine = d
		r.m.syncMu.Unlock()
	}
	steady(0)
	defer steady(time.Minute)
	waitFor(t, "the request to be forgotten", func() bool { return !control.WithoutWebsitesAsked(r.m.controlDir()) })
}

// An install that keeps its console away from port 80 does not open it there because of this.
func TestStartWithoutTheWebsitesInModeOff(t *testing.T) {
	r := newRig(t)
	r.setState(door.Access{Mode: door.ModeOff})
	r.atAddress(404)
	saved := filepath.Join(r.dir, "state", "snapshot.json")
	waitFor(t, "the first configuration", func() bool { _, err := os.Stat(saved); return err == nil })
	r.stopEngine()
	if err := control.AskWithoutWebsites(r.m.controlDir()); err != nil {
		t.Fatal(err)
	}
	r.startEngine("state")
	r.synced()
	if !r.eng.Status().WithoutWebsites {
		t.Fatal("started with the websites")
	}
	r.atAddress(404)
	if _, err := os.Stat(saved); err != nil {
		t.Error(err)
	}
}

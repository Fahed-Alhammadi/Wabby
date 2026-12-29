package manager

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/config"
	"github.com/fahed-alhammadi/wabby/internal/door"
)

func (r *rig) stopConsole() {
	r.t.Helper()
	r.m.Close()
	r.m = nil
}

func (r *rig) accessFile() string { return filepath.Join(r.opt.DataDir, door.AccessName) }

func (r *rig) wantMode(mode string) {
	r.t.Helper()
	if a, err := door.ReadAccess(r.accessFile()); err != nil || a.Mode != mode {
		r.t.Errorf("the state is %+v (%v), want the mode %q", a, err, mode)
	}
}

// atAddress waits until port 80 answers at the IP address with this status.
func (r *rig) atAddress(status int) {
	r.t.Helper()
	waitFor(r.t, http.StatusText(status)+" at the IP address", func() bool {
		resp, _ := r.edge("GET", "http://192.168.1.20/api/healthz")
		return resp.StatusCode == status
	})
}

// A new install is set up at http://SERVER-IP, with nothing but port 80.
func TestNewInstallIsReachedAtTheAddress(t *testing.T) {
	r := newRig(t)
	r.wantMode(door.ModeSetup)
	if fi, err := os.Stat(r.accessFile()); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("the state file: %v %v", fi, err)
	}
	r.atAddress(200)

	// The same client and API calls as on the console's own port, now through the engine.
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "tcp", r.eng.Addr("http"))
	}}
	defer tr.CloseIdleConnections()
	r.client.Transport = tr
	r.base = "http://192.168.1.20"
	if code, raw, _ := r.do("POST", "/auth/login", map[string]string{"username": testAdmin, "password": testPassword}, "Origin", "http://evil.test"); code != 403 {
		t.Errorf("a sign-in from another website: %d %s", code, raw)
	}
	r.login()
	r.create("sites", staticSite("First", "first.test"))
	r.publish()
	if resp, _ := r.edge("GET", "http://first.test/"); resp.StatusCode != 200 {
		t.Errorf("the first website: %d", resp.StatusCode)
	}
	if resp, _ := r.edge("GET", "http://unknown.test/"); resp.StatusCode != 404 {
		t.Errorf("an unknown name: %d", resp.StatusCode)
	}

	// It stays open after a restart of the console, and an engine that lost everything is told again.
	r.stopConsole()
	r.eng.Shutdown(t.Context())
	r.startEngine("state2")
	r.startConsole()
	r.wantMode(door.ModeSetup)
	r.atAddress(200)
}

// An install made before 1.6 has no state file and stays as it was.
func TestExistingInstallStaysClosedAtTheAddress(t *testing.T) {
	r := newRig(t)
	r.login()
	r.create("sites", staticSite("Old", "old.test"))
	r.publish()
	r.stopConsole()
	r.eng.Shutdown(t.Context())
	os.Remove(r.accessFile())
	os.Remove(filepath.Join(r.opt.DataDir, newInstallMarker))
	os.Remove(filepath.Join(r.dir, "state", "console-access.json"))
	r.startEngine("state")
	r.startConsole()
	waitFor(t, "the engine to be told", func() bool {
		_, err := os.Stat(filepath.Join(r.dir, "state", "console-access.json"))
		return err == nil
	})
	r.wantMode(door.ModeOff)
	for host, want := range map[string]int{"192.168.1.20": 404, "localhost": 404, "unknown.test": 404, "old.test": 200} {
		if resp, _ := r.edge("GET", "http://"+host+"/"); resp.StatusCode != want {
			t.Errorf("%s: %d, want %d", host, resp.StatusCode, want)
		}
	}
	r.login() // on the console's own port
}

// `wabby console open` on an install that keeps the address closed: the locks of the sign-in are
// gone, the window is recorded once, and nothing that was opened in it stays open after it.
func TestWindowOfTheCommand(t *testing.T) {
	r := newRig(t)
	r.login()
	r.stopConsole()
	if err := door.WriteAccess(r.accessFile(), door.Access{Mode: door.ModeOff}); err != nil {
		t.Fatal(err)
	}
	r.startConsole()
	r.atAddress(404)
	window := filepath.Join(r.dir, "ctl", door.WindowName)
	records := func() (n, told int) {
		r.m.db.QueryRow("SELECT COUNT(*) FROM audit_events WHERE action = 'auth.console' AND actor = 'command line'").Scan(&n)
		r.m.db.QueryRow("SELECT COUNT(*) FROM notifications WHERE title LIKE 'The console was opened at%'").Scan(&told)
		return
	}
	tryLogin := func(password string) int {
		t.Helper()
		code, _, _ := r.do("POST", "/auth/login", map[string]string{"username": testAdmin, "password": password})
		return code
	}
	for tryLogin("a wrong password") != 429 {
	}
	if code := tryLogin(testPassword); code != 429 {
		t.Fatalf("the right password while locked: %d", code)
	}

	// Through the engine from here on, as the owner's browser does.
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "tcp", r.eng.Addr("http"))
	}}
	defer tr.CloseIdleConnections()
	if _, err := door.OpenWindow(window); err != nil {
		t.Fatal(err)
	}
	r.atAddress(200)
	waitFor(t, "the window to be recorded", func() bool { n, told := records(); return n == 1 && told == 1 })
	r.client.Transport, r.base = tr, "http://192.168.1.20"
	r.login()

	stream, err := http.NewRequest("GET", r.base+"/api/v1/stream", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := (&http.Client{Transport: tr, Jar: r.client.Jar}).Do(stream)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("live updates: %v %v", resp, err)
	}
	defer resp.Body.Close()
	ended := make(chan struct{})
	var said []byte
	go func() { said, _ = io.ReadAll(resp.Body); close(ended) }()
	var a struct{ WindowUntil time.Time }
	if r.call("GET", "/console-access", nil, &a); time.Until(a.WindowUntil) < 25*time.Minute {
		t.Errorf("the window ends at %v", a.WindowUntil)
	}

	// The locks are cleared once for each window, not all the time.
	for tryLogin("a wrong password") != 429 {
	}
	time.Sleep(1500 * time.Millisecond)
	if code := tryLogin(testPassword); code != 429 {
		t.Errorf("the lock did not hold during the window: %d", code)
	}
	if _, err := door.OpenWindow(window); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the second window to be recorded", func() bool { n, told := records(); return n == 2 && told == 2 })
	if code := tryLogin(testPassword); code != 200 {
		t.Errorf("sign-in after the command was used again: %d", code)
	}
	select {
	case <-ended:
		t.Error("the live updates ended while the window was open")
	default:
	}

	if err := door.CloseWindow(window); err != nil {
		t.Fatal(err)
	}
	r.atAddress(404)
	select {
	case <-ended:
		if !strings.Contains(string(said), `{"host":"","open":false,"window":true}`) {
			t.Errorf("the page was not told why: %s", said)
		}
	case <-time.After(10 * time.Second):
		t.Error("the live updates went on after the window")
	}

	// A console that starts again meanwhile does not report the same window twice.
	if _, err := door.OpenWindow(window); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the third window to be recorded", func() bool { n, _ := records(); return n == 3 })
	r.stopConsole()
	r.startConsole()
	r.atAddress(200)
	time.Sleep(1500 * time.Millisecond)
	if n, told := records(); n != 3 || told != 3 {
		t.Errorf("after a restart: %d entries and %d messages, want 3 and 3", n, told)
	}
	r.wantMode(door.ModeOff)
}

// An account without a password cannot sign in at an IP address. The command and a new password
// lead back in, with the console running.
func TestWindowForAnAccountWithoutAPassword(t *testing.T) {
	r := newRig(t)
	if _, err := r.m.db.Exec("UPDATE users SET password_hash = ''"); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := r.do("POST", "/auth/login", map[string]string{"username": testAdmin, "password": testPassword}); code != 401 {
		t.Fatalf("sign-in without a password: %d", code)
	}
	other, err := New(r.opt) // as `wabby-console reset-password` does it
	if err != nil {
		t.Fatal(err)
	}
	err = other.ResetPassword(t.Context(), testAdmin, "a brand new password")
	other.Close()
	if err != nil {
		t.Fatal(err)
	}
	r.loginAs(testAdmin, "a brand new password")
}

func TestDamagedStateOpensNothing(t *testing.T) {
	r := newRig(t)
	r.atAddress(200)
	for _, content := range []string{`{"mode":`, `{"mode":"other","keepOpen":true}`, ``} {
		r.stopConsole()
		if err := os.WriteFile(r.accessFile(), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		r.startConsole()
		r.atAddress(404)
		if b, _ := os.ReadFile(r.accessFile()); string(b) != content {
			t.Errorf("the damaged file was replaced by %q", b)
		}
	}
}

func TestStateAfterARestore(t *testing.T) {
	for _, c := range []struct{ before, after string }{
		{`{"mode":"closed","names":[{"host":"console.test"}],"networks":["10.0.0.0/8"]}`, `{"mode":"setup","networks":["10.0.0.0/8"]}`},
		{`{"mode":"off","names":[{"host":"console.test"}],"keepOpen":true}`, `{"mode":"off","keepOpen":true}`},
		{`{"mode":"setup"}`, `{"mode":"setup"}`},
		{`{"mode":`, `{"mode":`},
		{``, ``}, // no file: an install made before 1.6
	} {
		data := t.TempDir()
		stage := filepath.Join(data, restoreMarker)
		os.MkdirAll(stage, 0o700)
		for name, content := range map[string]string{"manifest.json": `{}`, "wabby.db": "db", "master.key": "key"} {
			os.WriteFile(filepath.Join(stage, name), []byte(content), 0o600)
		}
		path := filepath.Join(data, door.AccessName)
		if c.before != "" {
			os.WriteFile(path, []byte(c.before), 0o600)
		}
		if err := ApplyPendingRestore(data, t.TempDir(), func(string) {}); err != nil {
			t.Fatal(err)
		}
		if b, _ := os.ReadFile(path); string(b) != c.after {
			t.Errorf("%s became %s, want %s", c.before, b, c.after)
		}
	}
}

// Revisions are only numbered, so the restored one may have the number of the one the engine
// runs. It must get the restored one all the same.
func TestRestoreWithTheSameRevisionNumber(t *testing.T) {
	r := newRig(t)
	r.login()
	r.create("sites", staticSite("Backup", "backup.test"))
	r.publish()
	const pass = "a long backup passphrase"
	var job Job
	r.call("POST", "/backups", map[string]any{"passphrase": pass, "includeSites": true}, &job)
	r.waitJob(job.ID)
	var backups []Backup
	r.call("GET", "/backups", nil, &backups)
	raw, err := os.ReadFile(filepath.Join(r.opt.DataDir, "backups", backups[0].File))
	if err != nil {
		t.Fatal(err)
	}

	// Another install with as many revisions, on which the backup is restored.
	n := newRig(t)
	n.login()
	n.create("sites", staticSite("Fresh", "fresh.test"))
	n.publish()
	if a, b := r.eng.Status().Revision, n.eng.Status().Revision; a != b {
		t.Fatalf("the test needs equal revisions, got %s and %s", a, b)
	}
	file := filepath.Join(n.opt.DataDir, "backups", "wabby-other.wbk")
	os.WriteFile(file, raw, 0o600)
	if _, err := n.m.stageRestore(t.Context(), file, pass); err != nil {
		t.Fatal(err)
	}
	n.stopConsole()
	if err := ApplyPendingRestore(n.opt.DataDir, n.opt.SitesDir, func(string) {}); err != nil {
		t.Fatal(err)
	}
	n.startConsole()
	waitFor(t, "the restored website", func() bool {
		resp, _ := n.edge("GET", "http://backup.test/")
		return resp.StatusCode == 200
	})
	if resp, _ := n.edge("GET", "http://fresh.test/"); resp.StatusCode != 404 {
		t.Errorf("the website from before the restore still answers: %d", resp.StatusCode)
	}
	waitFor(t, "the marker to go", func() bool {
		_, err := os.Stat(filepath.Join(n.opt.DataDir, resendMarker))
		return os.IsNotExist(err)
	})
}

// A session made over plain HTTP could have been read on the network, so it opens nothing over
// HTTPS. Sessions from before the update stay valid.
func TestPlainSessionIsRefusedOverHTTPS(t *testing.T) {
	r := newRig(t, func(o *Options) { o.TrustedProxies = []string{"127.0.0.0/8"} })
	r.login()
	me := func(hdr ...string) int {
		t.Helper()
		code, _, _ := r.do("GET", "/auth/me", nil, hdr...)
		return code
	}
	https := []string{"X-Forwarded-Proto", "https"}
	if a, b := me(), me(https...); a != 200 || b != 401 {
		t.Errorf("made over HTTP: %d over HTTP and %d over HTTPS, want 200 and 401", a, b)
	}
	// As it is after the migration, which cannot know how an older session was made.
	if _, err := r.m.db.Exec("UPDATE sessions SET secure = (SELECT dflt_value FROM pragma_table_info('sessions') WHERE name = 'secure')"); err != nil {
		t.Fatal(err)
	}
	if a, b := me(), me(https...); a != 200 || b != 200 {
		t.Errorf("from before the update: %d and %d, want 200 and 200", a, b)
	}

	b, _ := json.Marshal(map[string]string{"username": testAdmin, "password": testPassword})
	req, _ := http.NewRequest("POST", r.base+"/api/v1/auth/login", bytes.NewReader(b))
	req.Header.Set("X-Forwarded-Proto", "https")
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	r.client.Jar = nil
	if got := me("X-Forwarded-Proto", "https", "Cookie", r.m.sessionCookie()+"="+resp.Cookies()[0].Value); got != 200 {
		t.Errorf("made over HTTPS: %d", got)
	}
}

func TestNamesThatEndInANumber(t *testing.T) {
	for name, want := range map[string]bool{"*.168.1.20": true, "a.6": true, "192.168.001.006": true, "7": true, "a.0x7f": true, "a.0x": true,
		"a.test": false, "1.2.3.4.test": false, "a.6b": false, "xn--p1ai": false, "a.0xyz": false} {
		if got := endsInNumber(name); got != want {
			t.Errorf("endsInNumber(%q) = %v, want %v", name, got, want)
		}
	}
	r := newRig(t)
	r.login()
	redirect := map[string]any{"name": "R", "enabled": true, "domains": []string{"*.168.1.20"}, "to": "https://a.test", "code": 308}
	for path, data := range map[string]any{"/sites": staticSite("Fake", "*.168.1.20"), "/redirects": redirect} {
		if msg := r.fail(422, "POST", path, map[string]any{"data": data}); !strings.Contains(msg, "ends in a number") {
			t.Errorf("%s: %s", path, msg)
		}
	}

	// A website that already has such a name can still be changed and published.
	id := r.create("sites", staticSite("Old", "old.test"))
	if _, err := r.m.db.Exec("UPDATE resources SET data = replace(data, 'old.test', '*.168.1.20') WHERE id = ?", id); err != nil {
		t.Fatal(err)
	}
	var cur struct {
		Version int
		Data    map[string]any
	}
	r.call("GET", "/sites/"+id, nil, &cur)
	cur.Data["notes"] = "changed"
	r.call("PUT", "/sites/"+id, map[string]any{"version": cur.Version, "data": cur.Data}, nil)
	r.publish()
	cur.Data["domains"] = []string{"*.168.1.20", "*.0.0.7"}
	if msg := r.fail(422, "PUT", "/sites/"+id, map[string]any{"version": cur.Version + 1, "data": cur.Data}); !strings.Contains(msg, "*.0.0.7") || strings.Contains(msg, "*.168.1.20") {
		t.Errorf("a second such name: %s", msg)
	}
	if _, err := config.NormalizeDomain("*.168.1.20"); err != nil {
		t.Errorf("the engine must go on loading such a name: %v", err)
	}
}

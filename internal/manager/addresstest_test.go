package manager

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/fahed-alhammadi/wabby/internal/control"
	"github.com/fahed-alhammadi/wabby/internal/door"
)

type addressResult struct {
	Name, URL string
	Works     bool
	Lines     []testLine
}

func (a addressResult) states() string {
	var s []string
	for _, l := range a.Lines {
		s = append(s, l.ID+":"+l.State)
	}
	return strings.Join(s, " ")
}

func (r *rig) testAddress(name, want string) addressResult {
	r.t.Helper()
	var out addressResult
	r.call("POST", "/console-access/test", map[string]string{"name": name}, &out)
	if got := out.states(); got != want {
		r.t.Errorf("%s: %s, want %s: %+v", name, got, want, out.Lines)
	}
	return out
}

// dns answers with fixed addresses.
func (r *rig) dns(names map[string]string) {
	r.m.lookup = func(_ context.Context, host string) ([]netip.Addr, error) {
		if a := names[host]; a != "" {
			return []netip.Addr{netip.MustParseAddr(a)}, nil
		}
		return nil, errors.New("no such host")
	}
}

func TestAddressTest(t *testing.T) {
	r := newRig(t)
	r.login()
	r.withConsoleSite()
	const good = "certificate:ok address:ok page:ok"
	r.dns(map[string]string{"console.test": "192.0.2.10"})
	out := r.testAddress(" Console.Test. ", "name:ok "+good)
	if !out.Works || out.Name != "console.test" || out.URL != consoleName {
		t.Errorf("%+v", out)
	}
	page := r.visit("http://192.168.1.20")
	page.login()
	page.testAddress("console.test", "name:unsure "+good)
	r.dns(map[string]string{"console.test": "192.168.1.20"})
	page.testAddress("console.test", "name:ok "+good)
	r.dns(nil) // a name that is not found yet blocks nothing
	if out := page.testAddress("console.test", "name:missing "+good); !out.Works {
		t.Error("the name check must not decide")
	}
	if a := r.state(); a.Mode != door.ModeSetup || a.Host() != "" {
		t.Errorf("the test must not close anything: %+v", a)
	}

	// A list of networks keeps this machine itself out, but not the test.
	r.setState(door.Access{Mode: door.ModeSetup, Networks: []string{"192.0.2.0/24"}})
	if resp, _ := r.edge("GET", consoleName+"/login"); resp.StatusCode != 403 {
		t.Fatalf("the list does not hold: %d", resp.StatusCode)
	}
	if resp, _ := r.edge("GET", consoleName+"/login", testHeader, "", "User-Agent", testUserAgent); resp.StatusCode != 403 {
		t.Errorf("without a running test the header opens something: %d", resp.StatusCode)
	}
	p := &addressProbe{name: "console.test", token: "right"}
	r.m.probe.Store(p)
	for _, c := range []struct{ url, token string }{{consoleName + "/login", "wrong"}, {consoleName + "/login", ""}, {consoleName + "/api/v1/system/state", "right"},
		{"http://192.168.1.20/login", "right"}} {
		if resp, _ := r.edge("GET", c.url, testHeader, c.token); resp.StatusCode != 403 || p.arrived.Load() {
			t.Errorf("%s with %q: %d", c.url, c.token, resp.StatusCode)
		}
	}
	r.m.probe.Store(nil)
	if _, err := door.OpenWindow(filepath.Join(r.dir, "ctl", door.WindowName)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the window", func() bool { return r.m.keptOut("127.0.0.1") == "" })
	r.testAddress("console.test", "name:missing "+good)
	door.CloseWindow(filepath.Join(r.dir, "ctl", door.WindowName))
	waitFor(t, "the end of the window", func() bool { return r.m.keptOut("127.0.0.1") != "" })
	if lines := r.m.testOpen(t.Context(), "console.test", mustCerts(t, r, "console.test")); lines[1].State != testOK {
		t.Errorf("with a list: %+v", lines)
	}
}

func mustCerts(t *testing.T, r *rig, name string) []*Certificate {
	t.Helper()
	certs, err := r.m.certsFor(t.Context(), &Dump{}, name)
	if err != nil || len(certs) == 0 {
		t.Fatalf("certificates for %s: %d, %v", name, len(certs), err)
	}
	return certs
}

func TestAddressTestRefuses(t *testing.T) {
	r := newRig(t)
	r.login()
	r.withConsoleSite()
	var asked atomic.Int32
	r.m.lookup = func(context.Context, string) ([]netip.Addr, error) { asked.Add(1); return nil, errors.New("no") }
	r.create("sites", consoleSite("Draft", "draft.test"))
	off := consoleSite("Plain", "plain.test")
	off["tls"] = map[string]any{"enabled": false}
	r.create("sites", off)
	for name, want := range map[string]int{"": 422, "*.test": 422, "192.168.1.20": 422, "127.0.0.1:8090": 422, "[::1]": 422, "localhost": 422, "console.test/admin": 422,
		"https://console.test": 422, "console.test:22": 422, "other.test": 409, "x.console.test": 409, "draft.test": 409} {
		r.fail(want, "POST", "/console-access/test", map[string]string{"name": name})
		r.fail(want, "PUT", "/console-access/public-address", map[string]any{"name": name, "replace": true})
	}
	r.m.testing.Lock()
	r.fail(409, "POST", "/console-access/test", map[string]string{"name": "console.test"})
	r.m.testing.Unlock()

	r.call("POST", "/users", map[string]any{"username": "op", "password": "operator password 123", "role": "operator"}, nil)
	op := r.visit("http://192.168.1.20")
	op.loginAs("op", "operator password 123")
	op.fail(403, "POST", "/console-access/test", map[string]string{"name": "console.test"})
	op.fail(403, "PUT", "/console-access/public-address", map[string]string{"name": "console.test"})
	if n := asked.Load(); n != 0 {
		t.Errorf("%d names were looked up for refused tests", n)
	}
	r.publish()
	r.fail(409, "POST", "/console-access/test", map[string]string{"name": "plain.test"})
}

// What is wrong is told apart, in Wabby's own words.
func TestAddressTestFindsTheFault(t *testing.T) {
	r := newRig(t)
	r.login()
	id := r.withConsoleSite()
	r.dns(map[string]string{"console.test": "192.0.2.10"})
	change := func(patch map[string]any) {
		t.Helper()
		s := consoleSite("Console", "console.test")
		for k, v := range patch {
			s[k] = v
		}
		r.call("PUT", "/sites/"+id, map[string]any{"data": s}, nil)
		r.publish()
	}
	rule := func(action map[string]any) map[string]any {
		a := map[string]any{"name": "R", "enabled": true, "groups": []map[string]any{{"conditions": []map[string]any{{"field": "path", "op": "equals", "value": "/login"}}}}}
		for k, v := range action {
			a[k] = v
		}
		return map[string]any{"customRules": []map[string]any{a}}
	}
	change(rule(map[string]any{"action": "redirect", "redirectTo": "https://foreign.example/secret"}))
	out := r.testAddress("console.test", "name:ok certificate:ok address:ok page:unsure")
	if b, _ := json.Marshal(out); out.Works || strings.Contains(string(b), "foreign") {
		t.Errorf("a redirect: %s", b)
	}
	change(rule(map[string]any{"action": "block"}))
	r.testAddress("console.test", "name:ok certificate:ok address:ok page:unsure")
	_, _, ca, err := r.m.internalCA(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	change(map[string]any{"tls": map[string]any{"enabled": true, "clientAuth": map[string]any{"mode": "require", "caPem": ca}}})
	r.testAddress("console.test", "name:ok certificate:ok address:unsure page:skipped")
	change(nil)
	r.testAddress("console.test", "name:ok certificate:ok address:ok page:ok")

	r.m.certMu.Lock() // nobody repairs the certificates that are changed from here on
	defer r.m.certMu.Unlock()
	certPEM, _, err := r.m.issueInternal(t.Context(), []string{"console.test"}, "")
	if err != nil {
		t.Fatal(err)
	}
	cert := func(set string, args ...any) {
		t.Helper()
		if _, err := r.m.db.Exec("UPDATE certificates SET "+set, args...); err != nil {
			t.Fatal(err)
		}
	}
	cert("source = 'imported'")
	r.testAddress("console.test", "name:ok certificate:unsure address:ok page:ok")
	var was string
	r.m.db.QueryRow("SELECT cert_pem FROM certificates").Scan(&was)
	cert("cert_pem = ?", certPEM)
	r.testAddress("console.test", "name:ok certificate:unsure address:failed page:skipped")
	cert("cert_pem = ?, not_after = '2020-01-01T00:00:00Z'", was)
	r.testAddress("console.test", "name:ok certificate:failed address:ok page:ok")
	const missing = " address:skipped page:skipped"
	cert("cert_pem = '', status = 'issuing', last_error = 'old'")
	r.testAddress("console.test", "name:ok certificate:waiting"+missing)
	cert("status = 'failed', last_error = 'text of the authority'")
	if out := r.testAddress("console.test", "name:ok certificate:failed"+missing); strings.Contains(out.Lines[1].Text, "authority") {
		t.Errorf("foreign text: %+v", out.Lines[1])
	}
	r.m.db.Exec("DELETE FROM certificates")
	r.testAddress("console.test", "name:ok certificate:waiting"+missing)
	r.stopEngine()
	r.testAddress("console.test", "name:ok certificate:waiting"+missing)
}

// A program that sits where the engine should be learns nothing, and what it says goes nowhere.
func TestAddressTestSendsNothingToStrangers(t *testing.T) {
	r := newRig(t)
	r.login()
	r.withConsoleSite()
	certs := mustCerts(t, r, "console.test")
	r.stopEngine()
	if l := r.m.testOpen(t.Context(), "console.test", certs); l[0].State != testFailed || l[1].State != testSkipped {
		t.Errorf("engine away: %+v", l)
	}

	pemText, key, err := r.m.issueInternal(t.Context(), []string{"console.test"}, "")
	if err != nil {
		t.Fatal(err)
	}
	pair, err := tls.X509KeyPair([]byte(pemText), []byte(key))
	if err != nil {
		t.Fatal(err)
	}
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{pair}})
	if err != nil {
		t.Fatal(err)
	}
	var asked atomic.Int32
	stranger := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { asked.Add(1); http.Error(w, "foreign", 500) })}
	go stranger.Serve(ln)
	defer stranger.Close()

	os.WriteFile(filepath.Join(r.dir, "ctl", "control.token"), []byte("t"), 0o600)
	sock, err := net.Listen("unix", filepath.Join(r.dir, "ctl", "fake.sock"))
	if err != nil {
		t.Fatal(err)
	}
	ctl := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(control.Status{Protocol: control.ProtocolVersion, Listeners: []control.ListenerStatus{{Name: "http", Address: "127.0.0.1:1"},
			{Name: "https", Address: ln.Addr().String()}}})
	})}
	go ctl.Serve(sock)
	defer ctl.Close()
	m := &Manager{engine: control.NewClient(sock.Addr().String())}
	l := m.testOpen(t.Context(), "console.test", certs)
	if b, _ := json.Marshal(l); l[0].State != testFailed || !strings.Contains(l[0].Text, "another certificate") || strings.Contains(string(b), "foreign") || asked.Load() != 0 {
		t.Errorf("%d requests, %s", asked.Load(), b)
	}
	certs[0].certPEM = pemText // now it holds a key of ours, but it is still not the console
	l = m.testOpen(t.Context(), "console.test", certs)
	if b, _ := json.Marshal(l); l[1].State != testFailed || strings.Contains(string(b), "foreign") || asked.Load() != 1 {
		t.Errorf("%d requests, %s", asked.Load(), b)
	}
}

func TestPublicAddress(t *testing.T) {
	r := newRig(t, func(o *Options) { o.PublicHTTPSPort = 8443 })
	r.login()
	r.withConsoleSite()
	const want = consoleName + ":8443"
	put := func(replace bool, state string) {
		t.Helper()
		var out struct {
			State, PublicURL, Wanted string
			SingleSignOn             bool
		}
		r.call("PUT", "/console-access/public-address", map[string]any{"name": "console.test", "replace": replace}, &out)
		if out.State != state || out.Wanted != want || (state != "ask") != (out.PublicURL == want) {
			t.Errorf("%+v, want %s", out, state)
		}
	}
	set := func(change func(st *Settings)) {
		t.Helper()
		st := r.m.settings(t.Context())
		change(&st)
		if err := r.m.saveSetting(t.Context(), r.m.db, "console", st); err != nil {
			t.Fatal(err)
		}
	}
	stored := func() string { return r.m.settings(t.Context()).PublicURL }
	put(false, "saved")
	put(false, "same")
	set(func(st *Settings) { st.PublicURL = "https://other.test" })
	put(false, "ask")
	if stored() != "https://other.test" {
		t.Error("replaced without a yes")
	}
	put(true, "saved")
	set(func(st *Settings) { st.PublicURL, st.OIDC.Enabled = "", true })
	put(false, "ask")
	if stored() != "" {
		t.Error("filled in although single sign-on is on")
	}
	put(true, "saved")

	// Typed in Settings.
	var form map[string]any
	r.call("GET", "/settings", nil, &form)
	for _, bad := range []string{"https://console.test/wabby", "https://console.test?a=1", "https://console.test#a", "console.test", "ftp://console.test", "https://u:p@console.test", "https://"} {
		form["publicUrl"] = bad
		if msg := r.fail(422, "PUT", "/settings", form); !strings.Contains(msg, "publicUrl") {
			t.Errorf("%s: %s", bad, msg)
		}
	}
	for _, good := range []string{"https://console.test/", "http://192.168.1.20:8090", "", "https://[2001:db8::1]"} {
		form["publicUrl"] = good
		r.call("PUT", "/settings", form, nil)
		if stored() != strings.TrimSuffix(good, "/") {
			t.Errorf("%q was saved as %q", good, stored())
		}
	}
	// One from an older version does not stand in the way of other changes.
	set(func(st *Settings) { st.PublicURL = "https://console.test/old" })
	form["publicUrl"], form["sessionHours"] = "https://console.test/old", 48
	r.call("PUT", "/settings", form, nil)
}

package manager

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/control"
	"github.com/fahed-alhammadi/wabby/internal/door"
)

// ownCert is a certificate that signed itself, which no browser knows.
func ownCert(t *testing.T, name string, until time.Time) map[string]string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: "Own"}, DNSNames: []string{name},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: until}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	kder, _ := x509.MarshalECPrivateKey(key)
	return map[string]string{"name": "Own", "certPem": string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		"keyPem": string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kder}))}
}

func (r *rig) operator() *rig {
	r.t.Helper()
	r.call("POST", "/users", map[string]any{"username": "op", "password": "operator password 123", "role": "operator"}, nil)
	op := *r
	op.client = &http.Client{Jar: newJar(), Timeout: 30 * time.Second}
	op.loginAs("op", "operator password 123")
	return &op
}

// The engine shows the certificate that ends last. One that browsers refuse at the console's own name
// must not leave a new installation without a way in.
func TestAnotherCertificateForTheConsole(t *testing.T) {
	r := newRig(t)
	r.login()
	r.withConsoleSite()
	op := r.operator()
	year := time.Now().AddDate(1, 0, 0)
	refused := func() {
		t.Helper()
		for _, name := range []string{"console.test", "*.test"} {
			if msg := op.fail(403, "POST", "/certificates/import", ownCert(t, name, year)); !strings.Contains(msg, "administrator") {
				t.Errorf("import for %s: %s", name, msg)
			}
		}
		op.fail(403, "POST", "/certificates/request", map[string]any{"source": "internal", "domains": []string{"other.test", "console.test"}})
	}
	refused()
	r.visit(consoleName).login()
	r.atAddress(404)
	refused()
	op.call("POST", "/certificates/import", ownCert(t, "other.test", year), nil)

	// The same issuer again, or an expired one: the name goes on to work as before.
	r.call("POST", "/certificates/request", map[string]any{"source": "internal", "domains": []string{"console.test"}}, nil)
	r.call("POST", "/certificates/import", ownCert(t, "console.test", time.Now().Add(-time.Minute)), nil)
	r.synced()
	r.wantMode(door.ModeClosed)

	var cert Certificate
	r.call("POST", "/certificates/import", ownCert(t, "console.test", year), &cert)
	r.atAddress(200)
	r.wantMode(door.ModeSetup)
	if r.reopened() != 1 {
		t.Errorf("%d messages, want 1", r.reopened())
	}
	// Whoever accepts this certificate can sign in with it, and then it is the one that counts.
	r.visit(consoleName).login()
	r.atAddress(404)
	r.call("DELETE", "/certificates/"+cert.ID, nil, nil)
	r.atAddress(200)

	// An installation from before 1.6 has its own port, and there operators do what they did before.
	r.setState(door.Access{Mode: door.ModeOff})
	op.call("POST", "/certificates/import", ownCert(t, "console.test", year), nil)
}

// shown is who issued the certificate that a browser sees at a name.
func (r *rig) shown(name string) string {
	r.t.Helper()
	c, err := tls.Dial("tcp", r.eng.Addr("https"), &tls.Config{ServerName: name, InsecureSkipVerify: true})
	if err != nil {
		r.t.Fatal(err)
	}
	defer c.Close()
	return c.ConnectionState().PeerCertificates[0].Issuer.CommonName
}

// The engine hears at once which certificate is the good one at a name of the console.
func TestAProvenNameChoosesTheCertificate(t *testing.T) {
	r := newRig(t)
	r.login()
	r.withConsoleSite()
	own := ownCert(t, "console.test", time.Now().AddDate(0, 0, 10))
	r.call("POST", "/certificates/import", own, nil)
	r.synced()
	if got := r.shown("console.test"); got == "Own" {
		t.Fatal("the one that ends last is not shown")
	}
	a := door.Access{Mode: door.ModeClosed, Names: []door.ProvenName{{Host: "console.test", Issuer: issuerOf(own["certPem"])}}}
	r.setState(a)
	waitFor(t, "the good certificate", func() bool { return r.shown("console.test") == "Own" })
	a.Mode = door.ModeOff // from before 1.6: as it always was
	r.setState(a)
	r.m.certsDirty.Store(true)
	r.m.kick()
	waitFor(t, "the one that ends last", func() bool { return r.shown("console.test") != "Own" })
}

// Whoever may edit websites can have Wabby issue a certificate for a wildcard that covers the console's
// name. It must not be shown there in place of the good one, and must not open the IP address.
func TestACertificateOfAWebsiteLeavesTheConsoleAlone(t *testing.T) {
	r := newRig(t)
	r.login()
	own := ownCert(t, "*.lab.test", time.Now().AddDate(0, 0, 10)) // stands for a public one
	r.call("POST", "/certificates/import", own, nil)
	site := consoleSite("Console", "console.lab.test")
	site["certMode"] = "manual"
	r.create("sites", site)
	r.publish()
	r.nameWorks("console.lab.test")
	r.visit("https://console.lab.test").login()
	r.atAddress(404)

	op := r.operator()
	issued := func(n int) {
		t.Helper()
		op.publish()
		r.m.certificateTick(t.Context())
		waitFor(t, "the certificate", func() bool { return len(r.eng.Status().Certificates) == n })
		r.synced()
	}
	wide := op.create("sites", map[string]any{"name": "Wide", "enabled": true, "type": "static", "domains": []string{"*.lab.test"}, "accessLog": true, "tls": map[string]any{"enabled": true}, "certMode": "internal",
		"routes": staticSite("x", "x.test")["routes"]})
	issued(2)
	op.call("DELETE", "/sites/"+wide, nil, nil) // its certificate stays
	op.create("redirects", map[string]any{"name": "Also wide", "enabled": true, "domains": []string{"*.lab.test"}, "to": "http://a.example", "code": 302, "tls": true, "certMode": "internal"})
	issued(3)
	if got := r.shown("console.lab.test"); got != "Own" {
		t.Errorf("the console shows a certificate of %q", got)
	}
	if got := r.shown("other.lab.test"); got == "Own" {
		t.Error("the website does not show its own certificate")
	}
	r.wantMode(door.ModeClosed)
	r.atAddress(404)
	if r.reopened() != 0 {
		t.Errorf("%d messages, want none", r.reopened())
	}
	// Signing in again remembers the one that is shown, not the one that lasts longest.
	was := r.state().Names
	r.visit("https://console.lab.test").login()
	if now := r.state().Names; !slices.Equal(now, was) {
		t.Errorf("remembered %+v, before %+v", now, was)
	}

	// Without the good one the other is shown, and the way in opens again.
	var certs []Certificate
	r.call("GET", "/certificates", nil, &certs)
	for _, c := range certs {
		if c.Source == "imported" {
			op.fail(403, "DELETE", "/certificates/"+c.ID, nil)
			r.call("DELETE", "/certificates/"+c.ID, nil, nil)
		}
	}
	r.atAddress(200)
	waitFor(t, "the other certificate", func() bool { return r.shown("console.lab.test") != "Own" })
}

// Without renewal nobody could open the console any more once its certificate ends.
func TestOnlyAdministratorsStopTheRenewalForTheConsole(t *testing.T) {
	r := newRig(t)
	r.login()
	r.withConsoleSite()
	r.create("sites", consoleSite("Other", "other.test"))
	r.publish()
	r.nameWorks("other.test")
	op := r.operator()
	var certs []Certificate
	r.call("GET", "/certificates", nil, &certs)
	id := func(name string) string {
		return certs[slices.IndexFunc(certs, func(c Certificate) bool { return slices.Contains(c.Domains, name) })].ID
	}
	op.fail(403, "PUT", "/certificates/"+id("console.test"), map[string]any{"name": "x", "autoRenew": false})
	op.call("PUT", "/certificates/"+id("console.test"), map[string]any{"name": "Another name", "autoRenew": true}, nil)
	r.call("PUT", "/certificates/"+id("console.test"), map[string]any{"name": "x", "autoRenew": false}, nil)
	r.setState(door.Access{Mode: door.ModeOff}) // from before 1.6
	op.call("PUT", "/certificates/"+id("other.test"), map[string]any{"name": "x", "autoRenew": false}, nil)
}

func TestServedCertIsTheOneOfTheEngine(t *testing.T) {
	cert := func(name string, from, to int, domains ...string) *Certificate {
		day := func(n int) string { return time.Now().AddDate(0, 0, n).UTC().Format(time.RFC3339Nano) }
		return &Certificate{Name: name, Domains: domains, NotBefore: day(from), NotAfter: day(to)}
	}
	exact, later, wild := cert("exact", -1, 10, "a.test"), cert("later", -1, 20, "a.test"), cert("wild", -1, 90, "*.test")
	expired, soon := cert("expired", -9, -1, "a.test"), cert("soon", 1, 99, "a.test")
	for _, c := range []struct {
		want string
		have []*Certificate
	}{{"exact", []*Certificate{exact}}, {"later", []*Certificate{exact, later, wild}}, {"exact", []*Certificate{wild, exact}}, {"wild", []*Certificate{expired, soon, wild}},
		{"exact", []*Certificate{soon, exact, expired}}, {"expired", []*Certificate{expired}}} {
		if got := servedCert(c.have, "a.test"); got.Name != c.want {
			t.Errorf("%s, want %s", got.Name, c.want)
		}
	}
	if servedCert(nil, "a.test") != nil {
		t.Error("a certificate out of nothing")
	}
}

// Losing one of two names of the console locks nobody out, so it opens nothing.
func TestASecondNameKeepsTheAddressClosed(t *testing.T) {
	r := newRig(t)
	r.login()
	first := r.withConsoleSite()
	second := r.create("sites", consoleSite("Second", "second.test"))
	r.publish()
	r.nameWorks("second.test")
	r.visit(consoleName).login()
	r.visit("https://second.test").login()
	r.atAddress(404)
	r.call("DELETE", "/sites/"+second, nil, nil)
	if w := r.warnings("draft"); w != "" {
		t.Errorf("a warning although the other name works: %s", w)
	}
	r.publish()
	r.synced()
	r.wantMode(door.ModeClosed)
	if a := r.state(); len(a.Names) != 1 || a.Host() != "console.test" || r.reopened() != 0 {
		t.Errorf("%+v, %d messages", a, r.reopened())
	}
	r.atAddress(404)
	r.call("DELETE", "/sites/"+first, nil, nil)
	if w := r.warnings("draft"); !strings.Contains(w, consoleName) {
		t.Errorf("the warning is %q", w)
	}
	r.publish()
	r.atAddress(200)
}

// stream opens live updates and returns what they said once they end.
func (r *rig) stream() <-chan string {
	r.t.Helper()
	req, _ := http.NewRequest("GET", r.base+"/api/v1/stream", nil)
	resp, err := r.client.Do(req)
	if err != nil || resp.StatusCode != 200 {
		r.t.Fatalf("live updates: %v %v", resp, err)
	}
	r.t.Cleanup(func() { resp.Body.Close() })
	said := make(chan string, 1)
	go func() { b, _ := io.ReadAll(resp.Body); said <- string(b) }()
	return said
}

// An engine without the websites opens the address by itself. When it gets them back, the pages there
// are told and end, like after a sign-in at the name.
func TestAddressClosesWhenTheWebsitesAreBack(t *testing.T) {
	for name, back := range map[string]func(r *rig){
		"the same configuration": func(r *rig) { r.call("POST", "/engine/start-websites", nil, nil) },
		"a new one":              func(r *rig) { r.publish() },
	} {
		r := newRig(t)
		r.login()
		r.withConsoleSite()
		r.visit(consoleName).login()
		r.atAddress(404)
		r.stopEngine()
		r.call("POST", "/engine/start-without-websites", nil, nil)
		r.startEngine("state")
		r.atAddress(200)
		r.synced()
		page := r.visit("http://192.168.1.20")
		page.login()
		said := page.stream()
		back(r)
		select {
		case s := <-said:
			if !strings.Contains(s, "event: access\ndata: {\"host\":\"console.test\",\"open\":false}") {
				t.Errorf("%s: the page was told %q", name, s)
			}
		case <-time.After(10 * time.Second):
			t.Errorf("%s: the live updates at the IP address went on", name)
		}
		r.atAddress(404)
	}
}

// A page whose request was on its way when the address closed gets no live updates either.
func TestNoLiveUpdatesAtAClosedAddress(t *testing.T) {
	r := newRig(t)
	r.atAddress(200)
	page := r.visit("http://192.168.1.20")
	page.login()
	r.m.addressOpen.Store(false) // the engine has not been told
	page.fail(404, "GET", "/stream", nil)
	if _, err := door.OpenWindow(filepath.Join(r.dir, "ctl", door.WindowName)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the window", func() bool { _, ok := r.m.window.Current(); return ok })
	page.stream()
}

// A website that is called localhost and leads to the console is not the way in at the IP address.
func TestLiveUpdatesAtAWebsiteCalledLocalhost(t *testing.T) {
	r := newRig(t)
	r.setState(door.Access{Mode: door.ModeOff})
	r.login()
	site := consoleSite("Tunnel", "localhost")
	site["tls"], site["certMode"] = map[string]any{"enabled": false}, "none"
	r.create("sites", site)
	r.publish()
	r.atAddress(404)
	r.synced()
	page := r.visit("http://localhost")
	page.login()
	page.stream()
}

// A backup holds the sessions of the time it was made. With them somebody would go on at the name
// without a new sign-in, and the IP address would stay open without a word.
func TestRestoreEndsSessionsAndSaysThatTheAddressIsOpen(t *testing.T) {
	r := newRig(t)
	r.login()
	r.withConsoleSite()
	v := r.visit(consoleName)
	v.login()
	r.atAddress(404)
	const pass = "a long backup passphrase"
	restore := func() {
		t.Helper()
		var job Job
		v.call("POST", "/backups", map[string]any{"passphrase": pass}, &job)
		r.login()
		r.waitJob(job.ID)
		var backups []Backup
		r.call("GET", "/backups", nil, &backups)
		if _, err := r.m.stageRestore(t.Context(), filepath.Join(r.opt.DataDir, "backups", backups[0].File), pass); err != nil {
			t.Fatal(err)
		}
		r.stopConsole()
		if err := ApplyPendingRestore(r.opt.DataDir, r.opt.SitesDir, func(string) {}); err != nil {
			t.Fatal(err)
		}
		r.startConsole()
	}
	restore()
	r.atAddress(200)
	v.fail(401, "GET", "/auth/me", nil)
	var n int
	r.m.db.QueryRow("SELECT COUNT(*) FROM audit_events WHERE action = 'auth.console' AND actor = 'system' AND object_name = 'console.test'").Scan(&n)
	if n != 1 || r.reopened() != 1 {
		t.Errorf("%d entries in the audit log and %d messages, want one of each", n, r.reopened())
	}
	if _, err := os.Stat(filepath.Join(r.opt.DataDir, reopenedMarker)); err == nil {
		t.Error("the marker is still there")
	}
	v.login()
	r.atAddress(404)

	// An address that was open before does not open again.
	v.call("PUT", "/console-access", map[string]any{"keepOpen": true}, nil)
	restore()
	r.atAddress(200)
	if r.reopened() != 1 { // the one in the backup
		t.Errorf("%d messages, want 1", r.reopened())
	}
}

// Whoever has to set up codes at the console's own name and does it has shown that the name works.
func TestAddressClosesAfterTheCodes(t *testing.T) {
	r := newRig(t)
	r.login()
	r.withConsoleSite()
	st := r.m.settings(t.Context())
	st.RequireTwoFactor = "everyone"
	r.m.saveSetting(t.Context(), r.m.db, "console", st)
	v := r.visit(consoleName)
	v.login()
	r.wantMode(door.ModeSetup)
	v.setUpCodes()
	r.wantMode(door.ModeClosed)
}

// A request that waits beside a running engine is shown and can be taken back.
func TestTakeBackAStartWithoutTheWebsites(t *testing.T) {
	r := newRig(t)
	r.login()
	if err := control.AskWithoutWebsites(r.m.controlDir()); err != nil {
		t.Fatal(err)
	}
	if online, _, asked := r.engineState(); !online || !asked {
		t.Errorf("online %v, asked %v, want both", online, asked)
	}
	r.operator().fail(403, "DELETE", "/engine/start-without-websites", nil)
	r.call("DELETE", "/engine/start-without-websites", nil, nil)
	if _, _, asked := r.engineState(); asked {
		t.Error("still asked for")
	}
	// An engine that started after the request did not need it.
	if err := control.AskWithoutWebsites(r.m.controlDir()); err != nil {
		t.Fatal(err)
	}
	before := time.Now().Add(-time.Minute / 2)
	if err := os.Chtimes(filepath.Join(r.m.controlDir(), "start-without-websites"), before, before); err != nil {
		t.Fatal(err)
	}
	r.m.kick()
	waitFor(t, "the request to be forgotten", func() bool { return !control.WithoutWebsitesAsked(r.m.controlDir()) })
}

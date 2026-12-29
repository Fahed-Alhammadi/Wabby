package manager

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/config"
	"github.com/fahed-alhammadi/wabby/internal/control"
	"github.com/fahed-alhammadi/wabby/internal/door"
)

// The test of the console's own address, in four steps. It says what to look at when the address
// does not open. Nothing depends on it: only a sign-in at the name closes the IP address.
//
// It must not become a way to look at other machines. So it takes only a name of the published
// configuration that leads to this console, connects to the engine's own HTTPS and never to the
// address of the name, sends its request only to who has a certificate of this console, and
// says nothing of what was answered but its own words.

const (
	testOK      = "ok"
	testWaiting = "waiting" // a certificate is on its way: test again
	testUnsure  = "unsure"  // it may well work for people; the text says why it is not certain
	testFailed  = "failed"
	testSkipped = "skipped"
	testMissing = "missing" // only for the name: this server finds no DNS entry
)

// testPath is the only path that is asked for, with testHeader as the proof that it is this test.
const testPath, testHeader = "/login", "X-Wabby-Address-Test"

const testUserAgent = "Wabby address test"

type testLine struct {
	ID    string `json:"id"` // name, certificate, address, page
	State string `json:"state"`
	Text  string `json:"text"`
}

// addressProbe is the request of the test that is running. The console itself recognises it, so
// that no other answer can pass for the sign-in page.
type addressProbe struct {
	name, token string
	arrived     atomic.Bool
}

// answersTest answers the request of a running test. Nobody else knows its token.
func (m *Manager) answersTest(w http.ResponseWriter, r *http.Request) bool {
	p := m.probe.Load()
	if p == nil || r.URL.Path != testPath || !viaEngine(r) || !m.isHTTPS(r) || requestName(r) != p.name || !constEq(r.Header.Get(testHeader), p.token) {
		return false
	}
	p.arrived.Store(true)
	w.WriteHeader(http.StatusNoContent)
	return true
}

// publishedName checks that a name is one at which the published configuration leads here.
func (m *Manager) publishedName(ctx context.Context, name string) (string, *Dump, error) {
	host, err := config.NormalizeDomain(name)
	if err != nil || strings.HasPrefix(host, "*") || door.IsAddress(host) {
		const msg = "Write a full name such as wabby.example.com."
		return "", nil, errInvalid([]fieldError{{"name", msg}}, msg)
	}
	d, err := m.runningDump(ctx)
	if err != nil {
		return "", nil, err
	}
	if !leadsToConsole(d, host) {
		return "", nil, errConflict("No published website with HTTPS leads from %s to this console. Publish it first.", host)
	}
	return host, d, nil
}

func (m *Manager) testAddress(ctx context.Context, name, usedAt string, d *Dump) ([]testLine, error) {
	state, text := m.testName(ctx, name, usedAt)
	lines := []testLine{{"name", state, text}}
	certs, err := m.certsFor(ctx, d, name)
	if err != nil {
		return nil, err
	}
	m.accessMu.Lock()
	a := m.access
	m.accessMu.Unlock()
	if shown := servedCert(shownCerts(certs, a, name), name); shown != nil { // the one to speak about
		certs = append([]*Certificate{shown}, slices.DeleteFunc(certs, func(c *Certificate) bool { return c == shown })...)
	}
	if state, text, err = m.testCertificate(ctx, name, certs, d); err != nil {
		return nil, err
	}
	lines = append(lines, testLine{"certificate", state, text})
	if len(certs) == 0 {
		why := "Not tested: there is no certificate yet."
		if state == testUnsure {
			why = "Not tested, because a proxy in front of Wabby has to answer here. Open the address yourself."
		}
		return append(lines, testLine{"address", testSkipped, why}, testLine{"page", testSkipped, why}), nil
	}
	return append(lines, m.testOpen(ctx, name, certs)...), nil
}

// testName is advice only: this server may ask another DNS server than the people do.
func (m *Manager) testName(ctx context.Context, name, usedAt string) (state, text string) {
	// The address the person has the console open at is the best thing to compare with.
	if h, _, err := net.SplitHostPort(usedAt); err == nil {
		usedAt = h
	}
	at, err := netip.ParseAddr(strings.Trim(usedAt, "[]"))
	compare := err == nil && !at.IsLoopback()
	if compare {
		look, cancel := context.WithTimeout(ctx, 2*time.Second)
		addrs, _ := m.lookup(look, name)
		cancel()
		if slices.Contains(addrs, at.Unmap()) {
			return testOK, "The name leads to " + at.Unmap().String() + "."
		}
	}
	switch c := m.checkName(ctx, name); c.State {
	case "same":
		return testOK, "The name leads to the same place as " + c.Like + "."
	case "found":
		if compare {
			return testUnsure, "The name leads to another address than " + at.Unmap().String() + ". That is right when your router or a proxy passes it on to this server."
		}
		return testOK, "The name exists. There is nothing here to compare its address with."
	case "other":
		return testUnsure, "The name leads somewhere else than " + c.Like + ". That can be right when one of them is only for your own network."
	default:
		return testMissing, "This server finds no DNS entry for " + name + ". Add one at your DNS service or in your router. A new entry can take some minutes."
	}
}

func (m *Manager) testCertificate(ctx context.Context, name string, certs []*Certificate, d *Dump) (state, text string, err error) {
	t := time.Now()
	for _, c := range certs {
		if t.Before(parseTime(c.NotBefore)) || !t.Before(parseTime(c.NotAfter)) {
			continue
		}
		until := parseTime(c.NotAfter).Local().Format("2 January 2006")
		if c.Source == "internal" {
			return testOK, "Wabby's own certificate, valid until " + until + ". Each device shows a warning until it trusts it once.", nil
		}
		if !publiclyTrusted(c.certPEM) {
			return testUnsure, "There is a certificate until " + until + ", but this server does not know who issued it. Browsers may show a warning. That is normal for a test certificate.", nil
		}
		return testOK, "Valid until " + until + ".", nil
	}
	if len(certs) > 0 {
		return testFailed, "The certificate has expired or is not valid yet. Look at it under Certificates.", nil
	}
	all, err := m.listCerts(ctx)
	if err != nil {
		return "", "", err
	}
	// A new name may still be asked for with the certificate the website had before.
	asks := ""
	for _, r := range d.Resources[kindSite] {
		var s SiteRes
		if json.Unmarshal(r.Data, &s) == nil && s.Enabled && s.TLS.Enabled && (s.CertMode == "auto" || s.CertMode == "internal") && hasName(s.Domains, name) {
			asks = r.ID
		}
	}
	waiting := asks != ""
	for _, c := range all {
		if !hasName(c.Domains, name) && (asks == "" || c.SiteID != asks) {
			continue
		}
		if c.LastError != "" && c.Status != "issuing" {
			return testFailed, "The certificate could not be issued. Certificates shows why, and Wabby tries again by itself.", nil
		}
		waiting = true
	}
	switch {
	case waiting:
		return testWaiting, "The certificate is on its way. This can take a few minutes.", nil
	case trustsProxies(d):
		return testUnsure, "Wabby has no certificate for this name. That is right when your own proxy handles HTTPS.", nil
	}
	return testFailed, "Wabby has no certificate for this name. Choose one for the website of the console.", nil
}

// publiclyTrusted says whether this server knows who issued a certificate, as browsers would.
func publiclyTrusted(chain string) bool {
	leaf, err := parseChain(chain)
	if err != nil {
		return false
	}
	between := x509.NewCertPool()
	between.AppendCertsFromPEM([]byte(chain))
	_, err = leaf.Verify(x509.VerifyOptions{Intermediates: between})
	return err == nil
}

var errNotOurs = errors.New("not a certificate of this console")

// testOpen opens the name at the engine's own HTTPS, so neither DNS nor the router matters.
func (m *Manager) testOpen(ctx context.Context, name string, certs []*Certificate) []testLine {
	const none = "Not tested, because the address did not open."
	lines := func(state, text, page, pageText string) []testLine {
		return []testLine{{"address", state, text}, {"page", page, pageText}}
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	st, err := m.engine.Status(ctx)
	if err != nil {
		return lines(testFailed, "The engine does not answer, so no website opens at the moment.", testSkipped, none)
	}
	if st.WithoutWebsites {
		return lines(testFailed, "The engine runs without the websites at the moment.", testSkipped, none)
	}

	p := &addressProbe{name: name, token: randomToken(32)}
	m.probe.Store(p)
	defer m.probe.Store(nil)
	var ours, expired atomic.Bool
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return dialEngine(ctx, st) },
		// Compared with the certificates of the console, which is stricter than asking who issued it
		// and works for its own ones. Without a match nothing is sent.
		TLSClientConfig: &tls.Config{ServerName: name, InsecureSkipVerify: true, VerifyConnection: func(cs tls.ConnectionState) error {
			leaf := cs.PeerCertificates[0]
			if !slices.ContainsFunc(certs, func(c *Certificate) bool {
				b, _ := pem.Decode([]byte(c.certPEM))
				return b != nil && bytes.Equal(b.Bytes, leaf.Raw)
			}) {
				return errNotOurs
			}
			t := time.Now()
			expired.Store(t.Before(leaf.NotBefore) || t.After(leaf.NotAfter))
			ours.Store(true)
			return nil
		}},
		DisableKeepAlives: true, MaxResponseHeaderBytes: 64 << 10,
	}
	defer tr.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, (&url.URL{Scheme: "https", Host: name, Path: testPath}).String(), nil)
	if err != nil {
		return lines(testFailed, "The address cannot be opened.", testSkipped, none)
	}
	req.Header.Set(testHeader, p.token)
	req.Header.Set("User-Agent", testUserAgent)
	resp, err := tr.RoundTrip(req) // follows no redirect
	if err == nil {
		resp.Body.Close() // unread: only the status counts
	}
	switch {
	case errors.Is(err, errNotOurs):
		return lines(testFailed, "Wabby answers with another certificate. When it is new, test again in a moment.", testSkipped, none)
	case !ours.Load():
		return lines(testFailed, "Wabby did not answer over HTTPS at this name. When the certificate is new, test again in a moment.", testSkipped, none)
	case expired.Load():
		return lines(testFailed, "It opens only with a warning, because the certificate that is in use has expired or is not valid yet.", testSkipped, none)
	case err != nil:
		return lines(testUnsure, "The certificate is right, but the connection ended without an answer. A website that asks for a client certificate does this. Open the address yourself.", testSkipped, none)
	}
	const opens = "Wabby answers at this name with the right certificate."
	const yourself = " The test comes from the server itself, so it may still open for you. Open the address yourself."
	switch code := resp.StatusCode; {
	case p.arrived.Load() && code == http.StatusNoContent:
		return lines(testOK, opens, testOK, "The sign-in page of this console is there. Sign in once to finish.")
	case code == http.StatusForbidden || code == http.StatusTooManyRequests:
		return lines(testOK, opens, testUnsure, "A rule of the website refused the test."+yourself)
	case code == http.StatusUnauthorized || code >= 300 && code < 400:
		return lines(testOK, opens, testUnsure, "A rule of the website asks for something else first, such as a sign-in."+yourself)
	}
	return lines(testOK, opens, testFailed, "Something else than the sign-in page answered. Look at the website of the console.")
}

// dialEngine connects to the engine's own HTTPS port on this machine.
func dialEngine(ctx context.Context, st *control.Status) (net.Conn, error) {
	err := errors.New("the engine has no HTTPS")
	d := net.Dialer{Timeout: 3 * time.Second}
	for _, l := range st.Listeners {
		if l.Error != "" || l.Name != "https" && !strings.HasPrefix(l.Name, "https-") {
			continue
		}
		at, perr := netip.ParseAddrPort(l.Address)
		if perr != nil {
			continue
		}
		hosts := []netip.Addr{at.Addr()}
		if at.Addr().IsUnspecified() {
			hosts = []netip.Addr{netip.AddrFrom4([4]byte{127, 0, 0, 1}), netip.IPv6Loopback()}
		}
		for _, h := range hosts {
			var c net.Conn
			if c, err = d.DialContext(ctx, "tcp", netip.AddrPortFrom(h, at.Port()).String()); err == nil {
				return c, nil
			}
		}
	}
	return nil, err
}

// ---- public address ----

// publicURLProblem says what is wrong with a public address, or nothing. The sign-in provider's
// return address is made by adding a path to it (oidcRedirectURL).
func publicURLProblem(s string) string {
	if s == "" {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Hostname() == "" || u.User != nil {
		return "Enter an address such as https://wabby.example.com."
	}
	if u.Path != "" || strings.ContainsAny(s, "?#") {
		return "Enter only the address, without anything after the name, such as https://wabby.example.com."
	}
	return ""
}

// setPublicAddress makes a name of this console its public address. An address that somebody chose,
// or that single sign-on may depend on, is only replaced when the person says so: the provider
// knows the old return address and would refuse the new one.
func (c *ctx) setPublicAddress(name string, replace bool) error {
	m, rctx := c.m, c.r.Context()
	host, _, err := m.publishedName(rctx, name)
	if err != nil {
		return err
	}
	st := m.settings(rctx)
	want := "https://" + host + m.httpsPort()
	out := map[string]any{"state": "same", "publicUrl": st.PublicURL, "wanted": want, "singleSignOn": st.OIDC.Enabled}
	switch {
	case strings.EqualFold(st.PublicURL, want):
		return c.ok(out)
	case !replace && (st.PublicURL != "" || st.OIDC.Enabled):
		out["state"] = "ask"
		return c.ok(out)
	}
	st.PublicURL = want
	if err := m.saveSetting(rctx, m.db, "console", st); err != nil {
		return err
	}
	c.audit("settings.update", "settings", "console", "Console settings", "Public address: "+want)
	out["state"], out["publicUrl"] = "saved", want
	return c.ok(out)
}

func (m *Manager) addressTestRoutes() {
	m.route("POST", "/console-access/test", roleAdmin, "Settings", "Test a published name of this console: DNS, certificate, HTTPS and sign-in page", func(c *ctx) error {
		var in struct{ Name string }
		if err := c.bind(&in); err != nil {
			return err
		}
		rctx := c.r.Context()
		host, d, err := m.publishedName(rctx, in.Name)
		if err != nil {
			return err
		}
		if !m.testing.TryLock() {
			return errConflict("A test is already running. Try again in a moment.")
		}
		defer m.testing.Unlock()
		lines, err := m.testAddress(rctx, host, c.r.Host, d)
		if err != nil {
			return err
		}
		// The name and an unknown issuer are advice: they do not say that the address does not work.
		works := !slices.ContainsFunc(lines[2:], func(l testLine) bool { return l.State != testOK })
		return c.ok(map[string]any{"name": host, "url": "https://" + host + m.httpsPort(), "works": works, "lines": lines})
	})
	m.route("PUT", "/console-access/public-address", roleAdmin, "Settings", "Make a published name of this console its public address", func(c *ctx) error {
		var in struct {
			Name    string
			Replace bool
		}
		if err := c.bind(&in); err != nil {
			return err
		}
		return c.setPublicAddress(in.Name, in.Replace)
	})
}

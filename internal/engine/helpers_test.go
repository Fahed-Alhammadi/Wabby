package engine

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/config"
)

// testCA issues certificates for tests.
type testCA struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	pem  string
}

func newTestCA(t testing.TB) *testCA {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Wabby Test CA"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour), IsCA: true,
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(der)
	return &testCA{cert: cert, key: key, pem: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))}
}

func (ca *testCA) issue(t testing.TB, id string, notAfter time.Time, names ...string) config.Certificate {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	serial, _ := rand.Int(rand.Reader, big.NewInt(1<<62))
	tmpl := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: names[0]}, DNSNames: names,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: notAfter,
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}}
	for _, n := range names {
		if ip := net.ParseIP(n); ip != nil {
			tmpl.IPAddresses = append(tmpl.IPAddresses, ip)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca.cert, &key.PublicKey, ca.key)
	if err != nil {
		t.Fatal(err)
	}
	kb, _ := x509.MarshalECPrivateKey(key)
	return config.Certificate{ID: id, Domains: names,
		CertPEM: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		KeyPEM:  string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}))}
}

func (ca *testCA) pool() *x509.CertPool {
	p := x509.NewCertPool()
	p.AddCert(ca.cert)
	return p
}

type testEngine struct {
	*Engine
	t     testing.TB
	dir   string
	sites string
	ca    *testCA
}

// shortTempDir returns a temp folder with a short path: Unix socket paths are limited to about
// 100 characters and the default test temp folder on macOS is longer than that.
func shortTempDir(t testing.TB) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "wabby-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func newTestEngine(t testing.TB) *testEngine {
	t.Helper()
	dir := shortTempDir(t)
	return startTestEngine(t, dir)
}

func startTestEngine(t testing.TB, dir string) *testEngine {
	t.Helper()
	sites := filepath.Join(dir, "sites")
	os.MkdirAll(sites, 0o755)
	e, err := New(Options{HTTPAddr: "127.0.0.1:0", HTTPSAddr: "127.0.0.1:0", StateDir: filepath.Join(dir, "state"),
		LogDir: filepath.Join(dir, "logs"), ControlSocket: filepath.Join(dir, "ctl", "control.sock"),
		SiteRoots: []string{sites}, CacheDir: filepath.Join(dir, "cache"), Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Start(); err != nil {
		t.Fatal(err)
	}
	te := &testEngine{Engine: e, t: t, dir: dir, sites: sites}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		e.Shutdown(ctx)
	})
	return te
}

func (te *testEngine) writeFile(rel, content string) string {
	te.t.Helper()
	p := filepath.Join(te.sites, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		te.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		te.t.Fatal(err)
	}
	return p
}

func (te *testEngine) apply(snap *config.Snapshot) {
	te.t.Helper()
	if _, err := te.Apply(snap, ""); err != nil {
		te.t.Fatalf("apply: %v", err)
	}
}

// client returns an HTTP client whose every connection goes to the engine, whatever host the
// URL names, like a DNS record pointing at it.
func (te *testEngine) client() *http.Client {
	var roots *x509.CertPool
	if te.ca != nil {
		roots = te.ca.pool()
	}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			target := te.Addr("http")
			if strings.HasSuffix(addr, ":443") {
				target = te.Addr("https")
			}
			var d net.Dialer
			return d.DialContext(ctx, network, target)
		},
		TLSClientConfig:    &tls.Config{RootCAs: roots},
		ForceAttemptHTTP2:  true,
		DisableCompression: true,
	}
	te.t.Cleanup(tr.CloseIdleConnections)
	return &http.Client{Transport: tr, Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func (te *testEngine) get(url string, hdr ...string) (*http.Response, string) {
	te.t.Helper()
	return te.do(http.MethodGet, url, nil, hdr...)
}

func (te *testEngine) do(method, url string, body io.Reader, hdr ...string) (*http.Response, string) {
	te.t.Helper()
	req, err := http.NewRequest(method, url, body)
	if err != nil {
		te.t.Fatal(err)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		if strings.EqualFold(hdr[i], "Host") {
			req.Host = hdr[i+1]
		} else {
			req.Header.Add(hdr[i], hdr[i+1])
		}
	}
	resp, err := te.client().Do(req)
	if err != nil {
		te.t.Fatalf("%s %s: %v", method, url, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

// rawRequest sends bytes as they are and returns the response, for requests a normal client
// would refuse to send.
func (te *testEngine) rawRequest(raw string) string {
	te.t.Helper()
	c, err := net.DialTimeout("tcp", te.Addr("http"), 2*time.Second)
	if err != nil {
		te.t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(3 * time.Second))
	io.WriteString(c, raw)
	b, _ := io.ReadAll(c)
	return string(b)
}

func snapshot(rev string, sites []config.Site, pools ...config.Pool) *config.Snapshot {
	s := config.Empty()
	s.Revision = rev
	s.Sites = sites
	if pools != nil {
		s.Pools = pools
	}
	return s
}

func staticRoute(id, path, root string) config.Route {
	return config.Route{ID: id, Match: config.Match{Path: path, PathType: config.PathPrefix},
		Action: config.Action{Type: config.ActionStatic, Static: &config.StaticAction{Root: root}}}
}

func proxyRoute(id, path, pool string) config.Route {
	return config.Route{ID: id, Match: config.Match{Path: path, PathType: config.PathPrefix},
		Action: config.Action{Type: config.ActionProxy, Proxy: &config.ProxyAction{PoolID: pool}}}
}

func pool(id string, urls ...string) config.Pool {
	p := config.Pool{ID: id, Name: id, Strategy: "round_robin"}
	for i, u := range urls {
		p.Upstreams = append(p.Upstreams, config.Upstream{ID: fmt.Sprintf("u%d", i+1), URL: u})
	}
	return p
}

func site(id string, domains []string, routes ...config.Route) config.Site {
	return config.Site{ID: id, Name: id, Domains: domains, Routes: routes, AccessLog: true}
}

func waitFor(t testing.TB, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func prefixTrust(ps []netip.Prefix) func(netip.Addr) bool {
	return func(a netip.Addr) bool { return inPrefixes(a, ps) }
}

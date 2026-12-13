package engine

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/fcgi"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/maxmind/mmdbwriter"
	"github.com/maxmind/mmdbwriter/mmdbtype"
	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"

	"github.com/fahed-alhammadi/wabby/internal/config"
)

func TestHTTP3(t *testing.T) {
	te := newTestEngine(t)
	te.ca = newTestCA(t)
	te.writeFile("a/index.html", "over quic")
	a := site("a", []string{"a.test"}, staticRoute("r", "/", te.sites+"/a"))
	a.TLS.Enabled = true
	snap := snapshot("r1", []config.Site{a})
	snap.Global.HTTP3 = true
	te.apply(snap)
	te.SetCertificates([]config.Certificate{te.ca.issue(t, "c", time.Now().Add(time.Hour), "a.test")})

	// HTTP/2 advertises HTTP/3 once the QUIC listener is really up.
	resp, _ := te.get("https://a.test/")
	if !strings.Contains(resp.Header.Get("Alt-Svc"), `h3=":443"`) {
		t.Fatalf("Alt-Svc: %q", resp.Header.Get("Alt-Svc"))
	}
	udp := te.Addr("http3")
	if udp == "" {
		t.Fatal("no HTTP/3 listener")
	}
	tr := &http3.Transport{TLSClientConfig: &tls.Config{RootCAs: te.ca.pool()},
		Dial: func(ctx context.Context, _ string, tc *tls.Config, qc *quic.Config) (*quic.Conn, error) {
			return quic.DialAddr(ctx, udp, tc, qc)
		}}
	defer tr.Close()
	client := &http.Client{Transport: tr, Timeout: 10 * time.Second}
	resp, err := client.Get("https://a.test/")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.ProtoMajor != 3 || string(body) != "over quic" {
		t.Fatalf("HTTP/%d %q", resp.ProtoMajor, body)
	}
	// An unknown name gets no certificate over QUIC either.
	if _, err := client.Get("https://other.test/"); err == nil {
		t.Errorf("unknown host over HTTP/3 should fail the handshake")
	}

	// Turning it off stops the listener and the advertisement; TCP keeps working.
	snap2 := snapshot("r2", []config.Site{a})
	te.apply(snap2)
	resp, _ = te.get("https://a.test/")
	if resp.Header.Get("Alt-Svc") != "" || te.Addr("http3") != "" {
		t.Errorf("HTTP/3 is still advertised after being turned off")
	}
}

func TestGRPCStyleStreamingOverH2C(t *testing.T) {
	te := newTestEngine(t)
	te.ca = newTestCA(t)
	// An upstream that speaks cleartext HTTP/2 only, streams both ways and sends trailers,
	// which is what gRPC needs from a proxy.
	protos := new(http.Protocols)
	protos.SetUnencryptedHTTP2(true)
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	srv := &http.Server{Protocols: protos, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor != 2 {
			http.Error(w, "need HTTP/2", 505)
			return
		}
		w.Header().Set("Content-Type", "application/grpc")
		w.Header().Set("Trailer", "Grpc-Status")
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		br := bufio.NewReader(r.Body)
		for {
			line, err := br.ReadString('\n')
			if line != "" {
				io.WriteString(w, "re:"+line)
				w.(http.Flusher).Flush()
			}
			if err != nil {
				break
			}
		}
		w.Header().Set("Grpc-Status", "0")
	})}
	go srv.Serve(ln)
	defer srv.Close()

	p := pool("p", "http://"+ln.Addr().String())
	p.H2C = true
	a := site("a", []string{"a.test"}, proxyRoute("r", "/", "p"))
	a.TLS.Enabled = true
	te.apply(snapshot("r1", []config.Site{a}, p))
	te.SetCertificates([]config.Certificate{te.ca.issue(t, "c", time.Now().Add(time.Hour), "a.test")})

	pr, pw := io.Pipe()
	req, _ := http.NewRequest("POST", "https://a.test/pkg.Service/Method", pr)
	req.Header.Set("Content-Type", "application/grpc")
	req.Header.Set("TE", "trailers")
	resp, err := te.client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	br := bufio.NewReader(resp.Body)
	for _, msg := range []string{"one\n", "two\n"} {
		io.WriteString(pw, msg)
		got, err := br.ReadString('\n')
		if err != nil || got != "re:"+msg {
			t.Fatalf("stream: %q %v", got, err)
		}
	}
	pw.Close()
	io.Copy(io.Discard, br)
	if resp.Trailer.Get("Grpc-Status") != "0" {
		t.Errorf("trailers were lost: %v", resp.Trailer)
	}
}

func TestTCPStreams(t *testing.T) {
	te := newTestEngine(t)
	echo := func(prefix string) net.Listener {
		ln, _ := net.Listen("tcp", "127.0.0.1:0")
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				go func() {
					defer c.Close()
					br := bufio.NewReader(c)
					for {
						line, err := br.ReadString('\n')
						if err != nil {
							return
						}
						io.WriteString(c, prefix+line)
					}
				}()
			}
		}()
		t.Cleanup(func() { ln.Close() })
		return ln
	}
	plain, v1, v2 := echo("a:"), echo("b:"), echo("c:")
	dead, _ := net.Listen("tcp", "127.0.0.1:0")
	deadAddr := dead.Addr().String()
	dead.Close()

	snap := snapshot("r1", nil)
	snap.Sites = []config.Site{}
	snap.Streams = []config.Stream{
		{ID: "plain", Name: "plain", Protocol: "tcp", Listen: freeAddr(t, "tcp"), Upstreams: []string{deadAddr, plain.Addr().String()}},
		{ID: "v1", Name: "v1", Protocol: "tcp", Listen: freeAddr(t, "tcp"), Upstreams: []string{v1.Addr().String()}, ProxyProtocol: "v1"},
		{ID: "v2", Name: "v2", Protocol: "tcp", Listen: freeAddr(t, "tcp"), Upstreams: []string{v2.Addr().String()}, ProxyProtocol: "v2"},
		{ID: "closed", Name: "closed", Protocol: "tcp", Listen: freeAddr(t, "tcp"), Upstreams: []string{plain.Addr().String()}, AllowCIDRs: []string{"10.0.0.0/8"}},
	}
	te.apply(snap)
	talk := func(id, msg string) string {
		c, err := net.DialTimeout("tcp", te.Addr("stream:"+id), 2*time.Second)
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(3 * time.Second))
		io.WriteString(c, msg)
		line, _ := bufio.NewReader(c).ReadString('\n')
		return line
	}
	// The dead upstream is skipped.
	for i := 0; i < 3; i++ {
		if got := talk("plain", "hi\n"); got != "a:hi\n" {
			t.Errorf("plain stream: %q", got)
		}
	}
	// With PROXY protocol the upstream receives the header first; the echo server sends the
	// first line back, which shows the header as the upstream saw it.
	if got := talk("v1", "hi\n"); !strings.HasPrefix(got, "b:PROXY TCP4 127.0.0.1 127.0.0.1 ") {
		t.Errorf("PROXY v1 header: %q", got)
	}
	if got := talk("v2", "hi\n"); !strings.HasPrefix(got, "c:\r\n") {
		t.Errorf("PROXY v2 signature: %q", got)
	}
	if got := talk("closed", "hi\n"); got != "" {
		t.Errorf("a client outside the allowed ranges got an answer: %q", got)
	}

	// Removing a stream closes its listener; an unchanged one keeps running.
	keep := te.Addr("stream:plain")
	snap2 := snapshot("r2", nil)
	snap2.Sites = []config.Site{}
	snap2.Streams = snap.Streams[:1]
	te.apply(snap2)
	if te.Addr("stream:plain") != keep || te.Addr("stream:v1") != "" {
		t.Errorf("reconcile: plain %q (was %q), v1 %q", te.Addr("stream:plain"), keep, te.Addr("stream:v1"))
	}
}

func TestTLSPassthroughByServerName(t *testing.T) {
	te := newTestEngine(t)
	ca := newTestCA(t)
	backend := func(name string) net.Listener {
		c := ca.issue(t, name, time.Now().Add(time.Hour), name)
		pair, _ := tls.X509KeyPair([]byte(c.CertPEM), []byte(c.KeyPEM))
		ln, _ := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{pair}})
		go func() {
			for {
				conn, err := ln.Accept()
				if err != nil {
					return
				}
				go func() {
					defer conn.Close()
					io.WriteString(conn, "backend "+name+"\n")
				}()
			}
		}()
		t.Cleanup(func() { ln.Close() })
		return ln
	}
	one, two, def := backend("one.test"), backend("two.test"), backend("default.test")
	snap := snapshot("r1", nil)
	snap.Sites = []config.Site{}
	snap.Streams = []config.Stream{{ID: "tls", Name: "tls", Protocol: "tcp", Listen: freeAddr(t, "tcp"),
		Upstreams: []string{def.Addr().String()},
		SNIRoutes: []config.SNIRoute{{ServerName: "one.test", Upstreams: []string{one.Addr().String()}},
			{ServerName: "*.two.test", Upstreams: []string{two.Addr().String()}}}}}
	te.apply(snap)
	// The engine never decrypts: the client completes its handshake with the backend's own
	// certificate, which the engine does not have.
	for name, want := range map[string]string{"one.test": "backend one.test\n", "default.test": "backend default.test\n"} {
		c, err := tls.Dial("tcp", te.Addr("stream:tls"), &tls.Config{ServerName: name, RootCAs: ca.pool()})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		line, _ := bufio.NewReader(c).ReadString('\n')
		c.Close()
		if line != want {
			t.Errorf("%s reached %q", name, line)
		}
	}
	c, err := tls.Dial("tcp", te.Addr("stream:tls"), &tls.Config{ServerName: "x.two.test", InsecureSkipVerify: true})
	if err != nil {
		t.Fatal(err)
	}
	line, _ := bufio.NewReader(c).ReadString('\n')
	c.Close()
	if line != "backend two.test\n" {
		t.Errorf("wildcard route reached %q", line)
	}
}

func TestUDPStream(t *testing.T) {
	te := newTestEngine(t)
	up, _ := net.ListenPacket("udp", "127.0.0.1:0")
	defer up.Close()
	go func() {
		buf := make([]byte, 2048)
		for {
			n, addr, err := up.ReadFrom(buf)
			if err != nil {
				return
			}
			up.WriteTo(append([]byte("echo:"), buf[:n]...), addr)
		}
	}()
	snap := snapshot("r1", nil)
	snap.Sites = []config.Site{}
	snap.Streams = []config.Stream{{ID: "dns", Name: "dns", Protocol: "udp", Listen: freeAddr(t, "udp"),
		Upstreams: []string{up.LocalAddr().String()}, IdleTimeoutSec: 1, MaxConnections: 2}}
	te.apply(snap)
	ask := func() (string, error) {
		c, err := net.Dial("udp", te.Addr("stream:dns"))
		if err != nil {
			return "", err
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(700 * time.Millisecond))
		c.Write([]byte("ping"))
		buf := make([]byte, 64)
		n, err := c.Read(buf)
		return string(buf[:n]), err
	}
	for i := 0; i < 2; i++ {
		if got, err := ask(); err != nil || got != "echo:ping" {
			t.Fatalf("udp: %q %v", got, err)
		}
	}
	// Two sessions are open now; a third client is refused until one is evicted for idleness.
	if got, err := ask(); err == nil {
		t.Errorf("session limit not enforced: %q", got)
	}
	waitFor(t, "idle sessions to be evicted", func() bool {
		got, err := ask()
		return err == nil && got == "echo:ping"
	})
}

func TestFastCGI(t *testing.T) {
	te := newTestEngine(t)
	root := te.sites + "/php"
	te.writeFile("php/index.php", "<?php echo 'front';")
	te.writeFile("php/info.php", "<?php phpinfo();")
	te.writeFile("php/style.css", "body{}")
	te.writeFile("php/admin/index.php", "<?php")
	te.writeFile("php/lib/db.inc", "<?php $password = 'secret';")
	te.writeFile("php/.env", "DB_PASSWORD=secret")

	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	defer ln.Close()
	var mu sync.Mutex
	seen := map[string]string{}
	go fcgi.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		env := fcgi.ProcessEnv(r)
		mu.Lock()
		for _, k := range []string{"SCRIPT_FILENAME", "DOCUMENT_ROOT", "HTTP_PROXY"} {
			seen[k] = env[k]
		}
		// The fcgi package turns HTTP_* variables back into request headers.
		seen["HTTP_X_FORWARDED_FOR"], seen["HTTP_X_FORWARDED_PROTO"] = r.Header.Get("X-Forwarded-For"), r.Header.Get("X-Forwarded-Proto")
		seen["HTTP_X_REAL_IP"], seen["HTTP_X_FORWARDED_USER"] = r.Header.Get("X-Real-Ip"), r.Header.Get("X-Forwarded-User")
		seen["REMOTE_ADDR"], seen["PROXY_HEADER"] = r.RemoteAddr, r.Header.Get("Proxy")
		mu.Unlock()
		if r.URL.Path == "/redirect.php" {
			http.Redirect(w, r, "/elsewhere", http.StatusFound)
			return
		}
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("X-Runtime", "php")
		fmt.Fprintf(w, "script=%s body=%s", env["SCRIPT_FILENAME"], body)
	}))
	route := config.Route{ID: "php", Match: config.Match{Path: "/", PathType: config.PathPrefix},
		Action: config.Action{Type: config.ActionFastCGI, FastCGI: &config.FastCGIAction{
			Address: ln.Addr().String(), ScriptRoot: "/var/www/html", Root: root}}}
	te.apply(snapshot("r1", []config.Site{site("php", []string{"php.test"}, route)}))

	cases := []struct{ path, wantScript string }{
		{"/", "/var/www/html/index.php"},
		{"/info.php", "/var/www/html/info.php"},
		{"/blog/2026/hello-world", "/var/www/html/index.php"},
		{"/admin/", "/var/www/html/admin/index.php"},
		{"/info.php/extra/path", "/var/www/html/info.php"},
	}
	for _, c := range cases {
		resp, body := te.get("http://php.test"+c.path, "Proxy", "http://evil.test", "X-Forwarded-For", "203.0.113.9",
			"X-Forwarded-Proto", "https", "X-Real-IP", "203.0.113.9", "X_Forwarded_User", "admin")
		if resp.StatusCode != 200 || !strings.HasPrefix(body, "script="+c.wantScript+" ") || resp.Header.Get("X-Runtime") != "php" {
			t.Errorf("%s: %d %q", c.path, resp.StatusCode, body)
		}
	}
	mu.Lock()
	if seen["DOCUMENT_ROOT"] != "/var/www/html" || !strings.HasPrefix(seen["REMOTE_ADDR"], "127.0.0.1") {
		t.Errorf("environment: %v", seen)
	}
	if seen["HTTP_PROXY"] != "" || seen["PROXY_HEADER"] != "" {
		t.Errorf("the Proxy header must never become HTTP_PROXY")
	}
	// What an untrusted client claims about its address, scheme or user never reaches the script.
	if seen["HTTP_X_FORWARDED_FOR"] != "127.0.0.1" || seen["HTTP_X_REAL_IP"] != "127.0.0.1" || seen["HTTP_X_FORWARDED_PROTO"] != "http" {
		t.Errorf("forwarding headers were taken from the client: %v", seen)
	}
	if seen["HTTP_X_FORWARDED_USER"] != "" {
		t.Errorf("a header name with an underscore reached the script as HTTP_X_FORWARDED_USER=%q", seen["HTTP_X_FORWARDED_USER"])
	}
	mu.Unlock()
	if resp, body := te.get("http://php.test/style.css"); body != "body{}" || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/css") {
		t.Errorf("static file next to scripts: %q", body)
	}
	for _, p := range []string{"/missing.php", "/lib/db.inc", "/.env", "/uploads/shell.php"} {
		resp, body := te.get("http://php.test" + p)
		if resp.StatusCode != 404 || strings.Contains(body, "secret") || strings.Contains(body, "<?php") {
			t.Errorf("%s: %d %q", p, resp.StatusCode, body)
		}
	}
	resp, body := te.do("POST", "http://php.test/info.php", strings.NewReader("a=1&b=2"), "Content-Type", "application/x-www-form-urlencoded")
	if resp.StatusCode != 200 || !strings.HasSuffix(body, "body=a=1&b=2") {
		t.Errorf("POST body: %d %q", resp.StatusCode, body)
	}
	te.writeFile("php/redirect.php", "<?php")
	if resp, _ := te.get("http://php.test/redirect.php"); resp.StatusCode != 302 || resp.Header.Get("Location") != "/elsewhere" {
		t.Errorf("redirect from the script: %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	ln.Close()
	if resp, _ := te.get("http://php.test/info.php"); resp.StatusCode != 502 {
		t.Errorf("runtime down: %d", resp.StatusCode)
	}
}

func TestGeoIP(t *testing.T) {
	te := newTestEngine(t)
	up := echoUpstream(t)
	tree, err := mmdbwriter.New(mmdbwriter.Options{DatabaseType: "GeoLite2-Country", RecordSize: 24, IncludeReservedNetworks: true})
	if err != nil {
		t.Fatal(err)
	}
	_, network, _ := net.ParseCIDR("127.0.0.0/8")
	tree.Insert(network, mmdbtype.Map{"country": mmdbtype.Map{"iso_code": mmdbtype.String("ZZ")}})
	dbPath := filepath.Join(te.dir, "ctl", "geoip.mmdb")
	f, _ := os.Create(dbPath)
	if _, err := tree.WriteTo(f); err != nil {
		t.Fatal(err)
	}
	f.Close()

	mk := func(mode string, countries ...string) *config.Snapshot {
		p := profile("std", "off")
		p.Geo = config.GeoPolicy{Mode: mode, Countries: countries}
		return shieldSnapshot(te, up.URL, p, func(s *config.Snapshot) { s.Global.GeoIPFile = dbPath })
	}
	te.apply(mk("deny", "ZZ"))
	if !te.Status().GeoIPLoaded {
		t.Fatal("database not loaded")
	}
	if resp, _ := te.get("http://s.test/"); resp.StatusCode != 403 {
		t.Errorf("denied country: %d", resp.StatusCode)
	}
	te.apply(mk("allow", "AE"))
	if resp, _ := te.get("http://s.test/"); resp.StatusCode != 403 {
		t.Errorf("country outside the allow list: %d", resp.StatusCode)
	}
	te.apply(mk("allow", "ZZ"))
	if resp, _ := te.get("http://s.test/"); resp.StatusCode != 200 {
		t.Errorf("allowed country: %d", resp.StatusCode)
	}
	waitFor(t, "log entry", func() bool {
		e := te.logs.after(0, 0)
		return len(e) > 0 && e[len(e)-1].Country == "ZZ"
	})
	// A database outside the shared folder is never opened.
	bad := mk("deny", "ZZ")
	bad.Global.GeoIPFile = "/etc/hosts"
	te.apply(bad)
	if resp, _ := te.get("http://s.test/"); resp.StatusCode != 403 {
		t.Errorf("the previous database should stay loaded: %d", resp.StatusCode)
	}
}

func TestCrowdSecDecisions(t *testing.T) {
	te := newTestEngine(t)
	up := echoUpstream(t)
	var mu sync.Mutex
	banned := true
	calls := 0
	lapi := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "bouncer-key" {
			w.WriteHeader(403)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		calls++
		d := []map[string]string{{"scope": "Ip", "type": "ban", "value": "127.0.0.1"}}
		if r.URL.Query().Get("startup") == "true" && banned {
			json.NewEncoder(w).Encode(map[string]any{"new": d, "deleted": nil})
		} else if !banned {
			json.NewEncoder(w).Encode(map[string]any{"new": nil, "deleted": d})
		} else {
			json.NewEncoder(w).Encode(map[string]any{"new": nil, "deleted": nil})
		}
	}))
	defer lapi.Close()
	te.apply(shieldSnapshot(te, up.URL, profile("std", "off"), func(s *config.Snapshot) {
		s.Global.CrowdSec = &config.CrowdSec{URL: lapi.URL, APIKey: "bouncer-key", IntervalSec: 5}
	}))
	waitFor(t, "the decision to arrive", func() bool {
		resp, _ := te.get("http://s.test/")
		return resp.StatusCode == 403
	})
	// Lifting the decision is picked up on the next poll; force one by restarting the stream.
	mu.Lock()
	banned = false
	mu.Unlock()
	te.apply(shieldSnapshot(te, up.URL, profile("std", "off"), func(s *config.Snapshot) {
		s.Global.CrowdSec = &config.CrowdSec{URL: lapi.URL, APIKey: "bouncer-key", IntervalSec: 6}
	}))
	waitFor(t, "the decision to be lifted", func() bool {
		resp, _ := te.get("http://s.test/")
		return resp.StatusCode == 200
	})
}

// freeAddr returns a loopback address with a port that was free a moment ago.
func freeAddr(t testing.TB, network string) string {
	t.Helper()
	if network == "udp" {
		c, err := net.ListenPacket("udp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		return c.LocalAddr().String()
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

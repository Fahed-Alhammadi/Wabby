package engine

import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"net/textproto"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"

	"github.com/fahed-alhammadi/wabby/internal/config"
)

// passiveEngine serves app.test from the app, which is paused after three failures in a row.
func passiveEngine(t *testing.T, appURL string, change ...func(*config.Pool, *config.Route)) *testEngine {
	t.Helper()
	te := newTestEngine(t)
	p := pool("app", appURL)
	p.NoCheck = true
	p.Passive = &config.Passive{MaxFails: 3, CooldownSec: 30}
	rt := proxyRoute("r", "/", "app")
	rt.MaxBodyBytes = 100_000
	for _, f := range change {
		f(&p, &rt)
	}
	s := site("s", []string{"app.test"}, rt)
	s.TLS.Enabled = true
	snap := snapshot("r1", []config.Site{s}, p)
	snap.Global.HTTP3 = true
	te.apply(snap)
	te.ca = newTestCA(t)
	te.SetCertificates([]config.Certificate{te.ca.issue(t, "c", time.Now().Add(time.Hour), "app.test")})
	return te
}

// upstreamState returns how the only upstream stands after the requests of a test.
func upstreamState(te *testEngine) *upstreamRT {
	for _, p := range te.rt.Load().pools {
		return p.ups[0]
	}
	te.t.Fatal("no pool")
	return nil
}

// A visitor must not be able to have a healthy app paused for everybody else.
func TestVisitorsCannotPauseAnApp(t *testing.T) {
	arrived := make(chan struct{}, 10)
	app := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/slow":
			arrived <- struct{}{}
			select {
			case <-r.Context().Done():
			case <-time.After(3 * time.Second):
			}
			return
		case "/impatient": // drops a visitor who takes too long to send the request
			c, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				time.Sleep(50 * time.Millisecond)
				c.Close()
			}
			return
		}
		if _, err := io.Copy(io.Discard, r.Body); err == nil {
			io.WriteString(w, "ok")
		}
	}))
	app.Start()
	defer app.Close()

	// raw sends bytes as they are and waits for the answer, or only for the connection to end.
	raw := func(req string, hold time.Duration) func(*testing.T, *testEngine) {
		return func(t *testing.T, te *testEngine) {
			c, err := net.DialTimeout("tcp", te.Addr("http"), 2*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			io.WriteString(c, req)
			if hold > 0 {
				c.SetReadDeadline(time.Now().Add(hold))
			} else {
				c.(*net.TCPConn).CloseWrite()
				c.SetReadDeadline(time.Now().Add(2 * time.Second))
			}
			io.Copy(io.Discard, c)
		}
	}
	const chunked = " HTTP/1.1\r\nHost: app.test\r\nTransfer-Encoding: chunked\r\n\r\n"

	for name, visit := range map[string]func(*testing.T, *testEngine){
		"hangs up while the app works": func(t *testing.T, te *testEngine) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://app.test/slow", nil)
			cl, done := te.client(), make(chan struct{})
			go func() {
				defer close(done)
				if resp, err := cl.Do(req); err == nil {
					resp.Body.Close()
				}
			}()
			select {
			case <-arrived:
			case <-time.After(3 * time.Second):
				t.Error("the request did not reach the app")
			}
			cancel()
			<-done
		},
		"sends more than the limit": func(t *testing.T, te *testEngine) {
			body := io.MultiReader(strings.NewReader(strings.Repeat("x", 200_000))) // hides the length
			if resp, _ := te.do(http.MethodPost, "http://app.test/", body); resp.StatusCode != http.StatusRequestEntityTooLarge {
				t.Errorf("got %d, want 413", resp.StatusCode)
			}
		},
		"sends a broken body":        raw("POST /"+chunked+"5\r\nhello\r\nnot a length\r\n", time.Second),
		"stops in the middle":        raw("POST / HTTP/1.1\r\nHost: app.test\r\nContent-Length: 5000\r\n\r\nhello", 0),
		"uploads too slowly":         raw("POST /impatient"+chunked+"5\r\nhello\r\n", 300*time.Millisecond),
		"asks for a broken protocol": raw("GET / HTTP/1.1\r\nHost: app.test\r\nConnection: Upgrade\r\nUpgrade: \x80\r\n\r\n", 300*time.Millisecond),
	} {
		t.Run(name, func(t *testing.T) {
			te := passiveEngine(t, app.URL)
			for range 4 {
				visit(t, te)
			}
			u := upstreamState(te)
			waitFor(t, "the requests to end", func() bool { return u.state.active.Load() == 0 && u.state.requests.Load() >= 4 })
			if n := u.state.failures.Load(); n != 0 {
				t.Errorf("%d requests count as failures of the app", n)
			}
			if resp, _ := te.get("http://app.test/"); resp.StatusCode != http.StatusOK {
				t.Errorf("the next visitor gets %d", resp.StatusCode)
			}
		})
	}
}

// Go refuses some requests itself, before it sends them, and an app may close a connection for good
// reasons. Neither is a failure of the app.
func TestRefusedRequestsAreNotFailures(t *testing.T) {
	h2c := func(p *config.Pool, _ *config.Route) { p.H2C = true }
	https := func(p *config.Pool, _ *config.Route) { p.TLS = &config.UpstreamTLS{InsecureSkipVerify: true} }
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		io.WriteString(w, "ok")
	})
	start := func(t *testing.T, kind string, set func(*http.Server)) string {
		app := httptest.NewUnstartedServer(ok)
		if set != nil {
			set(app.Config)
		}
		if kind == "https" {
			app.EnableHTTP2 = true
			app.StartTLS()
		} else {
			protos := new(http.Protocols)
			protos.SetHTTP1(true)
			protos.SetUnencryptedHTTP2(true)
			app.Config.Protocols = protos
			app.Start()
		}
		t.Cleanup(app.Close)
		return app.URL
	}
	check := func(t *testing.T, te *testEngine) {
		t.Helper()
		if n := upstreamState(te).state.failures.Load(); n != 0 {
			t.Errorf("%d requests count as failures of the app", n)
		}
		if resp, _ := te.get("http://app.test/"); resp.StatusCode != http.StatusOK {
			t.Errorf("the next visitor gets %d", resp.StatusCode)
		}
	}
	for kind, opt := range map[string]func(*config.Pool, *config.Route){"h2c": h2c, "https": https} {
		for _, proto := range []string{"foo", "h2c", "websocket"} {
			t.Run(kind+" upgrade to "+proto, func(t *testing.T) {
				te := passiveEngine(t, start(t, kind, nil), opt)
				for range 4 {
					te.rawRequest("GET / HTTP/1.1\r\nHost: app.test\r\nConnection: Upgrade, close\r\nUpgrade: " + proto + "\r\n\r\n")
				}
				check(t, te)
			})
		}
		t.Run(kind+" large headers", func(t *testing.T) {
			te := passiveEngine(t, start(t, kind, func(s *http.Server) { s.MaxHeaderBytes = 16 << 10 }), opt)
			for range 4 {
				te.get("http://app.test/", "X-Big", strings.Repeat("x", 30<<10))
			}
			check(t, te)
		})
	}
	t.Run("upload that ends late", func(t *testing.T) {
		te := passiveEngine(t, start(t, "http", func(s *http.Server) { s.WriteTimeout = 200 * time.Millisecond }))
		for range 4 {
			c, err := net.Dial("tcp", te.Addr("http"))
			if err != nil {
				t.Fatal(err)
			}
			io.WriteString(c, "POST / HTTP/1.1\r\nHost: app.test\r\nConnection: close\r\nContent-Length: 2\r\n\r\nx")
			time.Sleep(700 * time.Millisecond)
			io.WriteString(c, "x")
			c.SetReadDeadline(time.Now().Add(2 * time.Second))
			io.Copy(io.Discard, c)
			c.Close()
		}
		check(t, te)
	})
	t.Run("connection the app was closing", func(t *testing.T) {
		te := passiveEngine(t, start(t, "http", func(s *http.Server) { s.IdleTimeout = 20 * time.Millisecond }))
		cl := te.client()
		for range 150 {
			resp, err := cl.Post("http://app.test/", "text/plain", strings.NewReader("hello"))
			if err != nil {
				t.Fatal(err)
			}
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			time.Sleep(20 * time.Millisecond)
		}
		check(t, te)
	})
	t.Run("upload refused before its end", func(t *testing.T) {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		go func() { // reads the headers of an upload, says no and closes; anything else is answered
			for {
				c, err := l.Accept()
				if err != nil {
					return
				}
				go func() {
					defer c.Close()
					if req, err := http.ReadRequest(bufio.NewReaderSize(c, 512)); err == nil && req.Method == http.MethodPost {
						io.WriteString(c, "HTTP/1.1 413 Too Large\r\nConnection: close\r\nContent-Length: 0\r\n\r\n")
					} else {
						io.WriteString(c, "HTTP/1.1 200 OK\r\nConnection: close\r\nContent-Length: 0\r\n\r\n")
					}
				}()
			}
		}()
		te := passiveEngine(t, "http://"+l.Addr().String())
		for range 300 {
			te.do(http.MethodPost, "http://app.test/", strings.NewReader(strings.Repeat("x", 60_000)))
		}
		check(t, te)
	})
	// A Go app works on a limited number of requests of one HTTP/2 connection at a time, and cancelled
	// ones still count. The next ones wait, longer than the limit, although each is fast enough.
	for kind, opt := range map[string]func(*config.Pool, *config.Route){"h2c": h2c, "https": https} {
		t.Run(kind+" cancelled requests", func(t *testing.T) {
			const streams = 10
			working := make(chan struct{}, 100)
			url := start(t, kind, func(s *http.Server) {
				s.HTTP2 = &http.HTTP2Config{MaxConcurrentStreams: streams}
				s.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path == "/work" {
						working <- struct{}{}
						time.Sleep(800 * time.Millisecond)
					}
					io.WriteString(w, "ok")
				})
			})
			te := passiveEngine(t, url, opt, func(_ *config.Pool, r *config.Route) { r.Action.Proxy.ResponseHeaderTimeoutSec = 1 })
			te.get("http://app.test/") // the connection to the app that all requests share
			cl := te.client()
			ask := func(ctx context.Context, n int) chan int {
				codes := make(chan int, n)
				for range n {
					go func() {
						req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://app.test/work", nil)
						resp, err := cl.Do(req)
						if err != nil {
							codes <- 0
							return
						}
						resp.Body.Close()
						codes <- resp.StatusCode
					}()
				}
				return codes
			}
			ctx, cancel := context.WithCancel(context.Background())
			gone := ask(ctx, streams)
			for range streams {
				<-working
			}
			cancel()
			for range streams {
				<-gone
			}
			late, codes := 0, ask(context.Background(), 4)
			for range 4 {
				if <-codes == http.StatusGatewayTimeout {
					late++
				}
			}
			t.Logf("%d of 4 answers were late", late)
			check(t, te)
		})
	}
	// These healthy apps close the connection on what they do not want, like many WebSocket apps do.
	drops := func(t *testing.T, unwanted func(*http.Request) bool) string {
		app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if unwanted(r) {
				panic(http.ErrAbortHandler)
			}
			io.WriteString(w, "ok")
		}))
		t.Cleanup(app.Close)
		return app.URL
	}
	t.Run("websocket the app does not want", func(t *testing.T) {
		te := passiveEngine(t, drops(t, func(r *http.Request) bool { return r.Header.Get("Upgrade") != "" }))
		for range 4 {
			te.rawRequest("GET /other HTTP/1.1\r\nHost: app.test\r\nConnection: Upgrade, close\r\nUpgrade: websocket\r\n\r\n")
		}
		check(t, te)
	})
	t.Run("address the app does not want", func(t *testing.T) {
		te := passiveEngine(t, drops(t, func(r *http.Request) bool { return r.URL.Path == "/other" }))
		for range 4 {
			te.get("http://app.test/other")
		}
		check(t, te)
	})
	t.Run("many small pieces and long trailers", func(t *testing.T) {
		te := passiveEngine(t, drops(t, func(r *http.Request) bool { return r.Method == http.MethodPost }))
		var trailers []string
		for i := range 5 {
			trailers = append(trailers, fmt.Sprintf("X%d%s", i, strings.Repeat("x", 9000)))
		}
		for range 50 {
			te.rawRequest("POST / HTTP/1.1\r\nHost: app.test\r\nConnection: close\r\nTransfer-Encoding: chunked\r\nTrailer: " +
				strings.Join(trailers, ", ") + "\r\n\r\n" + strings.Repeat("1\r\nx\r\n", 500) + "0\r\n\r\n")
		}
		check(t, te)
	})
	for _, name := range []string{"Content-Length", "Transfer-Encoding", "Trailer"} { // only HTTP/3 lets these through
		t.Run("trailer "+name, func(t *testing.T) {
			att := &attempt{body: &sentBody{ReadCloser: io.NopCloser(strings.NewReader("hello"))}}
			req := httptest.NewRequest(http.MethodPost, start(t, "http", nil), att.body)
			req.RequestURI, req.ContentLength = "", -1
			req.Trailer = http.Header{name: nil}
			req = req.WithContext(context.WithValue(req.Context(), attemptKey, att))
			if _, err := (appTransport{RoundTripper: &http.Transport{}}).RoundTrip(req); err == nil || att.failed {
				t.Errorf("err %v, failed %v", err, att.failed)
			}
		})
	}
}

// This machine running out of connections is no failure of the app.
func TestOwnShortageIsNotAFailure(t *testing.T) {
	for _, e := range []syscall.Errno{syscall.EMFILE, syscall.EADDRNOTAVAIL, syscall.ECONNREFUSED} {
		att := &attempt{}
		req := httptest.NewRequest(http.MethodGet, "http://app.test/", nil)
		req = req.WithContext(context.WithValue(req.Context(), attemptKey, att))
		tr := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
			return nil, &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", e)}
		}}
		(appTransport{RoundTripper: tr}).RoundTrip(req)
		if want := e == syscall.ECONNREFUSED; att.failed != want {
			t.Errorf("%v: failed %v, want %v", e, att.failed, want)
		}
	}
	// Looking up the app's name can run short too. Go keeps only the text of that error.
	for text, own := range map[string]bool{"dial udp 127.0.0.11:53: socket: too many open files": true, "server misbehaving": false} {
		err := &net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{Err: text, Name: "app", Server: "127.0.0.11:53"}}
		if isOwnShortage(err) != own {
			t.Errorf("%v: own shortage %v, want %v", err, !own, own)
		}
	}
}

// Real failures still pause the app.
func TestAFailingAppIsPaused(t *testing.T) {
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	nobody := "http://" + closed.Addr().String()
	closed.Close()

	badTLS := httptest.NewTLSServer(http.NotFoundHandler()) // its certificate is not trusted
	defer badTLS.Close()

	for _, c := range []struct{ name, url, method string }{
		{"has a wrong certificate", badTLS.URL, http.MethodGet},
		{"has a wrong certificate for an upload", badTLS.URL, http.MethodPost},
		{"cannot be reached", nobody, http.MethodGet},
		{"cannot be reached for an upload", nobody, http.MethodPost},
	} {
		t.Run(c.name, func(t *testing.T) {
			te := passiveEngine(t, c.url)
			var got []int
			for range 4 {
				var body io.Reader
				if c.method == http.MethodPost {
					body = strings.NewReader("hello")
				}
				resp, _ := te.do(c.method, "http://app.test/", body)
				got = append(got, resp.StatusCode)
			}
			if fmt.Sprint(got) != "[502 502 502 503]" {
				t.Errorf("got %v, want a pause after three failures", got)
			}
			if n := upstreamState(te).state.failures.Load(); n != 3 {
				t.Errorf("%d failures counted, want 3", n)
			}
		})
	}
}

// An app may send 103 Early Hints before its answer. They stay in Wabby: passing them on would hold up
// the app's answer for as long as the visitor does not read, and the app would seem to be silent.
func TestEarlyAnswersAreNotPassedOn(t *testing.T) {
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Link", "</a.css>; rel=preload")
		w.WriteHeader(http.StatusEarlyHints)
		io.Copy(io.Discard, r.Body)
		io.WriteString(w, "ok")
	}))
	defer app.Close()
	te := passiveEngine(t, app.URL)
	for _, url := range []string{"http://app.test/", "https://app.test/"} {
		var early []int
		ctx := httptrace.WithClientTrace(context.Background(), &httptrace.ClientTrace{
			Got1xxResponse: func(code int, _ textproto.MIMEHeader) error { early = append(early, code); return nil }})
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader("hello"))
		resp, err := te.client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || string(b) != "ok" || resp.Header.Get("Link") == "" || len(early) != 0 {
			t.Errorf("%s: %d %q, Link %q, early answers %v", url, resp.StatusCode, b, resp.Header.Get("Link"), early)
		}
	}
}

// An app that takes the request and stays silent is paused after the time limit.
func TestASilentAppIsPaused(t *testing.T) {
	listen := func(serve func(net.Conn)) string {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { l.Close() })
		go func() {
			for {
				c, err := l.Accept()
				if err != nil {
					return
				}
				go serve(c)
			}
		}()
		return "http://" + l.Addr().String()
	}
	silent := listen(func(c net.Conn) { io.Copy(io.Discard, c); c.Close() })
	limit := func(_ *config.Pool, r *config.Route) { r.Action.Proxy.ResponseHeaderTimeoutSec = 1 }

	for _, proto := range []string{"HTTP/1.1", "HTTP/2.0", "HTTP/3.0"} {
		for name, body := range map[string]string{"": "", " after an upload": strings.Repeat("x", 50_000)} {
			t.Run(proto+name, func(t *testing.T) {
				t.Parallel()
				te := passiveEngine(t, silent, limit)
				cl, url := te.client(), "https://app.test/"
				switch proto {
				case "HTTP/1.1":
					url = "http://app.test/"
				case "HTTP/3.0":
					tr := &http3.Transport{TLSClientConfig: &tls.Config{RootCAs: te.ca.pool()},
						Dial: func(ctx context.Context, _ string, tc *tls.Config, qc *quic.Config) (*quic.Conn, error) {
							return quic.DialAddr(ctx, te.Addr("http3"), tc, qc)
						}}
					defer tr.Close()
					cl.Transport = tr
				}
				var got []int
				for range 4 {
					req, _ := http.NewRequest(http.MethodGet, url, nil)
					if body != "" {
						req, _ = http.NewRequest(http.MethodPost, url, strings.NewReader(body))
					}
					resp, err := cl.Do(req)
					if err != nil {
						t.Fatal(err)
					}
					io.Copy(io.Discard, resp.Body)
					resp.Body.Close()
					if resp.Proto != proto {
						t.Fatalf("asked over %s", resp.Proto)
					}
					got = append(got, resp.StatusCode)
				}
				if fmt.Sprint(got) != "[504 504 504 503]" {
					t.Errorf("got %v, want a pause after three failures", got)
				}
			})
		}
	}
}

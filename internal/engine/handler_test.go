package engine

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/fcgi"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"

	"github.com/fahed-alhammadi/wabby/internal/config"
	"github.com/fahed-alhammadi/wabby/internal/control"
)

// h3Engine serves app.test over HTTP/1, 2 and 3, from the servers in the pool "app".
func h3Engine(t *testing.T, change func(*config.Snapshot), servers ...string) *testEngine {
	t.Helper()
	te := newTestEngine(t)
	p := pool("app", servers...)
	p.NoCheck = true
	s := site("s", []string{"app.test"}, proxyRoute("r", "/", "app"))
	s.TLS.Enabled = true
	snap := snapshot("r1", []config.Site{s}, p)
	snap.Global.HTTP3 = true
	if change != nil {
		change(snap)
	}
	te.apply(snap)
	te.ca = newTestCA(t)
	te.SetCertificates([]config.Certificate{te.ca.issue(t, "c", time.Now().Add(time.Hour), "app.test")})
	return te
}

func h3Client(te *testEngine) *http.Client {
	tr := &http3.Transport{TLSClientConfig: &tls.Config{RootCAs: te.ca.pool()},
		Dial: func(ctx context.Context, _ string, tc *tls.Config, qc *quic.Config) (*quic.Conn, error) {
			return quic.DialAddr(ctx, te.Addr("http3"), tc, qc)
		}}
	te.t.Cleanup(func() { tr.Close() })
	return &http.Client{Transport: tr, Timeout: 10 * time.Second}
}

func answerOf(t *testing.T, c *http.Client, method string, body io.Reader) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, "https://app.test/", body)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil || resp.ProtoMajor != 3 {
		t.Fatalf("HTTP/%d %v", resp.ProtoMajor, err)
	}
	return resp.StatusCode, string(b)
}

// Over HTTP/3 a request without a body does not say so.
func TestHTTP3RequestsWithoutABody(t *testing.T) {
	t.Run("go to the next server when one is down", func(t *testing.T) {
		gone := httptest.NewServer(http.NotFoundHandler())
		gone.Close()
		te := h3Engine(t, func(s *config.Snapshot) { s.Sites[0].Routes[0].Action.Proxy.Retries = 1 }, gone.URL, echoUpstream(t).URL)
		c := h3Client(te)
		for range 4 { // the servers take turns
			if code, body := answerOf(t, c, "GET", nil); code != 200 {
				t.Errorf("%d %q", code, body)
			}
		}
	})
	t.Run("are sent again when the app closed an idle connection", func(t *testing.T) {
		ln, _ := net.Listen("tcp", "127.0.0.1:0")
		defer ln.Close()
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				go func() { // one answer for each connection; the next request on it finds it closed
					defer c.Close()
					br := bufio.NewReader(c)
					if _, err := http.ReadRequest(br); err == nil {
						io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nok")
						http.ReadRequest(br)
					}
				}()
			}
		}()
		c := h3Client(h3Engine(t, nil, "http://"+ln.Addr().String()))
		for i := range 3 {
			if code, body := answerOf(t, c, "GET", nil); code != 200 {
				t.Errorf("request %d: %d %q", i, code, body)
			}
		}
	})
	t.Run("reach PHP", func(t *testing.T) {
		ln, _ := net.Listen("tcp", "127.0.0.1:0")
		defer ln.Close()
		go fcgi.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "php") })) //nolint:errcheck
		te := newTestEngine(t)
		te.writeFile("php/index.php", "<?php")
		s := site("s", []string{"app.test"}, config.Route{ID: "php", Match: config.Match{Path: "/", PathType: config.PathPrefix},
			Action: config.Action{Type: config.ActionFastCGI, FastCGI: &config.FastCGIAction{Address: ln.Addr().String(), ScriptRoot: "/x", Root: te.sites + "/php"}}})
		s.TLS.Enabled = true
		snap := snapshot("r1", []config.Site{s})
		snap.Global.HTTP3 = true
		te.apply(snap)
		te.ca = newTestCA(t)
		te.SetCertificates([]config.Certificate{te.ca.issue(t, "c", time.Now().Add(time.Hour), "app.test")})
		if code, body := answerOf(t, h3Client(te), "GET", nil); code != 200 || body != "php" {
			t.Errorf("%d %q", code, body)
		}
	})
}

// A body that is there still arrives whole, also when it comes late, and does not hold the request up.
func TestHTTP3BodiesArriveWhole(t *testing.T) {
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		fmt.Fprintf(w, "%s %d %v", r.Method, len(b), err)
	}))
	defer app.Close()
	c := h3Client(h3Engine(t, nil, app.URL))
	for _, method := range []string{"GET", "DELETE", "OPTIONS", "POST"} {
		for _, wait := range []time.Duration{0, 300 * time.Millisecond} {
			pr, pw := io.Pipe()
			go func() {
				time.Sleep(wait)
				io.WriteString(pw, "x")
				io.WriteString(pw, strings.Repeat("y", 9999))
				pw.Close()
			}()
			if code, body := answerOf(t, c, method, pr); code != 200 || body != method+" 10000 <nil>" {
				t.Errorf("%s after %v: %d %q", method, wait, code, body)
			}
		}
	}
}

// Without the check an answer that the app broke off must not pass for a whole one either.
func TestHTTP3ABrokenAnswerIsNotCached(t *testing.T) {
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "max-age=600")
		fmt.Fprint(w, "half")
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler)
	}))
	defer app.Close()
	te := h3Engine(t, func(s *config.Snapshot) { s.Sites[0].Routes[0] = cachedRoute("r", "/", "app", 0) }, app.URL)
	resp, err := h3Client(te).Get("https://app.test/")
	if err == nil {
		_, err = io.ReadAll(resp.Body)
		resp.Body.Close()
	}
	if err == nil {
		t.Errorf("the visitor took half an answer for all of it")
	}
	waitFor(t, "the end of the request", func() bool { return len(te.logs.after(0, 0)) == 1 })
	if n := te.cache.status().Entries; n != 0 {
		t.Errorf("half an answer is in the cache")
	}
}

func TestClipKeepsCharactersWhole(t *testing.T) {
	for _, c := range []struct {
		in   string
		n    int
		want string
	}{{"abc", 3, "abc"}, {"abcd", 3, "abc"}, {"aé", 2, "a"}, {"é", 1, ""}, {"a€b", 3, "a"}, {"a€b", 4, "a€"}, {"ab😀", 5, "ab"}, {"😀", 3, ""},
		{strings.Repeat("\x80", 9), 6, strings.Repeat("\x80", 6)}} {
		if got := clip(c.in, c.n); got != c.want {
			t.Errorf("clip(%q, %d) = %q, want %q", c.in, c.n, got, c.want)
		}
	}
	long := "a" + strings.Repeat("é", 600)
	l := newEventLog(t.TempDir())
	l.add(control.Event{Message: long, Path: long})
	if e := l.after(0, 0)[0]; !utf8.ValidString(e.Message) || !utf8.ValidString(e.Path) || len(e.Message) != 511 {
		t.Errorf("event: %d %q", len(e.Message), e.Message)
	}
	if s := sanitizeErr(errors.New(long)); !utf8.ValidString(s) || len(s) != 199 {
		t.Errorf("error: %d %q", len(s), s)
	}
}

package engine

import (
	"bufio"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/fcgi"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/config"
)

// phpEngine serves app.test over HTTP/1, 2 and 3 from a folder with index.php, run by the FastCGI
// server at addr.
func phpEngine(t *testing.T, addr string, change func(*config.Snapshot)) *testEngine {
	t.Helper()
	te := newTestEngine(t)
	te.writeFile("php/index.php", "<?php")
	te.writeFile("php/notes.html", sqlLeak)
	s := site("s", []string{"app.test"}, config.Route{ID: "r", Match: config.Match{Path: "/", PathType: config.PathPrefix},
		Action: config.Action{Type: config.ActionFastCGI, FastCGI: &config.FastCGIAction{Address: addr, ScriptRoot: "/x", Root: te.sites + "/php", TimeoutSec: 1}}})
	s.TLS.Enabled = true
	snap := snapshot("r1", []config.Site{s})
	snap.Global.HTTP3 = true
	if change != nil {
		change(snap)
	}
	te.apply(snap)
	te.ca = newTestCA(t)
	te.SetCertificates([]config.Certificate{te.ca.issue(t, "c", time.Now().Add(time.Hour), "app.test")})
	return te
}

func phpServer(t *testing.T, h http.HandlerFunc) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go fcgi.Serve(ln, h) //nolint:errcheck
	return ln.Addr().String()
}

// rawPHP takes one request after the other and lets answer write whatever it likes, record by record.
func rawPHP(t *testing.T, answer func(send func(typ byte, text string)), left ...chan struct{}) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				br := bufio.NewReader(c)
				for { // the request ends with an empty record of its body
					var hdr [8]byte
					if _, err := io.ReadFull(br, hdr[:]); err != nil {
						return
					}
					n := int(binary.BigEndian.Uint16(hdr[4:6]))
					br.Discard(n + int(hdr[6])) //nolint:errcheck
					if hdr[1] == 5 && n == 0 {
						break
					}
				}
				for _, l := range left { // told when the engine hangs up
					go func() {
						io.Copy(io.Discard, br) //nolint:errcheck
						l <- struct{}{}
					}()
				}
				answer(func(typ byte, text string) {
					hdr := [8]byte{1, typ, 0, 1, byte(len(text) >> 8), byte(len(text))}
					c.Write(append(hdr[:], text...)) //nolint:errcheck
				})
			}()
		}
	}()
	return ln.Addr().String()
}

func countBody(w http.ResponseWriter, r *http.Request) {
	b, err := io.ReadAll(r.Body)
	fmt.Fprintf(w, "%s says %d, got %d %v", r.Method, r.ContentLength, len(b), err)
}

// unsized hides the length of a body, so the client cannot send it.
type unsized struct{ io.Reader }

func TestPHPGetsBodiesWithoutALength(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	te := phpEngine(t, phpServer(t, countBody), nil)
	for proto, c := range map[string]struct {
		*http.Client
		url string
	}{"HTTP/1.1": {te.client(), "http://app.test/"}, "HTTP/2": {te.client(), "https://app.test/"}, "HTTP/3": {h3Client(te), "https://app.test/"}} {
		for _, n := range []int{0, 5, memBody, 3 << 20} {
			resp, err := c.Post(c.url, "text/plain", unsized{strings.NewReader(strings.Repeat("x", n))})
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if want := fmt.Sprintf("POST says %d, got %d <nil>", n, n); string(body) != want {
				t.Errorf("%s: %d %q, want %q", proto, resp.StatusCode, body, want)
			}
		}
		if resp, err := c.Get(c.url); err != nil || resp.StatusCode != 200 {
			t.Errorf("%s: a plain page: %v %v", proto, resp, err)
		} else {
			resp.Body.Close()
		}
	}
	if left, _ := os.ReadDir(tmp); len(left) != 0 {
		t.Errorf("files left behind: %v", left)
	}
}

// phpHandler is the handler without the engine around it.
func phpHandler(t *testing.T, addr string) *fastcgiHandler {
	t.Helper()
	root := t.TempDir()
	os.WriteFile(root+"/index.php", []byte("<?php"), 0o644) //nolint:errcheck
	h, err := newFastCGIHandler(&config.FastCGIAction{Address: addr, ScriptRoot: "/x", Root: root, TimeoutSec: 1}, &config.Route{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.close)
	return h
}

func ask(h http.Handler, method string, length int64, body io.Reader) (int, string) {
	r := httptest.NewRequest(method, "http://app.test/", body)
	r.ContentLength = length
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

func TestPHPAloneTakesAnEmptyBody(t *testing.T) {
	h := phpHandler(t, phpServer(t, countBody))
	if code, body := ask(h, "GET", -1, strings.NewReader("")); code != 200 || body != "GET says 0, got 0 <nil>" {
		t.Errorf("%d %q", code, body)
	}
}

func TestPHPBodyLimits(t *testing.T) {
	var asked atomic.Int64
	addr := phpServer(t, func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		countBody(w, r)
	})
	te := phpEngine(t, addr, func(s *config.Snapshot) { s.Sites[0].Routes[0].MaxBodyBytes = 1000 })
	for _, n := range []int{1000, 1001} {
		want := map[int]int{1000: 200, 1001: 413}[n]
		if resp, body := te.do("POST", "http://app.test/", unsized{strings.NewReader(strings.Repeat("x", n))}); resp.StatusCode != want {
			t.Errorf("%d bytes: %d %q, want %d", n, resp.StatusCode, body, want)
		}
	}
	// Without a limit on the route there is still one for what gets stored.
	h := phpHandler(t, addr)
	h.maxHeld = 2 << 20
	for _, n := range []int{2 << 20, 2<<20 + 1} {
		want := map[int]int{2 << 20: 200, 2<<20 + 1: 413}[n]
		if code, body := ask(h, "POST", -1, strings.NewReader(strings.Repeat("x", n))); code != want {
			t.Errorf("%d bytes without a limit: %d %q, want %d", n, code, body, want)
		}
	}
	if asked.Load() != 2 {
		t.Errorf("PHP was asked %d times, want 2", asked.Load())
	}
	// PHP-FPM would run the script with half of it when it breaks off, so it is not passed on either.
	if code, body := ask(h, "POST", 3<<20, strings.NewReader(strings.Repeat("x", 3<<20))); code != 413 || asked.Load() != 2 {
		t.Errorf("a larger one that says so: %d %q, PHP asked %d times", code, body, asked.Load())
	}
}

// PHP must never take half an upload for all of it.
func TestPHPBrokenUpload(t *testing.T) {
	got := make(chan error, 9)
	addr := phpServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, err := io.ReadAll(r.Body)
		got <- err
	})
	te := phpEngine(t, addr, nil)
	for i, raw := range []string{"Content-Length: 100\r\n\r\nabc", "Transfer-Encoding: chunked\r\n\r\n3\r\nabc\r\n"} {
		c, err := net.Dial("tcp", te.Addr("http"))
		if err != nil {
			t.Fatal(err)
		}
		io.WriteString(c, "POST / HTTP/1.1\r\nHost: app.test\r\n"+raw)
		time.Sleep(50 * time.Millisecond)
		c.Close()
		waitFor(t, "the end of the request", func() bool { return len(te.logs.after(0, 0)) == i+1 })
	}
	select {
	case err := <-got:
		t.Errorf("PHP was asked with half a body, its end: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
}

// A visitor who has gone must not keep one of PHP's few workers.
func TestPHPIsFreedWhenTheVisitorLeaves(t *testing.T) {
	freed := make(chan struct{}, 9)
	var early atomic.Bool
	addr := rawPHP(t, func(send func(byte, string)) {
		if !early.Load() {
			send(6, "Content-Type: text/html\r\n\r\n")
		}
		for range 100 { // ten seconds, never silent for long
			time.Sleep(100 * time.Millisecond)
			send(7, "still busy")
			if !early.Load() {
				send(6, ".")
			}
		}
	}, freed)
	for _, before := range []bool{false, true} {
		early.Store(before)
		for i, https := range []bool{false, true} {
			te := phpEngine(t, addr, func(s *config.Snapshot) {
				s.Sites[0].ProfileID = "p"
				s.Profiles = []config.SecurityProfile{checked("block")} // holds the answer, so no write fails
			})
			ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
			url := map[bool]string{false: "http://app.test/", true: "https://app.test/"}[https]
			req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
			if resp, err := te.client().Do(req); err == nil {
				t.Errorf("an answer: %d", resp.StatusCode)
			}
			cancel()
			select {
			case <-freed:
			case <-time.After(3 * time.Second):
				t.Fatalf("PHP is still busy for a visitor who left (before the headers %v, client %d)", before, i)
			}
			waitFor(t, "the log", func() bool { return len(te.logs.after(0, 0)) == 1 })
			if got := te.logs.after(0, 0)[0].Status; got != 499 {
				t.Errorf("logged %d, want 499 (before the headers %v, client %d)", got, before, i)
			}
		}
	}
}

// All stored uploads together have a limit, and their space comes back however they end.
func TestStoredUploadsCannotFillTheDisk(t *testing.T) {
	h := phpHandler(t, phpServer(t, countBody))
	big := strings.Repeat("x", 2<<20)
	if code, _ := ask(h, "POST", -1, strings.NewReader(big)); code != 200 {
		t.Errorf("a stored upload: %d", code)
	}
	if code, _ := ask(h, "POST", -1, io.MultiReader(strings.NewReader(big), iotest.ErrReader(io.ErrUnexpectedEOF))); code != 400 {
		t.Errorf("a broken upload: %d", code)
	}
	if heldUploads.all != 0 || len(heldUploads.by) != 0 {
		t.Errorf("still counted: %d %v", heldUploads.all, heldUploads.by)
	}
	// One visitor cannot take the room of the others.
	if !heldUploads.take("greedy", maxHeldEach, maxHeldEach) || heldUploads.take("greedy", 1, maxHeldEach) {
		t.Error("the share of one visitor")
	}
	if code, _ := ask(h, "POST", -1, strings.NewReader(big)); code != 200 {
		t.Errorf("another visitor meanwhile: %d", code)
	}
	// Neither can one on a route that allows far more than everybody shares.
	const huge = 10 << 30
	if !heldUploads.take("greedy", huge-maxHeldEach, huge) || heldUploads.all != maxHeldEach {
		t.Errorf("a huge upload counts as %d", heldUploads.all)
	}
	heldUploads.give("greedy", huge-maxHeldEach)
	others := []string{"greedy", "a", "b", "c"}
	for _, who := range others[1:] {
		heldUploads.take(who, maxHeldEach, maxHeldEach)
	}
	if heldUploads.all != maxHeldTotal {
		t.Errorf("shared: %d", heldUploads.all)
	}
	defer func() {
		for _, who := range others {
			heldUploads.give(who, maxHeldEach)
		}
		if heldUploads.all != 0 || len(heldUploads.by) != 0 {
			t.Errorf("at the end: %d %v", heldUploads.all, heldUploads.by)
		}
	}()
	if code, _ := ask(h, "POST", -1, strings.NewReader(big)); code != 503 {
		t.Errorf("no room: %d, want 503", code)
	}
	if code, _ := ask(h, "POST", -1, strings.NewReader("small")); code != 200 {
		t.Errorf("a small one needs no file: %d", code)
	}
}

// A visitor who does not read the answer must not keep PHP waiting, nor the space of an upload.
func TestAnswersNobodyTakesEnd(t *testing.T) {
	freed := make(chan struct{}, 1)
	addr := rawPHP(t, func(send func(byte, string)) {
		send(6, "Content-Type: text/plain\r\n\r\n")
		stored := int64(1)
		for range 100 { // the space is given back right after the last byte went to PHP
			heldUploads.mu.Lock()
			stored = heldUploads.all
			heldUploads.mu.Unlock()
			if stored == 0 {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		if stored != 0 {
			t.Error("the upload is still stored while PHP answers")
		}
		for range 2000 { // more than any buffer on the way
			send(6, strings.Repeat("x", 32<<10))
		}
	}, freed)
	h := phpHandler(t, addr)
	h.quiet = 300 * time.Millisecond
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.run(w, withInfo(r, &reqInfo{}), "index.php", "")
	}))
	defer srv.Close()
	c, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	fmt.Fprintf(c, "POST / HTTP/1.1\r\nHost: app.test\r\nContent-Length: %d\r\n\r\n%s", 1<<20, strings.Repeat("x", 1<<20))
	select {
	case <-freed:
	case <-time.After(10 * time.Second):
		t.Error("PHP still waits for a visitor who does not read")
	}
}

// A held answer that grows past the limit of the check goes out at once. A slow visitor still gets all
// of it, because each piece has its own time.
func TestSlowVisitorGetsAHeldAnswer(t *testing.T) {
	const size = 12 << 20
	te := phpEngine(t, phpServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		io.WriteString(w, strings.Repeat("x", size))
	}), func(s *config.Snapshot) {
		p := checked("block")
		p.Responses.InspectLimitBytes = 10 << 20
		s.Sites[0].ProfileID = "p"
		s.Profiles = []config.SecurityProfile{p}
	})
	te.rt.Load().findSite("app.test").routes[0].handler.(*fastcgiHandler).quiet = 700 * time.Millisecond
	c, err := net.Dial("tcp", te.Addr("http"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.(*net.TCPConn).SetReadBuffer(64 << 10) //nolint:errcheck
	io.WriteString(c, "GET / HTTP/1.1\r\nHost: app.test\r\nUser-Agent: Mozilla/5.0\r\n\r\n")
	start := time.Now()
	resp, err := http.ReadResponse(bufio.NewReaderSize(slowReader{c}, 64<<10), nil)
	if err != nil {
		t.Fatal(err)
	}
	n, err := io.Copy(io.Discard, resp.Body)
	if n != size || err != nil {
		t.Errorf("%d of %d bytes, %v, after %v", n, size, err, time.Since(start))
	}
}

// slowReader takes about 6 MB a second.
type slowReader struct{ r io.Reader }

func (s slowReader) Read(p []byte) (int, error) {
	time.Sleep(10 * time.Millisecond)
	return s.r.Read(p[:min(len(p), 64<<10)])
}

// The firewall reads the body before PHP does. Silence ends there too, and so does a mere trickle.
func TestSilentUploadsEndBehindTheFirewall(t *testing.T) {
	te := phpEngine(t, phpServer(t, countBody), func(s *config.Snapshot) {
		s.Sites[0].ProfileID = "p"
		s.Profiles = []config.SecurityProfile{profile("p", "block")}
	})
	te.rt.Load().findSite("app.test").routes[0].handler.(*fastcgiHandler).quiet = 400 * time.Millisecond
	for _, trickle := range []bool{false, true} {
		c, err := net.Dial("tcp", te.Addr("http"))
		if err != nil {
			t.Fatal(err)
		}
		c.SetDeadline(time.Now().Add(5 * time.Second))
		io.WriteString(c, "POST / HTTP/1.1\r\nHost: app.test\r\nUser-Agent: Mozilla/5.0\r\nContent-Type: text/plain\r\nContent-Length: 1000\r\n\r\nabc")
		if trickle {
			go func() {
				for range 40 {
					time.Sleep(100 * time.Millisecond)
					io.WriteString(c, "x")
				}
			}()
		}
		start := time.Now()
		line, err := bufio.NewReader(c).ReadString('\n')
		if took := time.Since(start); took > 3*time.Second || !strings.Contains(line, " 40") {
			t.Errorf("trickle %v: %q %v after %v", trickle, line, err, took)
		}
		c.Close()
	}
}

// A visitor who stops in the middle of an upload does not keep its space for ever. A slow one may go on.
func TestSilentUploadsEnd(t *testing.T) {
	h := phpHandler(t, phpServer(t, countBody))
	h.quiet = 400 * time.Millisecond
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.run(w, withInfo(r, &reqInfo{}), "index.php", "")
	}))
	defer srv.Close()
	for stops, want := range map[bool]string{true: " 408 ", false: " 200 "} {
		c, err := net.Dial("tcp", srv.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		c.SetDeadline(time.Now().Add(5 * time.Second))
		io.WriteString(c, "POST / HTTP/1.1\r\nHost: app.test\r\nContent-Length: "+strconv.Itoa(6*minUpload)+"\r\n\r\n")
		for i := range 6 {
			if stops && i == 3 {
				break
			}
			time.Sleep(150 * time.Millisecond)
			io.WriteString(c, strings.Repeat("x", minUpload))
		}
		br := bufio.NewReader(c)
		line, _ := br.ReadString('\n')
		if !strings.Contains(line, want) {
			t.Errorf("stops %v: %q, want %s", stops, line, want)
		}
		if !stops { // the limit is gone afterwards: the same connection still works
			resp, err := http.ReadResponse(bufio.NewReader(io.MultiReader(strings.NewReader(line), br)), nil)
			if err == nil {
				io.Copy(io.Discard, resp.Body)
			}
			time.Sleep(600 * time.Millisecond)
			io.WriteString(c, "GET / HTTP/1.1\r\nHost: app.test\r\n\r\n")
			if line, err := br.ReadString('\n'); !strings.Contains(line, want) {
				t.Errorf("the next request: %q %v", line, err)
			}
		}
		c.Close()
	}
}

func TestPHPBrokenAnswer(t *testing.T) {
	const head = "Content-Type: text/html\r\n\r\n"
	var mode atomic.Value
	addr := rawPHP(t, func(send func(byte, string)) {
		switch mode.Load() {
		case "whole":
			send(6, head+"half")
			send(3, "\x00\x00\x00\x00\x00\x00\x00\x00")
		case "exit code": // of the script; its answer is whole
			send(6, head+"half")
			send(3, "\x00\x00\x00\xff\x00\x00\x00\x00")
		case "half":
			send(6, head+"half")
		case "silent":
			send(6, head+"half")
			time.Sleep(1500 * time.Millisecond)
		case "head only":
			send(6, "Content-Type: text/html\r\nX-A: b")
		}
	})
	for _, guarded := range []bool{false, true} {
		te := phpEngine(t, addr, func(s *config.Snapshot) {
			if guarded {
				s.Sites[0].ProfileID = "p"
				s.Profiles = []config.SecurityProfile{checked("block")}
			}
		})
		n := 0
		for _, m := range []string{"whole", "exit code", "half", "silent", "head only"} {
			mode.Store(m)
			for i, c := range []*http.Client{te.client(), te.client(), h3Client(te)} {
				url := "https://app.test/"
				if i == 0 {
					url = "http://app.test/"
				}
				resp, err := c.Get(url)
				code, body := 0, []byte(nil)
				if err == nil {
					code = resp.StatusCode
					body, err = io.ReadAll(resp.Body)
					resp.Body.Close()
				}
				n++
				waitFor(t, "the log", func() bool { return len(te.logs.after(0, 0)) == n })
				logs := te.logs.after(0, 0)
				status := logs[len(logs)-1].Status
				what := fmt.Sprintf("%s, client %d, guarded %v: %d %q %v, logged %d", m, i, guarded, code, body, err, status)
				switch m {
				case "whole", "exit code":
					if code != 200 || string(body) != "half" || err != nil || status != 200 {
						t.Error(what)
					}
				case "head only":
					if code != 502 || err != nil || status != 502 {
						t.Error(what)
					}
				default:
					if err == nil || guarded && status != 502 {
						t.Error(what)
					}
				}
			}
		}
	}
}

// The time limit is for silence, not for the whole exchange. It is one second here.
func TestPHPMaySlowlyGoOn(t *testing.T) {
	var silent atomic.Bool
	addr := rawPHP(t, func(send func(byte, string)) {
		if silent.Load() {
			time.Sleep(1500 * time.Millisecond)
			return
		}
		send(6, "Content-Type: text/plain\r\n\r\n")
		for range 4 {
			time.Sleep(400 * time.Millisecond)
			send(6, "part ")
		}
		send(3, "\x00\x00\x00\x00\x00\x00\x00\x00")
	})
	te := phpEngine(t, addr, nil)
	if resp, body := te.get("http://app.test/"); resp.StatusCode != 200 || body != "part part part part " {
		t.Errorf("a slow download: %d %q", resp.StatusCode, body)
	}
	silent.Store(true)
	if resp, body := te.get("http://app.test/"); resp.StatusCode != 504 {
		t.Errorf("a silent PHP: %d %q", resp.StatusCode, body)
	}

	slow := func() io.Reader {
		pr, pw := io.Pipe()
		go func() {
			for range 4 {
				time.Sleep(400 * time.Millisecond)
				io.WriteString(pw, "part ")
			}
			pw.Close()
		}()
		return pr
	}
	h := phpHandler(t, phpServer(t, countBody))
	if code, body := ask(h, "POST", 20, slow()); code != 200 || body != "POST says 20, got 20 <nil>" {
		t.Errorf("a slow upload: %d %q", code, body)
	}
}

// Files next to the scripts are Wabby's own. What PHP writes is the app's.
func TestTheAnswerCheckIsForPHPOnly(t *testing.T) {
	addr := phpServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, sqlLeak)
	})
	te := phpEngine(t, addr, func(s *config.Snapshot) {
		p := checked("block")
		p.Responses.HideErrors = true
		s.Sites[0].ProfileID = "p"
		s.Profiles = []config.SecurityProfile{p}
	})
	if resp, body := te.get("http://app.test/notes.html"); resp.StatusCode != 200 || body != sqlLeak {
		t.Errorf("a file: %d %q", resp.StatusCode, body)
	}
	for _, p := range []string{"/", "/index.php", "/index.php/notes.html", "/other"} {
		if resp, body := te.get("http://app.test" + p); resp.StatusCode != 502 || strings.Contains(body, "SQL syntax") {
			t.Errorf("PHP at %s: %d %q", p, resp.StatusCode, body)
		}
	}
}

// Once the firewall has read a whole body, the app is told its length.
func TestTheFirewallKnowsTheLength(t *testing.T) {
	te := newTestEngine(t)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		countBody(w, r)
		fmt.Fprint(w, " ", r.TransferEncoding, r.Trailer)
	}))
	defer up.Close()
	p := profile("p", "block")
	p.WAF.BodyLimitBytes, p.WAF.OversizeAction = 1024, "skip"
	te.apply(shieldSnapshot(te, up.URL, p, nil))
	for n, want := range map[int]string{0: "says 0, got 0 <nil> [] map[]", 5: "says 5, got 5 <nil> [] map[]", 1024: "says 1024, got 1024 <nil> [] map[]",
		1025: "says -1, got 1025 <nil> [chunked] map[]"} {
		resp, body := te.do("POST", "http://s.test/", unsized{strings.NewReader(strings.Repeat("x", n))}, "Content-Type", "text/plain", "User-Agent", "Mozilla/5.0")
		if body != "POST "+want {
			t.Errorf("%d bytes: %d %q, want %q", n, resp.StatusCode, body, want)
		}
	}
	// Trailers need a body without a length.
	got := te.rawRequest("POST / HTTP/1.1\r\nHost: s.test\r\nUser-Agent: Mozilla/5.0\r\nAccept: */*\r\nContent-Type: text/plain\r\nConnection: close\r\n" +
		"Trailer: X-Sum\r\nTransfer-Encoding: chunked\r\n\r\n3\r\nabc\r\n0\r\nX-Sum: 7\r\n\r\n")
	if !strings.Contains(got, "got 3 <nil> [chunked] map[X-Sum:[7]]") {
		t.Errorf("trailers: %q", got)
	}
}

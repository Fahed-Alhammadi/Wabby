package engine

import (
	"bufio"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/fcgi"
	"net/http/httptest"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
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
	h, err := newFastCGIHandler(&config.FastCGIAction{Address: addr, ScriptRoot: "/x", Root: root, TimeoutSec: 1}, &config.Route{}, newUploadSpace())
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
	noUploadsLeft(t, h.uploads)
	const each = defaultUploadSpace / 4
	stored := map[string]*heldFile{}
	store := func(who string, n, own int64) error {
		if stored[who] == nil {
			stored[who] = h.uploads.file(who, own)
		}
		err := h.uploads.take(stored[who], n)
		h.uploads.complete(stored[who]) //nolint:errcheck // so that it is not ended
		return err
	}
	// One visitor cannot take the room of the others.
	if h.uploads.own(0) != each || store("greedy", each, each) != nil || store("greedy", 1, each) == nil {
		t.Error("the share of one visitor")
	}
	if code, _ := ask(h, "POST", -1, strings.NewReader(big)); code != 200 {
		t.Errorf("another visitor meanwhile: %d", code)
	}
	// Neither can one on a route that allows far more than everybody shares.
	const huge = 10 << 30
	if store("huge", huge, h.uploads.own(huge)) != nil || h.uploads.used != 2*each {
		t.Errorf("a huge upload counts as %d", h.uploads.used-each)
	}
	for _, who := range []string{"a", "b"} {
		store(who, each, each) //nolint:errcheck
	}
	if h.uploads.used != defaultUploadSpace {
		t.Errorf("shared: %d", h.uploads.used)
	}
	if code, _ := ask(h, "POST", -1, strings.NewReader(big)); code != 503 {
		t.Errorf("no room: %d, want 503", code)
	}
	if code, _ := ask(h, "POST", -1, strings.NewReader("small")); code != 200 {
		t.Errorf("a small one needs no file: %d", code)
	}
	for _, f := range stored {
		f.Close()
		f.Close()
	}
	noUploadsLeft(t, h.uploads)
}

func noUploadsLeft(t *testing.T, s *uploadSpace) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.used != 0 || len(s.by) != 0 {
		t.Errorf("still counted: %d %v", s.used, s.by)
	}
}

// testSpace is a space whose clock the test moves.
func testSpace(size int64) (s *uploadSpace, wait func(time.Duration)) {
	var gone atomic.Int64
	start := time.Now()
	s = newUploadSpace()
	s.resize(size)
	s.now = func() time.Time { return start.Add(time.Duration(gone.Load())) }
	return s, func(d time.Duration) { gone.Add(int64(d)) }
}

// Who has to go when the space is full. Sizes are in MB; the space is 64, so one visitor gets 16.
func TestTheSlowestUploadMakesRoom(t *testing.T) {
	const mb = 1 << 20
	type upload struct {
		name         string // digits at the end tell the uploads of one visitor apart
		size, lately float64
		age          time.Duration
		whole        bool
	}
	const old = time.Minute
	hiding := []upload{{"honest", 14, 14, old, false}}
	for i := range 25 {
		hiding = append(hiding, upload{"slow" + string(rune('a'+i)), 2, float64(i) / 100, old, false})
	}
	decoys := []upload{{"honest", 6, 3.6, old, false}, {"a", 16, 4.5, old, false}, {"b", 16, 4.5, old, false}}
	for i := range 26 {
		decoys = append(decoys, upload{"decoy" + string(rune('a'+i)), 1, .004 + float64(i)/1e3, old, false})
	}
	waiting := []upload{{"x", 16, 9, old, true}, {"y", 16, 9, old, true}, {"z", 16, 9, old, true}}
	for i := range 16 {
		waiting = append(waiting, upload{"silent" + string(rune('a'+i)), 1, float64(i) / 1e3, old, false})
	}
	for what, c := range map[string]struct {
		have  []upload
		asks  string
		ended string
		err   error
	}{
		"the slowest": {[]upload{{"a", 16, 3, old, false}, {"b", 16, 0, old, false}, {"c", 16, 1, old, false}, {"d", 16, 2, old, false}}, "new", "b", nil},
		"not the small one of a slow phone": {[]upload{{"phone", 2, 0, old, false}, {"a", 16, .04, old, false}, {"b", 16, .03, old, false}, {"c", 16, .05, old, false}, {"d", 14, .06, old, false}},
			"new", "b", nil},
		"many slow ones cannot hide behind a large fast one": {hiding, "new", "slowa", nil},
		"nor keep it from going on":                          {hiding, "honest", "slowa", nil},
		"never a complete one":                               {[]upload{{"a", 16, 0, old, true}, {"b", 16, .1, old, false}, {"c", 16, 2, old, false}, {"d", 16, 3, old, false}}, "new", "b", nil},
		"nobody when all are complete":                       {[]upload{{"a", 16, 0, old, true}, {"b", 16, 0, old, true}, {"c", 16, 0, old, true}, {"d", 16, 0, old, true}}, "new", "", errHeldFull},
		"nobody when the slowest one asks":                   {[]upload{{"a", 14, 0, old, false}, {"b", 16, 1, old, false}, {"c", 16, 2, old, false}, {"d", 16, 3, old, false}, {"e", 2, 3, old, false}}, "a", "", errHeldFull},
		"a new one comes last":                               {[]upload{{"a", 16, .1, old, false}, {"b", 16, 16, 9 * time.Second, false}, {"c", 16, 2, old, false}, {"d", 16, 3, old, false}}, "new", "a", nil},
		"nobody who really moves":                            {[]upload{{"a", 16, .3, old, false}, {"b", 16, .2, old, false}, {"c", 16, 2, old, false}, {"d", 16, 3, old, false}}, "new", "", errHeldFull},
		"a visitor beyond the share who moves":               {[]upload{{"x", 60, .3, time.Hour, false}, {"b", 16, 2, old, false}, {"c", 16, 3, old, false}, {"d", 16, 4, old, false}}, "new", "", errHeldFull},
		"all that a visitor has beyond the share": {[]upload{{"x1", 30, 0, old, false}, {"x2", 30, .01, old, false}, {"b", 16, 2, old, false}, {"c", 16, 3, old, false}, {"d", 16, 4, old, false}},
			"new", "x1 x2", nil},
		"nobody when that gives nothing back": {[]upload{{"x1", 30, 0, old, false}, {"x2", 30, 1, old, false}, {"b", 16, 2, old, false}, {"c", 16, 3, old, false}, {"d", 16, 4, old, false}},
			"new", "", errHeldFull},
		"nor beside a complete one that is larger than the share": {[]upload{{"x1", 5, 0, old, false}, {"x2", 30, 0, old, true}, {"b", 16, 2, old, false}, {"c", 16, 3, old, false}, {"d", 16, 4, old, false}},
			"new", "", errHeldFull},
		"no more than it takes": {[]upload{{"x1", 10, 0, old, false}, {"x2", 20, .01, old, false}, {"b", 16, 2, old, false}, {"c", 16, 3, old, false}, {"d", 16, 4, old, false}},
			"new", "x2", nil},
		"many small ones do not put an honest one in their place": {decoys, "new", "decoya", nil},
		"nor do those that wait for PHP protect silent ones":      {waiting, "new", "silenta", nil},
	} {
		s, _ := testSpace(1 << 40)
		files := map[string]*heldFile{"new": s.file("new", 1<<40)}
		for _, u := range c.have {
			f := s.file(strings.TrimRight(u.name, "0123456789"), 1<<40)
			f.since = s.now().Add(-u.age)
			if err := s.take(f, int64(u.size*mb)); err != nil {
				t.Fatal(err)
			}
			f.recent[f.slot%3] = int64(u.lately * mb)
			if u.whole {
				s.complete(f) //nolint:errcheck
			}
			files[u.name] = f
		}
		s.resize(64 * mb)
		if s.used != 64*mb {
			t.Errorf("%s: %d used at the start", what, s.used)
		}
		err := s.take(files[c.asks], 32<<10)
		var ended []string
		for name, f := range files {
			if f.ended {
				ended = append(ended, name)
				if f.n != 0 || s.take(f, 1) != errUploadEnded || s.complete(f) != errUploadEnded {
					t.Errorf("%s: %s goes on", what, name)
				}
			}
		}
		slices.Sort(ended)
		if got := strings.Join(ended, " "); got != c.ended || err != c.err {
			t.Errorf("%s: ended %q %v, want %q %v", what, got, err, c.ended, c.err)
		}
		if s.used > s.size.Load() {
			t.Errorf("%s: %d used at the end", what, s.used)
		}
		s.resize(32 * mb) // a change of the setting meanwhile does not upset the counters
		for _, f := range files {
			f.Close()
		}
		noUploadsLeft(t, s)
	}
}

// Room is made for a little more than one write, or thousands of small uploads would be sorted for each.
func TestRoomForMoreThanOneWrite(t *testing.T) {
	s, wait := testSpace(1 << 30)
	for i := range 2048 {
		if err := s.take(s.file(fmt.Sprint(i), 1<<30), 512<<10); err != nil {
			t.Fatal(err)
		}
	}
	wait(time.Minute)
	if err := s.take(s.file("new", 1<<30), 32<<10); err != nil {
		t.Fatal(err)
	}
	if want := int64(1<<30 - 9*512<<10 + 32<<10); s.used != want {
		t.Errorf("%d used, want %d", s.used, want)
	}
}

// Large uploads that hardly move any more, and small ones by the thousand that send just enough to
// stay open: the honest ones still arrive.
func TestDecoysDoNotPushOutHonestUploads(t *testing.T) {
	const kb, mb = 1 << 10, 1 << 20
	for _, decoy := range []struct{ many, size int64 }{{0, 0}, {2900, 650 * kb}, {15000, 128 * kb}} {
		s, wait := testSpace(defaultUploadSpace)
		n := 0
		start := func(size int64) *heldFile {
			n++
			f := s.file(fmt.Sprint(n), 1<<30)
			s.take(f, size) //nolint:errcheck
			return f
		}
		large := make([]*heldFile, (defaultUploadSpace-decoy.many*decoy.size)/(1000*mb)+1)
		decoys := make([]*heldFile, decoy.many)
		for i := range large {
			large[i] = start(min(s.size.Load()-s.used-decoy.many*decoy.size, 1000*mb))
		}
		for i := range decoys {
			decoys[i] = start(decoy.size)
		}
		if s.used != defaultUploadSpace {
			t.Fatalf("%d used at the start", s.used)
		}
		type honest struct {
			*heldFile
			left int64
		}
		var sending []*honest
		arrived, ended := 0, 0
		for sec := range 150 {
			for _, f := range large {
				s.take(f, 100*kb) //nolint:errcheck
			}
			for _, f := range decoys[sec%60*len(decoys)/60 : (sec%60+1)*len(decoys)/60] {
				s.take(f, 32*kb) //nolint:errcheck
			}
			if sec >= 20 && sec%3 == 0 { // the speed of the others can be measured by now
				sending = append(sending, &honest{start(0), 6 * mb})
			}
			sending = slices.DeleteFunc(sending, func(h *honest) bool {
				err := s.take(h.heldFile, 300*kb)
				if h.left -= 300 * kb; err == nil && h.left > 0 {
					return false
				}
				if err != nil {
					ended++
				} else {
					arrived++
				}
				h.Close()
				return true
			})
			wait(time.Second)
		}
		if ended != 0 || arrived < 30 {
			t.Errorf("%d small ones: %d honest uploads arrived and %d were ended", decoy.many, arrived, ended)
		}
	}
}

// Honest visitors alone fill the space. As many uploads must get to the end as in 1.5.3, where a full
// space refused whoever wrote next. Ending the running ones for new ones would let almost none arrive.
func TestAnHonestCrowdStillFinishes(t *testing.T) {
	const kb, mb = 1 << 10, 1 << 20
	for _, c := range []struct {
		size, speed int64
		every       time.Duration
	}{{100 * mb, 200 * kb, 5 * time.Second}, {500 * mb, 5 * mb, 4 * time.Second}, {100 * mb, mb, time.Second}} {
		run := func(take func(s *uploadSpace, f *heldFile, n int64) bool) (arrived int) {
			s, wait := testSpace(defaultUploadSpace)
			type upload struct {
				*heldFile
				left int64
			}
			var sending []*upload
			random := rand.New(rand.NewPCG(1, 2))
			for sec := range 30 * 60 {
				if time.Duration(sec)*time.Second%c.every == 0 {
					sending = append(sending, &upload{s.file(fmt.Sprint(sec), 1<<30), c.size})
				}
				random.Shuffle(len(sending), func(i, j int) { sending[i], sending[j] = sending[j], sending[i] })
				sending = slices.DeleteFunc(sending, func(u *upload) bool {
					n := min(c.speed, u.left)
					if !take(s, u.heldFile, n) {
						u.Close()
						return true
					}
					if u.left -= n; u.left > 0 {
						return false
					}
					arrived++
					u.Close()
					return true
				})
				wait(time.Second)
			}
			return arrived
		}
		now := run(func(s *uploadSpace, f *heldFile, n int64) bool { return s.take(f, n) == nil })
		before := run(func(s *uploadSpace, f *heldFile, n int64) bool { return s.fits(f.who, n) && s.take(f, n) == nil })
		if before == 0 || now < before {
			t.Errorf("%d MB: %d uploads arrived, %d in 1.5.3", c.size/mb, now, before)
		}
	}
}

// An upload beyond the share of one visitor, on a route that allows it, was safe from a full space in
// 1.5.3. Others who send their share faster must not end it.
func TestALargeUploadGoesOn(t *testing.T) {
	const mb = 1 << 20
	s, wait := testSpace(8 * mb)
	large := s.file("honest", 64*mb)
	send := func() {
		t.Helper()
		if err := s.take(large, mb/2); err != nil {
			t.Fatalf("the large upload: %v", err)
		}
		wait(time.Second)
	}
	for range 12 {
		send()
	}
	for _, who := range []string{"a", "b", "c"} {
		if err := s.take(s.file(who, 2*mb), 2*mb); err != nil {
			t.Fatal(err)
		}
		send()
	}
	if err := s.take(s.file("d", 2*mb), 64<<10); err != errHeldFull {
		t.Errorf("one more: %v, want %v", err, errHeldFull)
	}
	send()
}

// The speed is that of the last 10 to 15 seconds, and a new upload is not punished for its age.
func TestUploadSpeed(t *testing.T) {
	s, wait := testSpace(1 << 30)
	f := s.file("a", 1<<30)
	for _, c := range []struct {
		wait time.Duration
		sent int64
		want float64
	}{{0, 1000, 1000}, {4 * time.Second, 0, 250}, {4 * time.Second, 1000, 250}, {4 * time.Second, 0, 2000. / 12}, {4 * time.Second, 0, 1000. / 11}, {5 * time.Second, 0, 0},
		{time.Hour, 0, 0}, {0, 1000, 1000. / 11}} {
		wait(c.wait)
		if err := s.take(f, c.sent); err != nil {
			t.Fatal(err)
		}
		if got := f.speed(s.now()); got != c.want {
			t.Errorf("after %v: %v, want %v", s.now().Sub(f.since), got, c.want)
		}
	}
}

// A few visitors who fill the space and then hardly send anything do not keep the others out. A slow
// phone with a small photo is not the one that pays for it.
func TestSlowUploadsDoNotBlockOthers(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	te := phpEngine(t, phpServer(t, countBody), func(s *config.Snapshot) { s.Global.TrustedProxies = []string{"127.0.0.1/32"} })
	const each = 2 << 20
	s, wait := testSpace(4 * each)
	te.uploads.now = s.now
	te.uploads.resize(4 * each)
	type sender struct {
		pw   *io.PipeWriter
		code chan int
	}
	n := 0
	for proto, c := range map[string]struct {
		*http.Client
		url string
	}{"HTTP/1.1": {te.client(), "http://app.test/"}, "HTTP/2": {te.client(), "https://app.test/"}, "HTTP/3": {h3Client(te), "https://app.test/"}} {
		post := func(body io.Reader) int {
			n++
			req, _ := http.NewRequest("POST", c.url, body)
			req.Header.Set("X-Forwarded-For", fmt.Sprintf("198.51.100.%d", n))
			resp, err := c.Do(req)
			if err != nil {
				t.Errorf("%s: %v", proto, err)
				return 0
			}
			defer resp.Body.Close()
			io.Copy(io.Discard, resp.Body) //nolint:errcheck
			return resp.StatusCode
		}
		stored := func() (used int64, visitors int) {
			te.uploads.mu.Lock()
			defer te.uploads.mu.Unlock()
			return te.uploads.used, len(te.uploads.by)
		}
		start := func(size int) sender {
			before, _ := stored()
			pr, pw := io.Pipe()
			u := sender{pw, make(chan int, 1)}
			go func() { u.code <- post(unsized{pr}) }()
			pw.Write(make([]byte, size)) //nolint:errcheck
			waitFor(t, proto+": the upload is stored", func() bool { now, _ := stored(); return now == before+int64(size) })
			return u
		}
		phone := start(200 << 10)
		var slow []sender
		for range 4 {
			slow = append(slow, start(each-128<<10))
		}
		wait(20 * time.Second)
		for i, u := range slow {
			before, _ := stored()
			u.pw.Write(make([]byte, (i+1)*8<<10)) //nolint:errcheck
			waitFor(t, "a little more", func() bool { now, _ := stored(); return now == before+int64((i+1)*8<<10) })
		}
		if code := post(strings.NewReader(strings.Repeat("x", each))); code != 200 {
			t.Errorf("%s: an honest upload: %d", proto, code)
		}
		if _, visitors := stored(); visitors != 4 {
			t.Errorf("%s: %d visitors still have something stored, want the phone and three of the slow ones", proto, visitors)
		}
		for _, u := range append([]sender{phone}, slow...) {
			go func() {
				u.pw.Write(make([]byte, 1<<10)) //nolint:errcheck
				u.pw.Close()
			}()
		}
		if code := <-phone.code; code != 200 {
			t.Errorf("%s: the phone: %d", proto, code)
		}
		for i, u := range slow { // the first one sent the least
			if code, want := <-u.code, map[bool]int{true: 503, false: 200}[i == 0]; code != want {
				t.Errorf("%s: slow upload %d: %d, want %d", proto, i, code, want)
			}
		}
		noUploadsLeft(t, te.uploads)
	}
	if left, _ := os.ReadDir(tmp); len(left) != 0 {
		t.Errorf("files left behind: %v", left)
	}
	if got := eventsOf(te, "ratelimit"); got != 1 {
		t.Errorf("%d events in less than a minute, want 1", got)
	}
}

// Many uploads at once, more than fit, while the size of the space changes: nothing stays counted, no
// complete body is cut, and the answer is 200 or 503.
func TestManyUploadsAtOnce(t *testing.T) {
	h := phpHandler(t, phpServer(t, countBody))
	h.uploads.resize(4 << 20)
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Go(func() {
			size := 100<<10 + i*20<<10
			r := httptest.NewRequest("POST", "http://app.test/", iotest.HalfReader(strings.NewReader(strings.Repeat("x", size))))
			r.ContentLength = -1
			w := httptest.NewRecorder()
			h.ServeHTTP(w, withInfo(r, &reqInfo{ClientIP: netip.AddrFrom4([4]byte{198, 51, 100, byte(i)})}))
			want := fmt.Sprintf("POST says %d, got %d <nil>", size, size)
			if w.Code != 503 && (w.Code != 200 || w.Body.String() != want) {
				t.Errorf("%d bytes: %d %q", size, w.Code, w.Body)
			}
		})
	}
	for i := range 20 {
		time.Sleep(5 * time.Millisecond)
		h.uploads.resize(int64(4+i%3) << 20)
	}
	wg.Wait()
	noUploadsLeft(t, h.uploads)
}

// Pages do not wait while room is made for uploads.
func TestPagesDoNotWaitForUploads(t *testing.T) {
	h := phpHandler(t, phpServer(t, countBody))
	h.uploads.mu.Lock()
	defer h.uploads.mu.Unlock()
	done := make(chan int, 2)
	go func() {
		code, _ := ask(h, "GET", 0, http.NoBody)
		done <- code
		code, _ = ask(h, "POST", -1, strings.NewReader("small"))
		done <- code
	}()
	for _, what := range []string{"a page", "a small form"} {
		select {
		case code := <-done:
			if code != 200 {
				t.Errorf("%s: %d", what, code)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s waits for the uploads", what)
		}
	}
}

// The size comes from the settings, and a quarter of it is the largest body without a limit of the route.
func TestUploadSpaceSetting(t *testing.T) {
	addr := phpServer(t, countBody)
	for size, want := range map[int64]int64{0: defaultUploadSpace, 1 << 30: 1 << 30, 8 << 30: 8 << 30} {
		te := phpEngine(t, addr, func(s *config.Snapshot) { s.Global.PHPUploadSpaceBytes = size })
		if te.uploads.size.Load() != want {
			t.Errorf("%d: the space is %d", size, te.uploads.size.Load())
		}
		h := te.rt.Load().findSite("app.test").routes[0].handler.(*fastcgiHandler)
		if code, _ := ask(h, "POST", want/4+1, strings.NewReader("x")); size == 1<<30 && code != 413 {
			t.Errorf("more than a quarter: %d", code)
		}
	}
	s := config.Empty()
	for size, ok := range map[int64]bool{0: true, 1 << 30: true, 1 << 40: true, 1<<30 - 1: false, 1<<40 + 1: false, -1: false} {
		s.Global.PHPUploadSpaceBytes = size
		if err := config.Validate(s, config.Options{}); (err == nil) != ok {
			t.Errorf("%d bytes: %v", size, err)
		}
	}
}

// A visitor who does not read the answer must not keep PHP waiting, nor the space of an upload.
func TestAnswersNobodyTakesEnd(t *testing.T) {
	freed := make(chan struct{}, 1)
	var h *fastcgiHandler
	addr := rawPHP(t, func(send func(byte, string)) {
		send(6, "Content-Type: text/plain\r\n\r\n")
		stored := int64(1)
		for range 100 { // the space is given back right after the last byte went to PHP
			h.uploads.mu.Lock()
			stored = h.uploads.used
			h.uploads.mu.Unlock()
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
	h = phpHandler(t, addr)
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

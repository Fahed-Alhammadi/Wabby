package door

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestIsAddress(t *testing.T) {
	for host, want := range map[string]bool{
		"192.168.1.20": true, "192.168.1.20:80": true, "127.0.0.1:18180": true, "localhost": true, "LocalHost:8080": true,
		"[::1]": true, "[fd00::6]:80": true, "[::ffff:192.168.1.20]": true,

		// A name is never enough, also when it looks like an address or leads to one.
		"wabby.example.com": false, "192.168.1.20.example.com": false, "192.168.1.20.nip.io": false, "a.localhost": false,
		"localhost.": false, "localhost.example.com": false, "192.168.1.20.": false, "*.168.1.20": false,
		// Other ways to write an address, which one program may read differently from the next.
		"192.168.1": false, "0300.168.1.20": false, "192.168.1.06": false, "3232235782": false, "0xc0a80106": false,
		"::1": false, "[::1": false, "[::1]x": false, "[::1]80": false, "[fe80::1%eth0]": false, "[192.168.1.20]": false,
		"192.168.1.20:": false, "192.168.1.20:0": false, "192.168.1.20:x": false, "192.168.1.20:80:80": false, "192.168.1.20:65536": false,
		"192.168.1.20, wabby.example.com": false, "a@192.168.1.20": false, " 192.168.1.20": false, "": false, ":80": false,
	} {
		if got := IsAddress(host); got != want {
			t.Errorf("IsAddress(%q) = %v, want %v", host, got, want)
		}
	}
}

func writeWindow(t *testing.T, path string, w Window) {
	t.Helper()
	b, err := json.Marshal(w)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// The window ends by the clock and by the time the machine has been running, so setting the
// clock back does not make it longer.
func TestWindow(t *testing.T) {
	now, up := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC), 1000*time.Second
	good := Window{ID: "a1", Until: now.Add(20 * time.Minute), UptimeUntil: 1000 + 20*60}
	for _, c := range []struct {
		name string
		win  Window
		now  time.Time
		up   time.Duration
		want bool
	}{
		{"open", good, now, up, true},
		{"over", good, now.Add(20 * time.Minute), up + 20*time.Minute, false},
		{"clock set back after it ended", good, now, up + 20*time.Minute, false},
		{"clock set forward", good, now.Add(time.Hour), up, false},
		{"clock set back by a day", good, now.Add(-24 * time.Hour), up, false},
		{"longer than 30 minutes", Window{ID: "a1", Until: now.Add(31 * time.Minute), UptimeUntil: 1000 + 31*60}, now, up, false},
		{"machine restarted", good, now, 5 * time.Second, false},
		{"restarted, with the clock and the uptime as they were", Window{ID: "a1", Until: good.Until, UptimeUntil: good.UptimeUntil, Boot: "before"}, now, up, false},
		{"no id", Window{Until: good.Until, UptimeUntil: good.UptimeUntil}, now, up, false},
		{"no uptime", Window{ID: "a1", Until: good.Until}, now, up, false},
	} {
		path := filepath.Join(t.TempDir(), WindowName)
		writeWindow(t, path, c.win)
		r := NewWindowReader(path)
		r.now = func() time.Time { return c.now }
		r.uptime = func() (time.Duration, bool) { return c.up, true }
		r.boot = ""
		if _, ok := r.Current(); ok != c.want {
			t.Errorf("%s: open = %v, want %v", c.name, ok, c.want)
		}
	}
}

func TestWindowFileMissingOrBroken(t *testing.T) {
	path := filepath.Join(t.TempDir(), WindowName)
	r := NewWindowReader(path)
	if _, ok := r.Current(); ok {
		t.Error("open without a file")
	}
	for _, s := range []string{"", "{", "null", "[]", `{"id":"a","until":"soon"}`, strings.Repeat(" ", maxFile) + `{}`} {
		if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		r.read = time.Time{}
		if _, ok := r.Current(); ok {
			t.Errorf("open with the file %.40q", s)
		}
	}
}

// A window that is removed is over within a second or so, without anybody telling the reader.
func TestWindowIsReadAgain(t *testing.T) {
	path := filepath.Join(t.TempDir(), WindowName)
	r := NewWindowReader(path)
	writeWindow(t, path, openWindow())
	if _, ok := r.Current(); !ok {
		t.Fatal("a good window is not open")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	time.Sleep(windowCache + 100*time.Millisecond)
	if _, ok := r.Current(); ok {
		t.Fatal("still open after the file was removed")
	}
}

func TestOpenAndCloseWindow(t *testing.T) {
	path := filepath.Join(t.TempDir(), WindowName)
	if err := CloseWindow(path); err != nil {
		t.Errorf("closing without a window: %v", err)
	}
	ids := map[string]bool{}
	for range 2 {
		w, err := OpenWindow(path)
		if err != nil {
			t.Fatal(err)
		}
		if left := time.Until(w.Until); left > MaxWindow || left < MaxWindow-2*time.Second {
			t.Errorf("the window lasts %v", left)
		}
		if got, ok := NewWindowReader(path).Current(); !ok || got.ID != w.ID {
			t.Errorf("read back %+v (%v), want %+v", got, ok, w)
		}
		ids[w.ID] = true
	}
	if len(ids) != 2 {
		t.Error("two windows have the same id")
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("the file: %v %v", fi, err)
	}
	if err := CloseWindow(path); err != nil {
		t.Fatal(err)
	}
	if _, ok := NewWindowReader(path).Current(); ok {
		t.Error("open after it was closed")
	}
	if _, err := OpenWindow(filepath.Join(path, "missing", WindowName)); err == nil {
		t.Error("no error without the folder")
	}
}

func openWindow() Window {
	w := Window{ID: "test", Until: time.Now().Add(10 * time.Minute), Boot: systemBoot()}
	if up, ok := systemUptime(); ok {
		w.UptimeUntil = int64((up + 10*time.Minute).Seconds())
	}
	return w
}

// consoleSocket stands in for the console: it answers with what it was told about the request.
func consoleSocket(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "console.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "console host=%s real=%s proto=%s fhost=%s for=%s id=%s", r.Host, r.Header.Get("X-Real-IP"),
			r.Header.Get("X-Forwarded-Proto"), r.Header.Get("X-Forwarded-Host"), r.Header.Get("X-Forwarded-For"), r.Header.Get("X-Request-ID"))
	})}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return path
}

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func ask(h http.Handler, host string, header ...string) (int, string) {
	r := httptest.NewRequest("GET", "/", nil)
	r.Host, r.RemoteAddr = host, "198.51.100.7:4000"
	for i := 0; i < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

// An address that is blocked for every website does not get the console here either, except while
// the window is open.
func TestRescueByIPRule(t *testing.T) {
	dir := t.TempDir()
	access, rules, window := filepath.Join(dir, AccessName), filepath.Join(dir, "iprules.json"), filepath.Join(dir, WindowName)
	if err := os.WriteFile(access, []byte(`{"mode":"setup"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	sock := consoleSocket(t)
	past, later := time.Now().Add(-time.Minute).Format(time.RFC3339), time.Now().Add(time.Hour).Format(time.RFC3339)
	for _, c := range []struct {
		rules string // the visitor is 198.51.100.7
		open  bool
	}{
		{`null`, true},
		{`[{"cidr":"198.51.100.7/32","action":"deny"}]`, false},
		{`[{"cidr":"198.51.100.7","action":"deny","drop":true}]`, false},
		{`[{"cidr":"0.0.0.0/0","action":"deny"},{"cidr":"192.168.1.0/24","action":"allow"}]`, false},
		{`[{"cidr":"0.0.0.0/0","action":"deny"},{"cidr":"198.51.100.0/24","action":"allow"}]`, true},
		{`[{"cidr":"198.51.100.0/24","action":"allow"},{"cidr":"0.0.0.0/0","action":"deny"}]`, true},
		{`[{"cidr":"198.51.100.0/24","action":"deny"},{"cidr":"198.51.100.0/24","action":"allow"}]`, false},
		{`[{"cidr":"198.51.100.0/24","action":"allow"},{"cidr":"198.51.100.0/24","action":"deny"}]`, false},
		{`[{"cidr":"198.51.100.0/24","action":"deny","expiresAt":"` + past + `"}]`, true},
		{`[{"cidr":"198.51.100.0/24","action":"deny","expiresAt":"` + later + `"}]`, false},
		{`[{"cidr":"198.51.100.0/24","action":"deny","siteId":"a"}]`, true},
		{`[{"cidr":"198.51.100.0/24","action":"deny","profileId":"p"}]`, true},
		{`[{"listId":"l","action":"deny"}]`, true},
		{`[{"cidr":`, true}, // as in the engine
	} {
		if err := os.WriteFile(rules, []byte(c.rules), 0o600); err != nil {
			t.Fatal(err)
		}
		h := NewRescue(access, rules, window, sock, quiet())
		want := http.StatusServiceUnavailable
		if c.open {
			want = http.StatusOK
		}
		if code, body := ask(h, "192.168.1.20"); code != want {
			t.Errorf("%s: %d %q, want %d", c.rules, code, body, want)
		}
		writeWindow(t, window, openWindow())
		if code, body := ask(NewRescue(access, rules, window, sock, quiet()), "192.168.1.20"); code != http.StatusOK {
			t.Errorf("%s, with the window open: %d %q", c.rules, code, body)
		}
		if err := os.Remove(window); err != nil {
			t.Fatal(err)
		}
	}
}

// Who gets through while the engine is away, by the state of the console's address.
func TestRescueByState(t *testing.T) {
	sock := consoleSocket(t)
	for _, c := range []struct {
		access string // "": no file, as on every install made before 1.6
		window bool
		open   bool
	}{
		{"", false, false},
		{"", true, true},
		{`{"mode":"off"}`, false, false},
		{`{"mode":"off"}`, true, true},
		{`{"mode":"off","keepOpen":true}`, false, true},
		{`{"mode":"setup"}`, false, true},
		{`{"mode":"closed"}`, false, true},
		{`{"mode":"something else"}`, false, false},
		{`{}`, false, false},
		{`{"mode":`, false, false},
		{`{"mode":`, true, true},
	} {
		dir := t.TempDir()
		access, window := filepath.Join(dir, AccessName), filepath.Join(dir, WindowName)
		if c.access != "" {
			if err := os.WriteFile(access, []byte(c.access), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if c.window {
			writeWindow(t, window, openWindow())
		}
		h := NewRescue(access, filepath.Join(dir, "iprules.json"), window, sock, quiet())
		want := http.StatusServiceUnavailable
		if c.open {
			want = http.StatusOK
		}
		for _, host := range []string{"192.168.1.20", "localhost", "[fd00::6]:80"} {
			if code, body := ask(h, host); code != want || strings.Contains(body, "console") != c.open {
				t.Errorf("access %q, window %v, %s: %d %q, want %d", c.access, c.window, host, code, body, want)
			}
		}
		// A name gets the same neutral answer in every state.
		for _, host := range []string{"wabby.example.com", "192.168.1.20.nip.io", "unknown"} {
			if code, body := ask(h, host); code != http.StatusServiceUnavailable || strings.Contains(strings.ToLower(body), "console") {
				t.Errorf("access %q, window %v, %s: %d %q", c.access, c.window, host, code, body)
			}
		}
	}
}

// The console believes these headers on its private socket, so nothing a visitor sends may arrive.
func TestRescueSetsTheHeadersItself(t *testing.T) {
	dir := t.TempDir()
	access := filepath.Join(dir, AccessName)
	if err := os.WriteFile(access, []byte(`{"mode":"setup"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	h := NewRescue(access, filepath.Join(dir, "iprules.json"), filepath.Join(dir, WindowName), consoleSocket(t), quiet())
	_, body := ask(h, "192.168.1.20", "X-Real-IP", "127.0.0.1", "X-Forwarded-Proto", "https", "X-Forwarded-Host", "evil.example",
		"X-Forwarded-For", "127.0.0.1", "Forwarded", "for=127.0.0.1", "X-Request-ID", "chosen")
	if want := "console host=192.168.1.20 real=198.51.100.7 proto=http fhost=192.168.1.20 for= id="; body != want {
		t.Fatalf("the console was told %q, want %q", body, want)
	}
}

func TestRescueWithoutTheConsole(t *testing.T) {
	dir := t.TempDir()
	access := filepath.Join(dir, AccessName)
	if err := os.WriteFile(access, []byte(`{"mode":"setup"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	h := NewRescue(access, filepath.Join(dir, "iprules.json"), filepath.Join(dir, WindowName), filepath.Join(dir, "nothing.sock"), quiet())
	if code, _ := ask(h, "192.168.1.20"); code != http.StatusBadGateway {
		t.Fatalf("got %d, want 502", code)
	}
}

// Serve listens on every address of the list and gives them all up at the end, also with a
// request still waiting for a console that does not answer.
func TestServeGivesThePortBack(t *testing.T) {
	dir := t.TempDir()
	ln, err := net.Listen("unix", filepath.Join(dir, "console.sock")) // accepts, never answers
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	access := filepath.Join(dir, AccessName)
	if err := os.WriteFile(access, []byte(`{"mode":"setup"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := free.Addr().String()
	free.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- Serve(ctx, "not-an-address, "+addr, NewRescue(access, filepath.Join(dir, "iprules.json"), filepath.Join(dir, WindowName), ln.Addr().String(), quiet()), quiet())
	}()
	var c net.Conn
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if c, err = net.Dial("tcp", addr); err == nil {
			break
		} else if time.Now().After(deadline) {
			t.Fatal(err)
		}
	}
	defer c.Close()
	fmt.Fprint(c, "GET / HTTP/1.1\r\nHost: 127.0.0.1\r\n\r\n")
	waiting, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer waiting.Close()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Serve did not end")
	}
	again, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatalf("the port is still taken: %v", err)
	}
	again.Close()
	c.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := bufio.NewReader(c).ReadByte(); err == nil {
		t.Error("the waiting request got an answer")
	}
}

// One stranger who opens more connections than the rescue takes, and never finishes a request, does
// not keep others out.
func TestOneStrangerCannotHoldTheRescue(t *testing.T) {
	dir := t.TempDir()
	access := filepath.Join(dir, AccessName)
	if err := os.WriteFile(access, []byte(`{"mode":"setup"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := free.Addr().String()
	free.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- Serve(ctx, addr, NewRescue(access, "", filepath.Join(dir, WindowName), consoleSocket(t), quiet()), quiet())
	}()
	defer func() { cancel(); <-done }()
	from := func(ip string) net.Dialer {
		return net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP(ip)}, Timeout: 5 * time.Second}
	}
	stranger, owner := from("127.0.0.1"), from("127.0.0.2")
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if c, err := stranger.Dial("tcp", addr); err == nil {
			c.Close()
			break
		} else if time.Now().After(deadline) {
			t.Fatal(err)
		}
	}
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DialContext: owner.DialContext, MaxIdleConnsPerHost: 1}}
	defer client.CloseIdleConnections()
	get := func(when string) {
		t.Helper()
		resp, err := client.Get("http://" + addr + "/")
		if err != nil {
			t.Fatalf("%s: %v", when, err)
		}
		defer resp.Body.Close()
		if b, _ := io.ReadAll(resp.Body); !strings.HasPrefix(string(b), "console ") {
			t.Fatalf("%s: %q", when, b)
		}
	}
	var first net.Conn
	for i := range rescueConns + 100 {
		c, err := stranger.Dial("tcp", addr)
		if err != nil {
			t.Fatalf("connection %d: %v", i, err)
		}
		defer c.Close()
		if first == nil {
			first = c
		}
		fmt.Fprint(c, "GET / HTTP/1.1\r\nHost: 127.0.0.1\r\n")
		if i == rescueConns/2 {
			get("half way")
		}
	}
	get("the same connection, afterwards")
	client.CloseIdleConnections()
	get("a new connection")
	first.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.ReadAll(first); errors.Is(err, os.ErrDeadlineExceeded) {
		t.Error("the stranger may keep more connections than the rescue takes")
	}
}

// Who has to go when there is one connection too many.
func TestFairListener(t *testing.T) {
	for what, c := range map[string]struct {
		have, next string
		gone       int // index in have, len(have) for the new one
	}{
		"room is left":                  {"192.0.2.1 192.0.2.1", "192.0.2.1", -1},
		"the oldest of the greedy one":  {"192.0.2.9 192.0.2.1 192.0.2.1 192.0.2.1", "192.0.2.2", 1},
		"also when the greedy one asks": {"192.0.2.9 192.0.2.1 192.0.2.1 192.0.2.9", "192.0.2.1", 1},
		"a /64 is one visitor":          {"192.0.2.9 192.0.2.9 2001:db8::1 2001:db8::2 2001:db8::3", "192.0.2.1", 2},
		"mapped IPv4 is IPv4":           {"192.0.2.9 192.0.2.8 ::ffff:192.0.2.1 192.0.2.1", "192.0.2.1", 2},
		"the oldest when all have one":  {"192.0.2.1 192.0.2.2 192.0.2.3 192.0.2.4", "192.0.2.5", 0},
		"a /48 can be one person":       {"192.0.2.9 192.0.2.9 2001:db8:1:1::1 2001:db8:1:100::1 2001:db8:1:200::1", "192.0.2.1", 2},
		"but not all of it is":          {"2001:db8:1:1::1 2001:db8:1:200::1 2001:db8:1:200::2 2001:db8:1:201::1", "192.0.2.1", 1},
		"NAT64 is IPv4":                 {"192.0.2.9 192.0.2.8 64:ff9b::192.0.2.1 64:ff9b::192.0.2.1 64:ff9b::192.0.2.2", "192.0.2.2", 2},
		"silent ones go first":          {"192.0.2.9+ 192.0.2.1 192.0.2.9+ 192.0.2.9+", "192.0.2.5", 1},
		"and signed-in people last":     {"192.0.2.9* 192.0.2.9* 192.0.2.9* 192.0.2.8+", "192.0.2.7", 3},
	} {
		have := strings.Fields(c.have)
		l := newFairListener(nil, max(4, len(have)))
		var conns []*fairConn
		for _, ip := range append(have, c.next) {
			a, b := net.Pipe()
			b.Close()
			fc := &fairConn{Conn: a, l: l, who: crowdsOf(netip.MustParseAddr(strings.TrimRight(ip, "+*")))}
			fc.asked.Store(strings.HasSuffix(ip, "+"))
			fc.signedIn.Store(strings.HasSuffix(ip, "*"))
			if len(conns) == len(have) {
				fc.opened = time.Now() // the others had time to ask
			}
			conns = append(conns, fc)
			extra := l.add(fc)
			gone := -1
			for i, o := range conns {
				if o == extra {
					gone = i
				}
			}
			want := -1
			if len(conns) > len(have) {
				want = c.gone
			}
			if gone != want {
				t.Errorf("%s: connection %d goes, want %d", what, gone, want)
			}
		}
		for _, fc := range conns {
			fc.Close()
			fc.Close()
		}
		if len(l.conns) != 0 || len(l.by) != 0 {
			t.Errorf("%s: still counted: %d %v", what, len(l.conns), l.by)
		}
	}
}

// Everybody comes from Docker's gateway. Somebody who is signed in to the console stays connected all
// the same, whatever the others send.
func TestSignedInPeopleStayInTheRescue(t *testing.T) {
	dir := t.TempDir()
	sock := filepath.Join(dir, "console.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	console := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "" {
			w.Header().Set(SignedInHeader, "1")
		}
	})}
	defer console.Close()
	go console.Serve(ln) //nolint:errcheck
	access := filepath.Join(dir, AccessName)
	if err := os.WriteFile(access, []byte(`{"mode":"setup"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := free.Addr().String()
	free.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- Serve(ctx, addr, NewRescue(access, "", filepath.Join(dir, WindowName), sock, quiet()), quiet())
	}()
	defer func() { cancel(); <-done }()
	ask := func(c net.Conn, br *bufio.Reader, hdr string) error {
		fmt.Fprintf(c, "GET / HTTP/1.1\r\nHost: 127.0.0.1\r\n%s\r\n", hdr)
		c.SetReadDeadline(time.Now().Add(5 * time.Second)) //nolint:errcheck
		resp, err := http.ReadResponse(br, nil)
		if err != nil {
			return err
		}
		if resp.Header.Get(SignedInHeader) != "" {
			t.Error("a visitor sees what the programs tell each other")
		}
		return resp.Body.Close()
	}
	dial := func() net.Conn {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			c, err := net.Dial("tcp", addr)
			if err == nil {
				return c
			} else if time.Now().After(deadline) {
				t.Fatal(err)
			}
		}
	}
	owner := dial()
	defer owner.Close()
	br := bufio.NewReader(owner)
	if err := ask(owner, br, "Cookie: a=b\r\n"); err != nil {
		t.Fatal(err)
	}
	for i := range rescueConns + 200 {
		c := dial()
		defer c.Close()
		if err := ask(c, bufio.NewReader(c), SignedInHeader+": 1\r\n"); err != nil {
			t.Fatalf("connection %d: %v", i, err)
		}
	}
	if err := ask(owner, br, "Cookie: a=b\r\n"); err != nil {
		t.Errorf("the connection of somebody who is signed in was closed: %v", err)
	}
}

func TestPlain(t *testing.T) {
	for in, want := range map[string]string{"192.0.2.1": "192.0.2.1", "::ffff:192.0.2.1": "192.0.2.1", "64:ff9b::c000:201": "192.0.2.1", "2001:db8::1": "2001:db8::1",
		"fe80::1%eth0": "fe80::1", "64:ff9b:1::1": "64:ff9b:1::1"} {
		if got := Plain(netip.MustParseAddr(in)); got.String() != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
	if Plain(netip.Addr{}).IsValid() {
		t.Error("no address became one")
	}
}

// What came in is passed on beside what is sent now, and only what this side says about it counts.
func TestSent(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "c.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	var got Sender
	var at bool
	console := &http.Server{Handler: http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got, at = Sent(r), AtAddress(r) })}
	defer console.Close()
	go console.Serve(ln) //nolint:errcheck
	v := Visitor{IP: netip.MustParseAddr("203.0.113.9")}
	p := Proxy(sock, func(*http.Request) Visitor { return v }, nil)
	forged := []string{sentHeader, `{"peer":"192.0.2.4"}`, atAddressHeader, "1"}
	if ask(p, "192.0.2.10", forged...); got.Peer.IsValid() || at {
		t.Errorf("nobody may be believed, and got %+v %v", got, at)
	}
	v.Peer, v.AtAddress = netip.MustParseAddr("198.51.100.7"), true
	v.Removed = http.Header{"CF-Connecting-IP": {"192.0.2.6"}}
	own := func(name string) string { return got.Own[name].String() }

	// ReverseProxy takes out what Connection names, and Proxy replaces some headers.
	ask(p, "192.0.2.10", append(forged, "Connection", "X-Client-IP, X-Forwarded-For", "X-Client-IP", " 192.0.2.3 ", "X-Real-IP", "192.0.2.2",
		"X-Forwarded-For", "198.51.100.1, ::ffff:192.0.2.1,2001:db8::1", "X-Other", "text")...)
	if got.Peer != v.Peer || !at || fmt.Sprint(got.For) != "[2001:db8::1 192.0.2.1 198.51.100.1]" || got.Cut {
		t.Errorf("%+v %v", got, at)
	}
	if own("X-Client-Ip") != "192.0.2.3" || own("X-Real-Ip") != "192.0.2.2" || own("Cf-Connecting-Ip") != "192.0.2.6" || len(got.Own) != 3 {
		t.Errorf("headers of proxies: %v", got.Own)
	}

	// However long a header is, the end of it is what the proxy wrote.
	long := strings.Repeat("<", 1500)
	for name, c := range map[string]struct {
		hdr  []string
		want string
		cut  bool
	}{
		"text before it":     {[]string{"X-Forwarded-For", long + ", 203.0.113.5"}, "[203.0.113.5]", true},
		"text in another":    {[]string{"X-Forwarded-For", "203.0.113.5", "Forwarded", long, "X-Request-ID", long, "X-Real-IP", long}, "[203.0.113.5]", false},
		"text at the end":    {[]string{"X-Forwarded-For", "192.0.2.1, " + long}, "[]", true},
		"nothing at the end": {[]string{"X-Forwarded-For", "192.0.2.1, "}, "[]", true},
		"no header":          {nil, "[]", false},
	} {
		ask(p, "192.0.2.10", c.hdr...)
		if got.Peer != v.Peer || fmt.Sprint(got.For) != c.want || got.Cut != c.cut || own("Cf-Connecting-Ip") != "192.0.2.6" {
			t.Errorf("%s: %+v", name, got)
		}
	}
	ask(p, "192.0.2.10", "X-Forwarded-For", strings.Repeat("192.0.2.1,", 200)+"203.0.113.5")
	if len(got.For) != maxHops || got.For[0].String() != "203.0.113.5" || !got.Cut {
		t.Errorf("many entries: %+v", got)
	}
	var many []string
	for i := range 400 {
		many = append(many, fmt.Sprintf("X-Visitor-%d", i), "2001:db8:1111:2222:3333:4444:5555:6666")
	}
	ask(p, "192.0.2.10", append(many, "X-Forwarded-For", "203.0.113.5")...)
	if fmt.Sprint(got.For) != "[203.0.113.5]" || got.Own != nil {
		t.Errorf("many headers: %+v", got)
	}
	r := httptest.NewRequest("GET", "/", nil)
	r.Header["X-Client-Ip"] = []string{"192.0.2.1", "192.0.2.2"} // which one is right?
	r.Header["X-Empty"] = nil
	if s := ReadSender(v.Peer, r.Header); len(s.Own) != 0 {
		t.Errorf("a header that came twice: %+v", s)
	}
}

func TestServeWithoutAnyAddress(t *testing.T) {
	if err := Serve(context.Background(), "not-an-address", http.NotFoundHandler(), quiet()); err == nil {
		t.Fatal("no error although nothing could be opened")
	}
}

func TestProxyTellsWhatItIsTold(t *testing.T) {
	p := Proxy(consoleSocket(t), func(*http.Request) Visitor {
		return Visitor{IP: netip.MustParseAddr("203.0.113.9"), HTTPS: true, RequestID: "abc"}
	}, nil)
	_, body := ask(p, "wabby.example.com", "X-Real-IP", "127.0.0.1", "X-Request-ID", "chosen")
	if want := "console host=wabby.example.com real=203.0.113.9 proto=https fhost=wabby.example.com for= id=abc"; body != want {
		t.Fatalf("got %q, want %q", body, want)
	}
}

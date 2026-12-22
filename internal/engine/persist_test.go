package engine

import (
	"context"
	"encoding/json"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/config"
	"github.com/fahed-alhammadi/wabby/internal/control"
)

// Saving the stats (at shutdown) and the live display read the buckets while requests still finish and
// count into them. The copies they hand out must not share memory with the live buckets; run with -race.
func TestStatsCopiesDoNotShareMemoryWithLiveBuckets(t *testing.T) {
	s := newStats()
	path := filepath.Join(t.TempDir(), pendingStatsFile)
	info := &reqInfo{SiteID: "site", RouteID: "route", ClientIP: netip.MustParseAddr("203.0.113.7")}
	s.record(info, 200, 10, time.Millisecond, false)

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 2000; i++ {
			s.record(info, 200, 10, time.Duration(i%50)*time.Millisecond, false)
		}
	}()
	for i := 0; i < 200; i++ {
		if err := s.save(path); err != nil {
			t.Fatal(err)
		}
		if _, err := json.Marshal(s.current()); err != nil {
			t.Fatal(err)
		}
	}
	<-done
}

func TestStatsNotCollectedYetSurviveARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), pendingStatsFile)
	s := newStats()
	info := &reqInfo{SiteID: "s1", RouteID: "r1", ClientIP: netip.MustParseAddr("192.0.2.7")}
	for i := 0; i < 3; i++ {
		s.record(info, 200, 100, 5*time.Millisecond, false)
	}
	if err := s.save(path); err != nil {
		t.Fatal(err)
	}
	again := newStats()
	if n := again.load(path); n != 1 {
		t.Fatalf("loaded %d buckets, want 1", n)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("the file stays after loading, so a crash could count the requests twice")
	}
	minute := time.Now().Unix() / 60
	again.mu.Lock()
	b := again.minutes[minute]["s1\x00r1"]
	again.mu.Unlock()
	if b == nil || b.Requests != 3 || b.BytesOut != 300 {
		t.Fatalf("bucket after the restart: %+v", b)
	}
	// New requests in the same minute add to it.
	again.record(info, 200, 100, time.Millisecond, false)
	if b.Requests != 4 {
		t.Errorf("requests after one more: %d", b.Requests)
	}
}

func TestAutomaticBansSurviveARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), bansFile)
	b := newBanList()
	cfg := &config.AutoBan{Threshold: 2, WindowSec: 60, BanSec: 600}
	bad := netip.MustParseAddr("198.51.100.9")
	b.offence(bad, cfg)
	if b.offence(bad, cfg) == 0 {
		t.Fatal("no ban after the threshold")
	}
	// An ended ban is not brought back.
	b.mu.Lock()
	b.bans[banKey(netip.MustParseAddr("198.51.100.10"))] = time.Now().Add(-time.Minute)
	b.mu.Unlock()
	if err := b.save(path); err != nil {
		t.Fatal(err)
	}
	again := newBanList()
	if n := again.load(path); n != 1 {
		t.Fatalf("loaded %d bans, want 1", n)
	}
	if !again.banned(bad) {
		t.Error("the banned address is let in after the restart")
	}
}

func TestLiveLogIsFilledFromTheFileAfterARestart(t *testing.T) {
	dir := t.TempDir()
	f, err := os.Create(filepath.Join(dir, "access.log"))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < logRingSize+50; i++ {
		b, _ := json.Marshal(control.LogEntry{Seq: uint64(i + 1), Time: time.Now(), Host: "a.test", Path: "/" + string(rune('a'+i%26)), Status: 200})
		f.Write(append(b, '\n'))
	}
	f.WriteString("not json\n")
	f.Close()
	l := newAccessLogger(dir)
	defer l.close()
	if n := l.preload(filepath.Join(dir, "access.log")); n != logRingSize {
		t.Fatalf("preloaded %d entries, want %d", n, logRingSize)
	}
	got := l.after(0, 0)
	if len(got) != logRingSize || got[0].Seq != 1 || got[len(got)-1].Seq != logRingSize {
		t.Fatalf("ring after preload: %d entries, seq %d..%d", len(got), got[0].Seq, got[len(got)-1].Seq)
	}
	// New requests continue the numbering.
	l.log(control.LogEntry{Time: time.Now(), Host: "a.test", Path: "/new"})
	waitUntil(t, func() bool { return len(l.after(logRingSize, 0)) == 1 })
}

func waitUntil(t *testing.T, cond func() bool) {
	t.Helper()
	for i := 0; i < 100; i++ {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("timed out")
}

func TestAccessLogFilesOlderThanTheLimitAreRemoved(t *testing.T) {
	dir := t.TempDir()
	clock := time.Date(2026, 12, 1, 10, 0, 0, 0, time.Local)
	r := newRotatingFile(dir, "access.log", 50, 10)
	r.now = func() time.Time { return clock }
	r.setLimits(50, 10, 3)
	base := filepath.Join(dir, "access.log")
	write := func() {
		if err := r.write([]byte("line\n")); err != nil {
			t.Fatal(err)
		}
	}
	// One day after another: each day starts a new file.
	for day := 0; day < 6; day++ {
		write()
		os.Chtimes(base, clock, clock)
		clock = clock.Add(24 * time.Hour)
	}
	write()
	r.close()
	// Files from 2026-12-01 .. 12-06 are .6 .. .1; the clock is 12-07. Kept: newer than 12-04 10:00.
	for i, want := range map[int]bool{1: true, 2: true, 3: true, 4: false, 5: false, 6: false} {
		_, err := os.Stat(base + "." + strconv.Itoa(i))
		if (err == nil) != want {
			t.Errorf("access.log.%d kept=%v, want %v", i, err == nil, want)
		}
	}
	if _, err := os.Stat(base); err != nil {
		t.Errorf("the current file is gone: %v", err)
	}

	// Without an age limit the file is not split by day.
	dir2 := t.TempDir()
	r2 := newRotatingFile(dir2, "access.log", 50, 10)
	r2.now = func() time.Time { return clock }
	r2.write([]byte("a\n"))
	clock = clock.Add(48 * time.Hour)
	r2.write([]byte("b\n"))
	r2.close()
	if _, err := os.Stat(filepath.Join(dir2, "access.log.1")); err == nil {
		t.Error("a new file was started without an age limit")
	}
}

// bansOnDisk reads the saved bans the way the next start does.
func bansOnDisk(t *testing.T, dir string) *banList {
	t.Helper()
	b := newBanList()
	b.load(filepath.Join(dir, "state", bansFile))
	return b
}

// A ban is written to disk a few seconds after it happens, so it survives an engine that is
// killed or loses power and never gets to shut down.
func TestAutomaticBansAreSavedWithoutAShutdown(t *testing.T) {
	old := banSaveInterval
	banSaveInterval = 50 * time.Millisecond
	t.Cleanup(func() { banSaveInterval = old })
	te := newTestEngine(t)
	cfg := &config.AutoBan{Threshold: 1, WindowSec: 60, BanSec: 600}
	bad := netip.MustParseAddr("198.51.100.20")
	te.bans.offence(bad, cfg)
	deadline := time.Now().Add(3 * time.Second)
	for !bansOnDisk(t, te.dir).banned(bad) {
		if time.Now().After(deadline) {
			t.Fatal("the ban was not saved while the engine runs")
		}
		time.Sleep(20 * time.Millisecond)
	}
	// Lifting a ban is saved too.
	te.bans.unban(bad)
	deadline = time.Now().Add(3 * time.Second)
	for bansOnDisk(t, te.dir).banned(bad) {
		if time.Now().After(deadline) {
			t.Fatal("the lifted ban is still on disk")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Stopping saves the bans before waiting for running requests: a connection that never ends
// used to keep the engine waiting until the container killed it, and the bans were lost.
func TestAutomaticBansAreSavedBeforeWaitingForRequests(t *testing.T) {
	old := banSaveInterval
	banSaveInterval = time.Hour // only the shutdown saves here
	t.Cleanup(func() { banSaveInterval = old })
	te := newTestEngine(t)
	bad := netip.MustParseAddr("198.51.100.21")
	te.bans.offence(bad, &config.AutoBan{Threshold: 1, WindowSec: 60, BanSec: 600})

	// A request that never finishes arriving keeps the connection busy.
	c, err := net.Dial("tcp", te.Addr("http"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.Write([]byte("GET / HTTP/1.1\r\nHost: slow.test\r\n"))
	time.Sleep(100 * time.Millisecond)

	done := make(chan struct{})
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		te.Shutdown(ctx)
		close(done)
	}()
	deadline := time.Now().Add(2 * time.Second)
	for !bansOnDisk(t, te.dir).banned(bad) {
		if time.Now().After(deadline) {
			t.Fatal("the bans were not saved while the engine waits for a running request")
		}
		time.Sleep(20 * time.Millisecond)
	}
	c.Close()
	<-done
}

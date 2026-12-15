package engine

import (
	"encoding/json"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/config"
	"github.com/fahed-alhammadi/wabby/internal/control"
)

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
	if !b.offence(bad, cfg) {
		t.Fatal("no ban after the threshold")
	}
	// An ended ban is not brought back.
	b.mu.Lock()
	b.bans[netip.MustParseAddr("198.51.100.10")] = time.Now().Add(-time.Minute)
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

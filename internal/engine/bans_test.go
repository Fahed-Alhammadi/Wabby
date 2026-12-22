package engine

import (
	"context"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/config"
	"github.com/fahed-alhammadi/wabby/internal/control"
)

func TestBanCoversTheIPv6Range(t *testing.T) {
	b, cfg := newBanList(), &config.AutoBan{Threshold: 2, WindowSec: 60, BanSec: 600}
	a := netip.MustParseAddr
	b.offence(a("2001:db8:1:2::1"), cfg)
	if d := b.offence(a("2001:db8:1:2::ffff"), cfg); d != 10*time.Minute {
		t.Fatalf("two addresses of one /64 count together: %v", d)
	}
	if !b.banned(a("2001:db8:1:2:aaaa::7")) || b.banned(a("2001:db8:1:3::1")) {
		t.Error("the ban must cover this /64 and no other")
	}
	if got := b.list()[0].IP; got != "2001:db8:1:2::/64" {
		t.Errorf("shown as %q", got)
	}
	b.unban(a("2001:db8:1:2::9"))
	if b.banned(a("2001:db8:1:2::1")) {
		t.Error("lifting with any address of the range must work")
	}
	b.offence(a("198.51.100.9"), cfg)
	b.offence(a("::ffff:198.51.100.9"), cfg)
	if !b.banned(a("198.51.100.9")) || b.banned(a("198.51.100.10")) || b.list()[0].IP != "198.51.100.9" {
		t.Error("IPv4 stays one address")
	}
}

func TestOldBanFileLoads(t *testing.T) {
	path := filepath.Join(t.TempDir(), bansFile)
	until := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	os.WriteFile(path, []byte(`[{"ip":"2001:db8::5","until":"`+until+`"},{"ip":"192.0.2.1","until":"`+until+`"}]`), 0o600)
	b := newBanList()
	if n := b.load(path); n != 2 || !b.banned(netip.MustParseAddr("2001:db8::77")) {
		t.Fatalf("loaded %d", n)
	}
	// What this version writes, a range included, is read back too.
	if err := b.save(path); err != nil {
		t.Fatal(err)
	}
	again := newBanList()
	if n := again.load(path); n != 2 || !again.banned(netip.MustParseAddr("2001:db8::78")) {
		t.Fatalf("read back %d", n)
	}
}

func TestUnbanOverTheControlSocket(t *testing.T) {
	te := newTestEngine(t)
	cfg := &config.AutoBan{Threshold: 1, WindowSec: 60, BanSec: 600}
	ip := netip.MustParseAddr("2001:db8:1:2::1")
	c := control.NewClient(filepath.Join(te.dir, "ctl", "control.sock"))
	for sent, ok := range map[string]bool{"2001:db8:1:2::/64": true, "2001:db8:1:2::9": true, "x": false} {
		te.bans.offence(ip, cfg)
		err := c.Unban(context.Background(), sent)
		if (err == nil) != ok || te.bans.banned(ip) == ok {
			t.Errorf("%s: error %v, banned is %v", sent, err, te.bans.banned(ip))
		}
	}
}

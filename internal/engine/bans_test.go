package engine

import (
	"context"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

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

// A wrong password on a protected website counts towards the ban of the profile. A request
// without credentials (every browser sends one first) and a right password never do.
func TestWrongPasswordsLeadToABan(t *testing.T) {
	hash, _ := bcrypt.GenerateFromPassword([]byte("correct horse"), bcrypt.MinCost)
	start := func(t *testing.T, ban *config.AutoBan) (*testEngine, func(pass string) int) {
		te := newTestEngine(t)
		up := echoUpstream(t)
		p := profile("std", "off")
		p.AutoBan = ban
		te.apply(shieldSnapshot(te, up.URL, p, func(s *config.Snapshot) {
			s.AccessPolicies = []config.AccessPolicy{{ID: "team", Name: "team", Type: "basic", Realm: "Team",
				Users: []config.BasicUser{{Username: "jane", Hash: string(hash)}}}}
			s.Sites[0].AccessPolicyID = "team"
		}))
		return te, func(pass string) int {
			req, _ := http.NewRequest("GET", "http://s.test/private", nil)
			if pass != "" {
				req.SetBasicAuth("jane", pass)
			}
			resp, err := te.client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			return resp.StatusCode
		}
	}
	times := func(n int, get func(string) int, pass string, want int) {
		t.Helper()
		for i := 0; i < n; i++ {
			if code := get(pass); code != want {
				t.Fatalf("password %q, request %d: %d, want %d", pass, i+1, code, want)
			}
		}
	}
	const right = "correct horse"

	te, get := start(t, &config.AutoBan{Threshold: 4, WindowSec: 60, BanSec: 60})
	times(10, get, "", 401)
	times(10, get, right, 200)
	times(3, get, "wrong", 401)
	times(1, get, right, 200)
	if n := te.Status().ActiveBans; n != 0 {
		t.Fatalf("%d bans below the threshold", n)
	}
	times(1, get, "wrong", 401)
	times(1, get, right, 403)
	if n := te.Status().ActiveBans; n != 1 {
		t.Errorf("%d bans, want 1", n)
	}

	// Attempts the sign-in limit refuses (429, after 10 in a minute) count too.
	_, get = start(t, &config.AutoBan{Threshold: 12, WindowSec: 60, BanSec: 60})
	times(10, get, "wrong", 401)
	times(2, get, "wrong", 429)
	times(1, get, "wrong", 403)

	te, get = start(t, &config.AutoBan{Threshold: 4, WindowSec: 60, BanSec: 60})
	if err := te.SetIPRules([]config.IPRule{{ID: "office", CIDR: "127.0.0.1", Action: "allow"}}); err != nil {
		t.Fatal(err)
	}
	times(6, get, "wrong", 401)
	times(1, get, right, 200)

	_, get = start(t, nil) // no automatic bans in this profile
	times(6, get, "wrong", 401)
	times(1, get, right, 200)
}

// banAgain lets the current ban end, moves the clock on and earns the next ban.
func banAgain(b *banList, clock *time.Time, wait time.Duration, cfg *config.AutoBan) time.Duration {
	*clock = clock.Add(wait)
	return b.offence(netip.MustParseAddr("198.51.100.9"), cfg)
}

func clockedBans() (*banList, *time.Time) {
	b, clock := newBanList(), time.Now()
	b.now = func() time.Time { return clock }
	return b, &clock
}

func TestRepeatedBansGetLonger(t *testing.T) {
	cfg := &config.AutoBan{Threshold: 1, WindowSec: 60, BanSec: 3600, Escalate: true}
	b, clock := clockedBans()
	last := time.Duration(0)
	for i, want := range []time.Duration{time.Hour, 2 * time.Hour, 4 * time.Hour, 8 * time.Hour} {
		if last = banAgain(b, clock, last+time.Second, cfg); last != want {
			t.Fatalf("ban %d: %v, want %v", i+1, last, want)
		}
	}
	for i := 0; i < 70; i++ { // enough to overflow a plain shift
		last = banAgain(b, clock, last+time.Second, cfg)
	}
	if last != 720*time.Hour {
		t.Errorf("the longest ban is %v, want 30 days", last)
	}

	// Forgotten 30 days after the last ban ended, not before.
	for wait, want := range map[time.Duration]time.Duration{29 * 24 * time.Hour: 2 * time.Hour, 30*24*time.Hour + time.Second: time.Hour} {
		b, clock := clockedBans()
		first := banAgain(b, clock, 0, cfg)
		if got := banAgain(b, clock, first+wait, cfg); got != want {
			t.Errorf("after %v: %v, want %v", wait, got, want)
		}
	}
}

func TestBanLengthWithoutEscalationAndBeyondTheCap(t *testing.T) {
	b, clock := clockedBans()
	plain := &config.AutoBan{Threshold: 1, WindowSec: 60, BanSec: 3600}
	for i := 0; i < 3; i++ {
		if d := banAgain(b, clock, 2*time.Hour, plain); d != time.Hour {
			t.Errorf("without escalation: %v", d)
		}
	}
	if len(b.history) != 0 {
		t.Error("a profile without escalation keeps no history")
	}
	long := &config.AutoBan{Threshold: 1, WindowSec: 60, BanSec: 60 * 86400, Escalate: true}
	for i := 0; i < 2; i++ {
		if d := banAgain(b, clock, 61*24*time.Hour, long); d != 60*24*time.Hour {
			t.Errorf("a ban is never shorter than the profile says: %v", d)
		}
	}
}

func TestBanHistoryIsClearedByHandAndBounded(t *testing.T) {
	cfg := &config.AutoBan{Threshold: 1, WindowSec: 60, BanSec: 3600, Escalate: true}
	b, clock := clockedBans()
	banAgain(b, clock, 0, cfg)
	banAgain(b, clock, 2*time.Hour, cfg)
	b.unban(netip.MustParseAddr("198.51.100.9"))
	if d := banAgain(b, clock, time.Second, cfg); d != time.Hour {
		t.Errorf("after lifting by hand: %v", d)
	}

	b, clock = clockedBans()
	for i := 0; i < banListMax; i++ {
		b.history[netip.PrefixFrom(netip.AddrFrom4([4]byte{10, byte(i >> 16), byte(i >> 8), byte(i)}), 32)] = banHistory{1, *clock}
	}
	if d := banAgain(b, clock, time.Second, cfg); d != time.Hour || len(b.history) > banListMax {
		t.Errorf("full history: ban %v, %d entries", d, len(b.history))
	}
}

func TestBanHistorySurvivesARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), bansFile)
	cfg := &config.AutoBan{Threshold: 1, WindowSec: 60, BanSec: 3600, Escalate: true}
	b, clock := clockedBans()
	banAgain(b, clock, 0, cfg)
	banAgain(b, clock, 2*time.Hour, cfg)
	*clock = clock.Add(3 * time.Hour) // the second ban, two hours long, is over
	if err := b.save(path); err != nil {
		t.Fatal(err)
	}
	again := newBanList()
	again.now = b.now
	if n := again.load(path); n != 0 {
		t.Errorf("%d active bans, want 0", n)
	}
	if d := banAgain(again, clock, 0, cfg); d != 4*time.Hour {
		t.Errorf("the third ban after a restart: %v, want 4h", d)
	}
}

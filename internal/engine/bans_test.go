package engine

import (
	"context"
	"fmt"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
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

// A page of a protected app asks for dozens of files at once. When the password is not
// remembered (first visit, after five minutes, after a publish) all of them must pass.
func TestRightPasswordInParallelIsNeverPunished(t *testing.T) {
	te := newTestEngine(t)
	up := echoUpstream(t)
	hash, _ := bcrypt.GenerateFromPassword([]byte("correct horse"), bcrypt.DefaultCost)
	p := profile("std", "off")
	p.AutoBan = &config.AutoBan{Threshold: 4, WindowSec: 60, BanSec: 60}
	te.apply(shieldSnapshot(te, up.URL, p, func(s *config.Snapshot) {
		pol := config.AccessPolicy{ID: "team", Name: "team", Type: "basic", Realm: "Team"}
		for i := 0; i < 14; i++ {
			pol.Users = append(pol.Users, config.BasicUser{Username: fmt.Sprintf("user%d", i), Hash: string(hash)})
		}
		s.AccessPolicies = []config.AccessPolicy{pol}
		s.Sites[0].AccessPolicyID = "team"
	}))
	parallel := func(n int, user func(int) string, pass string) map[int]int {
		codes, mu, wg := map[int]int{}, sync.Mutex{}, sync.WaitGroup{}
		for i := 0; i < n; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				req, _ := http.NewRequest("GET", "http://s.test/private", nil)
				req.SetBasicAuth(user(i), pass)
				resp, err := te.client().Do(req)
				if err != nil {
					t.Error(err)
					return
				}
				resp.Body.Close()
				mu.Lock()
				codes[resp.StatusCode]++
				mu.Unlock()
			}()
		}
		wg.Wait()
		return codes
	}
	if got := parallel(40, func(int) string { return "user0" }, "correct horse"); got[200] != 40 {
		t.Errorf("one person, 40 requests at once: %v", got)
	}
	// Many people behind one address. A few may be asked to wait, but nobody is banned.
	parallel(56, func(i int) string { return fmt.Sprintf("user%d", i%14) }, "correct horse")
	if n := te.Status().ActiveBans; n != 0 {
		t.Fatalf("%d bans for right passwords", n)
	}
	// Right passwords use nothing up: the next person gets in.
	if got := parallel(1, func(int) string { return "user13" }, "correct horse"); got[200] != 1 {
		t.Errorf("afterwards: %v", got)
	}
}

func TestOneBurstIsOneBan(t *testing.T) {
	b, clock := clockedBans()
	cfg := &config.AutoBan{Threshold: 2, WindowSec: 60, BanSec: 3600, Escalate: true}
	ip := netip.MustParseAddr("198.51.100.9")
	bans := 0
	for i := 0; i < 50; i++ {
		if b.offence(ip, cfg) > 0 {
			bans++
		}
	}
	if bans != 1 || b.history[banKey(ip)].count != 1 {
		t.Errorf("%d bans, history %+v", bans, b.history[banKey(ip)])
	}
	*clock = clock.Add(59 * time.Minute)
	if !b.banned(ip) {
		t.Error("the ban ended early")
	}
	*clock = clock.Add(2 * time.Minute)
	if b.banned(ip) {
		t.Error("the ban lasts longer than the profile says")
	}
}

// An address with an allow rule collects no hidden ban that starts when the rule goes away.
func TestAllowedAddressCollectsNoBan(t *testing.T) {
	te := newTestEngine(t)
	up := echoUpstream(t)
	hash, _ := bcrypt.GenerateFromPassword([]byte("correct horse"), bcrypt.MinCost)
	p := profile("std", "off")
	p.AutoBan = &config.AutoBan{Threshold: 3, WindowSec: 60, BanSec: 600, Escalate: true}
	te.apply(shieldSnapshot(te, up.URL, p, func(s *config.Snapshot) {
		s.AccessPolicies = []config.AccessPolicy{{ID: "team", Name: "team", Type: "basic", Users: []config.BasicUser{{Username: "jane", Hash: string(hash)}}}}
		s.Sites[0].AccessPolicyID = "team"
	}))
	if err := te.SetIPRules([]config.IPRule{{ID: "office", CIDR: "127.0.0.1", Action: "allow"}}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 8; i++ {
		req, _ := http.NewRequest("GET", "http://s.test/private", nil)
		req.SetBasicAuth("jane", "wrong")
		if resp, err := te.client().Do(req); err == nil {
			resp.Body.Close()
		}
	}
	if n := te.Status().ActiveBans; n != 0 {
		t.Errorf("%d hidden bans", n)
	}
}

// The console shows a flag next to each ban, so the list names the country when it is known.
func TestBansNameTheirCountry(t *testing.T) {
	te := newTestEngine(t)
	path := filepath.Join(te.geo.dir, "countries.mmdb")
	writeCountryDB(t, path, map[string]string{"198.51.100.0/24": "NL", "2001:db8::/32": "AE"})
	cfg := &config.AutoBan{Threshold: 1, WindowSec: 60, BanSec: 600}
	for _, ip := range []string{"198.51.100.9", "2001:db8:1:2::5", "192.0.2.1"} {
		te.bans.offence(netip.MustParseAddr(ip), cfg)
	}
	client := control.NewClient(te.opt.ControlSocket)
	countries := func() map[string]string {
		t.Helper()
		bans, err := client.Bans(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, b := range bans {
			out[b.IP] = b.Country
		}
		return out
	}
	want := func(nl, ae string) {
		t.Helper()
		got := countries()
		if len(got) != 3 || got["198.51.100.9"] != nl || got["2001:db8:1:2::/64"] != ae || got["192.0.2.1"] != "" {
			t.Errorf("countries %v", got)
		}
	}
	want("", "") // country lookup is off
	te.geo.load(path, te.log)
	want("NL", "AE")
	// The same lookup for a list of addresses, as Insights needs it.
	got, err := client.Countries(context.Background(), []string{"198.51.100.7", "192.0.2.1", "not an address"})
	if err != nil || len(got) != 1 || got["198.51.100.7"] != "NL" {
		t.Errorf("countries of a list: %v %v", got, err)
	}
}

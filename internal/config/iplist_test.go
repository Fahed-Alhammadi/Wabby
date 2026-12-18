package config

import (
	"math/rand/v2"
	"net/netip"
	"testing"
)

func TestParseIPListText(t *testing.T) {
	in := []byte(`# Cloudflare
173.245.48.0/20
103.21.244.0/22   # comment after
 2400:cb00::/32
1.2.3.4,extra
5.6.7.8	12
; another comment
// and another
not-an-address
0.0.0.0/0
::/8
173.245.48.0/20
::ffff:9.9.9.9
`)
	res := ParseIPList(in)
	want := []string{"1.2.3.4/32", "5.6.7.8/32", "9.9.9.9/32", "103.21.244.0/22", "173.245.48.0/20", "2400:cb00::/32"}
	if len(res.Prefixes) != len(want) {
		t.Fatalf("got %v", res.Prefixes)
	}
	for i, w := range want {
		if res.Prefixes[i].String() != w {
			t.Errorf("entry %d = %s, want %s", i, res.Prefixes[i], w)
		}
	}
	if res.Invalid != 1 || res.TooWide != 2 {
		t.Errorf("invalid %d, too wide %d", res.Invalid, res.TooWide)
	}
}

func TestParseIPListJSON(t *testing.T) {
	in := []byte(`{"creationTime":"2026-12-01","prefixes":[{"ipv4Prefix":"66.249.64.0/27"},{"ipv6Prefix":"2001:4860:4801:10::/64"}],"note":"12"}`)
	res := ParseIPList(in)
	if len(res.Prefixes) != 2 || res.Prefixes[0].String() != "66.249.64.0/27" {
		t.Fatalf("got %v", res.Prefixes)
	}
}

func TestIPSet(t *testing.T) {
	ps := []netip.Prefix{
		netip.MustParsePrefix("10.0.0.0/8"),
		netip.MustParsePrefix("10.1.0.0/16"), // inside the first
		netip.MustParsePrefix("192.168.1.0/24"),
		netip.MustParsePrefix("192.168.2.0/24"), // touches the one before
		netip.MustParsePrefix("203.0.113.7/32"),
		netip.MustParsePrefix("255.255.255.255/32"),
		netip.MustParsePrefix("2001:db8::/32"),
		netip.MustParsePrefix("2001:db8:1::/48"),
		netip.MustParsePrefix("ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff/128"),
		netip.MustParsePrefix("fe80::/64"),
	}
	s := NewIPSet(ps)
	if s.Ranges() != 7 {
		t.Errorf("ranges = %d, want 7", s.Ranges())
	}
	cases := map[string]bool{
		"10.0.0.0": true, "10.255.255.255": true, "11.0.0.0": false, "9.255.255.255": false,
		"192.168.1.0": true, "192.168.2.255": true, "192.168.3.0": false, "192.168.0.255": false,
		"203.0.113.7": true, "203.0.113.8": false, "255.255.255.255": true, "0.0.0.0": false,
		"2001:db8::1": true, "2001:db8:ffff:ffff::": true, "2001:db9::": false,
		"ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff": true, "fe80::1": true, "fe80:0:0:1::": false,
		"::ffff:10.1.2.3": true, "::": false,
	}
	for a, want := range cases {
		if got := s.Contains(netip.MustParseAddr(a)); got != want {
			t.Errorf("Contains(%s) = %v, want %v", a, got, want)
		}
	}
	var none *IPSet
	if none.Contains(netip.MustParseAddr("1.1.1.1")) {
		t.Error("a nil set holds nothing")
	}
}

// The set must agree with a plain scan over the prefixes for random lists and addresses.
func TestIPSetAgreesWithScan(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for round := 0; round < 50; round++ {
		var ps []netip.Prefix
		for i := 0; i < 200; i++ {
			if r.IntN(2) == 0 {
				a := netip.AddrFrom4([4]byte{byte(r.IntN(4)), byte(r.IntN(256)), byte(r.IntN(256)), byte(r.IntN(256))})
				ps = append(ps, netip.PrefixFrom(a, 12+r.IntN(21)).Masked())
			} else {
				var b [16]byte
				b[0], b[1], b[2] = 0x20, 0x01, byte(r.IntN(4))
				b[3], b[8] = byte(r.IntN(256)), byte(r.IntN(256))
				ps = append(ps, netip.PrefixFrom(netip.AddrFrom16(b), 20+r.IntN(100)).Masked())
			}
		}
		s := NewIPSet(ps)
		for i := 0; i < 2000; i++ {
			var a netip.Addr
			if r.IntN(2) == 0 {
				a = netip.AddrFrom4([4]byte{byte(r.IntN(4)), byte(r.IntN(256)), byte(r.IntN(256)), byte(r.IntN(256))})
			} else {
				var b [16]byte
				b[0], b[1], b[2] = 0x20, 0x01, byte(r.IntN(4))
				b[3], b[8], b[15] = byte(r.IntN(256)), byte(r.IntN(256)), byte(r.IntN(256))
				a = netip.AddrFrom16(b)
			}
			want := false
			for _, p := range ps {
				want = want || p.Contains(a)
			}
			if got := s.Contains(a); got != want {
				t.Fatalf("round %d: Contains(%s) = %v, want %v", round, a, got, want)
			}
		}
	}
}

func BenchmarkIPSetMillion(b *testing.B) {
	ps := make([]netip.Prefix, 0, 1_000_000)
	for i := 0; i < 1_000_000; i++ {
		ps = append(ps, netip.PrefixFrom(netip.AddrFrom4([4]byte{byte(i >> 16), byte(i >> 8), byte(i), 1}), 32))
	}
	s := NewIPSet(ps)
	a := netip.MustParseAddr("8.8.8.8")
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s.Contains(a)
	}
}

func TestParseIPListJSONLines(t *testing.T) {
	in := []byte("{\"cidr\":\"1.10.16.0/20\",\"sblid\":\"SBL256894\",\"rir\":\"apnic\"}\n{\"cidr\":\"2001:678:254::/48\",\"sblid\":\"SBL1\"}\n{\"type\":\"metadata\",\"timestamp\":1766000000}\n")
	res := ParseIPList(in)
	if len(res.Prefixes) != 2 || res.Invalid != 1 {
		t.Fatalf("got %v, invalid %d", res.Prefixes, res.Invalid)
	}
}

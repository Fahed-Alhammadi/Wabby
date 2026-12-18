package config

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"net/netip"
	"slices"
	"strings"
)

// IP lists are sets of addresses and ranges that IP rules, custom rules and CDN groups refer to
// by ID. The console keeps them (pasted, or downloaded from an address on a schedule) and pushes
// them to the engine apart from the configuration, like IP rules: a list of a million entries
// does not belong in every revision.

// MaxIPListEntries is the most addresses and ranges one list may hold.
const MaxIPListEntries = 1_000_000

// MaxIPLists is the most lists that can exist.
const MaxIPLists = 64

// Widest ranges a list may hold. Anything wider is skipped: a list that suddenly contained
// 0.0.0.0/0 would block, or trust, the whole internet.
const (
	MinListBits4 = 8
	MinListBits6 = 16
)

// IPListParse is what was read from the text of a list.
type IPListParse struct {
	Prefixes []netip.Prefix
	Invalid  int // lines that are not an address or range
	TooWide  int // ranges wider than /8 (IPv4) or /16 (IPv6)
	TooMany  bool
}

// ParseIPList reads a list of addresses and ranges. It takes plain text (one entry per line;
// anything after the first space, tab, comma or semicolon is ignored, and lines that start with
// #, ; or // are comments), JSON with one object per line, (every string value that is an address or range is taken,
// which covers the files of Google, AWS and most providers). Entries are masked, unmapped and
// sorted, with duplicates removed.
func ParseIPList(data []byte) IPListParse {
	var res IPListParse
	add := func(s string) bool {
		p, err := ParseCIDR(s)
		if err != nil {
			return false
		}
		if p.Addr().Is4() && p.Bits() < MinListBits4 || p.Addr().Is6() && p.Bits() < MinListBits6 {
			res.TooWide++
			return true
		}
		if len(res.Prefixes) >= MaxIPListEntries {
			res.TooMany = true
			return true
		}
		res.Prefixes = append(res.Prefixes, p)
		return true
	}
	trim := bytes.TrimSpace(data)
	if len(trim) > 0 && (trim[0] == '{' || trim[0] == '[') {
		var doc any
		if json.Unmarshal(trim, &doc) == nil {
			walkJSON(doc, func(s string) {
				if looksLikeIP(s) {
					add(s)
				}
			})
			res.Prefixes = SortPrefixes(res.Prefixes)
			return res
		}
	}
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == '#' || line[0] == ';' || strings.HasPrefix(line, "//") {
			continue
		}
		if line[0] == '{' || line[0] == '[' { // one JSON object per line (Spamhaus DROP)
			var doc any
			if json.Unmarshal([]byte(line), &doc) == nil {
				n := len(res.Prefixes) + res.TooWide
				walkJSON(doc, func(s string) {
					if looksLikeIP(s) {
						add(s)
					}
				})
				if len(res.Prefixes)+res.TooWide == n && !res.TooMany {
					res.Invalid++
				}
				continue
			}
		}
		if i := strings.IndexAny(line, " \t,;#"); i >= 0 {
			line = line[:i]
		}
		if !add(line) {
			res.Invalid++
		}
	}
	res.Prefixes = SortPrefixes(res.Prefixes)
	return res
}

func looksLikeIP(s string) bool {
	if len(s) < 2 || len(s) > 50 {
		return false
	}
	_, err := ParseCIDR(s)
	return err == nil
}

func walkJSON(v any, fn func(string)) {
	switch t := v.(type) {
	case string:
		fn(t)
	case []any:
		for _, x := range t {
			walkJSON(x, fn)
		}
	case map[string]any:
		for _, x := range t {
			walkJSON(x, fn)
		}
	}
}

// SortPrefixes sorts prefixes (IPv4 first) and removes duplicates.
func SortPrefixes(in []netip.Prefix) []netip.Prefix {
	slices.SortFunc(in, func(a, b netip.Prefix) int {
		if c := a.Addr().Compare(b.Addr()); c != 0 {
			return c
		}
		return a.Bits() - b.Bits()
	})
	return slices.Compact(in)
}

// FormatIPList writes prefixes one per line, the form lists are stored and pushed in.
func FormatIPList(ps []netip.Prefix) []byte {
	var b bytes.Buffer
	b.Grow(len(ps) * 16)
	for _, p := range ps {
		if p.IsSingleIP() {
			b.WriteString(p.Addr().String())
		} else {
			b.WriteString(p.String())
		}
		b.WriteByte('\n')
	}
	return b.Bytes()
}

// IPSet answers "is this address in the list" in O(log n) for lists of any size. Ranges are
// merged into sorted, non-overlapping intervals per address family.
type IPSet struct {
	v4 []span4
	v6 []span6
}

type span4 struct{ lo, hi uint32 }

type u128 struct{ hi, lo uint64 }

type span6 struct{ lo, hi u128 }

func (a u128) less(b u128) bool { return a.hi < b.hi || a.hi == b.hi && a.lo < b.lo }

func (a u128) next() (u128, bool) {
	if a.lo == ^uint64(0) {
		if a.hi == ^uint64(0) {
			return a, false
		}
		return u128{a.hi + 1, 0}, true
	}
	return u128{a.hi, a.lo + 1}, true
}

func addr6(a netip.Addr) u128 {
	b := a.As16()
	return u128{binary.BigEndian.Uint64(b[:8]), binary.BigEndian.Uint64(b[8:])}
}

// NewIPSet builds a set from prefixes.
func NewIPSet(ps []netip.Prefix) *IPSet {
	s := &IPSet{}
	for _, p := range ps {
		p = p.Masked()
		if p.Addr().Is4() {
			b := p.Addr().As4()
			lo := binary.BigEndian.Uint32(b[:])
			hi := lo | (^uint32(0) >> uint(p.Bits()))
			if p.Bits() == 0 {
				hi = ^uint32(0)
			}
			s.v4 = append(s.v4, span4{lo, hi})
			continue
		}
		lo := addr6(p.Addr())
		hi := lo
		bits := p.Bits()
		switch {
		case bits == 0:
			hi = u128{^uint64(0), ^uint64(0)}
		case bits <= 64:
			hi.hi |= ^uint64(0) >> uint(bits)
			hi.lo = ^uint64(0)
		default:
			hi.lo |= ^uint64(0) >> uint(bits-64)
		}
		s.v6 = append(s.v6, span6{lo, hi})
	}
	slices.SortFunc(s.v4, func(a, b span4) int {
		switch {
		case a.lo < b.lo:
			return -1
		case a.lo > b.lo:
			return 1
		}
		return 0
	})
	m4 := s.v4[:0]
	for _, r := range s.v4 {
		if n := len(m4); n > 0 && (r.lo <= m4[n-1].hi || m4[n-1].hi != ^uint32(0) && r.lo == m4[n-1].hi+1) {
			if r.hi > m4[n-1].hi {
				m4[n-1].hi = r.hi
			}
			continue
		}
		m4 = append(m4, r)
	}
	s.v4 = slices.Clip(m4)
	slices.SortFunc(s.v6, func(a, b span6) int {
		switch {
		case a.lo.less(b.lo):
			return -1
		case b.lo.less(a.lo):
			return 1
		}
		return 0
	})
	m6 := s.v6[:0]
	for _, r := range s.v6 {
		if n := len(m6); n > 0 {
			last := &m6[n-1]
			// Overlapping or touching (r.lo <= last.hi+1), or last already reaches the end.
			if nx, ok := last.hi.next(); !ok || !nx.less(r.lo) {
				if last.hi.less(r.hi) {
					last.hi = r.hi
				}
				continue
			}
		}
		m6 = append(m6, r)
	}
	s.v6 = slices.Clip(m6)
	return s
}

// Contains reports whether the address is in the set. A nil set holds nothing.
func (s *IPSet) Contains(a netip.Addr) bool {
	if s == nil || !a.IsValid() {
		return false
	}
	a = a.Unmap()
	if a.Is4() {
		b := a.As4()
		x := binary.BigEndian.Uint32(b[:])
		i, _ := slices.BinarySearchFunc(s.v4, x, func(r span4, x uint32) int {
			switch {
			case r.hi < x:
				return -1
			case r.lo > x:
				return 1
			}
			return 0
		})
		return i < len(s.v4) && s.v4[i].lo <= x && x <= s.v4[i].hi
	}
	x := addr6(a)
	i, _ := slices.BinarySearchFunc(s.v6, x, func(r span6, x u128) int {
		switch {
		case r.hi.less(x):
			return -1
		case x.less(r.lo):
			return 1
		}
		return 0
	})
	return i < len(s.v6) && !x.less(s.v6[i].lo) && !s.v6[i].hi.less(x)
}

// Ranges is the number of merged intervals in the set.
func (s *IPSet) Ranges() int {
	if s == nil {
		return 0
	}
	return len(s.v4) + len(s.v6)
}

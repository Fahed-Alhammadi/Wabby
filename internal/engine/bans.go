package engine

import (
	"net/netip"
	"sync"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/config"
	"github.com/fahed-alhammadi/wabby/internal/control"
)

// banKey is what a ban covers: one IPv4 address, or the /64 of an IPv6 address. One subscriber
// usually owns the whole /64 and could change to another address in it with every request.
func banKey(ip netip.Addr) netip.Prefix {
	ip = ip.Unmap().WithZone("")
	bits := 32
	if ip.Is6() {
		bits = 64
	}
	p, _ := ip.Prefix(bits) // the zero Prefix for an invalid address
	return p
}

// banLabel is how a ban is shown and saved: 198.51.100.9 or 2001:db8:1:2::/64.
func banLabel(p netip.Prefix) string {
	if p.IsSingleIP() {
		return p.Addr().String()
	}
	return p.String()
}

// parseBan reads a banLabel, or any address the ban covers.
func parseBan(s string) (netip.Prefix, error) {
	if p, err := netip.ParsePrefix(s); err == nil {
		return banKey(p.Addr()), nil
	}
	ip, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Prefix{}, err
	}
	return banKey(ip), nil
}

// banList holds automatic bans and the offence counters that lead to them, per banKey. Both are bounded.
type banList struct {
	mu       sync.Mutex
	bans     map[netip.Prefix]time.Time
	offences map[netip.Prefix]*offence
	changes  uint64 // counts bans added or lifted, so they are saved soon after
}

type offence struct {
	count int
	start time.Time
}

const banListMax = 100_000

func newBanList() *banList {
	return &banList{bans: map[netip.Prefix]time.Time{}, offences: map[netip.Prefix]*offence{}}
}

func (b *banList) banned(ip netip.Addr) bool {
	key := banKey(ip)
	b.mu.Lock()
	defer b.mu.Unlock()
	until, ok := b.bans[key]
	if !ok {
		return false
	}
	if time.Now().After(until) {
		delete(b.bans, key)
		return false
	}
	return true
}

// offence records one blocked request. When it causes a ban, it returns how long that lasts.
func (b *banList) offence(ip netip.Addr, cfg *config.AutoBan) time.Duration {
	key := banKey(ip)
	now := time.Now()
	b.mu.Lock()
	defer b.mu.Unlock()
	o := b.offences[key]
	if o == nil || now.Sub(o.start) > time.Duration(cfg.WindowSec)*time.Second {
		if len(b.offences) >= banListMax {
			for k, v := range b.offences {
				if now.Sub(v.start) > time.Hour || len(b.offences) >= banListMax {
					delete(b.offences, k)
				}
				if len(b.offences) < banListMax*9/10 {
					break
				}
			}
		}
		o = &offence{start: now}
		b.offences[key] = o
	}
	o.count++
	if o.count < cfg.Threshold {
		return 0
	}
	delete(b.offences, key)
	if len(b.bans) >= banListMax {
		for k, until := range b.bans {
			if now.After(until) {
				delete(b.bans, k)
			}
		}
		if len(b.bans) >= banListMax {
			return 0
		}
	}
	length := time.Duration(cfg.BanSec) * time.Second
	b.bans[key] = now.Add(length)
	b.changes++
	return length
}

func (b *banList) count() int {
	now := time.Now()
	b.mu.Lock()
	defer b.mu.Unlock()
	n := 0
	for _, until := range b.bans {
		if now.Before(until) {
			n++
		}
	}
	return n
}

func (b *banList) list() []control.Ban {
	now := time.Now()
	b.mu.Lock()
	defer b.mu.Unlock()
	out := []control.Ban{}
	for key, until := range b.bans {
		if now.Before(until) {
			out = append(out, control.Ban{IP: banLabel(key), Reason: "Repeated blocked requests", ExpiresAt: until})
		}
	}
	return out
}

// unban lifts the ban that covers this address.
func (b *banList) unban(ip netip.Addr) {
	key := banKey(ip)
	b.mu.Lock()
	delete(b.bans, key)
	delete(b.offences, key)
	b.changes++
	b.mu.Unlock()
}

package door

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"
)

// rescueConns limits the connections of the rescue. It faces the internet like the engine, but
// serves only the few people who repair things.
const rescueConns = 1024

// slowToAsk is how long a connection may be silent before it counts for less than the others.
const slowToAsk = 2 * time.Second

// fairListener keeps at most max connections open. When there is one too many, one is closed and
// nobody waits. First goes one that has not asked for anything yet, last one of somebody who is
// signed in to the console. Among equals it is the oldest of whoever has the most.
//
// This keeps out one stranger, also one with a large IPv6 network. It cannot keep out somebody with
// very many unrelated addresses, nor tell people apart where Docker hides them all behind its
// gateway. Who is signed in already stays connected then too, but signing in can take several tries.
type fairListener struct {
	net.Listener
	max int

	mu    sync.Mutex
	conns []*fairConn // the oldest first
	by    map[netip.Prefix]int
}

type fairConn struct {
	net.Conn
	l        *fairListener
	who      crowds
	opened   time.Time
	asked    atomic.Bool // it sent a whole request for the console
	signedIn atomic.Bool // the console answered one from somebody who is signed in
}

// connKey leads from a request to its fairConn.
type connKey struct{}

// crowds are the networks that a connection counts for, the widest first. Over IPv6 one person
// usually has a /64, often a /56 and sometimes a /48.
type crowds []netip.Prefix

func crowdsOf(ip netip.Addr) (c crowds) {
	ip = Plain(ip)
	sizes := []int{32}
	if ip.Is6() {
		sizes = []int{48, 56, 64}
	}
	for _, bits := range sizes {
		p, _ := ip.Prefix(bits)
		c = append(c, p)
	}
	return c
}

func newFairListener(ln net.Listener, max int) *fairListener {
	return &fairListener{Listener: ln, max: max, by: map[netip.Prefix]int{}}
}

func (l *fairListener) Accept() (net.Conn, error) {
	nc, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return l.keep(nc), nil
}

func (l *fairListener) keep(nc net.Conn) *fairConn {
	peer, _ := netip.ParseAddrPort(nc.RemoteAddr().String())
	c := &fairConn{Conn: nc, l: l, who: crowdsOf(peer.Addr()), opened: time.Now()}
	if extra := l.add(c); extra != nil {
		extra.Close()
	}
	return c
}

// Spare is room for connections beyond a limit, shared out like the rescue does it.
type Spare struct{ l *fairListener }

func NewSpare(max int) *Spare { return &Spare{newFairListener(nil, max)} }

// Keep takes a connection in, which may end another one. The caller goes on with what it returns.
func (s *Spare) Keep(c net.Conn) net.Conn { return s.l.keep(c) }

// Len is how many there are.
func (s *Spare) Len() int {
	s.l.mu.Lock()
	defer s.l.mu.Unlock()
	return len(s.l.conns)
}

// WithConn lets the requests of a connection count for it (Asked, Proxy).
func WithConn(ctx context.Context, c net.Conn) context.Context {
	return context.WithValue(ctx, connKey{}, c)
}

// Asked notes that the connection of a request is used for the console.
func Asked(r *http.Request) {
	if c, ok := r.Context().Value(connKey{}).(*fairConn); ok {
		c.asked.Store(true)
	}
}

// add counts a new connection and returns the one that has to go for it, if any.
func (l *fairListener) add(c *fairConn) (extra *fairConn) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.conns = append(l.conns, c)
	for _, p := range c.who {
		l.by[p]++
	}
	if len(l.conns) <= l.max {
		return nil
	}
	now := time.Now()
	for _, o := range l.conns {
		if extra == nil || l.goesBefore(o, extra, now) {
			extra = o
		}
	}
	return extra
}

func (l *fairListener) goesBefore(a, b *fairConn, now time.Time) bool {
	if x, y := a.worth(now), b.worth(now); x != y {
		return x < y
	}
	for i := range max(len(a.who), len(b.who)) {
		// IPv4 has one size only.
		if x, y := l.by[a.who[min(i, len(a.who)-1)]], l.by[b.who[min(i, len(b.who)-1)]]; x != y {
			return x > y
		}
	}
	return false
}

func (c *fairConn) worth(now time.Time) int {
	switch {
	case c.signedIn.Load():
		return 2
	case !c.asked.Load() && now.Sub(c.opened) > slowToAsk:
		return 0
	}
	return 1
}

func (c *fairConn) Close() error {
	c.l.mu.Lock()
	for i, o := range c.l.conns {
		if o == c { // only the first Close finds it
			c.l.conns = append(c.l.conns[:i], c.l.conns[i+1:]...)
			for _, p := range c.who {
				if c.l.by[p]--; c.l.by[p] == 0 {
					delete(c.l.by, p)
				}
			}
			break
		}
	}
	c.l.mu.Unlock()
	return c.Conn.Close()
}

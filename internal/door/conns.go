package door

import (
	"net"
	"net/netip"
	"sync"
)

// rescueConns limits the connections of the rescue. It faces the internet like the engine, but
// serves only the few people who repair things.
const rescueConns = 1024

// fairListener keeps at most max connections open. When there is one too many, the oldest of the
// visitor who has the most is closed, and nobody waits: one stranger who opens many connections
// only pushes out their own. Over IPv6 a visitor is a /64, which one person usually has whole.
type fairListener struct {
	net.Listener
	max int

	mu    sync.Mutex
	conns []*fairConn // the oldest first
	by    map[netip.Prefix]int
}

type fairConn struct {
	net.Conn
	l   *fairListener
	who netip.Prefix
}

func newFairListener(ln net.Listener, max int) *fairListener {
	return &fairListener{Listener: ln, max: max, by: map[netip.Prefix]int{}}
}

func (l *fairListener) Accept() (net.Conn, error) {
	nc, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	peer, _ := netip.ParseAddrPort(nc.RemoteAddr().String())
	c := &fairConn{Conn: nc, l: l, who: visitorOf(peer.Addr())}
	if extra := l.add(c); extra != nil {
		extra.Close()
	}
	return c, nil
}

func visitorOf(ip netip.Addr) netip.Prefix {
	ip = ip.Unmap().WithZone("")
	bits := 32
	if ip.Is6() {
		bits = 64
	}
	p, _ := ip.Prefix(bits)
	return p
}

// add counts a new connection and returns the one that has to go for it, if any.
func (l *fairListener) add(c *fairConn) (extra *fairConn) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.conns = append(l.conns, c)
	l.by[c.who]++
	if len(l.conns) <= l.max {
		return nil
	}
	for _, o := range l.conns {
		if extra == nil || l.by[o.who] > l.by[extra.who] {
			extra = o
		}
	}
	return extra
}

func (c *fairConn) Close() error {
	c.l.mu.Lock()
	for i, o := range c.l.conns {
		if o == c { // only the first Close finds it
			c.l.conns = append(c.l.conns[:i], c.l.conns[i+1:]...)
			if c.l.by[c.who]--; c.l.by[c.who] == 0 {
				delete(c.l.by, c.who)
			}
			break
		}
	}
	c.l.mu.Unlock()
	return c.Conn.Close()
}

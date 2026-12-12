package engine

import (
	"bytes"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/config"
	"github.com/fahed-alhammadi/wabby/internal/control"
)

// streamManager runs the raw TCP and UDP forwarders. They carry opaque traffic: the firewall and
// every HTTP feature do not apply to them.
type streamManager struct {
	e       *Engine
	mu      sync.Mutex
	running map[string]*streamRT
}

type streamRT struct {
	cfg     config.Stream
	sig     string
	ln      net.Listener
	pc      net.PacketConn
	allow   []netip.Prefix
	rr      atomic.Uint64
	active  atomic.Int64
	closed  atomic.Bool
	conns   sync.Map
	events  *eventLog
	sniMap  map[string][]string
	wildMap map[string][]string
}

func newStreamManager(e *Engine) *streamManager {
	return &streamManager{e: e, running: map[string]*streamRT{}}
}

// reconcile starts, restarts and stops forwarders so that exactly the configured ones run.
// A forwarder whose settings did not change keeps its connections.
func (m *streamManager) reconcile(streams []config.Stream) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var warnings []string
	want := map[string]bool{}
	for _, s := range streams {
		want[s.ID] = true
		b, _ := json.Marshal(s)
		sig := string(b)
		if cur := m.running[s.ID]; cur != nil {
			if cur.sig == sig {
				continue
			}
			cur.stop()
			delete(m.running, s.ID)
			m.e.dropListener("stream:" + s.ID)
		}
		rt, err := m.start(s, sig)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("Stream %s could not listen on %s/%s: %v", s.Name, s.Listen, s.Protocol, err))
			m.e.setListener("stream:"+s.ID, s.Listen, err)
			continue
		}
		m.running[s.ID] = rt
	}
	for id, rt := range m.running {
		if !want[id] {
			rt.stop()
			delete(m.running, id)
			m.e.dropListener("stream:" + id)
		}
	}
	return warnings
}

func (m *streamManager) closeAll() {
	m.mu.Lock()
	for id, rt := range m.running {
		rt.stop()
		delete(m.running, id)
	}
	m.mu.Unlock()
}

func (m *streamManager) start(cfg config.Stream, sig string) (*streamRT, error) {
	rt := &streamRT{cfg: cfg, sig: sig, events: m.e.events, sniMap: map[string][]string{}, wildMap: map[string][]string{}}
	for _, c := range cfg.AllowCIDRs {
		p, _ := config.ParseCIDR(c)
		rt.allow = append(rt.allow, p)
	}
	for _, r := range cfg.SNIRoutes {
		if strings.HasPrefix(r.ServerName, "*.") {
			rt.wildMap[r.ServerName[2:]] = r.Upstreams
		} else {
			rt.sniMap[r.ServerName] = r.Upstreams
		}
	}
	if cfg.Protocol == "udp" {
		pc, err := net.ListenPacket("udp", cfg.Listen)
		if err != nil {
			return nil, err
		}
		rt.pc = pc
		m.e.setListener("stream:"+cfg.ID, pc.LocalAddr().String(), nil)
		go rt.serveUDP()
		return rt, nil
	}
	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return nil, err
	}
	rt.ln = ln
	m.e.setListener("stream:"+cfg.ID, ln.Addr().String(), nil)
	go rt.serveTCP()
	return rt, nil
}

func (s *streamRT) stop() {
	s.closed.Store(true)
	if s.ln != nil {
		s.ln.Close()
	}
	if s.pc != nil {
		s.pc.Close()
	}
	s.conns.Range(func(k, _ any) bool {
		k.(io.Closer).Close()
		return true
	})
}

func (s *streamRT) allowed(addr net.Addr) bool {
	if len(s.allow) == 0 {
		return true
	}
	ap, err := netip.ParseAddrPort(addr.String())
	if err != nil {
		return false
	}
	return inPrefixes(ap.Addr().Unmap(), s.allow)
}

func (s *streamRT) idle() time.Duration {
	if s.cfg.IdleTimeoutSec > 0 {
		return time.Duration(s.cfg.IdleTimeoutSec) * time.Second
	}
	if s.cfg.Protocol == "udp" {
		return 60 * time.Second
	}
	return 10 * time.Minute
}

func (s *streamRT) maxConns() int64 {
	if s.cfg.MaxConnections > 0 {
		return int64(s.cfg.MaxConnections)
	}
	return 4096
}

func (s *streamRT) serveTCP() {
	for {
		c, err := s.ln.Accept()
		if err != nil {
			if s.closed.Load() {
				return
			}
			time.Sleep(50 * time.Millisecond)
			continue
		}
		if !s.allowed(c.RemoteAddr()) || s.active.Load() >= s.maxConns() {
			c.Close()
			continue
		}
		s.active.Add(1)
		go func() {
			defer s.active.Add(-1)
			s.handleTCP(c)
		}()
	}
}

// dialAny tries the upstreams in rotation and returns the first that accepts.
func (s *streamRT) dialAny(upstreams []string) (net.Conn, error) {
	if len(upstreams) == 0 {
		return nil, errors.New("no upstream")
	}
	start := int(s.rr.Add(1) - 1)
	var last error
	for i := 0; i < len(upstreams); i++ {
		c, err := net.DialTimeout("tcp", upstreams[(start+i)%len(upstreams)], 10*time.Second)
		if err == nil {
			return c, nil
		}
		last = err
	}
	return nil, last
}

func (s *streamRT) handleTCP(client net.Conn) {
	s.conns.Store(client, true)
	defer func() {
		client.Close()
		s.conns.Delete(client)
	}()
	upstreams := s.cfg.Upstreams
	var prelude []byte
	if len(s.cfg.SNIRoutes) > 0 {
		client.SetReadDeadline(time.Now().Add(10 * time.Second))
		name, read := peekSNI(client)
		client.SetReadDeadline(time.Time{})
		prelude = read
		name = strings.ToLower(name)
		if u, ok := s.sniMap[name]; ok {
			upstreams = u
		} else if i := strings.IndexByte(name, '.'); i > 0 && s.wildMap[name[i+1:]] != nil {
			upstreams = s.wildMap[name[i+1:]]
		}
	}
	up, err := s.dialAny(upstreams)
	if err != nil {
		return
	}
	s.conns.Store(up, true)
	defer func() {
		up.Close()
		s.conns.Delete(up)
	}()
	if s.cfg.ProxyProtocol != "" {
		if _, err := up.Write(proxyHeader(s.cfg.ProxyProtocol, client.RemoteAddr(), client.LocalAddr())); err != nil {
			return
		}
	}
	if len(prelude) > 0 {
		if _, err := up.Write(prelude); err != nil {
			return
		}
	}
	idle := s.idle()
	done := make(chan struct{}, 2)
	pipe := func(dst, src net.Conn) {
		buf := make([]byte, 32<<10)
		for {
			src.SetReadDeadline(time.Now().Add(idle))
			n, err := src.Read(buf)
			if n > 0 {
				dst.SetWriteDeadline(time.Now().Add(idle))
				if _, werr := dst.Write(buf[:n]); werr != nil {
					break
				}
			}
			if err != nil {
				break
			}
		}
		if tc, ok := dst.(*net.TCPConn); ok {
			tc.CloseWrite()
		}
		done <- struct{}{}
	}
	go pipe(up, client)
	go pipe(client, up)
	<-done
	// Give the other direction a moment to flush, then close both.
	select {
	case <-done:
	case <-time.After(5 * time.Second):
	}
}

// recordingConn lets the TLS library parse a ClientHello while keeping every byte it read, so
// the bytes can be replayed to the real destination. Nothing is ever written back.
type recordingConn struct {
	net.Conn
	buf bytes.Buffer
}

func (c *recordingConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.buf.Write(p[:n])
	if c.buf.Len() > 32<<10 {
		return n, errors.New("client hello too large")
	}
	return n, err
}

func (c *recordingConn) Write(p []byte) (int, error) { return 0, errors.New("read only") }

// peekSNI reads the server name of a TLS ClientHello without answering it.
func peekSNI(c net.Conn) (name string, read []byte) {
	rc := &recordingConn{Conn: c}
	errStop := errors.New("stop")
	_ = tls.Server(rc, &tls.Config{GetConfigForClient: func(h *tls.ClientHelloInfo) (*tls.Config, error) {
		name = h.ServerName
		return nil, errStop
	}}).Handshake()
	return name, rc.buf.Bytes()
}

// proxyHeader builds a PROXY protocol header carrying the real client address.
func proxyHeader(version string, src, dst net.Addr) []byte {
	sa, err1 := netip.ParseAddrPort(src.String())
	da, err2 := netip.ParseAddrPort(dst.String())
	if err1 != nil || err2 != nil {
		if version == "v2" {
			return append([]byte("\r\n\r\n\x00\r\nQUIT\n"), 0x20, 0x00, 0, 0)
		}
		return []byte("PROXY UNKNOWN\r\n")
	}
	s, d := sa.Addr().Unmap(), da.Addr().Unmap()
	if version == "v1" {
		fam := "TCP4"
		if s.Is6() || d.Is6() {
			fam = "TCP6"
		}
		return []byte(fmt.Sprintf("PROXY %s %s %s %d %d\r\n", fam, s, d, sa.Port(), da.Port()))
	}
	out := []byte("\r\n\r\n\x00\r\nQUIT\n")
	out = append(out, 0x21) // version 2, PROXY command
	if s.Is4() && d.Is4() {
		out = append(out, 0x11, 0, 12)
		s4, d4 := s.As4(), d.As4()
		out = append(out, s4[:]...)
		out = append(out, d4[:]...)
	} else {
		out = append(out, 0x21, 0, 36)
		s16, d16 := s.As16(), d.As16()
		out = append(out, s16[:]...)
		out = append(out, d16[:]...)
	}
	out = binary.BigEndian.AppendUint16(out, sa.Port())
	out = binary.BigEndian.AppendUint16(out, da.Port())
	return out
}

type udpSession struct {
	up   net.Conn
	last atomic.Int64
}

// serveUDP forwards datagrams. Each client address gets its own upstream socket so replies find
// their way back; sessions are dropped after the idle time and their number is bounded.
func (s *streamRT) serveUDP() {
	var mu sync.Mutex
	sessions := map[string]*udpSession{}
	idle := s.idle()
	stopGC := make(chan struct{})
	defer close(stopGC)
	go func() {
		t := time.NewTicker(idle / 4)
		defer t.Stop()
		for {
			select {
			case <-stopGC:
				mu.Lock()
				for k, se := range sessions {
					se.up.Close()
					delete(sessions, k)
				}
				mu.Unlock()
				return
			case <-t.C:
				cut := time.Now().Add(-idle).UnixNano()
				mu.Lock()
				for k, se := range sessions {
					if se.last.Load() < cut {
						se.up.Close()
						delete(sessions, k)
						s.active.Add(-1)
					}
				}
				mu.Unlock()
			}
		}
	}()
	buf := make([]byte, 64<<10)
	for {
		n, addr, err := s.pc.ReadFrom(buf)
		if err != nil {
			if s.closed.Load() {
				return
			}
			continue
		}
		if !s.allowed(addr) {
			continue
		}
		key := addr.String()
		mu.Lock()
		se := sessions[key]
		if se == nil {
			if s.active.Load() >= s.maxConns() {
				mu.Unlock()
				continue
			}
			target := s.cfg.Upstreams[int(s.rr.Add(1)-1)%len(s.cfg.Upstreams)]
			up, err := net.Dial("udp", target)
			if err != nil {
				mu.Unlock()
				continue
			}
			se = &udpSession{up: up}
			sessions[key] = se
			s.active.Add(1)
			go func(se *udpSession, client net.Addr) {
				rb := make([]byte, 64<<10)
				for {
					n, err := se.up.Read(rb)
					if err != nil {
						return
					}
					se.last.Store(time.Now().UnixNano())
					s.pc.WriteTo(rb[:n], client)
				}
			}(se, addr)
		}
		se.last.Store(time.Now().UnixNano())
		mu.Unlock()
		se.up.Write(buf[:n])
	}
}

var _ = control.ProtocolVersion

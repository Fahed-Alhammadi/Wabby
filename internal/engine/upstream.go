package engine

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/config"
	"github.com/fahed-alhammadi/wabby/internal/control"
	"github.com/fahed-alhammadi/wabby/internal/door"
)

// upState is the health of one upstream. It lives in the engine, not in a runtime, so a
// configuration change does not forget what is known about a server.
type upState struct {
	mu         sync.Mutex
	healthy    bool
	checked    bool
	lastCheck  time.Time
	lastChange time.Time
	lastErr    string
	latency    time.Duration
	okRun      int
	failRun    int
	passive    int
	cooldown   time.Time
	history    []bool
	// checker is the pool whose checks may change this state: the one in the live
	// configuration, or nil when nothing checks it. A retired configuration keeps running
	// for a while so its requests can finish; its checks must not overwrite newer state.
	checker  *poolRT
	active   atomic.Int64
	requests atomic.Uint64
	failures atomic.Uint64
}

func (s *upState) available(now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.healthy && !now.Before(s.cooldown)
}

// claim makes p the pool whose checks change this state, from the moment p's configuration
// goes live. A pool that does not check forgets what earlier checks found: nothing checks
// this upstream any more, so a server that was down when the checks were turned off must not
// stay down for good.
func (s *upState) claim(p *poolRT) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p.checks() {
		s.checker = p
		return
	}
	s.checker = nil
	if s.checked && !s.healthy {
		s.lastChange = time.Now()
	}
	s.healthy, s.checked = true, false
	s.okRun, s.failRun, s.history, s.lastErr = 0, 0, nil, ""
}

func (s *upState) neverChecked() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.checked
}

type healthRegistry struct {
	mu sync.Mutex
	m  map[string]*upState
}

func newHealthRegistry() *healthRegistry { return &healthRegistry{m: map[string]*upState{}} }

func (h *healthRegistry) get(poolID, rawURL string) *upState {
	key := poolID + "\x00" + rawURL
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.m[key]
	if s == nil {
		s = &upState{healthy: true, lastChange: time.Now()}
		h.m[key] = s
	}
	return s
}

// keep drops the state of upstreams that are no longer configured.
func (h *healthRegistry) keep(keys map[string]bool) {
	h.mu.Lock()
	for k := range h.m {
		if !keys[k] {
			delete(h.m, k)
		}
	}
	h.mu.Unlock()
}

type upstreamRT struct {
	cfg    config.Upstream
	url    *url.URL
	state  *upState
	cookie string
	// smooth weighted round robin
	current int
}

type poolRT struct {
	cfg       *config.Pool
	ups       []*upstreamRT
	tlsConfig *tls.Config
	rr        atomic.Uint64
	wmu       sync.Mutex
	cancel    context.CancelFunc
	events    *eventLog
	console   bool     // config.Global.ConsolePools
	consoleAt []string // config.Global.ConsoleAddresses
}

// onlyHere refuses a connection that leaves this machine. The console found that the names of its pool
// lead here, but a name can lead elsewhere a moment later, and the cookies of the console go there.
func onlyHere(_, address string, _ syscall.RawConn) error {
	if ap, err := netip.ParseAddrPort(address); err != nil || !door.IsThisMachine(ap.Addr()) {
		return errors.New("the console is not at this address any more")
	}
	return nil
}

func buildPool(cfg *config.Pool, reg *healthRegistry, events *eventLog) (*poolRT, error) {
	p := &poolRT{cfg: cfg, events: events}
	for _, u := range cfg.Upstreams {
		pu, err := url.Parse(u.URL)
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256([]byte(cfg.ID + "\x00" + u.ID))
		st := reg.get(cfg.ID, u.URL)
		p.ups = append(p.ups, &upstreamRT{cfg: u, url: pu, state: st, cookie: hex.EncodeToString(sum[:8])})
	}
	if len(p.ups) > 0 && p.ups[0].url.Scheme == "https" {
		tc := &tls.Config{MinVersion: tls.VersionTLS12}
		if t := cfg.TLS; t != nil {
			tc.ServerName = t.ServerName
			tc.InsecureSkipVerify = t.InsecureSkipVerify //nolint:gosec // explicit operator choice, off by default
			if t.CAPEM != "" {
				pool := x509.NewCertPool()
				if !pool.AppendCertsFromPEM([]byte(t.CAPEM)) {
					return nil, fmt.Errorf("pool %s: no usable CA certificate", cfg.ID)
				}
				tc.RootCAs = pool
			}
			if t.ClientCertPEM != "" {
				pair, err := tls.X509KeyPair([]byte(t.ClientCertPEM), []byte(t.ClientKeyPEM))
				if err != nil {
					return nil, fmt.Errorf("pool %s: client certificate: %v", cfg.ID, err)
				}
				tc.Certificates = []tls.Certificate{pair}
			}
		}
		p.tlsConfig = tc
	}
	return p, nil
}

// transport builds the HTTP transport one proxy route uses to reach this pool.
func (p *poolRT) transport(a *config.ProxyAction) *http.Transport {
	connect := time.Duration(a.ConnectTimeoutSec) * time.Second
	if connect == 0 {
		connect = 10 * time.Second
	}
	idle := time.Duration(a.IdleTimeoutSec) * time.Second
	if idle == 0 {
		idle = 90 * time.Second
	}
	d := &net.Dialer{Timeout: connect, KeepAlive: 30 * time.Second}
	dial := d.DialContext
	if p.console {
		here := *d
		here.Control = onlyHere
		dial = func(ctx context.Context, network, addr string) (net.Conn, error) {
			if slices.Contains(p.consoleAt, addr) {
				return d.DialContext(ctx, network, addr)
			}
			return here.DialContext(ctx, network, addr)
		}
	}
	tr := &http.Transport{
		Proxy:                  nil,
		DialContext:            dial,
		TLSHandshakeTimeout:    10 * time.Second,
		ResponseHeaderTimeout:  time.Duration(a.ResponseHeaderTimeoutSec) * time.Second,
		IdleConnTimeout:        idle,
		MaxIdleConns:           512,
		MaxIdleConnsPerHost:    64,
		ExpectContinueTimeout:  time.Second,
		DisableCompression:     true,
		ForceAttemptHTTP2:      true,
		MaxResponseHeaderBytes: 1 << 20,
		WriteBufferSize:        32 << 10,
		ReadBufferSize:         32 << 10,
	}
	if p.tlsConfig != nil {
		tr.TLSClientConfig = p.tlsConfig.Clone()
	}
	if p.cfg.H2C {
		protos := new(http.Protocols)
		protos.SetUnencryptedHTTP2(true)
		tr.Protocols = protos
	}
	return tr
}

// pick chooses an upstream for a request, skipping the ones already tried.
func (p *poolRT) pick(r *http.Request, info *reqInfo, tried map[*upstreamRT]bool) *upstreamRT {
	now := time.Now()
	var primary, backup []*upstreamRT
	for _, u := range p.ups {
		if tried[u] || u.cfg.Drain || !u.state.available(now) {
			continue
		}
		if u.cfg.Backup {
			backup = append(backup, u)
		} else {
			primary = append(primary, u)
		}
	}
	cands := primary
	if len(cands) == 0 {
		cands = backup
	}
	if len(cands) == 0 {
		return nil
	}
	if s := p.cfg.Sticky; s != nil && len(tried) == 0 {
		if c, err := r.Cookie(s.CookieName); err == nil {
			for _, u := range cands {
				if u.cookie == c.Value {
					return u
				}
			}
			// A draining upstream keeps the clients that are already pinned to it.
			for _, u := range p.ups {
				if u.cookie == c.Value && u.cfg.Drain && u.state.available(now) {
					return u
				}
			}
		}
	}
	if len(cands) == 1 {
		return cands[0]
	}
	switch p.cfg.Strategy {
	case "least_conn":
		best := cands[0]
		for _, u := range cands[1:] {
			if u.state.active.Load() < best.state.active.Load() {
				best = u
			}
		}
		return best
	case "ip_hash":
		h := fnv.New32a()
		h.Write(info.ClientIP.AsSlice())
		return cands[int(h.Sum32())%len(cands)]
	case "weighted":
		p.wmu.Lock()
		defer p.wmu.Unlock()
		total := 0
		var best *upstreamRT
		for _, u := range cands {
			w := u.cfg.Weight
			if w <= 0 {
				w = 1
			}
			u.current += w
			total += w
			if best == nil || u.current > best.current {
				best = u
			}
		}
		best.current -= total
		return best
	default:
		return cands[int(p.rr.Add(1)-1)%len(cands)]
	}
}

// reportResult feeds passive health tracking after a real request. An error that is not the
// app's own failure (see appTransport) says nothing about the app, neither good nor bad.
func (p *poolRT) reportResult(u *upstreamRT, err error, failed bool) {
	u.state.requests.Add(1)
	if err != nil && !failed {
		return
	}
	if err != nil {
		u.state.failures.Add(1)
	}
	pc := p.cfg.Passive
	if pc == nil {
		return
	}
	s := u.state
	s.mu.Lock()
	defer s.mu.Unlock()
	if err == nil {
		s.passive = 0
		return
	}
	s.passive++
	s.lastErr = sanitizeErr(err)
	if s.passive >= pc.MaxFails {
		s.passive = 0
		s.cooldown = time.Now().Add(time.Duration(pc.CooldownSec) * time.Second)
		p.events.add(control.Event{Type: "upstream", Action: "info", Severity: "warning",
			Message: fmt.Sprintf("Upstream %s of pool %s paused for %ds after repeated failures", u.cfg.URL, p.cfg.Name, pc.CooldownSec)})
	}
}

// checks says whether this pool checks its upstreams, with an HTTP check or a connection check.
func (p *poolRT) checks() bool { return p.cfg.Health != nil || !p.cfg.NoCheck }

// startHealthChecks probes every upstream on the configured interval until the runtime retires.
// It runs only for the live configuration, after install has claimed the upstreams' state.
func (p *poolRT) startHealthChecks() {
	for _, u := range p.ups {
		u.state.claim(p)
	}
	hc := p.cfg.Health
	if hc == nil {
		if !p.cfg.NoCheck {
			p.startConnectChecks()
		}
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel = cancel
	tr := &http.Transport{DisableKeepAlives: true, TLSHandshakeTimeout: 10 * time.Second}
	if p.tlsConfig != nil {
		tr.TLSClientConfig = p.tlsConfig.Clone()
	}
	if p.cfg.H2C {
		protos := new(http.Protocols)
		protos.SetUnencryptedHTTP2(true)
		tr.Protocols = protos
	}
	client := &http.Client{Transport: tr, Timeout: time.Duration(hc.TimeoutSec) * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for _, u := range p.ups {
		go func(u *upstreamRT) {
			t := time.NewTicker(time.Duration(hc.IntervalSec) * time.Second)
			defer t.Stop()
			for {
				p.probe(ctx, client, u)
				select {
				case <-ctx.Done():
					tr.CloseIdleConnections()
					return
				case <-t.C:
				}
			}
		}(u)
	}
}

func (p *poolRT) probe(ctx context.Context, client *http.Client, u *upstreamRT) {
	hc := p.cfg.Health
	target := *u.url
	target.Path, target.RawPath, target.RawQuery = hc.Path, "", ""
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return
	}
	if hc.Host != "" {
		req.Host = hc.Host
	}
	req.Header.Set("User-Agent", "Wabby-HealthCheck")
	start := time.Now()
	resp, err := client.Do(req)
	lat := time.Since(start)
	ok := false
	msg := ""
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		msg = sanitizeErr(err)
	} else {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		ok = resp.StatusCode >= hc.ExpectMin && resp.StatusCode <= hc.ExpectMax
		if !ok {
			msg = fmt.Sprintf("unexpected status %d", resp.StatusCode)
		}
	}
	p.record(u, ok, msg, lat, hc.UnhealthyThreshold, hc.HealthyThreshold)
}

// The connection check of a pool without an HTTP health check: can a TCP connection be opened?
// It says nothing about the app behind the port, so it comes back up after one good check.
var (
	connectCheckInterval = 10 * time.Second
	connectCheckTimeout  = 3 * time.Second
)

const (
	connectCheckDownAfter = 2
	connectCheckUpAfter   = 1
)

// startConnectChecks opens a connection to every upstream on a fixed interval until the
// runtime retires. Without it the engine would call a server up that is not there at all.
func (p *poolRT) startConnectChecks() {
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel = cancel
	for _, u := range p.ups {
		go func(u *upstreamRT) {
			t := time.NewTicker(connectCheckInterval)
			defer t.Stop()
			for {
				p.connectProbe(ctx, u)
				select {
				case <-ctx.Done():
					return
				case <-t.C:
				}
			}
		}(u)
	}
}

func (p *poolRT) connectProbe(ctx context.Context, u *upstreamRT) {
	addr := u.url.Host
	if u.url.Port() == "" {
		port := "80"
		if u.url.Scheme == "https" {
			port = "443"
		}
		addr = net.JoinHostPort(u.url.Hostname(), port)
	}
	d := net.Dialer{Timeout: connectCheckTimeout}
	start := time.Now()
	conn, err := d.DialContext(ctx, "tcp", addr)
	lat := time.Since(start)
	msg := ""
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		msg = sanitizeErr(err)
	} else {
		conn.Close()
	}
	if ctx.Err() != nil {
		return // this runtime retired while the check ran; its pool may no longer want checks
	}
	downAfter := connectCheckDownAfter
	if u.state.neverChecked() {
		downAfter = 1 // nothing is known yet, so the first answer decides
	}
	p.record(u, err == nil, msg, lat, downAfter, connectCheckUpAfter)
}

// record takes the result of one check and changes the upstream's state when enough agree.
func (p *poolRT) record(u *upstreamRT, ok bool, msg string, lat time.Duration, downAfter, upAfter int) {
	s := u.state
	s.mu.Lock()
	if s.checker != p {
		s.mu.Unlock()
		return // a newer configuration owns this state now
	}
	s.checked = true
	s.lastCheck = time.Now()
	s.latency = lat
	s.history = append(s.history, ok)
	if len(s.history) > 60 {
		s.history = s.history[len(s.history)-60:]
	}
	changed := false
	if ok {
		s.okRun++
		s.failRun = 0
		s.lastErr = ""
		if !s.healthy && s.okRun >= upAfter {
			s.healthy, changed = true, true
		}
	} else {
		s.failRun++
		s.okRun = 0
		s.lastErr = msg
		if s.healthy && s.failRun >= downAfter {
			s.healthy, changed = false, true
		}
	}
	healthy := s.healthy
	if changed {
		s.lastChange = time.Now()
	}
	s.mu.Unlock()
	if changed {
		sev, word := "warning", "is down"
		if healthy {
			sev, word = "info", "is healthy again"
		}
		if msg != "" {
			word += ": " + msg
		}
		p.events.add(control.Event{Type: "upstream", Action: "info", Severity: sev,
			Message: fmt.Sprintf("Upstream %s of pool %s %s", u.cfg.URL, p.cfg.Name, word)})
	}
}

func (p *poolRT) close() {
	if p.cancel != nil {
		p.cancel()
	}
}

func (p *poolRT) status() []control.UpstreamStatus {
	out := make([]control.UpstreamStatus, 0, len(p.ups))
	for _, u := range p.ups {
		s := u.state
		s.mu.Lock()
		st := control.UpstreamStatus{PoolID: p.cfg.ID, UpstreamID: u.cfg.ID, URL: u.cfg.URL, Healthy: s.healthy,
			Checked: s.checked, LastCheck: s.lastCheck, LastChange: s.lastChange, LastError: s.lastErr,
			LatencyMs: float64(s.latency) / float64(time.Millisecond), Fails: s.failRun, Draining: u.cfg.Drain,
			Backup: u.cfg.Backup, History: append([]bool(nil), s.history...), CooldownEnd: s.cooldown}
		s.mu.Unlock()
		st.Active = s.active.Load()
		st.Requests = s.requests.Load()
		st.Failures = s.failures.Load()
		out = append(out, st)
	}
	return out
}

// sanitizeErr shortens an error for display. Upstream errors can carry addresses but never
// credentials, because upstream URLs with credentials are rejected at validation.
func sanitizeErr(err error) string {
	if err == nil {
		return ""
	}
	return clip(err.Error(), 200)
}

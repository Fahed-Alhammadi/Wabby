// Package engine is Wabby's data plane: the public listeners, the routing table, the static
// file server, the reverse proxy and the security chain. It runs from an immutable snapshot and
// keeps serving the last good one when the console is away.
package engine

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/config"
	"github.com/fahed-alhammadi/wabby/internal/control"
	"github.com/fahed-alhammadi/wabby/internal/door"
)

// Options configure an engine process. They are infrastructure, known before any snapshot.
type Options struct {
	HTTPAddr      string
	HTTPSAddr     string
	StateDir      string
	LogDir        string
	ControlSocket string
	SiteRoots     []string
	// ConsoleSocket is where the console listens for requests the engine forwards to it.
	// Empty: console.sock next to the control socket.
	ConsoleSocket string
	// CacheDir is the folder for the response cache on disk; empty means memory only.
	CacheDir        string
	PublicHTTPSPort int
	Version         string
	Logger          *slog.Logger
}

// Engine is one running data plane.
type Engine struct {
	opt      Options
	log      *slog.Logger
	instance string

	stopSaving chan struct{}

	rt         atomic.Pointer[runtime]
	certs      *certStore
	challenges *challengeStore
	cache      *respCache
	health     *healthRegistry
	stats      *stats
	logs       *accessLogger
	events     *eventLog
	ipRules    *ipRuleStore
	lists      *listStore
	visitors   *visitorStore
	ruleHits   ruleHitCounter
	bans       *banList
	access     atomic.Pointer[control.ConsoleAccess]
	window     *door.WindowReader
	console    *consoleHandler // the way in at the IP address (address.go)
	geo        *geoDB
	limiter    *tokenLimiter
	eventGate  *tokenLimiter
	perIP      *perIPCounter
	spare      *door.Spare // connections beyond the limit, while the window is open
	uploads    *uploadSpace

	applyMu       sync.Mutex
	inFlight      atomic.Int64
	conns         atomic.Int64
	altSvc        atomic.Pointer[string]
	startedAt     time.Time
	lastGoodSaved atomic.Bool
	withoutSites  atomic.Bool // control.Status.WithoutWebsites
	closed        atomic.Bool

	mu         sync.Mutex
	listeners  map[string]control.ListenerStatus
	httpSrv    *http.Server
	httpsSrv   *http.Server
	controlSrv *http.Server
	h3         *http3Server
	streams    *streamManager
	crowdsec   atomic.Pointer[crowdsecClient]
	bootGlobal config.Global
}

// New creates an engine and loads the last good state from disk. It does not listen yet.
func New(opt Options) (*Engine, error) {
	if opt.Logger == nil {
		opt.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if opt.StateDir == "" {
		return nil, errors.New("state folder is required")
	}
	if err := os.MkdirAll(opt.StateDir, 0o700); err != nil {
		return nil, fmt.Errorf("state folder: %v", err)
	}
	var id [8]byte
	_, _ = rand.Read(id[:])
	e := &Engine{opt: opt, log: opt.Logger, instance: hex.EncodeToString(id[:]),
		certs: newCertStore(), challenges: newChallengeStore(), health: newHealthRegistry(), stats: newStats(), cache: newRespCache(),
		logs: newAccessLogger(opt.LogDir), events: newEventLog(opt.LogDir),
		bans: newBanList(), geo: &geoDB{dir: filepath.Dir(opt.ControlSocket)}, limiter: newTokenLimiter(), eventGate: newTokenLimiter(), perIP: newPerIPCounter(), startedAt: time.Now(), listeners: map[string]control.ListenerStatus{}}
	e.uploads = newUploadSpace()
	e.spare = door.NewSpare(spareConns)
	e.console = newConsoleHandler(e.consoleSocket())
	e.window = door.NewWindowReader(filepath.Join(filepath.Dir(opt.ControlSocket), door.WindowName))
	e.loadConsoleAccess()
	e.lists = newListStore(filepath.Join(opt.StateDir, "iplists"))
	e.ipRules = newIPRuleStore(e.lists)
	var err error
	if e.visitors, err = newVisitorStore(opt.StateDir); err != nil {
		return nil, err
	}
	if e.visitors.keyErr != nil {
		e.log.Error("the key of the sign-in cookies cannot be stored; a restart will sign visitors out", "error", e.visitors.keyErr)
	}
	e.streams = newStreamManager(e)
	e.stopSaving = make(chan struct{})
	if opt.CacheDir != "" {
		if err := e.cache.open(opt.CacheDir, e.log); err != nil {
			e.log.Error("the cache folder cannot be used; answers are cached in memory only", "error", err)
		}
	}
	e.loadState()
	if opt.LogDir != "" {
		e.logs.preload(filepath.Join(opt.LogDir, "access.log"))
	}

	var certs []config.Certificate
	if err := readJSON(filepath.Join(opt.StateDir, "certificates.json"), &certs); err == nil {
		if idx, err := buildCertIndex(certs); err == nil {
			e.certs.set(idx)
		} else {
			e.log.Error("stored certificates are unusable", "error", err)
		}
	}
	var rules []config.IPRule
	if err := readJSON(filepath.Join(opt.StateDir, "iprules.json"), &rules); err == nil {
		_ = e.ipRules.set(rules)
	}

	snap := config.Empty()
	// The check runs over the bytes as they were saved. Encoding the decoded snapshot again would
	// give other bytes as soon as a newer version has added a field, and an update would then
	// start with no sites until the console sends the configuration again.
	var saved struct {
		Hash     string          `json:"hash"`
		Snapshot json.RawMessage `json:"snapshot"`
	}
	if opt.ControlSocket != "" {
		skip, err := control.TakeWithoutWebsites(filepath.Dir(opt.ControlSocket))
		if err != nil {
			e.log.Error("the request to start without the websites cannot be removed, so it does not count", "error", err)
		}
		e.withoutSites.Store(skip)
	}
	snapFile := filepath.Join(opt.StateDir, "snapshot.json")
	if e.withoutSites.Load() {
		// Not even opened: whatever is in it may be what stopped the engine. It stays where it
		// is, so the next start uses it again.
		e.log.Warn("starting without the websites, as asked in the console")
		_, serr := os.Stat(snapFile)
		e.lastGoodSaved.Store(serr == nil)
		err = os.ErrNotExist
	} else {
		err = readJSON(snapFile, &saved)
	}
	switch {
	case err == nil && len(saved.Snapshot) > 0 && string(saved.Snapshot) != "null":
		sum := sha256.Sum256(saved.Snapshot)
		loaded := config.Empty()
		if hex.EncodeToString(sum[:]) != saved.Hash {
			e.log.Error("last good configuration failed its integrity check; starting with no sites")
		} else if uerr := json.Unmarshal(saved.Snapshot, loaded); uerr != nil {
			e.log.Error("cannot read last good configuration; starting with no sites", "error", uerr)
		} else {
			snap = loaded
			e.lastGoodSaved.Store(true)
		}
	case err != nil && !errors.Is(err, os.ErrNotExist):
		e.log.Error("cannot read last good configuration; starting with no sites", "error", err)
	}
	rt, err := e.compile(snap)
	if err != nil {
		e.log.Error("last good configuration no longer builds; starting with no sites", "error", err)
		e.lastGoodSaved.Store(false)
		if rt, err = e.compile(config.Empty()); err != nil {
			return nil, err
		}
	}
	e.install(rt)
	e.bootGlobal = rt.snap.Global
	return e, nil
}

type savedSnapshot struct {
	Hash     string           `json:"hash"`
	SavedAt  time.Time        `json:"savedAt"`
	Snapshot *config.Snapshot `json:"snapshot"`
}

// install makes a built runtime the live one and starts its background work.
func (e *Engine) install(rt *runtime) {
	old := e.rt.Swap(rt)
	g := &rt.snap.Global
	e.cache.configure(cacheLimits{mem: g.CacheBytes, disk: g.CacheDiskBytes, maxObject: g.CacheMaxObjectBytes,
		maxTTL: time.Duration(g.CacheMaxTTLSec) * time.Second}, rt.gens)
	e.uploads.resize(cmp.Or(g.PHPUploadSpaceBytes, defaultUploadSpace))
	e.logs.enabled.Store(g.AccessLog.Enabled)
	e.logs.maskIPs.Store(g.AccessLog.MaskIPs)
	e.logs.file.setLimits(g.AccessLog.MaxSizeMB, g.AccessLog.MaxFiles, g.AccessLog.MaxAgeDays)
	keys := map[string]bool{}
	for _, p := range rt.pools {
		for _, u := range p.ups {
			keys[p.cfg.ID+"\x00"+u.cfg.URL] = true
		}
		p.startHealthChecks()
	}
	e.health.keep(keys)
	e.geo.load(g.GeoIPFile, e.log)
	e.reconcileCrowdSec(g.CrowdSec)
	if old != nil {
		// Requests that started on the old runtime finish on it; release it afterwards.
		time.AfterFunc(30*time.Second, old.retire)
	}
}

// Validate builds a snapshot without activating it.
func (e *Engine) Validate(snap *config.Snapshot) error {
	rt, err := e.compile(snap)
	if err != nil {
		return err
	}
	rt.retire()
	return nil
}

// Apply validates a snapshot, builds it, saves it as the last good configuration and only then
// swaps it in. If any step fails the running configuration is untouched.
func (e *Engine) Apply(snap *config.Snapshot, wantHash string) (warnings []string, err error) {
	e.applyMu.Lock()
	defer e.applyMu.Unlock()
	hash, err := snap.Hash()
	if err != nil {
		return nil, err
	}
	if wantHash != "" && wantHash != hash {
		return nil, fmt.Errorf("snapshot hash mismatch: the configuration was changed in transit")
	}
	rt, err := e.compile(snap)
	if err != nil {
		return nil, err
	}
	saved := savedSnapshot{Hash: hash, SavedAt: time.Now().UTC(), Snapshot: snap}
	if err := writeJSONAtomic(filepath.Join(e.opt.StateDir, "snapshot.json"), saved); err != nil {
		rt.retire()
		return nil, fmt.Errorf("cannot save the configuration, so it was not activated: %v", err)
	}
	e.lastGoodSaved.Store(true)
	e.install(rt)
	e.withoutSites.Store(false)
	warnings = append(warnings, e.streams.reconcile(snap.Streams)...)
	warnings = append(warnings, e.reconcileHTTP3(snap.Global.HTTP3)...)
	g, b := snap.Global, e.bootGlobal
	if g.MaxHeaderBytes != b.MaxHeaderBytes || g.ReadHeaderTimeoutSec != b.ReadHeaderTimeoutSec || g.IdleTimeoutSec != b.IdleTimeoutSec {
		warnings = append(warnings, "Header size and connection timeout changes take effect after the engine restarts.")
	}
	e.events.add(control.Event{Type: "config", Action: "info", Severity: "info",
		Message: fmt.Sprintf("Configuration revision %s is active (%d sites)", snap.Revision, len(snap.Sites))})
	e.log.Info("configuration applied", "revision", snap.Revision, "sites", len(snap.Sites))
	return warnings, nil
}

// SetCertificates replaces the certificate store atomically and saves it for the next start.
func (e *Engine) SetCertificates(certs []config.Certificate) error {
	idx, err := buildCertIndex(certs)
	if err != nil {
		return err
	}
	if err := writeJSONAtomic(filepath.Join(e.opt.StateDir, "certificates.json"), certs); err != nil {
		return fmt.Errorf("cannot save certificates: %v", err)
	}
	e.certs.set(idx)
	return nil
}

// SetIPRules replaces the manual allow and deny rules.
func (e *Engine) SetIPRules(rules []config.IPRule) error {
	if err := e.ipRules.set(rules); err != nil {
		return err
	}
	return writeJSONAtomic(filepath.Join(e.opt.StateDir, "iprules.json"), rules)
}

// Start binds the public listeners and the control socket.
func (e *Engine) Start() error {
	if e.opt.StateDir != "" {
		go e.keepBansSaved(banSaveInterval, e.bans.changed())
	}
	g := e.rt.Load().snap.Global
	errLog := log.New(&slogWriter{e.log}, "", 0)
	connState := func(c net.Conn, s http.ConnState) {
		switch s {
		case http.StateIdle:
			if d, ok := c.(*droppedConn); ok {
				d.answer.Store(false) // the next request is looked at again
			}
		case http.StateNew:
			e.conns.Add(1)
		case http.StateClosed, http.StateHijacked:
			e.conns.Add(-1)
		}
	}
	mk := func() *http.Server {
		return &http.Server{Handler: e, ReadHeaderTimeout: time.Duration(g.ReadHeaderTimeoutSec) * time.Second,
			IdleTimeout: time.Duration(g.IdleTimeoutSec) * time.Second, MaxHeaderBytes: g.MaxHeaderBytes,
			ErrorLog: errLog, ConnState: connState}
	}
	if e.opt.HTTPAddr != "" {
		lns, err := e.listenAll("http", e.opt.HTTPAddr)
		if err != nil {
			return fmt.Errorf("cannot listen for HTTP on %s: %v", e.opt.HTTPAddr, err)
		}
		e.httpSrv = mk()
		e.httpSrv.ConnContext = markDropped
		for _, ln := range lns {
			go e.httpSrv.Serve(&limitListener{Listener: ln, e: e, plain: true})
		}
	}
	if e.opt.HTTPSAddr != "" {
		lns, err := e.listenAll("https", e.opt.HTTPSAddr)
		if err != nil {
			return fmt.Errorf("cannot listen for HTTPS on %s: %v", e.opt.HTTPSAddr, err)
		}
		e.httpsSrv = mk()
		e.httpsSrv.TLSConfig = e.tlsConfig()
		for _, ln := range lns {
			go e.httpsSrv.ServeTLS(&limitListener{Listener: ln, e: e}, "", "")
		}
	}
	snap := e.rt.Load().snap
	for _, w := range e.streams.reconcile(snap.Streams) {
		e.log.Warn(w)
	}
	for _, w := range e.reconcileHTTP3(snap.Global.HTTP3) {
		e.log.Warn(w)
	}
	if e.opt.ControlSocket != "" {
		if err := e.startControl(); err != nil {
			return err
		}
	}
	return nil
}

// listenAll opens every address of a comma-separated list. It is enough that one of them
// opens: the others are reported and skipped. The first that opens is listed
// under name, the rest as name-2, name-3.
func (e *Engine) listenAll(name, addrs string) ([]net.Listener, error) {
	var out []net.Listener
	var first error
	for _, addr := range strings.Split(addrs, ",") {
		if addr = strings.TrimSpace(addr); addr == "" {
			continue
		}
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			if first == nil {
				first = err
			}
			e.log.Warn("cannot listen, skipping this address", "for", name, "address", addr, "error", err.Error())
			continue
		}
		key := name
		if len(out) > 0 {
			key = fmt.Sprintf("%s-%d", name, len(out)+1)
		}
		e.setListener(key, ln.Addr().String(), nil)
		out = append(out, ln)
	}
	if len(out) == 0 {
		if first == nil {
			first = errors.New("no address given")
		}
		return nil, first
	}
	return out, nil
}

// listenerAddrs lists the bound addresses of name and its numbered companions, in order.
func (e *Engine) listenerAddrsLocked(name string) []string {
	out := []string{}
	if st, ok := e.listeners[name]; ok && st.Address != "" {
		out = append(out, st.Address)
	}
	for i := 2; ; i++ {
		st, ok := e.listeners[fmt.Sprintf("%s-%d", name, i)]
		if !ok {
			return out
		}
		out = append(out, st.Address)
	}
}

func (e *Engine) setListener(name, addr string, err error) {
	e.mu.Lock()
	st := control.ListenerStatus{Name: name, Address: addr}
	if err != nil {
		st.Error = err.Error()
	}
	e.listeners[name] = st
	e.mu.Unlock()
}

func (e *Engine) dropListener(name string) {
	e.mu.Lock()
	delete(e.listeners, name)
	e.mu.Unlock()
}

// Addr returns the bound address of a listener ("http" or "https"), for tests.
func (e *Engine) Addr(name string) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.listeners[name].Address
}

// Shutdown stops accepting connections and waits for running requests until ctx ends.
func (e *Engine) Shutdown(ctx context.Context) error {
	var first error
	if !e.closed.CompareAndSwap(false, true) {
		return nil
	}
	close(e.stopSaving)
	e.saveState() // first, in case waiting for requests below runs out of time
	for _, s := range []*http.Server{e.httpSrv, e.httpsSrv} {
		if s == nil {
			continue
		}
		if err := s.Shutdown(ctx); err != nil && first == nil {
			first = err
		}
	}
	e.stopHTTP3()
	e.streams.closeAll()
	e.reconcileCrowdSec(nil)
	if e.controlSrv != nil {
		e.controlSrv.Close()
		os.Remove(e.opt.ControlSocket)
	}
	if rt := e.rt.Load(); rt != nil {
		rt.retire()
	}
	e.logs.close()
	e.cache.close()
	e.console.close()
	e.saveState()
	return first
}

// Status reports the engine's current state.
func (e *Engine) Status() control.Status {
	rt := e.rt.Load()
	st := control.Status{Version: e.opt.Version, Protocol: control.ProtocolVersion, Instance: e.instance, StartedAt: e.startedAt,
		Revision: rt.snap.Revision, Hash: rt.hash, AppliedAt: rt.appliedAt, Sites: len(rt.snap.Sites),
		ActiveConns: e.conns.Load(), InFlight: e.inFlight.Load(), Goroutines: goruntime.NumGoroutine(),
		DroppedLogs: e.logs.dropped.Load(), ActiveBans: e.bans.count(), Cache: e.cache.status(), GeoIPLoaded: e.geo.loaded(),
		HTTP3: e.h3 != nil, SiteRoots: e.opt.SiteRoots, LastGoodSaved: e.lastGoodSaved.Load(), WithoutWebsites: e.withoutSites.Load(),
		Listeners: []control.ListenerStatus{}, Certificates: []control.CertStatus{}, Upstreams: []control.UpstreamStatus{}}
	var ms goruntime.MemStats
	goruntime.ReadMemStats(&ms)
	st.MemoryBytes = ms.Sys
	var ru syscall.Rusage
	if syscall.Getrusage(syscall.RUSAGE_SELF, &ru) == nil {
		st.CPUSeconds = float64(ru.Utime.Sec) + float64(ru.Utime.Usec)/1e6 + float64(ru.Stime.Sec) + float64(ru.Stime.Usec)/1e6
	}
	e.mu.Lock()
	for _, l := range e.listeners {
		st.Listeners = append(st.Listeners, l)
	}
	e.mu.Unlock()
	for _, c := range e.certs.info() {
		st.Certificates = append(st.Certificates, control.CertStatus(c))
	}
	for _, p := range rt.pools {
		st.Upstreams = append(st.Upstreams, p.status()...)
	}
	return st
}

// limitListener refuses connections beyond the configured global limit, so a flood cannot
// exhaust file descriptors or memory.
type limitListener struct {
	net.Listener
	e     *Engine
	plain bool // plain HTTP, where the console may be open at the IP address
}

func (l *limitListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if max := l.e.rt.Load().snap.Global.MaxConnections; max > 0 && l.e.conns.Load()-int64(l.e.spare.Len()) >= int64(max) {
			if l.plain && l.e.windowOpen() { // the limit must not shut out the owner either
				return &droppedConn{Conn: l.e.spare.Keep(c), full: true}, nil
			}
			c.Close()
			continue
		}
		if peer := peerAddr(c.RemoteAddr().String()); l.e.ipRules.dropped(peer) {
			if l.plain && l.e.windowOpen() {
				return &droppedConn{Conn: c}, nil // only for the console (address.go)
			}
			c.Close()
			l.e.connDropped(peer)
			continue
		}
		return c, nil
	}
}

type slogWriter struct{ l *slog.Logger }

func (w *slogWriter) Write(p []byte) (int, error) {
	w.l.Debug(string(p))
	return len(p), nil
}

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// writeJSONAtomic writes a file so that a crash leaves either the old or the new content, never
// a mix: write a temporary file, flush it to disk, rename it over the target, flush the folder.
func writeJSONAtomic(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return writeSynced(path, b)
}

// writeSynced is writeJSONAtomic for bytes that are already encoded.
func writeSynced(path string, b []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	if d, err := os.Open(dir); err == nil {
		d.Sync()
		d.Close()
	}
	return nil
}

func controlListener(name, addr string, err error) control.ListenerStatus {
	st := control.ListenerStatus{Name: name, Address: addr}
	if err != nil {
		st.Error = err.Error()
	}
	return st
}

// consoleSocket is the private socket of the console, next to the control socket by default.
func (e *Engine) consoleSocket() string {
	if e.opt.ConsoleSocket != "" {
		return e.opt.ConsoleSocket
	}
	return filepath.Join(filepath.Dir(e.opt.ControlSocket), "console.sock")
}

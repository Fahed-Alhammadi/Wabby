package manager

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/config"
	"github.com/fahed-alhammadi/wabby/internal/control"
	"github.com/fahed-alhammadi/wabby/internal/door"
)

// Options is everything the console needs before it can read its own settings.
type Options struct {
	Addr          string // where the console listens, for example ":8080"
	DataDir       string // database, master key, backups
	SitesDir      string // website files; the engine sees the same folder under the same path
	MountsDir     string // folders the user mounted read-only for the engine
	ControlSocket string // the engine's private socket
	// ConsoleSocket is where the engine forwards requests for a website of the type "Wabby
	// console". Empty: console.sock next to the control socket.
	ConsoleSocket string
	LogDir        string // the engine's log folder (read-only use)
	// BuiltinGeoIP is the country database that comes with the image; empty when there is none.
	BuiltinGeoIP   string
	AdminUsername  string // first administrator, used only while no user exists
	AdminPassword  string
	TrustedProxies []string // CIDR ranges of reverse proxies in front of the console
	// The ports of the websites as visitors see them (80 and 443 unless the host maps others).
	// Only used to show and link the right address; 0 means the default.
	PublicHTTPPort, PublicHTTPSPort int
	Logger                          *slog.Logger
	// OnRestart is called when the console must start again (after a restore was prepared).
	OnRestart func()
	// GitTestCA is only set by tests that fetch from a local HTTPS server: a PEM file git trusts.
	GitTestCA string
	// ACMETestRoots is only set by tests that run against a local test CA.
	ACMETestRoots []byte
}

// Manager is the running console.
type Manager struct {
	opt       Options
	log       *slog.Logger
	db        *sql.DB
	insights  *sql.DB
	masterKey []byte
	engine    *control.Client
	trusted   []netip.Prefix

	// how the console is reached at the IP address (access.go)
	accessMu      sync.Mutex
	access        door.Access
	accessDamaged bool        // the file cannot be read, so it is not written either
	addressOpen   atomic.Bool // whether the engine lets anybody in at the IP address now, without a window
	proxiesTold   string      // the change of the trusted proxies that was reported last; guarded by syncMu
	// instance is this installation in the names of the console's cookies. consolePlaces,
	// poolsUnsure and asking belong to the ways through a website (selfproxy.go).
	instance      string
	consolePlaces atomic.Pointer[[]consolePlace]
	poolsUnsure   atomic.Int64 // when to look the name of a server up again; 0: not needed
	asking        sync.Map     // the words of questions that are on their way -> *atomic.Bool
	// who may open the console (networks.go)
	openers atomic.Pointer[openers]
	window  *door.WindowReader
	// the test of the console's own address (addresstest.go)
	testing sync.Mutex // one at a time
	probe   atomic.Pointer[addressProbe]

	mux     *http.ServeMux
	routes  []routeInfo
	srv     *http.Server
	ln      net.Listener
	sockLn  net.Listener
	sockSrv *http.Server

	hub          *hub
	limiter      *loginLimiter
	totpUsed     sync.Map // user id -> last 30-second step a two-factor code was accepted for
	hashGate     chan struct{}
	visitorGate  chan struct{} // the same for the sign-in page, which strangers can reach
	passkeyState passkeyCeremonies

	// the sign-in page for visitors, on a socket of its own
	signInHandler   http.Handler
	signInSrv       *http.Server
	visitorKeyState passkeyCeremonies // sign-ins, which strangers can start
	visitorKeyNew   passkeyCeremonies // new passkeys, which only visitors can
	visitorTries    *loginLimiter
	lookup          func(ctx context.Context, host string) ([]netip.Addr, error)

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	// engine synchronisation state
	syncMu        sync.Mutex
	engineOnline  atomic.Bool
	collectMu     sync.Mutex // two collections at once would count the same requests twice
	engineStatus  atomic.Pointer[control.Status]
	engineStarted time.Time
	resend        bool // a backup was put back (resendMarker); guarded by syncMu
	certsDirty    atomic.Bool
	rulesDirty    atomic.Bool
	accessDirty   atomic.Bool
	accessSeen    time.Time // when reviewAccess ran last; only syncAddress uses it
	listsDirty    atomic.Bool
	listSyncMu    sync.Mutex   // one list download at a time
	dnsMu         sync.Mutex   // one change of DNS records or of their settings at a time
	dnsGen        atomic.Int64 // counts the changes of DNS records
	dnsRead       dnsCache
	dnsPendingMu  sync.Mutex // the records that wait for their website
	cloudflareAPI string     // tests put a server of their own here
	lists         listCache
	publishMu     sync.Mutex
	editMu        sync.Mutex
	kickCh        chan struct{}
	certMu        sync.Mutex // one certificate pass at a time
	copyMu        sync.Mutex // one round of backup copies at a time
	visitorMu     sync.Mutex // one list of visitors on its way to the engine at a time
	visitorsDirty atomic.Bool
	signInCache   atomic.Pointer[signInMap]

	signInKeyMu    sync.Mutex
	signInKeyCache ed25519.PrivateKey
	openTarget     func(context.Context, BackupRemote) (backupTarget, error)
	setupProblem   atomic.Pointer[string]
	acmeMu         sync.Mutex
	oidcMu         sync.Mutex
	oidcCache      *oidcProvider
	alertState     sync.Map
}

// New opens the databases and prepares the console. Nothing listens until Start.
func New(opt Options) (*Manager, error) {
	if opt.Logger == nil {
		opt.Logger = slog.Default()
	}
	for _, d := range []string{opt.DataDir, filepath.Join(opt.DataDir, "backups"), filepath.Join(opt.DataDir, "tmp"), opt.SitesDir} {
		if d == "" {
			continue
		}
		if err := os.MkdirAll(d, 0o750); err != nil {
			return nil, fmt.Errorf("cannot create %s: %v", d, err)
		}
	}
	os.Chmod(opt.DataDir, 0o700)
	key, err := loadMasterKey(opt.DataDir)
	if err != nil {
		return nil, err
	}
	db, err := openDB(filepath.Join(opt.DataDir, "wabby.db"), migrations)
	if err != nil {
		return nil, fmt.Errorf("configuration database: %v", err)
	}
	ins, err := openDB(filepath.Join(opt.DataDir, "insights.db"), insightsMigrations)
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("insights database: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	m := &Manager{openTarget: openBackupTarget, opt: opt, log: opt.Logger, db: db, insights: ins, masterKey: key,
		engine: control.NewClient(opt.ControlSocket), hub: newHub(), limiter: newLoginLimiter(), visitorTries: newLoginLimiter(), lookup: lookupName, cloudflareAPI: cloudflareAPI,
		hashGate: make(chan struct{}, 2), visitorGate: make(chan struct{}, 2), kickCh: make(chan struct{}, 1), ctx: ctx, cancel: cancel}
	m.window = door.NewWindowReader(filepath.Join(filepath.Dir(opt.ControlSocket), door.WindowName))
	for _, c := range opt.TrustedProxies {
		p, err := config.ParseCIDR(c)
		if err != nil {
			m.Close()
			return nil, fmt.Errorf("trusted proxy %q: %v", c, err)
		}
		m.trusted = append(m.trusted, p)
	}
	// A value sealed at first start shows whether master.key still belongs to this database.
	var check string
	m.loadSetting(ctx, db, "keyCheck", &check)
	if check == "" {
		if err := m.saveSetting(ctx, db, "keyCheck", m.seal("wabby")); err != nil {
			m.Close()
			return nil, err
		}
	} else if v, err := m.unseal(check); err != nil || v != "wabby" {
		m.Close()
		return nil, errors.New("master.key does not belong to this database; restore the key that was saved with it")
	}
	if err := m.loadAccess(ctx); err != nil {
		m.Close()
		return nil, err
	}
	if m.instance, err = loadInstance(opt.DataDir); err != nil {
		m.Close()
		return nil, err
	}
	var places []consolePlace
	m.loadSetting(ctx, db, consolePlacesKey, &places)
	m.consolePlaces.Store(&places)
	if _, err := os.Stat(filepath.Join(opt.DataDir, resendMarker)); err == nil {
		m.resend = true
	}
	if err := m.seed(ctx); err != nil {
		m.Close()
		return nil, err
	}
	if err := m.bootstrapAdmin(ctx); err != nil {
		m.Close()
		return nil, err
	}
	if err := m.signOutAfterRestore(ctx); err != nil {
		m.Close()
		return nil, err
	}
	m.reportReopened(ctx)
	m.adoptBackupFiles(ctx)
	m.installGeoIP()
	m.buildRoutes()
	m.buildSignInRoutes()
	return m, nil
}

// Start begins listening and starts the background work.
func (m *Manager) Start() error {
	ln, err := net.Listen("tcp", m.opt.Addr)
	if err != nil {
		return err
	}
	m.ln = ln
	m.dropCutUploads() // before the first request, so none is running
	m.endCutPublishing()
	m.endCutJobs()
	m.srv = &http.Server{Handler: m.handler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 120 * time.Second,
		MaxHeaderBytes: 64 << 10, ErrorLog: slog.NewLogLogger(m.log.Handler(), slog.LevelDebug)}
	go m.srv.Serve(ln)
	if err := m.listenConsoleSocket(); err != nil {
		m.log.Error("the console cannot be reached through a website", "error", err)
	}
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		t := time.NewTicker(3 * time.Second)
		defer t.Stop()
		for {
			m.syncEngine(m.ctx)
			select {
			case <-m.ctx.Done():
				return
			case <-t.C:
			case <-m.kickCh:
			}
		}
	}()
	m.background("console window", time.Second, m.watchWindow())
	m.background("insights", 5*time.Second, m.collect)
	m.background("certificates", time.Minute, m.certificateTick)
	m.background("deliveries", 10*time.Second, m.deliveryTick)
	m.background("housekeeping", 10*time.Minute, m.housekeeping)
	m.background("alerts", 30*time.Second, m.alertTick)
	m.background("iplists", time.Minute, m.listTick)
	m.background("visitors", visitorCollect, m.visitorTick)
	m.background("backup copies", 30*time.Second, m.copyTick)
	return nil
}

// Addr is the address the console listens on (useful when the port was chosen by the system).
func (m *Manager) Addr() string {
	if m.ln == nil {
		return ""
	}
	return m.ln.Addr().String()
}

// background runs fn now and then at every interval until the console stops.
func (m *Manager) background(name string, every time.Duration, fn func(ctx context.Context)) {
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		run := func() {
			defer func() {
				if p := recover(); p != nil {
					m.log.Error("background task failed", "task", name, "panic", fmt.Sprint(p))
				}
			}()
			fn(m.ctx)
		}
		run()
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-m.ctx.Done():
				return
			case <-t.C:
				run()
			}
		}
	}()
}

// Close stops the console. Public traffic is not affected: the engine keeps serving.
func (m *Manager) Close() error {
	m.cancel()
	if m.srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		m.srv.Shutdown(ctx)
		cancel()
		m.srv.Close()
	}
	for _, srv := range []*http.Server{m.sockSrv, m.signInSrv} {
		if srv != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			srv.Shutdown(ctx)
			cancel()
			srv.Close()
		}
	}
	m.hub.closeAll()
	m.wg.Wait()
	if m.insights != nil {
		m.insights.Close()
	}
	if m.db != nil {
		return m.db.Close()
	}
	return nil
}

// kick asks the engine synchronisation to run now instead of at its next tick.
func (m *Manager) kick() {
	select {
	case m.kickCh <- struct{}{}:
	default:
	}
}

// listenConsoleSocket opens the private socket the engine forwards console requests to. Only
// the same user (the engine) can connect, so the headers the engine sets are believed there.
// Next to it is the socket of the sign-in page, which leads to nothing of the console.
func (m *Manager) listenConsoleSocket() error {
	path := m.opt.ConsoleSocket
	if path == "" {
		if m.opt.ControlSocket == "" {
			return nil
		}
		path = filepath.Join(filepath.Dir(m.opt.ControlSocket), "console.sock")
	}
	ln, srv, err := m.listenSocket(path, m.handler())
	if err != nil {
		return err
	}
	m.sockLn, m.sockSrv = ln, srv
	_, srv, err = m.listenSocket(filepath.Join(filepath.Dir(path), "signin.sock"), m.signInHandler)
	m.signInSrv = srv
	return err
}

func (m *Manager) listenSocket(path string, h http.Handler) (net.Listener, *http.Server, error) {
	os.Remove(path) // left by a console that did not stop cleanly
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		ln.Close()
		return nil, nil, err
	}
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 120 * time.Second,
		MaxHeaderBytes: 64 << 10, ErrorLog: slog.NewLogLogger(m.log.Handler(), slog.LevelDebug),
		ConnContext: func(ctx context.Context, _ net.Conn) context.Context {
			return context.WithValue(ctx, viaEngineKey{}, true)
		}}
	go srv.Serve(ln)
	return ln, srv, nil
}

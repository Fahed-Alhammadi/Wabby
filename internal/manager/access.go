package manager

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/config"
	"github.com/fahed-alhammadi/wabby/internal/control"
	"github.com/fahed-alhammadi/wabby/internal/door"
)

// The way to this console at the server's IP address on port 80. The state is a file of this
// machine (door.AccessName) and not in the database, which a restore replaces.

// resendMarker is a file that says that a backup was put back: the engine gets the configuration
// again, also when it already runs a revision with the same number.
const resendMarker = "engine-resend"

// loadAccess reads the state, and decides it once when there is none yet: a new installation
// starts with the IP address open, so that it can be set up at http://SERVER-IP. One that has
// been used before 1.6 stays as it was, because its console may be kept away from port 80 on
// purpose. It must run before seed marks the database as used.
func (m *Manager) loadAccess(ctx context.Context) error {
	path := filepath.Join(m.opt.DataDir, door.AccessName)
	a, err := door.ReadAccess(path)
	var nets []netip.Prefix
	if err == nil {
		nets, err = parseNetworks(a.Networks)
	}
	if err == nil {
		m.access = a
		m.setNetworks(nets)
		return nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		// The file may hold a list of trusted networks, so nobody gets in until it is put right.
		m.log.Error("cannot read who may open the console, so nobody can", "file", path, "error", err.Error(),
			"open it for a while with", door.OpenCommand)
		m.access, m.accessDamaged = door.Access{Mode: door.ModeOff}, true
		m.setNetworks([]netip.Prefix{})
		return nil
	}
	var used bool
	if err := m.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM settings WHERE key = 'seeded')
		OR EXISTS (SELECT 1 FROM users) OR EXISTS (SELECT 1 FROM revisions)`).Scan(&used); err != nil {
		return err
	}
	m.access = door.Access{Mode: door.ModeSetup}
	if used {
		m.access.Mode = door.ModeOff
	}
	if err := door.WriteAccess(path, m.access); err != nil {
		if used { // the next start comes to the same answer
			m.log.Warn("cannot save that the console stays closed at the IP address", "error", err.Error())
			return nil
		}
		return fmt.Errorf("cannot save how the console is reached: %v", err)
	}
	return nil
}

// engineAccess is what the engine must know of the state.
func (m *Manager) engineAccess() control.ConsoleAccess {
	m.accessMu.Lock()
	defer m.accessMu.Unlock()
	return control.ConsoleAccess{Open: m.access.KeepOpen || m.access.Mode == door.ModeSetup, OffMode: m.access.Mode == door.ModeOff}
}

// setAccess saves a new state and then has the engine told. The caller holds accessMu.
func (m *Manager) setAccess(a door.Access) error {
	nets, err := parseNetworks(a.Networks)
	if err != nil {
		return err
	}
	if err := door.WriteAccess(filepath.Join(m.opt.DataDir, door.AccessName), a); err != nil {
		return err
	}
	m.access = a
	m.setNetworks(nets)
	m.accessDirty.Store(true)
	m.kick()
	return nil
}

// consoleReached closes the IP address once an administrator has signed in at the console's own
// name over HTTPS: that is the proof that the name works. A sign-in over plain HTTP, on the
// console's own port or with a session that may only set up codes proves nothing.
func (m *Manager) consoleReached(ctx context.Context, r *http.Request, s *session, u *User, ip string) {
	if !viaEngine(r) || !m.isHTTPS(r) || u.Role != roleAdmin || mustSetUpCodes(m.settings(ctx).RequireTwoFactor, s, u) {
		return
	}
	host := requestName(r)
	if host == "" {
		return
	}
	ctx = context.WithoutCancel(ctx)
	m.accessMu.Lock()
	defer m.accessMu.Unlock()
	if m.accessDamaged { // writing would lose what is in the file
		return
	}
	a := m.access
	a.ConfirmedHost = host
	if a.Mode == door.ModeSetup {
		a.Mode = door.ModeClosed
	}
	if a.Mode == m.access.Mode && host == m.access.ConfirmedHost {
		return
	}
	ok, err := m.provesName(ctx, host)
	closes := ok && a.Mode != m.access.Mode
	if ok {
		err = m.setAccess(a)
	}
	if err != nil {
		m.log.Error("cannot save that the console was reached at its own name", "name", host, "error", err.Error())
		return
	}
	if !closes {
		return
	}
	detail := "The console was reached at https://" + host + ", so it can no longer be opened at the server's IP address"
	if a.KeepOpen {
		detail = "The console was reached at https://" + host + ". The IP address stays open, as set"
	}
	m.auditRaw(ctx, u.Username, u.ID, ip, "auth.console", "console", "", host, "ok", detail)
}

// requestName is the name in the Host header, as websites have it. Empty for an IP address and
// for localhost, which leads to the console only on the server itself.
func requestName(r *http.Request) string {
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host, err := config.NormalizeDomain(host)
	if err != nil || door.IsAddress(host) || strings.HasPrefix(host, "*.") {
		return ""
	}
	return host
}

// provesName says whether a request over HTTPS that came through the engine shows that the
// console can be opened at this name from now on.
func (m *Manager) provesName(ctx context.Context, host string) (bool, error) {
	d, err := m.runningDump(ctx)
	if err != nil || !leadsToConsole(d, host) {
		return false, err
	}
	certs, err := m.certsFor(ctx, host)
	if err != nil {
		return false, err
	}
	t := time.Now()
	if slices.ContainsFunc(certs, func(c *Certificate) bool { return !t.Before(parseTime(c.NotBefore)) && t.Before(parseTime(c.NotAfter)) }) {
		return true, nil
	}
	// The engine refuses HTTPS for a name without any certificate, so a trusted proxy ended it.
	// With an expired one it may have been the engine, and a visitor who passed over the warning.
	return len(certs) == 0 && trustsProxies(d), nil
}

// hasWayIn says whether the console can be opened at the name with this configuration. An expired
// certificate counts here: it does not open the IP address by itself.
func (m *Manager) hasWayIn(ctx context.Context, d *Dump, host string) (bool, error) {
	if !leadsToConsole(d, host) {
		return false, nil
	}
	if trustsProxies(d) { // one of them may end HTTPS
		return true, nil
	}
	certs, err := m.certsFor(ctx, host)
	return len(certs) > 0, err
}

func trustsProxies(d *Dump) bool { return len(d.Engine.TrustedProxies)+len(d.Engine.Proxies) > 0 }

// runningDump is the active revision. Without any it is an empty configuration.
func (m *Manager) runningDump(ctx context.Context) (*Dump, error) {
	rev, err := m.activeRevision(ctx)
	if errors.Is(err, errNotFound) {
		return &Dump{}, nil
	}
	if err != nil {
		return nil, err
	}
	return rev.load()
}

// certsFor returns the certificates the engine has for a name.
func (m *Manager) certsFor(ctx context.Context, host string) ([]*Certificate, error) {
	certs, err := m.listCerts(ctx)
	return slices.DeleteFunc(certs, func(c *Certificate) bool {
		return c.certPEM == "" || c.keySecret == "" || !hasName(c.Domains, host)
	}), err
}

// hasName says whether a list of domains has the name, itself or with a wildcard.
func hasName(domains []string, host string) bool {
	_, parent, _ := strings.Cut(host, ".")
	return slices.Contains(domains, host) || slices.Contains(domains, "*."+parent)
}

// leadsToConsole says whether a browser that opens https://host gets this console: an enabled
// website with HTTPS and without maintenance that sends the pages and the sign-in here. A website
// that sends some of them elsewhere does not count, whatever the order of its routes: a mistake on
// this side leaves the IP address open, one on the other side would shut the administrator out.
func leadsToConsole(d *Dump, host string) bool {
	var site SiteRes // the one that has the name; an exact name comes before a wildcard
	exact := false
	take := func(domains []string, s SiteRes) {
		if own := slices.Contains(domains, host); own || !exact && hasName(domains, host) {
			site, exact = s, own
		}
	}
	for _, r := range d.Resources[kindSite] {
		var s SiteRes
		if json.Unmarshal(r.Data, &s) == nil && s.Enabled {
			take(s.Domains, s)
		}
	}
	for _, r := range d.Resources[kindRedirect] {
		var s RedirectRes
		if json.Unmarshal(r.Data, &s) == nil && s.Enabled {
			take(s.Domains, SiteRes{})
		}
	}
	if !site.TLS.Enabled || site.Maintenance != nil && site.Maintenance.Enabled {
		return false
	}
	leads := func(path string) bool {
		found := false
		for _, rt := range site.Routes {
			mt := rt.Match
			var hit bool
			switch mt.PathType {
			case config.PathExact:
				hit = path == mt.Path
			case config.PathRegex:
				hit, _ = regexp.MatchString(mt.Path, path)
			default:
				hit = path == mt.Path || strings.HasPrefix(path, strings.TrimSuffix(mt.Path, "/")+"/")
			}
			if hit && rt.Action.Type != config.ActionConsole {
				return false
			}
			found = found || hit && len(mt.Methods) == 0 && len(mt.Headers) == 0
		}
		return found
	}
	return leads("/") && leads("/login") && leads("/api/v1/auth/login")
}

// reviewAccess opens the IP address again when the name it was closed for no longer leads to the
// console, so that no change made here can lock everybody out. It then stays open until an
// administrator signs in at a name again: a website that gets the same name later is not proven to
// work. An install in the mode "off" is never opened.
func (m *Manager) reviewAccess(ctx context.Context) error {
	ctx = context.WithoutCancel(ctx)
	m.accessMu.Lock()
	defer m.accessMu.Unlock()
	if m.access.Mode != door.ModeClosed {
		return nil
	}
	d, err := m.runningDump(ctx)
	if err != nil {
		return err
	}
	host := m.access.ConfirmedHost
	if ok, err := m.hasWayIn(ctx, d, host); ok || err != nil {
		return err
	}
	a := m.access
	a.Mode, a.ConfirmedHost = door.ModeSetup, ""
	if err := m.setAccess(a); err != nil {
		m.log.Error("cannot save that the console may be opened at the IP address again", "error", err.Error())
		m.access = a // it opens all the same; the next start comes to the same answer
		m.accessDirty.Store(true)
	}
	if a.KeepOpen {
		return nil // it was open all the time
	}
	m.auditRaw(ctx, "system", "", "", "auth.console", "console", "", host, "ok",
		"The console can no longer be opened at https://"+host+", so it can be opened at the server's IP address again")
	m.notify(ctx, "warning", "security", "The console can be opened at the server's IP address again",
		"The console can no longer be opened at https://"+host+": its website or its certificate was removed, switched off or changed. So that nobody is locked out, "+
			"it opens at http://SERVER-IP again, without encryption. This ends when an administrator signs in at an own name of the console over HTTPS.", "")
	return nil
}

// pushAccess tells the engine. When the IP address closes, the open pages are told and their live
// updates end: those at the console's own name connect again by themselves. syncEngine calls it.
func (m *Manager) pushAccess(ctx context.Context) error {
	if err := m.reviewAccess(ctx); err != nil {
		return err
	}
	a := m.engineAccess()
	if err := m.engine.SetConsoleAccess(ctx, a); err != nil {
		return err
	}
	if m.accessTold != a.Open {
		m.accessMu.Lock()
		host := m.access.ConfirmedHost
		m.accessMu.Unlock()
		// The host is for the pages at the IP address, which can ask nothing any more.
		m.hub.publish("access", map[string]any{"open": a.Open, "host": host})
		if !a.Open {
			m.hub.closeAll()
		}
	}
	m.accessTold = a.Open
	return nil
}

// accessWarnings says before a configuration is published that the console's own name will no
// longer lead to the console.
func (m *Manager) accessWarnings(ctx context.Context, d *Dump) ([]string, error) {
	m.accessMu.Lock()
	a := m.access
	m.accessMu.Unlock()
	if a.ConfirmedHost == "" {
		return []string{}, nil
	}
	cur, err := m.runningDump(ctx)
	if err != nil {
		return nil, err
	}
	if works, err := m.hasWayIn(ctx, cur, a.ConfirmedHost); err != nil || !works {
		return []string{}, err
	}
	if then, err := m.hasWayIn(ctx, d, a.ConfirmedHost); err != nil || then {
		return []string{}, err
	}
	msg := "After publishing, this console can no longer be opened at https://" + a.ConfirmedHost + ". "
	switch {
	case a.KeepOpen:
		msg += "It can still be opened at the server's IP address, http://SERVER-IP, without encryption."
	case a.Mode == door.ModeClosed:
		msg += "It then opens at the server's IP address again, http://SERVER-IP, without encryption, until an administrator signs in at an own name of the console over HTTPS."
	default:
		msg += "This installation does not open the server's IP address by itself. Make sure that you can open the console on its own port, or use the command \"" + door.OpenCommand + "\" on the server."
	}
	return []string{msg}, nil
}

func (m *Manager) accessRoutes() {
	m.route("GET", "/console-access", roleAdmin, "Settings", "How this console can be opened, and by whom", func(c *ctx) error {
		return c.ok(c.accessState())
	})
	m.route("PUT", "/console-access", roleAdmin, "Settings", "Change how this console can be opened, and by whom", func(c *ctx) error {
		if c.token != nil {
			return errForbidden("An API token cannot change how the console is opened.")
		}
		var in accessInput
		if err := c.bind(&in); err != nil {
			return err
		}
		if err := c.changeAccess(in); err != nil {
			return err
		}
		return c.ok(c.accessState())
	})
	m.route("GET", "/config/warnings", roleViewer, "Configuration", "What to know before the draft or a revision is published", func(c *ctx) error {
		d, err := m.dumpByRef(c.r.Context(), c.query("to"))
		if err != nil {
			return err
		}
		w, err := m.accessWarnings(c.r.Context(), d)
		if err != nil {
			return err
		}
		return c.ok(map[string]any{"warnings": w})
	})
}

// windowSettle is how long after the end of a window the open pages are ended: until then the
// engine may still let one connect again.
const windowSettle = 2 * time.Second

// watchWindow returns the task that acts on `wabby console open` (door.OpenWindow). The console may
// miss a window while it is down; the window works without it.
func (m *Manager) watchWindow() func(context.Context) {
	var id string
	var ended time.Time
	return func(ctx context.Context) {
		w, open := m.window.Current()
		switch {
		case open:
			ended = time.Time{}
			if w.ID != id {
				id = w.ID
				m.limiter.clear() // first: the owner is about to sign in
				m.windowOpened(ctx, w)
			}
		case id == "":
		case ended.IsZero():
			ended = time.Now()
		case time.Since(ended) >= windowSettle:
			// The live updates of a page stay connected for as long as it is open. Pages at an
			// address that still leads here connect again by themselves.
			id = ""
			m.hub.closeAll()
		}
	}
}

// windowOpened records a window and tells the administrators, once, also when the console starts
// again meanwhile.
func (m *Manager) windowOpened(ctx context.Context, w door.Window) {
	var known bool
	m.db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM audit_events WHERE action = 'auth.console' AND object_id = ?)", w.ID).Scan(&known)
	if known {
		return
	}
	until := w.Until.Local().Format("15:04 MST")
	m.auditRaw(ctx, "command line", "", "", "auth.console", "console", w.ID, "", "ok",
		"Console opened at the server's IP address until "+until+", and sign-in locks cleared")
	m.notify(ctx, "warning", "security", "The console was opened at the server's IP address",
		"Somebody used the command \"wabby console open\" on the server. Until "+until+" the console can be opened at the IP address, without encryption, "+
			"and IP rules and bans do not apply there. Signing in is still needed. If this was not you, find out who can use Docker on the server.", "")
}

// accessAfterRestore opens the IP address again for a restored configuration: the console's own
// address in it may lead nowhere on this machine. What the administrator decided for the
// machine stays, and an install that never opened it does not begin now.
func accessAfterRestore(dataDir string) error {
	path := filepath.Join(dataDir, door.AccessName)
	a, err := door.ReadAccess(path)
	if err != nil {
		return nil // none yet, or not readable, which loadAccess reports
	}
	a.ConfirmedHost = ""
	if a.Mode == door.ModeClosed {
		a.Mode = door.ModeSetup
	}
	return door.WriteAccess(path, a)
}

// refuseNumberNames refuses new names whose last part is a number, such as *.168.1.20. Browsers
// read them as an IP address, so such a website could stand in for the console there. A name the
// object already has stays allowed: refusing it would block every other change of it.
func refuseNumberNames(domains []string, oldDoc map[string]any, f *[]fieldError) {
	had := map[string]bool{}
	if l, ok := oldDoc["domains"].([]any); ok {
		for _, d := range l {
			if s, ok := d.(string); ok {
				had[s] = true
			}
		}
	}
	for i, d := range domains {
		if !had[d] && endsInNumber(d) {
			*f = append(*f, fe(fmt.Sprintf("domains[%d]", i), "%s ends in a number, so browsers read it as an IP address. Use a name.", d))
		}
	}
}

func endsInNumber(domain string) bool {
	last := domain[strings.LastIndexByte(domain, '.')+1:]
	digits := "0123456789"
	if hex, ok := strings.CutPrefix(last, "0x"); ok {
		last, digits = hex, digits+"abcdef"
	}
	return strings.Trim(last, digits) == ""
}

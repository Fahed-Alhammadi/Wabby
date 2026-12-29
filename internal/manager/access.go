package manager

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"os"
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

// Two empty files beside door.AccessName, for the case that it cannot be read or was deleted.
const (
	// newInstallMarker: the installation began with 1.6, so its IP address opens and closes by itself.
	newInstallMarker = "access-new"
	// limitedMarker: the file holds a list of trusted networks.
	limitedMarker = "access-limited"
)

// reopenedMarker is a file that says that a restore opened the IP address again, with the name that
// it was closed for.
const reopenedMarker = "access-reopened"

// marked says whether a marker is there. One that cannot be looked at counts, which is the safe side.
func (m *Manager) marked(name string) bool {
	_, err := os.Stat(filepath.Join(m.opt.DataDir, name))
	return !errors.Is(err, fs.ErrNotExist)
}

func (m *Manager) mark(name string) error {
	return os.WriteFile(filepath.Join(m.opt.DataDir, name), nil, 0o600)
}

// loadAccess reads the state, and decides it once when there is none yet: a new installation
// starts with the IP address open, so that it can be set up at http://SERVER-IP. One that has
// been used before 1.6 stays as it was, because its console may be kept away from port 80 on
// purpose. It must run before seed marks the database as used.
func (m *Manager) loadAccess(ctx context.Context) error {
	path := filepath.Join(m.opt.DataDir, door.AccessName)
	a, err := door.ReadAccess(path)
	var nets []netip.Prefix
	var proxies proxySets
	if err == nil {
		nets, err = parseNetworks(a.Networks)
	}
	if err == nil {
		proxies, err = parseProxies(a.Proxies)
	}
	if err == nil {
		m.access = a
		m.setNetworks(nets, proxies)
		if len(nets) > 0 {
			err = m.mark(limitedMarker)
		}
		if err != nil {
			m.log.Warn("cannot save that only trusted networks may open the console", "error", err.Error())
		}
		return nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		m.access, m.accessDamaged = door.Access{Mode: door.ModeOff}, true
		what := "It stays closed at the server's IP address on port 80. The other ways in work as before."
		if m.marked(limitedMarker) {
			// The file held a list of trusted networks, so nobody gets in until it is put right.
			m.setNetworks([]netip.Prefix{}, nil)
			what = "Only trusted networks could, so now nobody can."
		}
		m.log.Error("cannot read how the console may be opened. "+what, "file", path, "error", err.Error(),
			"open it for a while with", door.OpenCommand)
		m.notify(ctx, "error", "security", "Wabby cannot read how its console may be opened",
			"The file "+door.AccessName+" in the data folder of the console cannot be read. "+what+" Delete it on the server with \"docker exec wabby wabby-entrypoint rm /data/console/"+door.AccessName+"\", "+
				"start Wabby again with \"docker restart wabby\", then look at Settings, Secure address. This command opens the console for 30 minutes: \"docker exec wabby "+door.OpenCommand+"\"", "access-damaged")
		return nil
	}
	fresh := m.marked(newInstallMarker) // somebody deleted a file that could not be read
	if !fresh {
		var used bool
		if err := m.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM settings WHERE key = 'seeded')
			OR EXISTS (SELECT 1 FROM users) OR EXISTS (SELECT 1 FROM revisions)`).Scan(&used); err != nil {
			return err
		}
		fresh = !used
	}
	m.access = door.Access{Mode: door.ModeOff}
	if fresh {
		m.access.Mode = door.ModeSetup
		if err := m.mark(newInstallMarker); err != nil {
			return fmt.Errorf("cannot save how the console is reached: %v", err)
		}
	}
	if err := door.WriteAccess(path, m.access); err != nil {
		if !fresh { // the next start comes to the same answer
			m.log.Warn("cannot save that the console stays closed at the IP address", "error", err.Error())
			return nil
		}
		return fmt.Errorf("cannot save how the console is reached: %v", err)
	}
	m.unmark(limitedMarker)
	return nil
}

func (m *Manager) unmark(name string) {
	if err := os.Remove(filepath.Join(m.opt.DataDir, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		m.log.Warn("cannot remove a file", "file", name, "error", err.Error())
	}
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
	proxies, err := parseProxies(a.Proxies)
	if err != nil {
		return err
	}
	// The marker is there for as long as the file holds a list, and a little longer.
	if len(nets) > 0 {
		if err := m.mark(limitedMarker); err != nil {
			return err
		}
	}
	if err := door.WriteAccess(filepath.Join(m.opt.DataDir, door.AccessName), a); err != nil {
		return err
	}
	if len(nets) == 0 {
		m.unmark(limitedMarker)
	}
	if !slices.Equal(a.Names, m.access.Names) {
		m.certsDirty.Store(true) // the names say which certificates yield
	}
	m.access = a
	m.setNetworks(nets, proxies)
	m.accessDirty.Store(true)
	m.kick()
	return nil
}

// maxNames is how many names of the console are remembered as proven.
const maxNames = 8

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
	proof, err := m.provesName(ctx, r, a, host)
	if err == nil && proof != nil {
		err = m.rememberConsoleNames(ctx, host)
	}
	if err == nil && proof != nil {
		// Every name that was proven counts, so that losing one of them opens nothing.
		a.Names = append([]door.ProvenName{*proof}, slices.DeleteFunc(slices.Clone(a.Names), func(n door.ProvenName) bool { return n.Host == host })...)
		a.Names = a.Names[:min(len(a.Names), maxNames)]
		if a.Mode == door.ModeSetup {
			a.Mode = door.ModeClosed
		}
		if a.Mode == m.access.Mode && slices.Equal(a.Names, m.access.Names) {
			return
		}
	}
	closes := a.Mode != m.access.Mode
	if err == nil && proof != nil {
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
// console can be opened at this name from now on. If so it returns what to remember.
func (m *Manager) provesName(ctx context.Context, r *http.Request, a door.Access, host string) (*door.ProvenName, error) {
	d, err := m.runningDump(ctx)
	if err != nil || !leadsToConsole(d, host) {
		return nil, err
	}
	certs, err := m.certsFor(ctx, d, host)
	if err != nil {
		return nil, err
	}
	have, _, err := m.proxiesOf(ctx, d)
	if err != nil {
		return nil, err
	}
	proxies, _ := parseProxies(have)
	from := door.Sent(r)
	visitor, _ := proxies.visitor(from)
	switch c := servedCert(shownCerts(certs, a, host), host); {
	case visitor != from.Peer: // the browser saw the certificate of the proxy
		return &door.ProvenName{Host: host}, nil
	case c != nil && c.validNow():
		return &door.ProvenName{Host: host, Issuer: issuerOf(c.certPEM)}, nil
	case c == nil && trustsProxies(d):
		// The engine refuses HTTPS for a name without any certificate, so a trusted proxy ended it.
		// With an expired one it may have been the engine, and a visitor who passed over the warning.
		return &door.ProvenName{Host: host}, nil
	}
	return nil, nil
}

// hasWayIn says whether the console can still be opened at a proven name with this configuration.
// An expired certificate counts here: it does not open the IP address by itself. One of an issuer
// that browsers may not know does not: the console tells them to accept no certificate but a good
// one at its name, so they would offer no way past the warning.
func (m *Manager) hasWayIn(ctx context.Context, d *Dump, a door.Access, name door.ProvenName) (bool, error) {
	if !leadsToConsole(d, name.Host) {
		return false, nil
	}
	if name.Issuer == "" && trustsProxies(d) { // one of them ended HTTPS
		return true, nil
	}
	certs, err := m.certsFor(ctx, d, name.Host)
	c := servedCert(shownCerts(certs, a, name.Host), name.Host)
	if err != nil || c == nil {
		return false, err
	}
	return !c.validNow() || goodAt(name, c), nil
}

// goodAt says whether browsers that opened the console at a proven name take this certificate there too.
func goodAt(name door.ProvenName, c *Certificate) bool {
	return issuerOf(c.certPEM) == name.Issuer || publiclyTrusted(c.certPEM)
}

// yieldsAt lists the names of the console at which a certificate must not take the place of a good one.
// Anybody who may edit websites can have Wabby issue one with a wildcard that covers such a name, and
// the engine would show it there as soon as it ends later. An imported one is left alone: only an
// administrator can add it for these names, who may want exactly that. So is an install from before 1.6.
func yieldsAt(a door.Access, c *Certificate) (names []string) {
	if a.Mode == door.ModeOff || c.Source == "imported" {
		return nil
	}
	for _, n := range a.Names {
		if n.Issuer != "" && hasName(c.Domains, n.Host) && !goodAt(n, c) {
			names = append(names, n.Host)
		}
	}
	return names
}

// shownCerts leaves out the certificates that yield at a name, unless no other is valid, as the engine does it.
func shownCerts(certs []*Certificate, a door.Access, host string) []*Certificate {
	first := slices.DeleteFunc(slices.Clone(certs), func(c *Certificate) bool { return c.retired || slices.Contains(yieldsAt(a, c), host) })
	if slices.ContainsFunc(first, (*Certificate).validNow) {
		return first
	}
	return certs
}

// waysIn returns the proven names that lead to the console with this configuration.
func (m *Manager) waysIn(ctx context.Context, d *Dump, a door.Access, names []door.ProvenName) (work []door.ProvenName, err error) {
	for _, n := range names {
		ok, err := m.hasWayIn(ctx, d, a, n)
		if err != nil {
			return nil, err
		}
		if ok {
			work = append(work, n)
		}
	}
	return work, nil
}

func (c *Certificate) validNow() bool {
	t := time.Now()
	return !t.Before(parseTime(c.NotBefore)) && t.Before(parseTime(c.NotAfter))
}

// servedCert returns the certificate that the engine shows for a name: a valid one before an expired
// one, the exact name before a wildcard, then the one that ends last (certStore.lookup).
func servedCert(certs []*Certificate, host string) (best *Certificate) {
	exact := func(c *Certificate) bool { return slices.Contains(c.Domains, host) }
	for _, c := range certs {
		switch {
		case best == nil:
			best = c
		case c.validNow() != best.validNow():
			if c.validNow() {
				best = c
			}
		case exact(c) != exact(best):
			if exact(c) {
				best = c
			}
		case parseTime(c.NotAfter).After(parseTime(best.NotAfter)):
			best = c
		}
	}
	return best
}

// issuerOf names who issued a certificate: its name and key. One that signed itself is its own
// issuer, so another one with the same name is somebody else.
func issuerOf(chain string) string {
	leaf, err := parseChain(chain)
	if err != nil {
		return ""
	}
	if bytes.Equal(leaf.RawIssuer, leaf.RawSubject) {
		return sha256hex(string(leaf.RawSubjectPublicKeyInfo))
	}
	return sha256hex(string(leaf.RawIssuer) + "|" + string(leaf.AuthorityKeyId))
}

// keepsConsoleCert refuses somebody who is no administrator a change of the certificates that cover a
// name of this console: an installation that is only reached at its name could then be shut. One from before 1.6 has its own
// port, so there nothing changes.
func (c *ctx) keepsConsoleCert(domains []string) error {
	m := c.m
	if c.role() == roleAdmin {
		return nil
	}
	m.accessMu.Lock()
	a, damaged := m.access, m.accessDamaged
	m.accessMu.Unlock()
	if a.Mode == door.ModeOff && !damaged {
		return nil
	}
	var names []string
	for _, n := range a.Names {
		names = append(names, n.Host)
	}
	d, err := m.runningDump(c.r.Context())
	if err != nil {
		return err
	}
	names = append(names, m.consoleNames(d)...)
	for _, d := range domains {
		if slices.ContainsFunc(names, func(n string) bool { return hasName([]string{d}, n) || hasName([]string{n}, d) }) {
			return errForbidden("%s is a name of this console or its sign-in page. Only an administrator can add a certificate for it, or stop or remove one.", d)
		}
	}
	return nil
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

// certsFor returns the certificates the engine has for a name with a configuration.
func (m *Manager) certsFor(ctx context.Context, d *Dump, host string) ([]*Certificate, error) {
	certs, err := m.listCerts(ctx)
	markRetired(certs, d)
	return slices.DeleteFunc(certs, func(c *Certificate) bool {
		if c.certPEM == "" || c.keySecret == "" || !hasName(c.Domains, host) {
			return true
		}
		leaf, err := parseChain(c.certPEM)
		return err != nil || len(leaf.DNSNames) == 0 // a name in the old place alone does not count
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
	site := siteAt(d, host)
	if !site.TLS.Enabled || site.Maintenance != nil && site.Maintenance.Enabled {
		return false
	}
	leads := func(path string) bool {
		found := false
		for _, rt := range site.Routes {
			mt, hit := rt.Match, routeHits(rt.Match, path)
			if hit && rt.Action.Type != config.ActionConsole {
				return false
			}
			found = found || hit && len(mt.Methods) == 0 && len(mt.Headers) == 0
		}
		return found
	}
	return leads("/") && leads("/login") && leads("/api/v1/auth/login")
}

// routeHits says whether a route is for a path. Methods and headers are not looked at.
func routeHits(mt config.Match, path string) (hit bool) {
	switch mt.PathType {
	case config.PathExact:
		return path == mt.Path
	case config.PathRegex:
		hit, _ = regexp.MatchString(mt.Path, path)
		return hit
	}
	return path == mt.Path || strings.HasPrefix(path, strings.TrimSuffix(mt.Path, "/")+"/")
}

// siteAt returns the enabled website that has a name; an exact name comes before a wildcard. It is
// empty when there is none, or a redirect.
func siteAt(d *Dump, host string) (site SiteRes) {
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
	return site
}

// ---- names that people trust ----

// consoleNamesKey is the setting with the names that led to the console or its sign-in page: people have
// them in their bookmarks, and type their password there.
const consoleNamesKey = "consoleNames"

const maxConsoleNames = 1000

func (m *Manager) rememberConsoleNames(ctx context.Context, hosts ...string) error {
	var names []string
	m.loadSetting(ctx, m.db, consoleNamesKey, &names)
	had := len(names)
	for _, h := range hosts {
		if !slices.Contains(names, h) {
			names = append(names, h)
		}
	}
	if len(names) == had {
		return nil
	}
	return m.saveSetting(ctx, m.db, consoleNamesKey, names[max(0, len(names)-maxConsoleNames):])
}

// consoleNames are the names of all websites that lead to this console or are its sign-in page.
func (m *Manager) consoleNames(d *Dump) (names []string) {
	w := m.waysOf(d, nil)
	for _, s := range w.sites {
		if w.opens(s) {
			names = append(names, s.Domains...)
		}
	}
	return names
}

// webName is a name that an ordinary website or redirect answers at. A disabled one answers at none.
type webName struct{ kind, id, domain string }

func (m *Manager) webNames(d *Dump) (out []webName) {
	w := m.waysOf(d, nil)
	for _, kind := range []string{kindSite, kindRedirect} {
		for _, r := range d.Resources[kind] {
			var s struct {
				Enabled bool     `json:"enabled"`
				Domains []string `json:"domains"`
			}
			if json.Unmarshal(r.Data, &s) != nil || !s.Enabled || w.keeps(kind, r.ID) {
				continue
			}
			for _, name := range s.Domains {
				if n, err := config.NormalizeDomain(strings.TrimSpace(name)); err == nil {
					out = append(out, webName{kind, r.ID, n})
				}
			}
		}
	}
	return out
}

// keepsConsoleNames refuses somebody who is no administrator an ordinary website or redirect at a name of
// the console or its sign-in page, or at one that the console had: people would go on to trust what they
// see there. What the draft or the running configuration has already may stay.
func (m *Manager) keepsConsoleNames(ctx context.Context, d *Dump) *apiError {
	draft, err := m.loadDraft(ctx, m.db)
	run := &Dump{}
	if err == nil {
		run, err = m.runningDump(ctx)
	}
	if err != nil {
		return &apiError{Status: 500, Code: "internal", Message: "The configuration could not be read."}
	}
	var had, now []string
	m.loadSetting(ctx, m.db, consoleNamesKey, &had)
	for _, d := range []*Dump{draft, run} {
		now = append(now, m.consoleNames(d)...)
	}
	old := append(m.webNames(draft), m.webNames(run)...)
	for _, n := range m.webNames(d) {
		if slices.Contains(old, n) {
			continue
		}
		// A wildcard beside an exact name of the console is ordinary: the exact name comes first. At a
		// name that the console had, the wildcard would answer.
		takes := hasName(now, n.domain) || hasName(had, n.domain) || slices.ContainsFunc(had, func(h string) bool { return hasName([]string{n.domain}, h) && !hasName(now, h) })
		if takes {
			return errForbidden("%s is a name of this console or its sign-in page, or was one. Only an administrator can use it for something else.", n.domain)
		}
	}
	return nil
}

// rememberLostNames keeps the names that lead to the console or its sign-in page now and will not with
// another configuration.
func (m *Manager) rememberLostNames(ctx context.Context, was, is *Dump) error {
	stay := m.consoleNames(is)
	return m.rememberConsoleNames(ctx, slices.DeleteFunc(m.consoleNames(was), func(n string) bool { return slices.Contains(stay, n) })...)
}

// endSessions ends the sessions that were made at a name which led to this console and does not any more.
// Browsers go on to send their cookies to that name.
func (m *Manager) endSessions(ctx context.Context, was, is *Dump) error {
	wasWays, isWays := m.waysOf(was, nil), m.waysOf(is, nil)
	here := func(d *Dump, w *ways, host string) bool {
		site := siteAt(d, host)
		return slices.ContainsFunc(site.Routes, func(r config.Route) bool { return w.leads(&site, &r) })
	}
	rows, err := m.db.QueryContext(ctx, "SELECT DISTINCT host FROM sessions WHERE host <> ''")
	if err != nil {
		return err
	}
	defer rows.Close()
	var gone []string
	for rows.Next() {
		var host string
		if err := rows.Scan(&host); err != nil {
			return err
		}
		if here(was, wasWays, host) && !here(is, isWays, host) {
			gone = append(gone, host)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	for _, host := range gone {
		if _, err := m.db.ExecContext(ctx, "DELETE FROM sessions WHERE host = ?", host); err != nil {
			return err
		}
	}
	return nil
}

// reviewAccess opens the IP address again when no proven name leads to the console any more, so that
// no change made here can lock everybody out. It then stays open until an administrator signs in at a
// name again: a website that gets the same name later is not proven to work. An install in the mode
// "off" is never opened.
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
	a := m.access
	if a.Names, err = m.waysIn(ctx, d, a, m.access.Names); err != nil {
		return err
	}
	if len(a.Names) > 0 {
		if len(a.Names) < len(m.access.Names) {
			return m.setAccess(a)
		}
		return nil
	}
	host := m.access.Host()
	a.Mode = door.ModeSetup
	if err := m.setAccess(a); err != nil {
		m.log.Error("cannot save that the console may be opened at the IP address again", "error", err.Error())
		m.access = a // it opens all the same; the next start comes to the same answer
		m.accessDirty.Store(true)
	}
	if !a.KeepOpen { // else it was open all the time
		m.addressReopened(ctx, host, "The console can no longer be opened at https://"+host+": its website or its certificate was removed, switched off or changed.")
	}
	return nil
}

func (m *Manager) addressReopened(ctx context.Context, host, why string) {
	m.auditRaw(ctx, "system", "", "", "auth.console", "console", "", host, "ok", "The console can be opened at the server's IP address again. "+why)
	m.notify(ctx, "warning", "security", "The console can be opened at the server's IP address again",
		why+" So that nobody is locked out, it opens at http://SERVER-IP again, without encryption. "+
			"This ends when an administrator signs in at an own name of the console over HTTPS.", "")
}

// syncAddress tells the engine what it must know, and the open pages what became of the address. When
// it closes, their live updates end: those at the console's own name connect again by themselves.
// revision is what the engine runs. Only syncEngine calls it.
func (m *Manager) syncAddress(ctx context.Context, revision string, restarted bool) error {
	due := restarted || m.accessDirty.Swap(false)
	if !due && time.Since(m.accessSeen) >= accessEvery {
		// A certificate ends, or another one begins to count, without anybody doing something.
		m.accessSeen = time.Now()
		if err := m.reviewAccess(ctx); err != nil {
			return err
		}
		due = m.accessDirty.Swap(false)
	}
	if due {
		m.accessSeen = time.Now()
		if err := m.reviewAccess(ctx); err != nil {
			return err
		}
		m.reviewProxies(ctx)
	}
	a := m.engineAccess()
	// Without any configuration the engine opens the address by itself.
	open := a.Open || !a.OffMode && revision == emptyRevision
	was := m.addressOpen.Load()
	if open { // before the engine lets somebody in
		m.addressOpen.Store(true)
	}
	if due {
		if err := m.engine.SetConsoleAccess(ctx, a); err != nil {
			return err
		}
	}
	m.addressOpen.Store(open)
	// An engine that has just started may have had no configuration for a moment.
	if open == was && (open || a.OffMode || !restarted) {
		return nil
	}
	m.accessMu.Lock()
	host := m.access.Host()
	m.accessMu.Unlock()
	// The host is for the pages at the IP address, which can ask nothing any more.
	m.hub.publish("access", map[string]any{"open": open, "host": host})
	if !open {
		m.hub.closeAll()
	}
	return nil
}

// accessEvery is how often the names of the console are looked at when nothing changed.
var accessEvery = time.Minute // changed only by a test

var emptyRevision = config.Empty().Revision

// addressClosed says whether a request came to the IP address although that is closed: the engine let
// it in a moment before.
func (m *Manager) addressClosed(r *http.Request) bool {
	if !viaEngine(r) || !door.AtAddress(r) || m.addressOpen.Load() || !m.engineOnline.Load() {
		return false
	}
	_, open := m.window.Current()
	return !open
}

// accessWarnings says before a configuration is published that the console's own name will no
// longer lead to the console, or that the trusted proxies are not the ones that were approved.
func (m *Manager) accessWarnings(ctx context.Context, d *Dump) ([]string, error) {
	m.accessMu.Lock()
	a := m.access
	m.accessMu.Unlock()
	out := []string{}
	cur, err := m.runningDump(ctx)
	if err != nil {
		return nil, err
	}
	now, err := m.waysIn(ctx, cur, a, a.Names)
	if err != nil {
		return nil, err
	}
	then, err := m.waysIn(ctx, d, a, now)
	if err != nil {
		return nil, err
	}
	if a.Mode == door.ModeOff {
		// Nobody signed in since the certificate changed, perhaps. The name still opens the console.
		leads := func(d *Dump) []door.ProvenName {
			return slices.DeleteFunc(slices.Clone(a.Names), func(n door.ProvenName) bool { return !leadsToConsole(d, n.Host) })
		}
		now, then = leads(cur), leads(d)
	}
	if len(now) > 0 && len(then) == 0 {
		msg := "After publishing, this console can no longer be opened at https://" + now[0].Host + ". "
		switch {
		case a.KeepOpen:
			msg += "It can still be opened at the server's IP address, http://SERVER-IP, without encryption."
		case a.Mode == door.ModeClosed:
			msg += "It then opens at the server's IP address again, http://SERVER-IP, without encryption, until an administrator signs in at an own name of the console over HTTPS."
		default:
			msg += "This installation does not open the server's IP address by itself. Make sure that you can open the console on its own port, or use the command \"" + door.OpenCommand + "\" on the server."
		}
		out = append(out, msg)
	}
	if len(a.Networks) > 0 && m.proxiesDiffer(ctx, d, a.Proxies) && !m.proxiesDiffer(ctx, cur, a.Proxies) {
		out = append(out, "This changes the trusted proxies. Who can open the console still goes by the ones from before, until an administrator approves the new ones under Settings, Secure address. "+
			"Do that before you open the console through a new proxy, or it refuses you.")
	}
	return out, nil
}

func (m *Manager) accessRoutes() {
	m.addressTestRoutes()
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
			if !m.addressOpen.Load() {
				m.accessMu.Lock()
				host := m.access.Host()
				m.accessMu.Unlock()
				m.hub.publish("access", map[string]any{"open": false, "host": host, "window": true})
			}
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
	if a.Mode == door.ModeClosed {
		a.Mode = door.ModeSetup
		if !a.KeepOpen {
			// First, so that the restored console can tell it also when this stops half-way.
			if err := os.WriteFile(filepath.Join(dataDir, reopenedMarker), []byte(a.Host()), 0o600); err != nil {
				return err
			}
		}
	}
	a.Names = nil
	return door.WriteAccess(path, a)
}

// reportReopened tells the administrators, in the restored database, that a restore opened the address.
func (m *Manager) reportReopened(ctx context.Context) {
	host, err := os.ReadFile(filepath.Join(m.opt.DataDir, reopenedMarker))
	if err != nil {
		return
	}
	m.addressReopened(ctx, string(host), "A backup was restored, and nobody has shown yet that the console can be opened at its own name with it.")
	m.unmark(reopenedMarker)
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

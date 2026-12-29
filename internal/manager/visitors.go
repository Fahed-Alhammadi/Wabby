package manager

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/fahed-alhammadi/wabby/internal/config"
	"github.com/fahed-alhammadi/wabby/internal/control"
)

// Visitors are the people who may open the websites behind Wabby's own sign-in page. They are
// not users of the console: nothing here gives anybody a right in it, and the two share no table.
// The engine gets a list of them without any secret and decides by itself what they may open.

const (
	inviteLife       = 72 * time.Hour
	signOutMarker    = "visitors-sign-out" // a file: a restored backup signs everybody out
	maxVisitors      = 10_000
	visitorCollect   = 30 * time.Second
	visitorPushLimit = 5 * time.Second
)

// Visitor is what the console shows about a visitor.
type Visitor struct {
	ID          string   `json:"id"`
	Username    string   `json:"username"`
	Name        string   `json:"name"`
	Email       string   `json:"email"`
	Groups      []string `json:"groups"`
	Disabled    bool     `json:"disabled"`
	HasPassword bool     `json:"hasPassword"`
	TOTPEnabled bool     `json:"totpEnabled"`
	Passkeys    int      `json:"passkeys"`
	Sessions    int      `json:"sessions"`
	CreatedAt   string   `json:"createdAt"`
	LastLoginAt string   `json:"lastLoginAt"`
	// InviteUntil is set while a link waits to be used.
	InviteUntil string `json:"inviteUntil"`

	passwordHash, totpSecret string
	recoveryCodes            []string
	notBefore                int64
}

// secondFactor says whether the visitor has something besides a password.
func (v *Visitor) secondFactor() bool { return v.TOTPEnabled || v.Passkeys > 0 }

// VisitorGroup is a name for a set of visitors. Policies refer to it by id.
type VisitorGroup struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Members int    `json:"members"`
}

const visitorCols = `v.id, v.username, v.name, v.email, v.password_hash, v.totp_secret, v.totp_enabled, v.recovery_codes, v.disabled, v.not_before,
	v.created_at, v.last_login_at,
	(SELECT COALESCE(group_concat(group_id), '') FROM visitor_members WHERE visitor_id = v.id),
	(SELECT COUNT(*) FROM visitor_passkeys WHERE visitor_id = v.id),
	(SELECT COUNT(*) FROM visitor_sessions WHERE visitor_id = v.id AND full = 1 AND ends_at > unixepoch() * 1000),
	(SELECT COALESCE(MAX(expires_at), '') FROM visitor_invites WHERE visitor_id = v.id AND expires_at > ?)`

func scanVisitor(row interface{ Scan(...any) error }) (*Visitor, error) {
	var v Visitor
	var codes, groups string
	if err := row.Scan(&v.ID, &v.Username, &v.Name, &v.Email, &v.passwordHash, &v.totpSecret, &v.TOTPEnabled, &codes, &v.Disabled, &v.notBefore,
		&v.CreatedAt, &v.LastLoginAt, &groups, &v.Passkeys, &v.Sessions, &v.InviteUntil); err != nil {
		return nil, err
	}
	json.Unmarshal([]byte(codes), &v.recoveryCodes)
	v.HasPassword = v.passwordHash != ""
	v.Groups = []string{}
	if groups != "" {
		v.Groups = strings.Split(groups, ",")
	}
	return &v, nil
}

func (m *Manager) listVisitors(ctx context.Context) ([]*Visitor, error) {
	rows, err := m.db.QueryContext(ctx, "SELECT "+visitorCols+" FROM visitors v ORDER BY v.username COLLATE NOCASE", now())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Visitor{}
	for rows.Next() {
		v, err := scanVisitor(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (m *Manager) visitorBy(ctx context.Context, column, value string) (*Visitor, error) {
	return scanVisitor(m.db.QueryRowContext(ctx, "SELECT "+visitorCols+" FROM visitors v WHERE v."+column+" = ?", now(), value))
}

func (m *Manager) listVisitorGroups(ctx context.Context) ([]*VisitorGroup, error) {
	rows, err := m.db.QueryContext(ctx, `SELECT g.id, g.name, (SELECT COUNT(*) FROM visitor_members WHERE group_id = g.id)
		FROM visitor_groups g ORDER BY g.name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*VisitorGroup{}
	for rows.Next() {
		var g VisitorGroup
		if err := rows.Scan(&g.ID, &g.Name, &g.Members); err != nil {
			return nil, err
		}
		out = append(out, &g)
	}
	return out, rows.Err()
}

// ---- the sign-in page and its key ----

// signInKey is the key the console signs tickets with. It is made when it is first needed.
func (m *Manager) signInKey(ctx context.Context) (ed25519.PrivateKey, error) {
	m.signInKeyMu.Lock()
	defer m.signInKeyMu.Unlock()
	if m.signInKeyCache != nil {
		return m.signInKeyCache, nil
	}
	var sealed string
	m.loadSetting(ctx, m.db, "signInKey", &sealed)
	if sealed != "" {
		seed, err := m.unseal(sealed)
		if err != nil || len(seed) != ed25519.SeedSize {
			return nil, errors.New("the key of the sign-in page cannot be read")
		}
		m.signInKeyCache = ed25519.NewKeyFromSeed([]byte(seed))
		return m.signInKeyCache, nil
	}
	seed := make([]byte, ed25519.SeedSize)
	if _, err := rand.Read(seed); err != nil {
		return nil, err
	}
	if err := m.saveSetting(ctx, m.db, "signInKey", m.seal(string(seed))); err != nil {
		return nil, err
	}
	m.signInKeyCache = ed25519.NewKeyFromSeed(seed)
	return m.signInKeyCache, nil
}

func isSignInSite(s *SiteRes) bool {
	return slices.ContainsFunc(s.Routes, func(r config.Route) bool { return r.Action.Type == config.ActionSignIn })
}

// signInURL is the address of a website that is the sign-in page.
func (m *Manager) signInURL(s *SiteRes) (string, error) {
	if len(s.Domains) != 1 || strings.HasPrefix(s.Domains[0], "*") {
		return "", errors.New("the sign-in page needs exactly one plain name, such as login.example.com")
	}
	return "https://" + s.Domains[0] + m.httpsPort(), nil
}

func (m *Manager) httpsPort() string {
	if p := m.opt.PublicHTTPSPort; p != 0 && p != 443 {
		return fmt.Sprintf(":%d", p)
	}
	return ""
}

// signInMap is the running configuration as the sign-in page needs it.
type signInMap struct {
	revision int64
	url      string // "" while there is no sign-in page
	host     string
	sites    []signInSite
}

type signInSite struct {
	name     string
	domains  []string
	policies []sitePolicy
	root     *config.SignInPolicy // of the start page; nil: it needs no sign-in here
}

type sitePolicy struct {
	start string // where a visitor of this policy can begin; "" for a pattern
	p     *config.SignInPolicy
}

// site finds the website of a host, as the engine does, when a policy of the sign-in page is on it.
func (s *signInMap) site(host string) *signInSite {
	// Only a plain name: what comes in here is written by strangers and becomes an address.
	if h, err := config.NormalizeDomain(host); err != nil || h != host || strings.HasPrefix(host, "*") {
		return nil
	}
	_, parent, _ := strings.Cut(host, ".")
	var wild *signInSite
	for i := range s.sites {
		for _, d := range s.sites[i].domains {
			if d == host {
				return &s.sites[i]
			}
			if d == "*."+parent {
				wild = &s.sites[i]
			}
		}
	}
	return wild
}

func mayPass(p *config.SignInPolicy, v *Visitor) bool {
	return p.Everyone || slices.Contains(p.Visitors, v.ID) || slices.ContainsFunc(p.Groups, func(g string) bool { return slices.Contains(v.Groups, g) })
}

// start is the first page of the website that the visitor may open.
func (s *signInSite) start(v *Visitor) (string, bool) {
	if s.root == nil || mayPass(s.root, v) {
		return "/", true
	}
	for _, sp := range s.policies {
		if sp.start != "" && mayPass(sp.p, v) {
			return sp.start, true
		}
	}
	return "", false
}

func (m *Manager) signInMap(ctx context.Context) *signInMap {
	rev, err := m.activeRevision(ctx)
	if err != nil || rev == nil {
		return &signInMap{}
	}
	if c := m.signInCache.Load(); c != nil && c.revision == rev.ID {
		return c
	}
	out := &signInMap{revision: rev.ID}
	d, err := rev.load()
	if err != nil {
		return out
	}
	policies := map[string]*config.SignInPolicy{}
	for _, r := range d.Resources[kindPolicy] {
		var p AccessPolicyRes
		if json.Unmarshal(r.Data, &p) == nil && p.Type == config.PolicySignIn && p.SignIn != nil {
			policies[r.ID] = p.SignIn
		}
	}
	for _, r := range d.Resources[kindSite] {
		var s SiteRes
		if json.Unmarshal(r.Data, &s) != nil || !s.Enabled {
			continue
		}
		if isSignInSite(&s) {
			if u, err := m.signInURL(&s); err == nil {
				out.url, out.host = u, s.Domains[0]
			}
			continue
		}
		site := signInSite{name: s.Name, domains: s.Domains}
		for i := range s.Routes {
			id := s.AccessPolicyID
			if s.Routes[i].AccessPolicyID != "" {
				id = s.Routes[i].AccessPolicyID
			}
			p, match := policies[id], s.Routes[i].Match
			if match.PathType == config.PathPrefix && match.Path == "/" {
				site.root = p
			}
			if p != nil {
				start := match.Path
				if match.PathType == config.PathRegex {
					start = ""
				}
				site.policies = append(site.policies, sitePolicy{start, p})
			}
		}
		if len(site.policies) > 0 {
			out.sites = append(out.sites, site)
		}
	}
	m.signInCache.Store(out)
	return out
}

// openAppWarnings names apps that are behind the sign-in page on one website and open on another.
func openAppWarnings(s *config.Snapshot) []string {
	signIn := map[string]bool{}
	for _, p := range s.AccessPolicies {
		signIn[p.ID] = p.Type == config.PolicySignIn
	}
	behind := map[string][]string{} // app: websites
	for i := range s.Sites {
		for j := range s.Sites[i].Routes {
			if signIn[config.EffectivePolicy(&s.Sites[i], &s.Sites[i].Routes[j])] {
				for _, a := range config.AppAddresses(s, &s.Sites[i].Routes[j]) {
					behind[a] = append(behind[a], s.Sites[i].Name)
				}
			}
		}
	}
	var out []string
	for i := range s.Sites {
		for j := range s.Sites[i].Routes {
			if id := config.EffectivePolicy(&s.Sites[i], &s.Sites[i].Routes[j]); id != "" && id != "none" {
				continue
			}
			for _, a := range config.AppAddresses(s, &s.Sites[i].Routes[j]) {
				if w := behind[a]; len(w) > 0 {
					msg := fmt.Sprintf("The app of the website %s is behind the sign-in page, but %s leads to the same app without a sign-in.", w[0], s.Sites[i].Name)
					if slices.Contains(w, s.Sites[i].Name) {
						msg = fmt.Sprintf("The path %s of the website %s needs no sign-in, while the rest of the same app is behind the sign-in page.", s.Sites[i].Routes[j].Match.Path, s.Sites[i].Name)
					}
					if !slices.Contains(out, msg) {
						out = append(out, msg)
					}
				}
			}
		}
	}
	return out
}

// ---- keeping the engine informed ----

func (m *Manager) visitorList(ctx context.Context) (*control.VisitorList, error) {
	l := &control.VisitorList{IdleSec: int64(m.settings(ctx).SignIn.IdleHours) * 3600, Groups: map[string]string{}, Visitors: []control.Visitor{}, Ended: map[string]int64{}}
	groups, err := m.listVisitorGroups(ctx)
	if err != nil {
		return nil, err
	}
	for _, g := range groups {
		l.Groups[g.ID] = g.Name
	}
	vs, err := m.listVisitors(ctx)
	if err != nil {
		return nil, err
	}
	for _, v := range vs {
		l.Visitors = append(l.Visitors, control.Visitor{ID: v.ID, Username: v.Username, Name: v.Name, Email: v.Email, Groups: v.Groups, Disabled: v.Disabled, NotBefore: v.notBefore})
	}
	rows, err := m.db.QueryContext(ctx, "SELECT session_id, ends_at FROM visitor_ended WHERE ends_at > ?", time.Now().UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var ends int64
		if err := rows.Scan(&id, &ends); err != nil {
			return nil, err
		}
		l.Ended[id] = ends
	}
	return l, rows.Err()
}

// pushVisitors tells the engine who the visitors are now. When it cannot be reached, the
// synchronisation tries again every few seconds. It reports whether the engine knows.
func (m *Manager) pushVisitors(ctx context.Context) bool {
	m.visitorMu.Lock()
	defer m.visitorMu.Unlock()
	m.visitorsDirty.Store(true)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), visitorPushLimit)
	defer cancel()
	l, err := m.visitorList(ctx)
	if err == nil {
		err = m.engine.SetVisitors(ctx, l)
	}
	if err != nil {
		m.log.Warn("the visitors could not be sent to the engine", "error", err.Error())
		return false
	}
	m.visitorsDirty.Store(false)
	return true
}

// visitorsChanged is called after every change that decides who may open what.
func (m *Manager) visitorsChanged(ctx context.Context) bool {
	ok := m.pushVisitors(ctx)
	m.hub.publish("visitors", nil)
	return ok
}

// visitorTick learns from the engine when sessions were last used, and forgets what is over.
func (m *Manager) visitorTick(ctx context.Context) {
	if m.engineOnline.Load() {
		if use, err := m.engine.VisitorUse(ctx); err == nil {
			for id, at := range use {
				m.db.ExecContext(ctx, "UPDATE visitor_sessions SET last_seen = ? WHERE id = ? AND last_seen < ?", at, id, at)
			}
		}
	}
	ms := time.Now().UnixMilli()
	// A day more than the limit: the engine may have been away and know of a later use.
	idle := time.Duration(m.settings(ctx).SignIn.IdleHours)*time.Hour + 24*time.Hour
	m.db.ExecContext(ctx, "DELETE FROM visitor_sessions WHERE ends_at < ? OR last_seen < ?", ms, ms-idle.Milliseconds())
	m.db.ExecContext(ctx, "DELETE FROM visitor_ended WHERE ends_at < ?", ms)
	m.db.ExecContext(ctx, "DELETE FROM visitor_invites WHERE expires_at < ?", now())
	m.db.ExecContext(ctx, "DELETE FROM visitor_places WHERE seen_at < ?", ms-(90*24*time.Hour).Milliseconds())
	m.visitorTries.sweep()
}

// endVisitorSessions signs visitors out everywhere: from this moment on only new sign-ins count.
func (m *Manager) endVisitorSessions(ctx context.Context, q querier, visitorID string) error {
	where, args := "", []any{time.Now().UnixMilli()}
	if visitorID != "" {
		where, args = " WHERE id = ?", append(args, visitorID)
	}
	// After every sign-in there is, also when the clock was ahead at the time and is right now.
	if _, err := q.ExecContext(ctx, `UPDATE visitors SET not_before = 1 + MAX(?, not_before,
		(SELECT COALESCE(MAX(signed_in_at), 0) FROM visitor_sessions WHERE visitor_id = visitors.id))`+where, args...); err != nil {
		return err
	}
	if visitorID == "" {
		_, err := q.ExecContext(ctx, "DELETE FROM visitor_sessions")
		return err
	}
	_, err := q.ExecContext(ctx, "DELETE FROM visitor_sessions WHERE visitor_id = ?", visitorID)
	return err
}

// signOutAfterRestore ends every session when a backup was put back, of visitors and of the console:
// the sessions in it are old, and some of them were ended since. The next sign-in of an
// administrator at the console's own name also closes the IP address again.
func (m *Manager) signOutAfterRestore(ctx context.Context) error {
	path := filepath.Join(m.opt.DataDir, signOutMarker)
	if _, err := os.Stat(path); err != nil {
		return nil
	}
	if err := m.endVisitorSessions(ctx, m.db, ""); err != nil {
		return err
	}
	if _, err := m.db.ExecContext(ctx, "DELETE FROM sessions"); err != nil {
		return err
	}
	m.db.ExecContext(ctx, "DELETE FROM visitor_invites")
	// On another machine something else may stand there.
	if err := m.setConsolePlaces(ctx, []consolePlace{}); err != nil {
		return err
	}
	return os.Remove(path)
}

// ---- the administrator's side ----

type visitorInput struct {
	Username, Name, Email string
	Groups                []string
	Disabled              bool
}

func (m *Manager) checkVisitor(ctx context.Context, in *visitorInput) *apiError {
	var fe []fieldError
	in.Username = strings.TrimSpace(in.Username)
	if !validUsername(in.Username) {
		fe = append(fe, fieldError{"username", "Use 2 to 64 letters, digits, dots, dashes, underscores or @."})
	}
	clean := func(s string) string {
		return strings.Join(strings.Fields(strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return ' '
			}
			return r
		}, s)), " ")
	}
	if in.Name = clean(in.Name); len(in.Name) > 120 {
		fe = append(fe, fieldError{"name", "Use at most 120 characters."})
	}
	if in.Email = strings.TrimSpace(in.Email); in.Email != "" {
		if a, err := mail.ParseAddress(in.Email); err != nil || a.Address != in.Email || len(in.Email) > 254 {
			fe = append(fe, fieldError{"email", "Write a plain address such as jane@example.com."})
		}
	}
	known, err := m.listVisitorGroups(ctx)
	if err != nil {
		return errUnavailable("The groups could not be read.")
	}
	groups := []string{}
	for _, g := range in.Groups {
		if !slices.ContainsFunc(known, func(k *VisitorGroup) bool { return k.ID == g }) {
			fe = append(fe, fieldError{"groups", "One of the groups does not exist any more."})
			break
		}
		if !slices.Contains(groups, g) {
			groups = append(groups, g)
		}
	}
	in.Groups = groups
	if len(fe) > 0 {
		return errInvalid(fe, "%s", fe[0].Message)
	}
	return nil
}

func (m *Manager) setVisitorGroups(ctx context.Context, q querier, id string, groups []string) error {
	if _, err := q.ExecContext(ctx, "DELETE FROM visitor_members WHERE visitor_id = ?", id); err != nil {
		return err
	}
	for _, g := range groups {
		if _, err := q.ExecContext(ctx, "INSERT INTO visitor_members (visitor_id, group_id) VALUES (?, ?)", id, g); err != nil {
			return err
		}
	}
	return nil
}

// invite makes a link with which a visitor sets up the way they sign in. A new link replaces an
// older one that was not used. What the visitor has now keeps working until the link is used.
func (m *Manager) invite(ctx context.Context, v *Visitor) (link, until string, ae *apiError) {
	page := m.signInMap(ctx)
	if page.url == "" {
		return "", "", errConflict("There is no sign-in page yet. Set it up and publish it first.")
	}
	token := randomToken(32)
	until = time.Now().Add(inviteLife).UTC().Format(time.RFC3339Nano)
	m.db.ExecContext(ctx, "DELETE FROM visitor_invites WHERE visitor_id = ?", v.ID)
	if _, err := m.db.ExecContext(ctx, "INSERT INTO visitor_invites (token_hash, visitor_id, created_at, expires_at) VALUES (?, ?, ?, ?)",
		sha256hex(token), v.ID, now(), until); err != nil {
		return "", "", &apiError{Status: 500, Code: "internal", Message: "The link could not be made."}
	}
	// After the #, so it is in no log and in no Referer header.
	return page.url + "/invite#" + token, until, nil
}

// mailChannel is the first email channel that is switched on.
func (m *Manager) mailChannel(ctx context.Context) *ChannelRes {
	channels, _ := listRes[ChannelRes](m, ctx, kindChannel)
	for _, ch := range channels {
		if ch.Type == "smtp" && ch.Enabled && ch.SMTP != nil {
			return &ch
		}
	}
	return nil
}

func (m *Manager) mailInvite(ctx context.Context, ch *ChannelRes, v *Visitor, link string) error {
	cp, smtp := *ch, *ch.SMTP
	smtp.To = []string{v.Email}
	cp.SMTP = &smtp
	sctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	return m.sendSMTP(sctx, &cp, "", "Your sign-in", fmt.Sprintf("Open this link to set up how you sign in. It works once, for 72 hours:\n\n%s\n\nYour username is %s.", link, v.Username))
}

func (m *Manager) visitorRoutes() {
	const tag = "Visitors"
	fresh := func(c *ctx, id string, extra map[string]any) error {
		v, err := m.visitorBy(c.r.Context(), "id", id)
		if err != nil {
			return errMissing
		}
		out := map[string]any{"visitor": v}
		for k, x := range extra {
			out[k] = x
		}
		return c.ok(out)
	}
	m.route("GET", "/visitors", roleOperator, tag, "People who may open websites behind the sign-in page", func(c *ctx) error {
		l, err := m.listVisitors(c.r.Context())
		if err != nil {
			return err
		}
		return c.ok(map[string]any{"visitors": l, "pending": m.visitorsDirty.Load()})
	})
	m.route("POST", "/visitors", roleAdmin, tag, "Add a visitor; the answer has the link for them", func(c *ctx) error {
		var in visitorInput
		if err := c.bind(&in); err != nil {
			return err
		}
		rctx := c.r.Context()
		if ae := m.checkVisitor(rctx, &in); ae != nil {
			return ae
		}
		var n int
		if m.db.QueryRowContext(rctx, "SELECT COUNT(*) FROM visitors").Scan(&n); n >= maxVisitors {
			return errConflict("There are %d people, which is the most there can be.", maxVisitors)
		}
		id := newID()
		err := m.tx(rctx, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(rctx, "INSERT INTO visitors (id, username, name, email, disabled, created_at) VALUES (?, ?, ?, ?, ?, ?)",
				id, in.Username, in.Name, in.Email, in.Disabled, now()); err != nil {
				return err
			}
			return m.setVisitorGroups(rctx, tx, id, in.Groups)
		})
		if isUnique(err) {
			return errInvalid([]fieldError{{"username", "This username is taken."}}, "This username is taken.")
		}
		if err != nil {
			return err
		}
		m.visitorsChanged(rctx)
		c.audit("visitor.create", "visitor", id, in.Username, "Person added to the sign-in page")
		extra := map[string]any{}
		if v, err := m.visitorBy(rctx, "id", id); err == nil {
			if link, until, ae := m.invite(rctx, v); ae == nil {
				extra["link"], extra["until"] = link, until
			}
		}
		return fresh(c, id, extra)
	})
	m.route("PUT", "/visitors/{id}", roleAdmin, tag, "Change a visitor", func(c *ctx) error {
		rctx := c.r.Context()
		old, err := m.visitorBy(rctx, "id", c.param("id"))
		if err != nil {
			return errMissing
		}
		in := visitorInput{old.Username, old.Name, old.Email, old.Groups, old.Disabled}
		if err := c.bind(&in); err != nil {
			return err
		}
		if ae := m.checkVisitor(rctx, &in); ae != nil {
			return ae
		}
		err = m.tx(rctx, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(rctx, "UPDATE visitors SET username = ?, name = ?, email = ?, disabled = ? WHERE id = ?",
				in.Username, in.Name, in.Email, in.Disabled, old.ID); err != nil {
				return err
			}
			if in.Disabled && !old.Disabled { // switched on again later, they sign in anew
				if err := m.endVisitorSessions(rctx, tx, old.ID); err != nil {
					return err
				}
			}
			return m.setVisitorGroups(rctx, tx, old.ID, in.Groups)
		})
		if isUnique(err) {
			return errInvalid([]fieldError{{"username", "This username is taken."}}, "This username is taken.")
		}
		if err != nil {
			return err
		}
		ok := m.visitorsChanged(rctx)
		detail := "Person changed"
		if in.Disabled != old.Disabled {
			detail = map[bool]string{true: "Person disabled", false: "Person enabled"}[in.Disabled]
		}
		c.audit("visitor.update", "visitor", old.ID, in.Username, detail)
		return fresh(c, old.ID, map[string]any{"pending": !ok})
	})
	m.route("DELETE", "/visitors/{id}", roleAdmin, tag, "Delete a visitor", func(c *ctx) error {
		rctx := c.r.Context()
		v, err := m.visitorBy(rctx, "id", c.param("id"))
		if err != nil {
			return errMissing
		}
		m.editMu.Lock() // no policy may be saved with them in this moment
		defer m.editMu.Unlock()
		for _, r := range m.policiesOf(rctx, func(p *config.SignInPolicy) bool { return slices.Contains(p.Visitors, v.ID) }) {
			return errConflict("%s is named in the policy \"%s\". Take them out there first.", v.Username, r)
		}
		if _, err := m.db.ExecContext(rctx, "DELETE FROM visitors WHERE id = ?", v.ID); err != nil {
			return err
		}
		ok := m.visitorsChanged(rctx)
		c.audit("visitor.delete", "visitor", v.ID, v.Username, "Person deleted from the sign-in page")
		return c.ok(map[string]any{"pending": !ok})
	})
	m.route("POST", "/visitors/{id}/invite", roleAdmin, tag, "Make a new link with which a visitor sets up their sign-in", func(c *ctx) error {
		var in struct{ Send bool }
		if err := c.bind(&in); err != nil {
			return err
		}
		rctx := c.r.Context()
		v, err := m.visitorBy(rctx, "id", c.param("id"))
		if err != nil {
			return errMissing
		}
		var ch *ChannelRes
		if in.Send { // looked at first: making a new link ends the one they may have already
			if v.Email == "" {
				return errInvalid([]fieldError{{"email", "This person has no email address."}}, "This person has no email address.")
			}
			if ch = m.mailChannel(rctx); ch == nil {
				return errConflict("No email channel is set up. Copy the link instead, or add one under Notification channels.")
			}
		}
		link, until, ae := m.invite(rctx, v)
		if ae != nil {
			return ae
		}
		c.audit("visitor.invite", "visitor", v.ID, v.Username, "Link for signing in made")
		if in.Send {
			if err := m.mailInvite(rctx, ch, v, link); err != nil {
				return fresh(c, v.ID, map[string]any{"link": link, "until": until, "sent": false, "problem": "The email could not be sent: " + truncate(err.Error(), 300)})
			}
		}
		return fresh(c, v.ID, map[string]any{"link": link, "until": until, "sent": in.Send})
	})
	m.route("POST", "/visitors/{id}/signout", roleAdmin, tag, "Sign a visitor out everywhere", func(c *ctx) error {
		rctx := c.r.Context()
		v, err := m.visitorBy(rctx, "id", c.param("id"))
		if err != nil {
			return errMissing
		}
		if err := m.endVisitorSessions(rctx, m.db, v.ID); err != nil {
			return err
		}
		ok := m.visitorsChanged(rctx)
		c.audit("visitor.signout", "visitor", v.ID, v.Username, "Person signed out everywhere")
		return c.ok(map[string]any{"pending": !ok})
	})
	m.route("POST", "/visitors/signout", roleAdmin, tag, "Sign every visitor out", func(c *ctx) error {
		rctx := c.r.Context()
		if err := m.endVisitorSessions(rctx, m.db, ""); err != nil {
			return err
		}
		ok := m.visitorsChanged(rctx)
		c.audit("visitor.signout", "visitor", "", "everyone", "Everybody signed out")
		return c.ok(map[string]any{"pending": !ok})
	})

	m.route("GET", "/visitor-groups", roleOperator, tag, "Groups of visitors", func(c *ctx) error {
		l, err := m.listVisitorGroups(c.r.Context())
		if err != nil {
			return err
		}
		return c.ok(l)
	})
	groupName := func(c *ctx) (string, error) {
		var in struct{ Name string }
		if err := c.bind(&in); err != nil {
			return "", err
		}
		n := strings.Join(strings.Fields(in.Name), " ")
		if n == "" || len(n) > 64 || strings.ContainsFunc(n, func(r rune) bool { return r == ',' || unicode.IsControl(r) }) {
			return "", errInvalid([]fieldError{{"name", "Use 1 to 64 characters, without a comma."}}, "Use 1 to 64 characters, without a comma.")
		}
		return n, nil
	}
	taken := errInvalid([]fieldError{{"name", "There is a group with this name."}}, "There is a group with this name.")
	m.route("POST", "/visitor-groups", roleAdmin, tag, "Add a group", func(c *ctx) error {
		n, err := groupName(c)
		if err != nil {
			return err
		}
		g := VisitorGroup{ID: newID(), Name: n}
		_, err = m.db.ExecContext(c.r.Context(), "INSERT INTO visitor_groups (id, name, created_at) VALUES (?, ?, ?)", g.ID, g.Name, now())
		if isUnique(err) {
			return taken
		}
		if err != nil {
			return err
		}
		m.visitorsChanged(c.r.Context())
		c.audit("visitor.group", "visitorGroup", g.ID, g.Name, "Group added")
		return c.json(201, g)
	})
	m.route("PUT", "/visitor-groups/{id}", roleAdmin, tag, "Rename a group", func(c *ctx) error {
		n, err := groupName(c)
		if err != nil {
			return err
		}
		res, err := m.db.ExecContext(c.r.Context(), "UPDATE visitor_groups SET name = ? WHERE id = ?", n, c.param("id"))
		if isUnique(err) {
			return taken
		}
		if err != nil {
			return err
		}
		if k, _ := res.RowsAffected(); k == 0 {
			return errMissing
		}
		m.visitorsChanged(c.r.Context())
		c.audit("visitor.group", "visitorGroup", c.param("id"), n, "Group renamed")
		return c.noContent()
	})
	m.route("DELETE", "/visitor-groups/{id}", roleAdmin, tag, "Delete a group", func(c *ctx) error {
		rctx, id := c.r.Context(), c.param("id")
		var name string
		if m.db.QueryRowContext(rctx, "SELECT name FROM visitor_groups WHERE id = ?", id).Scan(&name) != nil {
			return errMissing
		}
		m.editMu.Lock()
		defer m.editMu.Unlock()
		if used := m.policiesOf(rctx, func(p *config.SignInPolicy) bool { return slices.Contains(p.Groups, id) }); len(used) > 0 {
			return errConflict("The group \"%s\" is used by the policy %s.", name, strings.Join(used, ", "))
		}
		if _, err := m.db.ExecContext(rctx, "DELETE FROM visitor_groups WHERE id = ?", id); err != nil {
			return err
		}
		m.visitorsChanged(rctx)
		c.audit("visitor.group", "visitorGroup", id, name, "Group deleted")
		return c.noContent()
	})

	m.route("GET", "/signin-page", roleOperator, tag, "The sign-in page: address and settings", func(c *ctx) error {
		rctx := c.r.Context()
		out := map[string]any{"settings": m.settings(rctx).SignIn, "url": m.signInMap(rctx).url, "siteId": "", "domain": "", "enabled": false}
		sites, _ := listRes[SiteRes](m, rctx, kindSite)
		for _, s := range sites {
			if isSignInSite(&s) && len(s.Domains) > 0 {
				out["siteId"], out["domain"], out["enabled"] = s.ID, s.Domains[0], s.Enabled
			}
		}
		weak := []string{}
		if vs, err := m.listVisitors(rctx); err == nil {
			for _, v := range vs {
				if v.HasPassword && !v.TOTPEnabled && m.usableKeys(rctx, v) == 0 {
					weak = append(weak, v.ID)
				}
			}
		}
		out["withoutSecondFactor"] = weak
		return c.ok(out)
	})
	m.route("PUT", "/signin-page", roleAdmin, tag, "Change how long people stay signed in and whether they need a second factor", func(c *ctx) error {
		rctx := c.r.Context()
		st := m.settings(rctx)
		if err := c.bind(&st.SignIn); err != nil {
			return err
		}
		st.clamp()
		if err := m.saveSetting(rctx, m.db, "console", st); err != nil {
			return err
		}
		ok := m.visitorsChanged(rctx)
		c.audit("visitor.settings", "settings", "signIn", "Sign-in page", "Settings of the sign-in page changed")
		return c.ok(map[string]any{"settings": st.SignIn, "pending": !ok})
	})
}

// policiesOf names the policies for which f is true, in the draft and in what is running.
func (m *Manager) policiesOf(ctx context.Context, f func(*config.SignInPolicy) bool) []string {
	var out []string
	ps, _ := listRes[AccessPolicyRes](m, ctx, kindPolicy)
	for _, p := range ps {
		if p.SignIn != nil && f(p.SignIn) {
			out = append(out, p.Name)
		}
	}
	if rev, err := m.activeRevision(ctx); err == nil && rev != nil {
		if d, err := rev.load(); err == nil {
			for _, r := range d.Resources[kindPolicy] {
				var p AccessPolicyRes
				if json.Unmarshal(r.Data, &p) == nil && p.SignIn != nil && f(p.SignIn) && !slices.Contains(out, p.Name) {
					out = append(out, p.Name+" (still running, publish your changes first)")
				}
			}
		}
	}
	return out
}

// nobodyWarnings names policies of a revision whose people were all deleted since.
func (m *Manager) nobodyWarnings(ctx context.Context, s *config.Snapshot) []string {
	var out []string
	groups, _ := m.listVisitorGroups(ctx)
	visitors, _ := m.listVisitors(ctx)
	for _, p := range s.AccessPolicies {
		if p.SignIn == nil || p.SignIn.Everyone || slices.ContainsFunc(groups, func(g *VisitorGroup) bool { return slices.Contains(p.SignIn.Groups, g.ID) }) ||
			slices.ContainsFunc(visitors, func(v *Visitor) bool { return slices.Contains(p.SignIn.Visitors, v.ID) }) {
			continue
		}
		out = append(out, fmt.Sprintf("Nobody can pass the policy %s: none of its groups and people exists any more.", p.Name))
	}
	return out
}

// movedPageWarnings says who cannot sign in any more because the sign-in page has another name:
// a passkey belongs to the address it was made at.
func (m *Manager) movedPageWarnings(ctx context.Context, s *config.Snapshot) []string {
	host := ""
	for i := range s.Sites {
		if slices.ContainsFunc(s.Sites[i].Routes, func(r config.Route) bool { return r.Action.Type == config.ActionSignIn }) && len(s.Sites[i].Domains) > 0 {
			host = s.Sites[i].Domains[0]
		}
	}
	if host == "" {
		return nil
	}
	var lost, stuck int
	m.db.QueryRowContext(ctx, "SELECT COUNT(DISTINCT visitor_id) FROM visitor_passkeys WHERE rp_id <> ?", host).Scan(&lost)
	if lost == 0 {
		return nil
	}
	m.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM visitors v WHERE v.password_hash = '' AND EXISTS (SELECT 1 FROM visitor_passkeys k WHERE k.visitor_id = v.id)
		AND NOT EXISTS (SELECT 1 FROM visitor_passkeys k WHERE k.visitor_id = v.id AND k.rp_id = ?)`, host).Scan(&stuck)
	return []string{fmt.Sprintf("Passkeys made at an earlier address of the sign-in page do not work at %s. People who have such passkeys: %d. People who cannot sign in without a new link: %d.", host, lost, stuck)}
}

// cleanSignInPolicy tidies what the form sent and names what does not exist.
func (m *Manager) cleanSignInPolicy(ctx context.Context, p *config.SignInPolicy) []fieldError {
	var fe []fieldError
	groups, _ := m.listVisitorGroups(ctx)
	visitors, _ := m.listVisitors(ctx)
	p.Groups, p.Visitors = uniq(p.Groups), uniq(p.Visitors)
	for _, id := range p.Groups {
		if !slices.ContainsFunc(groups, func(g *VisitorGroup) bool { return g.ID == id }) {
			fe = append(fe, fieldError{"signIn.groups", "A group of this policy does not exist here (" + clipText(id) + "). An export has no groups and people: add them, then choose them in the policy."})
			break
		}
	}
	for _, id := range p.Visitors {
		if !slices.ContainsFunc(visitors, func(v *Visitor) bool { return v.ID == id }) {
			fe = append(fe, fieldError{"signIn.visitors", "A person of this policy does not exist here (" + clipText(id) + "). An export has no groups and people: add them, then choose them in the policy."})
			break
		}
	}
	p.OpenPaths = uniq(p.OpenPaths)
	return fe
}

func clipText(s string) string { return cutText(s, 40) }

func uniq(in []string) []string {
	out := []string{}
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

func publicKeyText(k ed25519.PrivateKey) string {
	return base64.StdEncoding.EncodeToString(k.Public().(ed25519.PublicKey))
}

package manager

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
)

// Passkeys (WebAuthn) are a second way to sign in to the console, next to the password. A
// passkey is asked for with user verification (fingerprint, face or the device PIN), so it
// counts as two factors on its own and no two-factor code follows.
//
// A passkey belongs to the address the console was opened at when it was made: the browser
// only offers it there. Browsers allow passkeys over HTTPS and on localhost, and never for an
// IP address, so the console says so instead of failing.

const (
	maxPasskeysPerUser = 20
	passkeyCeremonyTTL = 5 * time.Minute
)

// Passkey is what the Account page lists. The key itself never leaves the database.
type Passkey struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	RPID       string `json:"rpId"`
	Synced     bool   `json:"synced"`
	CreatedAt  string `json:"createdAt"`
	LastUsedAt string `json:"lastUsedAt"`
}

// passkeyCeremony is one started registration or sign-in, kept until the browser answers.
type passkeyCeremony struct {
	data    webauthn.SessionData
	userID  string // set for a registration
	rpID    string
	expires time.Time
}

type passkeyCeremonies struct {
	mu sync.Mutex
	m  map[string]passkeyCeremony
}

func (p *passkeyCeremonies) put(c passkeyCeremony) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.m == nil {
		p.m = map[string]passkeyCeremony{}
	}
	if len(p.m) > 5000 { // bounded: anyone can start a sign-in
		for k, v := range p.m {
			if time.Now().After(v.expires) {
				delete(p.m, k)
			}
		}
		if len(p.m) > 5000 {
			// Still full: the oldest go, so that those who are in the middle of it can finish.
			ids := slices.SortedFunc(maps.Keys(p.m), func(a, b string) int { return p.m[a].expires.Compare(p.m[b].expires) })
			for _, id := range ids[:1000] {
				delete(p.m, id)
			}
		}
	}
	c.expires = time.Now().Add(passkeyCeremonyTTL)
	id := randomToken(24)
	p.m[id] = c
	return id
}

// take returns a ceremony once. A second answer to the same challenge finds nothing.
func (p *passkeyCeremonies) take(id string) (passkeyCeremony, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	c, ok := p.m[id]
	delete(p.m, id)
	return c, ok && time.Now().Before(c.expires)
}

// passkeyUser is a console user as the WebAuthn library wants to see one.
type passkeyUser struct {
	u     *User
	creds []webauthn.Credential
}

func (p passkeyUser) WebAuthnID() []byte                         { return []byte(p.u.ID) }
func (p passkeyUser) WebAuthnName() string                       { return p.u.Username }
func (p passkeyUser) WebAuthnCredentials() []webauthn.Credential { return p.creds }
func (p passkeyUser) WebAuthnDisplayName() string {
	if p.u.Name != "" {
		return p.u.Name
	}
	return p.u.Username
}

func passkeyKey(id []byte) string { return base64.RawURLEncoding.EncodeToString(id) }

// passkeyRP works out the address the browser is at. It is the relying party of the passkey.
// The Origin header must name the same host the request was sent to, as for every other write.
func (m *Manager) passkeyRP(r *http.Request) (*webauthn.WebAuthn, string, *apiError) {
	o, err := url.Parse(r.Header.Get("Origin"))
	if err != nil || o.Host == "" || !strings.EqualFold(o.Host, r.Host) || (o.Scheme != "https" && o.Scheme != "http") {
		return nil, "", errForbidden("The request came from another website and was refused.")
	}
	host := strings.ToLower(o.Hostname())
	if h, _, err := net.SplitHostPort(o.Host); err == nil {
		host = strings.ToLower(strings.Trim(h, "[]"))
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return nil, "", errBad("Passkeys do not work when the console is opened by IP address. Open it by a name, over HTTPS.")
	}
	local := host == "localhost" || strings.HasSuffix(host, ".localhost")
	if o.Scheme != "https" && !local {
		return nil, "", errBad("Passkeys need HTTPS. Open the console through a website with HTTPS and try again.")
	}
	w, err := webauthn.New(&webauthn.Config{RPID: host, RPDisplayName: "Wabby", RPOrigins: []string{o.Scheme + "://" + o.Host},
		AttestationPreference: protocol.PreferNoAttestation})
	if err != nil {
		return nil, "", errBad("Passkeys cannot be used at this address: %v", err)
	}
	return w, host, nil
}

func (m *Manager) passkeyCreds(ctx context.Context, userID string) ([]webauthn.Credential, error) {
	rows, err := m.db.QueryContext(ctx, "SELECT credential FROM passkeys WHERE user_id = ?", userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []webauthn.Credential
	for rows.Next() {
		var raw string
		var c webauthn.Credential
		if rows.Scan(&raw) == nil && json.Unmarshal([]byte(raw), &c) == nil {
			out = append(out, c)
		}
	}
	return out, rows.Err()
}

func (m *Manager) passkeyRoutes() {
	m.route("POST", "/auth/passkey/options", rolePublic, "Sign-in", "Begin sign-in with a passkey", m.hPasskeyLoginBegin)
	m.route("POST", "/auth/passkey", rolePublic, "Sign-in", "Finish sign-in with a passkey", m.hPasskeyLogin)
	m.route("GET", "/auth/passkeys", roleAny, "Account", "Your passkeys", m.hPasskeys)
	m.route("POST", "/auth/passkeys/options", roleAny, "Account", "Begin adding a passkey", m.hPasskeyAddBegin)
	m.route("POST", "/auth/passkeys", roleAny, "Account", "Finish adding a passkey", m.hPasskeyAdd)
	m.route("PUT", "/auth/passkeys/{id}", roleAny, "Account", "Rename a passkey", m.hPasskeyRename)
	m.route("DELETE", "/auth/passkeys/{id}", roleAny, "Account", "Remove a passkey", m.hPasskeyDelete)
}

// anyPasskey tells the sign-in page whether to offer the passkey button at all.
func (m *Manager) anyPasskey(ctx context.Context) bool {
	var n int
	m.db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM passkeys)").Scan(&n)
	return n == 1
}

// ---- sign-in ----

// passkeyTries names what counts wrong passkeys: the address, or a browser that signed in before.
func (c *ctx) passkeyTries() string {
	if id, known := c.m.knownBrowser(c.r.Context(), c.r); known != nil {
		return "passkeys of " + id
	}
	return c.addressKey()
}

func (m *Manager) hPasskeyLoginBegin(c *ctx) error {
	if !sameOrigin(c.r, m.isHTTPS(c.r)) {
		return errForbidden("The request came from another website and was refused.")
	}
	if p := m.setupProblem.Load(); p != nil {
		return errUnavailable("%s", *p)
	}
	if d := m.limiter.blocked(c.passkeyTries()); d > 0 {
		return &apiError{Status: 429, Code: "locked", Message: "Too many failed attempts. Try again later."}
	}
	w, rpID, ae := m.passkeyRP(c.r)
	if ae != nil {
		return ae
	}
	// No list of allowed passkeys: the browser shows the ones it has for this address, and the
	// answer says which user it is. So this call tells a stranger nothing about who exists.
	opts, data, err := w.BeginDiscoverableLogin(webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		return err
	}
	return c.ok(map[string]any{"state": m.passkeyState.put(passkeyCeremony{data: *data, rpID: rpID}), "publicKey": opts.Response})
}

func (m *Manager) hPasskeyLogin(c *ctx) error {
	var in struct {
		State      string
		Credential json.RawMessage
	}
	if err := c.bind(&in); err != nil {
		return err
	}
	if !sameOrigin(c.r, m.isHTTPS(c.r)) {
		return errForbidden("The request came from another website and was refused.")
	}
	rctx := c.r.Context()
	st := m.settings(rctx)
	triesKey := c.passkeyTries()
	if d := m.limiter.blocked(triesKey); d > 0 {
		return &apiError{Status: 429, Code: "locked", Message: "Too many failed attempts. Try again later."}
	}
	w, rpID, ae := m.passkeyRP(c.r)
	if ae != nil {
		return ae
	}
	cer, ok := m.passkeyState.take(in.State)
	if !ok || cer.userID != "" || cer.rpID != rpID {
		return &apiError{Status: 401, Code: "expired", Message: "That took too long. Try again."}
	}
	denied := func(who, why string) error {
		m.limiter.fail(triesKey, st.LoginMaxFailures*4, 10*time.Minute, time.Duration(st.LockoutMinutes)*time.Minute)
		m.auditRaw(rctx, who, "", c.ip, "auth.login", "user", "", who, "denied", why)
		return &apiError{Status: 401, Code: "bad_credentials", Message: "This passkey is not known here. Sign in with your password."}
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(in.Credential)
	if err != nil {
		return denied("passkey", "Passkey answer could not be read")
	}
	var u *User
	var rowID, storedRP string
	_, cred, err := w.ValidatePasskeyLogin(func(rawID, userHandle []byte) (webauthn.User, error) {
		// The passkey names the user. It must be one of that user's own, made at this address.
		var uid, raw string
		err := m.db.QueryRowContext(rctx, "SELECT id, user_id, rp_id, credential FROM passkeys WHERE credential_id = ?",
			passkeyKey(rawID)).Scan(&rowID, &uid, &storedRP, &raw)
		if err != nil || uid != string(userHandle) {
			return nil, errors.New("unknown passkey")
		}
		var one webauthn.Credential
		if json.Unmarshal([]byte(raw), &one) != nil {
			return nil, errors.New("unknown passkey")
		}
		if u, err = m.userByID(rctx, uid); err != nil {
			return nil, errors.New("unknown user")
		}
		return passkeyUser{u, []webauthn.Credential{one}}, nil
	}, cer.data, parsed)
	if err != nil || u == nil || storedRP != rpID {
		who := "passkey"
		if u != nil {
			who = u.Username
		}
		return denied(who, "Passkey refused")
	}
	if u.Disabled {
		return denied(u.Username, "Passkey of a disabled account")
	}
	if cred.Authenticator.CloneWarning {
		// The counter went backwards: there may be a copy of this passkey. Refuse it and keep
		// the stored state, so the owner sees the entry in the audit log.
		return denied(u.Username, "Passkey refused: its use counter went backwards, which can mean it was copied")
	}
	m.db.ExecContext(rctx, "UPDATE passkeys SET credential = ?, last_used_at = ? WHERE id = ?", mustJSON(cred), now(), rowID)
	if c.sess != nil {
		// A half-finished password sign-in in the same browser ends here.
		m.db.ExecContext(rctx, "DELETE FROM sessions WHERE id_hash = ?", c.sess.IDHash)
	}
	s, err := m.newSession(rctx, c.w, c.r, u, false, "passkey")
	if err != nil {
		return err
	}
	m.loginDone(rctx, c.r, s, u, c.ip, "passkey")
	return c.ok(map[string]any{"user": u, "csrf": s.CSRF})
}

// ---- the user's own passkeys ----

func (m *Manager) hPasskeys(c *ctx) error {
	rows, err := m.db.QueryContext(c.r.Context(), `SELECT id, name, rp_id, credential, created_at, last_used_at FROM passkeys
		WHERE user_id = ? ORDER BY created_at`, c.user.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	out := []Passkey{}
	for rows.Next() {
		var p Passkey
		var raw string
		if err := rows.Scan(&p.ID, &p.Name, &p.RPID, &raw, &p.CreatedAt, &p.LastUsedAt); err != nil {
			return err
		}
		var cred webauthn.Credential
		if json.Unmarshal([]byte(raw), &cred) == nil {
			p.Synced = cred.Flags.BackupState
		}
		out = append(out, p)
	}
	return c.ok(out)
}

func (m *Manager) passkeyOwner(c *ctx) *apiError {
	if c.token != nil || c.sess == nil {
		return errForbidden("An API token cannot change passkeys.")
	}
	return nil
}

func (m *Manager) hPasskeyAddBegin(c *ctx) error {
	var in struct{ Password string }
	if err := c.bind(&in); err != nil {
		return err
	}
	if ae := m.passkeyOwner(c); ae != nil {
		return ae
	}
	rctx := c.r.Context()
	// A passkey is a new way into the account, so the password is asked again. Somebody at an
	// unlocked screen cannot add their own.
	if ae := c.confirm("password", in.Password); ae != nil {
		return ae
	}
	w, rpID, ae := m.passkeyRP(c.r)
	if ae != nil {
		return ae
	}
	creds, err := m.passkeyCreds(rctx, c.user.ID)
	if err != nil {
		return err
	}
	if len(creds) >= maxPasskeysPerUser {
		return errConflict("You have %d passkeys, which is the most one account can have. Remove one first.", maxPasskeysPerUser)
	}
	exclude := make([]protocol.CredentialDescriptor, 0, len(creds))
	for _, cr := range creds {
		exclude = append(exclude, cr.Descriptor())
	}
	opts, data, err := w.BeginRegistration(passkeyUser{c.user, creds},
		webauthn.WithAuthenticatorSelection(protocol.AuthenticatorSelection{ResidentKey: protocol.ResidentKeyRequirementRequired,
			RequireResidentKey: protocol.ResidentKeyRequired(), UserVerification: protocol.VerificationRequired}),
		webauthn.WithConveyancePreference(protocol.PreferNoAttestation), webauthn.WithExclusions(exclude))
	if err != nil {
		return err
	}
	return c.ok(map[string]any{"state": m.passkeyState.put(passkeyCeremony{data: *data, userID: c.user.ID, rpID: rpID}), "publicKey": opts.Response})
}

func cleanPasskeyName(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return "Passkey"
	}
	return cutText(s, 60)
}

func (m *Manager) hPasskeyAdd(c *ctx) error {
	var in struct {
		State, Name string
		Credential  json.RawMessage
	}
	if err := c.bind(&in); err != nil {
		return err
	}
	if ae := m.passkeyOwner(c); ae != nil {
		return ae
	}
	rctx := c.r.Context()
	w, rpID, ae := m.passkeyRP(c.r)
	if ae != nil {
		return ae
	}
	cer, ok := m.passkeyState.take(in.State)
	if !ok || cer.userID != c.user.ID || cer.rpID != rpID {
		return errBad("That took too long. Start again.")
	}
	parsed, err := protocol.ParseCredentialCreationResponseBytes(in.Credential)
	if err != nil {
		return errBad("The answer of the browser could not be read. Try again.")
	}
	creds, err := m.passkeyCreds(rctx, c.user.ID)
	if err != nil {
		return err
	}
	cred, err := w.CreateCredential(passkeyUser{c.user, creds}, cer.data, parsed)
	if err != nil {
		return errBad("The passkey was not accepted. Try again, or use another device.")
	}
	p := Passkey{ID: newID(), Name: cleanPasskeyName(in.Name), RPID: rpID, Synced: cred.Flags.BackupState, CreatedAt: now()}
	_, err = m.db.ExecContext(rctx, `INSERT INTO passkeys (id, user_id, name, credential_id, credential, rp_id, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		p.ID, c.user.ID, p.Name, passkeyKey(cred.ID), mustJSON(cred), rpID, p.CreatedAt)
	if isUnique(err) {
		return errConflict("This passkey is already on an account.")
	}
	if err != nil {
		return err
	}
	c.audit("user.passkey", "user", c.user.ID, c.user.Username, "Passkey added: "+p.Name+" ("+rpID+")")
	return c.ok(p)
}

func (m *Manager) hPasskeyRename(c *ctx) error {
	var in struct{ Name string }
	if err := c.bind(&in); err != nil {
		return err
	}
	if ae := m.passkeyOwner(c); ae != nil {
		return ae
	}
	res, err := m.db.ExecContext(c.r.Context(), "UPDATE passkeys SET name = ? WHERE id = ? AND user_id = ?", cleanPasskeyName(in.Name), c.param("id"), c.user.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errMissing
	}
	return c.noContent()
}

func (m *Manager) hPasskeyDelete(c *ctx) error {
	if ae := m.passkeyOwner(c); ae != nil {
		return ae
	}
	rctx := c.r.Context()
	var name string
	err := m.db.QueryRowContext(rctx, "SELECT name FROM passkeys WHERE id = ? AND user_id = ?", c.param("id"), c.user.ID).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return errMissing
	}
	if err != nil {
		return err
	}
	if c.user.passwordHash == "" && !c.user.SSO {
		var n int
		m.db.QueryRowContext(rctx, "SELECT COUNT(*) FROM passkeys WHERE user_id = ?", c.user.ID).Scan(&n)
		if n <= 1 {
			return errConflict("This is your only way to sign in. Set a password first.")
		}
	}
	if _, err := m.db.ExecContext(rctx, "DELETE FROM passkeys WHERE id = ? AND user_id = ?", c.param("id"), c.user.ID); err != nil {
		return err
	}
	c.audit("user.passkey", "user", c.user.ID, c.user.Username, "Passkey removed: "+name)
	return c.noContent()
}

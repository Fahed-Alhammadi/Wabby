package manager

import (
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"

	"github.com/fahed-alhammadi/wabby/internal/door"
)

func (m *Manager) sessionCookie() string { return door.SessionCookie(m.instance) }

// placeholderPassword is the value in .env.example. It is refused so that nobody runs with it.
const placeholderPassword = "change-me-to-a-long-password"

const minPasswordLen = 12

// User is a console account.
type User struct {
	ID        string `json:"id"`
	Username  string `json:"username"`
	Name      string `json:"name"`
	FirstName string `json:"firstName"`
	LastName  string `json:"lastName"`
	// Avatar is the address of the profile picture, empty when there is none. It changes with
	// every new picture, so the browser may keep it as long as it likes.
	Avatar         string `json:"avatar"`
	Email          string `json:"email"`
	EmailTrusted   bool   `json:"emailTrusted"` // an administrator gave it, so single sign-on may use it
	Role           string `json:"role"`
	TOTPEnabled    bool   `json:"totpEnabled"`
	Disabled       bool   `json:"disabled"`
	CanExportCerts bool   `json:"canExportCerts"`
	CanManageFiles bool   `json:"canManageFiles"`
	Theme          string `json:"theme"`
	SSO            bool   `json:"sso"`
	HasPassword    bool   `json:"hasPassword"`
	CreatedAt      string `json:"createdAt"`
	LastLoginAt    string `json:"lastLoginAt"`

	passwordHash  string
	totpSecret    string
	recoveryCodes []string
}

type session struct {
	IDHash     string
	UserID     string
	CSRF       string
	MFAPending bool
	CreatedAt  string
	ExpiresAt  time.Time
	LastSeen   string
	IP         string
	UserAgent  string
	Method     string // password, mfa, passkey, sso; empty counts as password
}

type apiToken struct {
	ID, Name, UserID, Role string
	CreatedAt, LastUsedAt  string
	ExpiresAt              string
}

// ---- passwords ----

func (m *Manager) hashPassword(pw string) string {
	m.hashGate <- struct{}{}
	defer func() { <-m.hashGate }()
	return newPasswordHash(pw)
}

func newPasswordHash(pw string) string {
	salt := make([]byte, 16)
	rand.Read(salt)
	const mem, iter, par = 64 << 10, 2, 2
	h := argon2.IDKey([]byte(pw), salt, iter, mem, par, 32)
	return fmt.Sprintf("$argon2id$v=19$m=%d,t=%d,p=%d$%s$%s", mem, iter, par,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(h))
}

func (m *Manager) checkPassword(hash, pw string) bool {
	m.hashGate <- struct{}{}
	defer func() { <-m.hashGate }()
	return passwordMatches(hash, pw)
}

func passwordMatches(hash, pw string) bool {
	parts := strings.Split(hash, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false
	}
	var mem, iter uint32
	var par uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &mem, &iter, &par); err != nil || mem > 1<<20 || iter > 16 {
		return false
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(parts[4])
	want, err2 := base64.RawStdEncoding.DecodeString(parts[5])
	if err1 != nil || err2 != nil {
		return false
	}
	got := argon2.IDKey([]byte(pw), salt, iter, mem, par, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1
}

func checkPasswordPolicy(pw string) *apiError {
	if pw == placeholderPassword {
		return errInvalid([]fieldError{{"password", "This is the example password. Choose your own."}}, "Choose your own password.")
	}
	if len(pw) < minPasswordLen {
		return errInvalid([]fieldError{{"password", fmt.Sprintf("Use at least %d characters.", minPasswordLen)}}, "The password is too short.")
	}
	if len(pw) > 256 {
		return errInvalid([]fieldError{{"password", "Use at most 256 characters."}}, "The password is too long.")
	}
	return nil
}

func sha256hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// ---- first administrator ----

// bootstrapAdmin creates the first administrator from the environment while no user exists.
// If the values are missing or still the example, the console starts anyway and explains on
// its first page what to change, rather than creating an account with a known password.
func (m *Manager) bootstrapAdmin(ctx context.Context) error {
	var n int
	if err := m.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM users").Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	problem := ""
	switch {
	case m.opt.AdminUsername == "" || m.opt.AdminPassword == "":
		problem = "Set WABBY_ADMIN_USERNAME and WABBY_ADMIN_PASSWORD in the .env file, then start Wabby again."
	case m.opt.AdminPassword == placeholderPassword:
		problem = "WABBY_ADMIN_PASSWORD in the .env file is still the example value. Change it to your own password, then start Wabby again."
	case len(m.opt.AdminPassword) < minPasswordLen:
		problem = fmt.Sprintf("WABBY_ADMIN_PASSWORD in the .env file is too short. Use at least %d characters, then start Wabby again.", minPasswordLen)
	case !validUsername(m.opt.AdminUsername):
		problem = "WABBY_ADMIN_USERNAME may only contain letters, digits, dot, dash and underscore (2 to 64 characters)."
	}
	if problem != "" {
		m.setupProblem.Store(&problem)
		m.log.Error("no administrator account exists yet", "fix", problem)
		return nil
	}
	t := now()
	_, err := m.db.ExecContext(ctx, `INSERT INTO users (id, username, name, password_hash, role, can_export_certs, created_at, updated_at)
		VALUES (?, ?, ?, ?, 'admin', 1, ?, ?)`, newID(), m.opt.AdminUsername, m.opt.AdminUsername, m.hashPassword(m.opt.AdminPassword), t, t)
	if err != nil {
		return err
	}
	m.auditRaw(ctx, "system", "", "", "user.create", "user", "", m.opt.AdminUsername, "ok", "First administrator created from the .env file")
	m.log.Info("first administrator created", "username", m.opt.AdminUsername)
	return nil
}

func validUsername(u string) bool {
	if len(u) < 2 || len(u) > 64 {
		return false
	}
	for _, r := range u {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == '_' || r == '@') {
			return false
		}
	}
	return true
}

// ---- users ----

const userCols = `id, username, name, email, password_hash, role, totp_secret, totp_enabled, recovery_codes, disabled,
	can_export_certs, can_manage_files, theme, oidc_subject, created_at, last_login_at, first_name, last_name, avatar_at, email_trusted`

func scanUser(row interface{ Scan(...any) error }) (*User, error) {
	var u User
	var codes, sub, avatarAt string
	err := row.Scan(&u.ID, &u.Username, &u.Name, &u.Email, &u.passwordHash, &u.Role, &u.totpSecret, &u.TOTPEnabled, &codes,
		&u.Disabled, &u.CanExportCerts, &u.CanManageFiles, &u.Theme, &sub, &u.CreatedAt, &u.LastLoginAt, &u.FirstName, &u.LastName, &avatarAt, &u.EmailTrusted)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNotFound
	}
	if err != nil {
		return nil, err
	}
	json.Unmarshal([]byte(codes), &u.recoveryCodes)
	u.SSO = sub != ""
	u.HasPassword = u.passwordHash != ""
	if avatarAt != "" {
		u.Avatar = "/api/v1/users/" + u.ID + "/avatar?v=" + url.QueryEscape(avatarAt)
	}
	return &u, nil
}

func (m *Manager) userByID(ctx context.Context, id string) (*User, error) {
	return scanUser(m.db.QueryRowContext(ctx, "SELECT "+userCols+" FROM users WHERE id = ?", id))
}

func (m *Manager) userByName(ctx context.Context, name string) (*User, error) {
	return scanUser(m.db.QueryRowContext(ctx, "SELECT "+userCols+" FROM users WHERE username = ?", name))
}

// ---- sessions ----

func (m *Manager) newSession(ctx context.Context, w http.ResponseWriter, r *http.Request, u *User, mfaPending bool, method string) (*session, error) {
	if err := m.cookiesArrive(ctx, r, u); err != nil {
		return nil, err
	}
	raw := randomToken(32)
	st := m.settings(ctx)
	ttl := time.Duration(st.SessionHours) * time.Hour
	if mfaPending {
		ttl = 5 * time.Minute
	}
	s := &session{IDHash: sha256hex(raw), UserID: u.ID, CSRF: randomToken(24), MFAPending: mfaPending,
		CreatedAt: now(), ExpiresAt: time.Now().Add(ttl), IP: m.consoleIP(r), UserAgent: truncate(r.UserAgent(), 200), Method: method}
	_, err := m.db.ExecContext(ctx, `INSERT INTO sessions (id_hash, user_id, csrf, mfa_pending, created_at, expires_at, last_seen, ip, user_agent, method, secure, host)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, s.IDHash, s.UserID, s.CSRF, mfaPending, s.CreatedAt,
		s.ExpiresAt.UTC().Format(time.RFC3339Nano), s.CreatedAt, s.IP, s.UserAgent, s.Method, m.isHTTPS(r), cookieHost(r))
	if err != nil {
		return nil, err
	}
	http.SetCookie(w, &http.Cookie{Name: m.sessionCookie(), Value: raw, Path: "/", HttpOnly: true, Secure: m.isHTTPS(r),
		SameSite: http.SameSiteStrictMode, Expires: s.ExpiresAt})
	if !mfaPending {
		m.rememberBrowser(w, r, u)
	}
	return s, nil
}

// cookieHost is the host that a cookie belongs to: the name or address in the browser, without the port.
func cookieHost(r *http.Request) string {
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return strings.ToLower(strings.TrimSuffix(strings.Trim(host, "[]"), "."))
}

func (m *Manager) clearCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: m.sessionCookie(), Value: "", Path: "/", HttpOnly: true, Secure: m.isHTTPS(r),
		SameSite: http.SameSiteStrictMode, MaxAge: -1})
}

// sessionUser finds the session of a cookie. https says that the request came over HTTPS for sure:
// a session made over plain HTTP does not count there. host is where the browser sent it, as cookieHost
// has it: a browser sends a cookie only to the host that set it.
func (m *Manager) sessionUser(ctx context.Context, raw, host string, https bool) (*session, *User) {
	if len(raw) != 64 {
		return nil, nil
	}
	var s session
	var exp string
	err := m.db.QueryRowContext(ctx, `SELECT id_hash, user_id, csrf, mfa_pending, created_at, expires_at, last_seen, ip, user_agent, method
		FROM sessions WHERE id_hash = ? AND (secure = 1 OR NOT ?) AND host = ?`, sha256hex(raw), https, host).Scan(&s.IDHash, &s.UserID, &s.CSRF, &s.MFAPending, &s.CreatedAt, &exp, &s.LastSeen, &s.IP, &s.UserAgent, &s.Method)
	if err != nil {
		return nil, nil
	}
	s.ExpiresAt = parseTime(exp)
	if time.Now().After(s.ExpiresAt) {
		m.db.ExecContext(ctx, "DELETE FROM sessions WHERE id_hash = ?", s.IDHash)
		return nil, nil
	}
	u, err := m.userByID(ctx, s.UserID)
	if err != nil || u.Disabled {
		return nil, nil
	}
	if time.Since(parseTime(s.LastSeen)) > time.Minute {
		m.db.ExecContext(ctx, "UPDATE sessions SET last_seen = ? WHERE id_hash = ?", now(), s.IDHash)
	}
	return &s, u
}

func (m *Manager) tokenUser(ctx context.Context, raw string) (*apiToken, *User, error) {
	if !strings.HasPrefix(raw, "wby_") {
		return nil, nil, errNotFound
	}
	var t apiToken
	err := m.db.QueryRowContext(ctx, `SELECT id, name, user_id, role, created_at, last_used_at, expires_at FROM api_tokens WHERE token_hash = ?`,
		sha256hex(raw)).Scan(&t.ID, &t.Name, &t.UserID, &t.Role, &t.CreatedAt, &t.LastUsedAt, &t.ExpiresAt)
	if err != nil {
		return nil, nil, errNotFound
	}
	if t.ExpiresAt != "" && time.Now().After(parseTime(t.ExpiresAt)) {
		return nil, nil, errNotFound
	}
	u, err := m.userByID(ctx, t.UserID)
	if err != nil || u.Disabled {
		return nil, nil, errNotFound
	}
	// A token never has more rights than its owner has today.
	if roleRank(t.Role) > roleRank(u.Role) {
		t.Role = u.Role
	}
	if time.Since(parseTime(t.LastUsedAt)) > time.Minute {
		m.db.ExecContext(ctx, "UPDATE api_tokens SET last_used_at = ? WHERE id = ?", now(), t.ID)
	}
	return &t, u, nil
}

// ---- sign-in attempt limiter ----

type loginLimiter struct {
	mu      sync.Mutex
	entries map[string]*loginEntry
}

type loginEntry struct {
	fails  int
	first  time.Time
	locked time.Time
}

func newLoginLimiter() *loginLimiter { return &loginLimiter{entries: map[string]*loginEntry{}} }

// blocked returns how long the key is still locked.
func (l *loginLimiter) blocked(key string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	if e := l.entries[key]; e != nil && time.Now().Before(e.locked) {
		return time.Until(e.locked)
	}
	return 0
}

func (l *loginLimiter) fail(key string, max int, window, lock time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.count(key, max, window, lock)
}

// count adds a try. l.mu is held.
func (l *loginLimiter) count(key string, max int, window, lock time.Duration) {
	now := time.Now()
	if len(l.entries) > 50000 { // bounded: drop everything that is not locked
		for k, e := range l.entries {
			if now.After(e.locked) {
				delete(l.entries, k)
			}
		}
	}
	e := l.entries[key]
	if e == nil || now.Sub(e.first) > window && !now.Before(e.locked) || !e.locked.IsZero() && !now.Before(e.locked) {
		e = &loginEntry{first: now}
		l.entries[key] = e
	}
	if e.fails++; e.fails >= max {
		e.locked = now.Add(lock)
	}
}

// sweep forgets what is over. The keys come from strangers.
func (l *loginLimiter) sweep() {
	l.mu.Lock()
	defer l.mu.Unlock()
	for k, e := range l.entries {
		if time.Since(e.first) > 15*time.Minute && time.Now().After(e.locked) {
			delete(l.entries, k)
		}
	}
}

// loginTry is one limit that a try counts against.
type loginTry struct {
	key string
	max int
}

// takeAll counts a try against several limits before it is checked, so that many at the same
// moment do not all slip in before the first one is counted. When one of the limits is locked it
// counts against none and returns how long that one stays locked.
func (l *loginLimiter) takeAll(tries []loginTry, window, lock time.Duration) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, t := range tries {
		if e := l.entries[t.key]; e != nil && time.Now().Before(e.locked) {
			return time.Until(e.locked)
		}
	}
	for _, t := range tries {
		l.count(t.key, t.max, window, lock)
	}
	return 0
}

// giveBackAll undoes a try that turned out right, and the lock if that try had filled the limit.
func (l *loginLimiter) giveBackAll(tries []loginTry) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, t := range tries {
		if e := l.entries[t.key]; e != nil && e.fails > 0 {
			if e.fails--; e.fails < t.max {
				e.locked = time.Time{}
			}
		}
	}
}

func (l *loginLimiter) reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.entries, key)
}

// clear forgets every try and lock.
func (l *loginLimiter) clear() {
	l.mu.Lock()
	defer l.mu.Unlock()
	clear(l.entries)
}

// ---- TOTP (RFC 6238, SHA-1, 6 digits, 30 seconds) ----

func totpCode(secret string, t time.Time) string {
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ToUpper(secret))
	if err != nil {
		return ""
	}
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(t.Unix()/30))
	mac := hmac.New(sha1.New, key)
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	v := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	return fmt.Sprintf("%06d", v%1000000)
}

func totpValid(secret, code string) bool {
	_, ok := totpStep(secret, code)
	return ok
}

// totpStep also returns the 30-second step the code belongs to (the newest one that matches).
func totpStep(secret, code string) (step int64, ok bool) {
	code = strings.ReplaceAll(strings.TrimSpace(code), " ", "")
	if len(code) != 6 {
		return 0, false
	}
	now := time.Now()
	for _, d := range []time.Duration{-30 * time.Second, 0, 30 * time.Second} {
		t := now.Add(d)
		if subtle.ConstantTimeCompare([]byte(totpCode(secret, t)), []byte(code)) == 1 {
			step, ok = t.Unix()/30, true
		}
	}
	return step, ok
}

// totpOnce reports whether a valid code is new for this user. A code that was already used to
// sign in, or an older one, is refused, so a code seen by someone else cannot be used again.
func (m *Manager) totpOnce(userID string, step int64) bool {
	for {
		last, loaded := m.totpUsed.LoadOrStore(userID, step)
		if !loaded {
			return true
		}
		if step <= last.(int64) {
			return false
		}
		if m.totpUsed.CompareAndSwap(userID, last, step) {
			return true
		}
	}
}

// ---- handlers ----

func (m *Manager) authRoutes() {
	m.route("GET", "/system/state", rolePublic, "System", "What the sign-in page needs to know", m.hState)
	m.route("POST", "/auth/login", rolePublic, "Sign-in", "Sign in with username and password", m.hLogin)
	m.route("POST", "/auth/mfa", rolePublic, "Sign-in", "Finish sign-in with a two-factor or recovery code", m.hMFA)
	m.route("POST", "/auth/logout", rolePublic, "Sign-in", "Sign out", m.hLogout)
	m.route("GET", "/auth/me", roleAny, "Account", "The signed-in user", m.hMe)
	m.route("PUT", "/auth/profile", roleAny, "Account", "Change first and last name, email or theme", m.hProfile)
	m.route("PUT", "/auth/password", roleAny, "Account", "Change your password", m.hPassword)
	m.route("POST", "/auth/totp/setup", roleAny, "Account", "Start two-factor setup", m.hTOTPSetup)
	m.route("POST", "/auth/totp/enable", roleAny, "Account", "Confirm two-factor setup", m.hTOTPEnable)
	m.route("POST", "/auth/totp/disable", roleAny, "Account", "Turn two-factor off", m.hTOTPDisable)
	m.route("GET", "/auth/sessions", roleAny, "Account", "Your active sessions", m.hSessions)
	m.route("DELETE", "/auth/sessions/{id}", roleAny, "Account", "End one of your sessions", m.hSessionDelete)
	m.route("DELETE", "/auth/account", roleAny, "Account", "Delete your own account", m.hDeleteSelf)
	m.route("GET", "/tokens", roleAny, "API tokens", "Your API tokens", m.hTokens)
	m.route("POST", "/tokens", roleAny, "API tokens", "Create an API token", m.hTokenCreate)
	m.route("DELETE", "/tokens/{id}", roleAny, "API tokens", "Revoke an API token", m.hTokenDelete)
	m.route("GET", "/users", roleAdmin, "Users", "List users", m.hUsers)
	m.route("POST", "/users", roleAdmin, "Users", "Create a user", m.hUserCreate)
	m.route("PUT", "/users/{id}", roleAdmin, "Users", "Change a user", m.hUserUpdate)
	m.route("DELETE", "/users/{id}", roleAdmin, "Users", "Delete a user", m.hUserDelete)
	m.route("PUT", "/auth/avatar", roleAny, "Account", "Set your profile picture (PNG or JPEG, at most 1 MB)", m.hAvatarSet)
	m.route("DELETE", "/auth/avatar", roleAny, "Account", "Remove your profile picture", m.hAvatarDelete)
	m.route("GET", "/users/{id}/avatar", roleAny, "Users", "A user's profile picture", m.hAvatarGet)
	m.route("DELETE", "/users/{id}/avatar", roleAdmin, "Users", "Remove a user's profile picture", m.hUserAvatarDelete)
}

func (m *Manager) hState(c *ctx) error {
	st := m.settings(c.r.Context())
	out := map[string]any{"version": versionString(), "signedIn": c.user != nil && (c.sess == nil || !c.sess.MFAPending),
		"oidc": st.OIDC.Enabled && st.OIDC.Issuer != "", "oidcName": st.OIDC.ButtonLabel,
		"passkeys": m.anyPasskey(c.r.Context())}
	if p := m.setupProblem.Load(); p != nil {
		out["setup"] = *p
	}
	return c.ok(out)
}

// addressKey names what counts the wrong tries of one address.
func (c *ctx) addressKey() string { return "ip:" + cmp.Or(signInNetwork(c.ip), c.ip) }

func (m *Manager) hLogin(c *ctx) error {
	var in struct{ Username, Password string }
	if err := c.bind(&in); err != nil {
		return err
	}
	if !sameOrigin(c.r, m.isHTTPS(c.r)) {
		return errForbidden("The request came from another website and was refused. If a proxy is in front of the console, it must pass on the Host header.")
	}
	rctx := c.r.Context()
	if p := m.setupProblem.Load(); p != nil {
		return errUnavailable("%s", *p)
	}
	st := m.settings(rctx)
	// A username is locked per address, so someone else's wrong guesses do not lock the real
	// user out. The limit for one username from all addresses together is much higher.
	name := strings.ToLower(in.Username)
	if len(name) > 64 { // no account has such a name, and it would stay in memory
		name = sha256hex(name)
	}
	ipKey, userKey, nameKey := c.addressKey(), "user:"+name+"|"+c.addressKey(), "name:"+name
	window, lock := 10*time.Minute, time.Duration(st.LockoutMinutes)*time.Minute
	tries := []loginTry{{key: ipKey, max: st.LoginMaxFailures * 4}, {key: userKey, max: st.LoginMaxFailures}, {key: nameKey, max: st.LoginMaxFailures * 20}}
	// A browser that signed in to this account before counts for itself.
	if id, known := m.knownBrowser(rctx, c.r); known != nil && strings.EqualFold(known.Username, in.Username) {
		userKey = id
		tries = []loginTry{{key: userKey, max: st.LoginMaxFailures}}
	}
	if d := m.limiter.takeAll(tries, window, lock); d > 0 {
		c.w.Header().Set("Retry-After", fmt.Sprint(int(d.Seconds())+1))
		return &apiError{Status: 429, Code: "locked", Message: fmt.Sprintf("Too many failed attempts. Try again in %d minutes.", int(d.Minutes())+1)}
	}
	u, err := m.userByName(rctx, in.Username)
	ok := false
	if err == nil && !u.Disabled && u.passwordHash != "" {
		ok = m.checkPassword(u.passwordHash, in.Password)
	} else {
		// Spend the same time for unknown users, so the answer does not reveal who exists.
		m.checkPassword(noSuchUserHash, in.Password)
	}
	if !ok {
		m.auditRaw(rctx, in.Username, "", c.ip, "auth.login", "user", "", truncate(in.Username, 64), "denied", "Wrong username or password")
		if st.Alerts.FailedSignIns && m.limiter.blocked(userKey) > 0 {
			m.notify(context.WithoutCancel(rctx), "warning", "security", "Sign-in to the console is locked after repeated wrong passwords",
				fmt.Sprintf("Account %q, from %s. It unlocks by itself after %d minutes.", truncate(in.Username, 64), c.ip, st.LockoutMinutes), "signin-lock-"+truncate(in.Username, 64))
		}
		return &apiError{Status: 401, Code: "bad_credentials", Message: "Wrong username or password."}
	}
	m.limiter.giveBackAll(tries)
	m.limiter.reset(userKey)
	s, err := m.newSession(rctx, c.w, c.r, u, u.TOTPEnabled, "password")
	if err != nil {
		return err
	}
	if u.TOTPEnabled {
		return c.ok(map[string]any{"mfaRequired": true})
	}
	m.loginDone(rctx, c.r, s, u, c.ip, "password")
	return c.ok(map[string]any{"user": u, "csrf": s.CSRF})
}

func (m *Manager) hMFA(c *ctx) error {
	var in struct{ Code string }
	if err := c.bind(&in); err != nil {
		return err
	}
	if c.sess == nil || !c.sess.MFAPending || c.user == nil {
		return &apiError{Status: 401, Code: "unauthorized", Message: "Sign in with your password first."}
	}
	if !sameOrigin(c.r, m.isHTTPS(c.r)) {
		return errForbidden("The request came from another website and was refused.")
	}
	rctx := c.r.Context()
	key := "mfa:" + c.user.ID
	if id, known := m.knownBrowser(rctx, c.r); known != nil && known.ID == c.user.ID {
		key += "|" + id // somebody else who has the password cannot lock this one
	}
	if d := m.limiter.takeAll([]loginTry{{key, 5}}, 10*time.Minute, 15*time.Minute); d > 0 {
		return &apiError{Status: 429, Code: "locked", Message: "Too many wrong codes. Try again later."}
	}
	secret, _ := m.unseal(c.user.totpSecret)
	code := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(in.Code), " ", ""))
	step, ok := totpStep(secret, code)
	ok = ok && m.totpOnce(c.user.ID, step)
	how := "two-factor code"
	if !ok && len(code) >= 10 {
		h := sha256hex(strings.ReplaceAll(code, "-", ""))
		for i, rc := range c.user.recoveryCodes {
			if constEq(rc, h) {
				ok, how = true, "recovery code"
				rest := append(append([]string{}, c.user.recoveryCodes[:i]...), c.user.recoveryCodes[i+1:]...)
				m.db.ExecContext(rctx, "UPDATE users SET recovery_codes = ? WHERE id = ?", mustJSON(rest), c.user.ID)
				break
			}
		}
	}
	if !ok {
		m.auditRaw(rctx, c.user.Username, c.user.ID, c.ip, "auth.mfa", "user", c.user.ID, c.user.Username, "denied", "Wrong two-factor code")
		return &apiError{Status: 401, Code: "bad_code", Message: "That code is not correct."}
	}
	m.limiter.reset(key)
	// A new session replaces the half-finished one, so the cookie value changes at sign-in.
	m.db.ExecContext(rctx, "DELETE FROM sessions WHERE id_hash = ?", c.sess.IDHash)
	s, err := m.newSession(rctx, c.w, c.r, c.user, false, "mfa")
	if err != nil {
		return err
	}
	m.loginDone(rctx, c.r, s, c.user, c.ip, how)
	return c.ok(map[string]any{"user": c.user, "csrf": s.CSRF})
}

func (m *Manager) hLogout(c *ctx) error {
	if c.sess != nil {
		if !sameOrigin(c.r, m.isHTTPS(c.r)) {
			return errForbidden("The request came from another website and was refused.")
		}
		m.db.ExecContext(c.r.Context(), "DELETE FROM sessions WHERE id_hash = ?", c.sess.IDHash)
		c.audit("auth.logout", "user", c.user.ID, c.user.Username, "Signed out")
	}
	m.clearCookie(c.w, c.r)
	return c.noContent()
}

func (m *Manager) hMe(c *ctx) error {
	out := map[string]any{"user": c.user, "role": c.role()}
	if c.sess != nil {
		out["csrf"] = c.sess.CSRF
		rule := m.settings(c.r.Context()).RequireTwoFactor
		out["twoFactorRequired"] = codesRequired(rule, c.user)
		if mustSetUpCodes(rule, c.sess, c.user) {
			out["twoFactorSetup"] = true
		}
	}
	return c.ok(out)
}

func (m *Manager) hProfile(c *ctx) error {
	var in struct {
		Name, FirstName, LastName, Theme, Password string
		Email                                      *string // left out: stays as it is
	}
	if err := c.bind(&in); err != nil {
		return err
	}
	if in.Theme != "light" && in.Theme != "dark" && in.Theme != "system" {
		in.Theme = "system"
	}
	first, last, full, err := personName(in.FirstName, in.LastName, in.Name)
	if err != nil {
		return err
	}
	email := c.user.Email
	if in.Email != nil {
		email = strings.TrimSpace(*in.Email)
	}
	if len(email) > 200 {
		return errBad("The email address is too long.")
	}
	// Single sign-on links an account by its email address, so a new address is a new way in.
	changed := emailKey(email) != emailKey(c.user.Email)
	if changed {
		if c.token != nil {
			return errForbidden("An API token cannot change the email address of its own account.")
		}
		if ae := c.confirm("password", in.Password); ae != nil {
			return ae
		}
	}
	_, err = m.db.ExecContext(c.r.Context(), `UPDATE users SET name = ?, first_name = ?, last_name = ?, email = CASE WHEN ? THEN ? ELSE email END, theme = ?, updated_at = ?,
		email_trusted = CASE WHEN ? THEN ? ELSE email_trusted END WHERE id = ?`,
		full, first, last, email != c.user.Email, email, in.Theme, now(), changed, c.user.Role == roleAdmin, c.user.ID)
	if err != nil {
		return err
	}
	if changed {
		c.audit("user.email", "user", c.user.ID, c.user.Username, "Email address changed")
	}
	u, _ := m.userByID(c.r.Context(), c.user.ID)
	return c.ok(u)
}

// takePassword counts a try of somebody who is signed in and is asked for the password again.
func (m *Manager) takePassword(userID string) *apiError {
	if m.limiter.takeAll([]loginTry{{"passkey:" + userID, 5}}, 10*time.Minute, 15*time.Minute) > 0 {
		return &apiError{Status: 429, Code: "locked", Message: "Too many wrong passwords. Try again later."}
	}
	return nil
}

// confirm asks somebody who is signed in for the password again, before a change that could take
// the account from its owner, so that nobody can make it at an unlocked screen. field is the name
// of the password in the request. An account without a password has none to ask for.
func (c *ctx) confirm(field, password string) *apiError {
	if c.user.passwordHash == "" {
		return nil
	}
	if password == "" { // forgotten, not guessed: it does not count as a try
		return errInvalid([]fieldError{{field, "Enter your current password."}}, "Enter your current password.")
	}
	if ae := c.m.takePassword(c.user.ID); ae != nil {
		return ae
	}
	if !c.m.checkPassword(c.user.passwordHash, password) {
		return errInvalid([]fieldError{{field, "The password is not correct."}}, "The password is not correct.")
	}
	c.m.limiter.reset("passkey:" + c.user.ID)
	return nil
}

// emailKey is an email address as it is compared: without spaces around it and in small letters.
// Only A to Z are made small. Other letters stay, because some turn into one of a to z, and that
// would make two addresses of different people the same.
func emailKey(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			r += 'a' - 'A'
		}
		return r
	}, strings.TrimSpace(s))
}

// codesRequired says whether the rule in the settings asks this person for two-factor codes. They
// are asked after a password, so for somebody without one they would protect nothing.
func codesRequired(rule string, u *User) bool {
	return u.passwordHash != "" && twoFactorApplies(rule, u)
}

// mustSetUpCodes says whether a session is limited to the setup of the codes.
func mustSetUpCodes(rule string, s *session, u *User) bool {
	return u.passwordHash != "" && needsTwoFactorSetup(rule, s, u)
}

func (m *Manager) hPassword(c *ctx) error {
	var in struct{ Current, New string }
	if err := c.bind(&in); err != nil {
		return err
	}
	if c.token != nil {
		return errForbidden("An API token cannot change a password.")
	}
	if c.user.passwordHash == "" {
		return errConflict("Your account has no password. You sign in with single sign-on.")
	}
	if ae := c.confirm("current", in.Current); ae != nil {
		return ae
	}
	if err := checkPasswordPolicy(in.New); err != nil {
		return err
	}
	rctx := c.r.Context()
	hash := m.hashPassword(in.New)
	if _, err := m.db.ExecContext(rctx, "UPDATE users SET password_hash = ?, updated_at = ? WHERE id = ?", hash, now(), c.user.ID); err != nil {
		return err
	}
	c.user.passwordHash = hash
	m.rememberBrowser(c.w, c.r, c.user)
	// Every other session ends: whoever knew the old password is signed out.
	m.db.ExecContext(rctx, "DELETE FROM sessions WHERE user_id = ? AND id_hash <> ?", c.user.ID, c.sess.IDHash)
	c.audit("user.password", "user", c.user.ID, c.user.Username, "Password changed")
	return c.noContent()
}

var errNoCodes = errConflict("Your account has no password, so two-factor codes would protect nothing. They are asked after a password.")

func (m *Manager) hTOTPSetup(c *ctx) error {
	var in struct{ Password string }
	if c.r.ContentLength != 0 { // the forced setup right after signing in sends nothing
		if err := c.bind(&in); err != nil {
			return err
		}
	}
	if c.token != nil {
		return errForbidden("An API token cannot change two-factor settings.")
	}
	if c.user.TOTPEnabled {
		return errConflict("Two-factor sign-in is already on.")
	}
	if c.user.passwordHash == "" {
		return errNoCodes
	}
	// Whoever is sent here by the rule has just typed the password to sign in.
	justSignedIn := mustSetUpCodes(m.settings(c.r.Context()).RequireTwoFactor, c.sess, c.user) && time.Since(parseTime(c.sess.CreatedAt)) < freshLogin
	if !justSignedIn {
		if ae := c.confirm("password", in.Password); ae != nil {
			return ae
		}
	}
	raw := make([]byte, 20)
	rand.Read(raw)
	secret := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw)
	if _, err := m.db.ExecContext(c.r.Context(), "UPDATE users SET totp_secret = ? WHERE id = ?", m.seal(secret), c.user.ID); err != nil {
		return err
	}
	uri := "otpauth://totp/" + url.PathEscape("Wabby:"+c.user.Username) + "?secret=" + secret + "&issuer=Wabby&algorithm=SHA1&digits=6&period=30"
	return c.ok(map[string]any{"secret": secret, "uri": uri})
}

func (m *Manager) hTOTPEnable(c *ctx) error {
	var in struct{ Code string }
	if err := c.bind(&in); err != nil {
		return err
	}
	if c.token != nil {
		return errForbidden("An API token cannot change two-factor settings.")
	}
	if c.user.passwordHash == "" {
		return errNoCodes
	}
	secret, _ := m.unseal(c.user.totpSecret)
	if c.user.TOTPEnabled || secret == "" {
		return errConflict("Start the setup first.")
	}
	if !totpValid(secret, in.Code) {
		return errInvalid([]fieldError{{"code", "That code is not correct. Check the clock of your phone."}}, "That code is not correct.")
	}
	codes, hashes := make([]string, 10), make([]string, 10)
	for i := range codes {
		raw := randomToken(5)
		codes[i] = raw[:5] + "-" + raw[5:]
		hashes[i] = sha256hex(raw)
	}
	if _, err := m.db.ExecContext(c.r.Context(), "UPDATE users SET totp_enabled = 1, recovery_codes = ?, updated_at = ? WHERE id = ?",
		mustJSON(hashes), now(), c.user.ID); err != nil {
		return err
	}
	c.user.TOTPEnabled = true
	m.rememberBrowser(c.w, c.r, c.user)
	c.audit("user.totp", "user", c.user.ID, c.user.Username, "Two-factor sign-in turned on")
	m.consoleReached(c.r.Context(), c.r, c.sess, c.user, c.ip) // it may have been a session that could do nothing else
	return c.ok(map[string]any{"recoveryCodes": codes})
}

func (m *Manager) hTOTPDisable(c *ctx) error {
	var in struct{ Password string }
	if err := c.bind(&in); err != nil {
		return err
	}
	if c.token != nil {
		return errForbidden("An API token cannot change two-factor settings.")
	}
	if codesRequired(m.settings(c.r.Context()).RequireTwoFactor, c.user) {
		return errConflict("Two-factor sign-in is required for your account.")
	}
	if ae := c.confirm("password", in.Password); ae != nil {
		return ae
	}
	if _, err := m.db.ExecContext(c.r.Context(), "UPDATE users SET totp_enabled = 0, totp_secret = '', recovery_codes = '[]', updated_at = ? WHERE id = ?",
		now(), c.user.ID); err != nil {
		return err
	}
	c.user.TOTPEnabled = false
	m.rememberBrowser(c.w, c.r, c.user)
	c.audit("user.totp", "user", c.user.ID, c.user.Username, "Two-factor sign-in turned off")
	return c.noContent()
}

func (m *Manager) hSessions(c *ctx) error {
	rows, err := m.db.QueryContext(c.r.Context(), `SELECT id_hash, created_at, last_seen, ip, user_agent FROM sessions
		WHERE user_id = ? AND mfa_pending = 0 ORDER BY last_seen DESC`, c.user.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, created, seen, ip, ua string
		rows.Scan(&id, &created, &seen, &ip, &ua)
		out = append(out, map[string]any{"id": id[:16], "createdAt": created, "lastSeen": seen, "ip": ip, "userAgent": ua,
			"current": c.sess != nil && c.sess.IDHash == id})
	}
	return c.ok(out)
}

func (m *Manager) hSessionDelete(c *ctx) error {
	id := c.param("id")
	if len(id) != 16 {
		return errMissing
	}
	res, err := m.db.ExecContext(c.r.Context(), "DELETE FROM sessions WHERE user_id = ? AND substr(id_hash, 1, 16) = ?", c.user.ID, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errMissing
	}
	return c.noContent()
}

// hDeleteSelf lets a user remove their own account. The last administrator cannot leave,
// because nobody could manage Wabby afterwards.
func (m *Manager) hDeleteSelf(c *ctx) error {
	var in struct{ Password string }
	if err := c.bind(&in); err != nil {
		return err
	}
	if c.token != nil {
		return errForbidden("An API token cannot delete an account.")
	}
	if ae := c.confirm("password", in.Password); ae != nil {
		return ae
	}
	if err := m.deleteUser(c, c.user); err != nil {
		return err
	}
	m.clearCookie(c.w, c.r)
	return c.noContent()
}

func (m *Manager) deleteUser(c *ctx, u *User) error {
	rctx := c.r.Context()
	if u.Role == roleAdmin && !u.Disabled {
		var admins int
		m.db.QueryRowContext(rctx, "SELECT COUNT(*) FROM users WHERE role = 'admin' AND disabled = 0").Scan(&admins)
		if admins <= 1 {
			return errConflict("This is the only administrator. Make another user an administrator first.")
		}
	}
	if _, err := m.db.ExecContext(rctx, "DELETE FROM users WHERE id = ?", u.ID); err != nil {
		return err
	}
	c.audit("user.delete", "user", u.ID, u.Username, "Account deleted")
	return nil
}

func (m *Manager) hTokens(c *ctx) error {
	q := "SELECT t.id, t.name, t.role, t.created_at, t.last_used_at, t.expires_at, u.username FROM api_tokens t JOIN users u ON u.id = t.user_id"
	args := []any{}
	if c.role() != roleAdmin {
		q += " WHERE t.user_id = ?"
		args = append(args, c.user.ID)
	}
	rows, err := m.db.QueryContext(c.r.Context(), q+" ORDER BY t.created_at DESC", args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, name, role, created, used, exp, owner string
		rows.Scan(&id, &name, &role, &created, &used, &exp, &owner)
		out = append(out, map[string]any{"id": id, "name": name, "role": role, "createdAt": created, "lastUsedAt": used, "expiresAt": exp, "owner": owner})
	}
	return c.ok(out)
}

func (m *Manager) hTokenCreate(c *ctx) error {
	var in struct {
		Name, Role  string
		ExpiresDays int
	}
	if err := c.bind(&in); err != nil {
		return err
	}
	if c.token != nil {
		return errForbidden("An API token cannot create another token.")
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || textLen(in.Name) > 80 {
		return errInvalid([]fieldError{{"name", "Give the token a name (up to 80 characters)."}}, "The token needs a name.")
	}
	if roleRank(in.Role) == 0 || roleRank(in.Role) > roleRank(c.user.Role) {
		return errInvalid([]fieldError{{"role", "Choose a role that is not higher than your own."}}, "That role is not allowed.")
	}
	raw := "wby_" + randomToken(24)
	exp := ""
	if in.ExpiresDays > 0 {
		exp = time.Now().AddDate(0, 0, in.ExpiresDays).UTC().Format(time.RFC3339Nano)
	}
	id := newID()
	if _, err := m.db.ExecContext(c.r.Context(), `INSERT INTO api_tokens (id, name, token_hash, user_id, role, created_at, expires_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, id, in.Name, sha256hex(raw), c.user.ID, in.Role, now(), exp); err != nil {
		return err
	}
	c.audit("token.create", "token", id, in.Name, "API token created with role "+in.Role)
	return c.json(201, map[string]any{"id": id, "name": in.Name, "role": in.Role, "expiresAt": exp, "token": raw})
}

func (m *Manager) hTokenDelete(c *ctx) error {
	q, args := "DELETE FROM api_tokens WHERE id = ?", []any{c.param("id")}
	if c.role() != roleAdmin {
		q += " AND user_id = ?"
		args = append(args, c.user.ID)
	}
	res, err := m.db.ExecContext(c.r.Context(), q, args...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errMissing
	}
	c.audit("token.delete", "token", c.param("id"), "", "API token revoked")
	return c.noContent()
}

func (m *Manager) hUsers(c *ctx) error {
	rows, err := m.db.QueryContext(c.r.Context(), "SELECT "+userCols+" FROM users ORDER BY username")
	if err != nil {
		return err
	}
	defer rows.Close()
	out := []*User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return err
		}
		out = append(out, u)
	}
	return c.ok(out)
}

type userInput struct {
	Username, Name, FirstName, LastName, Email, Role, Password string
	Disabled, CanExportCerts                                   bool
	CanManageFiles                                             *bool
	ResetTOTP                                                  bool
	// ConfirmEmail lets single sign-on use an address that the person entered themselves. It needs the
	// address with it: the person may have changed it since the administrator saw it.
	ConfirmEmail bool
	// given holds the lower-case names of the fields the request contained. A change keeps the
	// stored value of every field that was left out.
	given map[string]bool
}

func (in *userInput) UnmarshalJSON(b []byte) error {
	type plain userInput
	if err := json.Unmarshal(b, (*plain)(in)); err != nil {
		return err
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(b, &keys); err != nil {
		return err
	}
	in.given = map[string]bool{}
	for k := range keys {
		in.given[strings.ToLower(k)] = true
	}
	return nil
}

func (in *userInput) check(create bool) *apiError {
	var f []fieldError
	if create && !validUsername(in.Username) {
		f = append(f, fieldError{"username", "Use 2 to 64 letters, digits, dot, dash or underscore."})
	}
	if roleRank(in.Role) == 0 {
		f = append(f, fieldError{"role", "Choose viewer, operator or admin."})
	}
	if len(f) > 0 {
		return errInvalid(f, "Check the marked fields.")
	}
	if create || in.Password != "" {
		return checkPasswordPolicy(in.Password)
	}
	return nil
}

func (m *Manager) hUserCreate(c *ctx) error {
	var in userInput
	if err := c.bind(&in); err != nil {
		return err
	}
	if err := in.check(true); err != nil {
		return err
	}
	first, last, full, perr := personName(in.FirstName, in.LastName, in.Name)
	if perr != nil {
		return perr
	}
	in.Email = strings.TrimSpace(in.Email)
	files := in.CanManageFiles == nil || *in.CanManageFiles
	id, t := newID(), now()
	_, err := m.db.ExecContext(c.r.Context(), `INSERT INTO users (id, username, name, first_name, last_name, email, password_hash, role, disabled, can_export_certs, can_manage_files, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, id, in.Username, full, first, last, in.Email, m.hashPassword(in.Password), in.Role, in.Disabled, in.CanExportCerts, files, t, t)
	if isUnique(err) {
		return errInvalid([]fieldError{{"username", "This username is taken."}}, "This username is taken.")
	}
	if err != nil {
		return err
	}
	c.audit("user.create", "user", id, in.Username, "User created with role "+in.Role)
	u, _ := m.userByID(c.r.Context(), id)
	return c.json(201, u)
}

func (m *Manager) hUserUpdate(c *ctx) error {
	var in userInput
	if err := c.bind(&in); err != nil {
		return err
	}
	rctx := c.r.Context()
	u, err := m.userByID(rctx, c.param("id"))
	if err != nil {
		return err
	}
	if !in.given["name"] && !in.given["firstname"] && !in.given["lastname"] {
		in.FirstName, in.LastName = u.FirstName, u.LastName
	} else if !in.given["firstname"] && !in.given["lastname"] {
		in.FirstName, in.LastName = "", ""
	} else {
		in.Name = ""
		if !in.given["firstname"] {
			in.FirstName = u.FirstName
		}
		if !in.given["lastname"] {
			in.LastName = u.LastName
		}
	}
	first, last, full, perr := personName(in.FirstName, in.LastName, in.Name)
	if perr != nil {
		return perr
	}
	if !in.given["email"] {
		in.Email = u.Email
	}
	in.Email = strings.TrimSpace(in.Email)
	if in.ConfirmEmail && !in.given["email"] {
		return errBad("Send the email address that you confirm.")
	}
	if !in.given["role"] {
		in.Role = u.Role
	}
	if !in.given["disabled"] {
		in.Disabled = u.Disabled
	}
	if !in.given["canexportcerts"] {
		in.CanExportCerts = u.CanExportCerts
	}
	if err := in.check(false); err != nil {
		return err
	}
	// The Account page asks for the password first. This one must not be a way around it. An API
	// token of an administrator may, as it may change every other account too. So this stops a quick
	// change at an unlocked screen, not somebody who has an administrator's session to work with.
	if c.sess != nil && u.ID == c.user.ID && (in.Password != "" || in.ResetTOTP || emailKey(in.Email) != emailKey(u.Email)) {
		if in.Password != "" && u.passwordHash == "" {
			return errConflict("Another administrator can set a password for you, or add a passkey on the Account page.")
		}
		return errConflict("Change your own email address, password and two-factor codes on the Account page.")
	}
	if u.Role == roleAdmin && !u.Disabled && (in.Role != roleAdmin || in.Disabled) {
		var admins int
		m.db.QueryRowContext(rctx, "SELECT COUNT(*) FROM users WHERE role = 'admin' AND disabled = 0").Scan(&admins)
		if admins <= 1 {
			return errConflict("This is the only administrator. Make another user an administrator first.")
		}
	}
	if in.ResetTOTP && u.ID == c.user.ID && codesRequired(m.settings(rctx).RequireTwoFactor, u) {
		return errConflict("Two-factor sign-in is required for your account.")
	}
	files := u.CanManageFiles
	if in.CanManageFiles != nil {
		files = *in.CanManageFiles
	}
	if _, err := m.db.ExecContext(rctx, `UPDATE users SET name = ?, first_name = ?, last_name = ?, email = CASE WHEN ? THEN ? ELSE email END, role = ?, disabled = ?, can_export_certs = ?, can_manage_files = ?, updated_at = ?,
		email_trusted = CASE WHEN ? THEN 1 ELSE email_trusted END WHERE id = ?`,
		full, first, last, in.given["email"], in.Email, in.Role, in.Disabled, in.CanExportCerts, files, now(), in.ConfirmEmail || emailKey(in.Email) != emailKey(u.Email), u.ID); err != nil {
		return err
	}
	detail := "User changed"
	if in.Password != "" {
		m.db.ExecContext(rctx, "UPDATE users SET password_hash = ? WHERE id = ?", m.hashPassword(in.Password), u.ID)
		m.db.ExecContext(rctx, "DELETE FROM sessions WHERE user_id = ?", u.ID)
		detail += ", password reset"
	}
	if in.ResetTOTP {
		m.db.ExecContext(rctx, "UPDATE users SET totp_enabled = 0, totp_secret = '', recovery_codes = '[]' WHERE id = ?", u.ID)
		detail += ", two-factor reset"
	}
	if in.Disabled || in.Role != u.Role {
		m.db.ExecContext(rctx, "DELETE FROM sessions WHERE user_id = ?", u.ID)
	}
	c.audit("user.update", "user", u.ID, u.Username, detail)
	u, _ = m.userByID(rctx, u.ID)
	return c.ok(u)
}

func (m *Manager) hUserDelete(c *ctx) error {
	u, err := m.userByID(c.r.Context(), c.param("id"))
	if err != nil {
		return err
	}
	if c.sess != nil && u.ID == c.user.ID {
		return errConflict("Delete your own account on the Account page.")
	}
	if err := m.deleteUser(c, u); err != nil {
		return err
	}
	return c.noContent()
}

// truncate cuts a text after n bytes, or a little earlier so that it does not end in half a letter.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for i := n; i > n-utf8.UTFMax && i >= 0; i-- {
		if utf8.RuneStart(s[i]) {
			return s[:i]
		}
	}
	return s[:n] // not UTF-8
}

// textLen counts characters as maxLength of a field in the browser does, in UTF-16.
func textLen(s string) (n int) {
	for _, r := range s {
		n += max(1, utf16.RuneLen(r))
	}
	return n
}

// cutText cuts what a person typed after n characters. What fits in the field stays whole, in
// every script.
func cutText(s string, n int) string {
	for i, r := range s {
		if n -= max(1, utf16.RuneLen(r)); n < 0 {
			return s[:i]
		}
	}
	return s
}

// ResetPassword is the recovery path for a locked-out user, run from the command line inside
// the container. It also turns two-factor sign-in off, removes the passkeys and ends the sessions.
func (m *Manager) ResetPassword(ctx context.Context, username, password string) error {
	if ae := checkPasswordPolicy(password); ae != nil {
		if len(ae.Fields) > 0 {
			return errors.New(ae.Fields[0].Message)
		}
		return errors.New(ae.Message)
	}
	u, err := m.userByName(ctx, username)
	if err != nil {
		return fmt.Errorf("there is no user named %q", username)
	}
	if _, err := m.db.ExecContext(ctx, `UPDATE users SET password_hash = ?, totp_enabled = 0, totp_secret = '', recovery_codes = '[]', disabled = 0, updated_at = ? WHERE id = ?`,
		m.hashPassword(password), now(), u.ID); err != nil {
		return err
	}
	m.db.ExecContext(ctx, "DELETE FROM sessions WHERE user_id = ?", u.ID)
	// Whoever got into the account may have added a passkey of their own.
	m.db.ExecContext(ctx, "DELETE FROM passkeys WHERE user_id = ?", u.ID)
	m.auditRaw(ctx, "command line", "", "", "user.password", "user", u.ID, u.Username, "ok", "Password reset from the command line")
	return nil
}

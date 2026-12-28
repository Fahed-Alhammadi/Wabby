package manager

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base32"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/config"
	"github.com/fahed-alhammadi/wabby/internal/signin"
)

// The sign-in page. It listens on a private socket of its own (signin.sock) that the engine
// sends the requests of one website to. Nothing of the console can be reached here: the routes
// below are all there are, the sessions are other ones, and so are the accounts.

const (
	loginCookie = "__Host-wabby-login"
	// strikeHeader tells the engine that a password or code was wrong, so that it counts towards
	// an automatic ban. The engine removes it.
	strikeHeader    = "X-Wabby-Strike"
	pendingLogin    = 5 * time.Minute // between the password and the code
	maxSignInBody   = 32 << 10
	visitorAttempts = 5
	visitorLock     = 15 * time.Minute
	maxEnded        = 500 // sessions of one visitor remembered one by one as ended
	freshLogin      = 10 * time.Minute
	gateWait        = 3 * time.Second
)

// noSuchUserHash is compared when a name does not exist, so that the answer takes as long.
const noSuchUserHash = "$argon2id$v=19$m=65536,t=2,p=2$AAAAAAAAAAAAAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

type visitorSession struct {
	ID, CSRF string
	Visitor  string
	Full     bool
	At, Ends int64 // Unix milliseconds
}

// vctx is one request to the sign-in page.
type vctx struct {
	w    http.ResponseWriter
	r    *http.Request
	m    *Manager
	ip   string
	v    *Visitor // nil: nobody is signed in
	sess *visitorSession
	keep int64 // a new session ends when the old one would have; 0: the usual time
}

func (c *vctx) ok(v any) error {
	c.w.Header().Set("Content-Type", "application/json; charset=utf-8")
	c.w.Header().Set("Cache-Control", "no-store")
	c.w.WriteHeader(200)
	return json.NewEncoder(c.w).Encode(v)
}

func (c *vctx) bind(v any) error {
	rc := http.NewResponseController(c.w)
	if rc.SetReadDeadline(time.Now().Add(30*time.Second)) == nil {
		defer rc.SetReadDeadline(time.Time{})
	}
	b, err := io.ReadAll(http.MaxBytesReader(c.w, c.r.Body, maxSignInBody))
	if err != nil || json.Unmarshal(b, v) != nil {
		return errBad("The request could not be read.")
	}
	return nil
}

// change runs a change of the visitor's own account. The request may have been open for a while,
// so it first makes sure that the session still counts: after a sign-out everywhere, a new
// password or a used link, nothing that was started before may be finished.
func (c *vctx) change(do func(tx *sql.Tx) error) error {
	ctx := c.r.Context()
	return c.m.tx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM visitor_sessions s JOIN visitors v ON v.id = s.visitor_id
			WHERE s.id = ? AND v.id = ? AND v.not_before = ? AND v.disabled = 0`, c.sess.ID, c.v.ID, c.v.notBefore).Scan(&n); err != nil {
			return err
		}
		if n != 1 {
			return &apiError{Status: 401, Code: "unauthorized", Message: "You were signed out in the meantime. Sign in again."}
		}
		return do(tx)
	})
}

func (c *vctx) audit(action, result, detail string, who string, id string) {
	c.m.auditRaw(context.WithoutCancel(c.r.Context()), who, "", c.ip, "visitor."+action, "visitor", id, who, result, detail)
}

// wrong marks an answer as a failed try, for the engine's automatic bans.
func (c *vctx) wrong() { c.w.Header().Set(strikeHeader, "1") }

type need int

const (
	anybody  need = iota // signed in or not
	signedIn             // completely, with the token of the session
)

func (m *Manager) buildSignInRoutes() {
	mux := http.NewServeMux()
	route := func(pattern string, who need, h func(c *vctx) error) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			c := &vctx{w: w, r: r, m: m, ip: m.clientIP(r)}
			defer func() {
				if p := recover(); p != nil {
					m.log.Error("a request to the sign-in page failed", "path", r.URL.Path, "panic", fmt.Sprint(p), "stack", string(debug.Stack()))
					writeAPIError(w, &apiError{Status: 500, Code: "internal", Message: "Something went wrong. Try again."})
				}
			}()
			c.sess, c.v = m.visitorOf(r)
			err := func() error {
				if r.Method != http.MethodGet && r.Method != http.MethodHead {
					if !sameOrigin(r, m.isHTTPS(r)) {
						return errForbidden("The request came from another website and was refused.")
					}
				}
				if who == signedIn {
					if c.v == nil || !c.sess.Full {
						return &apiError{Status: 401, Code: "unauthorized", Message: "Sign in to continue."}
					}
					if r.Method != http.MethodGet && !constEq(r.Header.Get("X-CSRF-Token"), c.sess.CSRF) {
						return errForbidden("The page is out of date. Reload it and try again.")
					}
				}
				return h(c)
			}()
			if err == nil {
				return
			}
			var ae *apiError
			if !errors.As(err, &ae) {
				m.log.Error("a request to the sign-in page failed", "path", r.URL.Path, "error", err.Error())
				ae = &apiError{Status: 500, Code: "internal", Message: "Something went wrong. Try again."}
			}
			writeAPIError(w, ae)
		})
	}
	route("GET /{$}", anybody, m.vEnter)
	route("GET /s/state", anybody, m.vState)
	route("POST /s/password", anybody, m.vPassword)
	route("POST /s/code", anybody, m.vCode)
	route("POST /s/passkey/options", anybody, m.vPasskeyBegin)
	route("POST /s/passkey", anybody, m.vPasskey)
	route("POST /s/continue", signedIn, m.vContinue)
	route("POST /s/signout", signedIn, m.vSignOut)
	route("POST /s/signout/all", signedIn, m.vSignOutAll)

	route("POST /s/invite", anybody, m.vInvite)
	route("POST /s/invite/codes", anybody, m.vInviteCodes)
	route("POST /s/invite/accept", anybody, m.vInviteAccept)
	route("POST /s/invite/passkey/options", anybody, m.vInvitePasskeyBegin)
	route("POST /s/invite/passkey", anybody, m.vInvitePasskey)

	route("GET /s/me", signedIn, m.vMe)
	route("POST /s/me/password", signedIn, m.vChangePassword)
	route("POST /s/me/codes/setup", signedIn, m.vCodesSetup)
	route("POST /s/me/codes", signedIn, m.vCodesEnable)
	route("POST /s/me/codes/off", signedIn, m.vCodesOff)
	route("POST /s/me/passkeys/options", signedIn, m.vPasskeyAddBegin)
	route("POST /s/me/passkeys", signedIn, m.vPasskeyAdd)
	route("DELETE /s/me/passkeys/{id}", signedIn, m.vPasskeyDelete)
	route("DELETE /s/me/sessions/{id}", signedIn, m.vSessionEnd)
	mux.HandleFunc("/s/", func(w http.ResponseWriter, r *http.Request) { writeAPIError(w, errMissing) })
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeAPIError(w, &apiError{Status: 405, Code: "method", Message: "Not possible here."})
			return
		}
		m.serveSignInPage(w, r)
	})

	m.signInHandler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; font-src 'self'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), publickey-credentials-get=(self), publickey-credentials-create=(self)")
		mux.ServeHTTP(w, r)
	})
}

// serveSignInPage serves the pages visitors see, a small build of its own.
func (m *Manager) serveSignInPage(w http.ResponseWriter, r *http.Request) {
	dist, _ := fs.Sub(webFS, "webui/dist/signin")
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if strings.HasPrefix(name, "assets/") {
		if fi, err := fs.Stat(dist, name); err != nil || fi.IsDir() {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		http.ServeFileFS(w, r, dist, name)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	switch name {
	case "", "invite", "account":
	default:
		w.WriteHeader(http.StatusNotFound)
	}
	b, err := fs.ReadFile(dist, "signin.html")
	if err != nil {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Write([]byte("The sign-in page is not part of this build. Build it with \"make web\".\n"))
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(b)
}

// ---- sessions ----

func (m *Manager) visitorOf(r *http.Request) (*visitorSession, *Visitor) {
	ck, err := r.Cookie(loginCookie)
	if err != nil || len(ck.Value) != 64 {
		return nil, nil
	}
	ctx := r.Context()
	var s visitorSession
	var vid string
	var seen int64
	if m.db.QueryRowContext(ctx, "SELECT id, visitor_id, csrf, full, signed_in_at, ends_at, last_seen FROM visitor_sessions WHERE token_hash = ?",
		sha256hex(ck.Value)).Scan(&s.ID, &vid, &s.CSRF, &s.Full, &s.At, &s.Ends, &seen) != nil {
		return nil, nil
	}
	ms := time.Now().UnixMilli()
	if ms >= s.Ends || ms-seen > int64(m.settings(ctx).SignIn.IdleHours)*3600_000 {
		return nil, nil
	}
	s.Visitor = vid
	v, err := m.visitorBy(ctx, "id", vid)
	if err != nil || v.Disabled || s.At < v.notBefore {
		return nil, nil
	}
	if ms-seen > 60_000 {
		m.db.ExecContext(ctx, "UPDATE visitor_sessions SET last_seen = ? WHERE id = ?", ms, s.ID)
	}
	return &s, v
}

// startSession signs a visitor in, completely or (full false) up to the two-factor code. The
// session that was in this browser before ends.
func (c *vctx) startSession(v *Visitor, full bool, how string) error {
	ctx, m := c.r.Context(), c.m
	since := func() (at int64, err error) {
		err = m.db.QueryRowContext(ctx, "SELECT not_before FROM visitors WHERE id = ? AND disabled = 0", v.ID).Scan(&at)
		return at, err
	}
	// Never before the moment from which sign-ins count, even when both fall in one millisecond
	// or the clock was set back.
	notBefore, err := since()
	if err != nil {
		return errForbidden("This account cannot sign in.")
	}
	if notBefore != v.notBefore {
		// Signed out everywhere, a new password, a used link: while this sign-in was being checked,
		// what it was checked against stopped being true.
		return errConflict("Your account was changed a moment ago. Sign in again.")
	}
	if c.sess != nil {
		if err := m.endSession(ctx, c.sess); err != nil {
			return err
		}
		if notBefore, err = since(); err != nil {
			return errForbidden("This account cannot sign in.")
		}
	}
	at := max(time.Now().UnixMilli(), notBefore)
	life := time.Duration(m.settings(ctx).SignIn.SessionHours) * time.Hour
	if !full {
		life = pendingLogin
	} else if c.keep > 0 {
		life = max(0, min(life, time.Duration(c.keep-at)*time.Millisecond))
	}
	token := randomToken(32)
	s := &visitorSession{ID: randomToken(12), Visitor: v.ID, CSRF: randomToken(24), Full: full, At: at, Ends: at + life.Milliseconds()}
	if _, err := m.db.ExecContext(ctx, `INSERT INTO visitor_sessions (id, token_hash, visitor_id, csrf, full, signed_in_at, ends_at, last_seen, ip, user_agent)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, s.ID, sha256hex(token), v.ID, s.CSRF, full, s.At, s.Ends, at, c.ip, truncate(c.r.UserAgent(), 200)); err != nil {
		return err
	}
	http.SetCookie(c.w, &http.Cookie{Name: loginCookie, Value: token, Path: "/", Secure: true, HttpOnly: true,
		SameSite: http.SameSiteLaxMode, MaxAge: int(life.Seconds())})
	c.sess, c.v = s, v
	if full {
		m.db.ExecContext(ctx, "INSERT OR REPLACE INTO visitor_places (visitor_id, network, seen_at) VALUES (?, ?, ?)", v.ID, signInNetwork(c.ip), at)
		m.db.ExecContext(ctx, "UPDATE visitors SET last_login_at = ? WHERE id = ?", now(), v.ID)
		c.audit("login", "ok", "Signed in ("+how+")", v.Username, v.ID)
	}
	return nil
}

// endSession ends one session here and at every website.
func (m *Manager) endSession(ctx context.Context, s *visitorSession) error {
	err := m.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM visitor_sessions WHERE id = ?", s.ID); err != nil {
			return err
		}
		if !s.Full {
			return nil // it never reached a website
		}
		var n int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM visitor_ended WHERE visitor_id = ?", s.Visitor).Scan(&n); err != nil {
			return err
		}
		if n >= maxEnded {
			// Nobody signs out this often. One moment for all of them keeps the list short.
			if _, err := tx.ExecContext(ctx, "DELETE FROM visitor_ended WHERE visitor_id = ?", s.Visitor); err != nil {
				return err
			}
			return m.endVisitorSessions(ctx, tx, s.Visitor)
		}
		_, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO visitor_ended (session_id, visitor_id, ends_at) VALUES (?, ?, ?)", s.ID, s.Visitor, s.Ends)
		return err
	})
	if err == nil && s.Full {
		m.visitorsChanged(ctx)
	}
	return err
}

// gate waits a moment for a place to compute a password hash, which is slow on purpose. The
// places are other ones than the console's, so a crowd here keeps nobody out there.
func (c *vctx) gate() (func(), *apiError) {
	t := time.NewTimer(gateWait)
	defer t.Stop()
	select {
	case c.m.visitorGate <- struct{}{}:
		return func() { <-c.m.visitorGate }, nil
	case <-t.C:
	case <-c.r.Context().Done():
	}
	c.w.Header().Set("Retry-After", "5")
	return nil, errUnavailable("Too many people are signing in right now. Try again in a moment.")
}

// matches checks a password in its turn.
func (c *vctx) matches(hash, password string) (bool, *apiError) {
	release, ae := c.gate()
	if ae != nil {
		return false, ae
	}
	defer release()
	return passwordMatches(hash, password), nil
}

func (c *vctx) hash(password string) (string, *apiError) {
	release, ae := c.gate()
	if ae != nil {
		return "", ae
	}
	defer release()
	return newPasswordHash(password), nil
}

// take counts a try against its limits before anything is checked.
func (c *vctx) take(tries []loginTry) *apiError {
	d := c.m.visitorTries.takeAll(tries, visitorLock, visitorLock)
	if d == 0 {
		return nil
	}
	c.w.Header().Set("Retry-After", fmt.Sprint(int(d.Seconds())+1))
	return &apiError{Status: 429, Code: "locked", Message: fmt.Sprintf("Too many wrong tries. Try again in %d minutes.", int(d.Minutes())+1)}
}

// knows says whether the visitor signed in from the address of this request in the last months.
func (c *vctx) knows(v *Visitor) bool {
	var n int
	c.m.db.QueryRowContext(c.r.Context(), "SELECT COUNT(*) FROM visitor_places WHERE visitor_id = ? AND network = ?", v.ID, signInNetwork(c.ip)).Scan(&n)
	return n > 0
}

func (c *vctx) done() error {
	return c.ok(map[string]any{"next": "done", "csrf": c.sess.CSRF})
}

// ---- arriving and going on ----

var tryRe = regexp.MustCompile(`^[0-9a-f]{32}$`)

// ticket makes the address that signs the visitor in at a website.
func (c *vctx) ticket(to, back, try string) (string, *apiError) {
	ctx, m := c.r.Context(), c.m
	host, err := config.NormalizeDomain(to)
	if err != nil || host != to || strings.HasPrefix(to, "*") || m.signInMap(ctx).site(to) == nil || !tryRe.MatchString(try) {
		return "", errBad("This address is not behind this sign-in page. Open the website again.")
	}
	// The engine must know this visitor before they arrive, or it would send them back here.
	if m.visitorsDirty.Load() && !m.pushVisitors(ctx) {
		return "", errUnavailable("Signing in is not possible right now. Try again in a moment.")
	}
	key, err := m.signInKey(ctx)
	if err != nil {
		return "", errUnavailable("Signing in is not possible right now.")
	}
	t := signin.Sign(key, signin.Ticket{ID: randomToken(16), Host: to, Path: signin.SafePath(back), Visitor: c.v.ID, Session: c.sess.ID, Try: try,
		At: c.sess.At, Ends: c.sess.Ends, Exp: time.Now().Add(signin.TicketLife).UnixMilli()})
	return "https://" + to + m.httpsPort() + signin.Path + "?t=" + url.QueryEscape(t), nil
}

// vEnter is the front door: whoever is signed in already passes through, others see the page.
func (m *Manager) vEnter(c *vctx) error {
	q := c.r.URL.Query()
	if to := q.Get("to"); to != "" && c.v != nil && c.sess.Full {
		if u, ae := c.ticket(to, q.Get("path"), q.Get("try")); ae == nil {
			c.w.Header().Set("Cache-Control", "no-store")
			http.Redirect(c.w, c.r, u, http.StatusFound)
			return nil
		}
	}
	m.serveSignInPage(c.w, c.r)
	return nil
}

func (m *Manager) vContinue(c *vctx) error {
	var in struct{ To, Path, Try string }
	if err := c.bind(&in); err != nil {
		return err
	}
	u, ae := c.ticket(in.To, in.Path, in.Try)
	if ae != nil {
		return ae
	}
	return c.ok(map[string]string{"url": u})
}

// vState is what the page needs to draw itself. It names only the website that was asked for.
func (m *Manager) vState(c *vctx) error {
	ctx := c.r.Context()
	out := map[string]any{"app": nil, "me": nil, "minPassword": minPasswordLen}
	if host := c.r.URL.Query().Get("app"); host != "" {
		if s := m.signInMap(ctx).site(host); s != nil {
			app := map[string]any{"name": s.name, "host": host, "url": "https://" + host + m.httpsPort() + "/"}
			if c.v != nil && c.sess.Full { // refused at a part of it, but not everywhere
				if start, ok := s.start(c.v); ok {
					app["open"] = "https://" + host + m.httpsPort() + start
				}
			}
			out["app"] = app
		}
	}
	if c.v != nil {
		out["csrf"] = c.sess.CSRF
		if c.sess.Full {
			out["me"] = map[string]string{"username": c.v.Username, "name": c.v.Name}
		} else {
			out["needsCode"] = true
		}
	}
	return c.ok(out)
}

// ---- password and code ----

func (c *vctx) locked(keys ...string) *apiError {
	for _, k := range keys {
		if d := c.m.visitorTries.blocked(k); d > 0 {
			c.w.Header().Set("Retry-After", fmt.Sprint(int(d.Seconds())+1))
			return &apiError{Status: 429, Code: "locked", Message: fmt.Sprintf("Too many wrong tries. Try again in %d minutes.", int(d.Minutes())+1)}
		}
	}
	return nil
}

func (c *vctx) addressKey() string { return "visitor-ip:" + signInNetwork(c.ip) }

func (m *Manager) vPassword(c *vctx) error {
	var in struct{ Username, Password string }
	if err := c.bind(&in); err != nil {
		return err
	}
	ctx := c.r.Context()
	name := strings.ToLower(strings.TrimSpace(in.Username))
	if !validUsername(name) { // nobody has it; it must not stay in memory either
		name = sha256hex(name)
	}
	v, err := m.visitorBy(ctx, "username", name)
	hash := noSuchUserHash
	if err == nil && !v.Disabled && v.passwordHash != "" {
		hash = v.passwordHash
	}
	tries := []loginTry{{key: c.addressKey(), max: visitorAttempts * 4}, {key: "visitor:" + name + "|" + signInNetwork(c.ip), max: visitorAttempts}}
	// Strangers from many addresses can use up the limit of a name. It does not count where the
	// visitor signs in from, so that they cannot lock them out at home.
	if err != nil || !c.knows(v) {
		tries = append(tries, loginTry{key: "visitor-name:" + name, max: visitorAttempts * 20})
	}
	if ae := c.take(tries); ae != nil {
		return ae
	}
	right, ae := c.matches(hash, in.Password)
	if ae != nil {
		m.visitorTries.giveBackAll(tries)
		return ae
	}
	if !right || hash == noSuchUserHash {
		c.wrong()
		c.audit("login", "denied", "Wrong username or password", truncate(in.Username, 64), "")
		return &apiError{Status: 401, Code: "bad_credentials", Message: "Wrong username or password."}
	}
	m.visitorTries.giveBackAll(tries)
	m.visitorTries.reset(tries[1].key)
	if v.TOTPEnabled {
		if err := c.startSession(v, false, ""); err != nil {
			return err
		}
		return c.ok(map[string]any{"next": "code"})
	}
	if m.settings(ctx).SignIn.RequireSecondFactor {
		c.audit("login", "denied", "The password is right, but a second factor is required and there is none", v.Username, v.ID)
		msg := "Your account needs a second factor now. Ask for a new link to set it up."
		if m.usableKeys(ctx, v) > 0 {
			msg = "A password alone is not enough here. Sign in with your passkey."
		}
		return &apiError{Status: 403, Code: "needs_link", Message: msg}
	}
	if err := c.startSession(v, true, "password"); err != nil {
		return err
	}
	return c.done()
}

func (m *Manager) vCode(c *vctx) error {
	var in struct{ Code string }
	if err := c.bind(&in); err != nil {
		return err
	}
	if c.v == nil || c.sess.Full {
		return &apiError{Status: 401, Code: "expired", Message: "That took too long. Start again with your password."}
	}
	key := "visitor-code:" + c.v.ID
	if ae := c.take([]loginTry{{key: key, max: visitorAttempts}}); ae != nil {
		return ae
	}
	how, ok := m.visitorCode(c.r.Context(), c.v, in.Code)
	if !ok {
		c.wrong()
		c.audit("login", "denied", "Wrong two-factor code", c.v.Username, c.v.ID)
		return &apiError{Status: 401, Code: "bad_code", Message: "That code is not correct."}
	}
	m.visitorTries.reset(key)
	if err := c.startSession(c.v, true, how); err != nil {
		return err
	}
	return c.done()
}

// visitorCode checks a code of the app, or uses up a recovery code.
func (m *Manager) visitorCode(ctx context.Context, v *Visitor, code string) (how string, ok bool) {
	code = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(code), " ", ""))
	secret, _ := m.unseal(v.totpSecret)
	if step, good := totpStep(secret, code); good && m.totpOnce("visitor:"+v.ID, step) {
		return "password and code", true
	}
	h := sha256hex(strings.ReplaceAll(code, "-", ""))
	i := slices.IndexFunc(v.recoveryCodes, func(rc string) bool { return constEq(rc, h) })
	if len(code) < 10 || i < 0 {
		return "", false
	}
	rest := slices.Delete(slices.Clone(v.recoveryCodes), i, i+1)
	// Only if nobody used it in the same moment.
	res, err := m.db.ExecContext(ctx, "UPDATE visitors SET recovery_codes = ? WHERE id = ? AND recovery_codes = ?", mustJSON(rest), v.ID, mustJSON(v.recoveryCodes))
	if err != nil {
		return "", false
	}
	n, _ := res.RowsAffected()
	return "password and recovery code", n == 1
}

func (m *Manager) vSignOut(c *vctx) error {
	if err := m.endSession(c.r.Context(), c.sess); err != nil {
		return err
	}
	c.audit("logout", "ok", "Signed out", c.v.Username, c.v.ID)
	c.forget()
	return c.ok(map[string]any{"pending": m.visitorsDirty.Load()})
}

func (m *Manager) vSignOutAll(c *vctx) error {
	ctx := c.r.Context()
	if err := m.endVisitorSessions(ctx, m.db, c.v.ID); err != nil {
		return err
	}
	ok := m.visitorsChanged(ctx)
	c.audit("logout", "ok", "Signed out everywhere", c.v.Username, c.v.ID)
	c.forget()
	return c.ok(map[string]any{"pending": !ok})
}

func (c *vctx) forget() {
	http.SetCookie(c.w, &http.Cookie{Name: loginCookie, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: -1})
}

func (m *Manager) vSessionEnd(c *vctx) error {
	ctx := c.r.Context()
	var s visitorSession
	if m.db.QueryRowContext(ctx, "SELECT id, visitor_id, full, ends_at FROM visitor_sessions WHERE id = ? AND visitor_id = ?", c.r.PathValue("id"), c.v.ID).Scan(&s.ID, &s.Visitor, &s.Full, &s.Ends) != nil {
		return errMissing
	}
	if err := m.endSession(ctx, &s); err != nil {
		return err
	}
	c.audit("logout", "ok", "Signed out another device", c.v.Username, c.v.ID)
	return c.ok(map[string]any{"pending": m.visitorsDirty.Load()})
}

// ---- the invitation ----

// invited finds the visitor of a link. A wrong link counts like a wrong password.
func (c *vctx) invited(token string) (*Visitor, string, *apiError) {
	ctx, m := c.r.Context(), c.m
	if ae := c.locked(c.addressKey()); ae != nil {
		return nil, "", ae
	}
	var id, secret string
	err := m.db.QueryRowContext(ctx, "SELECT visitor_id, totp_secret FROM visitor_invites WHERE token_hash = ? AND expires_at > ?", sha256hex(token), now()).Scan(&id, &secret)
	if err == nil {
		if v, err := m.visitorBy(ctx, "id", id); err == nil && !v.Disabled {
			return v, secret, nil
		}
	}
	m.visitorTries.fail(c.addressKey(), visitorAttempts*4, visitorLock, visitorLock)
	c.wrong()
	return nil, "", &apiError{Status: 410, Code: "link_over", Message: "This link was used already or is too old. Ask for a new one."}
}

func (m *Manager) vInvite(c *vctx) error {
	var in struct{ Token string }
	if err := c.bind(&in); err != nil {
		return err
	}
	v, _, ae := c.invited(in.Token)
	if ae != nil {
		return ae
	}
	return c.ok(map[string]any{"username": v.Username, "name": v.Name, "again": v.HasPassword || v.Passkeys > 0,
		"requireSecondFactor": m.settings(c.r.Context()).SignIn.RequireSecondFactor, "minPassword": minPasswordLen})
}

func newTOTP(host, username string) (secret, uri string) {
	raw := make([]byte, 20)
	rand.Read(raw)
	secret = base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw)
	return secret, "otpauth://totp/" + url.PathEscape(host+":"+username) + "?secret=" + secret + "&issuer=" + url.QueryEscape(host) + "&algorithm=SHA1&digits=6&period=30"
}

func newRecoveryCodes() (codes, hashes []string) {
	for range 10 {
		raw := randomToken(5)
		codes = append(codes, raw[:5]+"-"+raw[5:])
		hashes = append(hashes, sha256hex(raw))
	}
	return codes, hashes
}

func (m *Manager) vInviteCodes(c *vctx) error {
	var in struct{ Token string }
	if err := c.bind(&in); err != nil {
		return err
	}
	v, _, ae := c.invited(in.Token)
	if ae != nil {
		return ae
	}
	secret, uri := newTOTP(m.signInMap(c.r.Context()).host, v.Username)
	if _, err := m.db.ExecContext(c.r.Context(), "UPDATE visitor_invites SET totp_secret = ? WHERE token_hash = ?", m.seal(secret), sha256hex(in.Token)); err != nil {
		return err
	}
	return c.ok(map[string]string{"secret": secret, "uri": uri})
}

// useInvite uses up a link and replaces every way the visitor had to sign in by the new one.
func (m *Manager) useInvite(ctx context.Context, token string, v *Visitor, set func(tx *sql.Tx) error) error {
	err := m.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, "DELETE FROM visitor_invites WHERE token_hash = ?", sha256hex(token))
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return &apiError{Status: 410, Code: "link_over", Message: "This link was used already or is too old. Ask for a new one."}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE visitors SET password_hash = '', totp_secret = '', totp_next = '', totp_enabled = 0, recovery_codes = '[]' WHERE id = ?", v.ID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM visitor_passkeys WHERE visitor_id = ?", v.ID); err != nil {
			return err
		}
		if err := m.endVisitorSessions(ctx, tx, v.ID); err != nil {
			return err
		}
		return set(tx)
	})
	if err == nil {
		m.visitorsChanged(ctx)
	}
	return err
}

func (m *Manager) vInviteAccept(c *vctx) error {
	var in struct{ Token, Password, Code string }
	if err := c.bind(&in); err != nil {
		return err
	}
	ctx := c.r.Context()
	v, sealed, ae := c.invited(in.Token)
	if ae != nil {
		return ae
	}
	if ae := checkPasswordPolicy(in.Password); ae != nil {
		return ae
	}
	var codes, hashes []string
	if in.Code != "" || m.settings(ctx).SignIn.RequireSecondFactor {
		secret, _ := m.unseal(sealed)
		if sealed == "" || !totpValid(secret, strings.ReplaceAll(in.Code, " ", "")) {
			return errInvalid([]fieldError{{"code", "That code is not correct. Check the clock of your phone."}}, "That code is not correct. Check the clock of your phone.")
		}
		codes, hashes = newRecoveryCodes()
	}
	hash, ae := c.hash(in.Password)
	if ae != nil {
		return ae
	}
	err := m.useInvite(ctx, in.Token, v, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "UPDATE visitors SET password_hash = ? WHERE id = ?", hash, v.ID); err != nil || codes == nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "UPDATE visitors SET totp_secret = ?, totp_enabled = 1, recovery_codes = ? WHERE id = ?", sealed, mustJSON(hashes), v.ID)
		return err
	})
	if err != nil {
		return err
	}
	c.audit("setup", "ok", "Sign-in set up with a password", v.Username, v.ID)
	if v, err = m.visitorBy(ctx, "id", v.ID); err != nil {
		return err
	}
	if err := c.startSession(v, true, "link"); err != nil {
		return err
	}
	return c.ok(map[string]any{"next": "done", "csrf": c.sess.CSRF, "recoveryCodes": codes})
}

// ---- the account ----

func (m *Manager) vMe(c *vctx) error {
	ctx := c.r.Context()
	page := m.signInMap(ctx)
	apps := []map[string]string{}
	for i := range page.sites {
		s := &page.sites[i]
		start, ok := s.start(c.v)
		if !ok {
			continue
		}
		for _, d := range s.domains {
			if !strings.HasPrefix(d, "*") {
				apps = append(apps, map[string]string{"name": s.name, "host": d, "url": "https://" + d + m.httpsPort() + start})
				break
			}
		}
	}
	slices.SortFunc(apps, func(a, b map[string]string) int {
		return strings.Compare(strings.ToLower(a["name"]), strings.ToLower(b["name"]))
	})
	keys, err := m.visitorPasskeys(ctx, c.v.ID)
	if err != nil {
		return err
	}
	rows, err := m.db.QueryContext(ctx, "SELECT id, signed_in_at, last_seen, ip, user_agent FROM visitor_sessions WHERE visitor_id = ? AND full = 1 AND ends_at > ? ORDER BY last_seen DESC",
		c.v.ID, time.Now().UnixMilli())
	if err != nil {
		return err
	}
	defer rows.Close()
	sessions := []map[string]any{}
	for rows.Next() {
		var id, ip, ua string
		var at, seen int64
		if err := rows.Scan(&id, &at, &seen, &ip, &ua); err != nil {
			return err
		}
		sessions = append(sessions, map[string]any{"id": id, "signedInAt": at, "lastSeen": seen, "ip": ip, "userAgent": ua, "current": id == c.sess.ID})
	}
	return c.ok(map[string]any{"username": c.v.Username, "name": c.v.Name, "csrf": c.sess.CSRF, "hasPassword": c.v.HasPassword, "totpEnabled": c.v.TOTPEnabled, "recoveryLeft": len(c.v.recoveryCodes),
		"apps": apps, "passkeys": keys, "sessions": sessions, "minPassword": minPasswordLen,
		"needsSecondFactor": m.settings(ctx).SignIn.RequireSecondFactor && !c.v.secondFactor()})
}

// confirm asks for the password again before the way to sign in is changed, so that nobody can
// do it at an unlocked screen. A visitor who has only passkeys must have signed in just now.
func (c *vctx) confirm(password string) *apiError {
	if !c.v.HasPassword {
		return c.fresh()
	}
	key := "visitor-confirm:" + c.v.ID
	tries := []loginTry{{key: key, max: visitorAttempts}}
	if ae := c.take(tries); ae != nil {
		return ae
	}
	right, ae := c.matches(c.v.passwordHash, password)
	if ae != nil {
		c.m.visitorTries.giveBackAll(tries)
		return ae
	}
	if !right {
		return errInvalid([]fieldError{{"password", "The password is not correct."}}, "The password is not correct.")
	}
	c.m.visitorTries.reset(key)
	return nil
}

func (c *vctx) fresh() *apiError {
	if time.Now().UnixMilli()-c.sess.At > freshLogin.Milliseconds() {
		return &apiError{Status: 403, Code: "sign_in_again", Message: "Sign in again for this: sign out below, then sign in and come back within 10 minutes."}
	}
	return nil
}

func (m *Manager) vChangePassword(c *vctx) error {
	var in struct{ Password, New string }
	if err := c.bind(&in); err != nil {
		return err
	}
	if ae := c.confirm(in.Password); ae != nil {
		return ae
	}
	if ae := checkPasswordPolicy(in.New); ae != nil {
		return ae
	}
	ctx := c.r.Context()
	hash, ae := c.hash(in.New)
	if ae != nil {
		return ae
	}
	// Whoever knew the old password is signed out everywhere. This browser gets a new session.
	err := c.change(func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "UPDATE visitors SET password_hash = ? WHERE id = ?", hash, c.v.ID); err != nil {
			return err
		}
		return m.endVisitorSessions(ctx, tx, c.v.ID)
	})
	if err != nil {
		return err
	}
	m.visitorsChanged(ctx)
	c.audit("password", "ok", "Password changed", c.v.Username, c.v.ID)
	if m.settings(ctx).SignIn.RequireSecondFactor && !c.v.secondFactor() {
		c.keep = c.sess.Ends // a new password is no second factor: the time they had left stays
	}
	c.sess = nil
	if c.v, err = m.visitorBy(ctx, "id", c.v.ID); err != nil {
		return err
	}
	if err := c.startSession(c.v, true, "password changed"); err != nil {
		return err
	}
	return c.done()
}

// vCodesSetup starts codes, or moves them to another phone when they are on already. The codes
// in use keep working until the new ones are confirmed.
func (m *Manager) vCodesSetup(c *vctx) error {
	var in struct{ Password, Code string }
	if err := c.bind(&in); err != nil {
		return err
	}
	if !c.v.HasPassword {
		return errConflict("You sign in with a passkey, which needs no code.")
	}
	if ae := c.confirm(in.Password); ae != nil {
		return ae
	}
	if c.v.TOTPEnabled {
		key := "visitor-code:" + c.v.ID
		if ae := c.take([]loginTry{{key: key, max: visitorAttempts}}); ae != nil {
			return ae
		}
		if _, ok := m.visitorCode(c.r.Context(), c.v, in.Code); !ok {
			return errInvalid([]fieldError{{"code", "That code is not correct. Use one of the phone you have now, or a recovery code."}}, "That code is not correct. Use one of the phone you have now, or a recovery code.")
		}
		m.visitorTries.reset(key)
	}
	secret, uri := newTOTP(m.signInMap(c.r.Context()).host, c.v.Username)
	if err := c.change(func(tx *sql.Tx) error {
		_, err := tx.ExecContext(c.r.Context(), "UPDATE visitors SET totp_next = ? WHERE id = ?", m.seal(secret), c.v.ID)
		return err
	}); err != nil {
		return err
	}
	return c.ok(map[string]string{"secret": secret, "uri": uri})
}

func (m *Manager) vCodesEnable(c *vctx) error {
	var in struct{ Code string }
	if err := c.bind(&in); err != nil {
		return err
	}
	ctx := c.r.Context()
	var next string
	if err := m.db.QueryRowContext(ctx, "SELECT totp_next FROM visitors WHERE id = ?", c.v.ID).Scan(&next); err != nil {
		return err
	}
	secret, _ := m.unseal(next)
	if next == "" || secret == "" {
		return errConflict("Start the setup first.")
	}
	if !totpValid(secret, strings.ReplaceAll(in.Code, " ", "")) {
		return errInvalid([]fieldError{{"code", "That code is not correct. Check the clock of your phone."}}, "That code is not correct. Check the clock of your phone.")
	}
	codes, hashes := newRecoveryCodes()
	if err := c.change(func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, "UPDATE visitors SET totp_enabled = 1, totp_secret = totp_next, totp_next = '', recovery_codes = ? WHERE id = ? AND totp_next = ?", mustJSON(hashes), c.v.ID, next)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return errConflict("Start the setup again.")
		}
		return nil
	}); err != nil {
		return err
	}
	detail := "Two-factor codes turned on"
	if c.v.TOTPEnabled {
		detail = "Two-factor codes moved to another phone"
	}
	c.audit("codes", "ok", detail, c.v.Username, c.v.ID)
	return c.ok(map[string]any{"recoveryCodes": codes})
}

func (m *Manager) vCodesOff(c *vctx) error {
	var in struct{ Password string }
	if err := c.bind(&in); err != nil {
		return err
	}
	if m.settings(c.r.Context()).SignIn.RequireSecondFactor && m.usableKeys(c.r.Context(), c.v) == 0 {
		return errConflict("A second factor is required here. Add a passkey first.")
	}
	if ae := c.confirm(in.Password); ae != nil {
		return ae
	}
	if err := c.change(func(tx *sql.Tx) error {
		_, err := tx.ExecContext(c.r.Context(), "UPDATE visitors SET totp_enabled = 0, totp_secret = '', totp_next = '', recovery_codes = '[]' WHERE id = ?", c.v.ID)
		return err
	}); err != nil {
		return err
	}
	c.audit("codes", "ok", "Two-factor codes turned off", c.v.Username, c.v.ID)
	return c.ok(map[string]bool{"ok": true})
}

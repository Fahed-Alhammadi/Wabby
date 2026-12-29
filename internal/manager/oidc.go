package manager

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/door"
)

// Single sign-on with OpenID Connect: authorization code flow with PKCE. The ID token's
// signature, issuer, audience, expiry and nonce are all checked before anyone is signed in.

type oidcProvider struct {
	issuer   string
	fetched  time.Time
	AuthURL  string `json:"authorization_endpoint"`
	TokenURL string `json:"token_endpoint"`
	JWKSURL  string `json:"jwks_uri"`
	Issuer   string `json:"issuer"`
	keys     []jwk
}

type jwk struct {
	Kty, Kid, Use, Alg string
	N, E               string
	Crv, X, Y          string
}

var oidcHTTP = &http.Client{Timeout: 15 * time.Second}

func getJSON(ctx context.Context, u string, v any) error {
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return err
	}
	resp, err := oidcHTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("%s answered %s", u, resp.Status)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(v)
}

func (m *Manager) oidcDiscover(ctx context.Context, issuer string) (*oidcProvider, error) {
	m.oidcMu.Lock()
	defer m.oidcMu.Unlock()
	if p := m.oidcCache; p != nil && p.issuer == issuer && time.Since(p.fetched) < time.Hour {
		return p, nil
	}
	p := &oidcProvider{issuer: issuer, fetched: time.Now()}
	if err := getJSON(ctx, strings.TrimRight(issuer, "/")+"/.well-known/openid-configuration", p); err != nil {
		return nil, fmt.Errorf("the identity provider cannot be reached: %v", err)
	}
	if strings.TrimRight(p.Issuer, "/") != strings.TrimRight(issuer, "/") || p.AuthURL == "" || p.TokenURL == "" || p.JWKSURL == "" {
		return nil, errors.New("the identity provider's configuration does not match the issuer address")
	}
	var set struct {
		Keys []jwk `json:"keys"`
	}
	if err := getJSON(ctx, p.JWKSURL, &set); err != nil {
		return nil, fmt.Errorf("the identity provider's keys cannot be read: %v", err)
	}
	p.keys = set.Keys
	m.oidcCache = p
	return p, nil
}

func b64(s string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
}

func (k jwk) verify(alg string, signed, sig []byte) bool {
	sum := sha256.Sum256(signed)
	switch {
	case alg == "RS256" && k.Kty == "RSA":
		n, err1 := b64(k.N)
		e, err2 := b64(k.E)
		if err1 != nil || err2 != nil || len(n) < 256 {
			return false
		}
		pub := &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
		return rsa.VerifyPKCS1v15(pub, crypto.SHA256, sum[:], sig) == nil
	case alg == "ES256" && k.Kty == "EC" && k.Crv == "P-256":
		x, err1 := b64(k.X)
		y, err2 := b64(k.Y)
		if err1 != nil || err2 != nil || len(sig) != 64 {
			return false
		}
		pub := &ecdsa.PublicKey{Curve: elliptic.P256(), X: new(big.Int).SetBytes(x), Y: new(big.Int).SetBytes(y)}
		return ecdsa.Verify(pub, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:]))
	}
	return false
}

type idClaims struct {
	Iss           string `json:"iss"`
	Sub           string `json:"sub"`
	Aud           any    `json:"aud"`
	Exp           int64  `json:"exp"`
	Nonce         string `json:"nonce"`
	Email         string `json:"email"`
	EmailVerified any    `json:"email_verified"`
	Name          string `json:"name"`
	GivenName     string `json:"given_name"`
	FamilyName    string `json:"family_name"`
	Username      string `json:"preferred_username"`
}

func (p *oidcProvider) verifyIDToken(token, clientID, nonce string) (*idClaims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, errors.New("the identity token is malformed")
	}
	hb, err1 := b64(parts[0])
	cb, err2 := b64(parts[1])
	sig, err3 := b64(parts[2])
	if err1 != nil || err2 != nil || err3 != nil {
		return nil, errors.New("the identity token is malformed")
	}
	var hdr struct{ Alg, Kid string }
	if json.Unmarshal(hb, &hdr) != nil || (hdr.Alg != "RS256" && hdr.Alg != "ES256") {
		return nil, errors.New("the identity token uses a signature type Wabby does not accept")
	}
	ok := false
	for _, k := range p.keys {
		if (hdr.Kid == "" || k.Kid == hdr.Kid) && k.verify(hdr.Alg, []byte(parts[0]+"."+parts[1]), sig) {
			ok = true
			break
		}
	}
	if !ok {
		return nil, errors.New("the identity token's signature is not valid")
	}
	var c idClaims
	if json.Unmarshal(cb, &c) != nil {
		return nil, errors.New("the identity token is malformed")
	}
	audOK := false
	switch a := c.Aud.(type) {
	case string:
		audOK = a == clientID
	case []any:
		for _, v := range a {
			audOK = audOK || v == clientID
		}
	}
	switch {
	case strings.TrimRight(c.Iss, "/") != strings.TrimRight(p.issuer, "/"):
		return nil, errors.New("the identity token comes from another issuer")
	case !audOK:
		return nil, errors.New("the identity token was issued for another application")
	case time.Now().Unix() > c.Exp+60:
		return nil, errors.New("the identity token has expired")
	case c.Nonce == "" || !constEq(c.Nonce, nonce):
		return nil, errors.New("the identity token does not belong to this sign-in attempt")
	case c.Sub == "":
		return nil, errors.New("the identity token names no user")
	}
	return &c, nil
}

func (m *Manager) oidcRedirectURL(r *http.Request, st Settings) string {
	base := st.PublicURL
	if base == "" {
		scheme := "http"
		if m.isHTTPS(r) {
			scheme = "https"
		}
		base = scheme + "://" + r.Host
	}
	return base + door.SignInReturn
}

// unlinkedByEmail finds the accounts with an email address that no single sign-on user has yet.
// An address that somebody without administrator rights gave to their own account does not count:
// it may be the address of somebody else.
// They are compared here and not in the database, whose idea of small letters is another one.
func (m *Manager) unlinkedByEmail(ctx context.Context, email string) ([]*User, error) {
	rows, err := m.db.QueryContext(ctx, "SELECT "+userCols+" FROM users WHERE oidc_subject = '' AND email <> '' AND email_trusted = 1")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		if emailKey(u.Email) == email {
			out = append(out, u)
		}
	}
	return out, rows.Err()
}

func (m *Manager) oidcRoutes() {
	m.route("GET", "/auth/oidc/start", rolePublic, "Sign-in", "Begin single sign-on", func(c *ctx) error {
		rctx := c.r.Context()
		st := m.settings(rctx)
		if !st.OIDC.Enabled || st.OIDC.Issuer == "" {
			return errMissing
		}
		p, err := m.oidcDiscover(rctx, st.OIDC.Issuer)
		if err != nil {
			return errUnavailable("%v.", err)
		}
		state, nonce, verifier := randomToken(16), randomToken(16), randomToken(32)
		// The values travel in a sealed, short-lived cookie, so no server-side state is needed.
		http.SetCookie(c.w, &http.Cookie{Name: door.SignInCookie, Value: url.QueryEscape(m.seal(state + "|" + nonce + "|" + verifier)), Path: "/api/v1/auth/oidc",
			HttpOnly: true, Secure: m.isHTTPS(c.r), SameSite: http.SameSiteLaxMode, MaxAge: 600})
		ch := sha256.Sum256([]byte(verifier))
		q := url.Values{"response_type": {"code"}, "client_id": {st.OIDC.ClientID}, "redirect_uri": {m.oidcRedirectURL(c.r, st)},
			"scope": {"openid email profile"}, "state": {state}, "nonce": {nonce},
			"code_challenge": {base64.RawURLEncoding.EncodeToString(ch[:])}, "code_challenge_method": {"S256"}}
		sep := "?"
		if strings.Contains(p.AuthURL, "?") {
			sep = "&"
		}
		http.Redirect(c.w, c.r, p.AuthURL+sep+q.Encode(), http.StatusFound)
		return nil
	})
	m.route("GET", "/auth/oidc/callback", rolePublic, "Sign-in", "Finish single sign-on", func(c *ctx) error {
		fail := func(msg string) error {
			http.SetCookie(c.w, &http.Cookie{Name: door.SignInCookie, Value: "", Path: "/api/v1/auth/oidc", MaxAge: -1})
			http.Redirect(c.w, c.r, "/login?error="+url.QueryEscape(msg), http.StatusFound)
			return nil
		}
		rctx := c.r.Context()
		st := m.settings(rctx)
		if !st.OIDC.Enabled {
			return errMissing
		}
		ck, err := c.r.Cookie(door.SignInCookie)
		if err != nil {
			return fail("The sign-in attempt expired. Try again.")
		}
		raw, _ := url.QueryUnescape(ck.Value)
		plain, err := m.unseal(raw)
		parts := strings.Split(plain, "|")
		if err != nil || len(parts) != 3 || !constEq(parts[0], c.query("state")) {
			return fail("The sign-in attempt could not be matched. Try again.")
		}
		if e := c.query("error"); e != "" {
			return fail("The identity provider refused the sign-in (" + truncate(e, 60) + ").")
		}
		p, err := m.oidcDiscover(rctx, st.OIDC.Issuer)
		if err != nil {
			return fail(err.Error())
		}
		secret, _ := m.unseal(st.OIDC.ClientSecret)
		form := url.Values{"grant_type": {"authorization_code"}, "code": {c.query("code")}, "redirect_uri": {m.oidcRedirectURL(c.r, st)},
			"client_id": {st.OIDC.ClientID}, "code_verifier": {parts[2]}}
		if secret != "" {
			form.Set("client_secret", secret)
		}
		req, _ := http.NewRequestWithContext(rctx, "POST", p.TokenURL, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := oidcHTTP.Do(req)
		if err != nil {
			return fail("The identity provider cannot be reached.")
		}
		defer resp.Body.Close()
		var tok struct {
			IDToken string `json:"id_token"`
		}
		if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&tok) != nil || tok.IDToken == "" {
			return fail("The identity provider did not confirm the sign-in.")
		}
		claims, err := p.verifyIDToken(tok.IDToken, st.OIDC.ClientID, parts[1])
		if err != nil {
			return fail(err.Error())
		}
		subject := strings.TrimRight(claims.Iss, "/") + "|" + claims.Sub
		verified := claims.EmailVerified == true || claims.EmailVerified == "true"
		email := emailKey(claims.Email)
		var uid string
		err = m.db.QueryRowContext(rctx, "SELECT id FROM users WHERE oidc_subject = ?", subject).Scan(&uid)
		if err != nil && email != "" && verified {
			// First sign-in of an account that an administrator created with this email address.
			found, err := m.unlinkedByEmail(rctx, email)
			if err != nil {
				m.log.Error("single sign-on could not read the users", "error", err.Error())
				return fail("The sign-in could not be finished. Try again.")
			}
			if len(found) > 1 {
				// Nobody can tell whose account this is.
				m.auditRaw(rctx, email, "", c.ip, "auth.login", "user", "", email, "denied", "Several accounts have the email address of this single sign-on user")
				return fail("More than one Wabby account has your email address. Ask an administrator to correct it.")
			}
			if len(found) == 1 {
				u := found[0]
				res, err := m.db.ExecContext(rctx, "UPDATE users SET oidc_subject = ?, updated_at = ? WHERE id = ? AND oidc_subject = ''", subject, now(), u.ID)
				if err != nil {
					m.log.Error("single sign-on could not link the account", "error", err.Error())
					return fail("The sign-in could not be finished. Try again.")
				}
				if n, _ := res.RowsAffected(); n != 1 {
					return fail("The sign-in could not be finished. Try again.")
				}
				uid = u.ID
				m.auditRaw(rctx, u.Username, uid, c.ip, "user.sso", "user", uid, u.Username, "ok", "Linked to single sign-on by the email address "+email)
			}
		}
		if uid == "" {
			role := st.OIDC.DefaultRole
			for _, a := range st.OIDC.AdminEmails {
				if verified && email != "" && emailKey(a) == email {
					role = roleAdmin
				}
			}
			if role == "" {
				m.auditRaw(rctx, email, "", c.ip, "auth.login", "user", "", email, "denied", "Single sign-on user has no Wabby account")
				return fail("You have no Wabby account. Ask an administrator to create one with your email address.")
			}
			username := claims.Username
			if !validUsername(username) {
				username = email
			}
			if !validUsername(username) {
				username = "sso-" + randomToken(4)
			}
			uid = newID()
			t := now()
			first, last, full, nerr := personName(claims.GivenName, claims.FamilyName, claims.Name)
			if nerr != nil {
				first, last, full = "", "", ""
			}
			const ins = `INSERT INTO users (id, username, name, first_name, last_name, email, password_hash, role, oidc_subject, created_at, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, '', ?, ?, ?, ?)`
			_, err := m.db.ExecContext(rctx, ins, uid, username, full, first, last, email, role, subject, t, t)
			if isUnique(err) {
				_, err = m.db.ExecContext(rctx, ins, uid, username+"-"+randomToken(2), full, first, last, email, role, subject, t, t)
			}
			if err != nil {
				return fail("The account could not be created.")
			}
			m.auditRaw(rctx, username, uid, c.ip, "user.create", "user", uid, username, "ok", "Account created at first single sign-on with role "+role)
		}
		u, err := m.userByID(rctx, uid)
		if err != nil || u.Disabled {
			return fail("This account is disabled.")
		}
		s, err := m.newSession(rctx, c.w, c.r, u, false, "sso")
		var ae *apiError
		if errors.As(err, &ae) {
			return fail(ae.Message)
		}
		if err != nil {
			return fail("The session could not be created.")
		}
		m.loginDone(rctx, c.r, s, u, c.ip, "single sign-on")
		http.SetCookie(c.w, &http.Cookie{Name: door.SignInCookie, Value: "", Path: "/api/v1/auth/oidc", MaxAge: -1})
		http.Redirect(c.w, c.r, "/", http.StatusFound)
		return nil
	})
}

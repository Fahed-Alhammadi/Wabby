package manager

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// fakeIdP is a small OpenID Connect provider: discovery, keys, and a token endpoint that
// checks the PKCE verifier and the client secret.
type fakeIdP struct {
	srv       *httptest.Server
	key       *rsa.PrivateKey
	signWith  *rsa.PrivateKey
	challenge string
	nonce     string
	claims    map[string]any
	tokenHits int
}

func newFakeIdP(t *testing.T) *fakeIdP {
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	p := &fakeIdP{key: key, signWith: key}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(map[string]string{"issuer": p.srv.URL, "authorization_endpoint": p.srv.URL + "/auth",
			"token_endpoint": p.srv.URL + "/token", "jwks_uri": p.srv.URL + "/keys"})
	})
	mux.HandleFunc("/keys", func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{"kty": "RSA", "kid": "k1", "alg": "RS256", "use": "sig",
			"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()), "e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes())}}})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		p.tokenHits++
		r.ParseForm()
		sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		if base64.RawURLEncoding.EncodeToString(sum[:]) != p.challenge || r.Form.Get("client_secret") != "idp-secret" || r.Form.Get("code") != "the-code" {
			http.Error(w, "bad request", 400)
			return
		}
		claims := map[string]any{"iss": p.srv.URL, "aud": "wabby", "exp": time.Now().Add(time.Minute).Unix(), "nonce": p.nonce}
		for k, v := range p.claims {
			claims[k] = v
		}
		head := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","kid":"k1"}`))
		body, _ := json.Marshal(claims)
		signed := head + "." + base64.RawURLEncoding.EncodeToString(body)
		h := sha256.Sum256([]byte(signed))
		sig, _ := rsa.SignPKCS1v15(rand.Reader, p.signWith, crypto.SHA256, h[:])
		json.NewEncoder(w).Encode(map[string]string{"id_token": signed + "." + base64.RawURLEncoding.EncodeToString(sig)})
	})
	p.srv = httptest.NewServer(mux)
	t.Cleanup(p.srv.Close)
	return p
}

// signIn walks the browser's part of the flow and returns where the console sends the user.
func (p *fakeIdP) signIn(r *rig) string {
	r.t.Helper()
	code, _, hdr := r.do("GET", "/auth/oidc/start", nil)
	if code != 302 {
		r.t.Fatalf("start: %d", code)
	}
	u, _ := url.Parse(hdr.Get("Location"))
	q := u.Query()
	if !strings.HasPrefix(hdr.Get("Location"), p.srv.URL+"/auth?") || q.Get("code_challenge_method") != "S256" || q.Get("client_id") != "wabby" ||
		q.Get("redirect_uri") != r.base+"/api/v1/auth/oidc/callback" {
		r.t.Fatalf("authorization request: %s", hdr.Get("Location"))
	}
	p.challenge, p.nonce = q.Get("code_challenge"), q.Get("nonce")
	code, _, hdr = r.do("GET", "/auth/oidc/callback?code=the-code&state="+q.Get("state"), nil)
	if code != 302 {
		r.t.Fatalf("callback: %d", code)
	}
	return hdr.Get("Location")
}

func TestSingleSignOn(t *testing.T) {
	r := newRig(t)
	idp := newFakeIdP(t)
	r.login()
	// Off by default.
	if code, _, _ := r.do("GET", "/auth/oidc/start", nil); code != 404 {
		t.Fatalf("single sign-on is on without being configured: %d", code)
	}
	r.call("PUT", "/settings", map[string]any{"oidc": map[string]any{"enabled": true, "issuer": idp.srv.URL, "clientId": "wabby", "clientSecret": "idp-secret",
		"defaultRole": "", "adminEmails": []string{"boss@example.com"}}}, nil)
	r.call("POST", "/users", map[string]any{"username": "olivia", "role": "operator", "email": "Olivia@Example.com", "password": "operator password 1"}, nil)
	_, raw, _ := r.do("GET", "/settings", nil)
	if strings.Contains(string(raw), "idp-secret") {
		t.Errorf("settings leak the client secret")
	}
	r.call("POST", "/auth/logout", nil, nil)
	r.csrf = ""
	var st map[string]any
	r.call("GET", "/system/state", nil, &st)
	if st["oidc"] == nil {
		t.Errorf("the sign-in page is not told about single sign-on: %v", st)
	}

	// A stranger is turned away and no account appears.
	idp.claims = map[string]any{"sub": "u-stranger", "email": "stranger@example.com", "email_verified": true}
	if loc := idp.signIn(r); !strings.Contains(loc, "/login?error=") || !strings.Contains(loc, "no+Wabby+account") {
		t.Errorf("stranger: %s", loc)
	}
	r.fail(401, "GET", "/auth/me", nil)

	// An unverified address does not link to an existing account.
	idp.claims = map[string]any{"sub": "u-olivia", "email": "olivia@example.com", "email_verified": false}
	if loc := idp.signIn(r); !strings.Contains(loc, "error=") {
		t.Errorf("unverified email signed in: %s", loc)
	}
	// Verified: linked to the account the administrator created, with that account's role.
	idp.claims["email_verified"] = true
	if loc := idp.signIn(r); loc != "/" {
		t.Fatalf("existing user: %s", loc)
	}
	var me struct {
		CSRF string
		User User
	}
	r.call("GET", "/auth/me", nil, &me)
	if me.User.Username != "olivia" || me.User.Role != roleOperator || me.CSRF == "" {
		t.Errorf("signed in as %+v", me.User)
	}
	// Later sign-ins go by the provider's subject, even when the address changes.
	r.do("POST", "/auth/logout", nil, "X-CSRF-Token", me.CSRF)
	idp.claims["email"] = "new-address@example.com"
	if loc := idp.signIn(r); loc != "/" {
		t.Fatalf("second sign-in: %s", loc)
	}
	r.call("GET", "/auth/me", nil, &me)
	if me.User.Username != "olivia" {
		t.Errorf("second sign-in is %+v", me.User)
	}
	r.do("POST", "/auth/logout", nil, "X-CSRF-Token", me.CSRF)

	// A listed administrator address gets an account on first sign-in.
	idp.claims = map[string]any{"sub": "u-boss", "email": "boss@example.com", "email_verified": true, "preferred_username": "boss", "name": "The Boss"}
	if loc := idp.signIn(r); loc != "/" {
		t.Fatalf("admin by email: %s", loc)
	}
	r.call("GET", "/auth/me", nil, &me)
	if me.User.Username != "boss" || me.User.Role != roleAdmin {
		t.Errorf("admin by email is %+v", me.User)
	}
	r.do("POST", "/auth/logout", nil, "X-CSRF-Token", me.CSRF)

	// Forged or mismatched tokens are refused.
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	idp.signWith = other
	if loc := idp.signIn(r); !strings.Contains(loc, "error=") {
		t.Errorf("token signed with a foreign key was accepted: %s", loc)
	}
	idp.signWith = idp.key
	for name, claims := range map[string]map[string]any{
		"wrong audience": {"sub": "u-boss", "aud": "another-app"},
		"expired":        {"sub": "u-boss", "exp": time.Now().Add(-time.Hour).Unix()},
		"wrong issuer":   {"sub": "u-boss", "iss": "https://evil.example"},
		"wrong nonce":    {"sub": "u-boss", "nonce": "replayed"},
	} {
		idp.claims = claims
		if loc := idp.signIn(r); !strings.Contains(loc, "error=") {
			t.Errorf("%s was accepted: %s", name, loc)
		}
	}
	// A callback with a state that does not match the browser's cookie never reaches the provider.
	hits := idp.tokenHits
	r.do("GET", "/auth/oidc/start", nil)
	if _, _, hdr := r.do("GET", "/auth/oidc/callback?code=the-code&state=guessed", nil); !strings.Contains(hdr.Get("Location"), "error=") || idp.tokenHits != hits {
		t.Errorf("mismatched state: %s", hdr.Get("Location"))
	}
	r.fail(401, "GET", "/auth/me", nil)
}

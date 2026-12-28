package manager

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"testing"
	"time"

	"github.com/fxamacker/cbor/v2"
)

// softPasskey is an authenticator in software: one ES256 key that answers the way a phone or a
// security key would. It lets the tests run the real registration and sign-in checks.
type softPasskey struct {
	t      *testing.T
	key    *ecdsa.PrivateKey
	id     []byte
	origin string
	rpID   string
	user   []byte
	count  uint32
	noUV   bool
}

func newSoftPasskey(t *testing.T, origin string) *softPasskey {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id := make([]byte, 32)
	rand.Read(id)
	return &softPasskey{t: t, key: key, id: id, origin: origin}
}

var b64u = base64.RawURLEncoding

func (p *softPasskey) clientData(kind, challenge string) []byte {
	out, _ := json.Marshal(map[string]any{"type": kind, "challenge": challenge, "origin": p.origin, "crossOrigin": false})
	return out
}

func (p *softPasskey) authData(attested bool) []byte {
	h := sha256.Sum256([]byte(p.rpID))
	flags := byte(0x01) // user present
	if !p.noUV {
		flags |= 0x04 // user verified
	}
	if attested {
		flags |= 0x40
	}
	out := append(h[:], flags)
	out = binary.BigEndian.AppendUint32(out, p.count)
	if attested {
		out = append(out, make([]byte, 16)...) // AAGUID
		out = binary.BigEndian.AppendUint16(out, uint16(len(p.id)))
		out = append(out, p.id...)
		pub := p.key.PublicKey
		cose, err := cbor.Marshal(map[int]any{1: 2, 3: -7, -1: 1, -2: pub.X.FillBytes(make([]byte, 32)), -3: pub.Y.FillBytes(make([]byte, 32))})
		if err != nil {
			p.t.Fatal(err)
		}
		out = append(out, cose...)
	}
	return out
}

// create answers the options of a registration.
func (p *softPasskey) create(options json.RawMessage) map[string]any {
	var o struct {
		Challenge string
		RP        struct{ ID string }
		User      struct{ ID string }
	}
	if err := json.Unmarshal(options, &o); err != nil {
		p.t.Fatal(err)
	}
	p.rpID = o.RP.ID
	p.user, _ = b64u.DecodeString(o.User.ID)
	att, err := cbor.Marshal(map[string]any{"fmt": "none", "attStmt": map[string]any{}, "authData": p.authData(true)})
	if err != nil {
		p.t.Fatal(err)
	}
	return map[string]any{"id": b64u.EncodeToString(p.id), "rawId": b64u.EncodeToString(p.id), "type": "public-key",
		"response": map[string]any{"clientDataJSON": b64u.EncodeToString(p.clientData("webauthn.create", o.Challenge)), "attestationObject": b64u.EncodeToString(att)}}
}

// get answers the options of a sign-in.
func (p *softPasskey) get(options json.RawMessage) map[string]any {
	var o struct{ Challenge string }
	if err := json.Unmarshal(options, &o); err != nil {
		p.t.Fatal(err)
	}
	p.count++
	cd, ad := p.clientData("webauthn.get", o.Challenge), p.authData(false)
	sum := sha256.Sum256(cd)
	digest := sha256.Sum256(append(append([]byte{}, ad...), sum[:]...))
	sig, err := ecdsa.SignASN1(rand.Reader, p.key, digest[:])
	if err != nil {
		p.t.Fatal(err)
	}
	return map[string]any{"id": b64u.EncodeToString(p.id), "rawId": b64u.EncodeToString(p.id), "type": "public-key",
		"response": map[string]any{"clientDataJSON": b64u.EncodeToString(cd), "authenticatorData": b64u.EncodeToString(ad),
			"signature": b64u.EncodeToString(sig), "userHandle": b64u.EncodeToString(p.user)}}
}

type passkeyOptions struct {
	State     string
	PublicKey json.RawMessage
}

// browser sends a call the way a page of the console does: with the Origin header.
func (r *rig) browser(want int, method, path string, body, out any) string {
	r.t.Helper()
	code, raw, _ := r.do(method, path, body, "Origin", r.base)
	if code != want {
		r.t.Fatalf("%s %s: got %d, want %d: %s", method, path, code, want, raw)
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			r.t.Fatalf("%s %s: %v in %s", method, path, err, raw)
		}
	}
	return string(raw)
}

// signedOut forgets the session, like another browser.
func (r *rig) signedOut() {
	jar, _ := cookiejar.New(nil)
	r.client.Jar = jar
	r.csrf = ""
}

func (r *rig) addPasskey(name string) *softPasskey {
	r.t.Helper()
	var o passkeyOptions
	r.browser(200, "POST", "/auth/passkeys/options", map[string]string{"password": testPassword}, &o)
	p := newSoftPasskey(r.t, r.base)
	r.browser(200, "POST", "/auth/passkeys", map[string]any{"state": o.State, "name": name, "credential": p.create(o.PublicKey)}, nil)
	return p
}

// passkeySignIn runs a whole sign-in and returns the status of the last step.
func (r *rig) passkeySignIn(p *softPasskey) (int, string) {
	r.t.Helper()
	var o passkeyOptions
	r.browser(200, "POST", "/auth/passkey/options", map[string]any{}, &o)
	code, raw, _ := r.do("POST", "/auth/passkey", map[string]any{"state": o.State, "credential": p.get(o.PublicKey)}, "Origin", r.base)
	var out struct{ CSRF string }
	json.Unmarshal(raw, &out)
	r.csrf = out.CSRF
	return code, string(raw)
}

func localRig(t *testing.T) *rig {
	r := newRig(t)
	// A passkey needs a name: browsers refuse them for an IP address, and so does the console.
	r.base = strings.Replace(r.base, "127.0.0.1", "localhost", 1)
	return r
}

func TestPasskeySignIn(t *testing.T) {
	r := localRig(t)
	var state struct{ Passkeys bool }
	r.call("GET", "/system/state", nil, &state)
	if state.Passkeys {
		t.Error("the sign-in page offers passkeys before one exists")
	}
	r.login()
	if msg := r.browser(422, "POST", "/auth/passkeys/options", map[string]string{"password": "not the password"}, nil); !contains(msg, "not correct") {
		t.Errorf("wrong password: %s", msg)
	}
	p := r.addPasskey("  Laptop   fingerprint ")
	var list []Passkey
	r.call("GET", "/auth/passkeys", nil, &list)
	if len(list) != 1 || list[0].Name != "Laptop fingerprint" || list[0].RPID != "localhost" || list[0].LastUsedAt != "" {
		t.Fatalf("list after adding: %+v", list)
	}
	r.call("GET", "/system/state", nil, &state)
	if !state.Passkeys {
		t.Error("the sign-in page does not offer passkeys although one exists")
	}

	r.signedOut()
	if code, _, _ := r.do("GET", "/auth/me", nil); code != 401 {
		t.Fatalf("signed out, but /auth/me says %d", code)
	}
	if code, raw := r.passkeySignIn(p); code != 200 {
		t.Fatalf("sign-in with the passkey: %d %s", code, raw)
	}
	var me struct{ User User }
	r.call("GET", "/auth/me", nil, &me)
	if me.User.Username != testAdmin {
		t.Errorf("signed in as %q", me.User.Username)
	}
	r.call("GET", "/auth/passkeys", nil, &list)
	if list[0].LastUsedAt == "" {
		t.Error("the passkey does not show when it was last used")
	}
	// The session is a full one: a write with its CSRF token works.
	r.browser(204, "PUT", "/auth/passkeys/"+list[0].ID, map[string]string{"name": "Phone"}, nil)
	r.browser(204, "DELETE", "/auth/passkeys/"+list[0].ID, nil, nil)
	r.signedOut()
	if code, _ := r.passkeySignIn(p); code != 401 {
		t.Errorf("a removed passkey still signs in: %d", code)
	}
}

func TestPasskeyRefused(t *testing.T) {
	r := localRig(t)
	r.login()
	p := r.addPasskey("Key")
	r.signedOut()

	// The same answer twice: the challenge is used up.
	var o passkeyOptions
	r.browser(200, "POST", "/auth/passkey/options", map[string]any{}, &o)
	answer := map[string]any{"state": o.State, "credential": p.get(o.PublicKey)}
	r.browser(200, "POST", "/auth/passkey", answer, nil)
	r.signedOut()
	r.browser(401, "POST", "/auth/passkey", answer, nil)

	// An answer made for another website.
	evil := *p
	evil.origin = "https://wabby.example.net"
	if code, _ := r.passkeySignIn(&evil); code != 401 {
		t.Errorf("an answer from another origin was accepted: %d", code)
	}
	// Signed with another key.
	other := newSoftPasskey(t, r.base)
	forged := *p
	forged.key = other.key
	if code, _ := r.passkeySignIn(&forged); code != 401 {
		t.Errorf("a forged signature was accepted: %d", code)
	}
	// Without fingerprint, face or PIN.
	weak := *p
	weak.noUV = true
	if code, _ := r.passkeySignIn(&weak); code != 401 {
		t.Errorf("a passkey without user verification was accepted: %d", code)
	}
	// A passkey nobody registered.
	stranger := newSoftPasskey(t, r.base)
	stranger.rpID, stranger.user = "localhost", p.user
	if code, _ := r.passkeySignIn(stranger); code != 401 {
		t.Errorf("an unknown passkey was accepted: %d", code)
	}
	// A counter that goes backwards can mean a copy.
	p.count = 40
	if code, raw := r.passkeySignIn(p); code != 200 {
		t.Fatalf("sign-in: %d %s", code, raw)
	}
	r.signedOut()
	p.count = 7
	if code, _ := r.passkeySignIn(p); code != 401 {
		t.Errorf("a passkey with a lower counter was accepted: %d", code)
	}
}

func TestPasskeyRules(t *testing.T) {
	r := newRig(t)
	// By IP address there are no passkeys, and the answer says why.
	if code, raw, _ := r.do("POST", "/auth/passkey/options", map[string]any{}, "Origin", r.base); code != 400 || !contains(string(raw), "IP address") {
		t.Errorf("by IP address: %d %s", code, raw)
	}
	// Without the Origin of a browser page, or from another site, nothing starts.
	if code, _, _ := r.do("POST", "/auth/passkey/options", map[string]any{}); code != 403 {
		t.Errorf("without Origin: %d", code)
	}
	if code, _, _ := r.do("POST", "/auth/passkey/options", map[string]any{}, "Origin", "https://evil.example"); code != 403 {
		t.Errorf("foreign Origin: %d", code)
	}
	// Plain HTTP by a name that is not this machine.
	req, _ := http.NewRequest("POST", r.base+"/api/v1/auth/passkey/options", strings.NewReader("{}"))
	req.Host = "wabby.example.net:8090"
	req.Header.Set("Origin", "http://wabby.example.net:8090")
	resp, err := r.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 400 {
		t.Errorf("plain HTTP by name: %d", resp.StatusCode)
	}

	r.base = strings.Replace(r.base, "127.0.0.1", "localhost", 1)
	r.login()
	p := r.addPasskey("Key")

	// An API token cannot add a passkey to its owner.
	var tok struct{ Token string }
	r.call("POST", "/tokens", map[string]any{"name": "ci", "role": "admin"}, &tok)
	if tok.Token == "" {
		t.Fatal("no token")
	}
	if code, _, _ := r.do("POST", "/auth/passkeys/options", map[string]string{"password": testPassword}, "Authorization", "Bearer "+tok.Token, "Origin", r.base); code != 403 {
		t.Errorf("token adds a passkey: %d", code)
	}

	// With two-factor sign-in on, the passkey alone is enough: it was verified on the device.
	var setup struct{ Secret string }
	r.browser(200, "POST", "/auth/totp/setup", map[string]string{"password": testPassword}, &setup)
	r.browser(200, "POST", "/auth/totp/enable", map[string]string{"code": totpCode(setup.Secret, time.Now())}, nil)
	r.signedOut()
	if code, raw := r.passkeySignIn(p); code != 200 || contains(raw, "mfaRequired") {
		t.Fatalf("passkey with two-factor on: %d %s", code, raw)
	}
	if code, _, _ := r.do("GET", "/auth/sessions", nil); code != 200 {
		t.Errorf("the session after a passkey sign-in is not complete: %d", code)
	}

	// The password reset from the command line removes the passkeys too.
	if err := r.m.ResetPassword(context.Background(), testAdmin, "another long password 1"); err != nil {
		t.Fatal(err)
	}
	r.signedOut()
	if code, _ := r.passkeySignIn(p); code != 401 {
		t.Errorf("the passkey survived a password reset: %d", code)
	}
}

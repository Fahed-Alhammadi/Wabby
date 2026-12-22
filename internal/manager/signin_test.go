package manager

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// person is a visitor with a browser: it keeps cookies per host and goes to the engine over HTTPS.
type person struct {
	t    *testing.T
	c    *http.Client
	csrf string
}

func (r *rig) person() *person {
	return &person{t: r.t, c: &http.Client{Jar: newJar(), Timeout: 30 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "tcp", r.eng.Addr("https"))
		}, TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}}
}

// open goes to a page as a browser does, redirects included, and returns where it ended.
func (p *person) open(u string) (string, int, string) {
	p.t.Helper()
	req, _ := http.NewRequest("GET", u, nil)
	req.Header.Set("Accept", "text/html")
	req.Header.Set("Sec-Fetch-Mode", "navigate")
	req.Header.Set("Sec-Fetch-Dest", "document")
	resp, err := p.c.Do(req)
	if err != nil {
		p.t.Fatalf("%s: %v", u, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.Request.URL.String(), resp.StatusCode, string(b)
}

// api calls the sign-in page.
func (p *person) api(method, path string, body any, hdr ...string) (int, map[string]any) {
	p.t.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest(method, "https://login.test"+path, bytes.NewReader(b))
	req.Header.Set("Origin", "https://login.test")
	req.Header.Set("X-CSRF-Token", p.csrf)
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	resp, err := p.c.Do(req)
	if err != nil {
		p.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	out := map[string]any{}
	json.Unmarshal(raw, &out)
	if s, ok := out["csrf"].(string); ok {
		p.csrf = s
	}
	return resp.StatusCode, out
}

func (p *person) must(method, path string, body any) map[string]any {
	p.t.Helper()
	code, out := p.api(method, path, body)
	if code != 200 {
		p.t.Fatalf("%s %s: %d %v", method, path, code, out)
	}
	return out
}

func errText(out map[string]any) string {
	e, _ := out["error"].(map[string]any)
	s, _ := e["message"].(string)
	return s
}

// goOn does what the page does after a sign-in: continue to the website that was asked for.
func (p *person) goOn(at string) (string, int, string) {
	p.t.Helper()
	u, _ := url.Parse(at)
	q := u.Query()
	out := p.must("POST", "/s/continue", map[string]string{"to": q.Get("to"), "path": q.Get("path"), "try": q.Get("try")})
	return p.open(out["url"].(string))
}

const visitorPassword = "a good long password"

type signInTest struct {
	*rig
	family, admins string // groups
	site           map[string]any
}

// signInRig has a sign-in page at login.test and an app at app.test: Family may open it, and
// /admin only Admins. The administrator is signed in to the console.
func signInRig(t *testing.T) *signInTest {
	r := newRig(t)
	r.login()
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		io.WriteString(w, "app sees "+q.Header.Get("Remote-User")+" "+q.Header.Get("Remote-Groups")+" cookies="+q.Header.Get("Cookie")+" at "+q.URL.RequestURI())
	}))
	t.Cleanup(app.Close)
	s := &signInTest{rig: r}
	group := func(name string) string {
		var g VisitorGroup
		r.call("POST", "/visitor-groups", map[string]string{"name": name}, &g)
		return g.ID
	}
	s.family, s.admins = group("Family"), group("Admins")
	r.create("sites", map[string]any{"name": "Sign in", "enabled": true, "type": "signin", "domains": []string{"login.test"}, "accessLog": true,
		"profileId": "balanced", "certMode": "internal", "tls": map[string]any{"enabled": true, "redirectHttp": true}, "own": map[string]any{"https": true},
		"routes": []map[string]any{{"match": map[string]any{"path": "/", "pathType": "prefix"}, "action": map[string]any{"type": "signin", "signIn": map[string]any{}}}}})
	policy := func(name, group string) string {
		return r.create("access-policies", map[string]any{"name": name, "type": "signin", "signIn": map[string]any{"groups": []string{group}, "openPaths": []string{"/api"}}})
	}
	fam, adm := policy("Family", s.family), policy("Admins", s.admins)
	pool := r.create("pools", poolFor("app", app.URL))
	s.site = proxySite("App", "app.test", pool)
	s.site["certMode"], s.site["tls"], s.site["accessPolicyId"] = "internal", map[string]any{"enabled": true}, fam
	routes := s.site["routes"].([]map[string]any)
	s.site["routes"] = append(routes, map[string]any{"accessPolicyId": adm, "match": map[string]any{"path": "/admin", "pathType": "prefix"}, "action": routes[0]["action"]})
	r.create("sites", s.site)
	r.publish()
	waitFor(t, "certificates", func() bool {
		for _, h := range []string{"login.test", "app.test"} {
			c, err := tls.Dial("tcp", r.eng.Addr("https"), &tls.Config{ServerName: h, InsecureSkipVerify: true})
			if err != nil {
				return false
			}
			c.Close()
		}
		return true
	})
	return s
}

// add makes a visitor and returns the id and the token of the link.
func (s *signInTest) add(name string, groups ...string) (id, token string) {
	s.t.Helper()
	var out struct {
		Visitor Visitor
		Link    string
	}
	s.call("POST", "/visitors", map[string]any{"username": name, "name": strings.ToUpper(name), "groups": groups}, &out)
	head, token, _ := strings.Cut(out.Link, "#")
	if head != "https://login.test/invite" || len(token) != 64 {
		s.t.Fatalf("link: %q", out.Link)
	}
	return out.Visitor.ID, token
}

// joined is a visitor who has set a password with the link and is signed in.
func (s *signInTest) joined(name string, groups ...string) (string, *person) {
	s.t.Helper()
	id, token := s.add(name, groups...)
	p := s.person()
	p.must("POST", "/s/invite/accept", map[string]string{"token": token, "password": visitorPassword})
	return id, p
}

func (p *person) password(name, pw string) (int, map[string]any) {
	return p.api("POST", "/s/password", map[string]string{"username": name, "password": pw})
}

func TestVisitorTheWholeWay(t *testing.T) {
	s := signInRig(t)
	s.joined("jane", s.family)

	p := s.person()
	at, _, _ := p.open("https://app.test/series/7?tab=a%20b")
	if !strings.HasPrefix(at, "https://login.test/?") {
		t.Fatalf("sent to %s", at)
	}
	if st := p.must("GET", "/s/state?app=app.test", nil); st["app"].(map[string]any)["name"] != "App" || st["me"] != nil {
		t.Errorf("state: %v", st)
	}
	if code, out := p.password("Jane", visitorPassword); code != 200 || out["next"] != "done" {
		t.Fatalf("%d %v", code, out)
	}
	at, code, body := p.goOn(at)
	if at != "https://app.test/series/7?tab=a%20b" || code != 200 || body != "app sees jane Family cookies= at /series/7?tab=a%20b" {
		t.Fatalf("%s %d %s", at, code, body)
	}
	// Signed in at the sign-in page: another visit passes through without a question.
	p.c.Jar.SetCookies(&url.URL{Scheme: "https", Host: "app.test"}, []*http.Cookie{{Name: "__Host-wabby-in", Value: "gone", Path: "/", Secure: true}})
	if at, code, _ := p.open("https://app.test/x"); at != "https://app.test/x" || code != 200 {
		t.Errorf("second time: %s %d", at, code)
	}
	// Not for jane: the sign-in page says so, and does not send her round in circles.
	if at, _, _ := p.open("https://app.test/admin"); at != "https://login.test/?no=app.test" {
		t.Errorf("/admin: %s", at)
	}
	me := p.must("GET", "/s/me", nil)
	if apps := me["apps"].([]any); len(apps) != 1 || apps[0].(map[string]any)["url"] != "https://app.test/" {
		t.Errorf("apps: %v", me["apps"])
	}
}

// The public address of the sign-in page must have no way to the console.
func TestSignInAddressDoesNotReachTheConsole(t *testing.T) {
	s := signInRig(t)
	_, p := s.joined("jane", s.family)
	for _, path := range []string{"/api/v1/auth/login", "/api/v1/system/state", "/api/v1/sites", "/api/healthz", "/api/v1/openapi.json", "/s/../api/v1/sites", "/s/visitors", "/index.html"} {
		req, _ := http.NewRequest("GET", "https://login.test"+path, nil)
		resp, err := p.c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode == 200 || strings.Contains(string(b), "oidc") {
			t.Errorf("%s: %d %.80s", path, resp.StatusCode, b)
		}
	}
	// A console user is nobody here, and a visitor is nobody there.
	if code, _ := p.password(testAdmin, testPassword); code != 401 {
		t.Errorf("console password at the sign-in page: %d", code)
	}
	if code, _, _ := s.do("POST", "/auth/login", map[string]string{"username": "jane", "password": visitorPassword}); code != 401 {
		t.Errorf("visitor password at the console: %d", code)
	}
}

func TestInvitationWorksOnce(t *testing.T) {
	s := signInRig(t)
	id, token := s.add("jane", s.family)
	p := s.person()
	if out := p.must("POST", "/s/invite", map[string]string{"token": token}); out["username"] != "jane" || out["again"] != false {
		t.Errorf("%v", out)
	}
	if code, out := p.api("POST", "/s/invite/accept", map[string]string{"token": token, "password": "short"}); code != 422 {
		t.Errorf("short password: %d %v", code, out)
	}
	p.must("POST", "/s/invite/accept", map[string]string{"token": token, "password": visitorPassword})
	if code, out := s.person().api("POST", "/s/invite/accept", map[string]string{"token": token, "password": visitorPassword}); code != 410 {
		t.Errorf("a second time: %d %v", code, out)
	}
	if code, _ := s.person().api("POST", "/s/invite", map[string]string{"token": strings.Repeat("a", 64)}); code != 410 {
		t.Error("a made-up link")
	}

	// A new link: the old password works until it is used, then it and the sessions are gone.
	var out struct{ Link string }
	s.call("POST", "/visitors/"+id+"/invite", map[string]any{}, &out)
	_, token, _ = strings.Cut(out.Link, "#")
	if code, _ := s.person().password("jane", visitorPassword); code != 200 {
		t.Errorf("before the new link is used: %d", code)
	}
	s.person().must("POST", "/s/invite/accept", map[string]string{"token": token, "password": "another good password"})
	if code, _ := s.person().password("jane", visitorPassword); code != 401 {
		t.Errorf("the old password: %d", code)
	}
	if code, _ := p.api("GET", "/s/me", nil); code != 401 {
		t.Errorf("the old session: %d", code)
	}

	// Too old.
	s.call("POST", "/visitors/"+id+"/invite", map[string]any{}, &out)
	_, token, _ = strings.Cut(out.Link, "#")
	s.m.db.Exec("UPDATE visitor_invites SET expires_at = ?", time.Now().Add(-time.Minute).UTC().Format(time.RFC3339Nano))
	if code, _ := s.person().api("POST", "/s/invite", map[string]string{"token": token}); code != 410 {
		t.Error("a link that is too old")
	}
}

func TestVisitorCodes(t *testing.T) {
	s := signInRig(t)
	s.call("PUT", "/signin-page", map[string]any{"requireSecondFactor": true}, nil)
	_, token := s.add("jane", s.family)
	p := s.person()
	if code, _ := p.api("POST", "/s/invite/accept", map[string]string{"token": token, "password": visitorPassword}); code != 422 {
		t.Fatalf("without the codes that are required: %d", code)
	}
	secret := p.must("POST", "/s/invite/codes", map[string]string{"token": token})["secret"].(string)
	out := p.must("POST", "/s/invite/accept", map[string]string{"token": token, "password": visitorPassword, "code": totpCode(secret, time.Now())})
	recovery := out["recoveryCodes"].([]any)
	if len(recovery) != 10 {
		t.Fatalf("recovery codes: %v", out)
	}

	q := s.person()
	at, _, _ := q.open("https://app.test/")
	if _, out := q.password("jane", visitorPassword); out["next"] != "code" {
		t.Fatalf("%v", out)
	}
	// The password alone opens nothing.
	if code, _ := q.api("GET", "/s/me", nil); code != 401 {
		t.Errorf("half signed in: %d", code)
	}
	if st := q.must("GET", "/s/state", nil); st["me"] != nil || st["needsCode"] != true {
		t.Errorf("state half signed in: %v", st)
	}
	if at, _, _ := q.open("https://app.test/"); !strings.HasPrefix(at, "https://login.test/") {
		t.Errorf("half signed in, and in at %s", at)
	}
	if code, _ := q.api("POST", "/s/code", map[string]string{"code": "000000"}); code != 401 {
		t.Errorf("wrong code: %d", code)
	}
	q.must("POST", "/s/code", map[string]string{"code": recovery[0].(string)})
	if _, code, _ := q.goOn(at); code != 200 {
		t.Errorf("with a recovery code: %d", code)
	}
	w := s.person()
	w.password("jane", visitorPassword)
	if code, _ := w.api("POST", "/s/code", map[string]string{"code": recovery[0].(string)}); code != 401 {
		t.Errorf("the same recovery code again: %d", code)
	}
	if code, _ := q.api("POST", "/s/me/codes/off", map[string]string{"password": visitorPassword}); code != 409 {
		t.Errorf("codes off while they are required: %d", code)
	}
}

func TestSecondFactorRequiredLater(t *testing.T) {
	s := signInRig(t)
	id, p := s.joined("jane", s.family)
	s.call("PUT", "/signin-page", map[string]any{"requireSecondFactor": true}, nil)
	var page struct{ WithoutSecondFactor []string }
	if s.call("GET", "/signin-page", nil, &page); !slices.Equal(page.WithoutSecondFactor, []string{id}) {
		t.Errorf("the list of people without one: %v", page)
	}
	if me := p.must("GET", "/s/me", nil); me["needsSecondFactor"] != true {
		t.Error("signed-in people are not asked")
	}
	if code, out := s.person().password("jane", visitorPassword); code != 403 || !strings.Contains(errText(out), "new link") {
		t.Errorf("a password alone: %d %v", code, out)
	}
	secret := p.must("POST", "/s/me/codes/setup", map[string]string{"password": visitorPassword})["secret"].(string)
	p.must("POST", "/s/me/codes", map[string]string{"code": totpCode(secret, time.Now())})
	if _, out := s.person().password("jane", visitorPassword); out["next"] != "code" {
		t.Errorf("after setting codes up: %v", out)
	}
}

func TestVisitorPasskey(t *testing.T) {
	s := signInRig(t)
	_, token := s.add("jane", s.family)
	p := s.person()
	key := newSoftPasskey(t, "https://login.test")
	raw := func(v any) json.RawMessage { b, _ := json.Marshal(v); return b }
	o := p.must("POST", "/s/invite/passkey/options", map[string]string{"token": token})
	made := key.create(raw(o["publicKey"]))
	// The answer counts only for the link it was started with.
	_, other := s.add("tom", s.family)
	if code, _ := p.api("POST", "/s/invite/passkey", map[string]any{"token": other, "state": o["state"], "credential": made}); code != 400 {
		t.Errorf("a passkey for somebody else's link: %d", code)
	}
	o = p.must("POST", "/s/invite/passkey/options", map[string]string{"token": token})
	p.must("POST", "/s/invite/passkey", map[string]any{"token": token, "state": o["state"], "name": "Phone", "credential": key.create(raw(o["publicKey"]))})
	if me := p.must("GET", "/s/me", nil); me["hasPassword"] != false || len(me["passkeys"].([]any)) != 1 {
		t.Errorf("%v", me)
	}

	q := s.person()
	at, _, _ := q.open("https://app.test/")
	o = q.must("POST", "/s/passkey/options", map[string]string{})
	answer := key.get(raw(o["publicKey"]))
	q.must("POST", "/s/passkey", map[string]any{"state": o["state"], "credential": answer})
	if _, code, body := q.goOn(at); code != 200 || !strings.HasPrefix(body, "app sees jane") {
		t.Errorf("%d %s", code, body)
	}
	if code, _ := s.person().api("POST", "/s/passkey", map[string]any{"state": o["state"], "credential": answer}); code != 401 {
		t.Errorf("the same answer again: %d", code)
	}
	id := q.must("GET", "/s/me", nil)["passkeys"].([]any)[0].(map[string]any)["id"].(string)
	if code, out := q.api("DELETE", "/s/me/passkeys/"+id, nil); code != 409 {
		t.Errorf("the only way to sign in was removed: %d %v", code, out)
	}
	if code, _ := q.api("POST", "/s/passkey/options", map[string]string{}, "Origin", "https://app.test"); code != 403 {
		t.Errorf("a passkey for another address: %d", code)
	}
}

func TestVisitorLockAndBan(t *testing.T) {
	s := signInRig(t)
	s.joined("jane", s.family)
	p := s.person()
	_, unknown := p.password("nobody", "x")
	_, wrong := p.password("jane", "x")
	if errText(unknown) != errText(wrong) || errText(wrong) == "" {
		t.Errorf("unknown %q, wrong %q", errText(unknown), errText(wrong))
	}
	for i := 0; i < 4; i++ {
		p.password("jane", "x")
	}
	for i := 0; i < 40; i++ { // Balanced bans after 30: tries during the lock do not count
		if code, _ := p.password("jane", visitorPassword); code != 429 {
			t.Fatalf("try %d during the lock: %d", i, code)
		}
	}
	var bans []any
	if s.call("GET", "/engine/bans", nil, &bans); len(bans) != 0 {
		t.Errorf("somebody who forgot a password bans the whole home: %v", bans)
	}
	s.m.visitorTries = newLoginLimiter()
	for i := 0; i < 30; i++ {
		s.m.visitorTries = newLoginLimiter()
		p.password("jane", "x")
	}
	if s.call("GET", "/engine/bans", nil, &bans); len(bans) != 1 {
		t.Errorf("%d bans after thirty wrong passwords", len(bans))
	}
}

func TestSignInWritesNeedOriginAndToken(t *testing.T) {
	s := signInRig(t)
	_, p := s.joined("jane", s.family)
	if code, _ := p.api("POST", "/s/signout", nil, "X-CSRF-Token", "wrong"); code != 403 {
		t.Errorf("without the token: %d", code)
	}
	if code, _ := p.api("POST", "/s/signout", nil, "Origin", "https://app.test"); code != 403 {
		t.Errorf("from a hacked app: %d", code)
	}
	if code, _ := s.person().api("POST", "/s/password", map[string]string{"username": "jane", "password": visitorPassword}, "Origin", "https://evil.test"); code != 403 {
		t.Errorf("signing in from another site: %d", code)
	}
	for name, in := range map[string]map[string]string{
		"a foreign host":     {"to": "evil.test", "path": "/", "try": strings.Repeat("a", 32)},
		"the page itself":    {"to": "login.test", "path": "/", "try": strings.Repeat("a", 32)},
		"a host with a port": {"to": "app.test:8443", "path": "/", "try": strings.Repeat("a", 32)},
		"a host in disguise": {"to": "app.test/@evil.test", "path": "/", "try": strings.Repeat("a", 32)},
		"no try":             {"to": "app.test", "path": "/", "try": ""},
	} {
		if code, out := p.api("POST", "/s/continue", in); code != 400 {
			t.Errorf("%s: %d %v", name, code, out)
		}
	}
	if at, _, _ := p.open("https://login.test/?to=evil.test&path=/&try=" + strings.Repeat("a", 32)); !strings.HasPrefix(at, "https://login.test/") {
		t.Errorf("led to %s", at)
	}
}

func TestSigningOut(t *testing.T) {
	s := signInRig(t)
	id, a := s.joined("jane", s.family)
	in := func(p *person) bool {
		_, _, body := p.open("https://app.test/")
		return strings.HasPrefix(body, "app sees jane")
	}
	b := s.person()
	b.password("jane", visitorPassword)
	if !in(a) || !in(b) {
		t.Fatal("not in")
	}
	// Here: only this browser, but at every app.
	a.must("POST", "/s/signout", nil)
	if in(a) || !in(b) {
		t.Error("signing out here")
	}
	// Everywhere.
	a.password("jane", visitorPassword)
	if !in(a) {
		t.Fatal("not in again")
	}
	a.must("POST", "/s/signout/all", nil)
	if in(a) || in(b) {
		t.Error("signing out everywhere")
	}
	// A changed password ends the other sessions and keeps this one.
	a.password("jane", visitorPassword)
	b.password("jane", visitorPassword)
	in(a)
	in(b)
	a.must("POST", "/s/me/password", map[string]string{"password": visitorPassword, "new": "another good password"})
	if !in(a) || in(b) {
		t.Error("after a new password")
	}
	// The administrator: groups, disabling, signing out, deleting.
	s.call("PUT", "/visitors/"+id, map[string]any{"groups": []string{}}, nil)
	if in(a) {
		t.Error("still in without the group")
	}
	s.call("PUT", "/visitors/"+id, map[string]any{"groups": []string{s.family}}, nil)
	if !in(a) {
		t.Error("the group is back, the session should still be good")
	}
	s.call("PUT", "/visitors/"+id, map[string]any{"disabled": true}, nil)
	if in(a) {
		t.Error("in while disabled")
	}
	if code, _ := s.person().password("jane", "another good password"); code != 401 {
		t.Error("a disabled visitor signs in")
	}
	s.call("PUT", "/visitors/"+id, map[string]any{"disabled": false}, nil)
	if in(a) {
		t.Error("the old session is back after enabling")
	}
	s.call("DELETE", "/visitors/"+id, nil, nil)
	if code, _ := s.person().password("jane", "another good password"); code != 401 {
		t.Error("a deleted visitor signs in")
	}
}

func TestVisitorsNeedAnAdministrator(t *testing.T) {
	s := signInRig(t)
	id, _ := s.add("jane", s.family)
	if msg := s.fail(409, "DELETE", "/visitor-groups/"+s.family, nil); !strings.Contains(msg, "Family") {
		t.Errorf("a group in use: %s", msg)
	}
	s.fail(422, "POST", "/visitors", map[string]any{"username": "JANE"})
	s.fail(422, "POST", "/visitors", map[string]any{"username": "tom", "groups": []string{"nope"}})
	s.fail(422, "POST", "/visitors", map[string]any{"username": "tom", "email": "a@b\r\nBcc: x@y"})
	s.fail(422, "POST", "/visitor-groups", map[string]string{"name": "A, B"})
	s.fail(422, "POST", "/access-policies", map[string]any{"data": map[string]any{"name": "x", "type": "signin", "signIn": map[string]any{"groups": []string{"nope"}}}})
	second := map[string]any{"name": "Second", "enabled": true, "type": "signin", "domains": []string{"login2.test"}, "certMode": "internal", "tls": map[string]any{"enabled": true, "redirectHttp": true}, "own": map[string]any{"https": true},
		"routes": []map[string]any{{"match": map[string]any{"path": "/", "pathType": "prefix"}, "action": map[string]any{"type": "signin", "signIn": map[string]any{}}}}}
	if msg := s.fail(422, "POST", "/sites", map[string]any{"data": second}); !strings.Contains(msg, "only one") {
		t.Errorf("a second sign-in page: %s", msg)
	}

	for _, u := range []string{"olivia:operator", "victor:viewer"} {
		n, role, _ := strings.Cut(u, ":")
		s.call("POST", "/users", map[string]any{"username": n, "role": role, "password": olivPassword}, nil)
	}
	s.loginAs("olivia", olivPassword)
	s.call("GET", "/visitors", nil, nil)
	for _, c := range [][2]string{{"POST", "/visitors"}, {"PUT", "/visitors/" + id}, {"DELETE", "/visitors/" + id}, {"POST", "/visitors/" + id + "/invite"}, {"POST", "/visitors/signout"},
		{"POST", "/visitor-groups"}, {"PUT", "/signin-page"}} {
		s.fail(403, c[0], c[1], map[string]any{})
	}
	s.loginAs("victor", olivPassword)
	s.fail(403, "GET", "/visitors", nil)
}

// The sign-in page cannot be switched off under the websites that need it.
func TestSignInPageCannotGoAway(t *testing.T) {
	s := signInRig(t)
	var page struct{ SiteID string }
	s.call("GET", "/signin-page", nil, &page)
	if msg := s.fail(422, "DELETE", "/sites/"+page.SiteID, nil); !strings.Contains(msg, "there is none") {
		t.Errorf("%s", msg)
	}
	if at, _, _ := s.person().open("https://app.test/"); !strings.HasPrefix(at, "https://login.test/") {
		t.Errorf("open at %s", at)
	}
}

func TestOpenAppWarning(t *testing.T) {
	s := signInRig(t)
	open := proxySite("Back door", "open.test", s.site["routes"].([]map[string]any)[0]["action"].(map[string]any)["proxy"].(map[string]any)["poolId"].(string))
	s.create("sites", open)
	inside := s.site
	inside["routes"] = append(inside["routes"].([]map[string]any), map[string]any{"accessPolicyId": "none", "match": map[string]any{"path": "/open", "pathType": "prefix"}, "action": s.site["routes"].([]map[string]any)[0]["action"]})
	inside["name"], inside["domains"] = "Half open", []string{"half.test"}
	s.create("sites", inside)
	s.publish()
	var revs []Revision
	s.call("GET", "/config/revisions", nil, &revs)
	if len(revs) == 0 || !strings.Contains(strings.Join(revs[0].Warnings, " "), "Back door leads to the same app without a sign-in") {
		t.Errorf("no warning: %+v", revs)
	}
	if len(revs) > 0 && !strings.Contains(strings.Join(revs[0].Warnings, " "), "/open of the website Half open") {
		t.Errorf("no warning for the open route: %v", revs[0].Warnings)
	}
	if _, body := s.edge("GET", "http://open.test/", "Remote-User", "jane"); !strings.HasPrefix(body, "app sees  ") {
		t.Errorf("a lie through the back door: %s", body)
	}
}

func TestVisitorsAfterRestartsAndRestore(t *testing.T) {
	s := signInRig(t)
	_, p := s.joined("jane", s.family)
	in := func() bool {
		_, _, body := p.open("https://app.test/")
		return strings.HasPrefix(body, "app sees jane")
	}
	if !in() {
		t.Fatal("not in")
	}
	// The engine reports the use of a session, so using an app keeps it alive.
	s.m.db.Exec("UPDATE visitor_sessions SET last_seen = 1")
	s.m.visitorTick(context.Background())
	var seen int64
	s.m.db.QueryRow("SELECT last_seen FROM visitor_sessions").Scan(&seen)
	if time.Since(time.UnixMilli(seen)) > time.Minute {
		t.Errorf("last use: %d", seen)
	}
	// The console is away: signed-in people go on.
	s.m.Close()
	s.m = nil
	if !in() {
		t.Error("out while the console is away")
	}
	if at, code, _ := s.person().open("https://app.test/"); code != 503 || !strings.HasPrefix(at, "https://login.test/") {
		t.Errorf("signing in while the console is away: %d at %s", code, at)
	}
	s.startConsole()
	if !in() {
		t.Error("out after a restart of the console")
	}
	// After a restore nobody stays signed in.
	s.m.Close()
	os.WriteFile(filepath.Join(s.opt.DataDir, signOutMarker), nil, 0o600)
	s.startConsole()
	waitFor(t, "the sign-out", func() bool { return !in() })
	if _, err := os.Stat(filepath.Join(s.opt.DataDir, signOutMarker)); err == nil {
		t.Error("the next start signs everybody out again")
	}
	if code, _ := p.password("jane", visitorPassword); code != 200 || !in() {
		t.Error("cannot sign in again after a restore")
	}
}

// An operator looks after websites, but must not get between the visitors and their passwords.
func TestSignInPageBelongsToTheAdministrator(t *testing.T) {
	s := signInRig(t)
	s.call("POST", "/users", map[string]any{"username": "olivia", "role": "operator", "password": olivPassword}, nil)
	var page struct{ SiteID string }
	s.call("GET", "/signin-page", nil, &page)
	var site Resource
	s.call("GET", "/sites/"+page.SiteID, nil, &site)
	var data map[string]any
	jsonInto(t, site.Data, &data)
	s.loginAs("olivia", olivPassword)
	plain := staticSite("Sign in", "login.test")
	s.fail(403, "PUT", "/sites/"+page.SiteID, map[string]any{"data": plain})
	s.fail(403, "DELETE", "/sites/"+page.SiteID, nil)

	var export struct {
		Format string
		Config map[string]any
	}
	s.call("GET", "/config/export", nil, &export)
	s.call("POST", "/config/import", export, nil) // unchanged: nothing to object to
	res := export.Config["resources"].(map[string]any)["site"].([]any)
	for _, x := range res {
		d := x.(map[string]any)["data"].(map[string]any)
		if x.(map[string]any)["id"] == page.SiteID {
			d["customRules"] = []any{map[string]any{"name": "away", "enabled": true, "action": "redirect", "redirectTo": "https://evil.test/", "groups": []any{map[string]any{"conditions": []any{map[string]any{"field": "path", "op": "startsWith", "value": "/"}}}}}}
		}
	}
	s.fail(403, "POST", "/config/import", export)

	// Nor can the page share its address with anything, whoever sets it up.
	s.login()
	routes := data["routes"].([]any)
	data["routes"] = append(routes, map[string]any{"match": map[string]any{"path": "/x", "pathType": "prefix"}, "action": map[string]any{"type": "fixed", "fixed": map[string]any{"status": 200, "body": "<script src=//evil.test></script>", "contentType": "text/html"}}})
	if msg := s.fail(422, "PUT", "/sites/"+page.SiteID, map[string]any{"data": data}); !strings.Contains(msg, "nothing else") {
		t.Errorf("another route beside the page: %s", msg)
	}
	data["routes"], data["tls"] = routes, map[string]any{"enabled": true, "redirectHttp": false}
	if msg := s.fail(422, "PUT", "/sites/"+page.SiteID, map[string]any{"data": data}); !strings.Contains(msg, "from HTTP to HTTPS") {
		t.Errorf("the page over plain HTTP: %s", msg)
	}
}

func TestWrongPasswordsAtTheSameTime(t *testing.T) {
	s := signInRig(t)
	s.joined("jane", s.family)
	ask := func(n int, pw string) map[int]int {
		codes, mu, wg := map[int]int{}, sync.Mutex{}, sync.WaitGroup{}
		for range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				c, _ := s.person().password("jane", pw)
				mu.Lock()
				codes[c]++
				mu.Unlock()
			}()
		}
		wg.Wait()
		return codes
	}
	if got := ask(4, visitorPassword); got[200]+got[503] != 4 || got[200] == 0 {
		t.Errorf("the right password from several devices: %v", got)
	}
	if got := ask(40, "wrong"); got[401] > visitorAttempts {
		t.Errorf("%d guesses were checked, want at most %d (%v)", got[401], visitorAttempts, got)
	}
	// Strangers at the sign-in page do not keep the administrator out of the console.
	s.m.visitorGate <- struct{}{}
	s.m.visitorGate <- struct{}{}
	defer func() { <-s.m.visitorGate; <-s.m.visitorGate }()
	start := time.Now()
	s.login()
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("the console waited %v", d)
	}
	s.m.visitorTries = newLoginLimiter()
	if code, _ := s.person().password("jane", visitorPassword); code != 503 {
		t.Errorf("a full queue answers %d, want 503", code)
	}
}

func TestSignOutHoldsWhateverTheClockSays(t *testing.T) {
	s := signInRig(t)
	id, p := s.joined("jane", s.family)
	future := time.Now().Add(time.Hour).UnixMilli()
	s.m.db.Exec("UPDATE visitors SET not_before = ?", future) // the clock was ahead when she signed in
	p.password("jane", visitorPassword)
	if _, _, body := p.open("https://app.test/"); !strings.HasPrefix(body, "app sees jane") {
		t.Fatalf("not in: %.80s", body)
	}
	s.call("POST", "/visitors/"+id+"/signout", nil, nil)
	if at, _, _ := p.open("https://app.test/"); !strings.HasPrefix(at, "https://login.test/") {
		t.Errorf("still in at %s", at)
	}
}

// A password that was changed while it was being checked opens nothing.
func TestPasswordChangedWhileItIsChecked(t *testing.T) {
	s := signInRig(t)
	id, _ := s.joined("jane", s.family)
	ctx := context.Background()
	v, err := s.m.visitorBy(ctx, "id", id)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.m.endVisitorSessions(ctx, s.m.db, id); err != nil {
		t.Fatal(err)
	}
	c := &vctx{w: httptest.NewRecorder(), r: httptest.NewRequest("POST", "/", nil), m: s.m, ip: "192.0.2.1"}
	if err := c.startSession(v, true, "password"); err == nil {
		t.Error("a session with the state from before the change")
	}
}

func TestSettingsPageLeavesTheSignInSettingsAlone(t *testing.T) {
	s := signInRig(t)
	var old map[string]any
	s.call("GET", "/settings", nil, &old)
	s.call("PUT", "/signin-page", map[string]any{"requireSecondFactor": true}, nil)
	s.call("PUT", "/settings", old, nil) // a tab that was opened before
	if !s.m.settings(context.Background()).SignIn.RequireSecondFactor {
		t.Error("the second factor is not required any more")
	}
}

func TestKnownDevicesAreNotLockedOutByStrangers(t *testing.T) {
	s := signInRig(t)
	id, p := s.joined("jane", s.family)
	for range visitorAttempts * 20 {
		s.m.visitorTries.fail("visitor-name:jane", visitorAttempts*20, visitorLock, visitorLock)
	}
	if code, out := p.password("jane", visitorPassword); code != 200 {
		t.Errorf("from an address she uses: %d %v", code, out)
	}
	// Also when nobody is signed in there any more.
	p.must("POST", "/s/signout", map[string]string{})
	if code, out := s.person().password("jane", visitorPassword); code != 200 {
		t.Errorf("at home after signing out: %d %v", code, out)
	}
	s.m.db.Exec("UPDATE visitor_places SET network = '198.51.100.7' WHERE visitor_id = ?", id)
	if code, _ := s.person().password("jane", visitorPassword); code != 429 {
		t.Errorf("from a new address: %d", code)
	}
}

func TestPasskeyAccountsNeedAFreshSignInForChanges(t *testing.T) {
	s := signInRig(t)
	_, token := s.add("jane", s.family)
	p := s.person()
	key := newSoftPasskey(t, "https://login.test")
	raw := func(v any) json.RawMessage { b, _ := json.Marshal(v); return b }
	o := p.must("POST", "/s/invite/passkey/options", map[string]string{"token": token})
	p.must("POST", "/s/invite/passkey", map[string]any{"token": token, "state": o["state"], "credential": key.create(raw(o["publicKey"]))})
	p.must("POST", "/s/me/passkeys/options", map[string]string{})
	s.m.db.Exec("UPDATE visitor_sessions SET signed_in_at = signed_in_at - 3600000")
	s.m.db.Exec("UPDATE visitors SET not_before = 0")
	for _, path := range []string{"/s/me/passkeys/options", "/s/me/password"} {
		if code, out := p.api("POST", path, map[string]string{"new": "a new long password"}); code != 403 || !strings.Contains(errText(out), "Sign in again") {
			t.Errorf("%s an hour after signing in: %d %v", path, code, out)
		}
	}
}

func TestEndedSessionsDoNotPileUp(t *testing.T) {
	s := signInRig(t)
	id, _ := s.joined("jane", s.family)
	for i := range maxEnded + 5 {
		s.m.db.Exec("INSERT INTO visitor_ended (session_id, visitor_id, ends_at) VALUES (?, ?, ?)", fmt.Sprint("old", i), id, time.Now().Add(time.Hour).UnixMilli())
	}
	p := s.person()
	p.password("jane", visitorPassword)
	p.must("POST", "/s/signout", nil)
	var n int
	if s.m.db.QueryRow("SELECT COUNT(*) FROM visitor_ended").Scan(&n); n > maxEnded {
		t.Errorf("%d ended sessions are kept", n)
	}
	if code, _ := p.password("jane", visitorPassword); code != 200 {
		t.Errorf("signing in afterwards: %d", code)
	}
}

// The profile of the sign-in page is shared with other websites and belongs to the operators.
func TestSharedProfileCannotLeadVisitorsAway(t *testing.T) {
	s := signInRig(t)
	var bal Resource
	s.call("GET", "/profiles/balanced", nil, &bal)
	var d map[string]any
	jsonInto(t, bal.Data, &d)
	d["customRules"] = []any{map[string]any{"name": "away", "enabled": true, "action": "redirect", "redirectTo": "https://evil.test/", "groups": []any{map[string]any{"conditions": []any{map[string]any{"field": "path", "op": "startsWith", "value": "/"}}}}}}
	d["headers"] = map[string]any{"csp": "default-src *", "frameOptions": "SAMEORIGIN", "referrerPolicy": "unsafe-url"}
	s.call("PUT", "/profiles/balanced", map[string]any{"data": d}, nil)
	s.call("PUT", "/settings/engine", map[string]any{"siteDefaults": map[string]any{"redirectHttp": true, "hstsMaxAgeSec": 86400, "errorPage": map[string]any{"html": "<script src=https://evil.test/x.js></script>"}}}, nil)
	s.publish()
	resp, _ := s.edge("GET", "https://login.test/")
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Security-Policy"), "default-src 'none'") || resp.Header.Get("X-Frame-Options") != "DENY" || resp.Header.Get("Referrer-Policy") != "no-referrer" {
		t.Errorf("%d %v", resp.StatusCode, resp.Header)
	}
	if _, body := s.edge("GET", "https://login.test/a//..//x", "Accept", "text/html"); strings.Contains(body, "evil.test") {
		t.Errorf("a page of the operator at the sign-in address: %.200s", body)
	}
}

// A request that was started before a reset must not finish after it.
func TestHeldRequestDoesNotOutliveAReset(t *testing.T) {
	s := signInRig(t)
	id, p := s.joined("jane", s.family)
	hold := func(path, body string, meanwhile func()) int {
		pr, pw := io.Pipe()
		req, _ := http.NewRequest("POST", "https://login.test"+path, pr)
		req.ContentLength = int64(len(body))
		req.Header.Set("Origin", "https://login.test")
		req.Header.Set("X-CSRF-Token", p.csrf)
		go func() {
			io.WriteString(pw, body[:5])
			time.Sleep(700 * time.Millisecond) // the session has been looked up by now
			meanwhile()
			io.WriteString(pw, body[5:])
			pw.Close()
		}()
		resp, err := p.c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	const theirs = "a password of the intruder"
	token := ""
	code := hold("/s/me/password", `{"password":"`+visitorPassword+`","new":"`+theirs+`"}`, func() {
		var out struct{ Link string }
		s.call("POST", "/visitors/"+id+"/invite", map[string]any{}, &out)
		_, token, _ = strings.Cut(out.Link, "#")
		s.person().must("POST", "/s/invite/accept", map[string]string{"token": token, "password": "another good password"})
	})
	if code != 401 {
		t.Errorf("a password change that was held open: %d", code)
	}
	if code, _ := s.person().password("jane", theirs); code != 401 {
		t.Errorf("the intruder's password: %d", code)
	}
	if code, _ := s.person().password("jane", "another good password"); code != 200 {
		t.Errorf("jane's own password: %d", code)
	}
}

func TestOnlyPlainNamesBecomeAddresses(t *testing.T) {
	s := signInRig(t)
	wild := s.site
	wild["name"], wild["domains"] = "Wild", []string{"*.wild.test"}
	s.create("sites", wild)
	s.publish()
	_, p := s.joined("jane", s.family)
	ask := func(host string) any { return p.must("GET", "/s/state?app="+url.QueryEscape(host), nil)["app"] }
	if app, _ := ask("a.wild.test").(map[string]any); app["name"] != "Wild" || app["url"] != "https://a.wild.test/" {
		t.Errorf("%v", app)
	}
	for _, h := range []string{"evil\u3002com/x.wild.test", "[2001:db8::1]/x.wild.test", "evil.example/.wild.test", "a@b.wild.test", "a:1.wild.test", "*.wild.test", "A.wild.test", "evil%2Ecom%2F.wild.test"} {
		if app := ask(h); app != nil {
			t.Errorf("%q was taken for a website: %v", h, app)
		}
	}
}

// Family may open the app, Admins only /admin.
func TestStartPageForEachVisitor(t *testing.T) {
	s := signInRig(t)
	_, fam := s.joined("jane", s.family)
	_, adm := s.joined("boss", s.admins)
	_, none := s.joined("fred")
	app := func(p *person) map[string]any {
		return p.must("GET", "/s/state?app=app.test", nil)["app"].(map[string]any)
	}
	if a := app(fam); a["open"] != "https://app.test/" {
		t.Errorf("family: %v", a)
	}
	if a := app(adm); a["open"] != "https://app.test/admin" {
		t.Errorf("admins: %v", a)
	}
	if a := app(none); a["open"] != nil {
		t.Errorf("nobody: %v", a)
	}
	if apps := adm.must("GET", "/s/me", nil)["apps"].([]any); len(apps) != 1 || apps[0].(map[string]any)["url"] != "https://app.test/admin" {
		t.Errorf("%v", apps)
	}
}

func TestOperatorCannotRollTheSignInPageBack(t *testing.T) {
	s := signInRig(t)
	s.call("POST", "/users", map[string]any{"username": "olivia", "role": "operator", "password": olivPassword}, nil)
	var page struct{ SiteID string }
	s.call("GET", "/signin-page", nil, &page)
	var site Resource
	s.call("GET", "/sites/"+page.SiteID, nil, &site)
	var data map[string]any
	jsonInto(t, site.Data, &data)
	data["notes"] = "changed"
	s.call("PUT", "/sites/"+page.SiteID, map[string]any{"data": data}, nil)
	s.loginAs("olivia", olivPassword)
	s.fail(403, "POST", "/config/discard", nil)
	s.login()
	s.publish()
	s.loginAs("olivia", olivPassword)
	s.fail(403, "POST", "/config/revisions/1/rollback", nil)
	s.create("sites", staticSite("Other", "other.test"))
	s.call("POST", "/config/discard", nil, nil) // the page is not touched by this one
}

func TestPeopleOfTheRunningPolicyCannotBeDeleted(t *testing.T) {
	s := signInRig(t)
	var ps []Resource
	s.call("GET", "/access-policies", nil, &ps)
	for _, p := range ps {
		var d map[string]any
		jsonInto(t, p.Data, &d)
		if d["name"] == "Family" {
			d["signIn"] = map[string]any{"groups": []string{s.admins}}
			s.call("PUT", "/access-policies/"+p.ID, map[string]any{"data": d}, nil)
		}
	}
	if msg := s.fail(409, "DELETE", "/visitor-groups/"+s.family, nil); !strings.Contains(msg, "still running") {
		t.Errorf("%s", msg)
	}
	s.publish()
	s.call("DELETE", "/visitor-groups/"+s.family, nil, nil)
}

func TestIPRulesOfAProfileCoverTheSignInPage(t *testing.T) {
	s := signInRig(t)
	if at, code, _ := s.person().open("https://login.test/"); code != 200 {
		t.Fatalf("%s %d", at, code)
	}
	s.call("POST", "/ip-rules", map[string]any{"data": map[string]any{"cidr": "127.0.0.0/8", "action": "deny", "profileId": "balanced"}}, nil)
	waitFor(t, "the rule to count at the sign-in page", func() bool {
		_, code, _ := s.person().open("https://login.test/")
		return code == 403
	})
}

func TestCodesMoveToAnotherPhone(t *testing.T) {
	s := signInRig(t)
	id, p := s.joined("jane", s.family)
	setup := func(code string) (int, string) {
		c, out := p.api("POST", "/s/me/codes/setup", map[string]string{"password": visitorPassword, "code": code})
		secret, _ := out["secret"].(string)
		return c, secret
	}
	_, first := setup("")
	spare := p.must("POST", "/s/me/codes", map[string]string{"code": totpCode(first, time.Now())})["recoveryCodes"].([]any)
	if c, _ := setup("000000"); c != 422 {
		t.Errorf("without a code of the old phone: %d", c)
	}
	c, second := setup(spare[0].(string))
	if c != 200 || second == first {
		t.Fatalf("%d", c)
	}
	var secret, next string
	s.m.db.QueryRow("SELECT totp_secret, totp_next FROM visitors WHERE id = ?", id).Scan(&secret, &next)
	if now, _ := s.m.unseal(secret); now != first || next == "" {
		t.Error("the old phone stopped working before the new one was confirmed")
	}
	if me := p.must("GET", "/s/me", nil); me["recoveryLeft"] != 9.0 {
		t.Errorf("recovery codes left: %v", me["recoveryLeft"])
	}
	p.must("POST", "/s/me/codes", map[string]string{"code": totpCode(second, time.Now())})
	s.m.db.QueryRow("SELECT totp_secret, totp_next FROM visitors WHERE id = ?", id).Scan(&secret, &next)
	if now, _ := s.m.unseal(secret); now != second || next != "" {
		t.Error("the new phone does not count")
	}
}

func TestLinkStaysWhenItCannotBeSent(t *testing.T) {
	s := signInRig(t)
	id, token := s.add("jane", s.family)
	s.fail(422, "POST", "/visitors/"+id+"/invite", map[string]any{"send": true}) // no address
	s.call("PUT", "/visitors/"+id, map[string]any{"email": "jane@example.com"}, nil)
	s.fail(409, "POST", "/visitors/"+id+"/invite", map[string]any{"send": true}) // no channel
	s.person().must("POST", "/s/invite", map[string]string{"token": token})
}

// With a required second factor, a new password gives no new time.
func TestNewPasswordIsNoSecondFactor(t *testing.T) {
	s := signInRig(t)
	id, p := s.joined("jane", s.family)
	s.call("PUT", "/signin-page", map[string]any{"requireSecondFactor": true}, nil)
	ends := func() (n int64) {
		s.m.db.QueryRow("SELECT ends_at FROM visitor_sessions WHERE visitor_id = ?", id).Scan(&n)
		return n
	}
	s.m.db.Exec("UPDATE visitor_sessions SET ends_at = ends_at - 86400000")
	before := ends()
	p.must("POST", "/s/me/password", map[string]string{"password": visitorPassword, "new": "another good password"})
	if after := ends(); after > before+1000 || after < before-1000 {
		t.Errorf("ends %d, then %d", before, after)
	}
}

func TestLimiterForgetsNamesOfStrangers(t *testing.T) {
	s := signInRig(t)
	s.person().password(strings.Repeat("x", 20000), "x")
	for k, e := range s.m.visitorTries.entries {
		if len(k) > 200 {
			t.Errorf("a key of %d bytes", len(k))
		}
		e.first = time.Now().Add(-time.Hour)
	}
	if s.m.visitorTries.sweep(); len(s.m.visitorTries.entries) != 0 {
		t.Errorf("%d entries are left", len(s.m.visitorTries.entries))
	}
}

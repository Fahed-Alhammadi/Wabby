package manager

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/config"
	"github.com/fahed-alhammadi/wabby/internal/control"
)

func TestFirstRunRefusesExamplePassword(t *testing.T) {
	for name, pw := range map[string]string{"example": placeholderPassword, "short": "tooshort", "missing": ""} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t, func(o *Options) { o.AdminPassword = pw })
			var st map[string]any
			r.call("GET", "/system/state", nil, &st)
			if st["setup"] == nil || !strings.Contains(st["setup"].(string), ".env") {
				t.Fatalf("no setup hint: %v", st)
			}
			// No account was created, so nobody can sign in with the known value.
			if msg := r.fail(503, "POST", "/auth/login", map[string]string{"username": testAdmin, "password": pw}); !strings.Contains(msg, ".env") {
				t.Errorf("message: %s", msg)
			}
			var n int
			r.m.db.QueryRow("SELECT COUNT(*) FROM users").Scan(&n)
			if n != 0 {
				t.Errorf("%d users were created", n)
			}
		})
	}
}

func TestSignInSessionAndCSRF(t *testing.T) {
	r := newRig(t)
	if msg := r.fail(401, "GET", "/sites", nil); !strings.Contains(msg, "Sign in") {
		t.Errorf("anonymous: %s", msg)
	}
	r.fail(401, "POST", "/auth/login", map[string]string{"username": testAdmin, "password": "wrong password here"})
	r.fail(401, "POST", "/auth/login", map[string]string{"username": "nobody", "password": "wrong password here"})

	code, _, hdr := r.do("POST", "/auth/login", map[string]string{"username": testAdmin, "password": testPassword})
	if code != 200 {
		t.Fatalf("login: %d", code)
	}
	ck := hdr.Get("Set-Cookie")
	if !contains(ck, "HttpOnly", "SameSite=Strict") || strings.Contains(ck, "Secure") {
		t.Errorf("cookie over plain HTTP: %s", ck)
	}
	// A write needs the CSRF token of the session.
	if msg := r.fail(403, "POST", "/pools", map[string]any{"data": poolFor("p", "http://127.0.0.1:9")}); !strings.Contains(msg, "Reload") {
		t.Errorf("missing CSRF token: %s", msg)
	}
	var me struct {
		CSRF string
		User User
	}
	r.call("GET", "/auth/me", nil, &me)
	r.csrf = me.CSRF
	if me.User.Username != testAdmin || me.User.Role != roleAdmin {
		t.Errorf("me: %+v", me.User)
	}
	// With the token but from another origin it is still refused.
	if code, _, _ := r.do("POST", "/pools", map[string]any{"data": poolFor("p", "http://127.0.0.1:9")}, "Origin", "https://evil.example"); code != 403 {
		t.Errorf("cross-origin write: %d", code)
	}
	r.call("POST", "/pools", map[string]any{"data": poolFor("p", "http://127.0.0.1:9")}, nil)

	// The password hash never leaves the server.
	_, raw, _ := r.do("GET", "/users", nil)
	if strings.Contains(string(raw), "argon2") || strings.Contains(strings.ToLower(string(raw)), "passwordhash") {
		t.Errorf("user list leaks the hash: %s", raw)
	}
	// Sign out ends the session on the server.
	r.call("POST", "/auth/logout", nil, nil)
	r.fail(401, "GET", "/auth/me", nil)
}

// Twenty people behind one address may sign in at the same moment and leave no trace, while
// wrong tries among them still count.
func TestRightSignInsGiveTheirTriesBack(t *testing.T) {
	l := newLoginLimiter()
	try := []loginTry{{"ip", 5}, {"user", 50}}
	for range 5 {
		if d := l.takeAll(try, time.Minute, time.Minute); d != 0 {
			t.Fatal("locked too early")
		}
	}
	if l.takeAll(try, time.Minute, time.Minute) == 0 || l.entries["user"].fails != 5 {
		t.Fatal("the sixth try was let in, or counted although it was refused")
	}
	for range 4 { // four were right, one was wrong
		l.giveBackAll(try)
	}
	if l.blocked("ip") != 0 || l.entries["ip"].fails != 1 || l.entries["user"].fails != 1 {
		t.Errorf("%+v %+v", l.entries["ip"], l.entries["user"])
	}
	for range 4 {
		l.fail("ip", 5, time.Minute, 20*time.Millisecond)
	}
	if l.blocked("ip") == 0 {
		t.Error("five wrong tries did not lock")
	}
	time.Sleep(30 * time.Millisecond)
	if l.fail("ip", 5, time.Minute, time.Minute); l.blocked("ip") != 0 {
		t.Error("the count did not start again after the lock")
	}
}

// Many tries at the same moment must not slip in before the first one is counted.
func TestSignInLockoutHoldsInParallel(t *testing.T) {
	r := newRig(t)
	codes, mu, wg := map[int]int{}, sync.Mutex{}, sync.WaitGroup{}
	for range 30 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := http.Post(r.base+"/api/v1/auth/login", "application/json", strings.NewReader(`{"username":"admin","password":"wrong"}`))
			if err != nil {
				t.Error(err)
				return
			}
			resp.Body.Close()
			mu.Lock()
			codes[resp.StatusCode]++
			mu.Unlock()
		}()
	}
	wg.Wait()
	if codes[401] > 5 || codes[401]+codes[429] != 30 {
		t.Errorf("%v, want at most 5 passwords checked", codes)
	}
	// Signing in with the right password, again and again, uses nothing up.
	r.m.limiter = newLoginLimiter()
	for range 25 {
		r.login()
	}
}

func TestSignInLockout(t *testing.T) {
	r := newRig(t)
	for i := 0; i < 5; i++ {
		r.fail(401, "POST", "/auth/login", map[string]string{"username": testAdmin, "password": "a wrong password"})
	}
	if msg := r.fail(429, "POST", "/auth/login", map[string]string{"username": testAdmin, "password": testPassword}); !strings.Contains(msg, "Too many") {
		t.Errorf("lockout: %s", msg)
	}
	var n int
	r.m.db.QueryRow("SELECT COUNT(*) FROM audit_events WHERE action = 'auth.login' AND result = 'denied'").Scan(&n)
	if n != 5 {
		t.Errorf("%d failed sign-ins in the audit log, want 5", n)
	}
}

func TestSecureCookieBehindTrustedProxy(t *testing.T) {
	r := newRig(t, func(o *Options) { o.TrustedProxies = []string{"127.0.0.0/8"} })
	_, _, hdr := r.do("POST", "/auth/login", map[string]string{"username": testAdmin, "password": testPassword}, "X-Forwarded-Proto", "https", "X-Forwarded-For", "203.0.113.9")
	if !strings.Contains(hdr.Get("Set-Cookie"), "Secure") {
		t.Errorf("cookie behind an HTTPS proxy is not Secure: %s", hdr.Get("Set-Cookie"))
	}
	var ip string
	r.m.db.QueryRow("SELECT ip FROM audit_events WHERE action = 'auth.login' ORDER BY id DESC LIMIT 1").Scan(&ip)
	if ip != "203.0.113.9" {
		t.Errorf("client address behind the proxy: %q", ip)
	}
}

func TestRolesAndTokens(t *testing.T) {
	r := newRig(t)
	r.login()
	r.call("POST", "/users", map[string]any{"username": "olivia", "role": "operator", "password": "operator password 1"}, nil)
	r.call("POST", "/users", map[string]any{"username": "victor", "role": "viewer", "password": "viewer password 12"}, nil)
	if msg := r.fail(422, "POST", "/users", map[string]any{"username": "weak", "role": "viewer", "password": "short"}); !strings.Contains(msg, "12") {
		t.Errorf("weak password: %s", msg)
	}
	r.fail(422, "POST", "/users", map[string]any{"username": "olivia", "role": "viewer", "password": "another password 1"})

	r.loginAs("victor", "viewer password 12")
	r.call("GET", "/sites", nil, nil)
	if msg := r.fail(403, "POST", "/pools", map[string]any{"data": poolFor("p", "http://127.0.0.1:9")}); !strings.Contains(msg, "operator") {
		t.Errorf("viewer write: %s", msg)
	}
	r.fail(403, "GET", "/users", nil)
	r.fail(403, "GET", "/audit", nil)
	// A viewer cannot mint a token above their own role.
	r.fail(422, "POST", "/tokens", map[string]any{"name": "ci", "role": "admin"})

	r.loginAs("olivia", "operator password 1")
	r.call("POST", "/pools", map[string]any{"data": poolFor("p", "http://127.0.0.1:9")}, nil)
	r.fail(403, "POST", "/users", map[string]any{"username": "x1", "role": "admin", "password": "some long password"})
	r.fail(403, "GET", "/backups", nil)
	var tok struct{ Token, ID string }
	r.call("POST", "/tokens", map[string]any{"name": "ci", "role": "operator"}, &tok)
	if !strings.HasPrefix(tok.Token, "wby_") {
		t.Fatalf("token: %q", tok.Token)
	}
	var stored string
	r.m.db.QueryRow("SELECT token_hash FROM api_tokens WHERE id = ?", tok.ID).Scan(&stored)
	if stored == tok.Token || len(stored) != 64 {
		t.Errorf("the token is not stored as a hash")
	}

	// A token works without cookie and CSRF token, and is limited to its role.
	api := func(method, path string, body any) int {
		var rd io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, r.base+"/api/v1"+path, rd)
		req.Header.Set("Authorization", "Bearer "+tok.Token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if c := api("POST", "/pools", map[string]any{"data": poolFor("p2", "http://127.0.0.1:9")}); c != 201 {
		t.Errorf("token write: %d", c)
	}
	if c := api("GET", "/users", nil); c != 403 {
		t.Errorf("token above its role: %d", c)
	}
	// Demoting the owner demotes the token at once.
	r.login()
	var users []User
	r.call("GET", "/users", nil, &users)
	for _, u := range users {
		if u.Username == "olivia" {
			r.call("PUT", "/users/"+u.ID, map[string]any{"role": "viewer"}, nil)
		}
	}
	if c := api("POST", "/pools", map[string]any{"data": poolFor("p3", "http://127.0.0.1:9")}); c != 403 {
		t.Errorf("token of a demoted user: %d", c)
	}
	// A change of one field keeps the others.
	var made, after User
	r.call("POST", "/users", map[string]any{"username": "peter", "name": "Peter P", "email": "peter@example.com", "role": "viewer",
		"password": "peter has a long password", "canExportCerts": true}, &made)
	r.call("PUT", "/users/"+made.ID, map[string]any{"role": "operator"}, &after)
	if after.Role != "operator" || after.Name != "Peter P" || after.Email != "peter@example.com" || !after.CanExportCerts {
		t.Errorf("a partial change lost fields: %+v", after)
	}
	// The last administrator cannot be removed or demoted.
	for _, u := range users {
		if u.Username == testAdmin {
			if msg := r.fail(409, "DELETE", "/auth/account", map[string]string{"password": testPassword}); !strings.Contains(msg, "only administrator") {
				t.Errorf("last admin: %s", msg)
			}
			r.fail(409, "PUT", "/users/"+u.ID, map[string]any{"role": "viewer"})
		}
	}
}

func TestTwoFactor(t *testing.T) {
	r := newRig(t)
	r.login()
	var setup struct{ Secret, URI string }
	r.call("POST", "/auth/totp/setup", map[string]string{"password": testPassword}, &setup)
	if !strings.HasPrefix(setup.URI, "otpauth://totp/") {
		t.Fatalf("uri: %s", setup.URI)
	}
	r.fail(422, "POST", "/auth/totp/enable", map[string]string{"code": "000000"})
	var enabled struct{ RecoveryCodes []string }
	r.call("POST", "/auth/totp/enable", map[string]string{"code": totpCode(setup.Secret, time.Now())}, &enabled)
	if len(enabled.RecoveryCodes) != 10 {
		t.Fatalf("recovery codes: %d", len(enabled.RecoveryCodes))
	}
	var sealed string
	r.m.db.QueryRow("SELECT totp_secret FROM users WHERE username = ?", testAdmin).Scan(&sealed)
	if strings.Contains(sealed, setup.Secret) {
		t.Errorf("the two-factor secret is stored in clear text")
	}
	r.call("POST", "/auth/logout", nil, nil)
	r.csrf = ""

	var step struct{ MFARequired bool }
	r.call("POST", "/auth/login", map[string]string{"username": testAdmin, "password": testPassword}, &step)
	if !step.MFARequired {
		t.Fatal("password alone signed in")
	}
	// The half-finished session opens nothing.
	r.fail(401, "GET", "/sites", nil)
	r.fail(401, "POST", "/auth/mfa", map[string]string{"code": "123456"})
	var done struct{ CSRF string }
	r.call("POST", "/auth/mfa", map[string]string{"code": totpCode(setup.Secret, time.Now())}, &done)
	r.csrf = done.CSRF
	r.call("GET", "/sites", nil, nil)
	usedCode := totpCode(setup.Secret, time.Now().Add(-30*time.Second)) // still inside the accepted window

	// A code that was used to sign in, or an older one, does not work again.
	r.call("POST", "/auth/logout", nil, nil)
	r.csrf = ""
	r.call("POST", "/auth/login", map[string]string{"username": testAdmin, "password": testPassword}, nil)
	r.fail(401, "POST", "/auth/mfa", map[string]string{"code": usedCode})

	// A recovery code works once.
	r.do("POST", "/auth/logout", nil)
	r.csrf = ""
	for i, want := range []int{200, 401} {
		r.call("POST", "/auth/login", map[string]string{"username": testAdmin, "password": testPassword}, nil)
		if code, raw, _ := r.do("POST", "/auth/mfa", map[string]string{"code": enabled.RecoveryCodes[0]}); code != want {
			t.Fatalf("recovery code use %d: %d %s", i+1, code, raw)
		}
		r.do("POST", "/auth/logout", nil)
	}
}

func TestPublishProxyDiffAndRollback(t *testing.T) {
	r := newRig(t)
	r.login()
	upA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "upstream A") }))
	defer upA.Close()
	upB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "upstream B") }))
	defer upB.Close()

	// The starting configuration is brought to the engine without anyone publishing.
	waitFor(t, "the starting revision", func() bool { return r.eng.Status().Revision == "r1" })

	poolID := r.create("pools", poolFor("app", upA.URL))
	// Saving is checked against the whole configuration.
	if msg := r.fail(422, "POST", "/sites", map[string]any{"data": proxySite("bad", "not a domain", poolID)}); !strings.Contains(msg, "domain") {
		t.Errorf("bad domain: %s", msg)
	}
	if msg := r.fail(422, "POST", "/sites", map[string]any{"data": proxySite("bad", "a.test", "nope")}); !strings.Contains(msg, "pool") {
		t.Errorf("unknown pool: %s", msg)
	}
	siteID := r.create("sites", proxySite("App", "App.Test", poolID))
	if msg := r.fail(422, "POST", "/sites", map[string]any{"data": proxySite("Other", "app.test", poolID)}); !strings.Contains(msg, "already used") {
		t.Errorf("duplicate domain: %s", msg)
	}
	if msg := r.fail(409, "DELETE", "/pools/"+poolID, nil); !strings.Contains(msg, "site App") {
		t.Errorf("pool in use: %s", msg)
	}

	// Nothing is live before publishing.
	if resp, _ := r.edge("GET", "http://app.test/"); resp.StatusCode != 404 {
		t.Errorf("unpublished site answered %d", resp.StatusCode)
	}
	var status struct {
		Pending bool
		Changes int
	}
	r.call("GET", "/config/status", nil, &status)
	if !status.Pending || status.Changes != 2 {
		t.Errorf("status before publish: %+v", status)
	}
	var diff []diffEntry
	r.call("GET", "/config/diff?from=active&to=draft", nil, &diff)
	if len(diff) != 2 || diff[0].Change != "added" {
		t.Errorf("diff: %+v", diff)
	}
	r.publish()
	if _, body := r.edge("GET", "http://app.test/"); body != "upstream A" {
		t.Fatalf("published site: %q", body)
	}
	r.call("GET", "/config/status", nil, &status)
	if status.Pending {
		t.Errorf("still pending after publish")
	}

	// Change the upstream, publish, then roll back.
	var pool Resource
	r.call("GET", "/pools/"+poolID, nil, &pool)
	r.call("PUT", "/pools/"+poolID, map[string]any{"version": pool.Version, "data": poolFor("app", upB.URL)}, nil)
	// An edit based on the old version is refused instead of overwriting.
	if msg := r.fail(409, "PUT", "/pools/"+poolID, map[string]any{"version": pool.Version, "data": poolFor("app", upA.URL)}); !strings.Contains(msg, "Reload") {
		t.Errorf("stale edit: %s", msg)
	}
	r.publish()
	if _, body := r.edge("GET", "http://app.test/"); body != "upstream B" {
		t.Fatalf("after change: %q", body)
	}
	var revs []Revision
	r.call("GET", "/config/revisions", nil, &revs)
	if len(revs) != 3 || !revs[0].Active || revs[0].Name != "r3" || revs[1].Active {
		t.Fatalf("revisions: %+v", revs)
	}
	r.call("POST", "/config/revisions/2/rollback", nil, nil)
	if _, body := r.edge("GET", "http://app.test/"); body != "upstream A" {
		t.Fatalf("after rollback: %q", body)
	}
	// A rollback is itself a new revision, so history is never rewritten.
	r.call("GET", "/config/revisions", nil, &revs)
	if len(revs) != 4 || revs[0].Comment != "Rollback to r2" {
		t.Errorf("rollback revision: %+v", revs[0])
	}

	// Discard throws an unpublished edit away.
	r.call("GET", "/sites/"+siteID, nil, &pool)
	edited := proxySite("App", "other.test", poolID)
	r.call("PUT", "/sites/"+siteID, map[string]any{"data": edited}, nil)
	r.call("POST", "/config/discard", nil, nil)
	var site Resource
	r.call("GET", "/sites/"+siteID, nil, &site)
	if !strings.Contains(string(site.Data), "app.test") {
		t.Errorf("discard did not restore the site: %s", site.Data)
	}

	// Disabling a site takes it offline on publish.
	off := proxySite("App", "app.test", poolID)
	off["enabled"] = false
	r.call("PUT", "/sites/"+siteID, map[string]any{"data": off}, nil)
	r.publish()
	if resp, _ := r.edge("GET", "http://app.test/"); resp.StatusCode != 404 {
		t.Errorf("disabled site answered %d", resp.StatusCode)
	}

	var audit struct{ Items []map[string]any }
	r.call("GET", "/audit?action=config.", nil, &audit)
	if len(audit.Items) < 4 {
		t.Errorf("audit has %d config events", len(audit.Items))
	}
}

func TestEngineRefusalKeepsRunningConfig(t *testing.T) {
	r := newRig(t)
	r.login()
	id := r.create("sites", staticSite("Docs", "docs.test"))
	r.publish()
	if resp, body := r.edge("GET", "http://docs.test/"); resp.StatusCode != 200 || !strings.Contains(body, "Docs is online") {
		t.Fatalf("starter page: %d %q", resp.StatusCode, body)
	}
	// Remove the folder behind the console's back: the engine cannot open it and refuses.
	os.RemoveAll(filepath.Join(r.m.siteDir(id)))
	r.create("redirects", map[string]any{"name": "old", "enabled": true, "domains": []string{"old.test"}, "to": "https://docs.test", "code": 301})
	if msg := r.fail(422, "POST", "/config/publish", nil); !strings.Contains(msg, "previous one keeps running") {
		t.Errorf("refusal: %s", msg)
	}
	var revs []Revision
	r.call("GET", "/config/revisions", nil, &revs)
	if revs[0].Status != "failed" || !revs[1].Active {
		t.Errorf("failed revision is not recorded as failed: %+v", revs[:2])
	}
	if st := r.eng.Status(); st.Revision != "r2" {
		t.Errorf("engine switched to %s", st.Revision)
	}
}

func zipOf(files map[string]string) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, _ := zw.Create(name)
		w.Write([]byte(content))
	}
	zw.Close()
	return buf.Bytes()
}

func TestSiteFilesAndReleases(t *testing.T) {
	r := newRig(t)
	r.login()
	id := r.create("sites", staticSite("Shop", "shop.test"))
	r.publish()
	base := "/sites/" + id

	// The first upload takes the place of the untouched starter page: version 1, live at once.
	var first struct {
		Number          int
		Active          bool
		ReplacedStarter bool
	}
	r.call("POST", base+"/releases?note=v1", zipOf(map[string]string{"index.html": "<h1>version one</h1>"}), &first)
	if first.Number != 1 || !first.Active || !first.ReplacedStarter {
		t.Fatalf("first upload: %+v", first)
	}
	if _, body := r.edge("GET", "http://shop.test/"); body != "<h1>version one</h1>" {
		t.Fatalf("the first upload is not live: %q", body)
	}
	var list []struct{ Number int }
	r.call("GET", base+"/releases", nil, &list)
	if len(list) != 1 {
		t.Errorf("the starter page is still listed as a version: %+v", list)
	}
	if entries, _ := os.ReadDir(filepath.Join(r.m.siteDir(id), "releases")); len(entries) != 1 {
		t.Errorf("replacing the starter page left %d folders", len(entries))
	}

	// Upload a ZIP whose content sits in one top folder, as most archives do.
	z := zipOf(map[string]string{"dist/index.html": "<h1>version two</h1>", "dist/css/site.css": "body{}", "dist/.DS_Store": "x"})
	var rel struct{ Number int }
	r.call("POST", base+"/releases?note=v2", z, &rel)
	if rel.Number != 2 {
		t.Fatalf("release number: %d", rel.Number)
	}
	// Not live until activated.
	if _, body := r.edge("GET", "http://shop.test/"); body != "<h1>version one</h1>" {
		t.Errorf("new release went live by itself: %q", body)
	}
	r.call("POST", base+"/releases/2/activate", nil, nil)
	if _, body := r.edge("GET", "http://shop.test/"); body != "<h1>version two</h1>" {
		t.Fatalf("after activation: %q", body)
	}
	if resp, body := r.edge("GET", "http://shop.test/css/site.css"); resp.StatusCode != 200 || body != "body{}" {
		t.Errorf("file from the archive: %d %q", resp.StatusCode, body)
	}
	// Going back is the same step.
	r.call("POST", base+"/releases/1/activate", nil, nil)
	if _, body := r.edge("GET", "http://shop.test/"); body != "<h1>version one</h1>" {
		t.Errorf("after going back: %q", body)
	}
	r.fail(409, "DELETE", base+"/releases/1", nil)
	r.call("POST", base+"/releases/2/activate", nil, nil)

	// Hostile archives are refused whole.
	for name, files := range map[string]map[string]string{
		"path traversal": {"../../etc/cron.d/x": "bad", "index.html": "x"},
		"absolute path":  {"/etc/passwd": "bad"},
	} {
		if msg := r.fail(400, "POST", base+"/releases", zipOf(files)); !strings.Contains(msg, "outside") {
			t.Errorf("%s: %s", name, msg)
		}
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	hdr := &zip.FileHeader{Name: "link"}
	hdr.SetMode(os.ModeSymlink | 0o777)
	w, _ := zw.CreateHeader(hdr)
	w.Write([]byte("/etc/passwd"))
	zw.Close()
	if msg := r.fail(400, "POST", base+"/releases", buf.Bytes()); !strings.Contains(msg, "link") {
		t.Errorf("symlink in archive: %s", msg)
	}
	r.fail(400, "POST", base+"/releases", []byte("this is not a zip"))
	if entries, _ := os.ReadDir(filepath.Join(r.m.siteDir(id), "releases")); len(entries) != 2 {
		t.Errorf("refused archives left %d folders behind", len(entries))
	}
	if _, err := os.Stat("/tmp/etc/cron.d/x"); err == nil {
		t.Fatal("a file was written outside the site")
	}

	// File manager on the live release.
	var mp bytes.Buffer
	mw := multipart.NewWriter(&mp)
	fw, _ := mw.CreateFormFile("file", "about.html")
	fw.Write([]byte("about us"))
	mw.Close()
	if code, raw, _ := r.do("POST", base+"/files/upload?path=pages", &mp, "Content-Type", mw.FormDataContentType()); code != 200 {
		t.Fatalf("upload: %d %s", code, raw)
	}
	if _, body := r.edge("GET", "http://shop.test/pages/about.html"); body != "about us" {
		t.Errorf("uploaded file: %q", body)
	}
	if code, raw, _ := r.do("PUT", base+"/files/content?path=robots.txt", []byte("User-agent: *\n")); code != 204 {
		t.Fatalf("save: %d %s", code, raw)
	}
	var listing struct {
		Entries []struct{ Name, Type string }
	}
	r.call("GET", base+"/files", nil, &listing)
	names := ""
	for _, e := range listing.Entries {
		names += e.Name + "(" + e.Type + ") "
	}
	if !contains(names, "css(dir)", "pages(dir)", "index.html(file)", "robots.txt(file)") {
		t.Errorf("listing: %s", names)
	}
	r.call("POST", base+"/files/rename", map[string]string{"from": "robots.txt", "to": "pages/robots.txt"}, nil)
	r.call("DELETE", base+"/files?path=pages/about.html", nil, nil)
	if resp, _ := r.edge("GET", "http://shop.test/pages/about.html"); resp.StatusCode != 404 {
		t.Errorf("deleted file still served: %d", resp.StatusCode)
	}

	// Paths cannot leave the site, by dots or through a planted link.
	secret := filepath.Join(r.dir, "data", "master.key")
	for _, p := range []string{"../../../data/master.key", "..%2F..%2F..%2Fdata%2Fmaster.key", "/" + secret} {
		code, raw, _ := r.do("GET", base+"/files/content?path="+p, nil)
		if code == 200 || bytes.Contains(raw, []byte("=")) && len(raw) == 45 {
			t.Errorf("path %q read something: %d", p, code)
		}
	}
	os.Symlink(secret, filepath.Join(r.m.siteDir(id), "releases", "2", "leak"))
	if code, _, _ := r.do("GET", base+"/files/content?path=leak", nil); code == 200 {
		t.Errorf("a link out of the site was followed")
	}
	if code, _, _ := r.do("PUT", base+"/files/content?path=../../../data/evil.txt", []byte("x")); code == 204 {
		if _, err := os.Stat(filepath.Join(r.dir, "data", "evil.txt")); err == nil {
			t.Fatal("a file was written outside the site")
		}
	}
	// A downloaded file is never rendered as a page inside the console.
	_, _, h := r.do("GET", base+"/files/content?path=index.html", nil)
	if !strings.HasPrefix(h.Get("Content-Disposition"), "attachment") || strings.Contains(h.Get("Content-Type"), "html") {
		t.Errorf("download headers: %v", h)
	}

	// A user without the file right can read but not change.
	r.call("POST", "/users", map[string]any{"username": "nofiles", "role": "operator", "password": "operator password 1", "canManageFiles": false}, nil)
	r.loginAs("nofiles", "operator password 1")
	r.call("GET", base+"/files", nil, nil)
	r.fail(403, "DELETE", base+"/files?path=index.html", nil)
	r.fail(403, "POST", base+"/releases/1/activate", nil)
}

func TestCertificates(t *testing.T) {
	r := newRig(t)
	r.login()
	site := staticSite("Secure", "secure.test")
	site["tls"] = map[string]any{"enabled": true, "redirectHttp": true}
	site["certMode"] = "internal"
	r.create("sites", site)
	r.publish()
	// The tick that runs every minute creates and issues what published sites ask for.
	r.m.certificateTick(context.Background())
	var certs []Certificate
	waitFor(t, "the certificate", func() bool {
		r.call("GET", "/certificates", nil, &certs)
		return len(certs) == 1 && certs[0].Status == "valid"
	})
	if certs[0].Source != "internal" || certs[0].Domains[0] != "secure.test" || certs[0].SiteID == "" {
		t.Errorf("certificate: %+v", certs[0])
	}
	var ca struct{ PEM string }
	r.call("GET", "/certificates/ca", nil, &ca)
	r.roots = x509.NewCertPool()
	r.roots.AppendCertsFromPEM([]byte(ca.PEM))
	// The engine serves it: a client that trusts the internal authority connects cleanly.
	waitFor(t, "the engine to get the certificate", func() bool { return len(r.eng.Status().Certificates) == 1 })
	if resp, body := r.edge("GET", "https://secure.test/"); resp.StatusCode != 200 || !strings.Contains(body, "Secure is online") {
		t.Fatalf("https: %d %q", resp.StatusCode, body)
	}
	if resp, _ := r.edge("GET", "http://secure.test/x"); resp.StatusCode != 308 || resp.Header.Get("Location") != "https://secure.test/x" {
		t.Errorf("http redirect: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	// A second tick changes nothing.
	r.m.certificateTick(context.Background())
	r.call("GET", "/certificates", nil, &certs)
	if len(certs) != 1 {
		t.Errorf("tick created a duplicate")
	}
	if msg := r.fail(409, "DELETE", "/certificates/"+certs[0].ID, nil); !strings.Contains(msg, "managed") {
		t.Errorf("delete managed certificate: %s", msg)
	}

	// The private key is sealed in the database and absent from every API answer.
	var keySecret, sealed string
	r.m.db.QueryRow("SELECT key_secret FROM certificates WHERE id = ?", certs[0].ID).Scan(&keySecret)
	r.m.db.QueryRow("SELECT value FROM secrets WHERE id = ?", keySecret).Scan(&sealed)
	if strings.Contains(sealed, "PRIVATE KEY") || !strings.HasPrefix(sealed, "v1:") {
		t.Errorf("the key is not sealed at rest")
	}
	_, raw, _ := r.do("GET", "/certificates/"+certs[0].ID, nil)
	if strings.Contains(string(raw), "PRIVATE KEY") {
		t.Errorf("certificate detail leaks the key")
	}

	// Import: key must match; export needs the explicit right and is audited.
	certPEM, keyPEM, err := r.m.issueInternal(context.Background(), []string{"import.test"}, defaultKeyType)
	if err != nil {
		t.Fatal(err)
	}
	otherCert, _, _ := r.m.issueInternal(context.Background(), []string{"other.test"}, defaultKeyType)
	if msg := r.fail(422, "POST", "/certificates/import", map[string]string{"certPem": otherCert, "keyPem": keyPEM}); !strings.Contains(msg, "does not belong") {
		t.Errorf("mismatched key: %s", msg)
	}
	var imp Certificate
	r.call("POST", "/certificates/import", map[string]string{"certPem": certPEM, "keyPem": keyPEM}, &imp)
	if imp.Source != "imported" || imp.Domains[0] != "import.test" || imp.AutoRenew {
		t.Errorf("imported: %+v", imp)
	}
	code, raw, _ := r.do("GET", "/certificates/"+imp.ID+"/export", nil)
	if code != 200 || !strings.Contains(string(raw), "PRIVATE KEY") {
		t.Errorf("export by the first administrator: %d", code)
	}
	r.call("POST", "/users", map[string]any{"username": "admin2", "role": "admin", "password": "second admin password"}, nil)
	r.loginAs("admin2", "second admin password")
	if msg := r.fail(403, "GET", "/certificates/"+imp.ID+"/export", nil); !strings.Contains(msg, "export") {
		t.Errorf("export without the right: %s", msg)
	}
	var n int
	r.m.db.QueryRow("SELECT COUNT(*) FROM audit_events WHERE action = 'certificate.export'").Scan(&n)
	if n != 1 {
		t.Errorf("%d export events in the audit log", n)
	}
	// Let's Encrypt needs the terms accepted first; the reason is shown on the certificate.
	var req struct {
		Certificate Certificate
		Job         Job
	}
	r.call("POST", "/certificates/request", map[string]any{"source": "acme", "domains": []string{"le.test"}}, &req)
	if j := r.waitJob(req.Job.ID); j.Status != "failed" || !strings.Contains(j.Message, "terms of service") {
		t.Errorf("ACME without accepted terms: %+v", j)
	}
	r.fail(422, "POST", "/certificates/request", map[string]any{"source": "acme", "domains": []string{"*.le.test"}, "challenge": "http-01"})
}

func TestIPRulesAndSecurityEvents(t *testing.T) {
	r := newRig(t)
	r.login()
	site := staticSite("Guarded", "guarded.test")
	site["profileId"] = "strict"
	r.create("sites", site)
	r.publish()
	if resp, _ := r.edge("GET", "http://guarded.test/", "User-Agent", "Mozilla/5.0"); resp.StatusCode != 200 {
		t.Fatalf("normal request: %d", resp.StatusCode)
	}
	// The firewall of the strict profile blocks an obvious injection and records an event.
	if resp, _ := r.edge("GET", "http://guarded.test/?id=1%27%20UNION%20SELECT%20password%20FROM%20users--", "User-Agent", "Mozilla/5.0"); resp.StatusCode != 403 {
		t.Fatalf("injection: %d", resp.StatusCode)
	}
	waitFor(t, "the engine connection", func() bool { return r.m.engineOnline.Load() })
	r.m.collect(context.Background())
	var events []map[string]any
	r.call("GET", "/events?type=waf", nil, &events)
	if len(events) == 0 || events[0]["action"] != "block" || events[0]["siteName"] != "Guarded" {
		t.Fatalf("events: %v", events)
	}
	// Query strings are never stored.
	if p, _ := events[0]["path"].(string); strings.Contains(p, "UNION") || strings.Contains(p, "?") {
		t.Errorf("the event stores the query string: %q", p)
	}
	var sec struct {
		Total   int
		Types   []map[string]any
		Clients []map[string]any
	}
	r.call("GET", "/insights/security?hours=1", nil, &sec)
	if sec.Total == 0 || len(sec.Types) == 0 {
		t.Errorf("security summary: %+v", sec)
	}
	if len(sec.Clients) == 0 || sec.Clients[0]["key"] == "" || sec.Clients[0]["count"].(float64) < 1 {
		t.Errorf("blocked addresses: %v", sec.Clients)
	} else if _, named := sec.Clients[0]["country"]; !named {
		t.Errorf("an address without its country field: %v", sec.Clients[0])
	}
	var ov struct {
		Total map[string]any
		Sites []map[string]any
	}
	r.call("GET", "/insights/overview?range=1h", nil, &ov)
	if ov.Total["requests"].(float64) < 2 || ov.Total["blocked"].(float64) < 1 || len(ov.Sites) == 0 || ov.Sites[0]["name"] != "Guarded" {
		t.Errorf("overview: %v %v", ov.Total, ov.Sites)
	}
	var logs struct{ Entries []map[string]any }
	r.call("GET", "/logs?status=403", nil, &logs)
	if len(logs.Entries) != 1 || strings.Contains(fmt.Sprint(logs.Entries[0]["path"]), "UNION") {
		t.Errorf("logs: %v", logs.Entries)
	}

	// An IP rule takes effect at once, without publishing.
	r.fail(422, "POST", "/ip-rules", map[string]any{"data": map[string]any{"cidr": "not-an-ip", "action": "deny"}})
	id := r.create("ip-rules", map[string]any{"cidr": "127.0.0.1", "action": "deny", "reason": "test"})
	waitFor(t, "the rule to reach the engine", func() bool {
		resp, _ := r.edge("GET", "http://guarded.test/", "User-Agent", "Mozilla/5.0")
		return resp.StatusCode == 403
	})
	r.call("DELETE", "/ip-rules/"+id, nil, nil)
	waitFor(t, "the rule to be lifted", func() bool {
		resp, _ := r.edge("GET", "http://guarded.test/", "User-Agent", "Mozilla/5.0")
		return resp.StatusCode == 200
	})

	// An allow rule passes the firewall only with skipFirewall; the switch is dropped on a block rule.
	attack := "http://guarded.test/?id=1%27%20UNION%20SELECT%20password%20FROM%20users--"
	var res struct {
		ID      string
		Version int
		Data    IPRuleRes
	}
	r.call("POST", "/ip-rules", map[string]any{"data": map[string]any{"cidr": "127.0.0.0/8", "action": "allow", "reason": "LAN"}}, &res)
	if resp, _ := r.edge("GET", attack, "User-Agent", "Mozilla/5.0"); resp.StatusCode != 403 {
		t.Fatalf("a plain allow rule passed the firewall: %d", resp.StatusCode)
	}
	r.call("PUT", "/ip-rules/"+res.ID, map[string]any{"version": res.Version, "data": map[string]any{"cidr": "127.0.0.0/8", "action": "allow", "reason": "LAN", "skipFirewall": true}}, &res)
	if !res.Data.SkipFirewall || res.Data.CreatedBy != testAdmin {
		t.Fatalf("saved: %+v", res.Data)
	}
	waitFor(t, "the trusted rule to reach the engine", func() bool {
		resp, _ := r.edge("GET", attack, "User-Agent", "Mozilla/5.0")
		return resp.StatusCode == 200
	})
	r.call("DELETE", "/ip-rules/"+res.ID, nil, nil)
	r.call("POST", "/ip-rules", map[string]any{"data": map[string]any{"cidr": "192.0.2.0/24", "action": "deny", "skipFirewall": true}}, &res)
	if res.Data.SkipFirewall {
		t.Errorf("a block rule kept skipFirewall")
	}
}

func TestEngineAndConsoleAreIndependent(t *testing.T) {
	r := newRig(t)
	r.login()
	r.create("sites", staticSite("Solo", "solo.test"))
	r.publish()

	// Console down: visitors notice nothing.
	r.m.Close()
	r.m = nil
	if resp, body := r.edge("GET", "http://solo.test/"); resp.StatusCode != 200 || !strings.Contains(body, "Solo is online") {
		t.Fatalf("with the console stopped: %d %q", resp.StatusCode, body)
	}
	// Engine restarted on its own state: it serves the last good configuration by itself.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	r.eng.Shutdown(ctx)
	cancel()
	r.startEngine("state")
	if resp, _ := r.edge("GET", "http://solo.test/"); resp.StatusCode != 200 {
		t.Fatalf("engine restart without console: %d", resp.StatusCode)
	}
	// Engine with an empty state (new volume): once the console is back it is brought up to date.
	ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
	r.eng.Shutdown(ctx)
	cancel()
	os.MkdirAll(filepath.Join(r.dir, "state2"), 0o755)
	r.startEngine("state2")
	if resp, _ := r.edge("GET", "http://solo.test/"); resp.StatusCode != 404 {
		t.Fatalf("empty engine answered %d", resp.StatusCode)
	}
	r.startConsole()
	waitFor(t, "the console to bring the engine up to date", func() bool {
		resp, _ := r.edge("GET", "http://solo.test/")
		return resp.StatusCode == 200
	})
}

func TestSecretsStayInside(t *testing.T) {
	r := newRig(t)
	r.login()
	const token = "cf-token-that-must-not-leak-123"
	id := r.create("dns-providers", map[string]any{"name": "Cloudflare", "type": "cloudflare", "token": token})
	_, raw, _ := r.do("GET", "/dns-providers/"+id, nil)
	if strings.Contains(string(raw), token) || !strings.Contains(string(raw), `"tokenSet":true`) {
		t.Errorf("provider answer: %s", raw)
	}
	// Saving again without typing the token keeps it.
	r.call("PUT", "/dns-providers/"+id, map[string]any{"data": map[string]any{"name": "Cloudflare DNS", "type": "cloudflare", "token": ""}}, nil)
	p, _ := loadRes[DNSProviderRes](r.m, context.Background(), kindDNS, id)
	if got, _ := r.m.unseal(p.Token); got != token {
		t.Errorf("token after an edit without retyping: %q", got)
	}
	pol := r.create("access-policies", map[string]any{"name": "Staff", "type": "basic", "realm": "Staff",
		"users": []map[string]any{{"username": "anna", "password": "anna's password"}}})
	_, raw, _ = r.do("GET", "/access-policies/"+pol, nil)
	if strings.Contains(string(raw), "$2a$") || strings.Contains(string(raw), "anna's password") || !strings.Contains(string(raw), `"hasPassword":true`) {
		t.Errorf("access policy answer: %s", raw)
	}
	r.call("PUT", "/settings/engine", map[string]any{"crowdsec": map[string]any{"enabled": true, "url": "http://127.0.0.1:9", "apiKey": "crowdsec-key-456", "intervalSec": 30}}, nil)
	r.publish()

	// Nothing secret is readable in the database file, the export or the revision history.
	r.m.db.Exec("PRAGMA wal_checkpoint(TRUNCATE)")
	db, _ := os.ReadFile(filepath.Join(r.dir, "data", "wabby.db"))
	for _, s := range []string{token, "anna's password", "crowdsec-key-456", testPassword} {
		if bytes.Contains(db, []byte(s)) {
			t.Errorf("%q is stored in clear text in the database", s)
		}
	}
	_, exp, _ := r.do("GET", "/config/export", nil)
	_, diff, _ := r.do("GET", "/config/diff?from=1&to=active", nil)
	for _, s := range []string{token, "crowdsec-key-456", "$2a$", "v1:"} {
		if bytes.Contains(exp, []byte(s)) || bytes.Contains(diff, []byte(s)) {
			t.Errorf("%q appears in the export or the diff", s)
		}
	}
	// The engine did get the real key.
	if st := r.eng.Status(); st.Revision != "r2" {
		t.Errorf("revision: %s", st.Revision)
	}
	// A master key that does not fit the database is refused at start.
	r.m.Close()
	r.m = nil
	os.WriteFile(filepath.Join(r.dir, "data", "master.key"), []byte("AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=\n"), 0o600)
	if _, err := New(r.opt); err == nil || !strings.Contains(err.Error(), "master.key") {
		t.Errorf("wrong master key: %v", err)
	}
}

func TestBackupVerifyRestore(t *testing.T) {
	r := newRig(t)
	r.login()
	id := r.create("sites", staticSite("Keep", "keep.test"))
	r.create("dns-providers", map[string]any{"name": "CF", "type": "cloudflare", "token": "restore-me-token"})
	r.publish()
	r.do("PUT", "/sites/"+id+"/files/content?path=index.html", []byte("precious content"))

	if msg := r.fail(422, "POST", "/backups", map[string]any{"includeSites": true}); !strings.Contains(msg, "passphrase") {
		t.Errorf("backup without passphrase: %s", msg)
	}
	const pass = "a long backup passphrase"
	var job Job
	r.call("POST", "/backups", map[string]any{"passphrase": pass, "includeSites": true, "note": "before change"}, &job)
	if j := r.waitJob(job.ID); j.Status != "done" {
		t.Fatalf("backup job: %+v", j)
	}
	var backups []Backup
	r.call("GET", "/backups", nil, &backups)
	if len(backups) != 1 || backups[0].Size == 0 {
		t.Fatalf("backups: %+v", backups)
	}
	file := filepath.Join(r.dir, "data", "backups", backups[0].File)
	raw, _ := os.ReadFile(file)
	if bytes.Contains(raw, []byte("precious content")) || bytes.Contains(raw, []byte("SQLite format")) {
		t.Errorf("the backup file is not encrypted")
	}
	b := "/backups/" + backups[0].ID
	if msg := r.fail(409, "POST", b+"/verify", map[string]string{"passphrase": "the wrong passphrase"}); !strings.Contains(msg, "passphrase is wrong") {
		t.Errorf("wrong passphrase: %s", msg)
	}
	r.call("POST", b+"/verify", map[string]string{"passphrase": pass}, nil)

	// Change things after the backup, then restore.
	r.call("DELETE", "/sites/"+id+"?deleteFiles=1", nil, nil)
	r.publish()
	r.fail(400, "POST", b+"/restore", map[string]string{"passphrase": pass})
	var res struct{ Restarting bool }
	r.call("POST", b+"/restore", map[string]string{"passphrase": pass, "confirm": "RESTORE"}, &res)
	// The swap happens at the next start, before the database is opened.
	r.m.Close()
	r.m = nil
	if err := ApplyPendingRestore(r.opt.DataDir, r.opt.SitesDir, func(string) {}); err != nil {
		t.Fatal(err)
	}
	r.startConsole()
	r.login()
	var sites []Resource
	r.call("GET", "/sites", nil, &sites)
	if len(sites) != 1 || sites[0].Name != "Keep" {
		t.Fatalf("sites after restore: %+v", sites)
	}
	providers, _ := listRes[DNSProviderRes](r.m, context.Background(), kindDNS)
	if got, _ := r.m.unseal(providers[0].Token); got != "restore-me-token" {
		t.Errorf("secret after restore: %q", got)
	}
	waitFor(t, "the restored site to be served", func() bool {
		_, body := r.edge("GET", "http://keep.test/")
		return body == "precious content"
	})
	if matches, _ := filepath.Glob(filepath.Join(r.dir, "data", "before-restore-*", "wabby.db")); len(matches) != 1 {
		t.Errorf("the replaced database was not kept")
	}

	// The backup itself is still listed, although the restored database is older than it.
	r.call("GET", "/backups", nil, &backups)
	if len(backups) != 1 || backups[0].Kind != "found" {
		t.Fatalf("backups after restore: %+v", backups)
	}
	b = "/backups/" + backups[0].ID
	r.call("POST", b+"/verify", map[string]string{"passphrase": pass}, nil)

	// A file that was cut short or altered is detected.
	os.WriteFile(file, raw[:len(raw)-100], 0o600)
	if msg := r.fail(409, "POST", b+"/verify", map[string]string{"passphrase": pass}); !strings.Contains(msg, "changed") {
		t.Errorf("truncated backup: %s", msg)
	}
	if _, err := readBackup(file, pass, "", ""); err == nil {
		t.Errorf("a truncated backup was read without error")
	}
}

func TestNotificationChannels(t *testing.T) {
	r := newRig(t)
	r.login()
	got := make(chan *http.Request, 4)
	bodies := make(chan string, 4)
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		bodies <- string(b)
		got <- req
	}))
	defer hook.Close()
	wh := r.create("channels", map[string]any{"name": "Ops hook", "type": "webhook", "enabled": true, "minSeverity": "warning",
		"webhook": map[string]any{"url": hook.URL + "/in", "secret": "hook-secret"}})
	nt := r.create("channels", map[string]any{"name": "Phone", "type": "ntfy", "enabled": true, "minSeverity": "info", "kinds": []string{"certificate"},
		"ntfy": map[string]any{"url": hook.URL, "topic": "wabby", "token": "ntfy-token"}})
	r.call("POST", "/channels/"+wh+"/test", nil, nil)
	req, body := <-got, <-bodies
	if req.URL.Path != "/in" || !strings.HasPrefix(req.Header.Get("X-Wabby-Signature"), "sha256=") || !strings.Contains(body, "Test message") {
		t.Errorf("webhook test: %s %v %s", req.URL.Path, req.Header, body)
	}
	r.call("POST", "/channels/"+nt+"/test", nil, nil)
	req, body = <-got, <-bodies
	if req.URL.Path != "/wabby" || req.Header.Get("Authorization") != "Bearer ntfy-token" || req.Header.Get("Title") == "" {
		t.Errorf("ntfy test: %s %v", req.URL.Path, req.Header)
	}

	// Routing: severity and kind filters decide who gets what.
	ctx := context.Background()
	r.m.notify(ctx, "info", "config", "ignored by both", "", "")
	r.m.notify(ctx, "warning", "upstream", "for the hook only", "pool app", "")
	r.m.notify(ctx, "info", "certificate", "for the phone only", "", "")
	r.m.notify(ctx, "warning", "upstream", "same again", "", "dup")
	r.m.notify(ctx, "warning", "upstream", "same again", "", "dup")
	r.m.deliveryTick(ctx)
	var deliveries []map[string]any
	r.call("GET", "/deliveries", nil, &deliveries)
	sent := map[string]string{}
	for _, d := range deliveries {
		sent[d["title"].(string)] += d["channel"].(string) + ":" + d["status"].(string) + " "
	}
	if sent["for the hook only"] != "Ops hook:sent " || sent["for the phone only"] != "Phone:sent " || sent["ignored by both"] != "" || sent["same again"] != "Ops hook:sent " {
		t.Errorf("deliveries: %v", sent)
	}
	var list struct {
		Unread int
		Items  []map[string]any
	}
	r.call("GET", "/notifications", nil, &list)
	// A machine whose disk is nearly full adds warnings of its own; they are not this test's.
	own := 0
	for _, it := range list.Items {
		if it["kind"] != "system" {
			own++
		}
	}
	if own != 4 || list.Unread != len(list.Items) {
		t.Errorf("unread: %d, of which %d from this test, want 4", list.Unread, own)
	}
	// A channel that is down is retried, then marked failed; the address is not echoed.
	hook.Close()
	r.m.notify(ctx, "critical", "engine", "while the hook is down", "", "")
	r.m.deliveryTick(ctx)
	r.call("GET", "/deliveries", nil, &deliveries)
	if deliveries[0]["status"] != "pending" || deliveries[0]["attempts"].(float64) != 1 || strings.Contains(fmt.Sprint(deliveries[0]["error"]), "/in") {
		t.Errorf("failed delivery: %v", deliveries[0])
	}
	if msg := r.fail(502, "POST", "/channels/"+wh+"/test", nil); !strings.Contains(msg, "could not be delivered") {
		t.Errorf("test against a dead hook: %s", msg)
	}
}

func TestExportImportRoundTrip(t *testing.T) {
	r := newRig(t)
	r.login()
	pool := r.create("pools", poolFor("app", "http://127.0.0.1:9"))
	r.create("sites", proxySite("App", "app.test", pool))
	var exp map[string]any
	r.call("GET", "/config/export", nil, &exp)

	other := newRig(t)
	other.login()
	var res struct{ Objects int }
	other.call("POST", "/config/import", exp, &res)
	if res.Objects != 5 { // 3 built-in profiles, the pool, the site
		t.Errorf("imported objects: %d", res.Objects)
	}
	other.publish()
	// 502 when the request itself finds the app gone, 503 once the connection check has found it.
	if resp, _ := other.edge("GET", "http://app.test/"); resp.StatusCode != 502 && resp.StatusCode != 503 {
		t.Errorf("imported site (dead upstream) answered %d, want 502 or 503", resp.StatusCode)
	}
	other.fail(400, "POST", "/config/import", map[string]any{"format": "something-else"})
}

func TestAPIDocumentAndHealth(t *testing.T) {
	r := newRig(t)
	var doc struct {
		OpenAPI string
		Paths   map[string]map[string]any
	}
	r.call("GET", "/openapi.json", nil, &doc)
	if doc.OpenAPI == "" || len(doc.Paths) < 60 || doc.Paths["/api/v1/sites/{id}"]["put"] == nil {
		t.Errorf("openapi: %d paths", len(doc.Paths))
	}
	resp, err := http.Get(r.base + "/api/healthz")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("healthz: %v", err)
	}
	resp.Body.Close()
	// Security headers on every answer, including errors and the interface itself.
	for _, p := range []string{"/", "/api/v1/nope", "/api/v1/system/state"} {
		resp, _ := http.Get(r.base + p)
		resp.Body.Close()
		h := resp.Header
		if h.Get("X-Frame-Options") != "DENY" || h.Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(h.Get("Content-Security-Policy"), "frame-ancestors 'none'") {
			t.Errorf("%s: headers %v", p, h)
		}
	}
	u, _ := url.Parse(r.base)
	_ = u
}

func TestCountryDatabaseUpload(t *testing.T) {
	r := newRig(t)
	r.login()
	if msg := r.fail(400, "PUT", "/settings/geoip", []byte("this is not a database")); !strings.Contains(msg, ".mmdb") {
		t.Errorf("bad upload: %s", msg)
	}
	if _, err := os.Stat(r.m.geoipPath()); err == nil {
		t.Errorf("a refused upload was installed")
	}
	// Country filtering cannot be switched on without a database.
	if msg := r.fail(422, "PUT", "/settings/engine", map[string]any{"geoip": true}); !strings.Contains(msg, "Upload") {
		t.Errorf("geoip without database: %s", msg)
	}
}

func TestMaintenanceModeReachesTheEngine(t *testing.T) {
	r := newRig(t)
	r.login()
	site := staticSite("Shop", "shop.test")
	site["maintenance"] = map[string]any{"enabled": true, "message": "Back at nine."}
	site["errorPage"] = map[string]any{}
	id := r.create("sites", site)
	r.publish()
	resp, body := r.edge("GET", "http://shop.test/", "Accept", "text/html")
	if resp.StatusCode != 503 || !strings.Contains(body, "Back at nine.") || !strings.Contains(body, "Down for maintenance") {
		t.Fatalf("during maintenance: %d %q", resp.StatusCode, body)
	}
	site["maintenance"] = map[string]any{"enabled": false}
	r.call("PUT", "/sites/"+id, map[string]any{"data": site}, nil)
	r.publish()
	if resp, body := r.edge("GET", "http://shop.test/"); resp.StatusCode != 200 || !strings.Contains(body, "Shop is online") {
		t.Errorf("after maintenance: %d %q", resp.StatusCode, body)
	}
	// What the engine would refuse is refused when it is saved.
	site["maintenance"] = map[string]any{"enabled": true, "allowCidrs": []string{"not an address"}}
	if msg := r.fail(422, "PUT", "/sites/"+id, map[string]any{"data": site}); !strings.Contains(msg, "not an address") {
		t.Errorf("a bad address: %s", msg)
	}
	hsts := map[string]any{"maxAgeSec": 15552000, "includeSubdomains": false, "preload": true}
	site["maintenance"] = nil
	site["tls"] = map[string]any{"enabled": true, "hsts": hsts}
	site["certMode"] = "internal"
	if msg := r.fail(422, "PUT", "/sites/"+id, map[string]any{"data": site}); !strings.Contains(msg, "preload") {
		t.Errorf("preload without subdomains: %s", msg)
	}
}

// The defaults under Settings apply to every website that has not made its own choice.
func TestWebsiteDefaults(t *testing.T) {
	r := newRig(t)
	r.login()
	site := staticSite("Shop", "shop.test")
	id := r.create("sites", site)
	r.publish()
	html := func(u string) (int, string) {
		resp, body := r.edge("GET", u, "Accept", "text/html")
		return resp.StatusCode, body
	}
	if code, body := html("http://shop.test/missing"); code != 404 || strings.Contains(body, "<html") {
		t.Fatalf("before any default: %d %q", code, body)
	}

	// The Wabby page as the default: for the website, and for a host name nobody serves.
	r.call("PUT", "/settings/engine", map[string]any{"siteDefaults": map[string]any{"redirectHttp": true, "hstsMaxAgeSec": 86400, "errorPage": map[string]any{}}}, nil)
	r.publish()
	for _, u := range []string{"http://shop.test/missing", "http://nobody.test/"} {
		if code, body := html(u); code != 404 || !strings.Contains(body, "<html") || !strings.Contains(body, "This page does not exist") {
			t.Errorf("%s with the Wabby page as default: %d %q", u, code, body)
		}
	}
	if resp, body := r.edge("GET", "http://shop.test/missing", "Accept", "application/json"); resp.StatusCode != 404 || strings.Contains(body, "<html") {
		t.Errorf("a program still gets the short text: %q", body)
	}

	// The website makes its own choice: the short text.
	site["own"] = map[string]any{"https": false, "errorPage": true}
	r.call("PUT", "/sites/"+id, map[string]any{"data": site}, nil)
	r.publish()
	if code, body := html("http://shop.test/missing"); code != 404 || strings.Contains(body, "<html") {
		t.Errorf("the website's own short text: %d %q", code, body)
	}

	// Back to the default, which is now a page of the administrator's own.
	site["own"] = map[string]any{"https": false, "errorPage": false}
	r.call("PUT", "/sites/"+id, map[string]any{"data": site}, nil)
	r.call("PUT", "/settings/engine", map[string]any{"siteDefaults": map[string]any{"errorPage": map[string]any{"html": "<p>ours {{status}}</p>"}}}, nil)
	r.publish()
	if code, body := html("http://shop.test/missing"); code != 404 || body != "<p>ours 404</p>" {
		t.Errorf("the default page of our own: %d %q", code, body)
	}
	big := strings.Repeat("x", 64<<10+1)
	if msg := r.fail(422, "PUT", "/settings/engine", map[string]any{"siteDefaults": map[string]any{"errorPage": map[string]any{"html": big}}}); !strings.Contains(msg, "64 KB") {
		t.Errorf("a page that is too large: %s", msg)
	}
}

func TestSiteDefaultsAndOwnChoice(t *testing.T) {
	on := config.SiteTLS{Enabled: true, RedirectHTTP: true}
	d := SiteDefaults{RedirectHTTP: false, HSTS: true, HSTSMaxAgeSec: 86400, ErrorPage: &config.ErrorPage{}}
	ownHSTS := &config.HSTS{MaxAgeSec: 5, IncludeSubdomains: true}
	for _, c := range []struct {
		name     string
		site     SiteRes
		redirect bool
		hsts     int // max-age, 0 for none
		page     bool
	}{
		{"saved before there were defaults, with the old starting values", SiteRes{TLS: on}, false, 86400, true},
		{"saved before, redirect was off", SiteRes{TLS: config.SiteTLS{Enabled: true}}, false, 0, true},
		{"saved before, with its own HSTS and page", SiteRes{TLS: config.SiteTLS{Enabled: true, RedirectHTTP: true, HSTS: ownHSTS}, ErrorPage: &config.ErrorPage{HTML: "x"}}, true, 5, true},
		{"follows the defaults whatever it holds", SiteRes{TLS: config.SiteTLS{Enabled: true, RedirectHTTP: true, HSTS: ownHSTS}, Own: &SiteOwn{}}, false, 86400, true},
		{"its own choice: short text, no HSTS", SiteRes{TLS: on, Own: &SiteOwn{HTTPS: true, ErrorPage: true}}, true, 0, false},
		{"without HTTPS there is nothing to redirect to", SiteRes{Own: &SiteOwn{}}, false, 0, true},
	} {
		tls, page := c.site.effective(d)
		hsts := 0
		if tls.HSTS != nil {
			hsts = tls.HSTS.MaxAgeSec
		}
		if tls.RedirectHTTP != c.redirect || hsts != c.hsts || (page != nil) != c.page {
			t.Errorf("%s: redirect %v, HSTS %d, page %v", c.name, tls.RedirectHTTP, hsts, page != nil)
		}
	}
	// With the starting defaults a website from an older version behaves exactly as before.
	for _, s := range []SiteRes{{TLS: on}, {TLS: config.SiteTLS{Enabled: true}}, {TLS: config.SiteTLS{Enabled: true, RedirectHTTP: true, HSTS: ownHSTS}, ErrorPage: &config.ErrorPage{}}, {}} {
		tls, page := s.effective(defaultSiteDefaults())
		if tls.RedirectHTTP != s.TLS.RedirectHTTP || tls.HSTS != s.TLS.HSTS || page != s.ErrorPage {
			t.Errorf("an update changed a website: %+v became %+v", s.TLS, tls)
		}
	}
}

// A website that only passes requests on keeps no folder with a starter page.
func TestUnusedSiteFoldersAreRemoved(t *testing.T) {
	r := newRig(t)
	r.login()
	away := []map[string]any{{"match": map[string]any{"path": "/", "pathType": "prefix"},
		"action": map[string]any{"type": "redirect", "redirect": map[string]any{"to": "https://example.com", "code": 302}}}}
	ctx := context.Background()
	folder := func(id string) bool {
		_, err := os.Stat(r.m.siteDir(id))
		return err == nil
	}
	plain, kept := staticSite("Plain", "plain.test"), staticSite("Kept", "kept.test")
	plainID, keptID := r.create("sites", plain), r.create("sites", kept)
	r.publish()
	if err := os.WriteFile(filepath.Join(r.m.siteDir(keptID), "releases", "1", "mine.txt"), []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	plain["routes"], kept["routes"] = away, away
	r.call("PUT", "/sites/"+plainID, map[string]any{"data": plain}, nil)
	r.call("PUT", "/sites/"+keptID, map[string]any{"data": kept}, nil)

	r.m.removeUnusedSiteFolders(ctx)
	if !folder(plainID) {
		t.Fatal("the folder went while the running configuration still serves it")
	}
	r.publish()
	r.m.removeUnusedSiteFolders(ctx)
	if folder(plainID) {
		t.Error("the untouched starter folder of a website without files is still there")
	}
	if !folder(keptID) {
		t.Error("a folder with a file of the administrator's was removed")
	}
	// The website gets files again: a new folder, named after it.
	plain["routes"] = staticSite("Plain", "plain.test")["routes"]
	r.call("PUT", "/sites/"+plainID, map[string]any{"data": plain}, nil)
	r.publish()
	if resp, body := r.edge("GET", "http://plain.test/"); resp.StatusCode != 200 || !strings.Contains(body, "Plain is online") {
		t.Errorf("files again: %d %q", resp.StatusCode, body)
	}
}

// The certificate screens complete the certificate authority account in place.
func TestCertificateAccount(t *testing.T) {
	r := newRig(t)
	r.login()
	var acc struct {
		Ready, EmailSet, AgreeTos, CanEdit bool
		Email                              string
	}
	r.call("GET", "/certificates/account", nil, &acc)
	if acc.Ready || acc.EmailSet || acc.AgreeTos || !acc.CanEdit {
		t.Fatalf("a fresh install: %+v", acc)
	}
	if msg := r.fail(422, "PUT", "/certificates/account", map[string]any{"email": "not an address", "agreeTos": true}); !strings.Contains(msg, "email") {
		t.Errorf("a bad address: %s", msg)
	}
	if msg := r.fail(422, "PUT", "/certificates/account", map[string]any{"email": "me@example.com", "agreeTos": false}); !strings.Contains(msg, "terms") {
		t.Errorf("without the terms: %s", msg)
	}
	r.call("PUT", "/certificates/account", map[string]any{"email": " me@example.com ", "agreeTos": true}, nil)
	r.call("GET", "/certificates/account", nil, &acc)
	if !acc.Ready || acc.Email != "me@example.com" {
		t.Errorf("after saving: %+v", acc)
	}
	// It is the same setting the Settings page shows, and the rest of the settings is untouched.
	var st Settings
	r.call("GET", "/settings", nil, &st)
	if st.ACME.Email != "me@example.com" || !st.ACME.AgreeTOS || st.ACME.Directory != "letsencrypt" || st.SessionHours == 0 {
		t.Errorf("settings: %+v", st.ACME)
	}

	// Someone who may not change it still learns whether it is ready, but not the address.
	r.call("POST", "/users", map[string]any{"username": "olivia", "role": "operator", "password": "operator password 1"}, nil)
	r.loginAs("olivia", "operator password 1")
	acc.Email = ""
	r.call("GET", "/certificates/account", nil, &acc)
	if !acc.Ready || acc.CanEdit || acc.Email != "" {
		t.Errorf("for an operator: %+v", acc)
	}
	r.fail(403, "PUT", "/certificates/account", map[string]any{"email": "x@example.com", "agreeTos": true})
}

func TestTopListsAndLiveLogSurviveAnEngineRestart(t *testing.T) {
	r := newRig(t)
	r.login()
	r.create("sites", staticSite("Kept", "kept.test"))
	r.publish()
	for i := 0; i < 4; i++ {
		if resp, _ := r.edge("GET", "http://kept.test/", "User-Agent", "Mozilla/5.0 test"); resp.StatusCode != 200 {
			t.Fatalf("request %d: %d", i, resp.StatusCode)
		}
	}
	type top struct {
		Sample   int64
		Paths    []map[string]any
		Statuses []map[string]any
	}
	waitFor(t, "the engine connection", func() bool { return r.m.engineOnline.Load() })
	sample := func() int64 {
		r.m.collect(context.Background())
		var tp top
		r.call("GET", "/insights/top?range=1h", nil, &tp)
		return tp.Sample
	}
	waitFor(t, "the four requests in the top lists", func() bool { return sample() == 4 })

	// Restart the engine on the same state and log folders, as an update does.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	r.eng.Shutdown(ctx)
	cancel()
	r.startEngine("state")
	// The live log is filled again from the log file.
	var logs struct{ Entries []map[string]any }
	waitFor(t, "the live log of the new engine", func() bool {
		logs.Entries = nil
		code, body, _ := r.do("GET", "/logs", nil)
		return code == 200 && json.Unmarshal(body, &logs) == nil && len(logs.Entries) >= 4
	})
	// Those entries are not counted a second time, and new requests are.
	if n := sample(); n != 4 {
		t.Fatalf("after the restart the top lists count %d requests, want 4", n)
	}
	if resp, _ := r.edge("GET", "http://kept.test/", "User-Agent", "Mozilla/5.0 test"); resp.StatusCode != 200 {
		t.Fatalf("request after restart: %d", resp.StatusCode)
	}
	waitFor(t, "the new request in the top lists", func() bool { return sample() == 5 })
	var tp top
	r.call("GET", "/insights/top?range=24h", nil, &tp)
	if len(tp.Paths) == 0 || tp.Paths[0]["key"] != "kept.test/" || len(tp.Statuses) == 0 || tp.Statuses[0]["key"] != "200" {
		t.Errorf("top lists: %+v", tp)
	}
}

// A request is logged when it ends, with the time it began. A slow one must count like the others.
func TestTopListsCountSlowRequests(t *testing.T) {
	r := newRig(t)
	r.login()
	begun, end := make(chan bool), make(chan bool)
	app := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/slow" {
			begun <- true
			<-end
		}
	}))
	defer app.Close()
	r.create("sites", proxySite("App", "app.test", r.create("pools", poolFor("App", app.URL))))
	r.publish()
	waitFor(t, "the engine connection", func() bool { return r.m.engineOnline.Load() })
	paths := func() (out []string) {
		r.m.collect(context.Background())
		var tp struct{ Paths []struct{ Key string } }
		r.call("GET", "/insights/top?range=1h", nil, &tp)
		for _, p := range tp.Paths {
			out = append(out, p.Key)
		}
		return out
	}
	done := make(chan bool)
	go func() { r.edge("GET", "http://app.test/slow"); done <- true }()
	<-begun
	r.edge("GET", "http://app.test/fast")
	waitFor(t, "the fast request", func() bool { return slices.Contains(paths(), "app.test/fast") })
	end <- true
	<-done
	waitFor(t, "the slow request", func() bool { return slices.Contains(paths(), "app.test/slow") })
}

func TestCacheSettingsAndClear(t *testing.T) {
	r := newRig(t)
	r.login()
	var hits atomic.Int64
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Cache-Control", "max-age=600")
		fmt.Fprintf(w, "%s #%d", req.URL.Path, hits.Add(1))
	}))
	defer up.Close()
	poolID := r.create("pools", poolFor("App", up.URL))
	cached := func(name, domain string) map[string]any {
		s := proxySite(name, domain, poolID)
		s["routes"].([]map[string]any)[0]["action"].(map[string]any)["proxy"].(map[string]any)["cache"] = map[string]any{"ttlSec": 0}
		return s
	}
	shopID := r.create("sites", cached("Shop", "shop.test"))
	r.create("sites", cached("Blog", "blog.test"))

	// Settings are checked, and reach the engine when published.
	if msg := r.fail(422, "PUT", "/settings/engine", map[string]any{"cacheMaxAgeHours": 0}); !strings.Contains(msg, "kept") {
		t.Errorf("max age 0: %s", msg)
	}
	if msg := r.fail(422, "PUT", "/settings/engine", map[string]any{"cacheMaxObjectMB": 5000}); !strings.Contains(msg, "largest") {
		t.Errorf("largest answer 5000 MB: %s", msg)
	}
	r.call("PUT", "/settings/engine", map[string]any{"cacheDiskMB": 64, "cacheMaxObjectMB": 16, "cacheMaxAgeHours": 2}, nil)
	r.publish()
	var st control.CacheStatus
	r.call("GET", "/cache", nil, &st)
	if !st.DiskOn || st.DiskMaxBytes != 64<<20 {
		t.Fatalf("cache after publishing the disk setting: %+v", st)
	}

	fill := func() {
		for _, u := range []string{"http://shop.test/a", "http://shop.test/img/1", "http://shop.test/img/2", "http://blog.test/a"} {
			r.edge("GET", u)
		}
		waitFor(t, "the answers on disk", func() bool { r.call("GET", "/cache", nil, &st); return st.DiskEntries == 4 })
	}
	cleared := func(body map[string]any) int {
		var res struct{ Removed int }
		r.call("POST", "/cache/clear", body, &res)
		return res.Removed
	}
	fill()
	if n := cleared(map[string]any{"address": "https://SHOP.test/img/"}); n != 2 {
		t.Errorf("clear shop.test/img/: %d removed, want 2", n)
	}
	if n := cleared(map[string]any{"siteId": shopID}); n != 1 {
		t.Errorf("clear the shop: %d removed, want 1", n)
	}
	if resp, _ := r.edge("GET", "http://blog.test/a"); resp.Header.Get("X-Cache") != "HIT" {
		t.Errorf("the blog lost its answer: %q", resp.Header.Get("X-Cache"))
	}
	if n := cleared(map[string]any{}); n != 1 {
		t.Errorf("clear everything: %d removed, want 1", n)
	}
	if msg := r.fail(422, "POST", "/cache/clear", map[string]any{"siteId": "nope"}); !strings.Contains(msg, "website") {
		t.Errorf("unknown website: %s", msg)
	}
	var audit struct{ Items []map[string]any }
	r.call("GET", "/audit?area=cache", nil, &audit)
	if len(audit.Items) != 3 || !strings.Contains(fmt.Sprint(audit.Items[0]), "Cache cleared for all websites: 1 answer removed") {
		t.Errorf("clearing in the audit log: %v", audit.Items)
	}
}

func TestSplitAddress(t *testing.T) {
	for in, want := range map[string][2]string{
		"shop.test":                   {"shop.test", ""},
		"shop.test/":                  {"shop.test", ""},
		"https://Shop.Test:8443/img/": {"shop.test", "/img/"},
		"shop.test/page?id=1":         {"shop.test", "/page?id=1"},
	} {
		h, p, ok := splitAddress(in)
		if !ok || h != want[0] || p != want[1] {
			t.Errorf("%q: %q %q %v, want %q %q", in, h, p, ok, want[0], want[1])
		}
	}
	for _, bad := range []string{"", "https://", "a b/c", "user@host"} {
		if _, _, ok := splitAddress(bad); ok {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestConsoleThroughAWebsite(t *testing.T) {
	r := newRig(t)
	r.login()
	site := map[string]any{"name": "Wabby console", "enabled": true, "type": "console", "domains": []string{"console.test"}, "accessLog": true,
		"tls": map[string]any{"enabled": true, "redirectHttp": true}, "certMode": "internal",
		"routes": []map[string]any{{"match": map[string]any{"path": "/", "pathType": "prefix"},
			"action": map[string]any{"type": "console", "console": map[string]any{}}}}}
	siteID := r.create("sites", site)
	r.publish()
	r.m.certificateTick(context.Background())
	waitFor(t, "the engine to get the certificate", func() bool { return len(r.eng.Status().Certificates) == 1 })

	// A browser at https://console.test, as the engine sees it.
	jar, _ := cookiejar.New(nil)
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "tcp", r.eng.Addr("https"))
	}, TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}
	defer tr.CloseIdleConnections()
	browser := &http.Client{Transport: tr, Jar: jar, Timeout: 10 * time.Second}
	send := func(method, path string, body any, hdr ...string) (*http.Response, []byte) {
		t.Helper()
		var rd io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, "https://console.test/api/v1"+path, rd)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "https://console.test")
		for i := 0; i+1 < len(hdr); i += 2 {
			req.Header.Set(hdr[i], hdr[i+1])
		}
		resp, err := browser.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		out, _ := io.ReadAll(resp.Body)
		return resp, out
	}
	// A forged address from the visitor is not believed; the engine's own is.
	resp, body := send("POST", "/auth/login", map[string]string{"username": testAdmin, "password": testPassword},
		"X-Real-IP", "203.0.113.66", "X-Forwarded-For", "203.0.113.66")
	if resp.StatusCode != 200 {
		t.Fatalf("sign-in through the website: %d %s", resp.StatusCode, body)
	}
	secure := false
	for _, c := range resp.Cookies() {
		secure = secure || c.Secure
	}
	if !secure {
		t.Error("the session cookie over HTTPS through the website is not Secure")
	}
	var login struct{ CSRF string }
	json.Unmarshal(body, &login)
	resp, body = send("GET", "/auth/sessions", nil)
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"ip":"127.0.0.1"`) || strings.Contains(string(body), "203.0.113.66") {
		t.Errorf("sessions through the website: %d %s", resp.StatusCode, body)
	}
	// Passkeys can be offered at this address: HTTPS and a name.
	resp, body = send("POST", "/auth/passkeys/options", map[string]string{"password": testPassword}, "X-CSRF-Token", login.CSRF)
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"id":"console.test"`) {
		t.Errorf("passkey options through the website: %d %s", resp.StatusCode, body)
	}

	// Only an administrator may set such a website up.
	r.call("POST", "/users", map[string]any{"username": "op", "password": "operator password 123", "role": "operator"}, nil)
	r.loginAs("op", "operator password 123")
	if msg := r.fail(403, "POST", "/sites", map[string]any{"data": site}); !strings.Contains(msg, "administrator") {
		t.Errorf("operator creating a console website: %s", msg)
	}
	var cur Resource
	r.call("GET", "/sites/"+siteID, nil, &cur)
	if msg := r.fail(403, "PUT", "/sites/"+siteID, map[string]any{"version": cur.Version, "data": cur.Data}); !strings.Contains(msg, "administrator") {
		t.Errorf("operator changing the console website: %s", msg)
	}
}

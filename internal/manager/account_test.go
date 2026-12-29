package manager

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// me is the signed-in user.
func (r *rig) me() (u User) {
	r.t.Helper()
	var out struct {
		CSRF string
		User User
	}
	r.call("GET", "/auth/me", nil, &out)
	if out.CSRF != "" {
		r.csrf = out.CSRF
	}
	return out.User
}

// ssoRig has single sign-on configured. The administrator is signed in.
func ssoRig(t *testing.T, defaultRole string) (*rig, *fakeIdP) {
	r := newRig(t)
	idp := newFakeIdP(t)
	r.login()
	r.call("PUT", "/settings", map[string]any{"oidc": map[string]any{"enabled": true, "issuer": idp.srv.URL, "clientId": "wabby", "clientSecret": "idp-secret",
		"defaultRole": defaultRole, "adminEmails": []string{"boss@example.com"}}}, nil)
	return r, idp
}

func verifiedAs(sub, email string) map[string]any {
	return map[string]any{"sub": sub, "email": email, "email_verified": true}
}

// Single sign-on links an account by its email address, so a new address is a new way in.
func TestOwnEmailNeedsThePassword(t *testing.T) {
	r, idp := ssoRig(t, "")
	r.call("POST", "/users", map[string]any{"username": "olivia", "role": "operator", "email": " Olivia@Example.com ", "password": olivPassword}, nil)
	r.loginAs("olivia", olivPassword)
	if got := r.me().Email; got != "Olivia@Example.com" {
		t.Errorf("the address is stored as %q", got)
	}
	var tok struct{ Token string }
	r.call("POST", "/tokens", map[string]any{"name": "ci", "role": "viewer"}, &tok)
	evil := map[string]any{"firstName": "O", "email": "evil@example.com", "theme": "dark"}

	bearer := []string{"Authorization", "Bearer " + tok.Token}
	if code, raw, _ := r.do("PUT", "/auth/profile", evil, bearer...); code != 403 || !contains(string(raw), "token") {
		t.Errorf("a token changed the address: %d %s", code, raw)
	}
	evil["password"] = olivPassword
	if code, _, _ := r.do("PUT", "/auth/profile", evil, bearer...); code != 403 {
		t.Errorf("a token that knows the password: %d", code)
	}
	if code, raw, _ := r.do("PUT", "/auth/profile", map[string]any{"firstName": "Olivia", "email": "olivia@example.com", "theme": "dark"}, bearer...); code != 200 {
		t.Errorf("a token that leaves the address: %d %s", code, raw)
	}
	delete(evil, "password")
	if msg := r.fail(422, "PUT", "/auth/profile", evil); !contains(msg, "password:") {
		t.Errorf("without the password: %s", msg)
	}
	evil["password"] = "not her password"
	r.fail(422, "PUT", "/auth/profile", evil)

	// Whoever tried has not taken the account with their own single sign-on.
	browser, csrf := r.client.Jar, r.csrf
	r.signedOut()
	idp.claims = verifiedAs("u-evil", "evil@example.com")
	if loc := idp.signIn(r); !strings.Contains(loc, "error=") {
		t.Fatalf("the account was taken over: %s", loc)
	}
	r.client.Jar, r.csrf = browser, csrf

	// The same address in another spelling, none at all, a new name: no password.
	r.call("PUT", "/auth/profile", map[string]any{"firstName": "Olivia", "email": " OLIVIA@example.com ", "theme": "dark"}, nil)
	r.call("PUT", "/auth/profile", map[string]any{"firstName": "Olivia", "theme": "light"}, nil)
	if u := r.me(); u.Email != "OLIVIA@example.com" || u.Theme != "light" {
		t.Errorf("after harmless changes: %+v", u)
	}
	r.call("PUT", "/auth/profile", map[string]any{"firstName": "Olivia", "email": "new@example.com", "password": olivPassword}, nil)
	if got := r.me().Email; got != "new@example.com" {
		t.Errorf("with the password: %q", got)
	}

	// Guessing is limited.
	evil["password"] = "a guess"
	for range 5 {
		r.fail(422, "PUT", "/auth/profile", evil)
	}
	evil["password"] = olivPassword
	r.fail(429, "PUT", "/auth/profile", evil)
}

func TestSingleSignOnLinksOnlyTheRightAccount(t *testing.T) {
	r, idp := ssoRig(t, "")
	for name, email := range map[string]string{"kim": "kim@example.com", "twin1": "twins@example.com", "twin2": "Twins@Example.com"} {
		r.call("POST", "/users", map[string]any{"username": name, "role": "admin", "email": email, "password": "a long password 12"}, nil)
	}
	linked := func() (n int) {
		r.m.db.QueryRow("SELECT COUNT(*) FROM users WHERE oidc_subject <> ''").Scan(&n)
		return n
	}
	r.signedOut()
	// U+212A, the Kelvin sign, turns into a k in small letters. It is another address.
	idp.claims = verifiedAs("u-evil", "\u212Aim@example.com")
	if loc := idp.signIn(r); !strings.Contains(loc, "error=") || linked() != 0 {
		t.Errorf("a look-alike letter: %s", loc)
	}
	idp.claims = verifiedAs("u-twin", "twins@example.com")
	if loc := idp.signIn(r); !strings.Contains(loc, "error=") || linked() != 0 {
		t.Errorf("two accounts with the address: %s", loc)
	}
	idp.claims = verifiedAs("u-kim", "Kim@Example.com")
	if loc := idp.signIn(r); loc != "/" {
		t.Fatalf("kim: %s", loc)
	}
	var who, detail string
	r.m.db.QueryRow("SELECT object_name, detail FROM audit_events WHERE action = 'user.sso' AND result = 'ok'").Scan(&who, &detail)
	if who != "kim" || !contains(detail, "kim@example.com") {
		t.Errorf("the link in the audit log: %q %q", who, detail)
	}
}

func TestAdminByEmailIsNotTricked(t *testing.T) {
	r, idp := ssoRig(t, "viewer")
	r.signedOut()
	// U+017F, the long s, equals an s when letter case is ignored.
	idp.claims = verifiedAs("u-evil", "bo\u017Fs@example.com")
	if loc := idp.signIn(r); loc != "/" {
		t.Fatal(loc)
	}
	if u := r.me(); u.Role != roleViewer {
		t.Errorf("a look-alike of an administrator's address got the role %s", u.Role)
	}
}

// The page for other users is no way around the questions of the Account page.
func TestOwnAccountOnTheUsersPage(t *testing.T) {
	r := newRig(t)
	r.login()
	var other User
	r.call("POST", "/users", map[string]any{"username": "anna", "role": "admin", "password": annaPassword}, &other)
	own := "/users/" + r.me().ID
	for _, body := range []map[string]any{{"password": "a brand new password"}, {"email": "evil@example.com"}, {"resetTOTP": true}} {
		if msg := r.fail(409, "PUT", own, body); !contains(msg, "Account page") {
			t.Errorf("%v: %s", body, msg)
		}
	}
	if msg := r.fail(409, "DELETE", own, nil); !contains(msg, "Account page") {
		t.Errorf("delete: %s", msg)
	}
	// The form sends every field: what did not change does not matter.
	r.call("PUT", own, map[string]any{"firstName": "Ada", "email": "", "password": "", "resetTOTP": false}, nil)
	r.call("PUT", "/users/"+other.ID, map[string]any{"email": "anna@example.com", "password": "another password 12", "resetTOTP": true}, nil)

	// Automation with an administrator's token works as before.
	var tok struct{ Token string }
	r.call("POST", "/tokens", map[string]any{"name": "ci", "role": "admin"}, &tok)
	if code, raw, _ := r.do("PUT", own, map[string]any{"email": "admin@example.com"}, "Authorization", "Bearer "+tok.Token); code != 200 {
		t.Errorf("token: %d %s", code, raw)
	}
	r.call("DELETE", "/users/"+other.ID, nil, nil)
}

func TestDeletingYourselfIsLimited(t *testing.T) {
	r := newRig(t)
	r.login()
	r.call("POST", "/users", map[string]any{"username": "olivia", "role": "operator", "password": olivPassword}, nil)
	r.loginAs("olivia", olivPassword)
	r.fail(422, "DELETE", "/auth/account", map[string]string{"password": ""}) // forgotten, not guessed
	for range 5 {
		r.fail(422, "DELETE", "/auth/account", map[string]string{"password": "a guess"})
	}
	r.fail(429, "DELETE", "/auth/account", map[string]string{"password": olivPassword})
	r.m.limiter = newLoginLimiter()
	r.call("DELETE", "/auth/account", map[string]string{"password": olivPassword}, nil)
}

func TestRequestsOfOtherWebsites(t *testing.T) {
	r := newRig(t, func(o *Options) { o.TrustedProxies = []string{"127.0.0.0/8"} })
	host := strings.TrimPrefix(r.base, "http://")
	login := map[string]string{"username": testAdmin, "password": testPassword}
	r.login()
	// One session for all cases, which are about the origin: it counts over HTTP and HTTPS.
	r.m.db.Exec("UPDATE sessions SET secure = 1")
	for _, c := range []struct {
		name string
		want bool
		hdr  []string
	}{
		{"no Origin, as curl", true, nil},
		{"the page itself", true, []string{"Origin", "http://" + host, "Sec-Fetch-Site", "same-origin"}},
		{"the page itself over HTTPS", true, []string{"Origin", "https://" + host, "X-Forwarded-Proto", "https", "Sec-Fetch-Site", "same-origin"}},
		// A proxy that Wabby was not told about ends HTTPS: the console believes it is on plain HTTP.
		{"HTTPS the console does not know of", true, []string{"Origin", "https://" + host, "Sec-Fetch-Site", "same-origin"}},
		{"the same name over plain HTTP", false, []string{"Origin", "http://" + host, "X-Forwarded-Proto", "https"}},
		{"the same, where only the browser knows", false, []string{"Origin", "http://" + host, "Sec-Fetch-Site", "cross-site"}},
		{"a neighbour", false, []string{"Origin", "http://" + host, "Sec-Fetch-Site", "same-site"}},
		{"another website", false, []string{"Origin", "https://evil.example"}},
		{"a sandboxed page", false, []string{"Origin", "null"}},
		{"no Origin, but the browser says so", false, []string{"Sec-Fetch-Site", "cross-site"}},
	} {
		if code, raw, _ := r.do("PUT", "/auth/profile", map[string]string{"theme": "dark"}, c.hdr...); code == 200 != c.want || !c.want && code != 403 {
			t.Errorf("%s: write %d %s", c.name, code, raw)
		}
		jar, csrf := r.client.Jar, r.csrf
		r.signedOut()
		if code, raw, _ := r.do("POST", "/auth/login", login, c.hdr...); code == 200 != c.want || !c.want && code != 403 {
			t.Errorf("%s: sign-in %d %s", c.name, code, raw)
		}
		r.client.Jar, r.csrf = jar, csrf
	}

	// Passkeys.
	r.base = strings.Replace(r.base, "127.0.0.1", "localhost", 1)
	if code, _, _ := r.do("POST", "/auth/passkey/options", map[string]any{}, "Origin", r.base, "X-Forwarded-Proto", "https"); code != 403 {
		t.Errorf("passkey over plain HTTP at an HTTPS console: %d", code)
	}
	if code, _, _ := r.do("POST", "/auth/passkey", map[string]any{"state": "x"}, "Origin", r.base, "Sec-Fetch-Site", "cross-site"); code != 403 {
		t.Errorf("passkey from another site: %d", code)
	}
}

func TestVisitorRequestsOfOtherWebsites(t *testing.T) {
	s := signInRig(t)
	s.joined("jane", s.family)
	try := map[string]string{"username": "jane", "password": visitorPassword}
	for name, hdr := range map[string][]string{"plain HTTP": {"Origin", "http://login.test"}, "a neighbour": {"Sec-Fetch-Site", "same-site"}} {
		if code, out := s.person().api("POST", "/s/password", try, hdr...); code != 403 {
			t.Errorf("%s: %d %v", name, code, out)
		}
	}
	if code, out := s.person().api("POST", "/s/password", try, "Sec-Fetch-Site", "same-origin"); code != 200 {
		t.Errorf("the page itself: %d %v", code, out)
	}
}

// Codes are asked after a password. Who has none gets nothing from them, and must not be stuck.
func TestAccountWithoutAPassword(t *testing.T) {
	r, idp := ssoRig(t, "viewer")
	r.setUpCodes()
	admin, adminCSRF := r.client.Jar, r.csrf
	r.signedOut()
	idp.claims = verifiedAs("u-sam", "sam@example.com")
	if loc := idp.signIn(r); loc != "/" {
		t.Fatal(loc)
	}
	sam := r.me()
	if sam.HasPassword {
		t.Fatal("sam has a password")
	}
	if msg := r.fail(409, "POST", "/auth/totp/setup", nil); !contains(msg, "no password") {
		t.Errorf("setup: %s", msg)
	}
	if msg := r.fail(409, "PUT", "/auth/password", map[string]string{"current": "", "new": "a brand new password"}); !contains(msg, "no password") {
		t.Errorf("password: %s", msg)
	}
	// Set up with an older version, and then required by an administrator.
	r.m.db.Exec("UPDATE users SET totp_enabled = 1, totp_secret = 'x' WHERE id = ?", sam.ID)
	browser, csrf := r.client.Jar, r.csrf
	r.client.Jar, r.csrf = admin, adminCSRF
	r.requireTwoFactor("everyone")
	r.client.Jar, r.csrf = browser, csrf
	r.call("POST", "/auth/totp/disable", map[string]string{}, nil)
	// A session from before Wabby knew how it was signed in.
	r.m.db.Exec("UPDATE sessions SET method = '' WHERE user_id = ?", sam.ID)
	if r.needsSetup() {
		t.Error("sent to a setup that is refused")
	}
	r.call("GET", "/sites", nil, nil)
	r.call("DELETE", "/auth/account", map[string]string{}, nil)
}

func TestTwoFactorSetupAsksForThePassword(t *testing.T) {
	r := twoFactorRig(t)
	admin, adminCSRF := r.client.Jar, r.csrf
	r.signedOut()
	r.loginAs("anna", annaPassword)
	for _, pw := range []string{"", "a guess"} {
		if msg := r.fail(422, "POST", "/auth/totp/setup", map[string]string{"password": pw}); !contains(msg, "password:") {
			t.Errorf("%q: %s", pw, msg)
		}
	}
	r.fail(422, "POST", "/auth/totp/setup", nil)
	r.call("POST", "/auth/totp/setup", map[string]string{"password": annaPassword}, nil)

	anna, annaCSRF := r.client.Jar, r.csrf
	r.client.Jar, r.csrf = admin, adminCSRF
	r.requireTwoFactor("admins")
	r.client.Jar, r.csrf = anna, annaCSRF
	// She has just typed it to sign in. An hour later somebody else may be at her screen.
	r.call("POST", "/auth/totp/setup", nil, nil)
	r.m.db.Exec("UPDATE sessions SET created_at = ?", time.Now().Add(-time.Hour).UTC().Format(time.RFC3339Nano))
	r.fail(422, "POST", "/auth/totp/setup", nil)
	r.call("POST", "/auth/totp/setup", map[string]string{"password": annaPassword}, nil)
}

func TestTextIsCutBetweenLetters(t *testing.T) {
	for _, c := range []struct {
		in   string
		n    int
		want string
	}{{"abc", 3, "abc"}, {"abcd", 3, "abc"}, {"aé", 2, "a"}, {"aéb", 3, "aé"}, {"日本", 5, "日"}, {"日本", 2, ""}, {"a😀", 4, "a"}, {"\x80\x80\x80\x80\x80\x80", 5, "\x80\x80\x80\x80\x80"}} {
		if got := truncate(c.in, c.n); got != c.want {
			t.Errorf("truncate(%q, %d) = %q, want %q", c.in, c.n, got, c.want)
		}
	}
	// The field in the browser takes 60 characters, however many bytes they are.
	arabic := strings.Repeat("مفتاح", 12)
	if got := cleanPasskeyName(arabic); got != arabic {
		t.Errorf("60 letters were cut to %d", utf8.RuneCountInString(got))
	}
	if got := cleanPasskeyName(strings.Repeat("a", 59) + "😀"); got != strings.Repeat("a", 59) {
		t.Errorf("half an emoji: %q", got)
	}
	if got := cleanPasskeyName(strings.Repeat("é", 61)); got != strings.Repeat("é", 60) {
		t.Errorf("61 letters: %q", got)
	}
}

func TestBackupUploadSaysWhatWentWrong(t *testing.T) {
	r := newRig(t)
	r.login()
	left := func() int {
		files, _ := os.ReadDir(filepath.Join(r.dir, "data", "backups"))
		var rows int
		r.m.db.QueryRow("SELECT COUNT(*) FROM backups").Scan(&rows)
		return len(files) + rows
	}
	for _, body := range []string{"no", "this is something else"} {
		if msg := r.fail(400, "POST", "/backups/upload", []byte(body)); !contains(msg, "not a Wabby backup") {
			t.Errorf("%q: %s", body, msg)
		}
	}

	// The marker decides, before the rest is on its way.
	pr, pw := io.Pipe()
	defer pw.Close()
	go pw.Write([]byte("this is something else"))
	late := time.AfterFunc(5*time.Second, func() { pw.CloseWithError(io.ErrClosedPipe) })
	defer late.Stop()
	req, _ := http.NewRequest("POST", r.base+"/api/v1/backups/upload", pr)
	req.ContentLength = 1 << 30
	req.Header.Set("X-CSRF-Token", r.csrf)
	if resp, err := r.client.Do(req); err != nil {
		t.Errorf("a large file of another kind is taken to the end: %v", err)
	} else {
		resp.Body.Close()
		if resp.StatusCode != 400 {
			t.Errorf("a large file of another kind: %d", resp.StatusCode)
		}
	}

	// The connection breaks half-way. The browser half stays open to hear the answer.
	u, _ := url.Parse(r.base)
	conn, err := net.Dial("tcp", u.Host)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	io.WriteString(conn, "POST /api/v1/backups/upload HTTP/1.1\r\nHost: "+u.Host+"\r\nX-CSRF-Token: "+r.csrf+"\r\nCookie: "+
		r.m.sessionCookie()+"="+r.client.Jar.Cookies(u)[0].Value+"\r\nContent-Length: "+strconv.Itoa(1000)+"\r\n\r\n"+backupMagic+"half")
	conn.(*net.TCPConn).CloseWrite()
	conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !contains(string(raw), "interrupted") || contains(string(raw), "not a Wabby backup") {
		t.Errorf("a broken connection: %d %s", resp.StatusCode, raw)
	}
	if n := left(); n != 0 {
		t.Errorf("%d files and entries of failed uploads are left", n)
	}

	var b Backup
	r.call("POST", "/backups/upload", []byte(backupMagic+"the rest"), &b)
	got, _ := os.ReadFile(filepath.Join(r.dir, "data", "backups", b.File))
	if !bytes.Equal(got, []byte(backupMagic+"the rest")) || b.Size != int64(len(got)) || b.Checksum != sha256hex(string(got)) {
		t.Errorf("stored: %+v %q", b, got)
	}
}

func TestBackupUploadProblems(t *testing.T) {
	full, err := os.OpenFile("/dev/full", os.O_WRONLY, 0)
	if err != nil {
		t.Skip("needs /dev/full")
	}
	defer full.Close()
	_, err = full.Write([]byte("x"))
	if msg := uploadProblem(err).Error(); !contains(msg, "disk", "full") {
		t.Errorf("a full disk: %s", msg)
	}
	other := &fs.PathError{Op: "write", Path: "x", Err: fs.ErrPermission}
	if uploadProblem(other) != error(other) {
		t.Error("another problem of the disk is not logged")
	}
	if _, ok := uploadProblem(&http.MaxBytesError{}).(*http.MaxBytesError); !ok {
		t.Error("the limit is not reported as the limit")
	}
	if b, _ := json.Marshal(uploadProblem(io.ErrUnexpectedEOF)); !contains(string(b), "interrupted") {
		t.Errorf("a broken connection: %s", b)
	}
}

// Somebody who is no administrator can write any address into their own account. It must not keep
// its real owner out, and must not give the account to them either.
func TestSelfChosenEmailIsNotLinked(t *testing.T) {
	r, idp := ssoRig(t, "viewer")
	r.call("POST", "/users", map[string]any{"username": "olivia", "role": "operator", "email": "olivia@example.com", "password": olivPassword}, nil)
	r.call("POST", "/users", map[string]any{"username": "kim", "role": "admin", "email": "kim@example.com", "password": "a long password 12"}, nil)
	r.loginAs("olivia", olivPassword)
	r.call("PUT", "/auth/profile", map[string]any{"firstName": "Olivia", "email": "kim@example.com", "password": olivPassword}, nil)

	subject := func(name string) (s string) {
		r.m.db.QueryRow("SELECT oidc_subject FROM users WHERE username = ?", name).Scan(&s)
		return s
	}
	r.signedOut()
	idp.claims = verifiedAs("u-kim", "kim@example.com")
	if loc := idp.signIn(r); loc != "/" || subject("kim") == "" || subject("olivia") != "" {
		t.Fatalf("kim: %s, linked %q, olivia %q", loc, subject("kim"), subject("olivia"))
	}

	// An administrator sees that olivia chose the address, and can confirm the one she has now.
	r.loginAs("olivia", olivPassword)
	r.call("PUT", "/auth/profile", map[string]any{"firstName": "Olivia", "email": "olivia@example.com", "password": olivPassword}, nil)
	r.signedOut()
	r.login()
	olivia := func() (o User) {
		var users []User
		r.call("GET", "/users", nil, &users)
		for _, u := range users {
			if u.Username == "olivia" {
				o = u
			}
		}
		return o
	}
	o := olivia()
	r.call("PUT", "/users/"+o.ID, map[string]any{"email": "olivia@example.com", "firstName": "Liv"}, nil)
	if o.EmailTrusted || olivia().EmailTrusted {
		t.Error("the address counts although nobody confirmed it")
	}
	r.fail(400, "PUT", "/users/"+o.ID, map[string]any{"confirmEmail": true})
	r.call("PUT", "/users/"+o.ID, map[string]any{"confirmEmail": true, "email": "olivia@example.com"}, nil)
	if u := olivia(); !u.EmailTrusted || u.Email != "olivia@example.com" {
		t.Errorf("after confirming: %+v", u)
	}
	r.signedOut()
	idp.claims = verifiedAs("u-olivia", "olivia@example.com")
	if loc := idp.signIn(r); loc != "/" || subject("olivia") == "" {
		t.Errorf("olivia after the address was confirmed: %s", loc)
	}
}

// Half an upload that a crash left behind is not a backup.
func TestCutUploadIsNotABackup(t *testing.T) {
	r := newRig(t)
	r.login()
	part := filepath.Join(r.m.backupDir(), "wabby-uploaded-20260101-000000-abcdef.wbk.part")
	if err := os.WriteFile(part, []byte(backupMagic+"half"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.m.dropCutUploads()
	r.m.adoptBackupFiles(t.Context())
	var list []Backup
	r.call("GET", "/backups", nil, &list)
	if _, err := os.Stat(part); len(list) != 0 || !os.IsNotExist(err) {
		t.Errorf("listed %d, the file: %v", len(list), err)
	}
}

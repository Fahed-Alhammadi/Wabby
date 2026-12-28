package manager

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// setUpCodes turns two-factor codes on for whoever is signed in and returns the secret. The
// password is the administrator's; others get here from the setup that is asked of them.
func (r *rig) setUpCodes() string {
	r.t.Helper()
	var setup struct{ Secret string }
	r.call("POST", "/auth/totp/setup", map[string]string{"password": testPassword}, &setup)
	r.call("POST", "/auth/totp/enable", map[string]string{"code": totpCode(setup.Secret, time.Now())}, nil)
	return setup.Secret
}

func (r *rig) requireTwoFactor(rule string) {
	r.t.Helper()
	r.call("PUT", "/settings", map[string]any{"requireTwoFactor": rule}, nil)
}

// errCode is the status and the error code of an answer.
func (r *rig) errCode(method, path string, body any) (int, string) {
	r.t.Helper()
	code, raw, _ := r.do(method, path, body)
	var e struct{ Error struct{ Code string } }
	json.Unmarshal(raw, &e)
	return code, e.Error.Code
}

func (r *rig) needsSetup() bool {
	r.t.Helper()
	var me struct{ TwoFactorSetup bool }
	r.call("GET", "/auth/me", nil, &me)
	return me.TwoFactorSetup
}

const annaPassword, olivPassword = "anna has a password", "olivia has a password"

// twoFactorRig has the administrator with codes, and anna (administrator) and olivia
// (operator) without. The administrator is signed in.
func twoFactorRig(t *testing.T) *rig {
	r := newRig(t)
	r.login()
	r.call("POST", "/users", map[string]any{"username": "anna", "role": "admin", "password": annaPassword}, nil)
	r.call("POST", "/users", map[string]any{"username": "olivia", "role": "operator", "password": olivPassword}, nil)
	r.setUpCodes()
	return r
}

func TestTwoFactorRuleNeedsOwnCodesFirst(t *testing.T) {
	r := newRig(t)
	r.login()
	if msg := r.fail(422, "PUT", "/settings", map[string]any{"requireTwoFactor": "admins"}); !strings.Contains(msg, "requireTwoFactor") {
		t.Errorf("the field is not named: %s", msg)
	}
	r.requireTwoFactor("nonsense")
	if got := r.m.settings(context.Background()).RequireTwoFactor; got != "off" {
		t.Errorf("an unknown rule is stored as %q", got)
	}
	r.setUpCodes()
	r.requireTwoFactor("admins")
	r.call("GET", "/sites", nil, nil) // the administrator is not limited
	var me struct{ TwoFactorRequired bool }
	if r.call("GET", "/auth/me", nil, &me); !me.TwoFactorRequired {
		t.Error("the Account page is not told that the codes must stay on")
	}
	r.fail(409, "POST", "/auth/totp/disable", map[string]string{"password": testPassword})
	var self struct{ User struct{ ID string } }
	r.call("GET", "/auth/me", nil, &self)
	r.fail(409, "PUT", "/users/"+self.User.ID, map[string]any{"resetTOTP": true}) // no way around it
	r.requireTwoFactor("off")
	r.call("POST", "/auth/totp/disable", map[string]string{"password": testPassword}, nil)
}

func TestTwoFactorSetupComesFirst(t *testing.T) {
	r := twoFactorRig(t)
	r.requireTwoFactor("admins")

	r.loginAs("anna", annaPassword)
	if !r.needsSetup() {
		t.Error("the console is not told to show the setup")
	}
	for _, c := range [][2]string{{"GET", "/sites"}, {"GET", "/stream"}, {"POST", "/tokens"}, {"PUT", "/auth/password"}, {"DELETE", "/auth/account"},
		{"GET", "/auth/sessions"}, {"PUT", "/auth/profile"}, {"PUT", "/settings"}} {
		if code, name := r.errCode(c[0], c[1], map[string]any{}); code != 403 || name != "two_factor_required" {
			t.Errorf("%s %s: %d %s", c[0], c[1], code, name)
		}
	}
	r.setUpCodes()
	r.call("GET", "/sites", nil, nil)
	if r.needsSetup() {
		t.Error("still asked for the setup after it")
	}

	r.loginAs("olivia", olivPassword)
	r.call("GET", "/sites", nil, nil) // an operator is not an administrator
}

func TestTwoFactorForEveryoneAndOpenSessions(t *testing.T) {
	r := twoFactorRig(t)
	admin := r.client
	adminCSRF := r.csrf
	r.client = &http.Client{Jar: newJar(), Timeout: 30 * time.Second}
	r.loginAs("olivia", olivPassword)
	r.call("GET", "/sites", nil, nil)
	olivia, oliviaCSRF := r.client, r.csrf

	r.client, r.csrf = admin, adminCSRF
	r.requireTwoFactor("everyone")

	r.client, r.csrf = olivia, oliviaCSRF
	if code, name := r.errCode("GET", "/sites", nil); code != 403 || name != "two_factor_required" {
		t.Errorf("a session opened before the rule: %d %s", code, name)
	}
	// A passkey and single sign-on satisfy the rule.
	for method, limited := range map[string]bool{"passkey": false, "sso": false, "password": true, "": true} {
		r.m.db.Exec("UPDATE sessions SET method = ? WHERE user_id = (SELECT id FROM users WHERE username = 'olivia')", method)
		if got := r.needsSetup(); got != limited {
			t.Errorf("method %q: limited is %v", method, got)
		}
	}
}

func TestTwoFactorRuleAndTokens(t *testing.T) {
	r := twoFactorRig(t)
	admin, adminCSRF := r.client, r.csrf
	r.client = &http.Client{Jar: newJar(), Timeout: 30 * time.Second}
	r.loginAs("anna", annaPassword)
	var tok struct{ Token string }
	r.call("POST", "/tokens", map[string]any{"name": "ci", "role": "operator"}, &tok)
	r.client, r.csrf = admin, adminCSRF
	r.requireTwoFactor("admins")
	r.client, r.csrf = &http.Client{}, ""
	if code, _, _ := r.do("GET", "/sites", nil, "Authorization", "Bearer "+tok.Token); code != 200 {
		t.Errorf("an API token: %d", code)
	}
}

// A person with a passkey who uses the password reaches the setup, and so does an only
// administrator after a reset from the command line: nobody is locked out.
func TestTwoFactorRuleLocksNobodyOut(t *testing.T) {
	r := twoFactorRig(t)
	r.requireTwoFactor("admins")
	r.m.db.Exec(`INSERT INTO passkeys (id, user_id, name, credential_id, credential, rp_id, created_at)
		SELECT 'pk', id, 'Laptop', 'x', '{}', 'localhost', '' FROM users WHERE username = 'anna'`)
	r.loginAs("anna", annaPassword)
	if !r.needsSetup() {
		t.Error("password sign-in of a person with a passkey must lead to the setup")
	}
	if err := r.m.ResetPassword(context.Background(), testAdmin, "a brand new password"); err != nil {
		t.Fatal(err)
	}
	r.loginAs(testAdmin, "a brand new password")
	if !r.needsSetup() {
		t.Error("after a reset the administrator must be led to the setup")
	}
	r.setUpCodes()
	r.call("GET", "/settings", nil, nil)
}

// signInFrom records a complete sign-in of the administrator from an address and returns the
// alerts about sign-ins there are by then.
func (r *rig) signInFrom(ip string) (titles []string, body string) {
	r.t.Helper()
	ctx := context.Background()
	u, err := r.m.userByName(ctx, testAdmin)
	if err != nil {
		r.t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/", nil)
	req.Header.Set("User-Agent", "TestBrowser/1.0")
	r.m.loginDone(ctx, req, &session{Method: "password"}, u, ip, "password")
	rows, err := r.m.db.Query("SELECT title, body FROM notifications WHERE kind = 'security' AND severity = 'warning' ORDER BY id")
	if err != nil {
		r.t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var t string
		rows.Scan(&t, &body)
		titles = append(titles, t)
	}
	return titles, body
}

func TestNewSignInAlert(t *testing.T) {
	r := newRig(t)
	expect := func(ip string, want int, why string) string {
		t.Helper()
		titles, body := r.signInFrom(ip)
		if len(titles) != want {
			t.Fatalf("%s: %d alerts, want %d (%v)", why, len(titles), want, titles)
		}
		if want > 0 && titles[want-1] != "New sign-in to the console as admin" {
			t.Errorf("title: %q", titles[want-1])
		}
		return body
	}
	age := func(days int) {
		r.m.db.Exec("UPDATE sign_in_addresses SET last_seen = ?", time.Now().AddDate(0, 0, -days).UTC().Format(time.RFC3339Nano))
	}
	expect("192.0.2.1", 0, "the first sign-in ever")
	expect("192.0.2.1", 0, "the same address")
	body := expect("198.51.100.7", 1, "a new address")
	if !contains(body, "198.51.100.7", "password", "TestBrowser/1.0") {
		t.Errorf("the alert says too little: %s", body)
	}
	expect("198.51.100.7", 1, "the new address again")
	expect("2001:db8:1:2::1", 2, "a new IPv6 address")
	expect("2001:db8:1:2:ffff::9", 2, "the same /64")
	age(89)
	expect("192.0.2.1", 2, "seen 89 days ago")
	age(91)
	expect("192.0.2.1", 3, "seen 91 days ago")

	st := r.m.settings(context.Background())
	st.Alerts.NewSignIn = false
	r.m.saveSetting(context.Background(), r.m.db, "console", st)
	expect("203.0.113.5", 3, "alert switched off")
	st.Alerts.NewSignIn = true
	r.m.saveSetting(context.Background(), r.m.db, "console", st)
	expect("203.0.113.5", 3, "an address used while the alert was off is known")

	age(91)
	r.m.housekeeping(context.Background())
	var n int
	r.m.db.QueryRow("SELECT COUNT(*) FROM sign_in_addresses").Scan(&n)
	if n != 0 {
		t.Errorf("housekeeping kept %d old addresses", n)
	}
}

// The real sign-in reaches the check, with the address of the request.
func TestSignInIsRemembered(t *testing.T) {
	r := newRig(t)
	r.login()
	var addr string
	r.m.db.QueryRow("SELECT address FROM sign_in_addresses").Scan(&addr)
	if addr != "127.0.0.1" {
		t.Errorf("remembered %q", addr)
	}
}

// An update must not send an alert for the addresses people already use.
func TestSignInAddressesFromTheAuditLog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := openDB(path, migrations[:8])
	if err != nil {
		t.Fatal(err)
	}
	must := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	must("INSERT INTO users (id, username, password_hash, role, created_at, updated_at) VALUES ('u1', 'admin', '', 'admin', '', '')")
	for _, e := range [][3]string{{"u1", "192.0.2.1", "ok"}, {"u1", "2001:db8:1:2::1", "ok"}, {"u1", "192.0.2.1", "ok"}, {"u1", "203.0.113.9", "denied"}, {"gone", "192.0.2.77", "ok"}} {
		must("INSERT INTO audit_events (time, actor, actor_id, ip, action, result) VALUES (?, 'x', ?, ?, 'auth.login', ?)", now(), e[0], e[1], e[2])
	}
	db.Close()
	if db, err = openDB(path, migrations); err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var list string
	db.QueryRow("SELECT group_concat(address) FROM (SELECT address FROM sign_in_addresses ORDER BY address)").Scan(&list)
	if list != "192.0.2.1,2001:db8:1:2::1" {
		t.Fatalf("known after the update: %s", list)
	}
	m := &Manager{db: db}
	for ip, want := range map[string]bool{"192.0.2.1": true, "2001:db8:1:2:5::5": true, "203.0.113.9": false} {
		if got := m.knownSignIn(context.Background(), "u1", ip); got != want {
			t.Errorf("%s known: %v, want %v", ip, got, want)
		}
	}
}

func TestSignInAlertIsOnAfterAnUpdate(t *testing.T) {
	r := newRig(t)
	r.m.db.Exec(`INSERT INTO settings (key, value) VALUES ('console', '{"sessionHours":24,"alerts":{"failedSignIns":true}}')
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`)
	if !r.m.settings(context.Background()).Alerts.NewSignIn {
		t.Error("settings of an older version turn the alert off")
	}
}

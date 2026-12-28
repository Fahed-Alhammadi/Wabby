package manager

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/config"
	"github.com/fahed-alhammadi/wabby/internal/door"
)

const consoleName = "https://console.test"

func consoleSite(name, domain string) map[string]any {
	return map[string]any{"name": name, "enabled": true, "type": "console", "domains": []string{domain}, "accessLog": true,
		"tls": map[string]any{"enabled": true, "redirectHttp": true}, "certMode": "internal",
		"routes": []map[string]any{{"match": map[string]any{"path": "/", "pathType": "prefix"},
			"action": map[string]any{"type": "console", "console": map[string]any{}}}}}
}

// visit is another browser, which opens the console at an address through the engine.
func (r *rig) visit(base string) *rig {
	r.t.Helper()
	v := *r
	v.base, v.csrf = base, ""
	addr := r.eng.Addr(strings.SplitN(base, ":", 2)[0])
	tr := &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "tcp", addr)
	}}
	r.t.Cleanup(tr.CloseIdleConnections)
	v.client = &http.Client{Jar: newJar(), Transport: tr, Timeout: 30 * time.Second, CheckRedirect: r.client.CheckRedirect}
	return &v
}

// withConsoleSite publishes a website that leads to the console and waits until it works.
func (r *rig) withConsoleSite() (siteID string) {
	r.t.Helper()
	siteID = r.create("sites", consoleSite("Console", "console.test"))
	r.publish()
	r.nameWorks("console.test")
	return siteID
}

func (r *rig) nameWorks(name string) {
	r.t.Helper()
	r.m.certificateTick(context.Background())
	waitFor(r.t, "a certificate for "+name, func() bool {
		for _, c := range r.eng.Status().Certificates {
			if hasName(c.Domains, name) {
				return true
			}
		}
		return false
	})
}

func (r *rig) state() door.Access {
	r.m.accessMu.Lock()
	defer r.m.accessMu.Unlock()
	return r.m.access
}

// setState is how the machine was left by an earlier run.
func (r *rig) setState(a door.Access) {
	r.t.Helper()
	r.m.accessMu.Lock()
	err := r.m.setAccess(a)
	r.m.accessMu.Unlock()
	if err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) reopened() (n int) {
	r.m.db.QueryRow("SELECT COUNT(*) FROM notifications WHERE title LIKE 'The console can be opened at the server''s IP address again'").Scan(&n)
	return n
}

func (r *rig) warnings(to string) string {
	r.t.Helper()
	var out struct{ Warnings []string }
	r.call("GET", "/config/warnings?to="+to, nil, &out)
	return strings.Join(out.Warnings, "\n")
}

// Every way to sign in closes the IP address, at the console's own name over HTTPS.
func TestAddressClosesAfterTheSignIn(t *testing.T) {
	r := newRig(t)
	r.login() // on the console's own port: proves nothing
	r.withConsoleSite()
	r.wantMode(door.ModeSetup)
	r.atAddress(200)

	if resp, _ := r.edge("GET", "http://console.test/login?a=1"); resp.StatusCode != 308 || resp.Header.Get("Location") != consoleName+"/login?a=1" {
		t.Errorf("http at the name: %d to %q", resp.StatusCode, resp.Header.Get("Location"))
	}

	// A page that is open at the IP address is told, and then its connection ends.
	page := r.visit("http://192.168.1.20")
	page.login()
	r.wantMode(door.ModeSetup)
	req, _ := http.NewRequest("GET", page.base+"/api/v1/stream", nil)
	resp, err := page.client.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("live updates: %v %v", resp, err)
	}
	defer resp.Body.Close()
	said := make(chan string, 1)
	go func() { b, _ := io.ReadAll(resp.Body); said <- string(b) }()

	v := r.visit(consoleName)
	v.login()
	r.atAddress(404)
	r.wantMode(door.ModeClosed)
	if a := r.state(); a.ConfirmedHost != "console.test" {
		t.Errorf("confirmed: %+v", a)
	}
	select {
	case s := <-said:
		if !strings.Contains(s, "event: access\ndata: {\"host\":\"console.test\",\"open\":false}") {
			t.Errorf("the page was told %q", s)
		}
	case <-time.After(10 * time.Second):
		t.Error("the live updates at the IP address went on")
	}
	var n int
	r.m.db.QueryRow("SELECT COUNT(*) FROM audit_events WHERE action = 'auth.console' AND object_name = 'console.test' AND actor = ?", testAdmin).Scan(&n)
	if n != 1 {
		t.Errorf("%d entries in the audit log, want 1", n)
	}

	// The closed address says nothing about where the console is.
	for _, path := range []string{"/", "/login", "/api/v1/system/state", "/api/v1/stream"} {
		resp, body := r.edge("GET", "http://192.168.1.20"+path)
		b, _ := json.Marshal(resp.Header)
		if resp.StatusCode != 404 || resp.Header.Get("Location") != "" || strings.Contains(body+string(b), "console") {
			t.Errorf("%s at the closed address: %d %s %q", path, resp.StatusCode, b, body)
		}
	}

	closes := func(how string, signIn func(v *rig)) {
		t.Helper()
		r.setState(door.Access{Mode: door.ModeSetup})
		r.atAddress(200)
		v := r.visit(consoleName)
		signIn(v)
		r.wantMode(door.ModeClosed)
		if t.Failed() {
			t.Fatalf("after a sign-in with %s", how)
		}
		r.atAddress(404)
	}
	key := v.addPasskey("Phone")
	closes("a passkey", func(v *rig) {
		if code, raw := v.passkeySignIn(key); code != 200 {
			t.Fatalf("passkey: %d %s", code, raw)
		}
	})
	idp := newFakeIdP(t)
	r.call("PUT", "/settings", map[string]any{"oidc": map[string]any{"enabled": true, "issuer": idp.srv.URL, "clientId": "wabby", "clientSecret": "idp-secret",
		"defaultRole": "viewer", "adminEmails": []string{"boss@example.com"}}}, nil)
	closes("single sign-on", func(v *rig) {
		idp.claims = map[string]any{"sub": "u-viewer", "email": "viewer@example.com", "email_verified": true}
		if loc := idp.signIn(r.visit(consoleName)); loc != "/" {
			t.Fatalf("viewer: %s", loc)
		}
		r.wantMode(door.ModeSetup)
		idp.claims = map[string]any{"sub": "u-boss", "email": "boss@example.com", "email_verified": true}
		if loc := idp.signIn(v); loc != "/" {
			t.Fatalf("administrator: %s", loc)
		}
	})
	secret := v.setUpCodes()
	closes("a code", func(v *rig) {
		v.call("POST", "/auth/login", map[string]string{"username": testAdmin, "password": testPassword}, nil)
		time.Sleep(200 * time.Millisecond)
		r.wantMode(door.ModeSetup) // the code is still missing
		v.call("POST", "/auth/mfa", map[string]string{"code": totpCode(secret, time.Now().Add(30*time.Second))}, nil)
	})
}

func TestWhatDoesNotCloseTheAddress(t *testing.T) {
	r := newRig(t)
	r.login()
	r.withConsoleSite()
	stays := func(why string) {
		t.Helper()
		if a := r.state(); a.Mode != door.ModeSetup || a.ConfirmedHost != "" {
			t.Fatalf("%s: %+v", why, a)
		}
	}
	r.call("POST", "/users", map[string]any{"username": "op", "password": "operator password 123", "role": "operator"}, nil)
	r.visit(consoleName).loginAs("op", "operator password 123")
	stays("an operator")

	var tok struct{ Token string }
	r.call("POST", "/tokens", map[string]any{"name": "t", "role": "admin", "expiresDays": 1}, &tok)
	if code, raw, _ := r.visit(consoleName).do("GET", "/settings", nil, "Authorization", "Bearer "+tok.Token); code != 200 {
		t.Fatalf("API token: %d %s", code, raw)
	}
	stays("an API token")

	if _, err := door.OpenWindow(filepath.Join(r.dir, "ctl", door.WindowName)); err != nil {
		t.Fatal(err)
	}
	r.visit("http://192.168.1.20").login()
	stays("the IP address while the command keeps it open")
	door.CloseWindow(filepath.Join(r.dir, "ctl", door.WindowName))

	st := r.m.settings(t.Context())
	st.RequireTwoFactor = "everyone"
	r.m.saveSetting(t.Context(), r.m.db, "console", st)
	r.visit(consoleName).login()
	stays("a session that may only set up codes")
	st.RequireTwoFactor = "off"
	r.m.saveSetting(t.Context(), r.m.db, "console", st)

	// What the engine would not let through, or a browser only after a warning.
	u, err := r.m.userByName(t.Context(), testAdmin)
	if err != nil {
		t.Fatal(err)
	}
	reach := func(host, proto string, engine bool) {
		req := httptest.NewRequest("POST", "/", nil)
		req.Host = host
		req.Header.Set("X-Forwarded-Proto", proto)
		if !engine && proto == "https" {
			req.TLS = &tls.ConnectionState{}
		}
		if engine {
			req = req.WithContext(context.WithValue(req.Context(), viaEngineKey{}, true))
		}
		r.m.consoleReached(req.Context(), req, &session{Method: "password"}, u, "192.0.2.1")
	}
	r.create("sites", consoleSite("Local", "localhost"))
	r.publish()
	r.nameWorks("localhost")
	r.create("sites", consoleSite("Draft", "draft.test"))
	r.m.certMu.Lock() // nobody repairs the certificates that are changed from here on
	defer r.m.certMu.Unlock()
	r.m.db.Exec(`UPDATE certificates SET domains = '["console.test","draft.test","localhost","192.168.1.20"]'`)
	for _, host := range []string{"draft.test", "unknown.test", "192.168.1.20", "localhost", "", "x.console.test"} {
		reach(host, "https", true)
		stays("https at " + host)
	}
	reach("console.test", "http", true)
	stays("plain HTTP at the name")
	reach("console.test", "https", false)
	stays("a request that did not come through the engine")
	for _, col := range []string{"not_after = '2020-01-01T00:00:00Z'", "not_before = '2099-01-01T00:00:00Z'", "domains = '[\"other.test\"]'", "cert_pem = ''"} {
		var was [4]string
		row := r.m.db.QueryRow("SELECT not_after, not_before, domains, cert_pem FROM certificates LIMIT 1")
		if err := row.Scan(&was[0], &was[1], &was[2], &was[3]); err != nil {
			t.Fatal(err)
		}
		r.m.db.Exec("UPDATE certificates SET " + col)
		reach("console.test", "https", true)
		stays("a certificate with " + col)
		r.m.db.Exec("UPDATE certificates SET not_after = ?, not_before = ?, domains = ?, cert_pem = ?", was[0], was[1], was[2], was[3])
	}
	reach("Console.Test.:443", "https", true)
	r.wantMode(door.ModeClosed)

	// A proxy in front that is trusted ends HTTPS, so there is no certificate here.
	r.setState(door.Access{Mode: door.ModeSetup})
	var eng struct{ Settings map[string]any }
	r.call("GET", "/settings/engine", nil, &eng)
	eng.Settings["trustedProxies"] = []string{"127.0.0.1/32"}
	r.call("PUT", "/settings/engine", eng.Settings, nil)
	r.call("DELETE", "/sites/"+r.siteID("Draft"), nil, nil)
	r.publish()
	r.m.db.Exec("UPDATE certificates SET not_after = '2020-01-01T00:00:00Z'")
	reach("console.test", "https", true)
	stays("an expired certificate, which the engine itself may have shown")
	r.m.db.Exec("UPDATE certificates SET domains = '[\"other.test\"]'")
	b, _ := json.Marshal(map[string]string{"username": testAdmin, "password": testPassword})
	req, _ := http.NewRequest("POST", "http://"+r.eng.Addr("http")+"/api/v1/auth/login", bytes.NewReader(b))
	req.Host = "console.test"
	req.Header.Set("X-Forwarded-Proto", "https")
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != 200 {
		t.Fatalf("through the proxy: %v %v", resp, err)
	}
	r.wantMode(door.ModeClosed)
}

func (r *rig) siteID(name string) (id string) {
	r.t.Helper()
	if err := r.m.db.QueryRow("SELECT id FROM resources WHERE kind = 'site' AND name = ?", name).Scan(&id); err != nil {
		r.t.Fatal(err)
	}
	return id
}

// No change made in the console may leave a new installation without a way in.
func TestAddressOpensAgain(t *testing.T) {
	r := newRig(t)
	r.login()
	id := r.withConsoleSite()
	var good struct{ Name string }
	r.call("POST", "/config/publish", map[string]string{"comment": "good"}, &good)
	var export map[string]any
	r.call("GET", "/config/export", nil, &export)
	edit := func(change func(d map[string]any)) func() {
		return func() {
			var cur struct {
				Version int
				Data    map[string]any
			}
			r.call("GET", "/sites/"+id, nil, &cur)
			change(cur.Data)
			r.call("PUT", "/sites/"+id, map[string]any{"version": cur.Version, "data": cur.Data}, nil)
		}
	}
	back := func() {
		t.Helper()
		r.call("POST", "/config/revisions/"+good.Name+"/rollback", nil, nil)
		r.nameWorks("console.test")
	}
	lastRevision := func() string {
		var name string
		r.m.db.QueryRow("SELECT 'r' || MIN(id) FROM revisions").Scan(&name)
		return name
	}
	count := 0
	for _, c := range []struct {
		name   string
		change func()
		to     string // rolled back to this one instead of published
	}{
		{name: "disabled", change: edit(func(d map[string]any) { d["enabled"] = false })},
		{name: "renamed", change: edit(func(d map[string]any) { d["domains"] = []string{"other.test"} })},
		{name: "in maintenance", change: edit(func(d map[string]any) { d["maintenance"] = map[string]any{"enabled": true} })},
		{name: "without HTTPS", change: edit(func(d map[string]any) { d["tls"] = map[string]any{"enabled": false}; d["certMode"] = "none" })},
		{name: "deleted", change: func() { r.call("DELETE", "/sites/"+id, nil, nil) }},
		{name: "rolled back", to: lastRevision()},
		{name: "imported over", change: func() {
			res := export["config"].(map[string]any)["resources"].(map[string]any)
			res["site"] = []any{}
			var out struct{ Warnings []string }
			r.call("POST", "/config/import", export, &out)
			if len(out.Warnings) != 1 {
				t.Errorf("the import warns %q", out.Warnings)
			}
		}},
	} {
		back()
		r.visit(consoleName).login()
		r.wantMode(door.ModeClosed)
		r.atAddress(404)
		ref := "draft"
		if w := r.warnings(ref); w != "" {
			t.Errorf("%s: a warning before the change: %s", c.name, w)
		}
		if c.to != "" {
			ref = c.to
		} else {
			c.change()
		}
		if w := r.warnings(ref); !contains(w, consoleName, "http://SERVER-IP") {
			t.Errorf("%s: the warning is %q", c.name, w)
		}
		if r.wantMode(door.ModeClosed); r.reopened() != count {
			t.Errorf("%s: it opened before anything was published", c.name)
		}
		if c.to != "" {
			r.call("POST", "/config/revisions/"+c.to+"/rollback", nil, nil)
		} else {
			r.publish()
		}
		count++
		r.wantMode(door.ModeSetup)
		r.atAddress(200)
		if n := r.reopened(); n != count {
			t.Errorf("%s: %d messages, want %d", c.name, n, count)
		}
		// The same name again proves nothing until somebody signs in there.
		back()
		r.wantMode(door.ModeSetup)
		if t.Failed() {
			t.FailNow()
		}
	}

	// Other changes leave it closed.
	r.visit(consoleName).login()
	r.create("sites", staticSite("Blog", "blog.test"))
	r.publish()
	r.m.db.Exec("UPDATE certificates SET not_after = '2020-01-01T00:00:00Z'") // expired: only the command helps
	r.m.certsDirty.Store(true)
	r.m.kick()
	time.Sleep(time.Second)
	r.wantMode(door.ModeClosed)
	r.atAddress(404)
	// A certificate that is gone altogether is a change made here.
	r.m.db.Exec("DELETE FROM certificates")
	r.m.certsDirty.Store(true)
	r.m.kick()
	r.atAddress(200)
	r.wantMode(door.ModeSetup)

	// Also when the console stopped before it could look, and when nothing says which name it was.
	for _, a := range []door.Access{{Mode: door.ModeClosed, ConfirmedHost: "gone.test"}, {Mode: door.ModeClosed}} {
		r.stopConsole()
		if err := door.WriteAccess(r.accessFile(), a); err != nil {
			t.Fatal(err)
		}
		r.startConsole()
		waitFor(t, "the state to be put right", func() bool { return r.state().Mode == door.ModeSetup })
		r.atAddress(200)
		r.wantMode(door.ModeSetup)
	}
}

// An installation from before 1.6 remembers the name for the warning, and never opens or closes.
func TestAddressOfAnExistingInstallStaysClosed(t *testing.T) {
	r := newRig(t)
	r.stopConsole()
	if err := door.WriteAccess(r.accessFile(), door.Access{Mode: door.ModeOff}); err != nil {
		t.Fatal(err)
	}
	r.startConsole()
	r.login()
	id := r.withConsoleSite()
	r.visit(consoleName).login()
	r.wantMode(door.ModeOff)
	if a := r.state(); a.ConfirmedHost != "console.test" {
		t.Errorf("confirmed: %+v", a)
	}
	r.call("DELETE", "/sites/"+id, nil, nil)
	if w := r.warnings("draft"); !contains(w, consoleName, door.OpenCommand) {
		t.Errorf("the warning is %q", w)
	}
	r.publish()
	time.Sleep(time.Second)
	r.wantMode(door.ModeOff)
	r.atAddress(404)
	if n := r.reopened(); n != 0 {
		t.Errorf("%d messages, want none", n)
	}
}

func TestKeepOpen(t *testing.T) {
	r := newRig(t)
	r.login()
	r.withConsoleSite()
	v := r.visit(consoleName)
	v.login()
	r.atAddress(404)
	type access struct {
		Mode, ConfirmedHost string
		Open, KeepOpen      bool
	}
	set := func(on bool) (a access) {
		t.Helper()
		v.call("PUT", "/console-access", map[string]any{"keepOpen": on}, &a)
		return a
	}
	if a := set(true); a != (access{door.ModeClosed, "console.test", true, true}) {
		t.Errorf("switched on: %+v", a)
	}
	r.atAddress(200)
	r.visit(consoleName).login() // closes nothing now
	r.stopConsole()
	r.startConsole()
	r.atAddress(200)
	if a := r.state(); !a.KeepOpen || a.Mode != door.ModeClosed {
		t.Errorf("after a restart: %+v", a)
	}
	if a := set(false); a.Open || a.KeepOpen {
		t.Errorf("switched off: %+v", a)
	}
	r.atAddress(404)

	r.login()
	r.fail(422, "PUT", "/console-access", map[string]any{})
	var tok struct{ Token string }
	r.call("POST", "/tokens", map[string]any{"name": "t", "role": "admin", "expiresDays": 1}, &tok)
	if code, _, _ := r.visit(consoleName).do("PUT", "/console-access", map[string]any{"keepOpen": true}, "Authorization", "Bearer "+tok.Token); code != 403 {
		t.Errorf("an API token: %d", code)
	}
	r.call("POST", "/users", map[string]any{"username": "op", "password": "operator password 123", "role": "operator"}, nil)
	op := r.visit(consoleName)
	op.loginAs("op", "operator password 123")
	op.fail(403, "PUT", "/console-access", map[string]any{"keepOpen": true})
	op.fail(403, "GET", "/console-access", nil)
	r.wantMode(door.ModeClosed)

	// A file that cannot be read is neither replaced nor believed.
	r.stopConsole()
	os.WriteFile(r.accessFile(), []byte(`{"mode":`), 0o600)
	if _, err := door.OpenWindow(filepath.Join(r.dir, "ctl", door.WindowName)); err != nil { // nobody gets in without it
		t.Fatal(err)
	}
	r.startConsole()
	r.visit(consoleName).login()
	r.login()
	if msg := r.fail(409, "PUT", "/console-access", map[string]any{"keepOpen": true}); !strings.Contains(msg, door.AccessName) {
		t.Errorf("damaged: %s", msg)
	}
	if b, _ := os.ReadFile(r.accessFile()); string(b) != `{"mode":` {
		t.Errorf("the damaged file was replaced by %q", b)
	}
}

func TestLeadsToConsole(t *testing.T) {
	route := func(path, kind, action string, mod ...func(*config.Route)) config.Route {
		rt := config.Route{Match: config.Match{Path: path, PathType: kind}, Action: config.Action{Type: action}}
		for _, f := range mod {
			f(&rt)
		}
		return rt
	}
	all := route("/", config.PathPrefix, config.ActionConsole)
	site := func(domain string, routes ...config.Route) SiteRes {
		return SiteRes{Enabled: true, Domains: []string{domain}, TLS: config.SiteTLS{Enabled: true}, Routes: routes}
	}
	for name, c := range map[string]struct {
		sites    []SiteRes
		redirect string
		want     bool
	}{
		"the name":                {sites: []SiteRes{site("c.a.test", all)}, want: true},
		"a wildcard":              {sites: []SiteRes{site("*.a.test", all)}, want: true},
		"another name":            {sites: []SiteRes{site("b.a.test", all), site("*.test", all), site("a.test", all)}},
		"exact name first":        {sites: []SiteRes{site("c.a.test", route("/", config.PathPrefix, config.ActionStatic)), site("*.a.test", all)}},
		"in either order":         {sites: []SiteRes{site("*.a.test", all), site("c.a.test", route("/", config.PathPrefix, config.ActionStatic))}},
		"a redirect":              {sites: []SiteRes{site("*.a.test", all)}, redirect: "c.a.test"},
		"other redirect":          {sites: []SiteRes{site("c.a.test", all)}, redirect: "*.a.test", want: true},
		"only one path":           {sites: []SiteRes{site("c.a.test", route("/admin", config.PathPrefix, config.ActionConsole))}},
		"another app for the API": {sites: []SiteRes{site("c.a.test", all, route("/api", config.PathPrefix, config.ActionProxy))}},
		"a side path":             {sites: []SiteRes{site("c.a.test", all, route("/files/", config.PathPrefix, config.ActionStatic))}, want: true},
		"an expression":           {sites: []SiteRes{site("c.a.test", all, route("^/log", config.PathRegex, config.ActionStatic))}},
		"only some requests": {sites: []SiteRes{site("c.a.test", route("/", config.PathPrefix, config.ActionConsole,
			func(r *config.Route) { r.Match.Methods = []string{"GET"} }))}},
		"nothing": {},
	} {
		d := &Dump{Resources: map[string][]DumpRes{}}
		for _, s := range c.sites {
			d.Resources[kindSite] = append(d.Resources[kindSite], DumpRes{Data: json.RawMessage(mustJSON(s))})
		}
		if c.redirect != "" {
			d.Resources[kindRedirect] = []DumpRes{{Data: json.RawMessage(mustJSON(RedirectRes{Enabled: true, Domains: []string{c.redirect}, TLS: true}))}}
		}
		if got := leadsToConsole(d, "c.a.test"); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

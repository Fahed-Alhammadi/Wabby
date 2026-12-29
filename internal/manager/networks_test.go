package manager

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/door"
)

// sentBy is a proxy that passes on the address of a visitor.
type sentBy struct {
	rt http.RoundTripper
	ip string
}

func (s sentBy) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	if s.ip != "" {
		r.Header.Set("X-Forwarded-For", s.ip)
	}
	return s.rt.RoundTrip(r)
}

// from is another browser at an address. base is empty for the console's own port.
func (r *rig) from(ip, base string) *rig {
	r.t.Helper()
	v := *r
	rt := http.DefaultTransport
	if base != "" {
		v = *r.visit(base)
		rt = v.client.Transport
	}
	v.client = &http.Client{Jar: newJar(), Transport: sentBy{rt, ip}, Timeout: 30 * time.Second, CheckRedirect: r.client.CheckRedirect}
	v.csrf = ""
	return &v
}

func behindProxy(o *Options) { o.TrustedProxies = []string{"127.0.0.1/32"} }

// withGateway gives this machine a default gateway for the test.
func withGateway(t *testing.T, v4 string) {
	t.Helper()
	old := procNet
	t.Cleanup(func() { procNet = old })
	procNet = t.TempDir()
	a := netip.MustParseAddr(v4).As4()
	hex := ""
	for _, b := range []byte{a[3], a[2], a[1], a[0]} { // as x86 and ARM print it
		hex += strings.ToUpper(string("0123456789abcdef"[b>>4]) + string("0123456789abcdef"[b&15]))
	}
	route := "Iface\tDestination\tGateway \tFlags\tRefCnt\tUse\tMetric\tMask\t\tMTU\tWindow\tIRTT\n" +
		"eth0\t00000000\t" + hex + "\t0003\t0\t0\t0\t00000000\t0\t0\t0\n" +
		"eth0\t000012AC\t00000000\t0001\t0\t0\t0\t0000FFFF\t0\t0\t0\n" +
		"eth1\t000A000A\t01000A0A\t0003\t0\t0\t0\t00FFFFFF\t0\t0\t0\n"
	route6 := "20010db8000100000000000000000000 40 00000000000000000000000000000000 00 00000000000000000000000000000000 00000100 00000001 00000000 00000001     eth0\n" +
		"00000000000000000000000000000000 00 00000000000000000000000000000000 00 20010db8000100000000000000000001 00000400 00000001 00000000 00000003     eth0\n" +
		"00000000000000000000000000000000 00 00000000000000000000000000000000 00 00000000000000000000000000000000 ffffffff 00000001 00000000 00200200       lo\n"
	for name, s := range map[string]string{"route": route, "ipv6_route": route6} {
		if err := os.WriteFile(filepath.Join(procNet, name), []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestGateways(t *testing.T) {
	withGateway(t, "172.18.0.1")
	want := []netip.Addr{netip.MustParseAddr("172.18.0.1"), netip.MustParseAddr("2001:db8:1::1")}
	if got := gateways(); !slices.Equal(got, want) {
		t.Errorf("%v, want %v", got, want)
	}
	for ip, hides := range map[string]bool{"172.18.0.1": true, "::ffff:172.18.0.1": true, "172.18.0.2": false, "2001:db8:1::1": true, "2001:db8:1::2": false,
		"127.0.0.1": true, "::1": true, "0.0.0.0": true, "unknown": true, "": true, "10.10.0.1": false, "fe80::1%eth0": false} {
		if got := hidesVisitors(visitorAddr(ip)); got != hides {
			t.Errorf("%q hides visitors: %v, want %v", ip, got, hides)
		}
	}
	procNet = filepath.Join(procNet, "missing")
	if got := gateways(); len(got) != 0 {
		t.Errorf("without a list of routes: %v", got)
	}
}

// networkRig has the console at its own port, at the IP address and at its own name, each behind a
// proxy that passes the address of visitors on.
func networkRig(t *testing.T) *rig {
	withGateway(t, "192.0.2.254")
	r := newRig(t, behindProxy)
	r.login()
	var eng struct{ Settings map[string]any }
	r.call("GET", "/settings/engine", nil, &eng)
	eng.Settings["trustedProxies"] = []string{"127.0.0.1/32", "192.0.2.77/32"}
	r.call("PUT", "/settings/engine", eng.Settings, nil)
	r.withConsoleSite()
	r.call("PUT", "/console-access", map[string]any{"keepOpen": true}, nil)
	return r
}

const atIP = "http://192.168.1.20"

// No list can be saved that shuts out the person who saves it.
func TestTrustedNetworksThatAreRefused(t *testing.T) {
	r := networkRig(t)
	save := func(v *rig, list ...string) string {
		t.Helper()
		msg := v.fail(422, "PUT", "/console-access", map[string]any{"networks": list, "keepOpen": false, "requireTwoFactor": "off", "proxyOnServer": true})
		if a := r.state(); len(a.Networks) != 0 || !a.KeepOpen {
			t.Fatalf("%v: something was saved: %+v", list, a)
		}
		return msg
	}
	for _, base := range []string{"", consoleName, atIP} {
		in := func(ip string) *rig { v := r.from(ip, base); v.login(); return v }
		own := in("192.0.2.10")
		if msg := save(own, "198.51.100.0/24"); !contains(msg, "192.0.2.10", "lock yourself out") {
			t.Errorf("without the own address: %s", msg)
		}
		if msg := save(own, "2001:db8::/32"); !strings.Contains(msg, "192.0.2.10") {
			t.Errorf("only IPv6: %s", msg)
		}
		if msg := save(own, "192.0.2.0/24", "office", "0.0.0.0/0", "192.0.2.300", "::/0"); !contains(msg, "networks[1]", "networks[2]", "networks[3]", "networks[4]") {
			t.Errorf("wrong networks: %s", msg)
		}
		if msg := save(own, slices.Repeat([]string{"192.0.2.0/24"}, maxNetworks+1)...); !strings.Contains(msg, "at most") {
			t.Errorf("too many: %s", msg)
		}
		for hidden, why := range map[string]string{"192.0.2.254": "gateway", "": "cannot see your address"} { // the proxy says nothing
			v := in(hidden)
			if msg := save(v, "192.0.2.0/24", "192.0.2.254", "127.0.0.0/8"); !strings.Contains(msg, why) {
				t.Errorf("from %q: %s", hidden, msg)
			}
			var a struct{ YourAddress, AddressProblem string }
			if v.call("GET", "/console-access", nil, &a); a.YourAddress == "" || a.AddressProblem == "" {
				t.Errorf("from %q: %+v", hidden, a)
			}
		}
		if base != "" {
			if msg := save(in("192.0.2.77"), "192.0.2.0/24"); !strings.Contains(msg, "the proxy in front") {
				t.Errorf("from the proxy: %s", msg)
			}
		}
	}
	strange := httptest.NewRequest("PUT", "/", nil)
	strange.RemoteAddr = ""
	unknown := &ctx{m: r.m, r: strange.WithContext(context.WithValue(strange.Context(), viaEngineKey{}, true))}
	if ae := unknown.checkOpeners([]string{"192.0.2.0/24"}, nil); ae == nil || !strings.Contains(ae.Fields[0].Message, "cannot see your address") {
		t.Errorf("an unknown address: %v", ae)
	}

	own := r.from("192.0.2.10", "")
	own.login()
	var tok struct{ Token string }
	own.call("POST", "/tokens", map[string]any{"name": "t", "role": "admin", "expiresDays": 1}, &tok)
	if code, raw, _ := r.from("192.0.2.10", "").do("PUT", "/console-access", map[string]any{"networks": []string{"192.0.2.0/24"}}, "Authorization", "Bearer "+tok.Token); code != 403 {
		t.Errorf("an API token: %d %s", code, raw)
	}
	own.call("POST", "/users", map[string]any{"username": "op", "password": "operator password 123", "role": "operator"}, nil)
	op := r.from("192.0.2.10", "")
	op.loginAs("op", "operator password 123")
	op.fail(403, "PUT", "/console-access", map[string]any{"networks": []string{"192.0.2.0/24"}})
	if a := r.state(); len(a.Networks) != 0 {
		t.Errorf("saved: %+v", a)
	}
}

func TestTrustedNetworks(t *testing.T) {
	r := networkRig(t)
	own := r.from("192.0.2.10", "")
	own.login()
	outside := r.from("198.51.100.9", consoleName)
	outside.login()
	var tok struct{ Token string }
	own.call("POST", "/tokens", map[string]any{"name": "t", "role": "admin", "expiresDays": 1}, &tok)
	var settings map[string]any // an old Settings page
	own.call("GET", "/settings", nil, &settings)

	req, _ := http.NewRequest("GET", consoleName+"/api/v1/stream", nil)
	resp, err := outside.client.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("live updates: %v %v", resp, err)
	}
	defer resp.Body.Close()
	ended := make(chan struct{})
	go func() { io.Copy(io.Discard, resp.Body); close(ended) }()

	var a struct {
		Networks       []string
		AddressProblem string
	}
	list := map[string]any{"networks": []string{" 192.0.2.99/24", "192.0.2.0/24", "2001:db8:1::/64", "203.0.113.7"}}
	// The proxy of this test is on this machine, so the console asks first.
	if code, name := own.errCode("PUT", "/console-access", list); code != 409 || name != "proxy_on_server" || len(r.state().Networks) != 0 {
		t.Errorf("a proxy on this server: %d %s", code, name)
	}
	list["proxyOnServer"] = true
	own.call("PUT", "/console-access", list, &a)
	if !slices.Equal(a.Networks, []string{"192.0.2.0/24", "2001:db8:1::/64", "203.0.113.7"}) || a.AddressProblem != "" {
		t.Errorf("saved as %+v", a)
	}
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Error("the live updates outside the list went on")
	}

	// status asks for a page or an API call as somebody at an address.
	status := func(v *rig, method, path string, hdr ...string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(method, v.base+path, nil)
		for i := 0; i+1 < len(hdr); i += 2 {
			req.Header.Set(hdr[i], hdr[i+1])
		}
		resp, err := v.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	check := func() {
		t.Helper()
		for _, base := range []string{"", consoleName, atIP} {
			for ip, in := range map[string]bool{"192.0.2.11": true, "203.0.113.7": true, "2001:db8:1::5": true, "::ffff:192.0.2.12": true,
				"203.0.113.8": false, "2001:db8:2::5": false, "198.51.100.9": false, "192.0.2.254": false, "2001:db8:1::1": false, "": false} {
				v := r.from(ip, base)
				for _, path := range []string{"/", "/login", "/assets/x.js", "/api/v1/system/state", "/api/v1/openapi.json", "/api/unknown", "/api/healthz/x"} {
					code, body := status(v, "GET", path)
					if refused := code == 403 && strings.Contains(body, door.OpenCommand); refused == in {
						t.Errorf("%s%s from %q: %d %.100s", base, path, ip, code, body)
					}
				}
				if code, _ := status(v, "GET", "/api/healthz"); code != 200 {
					t.Errorf("health check from %q: %d", ip, code)
				}
				// The webhook answers by itself: this website does not exist.
				if code, _ := status(v, "POST", "/api/v1/hooks/deploy/x"); code != 404 {
					t.Errorf("webhook from %q: %d", ip, code)
				}
				for path, method := range map[string]string{"/x/../api/healthz": "GET", "/index.html/../api/healthz": "GET", "/x/../api/v1/hooks/deploy/x": "POST"} {
					if code, _ := status(v, method, path); base == "" && code == 403 == in { // the engine takes no such path
						t.Errorf("%s from %q: %d", path, ip, code)
					}
				}
				if code, _ := status(v, "GET", "/api/v1/hooks/deploy/x"); code == 403 == in {
					t.Errorf("GET at the webhook from %q: %d", ip, code)
				}
			}
		}
	}
	check()
	if code, name := outside.errCode("GET", "/auth/me", nil); code != 403 || name != "network" {
		t.Errorf("a session from before: %d %s", code, name)
	}
	if code, _, _ := r.from("198.51.100.9", "").do("GET", "/settings", nil, "Authorization", "Bearer "+tok.Token); code != 403 {
		t.Errorf("an API token from outside: %d", code)
	}
	// The rescue passes on only what it sees itself.
	rescue := httptest.NewServer(door.NewRescue(r.accessFile(), filepath.Join(r.dir, "iprules.json"), filepath.Join(r.dir, "ctl", door.WindowName), filepath.Join(r.dir, "ctl", "console.sock"), quietLog()))
	defer rescue.Close()
	atRescue := *r
	atRescue.base = rescue.URL
	// The approved proxy counts there as well, so nobody behind it looks like the proxy itself.
	for from, want := range map[string]int{"192.0.2.10": 200, "192.0.2.10, 198.51.100.9": 403, "": 403} {
		if code, body := status(&atRescue, "GET", "/api/v1/system/state", "X-Real-IP", "192.0.2.10", "X-Forwarded-For", from); code != want {
			t.Errorf("through the rescue from %q: %d %s", from, code, body)
		}
	}
	// The sign-in page for visitors of websites is for everyone.
	rec, page := httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil)
	page.Header.Set("X-Real-IP", "198.51.100.9")
	r.m.signInHandler.ServeHTTP(rec, page.WithContext(context.WithValue(page.Context(), viaEngineKey{}, true)))
	if rec.Code == 403 {
		t.Errorf("the sign-in page for visitors: %d %s", rec.Code, rec.Body)
	}

	// An old Settings page knows nothing of the list and leaves it alone.
	own.call("PUT", "/settings", settings, nil)
	own.call("PUT", "/console-access", map[string]any{"keepOpen": true}, nil)
	r.stopConsole()
	r.startConsole()
	waitFor(t, "the engine to reach the console", func() bool {
		code, _ := status(r.from("192.0.2.10", consoleName), "GET", "/api/healthz")
		return code == 200
	})
	check()

	// The command lets everybody reach the sign-in, wherever, and the list can then be put right.
	window := filepath.Join(r.dir, "ctl", door.WindowName)
	if _, err := door.OpenWindow(window); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the window", func() bool { return r.m.keptOut("198.51.100.9") == "" })
	for _, base := range []string{"", consoleName, atIP} {
		for _, ip := range []string{"198.51.100.9", "192.0.2.254", ""} {
			r.from(ip, base).login()
		}
	}
	out := r.from("198.51.100.9", atIP)
	out.login()
	out.fail(422, "PUT", "/console-access", map[string]any{"networks": []string{"192.0.2.0/24"}})
	door.CloseWindow(window)
	waitFor(t, "the end of the window", func() bool { return r.m.keptOut("198.51.100.9") != "" })
	out.fail(403, "GET", "/auth/me", nil)
	door.OpenWindow(window)
	waitFor(t, "the window", func() bool { return r.m.keptOut("198.51.100.9") == "" })
	out.call("PUT", "/console-access", map[string]any{"networks": []string{}}, nil)
	door.CloseWindow(window)
	time.Sleep(1200 * time.Millisecond)
	r.from("198.51.100.9", consoleName).login()
	var n int
	r.m.db.QueryRow("SELECT COUNT(*) FROM audit_events WHERE action = 'auth.console' AND (detail LIKE 'Only these networks%203.0.113.7' OR detail LIKE 'Everyone who%')").Scan(&n)
	if n != 2 {
		t.Errorf("%d entries in the audit log, want 2", n)
	}
}

// A file that cannot be read held a list, so only the command leads in.
func TestDamagedStateLetsNobodyIn(t *testing.T) {
	r := newRig(t)
	r.setState(door.Access{Mode: door.ModeSetup, Networks: []string{"192.0.2.0/24"}})
	for _, content := range []string{`{"mode":`, `{"mode":"setup","networks":["office"]}`} {
		r.stopConsole()
		if err := os.WriteFile(r.accessFile(), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		r.startConsole()
		if msg := r.fail(403, "GET", "/system/state", nil); !contains(msg, "cannot read", door.OpenCommand) {
			t.Errorf("%s: %s", content, msg)
		}
		if resp, err := http.Get(r.base + "/api/healthz"); err != nil || resp.StatusCode != 200 {
			t.Errorf("health check: %v %v", resp, err)
		}
		window := filepath.Join(r.dir, "ctl", door.WindowName)
		if _, err := door.OpenWindow(window); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "the window", func() bool { return r.m.keptOut("") == "" })
		r.login()
		if msg := r.fail(409, "PUT", "/console-access", map[string]any{"networks": []string{}}); !strings.Contains(msg, door.AccessName) {
			t.Errorf("a change: %s", msg)
		}
		door.CloseWindow(window)
	}
	// Whoever deletes it on the server may open the console again.
	r.stopConsole()
	os.Remove(r.accessFile())
	r.startConsole()
	r.login()
	r.wantMode(door.ModeSetup)
	if r.m.marked(limitedMarker) {
		t.Error("the list is still remembered")
	}
}

// Without a list the damage closes the IP address and nothing else, as before 1.6.
func TestDamagedStateWithoutAList(t *testing.T) {
	r := newRig(t)
	r.login()
	r.withConsoleSite()
	r.setState(door.Access{Mode: door.ModeSetup, Networks: []string{"192.0.2.0/24"}})
	r.setState(door.Access{Mode: door.ModeSetup}) // it had one once
	damage := func(mode string) {
		t.Helper()
		r.stopConsole()
		if err := os.WriteFile(r.accessFile(), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		r.startConsole()
		r.atAddress(404)
		r.login()
		r.visit(consoleName).login()
		var a struct{ Damaged, Shut bool }
		if r.call("GET", "/console-access", nil, &a); !a.Damaged || a.Shut {
			t.Errorf("%+v", a)
		}
		var n int
		r.m.db.QueryRow("SELECT COUNT(*) FROM notifications WHERE title LIKE 'Wabby cannot read how%'").Scan(&n)
		if n != 1 {
			t.Errorf("%d messages, want 1", n)
		}
		// Deleted, as the message says: the installation is again what it was.
		r.stopConsole()
		os.Remove(r.accessFile())
		r.startConsole()
		r.wantMode(mode)
	}
	damage(door.ModeSetup)
	os.Remove(filepath.Join(r.opt.DataDir, newInstallMarker)) // one from before 1.6
	damage(door.ModeOff)
}

// An operator can change the trusted proxies, or an IP list that they come from. While there is a list
// of networks, only what an administrator approved says where a visitor of the console is.
func TestOnlyApprovedProxiesCount(t *testing.T) {
	r := networkRig(t)
	own := r.from("192.0.2.10", consoleName)
	own.login()
	own.call("POST", "/users", map[string]any{"username": "op", "password": "operator password 123", "role": "operator"}, nil)
	first := r.eng.Status().Revision
	// The proxy of this test is a stranger from now on, who writes what they like.
	var eng struct{ Settings map[string]any }
	set := func(v *rig, change map[string]any) {
		t.Helper()
		v.call("GET", "/settings/engine", nil, &eng)
		for k, x := range change {
			eng.Settings[k] = x
		}
		v.call("PUT", "/settings/engine", eng.Settings, nil)
		v.publish()
	}
	set(own, map[string]any{"trustedProxies": []string{"192.0.2.77/32"}})
	// The direct peer is this machine, so the list has to be put there by hand.
	d, err := r.m.runningDump(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	approved, _, err := r.m.proxiesOf(t.Context(), d)
	if err != nil {
		t.Fatal(err)
	}
	op := r.from("192.0.2.10", "")
	op.loginAs("op", "operator password 123")
	listID := func() string {
		var out struct{ List struct{ ID string } }
		op.call("POST", "/ip-lists", map[string]any{"name": "CDN", "source": "manual", "entries": "198.51.100.0/24"}, &out)
		return out.List.ID
	}()
	set(op, map[string]any{"proxies": []map[string]any{{"name": "CDN", "header": "CF-Connecting-IP", "ranges": []string{}, "lists": []string{listID}}}})
	r.setState(door.Access{Mode: door.ModeSetup, Networks: []string{"192.0.2.0/24"}, Proxies: approved})
	op = r.from("192.0.2.10", "") // on the console's own port, where the environment decides
	op.loginAs("op", "operator password 123")

	rescue := httptest.NewServer(door.NewRescue(r.accessFile(), filepath.Join(r.dir, "iprules.json"), filepath.Join(r.dir, "ctl", door.WindowName), filepath.Join(r.dir, "ctl", "console.sock"), quietLog()))
	defer rescue.Close()
	outside := func(what string) {
		t.Helper()
		for _, base := range []string{consoleName, atIP, rescue.URL} {
			for _, hdr := range [][]string{{}, {"X-Forwarded-For", "192.0.2.10"}, {"X-Forwarded-For", "192.0.2.10, 198.51.100.9"}, {"CF-Connecting-IP", "192.0.2.10"},
				{"X-Real-IP", "192.0.2.10"}, {"X-Chosen", "192.0.2.10"}, {"X-Wabby-Sent", `{"peer":"192.0.2.10"}`}} {
				v := r.visit(base)
				if base == rescue.URL {
					v.client = http.DefaultClient
				}
				if code, raw, _ := v.do("GET", "/system/state", nil, hdr...); code != 403 {
					t.Errorf("%s, %s with %v: %d %s", what, base, hdr, code, raw)
				}
			}
		}
	}
	outside("before")
	reported := func() (n int) {
		r.synced()
		r.m.db.QueryRow("SELECT COUNT(*) FROM notifications WHERE title LIKE 'The trusted proxies changed%'").Scan(&n)
		return n
	}
	n := reported()
	for _, c := range []struct {
		what   string
		change func()
	}{
		{"everybody is trusted", func() { set(op, map[string]any{"trustedProxies": []string{"0.0.0.0/0", "::/0"}}) }},
		{"another header", func() {
			set(op, map[string]any{"trustedProxies": []string{"127.0.0.1/32"}, "clientIPHeader": "X-Chosen"})
		}},
		{"the address in a real header", func() { set(op, map[string]any{"clientIPHeader": "X-Real-IP"}) }},
		{"an IP list", func() {
			set(op, map[string]any{"trustedProxies": []string{"192.0.2.77/32"}, "clientIPHeader": ""})
			reported()
			op.call("PUT", "/ip-lists/"+listID, map[string]any{"name": "CDN", "source": "manual", "entries": "127.0.0.0/8"}, nil)
		}},
		{"an earlier revision", func() { op.call("POST", "/config/revisions/"+first+"/rollback", nil, nil) }},
	} {
		c.change()
		if now := reported(); now <= n {
			t.Errorf("%s: nobody was told", c.what)
		} else {
			n = now
		}
		outside(c.what)
	}

	admin := r.from("192.0.2.10", "")
	admin.login()
	var a struct {
		ProxiesChanged bool
		Proxies        string
	}
	if admin.call("GET", "/console-access", nil, &a); !a.ProxiesChanged || !strings.Contains(a.Proxies, "127.0.0.1/32") {
		t.Errorf("%+v", a)
	}
	approve := func(sure bool) map[string]any {
		t.Helper()
		var a struct{ ProxiesID string }
		admin.call("GET", "/console-access", nil, &a)
		return map[string]any{"approveProxies": a.ProxiesID, "proxyOnServer": sure}
	}
	op.fail(403, "PUT", "/console-access", approve(true))
	if msg := admin.fail(409, "PUT", "/console-access", map[string]any{"approveProxies": "others", "proxyOnServer": true}); !strings.Contains(msg, "meanwhile") {
		t.Errorf("proxies that nobody saw: %s", msg)
	}
	if code, name := admin.errCode("PUT", "/console-access", approve(false)); code != 409 || name != "proxy_on_server" {
		t.Errorf("approved without a question: %d %s", code, name)
	}
	admin.call("PUT", "/console-access", approve(true), &a)
	if a.ProxiesChanged {
		t.Error("still different after the approval")
	}
	r.from("192.0.2.10", consoleName).login()
	if code, _, _ := r.from("198.51.100.9", consoleName).do("GET", "/system/state", nil); code != 403 {
		t.Errorf("somebody outside through the approved proxy: %d", code)
	}

	// An approved proxy goes on to count when a publish takes it out, so nobody is locked out by that.
	set(op, map[string]any{"trustedProxies": []string{}, "proxies": []any{}})
	r.from("192.0.2.10", consoleName).login()
	r.from("192.0.2.10", atIP).login()
	admin.call("PUT", "/console-access", approve(true), nil)
	set(op, map[string]any{"trustedProxies": []string{"192.0.2.77/32"}})
	admin.call("GET", "/settings/engine", nil, &eng)
	eng.Settings["trustedProxies"] = []string{"192.0.2.78/32"}
	admin.call("PUT", "/console-access", approve(true), nil)
	if w := admin.warnings("draft"); w != "" {
		t.Errorf("a warning without a change: %s", w)
	}
	admin.call("PUT", "/settings/engine", eng.Settings, nil)
	if w := admin.warnings("draft"); !contains(w, "trusted proxies", "Secure address") {
		t.Errorf("the warning is %q", w)
	}
}

// outsideSays is what somebody outside writes into X-Forwarded-For to look like a visitor from the list.
func outsideSays(ip string) []string {
	if ip == "198.51.100.9" {
		return []string{"X-Forwarded-For", "192.0.2.11"}
	}
	return nil
}

// The header of a CDN is taken out of a request when the CDN is no longer trusted. The console still
// reads it from a proxy that was approved.
func TestApprovedHeaderStaysReadable(t *testing.T) {
	r := networkRig(t)
	own := r.from("192.0.2.10", "")
	own.login()
	var eng struct{ Settings map[string]any }
	set := func(proxies []string, header string) {
		t.Helper()
		own.call("GET", "/settings/engine", nil, &eng)
		eng.Settings["trustedProxies"], eng.Settings["clientIPHeader"] = proxies, header
		own.call("PUT", "/settings/engine", eng.Settings, nil)
		own.publish()
	}
	set([]string{"127.0.0.1/32"}, "X-Real-IP")
	own.call("PUT", "/console-access", map[string]any{"networks": []string{"192.0.2.0/24"}, "proxyOnServer": true}, nil)
	for _, c := range []struct {
		proxies []string
		header  string
	}{{[]string{"127.0.0.1/32"}, "X-Real-IP"}, {[]string{}, "X-Real-IP"}, {[]string{"127.0.0.1/32"}, "X-Other"}, {[]string{}, ""}} {
		set(c.proxies, c.header)
		for ip, want := range map[string]int{"192.0.2.10": 200, "198.51.100.9": 403} {
			if code, raw, _ := r.visit(consoleName).do("GET", "/system/state", nil, append(outsideSays(ip), "X-Real-IP", ip, "X-Other", "192.0.2.12")...); code != want {
				t.Errorf("%v %q: %s gets %d %s", c.proxies, c.header, ip, code, raw)
			}
		}
	}
}

// A list trusts what an approved proxy says about its visitors. When it does not say it, or a visitor
// makes it hard to read, the address of the proxy must not stand in for theirs: it can be in the list.
func TestUnknownVisitorOfAProxyIsKeptOut(t *testing.T) {
	r := networkRig(t)
	r.setState(door.Access{Mode: door.ModeSetup, KeepOpen: true, Networks: []string{"127.0.0.0/8", "192.0.2.0/24"}, Proxies: []door.ProxyRanges{{Ranges: []string{"127.0.0.1/32", "192.0.2.77/32"}}}})
	procNet = filepath.Join(procNet, "missing")
	long := strings.Repeat("<", 1500)
	// This machine is never trusted itself, so what matters is that Wabby says that it knows nothing.
	bases := []string{"", consoleName, atIP}
	ask := func(name string, want string, hdr ...string) {
		t.Helper()
		for _, base := range bases {
			v := r.from("", "")
			if base != "" {
				v = r.visit(base)
			}
			code, raw, _ := v.do("GET", "/system/state", nil, hdr...)
			if want == "" && code != 200 || want != "" && (code != 403 || !strings.Contains(string(raw), want)) {
				t.Errorf("%s at %q: %d %s, want %q", name, base, code, raw, want)
			}
		}
	}
	const unknown = "cannot see your address"
	ask("inside", "", "X-Forwarded-For", "192.0.2.10")
	ask("outside", "198.51.100.9", "X-Forwarded-For", "192.0.2.10, 198.51.100.9")
	ask("a long header before the address", "198.51.100.9", "X-Forwarded-For", long+", 198.51.100.9")
	for _, h := range []string{"Forwarded", "X-Request-ID", "X-Real-IP", "X-Forwarded-Host", "X-Forwarded-Proto"} {
		ask("a long "+h, "198.51.100.9", "X-Forwarded-For", "198.51.100.9", h, long)
	}
	ask("named in Connection", "198.51.100.9", "X-Forwarded-For", "198.51.100.9", "Connection", "X-Forwarded-For, X-Wabby-Sent, X-Real-IP")
	ask("nothing", unknown)
	ask("no address", unknown, "X-Forwarded-For", "unknown")
	bases = bases[1:] // the console's own port knows only the proxy in its environment
	ask("only a proxy", unknown, "X-Forwarded-For", "192.0.2.77")
	ask("text before a proxy", unknown, "X-Forwarded-For", "192.0.2.10, x, 192.0.2.77")

	// A proxy with a header of its own may pass on what the visitor wrote into X-Forwarded-For.
	ps, _ := parseProxies([]door.ProxyRanges{{Header: "X-Client-IP", Ranges: []string{"192.0.2.77/32"}}, {Ranges: []string{"198.51.100.0/24"}}})
	withGateway(t, "198.51.100.1")
	for _, c := range []struct {
		peer, xff, own, want string
	}{
		{"192.0.2.77", "192.0.2.10", "203.0.113.5", "203.0.113.5"}, {"192.0.2.77", "192.0.2.10", "", ""}, {"192.0.2.77", "192.0.2.10", "x", ""},
		{"192.0.2.77", "192.0.2.10", "192.0.2.77", ""}, {"203.0.113.9", "192.0.2.10", "192.0.2.10", "203.0.113.9"},
		{"198.51.100.7", "203.0.113.5", "192.0.2.10", "203.0.113.5"}, {"198.51.100.7", "198.51.100.9", "", "198.51.100.9"},
		// The gateway stands for strangers too, also when a proxy names it as the visitor.
		{"198.51.100.7", "192.0.2.10, 198.51.100.1", "", "198.51.100.1"}, {"198.51.100.7", "", "", ""}, {"198.51.100.7", "x, 198.51.100.9", "", ""},
	} {
		h := http.Header{}
		for name, v := range map[string]string{"X-Forwarded-For": c.xff, "X-Client-Ip": c.own} {
			if v != "" {
				h.Set(name, v)
			}
		}
		at, known := ps.visitor(door.ReadSender(netip.MustParseAddr(c.peer), h))
		if known != (c.want != "") || known && at.String() != c.want {
			t.Errorf("%+v: %v %v", c, at, known)
		}
	}
}

// The visitor names the header of the proxy in Connection, and Go then takes it out on the way.
func TestConnectionDoesNotHideAnApprovedHeader(t *testing.T) {
	r := networkRig(t)
	r.setState(door.Access{Mode: door.ModeSetup, KeepOpen: true, Networks: []string{"192.0.2.0/24"}, Proxies: []door.ProxyRanges{{Header: "X-Client-Ip", Ranges: []string{"127.0.0.1/32"}}}})
	for _, base := range []string{consoleName, atIP} {
		for ip, want := range map[string]int{"192.0.2.10": 200, "198.51.100.9": 403} {
			if code, raw, _ := r.visit(base).do("GET", "/system/state", nil, append(outsideSays(ip), "Connection", "X-Client-IP", "X-Client-IP", ip)...); code != want {
				t.Errorf("%s at %s: %d %s", ip, base, code, raw)
			}
		}
	}
}

// Docker shows its gateway for some visitors. A range of trusted proxies that has the gateway by
// accident must not let them say where they are, and a list needs proxies that can be told apart.
func TestGatewayInsideATrustedRange(t *testing.T) {
	withGateway(t, "127.0.0.1")
	r := newRig(t, func(o *Options) { o.TrustedProxies = []string{"127.0.0.0/8"} })
	r.login()
	r.withConsoleSite()
	var eng struct{ Settings map[string]any }
	trust := func(list ...string) {
		t.Helper()
		r.call("GET", "/settings/engine", nil, &eng)
		eng.Settings["trustedProxies"] = list
		r.call("PUT", "/settings/engine", eng.Settings, nil)
		r.publish()
	}
	trust("127.0.0.0/8")
	r.call("PUT", "/console-access", map[string]any{"keepOpen": true}, nil)
	for _, base := range []string{"", consoleName, atIP} {
		v := r.from("192.0.2.10", base)
		v.login()
		if msg := v.fail(422, "PUT", "/console-access", map[string]any{"networks": []string{"192.0.2.0/24"}, "proxyOnServer": true}); !contains(msg, "127.0.0.0/8", "single address") {
			t.Errorf("%q: %s", base, msg)
		}
	}
	// On the console's own port the range in the environment counts.
	trust("127.0.0.1/32")
	v := r.from("192.0.2.10", "")
	v.login()
	if msg := v.fail(422, "PUT", "/console-access", map[string]any{"networks": []string{"192.0.2.0/24"}, "proxyOnServer": true}); !contains(msg, "127.0.0.1", "exactly this address") {
		t.Errorf("a range in the environment: %s", msg)
	}
	// Saved by hand, it holds against a visitor who writes an address of the list into the header.
	r.setState(door.Access{Mode: door.ModeSetup, KeepOpen: true, Networks: []string{"192.0.2.0/24"}, Proxies: []door.ProxyRanges{{Ranges: []string{"127.0.0.0/8"}}}})
	for _, base := range []string{"", consoleName, atIP} {
		if code, _, _ := r.from("192.0.2.10", base).do("GET", "/system/state", nil); code != 403 {
			t.Errorf("%q: %d, want 403", base, code)
		}
	}
	r.setState(door.Access{Mode: door.ModeSetup})
	for _, wide := range []string{"0.0.0.0/0", "128.0.0.0/1", "::/1", "2000::/3", "10.0.0.0/7"} {
		trust("127.0.0.1/32", wide)
		if msg := r.from("192.0.2.10", consoleName).signedIn().fail(422, "PUT", "/console-access", map[string]any{"networks": []string{"192.0.2.0/24"}, "proxyOnServer": true}); !strings.Contains(msg, "nearly everybody") {
			t.Errorf("%s: %s", wide, msg)
		}
	}
	var many []string
	for i := range 100 {
		many = append(many, fmt.Sprintf("%d.0.0.0/8", i+11))
	}
	trust(append(many, "127.0.0.1/32")...)
	if msg := r.from("192.0.2.10", consoleName).signedIn().fail(422, "PUT", "/console-access", map[string]any{"networks": []string{"192.0.2.0/24"}, "proxyOnServer": true}); !strings.Contains(msg, "nearly everybody") {
		t.Errorf("many ranges: %s", msg)
	}
	for _, ok := range []string{"10.0.0.0/8", "fc00::/7", "fe80::/10", "2400:cb00::/32"} {
		if tooWide(netip.MustParsePrefix(ok)) {
			t.Errorf("%s is refused", ok)
		}
	}
}

func (r *rig) signedIn() *rig { r.t.Helper(); r.login(); return r }

// ---- the lock of the sign-in ----

func (r *rig) signIn(user, password string) int {
	r.t.Helper()
	code, raw, _ := r.do("POST", "/auth/login", map[string]string{"username": user, "password": password})
	var out struct{ CSRF string }
	if json.Unmarshal(raw, &out); out.CSRF != "" {
		r.csrf = out.CSRF
	}
	return code
}

func (r *rig) browserCookie() *http.Cookie {
	u, _ := url.Parse(r.base + "/api/v1/auth/login")
	for _, c := range r.client.Jar.Cookies(u) {
		if c.Name == r.m.browserCookie() {
			return c
		}
	}
	return nil
}

func TestStrangersDoNotLockAKnownBrowser(t *testing.T) {
	r := newRig(t, behindProxy)
	owner := r.from("192.0.2.10", "")
	owner.login()
	owner.call("POST", "/users", map[string]any{"username": "op", "password": "operator password 123", "role": "operator"}, nil)
	owner.call("POST", "/auth/logout", nil, nil)

	// Everybody comes from one address, and the account is locked for all addresses as well.
	stranger := r.from("192.0.2.10", "")
	for stranger.signIn(testAdmin, "a wrong password") != 429 {
	}
	r.m.limiter.fail("name:admin", 1, time.Hour, time.Hour)
	r.m.limiter.fail("ip:192.0.2.10", 1, time.Hour, time.Hour)
	if code := r.from("203.0.113.9", "").signIn(testAdmin, testPassword); code != 429 {
		t.Fatalf("another browser while the account is locked: %d", code)
	}
	id, _ := r.m.knownBrowser(t.Context(), withCookie(owner.browserCookie()))
	for range 7 { // right passwords use nothing up, and the browser stays the same one
		if code := owner.signIn("Admin", testPassword); code != 200 {
			t.Fatalf("the owner's browser: %d", code)
		}
	}
	if again, _ := r.m.knownBrowser(t.Context(), withCookie(owner.browserCookie())); again != id || id == "" {
		t.Errorf("the browser was %q and is %q", id, again)
	}
	if code := owner.signIn("op", "operator password 123"); code != 429 {
		t.Errorf("another account in the owner's browser: %d", code)
	}

	// The cookie gives the normal number of tries, not more.
	for i := range 5 {
		if code := owner.signIn(testAdmin, "a wrong password"); code != 401 {
			t.Fatalf("wrong password %d: %d", i+1, code)
		}
	}
	if code := owner.signIn(testAdmin, testPassword); code != 429 {
		t.Errorf("after five wrong passwords: %d", code)
	}
	r.m.limiter.clear()

	// What is not a cookie of ours, or no longer, changes nothing.
	owner.login()
	good := owner.browserCookie().Value
	u, err := r.m.userByName(t.Context(), testAdmin)
	if err != nil {
		t.Fatal(err)
	}
	seal := func(parts ...string) string { return r.m.seal(strings.Join(parts, "|")) }
	soon := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	known := func(value string) bool {
		_, k := r.m.knownBrowser(t.Context(), withCookie(&http.Cookie{Name: r.m.browserCookie(), Value: value}))
		return k != nil
	}
	if !known(good) || !known(seal("browser", "x", u.ID, signInSecrets(u), soon)) {
		t.Fatal("a good cookie does not count")
	}
	flipped := []byte(good)
	flipped[20] ^= 1
	for name, value := range map[string]string{"empty": "", "changed": string(flipped), "not sealed": "browser|x|" + u.ID, "long": strings.Repeat("a", 5000),
		"for something else": seal("state", "x", u.ID, signInSecrets(u), soon), "over": seal("browser", "x", u.ID, signInSecrets(u), "2020-01-01T00:00:00Z"),
		"no such account": seal("browser", "x", "nobody", signInSecrets(u), soon), "old password": seal("browser", "x", u.ID, "abc", soon)} {
		if known(value) {
			t.Errorf("a cookie that is %s counts", name)
		}
	}

	// A new password ends the others, and not the browser in which it was chosen.
	other := r.from("192.0.2.30", "")
	other.login()
	owner.call("PUT", "/auth/password", map[string]string{"current": testPassword, "new": "a brand new password"}, nil)
	if known(other.browserCookie().Value) || !known(owner.browserCookie().Value) {
		t.Error("after a new password the wrong browser is known")
	}
}

func withCookie(c *http.Cookie) *http.Request {
	r := httptest.NewRequest("POST", "/", nil)
	r.AddCookie(c)
	return r
}

// Somebody who knows the password cannot keep the owner from entering the code.
func TestStrangersDoNotLockTheCodes(t *testing.T) {
	r := newRig(t, behindProxy)
	owner := r.from("192.0.2.10", "")
	owner.login()
	secret := owner.setUpCodes()
	owner.call("POST", "/auth/logout", nil, nil)
	thief := r.from("198.51.100.9", "")
	thief.signIn(testAdmin, testPassword)
	if thief.browserCookie() != nil {
		t.Error("a sign-in without the code made the browser known")
	}
	for i := 0; ; i++ {
		code, _, _ := thief.do("POST", "/auth/mfa", map[string]string{"code": "000000"})
		if code == 429 {
			if i != 5 {
				t.Errorf("%d codes were checked", i)
			}
			break
		}
	}
	owner.signIn(testAdmin, testPassword)
	owner.call("POST", "/auth/mfa", map[string]string{"code": totpCode(secret, time.Now())}, nil)
	owner.call("POST", "/auth/logout", nil, nil)
	owner.signIn(testAdmin, testPassword)
	for range 5 {
		owner.fail(401, "POST", "/auth/mfa", map[string]string{"code": "000000"})
	}
	owner.fail(429, "POST", "/auth/mfa", map[string]string{"code": totpCode(secret, time.Now().Add(30*time.Second))})
}

func TestStrangersDoNotLockPasskeys(t *testing.T) {
	r := localRig(t)
	r.login()
	key := r.addPasskey("Phone")
	r.m.limiter.fail("ip:127.0.0.1", 1, time.Hour, time.Hour)
	if code, raw := r.passkeySignIn(key); code != 200 {
		t.Errorf("a passkey in a known browser: %d %s", code, raw)
	}
	r.signedOut()
	r.browser(429, "POST", "/auth/passkey/options", map[string]any{}, nil)
}

// A device changes its IPv6 address within its network as often as it likes.
func TestSignInLockOverIPv6(t *testing.T) {
	r := newRig(t, behindProxy)
	for i := range 5 {
		if code := r.from("2001:db8:1::"+string(rune('1'+i)), "").signIn(testAdmin, "a wrong password"); code != 401 {
			t.Fatalf("try %d: %d", i+1, code)
		}
	}
	if code := r.from("2001:db8:1::ffff", "").signIn(testAdmin, testPassword); code != 429 {
		t.Errorf("a new address of the same network: %d", code)
	}
	if code := r.from("2001:db8:1:1::1", "").signIn(testAdmin, testPassword); code != 200 {
		t.Errorf("another network: %d", code)
	}
	// Behind a translator all of IPv4 is one such network, but not one person.
	for range 5 {
		r.from("64:ff9b::203.0.113.9", "").signIn(testAdmin, "a wrong password")
	}
	for ip, want := range map[string]int{"64:ff9b::203.0.113.9": 429, "203.0.113.9": 429, "64:ff9b::192.0.2.10": 200} {
		if code := r.from(ip, "").signIn(testAdmin, testPassword); code != want {
			t.Errorf("%s: %d, want %d", ip, code, want)
		}
	}
}

// ---- passkey or two-factor code ----

func TestSecondFactorForTheConsole(t *testing.T) {
	r := localRig(t)
	r.login()
	set := func(rule string) map[string]any { return map[string]any{"requireTwoFactor": rule} }
	rule := func(want string) {
		t.Helper()
		var a struct{ RequireTwoFactor string }
		if r.call("GET", "/console-access", nil, &a); a.RequireTwoFactor != want {
			t.Errorf("the rule is %q, want %q", a.RequireTwoFactor, want)
		}
	}
	r.fail(422, "PUT", "/console-access", set("everyone")) // it would limit this very session
	r.fail(422, "PUT", "/console-access", set("nonsense"))
	rule("off")
	key := r.addPasskey("Phone")
	r.fail(422, "PUT", "/console-access", set("everyone")) // still signed in with the password
	if code, raw := r.passkeySignIn(key); code != 200 {
		t.Fatalf("passkey: %d %s", code, raw)
	}
	var page map[string]any
	r.call("GET", "/settings", nil, &page)
	r.call("PUT", "/console-access", set("everyone"), nil)
	rule("everyone")
	r.call("GET", "/sites", nil, nil) // this session goes on

	// A Settings page from before does not take it back, and one that means it does.
	page["uploadMaxMB"] = 700
	r.call("PUT", "/settings", page, nil)
	rule("everyone")
	if st := r.m.settings(t.Context()); st.UploadMaxMB != 700 || st.RequireTwoFactorSeen != "" {
		t.Errorf("saved %d %q", st.UploadMaxMB, st.RequireTwoFactorSeen)
	}
	r.call("GET", "/settings", nil, &page)
	page["requireTwoFactor"] = "admins"
	r.call("PUT", "/settings", page, nil)
	rule("admins")
	r.requireTwoFactor("everyone") // the old settings route takes a passkey as well
	r.call("PUT", "/console-access", set("off"), nil)
	rule("off")
}

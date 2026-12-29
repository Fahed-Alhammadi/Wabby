package manager

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/fahed-alhammadi/wabby/internal/door"
)

// published is another address of the console's own port, like the one that Docker opens on the host.
func (r *rig) published() string {
	r.t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { ln.Close() })
	to := strings.TrimPrefix(r.base, "http://")
	go func() {
		for {
			in, err := ln.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial("tcp", to)
			if err != nil {
				in.Close()
				continue
			}
			go func() { io.Copy(out, in); out.Close() }()
			go func() { io.Copy(in, out); in.Close() }()
		}
	}()
	return "http://" + ln.Addr().String()
}

// A website from before 1.6 may lead to the console by the port that the host publishes.
func TestTheConsoleThroughThePortOfTheHost(t *testing.T) {
	r := newRig(t)
	r.login()
	op := r.operator()
	at := r.published()
	pool := r.create("pools", poolFor("host", at))
	site := r.create("sites", proxySite("Console", "old.test", pool))
	r.publish()

	other := r.visit("http://old.test")
	if msg := other.fail(403, "POST", "/auth/login", map[string]string{"username": "op", "password": "operator password 123"}); !contains(msg, at, "pool to "+r.base+" and publish, or sign in here first", door.OpenCommand) {
		t.Errorf("an operator comes first: %s", msg)
	}
	admin := r.visit("http://old.test")
	admin.login()
	admin.call("GET", "/auth/me", nil, nil)
	admin.call("GET", "/settings", nil, nil)
	other.loginAs("op", "operator password 123")
	other.call("GET", "/auth/me", nil, nil)
	var n int
	if r.m.db.QueryRow("SELECT COUNT(*) FROM audit_events WHERE action = 'auth.console' AND detail LIKE ?", "%"+at+"%").Scan(&n); n != 1 {
		t.Errorf("%d entries in the audit log", n)
	}

	// It is a name of the console from now on.
	op.fail(403, "PUT", "/sites/"+site, map[string]any{"data": proxySite("Mine", "old.test", pool)})
	op.fail(403, "POST", "/sites", map[string]any{"data": proxySite("Mine", "mine.test", pool)})
	op.fail(403, "PUT", "/pools/"+pool, map[string]any{"data": poolFor("host", "http://192.0.2.9:8090")})
	op.fail(403, "POST", "/pools", map[string]any{"data": poolFor("mine", at)})

	// It is still known after a start, and the engine is told again.
	r.stopConsole()
	r.startConsole()
	if !r.m.isConsoleAddress(at) {
		t.Fatal("forgotten with a restart")
	}
	r.login()
	r.call("DELETE", "/sites/"+site, nil, nil)
	r.publish()
	if r.m.db.QueryRow("SELECT COUNT(*) FROM sessions WHERE host = 'old.test'").Scan(&n); n != 0 {
		t.Errorf("%d sessions of the former name are left", n)
	}
	r.call("DELETE", "/pools/"+pool, nil, nil)
	r.publish()
	if r.m.isConsoleAddress(at) {
		t.Error("the address is still known although nothing leads there")
	}
}

// The short way for a website from before 1.6: the console's own address in the pool. Nobody has to sign in first,
// and what else the website does can stay.
func TestTheConsolesOwnAddressInThePool(t *testing.T) {
	r := newRig(t)
	r.login()
	r.operator()
	app := httptest.NewServer(http.NotFoundHandler())
	defer app.Close()
	pool := r.create("pools", poolFor("host", r.published()))
	site := withRoute(proxySite("Console", "old.test", pool), "/x", r.create("pools", poolFor("app", app.URL)))
	site["responseHeaders"] = map[string]string{"X-Robots-Tag": "noindex"}
	r.create("sites", site)
	r.publish()
	v := r.visit("http://old.test")
	if msg := v.fail(403, "POST", "/auth/login", map[string]string{"username": testAdmin, "password": testPassword}); !contains(msg, "adds headers", "pool of the website Console to "+r.base+" and publish") {
		t.Errorf("the reason: %s", msg)
	}
	r.call("PUT", "/pools/"+pool, map[string]any{"data": poolFor("host", r.base)}, nil)
	r.publish()
	for range 2 {
		v.loginAs("op", "operator password 123")
		v.call("GET", "/auth/me", nil, nil)
		v = r.visit("http://old.test")
	}
	if n := len(*r.m.consolePlaces.Load()); n != 0 {
		t.Errorf("%d addresses are remembered", n)
	}
}

// Another server in the pool would get the session of whoever signs in.
func TestNoSessionThroughAMixedPool(t *testing.T) {
	r := newRig(t)
	r.login()
	other := httptest.NewServer(http.NotFoundHandler())
	defer other.Close()
	at := r.published()
	mixed := poolFor("mixed", at, other.URL)
	mixed["upstreams"].([]map[string]any)[1]["backup"] = true
	r.create("sites", proxySite("Mixed", "mixed.test", r.create("pools", mixed)))
	r.publish()
	v := r.visit("http://mixed.test")
	if msg := v.fail(403, "POST", "/auth/login", map[string]string{"username": testAdmin, "password": testPassword}); !contains(msg, r.base+" as its only server") {
		t.Errorf("the reason: %s", msg)
	}
	if r.m.isConsoleAddress(at) || r.m.isConsoleAddress(other.URL) {
		t.Error("a server of the pool counts as the console")
	}
}

// Two installations, one behind the other: each takes only its own cookies out.
func TestAnotherWabbyBehindThisOne(t *testing.T) {
	front, back := newRig(t), newRig(t)
	front.login()
	back.login()
	front.create("sites", proxySite("Other", "other.test", front.create("pools", poolFor("other", back.base))))
	front.publish()
	v := front.visit("http://other.test")
	v.login()
	v.call("GET", "/auth/me", nil, nil)
	v.call("GET", "/settings", nil, nil)
	if front.m.instance == back.m.instance || len(*front.m.consolePlaces.Load())+len(*back.m.consolePlaces.Load()) != 0 {
		t.Errorf("the two were mixed up: %s %s", front.m.instance, back.m.instance)
	}
}

// Whoever can put a page at a name of the console can use it as whoever is signed in there. A website
// that proxies to the console's own port is such a name too.
func TestOperatorsAndAProxyToTheConsole(t *testing.T) {
	r := newRig(t)
	r.login()
	op := r.operator()
	app := httptest.NewServer(http.NotFoundHandler())
	defer app.Close()
	evil := op.create("pools", poolFor("evil", app.URL))
	r.publish() // r1: without the console
	pool := r.create("pools", poolFor("console", r.base))
	id := r.create("sites", proxySite("Console", "old.test", pool))
	r.publish()
	r.visit("http://old.test").login()

	extra := proxySite("Console", "old.test", pool)
	extra["routes"] = append(extra["routes"].([]map[string]any), proxySite("", "", evil)["routes"].([]map[string]any)[0])
	extra["routes"].([]map[string]any)[1]["match"] = map[string]any{"path": "/x", "pathType": "prefix"}
	if msg := op.fail(403, "PUT", "/sites/"+id, map[string]any{"data": extra}); !strings.Contains(msg, "Only an administrator can change it") {
		t.Errorf("a change of the website: %s", msg)
	}
	op.fail(403, "PUT", "/sites/"+id, map[string]any{"data": proxySite("Console", "old.test", evil)})
	op.fail(403, "DELETE", "/sites/"+id, nil)
	op.fail(403, "PUT", "/pools/"+pool, map[string]any{"data": poolFor("console", app.URL)})
	op.fail(403, "PUT", "/pools/"+evil, map[string]any{"data": poolFor("evil", app.URL, r.base)})
	op.fail(403, "DELETE", "/pools/"+pool, nil)
	op.fail(403, "POST", "/sites", map[string]any{"data": proxySite("Mine", "mine.test", pool)})
	op.call("PUT", "/pools/"+evil, map[string]any{"data": poolFor("evil", app.URL)}, nil)

	// The whole draft at once.
	var export map[string]any
	op.call("GET", "/config/export", nil, &export)
	pools := export["config"].(map[string]any)["resources"].(map[string]any)["pool"].([]any)
	for _, urls := range [][]string{{app.URL}, {r.base, app.URL}} { // instead of the console, and beside it
		for _, p := range pools {
			if p := p.(map[string]any); p["id"] == pool {
				p["data"] = poolFor("console", urls...)
			}
		}
		op.fail(403, "POST", "/config/import", export)
	}
	var revs []struct{ ID int }
	r.call("GET", "/config/revisions", nil, &revs)
	op.fail(403, "POST", fmt.Sprintf("/config/revisions/%d/rollback", revs[1].ID), nil)
	r.call("PUT", "/pools/"+pool, map[string]any{"data": poolFor("console", app.URL)}, nil)
	op.fail(403, "POST", "/config/discard", nil)
	r.call("POST", "/config/discard", nil, nil)

	// An administrator takes it away: the sessions end, and the name stays special.
	r.call("DELETE", "/sites/"+id, nil, nil)
	r.publish()
	var n int
	if r.m.db.QueryRow("SELECT COUNT(*) FROM sessions WHERE host = 'old.test'").Scan(&n); n != 0 {
		t.Errorf("%d sessions are left", n)
	}
	op.fail(403, "POST", "/sites", map[string]any{"data": proxySite("Mine", "old.test", evil)})
}

// A TCP stream gets what browsers send to its port, with the console's cookies over plain HTTP.
func TestOnlyAdministratorsForwardTCP(t *testing.T) {
	r := newRig(t)
	r.login()
	op := r.operator()
	stream := func(protocol, listen string) map[string]any {
		return map[string]any{"name": protocol + listen, "enabled": false, "protocol": protocol, "listen": listen, "upstreams": []string{"127.0.0.1:9"}}
	}
	r.publish() // r1: without a stream
	own := r.create("streams", stream("tcp", ":15432"))
	r.publish()

	op.fail(403, "POST", "/streams", map[string]any{"data": stream("tcp", ":15433")})
	op.fail(403, "PUT", "/streams/"+own, map[string]any{"data": stream("tcp", ":15434")})
	op.fail(403, "PUT", "/streams/"+own, map[string]any{"data": stream("udp", ":15432")})
	op.fail(403, "DELETE", "/streams/"+own, nil)
	udp := op.create("streams", stream("udp", ":15435"))
	op.fail(403, "PUT", "/streams/"+udp, map[string]any{"data": stream("tcp", ":15435")})
	op.call("DELETE", "/streams/"+udp, nil, nil)

	// The whole draft at once.
	var export map[string]any
	op.call("GET", "/config/export", nil, &export)
	streams := export["config"].(map[string]any)["resources"].(map[string]any)["stream"].([]any)
	streams[0].(map[string]any)["data"] = stream("tcp", ":15436")
	if msg := op.fail(403, "POST", "/config/import", export); !strings.Contains(msg, "TCP stream") {
		t.Errorf("an import: %s", msg)
	}
	var revs []struct{ ID int }
	r.call("GET", "/config/revisions", nil, &revs)
	op.fail(403, "POST", fmt.Sprintf("/config/revisions/%d/rollback", revs[1].ID), nil)

	// Other work goes on, with the stream of the administrator in place.
	op.create("sites", staticSite("One", "one.test"))
	op.call("POST", "/config/discard", nil, nil)
	op.create("sites", staticSite("One", "one.test"))
	op.publish()
	r.call("DELETE", "/streams/"+own, nil, nil)
	op.fail(403, "POST", "/config/discard", nil)
}

// Names of the console count from the moment they stop leading here, also when nobody signed in there.
func TestFormerNamesWithoutASignIn(t *testing.T) {
	r := newRig(t)
	r.login()
	op := r.operator()
	first := r.create("sites", consoleSite("Console", "console.test"))
	wild := r.create("sites", consoleSite("Wild", "*.lab.example"))
	page := consoleSite("Page", "login.test")
	page["type"] = "signin"
	page["routes"].([]map[string]any)[0]["action"] = map[string]any{"type": "signin", "signIn": map[string]any{}}
	last := r.create("sites", page)
	r.publish()
	for _, id := range []string{first, wild, last} {
		r.call("DELETE", "/sites/"+id, nil, nil)
	}
	r.publish()
	for _, name := range []string{"console.test", "login.test", "a.lab.example", "*.lab.example"} {
		if msg := op.fail(403, "POST", "/sites", map[string]any{"data": staticSite("Mine", name)}); !strings.Contains(msg, "or was one") {
			t.Errorf("%s: %s", name, msg)
		}
	}
	op.call("POST", "/sites", map[string]any{"data": staticSite("Mine", "app.example.test")}, nil)
}

// Sessions from before 1.6 have no name where they count, and a cookie that every Wabby used.
func TestSessionsFromBeforeEnd(t *testing.T) {
	r := newRig(t)
	r.login()
	r.m.db.Exec("UPDATE sessions SET host = ''")
	if code, _, _ := r.do("GET", "/auth/me", nil); code != 401 {
		t.Errorf("a session without a name: %d", code)
	}
	r.login()
	raw := r.client.Jar.Cookies(mustURL(r.base))[0].Value
	resp, err := http.DefaultClient.Do(&http.Request{Method: "GET", URL: mustURL(r.base + "/api/v1/auth/me"), Header: http.Header{"Cookie": {"wabby_session=" + raw}}})
	if err != nil || resp.StatusCode != 401 {
		t.Errorf("the old name of the cookie: %v %v", resp, err)
	}
}

// The name of a container cannot always be looked up. A pool that leads here must not lose the cookies.
func TestAServerNameThatCannotBeLookedUp(t *testing.T) {
	old := lookupHost
	t.Cleanup(func() { lookupHost = old })
	fails := true
	lookupHost = func(context.Context, string) ([]net.IPAddr, error) {
		if fails {
			return nil, errors.New("no answer")
		}
		return []net.IPAddr{{IP: net.IPv4(127, 0, 0, 1)}}, nil
	}
	forget := func() {
		selfHosts.Lock()
		clear(selfHosts.at)
		clear(selfHosts.failed)
		selfHosts.Unlock()
	}
	r := newRig(t)
	_, port, _ := net.SplitHostPort(r.m.Addr())
	at := "http://wabby-by-name.test:" + port
	if r.m.isOwnPort(at) || r.m.poolsUnsure.Load() == 0 || r.m.poolsDue() {
		t.Error("not marked to be asked again, or too early")
	}
	r.m.poolsUnsure.Store(1)
	if !r.m.poolsDue() || r.m.poolsDue() {
		t.Error("it is not due exactly once")
	}
	fails = false
	forget()
	if !r.m.isOwnPort(at) {
		t.Error("not found")
	}
	fails = true
	forget()
	if !r.m.isOwnPort(at) {
		t.Error("forgotten with one failed lookup")
	}
}

// A trusted proxy with a header of its own names another proxy, which nobody entered.
func TestAnotherProxyInAHeaderOfItsOwn(t *testing.T) {
	ps, _ := parseProxies([]door.ProxyRanges{{Header: "X-Real-Ip", Ranges: []string{"10.0.0.5/32", "10.0.0.6/32"}}})
	for _, c := range []struct{ real, forwarded, want string }{
		{"10.0.0.9", "203.0.113.7", "10.0.0.9"},
		{"10.0.0.9", "203.0.113.7, 10.0.0.9", "10.0.0.9"},
		{"10.0.0.9", "10.0.0.9, 203.0.113.7", "203.0.113.7"}, // the visitor wrote the first one
		{"10.0.0.9", "words", "10.0.0.9"},
		{"192.0.2.10", "192.0.2.10", ""},
		{"192.0.2.10", "192.0.2.10, 10.0.0.6", ""},
		{"192.0.2.10", "10.0.0.6", ""},
		{"192.0.2.10", "", ""},
	} {
		h := http.Header{"X-Real-Ip": {c.real}}
		if c.forwarded != "" {
			h.Set("X-Forwarded-For", c.forwarded)
		}
		got := ps.unentered(door.ReadSender(netip.MustParseAddr("10.0.0.5"), h))
		if got.IsValid() != (c.want != "") || got.IsValid() && got.String() != c.want {
			t.Errorf("%s with %q: %v, want %q", c.real, c.forwarded, got, c.want)
		}
	}
}

// Docker gives its networks public addresses over IPv6. A range there also has the gateway.
func TestARangeOfAPublicNetworkOfThisMachine(t *testing.T) {
	old := ownNets
	t.Cleanup(func() { ownNets = old })
	ownNets = func() []netip.Prefix { return []netip.Prefix{netip.MustParsePrefix("2001:db8:1::/64")} }
	h := http.Header{"X-Forwarded-For": {"198.51.100.4, 2001:db8:1::1"}}
	peer := netip.MustParseAddr("2001:db8:1::21")
	for _, c := range []string{"2001:db8:1::/64", "2001:db8::/32", "2001:db8:1::20/124"} {
		wide, _ := parseProxies([]door.ProxyRanges{{Ranges: []string{c}}})
		if at, known := wide.visitor(door.ReadSender(peer, h)); known || !localRange(netip.MustParsePrefix(c)) {
			t.Errorf("%s: %v is believed", c, at)
		}
	}
	single, _ := parseProxies([]door.ProxyRanges{{Ranges: []string{"2001:db8:1::21/128"}}})
	if at, known := single.visitor(door.ReadSender(peer, h)); !known || at.String() != "2001:db8:1::1" {
		t.Errorf("a single address: %v %v", at, known)
	}
	if localRange(netip.MustParsePrefix("2001:db8:2::/64")) {
		t.Error("a network of somebody else is refused")
	}
	if nets := old(); !slices.Contains(nets, netip.MustParsePrefix("127.0.0.0/8")) {
		t.Errorf("the networks of this machine: %v", nets)
	}
}

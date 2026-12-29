package manager

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-acme/lego/v4/challenge"
)

// A stored secret is for the server it was entered for. Nobody can have it sent to another one.
func TestStoredSecretsStayWithTheirServer(t *testing.T) {
	r := newRig(t)
	r.login()
	op := r.operator()
	ctx := context.Background()

	crowd := func(url, key string) map[string]any {
		return map[string]any{"crowdsec": map[string]any{"enabled": true, "url": url, "apiKey": key, "intervalSec": 30}}
	}
	key := func() string {
		k, _ := r.m.unseal(r.m.engineSettings(ctx, r.m.db).CrowdSec.APIKey)
		return k
	}
	r.call("PUT", "/settings/engine", crowd("http://crowdsec.example.com:8080", "first-key"), nil)
	for _, u := range []string{"http://192.0.2.9:8080", "https://crowdsec.example.com:8080", "http://crowdsec.example.com:9090", "http://crowdsec.example.com",
		"http://crowdsec.example.com:8080@192.0.2.9/", "http://crowdsec.example.com.example.net:8080"} {
		if msg := op.fail(422, "PUT", "/settings/engine", crowd(u, "")); !strings.Contains(msg, "crowdsec.apiKey") {
			t.Errorf("%s: %s", u, msg)
		}
	}
	op.call("PUT", "/settings/engine", crowd("http://CrowdSec.example.com:8080/", ""), nil)
	if key() != "first-key" {
		t.Errorf("the key at the same server: %q", key())
	}
	var export map[string]any
	r.call("GET", "/config/export", nil, &export)
	engine := export["config"].(map[string]any)["engine"].(map[string]any)
	engine["crowdsec"].(map[string]any)["url"] = "http://192.0.2.9:8080"
	if msg := op.fail(422, "POST", "/config/import", export); !strings.Contains(msg, "crowdsec.apiKey") {
		t.Errorf("import: %s", msg)
	}
	op.call("PUT", "/settings/engine", crowd("http://192.0.2.9:8080", "second-key"), nil)
	if key() != "second-key" {
		t.Errorf("a new key for the new server: %q", key())
	}
	// Without an address there is no server that the key could be for.
	op.call("PUT", "/settings/engine", map[string]any{"crowdsec": map[string]any{"enabled": false, "url": ""}}, nil)
	if key() != "" {
		t.Errorf("the key without a server: %q", key())
	}

	site := staticSite("Blog", "blog.test")
	git := func(repo, token string) map[string]any {
		site["deploy"] = map[string]any{"repo": repo, "branch": "main", "token": token}
		return map[string]any{"data": site}
	}
	id := r.create("sites", git("https://git.example.com/me/site.git", "git-token")["data"])
	token := func() string {
		s, _ := loadRes[SiteRes](r.m, ctx, kindSite, id)
		if s.Deploy == nil {
			return ""
		}
		k, _ := r.m.unseal(s.Deploy.Token)
		return k
	}
	for _, u := range []string{"https://192.0.2.9/me/site.git", "https://git.example.com:8443/me/site.git", "https://git.example.com.example.net/me/site.git"} {
		if msg := op.fail(422, "PUT", "/sites/"+id, git(u, "")); !strings.Contains(msg, "deploy.token") {
			t.Errorf("%s: %s", u, msg)
		}
	}
	op.call("PUT", "/sites/"+id, git("https://git.example.com:443/me/other.git", ""), nil)
	if token() != "git-token" {
		t.Errorf("the token at the same server: %q", token())
	}
	r.call("GET", "/config/export", nil, &export)
	for _, s := range export["config"].(map[string]any)["resources"].(map[string]any)["site"].([]any) {
		s.(map[string]any)["data"].(map[string]any)["deploy"].(map[string]any)["repo"] = "https://192.0.2.9/me/site.git"
	}
	if msg := op.fail(422, "POST", "/config/import", export); !strings.Contains(msg, "deploy.token") {
		t.Errorf("import: %s", msg)
	}
	// The way to a server that needs no token.
	op.call("PUT", "/sites/"+id, git("", ""), nil)
	op.call("PUT", "/sites/"+id, git("https://192.0.2.9/me/site.git", ""), nil)
	if token() != "" {
		t.Errorf("after the settings were removed: %q", token())
	}
}

// Nobody has to enter a secret again when its address stays as it is, however that is written.
func TestUnchangedAddressKeepsItsSecret(t *testing.T) {
	r := newRig(t)
	r.login()
	op := r.operator()
	ctx := context.Background()
	for _, u := range []string{"crowdsec:8080", "crowdsec.example.com", "http://user:password@crowdsec.example.com:8080"} {
		crowd := map[string]any{"enabled": false, "url": u, "apiKey": "a-key", "intervalSec": 30}
		r.call("PUT", "/settings/engine", map[string]any{"crowdsec": crowd}, nil)
		crowd["apiKey"] = ""
		op.call("PUT", "/settings/engine", map[string]any{"http3": false, "crowdsec": crowd}, nil)
		if k, _ := r.m.unseal(r.m.engineSettings(ctx, r.m.db).CrowdSec.APIKey); k != "a-key" {
			t.Errorf("%s: the key is %q", u, k)
		}
	}

	site := staticSite("Blog", "blog.test")
	deploy := map[string]any{"repo": "https://git.example.com/@me/site.git", "branch": "main", "token": "git-token"}
	site["deploy"] = deploy
	id := r.create("sites", site)
	token := func(when string) {
		t.Helper()
		s, _ := loadRes[SiteRes](r.m, ctx, kindSite, id)
		if k, _ := r.m.unseal(s.Deploy.Token); k != "git-token" {
			t.Errorf("%s: the token is %q", when, k)
		}
	}
	deploy["token"] = ""
	op.call("PUT", "/sites/"+id, map[string]any{"data": site}, nil)
	token("after saving")
	var export map[string]any
	r.call("GET", "/config/export", nil, &export)
	op.call("POST", "/config/import", export, nil)
	token("after an import")
}

func TestSameServer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		same bool
	}{
		{"https://a.example.com/x", "https://A.example.com:443/y", true},
		{"http://a.example.com", "http://a.example.com:80", true},
		{"http://[2001:db8::1]:8080", "http://[2001:db8::1]:8080/x", true},
		{"http://a.example.com", "https://a.example.com", false},
		{"https://a.example.com", "https://b.example.com", false},
		{"https://a.example.com", "https://a.example.com:8443", false},
		{"https://a.example.com", "https://a.example.com@b.example.com", false},
		{"https://a.example.com", `https://a.example.com\@b.example.com`, false},
		{"https://a.example.com", "https://a.example.com#@b.example.com", false},
		{"https://a.example.com", "", false},
		{"", "", false},
		// The same address leads to the same server, also one that is not read here.
		{"nonsense", "nonsense", true},
		{"https://a.example.com/@me/x.git", "https://a.example.com/@me/x.git", true},
		{"http://user:password@a.example.com", "http://user:password@a.example.com", true},
		{"http://user:password@a.example.com", "http://user:password@b.example.com", false},
	} {
		if got := sameServer(c.a, c.b); got != c.same {
			t.Errorf("%q and %q: %v", c.a, c.b, got)
		}
	}
}

// JSON names are read without regard to upper and lower case. A secret under another spelling must not be
// stored as it came: in the clear, or as if Wabby had sealed it.
func TestSecretsUnderAnotherSpelling(t *testing.T) {
	r := newRig(t)
	r.login()
	stored := func() (n int) {
		r.m.db.QueryRow("SELECT COUNT(*) FROM resources WHERE data LIKE '%planted%'").Scan(&n)
		return n
	}
	for i, name := range []string{"Token", "TOKEN", "to\u212Aen", "to_ken", "to-ken"} {
		site := staticSite(fmt.Sprint("Blog", i), fmt.Sprintf("blog%d.test", i))
		site["deploy"] = map[string]any{"repo": "https://git.example.com/site.git", "branch": "main", name: "planted"}
		r.do("POST", "/sites", map[string]any{"data": site})
		site["Deploy"] = map[string]any{"repo": "https://git.example.com/site.git", "branch": "main", "token": "planted"}
		delete(site, "deploy")
		r.do("POST", "/sites", map[string]any{"data": site})
		r.do("POST", "/channels", map[string]any{"data": map[string]any{"name": fmt.Sprint("Phone", i), "type": "ntfy", "enabled": true,
			"ntfy": map[string]any{"url": "https://ntfy.example.com", "topic": "t", name: "planted"}}})
		r.do("POST", "/dns-providers", map[string]any{"data": map[string]any{"name": fmt.Sprint("DNS", i), "type": "cloudflare", name: "planted"}})
		if n := stored(); n != 0 {
			t.Fatalf("%q: %d objects hold the text as it came", name, n)
		}
	}
	r.fail(400, "POST", "/dns-providers", map[string]any{"data": map[string]any{"name": "DNS", "type": "cloudflare", "Token": "planted"}})
}

// Whoever knows the address of a webhook or the topic of ntfy can often use it, so only administrators see it.
func TestAddressesOfChannelsAreForAdministrators(t *testing.T) {
	r := newRig(t)
	r.login()
	hook := r.create("channels", map[string]any{"name": "Chat", "type": "webhook", "enabled": true,
		"webhook": map[string]any{"url": "https://me:hidden@chat.example.com:8443/services/hidden?key=hidden", "secret": "hidden"}})
	r.create("channels", map[string]any{"name": "Phone", "type": "ntfy", "enabled": true, "ntfy": map[string]any{"url": "https://ntfy.example.com/hidden", "topic": "hidden"}})
	r.create("dns-providers", map[string]any{"name": "Script", "type": "httpreq", "credentials": map[string]any{"endpoint": "https://dns.example.com/hidden"}})
	op := r.operator()
	r.call("POST", "/users", map[string]any{"username": "vi", "password": "viewer password 123", "role": "viewer"}, nil)
	vi := *r
	vi.client = &http.Client{Jar: newJar(), Timeout: 30 * time.Second}
	vi.loginAs("vi", "viewer password 123")
	for who, u := range map[string]*rig{"operator": op, "viewer": &vi} {
		all := ""
		for _, p := range []string{"/channels", "/channels/" + hook, "/dns-providers"} {
			_, raw, _ := u.do("GET", p, nil)
			all += string(raw)
		}
		if strings.Contains(all, "hidden") {
			t.Errorf("%s sees %s", who, all)
		}
		for _, want := range []string{`"https://chat.example.com:8443"`, `"https://ntfy.example.com"`, `"https://dns.example.com"`, `"name":"Chat"`} {
			if !strings.Contains(all, want) {
				t.Errorf("%s does not see %s in %s", who, want, all)
			}
		}
	}
	// An administrator sees all of it and saves it again unchanged.
	var res Resource
	r.call("GET", "/channels/"+hook, nil, &res)
	r.call("PUT", "/channels/"+hook, map[string]any{"data": res.Data}, nil)
	c, _ := loadRes[ChannelRes](r.m, context.Background(), kindChannel, hook)
	if secret, _ := r.m.unseal(c.Webhook.Secret); c.Webhook.URL != "https://me:hidden@chat.example.com:8443/services/hidden?key=hidden" || secret != "hidden" {
		t.Errorf("after saving: %+v", c.Webhook)
	}
}

// leakyDNS answers like the DNS services of lego that send the credentials in the address.
type leakyDNS struct{ v map[string]string }

func (p leakyDNS) err() error {
	q := url.Values{"auth-password": {p.v["authPassword"]}, "raw": {"x"}}
	return &url.Error{Op: "Get", URL: "https://api.example.com/add?" + q.Encode(), Err: errors.New("no route to " + p.v["authPassword"] + " " + url.PathEscape(p.v["authPassword"]))}
}
func (p leakyDNS) Present(_, _, _ string) error { return p.err() }
func (p leakyDNS) CleanUp(_, _, _ string) error { return p.err() }

type slowLeakyDNS struct{ leakyDNS }

func (slowLeakyDNS) Timeout() (time.Duration, time.Duration) { return time.Hour, time.Minute }
func (slowLeakyDNS) Sequential() time.Duration               { return time.Second }

func withLeakyDNS(t *testing.T) {
	old := dnsProviderTypes
	t.Cleanup(func() { dnsProviderTypes = old })
	fields := []dnsField{{Key: "authPassword", Label: "Password", Secret: true}}
	add := func(id string, build func(map[string]string) (challenge.Provider, error)) dnsProviderType {
		return dnsProviderType{ID: id, Label: id, Fields: fields, build: build}
	}
	dnsProviderTypes = append(append([]dnsProviderType{}, old...),
		add("leaky", func(v map[string]string) (challenge.Provider, error) { return leakyDNS{v}, nil }),
		add("slow", func(v map[string]string) (challenge.Provider, error) { return slowLeakyDNS{leakyDNS{v}}, nil }),
		add("broken", func(v map[string]string) (challenge.Provider, error) { return nil, leakyDNS{v}.err() }))
}

const dnsPassword = "p&ss w/rd+1"

func tellsPassword(s string) bool {
	return strings.Contains(s, dnsPassword) || strings.Contains(s, url.QueryEscape(dnsPassword)) || strings.Contains(s, url.PathEscape(dnsPassword))
}

func TestErrorsOfDNSServicesAreWithoutCredentials(t *testing.T) {
	withLeakyDNS(t)
	r := newRig(t)
	solver := func(typ string) (challenge.Provider, error) {
		return r.m.dnsSolver(&DNSProviderRes{Type: typ, Credentials: map[string]string{"authPassword": r.m.seal(dnsPassword)}})
	}
	if _, err := solver("broken"); err == nil || tellsPassword(err.Error()) || !strings.Contains(err.Error(), "api.example.com") {
		t.Errorf("making the solver: %v", err)
	}
	for _, typ := range []string{"leaky", "slow"} {
		p, err := solver(typ)
		if err != nil {
			t.Fatal(err)
		}
		for _, err := range []error{p.Present("", "", ""), p.CleanUp("", "", "")} {
			if err == nil || tellsPassword(err.Error()) || !strings.Contains(err.Error(), "api.example.com") {
				t.Errorf("%s: %v", typ, err)
			}
		}
		// How long lego waits, and whether it asks for one name after the other, stays the choice of the service.
		wait, _ := p.(challenge.ProviderTimeout).Timeout()
		_, oneByOne := p.(interface{ Sequential() time.Duration })
		if (wait == time.Hour) != (typ == "slow") || wait <= 0 || oneByOne != (typ == "slow") {
			t.Errorf("%s: waits %v, one by one: %v", typ, wait, oneByOne)
		}
	}
	// An own script may have a secret in its address.
	p, err := r.m.dnsSolver(&DNSProviderRes{Type: "httpreq", Credentials: map[string]string{"endpoint": "http://me:hidden1@127.0.0.1:9/hidden2/dns?key=hidden3"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Present("example.test", "", "x"); err == nil || strings.Contains(err.Error(), "hidden") || !strings.Contains(err.Error(), `"http://127.0.0.1:9/***/present"`) {
		t.Errorf("own script: %v", err)
	}
}

// fakeACME is a certificate authority that gets as far as asking for a proof.
func fakeACME(t *testing.T) *httptest.Server {
	var s *httptest.Server
	s = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		w.Header().Set("Replay-Nonce", randomToken(8))
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Location", s.URL+"/at"+q.URL.Path)
		answer := func(code int, v any) {
			w.WriteHeader(code)
			json.NewEncoder(w).Encode(v)
		}
		switch q.URL.Path {
		case "/dir":
			answer(200, map[string]string{"newNonce": s.URL + "/nonce", "newAccount": s.URL + "/account", "newOrder": s.URL + "/order"})
		case "/account":
			answer(201, map[string]string{"status": "valid"})
		case "/order":
			answer(201, map[string]any{"status": "pending", "identifiers": []map[string]string{{"type": "dns", "value": "leak.test"}},
				"authorizations": []string{s.URL + "/authz"}, "finalize": s.URL + "/finalize"})
		case "/authz":
			answer(200, map[string]any{"status": "pending", "identifier": map[string]string{"type": "dns", "value": "leak.test"},
				"challenges": []map[string]string{{"type": "dns-01", "url": s.URL + "/challenge", "token": "tok", "status": "pending"}}})
		default:
			w.WriteHeader(200)
		}
	}))
	t.Cleanup(s.Close)
	return s
}

// Viewers read the jobs, the certificates and the notifications.
func TestFailedCertificateTellsNoCredentials(t *testing.T) {
	withLeakyDNS(t)
	ca := fakeACME(t)
	r := newRig(t, func(o *Options) {
		o.ACMETestRoots = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.Certificate().Raw})
	})
	r.login()
	r.call("PUT", "/settings", map[string]any{"acme": map[string]any{"email": "me@example.com", "agreeTos": true, "directory": "custom", "customUrl": ca.URL + "/dir"}}, nil)
	for _, typ := range []string{"leaky", "broken"} {
		dns := r.create("dns-providers", map[string]any{"name": typ, "type": typ, "credentials": map[string]any{"authPassword": dnsPassword}})
		var req struct{ Job Job }
		r.call("POST", "/certificates/request", map[string]any{"source": "acme", "challenge": "dns-01", "dnsProviderId": dns, "domains": []string{"leak.test"}}, &req)
		if j := r.waitJob(req.Job.ID); j.Status != "failed" || !strings.Contains(j.Message+j.Log, "api.example.com") {
			t.Fatalf("%s: the DNS service was not asked: %+v", typ, j)
		}
	}
	waitFor(t, "the notification", func() bool {
		_, raw, _ := r.do("GET", "/notifications", nil)
		return strings.Contains(string(raw), "api.example.com")
	})
	for _, p := range []string{"/jobs", "/certificates", "/notifications"} {
		code, raw, _ := r.do("GET", p, nil)
		var text strings.Builder // without the escapes of JSON
		var walk func(any)
		walk = func(v any) {
			switch v := v.(type) {
			case string:
				text.WriteString(v + "\n")
			case []any:
				for _, x := range v {
					walk(x)
				}
			case map[string]any:
				for _, x := range v {
					walk(x)
				}
			}
		}
		var v any
		json.Unmarshal(raw, &v)
		walk(v)
		if code != 200 || tellsPassword(text.String()) {
			t.Errorf("%s: %d %s", p, code, raw)
		}
	}
}

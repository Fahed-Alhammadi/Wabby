package manager

import (
	"context"
	"crypto/tls"
	"errors"
	"net/netip"
	"strings"
	"testing"
)

func (s *signInTest) policies() map[string]string {
	var list []Resource
	s.call("GET", "/access-policies", nil, &list)
	out := map[string]string{}
	for _, r := range list {
		out[r.Name] = r.ID
	}
	return out
}

func (s *signInTest) policyOf(site string) (string, AccessPolicyRes) {
	s.t.Helper()
	var r Resource
	s.call("GET", "/sites/"+site, nil, &r)
	var d SiteRes
	jsonInto(s.t, r.Data, &d)
	var p AccessPolicyRes
	if d.AccessPolicyID != "" {
		var pr Resource
		s.call("GET", "/access-policies/"+d.AccessPolicyID, nil, &pr)
		jsonInto(s.t, pr.Data, &p)
	}
	return d.AccessPolicyID, p
}

func TestWhoCanOpenAWebsite(t *testing.T) {
	s := signInRig(t)
	id, _ := s.add("jane", s.family)
	secure := func(name, domain string) map[string]any {
		x := staticSite(name, domain)
		x["certMode"], x["tls"] = "internal", map[string]any{"enabled": true}
		return x
	}
	wiki, notes := s.create("sites", secure("Wiki", "wiki.test")), s.create("sites", secure("Notes", "notes.test"))
	who := func(site string, body map[string]any) { s.call("PUT", "/signin-page/apps/"+site, body, nil) }
	before := len(s.policies())

	// Two websites with the same people share one policy, which nobody had to make.
	who(wiki, map[string]any{"protected": true, "everyone": true})
	who(notes, map[string]any{"protected": true, "everyone": true, "groups": []string{s.family}})
	a, p := s.policyOf(wiki)
	b, _ := s.policyOf(notes)
	if a == "" || a != b || !p.Auto || p.Name != "Everybody who signs in" || len(s.policies()) != before+1 {
		t.Errorf("%q %q %+v %v", a, b, p, s.policies())
	}
	// One of them changes: the other keeps what it has.
	who(wiki, map[string]any{"protected": true, "visitors": []string{id}, "openPaths": []string{"/api"}})
	if a2, p := s.policyOf(wiki); a2 == a || p.Name != "jane (open: /api)" || len(p.SignIn.OpenPaths) != 1 {
		t.Errorf("%+v", p)
	}
	if b2, _ := s.policyOf(notes); b2 != b {
		t.Error("the other website changed too")
	}
	// A policy that somebody made by hand is used as it is, and never removed.
	who(notes, map[string]any{"protected": true, "groups": []string{s.family}, "openPaths": []string{"/api"}})
	if b3, p := s.policyOf(notes); p.Name != "Family" || p.Auto || s.policies()["Everybody who signs in"] != "" {
		t.Errorf("%s %+v %v", b3, p, s.policies())
	}
	who(notes, map[string]any{"protected": false})
	who(wiki, map[string]any{"protected": false})
	if a, _ := s.policyOf(wiki); a != "" || len(s.policies()) != before {
		t.Errorf("left behind: %v", s.policies())
	}
	// Edited by hand, it is theirs.
	who(wiki, map[string]any{"protected": true, "everyone": true})
	pid, p := s.policyOf(wiki)
	s.call("PUT", "/access-policies/"+pid, map[string]any{"data": map[string]any{"name": "Mine", "type": "signin", "auto": true, "signIn": map[string]any{"everyone": true}}}, nil)
	who(wiki, map[string]any{"protected": false})
	if s.policies()["Mine"] == "" {
		t.Error("a policy that was edited by hand is gone")
	}

	// It is really asked for once published, and the rest of the website is as before.
	who(wiki, map[string]any{"protected": true, "groups": []string{s.family}})
	s.publish()
	waitFor(t, "the certificate of the wiki", func() bool {
		c, err := tls.Dial("tcp", s.eng.Addr("https"), &tls.Config{ServerName: "wiki.test", InsecureSkipVerify: true})
		if err == nil {
			c.Close()
		}
		return err == nil
	})
	if at, _, _ := s.person().open("https://wiki.test/"); !strings.HasPrefix(at, "https://login.test/?") {
		t.Errorf("open at %s", at)
	}

	plain := s.create("sites", staticSite("Plain", "plain.test"))
	if msg := s.fail(409, "PUT", "/signin-page/apps/"+plain, map[string]any{"protected": true, "everyone": true}); !strings.Contains(msg, "needs HTTPS") {
		t.Errorf("%s", msg)
	}
	s.fail(422, "PUT", "/signin-page/apps/"+wiki, map[string]any{"protected": true})
	s.fail(422, "PUT", "/signin-page/apps/"+wiki, map[string]any{"protected": true, "groups": []string{"nope"}})
	var page struct{ SiteID string }
	s.call("GET", "/signin-page", nil, &page)
	s.fail(409, "PUT", "/signin-page/apps/"+page.SiteID, map[string]any{"protected": true, "everyone": true})
	s.fail(404, "PUT", "/signin-page/apps/nope", map[string]any{"protected": false})
}

func TestNameLeadsToThisServer(t *testing.T) {
	s := signInRig(t)
	dns := map[string]string{"app.test": "192.0.2.6", "same.test": "192.0.2.6", "else.test": "198.51.100.9"}
	s.m.lookup = func(_ context.Context, host string) ([]netip.Addr, error) {
		if a := dns[host]; a != "" {
			return []netip.Addr{netip.MustParseAddr(a)}, nil
		}
		return nil, errors.New("no such host")
	}
	check := func(name string) (n nameCheck) {
		s.call("GET", "/signin-page/check?name="+name, nil, &n)
		return n
	}
	for name, want := range map[string]nameCheck{"same.test": {"same", "app.test"}, "else.test": {"other", "app.test"}, "typo.test": {"unknown", "app.test"}} {
		if got := check(name); got != want {
			t.Errorf("%s: %+v, want %+v", name, got, want)
		}
	}
	delete(dns, "app.test")
	if got := check("same.test"); got.State != "found" {
		t.Errorf("nothing to compare with: %+v", got)
	}
	s.fail(422, "GET", "/signin-page/check?name=*.test", nil)
}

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
	changes := func() (n int) {
		var st struct{ Changes int }
		s.call("GET", "/config/status", nil, &st)
		return st.Changes
	}
	s.publish()

	// Each website has a policy of its own, which nobody had to make. Its name says nothing about people.
	who(wiki, map[string]any{"protected": true, "everyone": true})
	who(notes, map[string]any{"protected": true, "visitors": []string{id}, "openPaths": []string{"/api"}})
	a, p := s.policyOf(wiki)
	b, q := s.policyOf(notes)
	if a == "" || a == b || !p.Auto || p.Name != "Who can open Wiki" || q.Name != "Who can open Notes" || len(q.SignIn.OpenPaths) != 1 {
		t.Errorf("%q %q %+v %+v", a, b, p, q)
	}
	// Changed again, it stays the same policy, and the other website is not touched.
	who(notes, map[string]any{"protected": true, "groups": []string{s.family}})
	if b2, q := s.policyOf(notes); b2 != b || len(q.SignIn.Visitors) != 0 || !q.Auto {
		t.Errorf("%s %+v", b2, q)
	}
	// The policy "Family" that somebody made for another website is not joined.
	if b2, _ := s.policyOf(notes); b2 == s.policies()["Family"] {
		t.Error("joined a policy of another website")
	}
	// Back to how it was: nothing is left behind, and there is nothing to publish.
	who(notes, map[string]any{"protected": false})
	who(wiki, map[string]any{"protected": false})
	if a, _ := s.policyOf(wiki); a != "" || len(s.policies()) != before || changes() != 0 {
		t.Errorf("left behind: %v, changes %d", s.policies(), changes())
	}
	// A policy made by hand stays with its website while the same people are chosen.
	hand := s.create("access-policies", map[string]any{"name": "By hand", "type": "signin", "signIn": map[string]any{"groups": []string{s.family}, "allowCrossSite": true}})
	var r Resource
	s.call("GET", "/sites/"+notes, nil, &r)
	var d map[string]any
	jsonInto(t, r.Data, &d)
	d["accessPolicyId"] = hand
	s.call("PUT", "/sites/"+notes, map[string]any{"data": d}, nil)
	who(notes, map[string]any{"protected": true, "groups": []string{s.family}})
	if b, _ := s.policyOf(notes); b != hand {
		t.Error("the same choice moved the website to another policy")
	}
	who(notes, map[string]any{"protected": true, "everyone": true})
	if b, q := s.policyOf(notes); b == hand || !q.SignIn.AllowCrossSite || s.policies()["By hand"] == "" {
		t.Errorf("%s %+v", b, q)
	}
	// Edited by hand, an automatic one is theirs.
	who(wiki, map[string]any{"protected": true, "everyone": true})
	pid, _ := s.policyOf(wiki)
	s.call("PUT", "/access-policies/"+pid, map[string]any{"data": map[string]any{"name": "Mine", "type": "signin", "auto": true, "signIn": map[string]any{"everyone": true}}}, nil)
	who(wiki, map[string]any{"protected": true, "visitors": []string{id}})
	if w, _ := s.policyOf(wiki); w == pid || s.policies()["Mine"] != pid {
		t.Errorf("a policy that was edited by hand was changed: %v", s.policies())
	}
	who(wiki, map[string]any{"protected": false})
	if s.policies()["Mine"] == "" {
		t.Error("a policy that was edited by hand is gone")
	}

	// A website that goes takes its policy along, so that the person can go too.
	long := s.create("sites", secure(strings.Repeat("موقع ", 11), "long.test"))
	who(long, map[string]any{"protected": true, "visitors": []string{id}})
	s.call("DELETE", "/sites/"+long, nil, nil)
	for name := range s.policies() {
		if strings.Contains(name, "موقع") {
			t.Errorf("left behind: %s", name)
		}
	}
	// Somebody else was faster.
	s.call("GET", "/sites/"+wiki, nil, &r)
	who(wiki, map[string]any{"protected": true, "everyone": true, "version": r.Version})
	s.fail(409, "PUT", "/signin-page/apps/"+wiki, map[string]any{"protected": false, "version": r.Version})
	// A rule on the path / decides, so a choice for the website would be a lie.
	open := secure("Open root", "root.test")
	open["routes"].([]map[string]any)[0]["accessPolicyId"] = "none"
	root := s.create("sites", open)
	if msg := s.fail(409, "PUT", "/signin-page/apps/"+root, map[string]any{"protected": true, "everyone": true}); !strings.Contains(msg, "rules of their own") {
		t.Errorf("%s", msg)
	}
	s.call("DELETE", "/sites/"+root, nil, nil)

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

package config

import (
	"encoding/base64"
	"strings"
	"testing"
)

func fixed(id, path string) Route {
	return Route{ID: id, Match: Match{Path: path, PathType: PathPrefix}, Action: Action{Type: ActionFixed, Fixed: &FixedAction{Status: 200}}}
}

func signInSnapshot() *Snapshot {
	s := Empty()
	s.Revision = "r1"
	tls := SiteTLS{Enabled: true}
	s.Global.SignIn = &SignInPage{URL: "https://login.test", PublicKey: base64.StdEncoding.EncodeToString(make([]byte, 32))}
	s.AccessPolicies = []AccessPolicy{{ID: "all", Name: "all", Type: PolicySignIn, SignIn: &SignInPolicy{Everyone: true}}}
	s.Sites = []Site{
		{ID: "login", Name: "login", Domains: []string{"login.test"}, TLS: SiteTLS{Enabled: true, RedirectHTTP: true}, Routes: []Route{{ID: "r", Match: Match{Path: "/", PathType: PathPrefix}, Action: Action{Type: ActionSignIn, SignIn: &SignInAction{}}}}},
		{ID: "app", Name: "app", Domains: []string{"app.test"}, TLS: tls, AccessPolicyID: "all", Routes: []Route{fixed("r", "/")}},
	}
	return s
}

func TestSignInConfiguration(t *testing.T) {
	if err := Validate(signInSnapshot(), Options{}); err != nil {
		t.Fatalf("a good one is refused: %v", err)
	}
	for name, c := range map[string]struct {
		change func(*Snapshot)
		want   string
	}{
		"no sign-in page":        {func(s *Snapshot) { s.Global.SignIn = nil }, "there is none"},
		"website without HTTPS":  {func(s *Snapshot) { s.Sites[1].TLS.Enabled = false }, "needs HTTPS"},
		"page without HTTPS":     {func(s *Snapshot) { s.Sites[0].TLS.Enabled = false }, "needs HTTPS"},
		"the page behind itself": {func(s *Snapshot) { s.Sites[0].AccessPolicyID = "all" }, "cannot be behind"},
		"the console behind it": {func(s *Snapshot) {
			s.Sites[1].Routes[0].Action = Action{Type: ActionConsole, Console: &ConsoleAction{}}
		}, "cannot be behind"},
		"two pages": {func(s *Snapshot) {
			two := s.Sites[0]
			two.ID, two.Domains = "login2", []string{"login2.test"}
			s.Sites = append(s.Sites, two)
		}, "only one"},
		"nobody may pass":      {func(s *Snapshot) { s.AccessPolicies[0].SignIn.Everyone = false }, "choose who may pass"},
		"open path with dots":  {func(s *Snapshot) { s.AccessPolicies[0].SignIn.OpenPaths = []string{"/a/../b"} }, "plain path"},
		"the whole site open":  {func(s *Snapshot) { s.AccessPolicies[0].SignIn.OpenPaths = []string{"/"} }, "plain path"},
		"page over plain HTTP": {func(s *Snapshot) { s.Sites[0].TLS.RedirectHTTP = false }, "from HTTP to HTTPS"},
		"another route beside the page": {func(s *Snapshot) {
			s.Sites[0].Routes = append(s.Sites[0].Routes, fixed("x", "/x"))
		}, "nothing else"},
		"page only below a path": {func(s *Snapshot) { s.Sites[0].Routes[0].Match.Path = "/login" }, "nothing else"},
		"page address, http":     {func(s *Snapshot) { s.Global.SignIn.URL = "http://login.test" }, "https address"},
		"page address, path":     {func(s *Snapshot) { s.Global.SignIn.URL = "https://login.test/x" }, "https address"},
		"key":                    {func(s *Snapshot) { s.Global.SignIn.PublicKey = "x" }, "not a key"},
		"policy on a route only": {func(s *Snapshot) {
			s.Sites[1].AccessPolicyID, s.Sites[1].Routes[0].AccessPolicyID, s.Global.SignIn = "", "all", nil
		}, "there is none"},
	} {
		s := signInSnapshot()
		c.change(s)
		err := Validate(s, Options{})
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	s := signInSnapshot()
	s.AccessPolicies[0].SignIn.OpenPaths = []string{"/api", "/hooks/"}
	if err := Validate(s, Options{}); err != nil {
		t.Errorf("good open paths: %v", err)
	}
}

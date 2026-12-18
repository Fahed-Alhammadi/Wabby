package rules

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"github.com/fahed-alhammadi/wabby/internal/config"
)

type fakeLists map[string][]netip.Prefix

func (f fakeLists) HasList(id string) bool { _, ok := f[id]; return ok }

func (f fakeLists) ListContains(id string, ip netip.Addr) bool {
	for _, p := range f[id] {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

func mk(id, action string, groups ...[]config.RuleCondition) config.CustomRule {
	r := config.CustomRule{ID: id, Name: id, Enabled: true, Action: action}
	for _, g := range groups {
		r.Groups = append(r.Groups, config.RuleGroup{Conditions: g})
	}
	return r
}

func c(field, op, value string) config.RuleCondition {
	return config.RuleCondition{Field: field, Op: op, Value: value}
}

func first(t *testing.T, s *Set, req *Request, lists Lists) string {
	t.Helper()
	got := ""
	s.Each(req, lists, func(r *config.CustomRule) bool {
		got = r.ID
		return true
	})
	return got
}

func req(method, target, ip string) *Request {
	r := httptest.NewRequest(method, target, nil)
	r.Header.Set("User-Agent", "Mozilla/5.0 Test")
	a, _ := netip.ParseAddr(ip)
	return FromHTTP(r, "shop.example", a, "AE")
}

func TestRulesFromTheIssue(t *testing.T) {
	set, err := Compile([]config.CustomRule{
		mk("admin", "block", []config.RuleCondition{c("path", "contains", "/admin-panel")}),
		mk("private", "block", []config.RuleCondition{c("path", "regex", `^/private/.*`)}),
		mk("trace", "block", []config.RuleCondition{c("method", "equals", "TRACE")}),
		mk("download", "block", []config.RuleCondition{c("query", "contains", "action=download")}),
		mk("listed", "block", []config.RuleCondition{{Field: "ip", Op: "inList", ListID: "bad"}}),
	})
	if err != nil {
		t.Fatal(err)
	}
	lists := fakeLists{"bad": {netip.MustParsePrefix("198.51.100.0/24")}}
	cases := map[string]*Request{
		"admin":    req("GET", "/x/admin-panel/users", "203.0.113.1"),
		"private":  req("GET", "/private/file.txt", "203.0.113.1"),
		"trace":    req("TRACE", "/", "203.0.113.1"),
		"download": req("GET", "/files?id=3&action=download", "203.0.113.1"),
		"listed":   req("GET", "/", "198.51.100.77"),
		"":         req("GET", "/public/private/x?action=view", "203.0.113.1"),
	}
	for want, r := range cases {
		if got := first(t, set, r, lists); got != want {
			t.Errorf("%s %s: matched %q, want %q", r.Method, r.URI, got, want)
		}
	}
}

// A path rule must not be dodged with case, double slashes or dot segments.
func TestPathCannotBeDodged(t *testing.T) {
	set, _ := Compile([]config.CustomRule{mk("a", "block", []config.RuleCondition{c("path", "startsWith", "/admin")})})
	for _, p := range []string{"/admin", "/ADMIN/x", "//admin", "/./admin", "/x/../admin", "/%61dmin"} {
		if first(t, set, req("GET", p, "203.0.113.1"), nil) != "a" {
			t.Errorf("%s slipped past", p)
		}
	}
	cs := config.RuleCondition{Field: "path", Op: "startsWith", Value: "/Admin", CaseSensitive: true}
	set, _ = Compile([]config.CustomRule{mk("b", "block", []config.RuleCondition{cs})})
	if first(t, set, req("GET", "/admin", "203.0.113.1"), nil) != "" || first(t, set, req("GET", "/Admin", "203.0.113.1"), nil) != "b" {
		t.Error("case sensitive compare")
	}
}

func TestGroupsAndOperators(t *testing.T) {
	// (POST and /api) or (country not in AE, SA)
	set, err := Compile([]config.CustomRule{mk("r", "log",
		[]config.RuleCondition{c("method", "equals", "post"), c("path", "startsWith", "/api/")},
		[]config.RuleCondition{{Field: "country", Op: "notIn", Values: []string{"ae", "SA"}}},
	)})
	if err != nil {
		t.Fatal(err)
	}
	if first(t, set, req("POST", "/api/x", "1.1.1.1"), nil) != "r" {
		t.Error("first group")
	}
	if first(t, set, req("GET", "/api/x", "1.1.1.1"), nil) != "" {
		t.Error("GET from AE must not match")
	}
	r := req("GET", "/", "1.1.1.1")
	r.Country = "US"
	if first(t, set, r, nil) != "r" {
		t.Error("second group")
	}

	h := func(op, name, value string) config.RuleCondition {
		return config.RuleCondition{Field: "header", Name: name, Op: op, Value: value}
	}
	for _, tc := range []struct {
		cond config.RuleCondition
		want bool
	}{
		{h("exists", "x-api-key", ""), true},
		{h("notExists", "X-Other", ""), true},
		{h("equals", "X-Api-Key", "secret"), true},
		{h("notEquals", "X-Api-Key", "secret"), false},
		{h("endsWith", "X-Api-Key", "RET"), true},
		{c("userAgent", "contains", "mozilla"), true},
		{c("userAgent", "notContains", "curl"), true},
		{c("referer", "notExists", ""), true},
		{c("host", "equals", "SHOP.example"), true},
		{c("uri", "endsWith", "?a=1"), true},
		{config.RuleCondition{Field: "arg", Name: "a", Op: "equals", Value: "1"}, true},
		{config.RuleCondition{Field: "arg", Name: "b", Op: "exists"}, false},
		{config.RuleCondition{Field: "ip", Op: "in", Values: []string{"10.0.0.0/8", "203.0.113.5"}}, true},
		{config.RuleCondition{Field: "ip", Op: "notIn", Values: []string{"10.0.0.0/8"}}, false},
		{config.RuleCondition{Field: "ip", Op: "notInList", ListID: "none"}, false}, // a missing list matches nothing
		{config.RuleCondition{Field: "ip", Op: "notInList", ListID: "empty"}, true},
		{config.RuleCondition{Field: "method", Op: "in", Values: []string{"get", "head"}}, true},
		{c("path", "notRegex", "^/x"), true},
	} {
		set, err := Compile([]config.CustomRule{mk("t", "block", []config.RuleCondition{tc.cond})})
		if err != nil {
			t.Fatalf("%+v: %v", tc.cond, err)
		}
		r := httptest.NewRequest("GET", "/p?a=1", nil)
		r.Header.Set("X-Api-Key", "secret")
		r.Header.Set("User-Agent", "Mozilla/5.0")
		got := first(t, set, FromHTTP(r, "shop.example", netip.MustParseAddr("10.1.2.3"), ""), fakeLists{"empty": nil}) == "t"
		if got != tc.want {
			t.Errorf("%+v: got %v, want %v", tc.cond, got, tc.want)
		}
	}
}

func TestDisabledAndInvalid(t *testing.T) {
	r := mk("off", "block", []config.RuleCondition{c("path", "contains", "/")})
	r.Enabled = false
	set, err := Compile([]config.CustomRule{r})
	if err != nil || set.Len() != 0 {
		t.Fatalf("disabled rule: %v %d", err, set.Len())
	}
	bad := []config.CustomRule{
		mk("x", "block", []config.RuleCondition{c("path", "regex", "(")}),
		mk("x", "block", []config.RuleCondition{c("ip", "contains", "1")}),
		mk("x", "explode", []config.RuleCondition{c("path", "contains", "/")}),
		mk("x", "block"),
		{ID: "x", Name: "x", Enabled: true, Action: "redirect", RedirectTo: "//evil.example",
			Groups: []config.RuleGroup{{Conditions: []config.RuleCondition{c("path", "contains", "/")}}}},
	}
	for _, b := range bad {
		if _, err := Compile([]config.CustomRule{b}); err == nil {
			t.Errorf("%+v compiled", b)
		}
	}
	var none *Set
	none.Each(req("GET", "/", "1.1.1.1"), nil, func(*config.CustomRule) bool { t.Error("nil set matched"); return true })
	_ = http.MethodGet
}

package manager

import (
	"context"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"strings"

	"github.com/fahed-alhammadi/wabby/internal/config"
	"github.com/fahed-alhammadi/wabby/internal/rules"
)

// cleanCustomRules tidies the custom rules of a website or profile and adds what is wrong with
// them to f, by field ("customRules[2].groups[0].conditions[1].value").
func (m *Manager) cleanCustomRules(ctx context.Context, in []config.CustomRule, f *[]fieldError) []config.CustomRule {
	if len(in) == 0 {
		return nil
	}
	if len(in) > config.MaxCustomRules {
		*f = append(*f, fe("customRules", "Use at most %d custom rules.", config.MaxCustomRules))
		return in
	}
	ids := map[string]bool{}
	for i := range in {
		r := &in[i]
		if r.ID == "" || ids[r.ID] || len(r.ID) > 64 || !validID(r.ID) {
			r.ID = newID()[:10]
		}
		ids[r.ID] = true
		r.Name = strings.TrimSpace(r.Name)
		r.Description = strings.TrimSpace(r.Description)
		r.RedirectTo = strings.TrimSpace(r.RedirectTo)
		if r.Action != "block" {
			r.Status = 0
		}
		if r.Action != "redirect" {
			r.RedirectTo, r.RedirectCode = "", 0
		}
		for gi := range r.Groups {
			for ci := range r.Groups[gi].Conditions {
				c := &r.Groups[gi].Conditions[ci]
				c.Name = strings.TrimSpace(c.Name)
				vals := []string{}
				for _, v := range c.Values {
					if v = strings.TrimSpace(v); v != "" {
						if c.Field == "country" || c.Field == "method" {
							v = strings.ToUpper(v)
						}
						vals = append(vals, v)
					}
				}
				c.Values = vals
				switch c.Op {
				case "in", "notIn":
					c.Value, c.ListID = "", ""
				case "inList", "notInList":
					c.Value, c.Values = "", nil
					if c.ListID != "" && !m.listExists(ctx, c.ListID) {
						*f = append(*f, fe(fmt.Sprintf("customRules[%d].groups[%d].conditions[%d].listId", i, gi, ci), "This IP list does not exist."))
					}
				case "exists", "notExists":
					c.Value, c.Values, c.ListID = "", nil, ""
				default:
					c.Values, c.ListID = nil, ""
				}
				if c.Field != "header" && c.Field != "arg" {
					c.Name = ""
				}
			}
		}
		for _, e := range config.CheckCustomRule(r) {
			*f = append(*f, fe(fmt.Sprintf("customRules[%d].%s", i, e.Field), "%s", e.Message))
		}
	}
	return in
}

// ruleTestInput is a request described by the administrator, to see which rule it meets.
type ruleTestInput struct {
	Rules   []config.CustomRule `json:"rules"`
	Method  string              `json:"method"`
	URL     string              `json:"url"` // path with query, or a full address
	Headers map[string]string   `json:"headers"`
	IP      string              `json:"ip"`
	Country string              `json:"country"`
}

type ruleTestMatch struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Action string `json:"action"`
}

func (m *Manager) customRuleRoutes() {
	m.route("POST", "/custom-rules/test", roleViewer, "Custom rule", "Try rules on a request", func(c *ctx) error {
		var in ruleTestInput
		if err := c.bind(&in); err != nil {
			return err
		}
		for i := range in.Rules {
			if in.Rules[i].ID == "" { // a rule not saved yet
				in.Rules[i].ID = fmt.Sprintf("new-%d", i+1)
			}
		}
		set, err := rules.Compile(in.Rules)
		if err != nil {
			return errBad("These rules are not complete yet: %v", err)
		}
		target := strings.TrimSpace(in.URL)
		if target == "" {
			target = "/"
		}
		u, err := url.Parse(target)
		if err != nil {
			return errInvalid([]fieldError{{"url", "This is not an address."}}, "This is not an address.")
		}
		host := u.Hostname()
		if u.Path == "" {
			u.Path = "/"
		}
		method := strings.ToUpper(strings.TrimSpace(in.Method))
		if method == "" {
			method = http.MethodGet
		}
		h := http.Header{}
		for k, v := range in.Headers {
			if k = strings.TrimSpace(k); k != "" {
				h.Set(k, v)
			}
		}
		if hh := h.Get("Host"); hh != "" && host == "" {
			host = hh
		}
		var ip netip.Addr
		if in.IP != "" {
			ip, err = netip.ParseAddr(strings.TrimSpace(in.IP))
			if err != nil {
				return errInvalid([]fieldError{{"ip", "Enter an IP address."}}, "Enter an IP address.")
			}
			ip = ip.Unmap()
		}
		req := &rules.Request{Method: method, Path: u.Path, URI: u.RequestURI(), Query: u.RawQuery, Host: strings.ToLower(host),
			Header: h, IP: ip, Country: strings.ToUpper(strings.TrimSpace(in.Country))}
		matches := []ruleTestMatch{}
		decision := ""
		set.Each(req, consoleLists{m, c.r.Context()}, func(r *config.CustomRule) bool {
			matches = append(matches, ruleTestMatch{r.ID, r.Name, r.Action})
			if r.Action != "log" {
				decision = r.ID
				return true
			}
			return false
		})
		return c.ok(map[string]any{"matches": matches, "decision": decision})
	})
	m.route("GET", "/custom-rules/hits", roleViewer, "Custom rule", "How often each rule matched", func(c *ctx) error {
		hits, err := m.engine.RuleHits(c.r.Context())
		if err != nil {
			return errUnavailableEngine()
		}
		return c.ok(hits)
	})
}

func errUnavailableEngine() *apiError {
	return &apiError{Status: 503, Code: "engine_unavailable", Message: "The engine cannot be reached right now."}
}

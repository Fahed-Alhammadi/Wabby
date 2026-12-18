// Package rules runs custom firewall rules against a request. The engine uses it for every
// request; the console uses it to try a rule on a request the administrator describes.
package rules

import (
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"regexp"
	"strings"

	"github.com/fahed-alhammadi/wabby/internal/config"
)

// Request is what the rules look at.
type Request struct {
	Method  string
	Path    string // decoded path
	URI     string // path and query as sent
	Query   string // raw query string, without the "?"
	Host    string
	Header  http.Header
	IP      netip.Addr
	Country string

	args url.Values
}

// FromHTTP builds a Request from an incoming request.
func FromHTTP(r *http.Request, host string, ip netip.Addr, country string) *Request {
	return &Request{Method: r.Method, Path: r.URL.Path, URI: r.URL.RequestURI(), Query: r.URL.RawQuery,
		Host: host, Header: r.Header, IP: ip, Country: country}
}

// Lists answers whether an address is in an IP list.
type Lists interface {
	HasList(id string) bool
	ListContains(id string, ip netip.Addr) bool
}

// Set is a compiled list of rules.
type Set struct {
	rules []rule
}

type rule struct {
	cfg    *config.CustomRule
	groups [][]cond
}

type cond struct {
	c      *config.RuleCondition
	field  string
	name   string // canonical header or arg name
	op     string
	value  string // lowered unless case sensitive
	values map[string]bool
	ips    *config.IPSet
	re     *regexp.Regexp
	fold   bool
}

// Compile prepares rules. Disabled rules are left out. An error names the rule that is wrong;
// the configuration was checked before, so it means a bug or a hand-edited snapshot.
func Compile(in []config.CustomRule) (*Set, error) {
	s := &Set{}
	for i := range in {
		rc := &in[i]
		if !rc.Enabled {
			continue
		}
		if errs := config.CheckCustomRule(rc); len(errs) > 0 {
			return nil, fmt.Errorf("custom rule %q: %s: %s", rc.Name, errs[0].Field, errs[0].Message)
		}
		r := rule{cfg: rc}
		for _, g := range rc.Groups {
			var cs []cond
			for j := range g.Conditions {
				c, err := compileCond(&g.Conditions[j])
				if err != nil {
					return nil, fmt.Errorf("custom rule %q: %v", rc.Name, err)
				}
				cs = append(cs, c)
			}
			r.groups = append(r.groups, cs)
		}
		s.rules = append(s.rules, r)
	}
	return s, nil
}

func compileCond(c *config.RuleCondition) (cond, error) {
	out := cond{c: c, field: c.Field, op: c.Op, fold: !c.CaseSensitive}
	switch c.Field {
	case "header":
		out.name = http.CanonicalHeaderKey(c.Name)
	case "arg":
		out.name = c.Name
	case "method", "country":
		out.fold = true // always compared in upper case
	case "host":
		out.fold = true
	}
	norm := func(s string) string {
		switch {
		case c.Field == "method" || c.Field == "country":
			return strings.ToUpper(strings.TrimSpace(s))
		case out.fold:
			return strings.ToLower(s)
		}
		return s
	}
	out.value = norm(c.Value)
	switch c.Op {
	case "regex", "notRegex":
		expr := c.Value
		if out.fold {
			expr = "(?i)" + expr
		}
		re, err := regexp.Compile(expr)
		if err != nil {
			return out, err
		}
		out.re = re
	case "in", "notIn":
		if c.Field == "ip" {
			var ps []netip.Prefix
			for _, v := range c.Values {
				p, err := config.ParseCIDR(v)
				if err != nil {
					return out, err
				}
				ps = append(ps, p)
			}
			out.ips = config.NewIPSet(ps)
			break
		}
		out.values = map[string]bool{}
		for _, v := range c.Values {
			out.values[norm(v)] = true
		}
	}
	return out, nil
}

// Len is the number of active rules.
func (s *Set) Len() int {
	if s == nil {
		return 0
	}
	return len(s.rules)
}

// Each calls fn for every rule that matches, in order, until fn returns true.
func (s *Set) Each(req *Request, lists Lists, fn func(r *config.CustomRule) (stop bool)) {
	if s == nil {
		return
	}
	for i := range s.rules {
		r := &s.rules[i]
		if r.matches(req, lists) && fn(r.cfg) {
			return
		}
	}
}

func (r *rule) matches(req *Request, lists Lists) bool {
	for _, g := range r.groups {
		all := true
		for i := range g {
			if !g[i].matches(req, lists) {
				all = false
				break
			}
		}
		if all {
			return true
		}
	}
	return false
}

// cleanPath resolves "//", "/./" and "/../" so that /a//admin and /x/../admin meet a rule
// written for /admin. A trailing slash is kept.
func cleanPath(p string) string {
	if p == "" {
		return "/"
	}
	c := path.Clean("/" + p)
	if strings.HasSuffix(p, "/") && c != "/" {
		c += "/"
	}
	return c
}

func (req *Request) value(c *cond) (string, bool) {
	switch c.field {
	case "path":
		return cleanPath(req.Path), true
	case "uri":
		return req.URI, true
	case "query":
		return req.Query, req.Query != ""
	case "arg":
		if req.args == nil {
			req.args, _ = url.ParseQuery(req.Query)
			if req.args == nil {
				req.args = url.Values{}
			}
		}
		vs, ok := req.args[c.name]
		if !ok || len(vs) == 0 {
			return "", false
		}
		return vs[0], true
	case "method":
		return req.Method, true
	case "country":
		return req.Country, req.Country != ""
	case "host":
		return req.Host, true
	case "userAgent":
		vs := req.Header.Values("User-Agent")
		return strings.Join(vs, ", "), len(vs) > 0
	case "referer":
		vs := req.Header.Values("Referer")
		return strings.Join(vs, ", "), len(vs) > 0
	case "header":
		vs := req.Header.Values(c.name)
		return strings.Join(vs, ", "), len(vs) > 0
	}
	return "", false
}

func (c *cond) matches(req *Request, lists Lists) bool {
	if c.field == "ip" {
		in := false
		switch c.op {
		case "in", "notIn":
			in = c.ips.Contains(req.IP)
		case "inList", "notInList":
			// A list that is not there (not downloaded yet, or the configuration came from
			// another server) matches nothing either way: "not in a missing list" must not
			// mean "everyone".
			if lists == nil || !lists.HasList(c.c.ListID) {
				return false
			}
			in = req.IP.IsValid() && lists.ListContains(c.c.ListID, req.IP)
		}
		if c.op == "notIn" || c.op == "notInList" {
			return !in
		}
		return in
	}
	v, present := req.value(c)
	switch c.op {
	case "exists":
		return present
	case "notExists":
		return !present
	}
	if c.field == "method" || c.field == "country" {
		v = strings.ToUpper(v)
	} else if c.fold {
		v = strings.ToLower(v)
	}
	switch c.op {
	case "equals":
		return v == c.value
	case "notEquals":
		return v != c.value
	case "contains":
		return strings.Contains(v, c.value)
	case "notContains":
		return !strings.Contains(v, c.value)
	case "startsWith":
		return strings.HasPrefix(v, c.value)
	case "endsWith":
		return strings.HasSuffix(v, c.value)
	case "regex":
		return c.re.MatchString(v)
	case "notRegex":
		return !c.re.MatchString(v)
	case "in":
		return c.values[v]
	case "notIn":
		return !c.values[v]
	}
	return false
}

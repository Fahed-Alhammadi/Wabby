package config

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// Fields and operators of custom rule conditions.
var (
	ruleTextOps  = []string{"equals", "notEquals", "contains", "notContains", "startsWith", "endsWith", "regex", "notRegex", "in", "notIn"}
	ruleFieldOps = map[string][]string{
		"path":      ruleTextOps,
		"uri":       ruleTextOps,
		"query":     append(append([]string{}, ruleTextOps...), "exists", "notExists"),
		"arg":       append(append([]string{}, ruleTextOps...), "exists", "notExists"),
		"method":    {"equals", "notEquals", "in", "notIn"},
		"ip":        {"in", "notIn", "inList", "notInList"},
		"country":   {"in", "notIn"},
		"userAgent": append(append([]string{}, ruleTextOps...), "exists", "notExists"),
		"referer":   append(append([]string{}, ruleTextOps...), "exists", "notExists"),
		"header":    append(append([]string{}, ruleTextOps...), "exists", "notExists"),
		"host":      ruleTextOps,
	}
)

// RuleOps lists the operators a field takes.
func RuleOps(field string) []string { return ruleFieldOps[field] }

// RuleStatus are the answers a block rule can give.
var RuleStatus = []int{403, 404, 410, 429, 444}

var ruleIDRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// customRules checks a list of custom rules.
func (v *validator) customRules(f string, rules []CustomRule) {
	if len(rules) > MaxCustomRules {
		v.add(f, "at most %d rules", MaxCustomRules)
		return
	}
	ids := map[string]bool{}
	for i := range rules {
		r := &rules[i]
		rf := fmt.Sprintf("%s[%d]", f, i)
		if !ruleIDRe.MatchString(r.ID) {
			v.add(rf+".id", "must be 1-64 characters of letters, digits, '.', '_' or '-'")
		} else if ids[r.ID] {
			v.add(rf+".id", "duplicate rule id %q", r.ID)
		}
		ids[r.ID] = true
		for _, e := range CheckCustomRule(r) {
			v.add(rf+"."+e.Field, "%s", e.Message)
		}
	}
}

// RuleError is one problem with a custom rule, by field inside the rule.
type RuleError struct {
	Field   string
	Message string
}

// CheckCustomRule checks one rule and says what is wrong with it, in words for the console.
func CheckCustomRule(r *CustomRule) []RuleError {
	var out []RuleError
	add := func(field, format string, a ...any) { out = append(out, RuleError{field, fmt.Sprintf(format, a...)}) }
	if n := strings.TrimSpace(r.Name); n == "" || len(n) > 100 {
		add("name", "Enter a name (up to 100 characters).")
	}
	if len(r.Description) > 500 {
		add("description", "Use at most 500 characters.")
	}
	switch r.Action {
	case "allow", "log":
	case "block":
		if r.Status != 0 && !containsInt(RuleStatus, r.Status) {
			add("status", "Choose 403, 404, 410, 429 or 444.")
		}
	case "redirect":
		switch r.RedirectCode {
		case 0, 301, 302, 307, 308:
		default:
			add("redirectCode", "Choose 301, 302, 307 or 308.")
		}
		u, err := url.Parse(r.RedirectTo)
		if r.RedirectTo == "" || len(r.RedirectTo) > MaxRuleValueLength || err != nil ||
			strings.ContainsAny(r.RedirectTo, "\r\n") || !(u.Scheme == "https" || u.Scheme == "http") && !strings.HasPrefix(r.RedirectTo, "/") ||
			strings.HasPrefix(r.RedirectTo, "//") {
			add("redirectTo", "Enter an address that starts with https://, http:// or /.")
		}
	default:
		add("action", "Choose allow, block, log or redirect.")
	}
	if len(r.Groups) == 0 {
		add("groups", "Add at least one condition.")
	}
	if len(r.Groups) > MaxRuleGroups {
		add("groups", "Use at most %d groups.", MaxRuleGroups)
		return out
	}
	for gi, g := range r.Groups {
		if len(g.Conditions) == 0 {
			add(fmt.Sprintf("groups[%d]", gi), "Add at least one condition.")
		}
		if len(g.Conditions) > MaxRuleConditions {
			add(fmt.Sprintf("groups[%d]", gi), "Use at most %d conditions in a group.", MaxRuleConditions)
			continue
		}
		for ci := range g.Conditions {
			c := &g.Conditions[ci]
			cf := fmt.Sprintf("groups[%d].conditions[%d]", gi, ci)
			ops, ok := ruleFieldOps[c.Field]
			if !ok {
				add(cf+".field", "Choose what to check.")
				continue
			}
			if !containsStr(ops, c.Op) {
				add(cf+".op", "This comparison does not work for this field.")
				continue
			}
			if c.Field == "header" || c.Field == "arg" {
				if c.Name == "" || len(c.Name) > 100 || c.Field == "header" && !headerToken(c.Name) {
					add(cf+".name", "Enter the name of the %s.", map[string]string{"header": "header", "arg": "query parameter"}[c.Field])
				}
			}
			switch c.Op {
			case "exists", "notExists":
			case "inList", "notInList":
				if !idRe.MatchString(c.ListID) {
					add(cf+".listId", "Choose an IP list.")
				}
			case "in", "notIn":
				if len(c.Values) == 0 {
					add(cf+".values", "Enter at least one value.")
				}
				if len(c.Values) > MaxRuleValues {
					add(cf+".values", "Use at most %d values.", MaxRuleValues)
				}
				for _, val := range c.Values {
					if len(val) > MaxRuleValueLength {
						add(cf+".values", "A value is longer than %d characters.", MaxRuleValueLength)
						break
					}
					switch c.Field {
					case "ip":
						if _, err := ParseCIDR(val); err != nil {
							add(cf+".values", "%s is not an IP address or range.", val)
						}
					case "country":
						if len(val) != 2 {
							add(cf+".values", "%s is not a two-letter country code.", val)
						}
					}
				}
			case "regex", "notRegex":
				if c.Value == "" || len(c.Value) > 1000 {
					add(cf+".value", "Enter a regular expression (up to 1000 characters).")
				} else if _, err := regexp.Compile(c.Value); err != nil {
					add(cf+".value", "This regular expression does not work: %v", err)
				}
			default:
				if len(c.Value) > MaxRuleValueLength {
					add(cf+".value", "Use at most %d characters.", MaxRuleValueLength)
				}
				if c.Value == "" && c.Op != "equals" && c.Op != "notEquals" {
					add(cf+".value", "Enter a value.")
				}
			}
		}
	}
	return out
}

func headerToken(s string) bool {
	return headerNameRe.MatchString(s) && http.CanonicalHeaderKey(s) != ""
}

func containsInt(list []int, n int) bool {
	for _, v := range list {
		if v == n {
			return true
		}
	}
	return false
}

func containsStr(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

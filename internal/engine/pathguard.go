package engine

import (
	"net/url"
	"path"
	"slices"
	"strings"

	"github.com/fahed-alhammadi/wabby/internal/config"
)

// A policy on a route is only worth something when every spelling of the path meets it. Servers
// read paths in different ways: many merge "//" (Wabby's own file server does), Java servers
// drop what follows a ";", some decode twice, some do not care about upper and lower case or
// about a dot at the end. So "//admin" would be the route "/" for Wabby and "/admin" for the app.
//
// On websites with an access policy, a path that some server may read as another route with
// another policy is refused. Nobody types such a path, and an app does not link to one.

// plainPath is what the most forgiving server makes of a path: decoded as often as it can be,
// slashes merged, parameters and dots at the end of a segment gone. The second value is the same
// in lower case.
func plainPath(p string) (cased, lower string) {
	for range 4 {
		if !strings.Contains(p, "%") {
			break
		}
		d, err := url.PathUnescape(p)
		if err != nil || d == p {
			break
		}
		p = d
	}
	segs := strings.Split(strings.ReplaceAll(p, "\\", "/"), "/")
	for i, s := range segs {
		s, _, _ = strings.Cut(s, ";")
		s = strings.Map(func(r rune) rune {
			if r < 0x20 || r == 0x7f {
				return -1
			}
			return r
		}, s)
		if s != "." && s != ".." {
			s = strings.TrimRight(s, ". ")
		}
		segs[i] = s
	}
	cased = path.Clean("/" + strings.Join(segs, "/"))
	return cased, strings.ToLower(cased)
}

// matchPath says whether the path belongs to the route, as routing sees it.
func (rt *routeRT) matchPath(p string) bool {
	switch m := &rt.cfg.Match; m.PathType {
	case config.PathExact:
		return p == m.Path
	case config.PathPrefix:
		return prefixMatch(p, m.Path)
	}
	return rt.re.MatchString(p)
}

// mayMean says whether some server could read the path as one of this route.
func (rt *routeRT) mayMean(cased, lower string) bool {
	m := &rt.cfg.Match
	if m.PathType == config.PathRegex {
		return slices.ContainsFunc([]string{cased, lower, cased + "/", lower + "/"}, rt.re.MatchString)
	}
	_, want := plainPath(m.Path)
	if m.PathType == config.PathExact {
		return lower == want
	}
	return prefixMatch(lower, want)
}

// pathIsClear says whether the policy of the route holds for this path at every server.
func (s *siteRT) pathIsClear(route *routeRT, p string) bool {
	if !s.guarded {
		return true
	}
	cased, lower := plainPath(p)
	if t := strings.TrimSuffix(p, "/"); t == lower || p == lower {
		return true // written plainly
	}
	if !route.mayMean(cased, lower) {
		return false
	}
	for _, other := range s.routes {
		a := other.policy.access
		if a != nil && a != route.policy.access && other.mayMean(cased, lower) && !other.matchPath(p) {
			return false
		}
	}
	return true
}

// inOpenPath says whether a path lies below one that needs no sign-in, whoever reads it.
func inOpenPath(p string, open []string) bool {
	if len(open) == 0 || strings.Contains(p, ";") {
		return false
	}
	_, lower := plainPath(p)
	return slices.ContainsFunc(open, func(o string) bool {
		_, want := plainPath(o)
		return prefixMatch(p, o) && prefixMatch(lower, want)
	})
}

package engine

import (
	"net/http"
	"path"
	"slices"
	"strings"

	"github.com/fahed-alhammadi/wabby/internal/config"
)

// A policy on a route is only worth something when every spelling of the path meets it. Servers
// read paths in different ways: many merge "//" (Wabby's own file server does), Java servers
// drop what follows a ";", some decode twice, some do not care about upper and lower case or a
// slash at the end, PHP runs "/login.php" for "/login.php/x". So "//admin" would be the route
// "/" for Wabby and "/admin" for the app.
//
// On websites with an access policy the engine therefore works out every page a path could mean
// (forms and readings) and which route each of them belongs to. When one belongs to a route with another
// policy, then
//   - a path in a strange spelling (slashes, ";", double encoding) is refused: no app links to one;
//   - a plain one ("/Admin", "/admin/") must satisfy that policy too, as well as its own.
//
// It reads the path, not the app: a route that takes a prefix away before the app sees the path,
// or an app with a second address for the same page, needs a policy of its own.

const maxGuardedPath = 8 << 10

// tidy is what forgiving servers make of a path without decoding it: slashes merged, parameters
// and dots at the end of a segment gone. slash is true when nothing is left after the last slash,
// dots when it has a "." or ".." segment.
func tidy(p string) (clean string, slash, dots bool) {
	segs := strings.Split(p, "/")
	keep := segs[:0]
	for _, s := range segs {
		s, _, _ = strings.Cut(s, ";")
		s = strings.Map(func(r rune) rune {
			if r < 0x20 || r == 0x7f {
				return -1
			}
			return r
		}, s)
		if t := strings.TrimRight(s, " "); t == "." || t == ".." {
			dots = true
		}
		if t := strings.TrimRight(s, ". "); t != "" {
			s = t
		}
		if slash = s == ""; !slash {
			keep = append(keep, s)
		}
	}
	return "/" + strings.Join(keep, "/"), slash, dots
}

// decodeOnce replaces every %XX and leaves what is none as it is, as forgiving servers do.
func decodeOnce(p string) string {
	if !strings.Contains(p, "%") {
		return p
	}
	hex := func(c byte) int { return strings.IndexByte("0123456789abcdef", c|0x20) }
	var b strings.Builder
	for i := 0; i < len(p); i++ {
		if p[i] == '%' && i+2 < len(p) && isHex(p[i+1]) && isHex(p[i+2]) {
			b.WriteByte(byte(hex(p[i+1])<<4 | hex(p[i+2])))
			i += 2
			continue
		}
		b.WriteByte(p[i])
	}
	return b.String()
}

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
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

// form is the path after some rounds of decoding, tidied up.
type form struct {
	path  string // without a slash at the end
	slash bool   // it had one
	odd   bool   // not how the path was written
}

const (
	maxRounds  = 4
	maxScripts = 4
)

// forms lists what a path becomes when it is decoded again and again, each with and without what
// follows a "?" or "#" in it. The first one is the path as it came. ok is false for a path that no
// honest visitor sends: it hides a ".." or is encoded over and over.
func forms(p string) (list []form, ok bool) {
	one := func(d string) bool {
		clean, slash, dots := tidy(d)
		f := form{path: clean, slash: slash}
		f.odd = clean != p && clean+"/" != p && p != "/"
		if !slices.Contains(list, f) {
			list = append(list, f)
		}
		return !dots
	}
	add := func(d string) bool {
		// Windows servers take "\" for "/".
		return one(d) && (!strings.Contains(d, `\`) || one(strings.ReplaceAll(d, `\`, "/")))
	}
	d := p
	for round := 0; ; round++ {
		if !add(d) {
			return nil, false
		}
		if i := strings.IndexAny(d, "?#"); i >= 0 && !add(d[:i]) {
			return nil, false
		}
		next := decodeOnce(d)
		if next == d {
			return list, true
		}
		if round == maxRounds {
			return nil, false
		}
		d = next
	}
}

// reading is one page that a path could mean.
type reading struct {
	path  string
	slash bool
	kind  readingKind
}

type readingKind int

const (
	itself readingKind = iota
	script             // the script that runs for "/login.php/x"
	behind             // what "/index.php/admin" means to the app behind index.php: "/admin"
	twin               // the file that this one is a compressed copy of
	index              // the index file of the folder
)

// readings lists the pages a form could mean, the form itself first. ok is false for a path with
// more script names in it than any app has.
func readings(f form, indexes []string) (list []reading, ok bool) {
	p := f.path
	list = []reading{{p, f.slash, itself}}
	for i, n := 1, 0; i < len(p); i++ {
		if p[i] != '/' || !isScriptName(strings.ToLower(p[:i])) {
			continue
		}
		if n++; n > maxScripts {
			return nil, false
		}
		list = append(list, reading{p[:i], false, script}, reading{path.Join(path.Dir(p[:i]), p[i:]), f.slash, behind})
	}
	for _, end := range []string{".gz", ".br", ".zst"} {
		if n := len(p) - len(end); n > 1 && strings.EqualFold(p[n:], end) {
			list = append(list, reading{p[:n], false, twin})
		}
	}
	for _, i := range indexes {
		list = append(list, reading{path.Join(p, i), false, index})
	}
	return list, true
}

// has says whether routing would give the page to this route.
func (rt *routeRT) has(q reading) bool {
	if q.slash && q.path != "/" {
		return rt.matchPath(q.path + "/")
	}
	return rt.matchPath(q.path)
}

// couldHave says whether some server could take the page for one of this route.
func (rt *routeRT) couldHave(q reading) bool {
	switch rt.cfg.Match.PathType {
	case config.PathRegex:
		return rt.anyCase.MatchString(q.path) || rt.anyCase.MatchString(q.path+"/")
	case config.PathExact:
		return strings.ToLower(q.path) == rt.plain
	}
	return prefixMatch(strings.ToLower(q.path), rt.plain)
}

func isScriptName(p string) bool {
	switch path.Ext(p) {
	case ".php", ".php5", ".php7", ".php8", ".phtml", ".phar", ".inc", ".cgi", ".pl", ".py", ".rb", ".jsp", ".asp", ".aspx", ".ashx", ".asmx", ".cfm":
		return true
	}
	return false
}

var usualIndex = []string{"index.html", "index.htm", "index.php", "index.jsp", "default.aspx", "index.cgi"}

// others returns the policies of other routes that the path could also mean. ok is false when
// the path is written so strangely that it is refused.
func (s *siteRT) others(route *routeRT, r *http.Request) (also []*policyRT, ok bool) {
	if !s.guarded {
		return nil, true
	}
	p := r.URL.Path
	if len(p) > maxGuardedPath {
		return nil, false
	}
	list, ok := forms(p)
	if !ok {
		return nil, false
	}
	served := route.servesIndex()
	indexes := append(slices.Clone(served), usualIndex...)
	for _, f := range list {
		pages, ok := readings(f, indexes)
		if !ok {
			return nil, false
		}
		for _, q := range pages {
			if q.kind == script && route.goesPast(q.path) {
				continue
			}
			// In the order of routing, up to the route that this page plainly belongs to.
			for _, other := range s.routes {
				if !other.accepts(r) || q.kind == index && other.re != nil && !(f.slash && f.path != "/" && slices.Contains(served, path.Base(q.path))) {
					// A pattern such as \.php$ says nothing about folders. For those it counts only
					// where Wabby itself runs or sends the index file, and not for the front page.
					continue
				}
				if q.kind >= behind && (other.matchPath(p) || other.couldHave(pages[0])) {
					continue // it has the path itself: that was looked at first
				}
				plainly := other.has(q)
				if !plainly && !other.couldHave(q) {
					continue
				}
				if a := other.policy.access; a != nil && a != route.policy.access {
					if f.odd {
						return nil, false
					}
					if !slices.ContainsFunc(also, func(o *policyRT) bool { return o.access == a }) {
						also = append(also, other.policy)
					}
				}
				if plainly {
					break
				}
			}
		}
	}
	return also, true
}

// inOpenPath says whether a path lies below one that needs no sign-in, whoever reads it.
func inOpenPath(p string, open []string) bool {
	if len(open) == 0 {
		return false
	}
	list, ok := forms(p)
	return ok && slices.ContainsFunc(open, func(o string) bool {
		clean, _, _ := tidy(o)
		clean = strings.ToLower(clean)
		return prefixMatch(p, o) && !slices.ContainsFunc(list, func(f form) bool { return !prefixMatch(strings.ToLower(f.path), clean) })
	})
}

// goesPast says whether the route was made for something behind this very script, such as
// "/index.php/s": then the script's own policy is not meant.
func (rt *routeRT) goesPast(script string) bool {
	return rt.re == nil && strings.HasPrefix(rt.plain, strings.ToLower(script)+"/")
}

// servesIndex names the index files that Wabby itself looks for on this route.
func (rt *routeRT) servesIndex() []string {
	if a := rt.cfg.Action.Static; a != nil {
		if len(a.Index) == 0 {
			return []string{"index.html"}
		}
		return slices.Clone(a.Index)
	}
	if a := rt.cfg.Action.FastCGI; a != nil {
		if a.Index == "" {
			return []string{"index.php", "index.html"}
		}
		return []string{a.Index, "index.html"}
	}
	return nil
}

// dropClaims removes the headers in which sign-in services of this website name the visitor, on
// every route: an app reads them wherever they come from. That includes a trusted proxy in front,
// which hands on what the visitor sent. Authorization and Cookie are the visitor's own.
func (s *siteRT) dropClaims(r *http.Request) {
	for _, h := range s.claims {
		r.Header.Del(h)
	}
}

// keepHeaders stops a visitor from having the headers removed that tell an app who they are: a
// proxy drops every header that Connection names. Only what belongs there is kept.
func keepHeaders(r *http.Request) {
	lines := r.Header["Connection"]
	if len(lines) == 0 {
		return
	}
	var keep []string
	for _, line := range lines {
		for _, name := range strings.Split(line, ",") {
			switch name = strings.TrimSpace(name); strings.ToLower(name) {
			case "close", "keep-alive", "upgrade", "te", "http2-settings":
				keep = append(keep, name)
			}
		}
	}
	if len(keep) == 0 {
		r.Header.Del("Connection")
		return
	}
	r.Header.Set("Connection", strings.Join(keep, ", "))
}

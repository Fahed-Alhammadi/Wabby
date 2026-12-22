package engine

import (
	"math/rand"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"github.com/fahed-alhammadi/wabby/internal/config"
)

// server is one way in which programs read a path. Every combination of these exists somewhere.
type server struct {
	decode     int  // more rounds of decoding
	cutQuery   bool // a decoded "?" or "#" ends the path
	cutParams  bool // ";..." is dropped from every segment
	anyCase    bool
	trimDots   bool // "admin. " is "admin"
	scripts    bool // "/login.php/x" runs /login.php
	controller bool // "/index.php/admin" is /admin
	backslash  bool
}

func (s server) page(p string) (page string, slash bool) {
	for range s.decode {
		p = decodeOnce(p)
	}
	if s.cutQuery {
		if i := strings.IndexAny(p, "?#"); i >= 0 {
			p = p[:i]
		}
	}
	if s.backslash {
		p = strings.ReplaceAll(p, `\`, "/")
	}
	segs := strings.Split(p, "/")
	for i, seg := range segs {
		if s.cutParams {
			seg, _, _ = strings.Cut(seg, ";")
		}
		if t := strings.TrimRight(seg, ". "); s.trimDots && t != "" {
			seg = t
		}
		segs[i] = seg
	}
	p = strings.Join(segs, "/")
	if s.anyCase {
		p = strings.ToLower(p)
	}
	// The script is looked up before or after ".." is resolved; both are done.
	if i := strings.Index(p, ".php/"); s.scripts && i >= 0 {
		return path.Clean("/" + p[:i+4]), false
	}
	slash = strings.HasSuffix(p, "/")
	p = path.Clean("/" + p)
	if s.controller {
		p = path.Clean("/" + strings.TrimPrefix(p, "/index.php/"))
	}
	return p, slash
}

// Paths put together at random from everything that has fooled a proxy before. Whatever a server
// makes of them, a page behind the policy is never reached without it.
func TestRandomPathsNeverPassAPolicy(t *testing.T) {
	te := newTestEngine(t)
	app := httptest.NewServer(http.NotFoundHandler())
	defer app.Close()
	hash, _ := bcrypt.GenerateFromPassword([]byte("pw"), bcrypt.MinCost)
	exact := func(id, p, policy string) config.Route {
		return config.Route{ID: id, Match: config.Match{Path: p, PathType: config.PathExact}, Action: proxyRoute(id, "/", "p").Action, AccessPolicyID: policy}
	}
	admin := proxyRoute("a", "/admin", "p")
	admin.AccessPolicyID = "admins"
	slash := proxyRoute("a", "/admin/", "p")
	slash.AccessPolicyID = "admins"
	pattern := config.Route{ID: "l", Match: config.Match{Path: `^/(login|x)\.php$`, PathType: config.PathRegex}, Action: proxyRoute("l", "/", "p").Action, AccessPolicyID: "admins"}
	snap := snapshot("r1", []config.Site{
		site("one", []string{"one.test"}, proxyRoute("r", "/", "p"), admin, exact("l", "/login.php", "admins")),
		site("two", []string{"two.test"}, proxyRoute("r", "/", "p"), slash, exact("e", "/admin", "none"), pattern, proxyRoute("i", "/index.php/s", "p")),
	}, pool("p", app.URL))
	snap.AccessPolicies = []config.AccessPolicy{{ID: "admins", Name: "Admins", Type: "basic", Users: []config.BasicUser{{Username: "boss", Hash: string(hash)}}}}
	te.apply(snap)

	var servers []server
	for i := range 3 << 7 {
		on := func(bit int) bool { return i>>bit&1 == 1 }
		servers = append(servers, server{i >> 7, on(0), on(1), on(2), on(3), on(4), on(5), on(6)})
	}
	parts := []string{"/", "/", "/", "//", "admin", "admin", "Admin", "login.php", "index.php", "s", "x", "a.css", "users", "..", ".", ";", ";v=1", "%2e", "%2E%2e", "%252e%252e", "%2f", "%252f", "%5c", "%255c",
		"%3f", "%253F", "%23", "%2523", "%3b", "%253b", "%25", "%2525", "%61dmin", "%2561dmin", "%20", "%2520", "%C4%B0", "%09", ".gz"}
	// For a longer search: WABBY_RANDOM_PATHS=1000000 WABBY_RANDOM_SEED=7
	number := func(name string, or int) int {
		if n, err := strconv.Atoi(os.Getenv(name)); err == nil {
			return n
		}
		return or
	}
	rnd := rand.New(rand.NewSource(int64(number("WABBY_RANDOM_SEED", 1))))
	sent, refused, asked := 0, 0, 0
	seen := map[string]bool{}
	for range number("WABBY_RANDOM_PATHS", 20000) {
		var b strings.Builder
		b.WriteString("/")
		for range 1 + rnd.Intn(7) {
			b.WriteString(parts[rnd.Intn(len(parts))])
		}
		target := b.String()
		u, err := url.ParseRequestURI(target)
		if err != nil || seen[target] {
			continue
		}
		seen[target] = true
		for _, host := range []string{"one.test", "two.test"} {
			r := &http.Request{Method: "GET", URL: u, Header: http.Header{}, Host: host}
			if checkPath(r, true) != nil {
				continue
			}
			sent++
			s := te.rt.Load().exact[host]
			route := s.match(r)
			also, ok := s.others(route, r)
			if !ok {
				refused++
				continue
			}
			if route.policy.access != nil || len(also) > 0 {
				asked++
				continue
			}
			for _, srv := range servers {
				page, slash := srv.page(u.Path)
				bad := strings.HasPrefix(page, "/admin/") || page == "/login.php" || page == "/admin" && (host == "one.test" || slash)
				// Made for what lies behind the script on purpose.
				if route.cfg.ID == "i" && page == "/index.php" {
					bad = false
				}
				if bad {
					t.Errorf("%s%s reaches %s without a password on %+v", host, target, page, srv)
					break
				}
			}
			if t.Failed() && sent > 5000 {
				return
			}
		}
	}
	t.Logf("%d paths: %d refused, %d asked for the password", sent, refused, asked)
	if sent < 10000 || sent-refused-asked < sent/10 {
		t.Errorf("the test does not try enough: %d paths, %d refused, %d asked", sent, refused, asked)
	}
}

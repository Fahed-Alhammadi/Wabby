package engine

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/config"
	"github.com/fahed-alhammadi/wabby/internal/door"
	"github.com/fahed-alhammadi/wabby/internal/signin"
)

// Websites behind Wabby's sign-in page. The way of a visitor without a cookie:
//
//	app.example.com/page   the engine leaves a random value in the browser and sends it to
//	login.example.com      the console's page, which signs the visitor in and sends them to
//	app.example.com/.well-known/wabby/signin?t=<ticket>   where the engine checks the ticket,
//	                       sets its own cookie for this host and leads on to /page
//
// From then on the engine needs nobody: the cookie says who it is, the visitor list says what
// they may open.

const (
	// All names of the sign-in begin like this. __Host- keeps other hosts of the domain from
	// setting them. They never reach an app.
	signInCookies = "__Host-wabby-"
	cookieIn      = signInCookies + "in"
	cookieTry     = signInCookies + "try"
	tryLife       = 24 * time.Hour // somebody may leave the sign-in page open over lunch

	// strikeHeader is how the sign-in page tells the engine that a password was wrong, so that
	// it counts towards an automatic ban.
	strikeHeader = "X-Wabby-Strike"
)

// identityHeaders tell an app who the visitor is. From the outside they are a lie.
var identityHeaders = []string{"Remote-User", "Remote-Name", "Remote-Email", "Remote-Groups"}

// keepPrivate lets the visitor's own browser keep an answer, and nobody on the way.
func keepPrivate(h http.Header) {
	for _, name := range []string{"CDN-Cache-Control", "Cloudflare-CDN-Cache-Control", "Surrogate-Control"} {
		h.Del(name)
	}
	var keep []string
	private := false
	for _, line := range h.Values("Cache-Control") {
		for _, part := range strings.Split(line, ",") {
			part = strings.TrimSpace(part)
			name, _, _ := strings.Cut(strings.ToLower(part), "=")
			switch strings.TrimSpace(name) {
			case "", "public", "s-maxage", "proxy-revalidate":
				continue
			case "private":
				if strings.Contains(part, "=") { // only some headers would be private
					continue
				}
				private = true
			case "no-store":
				private = true
			}
			keep = append(keep, part)
		}
	}
	if !private {
		keep = append(keep, "private")
	}
	h.Set("Cache-Control", strings.Join(keep, ", "))
}

// signInRT is the sign-in page as the running configuration knows it.
type signInRT struct {
	url string
	key ed25519.PublicKey
}

func newSignInRT(c *config.SignInPage) *signInRT {
	if c == nil {
		return nil
	}
	k, _ := base64.StdEncoding.DecodeString(c.PublicKey)
	return &signInRT{url: c.URL, key: k}
}

// signIn is the check of a route behind the sign-in page. It runs where every other sign-in
// protection runs: after bans, IP rules, countries, bots and rate limits.
func (a *accessRT) signIn(w http.ResponseWriter, r *http.Request, info *reqInfo, p *policyRT) bool {
	pol := a.cfg.SignIn
	store := a.e.visitors
	now := time.Now()
	v, c, ok := store.identify(cookieValue(r, cookieIn), info.Host, now)
	if inOpenPath(r.URL.Path, pol.OpenPaths) {
		dropSignInCookies(r)
		return true
	}
	if !ok && !info.HTTPS {
		// The cookies of the sign-in exist over HTTPS only, so the way there starts with it.
		info.Shield = "auth"
		if isNavigation(r) {
			port := ""
			if n := a.e.opt.PublicHTTPSPort; n != 0 && n != 443 {
				port = ":" + strconv.Itoa(n)
			}
			redirectTo(w, "https://"+info.Host+port+r.URL.RequestURI())
			return false
		}
		plainError(w, r, http.StatusUnauthorized, "")
		return false
	}
	if !ok {
		info.Shield = "auth"
		if a.page == nil || !isNavigation(r) {
			plainError(w, r, http.StatusUnauthorized, "")
			return false
		}
		a.toSignIn(w, r, info)
		return false
	}
	if !allowed(v, pol) {
		p.emit(r, info, "auth", "block", "notice", "", clip(v.Username, 64)+" may not open this", true)
		info.Shield = "auth"
		if a.page != nil && isNavigation(r) {
			redirectTo(w, a.page.url+"/?no="+url.QueryEscape(info.Host))
			return false
		}
		plainError(w, r, http.StatusForbidden, "")
		return false
	}
	if !pol.AllowCrossSite && writes(r) && fromElsewhere(r) {
		p.emit(r, info, "auth", "block", "warning", "", "A page of another address tried to write in the visitor's name", true)
		info.Shield = "auth"
		plainError(w, r, http.StatusForbidden, "")
		return false
	}

	store.touch(c.Session, now)
	dropSignInCookies(r)
	info.personal = true
	set := func(name, value string) {
		r.Header.Del(name)
		if value != "" {
			r.Header.Set(name, value)
		}
	}
	set("Remote-User", v.Username)
	set("Remote-Name", v.Name)
	set("Remote-Email", v.Email)
	set("Remote-Groups", strings.Join(store.groupNames(v), ","))
	rec, ok := w.(*recorder)
	if !ok {
		return true
	}
	renew := now.UnixMilli()-c.Renewed > store.renewAfter().Milliseconds()
	c.Renewed = now.UnixMilli()
	rec.before = append(rec.before, func(h http.Header, _ int) {
		// Every answer is for this visitor, also one that the app marks as "public": the app does not
		// know that it is behind a sign-in. A CDN in front would keep it and hand it to strangers
		// without asking Wabby.
		keepPrivate(h)
		if renew {
			h.Add("Set-Cookie", store.cookie(c, now).String())
		}
	})
	return true
}

// cookie is the signed cookie that says who somebody is, for one host.
func (s *visitorStore) cookie(c claims, now time.Time) *http.Cookie {
	age := min(time.UnixMilli(c.Ends).Sub(now), s.idle())
	return &http.Cookie{Name: cookieIn, Value: s.seal(c), Path: "/", Secure: true, HttpOnly: true,
		SameSite: http.SameSiteLaxMode, MaxAge: max(1, int(age.Seconds()))}
}

func cookieValue(r *http.Request, name string) string {
	if c, err := r.Cookie(name); err == nil {
		return c.Value
	}
	return ""
}

// dropSignInCookies takes the cookies of the sign-in out of a request, so an app never sees them.
func dropSignInCookies(r *http.Request) { dropCookies(r.Header, signInCookies) }

// dropConsoleCookies takes the cookies of the console out of a request that is not for it. A browser
// goes on to send them to a name that led to the console before, and whoever has the session is signed in.
// Those of another Wabby stay, which may be the app.
func dropConsoleCookies(h http.Header, instance string) {
	dropCookies(h, door.ConsoleCookies(instance)...)
}

// dropCookies takes out every cookie that begins like one of these.
func dropCookies(h http.Header, starts ...string) {
	drops := func(s string) bool {
		return slices.ContainsFunc(starts, func(start string) bool { return strings.HasPrefix(s, start) })
	}
	var keep []string
	found := false
	for _, line := range h["Cookie"] {
		for _, part := range strings.Split(line, ";") {
			if part = strings.TrimSpace(part); drops(part) {
				found = true
			} else if part != "" {
				keep = append(keep, part)
			}
		}
	}
	switch {
	case !found:
	case len(keep) == 0:
		h.Del("Cookie")
	default:
		h.Set("Cookie", strings.Join(keep, "; "))
	}
}

// isNavigation says whether a browser asks for a page to show in its window. Only then does a
// redirect to the sign-in page help; a script of the app gets a plain 401.
func isNavigation(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	if d := r.Header.Get("Sec-Fetch-Dest"); d != "" && d != "document" {
		return false
	}
	if m := r.Header.Get("Sec-Fetch-Mode"); m != "" {
		return m == "navigate"
	}
	return r.Header.Get("Upgrade") == "" && strings.Contains(r.Header.Get("Accept"), "text/html")
}

// writes says whether a request can change something at the app.
func writes(r *http.Request) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return r.Header.Get("Upgrade") != "" || r.Method == http.MethodConnect
	}
	return true
}

// fromElsewhere says whether a browser sent the request for a page of another address. All apps
// of a domain are the same site for the browser and get their cookies, so without this a hacked
// app could act at the others. Phone apps and scripts send neither header.
func fromElsewhere(r *http.Request) bool {
	switch r.Header.Get("Sec-Fetch-Site") {
	case "same-origin", "none":
		return false
	case "same-site", "cross-site":
		return true
	}
	o := r.Header.Get("Origin")
	if o == "" {
		return false
	}
	u, err := url.Parse(o)
	return err != nil || u.Scheme != "https" || !strings.EqualFold(u.Host, r.Host)
}

func redirectTo(w http.ResponseWriter, target string) {
	h := w.Header()
	h.Set("Location", target)
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	w.WriteHeader(http.StatusFound)
}

func (a *accessRT) toSignIn(w http.ResponseWriter, r *http.Request, info *reqInfo) {
	// Several tabs may ask at the same time. They share the value, or only the last would work.
	try := cookieValue(r, cookieTry)
	if b, err := hex.DecodeString(try); err != nil || len(b) != 16 {
		var raw [16]byte
		_, _ = rand.Read(raw[:])
		try = hex.EncodeToString(raw[:])
	}
	http.SetCookie(w, &http.Cookie{Name: cookieTry, Value: try, Path: "/", Secure: true, HttpOnly: true,
		SameSite: http.SameSiteLaxMode, MaxAge: int(tryLife.Seconds())})
	q := url.Values{"to": {info.Host}, "path": {signin.SafePath(r.URL.RequestURI())}, "try": {signin.TryHash(try)}}
	redirectTo(w, a.page.url+"/?"+q.Encode())
}

// serveSignIn takes the ticket with which the console sends a visitor back.
func (e *Engine) serveSignIn(rec *recorder, r *http.Request, info *reqInfo, site *siteRT, page *signInRT) {
	rec.before = append(rec.before, func(h http.Header, _ int) {
		h.Set("X-Request-ID", info.ID)
		h.Set("Cache-Control", "no-store")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Content-Type-Options", "nosniff")
		if site.hsts != "" && info.HTTPS {
			h.Set("Strict-Transport-Security", site.hsts)
		}
	})
	// Somebody looks at this in a browser, so always a page and never a line. Not one that somebody wrote:
	// its scripts could read the ticket from the address.
	info.errPage = &config.ErrorPage{}
	if !site.ticket.check(rec, r, info) {
		return
	}
	info.Shield = "auth"
	if r.Method != http.MethodGet || !info.HTTPS {
		plainError(rec, r, http.StatusBadRequest, "")
		return
	}
	now := time.Now()
	t, err := signin.Open(page.key, r.URL.Query().Get("t"), now)
	try := cookieValue(r, cookieTry)
	ours := (err == nil || errors.Is(err, signin.ErrLate)) && t.Host == info.Host
	if err != nil || !ours || try == "" || signin.TryHash(try) != t.Try || !e.visitors.once(t.ID, t.Exp, now) {
		_, _, in := e.visitors.identify(cookieValue(r, cookieIn), info.Host, now)
		if in || ours && try != "" {
			// The back button, a second tab, a ticket that is late or belongs to the other tab: go on
			// to the page that was wanted. Whoever is not signed in yet gets a new ticket from there.
			// This cannot go round in circles: the next ticket is made for the value in this browser.
			to := "/"
			if ours {
				to = signin.SafePath(t.Path)
			}
			redirectTo(rec, to)
			return
		}
		msg := "This sign-in is not valid any more. Open the website again."
		if try == "" {
			msg = "Your browser did not keep a cookie, and signing in needs one. Open the website again. If you come back here, allow cookies for it."
		}
		site.ticket.emit(r, info, "auth", "block", "notice", "", "A sign-in ticket was refused", true)
		plainError(rec, r, http.StatusBadRequest, msg)
		return
	}
	if _, ok := e.visitors.good(t.Visitor, t.Session, t.At); !ok {
		plainError(rec, r, http.StatusForbidden, "This account cannot sign in at the moment. Open the website again.")
		return
	}
	info.Shield = ""
	c := claims{Visitor: t.Visitor, Session: t.Session, Host: info.Host, At: t.At, Renewed: now.UnixMilli(), Ends: t.Ends}
	http.SetCookie(rec, e.visitors.cookie(c, now))
	e.visitors.touch(t.Session, now)
	redirectTo(rec, signin.SafePath(t.Path))
}

// signInHandler passes requests on to the sign-in page of the console.
type signInHandler struct {
	*consoleHandler
	policy *policyRT
}

func newSignInHandler(socket string) *signInHandler {
	h := &signInHandler{consoleHandler: newConsoleHandler(socket).answerSoon()}
	h.rp.ModifyResponse = func(resp *http.Response) error {
		if resp.Header.Get(strikeHeader) != "" {
			resp.Header.Del(strikeHeader)
			infoFrom(resp.Request).strike = true
		}
		return nil
	}
	h.rp.ErrorHandler = func(w http.ResponseWriter, r *http.Request, _ error) {
		const title, msg = "Signing in is not possible right now", "Try again in a moment. If you are signed in already, your websites keep working."
		if strings.Contains(r.Header.Get("Accept"), "text/html") {
			writeErrorPage(w, r, infoFrom(r).errPage, http.StatusServiceUnavailable, title, msg)
			return
		}
		plainError(w, r, http.StatusServiceUnavailable, title)
	}
	return h
}

func (h *signInHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.consoleHandler.ServeHTTP(w, r)
	if info := infoFrom(r); info.strike {
		h.policy.emit(r, info, "auth", "block", "notice", "", "Failed sign-in at the sign-in page", true)
		h.policy.strike(r, info)
	}
}

func (e *Engine) signInSocket() string {
	return filepath.Join(filepath.Dir(e.consoleSocket()), "signin.sock")
}

// behindSignIn collects the apps that are behind the sign-in page somewhere: the addresses of
// their servers. An app that believes Remote-User must not get it from a visitor, whichever
// website leads there.
func behindSignIn(snap *config.Snapshot) map[string]bool {
	types := map[string]bool{}
	for _, p := range snap.AccessPolicies {
		types[p.ID] = p.Type == config.PolicySignIn
	}
	out := map[string]bool{}
	for i := range snap.Sites {
		for j := range snap.Sites[i].Routes {
			if types[config.EffectivePolicy(&snap.Sites[i], &snap.Sites[i].Routes[j])] {
				for _, a := range config.AppAddresses(snap, &snap.Sites[i].Routes[j]) {
					out[a] = true
				}
			}
		}
	}
	return out
}

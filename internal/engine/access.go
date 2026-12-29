package engine

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/fahed-alhammadi/wabby/internal/config"
	"github.com/fahed-alhammadi/wabby/internal/door"
)

// accessRT protects routes with a sign-in: HTTP Basic accounts kept in the configuration, or a
// question to an external authentication service (forward auth).
type accessRT struct {
	cfg    *config.AccessPolicy
	e      *Engine
	users  map[string]string
	client *http.Client
	page   *signInRT // the sign-in page, for a policy that uses it
	// consoleID is config.Global.ConsoleID.
	consoleID string

	mu      sync.Mutex
	cache   map[[32]byte]time.Time      // right passwords, for five minutes
	running map[[32]byte]*passwordCheck // one check at a time for the same name and password
	pending map[string]int              // checks going on per client (limitKeyIP)
}

type passwordCheck struct {
	done chan struct{}
	ok   bool // valid once done is closed
}

// dummyHash is compared against when the user does not exist, so the answer takes the same
// time either way and user names cannot be probed.
var dummyHash, _ = bcrypt.GenerateFromPassword([]byte("wabby-no-such-user"), bcrypt.DefaultCost)

func newAccessRT(cfg *config.AccessPolicy, e *Engine, consoleID string) *accessRT {
	a := &accessRT{cfg: cfg, e: e, consoleID: consoleID, users: map[string]string{}, cache: map[[32]byte]time.Time{},
		running: map[[32]byte]*passwordCheck{}, pending: map[string]int{}}
	for _, u := range cfg.Users {
		a.users[u.Username] = u.Hash
	}
	if cfg.Forward != nil {
		t := time.Duration(cfg.Forward.TimeoutSec) * time.Second
		if t == 0 {
			t = 5 * time.Second
		}
		a.client = &http.Client{Timeout: t, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	return a
}

func (a *accessRT) check(w http.ResponseWriter, r *http.Request, info *reqInfo, p *policyRT) bool {
	switch a.cfg.Type {
	case "forward":
		return a.forward(w, r, info, p)
	case config.PolicySignIn:
		return a.signIn(w, r, info, p)
	}
	return a.basic(w, r, info, p)
}

func (a *accessRT) basic(w http.ResponseWriter, r *http.Request, info *reqInfo, p *policyRT) bool {
	challenge := func() bool {
		realm := a.cfg.Realm
		if realm == "" {
			realm = "Restricted"
		}
		w.Header().Set("WWW-Authenticate", `Basic realm="`+realm+`", charset="UTF-8"`)
		info.Shield = "auth"
		plainError(w, r, http.StatusUnauthorized, "")
		return false
	}
	user, pass, ok := r.BasicAuth()
	if !ok {
		return challenge()
	}
	switch a.password(r.Context(), user, pass, limitKeyIP(info.ClientIP)) {
	case passwordRight:
		r.Header.Set("X-Forwarded-User", user)
		return true
	case passwordWrong:
		p.emit(r, info, "auth", "block", "notice", "", "Failed sign-in on a protected route", true)
		p.strike(r, info) // a wrong password counts towards a ban; asking for one does not
		return challenge()
	case passwordTooMany:
		p.emit(r, info, "auth", "block", "warning", "", "Too many failed sign-in attempts", true)
		p.strike(r, info)
	}
	w.Header().Set("Retry-After", "60")
	info.Shield = "auth"
	plainError(w, r, http.StatusTooManyRequests, "")
	return false
}

type passwordResult int

const (
	passwordRight   passwordResult = iota
	passwordWrong                  // checked, and wrong
	passwordTooMany                // not checked: this client had too many wrong ones
	passwordBusy                   // not checked: too many checks for this client are going on
)

// password checks a name and password. Wrong ones are limited per client, so passwords cannot be
// guessed at speed. Right ones use nothing up, however many arrive at once: a page with dozens
// of files sends the same password with each, and many people can share one address.
func (a *accessRT) password(ctx context.Context, user, pass, client string) passwordResult {
	hash, known := a.users[user]
	key := sha256.Sum256([]byte(user + "\x00" + pass + "\x00" + hash))
	failKey := "auth\x00" + a.cfg.ID + "\x00" + client
	a.mu.Lock()
	if until, ok := a.cache[key]; known && ok && time.Now().Before(until) {
		a.mu.Unlock()
		return passwordRight
	}
	if c := a.running[key]; c != nil {
		a.mu.Unlock()
		select {
		case <-c.done:
		case <-ctx.Done():
			return passwordBusy
		}
		if c.ok {
			return passwordRight
		}
		return passwordWrong
	}
	if !a.e.limiter.allow(failKey, 10.0/60, 10) {
		busy := a.pending[client] > 0
		a.mu.Unlock()
		if busy { // the checks going on may all turn out right and give their places back
			return passwordBusy
		}
		return passwordTooMany
	}
	c := &passwordCheck{done: make(chan struct{})}
	a.running[key] = c
	a.pending[client]++
	a.mu.Unlock()

	cmp := []byte(hash)
	if !known {
		cmp = dummyHash
	}
	ok := bcrypt.CompareHashAndPassword(cmp, []byte(pass)) == nil && known

	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.running, key)
	if a.pending[client]--; a.pending[client] == 0 {
		delete(a.pending, client)
	}
	if ok {
		if len(a.cache) > 1024 {
			clear(a.cache)
		}
		a.cache[key] = time.Now().Add(5 * time.Minute)
		a.e.limiter.refund(failKey)
	}
	c.ok = ok
	close(c.done)
	if ok {
		return passwordRight
	}
	return passwordWrong
}

// isAPIToken says whether an Authorization header has an API token of the console. Other tokens may have the
// same letters further on.
func isAPIToken(v string) bool {
	_, token, _ := strings.Cut(strings.TrimSpace(v), " ")
	return strings.HasPrefix(strings.TrimSpace(token), apiTokenPrefix)
}

// forward asks the authentication service. Any failure to get an answer denies the request.
func (a *accessRT) forward(w http.ResponseWriter, r *http.Request, info *reqInfo, p *policyRT) bool {
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, a.cfg.Forward.URL, nil)
	if err != nil {
		plainError(w, r, http.StatusServiceUnavailable, "")
		return false
	}
	for _, h := range []string{"Cookie", "Authorization", "User-Agent", "Accept", "Accept-Language"} {
		if v := r.Header.Values(h); len(v) > 0 {
			req.Header[h] = v
		}
	}
	// The service is another app, also when the website leads to the console or has a sign-in of Wabby.
	dropConsoleCookies(req.Header, a.consoleID)
	// Without its cookie, the code of single sign-on in the address is of no use.
	dropCookies(req.Header, signInCookies, door.SignInCookie)
	if slices.ContainsFunc(req.Header["Authorization"], isAPIToken) {
		req.Header.Del("Authorization")
	}
	proto := "http"
	if info.HTTPS {
		proto = "https"
	}
	req.Header.Set("X-Forwarded-Method", r.Method)
	req.Header.Set("X-Forwarded-Proto", proto)
	req.Header.Set("X-Forwarded-Host", r.Host)
	req.Header.Set("X-Forwarded-Uri", r.URL.RequestURI())
	if info.ClientIP.IsValid() {
		req.Header.Set("X-Forwarded-For", info.ClientIP.String())
	}
	req.Header.Set("X-Original-URL", proto+"://"+r.Host+r.URL.RequestURI())
	resp, err := a.client.Do(req)
	if err != nil {
		p.emit(r, info, "auth", "block", "error", "", "The authentication service did not answer", true)
		info.Shield = "auth"
		plainError(w, r, http.StatusServiceUnavailable, "")
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		for _, h := range a.cfg.Forward.CopyResponseHeaders {
			r.Header.Del(h)
			for _, v := range resp.Header.Values(h) {
				r.Header.Add(h, v)
			}
		}
		return true
	}
	info.Shield = "auth"
	for _, h := range []string{"Location", "Set-Cookie", "WWW-Authenticate", "Content-Type"} {
		for _, v := range resp.Header.Values(h) {
			w.Header().Add(h, v)
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(resp.StatusCode)
	io.Copy(w, io.LimitReader(resp.Body, 64<<10))
	return false
}

var _ = subtle.ConstantTimeCompare

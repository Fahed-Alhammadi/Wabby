package engine

import (
	"crypto/sha256"
	"crypto/subtle"
	"io"
	"net/http"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/fahed-alhammadi/wabby/internal/config"
)

// accessRT protects routes with a sign-in: HTTP Basic accounts kept in the configuration, or a
// question to an external authentication service (forward auth).
type accessRT struct {
	cfg    *config.AccessPolicy
	e      *Engine
	users  map[string]string
	client *http.Client

	mu    sync.Mutex
	cache map[[32]byte]time.Time
}

// dummyHash is compared against when the user does not exist, so the answer takes the same
// time either way and user names cannot be probed.
var dummyHash, _ = bcrypt.GenerateFromPassword([]byte("wabby-no-such-user"), bcrypt.DefaultCost)

func newAccessRT(cfg *config.AccessPolicy, e *Engine) *accessRT {
	a := &accessRT{cfg: cfg, e: e, users: map[string]string{}, cache: map[[32]byte]time.Time{}}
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
	if a.cfg.Type == "forward" {
		return a.forward(w, r, info, p)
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
	// Failed attempts are limited per client, so passwords cannot be guessed at speed.
	failKey := "auth\x00" + a.cfg.ID + "\x00" + limitKeyIP(info.ClientIP)
	hash, known := a.users[user]
	key := sha256.Sum256([]byte(user + "\x00" + pass + "\x00" + hash))
	a.mu.Lock()
	until, cached := a.cache[key]
	a.mu.Unlock()
	if known && cached && time.Now().Before(until) {
		r.Header.Set("X-Forwarded-User", user)
		return true
	}
	if !a.e.limiter.allow(failKey, 10.0/60, 10) {
		p.emit(r, info, "auth", "block", "warning", "", "Too many failed sign-in attempts", true)
		p.strike(r, info)
		w.Header().Set("Retry-After", "60")
		info.Shield = "auth"
		plainError(w, r, http.StatusTooManyRequests, "")
		return false
	}
	cmp := []byte(hash)
	if !known {
		cmp = dummyHash
	}
	err := bcrypt.CompareHashAndPassword(cmp, []byte(pass))
	if !known || err != nil {
		p.emit(r, info, "auth", "block", "notice", "", "Failed sign-in on a protected route", true)
		p.strike(r, info) // a wrong password counts towards a ban; asking for one does not
		return challenge()
	}
	a.mu.Lock()
	if len(a.cache) > 1024 {
		clear(a.cache)
	}
	a.cache[key] = time.Now().Add(5 * time.Minute)
	a.mu.Unlock()
	r.Header.Set("X-Forwarded-User", user)
	return true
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

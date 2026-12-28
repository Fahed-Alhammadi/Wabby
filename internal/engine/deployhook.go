package engine

import (
	"mime"
	"net/http"
	"strconv"

	"github.com/fahed-alhammadi/wabby/internal/config"
)

// The deploy webhook of a website: POST https://<domain>/.well-known/wabby/deploy/<token>.
// The engine refuses what cannot be a real delivery before the console sees it, keeps the
// security profile's address checks (IP rules, bans, countries, rate limits) and leaves out
// only the firewall and the bot rules, which read the JSON of GitHub as an attack. The request
// always goes to the one webhook of this site in the console, whatever was asked for.

// Limits of the deploy webhook. A repository sends a few deliveries a day.
const (
	hookPerIPPerMin = 30 // one address
	hookPerIPBurst  = 10
	hookSitePerMin  = 120 // all addresses together, per website
	hookSiteBurst   = 30
)

type deployHookRT struct {
	path    string // config.DeployHookPrefix + token
	target  string // the console's webhook of this site
	policy  *policyRT
	handler *consoleHandler
}

func newDeployHook(e *Engine, shield *shieldRT, sc *config.Site) *deployHookRT {
	p := shield.policyFor(sc, &config.Route{})
	p.hook = true
	p.access = nil // a forge cannot sign in; the signature is the check here
	return &deployHookRT{
		path:    config.DeployHookPrefix + sc.DeployHook.Token,
		target:  "/api/v1/hooks/deploy/" + sc.ID,
		policy:  p,
		handler: newConsoleHandler(e.consoleSocket()).answerSoon(),
	}
}

func (e *Engine) serveDeployHook(rec *recorder, r *http.Request, info *reqInfo, site *siteRT, h *deployHookRT) {
	rec.before = append(rec.before, func(hd http.Header, code int) {
		hd.Set("X-Request-ID", info.ID)
		hd.Set("Cache-Control", "no-store")
		if site.hsts != "" && info.HTTPS {
			hd.Set("Strict-Transport-Security", site.hsts)
		}
	})
	p := h.policy
	if !p.check(rec, r, info) {
		return
	}
	ip := info.ClientIP
	refuse := func(code int, msg string) {
		p.emit(r, info, "hook", "block", "notice", strconv.Itoa(code), "Deploy webhook refused: "+msg, true)
		p.deny(rec, r, info, "hook", code, msg)
	}
	if !info.ipAllowed {
		ok, wait := e.limiter.take("hook\x00"+info.SiteID+"\x00"+limitKeyIP(ip), hookPerIPPerMin/60.0, hookPerIPBurst)
		if ok {
			ok, wait = e.limiter.take("hook\x00"+info.SiteID, hookSitePerMin/60.0, hookSiteBurst)
		}
		if !ok {
			rec.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
			refuse(http.StatusTooManyRequests, "too many deliveries")
			return
		}
	}
	if r.Method != http.MethodPost {
		rec.Header().Set("Allow", "POST")
		refuse(http.StatusMethodNotAllowed, "only POST is accepted")
		return
	}
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		refuse(http.StatusUnsupportedMediaType, "the content type must be application/json")
		return
	}
	if r.Header.Get("X-Hub-Signature-256") == "" && r.Header.Get("X-Gitlab-Token") == "" {
		refuse(http.StatusUnauthorized, "no signature")
		return
	}
	if r.ContentLength > config.MaxDeployHookBytes {
		refuse(http.StatusRequestEntityTooLarge, "the body is too large")
		return
	}
	r.Body = http.MaxBytesReader(rec, r.Body, config.MaxDeployHookBytes)

	// Only this one address of the console, with nothing that could act as a person.
	r.URL.Path, r.URL.RawPath, r.URL.RawQuery = h.target, "", ""
	r.Header.Del("Cookie")
	r.Header.Del("Authorization")
	h.handler.ServeHTTP(rec, r)
	if rec.status == http.StatusUnauthorized {
		// A wrong signature counts towards an automatic ban like any blocked request.
		info.Shield = "hook"
		p.emit(r, info, "hook", "block", "notice", "401", "Deploy webhook refused: wrong signature", true)
		p.strike(r, info)
	}
}

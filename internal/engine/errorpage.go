package engine

import (
	"fmt"
	"html"
	"net/http"
	"net/netip"
	"strings"

	"github.com/fahed-alhammadi/wabby/internal/config"
)

// builtinErrorPage is shown when the configuration asks for an error page and brings none of
// its own. Like every error page it lives in the engine and the configuration, never in a
// website's folder.
// It loads nothing from anywhere and follows the light or dark setting of the device.
const builtinErrorPage = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="robots" content="noindex">
<title>{{title}}</title>
<style>
:root{color-scheme:light dark}
body{margin:0;min-height:100vh;display:grid;place-items:center;font:16px/1.5 system-ui,-apple-system,"Segoe UI",Roboto,sans-serif;background:#f6f7f9;color:#1c2330}
main{max-width:30rem;padding:2rem}
.code{font-size:.8125rem;letter-spacing:.04em;color:#667085}
h1{font-size:1.5rem;line-height:1.25;margin:.5rem 0 .75rem}
p{margin:0 0 1rem;color:#475467}
small{color:#667085;font:.75rem ui-monospace,SFMono-Regular,Menlo,monospace}
@media (prefers-color-scheme:dark){body{background:#0b1220;color:#e6eaf2}p{color:#a8b3c7}.code,small{color:#7f8ba3}}
</style>
</head>
<body>
<main>
<div class="code">{{status}}</div>
<h1>{{title}}</h1>
<p>{{message}}</p>
<small>Request ID: {{request_id}}</small>
</main>
</body>
</html>
`

// An error page is shown at the address that was asked for, and so would belong to the website there. It
// must not act as that website: whoever writes the default page is not always the one who may sign in
// there. Scripts of an own page run, but as a page from nowhere, without cookies and stored data.
const (
	ownPageCSP = "sandbox allow-scripts allow-forms allow-modals allow-downloads allow-popups allow-popups-to-escape-sandbox " +
		"allow-top-navigation-by-user-activation"
	builtinPageCSP = "default-src 'none'; style-src 'unsafe-inline'; img-src 'self'; base-uri 'none'; form-action 'none'; sandbox"
)

// errorPageOf is the page for a website. One that leads to the console, or is the sign-in page, never
// shows a page that somebody wrote.
func (s *siteRT) errorPageOf() *config.ErrorPage {
	if s.toConsole && s.cfg.ErrorPage != nil {
		return &config.ErrorPage{}
	}
	return s.cfg.ErrorPage
}

// strangerPage is the page for a request that belongs to no website. At the server's own addresses the
// console may be open, on this port or on another one.
func strangerPage(page *config.ErrorPage, host string) *config.ErrorPage {
	if _, err := netip.ParseAddr(host); page != nil && (err == nil || host == "localhost") {
		return &config.ErrorPage{}
	}
	return page
}

// errorPageFor says whether the engine's own error answer goes out as a page. Only browsers
// get one: a program that asked for JSON keeps the short text.
func errorPageFor(r *http.Request, info *reqInfo, code int) bool {
	if info.errPage == nil || code < 400 {
		return false
	}
	return strings.Contains(r.Header.Get("Accept"), "text/html")
}

// writeErrorPage sends the page. Every value put into it is escaped.
func writeErrorPage(w http.ResponseWriter, r *http.Request, page *config.ErrorPage, code int, title, msg string) {
	id := infoFrom(r).ID
	tpl, csp := builtinErrorPage, builtinPageCSP
	if page != nil && page.HTML != "" {
		tpl, csp = page.HTML, ownPageCSP
	}
	infoFrom(r).pageCSP = csp
	body := strings.NewReplacer(
		"{{status}}", fmt.Sprint(code),
		"{{title}}", html.EscapeString(title),
		"{{message}}", html.EscapeString(msg),
		"{{request_id}}", html.EscapeString(id),
	).Replace(tpl)
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	if id != "" {
		h.Set("X-Request-ID", id)
	}
	w.WriteHeader(code)
	if r.Method != http.MethodHead {
		w.Write([]byte(body)) //nolint:errcheck
	}
}

func errorTitle(code int) string {
	switch code {
	case http.StatusUnauthorized:
		return "Sign in to open this page"
	case http.StatusForbidden:
		return "You cannot open this page"
	case http.StatusNotFound:
		return "This page does not exist"
	case http.StatusRequestEntityTooLarge:
		return "This upload is too large"
	case http.StatusMisdirectedRequest:
		return "This address is not served here"
	case http.StatusTooManyRequests:
		return "Too many requests"
	case http.StatusGatewayTimeout:
		return "This site took too long to answer"
	}
	if code < 500 {
		return "This request cannot be handled"
	}
	return "This site is not available right now"
}

const errorAdvice = "The server behind this address did not answer. Please try again in a moment."

// errorMessage is the sentence under the title. A reason the caller gives is shown for refused
// requests only; what went wrong behind the engine is never told to visitors.
func errorMessage(code int, msg string) string {
	switch {
	case code >= 500:
		return errorAdvice
	case msg != "":
		return msg
	case code == http.StatusNotFound:
		return "Check the address, or go back to the start page."
	case code == http.StatusForbidden:
		return "Access to this page is not allowed."
	case code == http.StatusTooManyRequests:
		return "Please wait a moment and try again."
	}
	return "The request could not be completed."
}

// ---- maintenance mode ----

type maintenanceRT struct {
	msg   string
	allow []netip.Prefix
}

const defaultMaintenanceMessage = "We are working on this site. It will be back soon."

func newMaintenance(m *config.Maintenance) *maintenanceRT {
	if m == nil || !m.Enabled {
		return nil
	}
	rt := &maintenanceRT{msg: strings.TrimSpace(m.Message)}
	if rt.msg == "" {
		rt.msg = defaultMaintenanceMessage
	}
	for _, c := range m.AllowCIDRs {
		if p, err := config.ParseCIDR(c); err == nil {
			rt.allow = append(rt.allow, p)
		}
	}
	return rt
}

// open says whether this visitor still reaches the site.
func (m *maintenanceRT) open(ip netip.Addr) bool {
	if !ip.IsValid() {
		return false
	}
	ip = ip.Unmap()
	for _, p := range m.allow {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

func (m *maintenanceRT) serve(w http.ResponseWriter, r *http.Request, page *config.ErrorPage) {
	w.Header().Set("Retry-After", "600")
	if strings.Contains(r.Header.Get("Accept"), "text/html") {
		writeErrorPage(w, r, page, http.StatusServiceUnavailable, "Down for maintenance", m.msg)
		return
	}
	plainError(w, r, http.StatusServiceUnavailable, "Down for maintenance")
}

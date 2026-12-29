package manager

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/door"
)

// Roles, weakest first.
const (
	rolePublic   = ""
	roleAny      = "any"
	roleViewer   = "viewer"
	roleOperator = "operator"
	roleAdmin    = "admin"
)

func roleRank(r string) int {
	switch r {
	case roleViewer:
		return 1
	case roleOperator:
		return 2
	case roleAdmin:
		return 3
	}
	return 0
}

type routeInfo struct {
	Method, Path, Role, Tag, Summary string
}

// apiError is an error that is safe to show to the caller.
type apiError struct {
	Status  int          `json:"-"`
	Code    string       `json:"code"`
	Message string       `json:"message"`
	Fields  []fieldError `json:"fields,omitempty"`
}

type fieldError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

func (e *apiError) Error() string { return e.Message }

func errBad(format string, a ...any) *apiError {
	return &apiError{Status: 400, Code: "bad_request", Message: fmt.Sprintf(format, a...)}
}
func errInvalid(fields []fieldError, format string, a ...any) *apiError {
	return &apiError{Status: 422, Code: "validation", Message: fmt.Sprintf(format, a...), Fields: fields}
}
func errForbidden(format string, a ...any) *apiError {
	return &apiError{Status: 403, Code: "forbidden", Message: fmt.Sprintf(format, a...)}
}
func errConflict(format string, a ...any) *apiError {
	return &apiError{Status: 409, Code: "conflict", Message: fmt.Sprintf(format, a...)}
}
func errUnavailable(format string, a ...any) *apiError {
	return &apiError{Status: 503, Code: "unavailable", Message: fmt.Sprintf(format, a...)}
}

var errMissing = &apiError{Status: 404, Code: "not_found", Message: "Not found."}

// ctx is one API call.
type ctx struct {
	w     http.ResponseWriter
	r     *http.Request
	m     *Manager
	user  *User
	sess  *session
	token *apiToken
	ip    string
}

func (c *ctx) role() string {
	if c.token != nil {
		return c.token.Role
	}
	if c.user != nil {
		return c.user.Role
	}
	return ""
}

func (c *ctx) actor() string {
	if c.user == nil {
		return "anonymous"
	}
	if c.token != nil {
		return c.user.Username + " (token " + c.token.Name + ")"
	}
	return c.user.Username
}

func (c *ctx) json(status int, v any) error {
	c.w.Header().Set("Content-Type", "application/json; charset=utf-8")
	c.w.Header().Set("Cache-Control", "no-store")
	c.w.WriteHeader(status)
	return json.NewEncoder(c.w).Encode(v)
}

func (c *ctx) ok(v any) error { return c.json(200, v) }

func (c *ctx) noContent() error {
	c.w.WriteHeader(204)
	return nil
}

// bind reads a JSON body of at most 4 MB into v.
func (c *ctx) bind(v any) error {
	body, err := c.readBody(4 << 20)
	if err != nil {
		return errBad("The request body is too large or could not be read.")
	}
	if len(body) == 0 {
		return errBad("The request body is empty.")
	}
	if err := json.Unmarshal(body, v); err != nil {
		return errBad("The request body is not valid JSON: %v", err)
	}
	return nil
}

// readBody reads a small request body, and gives the client 30 seconds to send it. Without the
// limit a client could hold a connection open for ever by sending a byte now and then. Uploads
// do not come through here.
func (c *ctx) readBody(max int64) ([]byte, error) {
	rc := http.NewResponseController(c.w)
	if rc.SetReadDeadline(time.Now().Add(30*time.Second)) == nil {
		defer rc.SetReadDeadline(time.Time{})
	}
	return io.ReadAll(http.MaxBytesReader(c.w, c.r.Body, max))
}

func (c *ctx) param(name string) string { return c.r.PathValue(name) }

func (c *ctx) query(name string) string { return c.r.URL.Query().Get(name) }

func (c *ctx) queryInt(name string, def, min, max int) int {
	n, err := strconv.Atoi(c.query(name))
	if err != nil {
		return def
	}
	if n < min {
		return min
	}
	if n > max {
		return max
	}
	return n
}

// route registers an API endpoint with its minimum role. The same list feeds the OpenAPI
// document, so what is documented is exactly what exists.
func (m *Manager) route(method, path, role, tag, summary string, h func(c *ctx) error) {
	m.routes = append(m.routes, routeInfo{method, path, role, tag, summary})
	m.mux.HandleFunc(method+" /api/v1"+path, func(w http.ResponseWriter, r *http.Request) {
		c := &ctx{w: w, r: r, m: m, ip: m.consoleIP(r)}
		defer func() {
			if p := recover(); p != nil {
				m.log.Error("request failed", "path", r.URL.Path, "panic", fmt.Sprint(p), "stack", string(debug.Stack()))
				writeAPIError(w, &apiError{Status: 500, Code: "internal", Message: "Something went wrong inside Wabby. The log has the details."})
			}
		}()
		if err := m.authorize(c, method, path, role); err != nil {
			writeAPIError(w, err)
			return
		}
		if viaEngine(r) && c.user != nil && (c.sess == nil || !c.sess.MFAPending) {
			w.Header().Set(door.SignedInHeader, "1") // for the rescue; it goes no further
		}
		if err := h(c); err != nil {
			var ae *apiError
			if errors.As(err, &ae) {
				writeAPIError(w, ae)
				return
			}
			var mbe *http.MaxBytesError
			if errors.As(err, &mbe) {
				writeAPIError(w, &apiError{Status: 413, Code: "too_large", Message: "The upload is larger than allowed."})
				return
			}
			if errors.Is(err, errNotFound) {
				writeAPIError(w, errMissing)
				return
			}
			m.log.Error("request failed", "method", r.Method, "path", r.URL.Path, "error", err.Error())
			writeAPIError(w, &apiError{Status: 500, Code: "internal", Message: "Something went wrong inside Wabby. The log has the details."})
		}
	})
}

func writeAPIError(w http.ResponseWriter, e *apiError) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(e.Status)
	json.NewEncoder(w).Encode(map[string]any{"error": e})
}

// authorize finds out who is calling and checks the role, the CSRF token and the origin.
func (m *Manager) authorize(c *ctx, method, path, need string) *apiError {
	r := c.r
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		tok, user, err := m.tokenUser(r.Context(), strings.TrimPrefix(h, "Bearer "))
		if err != nil {
			return &apiError{Status: 401, Code: "unauthorized", Message: "The API token is not valid."}
		}
		c.token, c.user = tok, user
	} else if ck, err := r.Cookie(m.sessionCookie()); err == nil {
		if s, u := m.sessionUser(r.Context(), ck.Value, cookieHost(r), m.isHTTPS(r)); s != nil {
			c.sess, c.user = s, u
		}
	}
	if need == rolePublic {
		return nil
	}
	if c.user == nil || (c.sess != nil && c.sess.MFAPending) {
		return &apiError{Status: 401, Code: "unauthorized", Message: "Sign in to continue."}
	}
	// API tokens are not limited: they are made by a full session and have a role of their own.
	if c.sess != nil && !setupRoutes[method+" "+path] && mustSetUpCodes(m.settings(r.Context()).RequireTwoFactor, c.sess, c.user) {
		return &apiError{Status: 403, Code: "two_factor_required", Message: "Set up two-factor sign-in to continue."}
	}
	if need != roleAny && roleRank(c.role()) < roleRank(need) {
		return errForbidden("Your role (%s) does not allow this. It needs the %s role.", c.role(), need)
	}
	if c.sess != nil && r.Method != http.MethodGet && r.Method != http.MethodHead {
		if !sameOrigin(r, m.isHTTPS(r)) {
			return errForbidden("The request came from another website and was refused.")
		}
		if got := r.Header.Get("X-CSRF-Token"); got == "" || !constEq(got, c.sess.CSRF) {
			return errForbidden("The page is out of date. Reload it and try again.")
		}
	}
	return nil
}

// sameOrigin rejects cross-site writes: a browser always sends Origin on them. https says that the
// request came over HTTPS for sure; then a page of the same name over plain HTTP is another one.
// The other way round proves nothing: a proxy Wabby was not told about may have ended HTTPS.
func sameOrigin(r *http.Request, https bool) bool {
	o, site := r.Header.Get("Origin"), r.Header.Get("Sec-Fetch-Site")
	if o == "" {
		return site == "" || site == "same-origin" || site == "none"
	}
	// The browser knows which address it asked for, also where the console does not.
	if site == "cross-site" || site == "same-site" {
		return false
	}
	u, err := url.Parse(o)
	return err == nil && u.Host != "" && strings.EqualFold(u.Host, r.Host) && !(https && u.Scheme == "http")
}

// clientIP is the address of the caller. Forwarded headers count only when the direct peer is a
// proxy the administrator listed.
// viaEngineKey marks requests that came in on the console's private socket: the engine
// forwarded them and set X-Real-IP and X-Forwarded-Proto itself.
type viaEngineKey struct{}

func viaEngine(r *http.Request) bool { v, _ := r.Context().Value(viaEngineKey{}).(bool); return v }

func (m *Manager) clientIP(r *http.Request) string {
	if viaEngine(r) {
		if a, err := netip.ParseAddr(r.Header.Get("X-Real-IP")); err == nil {
			return a.Unmap().String()
		}
		return unknownIP
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	peer = peer.Unmap()
	if !m.isTrusted(peer) {
		return peer.String()
	}
	parts := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(parts) - 1; i >= 0; i-- {
		a, err := netip.ParseAddr(strings.TrimSpace(parts[i]))
		if err != nil {
			break
		}
		a = a.Unmap()
		if !m.isTrusted(a) {
			return a.String()
		}
	}
	return peer.String()
}

func (m *Manager) isTrusted(a netip.Addr) bool {
	for _, p := range m.trusted {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// isHTTPS says whether the browser reached the console over HTTPS, directly or through a
// trusted proxy. It decides the Secure flag of the session cookie, so plain HTTP on a LAN works.
func (m *Manager) isHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if viaEngine(r) {
		return r.Header.Get("X-Forwarded-Proto") == "https"
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	if a, err := netip.ParseAddr(host); err == nil && m.isTrusted(a.Unmap()) {
		return strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	}
	return false
}

// handler wraps the API and the web interface with the security headers.
func (m *Manager) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data: blob:; style-src 'self' 'unsafe-inline'; font-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		if m.isHTTPS(r) {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		if m.wasAsked(w, r) {
			return
		}
		if m.answersTest(w, r) { // it comes from this machine, which a list of networks keeps out
			return
		}
		// First of all, for every way in: the name, the IP address, the console's own port and the
		// rescue. The sign-in page for visitors has a handler of its own.
		if why := m.refuses(r); why != "" && !m.openToEveryone(r) {
			if strings.HasPrefix(r.URL.Path, "/api/") {
				writeAPIError(w, &apiError{Status: 403, Code: "network", Message: why})
				return
			}
			h.Set("Cache-Control", "no-store")
			http.Error(w, why, http.StatusForbidden)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			m.mux.ServeHTTP(w, r)
			return
		}
		m.serveUI(w, r)
	})
}

func constEq(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	var v byte
	for i := 0; i < len(a); i++ {
		v |= a[i] ^ b[i]
	}
	return v == 0
}

func since(t time.Time) string { return time.Since(t).Round(time.Second).String() }

package engine

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync/atomic"

	"golang.org/x/net/idna"

	"github.com/fahed-alhammadi/wabby/internal/config"
)

type ctxKey int

const infoKey ctxKey = 1

// reqInfo is what the engine learns about one request while it handles it. It feeds the access
// log, the metrics and the security events.
type reqInfo struct {
	ID             string
	ClientIP       netip.Addr
	PeerTrusted    bool
	removed        http.Header // what the visitor claimed in headers that are not passed on; for the console only
	toConsole      bool        // the route leads to the console or its sign-in page
	atAddress      bool        // it came in at the server's IP address (address.go)
	ipAllowed      bool        // a manual allow rule matched: no rate limits for this client
	HTTPS          bool
	Host           string
	SiteID         string
	RouteID        string
	Upstream       string
	UpstreamStatus int
	Shield         string // what Shield did: "", detect, block, ratelimit, bot, ip, geo, auth, rule
	closed         bool   // a custom rule closed the connection without an answer (444)
	Country        string
	BytesIn        atomic.Int64      // an app can answer while the body is still being read
	pageCSP        string            // what an error page may do; it holds beside every other policy
	errPage        *config.ErrorPage // the page for the engine's own error answers, if one is wanted
	done           []func()
	personal       bool        // the app is told who the visitor is, so its answer may be for them only
	strike         bool        // the sign-in page said that a password was wrong
	also           []*policyRT // sign-in policies of other routes the path could mean (pathguard.go)
}

func infoFrom(r *http.Request) *reqInfo {
	if v, ok := r.Context().Value(infoKey).(*reqInfo); ok {
		return v
	}
	return &reqInfo{}
}

func withInfo(r *http.Request, info *reqInfo) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), infoKey, info))
}

func newRequestID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// validRequestID accepts an inbound request id only when it is short and plain, so a client
// cannot inject log content or create unbounded cardinality.
func validRequestID(s string) bool {
	if len(s) < 8 || len(s) > 64 {
		return false
	}
	for _, c := range s {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_':
		default:
			return false
		}
	}
	return true
}

var errBadHost = errors.New("malformed host")

// parseHost turns a Host header or :authority value into a normalized domain: lower case,
// no port, no trailing dot, punycode. An IP literal is returned as is.
func parseHost(hostport string) (string, error) {
	if hostport == "" || len(hostport) > 300 {
		return "", errBadHost
	}
	host := hostport
	if strings.HasPrefix(hostport, "[") {
		end := strings.IndexByte(hostport, ']')
		if end < 0 {
			return "", errBadHost
		}
		host = hostport[1:end]
		rest := hostport[end+1:]
		if rest != "" && !validPort(strings.TrimPrefix(rest, ":")) || (rest != "" && rest[0] != ':') {
			return "", errBadHost
		}
		if _, err := netip.ParseAddr(host); err != nil {
			return "", errBadHost
		}
		return strings.ToLower(host), nil
	}
	if i := strings.LastIndexByte(hostport, ':'); i >= 0 {
		if strings.Count(hostport, ":") > 1 {
			return "", errBadHost // unbracketed IPv6 or garbage
		}
		if !validPort(hostport[i+1:]) {
			return "", errBadHost
		}
		host = hostport[:i]
	}
	host = strings.TrimSuffix(host, ".")
	if host == "" {
		return "", errBadHost
	}
	ascii := true
	for i := 0; i < len(host); i++ {
		c := host[i]
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '-', c == '.', c == '_':
		case c >= 'A' && c <= 'Z':
		case c >= 0x80:
			ascii = false
		default:
			return "", errBadHost
		}
	}
	host = strings.ToLower(host)
	if !ascii {
		a, err := idna.Lookup.ToASCII(host)
		if err != nil {
			return "", errBadHost
		}
		host = a
	}
	if strings.Contains(host, "..") || strings.HasPrefix(host, ".") {
		return "", errBadHost
	}
	return host, nil
}

func validPort(p string) bool {
	if p == "" || len(p) > 5 {
		return false
	}
	n := 0
	for _, c := range p {
		if c < '0' || c > '9' {
			return false
		}
		n = n*10 + int(c-'0')
	}
	return n > 0 && n <= 65535
}

// clientAddr works out the real client address. Forwarding headers count only when the
// connection comes from a configured trusted proxy; then the chain is read from the right and
// the first address that is not itself a trusted proxy is the client.
func clientAddr(r *http.Request, trusted func(netip.Addr) bool, header string) (addr netip.Addr, peerTrusted bool) {
	peer := peerAddr(r.RemoteAddr)
	if !peer.IsValid() || !trusted(peer) {
		return peer, false
	}
	// A header of the proxy's own (CF-Connecting-IP and the like) holds one address. If it is
	// missing or is not an address, the chain in X-Forwarded-For is read as usual.
	if header != "" {
		if vs := r.Header.Values(header); len(vs) == 1 {
			if a, err := netip.ParseAddr(strings.TrimSpace(vs[0])); err == nil {
				return a.Unmap(), true
			}
		}
	}
	xff := strings.Join(r.Header.Values("X-Forwarded-For"), ",")
	parts := strings.Split(xff, ",")
	for i := len(parts) - 1; i >= 0; i-- {
		a, err := netip.ParseAddr(strings.TrimSpace(parts[i]))
		if err != nil {
			break
		}
		a = a.Unmap()
		if !trusted(a) {
			return a, true
		}
		peer = a
	}
	return peer, true
}

func peerAddr(remote string) netip.Addr {
	ap, err := netip.ParseAddrPort(remote)
	if err != nil {
		host, _, err2 := net.SplitHostPort(remote)
		if err2 != nil {
			return netip.Addr{}
		}
		a, _ := netip.ParseAddr(host)
		return a.Unmap()
	}
	return ap.Addr().Unmap()
}

func inPrefixes(a netip.Addr, list []netip.Prefix) bool {
	for _, p := range list {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// checkPath rejects request paths whose meaning could differ between the router, the firewall
// and the backend: dot segments, backslashes, control characters and encoded separators.
func checkPath(r *http.Request, allowEncodedSlash bool) error {
	p := r.URL.Path
	if p == "" || p[0] != '/' {
		return errors.New("path must start with /")
	}
	for i := 0; i < len(p); i++ {
		c := p[i]
		if c < 0x20 || c == 0x7f || c == '\\' {
			return errors.New("path contains a control character or backslash")
		}
	}
	for _, seg := range strings.Split(p, "/") {
		// Java servers drop what follows a ";", so "..;" is ".." to them.
		if seg, _, _ = strings.Cut(seg, ";"); seg == "." || seg == ".." {
			return errors.New("path contains a dot segment")
		}
	}
	raw := r.URL.RawPath
	if raw != "" {
		low := strings.ToLower(raw)
		if strings.Contains(low, "%5c") || strings.Contains(low, "%00") {
			return errors.New("path contains an encoded backslash or NUL")
		}
		if !allowEncodedSlash && strings.Contains(low, "%2f") {
			return errors.New("path contains an encoded slash")
		}
	}
	return nil
}

// recorder wraps the ResponseWriter to learn status and size, and to apply response headers at
// the moment the header is written.
type recorder struct {
	http.ResponseWriter
	status   int
	bytes    int64
	wrote    bool
	before   []func(http.Header, int)
	info     *reqInfo
	hijacked bool
}

func (w *recorder) WriteHeader(code int) {
	if w.wrote {
		return
	}
	if code >= 100 && code < 200 && code != http.StatusSwitchingProtocols {
		// Early answers of an app, such as 103, are not passed on. The connection to the app would have
		// to wait here while the visitor does not read, and its answer would seem to be late: for
		// everybody who shares an HTTP/2 connection. Go itself sends 100 when the body is
		// read (not over HTTP/3, where clients send the body after a short wait).
		return
	}
	w.wrote = true
	w.status = code
	for _, f := range w.before {
		f(w.Header(), code)
	}
	if w.info != nil && w.info.pageCSP != "" { // last, so that no header of a website or profile replaces it
		w.Header().Add("Content-Security-Policy", w.info.pageCSP)
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *recorder) Write(p []byte) (int, error) {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	n, err := w.ResponseWriter.Write(p)
	w.bytes += int64(n)
	return n, err
}

func (w *recorder) ReadFrom(src io.Reader) (int64, error) {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	if rf, ok := w.ResponseWriter.(io.ReaderFrom); ok {
		n, err := rf.ReadFrom(src)
		w.bytes += n
		return n, err
	}
	n, err := io.Copy(writerOnly{w.ResponseWriter}, src)
	w.bytes += n
	return n, err
}

type writerOnly struct{ io.Writer }

func (w *recorder) Flush() {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}

func (w *recorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	c, rw, err := http.NewResponseController(w.ResponseWriter).Hijack()
	if err == nil {
		w.hijacked = true
		if !w.wrote {
			w.wrote = true
			w.status = http.StatusSwitchingProtocols
		}
	}
	return c, rw, err
}

func (w *recorder) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// countingBody counts request body bytes as the handler reads them.
type countingBody struct {
	io.ReadCloser
	n *atomic.Int64
}

func (b countingBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.n.Add(int64(n))
	return n, err
}

// plainError writes a small neutral error page. It never includes internal details.
func plainError(w http.ResponseWriter, r *http.Request, code int, msg string) {
	info := infoFrom(r)
	if errorPageFor(r, info, code) {
		writeErrorPage(w, r, info.errPage, code, errorTitle(code), errorMessage(code, msg))
		return
	}
	id := info.ID
	h := w.Header()
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	if id != "" {
		h.Set("X-Request-ID", id)
	}
	w.WriteHeader(code)
	if r.Method == http.MethodHead {
		return
	}
	if msg == "" {
		msg = http.StatusText(code)
	}
	if id != "" {
		fmt.Fprintf(w, "%d %s\nRequest ID: %s\n", code, msg, id)
	} else {
		fmt.Fprintf(w, "%d %s\n", code, msg)
	}
}

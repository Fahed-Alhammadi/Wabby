// Package door is the way to the console on port 80, at the server's IP address. The engine and
// the rescue (which answers in place of an engine that keeps failing) share it, so both let in
// the same requests and tell the console the same things about them.
package door

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The cookies of the console: the session, and the mark of a browser in which somebody signed in.
const (
	sessionCookie = "wabby_session"
	browserCookie = "wabby_browser"
)

// Single sign-on ends at SignInReturn, with a code in the address and what belongs to it in SignInCookie.
// Together they sign somebody in.
const (
	SignInCookie = "wabby_oidc"
	SignInReturn = "/api/v1/auth/oidc/callback"
)

// SessionCookie and BrowserCookie name them for one installation. Another Wabby may stand behind this
// one, or beside it at the same address on another port, and its cookies must not be taken for these.
func SessionCookie(instance string) string { return sessionCookie + "_" + instance }
func BrowserCookie(instance string) string { return browserCookie + "_" + instance }

// ConsoleCookies says how the cookies of this console begin. Without an instance, which an engine does
// not know until the console told it, these are the cookies of every Wabby.
func ConsoleCookies(instance string) []string {
	if instance == "" {
		return []string{sessionCookie + "_", browserCookie + "_"}
	}
	return []string{SessionCookie(instance) + "=", BrowserCookie(instance) + "="}
}

// LoopHeader marks requests that an engine has passed on to an app, with a random word of its own.
const LoopHeader = "X-Wabby-Loop"

// maxFile is far more than the small files read here ever hold.
const maxFile = 256 << 10

func readFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, maxFile))
}

// IsAddress says whether a Host header, with or without a port, is an IP address or exactly
// "localhost". Never loosen this to names that are merely unknown: a website on the internet can
// point its own name at this server and then read the console through a visitor's browser. Only
// the usual way to write an address counts, which every browser sends.
func IsAddress(host string) bool {
	if rest, ok := strings.CutPrefix(host, "["); ok {
		in, port, ok := strings.Cut(rest, "]")
		a, err := netip.ParseAddr(in)
		return ok && err == nil && a.Is6() && a.Zone() == "" && (port == "" || port[0] == ':' && validPort(port[1:]))
	}
	host, port, ok := strings.Cut(host, ":")
	if ok && !validPort(port) {
		return false
	}
	a, err := netip.ParseAddr(host)
	return err == nil && a.Is4() || strings.EqualFold(host, "localhost")
}

func validPort(p string) bool {
	n, err := strconv.ParseUint(p, 10, 16)
	return err == nil && n > 0
}

// Visitor is what the console is told about a request.
type Visitor struct {
	IP        netip.Addr
	HTTPS     bool
	RequestID string
	// Peer is who has the connection to Wabby, which may be a proxy. Not valid: nobody in front is
	// believed, whatever its headers say. Removed are headers that are no longer in the request.
	Peer    netip.Addr
	Removed http.Header
	// AtAddress says that the console was opened at the server's IP address and not as a website.
	AtAddress bool
}

// Headers between Wabby's own programs. They are set here on every request and taken out of every
// answer, so nobody else can send or see them.
const (
	sentHeader      = "X-Wabby-Sent"
	atAddressHeader = "X-Wabby-At-Address"
	// SignedInHeader in an answer of the console says that the request came from somebody who is signed in.
	SignedInHeader = "X-Wabby-Signed-In"
)

// Sender is who sent a request to Wabby, and what the headers said about where it comes from. The
// console then decides itself whom it believes. Only addresses are in it, so a visitor cannot
// make it too long with other text. What is missing here is not known: never take it for proof that
// the peer is the visitor.
type Sender struct {
	Peer netip.Addr `json:"peer"`
	// For is X-Forwarded-For from its end, the last entry first, as far as it can be read. Cut says
	// that there was more.
	For []netip.Addr `json:"for,omitempty"`
	Cut bool         `json:"cut,omitempty"`
	// Own has every other header that came once and holds one address, as proxies set it.
	Own map[string]netip.Addr `json:"own,omitempty"`
	// Proxied says that the peer is a proxy for somebody else, or says so: browsers do not send these
	// headers.
	Proxied bool `json:"proxied,omitempty"`
}

// proxyHeaders are what proxies add to the requests of others.
var proxyHeaders = []string{"X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "X-Forwarded-Port", "X-Forwarded-Server", "Forwarded", "Via",
	"X-Real-Ip", "X-Client-Ip", "True-Client-Ip", "Cf-Connecting-Ip", "Cdn-Loop"}

// More than real proxies need.
const (
	maxHops = 50
	maxSent = 8 << 10
)

// ReadSender reads what the headers of a request say.
func ReadSender(peer netip.Addr, h http.Header) Sender {
	s := Sender{Peer: peer, Proxied: slices.ContainsFunc(proxyHeaders, func(name string) bool { return len(h[name]) > 0 })}
	if vs := h["X-Forwarded-For"]; len(vs) > 0 {
		parts := strings.Split(strings.Join(vs, ","), ",")
		for _, p := range slices.Backward(parts) {
			a, ok := readAddr(p)
			if s.Cut = !ok || len(s.For) == maxHops; s.Cut {
				break
			}
			s.For = append(s.For, a)
		}
	}
	for name, vs := range h {
		if len(vs) != 1 {
			continue
		}
		if a, ok := readAddr(vs[0]); ok {
			if s.Own == nil {
				s.Own = map[string]netip.Addr{}
			}
			s.Own[name] = a
		}
	}
	return s
}

func readAddr(s string) (netip.Addr, bool) {
	a, err := netip.ParseAddr(strings.TrimSpace(s))
	return a.Unmap().WithZone(""), err == nil
}

// Sent returns who sent a request. The peer is not valid when that is not known. Only for requests on
// the private socket.
func Sent(r *http.Request) (s Sender) {
	if json.Unmarshal([]byte(r.Header.Get(sentHeader)), &s) != nil {
		return Sender{}
	}
	return s
}

// AtAddress says whether the engine let a request in at the server's IP address. Only for requests on
// the private socket.
func AtAddress(r *http.Request) bool { return r.Header.Get(atAddressHeader) != "" }

// tell uses the request as it came in: ReverseProxy has already taken out what its Connection header
// names, which the visitor may have written.
func tell(out, in http.Header, v Visitor) {
	out.Del(sentHeader)
	out.Del(atAddressHeader)
	if v.AtAddress {
		out.Set(atAddressHeader, "1")
	}
	if !v.Peer.IsValid() {
		return
	}
	if len(v.Removed) > 0 {
		in = in.Clone()
		for name, vs := range v.Removed {
			in[http.CanonicalHeaderKey(name)] = vs
		}
	}
	s := ReadSender(v.Peer, in)
	b, err := json.Marshal(s)
	if err == nil && len(b) > maxSent { // hundreds of headers with addresses
		s.Own = nil
		b, err = json.Marshal(s)
	}
	if err == nil {
		out.Set(sentHeader, string(b))
	}
}

// IsThisMachine says whether an address belongs to this machine, or to the container. A connection to
// 0.0.0.0 or [::] ends here too.
func IsThisMachine(ip netip.Addr) bool {
	ip = ip.Unmap().WithZone("")
	if ip.IsLoopback() || ip.IsUnspecified() {
		return true
	}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	return slices.ContainsFunc(addrs, func(a net.Addr) bool {
		n, ok := a.(*net.IPNet)
		return ok && n.IP.Equal(net.IP(ip.AsSlice()))
	})
}

// Plain is an address without what only describes how it was written or carried: IPv4 inside IPv6,
// also behind a NAT64 translator with the usual prefix, and the zone.
func Plain(a netip.Addr) netip.Addr {
	a = a.Unmap().WithZone("")
	if nat64.Contains(a) {
		b := a.As16()
		return netip.AddrFrom4([4]byte(b[12:]))
	}
	return a
}

var nat64 = netip.MustParsePrefix("64:ff9b::/96")

// Proxy sends requests to the console over its private socket. The console believes the
// forwarding headers only on that socket, so they are always set here from what visitor says,
// and nothing the client sent in them gets through.
func Proxy(socket string, visitor func(*http.Request) Visitor, onError func(http.ResponseWriter, *http.Request, error)) *httputil.ReverseProxy {
	return &httputil.ReverseProxy{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", socket)
			},
			// The console may take long: it checks or restores a large backup before it answers.
			MaxIdleConns: 16, IdleConnTimeout: 90 * time.Second, ResponseHeaderTimeout: time.Hour,
		},
		Rewrite: func(pr *httputil.ProxyRequest) {
			in, out := pr.In, pr.Out
			v := visitor(in)
			out.URL.Scheme, out.URL.Host = "http", "console"
			out.Host = in.Host
			// ReverseProxy has removed the client's own X-Forwarded-* headers; these it keeps.
			out.Header.Del("X-Real-IP")
			out.Header.Del("X-Request-ID")
			proto := "http"
			if v.HTTPS {
				proto = "https"
			}
			out.Header.Set("X-Forwarded-Proto", proto)
			out.Header.Set("X-Forwarded-Host", in.Host)
			if v.IP.IsValid() {
				out.Header.Set("X-Real-IP", v.IP.String())
			}
			if v.RequestID != "" {
				out.Header.Set("X-Request-ID", v.RequestID)
			}
			tell(out.Header, in.Header, v)
		},
		ModifyResponse: func(resp *http.Response) error {
			if resp.Header.Get(SignedInHeader) != "" {
				if c, ok := resp.Request.Context().Value(connKey{}).(*fairConn); ok {
					c.signedIn.Store(true)
				}
			}
			resp.Header.Del(SignedInHeader)
			return nil
		},
		ErrorHandler: onError,
	}
}

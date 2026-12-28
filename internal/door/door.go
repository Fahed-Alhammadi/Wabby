// Package door is the way to the console on port 80, at the server's IP address. The engine and
// the rescue (which answers in place of an engine that keeps failing) share it, so both let in
// the same requests and tell the console the same things about them.
package door

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"
)

// maxFile is far more than the small files read here ever hold.
const maxFile = 64 << 10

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
}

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
		},
		ErrorHandler: onError,
	}
}

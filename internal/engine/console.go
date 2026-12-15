package engine

import (
	"context"
	"net"
	"net/http"
	"net/http/httputil"
	"time"
)

// consoleHandler sends requests to the Wabby console over its private socket, so the console
// can have a name and HTTPS (which passkeys need) without opening its own port. The console
// believes the forwarding headers only on that socket, and the engine sets them itself: the
// visitor's address as the engine worked it out, and whether the visitor used HTTPS.
type consoleHandler struct {
	rp *httputil.ReverseProxy
}

func newConsoleHandler(socket string) *consoleHandler {
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socket)
		},
		MaxIdleConns: 16, IdleConnTimeout: 90 * time.Second, ResponseHeaderTimeout: 5 * time.Minute,
	}
	h := &consoleHandler{}
	h.rp = &httputil.ReverseProxy{
		Transport:  tr,
		BufferPool: proxyBuffers,
		Rewrite: func(pr *httputil.ProxyRequest) {
			in, out := pr.In, pr.Out
			info := infoFrom(in)
			out.URL.Scheme, out.URL.Host = "http", "console"
			out.Host = in.Host
			// ReverseProxy has removed the client's own X-Forwarded-* headers; X-Real-IP it keeps.
			out.Header.Del("X-Real-IP")
			proto := "http"
			if info.HTTPS {
				proto = "https"
			}
			out.Header.Set("X-Forwarded-Proto", proto)
			out.Header.Set("X-Forwarded-Host", in.Host)
			if info.ClientIP.IsValid() {
				out.Header.Set("X-Real-IP", info.ClientIP.String())
			}
			out.Header.Set("X-Request-ID", info.ID)
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			plainError(w, r, http.StatusBadGateway, "The Wabby console is not reachable")
		},
	}
	return h
}

func (h *consoleHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	infoFrom(r).Upstream = "console"
	h.rp.ServeHTTP(w, r)
}

func (h *consoleHandler) close() {
	if t, ok := h.rp.Transport.(*http.Transport); ok {
		t.CloseIdleConnections()
	}
}

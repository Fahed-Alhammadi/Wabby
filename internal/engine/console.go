package engine

import (
	"net/http"
	"net/http/httputil"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/door"
)

// consoleHandler sends requests to the Wabby console over its private socket, so the console
// can have a name and HTTPS (which passkeys need) without opening its own port. The engine says
// who the visitor is: the address as the engine worked it out, and whether HTTPS was used.
type consoleHandler struct {
	rp *httputil.ReverseProxy
}

func newConsoleHandler(socket string) *consoleHandler {
	h := &consoleHandler{rp: door.Proxy(socket, func(r *http.Request) door.Visitor {
		info := infoFrom(r)
		return door.Visitor{IP: info.ClientIP, HTTPS: info.HTTPS, RequestID: info.ID, Peer: peerAddr(r.RemoteAddr), Removed: info.removed,
			AtAddress: info.atAddress}
	}, func(w http.ResponseWriter, r *http.Request, err error) {
		plainError(w, r, http.StatusBadGateway, "The Wabby console is not reachable")
	})}
	h.rp.BufferPool = proxyBuffers
	return h
}

// answerSoon is for what strangers can ask for: nothing there takes long, and a console that hangs
// must not hold their connections for as long as it may take over a backup.
func (h *consoleHandler) answerSoon() *consoleHandler {
	h.rp.Transport.(*http.Transport).ResponseHeaderTimeout = 5 * time.Minute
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

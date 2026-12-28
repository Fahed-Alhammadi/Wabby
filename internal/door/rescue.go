package door

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"strings"
	"time"

	"golang.org/x/net/netutil"
)

// rescueConns limits the connections of the rescue. It faces the internet like the engine, but
// serves only the few people who repair things.
const rescueConns = 1024

// rescue answers on port 80 while the engine is away. It has no configuration, so it cannot tell
// a website from any other name: names get a plain 503. Only an IP address or localhost leads to
// the console, and only where Wabby may open the console there.
type rescue struct {
	open    bool
	window  *WindowReader
	console *httputil.ReverseProxy
}

// NewRescue returns the handler of the rescue. The access file is read once: the rescue is ended
// and started again with every try of the engine, at most 30 seconds apart.
func NewRescue(accessFile, windowFile, consoleSocket string, log *slog.Logger) http.Handler {
	h := &rescue{open: mayOpen(accessFile, log), window: NewWindowReader(windowFile)}
	h.console = Proxy(consoleSocket, func(r *http.Request) Visitor {
		// Nothing the client says about itself counts here, also not from a proxy: which proxies
		// may be believed stands in the configuration of the engine.
		peer, _ := netip.ParseAddrPort(r.RemoteAddr)
		return Visitor{IP: peer.Addr().Unmap()}
	}, func(w http.ResponseWriter, _ *http.Request, _ error) {
		refuse(w, http.StatusBadGateway, "The Wabby console is not reachable. Try again in a moment.")
	})
	return h
}

// mayOpen reads whether the console may be opened at the IP address without a window. In the mode
// "closed" it may: the console's own name needs the engine, so nothing else leads there now. In
// the mode "off" it may not: such an install may keep its console away from this port on purpose.
func mayOpen(path string, log *slog.Logger) bool {
	a, err := ReadAccess(path)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			log.Error("cannot read whether the console may be opened at the IP address; it stays closed there", "error", err,
				"open it for a while with", OpenCommand)
		}
		return false
	}
	return a.KeepOpen || a.Mode != ModeOff
}

func (h *rescue) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ok := h.open
	if !ok {
		_, ok = h.window.Current()
	}
	if !ok || !IsAddress(r.Host) || r.Method == http.MethodConnect || !strings.HasPrefix(r.URL.Path, "/") {
		w.Header().Set("Retry-After", "30")
		refuse(w, http.StatusServiceUnavailable, "503 "+http.StatusText(http.StatusServiceUnavailable))
		return
	}
	h.console.ServeHTTP(w, r)
}

func refuse(w http.ResponseWriter, code int, msg string) {
	h := w.Header()
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	h.Set("Connection", "close")
	w.WriteHeader(code)
	_, _ = w.Write([]byte(msg + "\n"))
}

// Serve answers on every address of a comma-separated list, like the engine, until ctx ends. It
// then closes everything at once: whoever waits for the port must not wait for a request.
func Serve(ctx context.Context, addrs string, h http.Handler, log *slog.Logger) error {
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second,
		MaxHeaderBytes: 64 << 10, ErrorLog: slog.NewLogLogger(log.Handler(), slog.LevelDebug)}
	defer srv.Close()
	opened := false
	failed := errors.New("no address given")
	for _, addr := range strings.Split(addrs, ",") {
		if addr = strings.TrimSpace(addr); addr == "" {
			continue
		}
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			log.Warn("cannot listen, skipping this address", "address", addr, "error", err.Error())
			failed = err
			continue
		}
		opened = true
		// Closed here too: Close of the server knows only listeners whose Serve has begun.
		defer ln.Close()
		go func() { _ = srv.Serve(netutil.LimitListener(ln, rescueConns)) }()
	}
	if !opened {
		return failed
	}
	<-ctx.Done()
	return nil
}

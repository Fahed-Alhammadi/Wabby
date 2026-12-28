package door

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"os"
	"strings"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/config"
)

// maxRules is far more than the engine's file of IP rules ever holds.
const maxRules = 64 << 20

// rescue answers on port 80 while the engine is away. It has no configuration, so it cannot tell
// a website from any other name: names get a plain 503. Only an IP address or localhost leads to
// the console, and only where Wabby may open the console there.
type rescue struct {
	open    bool
	rules   []addressRule
	window  *WindowReader
	console *httputil.ReverseProxy
}

// NewRescue returns the handler of the rescue. The access file and the engine's copy of the IP
// rules are read once: the rescue is ended and started again with every try of the engine, at most
// 30 seconds apart.
func NewRescue(accessFile, rulesFile, windowFile, consoleSocket string, log *slog.Logger) http.Handler {
	h := &rescue{open: mayOpen(accessFile, log), rules: readRules(rulesFile, log), window: NewWindowReader(windowFile)}
	h.console = Proxy(consoleSocket, func(r *http.Request) Visitor {
		// Nobody is believed here: which proxies may be stands in the configuration of the engine.
		// The console has the ones that were approved with a list of trusted networks. For that it
		// must know the peer, or everybody behind such a proxy would look like the proxy.
		peer, _ := netip.ParseAddrPort(r.RemoteAddr)
		return Visitor{IP: peer.Addr().Unmap(), Peer: peer.Addr().Unmap()}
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

// addressRule is an IP rule for every website with a range that somebody typed.
type addressRule struct {
	prefix  netip.Prefix
	allow   bool
	expires time.Time
}

// readRules reads what the rescue can follow of the engine's IP rules. IP lists and bans need the
// engine. Like there, a file that cannot be read means no rules.
func readRules(path string, log *slog.Logger) []addressRule {
	var all []config.IPRule
	f, err := os.Open(path)
	if err == nil {
		defer f.Close()
		err = json.NewDecoder(io.LimitReader(f, maxRules)).Decode(&all)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Error("cannot read the IP rules, so they do not hold while the engine is away", "error", err)
		return nil
	}
	var rules []addressRule
	for _, r := range all {
		p, err := config.ParseCIDR(r.CIDR)
		if err != nil || r.ListID != "" || r.SiteID != "" || r.ProfileID != "" {
			continue
		}
		a := addressRule{prefix: p, allow: r.Action == "allow"}
		if r.ExpiresAt != nil {
			a.expires = *r.ExpiresAt
		}
		rules = append(rules, a)
	}
	return rules
}

// denied says what the engine would: the narrowest range wins, and on a tie the one that denies.
func denied(rules []addressRule, ip netip.Addr) bool {
	now, bits, deny := time.Now(), -1, false
	for _, r := range rules {
		if !r.prefix.Contains(ip) || !r.expires.IsZero() && now.After(r.expires) {
			continue
		}
		if n := r.prefix.Bits(); n > bits || n == bits && !r.allow {
			bits, deny = n, !r.allow
		}
	}
	return deny
}

func (h *rescue) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// No block on addresses holds while the window is open, as in the engine.
	_, ok := h.window.Current()
	if !ok && h.open {
		peer, _ := netip.ParseAddrPort(r.RemoteAddr)
		ok = !denied(h.rules, peer.Addr().Unmap())
	}
	if !ok || !IsAddress(r.Host) || r.Method == http.MethodConnect || !strings.HasPrefix(r.URL.Path, "/") {
		w.Header().Set("Retry-After", "30")
		refuse(w, http.StatusServiceUnavailable, "503 "+http.StatusText(http.StatusServiceUnavailable))
		return
	}
	if c, ok := r.Context().Value(connKey{}).(*fairConn); ok {
		c.asked.Store(true)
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
		MaxHeaderBytes: 64 << 10, ErrorLog: slog.NewLogLogger(log.Handler(), slog.LevelDebug),
		ConnContext: func(ctx context.Context, c net.Conn) context.Context { return context.WithValue(ctx, connKey{}, c) }}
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
		go func() { _ = srv.Serve(newFairListener(ln, rescueConns)) }()
	}
	if !opened {
		return failed
	}
	<-ctx.Done()
	return nil
}

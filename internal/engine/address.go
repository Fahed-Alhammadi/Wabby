package engine

import (
	"context"
	"net"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/fahed-alhammadi/wabby/internal/config"
	"github.com/fahed-alhammadi/wabby/internal/control"
	"github.com/fahed-alhammadi/wabby/internal/door"
)

// consoleAccessFile keeps what the console said about the way in at the IP address, so that it
// also holds after a restart while the console is down. Without it the way in is closed.
const consoleAccessFile = "console-access.json"

// emptyRevision is the revision of a configuration that nobody made.
var emptyRevision = config.Empty().Revision

// SetConsoleAccess opens or closes the console at the IP address on port 80.
func (e *Engine) SetConsoleAccess(a control.ConsoleAccess) error {
	// Closing holds at once, also when it cannot be saved. Opening waits until it is saved.
	if !a.Open {
		e.access.Store(&a)
	}
	if err := writeJSONAtomic(filepath.Join(e.opt.StateDir, consoleAccessFile), a); err != nil {
		return err
	}
	e.access.Store(&a)
	return nil
}

func (e *Engine) loadConsoleAccess() {
	a := control.ConsoleAccess{OffMode: true}
	if err := readJSON(filepath.Join(e.opt.StateDir, consoleAccessFile), &a); err != nil {
		a = control.ConsoleAccess{OffMode: true}
	}
	e.access.Store(&a)
}

// windowOpen says whether somebody opened the console with the command for a while. This holds in
// every mode, and no block on addresses holds for the console then: the command is the way back
// for an owner whom Wabby shut out.
func (e *Engine) windowOpen() bool {
	_, ok := e.window.Current()
	return ok
}

// droppedConn is a connection that an IP rule closes at once, but which was let in on port 80 while
// the window was open. Before the request is read nobody can tell whether it is for the console.
// Everything else on it is closed without an answer, also after the window has ended.
type droppedConn struct{ net.Conn }

type droppedKey struct{}

func markDropped(ctx context.Context, c net.Conn) context.Context {
	if _, ok := c.(droppedConn); ok {
		return context.WithValue(ctx, droppedKey{}, true)
	}
	return ctx
}

func wasDropped(r *http.Request) bool {
	v, _ := r.Context().Value(droppedKey{}).(bool)
	return v
}

// addressOpen says whether the console may be opened at the IP address now. An engine that has no
// configuration at all, because the saved one is damaged or no longer builds, has no website that
// could lead to the console, so then the address does.
func (e *Engine) addressOpen(rt *runtime) bool {
	a := e.access.Load()
	return a.Open || !a.OffMode && rt.snap.Revision == emptyRevision || e.windowOpen()
}

// atAddress says whether a request is for the console at the server's IP address: over plain
// HTTP, with an IP address or "localhost" as Host, while that way is open. It is asked before the
// websites, because a name such as *.168.1.20 would match an address there. A website that is
// really called localhost comes first, and so does everything of a certificate check.
func (e *Engine) atAddress(rt *runtime, r *http.Request, info *reqInfo) bool {
	if r.TLS != nil || info.HTTPS || !door.IsAddress(r.Host) || strings.HasPrefix(r.URL.Path, acmeChallengePrefix) {
		return false
	}
	return rt.exact[info.Host] == nil && e.addressOpen(rt)
}

// serveAtAddress passes a request on to the console. No website and so no security profile
// belongs to it, but addresses that are blocked for every website are blocked here too, except
// while the window is open.
func (e *Engine) serveAtAddress(w http.ResponseWriter, r *http.Request, info *reqInfo) {
	if e.windowOpen() {
		e.console.ServeHTTP(w, r)
		return
	}
	verdict, _ := e.ipRules.verdict(info.ClientIP, "", "")
	if verdict == "" {
		if e.bans.banned(info.ClientIP) {
			verdict, info.Shield = "deny", "ban"
		} else if cs := e.crowdsec.Load(); cs != nil && cs.blocked(info.ClientIP) {
			verdict = "deny"
		}
	}
	if verdict == "deny" {
		if info.Shield == "" {
			info.Shield = "ip"
		}
		plainError(w, r, http.StatusForbidden, "")
		return
	}
	e.console.ServeHTTP(w, r)
}

package manager

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/control"
	"github.com/fahed-alhammadi/wabby/internal/door"
)

// The way to this console at the server's IP address on port 80. The state is a file of this
// machine (door.AccessName) and not in the database, which a restore replaces.

// resendMarker is a file that says that a backup was put back: the engine gets the configuration
// again, also when it already runs a revision with the same number.
const resendMarker = "engine-resend"

// loadAccess reads the state, and decides it once when there is none yet: a new installation
// starts with the IP address open, so that it can be set up at http://SERVER-IP. One that has
// been used before 1.6 stays as it was, because its console may be kept away from port 80 on
// purpose. It must run before seed marks the database as used.
func (m *Manager) loadAccess(ctx context.Context) error {
	path := filepath.Join(m.opt.DataDir, door.AccessName)
	a, err := door.ReadAccess(path)
	if err == nil {
		m.access = a
		return nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		m.log.Error("cannot read whether the console may be opened at the IP address; it stays closed there", "file", path, "error", err.Error(),
			"open it for a while with", door.OpenCommand)
		m.access = door.Access{Mode: door.ModeOff}
		return nil
	}
	var used bool
	if err := m.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM settings WHERE key = 'seeded')
		OR EXISTS (SELECT 1 FROM users) OR EXISTS (SELECT 1 FROM revisions)`).Scan(&used); err != nil {
		return err
	}
	m.access = door.Access{Mode: door.ModeSetup}
	if used {
		m.access.Mode = door.ModeOff
	}
	if err := door.WriteAccess(path, m.access); err != nil {
		if used { // the next start comes to the same answer
			m.log.Warn("cannot save that the console stays closed at the IP address", "error", err.Error())
			return nil
		}
		return fmt.Errorf("cannot save how the console is reached: %v", err)
	}
	return nil
}

// engineAccess is what the engine must know of the state.
func (m *Manager) engineAccess() control.ConsoleAccess {
	return control.ConsoleAccess{Open: m.access.KeepOpen || m.access.Mode == door.ModeSetup, OffMode: m.access.Mode == door.ModeOff}
}

// windowSettle is how long after the end of a window the open pages are ended: until then the
// engine may still let one connect again.
const windowSettle = 2 * time.Second

// watchWindow returns the task that acts on `wabby console open` (door.OpenWindow). The console may
// miss a window while it is down; the window works without it.
func (m *Manager) watchWindow() func(context.Context) {
	window := door.NewWindowReader(filepath.Join(filepath.Dir(m.opt.ControlSocket), door.WindowName))
	var id string
	var ended time.Time
	return func(ctx context.Context) {
		w, open := window.Current()
		switch {
		case open:
			ended = time.Time{}
			if w.ID != id {
				id = w.ID
				m.limiter.clear() // first: the owner is about to sign in
				m.windowOpened(ctx, w)
			}
		case id == "":
		case ended.IsZero():
			ended = time.Now()
		case time.Since(ended) >= windowSettle:
			// The live updates of a page stay connected for as long as it is open. Pages at an
			// address that still leads here connect again by themselves.
			id = ""
			m.hub.closeAll()
		}
	}
}

// windowOpened records a window and tells the administrators, once, also when the console starts
// again meanwhile.
func (m *Manager) windowOpened(ctx context.Context, w door.Window) {
	var known bool
	m.db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM audit_events WHERE action = 'auth.console' AND object_id = ?)", w.ID).Scan(&known)
	if known {
		return
	}
	until := w.Until.Local().Format("15:04 MST")
	m.auditRaw(ctx, "command line", "", "", "auth.console", "console", w.ID, "", "ok",
		"Console opened at the server's IP address until "+until+", and sign-in locks cleared")
	m.notify(ctx, "warning", "security", "The console was opened at the server's IP address",
		"Somebody used the command \"wabby console open\" on the server. Until "+until+" the console can be opened at the IP address, without encryption, "+
			"and IP rules and bans do not apply there. Signing in is still needed. If this was not you, find out who can use Docker on the server.", "")
}

// accessAfterRestore opens the IP address again for a restored configuration: the console's own
// address in it may lead nowhere on this machine. What the administrator decided for the
// machine stays, and an install that never opened it does not begin now.
func accessAfterRestore(dataDir string) error {
	path := filepath.Join(dataDir, door.AccessName)
	a, err := door.ReadAccess(path)
	if err != nil {
		return nil // none yet, or not readable, which loadAccess reports
	}
	a.ConfirmedHost = ""
	if a.Mode == door.ModeClosed {
		a.Mode = door.ModeSetup
	}
	return door.WriteAccess(path, a)
}

// refuseNumberNames refuses new names whose last part is a number, such as *.168.1.20. Browsers
// read them as an IP address, so such a website could stand in for the console there. A name the
// object already has stays allowed: refusing it would block every other change of it.
func refuseNumberNames(domains []string, oldDoc map[string]any, f *[]fieldError) {
	had := map[string]bool{}
	if l, ok := oldDoc["domains"].([]any); ok {
		for _, d := range l {
			if s, ok := d.(string); ok {
				had[s] = true
			}
		}
	}
	for i, d := range domains {
		if !had[d] && endsInNumber(d) {
			*f = append(*f, fe(fmt.Sprintf("domains[%d]", i), "%s ends in a number, so browsers read it as an IP address. Use a name.", d))
		}
	}
}

func endsInNumber(domain string) bool {
	last := domain[strings.LastIndexByte(domain, '.')+1:]
	digits := "0123456789"
	if hex, ok := strings.CutPrefix(last, "0x"); ok {
		last, digits = hex, digits+"abcdef"
	}
	return strings.Trim(last, digits) == ""
}

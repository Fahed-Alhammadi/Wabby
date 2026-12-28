package manager

import (
	"context"
	"fmt"
	"net/http"
	"net/netip"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/door"
)

// setupRoutes are all a session may use while its owner still has to set up two-factor codes.
// Signing out is public already.
var setupRoutes = map[string]bool{
	"GET /auth/me":           true,
	"POST /auth/totp/setup":  true,
	"POST /auth/totp/enable": true,
}

// twoFactorApplies says whether the rule in the settings (off, admins, everyone) asks this
// person for a second factor.
func twoFactorApplies(rule string, u *User) bool {
	return rule == "everyone" || rule == "admins" && u.Role == roleAdmin
}

// needsTwoFactorSetup says whether a session is limited to setting up two-factor codes: the
// person signed in with nothing but a password. A passkey is checked on the device, and single
// sign-on is the business of the identity provider.
func needsTwoFactorSetup(rule string, s *session, u *User) bool {
	return twoFactorApplies(rule, u) && !u.TOTPEnabled && (s.Method == "password" || s.Method == "")
}

// signInMemoryDays is how long an address counts as known after its last sign-in.
const signInMemoryDays = 90

// signInNetwork is what counts as one address: an IPv4 address, or the /64 of an IPv6 address,
// in which a device changes its own address all the time. Empty for anything else.
// Behind a NAT64 translator everybody with IPv4 shares one /64, so there the IPv4 address counts.
func signInNetwork(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return ""
	}
	a = door.Plain(a)
	if a.Is4() {
		return a.String()
	}
	p, _ := a.Prefix(64)
	return p.Addr().String()
}

// knownSignIn says whether the account signed in from this address in the last 90 days.
func (m *Manager) knownSignIn(ctx context.Context, userID, ip string) bool {
	rows, err := m.db.QueryContext(ctx, "SELECT address FROM sign_in_addresses WHERE user_id = ? AND last_seen > ?", userID,
		time.Now().AddDate(0, 0, -signInMemoryDays).UTC().Format(time.RFC3339Nano))
	if err != nil {
		return false
	}
	defer rows.Close()
	want := signInNetwork(ip)
	for rows.Next() {
		var a string
		// Addresses taken over from the audit log are whole IPv6 addresses.
		if rows.Scan(&a) == nil && signInNetwork(a) == want {
			return true
		}
	}
	return false
}

// loginDone records a complete sign-in, however it was made, and reports one from an address
// the account has not used lately. The first sign-in ever is not reported.
func (m *Manager) loginDone(ctx context.Context, r *http.Request, s *session, u *User, ip, how string) {
	if address := signInNetwork(ip); address != "" {
		if u.LastLoginAt != "" && m.settings(ctx).Alerts.NewSignIn && !m.knownSignIn(ctx, u.ID, ip) {
			m.notify(ctx, "warning", "security", "New sign-in to the console as "+truncate(u.Username, 64),
				fmt.Sprintf("From %s, with %s, in %s. If this was not you, change the password and end the other sessions on the Account page.",
					ip, how, truncate(r.UserAgent(), 200)), "")
		}
		m.db.ExecContext(ctx, `INSERT INTO sign_in_addresses (user_id, address, last_seen) VALUES (?, ?, ?)
			ON CONFLICT (user_id, address) DO UPDATE SET last_seen = excluded.last_seen`, u.ID, address, now())
	}
	m.db.ExecContext(ctx, "UPDATE users SET last_login_at = ? WHERE id = ?", now(), u.ID)
	m.auditRaw(ctx, u.Username, u.ID, ip, "auth.login", "user", u.ID, u.Username, "ok", "Signed in ("+how+")")
	m.consoleReached(ctx, r, s, u, ip)
}

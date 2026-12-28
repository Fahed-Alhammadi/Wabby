package manager

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/config"
	"github.com/fahed-alhammadi/wabby/internal/door"
)

// Who can open this console: everyone, or only trusted networks. The list belongs to this machine
// and the network it stands in, so it is in door.Access and in no backup.

// maxNetworks is how many trusted networks there can be.
const maxNetworks = 100

// setNetworks takes over the trusted networks for the check. nil lets everyone in, an empty list
// nobody. The caller holds accessMu, or nothing listens yet.
func (m *Manager) setNetworks(nets []netip.Prefix) {
	if nets == nil {
		m.networks.Store(nil)
		return
	}
	m.networks.Store(&nets)
}

// parseNetworks reads the list as it is stored. An empty one means everyone.
func parseNetworks(list []string) (nets []netip.Prefix, err error) {
	for _, s := range list {
		p, err := config.ParseCIDR(s)
		if err != nil {
			return nil, err
		}
		nets = append(nets, p)
	}
	return nets, nil
}

// keptOut says why the console may not be opened from an address, or nothing when it may. While
// `wabby console open` holds, everybody may: a wrong list is one of the things it is for.
func (m *Manager) keptOut(ip string) string {
	nets := m.networks.Load()
	if nets == nil {
		return ""
	}
	if _, open := m.window.Current(); open {
		return ""
	}
	why := "This console can only be opened from trusted networks. "
	a := visitorAddr(ip)
	switch {
	case len(*nets) == 0:
		why = "Wabby cannot read who may open this console, so nobody can. "
	case hidesVisitors(a):
		why += fmt.Sprintf("Your address cannot be checked: Wabby sees %s, which is this server or its gateway. ", ip)
	case slices.ContainsFunc(*nets, func(p netip.Prefix) bool { return p.Contains(a) }):
		return ""
	default:
		why += fmt.Sprintf("Your address, %s, is in none of them. ", ip)
	}
	return why + "This command on the server lets everyone reach the sign-in page for 30 minutes: " + door.OpenCommand
}

// openToEveryone says whether a request is for something that no list of networks may stop: the
// health check, and the webhook that a Git service calls from the internet, which has a signature.
// The router itself is asked, so this holds for nothing but what then answers.
func (m *Manager) openToEveryone(r *http.Request) bool {
	_, pattern := m.mux.Handler(r)
	return pattern == "GET /api/healthz" || pattern == "POST /api/v1/hooks/deploy/{id}"
}

// visitorAddr reads an address from clientIP. It is not valid when the address is not known.
func visitorAddr(ip string) netip.Addr {
	a, _ := netip.ParseAddr(ip)
	return a.Unmap().WithZone("")
}

// hidesVisitors says whether an address stands for others: this machine itself, or its gateway.
// Docker often shows the gateway of its network instead of the visitor, and some routers put
// their own address in. Everybody would then look the same, so such an address is never trusted.
// It is a sign and not a proof: there are ways to hide visitors that cannot be seen here.
func hidesVisitors(a netip.Addr) bool {
	return !a.IsValid() || a.IsUnspecified() || isOwnIP(net.IP(a.AsSlice())) || slices.Contains(gateways(), a)
}

// procNet is where Linux lists its routes; changed only by a test.
var procNet = "/proc/net"

// gateways returns the default gateways of this machine, or of the container. They are read each
// time, because they change with the networks of a container. Empty where there is no /proc.
func gateways() (out []netip.Addr) {
	// Columns: interface, destination, gateway, flags, ..., mask (the eighth). The numbers are in
	// the byte order of the machine.
	for _, f := range routeLines("route", 8) {
		b, err := hex.DecodeString(f[2])
		if err == nil && len(b) == 4 && f[1] == "00000000" && f[7] == "00000000" {
			var a [4]byte
			binary.NativeEndian.PutUint32(a[:], binary.BigEndian.Uint32(b))
			out = append(out, netip.AddrFrom4(a))
		}
	}
	// Columns: destination, its prefix length, source, its prefix length, next hop.
	for _, f := range routeLines("ipv6_route", 5) {
		b, err := hex.DecodeString(f[4])
		if err == nil && len(b) == 16 && f[1] == "00" && strings.Trim(f[0], "0") == "" {
			out = append(out, netip.AddrFrom16([16]byte(b)))
		}
	}
	// A route without a gateway has zeros there.
	return slices.DeleteFunc(out, netip.Addr.IsUnspecified)
}

func routeLines(file string, columns int) (out [][]string) {
	b, _ := os.ReadFile(filepath.Join(procNet, file))
	for line := range strings.Lines(string(b)) {
		if f := strings.Fields(line); len(f) >= columns {
			out = append(out, f)
		}
	}
	return out
}

// addressProblem says why the address of the caller proves nothing about where they are, so that no
// list can be saved from there. Empty when it can be used.
func (c *ctx) addressProblem() string {
	a := visitorAddr(c.ip)
	if !a.IsValid() {
		return "Wabby cannot see your address, so it cannot check that the list lets you in."
	}
	if hidesVisitors(a) {
		return fmt.Sprintf("Wabby sees %s instead of your own address. That is this server or its gateway, so Docker, the router or a tunnel hides who opens the console, and a list would protect nothing.", a)
	}
	proxies := c.m.trusted
	if viaEngine(c.r) {
		d, err := c.m.runningDump(c.r.Context())
		if err != nil {
			return "Wabby cannot read which proxies it trusts. Try again."
		}
		list := slices.Clone(d.Engine.TrustedProxies)
		for _, g := range d.Engine.Proxies {
			list = append(list, g.Ranges...)
		}
		proxies, _ = parseNetworks(list) // checked when they were saved
	}
	// Only a proxy that is named by its own address: people can be in a wider range.
	if slices.Contains(proxies, netip.PrefixFrom(a, a.BitLen())) {
		return fmt.Sprintf("Wabby sees %s, the proxy in front of it, instead of your own address. Set the proxy up to pass the address of visitors on.", a)
	}
	return ""
}

// checkNetworks reads a list that somebody wants to save. A list that would shut out the person who
// saves it is refused.
func (c *ctx) checkNetworks(in []string) (list []string, _ *apiError) {
	if len(in) == 0 {
		return nil, nil
	}
	if len(in) > maxNetworks {
		return nil, errInvalid([]fieldError{{"networks", fmt.Sprintf("Use at most %d networks.", maxNetworks)}}, "The list is too long.")
	}
	var nets []netip.Prefix
	var f []fieldError
	for i, s := range in {
		p, err := config.ParseCIDR(s)
		switch {
		case err != nil:
			f = append(f, fe(fmt.Sprintf("networks[%d]", i), "Enter an IP address or a network such as 192.168.1.0/24."))
		case p.Bits() == 0:
			f = append(f, fe(fmt.Sprintf("networks[%d]", i), "%s is every address. Let everyone open the console instead.", p))
		case !slices.Contains(nets, p):
			nets = append(nets, p)
			if p.IsSingleIP() {
				list = append(list, p.Addr().String())
			} else {
				list = append(list, p.String())
			}
		}
	}
	if len(f) > 0 {
		return nil, errInvalid(f, "Check the trusted networks.")
	}
	if why := c.addressProblem(); why != "" {
		return nil, errInvalid([]fieldError{{"networks", why}}, "Trusted networks cannot be set from here.")
	}
	if a := visitorAddr(c.ip); !slices.ContainsFunc(nets, func(p netip.Prefix) bool { return p.Contains(a) }) {
		return nil, errInvalid([]fieldError{{"networks", fmt.Sprintf("Add your own address, %s, or its network. Without it you would lock yourself out.", a)}},
			"Your own address is not in the list.")
	}
	return list, nil
}

// secondFactorProblem says why the person who asks may not turn the rule for two-factor sign-in on:
// it would limit their own next sign-in, or this session, to setting up codes.
func (c *ctx) secondFactorProblem(rule, old string) *apiError {
	if rule == old || rule == "off" || c.user.passwordHash == "" || c.user.TOTPEnabled || c.sess != nil && c.sess.Method == "passkey" {
		return nil
	}
	const msg = "Set up two-factor sign-in on your own account first. Signing in with a passkey counts too."
	return errInvalid([]fieldError{{"requireTwoFactor", msg}}, msg)
}

// accessInput is a change of how the console can be opened. What is left out stays as it is.
type accessInput struct {
	KeepOpen         *bool     `json:"keepOpen"`
	Networks         *[]string `json:"networks"` // empty: everyone
	RequireTwoFactor *string   `json:"requireTwoFactor"`
}

// changeAccess checks everything first, so that a refused change changes nothing.
func (c *ctx) changeAccess(in accessInput) error {
	m, rctx := c.m, c.r.Context()
	if in.KeepOpen == nil && in.Networks == nil && in.RequireTwoFactor == nil {
		return errInvalid(nil, "Nothing to change was sent.")
	}
	st := m.settings(rctx)
	if rule := in.RequireTwoFactor; rule != nil {
		if *rule != "off" && *rule != "admins" && *rule != "everyone" {
			return errInvalid([]fieldError{{"requireTwoFactor", "Choose off, admins or everyone."}}, "Check the rule for two-factor sign-in.")
		}
		if ae := c.secondFactorProblem(*rule, st.RequireTwoFactor); ae != nil {
			return ae
		}
	}
	if in.KeepOpen != nil || in.Networks != nil {
		if ae := c.saveAccess(in); ae != nil {
			return ae
		}
	}
	if in.RequireTwoFactor != nil && *in.RequireTwoFactor != st.RequireTwoFactor {
		st.RequireTwoFactor = *in.RequireTwoFactor
		if err := m.saveSetting(rctx, m.db, "console", st); err != nil {
			return err
		}
		c.audit("settings.update", "settings", "console", "Console settings", "Two-factor sign-in required for: "+st.RequireTwoFactor)
	}
	return nil
}

func (c *ctx) saveAccess(in accessInput) *apiError {
	m := c.m
	var list []string
	if in.Networks != nil {
		var ae *apiError
		if list, ae = c.checkNetworks(*in.Networks); ae != nil {
			return ae
		}
	}
	m.accessMu.Lock()
	defer m.accessMu.Unlock()
	if m.accessDamaged {
		return errConflict("The file %s in the data folder of the console cannot be read. Delete it and start Wabby again.", door.AccessName)
	}
	a := m.access
	var said []string
	if in.KeepOpen != nil && *in.KeepOpen != a.KeepOpen {
		a.KeepOpen = *in.KeepOpen
		if a.KeepOpen {
			said = append(said, "The console stays open at the server's IP address")
		} else {
			said = append(said, "The IP address no longer stays open for the console")
		}
	}
	limited := false
	if in.Networks != nil && !slices.Equal(list, a.Networks) {
		a.Networks = list
		if limited = len(list) > 0; limited {
			said = append(said, "Only these networks can open the console: "+strings.Join(list, ", "))
		} else {
			said = append(said, "Everyone who can reach the console can open it")
		}
	}
	if len(said) == 0 {
		return nil
	}
	if err := m.setAccess(a); err != nil {
		m.log.Error("cannot save how the console is opened", "error", err.Error())
		return &apiError{Status: 500, Code: "internal", Message: "The change could not be saved."}
	}
	if limited {
		// Live updates that somebody outside the list has open end. The others connect again.
		m.hub.closeAll()
	}
	for _, s := range said {
		c.audit("auth.console", "console", "", "", s)
	}
	return nil
}

// accessState is what the console shows of it.
func (c *ctx) accessState() map[string]any {
	m := c.m
	m.accessMu.Lock()
	a, damaged := m.access, m.accessDamaged
	m.accessMu.Unlock()
	return map[string]any{"mode": a.Mode, "open": a.KeepOpen || a.Mode == door.ModeSetup, "keepOpen": a.KeepOpen,
		"confirmedHost": a.ConfirmedHost, "damaged": damaged, "networks": append([]string{}, a.Networks...),
		"yourAddress": c.ip, "addressProblem": c.addressProblem(), "requireTwoFactor": m.settings(c.r.Context()).RequireTwoFactor}
}

// ---- browsers that signed in before ----

const browserCookie = "wabby_browser"

// rememberBrowser marks a browser in which somebody signed in, for 90 days. Its tries for that
// account then have a counter of their own (knownBrowser), so strangers with wrong passwords cannot
// lock the owner out. It gives no more tries than any address has, and it opens nothing by itself.
func (m *Manager) rememberBrowser(w http.ResponseWriter, r *http.Request, u *User) {
	id, known := m.knownBrowser(r.Context(), r)
	if known == nil || known.ID != u.ID { // the same browser keeps its counter
		id = "browser:" + randomToken(16)
	}
	until := time.Now().AddDate(0, 0, signInMemoryDays)
	value := m.seal(strings.Join([]string{"browser", id, u.ID, signInSecrets(u), until.UTC().Format(time.RFC3339)}, "|"))
	http.SetCookie(w, &http.Cookie{Name: browserCookie, Value: value, Path: "/api/v1/auth", HttpOnly: true, Secure: m.isHTTPS(r),
		SameSite: http.SameSiteStrictMode, Expires: until})
}

// knownBrowser returns the name of the browser's own counter and the account it signed in to, or
// no account.
func (m *Manager) knownBrowser(ctx context.Context, r *http.Request) (id string, u *User) {
	ck, err := r.Cookie(browserCookie)
	if err != nil || len(ck.Value) > 1000 {
		return "", nil
	}
	plain, err := m.unseal(ck.Value)
	p := strings.Split(plain, "|")
	if err != nil || len(p) != 5 || p[0] != "browser" || time.Now().After(parseTime(p[4])) {
		return "", nil
	}
	u, err = m.userByID(ctx, p[2])
	if err != nil || u.Disabled || p[3] != signInSecrets(u) {
		return "", nil
	}
	return p[1], u
}

// signInSecrets changes with the password and the two-factor codes. Whoever collected browsers with
// an old password must not have more tries at the new one.
func signInSecrets(u *User) string {
	codes := ""
	if u.TOTPEnabled {
		codes = u.totpSecret
	}
	return sha256hex(u.passwordHash + "|" + codes)
}

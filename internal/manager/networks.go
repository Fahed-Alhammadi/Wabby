package manager

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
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

// openers is who may open the console: people in nets, and proxies may say who that is.
type openers struct {
	nets    []netip.Prefix // empty: nobody
	proxies proxySets
}

// setNetworks takes over the trusted networks for the check. nil lets everyone in, an empty list
// nobody. The caller holds accessMu, or nothing listens yet.
func (m *Manager) setNetworks(nets []netip.Prefix, proxies proxySets) {
	if nets == nil {
		m.openers.Store(nil)
		return
	}
	m.openers.Store(&openers{nets, proxies})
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
	o := m.openers.Load()
	if o == nil {
		return ""
	}
	if _, open := m.window.Current(); open {
		return ""
	}
	why := "This console can only be opened from trusted networks. "
	a := visitorAddr(ip)
	switch {
	case len(o.nets) == 0:
		why = "Wabby cannot read who may open this console, so nobody can. "
	case !a.IsValid():
		why += notPassedOn + " "
	case hidesVisitors(a):
		why += fmt.Sprintf("Your address cannot be checked: Wabby sees %s, which is this server or its gateway. ", ip)
	case slices.ContainsFunc(o.nets, func(p netip.Prefix) bool { return p.Contains(a) }):
		return ""
	default:
		why += fmt.Sprintf("Your address, %s, is in none of them. ", ip)
	}
	return why + "This command on the server lets everyone reach the sign-in page for 30 minutes: " + door.OpenCommand
}

// refuses is keptOut for a request. A proxy that is not entered as trusted hides who the visitor is: its
// address may be in the list, and everybody who comes through it would get in.
func (m *Manager) refuses(r *http.Request) string {
	why := m.keptOut(m.consoleIP(r))
	o := m.openers.Load()
	if why != "" || o == nil {
		return why
	}
	if _, open := m.window.Current(); open {
		return ""
	}
	from, proxies := m.sender(r, o.proxies)
	if p := proxies.unentered(from); p.IsValid() {
		return "This console can only be opened from trusted networks. " + unenteredProxy(r, p) + " This command on the server lets everyone reach the sign-in page for 30 minutes: " + door.OpenCommand
	}
	return ""
}

func unenteredProxy(r *http.Request, p netip.Addr) string {
	where := "under Engine and network, publish"
	if !viaEngine(r) {
		where = "as WABBY_TRUSTED_PROXIES in the .env file, start Wabby again"
	}
	return fmt.Sprintf("Your request came through a proxy at %s that is not entered as a trusted proxy, so everybody who comes through it looks the same. Enter it %s, then set the trusted networks.", p, where)
}

const notPassedOn = "Wabby cannot see your address: the proxy in front of it does not pass it on in the header that is set for it."

// openToEveryone says whether a request is for something that no list of networks may stop: the
// health check, and the webhook that a Git service calls from the internet, which has a signature.
// The router itself is asked, so this holds for nothing but what then answers. It reads a path such as
// /x/../api/healthz more kindly than handler does, so the path must also be written that way.
func (m *Manager) openToEveryone(r *http.Request) bool {
	switch _, pattern := m.mux.Handler(r); pattern {
	case "GET /api/healthz":
		return r.URL.Path == "/api/healthz"
	case "POST /api/v1/hooks/deploy/{id}":
		return strings.HasPrefix(r.URL.Path, "/api/v1/hooks/deploy/")
	}
	return false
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

// ---- proxies that may say who a visitor is ----

// While there is a list of trusted networks, not every proxy of the running configuration may say
// where a visitor is. An operator can change those, also through an IP list, and with everybody as a
// trusted proxy everybody could write an address of the list into a header. So the proxies that
// count are saved with the list, and only an administrator can approve others.

// proxySet is door.ProxyRanges, ready to use.
type proxySet struct {
	header string
	ranges []netip.Prefix
}

// proxySets are looked through from the first to the last, as the engine does it.
type proxySets []proxySet

// maxProxyRanges is how many ranges of proxies can be approved. CDNs have some dozens.
const maxProxyRanges = 1000

// maxProxyWidth is how much they can cover together, in ranges of the size that one may have at most.
const maxProxyWidth = 8

func parseProxies(list []door.ProxyRanges) (out proxySets, err error) {
	for _, p := range list {
		ranges, err := parseNetworks(p.Ranges)
		if err != nil {
			return nil, err
		}
		out = append(out, proxySet{p.Header, ranges})
	}
	return out, nil
}

func (ps proxySets) trusts(a netip.Addr) bool {
	return slices.ContainsFunc(ps, func(p proxySet) bool { return inRanges(a, p.ranges) })
}

func inRanges(a netip.Addr, ranges []netip.Prefix) bool {
	return slices.ContainsFunc(ranges, func(p netip.Prefix) bool { return p.Contains(a) })
}

// localNets are private, shared, loopback and link-local addresses.
var localNets = []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("172.16.0.0/12"), netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("::1/128"), netip.MustParsePrefix("fc00::/7"), netip.MustParsePrefix("fe80::/10")}

// localRange says whether a range of proxies has more than one address and some of them are local. Such
// a range also has machines that are no proxy, and the gateways of Docker's networks, also of those that
// Wabby is not in: a proxy in another network sees strangers arrive from there.
//
// The networks of this machine count too, also with public addresses, as Docker has them over IPv6.
func localRange(p netip.Prefix) bool {
	return !p.IsSingleIP() && (slices.ContainsFunc(localNets, p.Overlaps) || slices.ContainsFunc(ownNets(), p.Overlaps))
}

// ownNets are the networks of this machine, or of the container; changed only by a test.
var ownNets = func() (out []netip.Prefix) {
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if p, err := netip.ParsePrefix(a.String()); err == nil {
			out = append(out, p.Masked())
		}
	}
	return out
}

// speaksFor says whether a peer may say who the visitor is. A local address, or one that stands for others,
// may only when it is entered by itself (see localRange).
func (ps proxySets) speaksFor(peer netip.Addr) bool {
	return ps.trusts(peer) && (ps.names(peer) || !hidesVisitors(peer) && !ps.maybeProxy(peer))
}

// maybeProxy says whether a local address is only inside a wider range of proxies. It may be a proxy or
// somebody else, and nothing shows which.
func (ps proxySets) maybeProxy(a netip.Addr) bool {
	return ps.trusts(a) && !ps.names(a) && (inRanges(a, localNets) || inRanges(a, ownNets()))
}

// unentered returns the proxy that hides the visitor because it is not one of these, if there is one:
// the peer, or the last one that a trusted proxy names. Browsers do not send the headers that show it.
func (ps proxySets) unentered(s door.Sender) netip.Addr {
	if !ps.trusts(s.Peer) {
		if s.Proxied {
			return s.Peer
		}
		return netip.Addr{}
	}
	at, known := ps.visitor(s)
	if !known {
		return netip.Addr{}
	}
	i := slices.Index(s.For, at)
	if i >= 0 && (i+1 < len(s.For) || s.Cut) {
		return at
	}
	// The address may come from a header of its own. X-Forwarded-For then has to fit: proxies and at
	// the end the visitor. When somebody else is in it, the visitor is only another proxy.
	between := s.For
	if i >= 0 {
		between = between[:i]
	}
	for _, a := range between {
		if !ps.trusts(a) {
			if i < 0 {
				return at
			}
			return a
		}
	}
	if i < 0 && s.Cut {
		return at
	}
	return netip.Addr{}
}

// names says whether an address is entered by itself and not only inside a wider range.
func (ps proxySets) names(a netip.Addr) bool {
	return slices.ContainsFunc(ps, func(p proxySet) bool { return slices.Contains(p.ranges, netip.PrefixFrom(a, a.BitLen())) })
}

// visitor works the address of the visitor out like the engine (clientAddr there), but believes only
// these proxies. known is false when a proxy did not say it in the way it should: the address is then
// the last one that could be read, and never proves where somebody is.
func (ps proxySets) visitor(s door.Sender) (at netip.Addr, known bool) {
	at = s.Peer
	if !ps.speaksFor(at) {
		return at, at.IsValid() && !ps.maybeProxy(at)
	}
	i := slices.IndexFunc(ps, func(p proxySet) bool { return inRanges(at, p.ranges) })
	if h := http.CanonicalHeaderKey(ps[i].header); h != "" && h != "X-Forwarded-For" {
		// Without it X-Forwarded-For says nothing: this proxy may pass on what the visitor wrote there.
		if a, ok := s.Own[h]; ok {
			return a, !ps.names(a)
		}
		return at, false
	}
	for _, at = range s.For {
		if !ps.speaksFor(at) {
			return at, !ps.maybeProxy(at)
		}
	}
	// All of them are proxies, or people in a wider range of proxies.
	return at, len(s.For) > 0 && !s.Cut && !ps.names(at)
}

// unknownIP stands for an address that Wabby cannot tell, as in clientIP.
const unknownIP = "unknown"

// consoleIP is clientIP for the console itself. Without a list of networks it is the same.
func (m *Manager) consoleIP(r *http.Request) string {
	o := m.openers.Load()
	if o == nil {
		return m.clientIP(r)
	}
	return m.addressBy(r, o.proxies)
}

// addressBy works out where a request comes from when only these proxies are believed. On the
// console's own port it is those that the owner of the server set in the environment.
func (m *Manager) addressBy(r *http.Request, proxies proxySets) string {
	from, proxies := m.sender(r, proxies)
	if a, known := proxies.visitor(from); known {
		return a.String()
	}
	return unknownIP
}

func (m *Manager) sender(r *http.Request, proxies proxySets) (door.Sender, proxySets) {
	if viaEngine(r) {
		return door.Sent(r), proxies
	}
	ap, _ := netip.ParseAddrPort(r.RemoteAddr)
	return door.ReadSender(ap.Addr().Unmap(), r.Header), m.ownPortProxies()
}

func (m *Manager) ownPortProxies() proxySets { return proxySets{{ranges: m.trusted}} }

// proxiesOf lists the proxies that a configuration trusts, with what is in their IP lists now. The
// problem says why they cannot be approved.
func (m *Manager) proxiesOf(ctx context.Context, d *Dump) (out []door.ProxyRanges, problem string, err error) {
	total, wide4, wide6 := 0, 0., 0.
	var local netip.Prefix
	add := func(header string, ranges []netip.Prefix) {
		set := door.ProxyRanges{Header: http.CanonicalHeaderKey(header)}
		for _, p := range ranges {
			if tooWide(p) {
				problem = fmt.Sprintf("The trusted proxies have the range %s. Then nearly everybody could say that they are in one of the networks. Enter only the addresses of your proxies under Engine and network, and publish.", p)
			}
			if localRange(p) {
				local = p
			}
			if p.Addr().Is4() {
				wide4 += math.Pow(2, float64(config.MinListBits4-p.Bits()))
			} else if !p.Addr().IsPrivate() && !p.Addr().IsLinkLocalUnicast() {
				wide6 += math.Pow(2, float64(config.MinListBits6-p.Bits()))
			}
			set.Ranges = append(set.Ranges, p.String())
		}
		slices.Sort(set.Ranges)
		if set.Ranges = slices.Compact(set.Ranges); len(set.Ranges) > 0 {
			out = append(out, set)
			total += len(set.Ranges)
		}
	}
	for _, g := range d.Engine.Proxies {
		ranges, err := parseNetworks(g.Ranges)
		if err != nil {
			return nil, "", err
		}
		for _, id := range g.Lists {
			var text string
			if err := m.db.QueryRowContext(ctx, "SELECT entries FROM ip_lists WHERE id = ?", id).Scan(&text); err != nil && !errors.Is(err, sql.ErrNoRows) {
				return nil, "", err
			}
			ranges = append(ranges, config.ParseIPList([]byte(text)).Prefixes...)
		}
		add(g.Header, ranges)
	}
	ranges, err := parseNetworks(d.Engine.TrustedProxies)
	if err != nil {
		return nil, "", err
	}
	add(d.Engine.ClientIPHeader, ranges)
	if problem == "" && max(wide4, wide6) > maxProxyWidth {
		problem = "The trusted proxies have so many addresses that nearly everybody could say that they are in one of the networks. Enter only the addresses of your proxies under Engine and network, and publish."
	}
	if problem == "" && local.IsValid() {
		problem = fmt.Sprintf("The trusted proxies have the range %s. Such a range in a local network also has other machines and the gateways of Docker, and strangers could say that they are in one of the networks. Enter each proxy by its single address under Engine and network, and publish.", local)
	}
	if problem == "" && total > maxProxyRanges {
		problem = fmt.Sprintf("The trusted proxies have %d ranges, and at most %d can be used together with trusted networks. Use a shorter IP list.", total, maxProxyRanges)
	}
	return out, problem, nil
}

// tooWide says whether a range has so many addresses that it names nobody. Private networks may be
// larger over IPv6.
func tooWide(p netip.Prefix) bool {
	switch a := p.Addr(); {
	case a.Is4():
		return p.Bits() < config.MinListBits4
	case a.IsPrivate():
		return p.Bits() < 7
	case a.IsLinkLocalUnicast():
		return p.Bits() < 10
	}
	return p.Bits() < config.MinListBits6
}

func sameProxies(a, b []door.ProxyRanges) bool {
	return slices.EqualFunc(a, b, func(a, b door.ProxyRanges) bool { return a.Header == b.Header && slices.Equal(a.Ranges, b.Ranges) })
}

// proxiesDiffer says whether a configuration trusts other proxies than the approved ones.
func (m *Manager) proxiesDiffer(ctx context.Context, d *Dump, approved []door.ProxyRanges) bool {
	have, _, err := m.proxiesOf(ctx, d)
	return err == nil && !sameProxies(have, approved)
}

// reviewProxies tells the administrators once when the running configuration trusts other proxies than
// those that were approved. Only syncEngine calls it.
func (m *Manager) reviewProxies(ctx context.Context) {
	m.accessMu.Lock()
	a := m.access
	m.accessMu.Unlock()
	key := ""
	if len(a.Networks) > 0 {
		if d, err := m.runningDump(ctx); err != nil {
			return
		} else if have, _, err := m.proxiesOf(ctx, d); err != nil {
			return
		} else if !sameProxies(have, a.Proxies) {
			key = "console-proxies-" + proxiesID(have)
		}
	}
	if key != "" && key != m.proxiesTold {
		m.notify(ctx, "warning", "security", "The trusted proxies changed, and the console waits for your approval",
			"Only trusted networks can open the console. Which proxies may say where a visitor is still goes by the ones that were approved with that list. "+
				"If the change is right, approve it under Settings, Secure address. Until then the console refuses visitors who come through a new proxy.", key)
	}
	m.proxiesTold = key
}

// ---- saving ----

// addressProblem says why an address proves nothing about where somebody is, so that no list can be
// saved from there. Empty when it can be used. proxies are those that were believed for it.
func (c *ctx) addressProblem(ip string, proxies proxySets) string {
	a := visitorAddr(ip)
	if !a.IsValid() {
		if from, ps := c.m.sender(c.r, proxies); ps.maybeProxy(from.Peer) {
			return fmt.Sprintf("Your request came from %s, which is only inside a range of trusted proxies, so Wabby cannot tell a proxy there from anybody else. If it is your own proxy, enter exactly this address as a trusted proxy. A range is not enough.", from.Peer)
		}
		return notPassedOn + " Without a header of its own that is X-Forwarded-For. If there is no proxy, your address is in a range of trusted proxies: enter only the address of each proxy."
	}
	if !viaEngine(c.r) {
		proxies = c.m.ownPortProxies()
	}
	if hidesVisitors(a) {
		msg := fmt.Sprintf("Wabby sees %s instead of your own address. That is this server or its gateway, so Docker, the router or a tunnel hides who opens the console, and a list would protect nothing.", a)
		if proxies.trusts(a) && !proxies.names(a) {
			msg += " If that is your own proxy, enter exactly this address as a trusted proxy. A range is not enough."
		}
		return msg
	}
	from, proxies := c.m.sender(c.r, proxies)
	if p := proxies.unentered(from); p.IsValid() {
		return unenteredProxy(c.r, p)
	}
	return ""
}

// readNetworks checks a list that somebody typed.
func readNetworks(in []string) (list []string, _ *apiError) {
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
	return list, nil
}

// checkOpeners makes sure that whoever saves a list of networks is not shut out by it, with the
// proxies that will count then.
func (c *ctx) checkOpeners(list []string, approved []door.ProxyRanges) *apiError {
	nets, err := parseNetworks(list)
	proxies, err2 := parseProxies(approved)
	if err != nil || err2 != nil {
		return errInvalid(nil, "The trusted networks cannot be read.")
	}
	ip := c.m.addressBy(c.r, proxies)
	if why := c.addressProblem(ip, proxies); why != "" {
		return errInvalid([]fieldError{{"networks", why}}, "Trusted networks cannot be set from here.")
	}
	if a := visitorAddr(ip); !inRanges(a, nets) {
		return errInvalid([]fieldError{{"networks", fmt.Sprintf("Add your own address, %s, or its network. Without it you would lock yourself out.", a)}},
			"Your own address is not in the list.")
	}
	return nil
}

// approveProxies returns the proxies of the running configuration, to be saved with the list.
func (c *ctx) approveProxies(sure bool) ([]door.ProxyRanges, *apiError) {
	m := c.m
	d, err := m.runningDump(c.r.Context())
	var now []door.ProxyRanges
	var problem string
	if err == nil {
		now, problem, err = m.proxiesOf(c.r.Context(), d)
	}
	if err != nil {
		return nil, &apiError{Status: 500, Code: "internal", Message: "Wabby cannot read which proxies it trusts. Try again."}
	}
	if problem != "" {
		problem += c.cameThrough(now)
		return nil, errInvalid([]fieldError{{"networks", problem}}, "Trusted networks cannot be used with these proxies.")
	}
	if sure {
		return now, nil
	}
	// The other proxies are safe: somebody else cannot arrive from their address.
	sets, _ := parseProxies(now)
	for _, p := range append(sets, m.ownPortProxies()...) {
		for _, r := range p.ranges {
			if r.IsSingleIP() && hidesVisitors(r.Addr()) {
				return nil, &apiError{Status: 409, Code: "proxy_on_server", Message: fmt.Sprintf("%s is a trusted proxy, and it is also this server or its gateway. "+
					"Visitors whose address Docker hides arrive from there too. They could say that they are in one of the networks. Go on only if nobody but your own proxy can reach Wabby from there.", r.Addr())}
			}
		}
	}
	return now, nil
}

// cameThrough names the proxy of this request, for somebody who has to enter it.
func (c *ctx) cameThrough(list []door.ProxyRanges) string {
	sets, _ := parseProxies(list)
	if from := door.Sent(c.r); viaEngine(c.r) && sets.trusts(from.Peer) {
		return fmt.Sprintf(" This page came through %s.", from.Peer)
	}
	return ""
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
	// ApproveProxies: the trusted proxies of the running configuration count for the list from now on.
	// ProxyOnServer: go on although one of them is this server or its gateway.
	ApproveProxies string `json:"approveProxies"` // their proxiesId, so that nobody approves others than they saw
	ProxyOnServer  bool   `json:"proxyOnServer"`
}

// changeAccess checks everything first, so that a refused change changes nothing.
func (c *ctx) changeAccess(in accessInput) error {
	m, rctx := c.m, c.r.Context()
	if in.KeepOpen == nil && in.Networks == nil && in.RequireTwoFactor == nil && in.ApproveProxies == "" {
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
	if in.KeepOpen != nil || in.Networks != nil || in.ApproveProxies != "" {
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
	if in.Networks != nil {
		var ae *apiError
		if a.Networks, ae = readNetworks(*in.Networks); ae != nil {
			return ae
		}
	}
	if len(a.Networks) == 0 {
		a.Proxies = nil
	} else if approve := len(m.access.Networks) == 0 || in.ApproveProxies != ""; approve || in.Networks != nil {
		if approve {
			now, ae := c.approveProxies(true)
			if ae != nil {
				return ae
			}
			if in.ApproveProxies != "" && in.ApproveProxies != proxiesID(now) {
				return errConflict("The trusted proxies changed again meanwhile. Look at them once more.")
			}
			a.Proxies = now
		}
		if ae := c.checkOpeners(a.Networks, a.Proxies); ae != nil {
			return ae
		}
		if approve { // last, because it is a question
			if _, ae := c.approveProxies(in.ProxyOnServer); ae != nil {
				return ae
			}
		}
	}
	limited := false
	if !slices.Equal(a.Networks, m.access.Networks) {
		if limited = len(a.Networks) > 0; limited {
			said = append(said, "Only these networks can open the console: "+strings.Join(a.Networks, ", "))
		} else {
			said = append(said, "Everyone who can reach the console can open it")
		}
	}
	if len(a.Networks) > 0 && !sameProxies(a.Proxies, m.access.Proxies) {
		limited = true
		said = append(said, "Proxies that may say where a visitor of the console is: "+cmp.Or(describeProxies(a.Proxies), "none"))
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

func proxiesID(list []door.ProxyRanges) string { return sha256hex(mustJSON(list)) }

func describeProxies(list []door.ProxyRanges) string {
	var out []string
	for _, p := range list {
		s := strings.Join(p.Ranges[:min(len(p.Ranges), 5)], ", ")
		if n := len(p.Ranges) - 5; n > 0 {
			s += fmt.Sprintf(" and %d more", n)
		}
		if p.Header != "" {
			s += " (" + p.Header + ")"
		}
		out = append(out, s)
	}
	return strings.Join(out, "; ")
}

// accessState is what the console shows of it.
func (c *ctx) accessState() map[string]any {
	m := c.m
	m.accessMu.Lock()
	a, damaged := m.access, m.accessDamaged
	m.accessMu.Unlock()
	out := map[string]any{"mode": a.Mode, "open": a.KeepOpen || a.Mode == door.ModeSetup, "keepOpen": a.KeepOpen,
		"confirmedHost": a.Host(), "damaged": damaged, "shut": false, "networks": append([]string{}, a.Networks...),
		"requireTwoFactor": m.settings(c.r.Context()).RequireTwoFactor, "proxies": "", "proxiesId": "", "proxiesChanged": false, "throughProxy": "", "windowUntil": ""}
	if w, open := m.window.Current(); open {
		out["windowUntil"] = w.Until.UTC().Format(time.RFC3339)
	}
	if o := m.openers.Load(); o != nil {
		out["shut"] = len(o.nets) == 0
	}
	// The address as a list would see it: with the approved proxies, or with those that would be now.
	count, problem := a.Proxies, ""
	d, err := m.runningDump(c.r.Context())
	var now []door.ProxyRanges
	if err == nil {
		now, problem, err = m.proxiesOf(c.r.Context(), d)
	}
	if err != nil {
		problem = "Wabby cannot read which proxies it trusts. Try again."
	} else if out["proxies"], out["proxiesId"] = describeProxies(now), proxiesID(now); len(a.Networks) == 0 {
		count = now
	} else {
		out["proxiesChanged"], problem = !sameProxies(now, count), ""
	}
	if problem != "" {
		problem += c.cameThrough(now)
	}
	sets, _ := parseProxies(count) // checked when they were saved
	// Only of this one the page shows that it passes the address of visitors on.
	if from := door.Sent(c.r); viaEngine(c.r) && sets.speaksFor(from.Peer) {
		out["throughProxy"] = from.Peer.String()
	}
	ip := m.addressBy(c.r, sets)
	out["yourAddress"], out["addressProblem"] = ip, cmp.Or(problem, c.addressProblem(ip, sets))
	return out
}

// ---- browsers that signed in before ----

func (m *Manager) browserCookie() string { return door.BrowserCookie(m.instance) }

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
	http.SetCookie(w, &http.Cookie{Name: m.browserCookie(), Value: value, Path: "/api/v1/auth", HttpOnly: true, Secure: m.isHTTPS(r),
		SameSite: http.SameSiteStrictMode, Expires: until})
}

// knownBrowser returns the name of the browser's own counter and the account it signed in to, or
// no account.
func (m *Manager) knownBrowser(ctx context.Context, r *http.Request) (id string, u *User) {
	ck, err := r.Cookie(m.browserCookie())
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

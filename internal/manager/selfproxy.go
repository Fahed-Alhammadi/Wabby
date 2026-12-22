package manager

import (
	"context"
	"net"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/config"
)

// consoleProfileSuffix marks the copy of a security profile made for a website that leads to
// this console.
const consoleProfileSuffix = "-console"

// exemptConsole turns the firewall off for websites that pass requests on to this console.
//
// The console's own forms carry addresses, folder paths and rules, which the firewall reads as
// attacks: with a security profile on such a website nothing could be saved through it, not even
// the change that removes the profile. The console checks its own input, sign-in and origin, so
// the firewall adds little there. Everything else in the profile (rate limits, bots, countries,
// headers, automatic bans) stays.
func (m *Manager) exemptConsole(s *config.Snapshot) {
	_, port, err := net.SplitHostPort(m.Addr())
	if err != nil {
		if _, port, err = net.SplitHostPort(m.opt.Addr); err != nil {
			return
		}
	}
	self := map[string]bool{}
	for _, p := range s.Pools {
		for _, u := range p.Upstreams {
			pu, err := url.Parse(u.URL)
			if err != nil || pu.Scheme != "http" {
				continue
			}
			if pu.Port() == port && isThisMachine(pu.Hostname()) {
				self[p.ID] = true
			}
		}
	}
	for i := range s.Sites {
		site := &s.Sites[i]
		for j := range site.Routes {
			rt := &site.Routes[j]
			leads := rt.Action.Proxy != nil && self[rt.Action.Proxy.PoolID] || rt.Action.Type == config.ActionConsole
			if !leads {
				continue
			}
			copyProfile(s, &site.ProfileID, consoleProfileSuffix, " (console)", withoutFirewall)
			copyProfile(s, &rt.ProfileID, consoleProfileSuffix, " (console)", withoutFirewall)
		}
	}
}

func withoutFirewall(p *config.SecurityProfile) bool {
	if p.WAF.Mode == "off" || p.WAF.Mode == "" {
		return false
	}
	p.WAF.Mode = "off"
	return true
}

// copyProfile puts a changed copy of a security profile in its place. change says whether there
// is anything to change.
func copyProfile(s *config.Snapshot, id *string, suffix, name string, change func(*config.SecurityProfile) bool) {
	if *id == "" || strings.HasSuffix(*id, suffix) {
		return
	}
	i := slices.IndexFunc(s.Profiles, func(p config.SecurityProfile) bool { return p.ID == *id })
	if i < 0 {
		return
	}
	p := s.Profiles[i]
	if !change(&p) {
		return
	}
	p.Base, p.ID, p.Name = p.ID, p.ID+suffix, p.Name+name
	if !slices.ContainsFunc(s.Profiles, func(q config.SecurityProfile) bool { return q.ID == p.ID }) {
		s.Profiles = append(s.Profiles, p)
	}
	*id = p.ID
}

// protectSignInPage takes out of the security profile of the sign-in page what could lead
// visitors elsewhere or weaken the page's own rules: redirects and browser headers. An operator
// can change profiles, and the same profile is used by other websites.
func protectSignInPage(s *config.Snapshot) {
	keep := func(rules []config.CustomRule) []config.CustomRule {
		return slices.DeleteFunc(slices.Clone(rules), func(r config.CustomRule) bool { return r.Action == "redirect" })
	}
	clean := func(p *config.SecurityProfile) bool {
		p.Headers, p.CustomRules = config.HeaderPolicy{}, keep(p.CustomRules)
		p.WAF.Mode = "off" // see exemptConsole
		return true
	}
	for i := range s.Sites {
		site := &s.Sites[i]
		if !slices.ContainsFunc(site.Routes, func(r config.Route) bool { return r.Action.Type == config.ActionSignIn }) {
			continue
		}
		site.CustomRules = keep(site.CustomRules)
		copyProfile(s, &site.ProfileID, "-page", " (sign-in page)", clean)
		for j := range site.Routes {
			copyProfile(s, &site.Routes[j].ProfileID, "-page", " (sign-in page)", clean)
		}
	}
}

// consoleSites names the websites exemptConsole changed.
func consoleSites(s *config.Snapshot) []string {
	var out []string
	for _, site := range s.Sites {
		if strings.HasSuffix(site.ProfileID, consoleProfileSuffix) {
			out = append(out, site.Name)
		}
	}
	return out
}

var selfHosts = struct {
	sync.Mutex
	at  map[string]time.Time
	yes map[string]bool
}{at: map[string]time.Time{}, yes: map[string]bool{}}

// isThisMachine says whether a host name or address in an upstream means the machine (or
// container) the console runs in: loopback, one of its own addresses, its host name, or a name
// that resolves to one of those (the container's name in a Docker network).
func isThisMachine(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "" {
		return false
	}
	if host == "localhost" {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return isOwnIP(ip)
	}
	if hn, err := os.Hostname(); err == nil && strings.EqualFold(hn, host) {
		return true
	}
	selfHosts.Lock()
	defer selfHosts.Unlock()
	if t, ok := selfHosts.at[host]; ok && time.Since(t) < time.Minute {
		return selfHosts.yes[host]
	}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	yes := false
	if addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host); err == nil {
		for _, a := range addrs {
			if isOwnIP(a.IP) {
				yes = true
			}
		}
	}
	selfHosts.at[host], selfHosts.yes[host] = time.Now(), yes
	return yes
}

func isOwnIP(ip net.IP) bool {
	if ip.IsLoopback() {
		return true
	}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.Equal(ip) {
			return true
		}
	}
	return false
}

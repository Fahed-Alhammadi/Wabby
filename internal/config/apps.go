package config

import (
	"net"
	"net/url"
	"strings"
)

// EffectivePolicy is the id of the access policy that counts for a route: its own or the website's.
func EffectivePolicy(s *Site, r *Route) string {
	if r.AccessPolicyID != "" {
		return r.AccessPolicyID
	}
	return s.AccessPolicyID
}

// AppAddresses names the servers a route leads to, in one spelling, to see whether two routes
// lead to the same app. A name and the address it stands for are not recognised as the same.
func AppAddresses(snap *Snapshot, r *Route) []string {
	switch {
	case r.Action.FastCGI != nil:
		return []string{"fastcgi " + strings.ToLower(r.Action.FastCGI.Address)}
	case r.Action.Proxy != nil:
		var out []string
		for i := range snap.Pools {
			if snap.Pools[i].ID != r.Action.Proxy.PoolID {
				continue
			}
			for _, u := range snap.Pools[i].Upstreams {
				pu, err := url.Parse(u.URL)
				if err != nil {
					continue
				}
				port := pu.Port()
				if port == "" {
					port = "80"
					if strings.EqualFold(pu.Scheme, "https") {
						port = "443"
					}
				}
				out = append(out, net.JoinHostPort(strings.TrimSuffix(strings.ToLower(pu.Hostname()), "."), port))
			}
		}
		return out
	}
	return nil
}

package manager

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/idna"
)

// DNS records: the console shows and changes the records of UniFi and of Cloudflare. They are kept there, not
// here: a change acts at once and is no part of a draft. See docs/adr/0015-dns-records.md.

// dnsSettings is how the console reaches the two services. Keys are sealed.
type dnsSettings struct {
	Unifi struct {
		Address string `json:"address"`
		Key     string `json:"key"`
		// Fingerprint of the certificate that was trusted. Empty: it is checked as usual.
		Fingerprint string `json:"fingerprint"`
		SiteID      string `json:"siteId"`
		SiteName    string `json:"siteName"`
		Version     string `json:"version"`
	} `json:"unifi"`
	Cloudflare struct {
		// ProviderID: the token of a DNS provider is used. Else Token.
		ProviderID string `json:"providerId"`
		Token      string `json:"token"`
	} `json:"cloudflare"`
}

func (s *dnsSettings) hasUnifi() bool { return s.Unifi.Address != "" }
func (s *dnsSettings) hasCloudflare() bool {
	return s.Cloudflare.ProviderID != "" || s.Cloudflare.Token != ""
}

const (
	dnsSettingsKey = "dns"
	dnsPendingKey  = "dnsPending"
)

func (m *Manager) dnsSettings(ctx context.Context) (s dnsSettings) {
	m.loadSetting(ctx, m.db, dnsSettingsKey, &s)
	return s
}

func (m *Manager) unifi(s dnsSettings) (*unifiClient, error) {
	if !s.hasUnifi() {
		return nil, &dnsError{409, "not_connected", "UniFi is not connected."}
	}
	key, err := m.unseal(s.Unifi.Key)
	if err != nil {
		return nil, &dnsError{409, "not_connected", "The stored API key of UniFi cannot be read. Enter it again."}
	}
	return newUnifi(s.Unifi.Address, s.Unifi.Fingerprint, key, s.Unifi.SiteID), nil
}

func (m *Manager) cloudflare(ctx context.Context, s dnsSettings) (*cloudflareClient, error) {
	if !s.hasCloudflare() {
		return nil, &dnsError{409, "not_connected", "Cloudflare is not connected."}
	}
	sealed := s.Cloudflare.Token
	if s.Cloudflare.ProviderID != "" {
		p, err := loadRes[DNSProviderRes](m, ctx, kindDNS, s.Cloudflare.ProviderID)
		if err != nil || p.Type != "cloudflare" {
			return nil, &dnsError{409, "not_connected", "The DNS provider with the Cloudflare token is gone. Connect Cloudflare again."}
		}
		sealed = p.Token
	}
	token, err := m.unseal(sealed)
	if err != nil || token == "" {
		return nil, &dnsError{409, "not_connected", "The stored Cloudflare token cannot be read. Enter it again."}
	}
	return newCloudflare(m.cloudflareAPI, token), nil
}

// dnsTypes are the types that can be changed at each place.
var dnsTypes = map[string][]string{
	placeHome:     {"A", "AAAA", "CNAME", "MX", "TXT", "SRV", "FORWARD"},
	placeInternet: {"A", "AAAA", "CNAME", "MX", "TXT", "SRV"},
}

func isAddressType(t string) bool { return t == "A" || t == "AAAA" || t == "CNAME" }

// recordName checks a name. Unlike the name of a website it may have labels with an underscore.
func recordName(s string) (string, bool) {
	s = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(s), "."))
	rest, wild := strings.CutPrefix(s, "*.")
	if a, err := idna.ToASCII(rest); err == nil {
		rest = a
	}
	labels := strings.Split(rest, ".")
	if len(rest) > 250 || len(labels) < 2 {
		return "", false
	}
	for _, l := range labels {
		if l == "" || len(l) > 63 || l[0] == '-' || l[len(l)-1] == '-' {
			return "", false
		}
		for _, c := range []byte(l) {
			if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' && c != '_' {
				return "", false
			}
		}
	}
	if _, err := netip.ParseAddr(rest); err == nil {
		return "", false
	}
	if wild {
		rest = "*." + rest
	}
	return rest, true
}

// cleanRecord checks a record and brings it into the form the service gets.
func cleanRecord(r *DNSRecord) (f []fieldError) {
	if dnsTypes[r.Place] == nil {
		return []fieldError{fe("place", "Choose where the record belongs.")}
	}
	if !slices.Contains(dnsTypes[r.Place], r.Type) {
		return []fieldError{fe("type", "%s has no records of this type that Wabby can change.", placeName(r.Place))}
	}
	name, ok := recordName(r.Name)
	home := r.Place == placeHome
	switch {
	case !ok:
		f = append(f, fe("name", "Enter a full name, such as app.example.com."))
	case r.Type == "SRV" && !srvName(name):
		f = append(f, fe("name", "Start with the service and its protocol, such as _sip._tcp.example.com."))
	case home && r.Type == "CNAME" && strings.HasPrefix(name, "*."):
		f = append(f, fe("name", "UniFi takes no CNAME for all names (*). Use type A."))
	case home && len(name) > 127:
		f = append(f, fe("name", "UniFi takes names of up to 127 characters."))
	}
	r.Name, r.Value, r.Comment = name, strings.TrimSpace(r.Value), strings.TrimSpace(r.Comment)
	addr, err := netip.ParseAddr(r.Value)
	switch r.Type {
	case "A":
		if err != nil || !addr.Is4() {
			f = append(f, fe("value", "Enter an IPv4 address, such as 192.168.1.20."))
		}
	case "AAAA":
		if err != nil || !addr.Is6() || addr.Is4In6() || addr.Zone() != "" {
			f = append(f, fe("value", "Enter an IPv6 address, such as 2001:db8::20."))
		}
	case "FORWARD":
		if err != nil || addr.Zone() != "" {
			f = append(f, fe("value", "Enter the IP address of the DNS server that answers for this domain."))
		}
	case "TXT":
		limit := 4000
		if home {
			limit = 1024
		}
		switch {
		case r.Value == "" || len(r.Value) > limit:
			f = append(f, fe("value", "Enter a text of up to %d characters.", limit))
		case strings.ContainsFunc(r.Value, func(c rune) bool { return c < ' ' || c == 0x7f }):
			f = append(f, fe("value", "The text must be one line."))
		}
	default:
		target, ok := recordName(r.Value)
		switch {
		case !ok || strings.HasPrefix(target, "*."):
			f = append(f, fe("value", "Enter a full name, such as example.com."))
		case r.Type == "CNAME" && target == r.Name:
			f = append(f, fe("value", "A name cannot point to itself."))
		default:
			r.Value = target
		}
	}
	num := func(field string, v *int, used bool, max int) {
		if !used {
			*v = 0
		} else if *v < 0 || *v > max {
			f = append(f, fe(field, "Enter a number from 0 to %d.", max))
		}
	}
	num("priority", &r.Priority, r.Type == "MX" || r.Type == "SRV", 65535)
	num("weight", &r.Weight, r.Type == "SRV", 65535)
	num("port", &r.Port, r.Type == "SRV", 65535)
	r.Proxied = r.Proxied && !home && isAddressType(r.Type)
	switch {
	case home && !isAddressType(r.Type), r.Proxied:
		r.TTL = 0
	case home && (r.TTL < 0 || r.TTL > 86400), !home && r.TTL != 0 && (r.TTL < 60 || r.TTL > 86400):
		f = append(f, fe("ttl", "Choose a time of at most one day."))
	}
	if home {
		r.Comment, r.Zone = "", ""
	} else {
		r.Enabled = true
		if len([]rune(r.Comment)) > 500 || strings.ContainsAny(r.Comment, "\r\n") {
			f = append(f, fe("comment", "Use one line of at most 500 characters."))
		}
	}
	r.Locked = ""
	return f
}

// cleanChange checks a change. What was there before and stays is not refused: the service took it.
func cleanChange(was DNSRecord, next *DNSRecord) []fieldError {
	in := *next
	return slices.DeleteFunc(cleanRecord(next), func(e fieldError) bool {
		switch {
		case e.Field == "name" && in.Name == was.Name:
			next.Name = was.Name
		case e.Field == "value" && in.Value == was.Value:
			next.Value = was.Value
		case e.Field == "ttl" && in.TTL == was.TTL:
			next.TTL = was.TTL
		case e.Field == "comment" && in.Comment == was.Comment:
			next.Comment = was.Comment
		default:
			return false
		}
		return true
	})
}

// srvName says whether a name starts with a service and a protocol.
func srvName(name string) bool {
	p := strings.SplitN(name, ".", 3)
	return len(p) == 3 && len(p[0]) > 1 && len(p[1]) > 1 && p[0][0] == '_' && p[1][0] == '_' && strings.Contains(p[2], ".")
}

// zoneFor finds the domain at Cloudflare that a name belongs to. The longest one counts.
func zoneFor(zones []DNSZone, name string) (best DNSZone) {
	for _, z := range zones {
		if (name == z.Name || strings.HasSuffix(name, "."+z.Name)) && len(z.Name) > len(best.Name) {
			best = z
		}
	}
	return best
}

func invalidRecord(f []fieldError) *apiError { return errInvalid(f, "The record is not complete.") }

var errRecordChanged = &apiError{Status: 409, Code: "changed", Message: "Somebody changed this record in the meantime. Look at it again before you change it."}

// createRecord adds a checked record.
func (m *Manager) createRecord(ctx context.Context, r DNSRecord) (DNSRecord, *apiError) {
	if f := cleanRecord(&r); len(f) > 0 {
		return r, invalidRecord(f)
	}
	s := m.dnsSettings(ctx)
	if r.Place == placeHome {
		c, err := m.unifi(s)
		if err != nil {
			return r, dnsAPIError(err)
		}
		defer c.close()
		made, err := c.create(ctx, r)
		if err != nil {
			return r, sent(err)
		}
		return made, nil
	}
	c, err := m.cloudflare(ctx, s)
	if err != nil {
		return r, dnsAPIError(err)
	}
	defer c.close()
	zones, err := c.zones(ctx)
	if err != nil {
		return r, dnsAPIError(err)
	}
	if r.Zone = zoneFor(zones, r.Name).ID; r.Zone == "" {
		return r, invalidRecord([]fieldError{fe("name", "This domain is not among those the Cloudflare token can change.")})
	}
	made, err := c.create(ctx, r)
	if err != nil {
		return r, sent(err)
	}
	return made, nil
}

// changeRecord changes a record, or removes it when next is nil. was is what the person saw: when the record
// is not like that any more, nothing happens.
func (m *Manager) changeRecord(ctx context.Context, was DNSRecord, next *DNSRecord) (DNSRecord, *apiError) {
	if was.Place == placeHome && !unifiID.MatchString(was.ID) || was.Place == placeInternet && !(cloudflareID.MatchString(was.ID) && cloudflareID.MatchString(was.Zone)) || dnsTypes[was.Place] == nil {
		return was, errMissing
	}
	if next != nil {
		if next.Place, next.ID, next.Zone = was.Place, was.ID, was.Zone; next.Type != was.Type {
			return was, invalidRecord([]fieldError{fe("type", "The type of a record cannot be changed. Delete it and add a new one.")})
		}
		if f := cleanChange(was, next); len(f) > 0 {
			return was, invalidRecord(f)
		}
	}
	look := func(now DNSRecord) *apiError {
		if now.Locked != "" {
			return errConflict("%s", now.Locked)
		}
		if !now.same(was) {
			return errRecordChanged
		}
		return nil
	}
	s := m.dnsSettings(ctx)
	var made DNSRecord
	if was.Place == placeHome {
		c, err := m.unifi(s)
		if err != nil {
			return was, dnsAPIError(err)
		}
		defer c.close()
		now, err := c.read(ctx, was.ID)
		if err != nil {
			return was, dnsAPIError(err)
		}
		if ae := look(now.plain()); ae != nil {
			return was, ae
		}
		if next == nil {
			err = c.remove(ctx, was.ID)
		} else {
			made, err = c.update(ctx, now, *next)
		}
		if err != nil {
			return was, sent(err)
		}
		return made, nil
	}
	c, err := m.cloudflare(ctx, s)
	if err != nil {
		return was, dnsAPIError(err)
	}
	defer c.close()
	now, err := c.get(ctx, was.Zone, was.ID)
	if err != nil {
		return was, dnsAPIError(err)
	}
	if ae := look(now); ae != nil {
		return was, ae
	}
	if next == nil {
		err = c.remove(ctx, was)
	} else {
		if next.Name != was.Name {
			zones, err := c.zones(ctx)
			if err != nil {
				return was, dnsAPIError(err)
			}
			if zoneFor(zones, next.Name).ID != was.Zone {
				return was, invalidRecord([]fieldError{fe("name", "The record must stay in its domain. Add a new one for another domain.")})
			}
		}
		made, err = c.update(ctx, now, *next)
	}
	if err != nil {
		return was, sent(err)
	}
	return made, nil
}

// dnsPlaceState is what the page says about one of the services.
type dnsPlaceState struct {
	Connected bool   `json:"connected"`
	Error     string `json:"error,omitempty"`
	Code      string `json:"code,omitempty"`
	// UniFi
	Address string      `json:"address,omitempty"`
	Site    string      `json:"site,omitempty"`
	SiteID  string      `json:"siteId,omitempty"`
	Sites   []UnifiSite `json:"sites,omitempty"`
	Version string      `json:"version,omitempty"`
	Pinned  string      `json:"fingerprint,omitempty"`
	// Cloudflare
	ProviderID string    `json:"providerId,omitempty"`
	Zones      []DNSZone `json:"zones,omitempty"`
}

func (p *dnsPlaceState) fail(err error) {
	ae := dnsAPIError(err)
	p.Error, p.Code = ae.Message, ae.Code
}

// cloudflareEdge is an address in the first range that Cloudflare publishes. Who trusts it, trusts Cloudflare.
var cloudflareEdge = netip.MustParseAddr("173.245.48.1")

type dnsName struct {
	Name string `json:"name"`
	// Kind: site, redirect or console.
	Kind string `json:"kind"`
}

type dnsOverview struct {
	Home     dnsPlaceState `json:"home"`
	Internet dnsPlaceState `json:"internet"`
	Records  []DNSRecord   `json:"records"`
	// Names are those that Wabby answers at now.
	Names []dnsName `json:"names"`
	// TrustsCloudflare: Wabby knows that Cloudflare stands in front, so a proxied website still sees its visitors.
	TrustsCloudflare bool `json:"trustsCloudflare"`
}

// dnsCacheFor is how long an answer is used again, so that open pages and scripts do not use up what the
// services allow. Every change through Wabby ends it at once.
const dnsCacheFor = 5 * time.Second

type dnsCache struct {
	sync.Mutex // held while the services are read: who comes in the meantime gets the same answer
	gen        int64
	at         time.Time
	overview   *dnsOverview
}

// dnsChanged makes the next page read the services again.
func (m *Manager) dnsChanged() {
	m.dnsGen.Add(1)
	m.hub.publish("dns", nil)
}

// dnsOverview returns the records of both services. The answer is shared: do not change it.
func (m *Manager) dnsOverview(ctx context.Context) (*dnsOverview, error) {
	m.dnsRead.Lock()
	defer m.dnsRead.Unlock()
	gen := m.dnsGen.Load()
	if c := &m.dnsRead; c.overview != nil && c.gen == gen && time.Since(c.at) < dnsCacheFor {
		return c.overview, nil
	}
	// For everybody who waits, so it does not end with the first one.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	out, err := m.readDNS(ctx)
	if err == nil {
		m.dnsRead.gen, m.dnsRead.at, m.dnsRead.overview = gen, time.Now(), out
	}
	return out, err
}

func (m *Manager) readDNS(ctx context.Context) (*dnsOverview, error) {
	s := m.dnsSettings(ctx)
	out := &dnsOverview{Names: []dnsName{}}
	out.Home.Connected, out.Internet.Connected = s.hasUnifi(), s.hasCloudflare()
	var home, internet []DNSRecord
	var wg sync.WaitGroup
	if s.hasUnifi() {
		out.Home.Address, out.Home.Site, out.Home.SiteID, out.Home.Version, out.Home.Pinned = s.Unifi.Address, s.Unifi.SiteName, s.Unifi.SiteID, s.Unifi.Version, s.Unifi.Fingerprint
		wg.Go(func() {
			c, err := m.unifi(s)
			if err == nil {
				defer c.close()
				home, err = c.list(ctx)
			}
			if err != nil {
				out.Home.fail(err)
			}
		})
	}
	if s.hasCloudflare() {
		out.Internet.ProviderID = s.Cloudflare.ProviderID
		wg.Go(func() {
			c, err := m.cloudflare(ctx, s)
			if err == nil {
				defer c.close()
				if out.Internet.Zones, err = c.zones(ctx); err == nil {
					internet, err = c.list(ctx, out.Internet.Zones)
				}
			}
			if err != nil {
				out.Internet.fail(err)
			}
		})
	}
	wg.Wait()
	out.Records = append([]DNSRecord{}, slices.Concat(home, internet)...)
	d, err := m.runningDump(ctx)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	add := func(name, kind string) {
		if n, ok := recordName(name); ok && !seen[n] {
			seen[n] = true
			out.Names = append(out.Names, dnsName{n, kind})
		}
	}
	for _, n := range m.consoleNames(d) {
		add(n, "console")
	}
	for _, n := range m.webNames(d) {
		add(n.domain, n.kind)
	}
	if list, _, err := m.proxiesOf(ctx, d); err == nil {
		sets, _ := parseProxies(list)
		out.TrustsCloudflare = sets.trusts(cloudflareEdge)
	}
	return out, nil
}

// ---- records of a website that is not live yet ----

// dnsPending are records that are made when a website is published for the first time.
type dnsPending struct {
	By      string      `json:"by"`
	ByID    string      `json:"byId"`
	Records []DNSRecord `json:"records"`
}

const maxPendingRecords = 40

// takePendingRecords returns the records that belong to websites of a configuration that just went live, and
// forgets them, also those of websites that are gone.
func (m *Manager) takePendingRecords(ctx context.Context, d *Dump) (out []dnsPending) {
	m.dnsPendingMu.Lock()
	defer m.dnsPendingMu.Unlock()
	all := map[string]dnsPending{}
	m.loadSetting(ctx, m.db, dnsPendingKey, &all)
	if len(all) == 0 {
		return nil
	}
	left := map[string]dnsPending{}
	for id, p := range all {
		i := slices.IndexFunc(d.Resources[kindSite], func(r DumpRes) bool { return r.ID == id })
		if i < 0 {
			// Gone, or made while this configuration was on its way: then it waits for the next one.
			if _, err := m.getResource(ctx, m.db, kindSite, id); !errors.Is(err, errNotFound) {
				left[id] = p
			}
			continue
		}
		var site SiteRes
		if json.Unmarshal(d.Resources[kindSite][i].Data, &site) != nil {
			continue
		}
		if !site.Enabled {
			left[id] = p
			continue
		}
		// The website may have other names by now.
		names := map[string]bool{}
		for _, n := range site.Domains {
			if c, ok := recordName(n); ok {
				names[c] = true
			}
		}
		if p.Records = slices.DeleteFunc(p.Records, func(r DNSRecord) bool { return !names[r.Name] }); len(p.Records) > 0 {
			out = append(out, p)
		}
	}
	if err := m.saveSetting(ctx, m.db, dnsPendingKey, left); err != nil {
		m.log.Error("cannot forget the DNS records of a published website", "error", err.Error())
		return nil // else they would be made again with every publishing
	}
	return out
}

// makePendingRecords makes them. A name that has an address already is left alone.
func (m *Manager) makePendingRecords(ctx context.Context, list []dnsPending) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	now, err := m.dnsOverview(ctx)
	if err != nil {
		m.log.Error("cannot read the DNS records", "error", err.Error())
		now = &dnsOverview{}
	}
	var failed []string
	for _, p := range list {
		for _, r := range p.Records {
			state := now.Home
			if r.Place == placeInternet {
				state = now.Internet
			}
			if !state.Connected {
				state.Error = "It is not connected."
			}
			if state.Error != "" {
				failed = append(failed, fmt.Sprintf("%s at %s: %s", r.Name, placeName(r.Place), state.Error))
				continue
			}
			if slices.ContainsFunc(now.Records, func(o DNSRecord) bool {
				return o.Place == r.Place && o.Name == r.Name && isAddressType(o.Type)
			}) {
				continue
			}
			made, ae := m.createRecord(ctx, r)
			if ae != nil {
				msg := ae.Message
				if len(ae.Fields) > 0 {
					msg = ae.Fields[0].Message
				}
				failed = append(failed, fmt.Sprintf("%s at %s: %s", r.Name, placeName(r.Place), msg))
				continue
			}
			m.auditRaw(context.WithoutCancel(ctx), p.By, p.ByID, "", "dns.create", "dns", made.ID, made.label(), "ok", "At "+placeName(r.Place)+", with its website: "+made.text())
		}
	}
	m.dnsChanged()
	if len(failed) > 0 {
		m.notify(ctx, "warning", "config", "DNS records of a new website were not created", strings.Join(failed, "\n")+"\nThe website itself is published. Add the records under Hosting, DNS records.", "")
	}
}

// publishRecords is called after a configuration went live.
func (m *Manager) publishRecords(ctx context.Context, d *Dump) {
	m.dnsChanged() // the names of Wabby are others now
	list := m.takePendingRecords(ctx, d)
	if len(list) == 0 {
		return
	}
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		m.makePendingRecords(m.ctx, list)
	}()
}

// ---- the API ----

// dnsChange is the time a change may take. It goes on when the browser leaves, so that what came of it is written down.
func (c *ctx) dnsChange() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(c.r.Context()), time.Minute)
}

// auditUnclear writes down a change that was sent and got no clear answer.
func (c *ctx) auditUnclear(ae *apiError, action string, r DNSRecord) {
	c.m.dnsChanged()
	if ae.Code != codeUnclear {
		return
	}
	id := ""
	if c.user != nil {
		id = c.user.ID
	}
	c.m.auditRaw(context.WithoutCancel(c.r.Context()), c.actor(), id, c.ip, action, "dns", r.ID, r.label(), "failed",
		"Sent to "+placeName(r.Place)+" without a clear answer, so it may have been made: "+r.text())
}

func (m *Manager) dnsRoutes() {
	const tag = "DNS records"
	m.route("GET", "/dns/records", roleViewer, tag, "The records of UniFi and Cloudflare", func(c *ctx) error {
		out, err := m.dnsOverview(c.r.Context())
		if err != nil {
			return err
		}
		return c.ok(out)
	})
	m.route("GET", "/dns/state", roleViewer, tag, "Which services are connected", func(c *ctx) error {
		s := m.dnsSettings(c.r.Context())
		return c.ok(map[string]any{"home": s.hasUnifi(), "internet": s.hasCloudflare()})
	})
	m.route("POST", "/dns/records", roleAdmin, tag, "Add a record", func(c *ctx) error {
		var in DNSRecord
		if err := c.bind(&in); err != nil {
			return err
		}
		m.dnsMu.Lock()
		defer m.dnsMu.Unlock()
		ctx, cancel := c.dnsChange()
		defer cancel()
		made, ae := m.createRecord(ctx, in)
		if ae != nil {
			c.auditUnclear(ae, "dns.create", in)
			return ae
		}
		c.audit("dns.create", "dns", made.ID, made.label(), "At "+placeName(made.Place)+": "+made.text())
		m.dnsChanged()
		return c.json(201, made)
	})
	// Both take the record as the person saw it, so that nobody overwrites a change they do not know of.
	m.route("POST", "/dns/records/change", roleAdmin, tag, "Change a record", func(c *ctx) error {
		var in struct{ Was, Record DNSRecord }
		if err := c.bind(&in); err != nil {
			return err
		}
		m.dnsMu.Lock()
		defer m.dnsMu.Unlock()
		ctx, cancel := c.dnsChange()
		defer cancel()
		made, ae := m.changeRecord(ctx, in.Was, &in.Record)
		if ae != nil {
			c.auditUnclear(ae, "dns.update", in.Record)
			return ae
		}
		detail := fmt.Sprintf("At %s: %s, before: %s", placeName(made.Place), made.text(), in.Was.text())
		if made.Name != in.Was.Name {
			detail += ", named " + in.Was.Name
		}
		c.audit("dns.update", "dns", made.ID, made.label(), detail)
		m.dnsChanged()
		return c.ok(made)
	})
	m.route("POST", "/dns/records/delete", roleAdmin, tag, "Delete a record", func(c *ctx) error {
		var in struct{ Was DNSRecord }
		if err := c.bind(&in); err != nil {
			return err
		}
		m.dnsMu.Lock()
		defer m.dnsMu.Unlock()
		ctx, cancel := c.dnsChange()
		defer cancel()
		if _, ae := m.changeRecord(ctx, in.Was, nil); ae != nil {
			c.auditUnclear(ae, "dns.delete", in.Was)
			return ae
		}
		c.audit("dns.delete", "dns", in.Was.ID, in.Was.label(), "At "+placeName(in.Was.Place)+", it was: "+in.Was.text())
		m.dnsChanged()
		return c.noContent()
	})
	m.route("POST", "/dns/unifi/look", roleAdmin, tag, "The certificate of a UniFi console, before a key is sent to it", func(c *ctx) error {
		var in struct{ Address string }
		if err := c.bind(&in); err != nil {
			return err
		}
		address, err := unifiAddress(in.Address)
		if err != nil {
			return errInvalid([]fieldError{fe("address", "%s", err.Error())}, "The address is not complete.")
		}
		cert, err := lookAtUnifi(c.r.Context(), address)
		if err != nil {
			return dnsAPIError(err)
		}
		return c.ok(map[string]any{"address": address, "certificate": cert})
	})
	m.route("GET", "/dns/unifi/sites", roleAdmin, tag, "The networks of the connected UniFi console", func(c *ctx) error {
		cl, err := m.unifi(m.dnsSettings(c.r.Context()))
		if err != nil {
			return dnsAPIError(err)
		}
		defer cl.close()
		sites, err := cl.sites(c.r.Context())
		if err != nil {
			return dnsAPIError(err)
		}
		return c.ok(sites)
	})
	m.route("PUT", "/dns/unifi", roleAdmin, tag, "Connect UniFi", func(c *ctx) error { return c.connectUnifi() })
	m.route("PUT", "/dns/cloudflare", roleAdmin, tag, "Connect Cloudflare", func(c *ctx) error { return c.connectCloudflare() })
	m.route("DELETE", "/dns/{service}", roleAdmin, tag, "Forget UniFi or Cloudflare; the records stay there", func(c *ctx) error {
		m.dnsMu.Lock()
		defer m.dnsMu.Unlock()
		s, name := m.dnsSettings(c.r.Context()), ""
		switch c.param("service") {
		case "unifi":
			name, s.Unifi = "UniFi", dnsSettings{}.Unifi
		case "cloudflare":
			name, s.Cloudflare = "Cloudflare", dnsSettings{}.Cloudflare
		default:
			return errMissing
		}
		if err := m.saveSetting(c.r.Context(), m.db, dnsSettingsKey, s); err != nil {
			return err
		}
		c.audit("dns.disconnect", "dns", c.param("service"), name, "The stored key was deleted. The records stay there.")
		m.dnsChanged()
		return c.noContent()
	})
	m.route("PUT", "/dns/website/{id}", roleAdmin, tag, "Records to make when a new website is published", func(c *ctx) error {
		var in struct{ Records []DNSRecord }
		if err := c.bind(&in); err != nil {
			return err
		}
		site, err := loadRes[SiteRes](m, c.r.Context(), kindSite, c.param("id"))
		if err != nil {
			return errMissing
		}
		if len(in.Records) > maxPendingRecords {
			return errBad("Use at most %d records.", maxPendingRecords)
		}
		for i := range in.Records {
			r := &in.Records[i]
			if f := cleanRecord(r); len(f) > 0 {
				return invalidRecord(f)
			}
			if !isAddressType(r.Type) || !slices.ContainsFunc(site.Domains, func(n string) bool { a, ok := recordName(n); return ok && a == r.Name }) {
				return errBad("%s is not a name of this website.", r.Name)
			}
		}
		if err := c.keepPendingRecords(in.Records); err != nil {
			return err
		}
		// The website may have gone live in the meantime.
		if d, err := m.runningDump(c.r.Context()); err == nil && d.has(kindSite, c.param("id")) {
			m.publishRecords(c.r.Context(), d)
		}
		return c.noContent()
	})
}

func (c *ctx) keepPendingRecords(records []DNSRecord) error {
	m := c.m
	m.dnsPendingMu.Lock()
	defer m.dnsPendingMu.Unlock()
	all := map[string]dnsPending{}
	m.loadSetting(c.r.Context(), m.db, dnsPendingKey, &all)
	if all == nil {
		all = map[string]dnsPending{}
	}
	if delete(all, c.param("id")); len(records) > 0 {
		by := ""
		if c.user != nil {
			by = c.user.ID
		}
		all[c.param("id")] = dnsPending{By: c.actor(), ByID: by, Records: records}
	}
	if err := m.saveSetting(c.r.Context(), m.db, dnsPendingKey, all); err != nil {
		return err
	}
	return nil
}

func (c *ctx) connectUnifi() error {
	m, rctx := c.m, c.r.Context()
	var in struct{ Address, APIKey, Fingerprint, SiteID string }
	if err := c.bind(&in); err != nil {
		return err
	}
	address, err := unifiAddress(in.Address)
	if err != nil {
		return errInvalid([]fieldError{fe("address", "%s", err.Error())}, "The address is not complete.")
	}
	m.dnsMu.Lock()
	defer m.dnsMu.Unlock()
	s := m.dnsSettings(rctx)
	key := strings.TrimSpace(in.APIKey)
	if key == "" && sameServer(address, s.Unifi.Address) {
		if key, err = m.unseal(s.Unifi.Key); err != nil {
			key = ""
		}
	}
	if key == "" || len(key) > 1000 || strings.ContainsAny(key, "\r\n") {
		return errInvalid([]fieldError{fe("apiKey", "Enter the API key.")}, "The API key is missing.")
	}
	// The person compared this certificate. Without one, only a certificate that everybody trusts will do.
	in.Fingerprint = strings.ToLower(in.Fingerprint)
	if in.Fingerprint != "" && (len(in.Fingerprint) != 64 || strings.Trim(in.Fingerprint, "0123456789abcdef") != "") {
		return errBad("The fingerprint is not valid.")
	}
	cl := newUnifi(address, in.Fingerprint, key, "")
	defer cl.close()
	ver, err := cl.version(rctx)
	if err != nil {
		return dnsAPIError(err)
	}
	sites, err := cl.sites(rctx)
	if err != nil {
		return dnsAPIError(err)
	}
	if len(sites) == 0 {
		return &apiError{Status: 422, Code: "refused", Message: "This API key sees no network in UniFi."}
	}
	site := sites[0]
	for _, x := range sites {
		if in.SiteID == "" && x.Ref == "default" || x.ID == in.SiteID {
			site = x
		}
	}
	if in.SiteID != "" && site.ID != in.SiteID {
		return errInvalid([]fieldError{fe("siteId", "Choose a network.")}, "This network is not in UniFi.")
	}
	cl.site = site.ID
	records, err := cl.list(rctx)
	if err != nil {
		return dnsAPIError(err)
	}
	s.Unifi.Address, s.Unifi.Key, s.Unifi.Fingerprint = address, m.seal(key), in.Fingerprint
	s.Unifi.SiteID, s.Unifi.SiteName, s.Unifi.Version = site.ID, truncate(site.Name, 100), ver
	if err := m.saveSetting(rctx, m.db, dnsSettingsKey, s); err != nil {
		return err
	}
	c.audit("dns.connect", "dns", "unifi", "UniFi", "At "+address)
	m.dnsChanged()
	return c.ok(map[string]any{"records": len(records), "sites": sites, "siteId": site.ID, "version": ver})
}

func (c *ctx) connectCloudflare() error {
	m, rctx := c.m, c.r.Context()
	var in struct{ ProviderID, Token string }
	if err := c.bind(&in); err != nil {
		return err
	}
	token := strings.TrimSpace(in.Token)
	if in.ProviderID == "" && (token == "" || len(token) > 1000 || strings.ContainsAny(token, "\r\n")) {
		return errInvalid([]fieldError{fe("token", "Enter the API token.")}, "The API token is missing.")
	}
	m.dnsMu.Lock()
	defer m.dnsMu.Unlock()
	s := m.dnsSettings(rctx)
	if s.Cloudflare.ProviderID, s.Cloudflare.Token = in.ProviderID, ""; in.ProviderID == "" {
		s.Cloudflare.Token = m.seal(token)
	}
	cl, err := m.cloudflare(rctx, s)
	if err != nil {
		return dnsAPIError(err)
	}
	defer cl.close()
	zones, err := cl.zones(rctx)
	if err != nil {
		return dnsAPIError(err)
	}
	if len(zones) == 0 {
		return &apiError{Status: 422, Code: "refused", Message: "This token sees no domain. Give it the permission to edit DNS for at least one domain."}
	}
	records, err := cl.list(rctx, zones)
	if err != nil {
		return dnsAPIError(err)
	}
	if err := m.saveSetting(rctx, m.db, dnsSettingsKey, s); err != nil {
		return err
	}
	c.audit("dns.connect", "dns", "cloudflare", "Cloudflare", fmt.Sprintf("Domains: %d", len(zones)))
	m.dnsChanged()
	return c.ok(map[string]any{"records": len(records), "zones": zones})
}

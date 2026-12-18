package manager

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/config"
	"github.com/fahed-alhammadi/wabby/internal/version"
)

// IP lists: sets of addresses and ranges that IP rules, custom rules and CDN groups use by
// name. A list is typed or pasted, or downloaded from one or more https addresses on a schedule.
// The entries live in their own table (a list can hold a million lines); the engine gets them
// apart from the configuration, like IP rules. See docs/adr/0012-ip-lists-and-custom-rules.md.

// IPListRes is what the administrator sets for a list.
type IPListRes struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Source      string   `json:"source"` // manual or url
	URLs        []string `json:"urls"`
	// IntervalHours: how often a downloaded list is fetched again. 0: only when asked.
	IntervalHours int `json:"intervalHours"`
	// AutoApply: a downloaded change goes live at once. Off: it waits until someone reviews it.
	// A download that would shrink the list to less than half waits in any case.
	AutoApply bool   `json:"autoApply"`
	Preset    string `json:"preset,omitempty"`
}

// IPListView is a list with its state, as the API returns it.
type IPListView struct {
	IPListRes
	Entries   int            `json:"entries"`
	UpdatedAt string         `json:"updatedAt"`
	SyncedAt  string         `json:"syncedAt"`
	CheckedAt string         `json:"checkedAt"`
	SyncError string         `json:"syncError"`
	Pending   *IPListPending `json:"pending,omitempty"`
	UsedBy    []string       `json:"usedBy"`
	CreatedAt string         `json:"createdAt"`
}

// IPListPending is a downloaded change that waits for review.
type IPListPending struct {
	Entries int    `json:"entries"`
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
	At      string `json:"at"`
	Note    string `json:"note"`
}

var listIntervals = []int{0, 1, 6, 12, 24, 168}

// ipListPreset is a source Wabby knows. Kind says what it is for: cdn (trusted proxies),
// allow (good bots) or block (threat feeds).
type ipListPreset struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Kind        string   `json:"kind"`
	Description string   `json:"description"`
	URLs        []string `json:"urls"`
	Header      string   `json:"header,omitempty"` // for a CDN: the header with the visitor's address
	Interval    int      `json:"intervalHours"`
}

var ipListPresets = []ipListPreset{
	{"cloudflare", "Cloudflare", "cdn", "The addresses Cloudflare connects from, as Cloudflare publishes them.",
		[]string{"https://www.cloudflare.com/ips-v4", "https://www.cloudflare.com/ips-v6"}, "CF-Connecting-IP", 24},
	{"fastly", "Fastly", "cdn", "The addresses Fastly connects from, from Fastly's public list.",
		[]string{"https://api.fastly.com/public-ip-list"}, "Fastly-Client-IP", 24},
	{"cloudfront", "Amazon CloudFront", "cdn", "The addresses Amazon CloudFront connects from, from Amazon's list.",
		[]string{"https://d7uri8nf7uskq.cloudfront.net/tools/list-cloudfront-ips"}, "", 24},
	{"bunny", "Bunny CDN", "cdn", "The edge servers of Bunny CDN, from Bunny's list.",
		[]string{"https://api.bunny.net/system/edgeserverlist/plain"}, "", 24},
	{"googlebot", "Googlebot", "allow", "The addresses Google's crawler uses, as Google publishes them.",
		[]string{"https://developers.google.com/static/search/apis/ipranges/googlebot.json"}, "", 24},
	{"bingbot", "Bingbot", "allow", "The addresses Microsoft's Bing crawler uses, as Microsoft publishes them.",
		[]string{"https://www.bing.com/toolbox/bingbot.json"}, "", 24},
	{"abuseipdb", "AbuseIPDB (most reported, last day)", "block",
		"Addresses reported to AbuseIPDB with 100% confidence in the last day, collected by the borestad/blocklist-abuseipdb project.",
		[]string{"https://raw.githubusercontent.com/borestad/blocklist-abuseipdb/main/abuseipdb-s100-1d.ipv4"}, "", 6},
	{"spamhaus-drop", "Spamhaus DROP", "block", "Networks taken over by criminals, from Spamhaus' Don't Route Or Peer list.",
		[]string{"https://www.spamhaus.org/drop/drop_v4.json", "https://www.spamhaus.org/drop/drop_v6.json"}, "", 24},
}

const (
	listFetchLimit   = 64 << 20
	listFetchTimeout = 90 * time.Second
)

// listCache keeps parsed lists for the console's own lookups (test a rule, look up an address).
type listCache struct {
	mu   sync.Mutex
	sets map[string]cachedSet
}

type cachedSet struct {
	hash string
	set  *config.IPSet
}

func (m *Manager) listSet(ctx context.Context, id string) *config.IPSet {
	var hash string
	if m.db.QueryRowContext(ctx, "SELECT hash FROM ip_lists WHERE id = ?", id).Scan(&hash) != nil {
		return nil
	}
	m.lists.mu.Lock()
	defer m.lists.mu.Unlock()
	if c, ok := m.lists.sets[id]; ok && c.hash == hash {
		return c.set
	}
	var text string
	m.db.QueryRowContext(ctx, "SELECT entries FROM ip_lists WHERE id = ?", id).Scan(&text)
	set := config.NewIPSet(config.ParseIPList([]byte(text)).Prefixes)
	if m.lists.sets == nil {
		m.lists.sets = map[string]cachedSet{}
	}
	m.lists.sets[id] = cachedSet{hash, set}
	return set
}

// consoleLists answers rules.Lists from the console's own copy.
type consoleLists struct {
	m   *Manager
	ctx context.Context
}

func (l consoleLists) HasList(id string) bool { return l.m.listExists(l.ctx, id) }

func (l consoleLists) ListContains(id string, ip netip.Addr) bool {
	return l.m.listSet(l.ctx, id).Contains(ip)
}

func hashText(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// githubRaw turns the address of a file page on GitHub into the address of the file itself.
func githubRaw(u string) string {
	p, err := url.Parse(u)
	if err != nil || p.Host != "github.com" {
		return u
	}
	parts := strings.SplitN(strings.TrimPrefix(p.Path, "/"), "/", 4)
	if len(parts) == 4 && parts[2] == "blob" {
		return "https://raw.githubusercontent.com/" + parts[0] + "/" + parts[1] + "/" + parts[3]
	}
	return u
}

func (m *Manager) cleanList(ctx context.Context, l *IPListRes, id string) []fieldError {
	var f []fieldError
	l.ID = id
	l.Name = strings.TrimSpace(l.Name)
	l.Description = strings.TrimSpace(l.Description)
	if l.Name == "" || len(l.Name) > 100 {
		f = append(f, fe("name", "Enter a name (up to 100 characters)."))
	}
	if len(l.Description) > 500 {
		f = append(f, fe("description", "Use at most 500 characters."))
	}
	switch l.Source {
	case "manual":
		l.URLs, l.IntervalHours, l.AutoApply = []string{}, 0, true
	case "url":
		urls := []string{}
		for _, u := range l.URLs {
			if u = strings.TrimSpace(u); u != "" {
				urls = append(urls, githubRaw(u))
			}
		}
		l.URLs = urls
		if len(urls) == 0 {
			f = append(f, fe("urls", "Enter the address of the list."))
		}
		if len(urls) > 4 {
			f = append(f, fe("urls", "Use at most 4 addresses."))
		}
		for _, u := range urls {
			p, err := url.Parse(u)
			if err != nil || p.Scheme != "https" || p.Host == "" || p.User != nil || len(u) > 500 {
				f = append(f, fe("urls", "%s is not an https:// address.", u))
				break
			}
		}
		ok := false
		for _, n := range listIntervals {
			ok = ok || n == l.IntervalHours
		}
		if !ok {
			f = append(f, fe("intervalHours", "Choose how often the list is fetched."))
		}
	default:
		f = append(f, fe("source", "Choose where the list comes from."))
	}
	if l.URLs == nil {
		l.URLs = []string{}
	}
	return f
}

// ---- storing ----

func (m *Manager) getList(ctx context.Context, id string) (*IPListView, error) {
	views, err := m.queryLists(ctx, "WHERE id = ?", id)
	if err != nil {
		return nil, err
	}
	if len(views) == 0 {
		return nil, errNotFound
	}
	return &views[0], nil
}

func (m *Manager) queryLists(ctx context.Context, where string, args ...any) ([]IPListView, error) {
	rows, err := m.db.QueryContext(ctx, `SELECT data, entry_count, updated_at, synced_at, checked_at, sync_error,
		pending_count, pending_added, pending_removed, pending_at, pending_note, pending IS NOT NULL, created_at
		FROM ip_lists `+where+` ORDER BY name COLLATE NOCASE`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []IPListView{}
	for rows.Next() {
		var v IPListView
		var data string
		var p IPListPending
		var hasPending bool
		if err := rows.Scan(&data, &v.Entries, &v.UpdatedAt, &v.SyncedAt, &v.CheckedAt, &v.SyncError,
			&p.Entries, &p.Added, &p.Removed, &p.At, &p.Note, &hasPending, &v.CreatedAt); err != nil {
			return nil, err
		}
		json.Unmarshal([]byte(data), &v.IPListRes)
		if v.URLs == nil {
			v.URLs = []string{}
		}
		if hasPending {
			v.Pending = &p
		}
		v.UsedBy = []string{}
		out = append(out, v)
	}
	return out, rows.Err()
}

// setEntries stores a new set of entries and marks the engine's copy out of date.
func (m *Manager) setEntries(ctx context.Context, id string, text []byte, count int) error {
	t := now()
	_, err := m.db.ExecContext(ctx, `UPDATE ip_lists SET entries = ?, entry_count = ?, hash = ?, updated_at = ?,
		pending = NULL, pending_count = 0, pending_added = 0, pending_removed = 0, pending_at = '', pending_note = '' WHERE id = ?`,
		string(text), count, hashText(text), t, id)
	if err == nil {
		m.listsDirty.Store(true)
		m.kick()
		m.hub.publish("iplists", nil)
	}
	return err
}

// ---- downloading ----

// listClient fetches lists from the internet only: an address on this host or the local
// network is refused at connect time, also after a redirect or a DNS answer that changed.
func listClient() *http.Client {
	dialer := &net.Dialer{Timeout: 15 * time.Second, Control: func(network, address string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(address)
		if err != nil {
			return err
		}
		if a := ap.Addr().Unmap(); !publicAddr(a) {
			return fmt.Errorf("%s is not an address on the internet", a)
		}
		return nil
	}}
	tr := &http.Transport{DialContext: dialer.DialContext, TLSHandshakeTimeout: 15 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second, MaxIdleConns: 4, IdleConnTimeout: 30 * time.Second, ForceAttemptHTTP2: true}
	return &http.Client{Transport: tr, Timeout: listFetchTimeout, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 {
			return errors.New("too many redirects")
		}
		if req.URL.Scheme != "https" {
			return errors.New("redirected to an address that is not https")
		}
		return nil
	}}
}

// testListClient replaces listClient in tests, which serve lists from this host.
var testListClient func() *http.Client

var cgnat = netip.MustParsePrefix("100.64.0.0/10")

func publicAddr(a netip.Addr) bool {
	return a.IsValid() && a.IsGlobalUnicast() && !a.IsPrivate() && !cgnat.Contains(a)
}

func (m *Manager) fetchList(ctx context.Context, l *IPListRes) ([]byte, error) {
	client := listClient()
	if testListClient != nil {
		client = testListClient()
	}
	var all bytes.Buffer
	for _, u := range l.URLs {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "Wabby/"+version.Version+" (IP list update)")
		resp, err := client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("%s could not be fetched: %v", u, cleanNetErr(err))
		}
		b, err := io.ReadAll(io.LimitReader(resp.Body, listFetchLimit+1))
		resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("%s could not be read: %v", u, err)
		}
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("%s answered %s", u, resp.Status)
		}
		if all.Len()+len(b) > listFetchLimit {
			return nil, fmt.Errorf("the list is larger than %d MB", listFetchLimit>>20)
		}
		all.Write(b)
		all.WriteByte('\n')
	}
	return all.Bytes(), nil
}

func cleanNetErr(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

// readList checks downloaded or pasted text and returns its entries in stored form.
func readList(b []byte) ([]netip.Prefix, string, error) {
	res := config.ParseIPList(b)
	note := ""
	if res.TooWide > 0 {
		note = fmt.Sprintf("%d ranges wider than /%d (IPv4) or /%d (IPv6) were left out.", res.TooWide, config.MinListBits4, config.MinListBits6)
	}
	if res.TooMany {
		return nil, "", fmt.Errorf("the list has more than %d entries", config.MaxIPListEntries)
	}
	if len(res.Prefixes) == 0 && res.Invalid > 0 {
		return nil, "", errors.New("no address or range was found in it")
	}
	if res.Invalid > 10 && res.Invalid > len(res.Prefixes) {
		return nil, "", fmt.Errorf("it does not look like a list of addresses (%d lines are not an address)", res.Invalid)
	}
	if res.Invalid > 0 {
		if note != "" {
			note += " "
		}
		note += fmt.Sprintf("%d lines that are not an address were left out.", res.Invalid)
	}
	return res.Prefixes, note, nil
}

// syncList downloads a list. The last good entries stay in use when anything goes wrong.
func (m *Manager) syncList(ctx context.Context, id string) error {
	m.listSyncMu.Lock()
	defer m.listSyncMu.Unlock()
	v, err := m.getList(ctx, id)
	if err != nil {
		return err
	}
	if v.Source != "url" {
		return nil
	}
	t := now()
	fail := func(err error) error {
		m.db.ExecContext(ctx, "UPDATE ip_lists SET checked_at = ?, sync_error = ? WHERE id = ?", t, truncate(err.Error(), 500), id)
		m.notify(ctx, "warning", "iplist", "IP list "+v.Name+" could not be updated",
			err.Error()+"\nThe last good copy of the list stays in use.", "iplist-fail-"+id)
		m.hub.publish("iplists", nil)
		return err
	}
	fctx, cancel := context.WithTimeout(ctx, listFetchTimeout)
	defer cancel()
	raw, err := m.fetchList(fctx, &v.IPListRes)
	if err != nil {
		return fail(err)
	}
	prefixes, note, err := readList(raw)
	if err != nil {
		return fail(fmt.Errorf("The downloaded list was not used: %v", err))
	}
	text := config.FormatIPList(prefixes)
	m.db.ExecContext(ctx, "UPDATE ip_lists SET checked_at = ?, synced_at = ?, sync_error = '' WHERE id = ?", t, t, id)
	var oldHash, oldText string
	m.db.QueryRowContext(ctx, "SELECT hash, entries FROM ip_lists WHERE id = ?", id).Scan(&oldHash, &oldText)
	if hashText(text) == oldHash {
		m.db.ExecContext(ctx, "UPDATE ip_lists SET pending = NULL, pending_count = 0, pending_added = 0, pending_removed = 0, pending_at = '', pending_note = '' WHERE id = ?", id)
		m.hub.publish("iplists", nil)
		return nil
	}
	shrinks := v.Entries >= 10 && len(prefixes) < v.Entries/2
	// The first download has nothing to compare with, so it is used at once.
	if v.Entries == 0 && oldHash == "" || v.AutoApply && !shrinks {
		return m.setEntries(ctx, id, text, len(prefixes))
	}
	added, removed := diffLines(oldText, string(text))
	if shrinks {
		if note != "" {
			note += " "
		}
		note += fmt.Sprintf("The list would shrink from %d to %d entries, so it waits for you to check it.", v.Entries, len(prefixes))
	}
	m.db.ExecContext(ctx, `UPDATE ip_lists SET pending = ?, pending_count = ?, pending_added = ?, pending_removed = ?,
		pending_at = ?, pending_note = ? WHERE id = ?`, string(text), len(prefixes), added, removed, t, note, id)
	m.notify(ctx, "info", "iplist", "IP list "+v.Name+" has changes to review",
		fmt.Sprintf("%d added, %d removed. Review them on the IP lists page.", added, removed), "iplist-review-"+id+"-"+hashText(text)[:12])
	m.hub.publish("iplists", nil)
	return nil
}

func diffLines(a, b string) (added, removed int) {
	old := map[string]bool{}
	for _, l := range strings.Split(a, "\n") {
		if l != "" {
			old[l] = true
		}
	}
	for _, l := range strings.Split(b, "\n") {
		if l == "" {
			continue
		}
		if old[l] {
			delete(old, l)
		} else {
			added++
		}
	}
	return added, len(old)
}

// listTick downloads every list whose time has come.
func (m *Manager) listTick(ctx context.Context) {
	views, err := m.queryLists(ctx, "WHERE 1")
	if err != nil {
		return
	}
	for _, v := range views {
		if v.Source != "url" || v.IntervalHours == 0 {
			continue
		}
		last, _ := time.Parse(time.RFC3339Nano, v.CheckedAt)
		wait := time.Duration(v.IntervalHours) * time.Hour
		if v.SyncError != "" && wait > 30*time.Minute {
			wait = 30 * time.Minute // try again sooner after a failure
		}
		if time.Since(last) >= wait {
			m.syncList(ctx, v.ID)
		}
	}
}

// pushLists brings the engine's lists in line with the console's.
func (m *Manager) pushLists(ctx context.Context) error {
	have, err := m.engine.IPLists(ctx)
	if err != nil {
		return err
	}
	engineHash := map[string]string{}
	for _, l := range have {
		engineHash[l.ID] = l.Hash
	}
	rows, err := m.db.QueryContext(ctx, "SELECT id, hash FROM ip_lists")
	if err != nil {
		return err
	}
	want := map[string]string{}
	for rows.Next() {
		var id, h string
		rows.Scan(&id, &h)
		want[id] = h
	}
	rows.Close()
	for id, h := range want {
		if engineHash[id] == h {
			continue
		}
		var text string
		m.db.QueryRowContext(ctx, "SELECT entries FROM ip_lists WHERE id = ?", id).Scan(&text)
		if err := m.engine.PutIPList(ctx, id, []byte(text)); err != nil {
			return err
		}
	}
	for id := range engineHash {
		if _, ok := want[id]; !ok {
			if err := m.engine.DeleteIPList(ctx, id); err != nil {
				return err
			}
		}
	}
	return nil
}

// ---- where lists are used ----

// listUsers names what refers to each list: IP rules, CDN groups, custom rules, in the draft
// and in the running configuration (a list must not vanish from under either).
func (m *Manager) listUsers(ctx context.Context) map[string][]string {
	out := map[string][]string{}
	add := func(id, what string) {
		for _, w := range out[id] {
			if w == what {
				return
			}
		}
		out[id] = append(out[id], what)
	}
	rules, _ := listRes[IPRuleRes](m, ctx, kindIPRule)
	for _, r := range rules {
		if r.ListID != "" {
			add(r.ListID, "IP rules")
		}
	}
	scan := func(d *Dump, live bool) {
		suffix := ""
		if live {
			suffix = " (published)"
		}
		for _, g := range d.Engine.Proxies {
			for _, id := range g.Lists {
				add(id, "CDN "+g.Name+suffix)
			}
		}
		for _, r := range d.Resources[kindProfile] {
			var p config.SecurityProfile
			if json.Unmarshal(r.Data, &p) == nil {
				for _, id := range ruleListIDs(p.CustomRules) {
					add(id, "security profile "+p.Name+suffix)
				}
			}
		}
		for _, r := range d.Resources[kindSite] {
			var s SiteRes
			if json.Unmarshal(r.Data, &s) == nil {
				for _, id := range ruleListIDs(s.CustomRules) {
					add(id, "website "+s.Name+suffix)
				}
			}
		}
	}
	if d, err := m.loadDraft(ctx, m.db); err == nil {
		scan(d, false)
	}
	if rev, err := m.activeRevision(ctx); err == nil && rev != nil {
		if d, err := rev.load(); err == nil {
			scan(d, true)
		}
	}
	for id := range out {
		sort.Strings(out[id])
	}
	return out
}

func ruleListIDs(rs []config.CustomRule) []string {
	var out []string
	for _, r := range rs {
		for _, g := range r.Groups {
			for _, c := range g.Conditions {
				if c.ListID != "" && (c.Op == "inList" || c.Op == "notInList") {
					out = append(out, c.ListID)
				}
			}
		}
	}
	return out
}

func (m *Manager) listExists(ctx context.Context, id string) bool {
	var n int
	m.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM ip_lists WHERE id = ?", id).Scan(&n)
	return n > 0
}

// ---- API ----

type listInput struct {
	IPListRes
	// Entries is the text of a typed or pasted list.
	Entries *string `json:"entries,omitempty"`
}

func (m *Manager) ipListRoutes() {
	m.route("GET", "/ip-lists", roleViewer, "IP list", "List", func(c *ctx) error {
		views, err := m.queryLists(c.r.Context(), "WHERE 1")
		if err != nil {
			return err
		}
		users := m.listUsers(c.r.Context())
		for i := range views {
			if u := users[views[i].ID]; u != nil {
				views[i].UsedBy = u
			}
		}
		return c.ok(views)
	})
	m.route("GET", "/ip-lists/presets", roleViewer, "IP list", "Known sources", func(c *ctx) error {
		return c.ok(ipListPresets)
	})
	m.route("GET", "/ip-lists/lookup", roleViewer, "IP list", "Find an address", func(c *ctx) error {
		ip, err := netip.ParseAddr(strings.TrimSpace(c.query("ip")))
		if err != nil {
			return errInvalid([]fieldError{{"ip", "Enter an IP address."}}, "Enter an IP address.")
		}
		views, err := m.queryLists(c.r.Context(), "WHERE 1")
		if err != nil {
			return err
		}
		in := []map[string]string{}
		for _, v := range views {
			if m.listSet(c.r.Context(), v.ID).Contains(ip.Unmap()) {
				in = append(in, map[string]string{"id": v.ID, "name": v.Name})
			}
		}
		return c.ok(map[string]any{"ip": ip.Unmap().String(), "lists": in})
	})
	m.route("GET", "/ip-lists/{id}", roleViewer, "IP list", "Get one", func(c *ctx) error {
		v, err := m.getList(c.r.Context(), c.param("id"))
		if err != nil {
			return err
		}
		if u := m.listUsers(c.r.Context())[v.ID]; u != nil {
			v.UsedBy = u
		}
		return c.ok(v)
	})
	m.route("GET", "/ip-lists/{id}/entries", roleViewer, "IP list", "Entries", func(c *ctx) error {
		col := "entries"
		if c.query("pending") == "1" {
			col = "COALESCE(pending, '')"
		}
		var text string
		if err := m.db.QueryRowContext(c.r.Context(), "SELECT "+col+" FROM ip_lists WHERE id = ?", c.param("id")).Scan(&text); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return errMissing
			}
			return err
		}
		limit := c.queryInt("limit", 1000, 1, 100_000)
		lines := strings.SplitN(text, "\n", limit+1)
		more := false
		if len(lines) > limit {
			lines, more = lines[:limit], true
		}
		if n := len(lines); n > 0 && lines[n-1] == "" {
			lines = lines[:n-1]
		}
		return c.ok(map[string]any{"entries": lines, "more": more})
	})
	m.route("POST", "/ip-lists", roleOperator, "IP list", "Create", func(c *ctx) error {
		var in listInput
		if err := c.bind(&in); err != nil {
			return err
		}
		return m.saveList(c, "", in)
	})
	m.route("PUT", "/ip-lists/{id}", roleOperator, "IP list", "Change", func(c *ctx) error {
		var in listInput
		if err := c.bind(&in); err != nil {
			return err
		}
		if _, err := m.getList(c.r.Context(), c.param("id")); err != nil {
			return errMissing
		}
		return m.saveList(c, c.param("id"), in)
	})
	m.route("DELETE", "/ip-lists/{id}", roleOperator, "IP list", "Delete", func(c *ctx) error {
		ctx := c.r.Context()
		v, err := m.getList(ctx, c.param("id"))
		if err != nil {
			return errMissing
		}
		if u := m.listUsers(ctx)[v.ID]; len(u) > 0 {
			return errConflict("IP list \"%s\" is still used by %s.", v.Name, strings.Join(u, ", "))
		}
		if _, err := m.db.ExecContext(ctx, "DELETE FROM ip_lists WHERE id = ?", v.ID); err != nil {
			return err
		}
		m.listsDirty.Store(true)
		m.kick()
		m.hub.publish("iplists", nil)
		c.audit("iplist.delete", "ipList", v.ID, v.Name, "IP list deleted")
		return c.noContent()
	})
	m.route("POST", "/ip-lists/{id}/sync", roleOperator, "IP list", "Download now", func(c *ctx) error {
		ctx := c.r.Context()
		v, err := m.getList(ctx, c.param("id"))
		if err != nil {
			return errMissing
		}
		if v.Source != "url" {
			return errBad("This list is typed in, not downloaded.")
		}
		if err := m.syncList(ctx, v.ID); err != nil {
			return &apiError{Status: 502, Code: "sync_failed", Message: err.Error()}
		}
		c.audit("iplist.sync", "ipList", v.ID, v.Name, "IP list downloaded")
		v, _ = m.getList(ctx, v.ID)
		return c.ok(v)
	})
	m.route("POST", "/ip-lists/{id}/pending", roleOperator, "IP list", "Use the downloaded change", func(c *ctx) error {
		ctx := c.r.Context()
		v, err := m.getList(ctx, c.param("id"))
		if err != nil {
			return errMissing
		}
		var text sql.NullString
		m.db.QueryRowContext(ctx, "SELECT pending FROM ip_lists WHERE id = ?", v.ID).Scan(&text)
		if !text.Valid {
			return errConflict("There is no change waiting for this list.")
		}
		if err := m.setEntries(ctx, v.ID, []byte(text.String), v.Pending.Entries); err != nil {
			return err
		}
		c.audit("iplist.apply", "ipList", v.ID, v.Name, fmt.Sprintf("Downloaded change used (%d added, %d removed)", v.Pending.Added, v.Pending.Removed))
		v, _ = m.getList(ctx, v.ID)
		return c.ok(v)
	})
	m.route("DELETE", "/ip-lists/{id}/pending", roleOperator, "IP list", "Discard the downloaded change", func(c *ctx) error {
		ctx := c.r.Context()
		v, err := m.getList(ctx, c.param("id"))
		if err != nil {
			return errMissing
		}
		m.db.ExecContext(ctx, "UPDATE ip_lists SET pending = NULL, pending_count = 0, pending_added = 0, pending_removed = 0, pending_at = '', pending_note = '' WHERE id = ?", v.ID)
		m.hub.publish("iplists", nil)
		c.audit("iplist.discard", "ipList", v.ID, v.Name, "Downloaded change discarded")
		return c.noContent()
	})
}

func (m *Manager) saveList(c *ctx, id string, in listInput) error {
	ctx := c.r.Context()
	create := id == ""
	if create {
		var n int
		m.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM ip_lists").Scan(&n)
		if n >= config.MaxIPLists {
			return errConflict("There are already %d IP lists, the most Wabby keeps.", config.MaxIPLists)
		}
		id = newID()
	}
	l := in.IPListRes
	f := m.cleanList(ctx, &l, id)
	var text []byte
	count := 0
	note := ""
	if l.Source == "manual" && in.Entries != nil {
		prefixes, n, err := readList([]byte(*in.Entries))
		if err != nil && strings.TrimSpace(*in.Entries) != "" {
			f = append(f, fe("entries", "This cannot be used: %v.", err))
		}
		text, count, note = config.FormatIPList(prefixes), len(prefixes), n
	}
	if len(f) > 0 {
		return errInvalid(f, "Check the marked fields.")
	}
	t := now()
	var err error
	if create {
		_, err = m.db.ExecContext(ctx, `INSERT INTO ip_lists (id, name, data, entries, entry_count, hash, created_at, updated_at)
			VALUES (?, ?, ?, '', 0, '', ?, ?)`, id, l.Name, mustJSON(l), t, t)
	} else {
		_, err = m.db.ExecContext(ctx, "UPDATE ip_lists SET name = ?, data = ? WHERE id = ?", l.Name, mustJSON(l), id)
	}
	if isUnique(err) {
		return errInvalid([]fieldError{{"name", "This name is already used."}}, "This name is already used.")
	}
	if err != nil {
		return err
	}
	if text != nil {
		if err := m.setEntries(ctx, id, text, count); err != nil {
			return err
		}
	}
	action, detail := "iplist.update", "IP list changed"
	if create {
		action, detail = "iplist.create", "IP list created"
	}
	c.audit(action, "ipList", id, l.Name, detail)
	m.hub.publish("iplists", nil)
	var syncErr string
	if l.Source == "url" && (create || c.query("sync") == "1") {
		if err := m.syncList(ctx, id); err != nil {
			syncErr = err.Error()
		}
	}
	v, err := m.getList(ctx, id)
	if err != nil {
		return err
	}
	status := 200
	if create {
		status = 201
	}
	return c.json(status, map[string]any{"list": v, "note": note, "syncError": syncErr})
}

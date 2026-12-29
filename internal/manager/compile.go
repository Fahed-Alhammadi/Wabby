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
	"os"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/config"
	"github.com/fahed-alhammadi/wabby/internal/control"
)

// DumpRes is one object inside a configuration dump.
type DumpRes struct {
	ID   string          `json:"id"`
	Name string          `json:"name"`
	Data json.RawMessage `json:"data"`
}

// Dump is the whole publishable configuration: what a revision stores and what a rollback
// restores. Secrets inside stay sealed.
type Dump struct {
	Engine    EngineSettings       `json:"engine"`
	Resources map[string][]DumpRes `json:"resources"`
}

func (d *Dump) put(kind string, r DumpRes) {
	list := d.Resources[kind]
	for i := range list {
		if list[i].ID == r.ID {
			list[i] = r
			return
		}
	}
	d.Resources[kind] = append(list, r)
	sort.Slice(d.Resources[kind], func(i, j int) bool { return d.Resources[kind][i].ID < d.Resources[kind][j].ID })
}

func (d *Dump) has(kind, id string) bool {
	return slices.ContainsFunc(d.Resources[kind], func(r DumpRes) bool { return r.ID == id })
}

func (d *Dump) remove(kind, id string) {
	list := d.Resources[kind]
	for i := range list {
		if list[i].ID == id {
			d.Resources[kind] = append(list[:i:i], list[i+1:]...)
			return
		}
	}
}

func (d *Dump) hash() string {
	b, _ := json.Marshal(d)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// loadDraft reads the configuration as it is being edited.
func (m *Manager) loadDraft(ctx context.Context, q querier) (*Dump, error) {
	d := &Dump{Engine: m.engineSettings(ctx, q), Resources: map[string][]DumpRes{}}
	for _, k := range kinds {
		if k.published {
			d.Resources[k.kind] = []DumpRes{}
		}
	}
	rows, err := q.QueryContext(ctx, "SELECT kind, id, name, data FROM resources ORDER BY kind, id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var kind, data string
		var r DumpRes
		if err := rows.Scan(&kind, &r.ID, &r.Name, &data); err != nil {
			return nil, err
		}
		if def := kindByName(kind); def != nil && def.published {
			r.Data = json.RawMessage(data)
			d.Resources[kind] = append(d.Resources[kind], r)
		}
	}
	return d, rows.Err()
}

// builtinBots is the list of crawler and scanner names the bot protection can act on.
var builtinBots = config.BotLists{
	Version: "2026.12",
	AICrawlers: []string{"GPTBot", "ChatGPT-User", "OAI-SearchBot", "ClaudeBot", "Claude-Web", "anthropic-ai", "CCBot",
		"Google-Extended", "PerplexityBot", "Bytespider", "Amazonbot", "Applebot-Extended", "meta-externalagent",
		"FacebookBot", "cohere-ai", "Diffbot", "ImagesiftBot", "Omgilibot", "YouBot", "Timpibot", "AI2Bot"},
	Scanners: []string{"sqlmap", "nikto", "nmap", "masscan", "zgrab", "nuclei", "wpscan", "dirbuster", "gobuster", "acunetix",
		"nessus", "openvas", "havij", "hydra", "fimap", "whatweb", "feroxbuster", "ffuf", "wfuzz", "netsparker"},
}

func (m *Manager) managedPath(siteID, root string) string {
	sub := strings.TrimPrefix(root, managedRoot)
	return path.Join(filepath.ToSlash(m.opt.SitesDir), m.siteFolder(siteID), "current", path.Clean("/"+sub))
}

// compile turns a dump into the snapshot the engine runs.
func (m *Manager) compile(d *Dump, revision string) (*config.Snapshot, error) {
	s := config.Empty()
	s.Revision = revision
	e, g := d.Engine, &s.Global
	g.TrustedProxies, g.HTTP3 = e.TrustedProxies, e.HTTP3
	g.ClientIPHeader = e.ClientIPHeader
	g.Proxies = e.Proxies
	g.MaxHeaderBytes, g.ReadHeaderTimeoutSec, g.IdleTimeoutSec = e.MaxHeaderKB<<10, e.ReadHeaderTimeoutSec, e.IdleTimeoutSec
	g.MaxConnections, g.DefaultMaxBodyBytes = e.MaxConnections, int64(e.DefaultMaxBodyMB)<<20
	g.PHPUploadSpaceBytes = int64(e.PHPUploadSpaceMB) << 20
	g.CacheBytes = int64(e.CacheMB) << 20
	g.CacheDiskBytes, g.CacheMaxObjectBytes = int64(e.CacheDiskMB)<<20, int64(e.CacheMaxObjectMB)<<20
	g.CacheMaxTTLSec = e.CacheMaxAgeHours * 3600
	if e.CacheMaxObjectMB == 0 || e.CacheMaxAgeHours == 0 { // an export from before these settings
		g.CacheMaxObjectBytes, g.CacheMaxTTLSec = 8<<20, config.DefaultCacheMaxTTLSec
	}
	g.AccessLog, g.BotLists = e.AccessLog, builtinBots
	g.ErrorPage = e.SiteDefaults.ErrorPage
	if e.GeoIP {
		if _, err := os.Stat(m.geoipPath()); err == nil {
			g.GeoIPFile = m.geoipPath()
		}
	}
	if e.CrowdSec.Enabled {
		key, err := m.unseal(e.CrowdSec.APIKey)
		if err != nil {
			return nil, err
		}
		g.CrowdSec = &config.CrowdSec{URL: e.CrowdSec.URL, APIKey: key, IntervalSec: e.CrowdSec.IntervalSec}
	}
	for _, r := range d.Resources[kindPool] {
		var p config.Pool
		if err := json.Unmarshal(r.Data, &p); err != nil {
			return nil, fmt.Errorf("pool %s: %v", r.Name, err)
		}
		if p.TLS != nil && p.TLS.ClientKeyPEM != "" {
			key, err := m.unseal(p.TLS.ClientKeyPEM)
			if err != nil {
				return nil, fmt.Errorf("pool %s: %v", r.Name, err)
			}
			p.TLS.ClientKeyPEM = key
		}
		for i := range p.Upstreams {
			p.Upstreams[i].URL = tidyServer(p.Upstreams[i].URL) // saved so before 1.6
		}
		s.Pools = append(s.Pools, p)
	}
	for _, r := range d.Resources[kindProfile] {
		var p config.SecurityProfile
		if err := json.Unmarshal(r.Data, &p); err != nil {
			return nil, fmt.Errorf("profile %s: %v", r.Name, err)
		}
		s.Profiles = append(s.Profiles, p)
	}
	for _, r := range d.Resources[kindPolicy] {
		var p AccessPolicyRes
		if err := json.Unmarshal(r.Data, &p); err != nil {
			return nil, fmt.Errorf("access policy %s: %v", r.Name, err)
		}
		cp := config.AccessPolicy{ID: p.ID, Name: p.Name, Type: p.Type, Realm: p.Realm, Forward: p.Forward, SignIn: p.SignIn}
		for _, u := range p.Users {
			cp.Users = append(cp.Users, config.BasicUser{Username: u.Username, Hash: u.Hash})
		}
		s.AccessPolicies = append(s.AccessPolicies, cp)
	}
	for _, r := range d.Resources[kindSite] {
		var sr SiteRes
		if err := json.Unmarshal(r.Data, &sr); err != nil {
			return nil, fmt.Errorf("site %s: %v", r.Name, err)
		}
		if !sr.Enabled {
			continue
		}
		if isSignInSite(&sr) {
			u, err := m.signInURL(&sr)
			if err != nil {
				return nil, err
			}
			key, err := m.signInKey(context.Background())
			if err != nil {
				return nil, err
			}
			g.SignIn = &config.SignInPage{URL: u, PublicKey: publicKeyText(key)}
		}
		tls, page := sr.effective(e.SiteDefaults)
		site := config.Site{ID: sr.ID, Name: sr.Name, Domains: sr.Domains, TLS: tls, ProfileID: sr.ProfileID,
			AccessPolicyID: sr.AccessPolicyID, ResponseHeaders: sr.ResponseHeaders, AllowEncodedSlashes: sr.AllowEncodedSlashes, AccessLog: sr.AccessLog,
			Maintenance: sr.Maintenance, ErrorPage: page, CustomRules: sr.CustomRules}
		if sr.Deploy != nil {
			if secret, err := m.unseal(sr.Deploy.WebhookSecret); err == nil && secret != "" {
				site.DeployHook = &config.DeployHook{Token: deployHookToken(secret)}
			}
		}
		for _, rt := range sr.Routes {
			if a := rt.Action.Static; a != nil && strings.HasPrefix(a.Root, managedRoot) {
				cp := *a
				cp.Root = m.managedPath(sr.ID, a.Root)
				rt.Action.Static = &cp
			}
			if a := rt.Action.FastCGI; a != nil && strings.HasPrefix(a.Root, managedRoot) {
				cp := *a
				cp.Root = m.managedPath(sr.ID, a.Root)
				rt.Action.FastCGI = &cp
			}
			site.Routes = append(site.Routes, rt)
		}
		if isSignInSite(&sr) {
			// Nothing an operator can set may reach the page where visitors type their passwords.
			site.ErrorPage, site.ResponseHeaders = nil, nil
			for i := range site.Routes {
				site.Routes[i].RequestHeaders, site.Routes[i].ResponseHeaders = nil, nil
			}
		}
		s.Sites = append(s.Sites, site)
	}
	for _, r := range d.Resources[kindRedirect] {
		var rr RedirectRes
		if err := json.Unmarshal(r.Data, &rr); err != nil {
			return nil, fmt.Errorf("redirect %s: %v", r.Name, err)
		}
		if !rr.Enabled {
			continue
		}
		s.Sites = append(s.Sites, config.Site{ID: "redirect-" + rr.ID, Name: rr.Name, Domains: rr.Domains,
			TLS: config.SiteTLS{Enabled: rr.TLS}, AccessLog: true, ErrorPage: e.SiteDefaults.ErrorPage,
			Routes: []config.Route{{ID: "redirect", Match: config.Match{Path: "/", PathType: config.PathPrefix},
				Action: config.Action{Type: config.ActionRedirect, Redirect: &config.RedirectAction{To: rr.To, Code: rr.Code,
					PreservePath: rr.PreservePath, PreserveQuery: rr.PreserveQuery}}}}})
	}
	for _, r := range d.Resources[kindStream] {
		var st StreamRes
		if err := json.Unmarshal(r.Data, &st); err != nil {
			return nil, fmt.Errorf("stream %s: %v", r.Name, err)
		}
		if st.Enabled {
			s.Streams = append(s.Streams, st.Stream)
		}
	}
	m.exemptConsole(s, d)
	protectSignInPage(s)
	s.Defaults()
	return s, nil
}

func (m *Manager) siteRoots() []string {
	roots := []string{filepath.ToSlash(m.opt.SitesDir)}
	if m.opt.MountsDir != "" {
		roots = append(roots, filepath.ToSlash(m.opt.MountsDir))
	}
	return roots
}

var fieldIndexRe = regexp.MustCompile(`^(sites|pools|profiles|accessPolicies|streams)\[(\d+)\]\.?`)

// friendlyField replaces "sites[3]" by the name of the object the user knows.
func friendlyField(s *config.Snapshot, field string) string {
	mt := fieldIndexRe.FindStringSubmatch(field)
	if mt == nil {
		return field
	}
	i, _ := strconv.Atoi(mt[2])
	name, label := "", ""
	switch mt[1] {
	case "sites":
		if i < len(s.Sites) {
			name, label = s.Sites[i].Name, "Site"
		}
	case "pools":
		if i < len(s.Pools) {
			name, label = s.Pools[i].Name, "Pool"
		}
	case "profiles":
		if i < len(s.Profiles) {
			name, label = s.Profiles[i].Name, "Profile"
		}
	case "accessPolicies":
		if i < len(s.AccessPolicies) {
			name, label = s.AccessPolicies[i].Name, "Access policy"
		}
	case "streams":
		if i < len(s.Streams) {
			name, label = s.Streams[i].Name, "Stream"
		}
	}
	if label == "" {
		return field
	}
	rest := field[len(mt[0]):]
	if rest == "" {
		return fmt.Sprintf("%s \"%s\"", label, name)
	}
	return fmt.Sprintf("%s \"%s\": %s", label, name, rest)
}

// checkDump compiles and validates a candidate configuration.
func (m *Manager) checkDump(d *Dump) *apiError {
	snap, err := m.compile(d, "draft")
	if err != nil {
		return errInvalid(nil, "The configuration cannot be built: %v", err)
	}
	if err := config.Validate(snap, config.Options{SiteRoots: m.siteRoots()}); err != nil {
		var ve config.Errors
		if errors.As(err, &ve) {
			fields := make([]fieldError, 0, len(ve))
			for _, e := range ve {
				fields = append(fields, fieldError{Field: friendlyField(snap, e.Field), Message: e.Message})
			}
			msg := "The change is not valid."
			if len(fields) > 0 {
				msg = fields[0].Field + ": " + fields[0].Message
			}
			return errInvalid(fields, "%s", msg)
		}
		return errInvalid(nil, "%v", err)
	}
	return nil
}

// ---- revisions ----

// Revision is one published configuration.
type Revision struct {
	ID        int64    `json:"id"`
	Name      string   `json:"name"`
	CreatedAt string   `json:"createdAt"`
	Author    string   `json:"author"`
	Comment   string   `json:"comment"`
	Status    string   `json:"status"` // applied, failed, pending
	Error     string   `json:"error,omitempty"`
	AppliedAt string   `json:"appliedAt,omitempty"`
	Warnings  []string `json:"warnings"`
	Active    bool     `json:"active"`
	dump      string
	hash      string
}

const revCols = "id, created_at, author, comment, status, hash, resources, error, applied_at, warnings"

func scanRevision(row interface{ Scan(...any) error }) (*Revision, error) {
	var r Revision
	var warnings string
	if err := row.Scan(&r.ID, &r.CreatedAt, &r.Author, &r.Comment, &r.Status, &r.hash, &r.dump, &r.Error, &r.AppliedAt, &warnings); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errNotFound
		}
		return nil, err
	}
	r.Name = fmt.Sprintf("r%d", r.ID)
	json.Unmarshal([]byte(warnings), &r.Warnings)
	if r.Warnings == nil {
		r.Warnings = []string{}
	}
	return &r, nil
}

func (m *Manager) activeRevision(ctx context.Context) (*Revision, error) {
	r, err := scanRevision(m.db.QueryRowContext(ctx, "SELECT "+revCols+" FROM revisions WHERE status = 'applied' ORDER BY id DESC LIMIT 1"))
	if r != nil {
		r.Active = true
	}
	return r, err
}

func (r *Revision) load() (*Dump, error) {
	var d Dump
	if err := json.Unmarshal([]byte(r.dump), &d); err != nil {
		return nil, err
	}
	if d.Resources == nil {
		d.Resources = map[string][]DumpRes{}
	}
	return &d, nil
}

// publish makes the draft the running configuration. The engine validates it again and only
// switches when it is good; a refused configuration leaves the running one untouched.
func (m *Manager) publish(ctx context.Context, author, comment string) (*Revision, *apiError) {
	// The browser may be connected through the engine that this stops. What came of it is still written down.
	ctx = context.WithoutCancel(ctx)
	m.publishMu.Lock()
	defer m.publishMu.Unlock()
	d, err := m.loadDraft(ctx, m.db)
	if err != nil {
		return nil, &apiError{Status: 500, Code: "internal", Message: "The configuration could not be read."}
	}
	if ae := m.checkDump(d); ae != nil {
		return nil, ae
	}
	was, err := m.runningDump(ctx)
	if err != nil {
		return nil, &apiError{Status: 500, Code: "internal", Message: "The running configuration could not be read."}
	}
	dumpJSON, _ := json.Marshal(d)
	res, err := m.db.ExecContext(ctx, `INSERT INTO revisions (created_at, author, comment, status, hash, snapshot, resources) VALUES (?, ?, ?, 'pending', ?, '', ?)`,
		now(), author, truncate(comment, 500), d.hash(), string(dumpJSON))
	if err != nil {
		return nil, &apiError{Status: 500, Code: "internal", Message: "The revision could not be saved."}
	}
	id, _ := res.LastInsertId()
	fail := func(status int, code, msg string) (*Revision, *apiError) {
		m.db.ExecContext(ctx, "UPDATE revisions SET status = 'failed', error = ? WHERE id = ?", truncate(msg, 2000), id)
		return nil, &apiError{Status: status, Code: code, Message: msg}
	}
	snap, err := m.compile(d, fmt.Sprintf("r%d", id))
	if err != nil {
		return fail(422, "validation", err.Error())
	}
	hash, _ := snap.Hash()
	// Before anybody else can have them. A name that is remembered for nothing does no harm.
	if err := m.rememberLostNames(ctx, was, d); err != nil {
		return fail(500, "internal", "The names of the console could not be saved.")
	}
	actx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	resp, err := m.engine.Apply(actx, snap, hash)
	if err != nil {
		if errors.Is(err, control.ErrUnavailable) {
			return fail(503, "unavailable", "The engine is not reachable, so nothing was published. Your changes are kept as a draft.")
		}
		return fail(502, "engine", "The engine did not accept the configuration: "+err.Error())
	}
	if !resp.OK {
		msg := resp.Message
		if len(resp.Errors) > 0 {
			msg = friendlyField(snap, resp.Errors[0].Field) + ": " + resp.Errors[0].Message
		}
		if msg == "" {
			msg = "The engine refused the configuration."
		}
		return fail(422, "validation", "The engine refused the configuration, the previous one keeps running. "+msg)
	}
	warnings := resp.Warnings
	if warnings == nil {
		warnings = []string{}
	}
	warnings = append(warnings, openAppWarnings(snap)...)
	warnings = append(warnings, m.nobodyWarnings(ctx, snap)...)
	warnings = append(warnings, m.movedPageWarnings(ctx, snap)...)
	for _, name := range withoutFirewall(snap) {
		warnings = append(warnings, fmt.Sprintf("The website %s leads to this console, so the firewall of its security profile is off for it. The rest of the profile still applies.", name))
	}
	m.db.ExecContext(ctx, "UPDATE revisions SET status = 'applied', applied_at = ?, warnings = ? WHERE id = ?", now(), mustJSON(warnings), id)
	if err := m.endSessions(ctx, was, d); err != nil {
		m.log.Error("cannot end the sessions of a former name of the console", "error", err.Error())
	}
	if err := m.forgetConsolePlaces(ctx, d); err != nil {
		m.log.Error("cannot forget an address of the console", "error", err.Error())
	}
	m.dropOrphanRules(ctx)
	if err := m.reviewAccess(ctx); err != nil {
		m.log.Error("cannot tell whether the console still has a name of its own", "error", err.Error())
	}
	m.accessDirty.Store(true) // so that the next pass looks again
	m.certsDirty.Store(true)
	m.kick()
	// A site that just turned HTTPS on should not wait for the next minute's pass.
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		m.certificateTick(m.ctx)
	}()
	m.hub.publish("config", map[string]any{"revision": id})
	if m.freeFolderNames(ctx) {
		if err := m.reapplyLocked(ctx); err != nil {
			m.log.Warn("the engine did not take a renamed website folder", "error", err.Error())
		}
	}
	rev, _ := scanRevision(m.db.QueryRowContext(ctx, "SELECT "+revCols+" FROM revisions WHERE id = ?", id))
	if rev != nil {
		rev.Active = true
	}
	if m.settings(ctx).Alerts.ConfigPublished {
		m.notify(ctx, "info", "config", fmt.Sprintf("Configuration r%d published", id), fmt.Sprintf("Published by %s. %s", author, comment), "")
	}
	return rev, nil
}

// endCutPublishing marks the revisions as failed that were on their way when the console stopped. The
// engine gets the last applied one again (syncEngine). The text does not say what runs: the page marks the live revision.
func (m *Manager) endCutPublishing() {
	if _, err := m.db.Exec("UPDATE revisions SET status = 'failed', error = 'Wabby stopped while this was published. Publish again.' WHERE status = 'pending'"); err != nil {
		m.log.Error("cannot end a publishing that was cut off", "error", err.Error())
	}
}

// restoreDraft replaces the draft by the content of a dump.
func (m *Manager) restoreDraft(ctx context.Context, d *Dump) error {
	return m.tx(ctx, func(tx *sql.Tx) error {
		t := now()
		for _, k := range kinds {
			if !k.published {
				continue
			}
			keep := map[string]bool{}
			for _, r := range d.Resources[k.kind] {
				keep[r.ID] = true
				if _, err := tx.ExecContext(ctx, `INSERT INTO resources (kind, id, name, data, version, created_at, updated_at) VALUES (?, ?, ?, ?, 1, ?, ?)
					ON CONFLICT(kind, id) DO UPDATE SET name = excluded.name, data = excluded.data, version = version + 1, updated_at = excluded.updated_at
					WHERE data <> excluded.data OR name <> excluded.name`, k.kind, r.ID, r.Name, string(r.Data), t, t); err != nil {
					return err
				}
			}
			rows, err := tx.QueryContext(ctx, "SELECT id FROM resources WHERE kind = ?", k.kind)
			if err != nil {
				return err
			}
			var gone []string
			for rows.Next() {
				var id string
				rows.Scan(&id)
				if !keep[id] {
					gone = append(gone, id)
				}
			}
			rows.Close()
			for _, id := range gone {
				if _, err := tx.ExecContext(ctx, "DELETE FROM resources WHERE kind = ? AND id = ?", k.kind, id); err != nil {
					return err
				}
			}
		}
		return m.saveSetting(ctx, tx, "engine", d.Engine)
	})
}

// ---- comparing configurations ----

type diffEntry struct {
	Kind   string `json:"kind"`
	Label  string `json:"label"`
	ID     string `json:"id"`
	Name   string `json:"name"`
	Change string `json:"change"` // added, removed, changed
	Before string `json:"before"`
	After  string `json:"after"`
	Note   string `json:"note,omitempty"`
}

func pretty(def *kindDef, raw json.RawMessage) string {
	if def != nil {
		raw = redact(def, raw)
	}
	var buf bytes.Buffer
	if json.Indent(&buf, raw, "", "  ") != nil {
		return string(raw)
	}
	return buf.String()
}

func diffDumps(a, b *Dump) []diffEntry {
	out := []diffEntry{}
	ea, eb := a.Engine, b.Engine
	secretChanged := ea.CrowdSec.APIKey != eb.CrowdSec.APIKey
	ea.CrowdSec.APIKey, eb.CrowdSec.APIKey = "", ""
	ja, _ := json.Marshal(ea)
	jb, _ := json.Marshal(eb)
	if !bytes.Equal(ja, jb) || secretChanged {
		e := diffEntry{Kind: "engine", Label: "Global settings", ID: "engine", Name: "Global settings", Change: "changed", Before: pretty(nil, ja), After: pretty(nil, jb)}
		if secretChanged {
			e.Note = "A secret value changed."
		}
		out = append(out, e)
	}
	for i := range kinds {
		def := &kinds[i]
		if !def.published {
			continue
		}
		am, bm := map[string]DumpRes{}, map[string]DumpRes{}
		for _, r := range a.Resources[def.kind] {
			am[r.ID] = r
		}
		for _, r := range b.Resources[def.kind] {
			bm[r.ID] = r
			old, ok := am[r.ID]
			switch {
			case !ok:
				out = append(out, diffEntry{Kind: def.kind, Label: def.label, ID: r.ID, Name: r.Name, Change: "added", After: pretty(def, r.Data)})
			case !bytes.Equal(old.Data, r.Data) && !sameJSON(old.Data, r.Data):
				e := diffEntry{Kind: def.kind, Label: def.label, ID: r.ID, Name: r.Name, Change: "changed", Before: pretty(def, old.Data), After: pretty(def, r.Data)}
				if e.Before == e.After {
					e.Note = "A secret value changed."
				}
				out = append(out, e)
			}
		}
		for _, r := range a.Resources[def.kind] {
			if _, ok := bm[r.ID]; !ok {
				out = append(out, diffEntry{Kind: def.kind, Label: def.label, ID: r.ID, Name: r.Name, Change: "removed", Before: pretty(def, r.Data)})
			}
		}
	}
	return out
}

// sameJSON says whether two documents hold the same, in whatever order.
func sameJSON(a, b []byte) bool {
	var x, y any
	return json.Unmarshal(a, &x) == nil && json.Unmarshal(b, &y) == nil && reflect.DeepEqual(x, y)
}

// dumpByRef resolves "draft", "active" or a revision number.
func (m *Manager) dumpByRef(ctx context.Context, ref string) (*Dump, error) {
	switch ref {
	case "draft", "":
		return m.loadDraft(ctx, m.db)
	case "active":
		r, err := m.activeRevision(ctx)
		if err != nil {
			return nil, err
		}
		return r.load()
	}
	id, err := strconv.ParseInt(strings.TrimPrefix(ref, "r"), 10, 64)
	if err != nil {
		return nil, errNotFound
	}
	r, err := scanRevision(m.db.QueryRowContext(ctx, "SELECT "+revCols+" FROM revisions WHERE id = ?", id))
	if err != nil {
		return nil, err
	}
	return r.load()
}

func (m *Manager) configRoutes() {
	m.route("GET", "/config/status", roleViewer, "Configuration", "Draft, active revision and engine state", func(c *ctx) error {
		rctx := c.r.Context()
		out := map[string]any{"engineOnline": m.engineOnline.Load(), "pending": false, "changes": 0}
		draft, err := m.loadDraft(rctx, m.db)
		if err != nil {
			return err
		}
		active, err := m.activeRevision(rctx)
		if err == nil {
			out["active"] = active
			if ad, err := active.load(); err == nil {
				n := len(diffDumps(ad, draft))
				out["pending"], out["changes"] = n > 0, n
			}
		} else {
			out["pending"] = true
		}
		if st := m.engineStatus.Load(); st != nil {
			out["engineRevision"] = st.Revision
			out["inSync"] = active != nil && st.Revision == active.Name
		}
		return c.ok(out)
	})
	m.route("POST", "/config/validate", roleViewer, "Configuration", "Check the draft without publishing", func(c *ctx) error {
		rctx := c.r.Context()
		d, err := m.loadDraft(rctx, m.db)
		if err != nil {
			return err
		}
		if ae := m.checkDump(d); ae != nil {
			return c.ok(map[string]any{"ok": false, "errors": ae.Fields, "message": ae.Message})
		}
		snap, _ := m.compile(d, "draft")
		resp, err := m.engine.Validate(rctx, snap)
		if err != nil {
			return c.ok(map[string]any{"ok": true, "engineChecked": false, "message": "The draft is valid. The engine could not be asked: " + err.Error()})
		}
		fields := []fieldError{}
		for _, e := range resp.Errors {
			fields = append(fields, fieldError{friendlyField(snap, e.Field), e.Message})
		}
		return c.ok(map[string]any{"ok": resp.OK, "engineChecked": true, "errors": fields, "message": resp.Message})
	})
	m.route("POST", "/config/publish", roleOperator, "Configuration", "Publish the draft", func(c *ctx) error {
		var in struct{ Comment string }
		c.bind(&in)
		rev, ae := m.publish(c.r.Context(), c.actor(), in.Comment)
		if ae != nil {
			m.auditRaw(context.WithoutCancel(c.r.Context()), c.actor(), c.user.ID, c.ip, "config.publish", "revision", "", "", "failed", ae.Message)
			return ae
		}
		c.audit("config.publish", "revision", rev.Name, rev.Name, "Configuration published. "+in.Comment)
		return c.ok(rev)
	})
	m.route("POST", "/config/discard", roleOperator, "Configuration", "Throw away the draft and return to the active revision", func(c *ctx) error {
		rctx := c.r.Context()
		active, err := m.activeRevision(rctx)
		if err != nil {
			return errConflict("Nothing has been published yet.")
		}
		d, err := active.load()
		if err != nil {
			return err
		}
		m.editMu.Lock()
		defer m.editMu.Unlock()
		if ae := m.keepsConsoleSites(c, d); ae != nil {
			return ae
		}
		if err := m.restoreDraft(rctx, d); err != nil {
			return err
		}
		m.dropOrphanRules(rctx)
		c.audit("config.discard", "revision", active.Name, active.Name, "Draft discarded")
		m.hub.publish("config", nil)
		return c.noContent()
	})
	m.route("GET", "/config/revisions", roleViewer, "Configuration", "Published revisions, newest first", func(c *ctx) error {
		rows, err := m.db.QueryContext(c.r.Context(), `SELECT id, created_at, author, comment, status, hash, '', error, applied_at, warnings
			FROM revisions ORDER BY id DESC LIMIT ? OFFSET ?`, c.queryInt("limit", 50, 1, 200), c.queryInt("offset", 0, 0, 1<<30))
		if err != nil {
			return err
		}
		defer rows.Close()
		out := []*Revision{}
		seenActive := false
		for rows.Next() {
			r, err := scanRevision(rows)
			if err != nil {
				return err
			}
			if r.Status == "applied" && !seenActive && c.queryInt("offset", 0, 0, 1<<30) == 0 {
				r.Active, seenActive = true, true
			}
			out = append(out, r)
		}
		return c.ok(out)
	})
	m.route("GET", "/config/diff", roleViewer, "Configuration", "Compare two configurations (draft, active or a revision number)", func(c *ctx) error {
		from, to := c.query("from"), c.query("to")
		if from == "" {
			from = "active"
		}
		a, err := m.dumpByRef(c.r.Context(), from)
		if errors.Is(err, errNotFound) && from == "active" {
			a, err = &Dump{Engine: defaultEngineSettings(), Resources: map[string][]DumpRes{}}, nil
		}
		if err != nil {
			return err
		}
		b, err := m.dumpByRef(c.r.Context(), to)
		if err != nil {
			return err
		}
		return c.ok(diffDumps(a, b))
	})
	m.route("POST", "/config/revisions/{id}/rollback", roleOperator, "Configuration", "Return to an earlier revision", func(c *ctx) error {
		rctx := c.r.Context()
		d, err := m.dumpByRef(rctx, c.param("id"))
		if err != nil {
			return err
		}
		m.editMu.Lock()
		if ae := m.keepsConsoleSites(c, d); ae != nil {
			m.editMu.Unlock()
			return ae
		}
		if ae := m.checkDump(d); ae != nil {
			m.editMu.Unlock()
			return errConflict("This revision can no longer be used as it is: %s", ae.Message)
		}
		err = m.restoreDraft(rctx, d)
		m.editMu.Unlock()
		if err != nil {
			return err
		}
		name := "r" + strings.TrimPrefix(c.param("id"), "r")
		rev, ae := m.publish(rctx, c.actor(), "Rollback to "+name)
		if ae != nil {
			m.auditRaw(context.WithoutCancel(rctx), c.actor(), c.user.ID, c.ip, "config.rollback", "revision", name, name, "failed", ae.Message)
			return ae
		}
		c.audit("config.rollback", "revision", rev.Name, rev.Name, "Rolled back to "+name)
		return c.ok(rev)
	})
	m.route("GET", "/config/export", roleOperator, "Configuration", "The draft as one JSON document, without secrets", func(c *ctx) error {
		d, err := m.loadDraft(c.r.Context(), m.db)
		if err != nil {
			return err
		}
		d.Engine.CrowdSec.APIKeySet, d.Engine.CrowdSec.APIKey = d.Engine.CrowdSec.APIKey != "", ""
		for i := range kinds {
			for j := range d.Resources[kinds[i].kind] {
				d.Resources[kinds[i].kind][j].Data = redact(&kinds[i], d.Resources[kinds[i].kind][j].Data)
			}
		}
		c.audit("config.export", "config", "", "", "Configuration exported")
		return c.ok(map[string]any{"format": "wabby-config", "version": 1, "exportedAt": now(), "config": d})
	})
	m.route("POST", "/config/import", roleOperator, "Configuration", "Replace the draft by an exported document", func(c *ctx) error {
		var in struct {
			Format string `json:"format"`
			Config *Dump  `json:"config"`
		}
		if err := c.bind(&in); err != nil {
			return err
		}
		if in.Format != "wabby-config" || in.Config == nil {
			return errBad("This is not a Wabby configuration export.")
		}
		n, ae := m.importDump(c.r.Context(), in.Config, c.actor(), c.role() == roleAdmin)
		if ae != nil {
			return ae
		}
		c.audit("config.import", "config", "", "", fmt.Sprintf("Configuration imported (%d objects), not yet published", n))
		m.hub.publish("config", nil)
		out := map[string]any{"objects": n}
		if d, err := m.loadDraft(c.r.Context(), m.db); err == nil {
			if w, err := m.accessWarnings(c.r.Context(), d); err == nil {
				out["warnings"] = w
			}
		}
		return c.ok(out)
	})
	m.route("GET", "/engine/status", roleViewer, "Engine", "Live state of the engine", func(c *ctx) error {
		ectx, cancel := context.WithTimeout(c.r.Context(), 3*time.Second)
		defer cancel()
		st, err := m.engine.Status(ectx)
		if err != nil {
			return c.ok(map[string]any{"online": false, "startsWithoutWebsites": control.WithoutWebsitesAsked(m.controlDir()), "message": "The engine is not reachable. While it is stopped, the websites are off. Check the container log."})
		}
		st.Instance = "" // only for cookiesArrive
		return c.ok(map[string]any{"online": true, "startsWithoutWebsites": control.WithoutWebsitesAsked(m.controlDir()), "status": st})
	})
	m.repairRoutes()
	m.route("GET", "/engine/bans", roleViewer, "Engine", "Addresses the engine banned automatically", func(c *ctx) error {
		bans, err := m.engine.Bans(c.r.Context())
		if err != nil {
			return errUnavailable("The engine is not reachable.")
		}
		if bans == nil {
			bans = []control.Ban{}
		}
		return c.ok(bans)
	})
	m.route("DELETE", "/engine/bans/{ip}", roleOperator, "Engine", "Lift an automatic ban", func(c *ctx) error {
		if err := m.engine.Unban(c.r.Context(), c.param("ip")); err != nil {
			return errUnavailable("The engine is not reachable.")
		}
		c.audit("ban.lift", "ban", c.param("ip"), c.param("ip"), "Automatic ban lifted")
		return c.noContent()
	})
}

// importDump replaces the draft by an exported document. Secrets that the export left blank
// are kept from the objects that already exist under the same id.
func (m *Manager) importDump(ctx context.Context, in *Dump, actor string, admin bool) (int, *apiError) {
	m.editMu.Lock()
	defer m.editMu.Unlock()
	cur, err := m.loadDraft(ctx, m.db)
	if err != nil {
		return 0, &apiError{Status: 500, Code: "internal", Message: "The configuration could not be read."}
	}
	out := &Dump{Engine: in.Engine, Resources: map[string][]DumpRes{}}
	if out.Engine.CrowdSec.APIKey != "" {
		out.Engine.CrowdSec.APIKey = m.seal(out.Engine.CrowdSec.APIKey)
	} else {
		out.Engine.CrowdSec.APIKey = cur.Engine.CrowdSec.APIKey
	}
	out.Engine.CrowdSec.APIKeySet = false
	if out.Engine.TrustedProxies == nil {
		out.Engine.TrustedProxies = []string{}
	}
	if out.Engine.Proxies == nil {
		out.Engine.Proxies = []config.ProxyGroup{}
	}
	n := 0
	for i := range kinds {
		def := &kinds[i]
		if !def.published {
			continue
		}
		out.Resources[def.kind] = []DumpRes{}
		for _, r := range in.Resources[def.kind] {
			if !validID(r.ID) {
				return 0, errBad("%s \"%s\" has an invalid id.", def.label, r.Name)
			}
			old, _ := m.getResource(ctx, m.db, def.kind, r.ID)
			name, data, ae := m.prepare(ctx, def, r.ID, r.Data, old, actor)
			if ae != nil {
				ae.Message = fmt.Sprintf("%s \"%s\": %s", def.label, r.Name, ae.Message)
				if len(ae.Fields) > 0 {
					ae.Message += " " + ae.Fields[0].Field + ": " + ae.Fields[0].Message
				}
				return 0, ae
			}
			out.put(def.kind, DumpRes{ID: r.ID, Name: name, Data: data})
			n++
		}
	}
	if !admin && !m.sameConsoleSites(ctx, map[question]bool{}, cur, out) {
		return 0, errForbidden("This import changes the sign-in page or the address of the console. Only an administrator can do that.")
	}
	if !admin && !sameForwards(cur, out) {
		return 0, errForbidden("This import changes a TCP stream. Only an administrator can do that.")
	}
	if !admin {
		if ae := m.keepsConsoleNames(ctx, out); ae != nil {
			return 0, ae
		}
	}
	if fe := fewConnections(out.Engine.MaxConnections, cur.Engine.MaxConnections); fe != nil {
		return 0, errInvalid(fe, "Check the most connections at once.")
	}
	if ae := m.checkDump(out); ae != nil {
		return 0, ae
	}
	if err := m.restoreDraft(ctx, out); err != nil {
		if isUnique(err) {
			return 0, errConflict("Two objects of the same kind have the same name.")
		}
		return 0, &apiError{Status: 500, Code: "internal", Message: "The configuration could not be saved."}
	}
	m.dropOrphanRules(ctx)
	for _, r := range out.Resources[kindSite] {
		m.initSiteFiles(ctx, r.ID, actor)
	}
	return n, nil
}

// ---- keeping the engine in step ----

// syncEngine makes sure the engine runs the active revision and has the current certificates
// and IP rules. It runs every few seconds, so an engine that restarted with an empty volume,
// or a console that was down during a change, converges without anyone doing anything.
func (m *Manager) syncEngine(ctx context.Context) {
	m.syncMu.Lock()
	defer m.syncMu.Unlock()
	sctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	st, err := m.engine.Status(sctx)
	cancel()
	if err != nil {
		if m.engineOnline.Swap(false) {
			m.hub.publish("engine", map[string]any{"online": false})
		}
		return
	}
	if !m.engineOnline.Swap(true) {
		m.hub.publish("engine", map[string]any{"online": true})
	}
	m.engineStatus.Store(st)
	asked, waits := control.WithoutWebsitesAskedAt(m.controlDir())
	if waits && st.StartedAt.After(asked) || time.Since(st.StartedAt) > steadyEngine {
		// It came back by itself after somebody asked for a start without the websites.
		control.ForgetWithoutWebsites(m.controlDir())
	}
	revision := st.Revision
	restarted := !st.StartedAt.Equal(m.engineStarted)

	// Lists first, so a rule or CDN group never refers to a list the engine lacks.
	if restarted || m.listsDirty.Swap(false) {
		lctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		if err := m.pushLists(lctx); err != nil {
			m.listsDirty.Store(true)
			m.log.Warn("IP lists could not be sent to the engine", "error", err.Error())
		}
		cancel()
		m.accessDirty.Store(true) // a list can say which proxies are trusted
	}

	// An engine that was started without the websites gets the active revision only from a person
	// (startWebsites, publish): it may be what stopped it.
	if !st.WithoutWebsites && m.publishMu.TryLock() {
		if rev, err := m.activeRevision(ctx); err == nil && (st.Revision != rev.Name || m.resend || restarted || m.poolsDue()) {
			if d, err := rev.load(); err == nil {
				if snap, err := m.compile(d, rev.Name); err == nil {
					hash, _ := snap.Hash()
					var resp *control.ApplyResponse
					// After an update the same revision can say more than the engine has saved.
					same := st.Revision == rev.Name && !m.resend && st.Hash == hash
					if !same {
						actx, cancel := context.WithTimeout(ctx, 60*time.Second)
						resp, err = m.engine.Apply(actx, snap, hash)
						cancel()
					}
					switch {
					case same:
					case err != nil:
						m.log.Warn("the engine could not be brought up to date", "revision", rev.Name, "error", err.Error())
					case !resp.OK:
						m.log.Warn("the engine refused the active revision", "revision", rev.Name, "message", resp.Message)
					default:
						m.log.Info("engine brought up to date", "revision", rev.Name)
						revision = rev.Name
						if m.resend {
							m.resend = false
							os.Remove(filepath.Join(m.opt.DataDir, resendMarker))
						}
					}
				}
			}
		}
		m.publishMu.Unlock()
	}
	if restarted || m.certsDirty.Swap(false) {
		certs, err := m.activeCertificates(ctx)
		if err == nil {
			err = m.engine.SetCertificates(ctx, certs)
		}
		if err != nil {
			m.certsDirty.Store(true)
			m.log.Warn("certificates could not be sent to the engine", "error", err.Error())
		}
		m.accessDirty.Store(true) // the certificate of the console's own name may be gone
	}
	if restarted || m.rulesDirty.Swap(false) {
		rules, err := m.activeIPRules(ctx)
		if err == nil {
			err = m.engine.SetIPRules(ctx, rules)
		}
		if err != nil {
			m.rulesDirty.Store(true)
			m.log.Warn("IP rules could not be sent to the engine", "error", err.Error())
		}
	}
	// After the IP rules, so that they hold before the address opens.
	if err := m.syncAddress(ctx, revision, restarted); err != nil {
		m.accessDirty.Store(true)
		m.log.Warn("the engine could not be told whether the console is open at the IP address", "error", err.Error())
	}
	if restarted || m.visitorsDirty.Load() {
		m.pushVisitors(ctx) // it stays marked as due when this does not work
	}
	m.engineStarted = st.StartedAt
}

func (m *Manager) activeIPRules(ctx context.Context) ([]config.IPRule, error) {
	rs, err := m.listResources(ctx, m.db, kindIPRule)
	if err != nil {
		return nil, err
	}
	out := []config.IPRule{}
	for _, r := range rs {
		var ir IPRuleRes
		if json.Unmarshal(r.Data, &ir) != nil {
			continue
		}
		if ir.ExpiresAt != nil && ir.ExpiresAt.Before(time.Now()) {
			m.db.ExecContext(ctx, "DELETE FROM resources WHERE kind = ? AND id = ?", kindIPRule, r.ID)
			continue
		}
		out = append(out, config.IPRule{ID: ir.ID, CIDR: ir.CIDR, ListID: ir.ListID, Action: ir.Action, SiteID: ir.SiteID,
			ProfileID: ir.ProfileID, ExpiresAt: ir.ExpiresAt, Reason: ir.Reason, SkipFirewall: ir.SkipFirewall, Drop: ir.Drop})
	}
	return out, nil
}

// ---- first start ----

// seed writes the three starting security profiles and the first revision on a new install.
func (m *Manager) seed(ctx context.Context) error {
	var done string
	if m.db.QueryRowContext(ctx, "SELECT value FROM settings WHERE key = 'seeded'").Scan(&done) == nil {
		return nil
	}
	base := func(id, name, mode string, pl int) config.SecurityProfile {
		return config.SecurityProfile{ID: id, Name: name,
			WAF:     config.WAF{Mode: mode, ParanoiaLevel: pl, InboundThreshold: 5, BodyLimitBytes: 10 << 20, OversizeAction: "skip"},
			Bots:    config.BotPolicy{Mode: "detect", BlockScanners: true},
			Geo:     config.GeoPolicy{Mode: "off"},
			Headers: config.HeaderPolicy{ContentTypeOptions: true, ReferrerPolicy: "strict-origin-when-cross-origin"}}
	}
	monitor := base("monitor", "Monitor only", "detect", 1)
	balanced := base("balanced", "Balanced", "block", 1)
	balanced.Bots.Mode = "block"
	balanced.RateLimits = []config.RateLimit{{ID: "per-ip", Name: "Per visitor", Key: "ip", Requests: 600, WindowSec: 60, Burst: 200, Action: "reject"}}
	balanced.AutoBan = &config.AutoBan{Threshold: 30, WindowSec: 600, BanSec: 3600, Escalate: true}
	strict := base("strict", "Strict", "block", 2)
	strict.WAF.OversizeAction = "reject"
	strict.Bots = config.BotPolicy{Mode: "block", BlockScanners: true, BlockAICrawlers: true, BlockEmptyUA: true}
	strict.RateLimits = []config.RateLimit{{ID: "per-ip", Name: "Per visitor", Key: "ip", Requests: 240, WindowSec: 60, Burst: 80, Action: "reject"}}
	strict.MaxConnsPerIP = 50
	strict.Headers.FrameOptions = "SAMEORIGIN"
	strict.AutoBan = &config.AutoBan{Threshold: 10, WindowSec: 600, BanSec: 86400, Escalate: true}
	strict.Responses = config.ResponsePolicy{HideServer: true, HideErrors: true}
	t := now()
	for _, p := range []config.SecurityProfile{monitor, balanced, strict} {
		if _, err := m.db.ExecContext(ctx, "INSERT OR IGNORE INTO resources (kind, id, name, data, version, created_at, updated_at) VALUES (?, ?, ?, ?, 1, ?, ?)",
			kindProfile, p.ID, p.Name, mustJSON(p), t, t); err != nil {
			return err
		}
	}
	if err := m.saveSetting(ctx, m.db, "engine", defaultEngineSettings()); err != nil {
		return err
	}
	d, err := m.loadDraft(ctx, m.db)
	if err != nil {
		return err
	}
	if ae := m.checkDump(d); ae != nil {
		return fmt.Errorf("built-in configuration is not valid: %s", ae.Message)
	}
	var revs int
	m.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM revisions").Scan(&revs)
	if revs == 0 {
		if _, err := m.db.ExecContext(ctx, `INSERT INTO revisions (created_at, author, comment, status, hash, snapshot, resources, applied_at)
			VALUES (?, 'system', 'Starting configuration', 'applied', ?, '', ?, ?)`, t, d.hash(), mustJSON(d), t); err != nil {
			return err
		}
	}
	return m.saveSetting(ctx, m.db, "seeded", t)
}

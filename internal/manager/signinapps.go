package manager

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/fahed-alhammadi/wabby/internal/config"
)

// The page "Sign-in protection" asks one question per website: who can open it. The answer is
// kept as an access policy, like everything else about sign-in, but the policy is found or made
// here, so that nobody has to know about policies for the usual case.

type appAccess struct {
	Protected bool     `json:"protected"` // false: everybody, without a sign-in
	Everyone  bool     `json:"everyone"`  // everybody who signs in
	Groups    []string `json:"groups"`
	Visitors  []string `json:"visitors"`
	OpenPaths []string `json:"openPaths"`
	Version   int      `json:"version"` // of the website, as the person saw it; 0: not checked
}

func equalSets(a, b []string) bool {
	a, b = slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b))
	return slices.Equal(a, b)
}

func samePeople(a, b *config.SignInPolicy) bool {
	return a.Everyone == b.Everyone && a.AllowCrossSite == b.AllowCrossSite && equalSets(a.OpenPaths, b.OpenPaths) &&
		(a.Everyone || equalSets(a.Groups, b.Groups) && equalSets(a.Visitors, b.Visitors))
}

// ownRules says whether the routes of a website decide who can open it, so that a policy on the
// website itself would change little or nothing.
func ownRules(s *SiteRes) bool {
	for _, r := range s.Routes {
		if r.Match.PathType == config.PathPrefix && r.Match.Path == "/" {
			return r.AccessPolicyID != ""
		}
	}
	return len(s.Routes) > 0 && !slices.ContainsFunc(s.Routes, func(r config.Route) bool { return r.AccessPolicyID == "" })
}

// autoName names the policy after its website, never after people: viewers see it.
func autoName(site string, taken map[string]bool) string {
	cut := func(s string, n int) string {
		for len(s) > n {
			_, size := utf8.DecodeLastRuneInString(s)
			s = s[:len(s)-size]
		}
		return strings.TrimSpace(s)
	}
	base := "Who can open " + cut(site, 75)
	name := base
	for n := 2; taken[strings.ToLower(name)]; n++ {
		name = fmt.Sprintf("%s (%d)", base, n)
	}
	return name
}

// policyUse counts the websites of a configuration per policy.
func policyUse(d *Dump) (map[string]int, error) {
	use := map[string]int{}
	for _, r := range d.Resources[kindSite] {
		var s SiteRes
		if err := json.Unmarshal(r.Data, &s); err != nil {
			return nil, err
		}
		seen := map[string]bool{s.AccessPolicyID: true}
		for _, rt := range s.Routes {
			seen[rt.AccessPolicyID] = true
		}
		for id := range seen {
			use[id]++
		}
	}
	return use, nil
}

// unusedAuto lists the policies that were made here and are not needed any more.
func unusedAuto(d *Dump) []string {
	use, err := policyUse(d)
	if err != nil {
		return nil
	}
	var out []string
	for _, r := range d.Resources[kindPolicy] {
		var p AccessPolicyRes
		if json.Unmarshal(r.Data, &p) == nil && p.Auto && use[r.ID] == 0 {
			out = append(out, r.ID)
		}
	}
	return out
}

// dropUnusedAuto removes them after a website was changed or deleted elsewhere. m.editMu is held.
func (m *Manager) dropUnusedAuto(ctx context.Context) {
	d, err := m.loadDraft(ctx, m.db)
	if err != nil {
		return
	}
	for _, id := range unusedAuto(d) {
		m.db.ExecContext(ctx, "DELETE FROM resources WHERE kind = ? AND id = ?", kindPolicy, id)
	}
}

// setAppAccess changes who can open a website, in the draft. It returns what changed, for the
// audit log, or nothing when all was so already.
func (m *Manager) setAppAccess(ctx context.Context, siteID string, in *appAccess, admin bool) (string, *apiError) {
	m.editMu.Lock()
	defer m.editMu.Unlock()
	unreadable := &apiError{Status: 500, Code: "internal", Message: "The configuration could not be read."}
	stored, err := m.getResource(ctx, m.db, kindSite, siteID)
	if err != nil {
		return "", errMissing
	}
	if in.Version != 0 && in.Version != stored.Version {
		return "", errConflict("Someone else changed %s in the meantime. Look at it again.", stored.Name)
	}
	d, err := m.loadDraft(ctx, m.db)
	if err != nil {
		return "", unreadable
	}
	var site SiteRes
	if json.Unmarshal(stored.Data, &site) != nil {
		return "", unreadable
	}
	if isSignInSite(&site) {
		return "", errConflict("This is the sign-in page itself.")
	}
	if !admin {
		w := m.waysOf(d, map[question]bool{})
		if w.ask(ctx, kindSite, siteID); w.keeps(kindSite, siteID) {
			return "", errForbidden("Only an administrator can change who opens this console.")
		}
	}

	var policy *DumpRes // to be stored
	said := "Sign-in taken away: everyone can open it"
	if !in.Protected {
		if site.AccessPolicyID == "" {
			return "", nil
		}
		site.AccessPolicyID = ""
	} else {
		if ownRules(&site) {
			return "", errConflict("The routes of %s have rules of their own about who can open them. Change them on the website first.", site.Name)
		}
		if !site.TLS.Enabled {
			return "", errConflict("%s needs HTTPS before it can ask for a sign-in. Turn it on for the website first.", site.Name)
		}
		if !slices.ContainsFunc(d.Resources[kindSite], func(r DumpRes) bool {
			var s SiteRes
			return json.Unmarshal(r.Data, &s) == nil && s.Enabled && isSignInSite(&s)
		}) {
			return "", errConflict("There is no sign-in page yet. Set it up first.")
		}
		want := &config.SignInPolicy{Everyone: in.Everyone, OpenPaths: slices.Sorted(slices.Values(in.OpenPaths))}
		if !in.Everyone {
			want.Groups, want.Visitors = slices.Sorted(slices.Values(in.Groups)), slices.Sorted(slices.Values(in.Visitors))
		}
		if fe := m.cleanSignInPolicy(ctx, want); len(fe) > 0 {
			return "", errInvalid(fe, "%s", fe[0].Message)
		}
		if !want.Everyone && len(want.Groups)+len(want.Visitors) == 0 {
			return "", errInvalid([]fieldError{{"groups", "Choose at least one person or group."}}, "Choose at least one person or group.")
		}
		use, err := policyUse(d)
		if err != nil {
			return "", unreadable
		}
		// One policy per website, with an id that follows from it: a change here never reaches
		// another website, and going back to what is published leaves nothing to publish.
		id, taken := "app-"+siteID, map[string]bool{}
		for _, r := range d.Resources[kindPolicy] {
			var p AccessPolicyRes
			if json.Unmarshal(r.Data, &p) != nil {
				return "", unreadable
			}
			if r.ID == site.AccessPolicyID && p.Type == config.PolicySignIn && p.SignIn != nil {
				want.AllowCrossSite = p.SignIn.AllowCrossSite // chosen under Advanced; stays
				if samePeople(p.SignIn, want) {
					return "", nil
				}
			}
			if r.ID == id {
				others := use[id]
				if site.AccessPolicyID == id {
					others--
				}
				if p.Auto && others == 0 {
					continue // its own, made here: it may be written anew
				}
				id = newID()
			}
			taken[strings.ToLower(p.Name)] = true
		}
		raw, _ := json.Marshal(AccessPolicyRes{ID: id, Name: autoName(site.Name, taken), Type: config.PolicySignIn, SignIn: want, Auto: true})
		name, data, ae := m.prepare(ctx, kindDefOf(kindPolicy), id, raw, nil, "")
		if ae != nil {
			return "", ae
		}
		policy = &DumpRes{ID: id, Name: name, Data: data}
		d.put(kindPolicy, *policy)
		site.AccessPolicyID = id
		said = "Everybody who signs in can open it"
		if !want.Everyone {
			said = fmt.Sprintf("Only chosen people can open it (groups: %d, people: %d)", len(want.Groups), len(want.Visitors))
		}
		if len(want.OpenPaths) > 0 {
			said += "; without a sign-in: " + strings.Join(want.OpenPaths, ", ")
		}
	}
	// Written as every other save writes it, or the publish step would see a change that is none.
	data, _ := json.Marshal(&site)
	d.put(kindSite, DumpRes{ID: siteID, Name: stored.Name, Data: data})
	gone := unusedAuto(d)
	for _, id := range gone {
		d.remove(kindPolicy, id)
	}
	if ae := m.checkDump(d); ae != nil {
		return "", ae
	}
	t := now()
	err = m.tx(ctx, func(tx *sql.Tx) error {
		if policy != nil {
			if _, err := tx.ExecContext(ctx, `INSERT INTO resources (kind, id, name, data, version, created_at, updated_at) VALUES (?, ?, ?, ?, 1, ?, ?)
				ON CONFLICT (kind, id) DO UPDATE SET name = excluded.name, data = excluded.data, version = version + 1, updated_at = excluded.updated_at`,
				kindPolicy, policy.ID, policy.Name, string(policy.Data), t, t); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE resources SET data = ?, version = version + 1, updated_at = ? WHERE kind = ? AND id = ?",
			string(data), t, kindSite, siteID); err != nil {
			return err
		}
		for _, id := range gone {
			if _, err := tx.ExecContext(ctx, "DELETE FROM resources WHERE kind = ? AND id = ?", kindPolicy, id); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		m.log.Error("cannot save who opens a website", "site", siteID, "error", err.Error())
		return "", &apiError{Status: 500, Code: "internal", Message: "The change could not be saved."}
	}
	m.afterChange(kindSite)
	return said, nil
}

func kindDefOf(kind string) *kindDef {
	for i := range kinds {
		if kinds[i].kind == kind {
			return &kinds[i]
		}
	}
	return nil
}

// ---- does the name lead here ----

type nameCheck struct {
	// unknown: nobody knows the name. same: it leads where another website of this server leads.
	// other: it leads somewhere else. found: it exists, and there is nothing to compare it with.
	State string `json:"state"`
	Like  string `json:"like"` // another website whose name works
}

// checkName looks a name up as this server sees it. A misspelt or missing DNS entry is the usual
// reason why a new address does not open.
func (m *Manager) checkName(ctx context.Context, name string) nameCheck {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	look := func(host string) []netip.Addr {
		c, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		a, err := m.lookup(c, host)
		if err != nil {
			return nil
		}
		return a
	}
	mine := look(name)
	out := nameCheck{State: "unknown"}
	if len(mine) > 0 {
		out.State = "found"
	}
	sites, _ := listRes[SiteRes](m, ctx, kindSite)
	tried := 0
	for _, s := range sites {
		for _, d := range s.Domains {
			if d == name || strings.HasPrefix(d, "*") || tried >= 8 {
				continue
			}
			tried++
			theirs := look(d)
			if len(theirs) == 0 {
				continue
			}
			if len(mine) == 0 {
				out.Like = d
				return out
			}
			if slices.ContainsFunc(theirs, func(a netip.Addr) bool { return slices.Contains(mine, a) }) {
				return nameCheck{"same", d}
			}
			if out.Like == "" {
				out.State, out.Like = "other", d
			}
			break
		}
	}
	return out
}

func lookupName(ctx context.Context, host string) ([]netip.Addr, error) {
	a, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	for i := range a {
		a[i] = a[i].Unmap()
	}
	if err == nil && len(a) == 0 {
		err = errors.New("no address")
	}
	return a, err
}

func (m *Manager) signInAppRoutes() {
	const tag = "Visitors"
	m.route("GET", "/signin-page/check", roleOperator, tag, "Whether a name leads to this server, as far as DNS can tell", func(c *ctx) error {
		name, err := config.NormalizeDomain(c.query("name"))
		if err != nil || strings.HasPrefix(name, "*") {
			return errInvalid([]fieldError{{"name", "Write a full name such as login.example.com."}}, "Write a full name such as login.example.com.")
		}
		return c.ok(m.checkName(c.r.Context(), name))
	})
	m.route("PUT", "/signin-page/apps/{id}", roleOperator, tag, "Choose who can open a website; the policy is found or made", func(c *ctx) error {
		var in appAccess
		if err := c.bind(&in); err != nil {
			return err
		}
		said, ae := m.setAppAccess(c.r.Context(), c.param("id"), &in, c.role() == roleAdmin)
		if ae != nil {
			return ae
		}
		if said != "" {
			name := ""
			if r, err := m.getResource(c.r.Context(), m.db, kindSite, c.param("id")); err == nil {
				name = r.Name
			}
			c.audit("site.update", "site", c.param("id"), name, said)
		}
		return c.noContent()
	})
}

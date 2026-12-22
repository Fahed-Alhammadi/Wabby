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

	"github.com/fahed-alhammadi/wabby/internal/config"
)

// The page "Sign-in protection" asks one question per website: who can open it. The answer is
// kept as an access policy, like everything else about sign-in, but the policy is found or made
// here, so that nobody has to know about policies for the usual case.

type appAccess struct {
	Protected bool     `json:"protected"` // false: everybody, without a sign-in
	Everyone  bool     `json:"everyone"`  // every visitor
	Groups    []string `json:"groups"`
	Visitors  []string `json:"visitors"`
	OpenPaths []string `json:"openPaths"`
}

func equalSets(a, b []string) bool {
	a, b = slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b))
	return slices.Equal(a, b)
}

func samePeople(a, b *config.SignInPolicy) bool {
	return a.Everyone == b.Everyone && a.AllowCrossSite == b.AllowCrossSite && equalSets(a.OpenPaths, b.OpenPaths) &&
		(a.Everyone || equalSets(a.Groups, b.Groups) && equalSets(a.Visitors, b.Visitors))
}

// policyName says who may pass, in words.
func (m *Manager) policyName(ctx context.Context, p *config.SignInPolicy) string {
	var who []string
	if p.Everyone {
		who = []string{"Everybody who signs in"}
	} else {
		groups, _ := m.listVisitorGroups(ctx)
		for _, g := range groups {
			if slices.Contains(p.Groups, g.ID) {
				who = append(who, g.Name)
			}
		}
		visitors, _ := m.listVisitors(ctx)
		for _, v := range visitors {
			if slices.Contains(p.Visitors, v.ID) {
				who = append(who, v.Username)
			}
		}
	}
	if len(who) > 3 {
		who = append(who[:3], fmt.Sprintf("%d more", len(who)-3))
	}
	name := strings.Join(who, ", ")
	if len(p.OpenPaths) > 0 {
		name += " (open: " + strings.Join(p.OpenPaths, " ") + ")"
	}
	return truncate(name, 100)
}

// setAppAccess changes who can open a website, in the draft.
func (m *Manager) setAppAccess(ctx context.Context, siteID string, in *appAccess, admin bool) *apiError {
	m.editMu.Lock()
	defer m.editMu.Unlock()
	unreadable := &apiError{Status: 500, Code: "internal", Message: "The configuration could not be read."}
	d, err := m.loadDraft(ctx, m.db)
	if err != nil {
		return unreadable
	}
	i := slices.IndexFunc(d.Resources[kindSite], func(r DumpRes) bool { return r.ID == siteID })
	if i < 0 {
		return errMissing
	}
	res := d.Resources[kindSite][i]
	var site SiteRes
	fields := map[string]json.RawMessage{}
	if json.Unmarshal(res.Data, &site) != nil || json.Unmarshal(res.Data, &fields) != nil {
		return unreadable
	}
	if isSignInSite(&site) {
		return errConflict("This is the sign-in page itself.")
	}
	if opensConsole(res.Data) && !admin {
		return errForbidden("Only an administrator can change who opens this console.")
	}

	used, added := "", (*DumpRes)(nil)
	if in.Protected {
		if !site.TLS.Enabled {
			return errConflict("%s needs HTTPS before it can ask for a sign-in. Turn it on for the website first.", site.Name)
		}
		if !slices.ContainsFunc(d.Resources[kindSite], func(r DumpRes) bool {
			var s SiteRes
			return json.Unmarshal(r.Data, &s) == nil && s.Enabled && isSignInSite(&s)
		}) {
			return errConflict("There is no sign-in page yet. Set it up first.")
		}
		want := &config.SignInPolicy{Everyone: in.Everyone, OpenPaths: in.OpenPaths}
		if !in.Everyone {
			want.Groups, want.Visitors = in.Groups, in.Visitors
		}
		if fe := m.cleanSignInPolicy(ctx, want); len(fe) > 0 {
			return errInvalid(fe, "%s", fe[0].Message)
		}
		if !want.Everyone && len(want.Groups)+len(want.Visitors) == 0 {
			return errInvalid([]fieldError{{"groups", "Choose at least one person or group."}}, "Choose at least one person or group.")
		}
		names := map[string]bool{}
		for _, r := range d.Resources[kindPolicy] {
			var p AccessPolicyRes
			if json.Unmarshal(r.Data, &p) != nil {
				continue
			}
			names[strings.ToLower(p.Name)] = true
			if r.ID == site.AccessPolicyID && p.SignIn != nil {
				want.AllowCrossSite = p.SignIn.AllowCrossSite // set on the policy page; stays
			}
		}
		for _, r := range d.Resources[kindPolicy] {
			var p AccessPolicyRes
			if json.Unmarshal(r.Data, &p) == nil && p.Type == config.PolicySignIn && p.SignIn != nil && samePeople(p.SignIn, want) {
				used = r.ID
				break
			}
		}
		if used == "" {
			base := m.policyName(ctx, want)
			name := base
			for n := 2; names[strings.ToLower(name)]; n++ {
				name = fmt.Sprintf("%s %d", base, n)
			}
			used = newID()
			raw, _ := json.Marshal(AccessPolicyRes{ID: used, Name: name, Type: config.PolicySignIn, SignIn: want, Auto: true})
			_, data, ae := m.prepare(ctx, kindDefOf(kindPolicy), used, raw, nil, "")
			if ae != nil {
				return ae
			}
			added = &DumpRes{ID: used, Name: name, Data: data}
			d.put(kindPolicy, *added)
		}
	}
	if used == site.AccessPolicyID {
		return nil
	}
	fields["accessPolicyId"], _ = json.Marshal(used)
	res.Data, _ = json.Marshal(fields)
	d.put(kindSite, res)

	// Policies that were made here and are not needed any more go again.
	inUse := map[string]bool{}
	for _, r := range d.Resources[kindSite] {
		var s SiteRes
		if json.Unmarshal(r.Data, &s) != nil {
			return unreadable
		}
		inUse[s.AccessPolicyID] = true
		for _, rt := range s.Routes {
			inUse[rt.AccessPolicyID] = true
		}
	}
	var gone []string
	for _, r := range d.Resources[kindPolicy] {
		var p AccessPolicyRes
		if json.Unmarshal(r.Data, &p) == nil && p.Auto && !inUse[r.ID] {
			gone = append(gone, r.ID)
		}
	}
	for _, id := range gone {
		d.remove(kindPolicy, id)
	}
	if ae := m.checkDump(d); ae != nil {
		return ae
	}
	t := now()
	err = m.tx(ctx, func(tx *sql.Tx) error {
		if added != nil {
			if _, err := tx.ExecContext(ctx, "INSERT INTO resources (kind, id, name, data, version, created_at, updated_at) VALUES (?, ?, ?, ?, 1, ?, ?)",
				kindPolicy, added.ID, added.Name, string(added.Data), t, t); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE resources SET data = ?, version = version + 1, updated_at = ? WHERE kind = ? AND id = ?",
			string(res.Data), t, kindSite, siteID); err != nil {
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
		return &apiError{Status: 500, Code: "internal", Message: "The change could not be saved."}
	}
	m.afterChange(kindSite)
	return nil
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
		if ae := m.setAppAccess(c.r.Context(), c.param("id"), &in, c.role() == roleAdmin); ae != nil {
			return ae
		}
		name := ""
		if r, err := m.getResource(c.r.Context(), m.db, kindSite, c.param("id")); err == nil {
			name = r.Name
		}
		c.audit("site.update", "site", c.param("id"), name, "Changed who can open the website")
		return c.noContent()
	})
}

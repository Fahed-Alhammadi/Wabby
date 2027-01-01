package manager

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/fahed-alhammadi/wabby/internal/config"
)

// Configuration objects are stored as typed JSON documents in one table, one row per object.
// Every write is checked against the whole configuration first, so the draft can always be
// published. See docs/adr/0003-configuration-storage.md.

const (
	kindSite     = "site"
	kindRedirect = "redirect"
	kindPool     = "pool"
	kindStream   = "stream"
	kindProfile  = "profile"
	kindPolicy   = "accessPolicy"
	kindIPRule   = "ipRule"
	kindDNS      = "dnsProvider"
	kindChannel  = "channel"
)

// managedRoot marks "the files Wabby manages for this site" in a static or PHP route.
const managedRoot = "@managed"

// SiteRes is a website as the administrator edits it.
type SiteRes struct {
	ID                  string              `json:"id"`
	Name                string              `json:"name"`
	Enabled             bool                `json:"enabled"`
	Type                string              `json:"type"` // static, proxy, php or mixed: only a hint for the interface
	Domains             []string            `json:"domains"`
	TLS                 config.SiteTLS      `json:"tls"`
	CertMode            string              `json:"certMode"`      // auto, internal, manual or none
	ACMEChallenge       string              `json:"acmeChallenge"` // http-01, tls-alpn-01, dns-01
	DNSProviderID       string              `json:"dnsProviderId"`
	KeyType             string              `json:"keyType"` // ec256, ec384, rsa2048, rsa3072, rsa4096
	Routes              []config.Route      `json:"routes"`
	ProfileID           string              `json:"profileId"`
	AccessPolicyID      string              `json:"accessPolicyId"`
	ResponseHeaders     map[string]string   `json:"responseHeaders,omitempty"`
	AllowEncodedSlashes bool                `json:"allowEncodedSlashes"`
	AccessLog           bool                `json:"accessLog"`
	Maintenance         *config.Maintenance `json:"maintenance,omitempty"`
	ErrorPage           *config.ErrorPage   `json:"errorPage,omitempty"`
	Own                 *SiteOwn            `json:"own,omitempty"`
	Notes               string              `json:"notes"`
	CustomRules         []config.CustomRule `json:"customRules,omitempty"`
	Deploy              *DeployRes          `json:"deploy,omitempty"`
}

// SiteOwn says for which choices a website goes its own way. Where a field is false the
// website follows the defaults under Settings and its own value is kept but not used.
type SiteOwn struct {
	HTTPS     bool `json:"https"`     // tls.redirectHttp and tls.hsts
	ErrorPage bool `json:"errorPage"` // errorPage
}

// own is what the website decides for itself. A website saved before there were defaults has
// no record of it: it follows the defaults where it has the values every website started with
// (redirect on, HSTS off, short text) and keeps its own choice where it differs.
func (s *SiteRes) own() SiteOwn {
	if s.Own != nil {
		return *s.Own
	}
	return SiteOwn{HTTPS: s.TLS.Enabled && (!s.TLS.RedirectHTTP || s.TLS.HSTS != nil), ErrorPage: s.ErrorPage != nil}
}

// effective is the website's HTTPS rules and error page with the defaults filled in.
func (s *SiteRes) effective(d SiteDefaults) (config.SiteTLS, *config.ErrorPage) {
	own, tls, page := s.own(), s.TLS, s.ErrorPage
	if !own.HTTPS {
		tls.RedirectHTTP, tls.HSTS = d.RedirectHTTP, nil
		if d.HSTS {
			tls.HSTS = &config.HSTS{MaxAgeSec: d.HSTSMaxAgeSec}
		}
	}
	if !tls.Enabled {
		tls.RedirectHTTP, tls.HSTS = false, nil
	}
	if !own.ErrorPage {
		page = d.ErrorPage
	}
	return tls, page
}

// DeployRes connects a site to a Git repository that holds its ready-to-serve files.
type DeployRes struct {
	Repo          string `json:"repo"`
	Branch        string `json:"branch"`
	Subdir        string `json:"subdir"`
	Token         string `json:"token"`
	WebhookSecret string `json:"webhookSecret"`
	AutoActivate  bool   `json:"autoActivate"`
}

// RedirectRes sends whole domains somewhere else.
type RedirectRes struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Enabled       bool     `json:"enabled"`
	Domains       []string `json:"domains"`
	To            string   `json:"to"`
	Code          int      `json:"code"`
	PreservePath  bool     `json:"preservePath"`
	PreserveQuery bool     `json:"preserveQuery"`
	TLS           bool     `json:"tls"`
	CertMode      string   `json:"certMode"`
	ACMEChallenge string   `json:"acmeChallenge"`
	DNSProviderID string   `json:"dnsProviderId"`
	KeyType       string   `json:"keyType"`
}

type StreamRes struct {
	config.Stream
	Enabled bool `json:"enabled"`
}

type AccessUser struct {
	Username    string `json:"username"`
	Password    string `json:"password,omitempty"`
	Hash        string `json:"hash,omitempty"`
	HasPassword bool   `json:"hasPassword,omitempty"`
}

type AccessPolicyRes struct {
	ID      string               `json:"id"`
	Name    string               `json:"name"`
	Type    string               `json:"type"`
	Realm   string               `json:"realm"`
	Users   []AccessUser         `json:"users"`
	Forward *config.ForwardAuth  `json:"forward,omitempty"`
	SignIn  *config.SignInPolicy `json:"signIn,omitempty"`
	// Auto: made by the page "Sign-in protection" for a website, and removed with its last use.
	// Whoever edits it by hand keeps it.
	Auto bool `json:"auto,omitempty"`
}

type IPRuleRes struct {
	ID        string     `json:"id"`
	CIDR      string     `json:"cidr"`
	ListID    string     `json:"listId"` // instead of CIDR: every address of an IP list
	Action    string     `json:"action"`
	SiteID    string     `json:"siteId"`
	ProfileID string     `json:"profileId"` // only websites with this security profile
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
	Reason    string     `json:"reason"`
	CreatedBy string     `json:"createdBy"`
	// SkipFirewall: an allow rule also lets the address past the firewall and custom rules.
	SkipFirewall bool `json:"skipFirewall"`
	// Drop: a deny rule for every website closes the connection before TLS and HTTP.
	Drop bool `json:"drop"`
}

type DNSProviderRes struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Type  string `json:"type"` // an ID from dnsProviderTypes
	Token string `json:"token"`
	// Credentials holds the fields of the type other than "token". Secret ones are sealed.
	Credentials map[string]string `json:"credentials,omitempty"`
}

type ChannelRes struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Type        string   `json:"type"` // smtp, ntfy, webhook
	Enabled     bool     `json:"enabled"`
	MinSeverity string   `json:"minSeverity"` // info, warning, critical
	Kinds       []string `json:"kinds"`       // empty means every kind
	SMTP        *struct {
		Host     string   `json:"host"`
		Port     int      `json:"port"`
		Security string   `json:"security"` // starttls, tls, none
		Username string   `json:"username"`
		Password string   `json:"password"`
		From     string   `json:"from"`
		To       []string `json:"to"`
	} `json:"smtp,omitempty"`
	Ntfy *struct {
		URL   string `json:"url"`
		Topic string `json:"topic"`
		Token string `json:"token"`
	} `json:"ntfy,omitempty"`
	Webhook *struct {
		URL    string `json:"url"`
		Secret string `json:"secret"`
	} `json:"webhook,omitempty"`
}

type kindDef struct {
	kind      string
	path      string
	label     string
	published bool     // part of the published configuration (and of revisions)
	secrets   []string // JSON paths that hold secrets
	// private are JSON paths that only administrators see in full, because the address of a service often
	// is the key to it. Others see the server of an address, and nothing of the rest.
	private []string
}

var kinds = []kindDef{
	{kindSite, "sites", "Site", true, []string{"deploy.token", "deploy.webhookSecret"}, nil},
	{kindRedirect, "redirects", "Redirect", true, nil, nil},
	{kindPool, "pools", "Upstream pool", true, []string{"tls.clientKeyPem"}, nil},
	{kindStream, "streams", "Stream", true, nil, nil},
	{kindProfile, "profiles", "Security profile", true, nil, nil},
	{kindPolicy, "access-policies", "Access policy", true, nil, nil},
	{kindIPRule, "ip-rules", "IP rule", false, nil, nil},
	{kindDNS, "dns-providers", "DNS provider", false, dnsSecretPaths(), []string{"credentials.endpoint"}},
	{kindChannel, "channels", "Notification channel", false, []string{"smtp.password", "ntfy.token", "webhook.secret"}, []string{"webhook.url", "ntfy.url", "ntfy.topic"}},
}

func kindByName(k string) *kindDef {
	for i := range kinds {
		if kinds[i].kind == k {
			return &kinds[i]
		}
	}
	return nil
}

// Resource is a stored configuration object.
type Resource struct {
	Kind      string          `json:"kind"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Version   int             `json:"version"`
	CreatedAt string          `json:"createdAt"`
	UpdatedAt string          `json:"updatedAt"`
	Data      json.RawMessage `json:"data"`
}

func (m *Manager) getResource(ctx context.Context, q querier, kind, id string) (*Resource, error) {
	r := Resource{Kind: kind, ID: id}
	var data string
	err := q.QueryRowContext(ctx, "SELECT name, data, version, created_at, updated_at FROM resources WHERE kind = ? AND id = ?", kind, id).
		Scan(&r.Name, &data, &r.Version, &r.CreatedAt, &r.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNotFound
	}
	r.Data = json.RawMessage(data)
	return &r, err
}

func (m *Manager) listResources(ctx context.Context, q querier, kind string) ([]Resource, error) {
	rows, err := q.QueryContext(ctx, "SELECT id, name, data, version, created_at, updated_at FROM resources WHERE kind = ? ORDER BY name COLLATE NOCASE, id", kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Resource{}
	for rows.Next() {
		r := Resource{Kind: kind}
		var data string
		if err := rows.Scan(&r.ID, &r.Name, &data, &r.Version, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		r.Data = json.RawMessage(data)
		out = append(out, r)
	}
	return out, rows.Err()
}

// load decodes a stored object into its type.
func loadRes[T any](m *Manager, ctx context.Context, kind, id string) (*T, error) {
	r, err := m.getResource(ctx, m.db, kind, id)
	if err != nil {
		return nil, err
	}
	var v T
	if err := json.Unmarshal(r.Data, &v); err != nil {
		return nil, err
	}
	return &v, nil
}

func listRes[T any](m *Manager, ctx context.Context, kind string) ([]T, error) {
	rs, err := m.listResources(ctx, m.db, kind)
	if err != nil {
		return nil, err
	}
	out := make([]T, 0, len(rs))
	for _, r := range rs {
		var v T
		if err := json.Unmarshal(r.Data, &v); err != nil {
			return nil, fmt.Errorf("%s %s: %v", kind, r.ID, err)
		}
		out = append(out, v)
	}
	return out, nil
}

// ---- secret fields inside a document ----

func getPath(doc map[string]any, path string) (string, bool) {
	parts := strings.Split(path, ".")
	cur := doc
	for i, p := range parts {
		if i == len(parts)-1 {
			s, ok := cur[p].(string)
			return s, ok
		}
		next, ok := cur[p].(map[string]any)
		if !ok {
			return "", false
		}
		cur = next
	}
	return "", false
}

func setPath(doc map[string]any, path, value string, alsoSet *bool) {
	parts := strings.Split(path, ".")
	cur := doc
	for i, p := range parts {
		if i == len(parts)-1 {
			cur[p] = value
			if alsoSet != nil {
				cur[p+"Set"] = *alsoSet
			}
			return
		}
		next, ok := cur[p].(map[string]any)
		if !ok {
			return
		}
		cur = next
	}
}

func dropSetKeys(doc map[string]any, path string) {
	parts := strings.Split(path, ".")
	cur := doc
	for i, p := range parts {
		if i == len(parts)-1 {
			delete(cur, p+"Set")
			return
		}
		next, ok := cur[p].(map[string]any)
		if !ok {
			return
		}
		cur = next
	}
}

// redact prepares a stored document for the API: secrets are blanked and marked as "set".
func redact(def *kindDef, data json.RawMessage) json.RawMessage {
	var doc map[string]any
	if json.Unmarshal(data, &doc) != nil {
		return data
	}
	for _, p := range def.secrets {
		if v, ok := getPath(doc, p); ok {
			set := v != ""
			setPath(doc, p, "", &set)
		}
	}
	if def.kind == kindPolicy {
		if users, ok := doc["users"].([]any); ok {
			for _, u := range users {
				if um, ok := u.(map[string]any); ok {
					um["hasPassword"] = um["hash"] != nil && um["hash"] != ""
					delete(um, "hash")
					delete(um, "password")
				}
			}
		}
	}
	out, _ := json.Marshal(doc)
	return out
}

// redactFor is redact for somebody with this role.
func redactFor(role string, def *kindDef, data json.RawMessage) json.RawMessage {
	data = redact(def, data)
	if role == roleAdmin || len(def.private) == 0 {
		return data
	}
	var doc map[string]any
	if json.Unmarshal(data, &doc) != nil {
		return data
	}
	for _, p := range def.private {
		if v, ok := getPath(doc, p); ok {
			setPath(doc, p, bareAddress(v), nil)
		}
	}
	out, _ := json.Marshal(doc)
	return out
}

// bareAddress is an address without everything that could be a secret, or "" for anything else.
func bareAddress(s string) string {
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

// misspelt finds a name in doc that is a part of path in another spelling. Go reads JSON names without regard
// to upper and lower case, so a secret under such a name would be stored as it came.
func misspelt(doc map[string]any, path string) string {
	for _, p := range strings.Split(path, ".") {
		for k := range doc {
			if k != p && strings.EqualFold(k, p) {
				return k
			}
		}
		doc, _ = doc[p].(map[string]any)
	}
	return ""
}

// ---- preparing a document for storage ----

func fe(field, format string, a ...any) fieldError {
	return fieldError{Field: field, Message: fmt.Sprintf(format, a...)}
}

func normDomains(in []string, f *[]fieldError) []string {
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for i, d := range in {
		d = strings.TrimSpace(d)
		if d == "" {
			continue
		}
		n, err := config.NormalizeDomain(d)
		if err != nil {
			*f = append(*f, fe(fmt.Sprintf("domains[%d]", i), "%v", err))
			continue
		}
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return out
}

func checkCertMode(mode, challenge, dnsID *string, domains []string, tls bool, f *[]fieldError) {
	if !tls {
		*mode = "none"
		return
	}
	switch *mode {
	case "auto":
		switch *challenge {
		case "":
			*challenge = "http-01"
		case "http-01", "tls-alpn-01", "dns-01":
		default:
			*f = append(*f, fe("acmeChallenge", "Choose http-01, tls-alpn-01 or dns-01."))
		}
		for _, d := range domains {
			if strings.HasPrefix(d, "*.") && *challenge != "dns-01" {
				*f = append(*f, fe("acmeChallenge", "A wildcard domain (%s) can only be proven through DNS. Choose DNS-01 and a DNS provider.", d))
				break
			}
		}
		if *challenge == "dns-01" && *dnsID == "" {
			*f = append(*f, fe("dnsProviderId", "Choose the DNS provider that hosts these domains."))
		}
	case "internal", "manual":
	case "", "none":
		*mode = "manual"
	default:
		*f = append(*f, fe("certMode", "Choose auto, internal or manual."))
	}
}

// prepare turns the JSON a client sent into the document that is stored. old is the stored
// version when the object already exists.
func (m *Manager) prepare(ctx context.Context, def *kindDef, id string, raw json.RawMessage, old *Resource, actor string) (name string, out []byte, apiErr *apiError) {
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil || doc == nil {
		return "", nil, errBad("The data must be a JSON object.")
	}
	var oldDoc map[string]any
	if old != nil {
		json.Unmarshal(old.Data, &oldDoc)
	}
	// Secrets: an empty value keeps what is stored, a new value is sealed.
	for _, p := range def.secrets {
		if k := misspelt(doc, p); k != "" {
			return "", nil, errBad("The name \"%s\" is not known. Names in the data are case-sensitive: %s.", k, p)
		}
		dropSetKeys(doc, p)
		v, ok := getPath(doc, p)
		if !ok {
			continue
		}
		if v == "" {
			if ov, ok := getPath(oldDoc, p); ok {
				setPath(doc, p, ov, nil)
			}
		} else {
			setPath(doc, p, m.seal(v), nil)
		}
	}
	doc["id"] = id
	clean, _ := json.Marshal(doc)
	var f []fieldError
	var v any
	switch def.kind {
	case kindSite:
		var s SiteRes
		if err := json.Unmarshal(clean, &s); err != nil {
			return "", nil, errBad("The site data is not valid: %v", err)
		}
		s.Name = strings.TrimSpace(s.Name)
		s.Domains = normDomains(s.Domains, &f)
		refuseNumberNames(s.Domains, oldDoc, &f)
		if s.Own == nil { // written down at the first save, so a later change of the values cannot flip it
			own := s.own()
			s.Own = &own
		}
		checkCertMode(&s.CertMode, &s.ACMEChallenge, &s.DNSProviderID, s.Domains, s.TLS.Enabled, &f)
		checkKeyType(&s.KeyType, &f)
		if s.CertMode == "auto" && s.ACMEChallenge == "dns-01" && s.DNSProviderID != "" {
			if _, err := m.getResource(ctx, m.db, kindDNS, s.DNSProviderID); err != nil {
				f = append(f, fe("dnsProviderId", "This DNS provider does not exist."))
			}
		}
		ids := map[string]bool{}
		for i := range s.Routes {
			r := &s.Routes[i]
			if r.ID == "" || ids[r.ID] {
				r.ID = newID()[:10]
			}
			ids[r.ID] = true
			if r.Match.PathType == "" {
				r.Match.PathType = config.PathPrefix
			}
			if r.Match.Path == "" {
				r.Match.Path = "/"
			}
		}
		if s.Routes == nil {
			s.Routes = []config.Route{}
		}
		s.CustomRules = m.cleanCustomRules(ctx, s.CustomRules, &f)
		if d := s.Deploy; d != nil {
			d.Repo = strings.TrimSpace(d.Repo)
			if d.Repo == "" {
				s.Deploy = nil
			} else {
				u, err := url.Parse(d.Repo)
				if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
					f = append(f, fe("deploy.repo", "Enter an https:// repository address without a username or password in it."))
				}
				if d.Branch == "" {
					d.Branch = "main"
				}
				if !safeRef(d.Branch) {
					f = append(f, fe("deploy.branch", "This branch name is not allowed."))
				}
				d.Subdir = strings.Trim(filepath.ToSlash(filepath.Clean("/"+d.Subdir)), "/")
				// Whoever may change the address must not have the stored token sent to a server of their own.
				var prev SiteRes
				if old != nil {
					json.Unmarshal(old.Data, &prev)
				}
				if p := prev.Deploy; p != nil && d.Token != "" && d.Token == p.Token && !sameServer(p.Repo, d.Repo) {
					f = append(f, fe("deploy.token", "Enter a token for the new server. The stored one is only for the server it was entered for. To go on without one, empty the repository address, save, and enter the new address."))
				}
				if d.WebhookSecret == "" {
					d.WebhookSecret = m.seal(randomToken(24))
				}
			}
		}
		name, v = s.Name, &s
	case kindRedirect:
		var r RedirectRes
		if err := json.Unmarshal(clean, &r); err != nil {
			return "", nil, errBad("The redirect data is not valid: %v", err)
		}
		r.Name = strings.TrimSpace(r.Name)
		r.Domains = normDomains(r.Domains, &f)
		refuseNumberNames(r.Domains, oldDoc, &f)
		if r.Code == 0 {
			r.Code = 308
		}
		checkCertMode(&r.CertMode, &r.ACMEChallenge, &r.DNSProviderID, r.Domains, r.TLS, &f)
		checkKeyType(&r.KeyType, &f)
		name, v = r.Name, &r
	case kindPool:
		var p config.Pool
		if err := json.Unmarshal(clean, &p); err != nil {
			return "", nil, errBad("The pool data is not valid: %v", err)
		}
		p.Name = strings.TrimSpace(p.Name)
		if p.Strategy == "" {
			p.Strategy = "round_robin"
		}
		ids := map[string]bool{}
		for i := range p.Upstreams {
			u := &p.Upstreams[i]
			u.URL = tidyServer(strings.TrimSpace(u.URL))
			if u.ID == "" || ids[u.ID] {
				u.ID = newID()[:10]
			}
			ids[u.ID] = true
		}
		name, v = p.Name, &p
	case kindStream:
		var s StreamRes
		if err := json.Unmarshal(clean, &s); err != nil {
			return "", nil, errBad("The stream data is not valid: %v", err)
		}
		s.Name = strings.TrimSpace(s.Name)
		name, v = s.Name, &s
	case kindProfile:
		var p config.SecurityProfile
		if err := json.Unmarshal(clean, &p); err != nil {
			return "", nil, errBad("The profile data is not valid: %v", err)
		}
		p.Name = strings.TrimSpace(p.Name)
		ids := map[string]bool{}
		for i := range p.RateLimits {
			if p.RateLimits[i].ID == "" || ids[p.RateLimits[i].ID] {
				p.RateLimits[i].ID = newID()[:10]
			}
			ids[p.RateLimits[i].ID] = true
		}
		for i, c := range p.Geo.Countries {
			p.Geo.Countries[i] = strings.ToUpper(strings.TrimSpace(c))
		}
		p.CustomRules = m.cleanCustomRules(ctx, p.CustomRules, &f)
		name, v = p.Name, &p
	case kindPolicy:
		var p AccessPolicyRes
		if err := json.Unmarshal(clean, &p); err != nil {
			return "", nil, errBad("The access policy data is not valid: %v", err)
		}
		p.Name = strings.TrimSpace(p.Name)
		var prev AccessPolicyRes
		if old != nil {
			json.Unmarshal(old.Data, &prev)
			p.Auto = false
		}
		if p.Type == config.PolicySignIn {
			p.Users, p.Forward = nil, nil
			if p.SignIn == nil {
				p.SignIn = &config.SignInPolicy{}
			}
			f = append(f, m.cleanSignInPolicy(ctx, p.SignIn)...)
		} else {
			p.SignIn = nil
		}
		oldHash := map[string]string{}
		for _, u := range prev.Users {
			oldHash[u.Username] = u.Hash
		}
		for i := range p.Users {
			u := &p.Users[i]
			u.Username = strings.TrimSpace(u.Username)
			u.HasPassword = false
			switch {
			case u.Password != "":
				if len(u.Password) < 8 || len(u.Password) > 72 {
					f = append(f, fe(fmt.Sprintf("users[%d].password", i), "Use 8 to 72 characters."))
					continue
				}
				h, err := bcrypt.GenerateFromPassword([]byte(u.Password), 10)
				if err != nil {
					return "", nil, errBad("The password could not be stored.")
				}
				u.Hash, u.Password = string(h), ""
			case oldHash[u.Username] != "":
				u.Hash = oldHash[u.Username]
			default:
				f = append(f, fe(fmt.Sprintf("users[%d].password", i), "Enter a password for %s.", u.Username))
			}
		}
		if p.Users == nil {
			p.Users = []AccessUser{}
		}
		name, v = p.Name, &p
	case kindIPRule:
		var r IPRuleRes
		if err := json.Unmarshal(clean, &r); err != nil {
			return "", nil, errBad("The rule data is not valid: %v", err)
		}
		if r.ListID != "" {
			r.CIDR = ""
			if !m.listExists(ctx, r.ListID) {
				f = append(f, fe("listId", "This IP list does not exist."))
			}
		} else if pfx, err := config.ParseCIDR(r.CIDR); err != nil {
			f = append(f, fe("cidr", "Enter an IP address or a range like 203.0.113.0/24."))
		} else {
			r.CIDR = pfx.String()
		}
		if r.Action != "allow" && r.Action != "deny" {
			f = append(f, fe("action", "Choose allow or deny."))
		}
		if r.Action != "allow" {
			r.SkipFirewall = false
		}
		if r.SiteID != "" {
			// The rule of a deleted website can be changed for as long as the website runs.
			was, _ := oldDoc["siteId"].(string)
			if _, err := m.getResource(ctx, m.db, kindSite, r.SiteID); err != nil && was != r.SiteID {
				f = append(f, fe("siteId", "This site does not exist."))
			}
		}
		if r.ProfileID != "" {
			if r.SiteID != "" {
				f = append(f, fe("profileId", "Choose a website or a security profile, not both."))
			} else if _, err := m.getResource(ctx, m.db, kindProfile, r.ProfileID); err != nil {
				f = append(f, fe("profileId", "This security profile does not exist."))
			}
		}
		if r.Action != "deny" || r.SiteID != "" || r.ProfileID != "" {
			r.Drop = false
		}
		if r.ExpiresAt != nil && r.ExpiresAt.Before(time.Now()) {
			f = append(f, fe("expiresAt", "The end time is in the past."))
		}
		if len(r.Reason) > 300 {
			f = append(f, fe("reason", "Use at most 300 characters."))
		}
		if old == nil {
			r.CreatedBy = actor
		} else {
			var prev IPRuleRes
			json.Unmarshal(old.Data, &prev)
			r.CreatedBy = prev.CreatedBy
		}
		name, v = ipRuleName(&r), &r
	case kindDNS:
		var d DNSProviderRes
		if err := json.Unmarshal(clean, &d); err != nil {
			return "", nil, errBad("The provider data is not valid: %v", err)
		}
		d.Name = strings.TrimSpace(d.Name)
		checkDNSProvider(&d, &f)
		name, v = d.Name, &d
	case kindChannel:
		var c ChannelRes
		if err := json.Unmarshal(clean, &c); err != nil {
			return "", nil, errBad("The channel data is not valid: %v", err)
		}
		c.Name = strings.TrimSpace(c.Name)
		switch c.MinSeverity {
		case "":
			c.MinSeverity = "warning"
		case "info", "warning", "critical":
		default:
			f = append(f, fe("minSeverity", "Choose info, warning or critical."))
		}
		if c.Kinds == nil {
			c.Kinds = []string{}
		}
		switch c.Type {
		case "smtp":
			c.Ntfy, c.Webhook = nil, nil
			if c.SMTP == nil || c.SMTP.Host == "" {
				f = append(f, fe("smtp.host", "Enter the mail server."))
				break
			}
			if c.SMTP.Port == 0 {
				c.SMTP.Port = 587
			}
			if c.SMTP.Security == "" {
				c.SMTP.Security = "starttls"
			}
			if c.SMTP.Security != "starttls" && c.SMTP.Security != "tls" && c.SMTP.Security != "none" {
				f = append(f, fe("smtp.security", "Choose starttls, tls or none."))
			}
			if !strings.Contains(c.SMTP.From, "@") || strings.ContainsAny(c.SMTP.From, "\r\n") {
				f = append(f, fe("smtp.from", "Enter the sender address."))
			}
			if len(c.SMTP.To) == 0 {
				f = append(f, fe("smtp.to", "Enter at least one recipient."))
			}
			for i, to := range c.SMTP.To {
				if !strings.Contains(to, "@") || strings.ContainsAny(to, "\r\n,; ") {
					f = append(f, fe(fmt.Sprintf("smtp.to[%d]", i), "This is not an email address."))
				}
			}
		case "ntfy":
			c.SMTP, c.Webhook = nil, nil
			if c.Ntfy == nil || !httpURL(c.Ntfy.URL) {
				f = append(f, fe("ntfy.url", "Enter the address of the ntfy server."))
			} else if c.Ntfy.Topic == "" || strings.ContainsAny(c.Ntfy.Topic, "/ ?#") {
				f = append(f, fe("ntfy.topic", "Enter the topic name."))
			}
		case "webhook":
			c.SMTP, c.Ntfy = nil, nil
			if c.Webhook == nil || !httpURL(c.Webhook.URL) {
				f = append(f, fe("webhook.url", "Enter an http:// or https:// address."))
			}
		default:
			f = append(f, fe("type", "Choose smtp, ntfy or webhook."))
		}
		name, v = c.Name, &c
	}
	if def.kind != kindIPRule && (name == "" || len(name) > 100) {
		f = append(f, fe("name", "Enter a name (up to 100 characters)."))
	}
	if len(f) > 0 {
		return "", nil, errInvalid(f, "Check the marked fields.")
	}
	out, _ = json.Marshal(v)
	return name, out, nil
}

func httpURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// sameServer says whether two addresses lead to the same server: scheme, name and port are the same. A stored
// secret goes along only then. Addresses that other programs may read in another way are the same only when
// nothing in them changed.
func sameServer(a, b string) bool {
	if a == b {
		return a != ""
	}
	server := func(s string) string {
		u, err := url.Parse(s)
		if err != nil || u.Hostname() == "" || strings.ContainsAny(s, "\\@#") {
			return ""
		}
		port := u.Port()
		if port == "" {
			port = map[string]string{"http": "80", "https": "443"}[u.Scheme]
		}
		return u.Scheme + "://" + net.JoinHostPort(strings.ToLower(u.Hostname()), port)
	}
	s := server(a)
	return s != "" && s == server(b)
}

func safeRef(s string) bool {
	if s == "" || len(s) > 200 || strings.HasPrefix(s, "-") || strings.Contains(s, "..") {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == '_' || r == '/') {
			return false
		}
	}
	return true
}

// usedBy lists what refers to an object, so it is not deleted from under them.
func (m *Manager) usedBy(ctx context.Context, kind, id string) []string {
	var out []string
	sites, _ := listRes[SiteRes](m, ctx, kindSite)
	for _, s := range sites {
		hit := false
		switch kind {
		case kindProfile:
			hit = s.ProfileID == id
		case kindPolicy:
			hit = s.AccessPolicyID == id
		case kindDNS:
			hit = s.DNSProviderID == id
		}
		for _, r := range s.Routes {
			switch kind {
			case kindPool:
				hit = hit || (r.Action.Proxy != nil && r.Action.Proxy.PoolID == id)
			case kindProfile:
				hit = hit || r.ProfileID == id
			case kindPolicy:
				hit = hit || r.AccessPolicyID == id
			}
		}
		if hit {
			out = append(out, "site "+s.Name)
		}
	}
	if kind == kindDNS {
		reds, _ := listRes[RedirectRes](m, ctx, kindRedirect)
		for _, r := range reds {
			if r.DNSProviderID == id {
				out = append(out, "redirect "+r.Name)
			}
		}
		if m.dnsSettings(ctx).Cloudflare.ProviderID == id {
			out = append(out, "the page DNS records")
		}
	}
	if kind == kindSite || kind == kindProfile {
		rules, _ := listRes[IPRuleRes](m, ctx, kindIPRule)
		n := 0
		for _, r := range rules {
			if kind == kindSite && r.SiteID == id || kind == kindProfile && r.ProfileID == id {
				n++
			}
		}
		if n > 0 {
			out = append(out, fmt.Sprintf("%d IP rules", n))
		}
	}
	sort.Strings(out)
	return out
}

// ---- API ----

type resourceInput struct {
	Version int             `json:"version"`
	Data    json.RawMessage `json:"data"`
	// CopyRulesFrom is another website, whose IP rules this one gets too, in the same step.
	CopyRulesFrom string `json:"copyRulesFrom"`
}

// mayChange says whether somebody who is no administrator may save an object: not one that leads to the
// console or would (keepsConsole), and not at a name of the console (keepsConsoleNames). data is what will
// be stored, and never what was sent: the two can be read in different ways.
func (m *Manager) mayChange(ctx context.Context, def *kindDef, id string, data json.RawMessage) *apiError {
	if ae := m.keepsConsole(ctx, def, id, data); ae != nil || def.kind != kindSite && def.kind != kindRedirect {
		return ae
	}
	draft, err := m.loadDraft(ctx, m.db)
	if err != nil {
		return errNoConfig
	}
	return m.keepsConsoleNames(ctx, &Dump{Resources: map[string][]DumpRes{def.kind: {{ID: id, Data: data}}, kindPool: draft.Resources[kindPool]}})
}

var errNoConfig = &apiError{Status: 500, Code: "internal", Message: "The configuration could not be read."}

// keepsConsole refuses somebody who is no administrator to create, change or delete a website that leads
// to the console, or would, and the pools and access policies of one. data is nil for a deletion.
func (m *Manager) keepsConsole(ctx context.Context, def *kindDef, id string, data json.RawMessage) *apiError {
	if def.kind == kindStream {
		return m.keepsForwards(ctx, id, data)
	}
	if def.kind != kindSite && def.kind != kindPool && def.kind != kindPolicy {
		return nil
	}
	draft, err := m.loadDraft(ctx, m.db)
	if err != nil {
		return errNoConfig
	}
	here := map[question]bool{}
	kept := func() bool {
		w := m.waysOf(draft, here)
		w.ask(ctx, def.kind, id)
		return w.keeps(def.kind, id)
	}
	no := kept()
	already := no
	if !no && data != nil {
		draft.put(def.kind, DumpRes{ID: id, Data: data})
		no = kept()
	}
	switch {
	case !no:
		return nil
	case def.kind == kindPool:
		return errForbidden("This pool leads to the console or belongs to a website that does. Only an administrator can create, change or delete it.")
	case def.kind == kindPolicy:
		return errForbidden("This access policy belongs to a website that leads to the console, or to the sign-in page. Only an administrator can change or delete it.")
	case data == nil:
		return errForbidden("Only an administrator can remove the sign-in page or the address of the console.")
	case already:
		return errForbidden("This website leads to the console or is its sign-in page. Only an administrator can change it.")
	}
	return errForbidden("Only an administrator can open the console through a website or set up the sign-in page.")
}

// tcpForwards are the streams that a browser can reach. Browsers send the cookies of a name to every port, so
// over plain HTTP whoever gets such a connection also gets the console's cookies: Wabby cannot take them out.
func tcpForwards(list []DumpRes) map[string]StreamRes {
	out := map[string]StreamRes{}
	for _, r := range list {
		var s StreamRes
		if json.Unmarshal(r.Data, &s) != nil || s.Protocol != "udp" {
			out[r.ID] = s
		}
	}
	return out
}

// sameForwards says whether two configurations have the same TCP streams.
func sameForwards(a, b *Dump) bool {
	return reflect.DeepEqual(tcpForwards(a.Resources[kindStream]), tcpForwards(b.Resources[kindStream]))
}

// keepsForwards refuses somebody who is no administrator to create, change or delete a TCP stream.
func (m *Manager) keepsForwards(ctx context.Context, id string, data json.RawMessage) *apiError {
	draft, err := m.loadDraft(ctx, m.db)
	if err != nil {
		return errNoConfig
	}
	_, no := tcpForwards(draft.Resources[kindStream])[id]
	if no || data != nil && len(tcpForwards([]DumpRes{{ID: id, Data: data}})) > 0 {
		return errForbidden("Only an administrator can create, change or delete a TCP stream. Whoever gets its connections could get the console's cookies.")
	}
	return nil
}

// keepsFiles refuses somebody who is no administrator a change of the files of a website that leads to
// the console, in the draft or running: they would be pages at a name of the console.
func (c *ctx) keepsFiles(id string) *apiError {
	if c.role() == roleAdmin {
		return nil
	}
	ctx := c.r.Context()
	draft, err := c.m.loadDraft(ctx, c.m.db)
	if err != nil {
		return errNoConfig
	}
	run, err := c.m.runningDump(ctx)
	if err != nil {
		return errNoConfig
	}
	here := map[question]bool{}
	for _, d := range []*Dump{draft, run} {
		w := c.m.waysOf(d, here)
		if w.ask(ctx, kindSite, id); w.keeps(kindSite, id) {
			return errForbidden("This website leads to the console or is its sign-in page. Only an administrator can change its files.")
		}
	}
	return nil
}

func (m *Manager) resourceRoutes() {
	for i := range kinds {
		def := &kinds[i]
		write := roleOperator
		check := func(c *ctx) func(string, json.RawMessage) *apiError {
			if c.role() == roleAdmin {
				return nil
			}
			return func(id string, data json.RawMessage) *apiError {
				if data == nil { // a deletion
					return m.keepsConsole(c.r.Context(), def, id, nil)
				}
				return m.mayChange(c.r.Context(), def, id, data)
			}
		}
		if def.kind == kindDNS || def.kind == kindChannel {
			write = roleAdmin
		}
		m.route("GET", "/"+def.path, roleViewer, def.label, "List", func(c *ctx) error {
			rs, err := m.listResources(c.r.Context(), m.db, def.kind)
			if err != nil {
				return err
			}
			for i := range rs {
				rs[i].Data = redactFor(c.role(), def, rs[i].Data)
			}
			return c.ok(rs)
		})
		m.route("GET", "/"+def.path+"/{id}", roleViewer, def.label, "Get one", func(c *ctx) error {
			r, err := m.getResource(c.r.Context(), m.db, def.kind, c.param("id"))
			if err != nil {
				return err
			}
			r.Data = redactFor(c.role(), def, r.Data)
			return c.ok(r)
		})
		m.route("POST", "/"+def.path, write, def.label, "Create", func(c *ctx) error {
			var in resourceInput
			if err := c.bind(&in); err != nil {
				return err
			}
			r, ae := m.saveResource(c.r.Context(), def, "", in, c.actor(), check(c))
			if ae != nil {
				return ae
			}
			c.audit(def.kind+".create", def.kind, r.ID, r.Name, def.label+" created")
			r.Data = redactFor(c.role(), def, r.Data)
			return c.json(201, r)
		})
		m.route("PUT", "/"+def.path+"/{id}", write, def.label, "Change", func(c *ctx) error {
			var in resourceInput
			if err := c.bind(&in); err != nil {
				return err
			}
			r, ae := m.saveResource(c.r.Context(), def, c.param("id"), in, c.actor(), check(c))
			if ae != nil {
				return ae
			}
			c.audit(def.kind+".update", def.kind, r.ID, r.Name, def.label+" changed")
			r.Data = redactFor(c.role(), def, r.Data)
			return c.ok(r)
		})
		m.route("DELETE", "/"+def.path+"/{id}", write, def.label, "Delete", func(c *ctx) error {
			r, ae := m.deleteResource(c.r.Context(), def, c.param("id"), c.query("deleteFiles") == "1", check(c))
			if ae != nil {
				return ae
			}
			c.audit(def.kind+".delete", def.kind, r.ID, r.Name, def.label+" deleted")
			return c.noContent()
		})
	}
}

// saveResource creates (id empty) or changes an object after checking the whole draft. check, if it is not
// nil, says whether the person may save what comes out of it.
func (m *Manager) saveResource(ctx context.Context, def *kindDef, id string, in resourceInput, actor string, check func(id string, data json.RawMessage) *apiError) (*Resource, *apiError) {
	m.editMu.Lock()
	defer m.editMu.Unlock()
	var old *Resource
	if id != "" {
		var err error
		if old, err = m.getResource(ctx, m.db, def.kind, id); err != nil {
			return nil, errMissing
		}
		if in.Version != 0 && in.Version != old.Version {
			return nil, errConflict("Someone else changed this %s in the meantime. Reload it and apply your change again.", strings.ToLower(def.label))
		}
	} else {
		id = newID()
	}
	name, data, ae := m.prepare(ctx, def, id, in.Data, old, actor)
	if ae != nil {
		return nil, ae
	}
	if check != nil {
		if ae := check(id, data); ae != nil {
			return nil, ae
		}
	}
	if def.published {
		d, err := m.loadDraft(ctx, m.db)
		if err != nil {
			return nil, &apiError{Status: 500, Code: "internal", Message: "The configuration could not be read."}
		}
		d.put(def.kind, DumpRes{ID: id, Name: name, Data: data})
		if ae := m.checkDump(d); ae != nil {
			return nil, ae
		}
	}
	from := in.CopyRulesFrom
	if from != "" {
		if _, err := m.getResource(ctx, m.db, kindSite, from); def.kind != kindSite || err != nil {
			return nil, errInvalid([]fieldError{{"copyRulesFrom", "This website does not exist."}}, "The IP rules cannot be copied.")
		}
	}
	t := now()
	err := m.tx(ctx, func(tx *sql.Tx) error {
		if old == nil {
			if _, err := tx.ExecContext(ctx, "INSERT INTO resources (kind, id, name, data, version, created_at, updated_at) VALUES (?, ?, ?, ?, 1, ?, ?)",
				def.kind, id, name, string(data), t, t); err != nil {
				return err
			}
		} else if _, err := tx.ExecContext(ctx, "UPDATE resources SET name = ?, data = ?, version = version + 1, updated_at = ? WHERE kind = ? AND id = ?",
			name, string(data), t, def.kind, id); err != nil {
			return err
		}
		if from != "" && from != id {
			return m.copyRules(ctx, tx, from, id, actor)
		}
		return nil
	})
	if isUnique(err) {
		return nil, errInvalid([]fieldError{{"name", "This name is already used."}}, "This name is already used.")
	}
	if err != nil {
		m.log.Error("cannot save", "kind", def.kind, "error", err.Error())
		return nil, &apiError{Status: 500, Code: "internal", Message: "The change could not be saved."}
	}
	// A website that only passes requests on has no files; its folder is made when it gets some.
	if def.kind == kindSite && siteUsesFiles(data) {
		if err := m.initSiteFiles(ctx, id, actor); err != nil {
			m.log.Error("cannot create the site folder", "site", id, "error", err.Error())
		}
	}
	if def.kind == kindSite {
		m.dropUnusedAuto(ctx)
	}
	if from != "" {
		m.afterChange(kindIPRule)
	}
	m.afterChange(def.kind)
	r, _ := m.getResource(ctx, m.db, def.kind, id)
	return r, nil
}

func (m *Manager) deleteResource(ctx context.Context, def *kindDef, id string, deleteFiles bool, check func(id string, data json.RawMessage) *apiError) (*Resource, *apiError) {
	m.editMu.Lock()
	defer m.editMu.Unlock()
	if check != nil {
		if ae := check(id, nil); ae != nil {
			return nil, ae
		}
	}
	old, err := m.getResource(ctx, m.db, def.kind, id)
	if err != nil {
		return nil, errMissing
	}
	if def.kind != kindSite {
		if users := m.usedBy(ctx, def.kind, id); len(users) > 0 {
			return nil, errConflict("%s \"%s\" is still used by %s.", def.label, old.Name, strings.Join(users, ", "))
		}
	}
	if def.published {
		d, err := m.loadDraft(ctx, m.db)
		if err != nil {
			return nil, &apiError{Status: 500, Code: "internal", Message: "The configuration could not be read."}
		}
		d.remove(def.kind, id)
		if ae := m.checkDump(d); ae != nil {
			return nil, ae
		}
	}
	if _, err := m.db.ExecContext(ctx, "DELETE FROM resources WHERE kind = ? AND id = ?", def.kind, id); err != nil {
		return nil, &apiError{Status: 500, Code: "internal", Message: "The object could not be deleted."}
	}
	if def.kind == kindSite {
		// IP rules of the site go with it, once it is gone from the running configuration too; its files
		// only when asked.
		m.dropOrphanRules(ctx)
		if deleteFiles && validID(id) {
			// The folder is removed once the deletion is published: until then the running
			// website still serves it. A website that was never published loses it at once.
			m.db.ExecContext(ctx, "INSERT INTO site_folders (site_id, folder, remove) VALUES (?, ?, 1) ON CONFLICT (site_id) DO UPDATE SET remove = 1", id, m.siteFolder(id))
			if m.freeFolderNames(ctx) {
				m.reapply(ctx)
			}
		} else {
			// Files kept: the folder stays as it is and its name is free for a new website.
			m.db.ExecContext(ctx, "DELETE FROM releases WHERE site_id = ?", id)
			m.db.ExecContext(ctx, "DELETE FROM site_folders WHERE site_id = ?", id)
		}
	}
	if def.kind == kindSite {
		m.dropUnusedAuto(ctx)
	}
	m.afterChange(def.kind)
	return old, nil
}

// dropOrphanRules deletes the IP rules of websites that are neither in the draft nor running. IP rules
// act at once, so those of a deleted website stay until that is published: it is open until then, and
// comes back when the draft is discarded.
func (m *Manager) dropOrphanRules(ctx context.Context) {
	draft, err := m.loadDraft(ctx, m.db)
	run := &Dump{}
	if err == nil {
		run, err = m.runningDump(ctx)
	}
	var rules []Resource
	if err == nil {
		rules, err = m.listResources(ctx, m.db, kindIPRule)
	}
	if err != nil {
		m.log.Error("cannot look for IP rules of deleted websites", "error", err.Error())
		return
	}
	for _, r := range rules {
		var ir IPRuleRes
		if json.Unmarshal(r.Data, &ir) != nil || ir.SiteID == "" || draft.has(kindSite, ir.SiteID) || run.has(kindSite, ir.SiteID) {
			continue
		}
		if _, err := m.db.ExecContext(ctx, "DELETE FROM resources WHERE kind = ? AND id = ?", kindIPRule, r.ID); err != nil {
			m.log.Error("cannot delete an IP rule of a deleted website", "error", err.Error())
		}
		m.rulesDirty.Store(true)
	}
}

// ipRuleName is also what tells two rules apart.
func ipRuleName(r *IPRuleRes) string {
	target := r.CIDR
	if r.ListID != "" {
		target = "list:" + r.ListID
	}
	return strings.TrimSpace(target + " " + r.Action + " " + r.SiteID + r.ProfileID)
}

func ruleOver(r *IPRuleRes) bool { return r.ExpiresAt != nil && r.ExpiresAt.Before(time.Now()) }

// copyRules gives a website the IP rules of another one that it does not have yet. Rules that have
// ended stay behind.
func (m *Manager) copyRules(ctx context.Context, q querier, from, to, actor string) error {
	rules, err := m.listResources(ctx, q, kindIPRule)
	if err != nil {
		return err
	}
	t := now()
	for _, r := range rules {
		var ir IPRuleRes
		if err := json.Unmarshal(r.Data, &ir); err != nil {
			return err
		}
		if ir.SiteID == to && ruleOver(&ir) { // it would only be in the way
			if _, err := q.ExecContext(ctx, "DELETE FROM resources WHERE kind = ? AND id = ?", kindIPRule, r.ID); err != nil {
				return err
			}
		}
	}
	for _, r := range rules {
		var ir IPRuleRes
		if err := json.Unmarshal(r.Data, &ir); err != nil {
			return err
		}
		if ir.SiteID != from || ruleOver(&ir) {
			continue
		}
		ir.ID, ir.SiteID, ir.CreatedBy = newID(), to, actor
		if _, err := q.ExecContext(ctx, `INSERT INTO resources (kind, id, name, data, version, created_at, updated_at) VALUES (?, ?, ?, ?, 1, ?, ?)
			ON CONFLICT (kind, name) DO NOTHING`, kindIPRule, ir.ID, ipRuleName(&ir), mustJSON(ir), t, t); err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) afterChange(kind string) {
	switch kind {
	case kindIPRule:
		m.rulesDirty.Store(true)
		m.kick()
	case kindSite, kindRedirect:
		m.hub.publish("config", nil)
	default:
		m.hub.publish("config", nil)
	}
}

// siteUsesFiles says whether a website serves files Wabby keeps for it (a static or PHP route on
// the site folder). initSiteFiles does nothing when the folder is already there.
func siteUsesFiles(data []byte) bool {
	var s SiteRes
	if json.Unmarshal(data, &s) != nil {
		return true
	}
	for _, rt := range s.Routes {
		if a := rt.Action.Static; a != nil && strings.HasPrefix(a.Root, managedRoot) {
			return true
		}
		if a := rt.Action.FastCGI; a != nil && strings.HasPrefix(a.Root, managedRoot) {
			return true
		}
	}
	return false
}

func validID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

// sameConsoleSites says whether two configurations have the same websites that lead to the console or
// are the sign-in page, with the same pools and access policies. An import by somebody who is no
// administrator must not change them: visitors type their passwords there. here has the answers of
// servers that were asked before.
func (m *Manager) sameConsoleSites(ctx context.Context, here map[question]bool, a, b *Dump) bool {
	list := func(d *Dump) map[string]any {
		out, w := map[string]any{}, m.waysOf(d, here)
		w.ask(ctx, "", "")
		for _, kind := range []string{kindSite, kindPool, kindPolicy} {
			for _, r := range d.Resources[kind] {
				if !w.keeps(kind, r.ID) {
					continue
				}
				var v any
				json.Unmarshal(r.Data, &v)
				if p, ok := v.(map[string]any); ok && kind == kindPolicy {
					delete(p, "auto") // an import takes it away
				}
				out[kind+" "+r.ID] = v
			}
		}
		return out
	}
	was, is := list(a), list(b)
	// A website that was one of them and is something else now is missing in is, so it counts too.
	return reflect.DeepEqual(was, is)
}

// keepsConsoleSites refuses a change of the whole draft by somebody who is no administrator when
// it would change the sign-in page or the address of the console, against the draft or against
// what is running.
func (m *Manager) keepsConsoleSites(c *ctx, d *Dump) *apiError {
	if c.role() == roleAdmin {
		return nil
	}
	here := map[question]bool{}
	no := errForbidden("This changes the sign-in page or the address of the console. Only an administrator can do that.")
	noForward := errForbidden("This changes a TCP stream. Only an administrator can do that.")
	cur, err := m.loadDraft(c.r.Context(), m.db)
	switch {
	case err != nil || !m.sameConsoleSites(c.r.Context(), here, cur, d):
		return no
	case !sameForwards(cur, d):
		return noForward
	}
	if rev, err := m.activeRevision(c.r.Context()); err == nil && rev != nil {
		run, err := rev.load()
		switch {
		case err != nil || !m.sameConsoleSites(c.r.Context(), here, run, d):
			return no
		case !sameForwards(run, d):
			return noForward
		}
	}
	return m.keepsConsoleNames(c.r.Context(), d)
}

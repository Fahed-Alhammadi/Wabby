package manager

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/fahed-alhammadi/wabby/internal/config"
)

// Importers read the configuration of another proxy and propose Wabby objects. Nothing is
// created until the administrator has seen the report; whatever cannot be carried over is
// listed instead of being dropped silently.

type importItem struct {
	Kind  string   `json:"kind"`
	Ref   string   `json:"ref"` // name other items use to point at this one
	Name  string   `json:"name"`
	Data  any      `json:"data"`
	Notes []string `json:"notes"`
}

type importReport struct {
	Source   string       `json:"source"`
	Items    []importItem `json:"items"`
	Warnings []string     `json:"warnings"`
}

func (r *importReport) warn(format string, a ...any) {
	r.Warnings = append(r.Warnings, fmt.Sprintf(format, a...))
}

func (r *importReport) pool(ref, name string, urls []string) {
	for _, it := range r.Items {
		if it.Kind == kindPool && it.Ref == ref {
			return
		}
	}
	p := config.Pool{Name: name, Strategy: "round_robin"}
	for _, u := range urls {
		p.Upstreams = append(p.Upstreams, config.Upstream{URL: u, Weight: 1})
	}
	r.Items = append(r.Items, importItem{Kind: kindPool, Ref: ref, Name: name, Data: p, Notes: []string{}})
}

func proxyRouteTo(path, poolRef string) config.Route {
	return config.Route{Name: path, Match: config.Match{Path: path, PathType: config.PathPrefix},
		Action: config.Action{Type: config.ActionProxy, Proxy: &config.ProxyAction{PoolID: "ref:" + poolRef}}}
}

// ---- Nginx Proxy Manager ----

type npmHost struct {
	DomainNames    []string `json:"domain_names"`
	ForwardScheme  string   `json:"forward_scheme"`
	ForwardHost    string   `json:"forward_host"`
	ForwardPort    int      `json:"forward_port"`
	CertificateID  any      `json:"certificate_id"`
	SSLForced      any      `json:"ssl_forced"`
	HSTSEnabled    any      `json:"hsts_enabled"`
	HSTSSubdomains any      `json:"hsts_subdomains"`
	BlockExploits  any      `json:"block_exploits"`
	AccessListID   any      `json:"access_list_id"`
	AdvancedConfig string   `json:"advanced_config"`
	CachingEnabled any      `json:"caching_enabled"`
	Enabled        any      `json:"enabled"`
	Locations      []struct {
		Path           string `json:"path"`
		ForwardScheme  string `json:"forward_scheme"`
		ForwardHost    string `json:"forward_host"`
		ForwardPort    int    `json:"forward_port"`
		AdvancedConfig string `json:"advanced_config"`
	} `json:"locations"`
	// redirection hosts
	ForwardDomainName string `json:"forward_domain_name"`
	ForwardHTTPCode   int    `json:"forward_http_code"`
	PreservePath      any    `json:"preserve_path"`
}

func truthy(v any) bool {
	switch t := v.(type) {
	case bool:
		return t
	case float64:
		return t != 0
	case string:
		return t != "" && t != "0" && t != "false"
	}
	return false
}

func importNPM(content string) (*importReport, error) {
	rep := &importReport{Source: "npm", Items: []importItem{}, Warnings: []string{}}
	var doc struct {
		ProxyHosts       []npmHost `json:"proxy_hosts"`
		RedirectionHosts []npmHost `json:"redirection_hosts"`
	}
	trim := strings.TrimSpace(content)
	if strings.HasPrefix(trim, "[") {
		if err := json.Unmarshal([]byte(trim), &doc.ProxyHosts); err != nil {
			return nil, fmt.Errorf("the text is not the JSON list of proxy hosts: %v", err)
		}
	} else if err := json.Unmarshal([]byte(trim), &doc); err != nil {
		return nil, fmt.Errorf("the text is not valid JSON: %v", err)
	}
	for _, h := range doc.ProxyHosts {
		if len(h.DomainNames) == 0 {
			continue
		}
		if h.ForwardDomainName != "" && h.ForwardHost == "" {
			doc.RedirectionHosts = append(doc.RedirectionHosts, h)
			continue
		}
		name := h.DomainNames[0]
		scheme := h.ForwardScheme
		if scheme == "" {
			scheme = "http"
		}
		rep.pool(name, name, []string{fmt.Sprintf("%s://%s:%d", scheme, h.ForwardHost, h.ForwardPort)})
		tls := truthy(h.CertificateID)
		s := SiteRes{Name: name, Enabled: h.Enabled == nil || truthy(h.Enabled), Type: "proxy", Domains: h.DomainNames, AccessLog: true,
			TLS: config.SiteTLS{Enabled: tls, RedirectHTTP: tls && truthy(h.SSLForced)}, CertMode: "auto", ACMEChallenge: "http-01"}
		if tls && truthy(h.HSTSEnabled) {
			s.TLS.HSTS = &config.HSTS{MaxAgeSec: 31536000, IncludeSubdomains: truthy(h.HSTSSubdomains)}
		}
		notes := []string{}
		if truthy(h.BlockExploits) {
			s.ProfileID = "balanced"
			notes = append(notes, "\"Block common exploits\" becomes the Balanced security profile.")
		}
		for i, l := range h.Locations {
			if l.Path == "" || l.ForwardHost == "" {
				continue
			}
			ls := l.ForwardScheme
			if ls == "" {
				ls = "http"
			}
			ref := fmt.Sprintf("%s-loc%d", name, i+1)
			rep.pool(ref, name+" "+l.Path, []string{fmt.Sprintf("%s://%s:%d", ls, l.ForwardHost, l.ForwardPort)})
			s.Routes = append(s.Routes, proxyRouteTo(l.Path, ref))
			if strings.TrimSpace(l.AdvancedConfig) != "" {
				notes = append(notes, "Custom Nginx configuration of location "+l.Path+" was not carried over.")
			}
		}
		s.Routes = append(s.Routes, proxyRouteTo("/", name))
		if truthy(h.AccessListID) {
			notes = append(notes, "The access list was not carried over. Create an access policy and assign it to this site.")
		}
		if strings.TrimSpace(h.AdvancedConfig) != "" {
			notes = append(notes, "Custom Nginx configuration was not carried over. Check whether it is still needed.")
		}
		if truthy(h.CachingEnabled) {
			notes = append(notes, "Asset caching by the proxy is not carried over; browsers still cache by the upstream's headers.")
		}
		if tls {
			notes = append(notes, "A new certificate is requested from Let's Encrypt once the domain points to Wabby.")
		}
		rep.Items = append(rep.Items, importItem{Kind: kindSite, Ref: name, Name: name, Data: s, Notes: notes})
	}
	for _, h := range doc.RedirectionHosts {
		if len(h.DomainNames) == 0 || h.ForwardDomainName == "" {
			continue
		}
		scheme := h.ForwardScheme
		if scheme == "" || scheme == "auto" || scheme == "$scheme" {
			scheme = "https"
		}
		code := h.ForwardHTTPCode
		if code != 301 && code != 302 && code != 307 && code != 308 {
			code = 301
		}
		tls := truthy(h.CertificateID)
		r := RedirectRes{Name: h.DomainNames[0], Enabled: h.Enabled == nil || truthy(h.Enabled), Domains: h.DomainNames,
			To: scheme + "://" + h.ForwardDomainName, Code: code, PreservePath: truthy(h.PreservePath), PreserveQuery: true, TLS: tls,
			CertMode: "auto", ACMEChallenge: "http-01"}
		rep.Items = append(rep.Items, importItem{Kind: kindRedirect, Ref: r.Name, Name: r.Name, Data: r, Notes: []string{}})
	}
	if len(rep.Items) == 0 {
		rep.warn("No proxy or redirection hosts were found in the text.")
	}
	return rep, nil
}

// ---- Traefik (dynamic file configuration) ----

var (
	traefikHostRe = regexp.MustCompile("Host\\(([^)]*)\\)")
	traefikPathRe = regexp.MustCompile("(PathPrefix|Path)\\(([^)]*)\\)")
	traefikArgRe  = regexp.MustCompile("[`\"']([^`\"']+)[`\"']")
	traefikOther  = regexp.MustCompile(`\b(HostRegexp|Headers|HeadersRegexp|Query|QueryRegexp|Method|ClientIP|PathRegexp)\(`)
)

func importTraefik(content string) (*importReport, error) {
	rep := &importReport{Source: "traefik", Items: []importItem{}, Warnings: []string{}}
	var doc struct {
		HTTP struct {
			Routers map[string]struct {
				Rule        string   `yaml:"rule"`
				Service     string   `yaml:"service"`
				TLS         any      `yaml:"tls"`
				Middlewares []string `yaml:"middlewares"`
			} `yaml:"routers"`
			Services map[string]struct {
				LoadBalancer struct {
					Servers []struct {
						URL string `yaml:"url"`
					} `yaml:"servers"`
					Sticky any `yaml:"sticky"`
				} `yaml:"loadBalancer"`
			} `yaml:"services"`
		} `yaml:"http"`
		TCP any `yaml:"tcp"`
		UDP any `yaml:"udp"`
	}
	if err := yaml.Unmarshal([]byte(content), &doc); err != nil {
		return nil, fmt.Errorf("the text is not valid YAML: %v", err)
	}
	if doc.TCP != nil || doc.UDP != nil {
		rep.warn("TCP and UDP routers are not imported. Create them under Streams.")
	}
	sites := map[string]*SiteRes{}
	notes := map[string][]string{}
	names := make([]string, 0, len(doc.HTTP.Routers))
	for n := range doc.HTTP.Routers {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		rt := doc.HTTP.Routers[n]
		var hosts []string
		for _, mt := range traefikHostRe.FindAllStringSubmatch(rt.Rule, -1) {
			for _, a := range traefikArgRe.FindAllStringSubmatch(mt[1], -1) {
				hosts = append(hosts, strings.ToLower(a[1]))
			}
		}
		if len(hosts) == 0 {
			rep.warn("Router %s has no Host rule and was skipped.", n)
			continue
		}
		svcName := strings.TrimSuffix(rt.Service, "@file")
		svc, ok := doc.HTTP.Services[svcName]
		if !ok || len(svc.LoadBalancer.Servers) == 0 {
			rep.warn("Router %s points to service %s, which has no servers in this file. It was skipped.", n, rt.Service)
			continue
		}
		var urls []string
		for _, s := range svc.LoadBalancer.Servers {
			urls = append(urls, s.URL)
		}
		rep.pool(svcName, svcName, urls)
		sort.Strings(hosts)
		key := strings.Join(hosts, ",")
		s := sites[key]
		if s == nil {
			s = &SiteRes{Name: hosts[0], Enabled: true, Type: "proxy", Domains: hosts, AccessLog: true, CertMode: "auto", ACMEChallenge: "http-01"}
			sites[key] = s
		}
		if rt.TLS != nil {
			s.TLS.Enabled, s.TLS.RedirectHTTP = true, true
		}
		p, ptype := "/", config.PathPrefix
		if mt := traefikPathRe.FindStringSubmatch(rt.Rule); mt != nil {
			if a := traefikArgRe.FindStringSubmatch(mt[2]); a != nil {
				p = a[1]
				if mt[1] == "Path" {
					ptype = config.PathExact
				}
			}
		}
		route := proxyRouteTo(p, svcName)
		route.Match.PathType, route.Name = ptype, n
		s.Routes = append(s.Routes, route)
		if len(rt.Middlewares) > 0 {
			notes[key] = append(notes[key], fmt.Sprintf("Middlewares of router %s (%s) were not carried over.", n, strings.Join(rt.Middlewares, ", ")))
		}
		if traefikOther.MatchString(rt.Rule) {
			notes[key] = append(notes[key], fmt.Sprintf("Router %s uses matchers Wabby does not import (rule: %s). Only host and path were kept.", n, rt.Rule))
		}
	}
	keys := make([]string, 0, len(sites))
	for k := range sites {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		ns := notes[k]
		if ns == nil {
			ns = []string{}
		}
		rep.Items = append(rep.Items, importItem{Kind: kindSite, Ref: sites[k].Name, Name: sites[k].Name, Data: *sites[k], Notes: ns})
	}
	if len(rep.Items) == 0 {
		rep.warn("No HTTP routers were found. Paste a dynamic configuration file (http.routers and http.services).")
	}
	return rep, nil
}

// ---- Caddyfile ----

type caddyBlock struct {
	addrs []string
	lines [][]string
	subs  []caddySub
}

type caddySub struct {
	head  []string
	lines [][]string
}

func caddyFields(line string) []string {
	var out []string
	var cur strings.Builder
	quote := byte(0)
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
		}
	}
	for i := 0; i < len(line); i++ {
		ch := line[i]
		switch {
		case quote != 0:
			if ch == quote {
				quote = 0
			} else {
				cur.WriteByte(ch)
			}
		case ch == '"' || ch == '`':
			quote = ch
		case ch == '#' && cur.Len() == 0:
			flush()
			return out
		case ch == ' ' || ch == '\t':
			flush()
		default:
			cur.WriteByte(ch)
		}
	}
	flush()
	return out
}

func parseCaddy(content string) ([]caddyBlock, []string) {
	var blocks []caddyBlock
	var warnings []string
	var cur *caddyBlock
	var sub *caddySub
	depth := 0
	for _, raw := range strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n") {
		f := caddyFields(strings.TrimSpace(raw))
		if len(f) == 0 {
			continue
		}
		opens := f[len(f)-1] == "{"
		if opens {
			f = f[:len(f)-1]
		}
		if len(f) == 1 && f[0] == "}" {
			depth--
			switch depth {
			case 0:
				if cur != nil {
					blocks = append(blocks, *cur)
				}
				cur = nil
			case 1:
				if cur != nil && sub != nil {
					cur.subs = append(cur.subs, *sub)
				}
				sub = nil
			}
			continue
		}
		switch depth {
		case 0:
			if !opens {
				// one-line site: "example.com" followed by directives is not valid without a block
				warnings = append(warnings, "Line outside of a site block was ignored: "+strings.Join(f, " "))
				continue
			}
			cur = &caddyBlock{}
			for _, a := range f {
				for _, p := range strings.Split(a, ",") {
					if p = strings.TrimSpace(p); p != "" {
						cur.addrs = append(cur.addrs, p)
					}
				}
			}
			depth = 1
		case 1:
			if opens {
				sub = &caddySub{head: f}
				depth = 2
			} else if cur != nil {
				cur.lines = append(cur.lines, f)
			}
		default:
			if opens {
				depth++
			} else if depth == 2 && sub != nil {
				sub.lines = append(sub.lines, f)
			}
		}
	}
	return blocks, warnings
}

func caddyUpstream(u string) string {
	if strings.Contains(u, "://") {
		return u
	}
	if strings.HasPrefix(u, ":") {
		return "http://127.0.0.1" + u
	}
	return "http://" + u
}

func importCaddy(content string) (*importReport, error) {
	rep := &importReport{Source: "caddy", Items: []importItem{}, Warnings: []string{}}
	blocks, warns := parseCaddy(content)
	rep.Warnings = append(rep.Warnings, warns...)
	for _, b := range blocks {
		if len(b.addrs) == 0 {
			continue // global options
		}
		if strings.HasPrefix(b.addrs[0], "(") {
			rep.warn("Snippet %s is not imported; sites that import it may be incomplete.", b.addrs[0])
			continue
		}
		tls := true
		var domains []string
		for _, a := range b.addrs {
			if strings.HasPrefix(a, "http://") {
				tls = false
			}
			a = strings.TrimPrefix(strings.TrimPrefix(a, "https://"), "http://")
			if i := strings.LastIndex(a, ":"); i >= 0 {
				if port := a[i+1:]; port == "80" {
					tls = false
				}
				a = a[:i]
			}
			if a == "" || a == "localhost" {
				continue
			}
			domains = append(domains, strings.ToLower(a))
		}
		if len(domains) == 0 {
			rep.warn("Site block %s has no public host name and was skipped.", strings.Join(b.addrs, ", "))
			continue
		}
		name := domains[0]
		notes := []string{}
		s := SiteRes{Name: name, Enabled: true, Type: "proxy", Domains: domains, AccessLog: true, CertMode: "auto", ACMEChallenge: "http-01",
			TLS: config.SiteTLS{Enabled: tls, RedirectHTTP: tls}}
		root, fileServer, redirect := "", false, (*RedirectRes)(nil)
		poolN := 0
		addProxy := func(path string, args []string) {
			var urls []string
			for _, a := range args {
				if strings.HasPrefix(a, "/") || strings.HasPrefix(a, "@") || a == "*" {
					if strings.HasPrefix(a, "/") {
						path = strings.TrimSuffix(a, "*")
					}
					continue
				}
				urls = append(urls, caddyUpstream(a))
			}
			if len(urls) == 0 {
				return
			}
			poolN++
			ref := name
			if poolN > 1 {
				ref = fmt.Sprintf("%s-%d", name, poolN)
			}
			rep.pool(ref, ref, urls)
			if path == "" {
				path = "/"
			}
			s.Routes = append(s.Routes, proxyRouteTo(path, ref))
		}
		handle := func(f []string, prefix string) {
			switch f[0] {
			case "reverse_proxy":
				addProxy(prefix, f[1:])
			case "root":
				root = f[len(f)-1]
			case "file_server":
				fileServer = true
			case "php_fastcgi":
				s.Type = "php"
				addr := f[len(f)-1]
				s.Routes = append(s.Routes, config.Route{Name: "PHP", Match: config.Match{Path: "/", PathType: config.PathPrefix},
					Action: config.Action{Type: config.ActionFastCGI, FastCGI: &config.FastCGIAction{Address: strings.TrimPrefix(addr, "unix/"), ScriptRoot: root, Root: managedRoot}}})
				notes = append(notes, "PHP runs in its own container. Check the FastCGI address and the script folder as the PHP container sees it.")
			case "redir":
				if len(f) >= 2 && prefix == "" {
					target := f[1]
					if len(f) >= 3 && !strings.HasPrefix(f[1], "http") && strings.HasPrefix(f[2], "http") {
						target = f[2]
					}
					code := 302
					if n, err := strconv.Atoi(f[len(f)-1]); err == nil {
						code = n
					} else if f[len(f)-1] == "permanent" {
						code = 301
					}
					keep := strings.Contains(target, "{uri}")
					target = strings.NewReplacer("{uri}", "", "{path}", "").Replace(target)
					if u, err := url.Parse(target); err == nil && u.Host != "" {
						redirect = &RedirectRes{Name: name, Enabled: true, Domains: domains, To: strings.TrimRight(target, "/"), Code: code,
							PreservePath: keep, PreserveQuery: keep, TLS: tls, CertMode: "auto", ACMEChallenge: "http-01"}
					} else {
						notes = append(notes, "Redirect \""+strings.Join(f, " ")+"\" was not carried over.")
					}
				}
			case "tls":
				if len(f) > 1 && f[1] == "internal" {
					s.CertMode = "internal"
				} else if len(f) > 2 {
					s.CertMode = "manual"
					notes = append(notes, "This site used its own certificate files. Import them under Certificates.")
				}
			case "encode", "log", "header", "import":
				if f[0] == "header" || f[0] == "import" {
					notes = append(notes, "Directive \""+strings.Join(f, " ")+"\" was not carried over.")
				}
			default:
				notes = append(notes, "Directive \""+strings.Join(f, " ")+"\" was not carried over.")
			}
		}
		for _, f := range b.lines {
			handle(f, "")
		}
		for _, sb := range b.subs {
			prefix := ""
			if (sb.head[0] == "handle" || sb.head[0] == "handle_path" || sb.head[0] == "route") && len(sb.head) > 1 {
				prefix = strings.TrimSuffix(sb.head[1], "*")
			} else if sb.head[0] != "handle" && sb.head[0] != "route" {
				notes = append(notes, "Block \""+strings.Join(sb.head, " ")+"\" was not carried over.")
				continue
			}
			before := len(s.Routes)
			for _, f := range sb.lines {
				handle(f, prefix)
			}
			if sb.head[0] == "handle_path" {
				for i := before; i < len(s.Routes); i++ {
					if s.Routes[i].Action.Proxy != nil {
						s.Routes[i].Action.Proxy.StripPrefix = true
					}
				}
			}
		}
		if redirect != nil && len(s.Routes) == 0 && !fileServer {
			rep.Items = append(rep.Items, importItem{Kind: kindRedirect, Ref: name, Name: name, Data: *redirect, Notes: notes})
			continue
		}
		if fileServer {
			if len(s.Routes) == 0 {
				s.Type = "static"
			} else {
				s.Type = "mixed"
			}
			s.Routes = append(s.Routes, config.Route{Name: "Files", Match: config.Match{Path: "/", PathType: config.PathPrefix},
				Action: config.Action{Type: config.ActionStatic, Static: &config.StaticAction{Root: managedRoot, Index: []string{"index.html"}, Compress: true}}})
			notes = append(notes, "Copy the files from "+root+" on the old server into this site under Files.")
		}
		for i := range s.Routes {
			if a := s.Routes[i].Action.FastCGI; a != nil && a.ScriptRoot == "" {
				a.ScriptRoot = root
			}
		}
		if len(s.Routes) == 0 {
			rep.warn("Site %s has nothing Wabby can serve (no reverse_proxy, file_server or php_fastcgi) and was skipped.", name)
			continue
		}
		// The catch-all route goes last so more specific paths win in the list as well.
		sort.SliceStable(s.Routes, func(i, j int) bool { return len(s.Routes[i].Match.Path) > len(s.Routes[j].Match.Path) })
		rep.Items = append(rep.Items, importItem{Kind: kindSite, Ref: name, Name: name, Data: s, Notes: notes})
	}
	if len(rep.Items) == 0 {
		rep.warn("No site blocks were found in the Caddyfile.")
	}
	return rep, nil
}

func parseImport(source, content string) (*importReport, *apiError) {
	if len(content) > 2<<20 {
		return nil, errBad("The text is larger than 2 MB.")
	}
	var rep *importReport
	var err error
	switch source {
	case "npm":
		rep, err = importNPM(content)
	case "traefik":
		rep, err = importTraefik(content)
	case "caddy":
		rep, err = importCaddy(content)
	default:
		return nil, errBad("Choose npm, traefik or caddy.")
	}
	if err != nil {
		return nil, errBad("%v", err)
	}
	return rep, nil
}

func (m *Manager) importRoutes() {
	m.route("POST", "/import/preview", roleOperator, "Import", "Read another proxy's configuration and report what would be created", func(c *ctx) error {
		var in struct{ Source, Content string }
		if err := c.bind(&in); err != nil {
			return err
		}
		rep, ae := parseImport(in.Source, in.Content)
		if ae != nil {
			return ae
		}
		return c.ok(rep)
	})
	m.route("POST", "/import/apply", roleOperator, "Import", "Create the objects of an import as a draft", func(c *ctx) error {
		var in struct {
			Source, Content string
			Skip            []string // "kind:ref" of items to leave out
		}
		if err := c.bind(&in); err != nil {
			return err
		}
		rep, ae := parseImport(in.Source, in.Content)
		if ae != nil {
			return ae
		}
		created, failed := m.applyImport(c.r.Context(), rep, in.Skip, c.actor())
		c.audit("import.apply", "config", "", in.Source, fmt.Sprintf("Import from %s: %d objects created, %d failed", in.Source, len(created), len(failed)))
		return c.ok(map[string]any{"created": created, "failed": failed})
	})
}

// applyImport creates pools first, then the sites and redirects that point to them. Each object
// goes through the same checks as one typed by hand; what fails is reported per object.
func (m *Manager) applyImport(ctx context.Context, rep *importReport, skip []string, actor string) (created, failed []map[string]string) {
	created, failed = []map[string]string{}, []map[string]string{}
	skipped := map[string]bool{}
	for _, s := range skip {
		skipped[s] = true
	}
	poolIDs := map[string]string{}
	used := map[string]bool{}
	for _, it := range rep.Items {
		if it.Kind != kindPool && !skipped[it.Kind+":"+it.Ref] {
			raw, _ := json.Marshal(it.Data)
			for _, mt := range regexp.MustCompile(`"poolId":"ref:([^"]+)"`).FindAllStringSubmatch(string(raw), -1) {
				used[mt[1]] = true
			}
		}
	}
	save := func(it importItem, raw []byte) (string, *apiError) {
		r, ae := m.saveResource(ctx, kindByName(it.Kind), "", resourceInput{Data: raw}, actor)
		if ae != nil {
			msg := ae.Message
			if len(ae.Fields) > 0 {
				msg = ae.Fields[0].Field + ": " + ae.Fields[0].Message
			}
			failed = append(failed, map[string]string{"kind": it.Kind, "name": it.Name, "error": msg})
			return "", ae
		}
		created = append(created, map[string]string{"kind": it.Kind, "name": it.Name, "id": r.ID})
		return r.ID, nil
	}
	for _, it := range rep.Items {
		if it.Kind != kindPool || !used[it.Ref] {
			continue
		}
		raw, _ := json.Marshal(it.Data)
		if id, ae := save(it, raw); ae == nil {
			poolIDs[it.Ref] = id
		}
	}
	for _, it := range rep.Items {
		if it.Kind == kindPool || skipped[it.Kind+":"+it.Ref] {
			continue
		}
		raw, _ := json.Marshal(it.Data)
		text := string(raw)
		missing := false
		for ref, id := range poolIDs {
			text = strings.ReplaceAll(text, `"poolId":"ref:`+ref+`"`, `"poolId":"`+id+`"`)
		}
		if strings.Contains(text, `"poolId":"ref:`) {
			missing = true
		}
		if missing {
			failed = append(failed, map[string]string{"kind": it.Kind, "name": it.Name, "error": "Its upstream pool could not be created."})
			continue
		}
		save(it, []byte(text))
	}
	return created, failed
}

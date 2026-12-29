// Package config defines the typed configuration snapshot that the console compiles and the
// engine runs. A snapshot is immutable: the engine validates it, builds every handler from it
// and then swaps it in as a whole.
package config

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"
)

// SchemaVersion is the snapshot format this build reads and writes.
const SchemaVersion = 1

// Route action types.
const (
	ActionStatic   = "static"
	ActionProxy    = "proxy"
	ActionRedirect = "redirect"
	ActionFixed    = "fixed"
	ActionFastCGI  = "fastcgi"
	// ActionConsole sends requests to the Wabby console itself, over a private socket. It gives
	// the console a name and HTTPS, which passkeys need.
	ActionConsole = "console"
	// ActionSignIn sends requests to the sign-in page of the console, on another private socket
	// that has no way to the console itself.
	ActionSignIn = "signin"
)

// Path match types.
const (
	PathPrefix = "prefix"
	PathExact  = "exact"
	PathRegex  = "regex"
)

// Snapshot is the complete desired state of the engine. Certificates and IP rules are not part
// of it: they change on their own schedule (renewals, bans) and are pushed separately.
type Snapshot struct {
	SchemaVersion  int               `json:"schemaVersion"`
	Revision       string            `json:"revision"`
	Global         Global            `json:"global"`
	Sites          []Site            `json:"sites"`
	Pools          []Pool            `json:"pools"`
	Profiles       []SecurityProfile `json:"profiles"`
	AccessPolicies []AccessPolicy    `json:"accessPolicies"`
	Streams        []Stream          `json:"streams"`
}

// ProxyGroup is one CDN or proxy in front of Wabby: the addresses it connects from and the
// header in which it gives the visitor's address. An empty Header means X-Forwarded-For.
type ProxyGroup struct {
	Name   string   `json:"name,omitempty"`
	Ranges []string `json:"ranges"`
	// Lists are IP lists (by ID) whose addresses also belong to this CDN, for example
	// Cloudflare's published ranges, kept up to date by the console.
	Lists  []string `json:"lists,omitempty"`
	Header string   `json:"header,omitempty"`
}

// MaxProxyGroups is how many CDNs or proxies with a header of their own can be configured.
const MaxProxyGroups = 32

// Global holds settings that apply to every listener and site.
type Global struct {
	TrustedProxies []string `json:"trustedProxies"`
	// ClientIPHeader names the header in which a trusted proxy gives the visitor's address, for
	// example CF-Connecting-IP. Empty means X-Forwarded-For.
	ClientIPHeader string `json:"clientIPHeader,omitempty"`
	// Proxies are CDNs or other proxies that give the visitor's address in a header of their
	// own. Their ranges are trusted like TrustedProxies, and a request that comes from one of them
	// is read with that group's header. TrustedProxies and ClientIPHeader cover every other proxy.
	Proxies              []ProxyGroup `json:"proxies,omitempty"`
	HTTP3                bool         `json:"http3"`
	MaxHeaderBytes       int          `json:"maxHeaderBytes"`
	ReadHeaderTimeoutSec int          `json:"readHeaderTimeoutSec"`
	IdleTimeoutSec       int          `json:"idleTimeoutSec"`
	MaxConnections       int          `json:"maxConnections"`
	DefaultMaxBodyBytes  int64        `json:"defaultMaxBodyBytes"`
	// PHPUploadSpaceBytes is how much uploads to PHP websites may store together while they come in
	// and wait for PHP. 0 is the default of 4 GB.
	PHPUploadSpaceBytes int64 `json:"phpUploadSpaceBytes,omitempty"`
	CacheBytes          int64 `json:"cacheBytes"` // memory for cached upstream responses, for all routes together
	// CacheDiskBytes turns the cache on disk on (0 = off): cached answers are also kept in the
	// cache folder, up to this size, and survive a restart.
	CacheDiskBytes int64 `json:"cacheDiskBytes,omitempty"`
	// CacheMaxObjectBytes is the largest answer that is cached (on disk; memory keeps up to 8 MB).
	CacheMaxObjectBytes int64 `json:"cacheMaxObjectBytes,omitempty"`
	// CacheMaxTTLSec is the longest an answer is kept, whatever the upstream says.
	CacheMaxTTLSec int       `json:"cacheMaxTtlSec,omitempty"`
	AccessLog      AccessLog `json:"accessLog"`
	BotLists       BotLists  `json:"botLists"`
	GeoIPFile      string    `json:"geoipFile,omitempty"`
	CrowdSec       *CrowdSec `json:"crowdsec,omitempty"`
	// ErrorPage is used for requests that belong to no site (an unknown host name).
	ErrorPage *ErrorPage `json:"errorPage,omitempty"`
	// SignIn is Wabby's own sign-in page, when one of the websites is it.
	SignIn *SignInPage `json:"signIn,omitempty"`
	// ConsoleID is the installation, as it is in the names of the console's cookies.
	ConsoleID string `json:"consoleId,omitempty"`
	// ConsoleSites are the websites that lead to this console, by a pool or by themselves. ConsolePools are
	// pools that lead to nothing but this console. Only a proxy of such a website to such a pool gets its
	// cookies. The console works them out; nobody can set them.
	ConsoleSites []string `json:"consoleSites,omitempty"`
	ConsolePools []string `json:"consolePools,omitempty"`
	// ConsoleAddresses are the servers in these pools, as host:port, that are not on this machine: the
	// console's port as the host publishes it, for example. The other pools lead to nothing but this machine.
	ConsoleAddresses []string `json:"consoleAddresses,omitempty"`
}

// SignInPage tells the engine where people sign in and how to check what the console vouches for.
type SignInPage struct {
	URL       string `json:"url"`       // https://login.example.com, without a path
	PublicKey string `json:"publicKey"` // Ed25519, base64
}

// AccessLog controls the engine's request log files.
type AccessLog struct {
	Enabled   bool `json:"enabled"`
	MaxSizeMB int  `json:"maxSizeMB"`
	MaxFiles  int  `json:"maxFiles"`
	// MaxAgeDays removes files whose newest line is older than this. 0: by size and count only.
	MaxAgeDays int  `json:"maxAgeDays,omitempty"`
	MaskIPs    bool `json:"maskIPs"`
}

// BotLists are the versioned User-Agent lists the bot policies refer to.
type BotLists struct {
	Version    string   `json:"version"`
	AICrawlers []string `json:"aiCrawlers"`
	Scanners   []string `json:"scanners"`
}

// CrowdSec configures the optional decision stream from a CrowdSec Local API.
type CrowdSec struct {
	URL         string `json:"url"`
	APIKey      string `json:"apiKey"`
	IntervalSec int    `json:"intervalSec"`
}

// Site is one website: a set of domains and the routes served for them.
type Site struct {
	ID                  string            `json:"id"`
	Name                string            `json:"name"`
	Domains             []string          `json:"domains"`
	TLS                 SiteTLS           `json:"tls"`
	Routes              []Route           `json:"routes"`
	ProfileID           string            `json:"profileId,omitempty"`
	AccessPolicyID      string            `json:"accessPolicyId,omitempty"`
	ResponseHeaders     map[string]string `json:"responseHeaders,omitempty"`
	AllowEncodedSlashes bool              `json:"allowEncodedSlashes,omitempty"`
	AccessLog           bool              `json:"accessLog"`
	Maintenance         *Maintenance      `json:"maintenance,omitempty"`
	ErrorPage           *ErrorPage        `json:"errorPage,omitempty"`
	DeployHook          *DeployHook       `json:"deployHook,omitempty"`
	// CustomRules run for this website only, before the rules of its security profile.
	CustomRules []CustomRule `json:"customRules,omitempty"`
}

// DeployHook lets a website connected to Git take the push webhook of GitHub, GitLab, Gitea or
// Forgejo at its own address: POST https://<domain>/.well-known/wabby/deploy/<token>. The
// engine answers only that one path, checks the request and passes it to the console's
// webhook of this site. Everything else of the console stays where it is.
type DeployHook struct {
	Token string `json:"token"`
}

// DeployHookPrefix is the path under which a website takes its deploy webhook.
const DeployHookPrefix = "/.well-known/wabby/deploy/"

// MaxDeployHookBytes limits the body of a deploy webhook (the console allows the same).
const MaxDeployHookBytes = 5 << 20

// Maintenance closes a site for visitors with a "back soon" page (503), while the addresses
// in AllowCIDRs still reach it.
type Maintenance struct {
	Enabled    bool     `json:"enabled"`
	Message    string   `json:"message,omitempty"`
	AllowCIDRs []string `json:"allowCidrs,omitempty"`
}

// ErrorPage shows browsers a page instead of a line of text when the engine itself answers
// with an error: the app behind it is down or too slow (502, 503, 504), nothing is served at
// the address (404), the request was refused (403, 429) and so on. An empty HTML means the
// built-in page. In HTML, {{status}}, {{message}} and {{request_id}} are filled in.
type ErrorPage struct {
	HTML string `json:"html,omitempty"`
}

// MaxErrorPageBytes limits a custom error page.
const MaxErrorPageBytes = 64 << 10

// SiteTLS says how a site uses HTTPS. The certificate itself is looked up by server name in
// the engine's certificate store at handshake time.
type SiteTLS struct {
	Enabled      bool        `json:"enabled"`
	RedirectHTTP bool        `json:"redirectHttp"`
	HSTS         *HSTS       `json:"hsts,omitempty"`
	MinVersion   string      `json:"minVersion,omitempty"` // "1.2" (default) or "1.3"
	ClientAuth   *ClientAuth `json:"clientAuth,omitempty"`
}

// HSTS is the Strict-Transport-Security policy of a site.
type HSTS struct {
	MaxAgeSec         int  `json:"maxAgeSec"`
	IncludeSubdomains bool `json:"includeSubdomains"`
	Preload           bool `json:"preload"`
}

// ClientAuth turns on mutual TLS for a site.
type ClientAuth struct {
	Mode  string `json:"mode"` // "require" or "optional"
	CAPEM string `json:"caPem"`
}

// Route matches requests inside a site and says what to do with them.
type Route struct {
	ID              string            `json:"id"`
	Name            string            `json:"name,omitempty"`
	Priority        int               `json:"priority"`
	Match           Match             `json:"match"`
	Action          Action            `json:"action"`
	ProfileID       string            `json:"profileId,omitempty"`      // overrides the site profile
	AccessPolicyID  string            `json:"accessPolicyId,omitempty"` // overrides the site policy; "none" turns it off
	MaxBodyBytes    int64             `json:"maxBodyBytes,omitempty"`
	RequestHeaders  *HeaderOps        `json:"requestHeaders,omitempty"`
	ResponseHeaders *HeaderOps        `json:"responseHeaders,omitempty"`
	Labels          map[string]string `json:"labels,omitempty"`
}

// Match selects requests by path, method and headers.
type Match struct {
	Path     string        `json:"path"`
	PathType string        `json:"pathType"`
	Methods  []string      `json:"methods,omitempty"`
	Headers  []HeaderMatch `json:"headers,omitempty"`
}

// HeaderMatch requires a request header; an empty value only requires it to be present.
type HeaderMatch struct {
	Name  string `json:"name"`
	Value string `json:"value,omitempty"`
}

// HeaderOps sets and removes headers.
type HeaderOps struct {
	Set    map[string]string `json:"set,omitempty"`
	Remove []string          `json:"remove,omitempty"`
}

// Action is what a route does. Exactly the field matching Type is set.
type Action struct {
	Type     string          `json:"type"`
	Static   *StaticAction   `json:"static,omitempty"`
	Proxy    *ProxyAction    `json:"proxy,omitempty"`
	Redirect *RedirectAction `json:"redirect,omitempty"`
	Fixed    *FixedAction    `json:"fixed,omitempty"`
	FastCGI  *FastCGIAction  `json:"fastcgi,omitempty"`
	Console  *ConsoleAction  `json:"console,omitempty"`
	SignIn   *SignInAction   `json:"signIn,omitempty"`
}

// SignInAction makes a website Wabby's sign-in page. It has no options: the engine knows where
// the console serves it, on a socket that leads to nothing else.
type SignInAction struct{}

// ConsoleAction has no options: the engine knows where the console listens.
type ConsoleAction struct{}

// StaticAction serves files from a folder.
type StaticAction struct {
	Root          string   `json:"root"`
	Index         []string `json:"index,omitempty"`
	SPA           bool     `json:"spa,omitempty"`
	ErrorDocument string   `json:"errorDocument,omitempty"`
	CacheControl  string   `json:"cacheControl,omitempty"`
	Precompressed bool     `json:"precompressed,omitempty"`
	Compress      bool     `json:"compress,omitempty"`
	StripPrefix   bool     `json:"stripPrefix,omitempty"`
}

// ProxyAction forwards requests to an upstream pool.
type ProxyAction struct {
	PoolID                   string `json:"poolId"`
	StripPrefix              bool   `json:"stripPrefix,omitempty"`
	HostPolicy               string `json:"hostPolicy,omitempty"` // preserve (default), upstream, custom
	CustomHost               string `json:"customHost,omitempty"`
	ConnectTimeoutSec        int    `json:"connectTimeoutSec,omitempty"`
	ResponseHeaderTimeoutSec int    `json:"responseHeaderTimeoutSec,omitempty"`
	IdleTimeoutSec           int    `json:"idleTimeoutSec,omitempty"`
	Retries                  int    `json:"retries,omitempty"`
	Cache                    *Cache `json:"cache,omitempty"`
}

// Cache keeps answers of the upstream in memory and serves them again without asking it.
// What the upstream says in Cache-Control wins. TTLSec is used for answers that say nothing;
// 0 means such answers are not cached.
type Cache struct {
	TTLSec int `json:"ttlSec"`
}

// MaxCacheTTLSec is the longest an answer can ever be kept, whatever the upstream says.
// DefaultCacheMaxTTLSec is the limit when Settings name none.
const (
	MaxCacheTTLSec        = 30 * 24 * 3600
	DefaultCacheMaxTTLSec = 7 * 24 * 3600
)

// RedirectAction answers with a redirect.
type RedirectAction struct {
	To            string `json:"to"`
	Code          int    `json:"code"`
	PreservePath  bool   `json:"preservePath,omitempty"`
	PreserveQuery bool   `json:"preserveQuery,omitempty"`
}

// FixedAction answers with a fixed status and body.
type FixedAction struct {
	Status      int    `json:"status"`
	Body        string `json:"body,omitempty"`
	ContentType string `json:"contentType,omitempty"`
}

// FastCGIAction runs scripts through a separate FastCGI server such as PHP-FPM and serves the
// other files of the folder itself.
type FastCGIAction struct {
	Address    string            `json:"address"`    // host:port or unix:/path
	ScriptRoot string            `json:"scriptRoot"` // document root as the FastCGI server sees it
	Root       string            `json:"root"`       // the same folder as the engine sees it
	Index      string            `json:"index,omitempty"`
	Env        map[string]string `json:"env,omitempty"`
	TimeoutSec int               `json:"timeoutSec,omitempty"`
}

// Pool is a group of upstream servers with one balancing strategy.
type Pool struct {
	ID        string       `json:"id"`
	Name      string       `json:"name"`
	Strategy  string       `json:"strategy"` // round_robin, weighted, least_conn, ip_hash
	Upstreams []Upstream   `json:"upstreams"`
	Health    *HealthCheck `json:"health,omitempty"`
	// NoCheck turns off the connection check a pool without Health gets.
	NoCheck bool         `json:"noCheck,omitempty"`
	Passive *Passive     `json:"passive,omitempty"`
	TLS     *UpstreamTLS `json:"tls,omitempty"`
	H2C     bool         `json:"h2c,omitempty"`
	Sticky  *Sticky      `json:"sticky,omitempty"`
}

// Upstream is one server of a pool.
type Upstream struct {
	ID     string `json:"id"`
	URL    string `json:"url"`
	Weight int    `json:"weight,omitempty"`
	Backup bool   `json:"backup,omitempty"`
	Drain  bool   `json:"drain,omitempty"`
}

// HealthCheck is an active probe of each upstream.
type HealthCheck struct {
	Path               string `json:"path"`
	Host               string `json:"host,omitempty"`
	IntervalSec        int    `json:"intervalSec"`
	TimeoutSec         int    `json:"timeoutSec"`
	ExpectMin          int    `json:"expectMin"`
	ExpectMax          int    `json:"expectMax"`
	UnhealthyThreshold int    `json:"unhealthyThreshold"`
	HealthyThreshold   int    `json:"healthyThreshold"`
}

// Passive marks an upstream down after failed real requests.
type Passive struct {
	MaxFails    int `json:"maxFails"`
	CooldownSec int `json:"cooldownSec"`
}

// UpstreamTLS configures HTTPS to the upstreams of a pool. Verification is on unless
// InsecureSkipVerify is set explicitly.
type UpstreamTLS struct {
	ServerName         string `json:"serverName,omitempty"`
	CAPEM              string `json:"caPem,omitempty"`
	InsecureSkipVerify bool   `json:"insecureSkipVerify,omitempty"`
	ClientCertPEM      string `json:"clientCertPem,omitempty"`
	ClientKeyPEM       string `json:"clientKeyPem,omitempty"`
}

// Sticky pins a client to one upstream with a cookie.
type Sticky struct {
	CookieName string `json:"cookieName"`
	TTLSec     int    `json:"ttlSec"`
}

// SecurityProfile bundles the Shield settings a site or route uses.
// Original is the id under which people know the profile.
func (p *SecurityProfile) Original() string {
	if p.Base != "" {
		return p.Base
	}
	return p.ID
}

type SecurityProfile struct {
	ID            string         `json:"id"`
	Base          string         `json:"base,omitempty"` // the profile this one is a copy of; rules for that one count here too
	Name          string         `json:"name"`
	WAF           WAF            `json:"waf"`
	RateLimits    []RateLimit    `json:"rateLimits,omitempty"`
	MaxConnsPerIP int            `json:"maxConnsPerIp,omitempty"`
	Bots          BotPolicy      `json:"bots"`
	Geo           GeoPolicy      `json:"geo"`
	Headers       HeaderPolicy   `json:"headers"`
	AutoBan       *AutoBan       `json:"autoBan,omitempty"`
	Responses     ResponsePolicy `json:"responses"`
	// CustomRules run for every website on this profile, after the website's own rules.
	CustomRules []CustomRule `json:"customRules,omitempty"`
}

// ResponsePolicy is what Shield does with the answers of apps (proxy and PHP routes).
type ResponsePolicy struct {
	// HideServer removes headers that name the server software and its version.
	HideServer bool `json:"hideServer"`
	// HideErrors replaces an app's own 5xx answer (stack traces, SQL errors) with Wabby's.
	HideErrors bool `json:"hideErrors"`
	// Inspect checks answers for data leaks with the Core Rule Set's response rules:
	// off, detect or block. Answers are held until they are checked.
	Inspect           string `json:"inspect,omitempty"`
	InspectLimitBytes int64  `json:"inspectLimitBytes,omitempty"`
}

// DefaultInspectLimit is how much of an answer is held and checked when no limit is set.
const DefaultInspectLimit = 1 << 20

// WAF configures the Coraza web application firewall with the OWASP Core Rule Set.
type WAF struct {
	Mode             string         `json:"mode"` // off, detect, block
	ParanoiaLevel    int            `json:"paranoiaLevel"`
	InboundThreshold int            `json:"inboundThreshold"`
	DisabledRules    []int          `json:"disabledRules,omitempty"`
	Exclusions       []WAFExclusion `json:"exclusions,omitempty"`
	BodyLimitBytes   int64          `json:"bodyLimitBytes"`
	OversizeAction   string         `json:"oversizeAction"` // reject or skip
}

// WAFExclusion turns one rule off for a path prefix.
type WAFExclusion struct {
	RuleID     int    `json:"ruleId"`
	PathPrefix string `json:"pathPrefix"`
	Reason     string `json:"reason,omitempty"`
}

// RateLimit is a token bucket.
type RateLimit struct {
	ID         string   `json:"id"`
	Name       string   `json:"name,omitempty"`
	Key        string   `json:"key"` // ip, ip_path, site
	Requests   int      `json:"requests"`
	WindowSec  int      `json:"windowSec"`
	Burst      int      `json:"burst"`
	PathPrefix string   `json:"pathPrefix,omitempty"`
	Methods    []string `json:"methods,omitempty"`
	Action     string   `json:"action"` // reject or log
}

// BotPolicy filters requests by User-Agent.
type BotPolicy struct {
	Mode            string   `json:"mode"` // off, detect, block
	BlockAICrawlers bool     `json:"blockAiCrawlers"`
	BlockScanners   bool     `json:"blockScanners"`
	BlockEmptyUA    bool     `json:"blockEmptyUa"`
	Deny            []string `json:"deny,omitempty"`
	Allow           []string `json:"allow,omitempty"`
}

// GeoPolicy filters requests by country when a GeoIP database is configured.
type GeoPolicy struct {
	Mode      string   `json:"mode"` // off, allow, deny
	Countries []string `json:"countries,omitempty"`
	Unknown   string   `json:"unknown,omitempty"` // allow (default) or deny
}

// HeaderPolicy adds security response headers.
type HeaderPolicy struct {
	ContentTypeOptions bool   `json:"contentTypeOptions"`
	ReferrerPolicy     string `json:"referrerPolicy,omitempty"`
	FrameOptions       string `json:"frameOptions,omitempty"`
	CSP                string `json:"csp,omitempty"`
	CSPReportOnly      bool   `json:"cspReportOnly,omitempty"`
	PermissionsPolicy  string `json:"permissionsPolicy,omitempty"`
	CORS               *CORS  `json:"cors,omitempty"`
}

// CORS is a cross-origin policy answered by the engine.
type CORS struct {
	AllowOrigins     []string `json:"allowOrigins"`
	AllowMethods     []string `json:"allowMethods,omitempty"`
	AllowHeaders     []string `json:"allowHeaders,omitempty"`
	AllowCredentials bool     `json:"allowCredentials,omitempty"`
	MaxAgeSec        int      `json:"maxAgeSec,omitempty"`
}

// AutoBan bans a client address for a while after repeated blocked requests.
type AutoBan struct {
	Threshold int `json:"threshold"`
	WindowSec int `json:"windowSec"`
	BanSec    int `json:"banSec"`
	// Escalate makes every new ban of an address twice as long as the one before.
	Escalate bool `json:"escalate,omitempty"`
}

// AccessPolicy protects a site or route with a sign-in.
type AccessPolicy struct {
	ID      string        `json:"id"`
	Name    string        `json:"name"`
	Type    string        `json:"type"` // basic, forward or signin
	Realm   string        `json:"realm,omitempty"`
	Users   []BasicUser   `json:"users,omitempty"`
	Forward *ForwardAuth  `json:"forward,omitempty"`
	SignIn  *SignInPolicy `json:"signIn,omitempty"`
}

// SignInPolicy says who may pass after signing in at Wabby's sign-in page.
type SignInPolicy struct {
	Everyone bool     `json:"everyone,omitempty"` // every visitor
	Groups   []string `json:"groups,omitempty"`   // by id
	Visitors []string `json:"visitors,omitempty"` // by id
	// OpenPaths need no sign-in, for phone apps and scripts. Each covers what is below it.
	OpenPaths []string `json:"openPaths,omitempty"`
	// AllowCrossSite lets pages of other addresses write to the app in the visitor's name.
	AllowCrossSite bool `json:"allowCrossSite,omitempty"`
}

// PolicySignIn is the type of an AccessPolicy that uses the sign-in page.
const PolicySignIn = "signin"

// BasicUser is one HTTP Basic account; Hash is a bcrypt hash.
type BasicUser struct {
	Username string `json:"username"`
	Hash     string `json:"hash"`
}

// ForwardAuth asks an external service whether a request may pass.
type ForwardAuth struct {
	URL                 string   `json:"url"`
	CopyResponseHeaders []string `json:"copyResponseHeaders,omitempty"`
	TimeoutSec          int      `json:"timeoutSec,omitempty"`
}

// Stream forwards raw TCP or UDP on a dedicated port.
type Stream struct {
	ID             string     `json:"id"`
	Name           string     `json:"name"`
	Protocol       string     `json:"protocol"` // tcp or udp
	Listen         string     `json:"listen"`   // ":port" or "ip:port"
	Upstreams      []string   `json:"upstreams"`
	SNIRoutes      []SNIRoute `json:"sniRoutes,omitempty"`
	ProxyProtocol  string     `json:"proxyProtocol,omitempty"` // "", v1, v2
	IdleTimeoutSec int        `json:"idleTimeoutSec,omitempty"`
	MaxConnections int        `json:"maxConnections,omitempty"`
	AllowCIDRs     []string   `json:"allowCidrs,omitempty"`
}

// SNIRoute sends TLS connections for one server name to its own upstreams without decrypting.
type SNIRoute struct {
	ServerName string   `json:"serverName"`
	Upstreams  []string `json:"upstreams"`
}

// Certificate is one entry of the engine's certificate store.
type Certificate struct {
	ID      string   `json:"id"`
	Domains []string `json:"domains"`
	CertPEM string   `json:"certPem"`
	KeyPEM  string   `json:"keyPem"`
	// YieldsAt are names at which any other valid certificate is shown before this one, however long
	// this one lasts.
	YieldsAt []string `json:"yieldsAt,omitempty"`
}

// IPRule allows or denies a client address range, or every address of an IP list. SiteID and
// ProfileID empty means every site.
type IPRule struct {
	ID     string `json:"id"`
	CIDR   string `json:"cidr,omitempty"`
	ListID string `json:"listId,omitempty"` // instead of CIDR
	Action string `json:"action"`           // allow or deny
	SiteID string `json:"siteId,omitempty"`
	// ProfileID limits the rule to the websites (and routes) that use this security profile.
	ProfileID string     `json:"profileId,omitempty"`
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
	Reason    string     `json:"reason,omitempty"`
	// SkipFirewall, on an allow rule, also lets the address past the web application firewall.
	// For addresses you trust like your own network; a hacked device there is not checked.
	SkipFirewall bool `json:"skipFirewall,omitempty"`
	// Drop, on a deny rule for every site, closes the connection as soon as it is opened, before
	// TLS and HTTP: the cheapest way to turn away a large block list. It sees only the address
	// that connects, so it does nothing for visitors that come through a CDN.
	Drop bool `json:"drop,omitempty"`
}

// CustomRule is a firewall rule the administrator writes: conditions on the request and what to
// do when they are true. Rules run in order; the first allow, block or redirect that matches
// ends the custom rules. A log rule records the match and goes on.
type CustomRule struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Enabled     bool   `json:"enabled"`
	// Groups: the rule matches when every condition of at least one group is true
	// (the groups are joined by OR, the conditions in a group by AND).
	Groups []RuleGroup `json:"groups"`
	Action string      `json:"action"` // allow, block, log, redirect
	// Status of a block: 403 (default), 404, 410, 429, or 444 to close the connection without
	// an answer.
	Status       int    `json:"status,omitempty"`
	RedirectTo   string `json:"redirectTo,omitempty"`
	RedirectCode int    `json:"redirectCode,omitempty"` // 301, 302 (default), 307, 308
}

// RuleGroup is a set of conditions that must all be true.
type RuleGroup struct {
	Conditions []RuleCondition `json:"conditions"`
}

// RuleCondition tests one part of the request.
type RuleCondition struct {
	// Field: path, uri, query, arg, method, ip, country, userAgent, referer, header, host.
	Field string `json:"field"`
	// Name of the header (field header) or query parameter (field arg).
	Name string `json:"name,omitempty"`
	// Op: equals, notEquals, contains, notContains, startsWith, endsWith, regex, notRegex,
	// in, notIn, inList, notInList (ip only), exists, notExists (header and arg only).
	Op string `json:"op"`
	// Value for the operators that take one; Values for in and notIn.
	Value  string   `json:"value,omitempty"`
	Values []string `json:"values,omitempty"`
	ListID string   `json:"listId,omitempty"`
	// CaseSensitive: by default text is compared without regard to case, so /Admin does not
	// slip past a rule written for /admin.
	CaseSensitive bool `json:"caseSensitive,omitempty"`
}

// Limits of custom rules.
const (
	MaxCustomRules     = 100
	MaxRuleGroups      = 10
	MaxRuleConditions  = 20
	MaxRuleValues      = 500
	MaxRuleValueLength = 2048
)

// Canonical returns the deterministic JSON form of the snapshot.
func (s *Snapshot) Canonical() ([]byte, error) {
	return json.Marshal(s)
}

// Hash returns the SHA-256 of the canonical form, hex encoded.
func (s *Snapshot) Hash() (string, error) {
	b, err := s.Canonical()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

// Defaults fills in zero values that have a safe default.
func (s *Snapshot) Defaults() {
	g := &s.Global
	if g.MaxHeaderBytes == 0 {
		g.MaxHeaderBytes = 64 << 10
	}
	if g.ReadHeaderTimeoutSec == 0 {
		g.ReadHeaderTimeoutSec = 10
	}
	if g.IdleTimeoutSec == 0 {
		g.IdleTimeoutSec = 120
	}
	if g.CacheBytes == 0 {
		g.CacheBytes = 64 << 20
	}
	if g.CacheMaxObjectBytes == 0 {
		g.CacheMaxObjectBytes = 8 << 20
	}
	if g.CacheMaxTTLSec == 0 {
		g.CacheMaxTTLSec = DefaultCacheMaxTTLSec
	}
	if g.AccessLog.MaxSizeMB == 0 {
		g.AccessLog.MaxSizeMB = 50
	}
	if g.AccessLog.MaxFiles == 0 {
		g.AccessLog.MaxFiles = 10
	}
}

// Empty returns the snapshot an engine starts with on first boot: no sites, so every request
// gets the neutral "unknown host" answer.
func Empty() *Snapshot {
	s := &Snapshot{SchemaVersion: SchemaVersion, Revision: "empty",
		Sites: []Site{}, Pools: []Pool{}, Profiles: []SecurityProfile{}, AccessPolicies: []AccessPolicy{}, Streams: []Stream{}}
	s.Global.AccessLog.Enabled = true
	s.Defaults()
	return s
}

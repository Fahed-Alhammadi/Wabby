// Package control defines the private protocol between the console and the engine. The engine
// listens on a Unix socket that only the Wabby user can open; every request also carries a
// token from a file next to the socket. Nothing here is ever published on a network port.
package control

import (
	"time"

	"github.com/fahed-alhammadi/wabby/internal/config"
)

// ProtocolVersion changes when the two sides stop understanding each other.
const ProtocolVersion = 1

// VersionHeader carries ProtocolVersion on every request and response.
const VersionHeader = "X-Wabby-Control"

// MaxBodyBytes bounds every control request.
const MaxBodyBytes = 64 << 20

// Status is what the engine reports about itself.
type Status struct {
	Version       string           `json:"version"`
	Protocol      int              `json:"protocol"`
	StartedAt     time.Time        `json:"startedAt"`
	Revision      string           `json:"revision"`
	Hash          string           `json:"hash"`
	AppliedAt     time.Time        `json:"appliedAt"`
	Sites         int              `json:"sites"`
	Listeners     []ListenerStatus `json:"listeners"`
	Certificates  []CertStatus     `json:"certificates"`
	Upstreams     []UpstreamStatus `json:"upstreams"`
	ActiveConns   int64            `json:"activeConns"`
	InFlight      int64            `json:"inFlight"`
	Goroutines    int              `json:"goroutines"`
	MemoryBytes   uint64           `json:"memoryBytes"`
	CPUSeconds    float64          `json:"cpuSeconds"`
	DroppedLogs   uint64           `json:"droppedLogs"`
	ActiveBans    int              `json:"activeBans"`
	Cache         CacheStatus      `json:"cache"`
	GeoIPLoaded   bool             `json:"geoipLoaded"`
	HTTP3         bool             `json:"http3"`
	SiteRoots     []string         `json:"siteRoots"`
	LastGoodSaved bool             `json:"lastGoodSaved"`
	// WithoutWebsites: it was started without its saved configuration (AskWithoutWebsites) and
	// has not been given another one yet.
	WithoutWebsites bool `json:"withoutWebsites"`
	// Instance is what the engine writes into door.LoopHeader.
	Instance string `json:"instance,omitempty"`
}

// CacheStatus says what the response cache holds.
type CacheStatus struct {
	Entries      int   `json:"entries"`
	Bytes        int64 `json:"bytes"`
	MaxBytes     int64 `json:"maxBytes"`
	DiskOn       bool  `json:"diskOn"`
	DiskEntries  int   `json:"diskEntries"`
	DiskBytes    int64 `json:"diskBytes"`
	DiskMaxBytes int64 `json:"diskMaxBytes"`
}

// CachePurge asks the engine to drop cached answers. Empty fields match everything; Path is a
// prefix of the path and query.
type CachePurge struct {
	SiteID string `json:"siteId,omitempty"`
	Host   string `json:"host,omitempty"`
	Path   string `json:"path,omitempty"`
}

// ListenerStatus is one bound listener.
type ListenerStatus struct {
	Name    string `json:"name"`
	Address string `json:"address"`
	Error   string `json:"error,omitempty"`
}

// CertStatus is one certificate in the engine's store.
type CertStatus struct {
	ID        string    `json:"id"`
	Domains   []string  `json:"domains"`
	NotBefore time.Time `json:"notBefore"`
	NotAfter  time.Time `json:"notAfter"`
	Issuer    string    `json:"issuer"`
}

// UpstreamStatus is the health of one upstream server.
type UpstreamStatus struct {
	PoolID      string    `json:"poolId"`
	UpstreamID  string    `json:"upstreamId"`
	URL         string    `json:"url"`
	Healthy     bool      `json:"healthy"`
	Checked     bool      `json:"checked"`
	LastCheck   time.Time `json:"lastCheck"`
	LastChange  time.Time `json:"lastChange"`
	LastError   string    `json:"lastError,omitempty"`
	LatencyMs   float64   `json:"latencyMs"`
	Active      int64     `json:"active"`
	Fails       int       `json:"fails"`
	Requests    uint64    `json:"requests"`
	Failures    uint64    `json:"failures"`
	Draining    bool      `json:"draining"`
	Backup      bool      `json:"backup"`
	History     []bool    `json:"history,omitempty"`
	CooldownEnd time.Time `json:"cooldownEnd"`
}

// ApplyRequest asks the engine to validate or activate a snapshot.
type ApplyRequest struct {
	Snapshot *config.Snapshot `json:"snapshot"`
	Hash     string           `json:"hash"`
}

// ApplyResponse reports the outcome of a validate or apply call.
type ApplyResponse struct {
	OK       bool          `json:"ok"`
	Revision string        `json:"revision"`
	Hash     string        `json:"hash"`
	Errors   config.Errors `json:"errors,omitempty"`
	Message  string        `json:"message,omitempty"`
	Warnings []string      `json:"warnings,omitempty"`
}

// CertificatesRequest replaces the engine's certificate store.
type CertificatesRequest struct {
	Certificates []config.Certificate `json:"certificates"`
}

// IPRulesRequest replaces the engine's manual IP rules.
type IPRulesRequest struct {
	Rules []config.IPRule `json:"rules"`
}

// ConsoleAccess tells the engine whether the console may be opened at the IP address on port 80.
// It is no part of the configuration, so going back to an older one neither opens nor closes it.
type ConsoleAccess struct {
	Open bool `json:"open"`
	// OffMode: not even an engine that runs without any configuration may open it.
	OffMode bool `json:"offMode"`
}

// IPListState is a list the engine holds: its ID, the SHA-256 of the text it was sent and the
// number of entries read from it.
type IPListState struct {
	ID      string `json:"id"`
	Hash    string `json:"hash"`
	Entries int    `json:"entries"`
}

// HTTPChallenge is an ACME HTTP-01 answer for one host and token.
type HTTPChallenge struct {
	Host    string `json:"host"`
	Token   string `json:"token"`
	KeyAuth string `json:"keyAuth"`
	TTLSec  int    `json:"ttlSec"`
}

// ALPNChallenge is an ACME TLS-ALPN-01 certificate for one domain.
type ALPNChallenge struct {
	Domain  string `json:"domain"`
	CertPEM string `json:"certPem"`
	KeyPEM  string `json:"keyPem"`
	TTLSec  int    `json:"ttlSec"`
}

// LogEntry is one request in the access log.
type LogEntry struct {
	Seq            uint64    `json:"seq"`
	Time           time.Time `json:"time"`
	ID             string    `json:"id"`
	SiteID         string    `json:"siteId,omitempty"`
	RouteID        string    `json:"routeId,omitempty"`
	Host           string    `json:"host"`
	Method         string    `json:"method"`
	Path           string    `json:"path"`
	Status         int       `json:"status"`
	BytesIn        int64     `json:"bytesIn"`
	BytesOut       int64     `json:"bytesOut"`
	DurationMs     float64   `json:"durationMs"`
	ClientIP       string    `json:"clientIp"`
	UserAgent      string    `json:"userAgent,omitempty"`
	Referer        string    `json:"referer,omitempty"`
	Proto          string    `json:"proto"`
	TLS            string    `json:"tls,omitempty"`
	Upstream       string    `json:"upstream,omitempty"`
	UpstreamStatus int       `json:"upstreamStatus,omitempty"`
	Shield         string    `json:"shield,omitempty"`
	Country        string    `json:"country,omitempty"`
}

// Event is a security or system event raised by the engine.
type Event struct {
	Seq       uint64    `json:"seq"`
	Time      time.Time `json:"time"`
	Type      string    `json:"type"`     // waf, ratelimit, bot, ip, geo, auth, ban, upstream, certificate, config, listener
	Action    string    `json:"action"`   // detect, block, log, info
	Severity  string    `json:"severity"` // info, notice, warning, error, critical
	SiteID    string    `json:"siteId,omitempty"`
	RouteID   string    `json:"routeId,omitempty"`
	Host      string    `json:"host,omitempty"`
	Path      string    `json:"path,omitempty"`
	Method    string    `json:"method,omitempty"`
	RequestID string    `json:"requestId,omitempty"`
	ClientIP  string    `json:"clientIp,omitempty"`
	Country   string    `json:"country,omitempty"`
	RuleID    string    `json:"ruleId,omitempty"`
	Message   string    `json:"message"`
}

// LatencyBoundsMs are the upper bounds of the latency histogram buckets; one more bucket
// collects everything slower.
var LatencyBoundsMs = []float64{1, 2, 5, 10, 25, 50, 100, 250, 500, 1000, 2500, 5000, 10000}

// Bucket is one minute of traffic for one site and route.
type Bucket struct {
	Minute         int64    `json:"minute"` // Unix time divided by 60
	SiteID         string   `json:"siteId"`
	RouteID        string   `json:"routeId"`
	Requests       int64    `json:"requests"`
	BytesIn        int64    `json:"bytesIn"`
	BytesOut       int64    `json:"bytesOut"`
	Status         [6]int64 `json:"status"` // index 1-5 is the status class, 0 anything else
	Latency        []int64  `json:"latency"`
	LatencySumMs   float64  `json:"latencySumMs"`
	WAFDetected    int64    `json:"wafDetected"`
	WAFBlocked     int64    `json:"wafBlocked"`
	RateLimited    int64    `json:"rateLimited"`
	BotBlocked     int64    `json:"botBlocked"`
	IPBlocked      int64    `json:"ipBlocked"`
	GeoBlocked     int64    `json:"geoBlocked"`
	AuthDenied     int64    `json:"authDenied"`
	UpstreamErrors int64    `json:"upstreamErrors"`
	Visitors       []byte   `json:"visitors,omitempty"` // HyperLogLog registers
}

// StatsResponse returns complete minutes after a cursor.
type StatsResponse struct {
	Buckets    []Bucket `json:"buckets"`
	LastMinute int64    `json:"lastMinute"`
}

// LogsResponse returns access log entries after a cursor.
type LogsResponse struct {
	Entries []LogEntry `json:"entries"`
	LastSeq uint64     `json:"lastSeq"`
}

// EventsResponse returns events after a cursor.
type EventsResponse struct {
	Events  []Event `json:"events"`
	LastSeq uint64  `json:"lastSeq"`
}

// Ban is an automatic ban currently held by the engine.
type Ban struct {
	IP        string    `json:"ip"`
	Country   string    `json:"country,omitempty"` // two letters, empty when unknown or the lookup is off
	SiteID    string    `json:"siteId,omitempty"`
	Reason    string    `json:"reason"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// VisitorList is who may sign in at the sign-in page, as far as the engine needs to know. It
// holds no password, code or passkey. It changes at once, without a new configuration.
type VisitorList struct {
	IdleSec  int64             `json:"idleSec"` // a sign-in ends after this long without use
	Groups   map[string]string `json:"groups"`  // id to name
	Visitors []Visitor         `json:"visitors"`
	// Ended are single sessions that were signed out, with the time they would have ended.
	Ended map[string]int64 `json:"ended"`
}

// Visitor is an account for the websites behind the sign-in page, never for the console.
type Visitor struct {
	ID       string   `json:"id"`
	Username string   `json:"username"`
	Name     string   `json:"name,omitempty"`
	Email    string   `json:"email,omitempty"`
	Groups   []string `json:"groups,omitempty"` // by id
	Disabled bool     `json:"disabled,omitempty"`
	// NotBefore: sign-ins made before this moment (Unix milliseconds) do not count any more.
	NotBefore int64 `json:"notBefore,omitempty"`
}

// ErrorResponse is the body of a failed control call.
type ErrorResponse struct {
	Error string `json:"error"`
}

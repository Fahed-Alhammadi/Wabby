package manager

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/oschwald/maxminddb-golang/v2"

	wabby "github.com/fahed-alhammadi/wabby"
	"github.com/fahed-alhammadi/wabby/internal/config"
	"github.com/fahed-alhammadi/wabby/internal/version"
)

// Settings are the console's own behaviour and limits. They live in the database, are changed
// in the web interface and apply without a restart.
type Settings struct {
	SessionHours     int    `json:"sessionHours"`
	LoginMaxFailures int    `json:"loginMaxFailures"`
	LockoutMinutes   int    `json:"lockoutMinutes"`
	UploadMaxMB      int    `json:"uploadMaxMB"`
	PublicURL        string `json:"publicUrl"`
	RequireTwoFactor string `json:"requireTwoFactor"` // off, admins, everyone
	// RequireTwoFactorSeen is what a page was shown. The rule can also be changed at
	// /console-access, and a page that was open meanwhile must not put the old one back.
	RequireTwoFactorSeen string `json:"requireTwoFactorSeen,omitempty"`
	// SignIn is for visitors at the sign-in page, not for the console.
	SignIn struct {
		RequireSecondFactor bool `json:"requireSecondFactor"`
		SessionHours        int  `json:"sessionHours"` // signed in for at most this long
		IdleHours           int  `json:"idleHours"`    // and signed out after this long without use
	} `json:"signIn"`
	Retention struct {
		MinuteDays int `json:"minuteDays"`
		HourDays   int `json:"hourDays"`
		EventDays  int `json:"eventDays"`
		AuditDays  int `json:"auditDays"`
		TopDays    int `json:"topDays"` // top lists: pages, visitors, countries
	} `json:"retention"`
	ACME struct {
		Email     string `json:"email"`
		Directory string `json:"directory"` // letsencrypt, letsencrypt-staging, custom
		CustomURL string `json:"customUrl"`
		RenewDays int    `json:"renewDays"`
		AgreeTOS  bool   `json:"agreeTos"`
	} `json:"acme"`
	Backup struct {
		Enabled       bool   `json:"enabled"`
		Hour          int    `json:"hour"`
		Keep          int    `json:"keep"`
		IncludeSites  bool   `json:"includeSites"`
		Passphrase    string `json:"passphrase"`
		PassphraseSet bool   `json:"passphraseSet"`
		// Remote is where scheduled backups are copied to.
		Remote BackupRemote `json:"remote"`
	} `json:"backup"`
	OIDC struct {
		Enabled         bool     `json:"enabled"`
		Issuer          string   `json:"issuer"`
		ClientID        string   `json:"clientId"`
		ClientSecret    string   `json:"clientSecret"`
		ClientSecretSet bool     `json:"clientSecretSet"`
		ButtonLabel     string   `json:"buttonLabel"`
		DefaultRole     string   `json:"defaultRole"` // "" means: only users that already exist may sign in
		AdminEmails     []string `json:"adminEmails"`
	} `json:"oidc"`
	Alerts struct {
		CertExpiryDays int     `json:"certExpiryDays"`
		ErrorRatePct   float64 `json:"errorRatePct"`
		DiskFreePct    float64 `json:"diskFreePct"`
		UpstreamDown   bool    `json:"upstreamDown"`
		// How long a server must be down before the message. 0 is at once.
		UpstreamDownMinutes int  `json:"upstreamDownMinutes"`
		EngineOffline       bool `json:"engineOffline"`
		SecuritySpike       int  `json:"securitySpike"`
		FailedSignIns       bool `json:"failedSignIns"`
		NewSignIn           bool `json:"newSignIn"` // a sign-in from an address the account has not used lately
		ConfigPublished     bool `json:"configPublished"`
	} `json:"alerts"`
}

func defaultSettings() Settings {
	var s Settings
	s.SessionHours, s.LoginMaxFailures, s.LockoutMinutes, s.UploadMaxMB = 24, 5, 15, 512
	s.Retention.MinuteDays, s.Retention.HourDays, s.Retention.EventDays, s.Retention.AuditDays, s.Retention.TopDays = 7, 365, 30, 365, 30
	s.ACME.Directory, s.ACME.RenewDays = "letsencrypt", 30
	s.SignIn.SessionHours, s.SignIn.IdleHours = 30*24, 7*24
	s.Backup.Hour, s.Backup.Keep = 3, 14
	s.Backup.Remote.Keep, s.Backup.Remote.SFTP.Port = 30, 22
	s.OIDC.ButtonLabel = "Single sign-on"
	s.OIDC.AdminEmails = []string{}
	s.Alerts.CertExpiryDays, s.Alerts.ErrorRatePct, s.Alerts.DiskFreePct = 14, 20, 10
	s.Alerts.UpstreamDown, s.Alerts.EngineOffline, s.Alerts.SecuritySpike = true, true, 200
	s.Alerts.UpstreamDownMinutes = 5
	s.Alerts.NewSignIn = true
	return s
}

func (s *Settings) clamp() {
	cl := func(v *int, lo, hi int) {
		if *v < lo {
			*v = lo
		}
		if *v > hi {
			*v = hi
		}
	}
	cl(&s.SessionHours, 1, 24*90)
	cl(&s.LoginMaxFailures, 3, 50)
	cl(&s.LockoutMinutes, 1, 24*60)
	cl(&s.UploadMaxMB, 1, 16384)
	cl(&s.Retention.MinuteDays, 1, 90)
	cl(&s.Retention.HourDays, 7, 3650)
	cl(&s.Retention.EventDays, 1, 3650)
	cl(&s.Retention.AuditDays, 30, 3650)
	cl(&s.Retention.TopDays, 1, 365)
	cl(&s.ACME.RenewDays, 5, 60)
	cl(&s.SignIn.SessionHours, 1, 90*24)
	cl(&s.SignIn.IdleHours, 1, s.SignIn.SessionHours)
	cl(&s.Backup.Hour, 0, 23)
	cl(&s.Backup.Keep, 1, 365)
	cl(&s.Backup.Remote.Keep, 0, 3650)
	if t := s.Backup.Remote.Type; t != "s3" && t != "sftp" {
		s.Backup.Remote.Type = ""
	}
	cl(&s.Alerts.CertExpiryDays, 1, 60)
	cl(&s.Alerts.UpstreamDownMinutes, 0, 24*60)
	if s.RequireTwoFactor != "admins" && s.RequireTwoFactor != "everyone" {
		s.RequireTwoFactor = "off"
	}
	if s.OIDC.AdminEmails == nil {
		s.OIDC.AdminEmails = []string{}
	}
}

// EngineSettings are the global options of the public engine. They are part of the published
// configuration, so a change is reviewed and can be rolled back like any other.
type EngineSettings struct {
	TrustedProxies []string `json:"trustedProxies"`
	ClientIPHeader string   `json:"clientIPHeader"` // empty: X-Forwarded-For
	// Proxies are CDNs with a header of their own (config.Global.Proxies).
	Proxies              []config.ProxyGroup `json:"proxies"`
	HTTP3                bool                `json:"http3"`
	MaxHeaderKB          int                 `json:"maxHeaderKB"`
	ReadHeaderTimeoutSec int                 `json:"readHeaderTimeoutSec"`
	IdleTimeoutSec       int                 `json:"idleTimeoutSec"`
	MaxConnections       int                 `json:"maxConnections"`
	DefaultMaxBodyMB     int                 `json:"defaultMaxBodyMB"`
	PHPUploadSpaceMB     int                 `json:"phpUploadSpaceMB,omitempty"`
	CacheMB              int                 `json:"cacheMB"`          // memory for cached upstream answers
	CacheDiskMB          int                 `json:"cacheDiskMB"`      // 0: no cache on disk
	CacheMaxObjectMB     int                 `json:"cacheMaxObjectMB"` // largest answer cached
	CacheMaxAgeHours     int                 `json:"cacheMaxAgeHours"` // longest an answer is kept
	AccessLog            config.AccessLog    `json:"accessLog"`
	GeoIP                bool                `json:"geoip"`
	SiteDefaults         SiteDefaults        `json:"siteDefaults"`
	CrowdSec             struct {
		Enabled     bool   `json:"enabled"`
		URL         string `json:"url"`
		APIKey      string `json:"apiKey"`
		APIKeySet   bool   `json:"apiKeySet"`
		IntervalSec int    `json:"intervalSec"`
	} `json:"crowdsec"`
}

// SiteDefaults are the choices every website follows unless it makes its own (SiteRes.Own).
type SiteDefaults struct {
	RedirectHTTP  bool              `json:"redirectHttp"`  // send visitors from HTTP to HTTPS
	HSTS          bool              `json:"hsts"`          // tell browsers to always use HTTPS
	HSTSMaxAgeSec int               `json:"hstsMaxAgeSec"` // how long browsers remember it
	ErrorPage     *config.ErrorPage `json:"errorPage"`     // nil: the short text
}

// The values websites had before there were defaults. A website saved by an older version
// follows the defaults where it matches these, and keeps its own choice where it differs.
const defaultHSTSMaxAgeSec = 180 * 86400

func defaultSiteDefaults() SiteDefaults {
	return SiteDefaults{RedirectHTTP: true, HSTSMaxAgeSec: defaultHSTSMaxAgeSec}
}

// defaultPHPUploadSpaceMB is stored as 0. An older configuration without it is then the same as before,
// and an update does not show a change that nobody made.
const defaultPHPUploadSpaceMB = 4096

func defaultEngineSettings() EngineSettings {
	e := EngineSettings{TrustedProxies: []string{}, Proxies: []config.ProxyGroup{}, MaxHeaderKB: 64, ReadHeaderTimeoutSec: 10, IdleTimeoutSec: 120, DefaultMaxBodyMB: 100, CacheMB: 64,
		CacheMaxObjectMB: 8, CacheMaxAgeHours: 7 * 24}
	e.AccessLog = config.AccessLog{Enabled: true, MaxSizeMB: 50, MaxFiles: 10}
	e.CrowdSec.IntervalSec = 30
	e.SiteDefaults = defaultSiteDefaults()
	return e
}

func (m *Manager) loadSetting(ctx context.Context, q querier, key string, v any) {
	var raw string
	if err := q.QueryRowContext(ctx, "SELECT value FROM settings WHERE key = ?", key).Scan(&raw); err == nil {
		json.Unmarshal([]byte(raw), v)
	}
}

func (m *Manager) saveSetting(ctx context.Context, q querier, key string, v any) error {
	_, err := q.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, mustJSON(v))
	return err
}

// settings returns the stored console settings; secrets inside are still sealed.
func (m *Manager) settings(ctx context.Context) Settings {
	s := defaultSettings()
	m.loadSetting(ctx, m.db, "console", &s)
	s.clamp()
	return s
}

func (m *Manager) engineSettings(ctx context.Context, q querier) EngineSettings {
	e := defaultEngineSettings()
	m.loadSetting(ctx, q, "engine", &e)
	if e.TrustedProxies == nil {
		e.TrustedProxies = []string{}
	}
	if e.Proxies == nil {
		e.Proxies = []config.ProxyGroup{}
	}
	if e.SiteDefaults.HSTSMaxAgeSec <= 0 {
		e.SiteDefaults.HSTSMaxAgeSec = defaultHSTSMaxAgeSec
	}
	return e
}

func (m *Manager) geoipPath() string {
	return filepath.Join(filepath.Dir(m.opt.ControlSocket), "geoip.mmdb")
}

// geoipUploadPath is where a database the administrator uploaded is kept. The control folder
// the engine reads from is not a volume, so a copy only there would be gone after an update.
func (m *Manager) geoipUploadPath() string { return filepath.Join(m.opt.DataDir, "geoip.mmdb") }

// installGeoIP puts the country database the engine should read into the control folder: the
// one the administrator uploaded, else the one that comes with the image.
func (m *Manager) installGeoIP() {
	dst := m.geoipPath()
	if _, err := os.Stat(m.geoipUploadPath()); err != nil && m.opt.BuiltinGeoIP == "" {
		// A run without a built-in database that already has one in place (an earlier version
		// kept an upload only there): keep it, and keep a copy that lasts.
		if _, err := os.Stat(dst); err == nil {
			if err := copyFileAtomic(dst, m.geoipUploadPath()); err != nil {
				m.log.Warn("cannot keep a copy of the country database", "error", err.Error())
			}
		}
		return
	}
	src := m.geoipUploadPath()
	if _, err := os.Stat(src); err != nil {
		src = m.opt.BuiltinGeoIP
		if _, err := os.Stat(src); err != nil {
			m.log.Warn("the built-in country database is missing", "path", src)
			os.Remove(dst)
			return
		}
	}
	if err := copyFileAtomic(src, dst); err != nil {
		m.log.Warn("cannot install the country database", "error", err.Error())
	}
}

// geoipInfo describes the country database in use, for the interface.
func (m *Manager) geoipInfo() map[string]any {
	out := map[string]any{"installed": false, "source": "", "builtinAvailable": false}
	if m.opt.BuiltinGeoIP != "" {
		if _, err := os.Stat(m.opt.BuiltinGeoIP); err == nil {
			out["builtinAvailable"] = true
		}
	}
	db, err := maxminddb.Open(m.geoipPath())
	if err != nil {
		return out
	}
	defer db.Close()
	out["installed"] = true
	out["type"] = truncate(db.Metadata.DatabaseType, 60)
	out["built"] = time.Unix(int64(db.Metadata.BuildEpoch), 0).UTC().Format("2006-01-02")
	out["source"] = "builtin"
	if _, err := os.Stat(m.geoipUploadPath()); err == nil {
		out["source"] = "uploaded"
	}
	return out
}

func copyFileAtomic(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}

func (m *Manager) settingsRoutes() {
	m.route("GET", "/settings", roleAdmin, "Settings", "Console settings", func(c *ctx) error {
		s := m.settings(c.r.Context())
		s.Backup.PassphraseSet, s.Backup.Passphrase = s.Backup.Passphrase != "", ""
		s.OIDC.ClientSecretSet, s.OIDC.ClientSecret = s.OIDC.ClientSecret != "", ""
		s.Backup.Remote.hide()
		s.RequireTwoFactorSeen = s.RequireTwoFactor
		return c.ok(s)
	})
	m.route("PUT", "/settings", roleAdmin, "Settings", "Change console settings", func(c *ctx) error {
		old := m.settings(c.r.Context())
		in := old
		in.OIDC.ClientSecret, in.Backup.Passphrase = "", ""
		in.Backup.Remote.hide()
		if err := c.bind(&in); err != nil {
			return err
		}
		in.SignIn = old.SignIn // these have a page of their own (PUT /signin-page)
		// Not changed on that page.
		if in.RequireTwoFactor == in.RequireTwoFactorSeen {
			in.RequireTwoFactor = old.RequireTwoFactor
		}
		in.RequireTwoFactorSeen = ""
		in.clamp()
		if ae := c.secondFactorProblem(in.RequireTwoFactor, old.RequireTwoFactor); ae != nil {
			return ae
		}
		remote, ae := m.mergeRemote(in.Backup.Remote, old.Backup.Remote, true)
		if ae != nil {
			return ae
		}
		in.Backup.Remote = remote
		in.PublicURL = strings.TrimRight(strings.TrimSpace(in.PublicURL), "/")
		// An odd one from before stays: refusing it would block every other change on the page.
		if why := publicURLProblem(in.PublicURL); why != "" && in.PublicURL != old.PublicURL {
			return errInvalid([]fieldError{{"publicUrl", why}}, "Check the public address.")
		}
		if in.OIDC.DefaultRole != "" && roleRank(in.OIDC.DefaultRole) == 0 {
			return errInvalid([]fieldError{{"oidc.defaultRole", "Choose viewer, operator, admin or none."}}, "Check the single sign-on role.")
		}
		if in.ACME.Directory != "letsencrypt" && in.ACME.Directory != "letsencrypt-staging" && in.ACME.Directory != "custom" {
			in.ACME.Directory = "letsencrypt"
		}
		if in.ACME.Directory == "custom" && !strings.HasPrefix(in.ACME.CustomURL, "https://") {
			return errInvalid([]fieldError{{"acme.customUrl", "Enter the https:// address of the ACME directory."}}, "Check the certificate authority address.")
		}
		keep := func(newVal *string, oldSealed string, clear bool) {
			switch {
			case *newVal != "":
				*newVal = m.seal(*newVal)
			case clear:
				*newVal = ""
			default:
				*newVal = oldSealed
			}
		}
		keep(&in.OIDC.ClientSecret, old.OIDC.ClientSecret, false)
		keep(&in.Backup.Passphrase, old.Backup.Passphrase, c.query("clearBackupPassphrase") == "1")
		in.Backup.PassphraseSet, in.OIDC.ClientSecretSet = false, false
		if err := m.saveSetting(c.r.Context(), m.db, "console", in); err != nil {
			return err
		}
		c.audit("settings.update", "settings", "console", "Console settings", "Console settings changed")
		return c.noContent()
	})
	m.route("GET", "/settings/engine", roleViewer, "Settings", "Global engine settings (draft)", func(c *ctx) error {
		e := m.engineSettings(c.r.Context(), m.db)
		e.CrowdSec.APIKeySet, e.CrowdSec.APIKey = e.CrowdSec.APIKey != "", ""
		e.PHPUploadSpaceMB = cmp.Or(e.PHPUploadSpaceMB, defaultPHPUploadSpaceMB)
		_, err := os.Stat(m.geoipPath())
		return c.ok(map[string]any{"settings": e, "geoipInstalled": err == nil, "geoip": m.geoipInfo()})
	})
	m.route("GET", "/settings/geoip", roleAny, "Settings", "The country database in use", func(c *ctx) error {
		return c.ok(m.geoipInfo())
	})
	m.route("PUT", "/settings/geoip", roleAdmin, "Settings", "Install a country database (MaxMind or DB-IP .mmdb file)", func(c *ctx) error {
		tmp := m.geoipPath() + ".upload"
		f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
		if err != nil {
			return err
		}
		_, err = io.Copy(f, http.MaxBytesReader(c.w, c.r.Body, 256<<20))
		f.Close()
		if err != nil {
			os.Remove(tmp)
			return err
		}
		db, err := maxminddb.Open(tmp)
		if err != nil {
			os.Remove(tmp)
			return errBad("This is not a country database in .mmdb format.")
		}
		kind := db.Metadata.DatabaseType
		db.Close()
		if !strings.Contains(kind, "Country") && !strings.Contains(kind, "City") {
			os.Remove(tmp)
			return errBad("This database (%s) has no countries. Use a Country or City database.", truncate(kind, 60))
		}
		if err := copyFileAtomic(tmp, m.geoipUploadPath()); err != nil {
			os.Remove(tmp)
			return err
		}
		if err := os.Rename(tmp, m.geoipPath()); err != nil {
			return err
		}
		c.audit("settings.geoip", "settings", "geoip", "Country database", "Country database installed ("+truncate(kind, 60)+")")
		m.kick()
		return c.ok(map[string]any{"type": kind})
	})
	m.route("DELETE", "/settings/geoip", roleAdmin, "Settings", "Remove the country database", func(c *ctx) error {
		if _, err := os.Stat(m.geoipUploadPath()); err != nil && m.geoipInfo()["source"] == "builtin" {
			return errConflict("This is the database that comes with Wabby. It cannot be removed; switch country lookup off instead.")
		}
		builtin := m.geoipInfo()["builtinAvailable"] == true
		if !builtin && m.engineSettings(c.r.Context(), m.db).GeoIP {
			return errConflict("Turn country filtering off and publish before removing the database.")
		}
		os.Remove(m.geoipUploadPath())
		os.Remove(m.geoipPath())
		m.installGeoIP() // back to the built-in one, when the image has it
		if builtin {
			c.audit("settings.geoip", "settings", "geoip", "Country database", "Uploaded country database removed; the built-in one is in use")
			m.kick()
			return c.noContent()
		}
		c.audit("settings.geoip", "settings", "geoip", "Country database", "Country database removed")
		return c.noContent()
	})
	m.route("PUT", "/settings/engine", roleOperator, "Settings", "Change global engine settings (takes effect on publish)", func(c *ctx) error {
		rctx := c.r.Context()
		old := m.engineSettings(rctx, m.db)
		in := old
		in.CrowdSec.APIKey = ""
		in.PHPUploadSpaceMB = cmp.Or(old.PHPUploadSpaceMB, defaultPHPUploadSpaceMB)
		if err := c.bind(&in); err != nil {
			return err
		}
		if in.PHPUploadSpaceMB < 1024 || in.PHPUploadSpaceMB > 1<<20 {
			return errInvalid([]fieldError{{"phpUploadSpaceMB", "Choose between 1024 and 1048576 MB."}}, "Check the space for uploads to PHP websites.")
		}
		if fe := fewConnections(in.MaxConnections, old.MaxConnections); fe != nil {
			return errInvalid(fe, "Check the most connections at once.")
		}
		if in.PHPUploadSpaceMB == defaultPHPUploadSpaceMB {
			in.PHPUploadSpaceMB = 0
		}
		if ae := m.mergeCrowdSecKey(&in, &old); ae != nil {
			return ae
		}
		if in.TrustedProxies == nil {
			in.TrustedProxies = []string{}
		}
		in.ClientIPHeader = strings.TrimSpace(in.ClientIPHeader)
		if strings.EqualFold(in.ClientIPHeader, "X-Forwarded-For") {
			in.ClientIPHeader = ""
		}
		if err := config.CheckClientIPHeader(in.ClientIPHeader); err != nil {
			return errInvalid([]fieldError{{"clientIPHeader", "Write the name of a header, for example CF-Connecting-IP."}}, "Check the header with the visitor's address.")
		}
		if in.CacheDiskMB < 0 || in.CacheDiskMB > 4<<20 {
			return errInvalid([]fieldError{{"cacheDiskMB", "Choose between 0 (off) and 4194304 MB."}}, "Check the disk space for cached answers.")
		}
		if in.CacheMaxObjectMB < 1 || in.CacheMaxObjectMB > 4096 {
			return errInvalid([]fieldError{{"cacheMaxObjectMB", "Choose between 1 and 4096 MB."}}, "Check the largest answer to cache.")
		}
		if in.CacheMaxAgeHours < 1 || in.CacheMaxAgeHours > 30*24 {
			return errInvalid([]fieldError{{"cacheMaxAgeHours", "Choose between 1 and 720 hours."}}, "Check how long answers are kept.")
		}
		if fe := cleanProxyGroups(&in, func(id string) bool { return m.listExists(c.r.Context(), id) }); fe != nil {
			return errInvalid(fe, "Check the CDNs in front of Wabby.")
		}
		if sd := &in.SiteDefaults; sd.HSTSMaxAgeSec < 86400 || sd.HSTSMaxAgeSec > 730*86400 {
			if sd.HSTS {
				return errInvalid([]fieldError{{"siteDefaults.hstsMaxAgeSec", "Choose between 1 and 730 days."}}, "Check how long browsers remember HTTPS.")
			}
			sd.HSTSMaxAgeSec = defaultHSTSMaxAgeSec
		}
		if p := in.SiteDefaults.ErrorPage; p != nil && len(p.HTML) > config.MaxErrorPageBytes {
			return errInvalid([]fieldError{{"siteDefaults.errorPage.html", "The page must be at most 64 KB."}}, "The error page is too large.")
		}
		if in.GeoIP {
			if _, err := os.Stat(m.geoipPath()); err != nil {
				return errInvalid([]fieldError{{"geoip", "Upload a country database first."}}, "No country database is installed.")
			}
		}
		d, err := m.loadDraft(rctx, m.db)
		if err != nil {
			return err
		}
		d.Engine = in
		if ae := m.checkDump(d); ae != nil {
			return ae
		}
		if err := m.saveSetting(rctx, m.db, "engine", in); err != nil {
			return err
		}
		c.audit("settings.engine", "settings", "engine", "Engine settings", "Global engine settings changed (not yet published)")
		m.hub.publish("config", nil)
		return c.noContent()
	})
	m.route("GET", "/system/about/{text}", roleAny, "System", "A text of the About pages: license, third-party or changelog", func(c *ctx) error {
		t, ok := aboutTexts[c.param("text")]
		if !ok {
			return errMissing
		}
		return c.ok(map[string]string{"text": t})
	})
	m.route("GET", "/system/about", roleAny, "System", "Version, links and license", func(c *ctx) error {
		return c.ok(map[string]any{"name": "Wabby", "version": version.Version, "build": version.Build, "copyright": version.Copyright,
			"tagline": version.Tagline, "developer": "Fahed Alhammadi", "source": version.Source,
			"license": "MIT", "website": version.Website, "help": version.Help, "feedback": version.Feedback, "privacy": version.Privacy,
			"publicHttpPort": portOr(c.m.opt.PublicHTTPPort, 80), "publicHttpsPort": portOr(c.m.opt.PublicHTTPSPort, 443)})
	})
}

// mergeCrowdSecKey seals a new key, or fills in the stored one for a key left empty. The stored key belongs to
// the server it was entered for: an operator could otherwise have it sent to a server of their own.
func (m *Manager) mergeCrowdSecKey(in, old *EngineSettings) *apiError {
	n, o := &in.CrowdSec, &old.CrowdSec
	n.APIKeySet = false
	switch {
	case n.APIKey != "":
		n.APIKey = m.seal(n.APIKey)
	case o.APIKey == "" || n.URL == "":
	case sameServer(o.URL, n.URL):
		n.APIKey = o.APIKey
	default:
		return errInvalid([]fieldError{{"crowdsec.apiKey", "Enter the key for the new server. The stored one is only for the server it was entered for."}}, "Check the CrowdSec key.")
	}
	return nil
}

// aboutTexts are the pages of About that are read inside the console, also without a connection.
var aboutTexts = map[string]string{"license": wabby.License, "third-party": wabby.Notice, "changelog": wabby.Changelog}

func versionString() string { return version.Version }

func portOr(p, def int) int {
	if p <= 0 {
		return def
	}
	return p
}

// cleanProxyGroups trims the CDNs with a header of their own and says what is wrong with them.
// X-Forwarded-For is stored as an empty header, as for the general one.
func cleanProxyGroups(e *EngineSettings, exists func(string) bool) []fieldError {
	if e.Proxies == nil {
		e.Proxies = []config.ProxyGroup{}
	}
	if len(e.Proxies) > config.MaxProxyGroups {
		return []fieldError{{"proxies", fmt.Sprintf("At most %d CDNs.", config.MaxProxyGroups)}}
	}
	var fe []fieldError
	for i := range e.Proxies {
		g := &e.Proxies[i]
		f := fmt.Sprintf("proxies.%d", i)
		g.Name = strings.TrimSpace(g.Name)
		g.Header = strings.TrimSpace(g.Header)
		if strings.EqualFold(g.Header, "X-Forwarded-For") {
			g.Header = ""
		}
		ranges := []string{}
		for _, r := range g.Ranges {
			if r = strings.TrimSpace(r); r != "" {
				ranges = append(ranges, r)
			}
		}
		g.Ranges = ranges
		if len(g.Name) > 64 {
			fe = append(fe, fieldError{f + ".name", "At most 64 characters."})
		}
		lists := []string{}
		for _, id := range g.Lists {
			if id = strings.TrimSpace(id); id != "" && !slices.Contains(lists, id) {
				lists = append(lists, id)
			}
		}
		g.Lists = lists
		if len(g.Ranges) == 0 && len(g.Lists) == 0 {
			fe = append(fe, fieldError{f + ".ranges", "Enter the addresses or ranges this CDN connects from, or choose an IP list."})
		}
		for _, r := range g.Ranges {
			if _, err := config.ParseCIDR(r); err != nil {
				fe = append(fe, fieldError{f + ".ranges", fmt.Sprintf("%s is not an address or range.", r)})
				break
			}
		}
		for _, id := range g.Lists {
			if exists != nil && !exists(id) {
				fe = append(fe, fieldError{f + ".lists", "One of the chosen IP lists does not exist."})
				break
			}
		}
		if err := config.CheckClientIPHeader(g.Header); err != nil {
			fe = append(fe, fieldError{f + ".header", "Write the name of a header, for example CF-Connecting-IP."})
		}
	}
	return fe
}

// leastConnections is the lowest limit of all connections. One browser opens several, so with a handful
// anybody could keep everybody else out.
const leastConnections = 100

// fewConnections refuses a limit below that. One that was there before may stay.
func fewConnections(n, old int) []fieldError {
	if n <= 0 || n >= leastConnections || n == old {
		return nil
	}
	return []fieldError{fe("maxConnections", "Use at least %d, or 0 for no limit.", leastConnections)}
}

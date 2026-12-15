package manager

import (
	"fmt"
	"strings"

	"github.com/fahed-alhammadi/wabby/internal/control"
)

// The response cache lives in the engine. The console shows what it holds and clears it: all
// of it, one website, or one address (a host, optionally with the start of a path).

func (m *Manager) cacheRoutes() {
	m.route("GET", "/cache", roleViewer, "Engine", "What the response cache holds", func(c *ctx) error {
		st, err := m.engine.Status(c.r.Context())
		if err != nil {
			return errUnavailable("The engine is not reachable.")
		}
		return c.ok(st.Cache)
	})
	m.route("POST", "/cache/clear", roleOperator, "Engine", "Clear cached answers: all, one website, or one address", func(c *ctx) error {
		var in struct {
			SiteID  string `json:"siteId"`
			Address string `json:"address"`
		}
		if err := c.bind(&in); err != nil {
			return err
		}
		p := control.CachePurge{SiteID: strings.TrimSpace(in.SiteID)}
		names := m.siteNames(c.r.Context())
		if p.SiteID != "" && names[p.SiteID] == "" {
			return errInvalid([]fieldError{{"siteId", "This website does not exist."}}, "Choose a website.")
		}
		if a := strings.TrimSpace(in.Address); a != "" {
			host, path, ok := splitAddress(a)
			if !ok {
				return errInvalid([]fieldError{{"address", "Write an address such as shop.example.com/images/ or https://shop.example.com/page."}}, "Check the address.")
			}
			p.Host, p.Path = host, path
		}
		n, err := m.engine.PurgeCache(c.r.Context(), p)
		if err != nil {
			return errUnavailable("The engine is not reachable.")
		}
		what := "all websites"
		switch {
		case p.Host != "":
			what = p.Host + p.Path
		case p.SiteID != "":
			what = names[p.SiteID]
		}
		word := "answers"
		if n == 1 {
			word = "answer"
		}
		c.audit("cache.clear", "cache", p.SiteID, what, fmt.Sprintf("Cache cleared for %s: %d %s removed", what, n, word))
		return c.ok(map[string]int{"removed": n})
	})
}

// splitAddress turns "https://Shop.example.com/img/?a" into the host and the path prefix.
func splitAddress(a string) (host, path string, ok bool) {
	if i := strings.Index(a, "://"); i >= 0 {
		a = a[i+3:]
	}
	host, path, _ = strings.Cut(a, "/")
	if path != "" || strings.HasSuffix(a, "/") {
		path = "/" + path
	}
	if path == "/" {
		path = ""
	}
	host = strings.ToLower(host)
	if h, _, found := strings.Cut(host, ":"); found {
		host = h
	}
	if host == "" || strings.ContainsAny(host, " \t@") || len(host) > 253 || len(path) > 2000 {
		return "", "", false
	}
	return host, path, true
}

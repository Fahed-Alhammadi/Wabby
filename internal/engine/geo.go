package engine

import (
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/oschwald/maxminddb-golang/v2"
)

// geoDB is the optional country database (MaxMind or DB-IP format). A country is a hint about
// where a client connects from, never proof of who it is.
type geoDB struct {
	mu     sync.RWMutex
	reader *maxminddb.Reader
	path   string
	mtime  time.Time
	dir    string // the only folder a database may be loaded from
}

func (g *geoDB) load(path string, log *slog.Logger) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if path == "" {
		if g.reader != nil {
			g.reader.Close()
			g.reader, g.path = nil, ""
		}
		return
	}
	clean := filepath.Clean(path)
	if g.dir == "" || !strings.HasPrefix(clean, filepath.Clean(g.dir)+string(filepath.Separator)) {
		log.Warn("GeoIP database ignored: it is outside the shared control folder", "path", path)
		return
	}
	fi, err := os.Stat(clean)
	if err != nil {
		log.Warn("GeoIP database not found", "path", path)
		return
	}
	if g.reader != nil && g.path == clean && g.mtime.Equal(fi.ModTime()) {
		return
	}
	r, err := maxminddb.Open(clean)
	if err != nil {
		log.Warn("GeoIP database cannot be read", "path", path, "error", err)
		return
	}
	if g.reader != nil {
		g.reader.Close()
	}
	g.reader, g.path, g.mtime = r, clean, fi.ModTime()
}

func (g *geoDB) loaded() bool {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.reader != nil
}

// country returns the two-letter country code of an address, or "" when unknown.
func (g *geoDB) country(ip netip.Addr) string {
	if !ip.IsValid() {
		return ""
	}
	g.mu.RLock()
	defer g.mu.RUnlock()
	if g.reader == nil {
		return ""
	}
	var rec struct {
		Country struct {
			ISOCode string `maxminddb:"iso_code"`
		} `maxminddb:"country"`
	}
	if err := g.reader.Lookup(ip).Decode(&rec); err != nil {
		return ""
	}
	return rec.Country.ISOCode
}

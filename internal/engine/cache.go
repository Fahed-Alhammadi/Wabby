package engine

import (
	"bytes"
	"container/list"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/config"
)

// respCache keeps answers of upstreams in memory for the proxy routes that ask for it. It is
// one cache for the whole engine with one memory limit; the least recently used answers go
// first. It is emptied whenever a new configuration is applied, so nothing outlives the rules
// it was cached under.
type respCache struct {
	mu    sync.Mutex
	max   int64
	size  int64
	ll    *list.List
	items map[string]*list.Element
}

type cacheEntry struct {
	key      string
	status   int
	header   http.Header
	body     []byte
	stored   time.Time
	expires  time.Time
	vary     []string // request header names the answer depends on
	varyVals []string
	size     int64
}

// maxCacheObject is the largest single answer that is cached.
const maxCacheObject = 8 << 20

func newRespCache() *respCache {
	return &respCache{ll: list.New(), items: map[string]*list.Element{}}
}

// reset empties the cache and sets its memory limit.
func (c *respCache) reset(max int64) {
	c.mu.Lock()
	c.max, c.size = max, 0
	c.ll.Init()
	c.items = map[string]*list.Element{}
	c.mu.Unlock()
}

func (c *respCache) get(key string, r *http.Request) *cacheEntry {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.items[key]
	if !ok {
		return nil
	}
	e := el.Value.(*cacheEntry)
	if time.Now().After(e.expires) {
		c.removeLocked(el)
		return nil
	}
	for i, name := range e.vary {
		if r.Header.Get(name) != e.varyVals[i] {
			return nil
		}
	}
	c.ll.MoveToFront(el)
	return e
}

func (c *respCache) put(e *cacheEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e.size > c.max/4 || e.size > maxCacheObject {
		return
	}
	if el, ok := c.items[e.key]; ok {
		c.removeLocked(el)
	}
	c.items[e.key] = c.ll.PushFront(e)
	c.size += e.size
	for c.size > c.max {
		last := c.ll.Back()
		if last == nil {
			break
		}
		c.removeLocked(last)
	}
}

func (c *respCache) drop(key string) {
	c.mu.Lock()
	if el, ok := c.items[key]; ok {
		c.removeLocked(el)
	}
	c.mu.Unlock()
}

func (c *respCache) removeLocked(el *list.Element) {
	e := el.Value.(*cacheEntry)
	c.ll.Remove(el)
	delete(c.items, e.key)
	c.size -= e.size
}

// cacheKey names one answer: the route, the host, the scheme and the full request target.
func cacheKey(routeID string, r *http.Request, info *reqInfo) string {
	scheme := "http"
	if info.HTTPS {
		scheme = "https"
	}
	return routeID + "\n" + scheme + "\n" + info.Host + "\n" + r.URL.RequestURI()
}

// directives splits a Cache-Control header into lower-case names and their values.
func directives(h http.Header) map[string]string {
	out := map[string]string{}
	for _, line := range h.Values("Cache-Control") {
		for _, part := range strings.Split(line, ",") {
			name, val, _ := strings.Cut(strings.TrimSpace(part), "=")
			if name != "" {
				out[strings.ToLower(name)] = strings.Trim(val, `"`)
			}
		}
	}
	return out
}

// cacheLookupOK says whether a request may be answered from the cache.
func cacheLookupOK(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	if r.Header.Get("Authorization") != "" || r.Header.Get("Upgrade") != "" {
		return false
	}
	d := directives(r.Header)
	if _, ok := d["no-cache"]; ok {
		return false
	}
	if _, ok := d["no-store"]; ok {
		return false
	}
	return !strings.EqualFold(r.Header.Get("Pragma"), "no-cache")
}

// cacheStoreOK says whether the answer to a request may be stored at all.
func cacheStoreOK(r *http.Request) bool {
	if r.Method != http.MethodGet || r.Header.Get("Range") != "" {
		return false
	}
	if r.Header.Get("Authorization") != "" || r.Header.Get("Upgrade") != "" {
		return false
	}
	_, noStore := directives(r.Header)["no-store"]
	return !noStore
}

// freshFor decides how long an answer may be served from the cache, by the rules of a shared
// cache (RFC 9111), on the careful side. Zero means: do not store it.
func freshFor(cfg *config.Cache, r *http.Request, status int, h http.Header, now time.Time) time.Duration {
	if status != http.StatusOK && status != http.StatusMovedPermanently && status != http.StatusPermanentRedirect {
		return 0
	}
	if len(h.Values("Set-Cookie")) > 0 || h.Get("Content-Range") != "" {
		return 0
	}
	d := directives(h)
	for _, name := range []string{"no-store", "no-cache", "private"} {
		if _, ok := d[name]; ok {
			return 0
		}
	}
	vary := varyNames(h)
	for _, v := range vary {
		if v == "*" {
			return 0
		}
	}
	// A compressed answer is only right for clients that asked for that compression.
	if h.Get("Content-Encoding") != "" && !contains(vary, "Accept-Encoding") {
		return 0
	}
	_, public := d["public"]
	_, shared := d["s-maxage"]
	// An answer to a request with cookies may be personal. Keep it only when the upstream says
	// plainly that it is for everyone.
	if r.Header.Get("Cookie") != "" && !public && !shared {
		return 0
	}
	var ttl time.Duration
	switch {
	case shared:
		ttl = seconds(d["s-maxage"])
	case d["max-age"] != "":
		ttl = seconds(d["max-age"])
	case h.Get("Expires") != "":
		if exp, err := http.ParseTime(h.Get("Expires")); err == nil {
			ttl = exp.Sub(now)
		}
	default:
		ttl = time.Duration(cfg.TTLSec) * time.Second
	}
	// Time the answer already spent in a cache in front of the upstream counts.
	ttl -= seconds(h.Get("Age"))
	if ttl > config.MaxCacheTTLSec*time.Second {
		ttl = config.MaxCacheTTLSec * time.Second
	}
	if ttl < time.Second {
		return 0
	}
	return ttl
}

func seconds(s string) time.Duration {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 0 {
		return 0
	}
	return time.Duration(n) * time.Second
}

func varyNames(h http.Header) []string {
	var out []string
	for _, line := range h.Values("Vary") {
		for _, part := range strings.Split(line, ",") {
			if name := strings.TrimSpace(part); name != "" {
				out = append(out, http.CanonicalHeaderKey(name))
			}
		}
	}
	return out
}

// cacheWriter passes an answer on to the client and keeps a copy for the cache.
type cacheWriter struct {
	http.ResponseWriter
	status int
	header http.Header
	buf    bytes.Buffer
	over   bool
}

func (w *cacheWriter) WriteHeader(code int) {
	if w.status == 0 && (code < 100 || code >= 200) {
		w.status = code
		// Copied before the engine adds its own headers (request ID, HSTS, security headers):
		// those are added again each time the answer is served.
		w.header = w.Header().Clone()
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *cacheWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	if !w.over {
		if w.buf.Len()+len(p) > maxCacheObject {
			w.over = true
			w.buf = bytes.Buffer{}
		} else {
			w.buf.Write(p)
		}
	}
	return w.ResponseWriter.Write(p)
}

func (w *cacheWriter) Flush() { http.NewResponseController(w.ResponseWriter).Flush() } //nolint:errcheck

func (w *cacheWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// entry turns the copy into a cache entry, or nil when the answer must not be stored.
func (w *cacheWriter) entry(cfg *config.Cache, key string, r *http.Request) *cacheEntry {
	if w.status == 0 || w.over {
		return nil
	}
	now := time.Now()
	ttl := freshFor(cfg, r, w.status, w.header, now)
	if ttl == 0 {
		return nil
	}
	// A body shorter than announced means the upstream stopped half way.
	if cl := w.header.Get("Content-Length"); cl != "" {
		if n, err := strconv.Atoi(cl); err != nil || n != w.buf.Len() {
			return nil
		}
	}
	e := &cacheEntry{key: key, status: w.status, header: w.header, body: w.buf.Bytes(), stored: now, expires: now.Add(ttl), vary: varyNames(w.header)}
	e.header.Del("X-Cache")
	e.size = int64(len(e.body)) + 512
	for name, vals := range e.header {
		e.size += int64(len(name))
		for _, v := range vals {
			e.size += int64(len(v))
		}
	}
	for _, name := range e.vary {
		e.varyVals = append(e.varyVals, r.Header.Get(name))
	}
	return e
}

// serve answers a request from an entry. Conditional and range requests are answered from the
// stored body, as they would be for a file.
func (e *cacheEntry) serve(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	for name, vals := range e.header {
		h[name] = append([]string(nil), vals...)
	}
	h.Set("Age", strconv.Itoa(int(time.Since(e.stored).Seconds())))
	h.Set("X-Cache", "HIT")
	if e.status != http.StatusOK {
		w.WriteHeader(e.status)
		if r.Method != http.MethodHead {
			w.Write(e.body) //nolint:errcheck
		}
		return
	}
	h.Del("Content-Length")
	var mod time.Time
	if t, err := http.ParseTime(h.Get("Last-Modified")); err == nil {
		mod = t
	}
	http.ServeContent(w, r, "", mod, bytes.NewReader(e.body))
}

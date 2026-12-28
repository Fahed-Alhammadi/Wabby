package engine

import (
	"bytes"
	"container/list"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/config"
	"github.com/fahed-alhammadi/wabby/internal/control"
)

// respCache keeps answers of upstreams for the proxy routes that ask for it. It has two
// levels, one for the whole engine:
//   - memory: fast, limited by Settings, lost when the engine stops;
//   - disk (when switched on): files in the cache folder, larger, kept across restarts and
//     updates. Each answer is two files: <hash>.json with its headers and <hash>-<n>.body.
//
// The least recently used answers go first on each level. Every answer carries a stamp of
// its website's configuration: a new configuration drops only the answers of websites whose
// configuration changed, so nothing outlives the rules it was cached under.
type respCache struct {
	mu    sync.Mutex
	max   int64 // memory limit
	size  int64
	ll    *list.List
	items map[string]*list.Element

	dir      string // cache folder; empty when the engine has none
	diskMax  int64
	diskSize int64
	dl       *list.List
	ditems   map[string]*list.Element

	maxObject int64
	maxTTL    time.Duration
	gen       map[string]string // website ID -> stamp of its configuration; nil until configured
	writes    chan struct{}     // limits the files written at the same time
	stop      chan struct{}
	log       *slog.Logger
}

type cacheEntry struct {
	key      string
	site     string // website ID
	gen      string // stamp of the website's configuration when the answer was stored
	host     string
	uri      string // path and query
	status   int
	header   http.Header
	body     []byte // the body, for an answer in memory
	file     string // the body file, for an answer on disk
	bodyLen  int64
	stored   time.Time
	expires  time.Time
	vary     []string // request header names the answer depends on
	varyVals []string
	size     int64
	spill    string // a temporary file holding the body, when it was too large to keep in memory
}

// memObjectMax is the largest answer kept in memory. Larger answers, up to the limit in
// Settings, go to disk only.
const memObjectMax = 8 << 20

// diskMeta is what <hash>.json holds.
type diskMeta struct {
	Key      string      `json:"key"`
	Site     string      `json:"site"`
	Gen      string      `json:"gen"`
	Host     string      `json:"host"`
	URI      string      `json:"uri"`
	Status   int         `json:"status"`
	Header   http.Header `json:"header"`
	Body     string      `json:"body"` // file name, in the same folder
	BodyLen  int64       `json:"bodyLen"`
	Stored   time.Time   `json:"stored"`
	Expires  time.Time   `json:"expires"`
	Vary     []string    `json:"vary,omitempty"`
	VaryVals []string    `json:"varyVals,omitempty"`
}

func newRespCache() *respCache {
	return &respCache{ll: list.New(), items: map[string]*list.Element{}, dl: list.New(), ditems: map[string]*list.Element{},
		maxObject: memObjectMax, maxTTL: config.DefaultCacheMaxTTLSec * time.Second, writes: make(chan struct{}, 4), log: slog.Default()}
}

// cacheLimits are the parts of the configuration the cache follows.
type cacheLimits struct {
	mem, disk, maxObject int64
	maxTTL               time.Duration
}

// configure applies new limits and the stamps of a new configuration. Answers of websites
// whose configuration changed or that are gone are dropped; the rest stay.
func (c *respCache) configure(l cacheLimits, gen map[string]string) {
	if l.maxObject <= 0 {
		l.maxObject = memObjectMax
	}
	if l.maxTTL <= 0 {
		l.maxTTL = config.DefaultCacheMaxTTLSec * time.Second
	}
	c.mu.Lock()
	c.max, c.maxObject, c.maxTTL = l.mem, l.maxObject, l.maxTTL
	if c.dir == "" {
		l.disk = 0
	}
	c.diskMax = l.disk
	c.gen = gen
	var files []string
	stale := func(e *cacheEntry) bool {
		return gen[e.site] != e.gen || e.expires.After(e.stored.Add(l.maxTTL))
	}
	for el := c.ll.Front(); el != nil; {
		next := el.Next()
		if stale(el.Value.(*cacheEntry)) {
			c.removeLocked(el)
		}
		el = next
	}
	for el := c.dl.Front(); el != nil; {
		next := el.Next()
		if c.diskMax == 0 || stale(el.Value.(*cacheEntry)) {
			files = append(files, c.removeDiskLocked(el)...)
		}
		el = next
	}
	c.evictLocked()
	files = append(files, c.evictDiskLocked()...)
	c.mu.Unlock()
	removeFiles(files)
}

// reset empties the memory level and sets its limit. Used by tests.
func (c *respCache) reset(max int64) {
	c.mu.Lock()
	c.max, c.size = max, 0
	c.ll.Init()
	c.items = map[string]*list.Element{}
	c.mu.Unlock()
}

// open sets the cache folder and reads back the answers stored there by the last run. Whether
// they are used is decided by the next configure.
func (c *respCache) open(dir string, log *slog.Logger) error {
	if log != nil {
		c.log = log
	}
	if err := os.MkdirAll(filepath.Join(dir, "tmp"), 0o700); err != nil {
		return err
	}
	// Temporary files of a write that never finished.
	if list, err := os.ReadDir(filepath.Join(dir, "tmp")); err == nil {
		for _, f := range list {
			os.Remove(filepath.Join(dir, "tmp", f.Name()))
		}
	}
	type found struct {
		e    *cacheEntry
		size int64
	}
	var entries []found
	used := map[string]bool{}
	var bodies []string
	now := time.Now()
	subs, _ := os.ReadDir(dir)
	for _, s := range subs {
		if !s.IsDir() || len(s.Name()) != 2 {
			continue
		}
		sub := filepath.Join(dir, s.Name())
		files, _ := os.ReadDir(sub)
		for _, f := range files {
			path := filepath.Join(sub, f.Name())
			if strings.HasSuffix(f.Name(), ".body") {
				bodies = append(bodies, path)
				continue
			}
			if !strings.HasSuffix(f.Name(), ".json") {
				continue
			}
			var m diskMeta
			b, err := os.ReadFile(path)
			if err != nil || json.Unmarshal(b, &m) != nil || m.Key == "" || !m.Expires.After(now) ||
				strings.ContainsAny(m.Body, `/\`) || m.Body == "" {
				os.Remove(path)
				continue
			}
			body := filepath.Join(sub, m.Body)
			st, err := os.Stat(body)
			if err != nil || st.Size() != m.BodyLen {
				os.Remove(path)
				continue
			}
			used[body] = true
			e := &cacheEntry{key: m.Key, site: m.Site, gen: m.Gen, host: m.Host, uri: m.URI, status: m.Status, header: m.Header,
				file: body, bodyLen: m.BodyLen, stored: m.Stored, expires: m.Expires, vary: m.Vary, varyVals: m.VaryVals}
			e.size = m.BodyLen + int64(len(b))
			entries = append(entries, found{e, e.size})
		}
	}
	// Bodies no description points to.
	for _, b := range bodies {
		if !used[b] {
			os.Remove(b)
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].e.stored.Before(entries[j].e.stored) })
	c.mu.Lock()
	c.dir = dir
	for _, f := range entries {
		c.ditems[f.e.key] = c.dl.PushFront(f.e)
		c.diskSize += f.size
	}
	c.mu.Unlock()
	if len(entries) > 0 {
		c.log.Info("cached answers read back from disk", "count", len(entries))
	}
	c.stop = make(chan struct{})
	go c.sweepLoop(c.stop)
	return nil
}

func (c *respCache) close() {
	if c.stop != nil {
		close(c.stop)
		c.stop = nil
	}
}

// sweepLoop removes expired answers now and then, so the disk does not keep them until it is full.
func (c *respCache) sweepLoop(stop chan struct{}) {
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			now := time.Now()
			c.purge(func(e *cacheEntry) bool { return !e.expires.After(now) })
		}
	}
}

func varyOK(e *cacheEntry, r *http.Request) bool {
	for i, name := range e.vary {
		if r.Header.Get(name) != e.varyVals[i] {
			return false
		}
	}
	return true
}

// get finds a stored answer. An answer on disk small enough for memory is copied there.
func (c *respCache) get(key string, r *http.Request) *cacheEntry {
	now := time.Now()
	c.mu.Lock()
	if el, ok := c.items[key]; ok {
		e := el.Value.(*cacheEntry)
		if now.After(e.expires) {
			c.removeLocked(el)
		} else if varyOK(e, r) {
			c.ll.MoveToFront(el)
			c.mu.Unlock()
			return e
		} else {
			c.mu.Unlock()
			return nil
		}
	}
	el, ok := c.ditems[key]
	if !ok {
		c.mu.Unlock()
		return nil
	}
	e := el.Value.(*cacheEntry)
	if now.After(e.expires) {
		files := c.removeDiskLocked(el)
		c.mu.Unlock()
		removeFiles(files)
		return nil
	}
	if !varyOK(e, r) {
		c.mu.Unlock()
		return nil
	}
	c.dl.MoveToFront(el)
	mem := e.bodyLen <= memObjectMax && e.size <= c.max/4
	c.mu.Unlock()
	if mem {
		if body, err := os.ReadFile(e.file); err == nil && int64(len(body)) == e.bodyLen {
			m := *e
			m.file, m.body = "", body
			c.mu.Lock()
			if c.gen == nil || c.gen[m.site] == m.gen {
				c.putMemLocked(&m)
			}
			c.mu.Unlock()
			return &m
		}
	}
	return e
}

// put stores an answer: in memory when it is small enough, and on disk when the disk level is
// on. A temporary body file is always used up or removed.
func (c *respCache) put(e *cacheEntry) {
	c.mu.Lock()
	if c.gen != nil && c.gen[e.site] != e.gen {
		// Stored under a configuration that has been replaced since.
		c.mu.Unlock()
		removeFiles([]string{e.spill})
		return
	}
	if e.body != nil && e.bodyLen <= memObjectMax {
		c.putMemLocked(e)
	}
	disk := c.diskMax > 0 && e.bodyLen <= c.maxObject && e.size <= c.diskMax/4
	c.mu.Unlock()
	if !disk {
		removeFiles([]string{e.spill})
		return
	}
	if e.spill != "" {
		c.writeDisk(e)
		return
	}
	select {
	case c.writes <- struct{}{}:
		go func() {
			defer func() { <-c.writes }()
			c.writeDisk(e)
		}()
	default:
		// Disk busy: this answer stays in memory only.
	}
}

func (c *respCache) putMemLocked(e *cacheEntry) {
	if e.size > c.max/4 {
		return
	}
	if el, ok := c.items[e.key]; ok {
		c.removeLocked(el)
	}
	c.items[e.key] = c.ll.PushFront(e)
	c.size += e.size
	c.evictLocked()
}

func (c *respCache) evictLocked() {
	for c.size > c.max {
		last := c.ll.Back()
		if last == nil {
			break
		}
		c.removeLocked(last)
	}
}

func (c *respCache) evictDiskLocked() (files []string) {
	for c.diskSize > c.diskMax {
		last := c.dl.Back()
		if last == nil {
			break
		}
		files = append(files, c.removeDiskLocked(last)...)
	}
	return files
}

func randomName() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// writeDisk writes the two files of an answer and adds it to the disk level.
func (c *respCache) writeDisk(e *cacheEntry) {
	c.mu.Lock()
	dir := c.dir
	c.mu.Unlock()
	if dir == "" {
		removeFiles([]string{e.spill})
		return
	}
	sum := sha256.Sum256([]byte(e.key))
	name := hex.EncodeToString(sum[:])
	sub := filepath.Join(dir, name[:2])
	bodyName := name + "-" + randomName() + ".body"
	body := filepath.Join(sub, bodyName)
	fail := func(err error) {
		c.log.Warn("cannot store an answer in the disk cache", "error", err)
		removeFiles([]string{e.spill, body})
	}
	if err := os.MkdirAll(sub, 0o700); err != nil {
		fail(err)
		return
	}
	if e.spill != "" {
		if err := os.Rename(e.spill, body); err != nil {
			fail(err)
			return
		}
	} else if err := writeFileAtomic(filepath.Join(dir, "tmp"), body, e.body); err != nil {
		fail(err)
		return
	}
	m := diskMeta{Key: e.key, Site: e.site, Gen: e.gen, Host: e.host, URI: e.uri, Status: e.status, Header: e.header,
		Body: bodyName, BodyLen: e.bodyLen, Stored: e.stored, Expires: e.expires, Vary: e.vary, VaryVals: e.varyVals}
	meta, _ := json.Marshal(m)
	if err := writeFileAtomic(filepath.Join(dir, "tmp"), filepath.Join(sub, name+".json"), meta); err != nil {
		os.Remove(body)
		fail(err)
		return
	}
	d := *e
	d.body, d.spill, d.file = nil, "", body
	d.size = e.bodyLen + int64(len(meta))
	c.mu.Lock()
	if c.dir != dir || c.diskMax == 0 || (c.gen != nil && c.gen[d.site] != d.gen) {
		c.mu.Unlock()
		removeFiles([]string{body, filepath.Join(sub, name+".json")})
		return
	}
	var files []string
	if el, ok := c.ditems[d.key]; ok {
		old := el.Value.(*cacheEntry)
		c.dl.Remove(el)
		delete(c.ditems, d.key)
		c.diskSize -= old.size
		if old.file != body {
			files = append(files, old.file) // its description was just replaced
		}
	}
	c.ditems[d.key] = c.dl.PushFront(&d)
	c.diskSize += d.size
	files = append(files, c.evictDiskLocked()...)
	c.mu.Unlock()
	removeFiles(files)
}

func writeFileAtomic(tmpDir, path string, data []byte) error {
	f, err := os.CreateTemp(tmpDir, "w-*")
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(f.Name())
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(f.Name())
		return err
	}
	if err := os.Rename(f.Name(), path); err != nil {
		os.Remove(f.Name())
		return err
	}
	return nil
}

func removeFiles(paths []string) {
	for _, p := range paths {
		if p != "" {
			os.Remove(p)
		}
	}
}

func (c *respCache) drop(key string) {
	c.mu.Lock()
	var files []string
	if el, ok := c.items[key]; ok {
		c.removeLocked(el)
	}
	if el, ok := c.ditems[key]; ok {
		files = c.removeDiskLocked(el)
	}
	c.mu.Unlock()
	removeFiles(files)
}

// purge removes every answer that matches, on both levels, and says how many there were.
func (c *respCache) purge(match func(*cacheEntry) bool) int {
	c.mu.Lock()
	n := 0
	var files []string
	inMem := map[string]bool{}
	for el := c.ll.Front(); el != nil; {
		next := el.Next()
		if e := el.Value.(*cacheEntry); match(e) {
			c.removeLocked(el)
			inMem[e.key] = true
			n++
		}
		el = next
	}
	for el := c.dl.Front(); el != nil; {
		next := el.Next()
		e := el.Value.(*cacheEntry)
		if match(e) {
			if !inMem[e.key] {
				n++ // counted once when it was on both levels
			}
			files = append(files, c.removeDiskLocked(el)...)
		}
		el = next
	}
	c.mu.Unlock()
	removeFiles(files)
	return n
}

// purgeMatch builds the test for a Clear cache request: a website, a host, and a path prefix.
// Empty parts match everything.
func purgeMatch(site, host, path string) func(*cacheEntry) bool {
	host = strings.ToLower(host)
	return func(e *cacheEntry) bool {
		return (site == "" || e.site == site) && (host == "" || strings.EqualFold(e.host, host)) &&
			(path == "" || strings.HasPrefix(e.uri, path))
	}
}

func (c *respCache) status() control.CacheStatus {
	c.mu.Lock()
	defer c.mu.Unlock()
	return control.CacheStatus{Entries: c.ll.Len(), Bytes: c.size, MaxBytes: c.max, DiskOn: c.diskMax > 0,
		DiskEntries: c.dl.Len(), DiskBytes: c.diskSize, DiskMaxBytes: c.diskMax}
}

func (c *respCache) removeLocked(el *list.Element) {
	e := el.Value.(*cacheEntry)
	c.ll.Remove(el)
	delete(c.items, e.key)
	c.size -= e.size
}

// removeDiskLocked takes an answer off the disk level and returns its files, which the caller
// removes once the lock is released.
func (c *respCache) removeDiskLocked(el *list.Element) []string {
	e := el.Value.(*cacheEntry)
	c.dl.Remove(el)
	delete(c.ditems, e.key)
	c.diskSize -= e.size
	sum := sha256.Sum256([]byte(e.key))
	name := hex.EncodeToString(sum[:])
	return []string{e.file, filepath.Join(c.dir, name[:2], name+".json")}
}

// siteGens stamps the configuration of every website: the website itself, the pools its routes
// send requests to, and the answer check of a cached route, if it has one. An answer stored under
// one stamp is not served under another.
func siteGens(s *config.Snapshot) map[string]string {
	pools := map[string]*config.Pool{}
	for i := range s.Pools {
		pools[s.Pools[i].ID] = &s.Pools[i]
	}
	profiles := map[string]*config.SecurityProfile{}
	for i := range s.Profiles {
		profiles[s.Profiles[i].ID] = &s.Profiles[i]
	}
	out := make(map[string]string, len(s.Sites))
	for i := range s.Sites {
		site := &s.Sites[i]
		h := sha256.New()
		enc := json.NewEncoder(h)
		enc.Encode(site) //nolint:errcheck
		for _, r := range site.Routes {
			if r.Action.Proxy != nil {
				enc.Encode(pools[r.Action.Proxy.PoolID]) //nolint:errcheck
				if check := respStamp(profiles[orDefault(r.ProfileID, site.ProfileID)]); check != nil && r.Action.Proxy.Cache != nil {
					enc.Encode(check) //nolint:errcheck
				}
			}
		}
		out[site.ID] = hex.EncodeToString(h.Sum(nil)[:12])
	}
	return out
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
// cache (RFC 9111), on the careful side. Zero means: do not store it. maxTTL is the longest
// time set in Settings.
func freshFor(cfg *config.Cache, r *http.Request, status int, h http.Header, now time.Time, maxTTL time.Duration) time.Duration {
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
	// An answer to a request with cookies, or to a visitor the app was told about, may be personal. Keep it only when the upstream says
	// plainly that it is for everyone.
	if (r.Header.Get("Cookie") != "" || infoFrom(r).personal) && !public && !shared {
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
	if maxTTL <= 0 || maxTTL > config.MaxCacheTTLSec*time.Second {
		maxTTL = config.MaxCacheTTLSec * time.Second
	}
	if ttl > maxTTL {
		ttl = maxTTL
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

// cacheWriter passes an answer on to the client and keeps a copy for the cache: in memory up
// to memObjectMax, then in a temporary file when the disk level is on and the answer stays
// within the largest size set in Settings.
type cacheWriter struct {
	http.ResponseWriter
	cache  *respCache
	status int
	header http.Header
	buf    bytes.Buffer
	n      int64
	spill  *os.File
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
		w.keep(p)
	}
	return w.ResponseWriter.Write(p)
}

func (w *cacheWriter) keep(p []byte) {
	next := w.n + int64(len(p))
	if w.spill == nil && next <= memObjectMax {
		w.buf.Write(p)
		w.n = next
		return
	}
	w.cache.mu.Lock()
	dir, disk, max := w.cache.dir, w.cache.diskMax > 0, w.cache.maxObject
	w.cache.mu.Unlock()
	if !disk || dir == "" || next > max {
		w.giveUp()
		return
	}
	if w.spill == nil {
		f, err := os.CreateTemp(filepath.Join(dir, "tmp"), "b-*")
		if err != nil {
			w.giveUp()
			return
		}
		w.spill = f
		if _, err := f.Write(w.buf.Bytes()); err != nil {
			w.giveUp()
			return
		}
		w.buf = bytes.Buffer{}
	}
	if _, err := w.spill.Write(p); err != nil {
		w.giveUp()
		return
	}
	w.n = next
}

func (w *cacheWriter) giveUp() {
	w.over = true
	w.buf = bytes.Buffer{}
	w.release()
}

// release removes the temporary file if nothing took it over.
func (w *cacheWriter) release() {
	if w.spill != nil {
		w.spill.Close()
		os.Remove(w.spill.Name())
		w.spill = nil
	}
}

func (w *cacheWriter) Flush() { http.NewResponseController(w.ResponseWriter).Flush() } //nolint:errcheck

func (w *cacheWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// entry turns the copy into a cache entry, or nil when the answer must not be stored.
func (w *cacheWriter) entry(cfg *config.Cache, key string, r *http.Request, info *reqInfo, gen string) *cacheEntry {
	if w.status == 0 || w.over {
		return nil
	}
	now := time.Now()
	w.cache.mu.Lock()
	maxTTL := w.cache.maxTTL
	w.cache.mu.Unlock()
	ttl := freshFor(cfg, r, w.status, w.header, now, maxTTL)
	if ttl == 0 {
		return nil
	}
	// A body shorter than announced means the upstream stopped half way.
	if cl := w.header.Get("Content-Length"); cl != "" {
		if n, err := strconv.ParseInt(cl, 10, 64); err != nil || n != w.n {
			return nil
		}
	}
	e := &cacheEntry{key: key, site: info.SiteID, gen: gen, host: info.Host, uri: r.URL.RequestURI(), status: w.status,
		header: w.header, bodyLen: w.n, stored: now, expires: now.Add(ttl), vary: varyNames(w.header)}
	if w.spill != nil {
		if err := w.spill.Close(); err != nil {
			os.Remove(w.spill.Name())
			w.spill = nil
			return nil
		}
		e.spill = w.spill.Name()
		w.spill = nil // the cache takes the file over
	} else {
		e.body = w.buf.Bytes()
	}
	e.header.Del("X-Cache")
	e.size = e.bodyLen + 512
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

// open gives the body of an entry to read. The caller closes it.
func (e *cacheEntry) open() (io.ReadSeeker, func(), error) {
	if e.file == "" {
		return bytes.NewReader(e.body), func() {}, nil
	}
	f, err := os.Open(e.file)
	if err != nil {
		return nil, nil, err
	}
	return f, func() { f.Close() }, nil
}

// serve answers a request from an entry. Conditional and range requests are answered from the
// stored body, as they would be for a file.
func (e *cacheEntry) serve(w http.ResponseWriter, r *http.Request, body io.ReadSeeker) {
	h := w.Header()
	for name, vals := range e.header {
		h[name] = append([]string(nil), vals...)
	}
	h.Set("Age", strconv.Itoa(int(time.Since(e.stored).Seconds())))
	h.Set("X-Cache", "HIT")
	if e.status != http.StatusOK {
		w.WriteHeader(e.status)
		if r.Method != http.MethodHead {
			io.Copy(w, body) //nolint:errcheck
		}
		return
	}
	h.Del("Content-Length")
	var mod time.Time
	if t, err := http.ParseTime(h.Get("Last-Modified")); err == nil {
		mod = t
	}
	http.ServeContent(w, r, "", mod, body)
}

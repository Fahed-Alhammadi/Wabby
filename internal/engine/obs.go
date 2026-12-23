package engine

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/control"
	"github.com/fahed-alhammadi/wabby/internal/hll"
)

// rotatingFile appends lines to a file and rotates it by size, keeping a bounded number of
// older files (name.1 is the newest of them). With an age limit it also starts a new file
// every day and removes the older files whose last line is older than the limit.
type rotatingFile struct {
	mu        sync.Mutex
	dir       string
	name      string
	maxSize   int64
	maxFiles  int
	maxAge    time.Duration
	f         *os.File
	size      int64
	started   time.Time // when the current file was started, as near as known
	lastPrune time.Time
	now       func() time.Time
}

func newRotatingFile(dir, name string, maxSizeMB, maxFiles int) *rotatingFile {
	return &rotatingFile{dir: dir, name: name, maxSize: int64(maxSizeMB) << 20, maxFiles: maxFiles, now: time.Now}
}

func (r *rotatingFile) setLimits(maxSizeMB, maxFiles, maxAgeDays int) {
	r.mu.Lock()
	r.maxSize = int64(maxSizeMB) << 20
	r.maxFiles = maxFiles
	r.maxAge = time.Duration(maxAgeDays) * 24 * time.Hour
	r.prune()
	r.mu.Unlock()
}

// prune removes the older files whose last line is older than the age limit. The oldest
// files have the highest numbers, so the numbering stays without gaps.
func (r *rotatingFile) prune() {
	r.lastPrune = r.now()
	if r.maxAge <= 0 || r.dir == "" {
		return
	}
	cut := r.now().Add(-r.maxAge)
	base := filepath.Join(r.dir, r.name)
	for i := 1; i < 1000; i++ {
		p := fmt.Sprintf("%s.%d", base, i)
		st, err := os.Stat(p)
		if err != nil {
			return
		}
		if st.ModTime().Before(cut) {
			for j := i; ; j++ {
				if os.Remove(fmt.Sprintf("%s.%d", base, j)) != nil {
					return
				}
			}
		}
	}
}

// newDay says whether the current file was started on an earlier day than now.
func (r *rotatingFile) newDay() bool {
	if r.maxAge <= 0 || r.started.IsZero() {
		return false
	}
	y1, m1, d1 := r.started.Date()
	y2, m2, d2 := r.now().Date()
	return y1 != y2 || m1 != m2 || d1 != d2
}

func (r *rotatingFile) open() error {
	if r.dir == "" {
		return fmt.Errorf("no log folder")
	}
	if err := os.MkdirAll(r.dir, 0o750); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(r.dir, r.name), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o640)
	if err != nil {
		return err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	r.f, r.size = f, st.Size()
	r.started = r.now()
	if st.Size() > 0 {
		r.started = st.ModTime() // older than that it cannot be
	}
	return nil
}

func (r *rotatingFile) write(line []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.f == nil {
		if err := r.open(); err != nil {
			return err
		}
	}
	if r.size > 0 && (r.size+int64(len(line)) > r.maxSize || r.newDay()) {
		r.rotate()
		r.prune()
		if r.f == nil {
			if err := r.open(); err != nil {
				return err
			}
		}
	}
	n, err := r.f.Write(line)
	r.size += int64(n)
	if r.maxAge > 0 && r.now().Sub(r.lastPrune) > time.Hour {
		r.prune()
	}
	return err
}

func (r *rotatingFile) rotate() {
	r.f.Close()
	r.f = nil
	base := filepath.Join(r.dir, r.name)
	os.Remove(fmt.Sprintf("%s.%d", base, r.maxFiles-1))
	for i := r.maxFiles - 2; i >= 1; i-- {
		os.Rename(fmt.Sprintf("%s.%d", base, i), fmt.Sprintf("%s.%d", base, i+1))
	}
	if r.maxFiles > 1 {
		os.Rename(base, base+".1")
	} else {
		os.Remove(base)
	}
}

func (r *rotatingFile) close() {
	r.mu.Lock()
	if r.f != nil {
		r.f.Close()
		r.f = nil
	}
	r.mu.Unlock()
}

// accessLogger writes request logs without ever blocking the traffic path: entries go through
// a bounded queue and are dropped (and counted) when the disk cannot keep up.
type accessLogger struct {
	file    *rotatingFile
	queue   chan control.LogEntry
	dropped atomic.Uint64
	seq     atomic.Uint64
	enabled atomic.Bool
	maskIPs atomic.Bool

	mu   sync.Mutex
	ring []control.LogEntry
	head int
	full bool
	done chan struct{}

	// closeMu lets close wait for entries that are being queued. A request that is still
	// running when the engine shuts down logs after close; that entry is dropped, never sent
	// on the closed queue.
	closeMu sync.RWMutex
	closed  bool
}

const logRingSize = 4096

func newAccessLogger(dir string) *accessLogger {
	l := &accessLogger{file: newRotatingFile(dir, "access.log", 50, 10),
		queue: make(chan control.LogEntry, 8192), ring: make([]control.LogEntry, logRingSize), done: make(chan struct{})}
	l.enabled.Store(true)
	go l.run()
	return l
}

func (l *accessLogger) run() {
	defer close(l.done)
	for e := range l.queue {
		l.mu.Lock()
		l.ring[l.head] = e
		l.head = (l.head + 1) % len(l.ring)
		if l.head == 0 {
			l.full = true
		}
		l.mu.Unlock()
		b, err := json.Marshal(e)
		if err != nil {
			continue
		}
		if err := l.file.write(append(b, '\n')); err != nil {
			l.dropped.Add(1)
		}
	}
}

func (l *accessLogger) log(e control.LogEntry) {
	if !l.enabled.Load() {
		return
	}
	l.closeMu.RLock()
	defer l.closeMu.RUnlock()
	if l.closed {
		return
	}
	e.Seq = l.seq.Add(1)
	select {
	case l.queue <- e:
	default:
		l.dropped.Add(1)
	}
}

// after returns up to limit entries with a sequence number greater than seq, oldest first.
func (l *accessLogger) after(seq uint64, limit int) []control.LogEntry {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := l.head
	start := 0
	if l.full {
		n = len(l.ring)
		start = l.head
	}
	out := make([]control.LogEntry, 0, 64)
	for i := 0; i < n; i++ {
		e := l.ring[(start+i)%len(l.ring)]
		if e.Seq > seq {
			out = append(out, e)
		}
	}
	if limit > 0 && len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out
}

func (l *accessLogger) close() {
	l.closeMu.Lock()
	if l.closed {
		l.closeMu.Unlock()
		return
	}
	l.closed = true
	close(l.queue)
	l.closeMu.Unlock()
	<-l.done
	l.file.close()
}

// maskIP hides the host part of an address: the last octet of IPv4, the last 80 bits of IPv6.
func maskIP(a netip.Addr) string {
	if !a.IsValid() {
		return ""
	}
	bits := 24
	if a.Is6() {
		bits = 48
	}
	p, err := a.Prefix(bits)
	if err != nil {
		return ""
	}
	return p.Addr().String()
}

// eventLog keeps recent events in memory for the console and appends them to a file.
type eventLog struct {
	mu   sync.Mutex
	file *rotatingFile
	ring []control.Event
	head int
	full bool
	seq  uint64
}

const eventRingSize = 4096

func newEventLog(dir string) *eventLog {
	return &eventLog{file: newRotatingFile(dir, "events.log", 20, 5), ring: make([]control.Event, eventRingSize)}
}

func (l *eventLog) add(e control.Event) {
	if e.Time.IsZero() {
		e.Time = time.Now().UTC()
	}
	if len(e.Message) > 512 {
		e.Message = e.Message[:512]
	}
	if len(e.Path) > 512 {
		e.Path = e.Path[:512]
	}
	l.mu.Lock()
	l.seq++
	e.Seq = l.seq
	l.ring[l.head] = e
	l.head = (l.head + 1) % len(l.ring)
	if l.head == 0 {
		l.full = true
	}
	l.mu.Unlock()
	if b, err := json.Marshal(e); err == nil {
		_ = l.file.write(append(b, '\n'))
	}
}

func (l *eventLog) after(seq uint64, limit int) []control.Event {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := l.head
	start := 0
	if l.full {
		n = len(l.ring)
		start = l.head
	}
	out := make([]control.Event, 0, 64)
	for i := 0; i < n; i++ {
		e := l.ring[(start+i)%len(l.ring)]
		if e.Seq > seq {
			out = append(out, e)
		}
	}
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// stats aggregates traffic per minute, site and route. Labels are bounded by the configuration,
// never by anything a client sends.
type stats struct {
	mu      sync.Mutex
	minutes map[int64]map[string]*control.Bucket
}

const statsKeepMinutes = 180

func newStats() *stats { return &stats{minutes: map[int64]map[string]*control.Bucket{}} }

// copyBucket returns a copy of b that shares no memory with it. Call it with s.mu held: record keeps
// counting into the live bucket, and a plain copy would still share its Latency and Visitors slices.
func copyBucket(b *control.Bucket) control.Bucket {
	c := *b
	c.Latency = slices.Clone(b.Latency)
	c.Visitors = slices.Clone(b.Visitors)
	return c
}

func (s *stats) record(info *reqInfo, status int, bytesOut int64, dur time.Duration, upstreamErr bool) {
	minute := time.Now().Unix() / 60
	site, route := info.SiteID, info.RouteID
	if site == "" {
		site = "_unknown"
	}
	key := site + "\x00" + route
	ms := float64(dur) / float64(time.Millisecond)
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.minutes[minute]
	if m == nil {
		m = map[string]*control.Bucket{}
		s.minutes[minute] = m
		for old := range s.minutes {
			if old < minute-statsKeepMinutes {
				delete(s.minutes, old)
			}
		}
	}
	b := m[key]
	if b == nil {
		b = &control.Bucket{Minute: minute, SiteID: site, RouteID: route,
			Latency: make([]int64, len(control.LatencyBoundsMs)+1), Visitors: hll.New()}
		m[key] = b
	}
	b.Requests++
	b.BytesIn += info.BytesIn.Load()
	b.BytesOut += bytesOut
	class := status / 100
	if class < 1 || class > 5 {
		class = 0
	}
	b.Status[class]++
	i := 0
	for i < len(control.LatencyBoundsMs) && ms > control.LatencyBoundsMs[i] {
		i++
	}
	b.Latency[i]++
	b.LatencySumMs += ms
	switch info.Shield {
	case "detect":
		b.WAFDetected++
	case "block", "rule":
		b.WAFBlocked++
	case "ratelimit":
		b.RateLimited++
	case "bot":
		b.BotBlocked++
	case "ip", "ban":
		b.IPBlocked++
	case "geo":
		b.GeoBlocked++
	case "auth":
		b.AuthDenied++
	}
	if upstreamErr {
		b.UpstreamErrors++
	}
	if info.ClientIP.IsValid() {
		hll.Sketch(b.Visitors).Add(info.ClientIP.AsSlice())
	}
}

// export returns the buckets of complete minutes after the cursor.
func (s *stats) export(after int64) control.StatsResponse {
	now := time.Now().Unix() / 60
	s.mu.Lock()
	defer s.mu.Unlock()
	res := control.StatsResponse{LastMinute: after, Buckets: []control.Bucket{}}
	for minute, m := range s.minutes {
		if minute <= after || minute >= now {
			continue
		}
		for _, b := range m {
			res.Buckets = append(res.Buckets, copyBucket(b))
		}
		if minute > res.LastMinute {
			res.LastMinute = minute
		}
	}
	return res
}

// current returns the request count of the minute in progress, for live displays.
func (s *stats) current() []control.Bucket {
	now := time.Now().Unix() / 60
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []control.Bucket{}
	for _, b := range s.minutes[now] {
		c := *b
		c.Latency = slices.Clone(b.Latency) // record keeps counting into b; see copyBucket
		c.Visitors = nil
		out = append(out, c)
	}
	return out
}

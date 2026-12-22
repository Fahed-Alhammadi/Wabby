package engine

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/control"
)

// What the engine holds in memory and must not lose on a restart or an update: the statistics
// the console has not collected yet, the automatic bans, and the recent requests behind the
// live log. The first two are written to the state folder when the engine stops and read back
// when it starts; the recent requests are read back from the tail of the access log file.

const (
	pendingStatsFile = "stats-pending.json"
	bansFile         = "bans.json"
)

// save writes every minute the engine still holds. Minutes the console already collected are
// skipped by its cursor, so writing them again does no harm.
func (s *stats) save(path string) error {
	s.mu.Lock()
	list := make([]control.Bucket, 0, len(s.minutes))
	for _, m := range s.minutes {
		for _, b := range m {
			list = append(list, copyBucket(b))
		}
	}
	s.mu.Unlock()
	return writeJSONAtomic(path, list)
}

// load reads the minutes saved by the last run and removes the file, so a later crash cannot
// bring the same requests back a second time.
func (s *stats) load(path string) int {
	var list []control.Bucket
	if err := readJSON(path, &list); err != nil {
		return 0
	}
	os.Remove(path)
	oldest := time.Now().Unix()/60 - statsKeepMinutes
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for i := range list {
		b := list[i]
		if b.Minute < oldest || len(b.Latency) != len(control.LatencyBoundsMs)+1 {
			continue
		}
		m := s.minutes[b.Minute]
		if m == nil {
			m = map[string]*control.Bucket{}
			s.minutes[b.Minute] = m
		}
		m[b.SiteID+"\x00"+b.RouteID] = &b
		n++
	}
	return n
}

type savedBan struct {
	IP    string    `json:"ip"`
	Until time.Time `json:"until"`
	// Count is how often the address was banned, for longer bans. An entry whose ban is over
	// is kept for its count only.
	Count int `json:"count,omitempty"`
}

// changed reports the change counter, to tell whether the bans need saving.
func (b *banList) changed() uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.changes
}

func (b *banList) save(path string) error {
	now := b.now()
	b.mu.Lock()
	list := make([]savedBan, 0, len(b.bans))
	for key, until := range b.bans {
		if until.After(now) {
			list = append(list, savedBan{banLabel(key), until, b.history[key].count})
		}
	}
	for key, h := range b.history {
		if until, ok := b.bans[key]; (!ok || !until.After(now)) && !h.forgotten(now) {
			list = append(list, savedBan{banLabel(key), h.until, h.count})
		}
	}
	b.mu.Unlock()
	return writeJSONAtomic(path, list)
}

// load brings back the bans that have not ended yet, and says how many, and the history of
// earlier ones.
func (b *banList) load(path string) int {
	var list []savedBan
	if err := readJSON(path, &list); err != nil {
		return 0
	}
	now := b.now()
	b.mu.Lock()
	defer b.mu.Unlock()
	n := 0
	for _, s := range list {
		key, err := parseBan(s.IP)
		if err != nil {
			continue
		}
		if h := (banHistory{s.Count, s.Until}); s.Count > 0 && !h.forgotten(now) && len(b.history) < banListMax {
			b.history[key] = h
		}
		if s.Until.After(now) && len(b.bans) < banListMax {
			b.bans[key] = s.Until
			n++
		}
	}
	return n
}

// banSaveInterval is how often a change to the automatic bans is written to disk.
var banSaveInterval = 5 * time.Second

// keepBansSaved writes the automatic bans to disk a few seconds after they change, so a restart
// keeps them even when the engine is stopped hard (killed, power lost) and never reaches saveState.
// saved is the change count already on disk, read before the goroutine starts: read inside it,
// a ban made before the goroutine ran would count as saved and never be written.
func (e *Engine) keepBansSaved(every time.Duration, saved uint64) {
	path := filepath.Join(e.opt.StateDir, bansFile)
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-e.stopSaving:
			return
		case <-t.C:
		}
		if n := e.bans.changed(); n != saved {
			if err := e.bans.save(path); err != nil {
				e.log.Error("cannot save the automatic bans", "error", err)
				continue
			}
			saved = n
		}
	}
}

// saveState is called when the engine stops: once as soon as it starts stopping (before waiting
// for running requests, which a long-lived connection can drag out until the engine is killed),
// and once more at the end.
func (e *Engine) saveState() {
	if err := e.stats.save(filepath.Join(e.opt.StateDir, pendingStatsFile)); err != nil {
		e.log.Error("cannot save the statistics not collected yet", "error", err)
	}
	if err := e.bans.save(filepath.Join(e.opt.StateDir, bansFile)); err != nil {
		e.log.Error("cannot save the automatic bans", "error", err)
	}
}

// loadState is called when the engine starts.
func (e *Engine) loadState() {
	if n := e.stats.load(filepath.Join(e.opt.StateDir, pendingStatsFile)); n > 0 {
		e.log.Info("statistics from the last run brought back", "buckets", n)
	}
	if n := e.bans.load(filepath.Join(e.opt.StateDir, bansFile)); n > 0 {
		e.log.Info("automatic bans brought back", "count", n)
	}
}

// tailEntries reads the last entries of an access log file, oldest first. It reads at most
// maxBytes from the end, so a large file costs little.
func tailEntries(path string, max int, maxBytes int64) []control.LogEntry {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil
	}
	start := st.Size() - maxBytes
	if start < 0 {
		start = 0
	}
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		return nil
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return nil
	}
	if start > 0 {
		// The first line is probably cut: skip it.
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			data = data[i+1:]
		}
	}
	out := []control.LogEntry{}
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var e control.LogEntry
		if json.Unmarshal(sc.Bytes(), &e) == nil && !e.Time.IsZero() {
			out = append(out, e)
		}
	}
	if len(out) > max {
		out = out[len(out)-max:]
	}
	return out
}

// preload fills the ring with the last requests from the file, so the live log and the
// breakdown of recent requests are not empty after a restart.
func (l *accessLogger) preload(path string) int {
	entries := tailEntries(path, logRingSize, 8<<20)
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, e := range entries {
		e.Seq = l.seq.Add(1)
		l.ring[l.head] = e
		l.head = (l.head + 1) % len(l.ring)
		if l.head == 0 {
			l.full = true
		}
	}
	return len(entries)
}

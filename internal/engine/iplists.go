package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/fahed-alhammadi/wabby/internal/config"
	"github.com/fahed-alhammadi/wabby/internal/control"
)

// listStore holds the IP lists the console pushes. IP rules, custom rules and CDN groups refer
// to them by ID. Each list is kept as a file in the state folder, so the engine has them at
// once after a restart, before the console is back.
type listStore struct {
	dir  string
	mu   sync.RWMutex
	sets map[string]*listEntry
}

type listEntry struct {
	set     *config.IPSet
	hash    string
	entries int
}

// maxListBody is the largest list text the console may push (a million IPv6 ranges fit).
const maxListBody = 64 << 20

func newListStore(dir string) *listStore {
	s := &listStore{dir: dir, sets: map[string]*listEntry{}}
	if dir == "" {
		return s
	}
	files, _ := os.ReadDir(dir)
	for _, f := range files {
		id, ok := strings.CutSuffix(f.Name(), ".txt")
		if !ok || !validListID(id) {
			continue
		}
		if b, err := os.ReadFile(filepath.Join(dir, f.Name())); err == nil {
			s.sets[id] = buildList(b)
		}
	}
	return s
}

func validListID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.') {
			return false
		}
	}
	return id != "." && id != ".."
}

func buildList(b []byte) *listEntry {
	sum := sha256.Sum256(b)
	res := config.ParseIPList(b)
	return &listEntry{set: config.NewIPSet(res.Prefixes), hash: hex.EncodeToString(sum[:]), entries: len(res.Prefixes)}
}

// HasList says whether the engine has the list.
func (s *listStore) HasList(id string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.sets[id] != nil
}

// ListContains reports whether ip is in the list. A list the engine does not have holds nothing.
func (s *listStore) ListContains(id string, ip netip.Addr) bool {
	s.mu.RLock()
	l := s.sets[id]
	s.mu.RUnlock()
	return l != nil && l.set.Contains(ip)
}

func (s *listStore) put(id string, b []byte) error {
	l := buildList(b)
	if s.dir != "" {
		if err := os.MkdirAll(s.dir, 0o700); err != nil {
			return err
		}
		if err := writeSynced(filepath.Join(s.dir, id+".txt"), b); err != nil {
			return err
		}
	}
	s.mu.Lock()
	s.sets[id] = l
	s.mu.Unlock()
	return nil
}

func (s *listStore) remove(id string) {
	s.mu.Lock()
	delete(s.sets, id)
	s.mu.Unlock()
	if s.dir != "" {
		os.Remove(filepath.Join(s.dir, id+".txt"))
	}
}

func (s *listStore) list() []control.IPListState {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]control.IPListState, 0, len(s.sets))
	for id, l := range s.sets {
		out = append(out, control.IPListState{ID: id, Hash: l.hash, Entries: l.entries})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (e *Engine) controlLists(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/iplists", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, e.lists.list()) })
	mux.HandleFunc("PUT /v1/iplists/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !validListID(id) {
			writeJSON(w, http.StatusBadRequest, control.ErrorResponse{Error: "invalid list id"})
			return
		}
		b, err := io.ReadAll(io.LimitReader(r.Body, maxListBody+1))
		if err != nil || len(b) > maxListBody {
			writeJSON(w, http.StatusRequestEntityTooLarge, control.ErrorResponse{Error: "list too large"})
			return
		}
		if err := e.lists.put(id, b); err != nil {
			writeJSON(w, http.StatusInternalServerError, control.ErrorResponse{Error: err.Error()})
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
	})
	mux.HandleFunc("DELETE /v1/iplists/{id}", func(w http.ResponseWriter, r *http.Request) {
		if id := r.PathValue("id"); validListID(id) {
			e.lists.remove(id)
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
	})
	mux.HandleFunc("GET /v1/rule-hits", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, e.ruleHits.export()) })
}

// ruleHitCounter counts how often each custom rule matched since the engine started.
type ruleHitCounter struct {
	mu sync.Mutex
	m  map[string]int64
}

func (c *ruleHitCounter) add(key string) {
	c.mu.Lock()
	if c.m == nil {
		c.m = map[string]int64{}
	}
	if _, ok := c.m[key]; ok || len(c.m) < 10_000 {
		c.m[key]++
	}
	c.mu.Unlock()
}

func (c *ruleHitCounter) export() map[string]int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[string]int64, len(c.m))
	for k, v := range c.m {
		out[k] = v
	}
	return out
}

package engine

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/config"
	"github.com/fahed-alhammadi/wabby/internal/control"
)

// visitorStore knows the visitors the console told the engine about, and makes and checks the
// cookie that says who somebody is. What they may open is not in the cookie: it is looked up at
// every request, so a changed group works at once. List and key are kept in the state folder,
// so signed-in people stay signed in over a restart, also while the console is down.
type visitorStore struct {
	setMu sync.Mutex
	dir   string
	key   []byte
	// keyErr is why the key could not be stored, if it could not.
	keyErr error

	mu     sync.RWMutex
	list   control.VisitorList
	byID   map[string]*control.Visitor
	useMu  sync.Mutex
	use    map[string]int64 // session: last use
	usedMu sync.Mutex
	used   map[string]int64 // ticket: when it ends; each is good once
}

const (
	visitorsFile  = "visitors.json"
	signInKeyFile = "signin.key"
	maxUseEntries = 100_000
)

// claims is what the engine's cookie says. All times are Unix milliseconds.
type claims struct {
	Visitor string `json:"v"`
	Session string `json:"s"`
	Host    string `json:"h"`
	At      int64  `json:"a"` // when the visitor signed in; a renewal never changes it
	Renewed int64  `json:"r"`
	Ends    int64  `json:"e"`
}

func newVisitorStore(dir string) (*visitorStore, error) {
	s := &visitorStore{dir: dir, byID: map[string]*control.Visitor{}, use: map[string]int64{}, used: map[string]int64{}}
	path := filepath.Join(dir, signInKeyFile)
	if b, err := os.ReadFile(path); err == nil && len(b) == 32 {
		s.key = b
	} else {
		s.key = make([]byte, 32)
		if _, err := rand.Read(s.key); err != nil {
			return nil, err
		}
		// A full disk must not keep the engine from starting. Without the file, a restart signs
		// visitors out, and nothing else.
		s.keyErr = writeSynced(path, s.key)
	}
	var l control.VisitorList
	if readJSON(filepath.Join(dir, visitorsFile), &l) == nil {
		s.apply(l)
	}
	return s, nil
}

func (s *visitorStore) apply(l control.VisitorList) {
	byID := make(map[string]*control.Visitor, len(l.Visitors))
	for i := range l.Visitors {
		byID[l.Visitors[i].ID] = &l.Visitors[i]
	}
	s.mu.Lock()
	s.list, s.byID = l, byID
	s.mu.Unlock()
}

// set takes a new list. It counts from now on even when it cannot be written to disk.
func (s *visitorStore) set(l control.VisitorList) error {
	// One after the other, or a slow disk could keep the older list.
	s.setMu.Lock()
	defer s.setMu.Unlock()
	s.apply(l)
	return writeJSONAtomic(filepath.Join(s.dir, visitorsFile), l)
}

func (s *visitorStore) idle() time.Duration {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.list.IdleSec <= 0 {
		return 7 * 24 * time.Hour
	}
	return time.Duration(s.list.IdleSec) * time.Second
}

func (s *visitorStore) mac(payload []byte) []byte {
	h := hmac.New(sha256.New, s.key)
	h.Write([]byte("wabby sign-in cookie v1\x00"))
	h.Write(payload)
	return h.Sum(nil)
}

func (s *visitorStore) seal(c claims) string {
	b, _ := json.Marshal(c)
	enc := base64.RawURLEncoding
	return enc.EncodeToString(b) + "." + enc.EncodeToString(s.mac(b))
}

// good says whether a sign-in still counts: the visitor exists and is not disabled, nothing
// ended it, and it is not older than the moment from which sign-ins count.
func (s *visitorStore) good(visitor, session string, at int64) (*control.Visitor, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	v := s.byID[visitor]
	if v == nil || v.Disabled || at < v.NotBefore {
		return nil, false
	}
	if _, ended := s.list.Ended[session]; ended {
		return nil, false
	}
	return v, true
}

// identify reads the cookie of a request to host.
func (s *visitorStore) identify(value, host string, now time.Time) (*control.Visitor, claims, bool) {
	var c claims
	head, tail, ok := strings.Cut(value, ".")
	if !ok || len(value) > 4096 {
		return nil, c, false
	}
	enc := base64.RawURLEncoding.Strict()
	b, err := enc.DecodeString(head)
	mac, merr := enc.DecodeString(tail)
	if err != nil || merr != nil || !hmac.Equal(mac, s.mac(b)) || json.Unmarshal(b, &c) != nil {
		return nil, claims{}, false
	}
	ms := now.UnixMilli()
	if c.Host != host || ms >= c.Ends || ms-c.Renewed > s.idle().Milliseconds() {
		return nil, claims{}, false
	}
	v, ok := s.good(c.Visitor, c.Session, c.At)
	return v, c, ok
}

// renewAfter is how long a cookie is used before it gets a new time of last use.
func (s *visitorStore) renewAfter() time.Duration { return min(time.Hour, s.idle()/4) }

func allowed(v *control.Visitor, p *config.SignInPolicy) bool {
	if p.Everyone || slices.Contains(p.Visitors, v.ID) {
		return true
	}
	return slices.ContainsFunc(p.Groups, func(g string) bool { return slices.Contains(v.Groups, g) })
}

// groupNames are the names of a visitor's groups, for the app.
func (s *visitorStore) groupNames(v *control.Visitor) []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []string
	for _, id := range v.Groups {
		if n := s.list.Groups[id]; n != "" {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out
}

func (s *visitorStore) touch(session string, now time.Time) {
	s.useMu.Lock()
	defer s.useMu.Unlock()
	if _, ok := s.use[session]; ok || len(s.use) < maxUseEntries {
		s.use[session] = now.UnixMilli()
	}
}

// lastUse returns the uses the console has not heard of for long enough, and forgets old ones.
func (s *visitorStore) lastUse() map[string]int64 {
	old := time.Now().Add(-time.Hour).UnixMilli()
	s.useMu.Lock()
	defer s.useMu.Unlock()
	out := make(map[string]int64, len(s.use))
	for k, v := range s.use {
		out[k] = v
		if v < old {
			delete(s.use, k)
		}
	}
	return out
}

// once says whether a ticket is used for the first time.
func (s *visitorStore) once(id string, ends int64, now time.Time) bool {
	s.usedMu.Lock()
	defer s.usedMu.Unlock()
	for k, e := range s.used { // a ticket lives for a minute, so there are never many
		if e < now.UnixMilli() {
			delete(s.used, k)
		}
	}
	if _, ok := s.used[id]; ok {
		return false
	}
	s.used[id] = ends
	return true
}

func (e *Engine) controlVisitors(mux *http.ServeMux) {
	mux.HandleFunc("PUT /v1/visitors", func(w http.ResponseWriter, r *http.Request) {
		var l control.VisitorList
		if !readBody(w, r, &l) {
			return
		}
		if err := e.visitors.set(l); err != nil {
			writeJSON(w, http.StatusInternalServerError, control.ErrorResponse{Error: err.Error()})
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
	})
	mux.HandleFunc("GET /v1/visitors/use", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, e.visitors.lastUse()) })
}

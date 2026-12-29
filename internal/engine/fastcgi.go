package engine

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/textproto"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/config"
)

// fastcgiHandler runs scripts through a separate FastCGI server (PHP-FPM) and serves the other
// files of the folder itself. The engine never executes anything: it only speaks the protocol
// to a runtime that lives in its own container.
type fastcgiHandler struct {
	cfg     *config.FastCGIAction
	static  *staticHandler
	network string
	address string
	index   string
	timeout time.Duration // how long PHP may stay silent, not how long an answer may take
	allowed int64         // the limit of the route for a request body, 0 when it has none
	maxHeld int64         // the largest request body that is stored before PHP is asked
	quiet   time.Duration // how long a visitor may send nothing of an upload
	uploads *uploadSpace
	full    func(r *http.Request, info *reqInfo, msg string) // tells that an upload found no room
}

func newFastCGIHandler(cfg *config.FastCGIAction, route *config.Route, uploads *uploadSpace) (*fastcgiHandler, error) {
	st, err := newStaticHandler(&config.StaticAction{Root: cfg.Root, Index: []string{"index.html"}}, route)
	if err != nil {
		return nil, err
	}
	h := &fastcgiHandler{cfg: cfg, static: st, network: "tcp", address: cfg.Address, index: cfg.Index,
		timeout: time.Duration(cfg.TimeoutSec) * time.Second, quiet: time.Minute, uploads: uploads}
	h.allow(route.MaxBodyBytes)
	if strings.HasPrefix(cfg.Address, "unix:") {
		h.network, h.address = "unix", strings.TrimPrefix(cfg.Address, "unix:")
	}
	if h.index == "" {
		h.index = "index.php"
	}
	if h.timeout == 0 {
		h.timeout = 60 * time.Second
	}
	return h, nil
}

// allow sets the limit of the route for a request body.
func (h *fastcgiHandler) allow(n int64) { h.allowed, h.maxHeld = n, max(maxHeldBody, n) }

func (h *fastcgiHandler) close() { h.static.close() }

// scriptExt are the names that are executed; they are never sent to a client as source.
func isScript(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".php", ".phtml", ".phar", ".php5", ".php7", ".php8", ".inc":
		return true
	}
	return false
}

func (h *fastcgiHandler) regular(rel string) bool {
	if rel == "" || !servable(rel) {
		return false
	}
	fi, err := h.static.root.Stat(rel)
	return err == nil && fi.Mode().IsRegular()
}

// serveFile answers with a file of the folder. That is Wabby's own answer and not one of the app,
// so the guard for app answers does not look at it.
func (h *fastcgiHandler) serveFile(w http.ResponseWriter, r *http.Request) {
	if g, ok := w.(*guardWriter); ok && g.mode == guardUndecided {
		g.mode = guardPass
		w = g.w
	}
	h.static.ServeHTTP(w, r)
}

func (h *fastcgiHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	upath := r.URL.Path
	for strings.Contains(upath, "//") {
		upath = strings.ReplaceAll(upath, "//", "/")
	}
	rel := strings.Trim(upath, "/")
	script, pathInfo := "", ""
	if !servable(rel) {
		plainError(w, r, http.StatusNotFound, "")
		return
	}

	// A script named in the URL, with optional extra path after it: /app.php/extra.
	if i := strings.Index(strings.ToLower(upath), ".php"); i >= 0 {
		end := i + len(".php")
		if end == len(upath) || upath[end] == '/' {
			cand := strings.Trim(upath[:end], "/")
			if !h.regular(cand) {
				plainError(w, r, http.StatusNotFound, "")
				return
			}
			script, pathInfo = cand, upath[end:]
		}
	}
	if script == "" {
		switch {
		case isScript(rel):
			plainError(w, r, http.StatusNotFound, "")
			return
		case h.regular(rel):
			h.serveFile(w, r)
			return
		}
		if fi, err := h.static.root.Stat(orDot(rel)); err == nil && fi.IsDir() {
			if !strings.HasSuffix(r.URL.Path, "/") {
				h.serveFile(w, r) // redirects to the folder with a trailing slash
				return
			}
			if h.regular(path.Join(rel, h.index)) {
				script = path.Join(rel, h.index)
			} else if h.regular(path.Join(rel, "index.html")) {
				h.serveFile(w, r)
				return
			}
		}
		// Front controller: anything else goes to the index script of the site.
		if script == "" {
			if !h.regular(h.index) {
				plainError(w, r, http.StatusNotFound, "")
				return
			}
			script, pathInfo = h.index, ""
		}
	}
	h.run(w, r, script, pathInfo)
}

func orDot(s string) string {
	if s == "" {
		return "."
	}
	return s
}

func (h *fastcgiHandler) run(w http.ResponseWriter, r *http.Request, script, pathInfo string) {
	info := infoFrom(r)
	// PHP must be told the length first, and it takes a body that breaks off for all of it. So the
	// body is read to its end before PHP is asked. That also keeps a slow visitor from holding one
	// of its few workers. One too large to store is refused: PHP-FPM runs the script also with half
	// of a body, whatever it is told.
	body, size := io.Reader(nil), r.ContentLength
	own := h.uploads.own(h.allowed)
	limit := min(h.maxHeld, own) // a larger one could never fit
	switch {
	case r.Body == nil || r.Body == http.NoBody || size == 0:
		size = 0
	case size > limit:
		ownError(w, r, http.StatusRequestEntityTooLarge, "")
		return
	default:
		held, n, err := holdBody(newLiveBody(w, r.Body, h.quiet), limit, h.uploads.file(limitKeyIP(info.ClientIP), own))
		if err != nil {
			if h.full != nil && errors.Is(err, errHeldFull) {
				h.full(r, info, "PHP uploads: "+err.Error())
			}
			ownError(w, r, bodyErrorCode(err), "")
			return
		}
		defer held.Close()
		body, size = held, n
	}
	root := strings.TrimSuffix(h.cfg.ScriptRoot, "/")
	host, port := r.Host, "80"
	if info.HTTPS {
		port = "443"
	}
	if hh, pp, err := net.SplitHostPort(r.Host); err == nil {
		host, port = hh, pp
	}
	env := map[string]string{
		"GATEWAY_INTERFACE": "CGI/1.1", "SERVER_SOFTWARE": "Wabby", "SERVER_PROTOCOL": r.Proto,
		"REQUEST_METHOD": r.Method, "REQUEST_URI": r.URL.RequestURI(), "QUERY_STRING": r.URL.RawQuery,
		"DOCUMENT_ROOT": root, "SCRIPT_FILENAME": root + "/" + script, "SCRIPT_NAME": "/" + script,
		"DOCUMENT_URI": "/" + script + pathInfo, "SERVER_NAME": host, "SERVER_PORT": port,
		"REMOTE_ADDR": info.ClientIP.String(), "REMOTE_PORT": "0", "REDIRECT_STATUS": "200",
		"CONTENT_LENGTH": strconv.FormatInt(size, 10), "CONTENT_TYPE": r.Header.Get("Content-Type"),
	}
	if pathInfo != "" {
		env["PATH_INFO"] = pathInfo
	}
	if info.HTTPS {
		env["HTTPS"] = "on"
	}
	for k, vs := range r.Header {
		// "Proxy" would become HTTP_PROXY, which many HTTP clients obey (the httpoxy flaw).
		if strings.EqualFold(k, "Proxy") || strings.EqualFold(k, "Content-Length") || strings.EqualFold(k, "Content-Type") {
			continue
		}
		// What the client says about where it comes from is not passed on; see below.
		switch http.CanonicalHeaderKey(k) {
		case "Forwarded", "X-Forwarded-For", "X-Forwarded-Proto", "X-Forwarded-Host", "X-Real-Ip":
			continue
		}
		env["HTTP_"+strings.ToUpper(strings.ReplaceAll(k, "-", "_"))] = strings.Join(vs, ", ")
	}
	env["HTTP_HOST"] = r.Host
	// The forwarding headers are rebuilt from what the engine itself knows, as for a proxied
	// request. An earlier chain is kept only when it came from a trusted proxy.
	peer := peerAddr(r.RemoteAddr).String()
	if prior := r.Header.Values("X-Forwarded-For"); info.PeerTrusted && len(prior) > 0 {
		env["HTTP_X_FORWARDED_FOR"] = strings.Join(prior, ", ") + ", " + peer
	} else {
		env["HTTP_X_FORWARDED_FOR"] = peer
	}
	env["HTTP_X_FORWARDED_PROTO"] = "http"
	if info.HTTPS {
		env["HTTP_X_FORWARDED_PROTO"] = "https"
	}
	env["HTTP_X_FORWARDED_HOST"] = r.Host
	if info.ClientIP.IsValid() {
		env["HTTP_X_REAL_IP"] = info.ClientIP.String()
	}
	for k, v := range h.cfg.Env {
		env[k] = v
	}

	info.Upstream = h.cfg.Address
	raw, err := net.DialTimeout(h.network, h.address, 10*time.Second)
	if err != nil {
		ownError(w, r, http.StatusBadGateway, "")
		return
	}
	conn := idleConn{raw, h.timeout}
	defer conn.Close()
	// A visitor who leaves gives the worker back at once. Without this, a script that prints a little
	// now and then would run on for nobody.
	stop := context.AfterFunc(r.Context(), func() { raw.Close() })
	defer stop()

	bw := bufio.NewWriterSize(conn, 64<<10)
	const reqID = 1
	writeRecord(bw, fcgiBeginRequest, reqID, []byte{0, fcgiResponder, 0, 0, 0, 0, 0, 0})
	var params []byte
	for k, v := range env {
		params = appendPair(params, k, v)
	}
	for len(params) > 0 {
		n := min(len(params), 65535)
		writeRecord(bw, fcgiParams, reqID, params[:n])
		params = params[n:]
	}
	writeRecord(bw, fcgiParams, reqID, nil)
	if body != nil {
		buf := make([]byte, 32<<10)
		for {
			n, err := body.Read(buf)
			if n > 0 && writeRecord(bw, fcgiStdin, reqID, buf[:n]) != nil {
				break // Flush below returns the same error
			}
			if err == io.EOF {
				break
			}
			if err != nil {
				ownError(w, r, http.StatusInternalServerError, "") // the stored body cannot be read
				return
			}
		}
	}
	writeRecord(bw, fcgiStdin, reqID, nil)
	if err := bw.Flush(); err != nil {
		if r.Context().Err() != nil {
			return // the visitor left, PHP did nothing wrong
		}
		ownError(w, r, phpErrorCode(err), "")
		return
	}
	if held, ok := body.(io.Closer); ok {
		held.Close() // PHP has all of it, so the space is free while it works
	}

	pr, pw := io.Pipe()
	go func() {
		br := bufio.NewReaderSize(conn, 64<<10)
		var hdr [8]byte
		for {
			if _, err := io.ReadFull(br, hdr[:]); err != nil {
				if err == io.EOF {
					err = io.ErrUnexpectedEOF // only fcgiEndRequest ends an answer
				}
				pw.CloseWithError(err)
				return
			}
			typ := hdr[1]
			length := int(binary.BigEndian.Uint16(hdr[4:6]))
			pad := int(hdr[6])
			switch typ {
			case fcgiStdout:
				if _, err := io.CopyN(pw, br, int64(length)); err != nil {
					if err == io.EOF {
						err = io.ErrUnexpectedEOF
					}
					pw.CloseWithError(err)
					return
				}
			case fcgiEndRequest:
				pw.Close()
				return
			default: // stderr and anything unknown is dropped
				if _, err := br.Discard(length); err != nil {
					pw.CloseWithError(err)
					return
				}
			}
			if _, err := br.Discard(pad); err != nil {
				pw.CloseWithError(err)
				return
			}
		}
	}()
	defer pr.Close()

	answer := &errReader{r: pr}
	tp := textproto.NewReader(bufio.NewReaderSize(answer, 64<<10))
	mh, err := tp.ReadMIMEHeader()
	if err != nil && (len(mh) == 0 || answer.err != nil) {
		if r.Context().Err() != nil {
			return
		}
		ownError(w, r, phpErrorCode(answer.err), "")
		return
	}
	status := http.StatusOK
	if s := mh.Get("Status"); s != "" {
		if code, err := strconv.Atoi(strings.Fields(s)[0]); err == nil && code >= 100 && code < 600 {
			status = code
		}
		mh.Del("Status")
	} else if mh.Get("Location") != "" {
		status = http.StatusFound
	}
	info.UpstreamStatus = status
	for k, vs := range mh {
		for _, v := range vs {
			w.Header().Add(k, v)
		}
	}
	w = keepMoving(w, h.quiet)
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, err := io.Copy(w, tp.R)
		if answer.err != nil || errors.Is(err, os.ErrDeadlineExceeded) {
			// The status is out already. Only a broken connection still says that something is missing.
			panic(http.ErrAbortHandler)
		}
	}
}

const (
	// memBody is how much of a request body is kept in memory; a longer one goes to a file.
	memBody = 64 << 10
	// maxHeldBody is the largest body that is stored when the route has no higher limit of its own.
	// The route's limit, if it has one, is already part of the body.
	maxHeldBody = 1 << 30
	// defaultUploadSpace is how much all requests together may store, unless the settings say otherwise.
	defaultUploadSpace = 4 << 30
	// slowUpload is how long an upload would need at its present speed to send again what it holds,
	// before it counts as slow. One that fills the whole share of a visitor over a line of 10 Mbit/s
	// stays below it.
	slowUpload = 15 * time.Minute
	// leastSpeed is counted on top of the measured speed, in bytes a second. It is about what every
	// upload has to send anyway (see minUpload), so a small photo from a phone that loses its
	// connection for some seconds is not called slow.
	leastSpeed = minUpload / 60
	// speedSlot is a third of the time over which the speed of an upload is measured.
	speedSlot = 5 * time.Second
)

// uploadSpace is the room for the temporary files of all requests, so that nobody can fill the disk
// with uploads. One visitor may use a quarter of it. A route with a higher limit lets a visitor
// store more; that part does not count for the others.
//
// When it is full, uploads that are slow for what they hold make room, the slowest first. Otherwise a
// few visitors who hardly send anything could keep everybody else out. An upload that really moves is
// never ended for a new one: with many honest visitors nobody would get to the end. The new one is
// then refused. Only speed and size count, not who sent an upload, nor what the others hold,
// because an attacker with many addresses chooses both. Whoever wants to hold the whole space has
// to send about as much again every slowUpload.
type uploadSpace struct {
	now  func() time.Time
	size atomic.Int64 // changed only under mu

	mu   sync.Mutex
	used int64                // what counts of all visitors
	by   map[string]*uploader // per visitor, as limitKeyIP names them

	// The last search for slow uploads: when it was, and the most that ending all of them would give back.
	searched time.Time
	slow     float64
}

// searchEvery is how long such an answer counts. Without it a flood of requests for a full space would
// have thousands of uploads looked through for each of them, while all others wait for the lock.
const searchEvery = 100 * time.Millisecond

// uploader is what one visitor has stored.
type uploader struct {
	n     int64
	files map[*heldFile]struct{} // the uploads that are still coming in
}

func newUploadSpace() *uploadSpace {
	s := &uploadSpace{now: time.Now, by: map[string]*uploader{}}
	s.size.Store(defaultUploadSpace)
	return s
}

// resize changes how much may be stored. Uploads that are too much now go when the next one needs room.
func (s *uploadSpace) resize(size int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.size.Store(size)
	s.searched = time.Time{}
	s.used = 0
	for _, v := range s.by {
		s.used += s.counted(v.n)
	}
}

// own is how much one visitor may store at the same time on a route that allows bodies of this size.
// Every request to PHP asks this, so it does not wait for the lock.
func (s *uploadSpace) own(allowed int64) int64 { return max(s.size.Load()/4, allowed) }

// counted is how much of a visitor's n bytes counts for the limit that everybody shares.
func (s *uploadSpace) counted(n int64) int64 { return min(n, s.size.Load()/4) }

// file starts an upload of a visitor who may store own bytes at the same time.
func (s *uploadSpace) file(who string, own int64) *heldFile {
	return &heldFile{space: s, who: who, own: own, since: s.now()}
}

// take asks for room for n more bytes of an upload.
func (s *uploadSpace) take(u *heldFile, n int64) error {
	s.mu.Lock()
	ended, err := s.takeLocked(u, n)
	s.mu.Unlock()
	// Before the new bytes are written, but not under the lock: freeing a large file can take a moment.
	for _, f := range ended {
		f.f.Close()
	}
	return err
}

func (s *uploadSpace) takeLocked(u *heldFile, n int64) (ended []*heldFile, err error) {
	if u.ended {
		return nil, errUploadEnded
	}
	if v := s.by[u.who]; n > u.own || v != nil && v.n+n > u.own {
		return nil, errHeldFull
	}
	if !s.fits(u.who, n) {
		if ended = s.makeRoom(u, n); !s.fits(u.who, n) {
			return ended, errHeldFull
		}
	}
	v := s.by[u.who]
	if v == nil {
		v = &uploader{files: map[*heldFile]struct{}{}}
		s.by[u.who] = v
	}
	v.files[u] = struct{}{}
	s.count(u.who, v, n)
	u.n += n
	u.speed(s.now()) // starts a new slot if it is time
	u.recent[u.slot%int64(len(u.recent))] += n
	return ended, nil
}

func (s *uploadSpace) fits(who string, n int64) bool {
	had := int64(0)
	if v := s.by[who]; v != nil {
		had = v.n
	}
	return s.used+s.counted(had+n)-s.counted(had) <= s.size.Load()
}

func (s *uploadSpace) count(who string, v *uploader, n int64) {
	s.used += s.counted(v.n+n) - s.counted(v.n)
	if v.n += n; v.n == 0 {
		delete(s.by, who)
	}
}

// makeRoom ends slow uploads until n more bytes of u fit. It chooses first: nobody is ended when that
// would not be enough, nor when it is the turn of u itself.
func (s *uploadSpace) makeRoom(u *heldFile, n int64) (ended []*heldFile) {
	had := int64(0)
	if v := s.by[u.who]; v != nil {
		had = v.n
	}
	need := s.used + s.counted(had+n) - s.counted(had) - s.size.Load()
	now := s.now()
	if now.Sub(s.searched) < searchEvery && s.slow < float64(need) {
		return nil
	}
	var slow []slowOne
	s.searched, s.slow = now, 0
	for _, v := range s.by {
		for f := range v.files {
			// Of a visitor above the share only the share counts, so each upload counts for its part of it.
			holds := float64(f.n) / float64(v.n) * float64(s.counted(v.n))
			if again := holds / (f.speed(now) + leastSpeed); again > slowUpload.Seconds() {
				slow = append(slow, slowOne{f, again})
				s.slow += holds + 1 // at least what it can give back, whatever is rounded off
			}
		}
	}
	slices.SortFunc(slow, func(a, b slowOne) int {
		return cmp.Or(cmp.Compare(b.again, a.again), cmp.Compare(b.f.n, a.f.n))
	})
	// left is what a visitor would still have, and free what the shared room would get back.
	left := map[string]int64{}
	free := int64(0)
	end := func(f *heldFile, back bool) {
		was, ok := left[f.who]
		if !ok {
			was = s.by[f.who].n
		}
		is := was - f.n
		if back {
			is = was + f.n
		}
		left[f.who] = is
		free += s.counted(was) - s.counted(is)
		if f.who == u.who {
			had = is
		}
		need = s.used + s.counted(had+n) - s.counted(had) - s.size.Load()
	}
	// A little more than needed, so that thousands of small uploads are not sorted again for every write.
	spare := min(s.size.Load()/256, 16<<20)
	enough := func() bool { return free >= need+spare }
	var chosen []*heldFile
	for _, c := range slow {
		if c.f == u || enough() {
			break
		}
		end(c.f, false)
		chosen = append(chosen, c.f)
	}
	if free < need {
		return nil
	}
	// Not one more than that takes: ending an upload of somebody above the share may give nothing back.
	goal := min(free, need+spare)
	for i := len(chosen) - 1; i >= 0; i-- {
		f := chosen[i]
		if end(f, true); free >= max(goal, need) {
			continue
		}
		end(f, false)
		ended = append(ended, f)
	}
	for _, f := range ended {
		s.drop(f)
		f.ended = true
	}
	return ended
}

// slowOne is an upload that may have to go, with the seconds it would need to send again what it holds.
type slowOne struct {
	f     *heldFile
	again float64
}

// drop gives the space of an upload back.
func (s *uploadSpace) drop(u *heldFile) {
	v := s.by[u.who]
	if v == nil || u.n == 0 {
		return
	}
	delete(v.files, u)
	s.count(u.who, v, -u.n)
	u.n = 0
}

// complete says that all of an upload has arrived. From then on it is not ended any more.
func (s *uploadSpace) complete(u *heldFile) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if u.ended {
		return errUploadEnded
	}
	if v := s.by[u.who]; v != nil {
		delete(v.files, u)
	}
	return nil
}

var (
	errHeldFull    = errors.New("no room for another upload")
	errUploadEnded = fmt.Errorf("%w, so one that was slow for its size was ended", errHeldFull)
)

// heldFile is a request body in a file that has no name any more. It goes with Close.
type heldFile struct {
	f     *os.File
	space *uploadSpace
	who   string
	own   int64
	since time.Time

	// These belong to the lock of the space.
	n      int64
	ended  bool // it had to make room, and the file is closed
	recent [3]int64
	slot   int64 // the newest of recent, counted from since
}

// speed is how many bytes a second came in lately: over the last 10 to 15 seconds.
func (h *heldFile) speed(now time.Time) float64 {
	size := int64(len(h.recent))
	slot := int64(now.Sub(h.since) / speedSlot)
	first := max(0, slot-size+1)
	for i := max(first, h.slot+1); i <= slot; i++ {
		h.recent[i%size] = 0
	}
	h.slot = slot
	sum := int64(0)
	for _, n := range h.recent {
		sum += n
	}
	return float64(sum) / max(1, (now.Sub(h.since)-time.Duration(first)*speedSlot).Seconds())
}

func (h *heldFile) Read(p []byte) (int, error) { return h.f.Read(p) }

func (h *heldFile) Write(p []byte) (int, error) {
	if err := h.space.take(h, int64(len(p))); err != nil {
		return 0, err
	}
	return h.f.Write(p)
}

func (h *heldFile) Close() error {
	err := h.f.Close()
	h.space.mu.Lock()
	defer h.space.mu.Unlock()
	h.space.drop(h)
	return err
}

// minUpload is what a visitor must send of an upload in every span of the quiet time. Without it a
// byte now and then would keep an upload open for ever.
const minUpload = 32 << 10

// liveBody reads a request body from a visitor who may be slow but not silent.
type liveBody struct {
	io.ReadCloser
	rc    *http.ResponseController
	quiet time.Duration
	since time.Time
	n     int // since then
}

func newLiveBody(w http.ResponseWriter, body io.ReadCloser, quiet time.Duration) *liveBody {
	return &liveBody{ReadCloser: body, rc: http.NewResponseController(w), quiet: quiet}
}

func (b *liveBody) Read(p []byte) (int, error) {
	if b.since.IsZero() || b.n >= minUpload {
		b.since, b.n = time.Now(), 0
	}
	b.rc.SetReadDeadline(b.since.Add(b.quiet)) //nolint:errcheck
	n, err := b.ReadCloser.Read(p)
	b.n += n
	if err == io.EOF {
		// The connection may be used again. After an error the limit stays: the server reads what is
		// left of the body before it answers, and would wait for a silent visitor without it.
		b.rc.SetReadDeadline(time.Time{}) //nolint:errcheck
	}
	return n, err
}

// liveWriter ends an answer that the visitor does not take, because PHP waits with it.
type liveWriter struct {
	http.ResponseWriter
	rc    *http.ResponseController
	quiet time.Duration
}

// keepMoving gives the answer that limit. It goes below the guard, which may send a lot at once.
func keepMoving(w http.ResponseWriter, quiet time.Duration) http.ResponseWriter {
	if g, ok := w.(*guardWriter); ok {
		g.w = &liveWriter{g.w, http.NewResponseController(g.w), quiet}
		return g
	}
	return &liveWriter{w, http.NewResponseController(w), quiet}
}

func (l *liveWriter) Unwrap() http.ResponseWriter { return l.ResponseWriter }

func (l *liveWriter) Write(p []byte) (int, error) {
	done := 0
	for { // in small pieces, so that a slow visitor gets the time for each
		piece := p[done:min(len(p), done+32<<10)]
		l.rc.SetWriteDeadline(time.Now().Add(l.quiet)) //nolint:errcheck
		n, err := l.ResponseWriter.Write(piece)
		done += n
		if err != nil {
			return done, err
		}
		l.rc.SetWriteDeadline(time.Time{}) //nolint:errcheck // the connection may be used again
		if done >= len(p) {
			return done, nil
		}
	}
}

// holdBody reads a request body to its end, a longer one into f. The caller closes what it returns.
func holdBody(body io.Reader, limit int64, f *heldFile) (io.ReadCloser, int64, error) {
	src := &errReader{r: body}
	var buf bytes.Buffer
	n, err := io.CopyN(&buf, src, memBody)
	if err == io.EOF {
		return io.NopCloser(&buf), n, nil
	}
	if err != nil {
		return nil, 0, visitorError{err}
	}
	file, err := os.CreateTemp("", "wabby-upload-*")
	if err != nil {
		return nil, 0, err
	}
	os.Remove(file.Name()) // the open file stays usable, and nothing is left behind whatever happens
	f.f = file
	n, err = io.Copy(f, io.MultiReader(&buf, io.LimitReader(src, limit-memBody+1)))
	late := f.space.complete(f)
	switch {
	case late != nil:
		err = late // whatever else went wrong: the file was closed
	case src.err != nil:
		err = visitorError{src.err}
	case err == nil && n > limit:
		err = &http.MaxBytesError{Limit: limit}
	case err == nil:
		_, err = file.Seek(0, io.SeekStart)
	}
	if err != nil {
		f.Close()
		return nil, 0, err
	}
	return f, n, nil
}

// visitorError is an error of the visitor's connection, not of this server.
type visitorError struct{ error }

func (e visitorError) Unwrap() error { return e.error }

// bodyErrorCode is the answer to a request whose body could not be read or stored.
func bodyErrorCode(err error) int {
	var tooLarge *http.MaxBytesError
	var visitor visitorError
	switch {
	case errors.As(err, &tooLarge):
		return http.StatusRequestEntityTooLarge
	case errors.Is(err, errHeldFull):
		return http.StatusServiceUnavailable
	case errors.Is(err, os.ErrDeadlineExceeded):
		return http.StatusRequestTimeout
	case errors.As(err, &visitor):
		return http.StatusBadRequest
	}
	return http.StatusInternalServerError // no room for the file
}

// phpErrorCode is the answer when PHP hung up or stayed silent.
func phpErrorCode(err error) int {
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return http.StatusGatewayTimeout
	}
	return http.StatusBadGateway
}

// errReader remembers the error that ended the reading. The normal end is none.
type errReader struct {
	r   io.Reader
	err error
}

func (e *errReader) Read(p []byte) (int, error) {
	n, err := e.r.Read(p)
	if err != nil && err != io.EOF {
		e.err = err
	}
	return n, err
}

// idleConn gives every read and write its own time limit, so a long exchange goes on while data
// moves.
type idleConn struct {
	net.Conn
	timeout time.Duration
}

func (c idleConn) Read(p []byte) (int, error) {
	c.SetReadDeadline(time.Now().Add(c.timeout)) //nolint:errcheck
	return c.Conn.Read(p)
}

func (c idleConn) Write(p []byte) (int, error) {
	c.SetWriteDeadline(time.Now().Add(c.timeout)) //nolint:errcheck
	return c.Conn.Write(p)
}

const (
	fcgiBeginRequest = 1
	fcgiEndRequest   = 3
	fcgiParams       = 4
	fcgiStdin        = 5
	fcgiStdout       = 6
	fcgiResponder    = 1
)

// writeRecord returns the last error only: a bufio.Writer repeats its first one.
func writeRecord(w *bufio.Writer, typ byte, id uint16, content []byte) error {
	pad := (8 - len(content)%8) % 8
	hdr := [8]byte{1, typ, byte(id >> 8), byte(id), byte(len(content) >> 8), byte(len(content)), byte(pad), 0}
	w.Write(hdr[:])
	w.Write(content)
	_, err := w.Write(make([]byte, pad))
	return err
}

func appendLen(b []byte, n int) []byte {
	if n < 128 {
		return append(b, byte(n))
	}
	return binary.BigEndian.AppendUint32(b, uint32(n)|1<<31)
}

func appendPair(b []byte, k, v string) []byte {
	b = appendLen(b, len(k))
	b = appendLen(b, len(v))
	b = append(b, k...)
	return append(b, v...)
}

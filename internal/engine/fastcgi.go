package engine

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"net/textproto"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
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
	maxHeld int64         // the largest request body that is stored before PHP is asked
	quiet   time.Duration // how long a visitor may send nothing of an upload
}

func newFastCGIHandler(cfg *config.FastCGIAction, route *config.Route) (*fastcgiHandler, error) {
	st, err := newStaticHandler(&config.StaticAction{Root: cfg.Root, Index: []string{"index.html"}}, route)
	if err != nil {
		return nil, err
	}
	h := &fastcgiHandler{cfg: cfg, static: st, network: "tcp", address: cfg.Address, index: cfg.Index,
		timeout: time.Duration(cfg.TimeoutSec) * time.Second, maxHeld: max(maxHeldBody, route.MaxBodyBytes), quiet: time.Minute}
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
	switch {
	case r.Body == nil || r.Body == http.NoBody || size == 0:
		size = 0
	case size > h.maxHeld:
		ownError(w, r, http.StatusRequestEntityTooLarge, "")
		return
	default:
		held, n, err := holdBody(newLiveBody(w, r.Body, h.quiet), h.maxHeld, limitKeyIP(info.ClientIP))
		if err != nil {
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
	// maxHeldTotal is how much all requests together may store, so that nobody can fill the disk
	// with uploads, and maxHeldEach how much of it one visitor may use. A route with a
	// higher limit lets a visitor store more; that part does not count for the others.
	maxHeldTotal = 4 << 30
	maxHeldEach  = 1 << 30
)

// heldUploads counts the bytes in the temporary files of all requests.
var heldUploads = heldBytes{by: map[string]int64{}}

type heldBytes struct {
	mu  sync.Mutex
	all int64
	by  map[string]int64 // per visitor, as limitKeyIP names them
}

// take asks for room for n more bytes of a visitor's upload. own is how much the visitor may store
// at the same time. Only the first maxHeldEach of it count for the limit that everybody shares, so
// one visitor alone cannot use that up, also not on a route that allows very large uploads.
func (h *heldBytes) take(who string, n, own int64) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	had := h.by[who]
	shared := min(had+n, maxHeldEach) - min(had, maxHeldEach)
	if had+n > own || h.all+shared > maxHeldTotal {
		return false
	}
	h.all += shared
	h.by[who] = had + n
	return true
}

func (h *heldBytes) give(who string, n int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	had := h.by[who]
	h.all -= min(had, maxHeldEach) - min(had-n, maxHeldEach)
	if h.by[who] = had - n; h.by[who] <= 0 {
		delete(h.by, who)
	}
}

var errHeldFull = errors.New("too many uploads are stored at the same time")

// heldFile is a request body in a file that has no name any more. It goes with Close.
type heldFile struct {
	f      *os.File
	who    string
	n, own int64
}

func (h *heldFile) Read(p []byte) (int, error) { return h.f.Read(p) }

func (h *heldFile) Write(p []byte) (int, error) {
	if !heldUploads.take(h.who, int64(len(p)), h.own) {
		return 0, errHeldFull
	}
	h.n += int64(len(p))
	return h.f.Write(p)
}

func (h *heldFile) Close() error {
	err := h.f.Close()
	heldUploads.give(h.who, h.n)
	h.n = 0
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

// holdBody reads a request body to its end. The caller closes what it returns.
func holdBody(body io.Reader, limit int64, who string) (io.ReadCloser, int64, error) {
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
	f := &heldFile{f: file, who: who, own: max(maxHeldEach, limit)}
	n, err = io.Copy(f, io.MultiReader(&buf, io.LimitReader(src, limit-memBody+1)))
	switch {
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

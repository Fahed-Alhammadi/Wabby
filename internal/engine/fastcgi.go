package engine

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/textproto"
	"path"
	"strconv"
	"strings"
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
	timeout time.Duration
}

func newFastCGIHandler(cfg *config.FastCGIAction, route *config.Route) (*fastcgiHandler, error) {
	st, err := newStaticHandler(&config.StaticAction{Root: cfg.Root, Index: []string{"index.html"}}, route)
	if err != nil {
		return nil, err
	}
	h := &fastcgiHandler{cfg: cfg, static: st, network: "tcp", address: cfg.Address, index: cfg.Index,
		timeout: time.Duration(cfg.TimeoutSec) * time.Second}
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
			h.static.ServeHTTP(w, r)
			return
		}
		if fi, err := h.static.root.Stat(orDot(rel)); err == nil && fi.IsDir() {
			if !strings.HasSuffix(r.URL.Path, "/") {
				h.static.ServeHTTP(w, r) // redirects to the folder with a trailing slash
				return
			}
			if h.regular(path.Join(rel, h.index)) {
				script = path.Join(rel, h.index)
			} else if h.regular(path.Join(rel, "index.html")) {
				h.static.ServeHTTP(w, r)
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
	if r.ContentLength < 0 {
		plainError(w, r, http.StatusLengthRequired, "")
		return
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
		"CONTENT_LENGTH": strconv.FormatInt(r.ContentLength, 10), "CONTENT_TYPE": r.Header.Get("Content-Type"),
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

	conn, err := net.DialTimeout(h.network, h.address, 10*time.Second)
	if err != nil {
		info.Upstream = h.cfg.Address
		plainError(w, r, http.StatusBadGateway, "")
		return
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(h.timeout))
	info.Upstream = h.cfg.Address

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
	if r.Body != nil && r.ContentLength > 0 {
		buf := make([]byte, 32<<10)
		for {
			n, err := r.Body.Read(buf)
			if n > 0 {
				writeRecord(bw, fcgiStdin, reqID, buf[:n])
			}
			if err != nil {
				break
			}
		}
	}
	writeRecord(bw, fcgiStdin, reqID, nil)
	if err := bw.Flush(); err != nil {
		plainError(w, r, http.StatusBadGateway, "")
		return
	}

	pr, pw := io.Pipe()
	go func() {
		br := bufio.NewReaderSize(conn, 64<<10)
		var hdr [8]byte
		for {
			if _, err := io.ReadFull(br, hdr[:]); err != nil {
				pw.CloseWithError(err)
				return
			}
			typ := hdr[1]
			length := int(binary.BigEndian.Uint16(hdr[4:6]))
			pad := int(hdr[6])
			switch typ {
			case fcgiStdout:
				if _, err := io.CopyN(pw, br, int64(length)); err != nil {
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

	tp := textproto.NewReader(bufio.NewReaderSize(pr, 64<<10))
	mh, err := tp.ReadMIMEHeader()
	if err != nil && len(mh) == 0 {
		code := http.StatusBadGateway
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			code = http.StatusGatewayTimeout
		}
		plainError(w, r, code, "")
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
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		io.Copy(w, tp.R)
	}
}

const (
	fcgiBeginRequest = 1
	fcgiEndRequest   = 3
	fcgiParams       = 4
	fcgiStdin        = 5
	fcgiStdout       = 6
	fcgiResponder    = 1
)

func writeRecord(w io.Writer, typ byte, id uint16, content []byte) {
	pad := (8 - len(content)%8) % 8
	hdr := [8]byte{1, typ, byte(id >> 8), byte(id), byte(len(content) >> 8), byte(len(content)), byte(pad), 0}
	w.Write(hdr[:])
	w.Write(content)
	if pad > 0 {
		w.Write(make([]byte, pad))
	}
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

var _ = fmt.Sprint

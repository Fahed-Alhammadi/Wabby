package engine

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"

	coreruleset "github.com/corazawaf/coraza-coreruleset/v4"
	"github.com/corazawaf/coraza/v3"

	"github.com/fahed-alhammadi/wabby/internal/config"
)

// Shield can also look at what an app sends back, in two layers:
//
//   - light, no delay: headers that name the server software go, and an app's own 5xx answer
//     (a stack trace, an SQL error, a framework's debug page) is replaced with Wabby's error
//     answer before any of it is sent;
//   - full, a switch per profile: HTML, JSON, XML and text answers are held, up to a limit, and
//     checked with the Core Rule Set's response rules (SQL errors, PHP source, directory
//     listings, Java and IIS errors, web shells). Detect only logs; block sends an error instead.
//
// Both apply to apps only: proxy and PHP routes. Files Wabby serves itself and the console are
// left alone. Streams, upgrades, partial answers (206) and compressed answers other than gzip are
// never held. So that visitors cannot choose a compression that is not checked, the app is asked
// for gzip or none.

// serverHeaders name the software behind a site. X-Powered-By is removed for every site anyway.
var serverHeaders = []string{"Server", "X-AspNet-Version", "X-AspNetMvc-Version", "X-Generator", "X-Powered-CMS"}

// replacedHeaders describe the body that is thrown away when an answer is replaced.
var replacedHeaders = []string{"Content-Type", "Content-Length", "Content-Encoding", "Content-Disposition", "Content-Range",
	"Content-Language", "Content-Location", "ETag", "Last-Modified", "Expires", "Cache-Control", "Accept-Ranges"}

const respMimeTypes = "text/html text/plain text/xml application/json application/xml application/xhtml+xml application/problem+json application/ld+json"

// respWAF is one compiled set of the rule set's response rules for a profile.
type respWAF struct {
	waf   coraza.WAF
	block bool
	limit int64
}

func buildRespWAF(p *config.SecurityProfile) (*respWAF, error) {
	rp := &p.Responses
	limit := rp.InspectLimitBytes
	if limit <= 0 {
		limit = config.DefaultInspectLimit
	}
	pl := p.WAF.ParanoiaLevel
	if pl < 1 {
		pl = 1
	}
	var d strings.Builder
	d.WriteString("Include @coraza.conf-recommended\n")
	if rp.Inspect == "block" {
		d.WriteString("SecRuleEngine On\n")
	} else {
		d.WriteString("SecRuleEngine DetectionOnly\n")
	}
	d.WriteString("SecRequestBodyAccess Off\nSecResponseBodyAccess On\nSecAuditEngine Off\n")
	fmt.Fprintf(&d, "SecResponseBodyMimeType %s\nSecResponseBodyLimit %d\nSecResponseBodyLimitAction ProcessPartial\n", respMimeTypes, limit)
	d.WriteString("Include @crs-setup.conf.example\n")
	fmt.Fprintf(&d, "SecAction \"id:1000001,phase:1,pass,t:none,nolog,setvar:tx.blocking_paranoia_level=%d,setvar:tx.detection_paranoia_level=%d\"\n", pl, pl)
	// Only the start-up rules and the response rules: the request was checked already.
	d.WriteString("Include @owasp_crs/REQUEST-901-INITIALIZATION.conf\nInclude @owasp_crs/RESPONSE-*.conf\n")
	for _, id := range disabledRespRules(p) {
		fmt.Fprintf(&d, "SecRuleRemoveById %d\n", id)
	}
	w, err := coraza.NewWAF(coraza.NewWAFConfig().WithRootFS(coreruleset.FS).WithDirectives(d.String()))
	if err != nil {
		return nil, fmt.Errorf("response rules do not compile: %v", err)
	}
	return &respWAF{waf: w, block: rp.Inspect == "block", limit: limit}, nil
}

// disabledRespRules are the response rules a profile switches off.
func disabledRespRules(p *config.SecurityProfile) (ids []int) {
	for _, id := range p.WAF.DisabledRules {
		if id >= 950000 && id < 960000 {
			ids = append(ids, id)
		}
	}
	return ids
}

// respStamp holds the settings that decide what the check of a profile finds, for the stamp of
// cached answers. It is nil when the profile does not check answers.
func respStamp(p *config.SecurityProfile) []any {
	if p == nil || (p.Responses.Inspect != "detect" && p.Responses.Inspect != "block") {
		return nil
	}
	return []any{"answers checked", p.Responses.Inspect, p.Responses.InspectLimitBytes, p.WAF.ParanoiaLevel, disabledRespRules(p)}
}

// askReadable leaves only gzip, or no compression, in what the app is asked for. The check cannot
// read other compressed answers.
func askReadable(h http.Header) {
	gz, listed := false, false
	for _, part := range strings.Split(strings.Join(h.Values("Accept-Encoding"), ","), ",") {
		name, params, _ := strings.Cut(part, ";")
		name = strings.ToLower(strings.TrimSpace(name))
		if name != "gzip" && (name != "*" || listed) {
			continue
		}
		listed = listed || name == "gzip" // says more than "*"
		gz = true
		if k, v, _ := strings.Cut(params, "="); strings.EqualFold(strings.TrimSpace(k), "q") {
			q, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
			gz = err == nil && q > 0
		}
	}
	if gz {
		h.Set("Accept-Encoding", "gzip")
	} else {
		h.Set("Accept-Encoding", "identity")
	}
}

// check runs the response rules over one answer. blocked is true when block mode stops it.
func (w *respWAF) check(r *http.Request, info *reqInfo, code int, h http.Header, body []byte) (blocked, hit bool, rules, msg string) {
	tx := w.waf.NewTransactionWithID(info.ID)
	defer func() {
		tx.ProcessLogging()
		tx.Close()
	}()
	client := info.ClientIP.String()
	if !info.ClientIP.IsValid() {
		client = peerAddr(r.RemoteAddr).String()
	}
	tx.ProcessConnection(client, 0, "", 0)
	tx.ProcessURI(r.URL.String(), r.Method, r.Proto)
	for k, vs := range r.Header {
		for _, v := range vs {
			tx.AddRequestHeader(k, v)
		}
	}
	tx.AddRequestHeader("Host", r.Host)
	it := tx.ProcessRequestHeaders()
	if it == nil {
		it, _ = tx.ProcessRequestBody()
	}
	if it == nil {
		for k, vs := range h {
			for _, v := range vs {
				tx.AddResponseHeader(k, v)
			}
		}
		it = tx.ProcessResponseHeaders(code, r.Proto)
	}
	if it == nil {
		if _, _, err := tx.WriteResponseBody(body); err == nil {
			it, _ = tx.ProcessResponseBody()
		}
	}
	var list []string
	for _, m := range tx.MatchedRules() {
		id := m.Rule().ID()
		if id == 959100 || id == 959101 {
			hit = true
			continue
		}
		if id < 950000 || id >= 959000 || m.Message() == "" {
			continue
		}
		hit = true
		if len(list) < 6 {
			list = append(list, strconv.Itoa(id))
		}
		if msg == "" {
			msg = m.Message()
		}
	}
	if msg == "" {
		msg = "Outbound anomaly score exceeded"
	}
	return it != nil && w.block, hit, strings.Join(list, ","), "In an answer: " + msg
}

// hideServer says whether this route's profile removes the software headers.
func (p *policyRT) hideServer() bool {
	return p != nil && p.profile != nil && p.profile.cfg.Responses.HideServer
}

// guard wraps the writer for an app's answer when the profile asks for it, else returns nil.
func (p *policyRT) guard(w http.ResponseWriter, r *http.Request, info *reqInfo, action string) *guardWriter {
	if p == nil || p.profile == nil || (action != config.ActionProxy && action != config.ActionFastCGI) {
		return nil
	}
	rp := &p.profile.cfg.Responses
	if !rp.HideErrors && p.profile.resp == nil {
		return nil
	}
	return &guardWriter{w: w, r: r, info: info, p: p, hideErrors: rp.HideErrors, waf: p.profile.resp}
}

const (
	guardUndecided = iota
	guardPass
	guardReplaced
	guardHolding
)

type guardWriter struct {
	w          http.ResponseWriter
	r          *http.Request
	info       *reqInfo
	p          *policyRT
	hideErrors bool
	waf        *respWAF
	mode       int
	code       int
	buf        bytes.Buffer
}

func (g *guardWriter) Header() http.Header { return g.w.Header() }

func (g *guardWriter) WriteHeader(code int) {
	if g.mode != guardUndecided {
		return
	}
	if code < 200 {
		g.w.WriteHeader(code) // 1xx, including 101 for an upgrade
		return
	}
	if g.hideErrors && code >= 500 {
		msg := ""
		if code == http.StatusLoopDetected && g.w.Header().Get(loopHeader) == g.p.s.e.instance {
			msg = loopText // the "app" was this engine; only the fixed text goes out, never what was sent
		}
		g.replace(code, msg)
		return
	}
	if g.waf != nil && g.holdable(code) {
		g.code, g.mode = code, guardHolding
		return
	}
	g.mode = guardPass
	g.w.WriteHeader(code)
}

// holdable says whether an answer is one the response rules look at.
func (g *guardWriter) holdable(code int) bool {
	h := g.w.Header()
	if g.r.Method == http.MethodHead || code == http.StatusNoContent || code == http.StatusNotModified || code == http.StatusPartialContent ||
		h.Get("Content-Range") != "" {
		return false
	}
	switch strings.ToLower(h.Get("Content-Encoding")) {
	case "", "identity", "gzip":
	default:
		return false
	}
	if cl := h.Get("Content-Length"); cl != "" {
		if n, err := strconv.ParseInt(cl, 10, 64); err != nil || n > g.waf.limit {
			return false
		}
	}
	mt, _, _ := mime.ParseMediaType(h.Get("Content-Type"))
	return strings.HasSuffix(mt, "+json") || strings.HasSuffix(mt, "+xml") ||
		mt == "text/html" || mt == "text/plain" || mt == "text/xml" || mt == "application/json" || mt == "application/xml"
}

// replace throws the app's answer away and sends Wabby's own error answer with the same code. The
// message must be Wabby's, never the app's.
func (g *guardWriter) replace(code int, msg string) {
	h := g.w.Header()
	for _, k := range replacedHeaders {
		h.Del(k)
	}
	g.mode = guardReplaced
	plainError(g.w, g.r, code, msg)
}

// ownError sends an error of Wabby itself, which a guard must not take for the app's.
func ownError(w http.ResponseWriter, r *http.Request, code int, msg string) {
	if g, ok := w.(*guardWriter); ok && g.mode == guardUndecided {
		g.replace(code, msg)
		return
	}
	plainError(w, r, code, msg)
}

// brokenOff runs when the request is over. An answer that is still held then was broken off by the
// app: the visitor got nothing, and the log says so. When the visitor left, see Engine.finish.
func (g *guardWriter) brokenOff(rec *recorder) {
	if g.mode == guardHolding && rec.status == 0 && g.r.Context().Err() == nil {
		rec.status = http.StatusBadGateway
	}
}

func (g *guardWriter) Write(b []byte) (int, error) {
	if g.mode == guardUndecided {
		g.WriteHeader(http.StatusOK)
	}
	switch g.mode {
	case guardReplaced:
		return len(b), nil
	case guardHolding:
		g.buf.Write(b)
		if int64(g.buf.Len()) > g.waf.limit {
			// Larger than the limit (no length was given): send it on unchecked.
			if err := g.release(); err != nil {
				return 0, err
			}
		}
		return len(b), nil
	}
	return g.w.Write(b)
}

// release sends what was held, unchanged, and passes the rest straight on.
func (g *guardWriter) release() (err error) {
	g.mode = guardPass
	g.w.WriteHeader(g.code)
	if g.buf.Len() > 0 {
		_, err = g.w.Write(g.buf.Bytes())
	}
	g.buf = bytes.Buffer{}
	return err
}

// sendHeld is release at the end of an answer. What the visitor did not take in time is broken off,
// so that a part does not look like all of it.
func (g *guardWriter) sendHeld() {
	if errors.Is(g.release(), os.ErrDeadlineExceeded) {
		panic(http.ErrAbortHandler)
	}
}

// Flush is held back while an answer is checked; otherwise it goes through.
func (g *guardWriter) Flush() {
	if g.mode == guardPass {
		http.NewResponseController(g.w).Flush() //nolint:errcheck
	}
}

func (g *guardWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return http.NewResponseController(g.w).Hijack()
}

func (g *guardWriter) Unwrap() http.ResponseWriter { return g.w }

// finish checks a held answer once the app has sent all of it. A second call does nothing.
func (g *guardWriter) finish() {
	if g.mode != guardHolding {
		return
	}
	body := g.buf.Bytes()
	seen := g.w.Header()
	if strings.EqualFold(g.w.Header().Get("Content-Encoding"), "gzip") {
		zr, err := gzip.NewReader(bytes.NewReader(body))
		if err != nil {
			g.sendHeld()
			return
		}
		plain, err := io.ReadAll(io.LimitReader(zr, g.waf.limit*8))
		if err != nil {
			g.sendHeld()
			return
		}
		body = plain
		// The rules see the unpacked text, so they are told about that and not about the gzip.
		seen = seen.Clone()
		seen.Del("Content-Encoding")
		seen.Del("Content-Length")
	}
	blocked, hit, rules, msg := g.waf.check(g.r, g.info, g.code, seen, body)
	switch {
	case blocked:
		g.p.emit(g.r, g.info, "waf", "block", "warning", rules, msg, false)
		g.info.Shield = "block"
		g.buf = bytes.Buffer{}
		g.mode = guardUndecided
		g.replace(http.StatusBadGateway, "")
	case hit:
		g.p.emit(g.r, g.info, "waf", "detect", "notice", rules, msg, false)
		g.info.Shield = orDefault(g.info.Shield, "detect")
		g.sendHeld()
	default:
		g.sendHeld()
	}
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

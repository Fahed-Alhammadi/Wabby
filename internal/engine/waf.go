package engine

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	coreruleset "github.com/corazawaf/coraza-coreruleset/v4"
	"github.com/corazawaf/coraza/v3"
	"github.com/corazawaf/coraza/v3/types"

	"github.com/fahed-alhammadi/wabby/internal/config"
)

// wafRT is one compiled Coraza instance with the OWASP Core Rule Set.
type wafRT struct {
	waf   coraza.WAF
	cfg   *config.WAF
	block bool
}

// CRSVersion is the Core Rule Set release built into this binary.
const CRSVersion = "4.25.0"

// maxArguments is how many values of one request the rules read, for the address and the body each.
// Coraza's own 1000 is too few for a calendar sync or a bulk change through an API. Each value costs
// time, so it is not much higher.
const maxArguments = 3000

// limitRules refuse what the Core Rule Set cannot judge. They are rules 200004, 200005, 200007 and
// 200016 of Coraza's recommended configuration (3.9.0): the older copy that comes with the rule set
// lacks them. Compare the two with every update of Coraza. They come first, so their message is the
// one in the event. Values beyond the limit are dropped unread: without the first two, enough
// filler in front hides an attack from every rule.
const limitRules = `
SecRule ARGUMENTS_LIMIT_REACHED "@eq 1" "id:1000005,phase:1,t:none,log,deny,status:400,msg:'Too many values in the address, so not all could be checked'"
SecRule ARGUMENTS_LIMIT_REACHED "@eq 1" "id:1000006,phase:2,t:none,log,deny,status:400,msg:'Too many values in the request body, so not all could be checked'"
SecRule MULTIPART_FILENAME_CHARSET "!@rx ^(?:utf-8|iso-8859-1|us-ascii)$" "id:1000007,phase:2,t:none,t:lowercase,log,deny,status:400,msg:'Upload with a file name in an unusual character set'"
SecRule MULTIPART_PART_HEADERS "@rx (?i)\bname\s*=\s*\x22(?:[^\x22\x5c]|\x5c.)*?\x5c?\bfilename\*?\s*=" "id:1000008,phase:2,t:none,log,deny,status:400,msg:'Upload with a file name hidden in a field name'"
`

// buildWAF compiles the rule set for a profile. Compiling happens before activation, so a bad
// exclusion can never take a running site down.
const (
	wafMethods = "GET HEAD POST OPTIONS PUT PATCH DELETE " +
		"PROPFIND PROPPATCH MKCOL COPY MOVE LOCK UNLOCK REPORT SEARCH MKCALENDAR ACL"
	wafContentTypes = "|application/x-www-form-urlencoded| |multipart/form-data| |multipart/related| |text/xml| |application/xml| " +
		"|application/soap+xml| |application/json| |application/cloudevents+json| |application/cloudevents-batch+json| " +
		"|application/merge-patch+json| |application/json-patch+json| |application/octet-stream| |text/plain| " +
		"|text/calendar| |text/vcard| |application/vnd.api+json| |application/grpc| |application/x-ndjson|"
)

func buildWAF(p *config.SecurityProfile) (*wafRT, error) {
	c := &p.WAF
	var d strings.Builder
	d.WriteString(limitRules)
	d.WriteString("Include @coraza.conf-recommended\n")
	fmt.Fprintf(&d, "SecArgumentsLimit %d\n", maxArguments)
	if c.Mode == "block" {
		d.WriteString("SecRuleEngine On\n")
	} else {
		d.WriteString("SecRuleEngine DetectionOnly\n")
	}
	d.WriteString("SecRequestBodyAccess On\nSecResponseBodyAccess Off\nSecAuditEngine Off\n")
	fmt.Fprintf(&d, "SecRequestBodyLimit %d\nSecRequestBodyInMemoryLimit %d\nSecRequestBodyLimitAction ProcessPartial\n",
		c.BodyLimitBytes, c.BodyLimitBytes)
	// Coraza's own limit of 100 files refuses a folder that is uploaded as one form. The size of
	// what is read is already limited above.
	d.WriteString("SecUploadFileLimit 1000\n")
	d.WriteString("Include @crs-setup.conf.example\n")
	fmt.Fprintf(&d, "SecAction \"id:1000001,phase:1,pass,t:none,nolog,setvar:tx.blocking_paranoia_level=%d,setvar:tx.detection_paranoia_level=%d\"\n",
		c.ParanoiaLevel, c.ParanoiaLevel)
	// The rule set's own defaults allow only GET, HEAD, POST and OPTIONS and a short list of body
	// types. Apps behind a proxy use far more: REST APIs (PUT, PATCH, DELETE), WebDAV, CalDAV and
	// CardDAV (Nextcloud and the like), file uploads. The method itself is no attack; the content is
	// still inspected.
	d.WriteString("SecAction \"id:1000003,phase:1,pass,t:none,nolog," +
		"setvar:'tx.allowed_methods=" + wafMethods + "'," +
		"setvar:'tx.allowed_request_content_type=" + wafContentTypes + "'\"\n")
	// A body that is not a form, XML or JSON (a calendar entry, an uploaded file) must not be read
	// as a form: its lines would become "field names" and trip rules meant for forms.
	d.WriteString("SecRule REQUEST_HEADERS:Content-Type \"!@rx ^(?:application/x-www-form-urlencoded|multipart/|[^;]*(?:xml|json))\" " +
		"\"id:1000004,phase:1,pass,t:none,t:lowercase,nolog,ctl:requestBodyProcessor=RAW\"\n")
	fmt.Fprintf(&d, "SecAction \"id:1000002,phase:1,pass,t:none,nolog,setvar:tx.inbound_anomaly_score_threshold=%d\"\n", c.InboundThreshold)
	// The address as it was sent: REQUEST_URI is decoded, and an exclusion for /my%20files would not match.
	for i, ex := range c.Exclusions {
		fmt.Fprintf(&d, "SecRule REQUEST_URI_RAW \"@beginsWith %s\" \"id:%d,phase:1,pass,t:none,nolog,ctl:ruleRemoveById=%d\"\n",
			ex.PathPrefix, 1001000+i, ex.RuleID)
	}
	d.WriteString("Include @owasp_crs/*.conf\n")
	for _, id := range c.DisabledRules {
		fmt.Fprintf(&d, "SecRuleRemoveById %d\n", id)
	}
	w, err := coraza.NewWAF(coraza.NewWAFConfig().WithRootFS(coreruleset.FS).WithDirectives(d.String()))
	if err != nil {
		return nil, fmt.Errorf("firewall rules do not compile: %v", err)
	}
	return &wafRT{waf: w, cfg: c, block: c.Mode == "block"}, nil
}

// check inspects one request. It returns false when the request was blocked and answered.
func (w *wafRT) check(rw http.ResponseWriter, r *http.Request, info *reqInfo, p *policyRT) bool {
	tx := w.waf.NewTransactionWithID(info.ID)
	defer func() {
		tx.ProcessLogging()
		tx.Close()
	}()
	if tx.IsRuleEngineOff() {
		return true
	}
	peer := peerAddr(r.RemoteAddr)
	client := info.ClientIP.String()
	if !info.ClientIP.IsValid() {
		client = peer.String()
	}
	tx.ProcessConnection(client, 0, "", 0)
	tx.ProcessURI(r.URL.String(), r.Method, r.Proto)
	for k, vs := range r.Header {
		for _, v := range vs {
			tx.AddRequestHeader(k, v)
		}
	}
	if r.Host != "" {
		tx.AddRequestHeader("Host", r.Host)
		tx.SetServerName(r.Host)
	}
	for _, te := range r.TransferEncoding {
		tx.AddRequestHeader("Transfer-Encoding", te)
	}
	it := tx.ProcessRequestHeaders()

	// Upgraded connections (WebSocket) and bodiless requests have nothing more to inspect.
	// Frames sent after an upgrade are not HTTP and are never seen by the firewall.
	if it == nil && r.Body != nil && r.Body != http.NoBody && r.Header.Get("Upgrade") == "" {
		limit := w.cfg.BodyLimitBytes
		oversize := r.ContentLength > limit
		var buf []byte
		if !oversize {
			var err error
			buf, err = io.ReadAll(io.LimitReader(r.Body, limit+1))
			if err != nil {
				var mbe *http.MaxBytesError
				if asMaxBytes(err, &mbe) {
					plainError(rw, r, http.StatusRequestEntityTooLarge, "")
				} else {
					plainError(rw, r, http.StatusBadRequest, "")
				}
				return false
			}
			oversize = int64(len(buf)) > limit
		}
		switch {
		case oversize && w.cfg.OversizeAction == "reject":
			p.emit(r, info, "waf", "block", "notice", "body-limit",
				"Request body is larger than the inspection limit of "+strconv.FormatInt(limit, 10)+" bytes", true)
			p.deny(rw, r, info, "block", http.StatusRequestEntityTooLarge, "")
			return false
		case oversize:
			// The body is passed on without inspection and the log says so.
			info.Shield = "waf-skip"
			if buf != nil {
				r.Body = struct {
					io.Reader
					io.Closer
				}{io.MultiReader(bytes.NewReader(buf), r.Body), r.Body}
			}
		default:
			var err error
			if it, _, err = tx.WriteRequestBody(buf); err == nil && it == nil {
				it, err = tx.ProcessRequestBody()
			}
			if err != nil {
				plainError(rw, r, http.StatusBadRequest, "")
				return false
			}
			// The whole body is here, so its length is known now, also when the visitor did not give it.
			// With trailers it stays as it was: only a body without a length can carry them.
			r.Body = io.NopCloser(bytes.NewReader(buf))
			if len(r.Trailer) == 0 {
				r.ContentLength, r.TransferEncoding = int64(len(buf)), nil
				if len(buf) == 0 {
					r.Body = http.NoBody
				}
			}
		}
	} else if it == nil {
		it, _ = tx.ProcessRequestBody()
	}

	rules, msg, hit := summarize(tx.MatchedRules())
	if it == nil && !hit {
		return true
	}
	if it != nil && w.block {
		p.emit(r, info, "waf", "block", "warning", rules, msg, false)
		code := it.Status
		if code < 400 {
			code = http.StatusForbidden
		}
		p.deny(rw, r, info, "block", code, "")
		return false
	}
	if info.Shield == "" {
		info.Shield = "detect"
	}
	p.emit(r, info, "waf", "detect", "notice", rules, msg, false)
	return true
}

func asMaxBytes(err error, target **http.MaxBytesError) bool {
	for err != nil {
		if m, ok := err.(*http.MaxBytesError); ok {
			*target = m
			return true
		}
		u, ok := err.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}

// summarize turns the matched rules into the ids and message of an event. hit is true when the
// request crossed the anomaly threshold (rule 949110) even though detection mode let it pass.
// Request bodies and credentials never appear: only rule ids and the rules' own messages.
func summarize(matched []types.MatchedRule) (ids, msg string, hit bool) {
	var list []string
	for _, m := range matched {
		id := m.Rule().ID()
		if id == 949110 || id == 949111 {
			hit = true
			continue
		}
		// These refuse a request by themselves, without a score. Their number is left out of the
		// event: the console offers an exclusion for every number, and none works for them.
		if id == 200002 || id == 200003 || (id >= 1000005 && id <= 1000008) {
			hit = true
			if msg == "" {
				msg = m.Message()
			}
			continue
		}
		if id >= 1000000 || id < 910000 || m.Message() == "" {
			continue // setup and bookkeeping rules
		}
		if len(list) < 6 {
			list = append(list, strconv.Itoa(id))
		}
		if msg == "" {
			msg = m.Message()
		}
	}
	if msg == "" {
		msg = "Anomaly score threshold exceeded"
	}
	return strings.Join(list, ","), msg, hit
}

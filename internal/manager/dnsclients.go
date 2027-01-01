package manager

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/fahed-alhammadi/wabby/internal/version"
)

// The two services whose DNS records the console can change: UniFi, which answers the devices at home,
// and Cloudflare, which answers the internet. See docs/adr/0015-dns-records.md.

const (
	placeHome     = "home"     // UniFi
	placeInternet = "internet" // Cloudflare

	cloudflareAPI  = "https://api.cloudflare.com/client/v4"
	dnsTimeout     = 20 * time.Second
	dnsMaxAnswer   = 32 << 20
	dnsMaxPages    = 100
	unifiPageSize  = 200
	unifiNeedsText = "Wabby needs UniFi Network 10.1 or newer for this."
)

// DNSRecord is one record, in the same words for both services.
type DNSRecord struct {
	Place string `json:"place"`
	ID    string `json:"id"`
	Zone  string `json:"zone,omitempty"` // Cloudflare: the ID of its domain
	Type  string `json:"type"`
	// Name is the full name. For SRV it starts with the service, such as _sip._tcp.example.com.
	Name     string `json:"name"`
	Value    string `json:"value"`
	TTL      int    `json:"ttl"` // in seconds; 0: the service decides
	Priority int    `json:"priority"`
	Weight   int    `json:"weight"`
	Port     int    `json:"port"`
	Proxied  bool   `json:"proxied"`           // Cloudflare
	Comment  string `json:"comment,omitempty"` // Cloudflare
	Enabled  bool   `json:"enabled"`           // UniFi; always true for Cloudflare
	// Locked says why Wabby only shows this record. Empty: it can be changed.
	Locked string `json:"locked,omitempty"`
}

// same says whether somebody changed the record since it was read.
func (r DNSRecord) same(o DNSRecord) bool { r.Locked, o.Locked = "", ""; return r == o }

// label is how the audit log names a record.
func (r DNSRecord) label() string { return r.Type + " " + r.Name }

func (r DNSRecord) text() string {
	s := r.Value
	switch r.Type {
	case "MX":
		s = fmt.Sprintf("%s (priority %d)", r.Value, r.Priority)
	case "SRV":
		s = fmt.Sprintf("%s:%d (priority %d, weight %d)", r.Value, r.Port, r.Priority, r.Weight)
	}
	if r.Proxied {
		s += ", proxied"
	}
	if !r.Enabled {
		s += ", off"
	}
	return s
}

func placeName(place string) string {
	if place == placeHome {
		return "UniFi"
	}
	return "Cloudflare"
}

// DNSZone is a domain in the Cloudflare account.
type DNSZone struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// dnsError is a refusal or a failure of one of the services. Its text is shown to the person.
type dnsError struct {
	status int // what the console answers
	code   string
	msg    string
}

func (e *dnsError) Error() string { return e.msg }

func dnsAPIError(err error) *apiError {
	var de *dnsError
	if errors.As(err, &de) {
		return &apiError{Status: de.status, Code: de.code, Message: de.msg}
	}
	return &apiError{Status: 503, Code: "unavailable", Message: err.Error()}
}

// sent is the failure of a request that changes something. Without a clear answer it may have been made.
func sent(err error) *apiError {
	ae := dnsAPIError(err)
	if ae.Code == "unavailable" {
		ae.Code = codeUnclear
		ae.Message += " The change may have been made all the same: read the records again."
	}
	return ae
}

const codeUnclear = "unclear"

// serviceText cuts a message of a service down to one line of a sensible length.
func serviceText(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	return strings.TrimRight(truncate(s, 300), ". ") + "."
}

func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// reachError says that a service did not answer, without the address of the request.
func reachError(service string, err error) *dnsError {
	var changed *certChanged
	if errors.As(err, &changed) {
		return &dnsError{409, "certificate", "The certificate of UniFi is not the one you trusted. Nothing was sent to it. If UniFi was updated or set up again, connect it once more and compare the fingerprint."}
	}
	var unknown x509.UnknownAuthorityError
	var host x509.HostnameError
	var invalid x509.CertificateInvalidError
	if errors.As(err, &unknown) || errors.As(err, &host) || errors.As(err, &invalid) {
		return &dnsError{409, "certificate", "The certificate of " + service + " cannot be trusted. Nothing was sent to it."}
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err // the address is not needed in the message
	}
	if errors.Is(err, context.DeadlineExceeded) || isTimeout(err) {
		return &dnsError{503, "unavailable", service + " did not answer in time."}
	}
	return &dnsError{503, "unavailable", service + " cannot be reached: " + serviceText(err.Error())}
}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// ask sends one request to a service and returns the status and the body.
func askDNS(ctx context.Context, client *http.Client, service, method, address string, hdr map[string]string, body any) (int, []byte, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, address, rd)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Wabby/"+version.Version)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, reachError(service, err)
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(io.LimitReader(resp.Body, dnsMaxAnswer+1))
	if err != nil {
		return 0, nil, reachError(service, err)
	}
	if len(out) > dnsMaxAnswer {
		return 0, nil, &dnsError{503, "unavailable", service + " sent more than Wabby can read."}
	}
	return resp.StatusCode, out, nil
}

// ---- Cloudflare ----

type cloudflareClient struct {
	base, token string
	http        *http.Client
}

func newCloudflare(base, token string) *cloudflareClient {
	return &cloudflareClient{base: base, token: token, http: &http.Client{Timeout: dnsTimeout, CheckRedirect: noRedirect,
		Transport: &http.Transport{Proxy: nil, TLSHandshakeTimeout: 10 * time.Second, MaxIdleConnsPerHost: 4, IdleConnTimeout: 30 * time.Second, ForceAttemptHTTP2: true}}}
}

func (c *cloudflareClient) close() { c.http.CloseIdleConnections() }

func (c *cloudflareClient) call(ctx context.Context, method, path string, body, out any) (pages int, err error) {
	status, raw, err := askDNS(ctx, c.http, "Cloudflare", method, c.base+path, map[string]string{"Authorization": "Bearer " + c.token}, body)
	if err != nil {
		return 0, err
	}
	var env struct {
		Success bool            `json:"success"`
		Result  json.RawMessage `json:"result"`
		Errors  []struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
			Chain   []struct {
				Message string `json:"message"`
			} `json:"error_chain"`
		} `json:"errors"`
		Info struct {
			TotalPages int `json:"total_pages"`
		} `json:"result_info"`
	}
	bad := json.Unmarshal(raw, &env)
	if status >= 200 && status < 300 && bad == nil && env.Success {
		if out != nil {
			if err := json.Unmarshal(env.Result, out); err != nil {
				return 0, &dnsError{503, "unavailable", "Cloudflare sent an answer that Wabby cannot read."}
			}
		}
		return env.Info.TotalPages, nil
	}
	msg := ""
	if len(env.Errors) > 0 {
		msg = env.Errors[0].Message
		if len(env.Errors[0].Chain) > 0 {
			msg = env.Errors[0].Chain[0].Message
		}
		msg = strings.ReplaceAll(msg, c.token, "***")
	}
	switch {
	case status == 429:
		return 0, &dnsError{503, "unavailable", "Cloudflare takes no more requests for the moment. Try again in a few minutes."}
	case status == 401 || status == 403 || len(env.Errors) > 0 && slices.Contains([]int{6003, 9109, 10000}, env.Errors[0].Code):
		return 0, &dnsError{422, "refused", "Cloudflare refused the token. It needs the permission to edit DNS for your domains, and must not be expired."}
	case status == 404:
		return 0, &dnsError{409, "changed", "This record is not at Cloudflare any more. Read the records again."}
	case status >= 500 || msg == "":
		return 0, &dnsError{503, "unavailable", fmt.Sprintf("Cloudflare has a problem at the moment (%d). Try again later.", status)}
	}
	return 0, &dnsError{422, "refused", "Cloudflare refused this: " + serviceText(msg)}
}

func (c *cloudflareClient) zones(ctx context.Context) ([]DNSZone, error) {
	out := []DNSZone{}
	for page := 1; page <= dnsMaxPages; page++ {
		var part []DNSZone
		pages, err := c.call(ctx, "GET", fmt.Sprintf("/zones?per_page=50&page=%d", page), nil, &part)
		if err != nil {
			return nil, err
		}
		for _, z := range part {
			if cloudflareID.MatchString(z.ID) {
				out = append(out, z)
			}
		}
		if page >= pages {
			break
		}
	}
	return out, nil
}

// cfRecord is a record as Cloudflare writes it.
type cfRecord struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Name     string `json:"name"`
	Content  string `json:"content"`
	TTL      int    `json:"ttl"`
	Proxied  bool   `json:"proxied"`
	Comment  string `json:"comment"`
	Priority *int   `json:"priority"`
	Data     struct {
		Priority int    `json:"priority"`
		Weight   int    `json:"weight"`
		Port     int    `json:"port"`
		Target   string `json:"target"`
	} `json:"data"`
	Meta struct {
		ReadOnly bool `json:"read_only"`
	} `json:"meta"`
}

func (r *cfRecord) UnmarshalJSON(b []byte) error {
	type plain cfRecord
	var v struct {
		plain
		// The data of other types has other shapes, which must not make the whole answer unreadable.
		Data json.RawMessage `json:"data"`
		Meta json.RawMessage `json:"meta"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	*r = cfRecord(v.plain)
	if r.Type == "SRV" {
		json.Unmarshal(v.Data, &r.Data)
	}
	json.Unmarshal(v.Meta, &r.Meta)
	return nil
}

func (r cfRecord) plain(zone string) DNSRecord {
	out := DNSRecord{Place: placeInternet, ID: r.ID, Zone: zone, Type: r.Type, Name: strings.ToLower(r.Name), Value: r.Content, TTL: r.TTL,
		Proxied: r.Proxied, Comment: r.Comment, Enabled: true}
	if r.TTL == 1 {
		out.TTL = 0
	}
	switch {
	case !slices.Contains(dnsTypes[placeInternet], r.Type):
		out.Locked = "Wabby does not change records of this type. Change it at Cloudflare."
	case r.Meta.ReadOnly:
		out.Locked = "Cloudflare manages this record itself."
	}
	switch r.Type {
	case "MX":
		if r.Priority != nil {
			out.Priority = *r.Priority
		}
	case "SRV":
		out.Value, out.Priority, out.Weight, out.Port = r.Data.Target, r.Data.Priority, r.Data.Weight, r.Data.Port
	case "TXT":
		out.Value = unquoteTXT(r.Content)
	}
	return out
}

func (c *cloudflareClient) list(ctx context.Context, zones []DNSZone) ([]DNSRecord, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	parts := make([][]DNSRecord, len(zones))
	errs := make([]error, len(zones))
	gate := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i, z := range zones {
		wg.Add(1)
		go func() {
			defer wg.Done()
			gate <- struct{}{}
			defer func() { <-gate }()
			for page := 1; page <= dnsMaxPages; page++ {
				var got []cfRecord
				pages, err := c.call(ctx, "GET", fmt.Sprintf("/zones/%s/dns_records?per_page=1000&page=%d", z.ID, page), nil, &got)
				if err != nil {
					errs[i] = err
					cancel()
					return
				}
				for _, r := range got {
					parts[i] = append(parts[i], r.plain(z.ID))
				}
				if page >= pages {
					return
				}
			}
		}()
	}
	wg.Wait()
	// The first failure ended the others, so theirs says nothing.
	for _, err := range errs {
		if err != nil && !strings.Contains(err.Error(), context.Canceled.Error()) {
			return nil, err
		}
	}
	return slices.Concat(parts...), errors.Join(errs...)
}

func (c *cloudflareClient) get(ctx context.Context, zone, id string) (DNSRecord, error) {
	var r cfRecord
	_, err := c.call(ctx, "GET", "/zones/"+zone+"/dns_records/"+id, nil, &r)
	return r.plain(zone), err
}

// fields is what Cloudflare gets for a record.
func (c *cloudflareClient) fields(r DNSRecord) map[string]any {
	out := map[string]any{"type": r.Type, "name": r.Name, "ttl": cmp.Or(r.TTL, 1), "comment": r.Comment}
	switch r.Type {
	case "SRV":
		out["data"] = map[string]any{"priority": r.Priority, "weight": r.Weight, "port": r.Port, "target": r.Value}
	case "TXT":
		out["content"] = quoteTXT(r.Value)
	case "MX":
		out["content"], out["priority"] = r.Value, r.Priority
	default:
		out["content"], out["proxied"] = r.Value, r.Proxied
	}
	if r.Proxied {
		out["ttl"] = 1
	}
	return out
}

func (c *cloudflareClient) create(ctx context.Context, r DNSRecord) (DNSRecord, error) {
	var made cfRecord
	_, err := c.call(ctx, "POST", "/zones/"+r.Zone+"/dns_records", c.fields(r), &made)
	return made.plain(r.Zone), err
}

// update sends only what changed, so that settings Wabby does not know, such as tags, stay.
func (c *cloudflareClient) update(ctx context.Context, was, r DNSRecord) (DNSRecord, error) {
	old, all := c.fields(was), c.fields(r)
	patch := map[string]any{}
	for k, v := range all {
		if k != "type" && mustJSON(v) != mustJSON(old[k]) {
			patch[k] = v
		}
	}
	if len(patch) == 0 {
		return was, nil
	}
	var made cfRecord
	_, err := c.call(ctx, "PATCH", "/zones/"+was.Zone+"/dns_records/"+was.ID, patch, &made)
	return made.plain(was.Zone), err
}

func (c *cloudflareClient) remove(ctx context.Context, r DNSRecord) error {
	_, err := c.call(ctx, "DELETE", "/zones/"+r.Zone+"/dns_records/"+r.ID, nil, nil)
	return err
}

// parseTXT joins the quoted strings of a TXT record. quoted is false for a text that is written in another way.
func parseTXT(s string) (text string, quoted bool) {
	t := strings.TrimSpace(s)
	var out []byte
	for t != "" {
		if t[0] != '"' {
			return s, false
		}
		i, closed := 1, false
		for ; i < len(t) && !closed; i++ {
			switch {
			case t[i] == '"':
				closed = true
			case t[i] != '\\':
				out = append(out, t[i])
			case i+3 < len(t) && t[i+1] >= '0' && t[i+1] <= '9': // a byte by its number
				n, err := strconv.ParseUint(t[i+1:i+4], 10, 8)
				if err != nil {
					return s, false
				}
				out = append(out, byte(n))
				i += 3
			case i+1 < len(t):
				i++
				out = append(out, t[i])
			default:
				return s, false
			}
		}
		if !closed {
			return s, false
		}
		quoted = true
		t = strings.TrimSpace(t[i:])
	}
	return string(out), quoted
}

// unquoteTXT is the text as people read it. What would not come back the same from quoteTXT stays as it is written.
func unquoteTXT(s string) string {
	text, quoted := parseTXT(s)
	if _, again := parseTXT(text); !quoted || again || !utf8.ValidString(text) || strings.ContainsFunc(text, unicode.IsControl) {
		return s
	}
	return text
}

// quoteTXT writes a text as the quoted strings of a TXT record, at most 255 bytes each and never cut within a character.
func quoteTXT(s string) string {
	if _, quoted := parseTXT(s); quoted {
		return s // the quotes are there already
	}
	var parts []string
	for {
		n := min(len(s), 255)
		for n < len(s) && n > 0 && !utf8.RuneStart(s[n]) {
			n--
		}
		parts = append(parts, `"`+strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s[:n])+`"`)
		if s = s[n:]; s == "" {
			return strings.Join(parts, " ")
		}
	}
}

// ---- UniFi ----

// certChanged: the service shows another certificate than the one that was trusted.
type certChanged struct{}

func (*certChanged) Error() string { return "the certificate changed" }

func fingerprintOf(c *x509.Certificate) string {
	sum := sha256.Sum256(c.Raw)
	return hex.EncodeToString(sum[:])
}

// unifiAddress brings a typed address into the form https://host[:port].
func unifiAddress(s string) (string, error) {
	s = strings.TrimSpace(s)
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	switch {
	case err != nil || u.Hostname() == "" || len(s) > 300:
		return "", errors.New("Enter the address of UniFi, such as https://192.168.1.1.")
	case u.Scheme != "https":
		return "", errors.New("The address must start with https://.")
	case u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.Trim(u.Path, "/") != "":
		return "", errors.New("Enter only the address, without a path, name or password.")
	}
	return "https://" + strings.ToLower(u.Host), nil
}

// unifiCert is what UniFi shows before anything is sent to it.
type unifiCert struct {
	Fingerprint string `json:"fingerprint"`
	// Trusted: a certificate authority that everybody trusts vouches for it, so there is nothing to compare.
	Trusted bool `json:"trusted"`
	// Name is one at which the certificate would be trusted, when it is not at this address.
	Name    string `json:"name,omitempty"`
	Subject string `json:"subject"`
	EndsAt  string `json:"endsAt"`
}

// testRoots takes the place of the certificate authorities of this machine in tests.
var testRoots *x509.CertPool

// lookAtUnifi reads the certificate of an address. It sends no key.
func lookAtUnifi(ctx context.Context, address string) (*unifiCert, error) {
	u, err := url.Parse(address)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	d := tls.Dialer{Config: &tls.Config{ServerName: u.Hostname(), InsecureSkipVerify: true}} // only to look at it
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(u.Hostname(), cmp.Or(u.Port(), "443")))
	if err != nil {
		return nil, reachError("UniFi", err)
	}
	defer conn.Close()
	certs := conn.(*tls.Conn).ConnectionState().PeerCertificates
	pool := x509.NewCertPool()
	for _, c := range certs[1:] {
		pool.AddCert(c)
	}
	trusted := func(name string) bool {
		_, err := certs[0].Verify(x509.VerifyOptions{DNSName: name, Intermediates: pool, Roots: testRoots})
		return err == nil
	}
	out := &unifiCert{Fingerprint: fingerprintOf(certs[0]), Trusted: trusted(u.Hostname()), Subject: truncate(cmp.Or(certs[0].Subject.CommonName, strings.Join(certs[0].DNSNames, ", ")), 200),
		EndsAt: certs[0].NotAfter.UTC().Format(time.RFC3339)}
	for _, n := range certs[0].DNSNames {
		if !out.Trusted && out.Name == "" && !strings.HasPrefix(n, "*") && trusted(n) {
			out.Name = n
		}
	}
	return out, nil
}

type unifiClient struct {
	base, key, site string
	http            *http.Client
}

// newUnifi makes a client that talks only to the server with this certificate. Without a fingerprint the
// certificate is checked as usual.
func newUnifi(address, fingerprint, key, site string) *unifiClient {
	conf := &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: testRoots}
	if fingerprint != "" {
		conf.InsecureSkipVerify = true // VerifyConnection takes its place, and runs on resumed connections as well
		conf.VerifyConnection = func(st tls.ConnectionState) error {
			if len(st.PeerCertificates) == 0 || subtle.ConstantTimeCompare([]byte(fingerprintOf(st.PeerCertificates[0])), []byte(fingerprint)) != 1 {
				return &certChanged{}
			}
			return nil
		}
	}
	return &unifiClient{base: address + "/proxy/network/integration/v1", key: key, site: site, http: &http.Client{Timeout: dnsTimeout, CheckRedirect: noRedirect,
		Transport: &http.Transport{Proxy: nil, TLSClientConfig: conf, TLSHandshakeTimeout: 10 * time.Second, IdleConnTimeout: 30 * time.Second}}}
}

func (c *unifiClient) close() { c.http.CloseIdleConnections() }

func (c *unifiClient) call(ctx context.Context, method, path string, body, out any) error {
	status, raw, err := askDNS(ctx, c.http, "UniFi", method, c.base+path, map[string]string{"X-API-Key": c.key}, body)
	if err != nil {
		return err
	}
	if status >= 200 && status < 300 {
		if out != nil && json.Unmarshal(raw, out) != nil {
			return &dnsError{503, "unavailable", "UniFi sent an answer that Wabby cannot read. Is this the address of a UniFi console?"}
		}
		return nil
	}
	var e struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	json.Unmarshal(raw, &e)
	switch {
	case status == 401 || status == 403:
		return &dnsError{422, "refused", "UniFi refused the API key. Make a new one with an administrator that may change the network."}
	case strings.HasSuffix(e.Code, "record-already-exists"):
		return &dnsError{422, "refused", "UniFi already has this record."}
	case status == 404:
		return &dnsError{409, "missing", "UniFi does not know this."}
	case status == 429:
		return &dnsError{503, "unavailable", "UniFi takes no more requests for the moment. Try again in a minute."}
	case status >= 500 || e.Message == "":
		return &dnsError{503, "unavailable", fmt.Sprintf("UniFi has a problem at the moment (%d). Try again later.", status)}
	}
	return &dnsError{422, "refused", "UniFi refused this: " + serviceText(strings.ReplaceAll(e.Message, c.key, "***"))}
}

func isMissing(err error) bool {
	var de *dnsError
	return errors.As(err, &de) && de.code == "missing"
}

// UnifiSite is one network that a UniFi console manages.
type UnifiSite struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Ref is the short name; the first site of a console is "default".
	Ref string `json:"internalReference"`
}

func (c *unifiClient) version(ctx context.Context) (string, error) {
	var info struct {
		Version string `json:"applicationVersion"`
	}
	err := c.call(ctx, "GET", "/info", nil, &info)
	if isMissing(err) {
		return "", &dnsError{422, "version", "This address has no UniFi Network that Wabby can use. " + unifiNeedsText}
	}
	return truncate(info.Version, 40), err
}

// unifiAll reads every page of a list.
func unifiAll[T any](ctx context.Context, c *unifiClient, path string) ([]T, error) {
	out := []T{}
	for range dnsMaxPages {
		var page struct {
			Total int `json:"totalCount"`
			Data  []T `json:"data"`
		}
		if err := c.call(ctx, "GET", fmt.Sprintf("%s?offset=%d&limit=%d", path, len(out), unifiPageSize), nil, &page); err != nil {
			return nil, err
		}
		out = append(out, page.Data...)
		if len(page.Data) == 0 || len(out) >= page.Total {
			break
		}
	}
	return out, nil
}

func (c *unifiClient) sites(ctx context.Context) ([]UnifiSite, error) {
	all, err := unifiAll[UnifiSite](ctx, c, "/sites")
	return slices.DeleteFunc(all, func(s UnifiSite) bool { return !unifiID.MatchString(s.ID) }), err
}

func (c *unifiClient) path() string { return "/sites/" + c.site + "/dns/policies" }

var unifiTypes = map[string]string{"A": "A_RECORD", "AAAA": "AAAA_RECORD", "CNAME": "CNAME_RECORD", "MX": "MX_RECORD", "TXT": "TXT_RECORD", "SRV": "SRV_RECORD", "FORWARD": "FORWARD_DOMAIN"}

// unifiValue is the field that holds the value of each type.
var unifiValue = map[string]string{"A": "ipv4Address", "AAAA": "ipv6Address", "CNAME": "targetDomain", "MX": "mailServerDomain", "TXT": "text", "SRV": "serverDomain", "FORWARD": "ipAddress"}

// unifiPolicy is a record as UniFi writes it. It is kept as it came, so that fields Wabby does not know survive a change.
type unifiPolicy map[string]any

func (p unifiPolicy) str(k string) string { s, _ := p[k].(string); return s }
func (p unifiPolicy) num(k string) int    { f, _ := p[k].(float64); return int(f) }

func (p unifiPolicy) plain() DNSRecord {
	out := DNSRecord{Place: placeHome, ID: p.str("id"), Name: strings.ToLower(p.str("domain")), TTL: p.num("ttlSeconds"), Priority: p.num("priority"), Weight: p.num("weight"), Port: p.num("port")}
	out.Enabled, _ = p["enabled"].(bool)
	for t, name := range unifiTypes {
		if name == p.str("type") {
			out.Type = t
		}
	}
	if out.Type == "" {
		out.Type, out.Locked = strings.TrimSuffix(p.str("type"), "_RECORD"), "Wabby does not change records of this type. Change it in UniFi."
		return out
	}
	out.Value = p.str(unifiValue[out.Type])
	switch out.Type {
	case "SRV":
		out.Name = strings.ToLower(p.str("service")+"."+p.str("protocol")) + "." + out.Name
	case "TXT":
		if v := out.Value; len(v) > 1 && strings.HasPrefix(v, `"`) && strings.HasSuffix(v, `"`) && !strings.Contains(v[1:len(v)-1], `"`) {
			out.Value = v[1 : len(v)-1]
		}
	}
	if meta, _ := p["metadata"].(map[string]any); meta != nil {
		if origin, _ := meta["origin"].(string); origin != "" && origin != "USER_DEFINED" {
			out.Locked = "UniFi manages this record itself."
		}
	}
	return out
}

// fill writes a record into what UniFi gets.
func (p unifiPolicy) fill(r DNSRecord) unifiPolicy {
	p["type"], p["enabled"], p["domain"], p[unifiValue[r.Type]] = unifiTypes[r.Type], r.Enabled, r.Name, r.Value
	switch r.Type {
	case "A", "AAAA", "CNAME":
		p["ttlSeconds"] = r.TTL
	case "MX":
		p["priority"] = r.Priority
	case "TXT":
		if strings.Contains(r.Value, ",") && !strings.Contains(r.Value, `"`) {
			p["text"] = `"` + r.Value + `"` // UniFi asks for it
		}
	case "SRV":
		parts := strings.SplitN(r.Name, ".", 3)
		p["service"], p["protocol"], p["domain"] = parts[0], parts[1], parts[2]
		p["priority"], p["weight"], p["port"] = r.Priority, r.Weight, r.Port
	}
	return p
}

func (c *unifiClient) list(ctx context.Context) ([]DNSRecord, error) {
	all, err := unifiAll[unifiPolicy](ctx, c, c.path())
	if isMissing(err) {
		return nil, &dnsError{422, "version", "This UniFi cannot give its DNS records to Wabby. " + unifiNeedsText}
	}
	out := []DNSRecord{}
	for _, p := range all {
		out = append(out, p.plain())
	}
	return out, err
}

func (c *unifiClient) read(ctx context.Context, id string) (unifiPolicy, error) {
	var p unifiPolicy
	err := c.call(ctx, "GET", c.path()+"/"+id, nil, &p)
	if isMissing(err) {
		err = &dnsError{409, "changed", "This record is not in UniFi any more. Read the records again."}
	}
	return p, err
}

func (c *unifiClient) create(ctx context.Context, r DNSRecord) (DNSRecord, error) {
	var made unifiPolicy
	err := c.call(ctx, "POST", c.path(), unifiPolicy{}.fill(r), &made)
	return made.plain(), err
}

func (c *unifiClient) update(ctx context.Context, was unifiPolicy, r DNSRecord) (DNSRecord, error) {
	next := unifiPolicy{}
	for k, v := range was {
		if k != "id" && k != "metadata" {
			next[k] = v
		}
	}
	var made unifiPolicy
	err := c.call(ctx, "PUT", c.path()+"/"+was.str("id"), next.fill(r), &made)
	return made.plain(), err
}

func (c *unifiClient) remove(ctx context.Context, id string) error {
	return c.call(ctx, "DELETE", c.path()+"/"+id, nil, nil)
}

// What may stand in the path of a request to the services.
var (
	cloudflareID = regexp.MustCompile(`^[0-9a-f]{32}$`)
	unifiID      = regexp.MustCompile(`^[0-9a-fA-F-]{36}$`)
)

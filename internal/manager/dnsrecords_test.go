package manager

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"
)

const (
	unifiKey  = "example-unifi-key"
	cfToken   = "example-cloudflare-token"
	unifiSite = "11111111-2222-3333-4444-555555555555"
	cfZone    = "0123456789abcdef0123456789abcdef"
)

// fakeUnifi answers like UniFi Network 10.1: pages, the whole record with every change, and no unknown fields.
type fakeUnifi struct {
	sync.Mutex
	*httptest.Server
	n       int
	order   []string
	records map[string]map[string]any
	keys    []string // every key it was sent
	old     bool     // a UniFi that has no DNS in its API
}

func newFakeUnifi(t *testing.T) *fakeUnifi {
	f := &fakeUnifi{records: map[string]map[string]any{}}
	f.Server = httptest.NewTLSServer(http.HandlerFunc(f.serve))
	f.Server.Config.ErrorLog = nil
	t.Cleanup(f.Close)
	return f
}

func (f *fakeUnifi) add(r map[string]any) string {
	f.Lock()
	defer f.Unlock()
	f.n++
	id := fmt.Sprintf("aaaaaaaa-0000-0000-0000-%012d", f.n)
	r["id"] = id
	if r["metadata"] == nil {
		r["metadata"] = map[string]any{"origin": "USER_DEFINED"}
	}
	f.records[id], f.order = r, append(f.order, id)
	return id
}

func (f *fakeUnifi) get(id string) map[string]any { f.Lock(); defer f.Unlock(); return f.records[id] }

func (f *fakeUnifi) serve(w http.ResponseWriter, r *http.Request) {
	send := func(status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(v)
	}
	refuse := func(code, msg string) { send(400, map[string]any{"statusCode": 400, "code": code, "message": msg}) }
	f.Lock()
	f.keys = append(f.keys, r.Header.Get("X-API-Key"))
	old := f.old
	f.Unlock()
	if r.Header.Get("X-API-Key") != unifiKey {
		send(401, map[string]any{"message": "Unauthorized"})
		return
	}
	path, ok := strings.CutPrefix(r.URL.Path, "/proxy/network/integration/v1")
	policies := "/sites/" + unifiSite + "/dns/policies"
	id := strings.TrimPrefix(path, policies+"/")
	switch {
	case !ok:
		send(404, nil)
	case path == "/info":
		send(200, map[string]any{"applicationVersion": "10.5.67"})
	case path == "/sites":
		send(200, map[string]any{"offset": 0, "limit": 200, "count": 1, "totalCount": 1, "data": []any{map[string]any{"id": unifiSite, "internalReference": "default", "name": "Home"}}})
	case old || !strings.HasPrefix(path, policies):
		send(404, map[string]any{"message": "not found"})
	case path == policies && r.Method == "GET":
		var offset int
		fmt.Sscan(r.URL.Query().Get("offset"), &offset)
		f.Lock()
		defer f.Unlock()
		page := []any{}
		for i := offset; i < len(f.order) && len(page) < 3; i++ { // smaller pages than asked for
			page = append(page, f.records[f.order[i]])
		}
		send(200, map[string]any{"offset": offset, "limit": 3, "count": len(page), "totalCount": len(f.order), "data": page})
	case r.Method == "POST" || r.Method == "PUT":
		var in map[string]any
		json.NewDecoder(r.Body).Decode(&in)
		allowed := map[string]string{"A_RECORD": "ipv4Address ttlSeconds", "AAAA_RECORD": "ipv6Address ttlSeconds", "CNAME_RECORD": "targetDomain ttlSeconds",
			"MX_RECORD": "mailServerDomain priority", "TXT_RECORD": "text", "SRV_RECORD": "serverDomain service protocol port priority weight", "FORWARD_DOMAIN": "ipAddress"}
		typ, _ := in["type"].(string)
		want := append([]string{"type", "enabled", "domain"}, strings.Fields(allowed[typ])...)
		for k := range in {
			if !strings.Contains(" "+strings.Join(want, " ")+" keptByWabby ", " "+k+" ") {
				refuse("api.request.unknown-property", "Unknown request body property '$."+k+"'")
				return
			}
		}
		for _, k := range want {
			if in[k] == nil {
				refuse("api.request.missing", k+" must not be null")
				return
			}
		}
		if s, _ := in["text"].(string); strings.Contains(s, ",") && !strings.HasPrefix(s, `"`) {
			refuse("api.dns.text", "Lines containing commas must be enclosed in double quotes")
			return
		}
		if r.Method == "POST" {
			f.add(in)
			send(201, in)
			return
		}
		f.Lock()
		defer f.Unlock()
		if f.records[id] == nil {
			send(404, nil)
			return
		}
		in["id"], in["metadata"] = id, f.records[id]["metadata"]
		f.records[id] = in
		send(200, in)
	default:
		f.Lock()
		defer f.Unlock()
		if f.records[id] == nil {
			send(404, map[string]any{"message": "not found"})
			return
		}
		if r.Method == "DELETE" {
			delete(f.records, id)
			f.order = strings.Fields(strings.ReplaceAll(strings.Join(f.order, " "), id, ""))
			send(200, nil)
			return
		}
		send(200, f.records[id])
	}
}

// fakeCloudflare keeps the records of one domain.
type fakeCloudflare struct {
	sync.Mutex
	*httptest.Server
	n       int
	records map[string]map[string]any
	patches []map[string]any
	fail    int // answer everything with this status
	// failPost: answer new records with this status
	failPost int
}

func newFakeCloudflare(t *testing.T) *fakeCloudflare {
	f := &fakeCloudflare{records: map[string]map[string]any{}}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeCloudflare) add(r map[string]any) string {
	f.Lock()
	defer f.Unlock()
	f.n++
	id := fmt.Sprintf("%032x", f.n)
	r["id"] = id
	f.records[id] = r
	return id
}

func (f *fakeCloudflare) serve(w http.ResponseWriter, r *http.Request) {
	send := func(status int, result any, pages int, errs ...string) {
		e := []any{}
		for _, x := range errs {
			e = append(e, map[string]any{"code": 1004, "message": "DNS Validation Error", "error_chain": []any{map[string]any{"code": 9005, "message": x}}})
		}
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(map[string]any{"success": status == 200, "result": result, "errors": e, "result_info": map[string]any{"total_pages": pages}})
	}
	f.Lock()
	fail := f.fail
	if r.Method == "POST" && f.failPost != 0 {
		fail = f.failPost
	}
	f.Unlock()
	if fail != 0 {
		send(fail, nil, 0)
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+cfToken {
		send(403, nil, 0, "Invalid access token")
		return
	}
	base := "/zones/" + cfZone + "/dns_records"
	id := strings.TrimPrefix(r.URL.Path, base+"/")
	switch {
	case r.URL.Path == "/zones":
		send(200, []any{map[string]any{"id": cfZone, "name": "example.com"}}, 1)
	case r.URL.Path == base && r.Method == "GET":
		f.Lock()
		defer f.Unlock()
		// One record on each page.
		var page int
		fmt.Sscan(r.URL.Query().Get("page"), &page)
		out := []any{}
		all := []any{}
		for i := 1; i <= f.n; i++ {
			if x := f.records[fmt.Sprintf("%032x", i)]; x != nil {
				all = append(all, x)
			}
		}
		if page <= len(all) {
			out = append(out, all[page-1])
		}
		send(200, out, len(all))
	case r.URL.Path == base && r.Method == "POST":
		var in map[string]any
		json.NewDecoder(r.Body).Decode(&in)
		if in["content"] == "203.0.113.99" {
			send(400, nil, 0, "Content for A record is not wanted here, "+cfToken)
			return
		}
		f.add(in)
		send(200, in, 0)
	default:
		f.Lock()
		defer f.Unlock()
		x := f.records[id]
		if x == nil {
			send(404, nil, 0, "Record does not exist.")
			return
		}
		switch r.Method {
		case "PATCH":
			var in map[string]any
			json.NewDecoder(r.Body).Decode(&in)
			f.patches = append(f.patches, in)
			for k, v := range in {
				x[k] = v
			}
		case "DELETE":
			delete(f.records, id)
		}
		send(200, x, 0)
	}
}

func (r *rig) connectUnifi(f *fakeUnifi) {
	r.t.Helper()
	var seen struct{ Certificate unifiCert }
	r.call("POST", "/dns/unifi/look", map[string]any{"address": f.URL}, &seen)
	if seen.Certificate.Trusted || len(seen.Certificate.Fingerprint) != 64 {
		r.t.Fatalf("certificate: %+v", seen.Certificate)
	}
	r.call("PUT", "/dns/unifi", map[string]any{"address": f.URL, "apiKey": unifiKey, "fingerprint": seen.Certificate.Fingerprint}, nil)
}

// overview reads the services anew: the tests change them behind the back of Wabby.
func (r *rig) overview() (o dnsOverview) {
	r.m.dnsGen.Add(1)
	r.t.Helper()
	r.call("GET", "/dns/records", nil, &o)
	return o
}

func (m *Manager) deleteForTest(ctx context.Context, id string) error {
	_, err := m.db.ExecContext(ctx, "DELETE FROM resources WHERE id = ?", id)
	return err
}

func (o dnsOverview) find(place, typ, name string) DNSRecord {
	for _, r := range o.Records {
		if r.Place == place && r.Type == typ && r.Name == name {
			return r
		}
	}
	return DNSRecord{}
}

func change(was DNSRecord, f func(*DNSRecord)) map[string]any {
	next := was
	f(&next)
	return map[string]any{"was": was, "record": next}
}

func TestUnifiRecords(t *testing.T) {
	r := newRig(t)
	r.login()
	f := newFakeUnifi(t)
	if o := r.overview(); o.Home.Connected || o.Internet.Connected || o.Records == nil {
		t.Fatalf("before: %+v", o)
	}
	r.fail(409, "POST", "/dns/records", DNSRecord{Place: placeHome, Type: "A", Name: "a.example.com", Value: "192.0.2.1", Enabled: true})

	// Looking sends no key.
	r.call("POST", "/dns/unifi/look", map[string]any{"address": f.URL}, nil)
	if len(f.keys) != 0 {
		t.Fatalf("a request went out before the certificate was trusted: %v", f.keys)
	}
	// An own certificate that nobody compared, and a wrong one, get no key either.
	for _, print := range []string{"", strings.Repeat("ab", 32)} {
		r.fail(409, "PUT", "/dns/unifi", map[string]any{"address": f.URL, "apiKey": unifiKey, "fingerprint": print})
	}
	if len(f.keys) != 0 {
		t.Fatalf("a key was sent to a server that is not trusted: %v", f.keys)
	}
	for i := range 7 {
		f.add(map[string]any{"type": "A_RECORD", "enabled": true, "domain": fmt.Sprintf("Host%d.example.com", i), "ipv4Address": "192.0.2.5", "ttlSeconds": 300.0, "keptByWabby": "yes"})
	}
	f.add(map[string]any{"type": "A_RECORD", "enabled": true, "domain": "own.example.com", "ipv4Address": "192.0.2.6", "ttlSeconds": 0.0, "metadata": map[string]any{"origin": "SYSTEM_DEFINED"}})
	f.add(map[string]any{"type": "NEW_THING", "enabled": true, "domain": "new.example.com"})
	r.connectUnifi(f)

	o := r.overview()
	if len(o.Records) != 9 || o.Home.Error != "" || o.Home.Version != "10.5.67" || o.Home.Site != "Home" {
		t.Fatalf("overview: %d %+v", len(o.Records), o.Home)
	}
	if o.find(placeHome, "A", "own.example.com").Locked == "" || o.find(placeHome, "NEW_THING", "new.example.com").Locked == "" {
		t.Error("records that UniFi manages, or of a new type, can be changed")
	}
	r.fail(409, "POST", "/dns/records/delete", map[string]any{"was": o.find(placeHome, "A", "own.example.com")})

	// Every type goes there and comes back the same.
	for _, rec := range []DNSRecord{
		{Type: "A", Name: "*.lab.example.com", Value: "192.0.2.7", TTL: 300},
		{Type: "AAAA", Name: "six.example.com", Value: "2001:db8::7", TTL: 0},
		{Type: "CNAME", Name: "www.example.com", Value: "example.com", TTL: 86400},
		{Type: "MX", Name: "example.com", Value: "mail.example.com", Priority: 0},
		{Type: "TXT", Name: "_dmarc.example.com", Value: "v=DMARC1; p=none, more"},
		{Type: "SRV", Name: "_sip._tcp.example.com", Value: "sip.example.com", Priority: 10, Weight: 5, Port: 5060},
		{Type: "FORWARD", Name: "office.example.net", Value: "192.0.2.53"},
	} {
		rec.Place, rec.Enabled = placeHome, true
		r.call("POST", "/dns/records", rec, nil)
		got := r.overview().find(placeHome, rec.Type, rec.Name)
		if got.ID == "" || func() bool { x := got; x.ID = ""; return x != rec }() {
			t.Errorf("sent %+v, read %+v", rec, got)
		}
		// Each can be changed.
		r.call("POST", "/dns/records/change", change(got, func(d *DNSRecord) { d.Enabled = false }), nil)
		if r.overview().find(placeHome, rec.Type, rec.Name).Enabled {
			t.Errorf("%s was not switched off", rec.Type)
		}
	}

	// A change keeps what Wabby does not know.
	was := r.overview().find(placeHome, "A", "host3.example.com")
	r.call("POST", "/dns/records/change", change(was, func(d *DNSRecord) { d.Value = "192.0.2.9" }), nil)
	if p := f.get(was.ID); p["ipv4Address"] != "192.0.2.9" || p["keptByWabby"] != "yes" {
		t.Errorf("after the change: %v", p)
	}
	// Somebody else was faster: the person saw an older record.
	r.fail(409, "POST", "/dns/records/change", change(was, func(d *DNSRecord) { d.Value = "192.0.2.10" }))
	r.fail(409, "POST", "/dns/records/delete", map[string]any{"was": was})
	if p := f.get(was.ID); p["ipv4Address"] != "192.0.2.9" {
		t.Errorf("an old page overwrote the record: %v", p)
	}
	was = r.overview().find(placeHome, "A", "host3.example.com")
	r.fail(422, "POST", "/dns/records/change", change(was, func(d *DNSRecord) { d.Type = "TXT" }))
	r.call("POST", "/dns/records/delete", map[string]any{"was": was}, nil)
	if f.get(was.ID) != nil {
		t.Error("the record is still there")
	}
	r.fail(409, "POST", "/dns/records/delete", map[string]any{"was": was})
	// An ID goes into the path of a request.
	was.ID = "../../../sites"
	r.fail(404, "POST", "/dns/records/delete", map[string]any{"was": was})

	var log struct {
		Items []struct{ Action, Detail string }
	}
	r.call("GET", "/audit?area=dns", nil, &log)
	all := mustJSON(log)
	if !contains(all, "dns.connect", "dns.create", "dns.update", "dns.delete", "before: 192.0.2.5") || strings.Contains(all, unifiKey) {
		t.Errorf("audit log: %s", all)
	}
}

func TestUnifiConnection(t *testing.T) {
	r := newRig(t)
	r.login()
	f := newFakeUnifi(t)
	r.connectUnifi(f)
	var print string
	{
		s := r.m.dnsSettings(t.Context())
		if print = s.Unifi.Fingerprint; strings.Contains(mustJSON(s), unifiKey) {
			t.Error("the key is stored in plain text")
		}
	}
	if code, raw, _ := r.do("GET", "/dns/records", nil); code != 200 || strings.Contains(string(raw), unifiKey) {
		t.Errorf("the answer holds the key: %s", raw)
	}
	// The stored key stays with its server.
	r.call("PUT", "/dns/unifi", map[string]any{"address": f.URL + "/", "fingerprint": print}, nil)
	other := newFakeUnifi(t)
	if msg := r.fail(422, "PUT", "/dns/unifi", map[string]any{"address": other.URL, "fingerprint": print}); !strings.Contains(msg, "apiKey") {
		t.Errorf("another server: %s", msg)
	}
	if len(other.keys) != 0 {
		t.Error("the stored key went to another server")
	}
	// A wrong key changes nothing.
	r.fail(422, "PUT", "/dns/unifi", map[string]any{"address": f.URL, "apiKey": "wrong", "fingerprint": print})
	if o := r.overview(); o.Home.Error != "" {
		t.Errorf("after a wrong key: %+v", o.Home)
	}
	// Another certificate at the same address: nothing is sent.
	s := r.m.dnsSettings(t.Context())
	s.Unifi.Fingerprint = strings.Repeat("cd", 32)
	r.m.saveSetting(t.Context(), r.m.db, dnsSettingsKey, s)
	before := len(f.keys)
	if o := r.overview(); o.Home.Code != "certificate" || !o.Home.Connected {
		t.Errorf("a changed certificate: %+v", o.Home)
	}
	if len(f.keys) != before {
		t.Error("the key went to a server with another certificate")
	}
	f.old = true
	if msg := r.fail(422, "PUT", "/dns/unifi", map[string]any{"address": f.URL, "apiKey": unifiKey, "fingerprint": print}); !strings.Contains(msg, "10.1") {
		t.Errorf("an old UniFi: %s", msg)
	}
	for _, bad := range []string{"", "http://192.0.2.1", "https://192.0.2.1/admin", "https://me:pw@192.0.2.1", "https://192.0.2.1?x=1", "https://"} {
		r.fail(422, "POST", "/dns/unifi/look", map[string]any{"address": bad})
	}
	r.call("DELETE", "/dns/unifi", nil, nil)
	if s := r.m.dnsSettings(t.Context()); s.Unifi.Key != "" || s.hasUnifi() {
		t.Error("the key is still stored")
	}
}

// A certificate that everybody trusts needs no comparing, and stays good when it is renewed. Somebody who enters
// another address of the same console hears of the name.
func TestUnifiWithAPublicCertificate(t *testing.T) {
	r := newRig(t)
	r.login()
	f := newFakeUnifi(t)
	testRoots = x509.NewCertPool()
	testRoots.AddCert(f.Certificate())
	defer func() { testRoots = nil }()
	look := func(address string) unifiCert {
		var seen struct{ Certificate unifiCert }
		r.call("POST", "/dns/unifi/look", map[string]any{"address": address}, &seen)
		return seen.Certificate
	}
	if c := look(f.URL); !c.Trusted || c.Name != "" {
		t.Errorf("at its own address: %+v", c)
	}
	if c := look(strings.Replace(f.URL, "127.0.0.1", "localhost", 1)); c.Trusted || c.Name != "example.com" {
		t.Errorf("at another address: %+v", c)
	}
	r.call("PUT", "/dns/unifi", map[string]any{"address": f.URL, "apiKey": unifiKey}, nil)
	if o := r.overview(); o.Home.Error != "" || o.Home.Pinned != "" {
		t.Errorf("connected: %+v", o.Home)
	}
}

func TestCloudflareRecords(t *testing.T) {
	r := newRig(t)
	r.login()
	f := newFakeCloudflare(t)
	r.m.cloudflareAPI = f.URL
	f.add(map[string]any{"type": "A", "name": "example.com", "content": "203.0.113.10", "ttl": 1, "proxied": true, "tags": []string{"keep"}, "data": nil, "meta": map[string]any{}})
	f.add(map[string]any{"type": "TXT", "name": "example.com", "content": `"v=spf1 " "-all"`, "ttl": 300})
	f.add(map[string]any{"type": "CAA", "name": "example.com", "content": `0 issue "letsencrypt.org"`, "ttl": 1, "data": map[string]any{"flags": 0, "tag": "issue", "value": "letsencrypt.org"}})
	f.add(map[string]any{"type": "CNAME", "name": "auto.example.com", "content": "x.example.net", "ttl": 1, "meta": map[string]any{"read_only": true}})

	if msg := r.fail(422, "PUT", "/dns/cloudflare", map[string]any{"token": "wrong"}); !strings.Contains(msg, "refused the token") {
		t.Error(msg)
	}
	r.fail(422, "PUT", "/dns/cloudflare", map[string]any{})
	// With the token of a DNS provider, as it is used for certificates.
	id := r.create("dns-providers", map[string]any{"name": "Cloudflare", "type": "cloudflare", "token": cfToken})
	r.call("PUT", "/dns/cloudflare", map[string]any{"providerId": id}, nil)
	o := r.overview()
	if len(o.Records) != 4 || o.Internet.Error != "" || len(o.Internet.Zones) != 1 {
		t.Fatalf("overview: %+v", o)
	}
	if x := o.find(placeInternet, "TXT", "example.com"); x.Value != "v=spf1 -all" || x.TTL != 300 {
		t.Errorf("TXT: %+v", x)
	}
	if o.find(placeInternet, "CAA", "example.com").Locked == "" || o.find(placeInternet, "CNAME", "auto.example.com").Locked == "" {
		t.Error("a record that Wabby cannot change is not locked")
	}

	for _, rec := range []DNSRecord{
		{Type: "CNAME", Name: "app.example.com", Value: "example.com", Proxied: true, Comment: "My app"},
		{Type: "MX", Name: "example.com", Value: "mail.example.net", Priority: 10, TTL: 3600},
		{Type: "SRV", Name: "_sip._tcp.example.com", Value: "sip.example.com", Priority: 1, Weight: 0, Port: 5060},
		{Type: "TXT", Name: "long.example.com", Value: strings.Repeat(`a"b\`, 200)},
		{Type: "TXT", Name: "umlaut.example.com", Value: "a" + strings.Repeat("ü", 400)},
	} {
		rec.Place, rec.Enabled = placeInternet, true
		r.call("POST", "/dns/records", rec, nil)
		got := r.overview().find(placeInternet, rec.Type, rec.Name)
		if x := got; func() bool { x.ID, x.Zone = "", ""; return x != rec }() {
			t.Errorf("sent %+v, read %+v", rec, got)
		}
	}
	// Only what changed is sent, so tags and other settings stay.
	was := r.overview().find(placeInternet, "A", "example.com")
	r.call("POST", "/dns/records/change", change(was, func(d *DNSRecord) { d.Value = "203.0.113.11" }), nil)
	if p := f.patches[len(f.patches)-1]; len(p) != 1 || p["content"] != "203.0.113.11" {
		t.Errorf("sent: %v", p)
	}
	r.fail(409, "POST", "/dns/records/change", change(was, func(d *DNSRecord) { d.Proxied = false }))
	was = r.overview().find(placeInternet, "A", "example.com")
	if msg := r.fail(422, "POST", "/dns/records/change", change(was, func(d *DNSRecord) { d.Name = "example.net" })); !strings.Contains(msg, "name:") {
		t.Error(msg)
	}
	new := DNSRecord{Place: placeInternet, Type: "A", Name: "a.example.net", Value: "203.0.113.10"}
	if msg := r.fail(422, "POST", "/dns/records", new); !strings.Contains(msg, "name:") {
		t.Errorf("a domain of somebody else: %s", msg)
	}
	new.Name, new.Value = "a.example.com", "203.0.113.99"
	if msg := r.fail(422, "POST", "/dns/records", new); !strings.Contains(msg, "not wanted here") || strings.Contains(msg, cfToken) {
		t.Errorf("the words of Cloudflare: %s", msg)
	}
	r.call("POST", "/dns/records/delete", map[string]any{"was": was}, nil)
	if r.overview().find(placeInternet, "A", "example.com").ID != "" {
		t.Error("the record is still there")
	}

	f.Lock()
	f.fail = 429
	f.Unlock()
	if o := r.overview(); !strings.Contains(o.Internet.Error, "few minutes") || !o.Internet.Connected {
		t.Errorf("too many requests: %+v", o.Internet)
	}
	f.Lock()
	f.fail = 0
	f.Unlock()
	if msg := r.fail(409, "DELETE", "/dns-providers/"+id, nil); !strings.Contains(msg, "DNS records") {
		t.Errorf("a provider in use: %s", msg)
	}
	if err := r.m.deleteForTest(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	if o := r.overview(); o.Internet.Code != "not_connected" {
		t.Errorf("the provider is gone: %+v", o.Internet)
	}
	// A token of its own is sealed.
	r.call("PUT", "/dns/cloudflare", map[string]any{"token": cfToken}, nil)
	if strings.Contains(mustJSON(r.m.dnsSettings(t.Context())), cfToken) {
		t.Error("the token is stored in plain text")
	}
}

// Only administrators change records or the connection. Others may look.
func TestDNSRecordsRoles(t *testing.T) {
	r := newRig(t)
	r.login()
	f := newFakeUnifi(t)
	r.connectUnifi(f)
	id := f.add(map[string]any{"type": "A_RECORD", "enabled": true, "domain": "a.example.com", "ipv4Address": "192.0.2.5", "ttlSeconds": 300.0})
	op := r.operator()
	was := op.overview().find(placeHome, "A", "a.example.com")
	if was.ID != id {
		t.Fatalf("an operator sees %+v", was)
	}
	site := op.create("sites", staticSite("Blog", "blog.example.com"))
	for _, c := range [][2]string{{"POST", "/dns/records"}, {"POST", "/dns/records/change"}, {"POST", "/dns/records/delete"}, {"POST", "/dns/unifi/look"}, {"GET", "/dns/unifi/sites"},
		{"PUT", "/dns/unifi"}, {"PUT", "/dns/cloudflare"}, {"DELETE", "/dns/unifi"}, {"PUT", "/dns/website/" + site}} {
		op.fail(403, c[0], c[1], map[string]any{"was": was})
	}
	if f.get(id) == nil {
		t.Error("the record is gone")
	}
}

// The records of a new website are made when it goes live, once, and never over others.
func TestRecordsOfANewWebsite(t *testing.T) {
	r := newRig(t)
	r.login()
	u, cf := newFakeUnifi(t), newFakeCloudflare(t)
	r.m.cloudflareAPI = cf.URL
	r.connectUnifi(u)
	r.call("PUT", "/dns/cloudflare", map[string]any{"token": cfToken}, nil)
	u.add(map[string]any{"type": "A_RECORD", "enabled": true, "domain": "old.example.com", "ipv4Address": "192.0.2.50", "ttlSeconds": 300.0})

	site := staticSite("Blog", "blog.example.com")
	site["domains"] = []string{"blog.example.com", "old.example.com"}
	id := r.create("sites", site)
	home := func(name string) DNSRecord {
		return DNSRecord{Place: placeHome, Type: "A", Name: name, Value: "192.0.2.5", TTL: 300, Enabled: true}
	}
	net := DNSRecord{Place: placeInternet, Type: "CNAME", Name: "blog.example.com", Value: "example.com", Proxied: true}
	r.fail(400, "PUT", "/dns/website/"+id, map[string]any{"records": []DNSRecord{home("other.example.com")}})
	r.fail(404, "PUT", "/dns/website/nothing", map[string]any{"records": []DNSRecord{}})
	r.call("PUT", "/dns/website/"+id, map[string]any{"records": []DNSRecord{home("blog.example.com"), home("old.example.com"), net}}, nil)
	if len(r.overview().Records) != 1 {
		t.Fatal("records were made before the website was published")
	}
	r.publish()
	waitFor(t, "the records", func() bool { return len(r.overview().Records) == 3 })
	o := r.overview()
	if x := o.find(placeHome, "A", "old.example.com"); x.Value != "192.0.2.50" {
		t.Errorf("a record that was there was changed: %+v", x)
	}
	if x := o.find(placeInternet, "CNAME", "blog.example.com"); !x.Proxied {
		t.Errorf("at Cloudflare: %+v", x)
	}
	if !contains(mustJSON(o.Names), `"blog.example.com"`, `"site"`) {
		t.Errorf("names: %+v", o.Names)
	}
	// Somebody deletes one: the next publishing does not bring it back.
	r.call("POST", "/dns/records/delete", map[string]any{"was": o.find(placeHome, "A", "blog.example.com")}, nil)
	r.create("sites", staticSite("Two", "two.example.com"))
	r.publish()
	if left := map[string]dnsPending{}; func() bool { r.m.loadSetting(t.Context(), r.m.db, dnsPendingKey, &left); return len(left) != 0 }() {
		t.Error("the records still wait")
	}
	if len(r.overview().Records) != 2 {
		t.Error("the deleted record came back")
	}

	// Records that are chosen after the website went live are made at once, and those of a website that is only in
	// the draft wait, also when an older configuration goes live.
	id = r.create("sites", staticSite("Late", "late.example.com"))
	r.call("PUT", "/dns/website/"+id, map[string]any{"records": []DNSRecord{home("late.example.com")}}, nil)
	old, _ := r.m.runningDump(t.Context())
	if got := r.m.takePendingRecords(t.Context(), old); len(got) != 0 {
		t.Errorf("taken too early: %v", got)
	}
	r.publish()
	waitFor(t, "the record of the late website", func() bool { return r.overview().find(placeHome, "A", "late.example.com").ID != "" })
	r.call("POST", "/dns/records/delete", map[string]any{"was": r.overview().find(placeHome, "A", "late.example.com")}, nil)
	r.call("PUT", "/dns/website/"+id, map[string]any{"records": []DNSRecord{home("late.example.com")}}, nil)
	waitFor(t, "the record of the live website", func() bool { return r.overview().find(placeHome, "A", "late.example.com").ID != "" })

	// A service that fails does not stop the publishing, and somebody hears of it.
	id = r.create("sites", staticSite("Three", "three.example.com"))
	r.call("PUT", "/dns/website/"+id, map[string]any{"records": []DNSRecord{home("three.example.com")}}, nil)
	r.call("DELETE", "/dns/unifi", nil, nil)
	r.publish()
	waitFor(t, "the notification", func() bool {
		_, raw, _ := r.do("GET", "/notifications", nil)
		return contains(string(raw), "were not created", "three.example.com at UniFi")
	})
}

func TestCleanRecord(t *testing.T) {
	long := strings.Repeat("a", 64) + ".example.com"
	for _, c := range []struct {
		r     DNSRecord
		field string // the field that is refused; empty: none
	}{
		{DNSRecord{Place: "home", Type: "A", Name: "App.Example.com.", Value: " 192.0.2.1 "}, ""},
		{DNSRecord{Place: "home", Type: "A", Name: "bücher.example", Value: "192.0.2.1"}, ""},
		{DNSRecord{Place: "home", Type: "A", Name: "app", Value: "192.0.2.1"}, "name"},
		{DNSRecord{Place: "home", Type: "A", Name: "a b.example.com", Value: "192.0.2.1"}, "name"},
		{DNSRecord{Place: "home", Type: "A", Name: "a/../b.example.com", Value: "192.0.2.1"}, "name"},
		{DNSRecord{Place: "home", Type: "A", Name: "192.0.2.1", Value: "192.0.2.1"}, "name"},
		{DNSRecord{Place: "home", Type: "A", Name: long, Value: "192.0.2.1"}, "name"},
		{DNSRecord{Place: "home", Type: "A", Name: "a.*.example.com", Value: "192.0.2.1"}, "name"},
		{DNSRecord{Place: "home", Type: "A", Name: "a.example.com", Value: "192.0.2.300"}, "value"},
		{DNSRecord{Place: "home", Type: "A", Name: "a.example.com", Value: "2001:db8::1"}, "value"},
		{DNSRecord{Place: "home", Type: "AAAA", Name: "a.example.com", Value: "fe80::1%eth0"}, "value"},
		{DNSRecord{Place: "home", Type: "AAAA", Name: "a.example.com", Value: "::ffff:192.0.2.1"}, "value"},
		{DNSRecord{Place: "home", Type: "CNAME", Name: "*.example.com", Value: "example.com"}, "name"},
		{DNSRecord{Place: "internet", Type: "CNAME", Name: "*.example.com", Value: "example.com"}, ""},
		{DNSRecord{Place: "internet", Type: "CNAME", Name: "a.example.com", Value: "A.example.com"}, "value"},
		{DNSRecord{Place: "internet", Type: "FORWARD", Name: "a.example.com", Value: "192.0.2.1"}, "type"},
		{DNSRecord{Place: "internet", Type: "CAA", Name: "a.example.com", Value: "x"}, "type"},
		{DNSRecord{Place: "elsewhere", Type: "A", Name: "a.example.com", Value: "192.0.2.1"}, "place"},
		{DNSRecord{Place: "internet", Type: "A", Name: "a.example.com", Value: "192.0.2.1", TTL: 5}, "ttl"},
		{DNSRecord{Place: "home", Type: "A", Name: "a.example.com", Value: "192.0.2.1", TTL: 90000}, "ttl"},
		{DNSRecord{Place: "internet", Type: "MX", Name: "example.com", Value: "mail.example.com", Priority: 70000}, "priority"},
		{DNSRecord{Place: "internet", Type: "SRV", Name: "sip.example.com", Value: "mail.example.com"}, "name"},
		{DNSRecord{Place: "internet", Type: "TXT", Name: "example.com", Value: "one\ntwo"}, "value"},
		{DNSRecord{Place: "internet", Type: "TXT", Name: "example.com", Value: ""}, "value"},
	} {
		f := cleanRecord(&c.r)
		if got := func() string {
			if len(f) == 0 {
				return ""
			}
			return f[0].Field
		}(); got != c.field {
			t.Errorf("%+v: refused at %q, want %q", c.r, got, c.field)
		}
	}
}

func TestTXTQuotes(t *testing.T) {
	for _, s := range []string{"plain", "v=DKIM1; k=rsa; p=" + strings.Repeat("A", 700), `say "hi"`, `back\slash`, `"half`, "a" + strings.Repeat("ü", 300), strings.Repeat("🙂", 200)} {
		q := quoteTXT(s)
		if got := unquoteTXT(q); got != s {
			t.Errorf("%q became %q", s, got)
		}
		for _, part := range strings.Split(strings.Trim(q, `"`), `" "`) {
			if text, _ := parseTXT(`"` + part + `"`); len(text) > 255 || !utf8.ValidString(text) {
				t.Errorf("a part has %d bytes, or a broken character", len(text))
			}
		}
	}
	for _, c := range [][2]string{{`"a\195\188b"`, "aüb"}, {`"one" "two"`, "onetwo"}, {`""`, ""}} {
		if got := unquoteTXT(c[0]); got != c[1] {
			t.Errorf("%s reads as %q", c[0], got)
		}
	}
	// What cannot be shown as a text stays as it is written, and goes back the same.
	for _, s := range []string{`"\255\000"`, `"\"quoted\""`, `"a\010b"`} {
		if got := quoteTXT(unquoteTXT(s)); got != s {
			t.Errorf("%s went back as %s", s, got)
		}
	}
}

// An open page or a script that asks again and again does not use up what the services allow.
func TestDNSAnswersAreShared(t *testing.T) {
	r := newRig(t)
	r.login()
	f := newFakeUnifi(t)
	r.connectUnifi(f)
	r.overview()
	asked := func() int { f.Lock(); defer f.Unlock(); return len(f.keys) }
	before := asked()
	for range 5 {
		r.call("GET", "/dns/records", nil, nil)
	}
	if n := asked() - before; n != 0 {
		t.Errorf("%d requests to UniFi for the same answer", n)
	}
	r.call("POST", "/dns/records", DNSRecord{Place: placeHome, Type: "A", Name: "a.example.com", Value: "192.0.2.1", Enabled: true}, nil)
	var o dnsOverview
	r.call("GET", "/dns/records", nil, &o)
	if len(o.Records) != 1 {
		t.Error("the page does not show the new record")
	}
}

// A change without an answer may have been made, so it is in the audit log.
func TestUnclearDNSChangeIsWrittenDown(t *testing.T) {
	r := newRig(t)
	r.login()
	f := newFakeCloudflare(t)
	r.m.cloudflareAPI = f.URL
	r.call("PUT", "/dns/cloudflare", map[string]any{"token": cfToken}, nil)
	f.Lock()
	f.failPost = 502
	f.Unlock()
	if msg := r.fail(503, "POST", "/dns/records", DNSRecord{Place: placeInternet, Type: "A", Name: "a.example.com", Value: "203.0.113.10"}); !strings.Contains(msg, "may have been made") {
		t.Error(msg)
	}
	_, raw, _ := r.do("GET", "/audit?area=dns", nil)
	if !contains(string(raw), "without a clear answer", "A a.example.com", `"failed"`) {
		t.Errorf("audit log: %s", raw)
	}
}

// A record that the service has already can be changed, also when Wabby would not make it like that.
func TestChangeKeepsWhatWasThere(t *testing.T) {
	was := DNSRecord{Place: placeInternet, ID: "x", Type: "MX", Name: "example.com", Value: ".", TTL: 30, Enabled: true}
	next := was
	next.Comment = "no mail"
	if f := cleanChange(was, &next); len(f) != 0 || next.Value != "." || next.TTL != 30 || next.Comment != "no mail" {
		t.Errorf("%+v, %v", next, f)
	}
	next.Value = ".."
	if f := cleanChange(was, &next); len(f) != 1 || f[0].Field != "value" {
		t.Errorf("a new wrong value: %v", f)
	}
}

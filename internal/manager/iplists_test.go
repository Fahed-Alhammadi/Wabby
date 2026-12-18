package manager

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type listView struct {
	ID        string
	Name      string
	Entries   int
	SyncError string
	Pending   *IPListPending
	UsedBy    []string
}

func (r *rig) waitEngineList(id string, entries int) {
	r.t.Helper()
	waitFor(r.t, "list "+id+" in the engine", func() bool {
		r.m.kick()
		ls, err := r.m.engine.IPLists(context.Background())
		if err != nil {
			return false
		}
		for _, l := range ls {
			if l.ID == id && l.Entries == entries {
				return true
			}
		}
		return false
	})
}

func TestIPListTypedInAndUsedByARule(t *testing.T) {
	r := newRig(t)
	r.login()
	r.create("sites", staticSite("Guarded", "guarded.test"))
	r.publish()

	r.fail(422, "POST", "/ip-lists", map[string]any{"name": "Bad", "source": "manual", "entries": "nothing here\nat all"})
	var res struct {
		List listView
		Note string
	}
	r.call("POST", "/ip-lists", map[string]any{"name": "Office", "source": "manual",
		"entries": "# our office\n127.0.0.1\n198.51.100.0/24 printers\n0.0.0.0/0\nbad line\n"}, &res)
	if res.List.Entries != 2 || !contains(res.Note, "wider than", "not an address") {
		t.Fatalf("created: %+v note %q", res.List, res.Note)
	}
	r.fail(422, "POST", "/ip-lists", map[string]any{"name": "office", "source": "manual", "entries": "10.0.0.1"})
	id := res.List.ID
	r.waitEngineList(id, 2)

	var entries struct{ Entries []string }
	r.call("GET", "/ip-lists/"+id+"/entries", nil, &entries)
	if strings.Join(entries.Entries, ",") != "127.0.0.1,198.51.100.0/24" {
		t.Fatalf("entries: %v", entries.Entries)
	}
	var found struct{ Lists []map[string]string }
	r.call("GET", "/ip-lists/lookup?ip=198.51.100.9", nil, &found)
	if len(found.Lists) != 1 || found.Lists[0]["name"] != "Office" {
		t.Fatalf("lookup: %+v", found)
	}

	r.fail(422, "POST", "/ip-rules", map[string]any{"data": map[string]any{"listId": "nope", "action": "deny"}})
	ruleID := r.create("ip-rules", map[string]any{"listId": id, "action": "deny", "drop": true, "siteId": ""})
	waitFor(t, "the list rule to drop the connection", func() bool {
		c, err := net.DialTimeout("tcp", r.eng.Addr("http"), 2*time.Second)
		if err != nil {
			return false
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(2 * time.Second))
		c.Write([]byte("GET / HTTP/1.1\r\nHost: guarded.test\r\n\r\n"))
		n, _ := c.Read(make([]byte, 16))
		return n == 0
	})
	// A list in use cannot be deleted.
	if msg := r.fail(409, "DELETE", "/ip-lists/"+id, nil); !strings.Contains(msg, "IP rules") {
		t.Fatalf("delete in use: %s", msg)
	}
	var lists []listView
	r.call("GET", "/ip-lists", nil, &lists)
	if len(lists) != 1 || len(lists[0].UsedBy) != 1 {
		t.Fatalf("list view: %+v", lists)
	}
	r.call("DELETE", "/ip-rules/"+ruleID, nil, nil)
	// Typed lists change at once.
	r.call("PUT", "/ip-lists/"+id, map[string]any{"name": "Office", "source": "manual", "entries": "10.9.9.9"}, nil)
	r.waitEngineList(id, 1)
	r.call("DELETE", "/ip-lists/"+id, nil, nil)
	waitFor(t, "the list to leave the engine", func() bool {
		r.m.kick()
		ls, _ := r.m.engine.IPLists(context.Background())
		return len(ls) == 0
	})
}

// listServer serves a list over HTTPS that the test can change.
type listServer struct {
	*httptest.Server
	mu   sync.Mutex
	body string
	code int
}

func newListServer(t *testing.T, body string) *listServer {
	s := &listServer{body: body, code: 200}
	s.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if !strings.HasPrefix(req.Header.Get("User-Agent"), "Wabby/") {
			http.Error(w, "who are you", 403)
			return
		}
		w.WriteHeader(s.code)
		w.Write([]byte(s.body))
	}))
	t.Cleanup(s.Close)
	testListClient = s.Client
	t.Cleanup(func() { testListClient = nil })
	return s
}

func (s *listServer) set(code int, body string) {
	s.mu.Lock()
	s.code, s.body = code, body
	s.mu.Unlock()
}

func TestIPListDownloadedWithReview(t *testing.T) {
	r := newRig(t)
	r.login()
	srv := newListServer(t, "203.0.113.0/24\n198.51.100.1\n")

	r.fail(422, "POST", "/ip-lists", map[string]any{"name": "Plain", "source": "url", "urls": []string{"http://example.com/list.txt"}, "intervalHours": 24})
	var res struct {
		List      listView
		SyncError string
	}
	r.call("POST", "/ip-lists", map[string]any{"name": "Feed", "source": "url", "urls": []string{srv.URL + "/feed.txt"}, "intervalHours": 6, "autoApply": false}, &res)
	if res.List.Entries != 2 || res.SyncError != "" {
		t.Fatalf("first download is used at once: %+v %q", res.List, res.SyncError)
	}
	id := res.List.ID

	// Without automatic updates a change waits for review.
	srv.set(200, "203.0.113.0/24\n198.51.100.1\n192.0.2.7\n")
	var v listView
	v = listView{}
	r.call("POST", "/ip-lists/"+id+"/sync", nil, &v)
	if v.Entries != 2 || v.Pending == nil || v.Pending.Added != 1 || v.Pending.Removed != 0 {
		t.Fatalf("pending: %+v %+v", v, v.Pending)
	}
	var pend struct{ Entries []string }
	r.call("GET", "/ip-lists/"+id+"/entries?pending=1", nil, &pend)
	if len(pend.Entries) != 3 {
		t.Fatalf("pending entries: %v", pend.Entries)
	}
	v = listView{}
	r.call("POST", "/ip-lists/"+id+"/pending", nil, &v)
	if v.Entries != 3 || v.Pending != nil {
		t.Fatalf("applied: %+v", v)
	}
	r.waitEngineList(id, 3)

	// A failed download keeps the last good list and says why.
	srv.set(500, "oops")
	r.fail(502, "POST", "/ip-lists/"+id+"/sync", nil)
	v = listView{}
	r.call("GET", "/ip-lists/"+id, nil, &v)
	if v.Entries != 3 || !strings.Contains(v.SyncError, "500") {
		t.Fatalf("after a failure: %+v", v)
	}
	srv.set(200, "<html><body>Maintenance</body></html>\n<p>back soon</p>\n"+strings.Repeat("<br>\n", 20))
	r.fail(502, "POST", "/ip-lists/"+id+"/sync", nil)
	v = listView{}
	r.call("GET", "/ip-lists/"+id, nil, &v)
	if v.Entries != 3 || !strings.Contains(v.SyncError, "not used") {
		t.Fatalf("after a broken page: %+v", v)
	}

	// With automatic updates a change goes live, unless the list would shrink to less than half.
	r.call("PUT", "/ip-lists/"+id, map[string]any{"name": "Feed", "source": "url", "urls": []string{srv.URL + "/feed.txt"}, "intervalHours": 6, "autoApply": true}, nil)
	big := ""
	for i := 0; i < 20; i++ {
		big += fmt.Sprintf("10.0.0.%d\n", i+1)
	}
	srv.set(200, big)
	v = listView{}
	r.call("POST", "/ip-lists/"+id+"/sync", nil, &v)
	if v.Entries != 20 || v.Pending != nil || v.SyncError != "" {
		t.Fatalf("automatic: %+v", v)
	}
	srv.set(200, "10.0.0.1\n")
	v = listView{}
	r.call("POST", "/ip-lists/"+id+"/sync", nil, &v)
	if v.Entries != 20 || v.Pending == nil || !strings.Contains(v.Pending.Note, "shrink") {
		t.Fatalf("shrinking list must wait: %+v %+v", v, v.Pending)
	}
	r.call("DELETE", "/ip-lists/"+id+"/pending", nil, nil)
	v = listView{}
	r.call("GET", "/ip-lists/"+id, nil, &v)
	if v.Pending != nil || v.Entries != 20 {
		t.Fatalf("discarded: %+v", v)
	}
}

// Lists are fetched from the internet only: no address on this host or the local network.
func TestIPListRefusesLocalAddresses(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("10.0.0.1\n")) }))
	defer srv.Close()
	m := &Manager{}
	for _, u := range []string{srv.URL, "https://localhost:1/x", "https://10.1.2.3/x", "https://169.254.169.254/latest", "https://[::1]:1/x", "https://100.64.0.1/x"} {
		_, err := m.fetchList(context.Background(), &IPListRes{URLs: []string{u}})
		if err == nil || !strings.Contains(err.Error(), "not an address on the internet") {
			t.Errorf("%s: %v", u, err)
		}
	}
	if githubRaw("https://github.com/borestad/blocklist-abuseipdb/blob/main/abuseipdb-s100-1d.ipv4") !=
		"https://raw.githubusercontent.com/borestad/blocklist-abuseipdb/main/abuseipdb-s100-1d.ipv4" {
		t.Error("GitHub page address")
	}
}

func TestCustomRulesThroughTheConsole(t *testing.T) {
	r := newRig(t)
	r.login()
	var lres struct{ List listView }
	r.call("POST", "/ip-lists", map[string]any{"name": "Partners", "source": "manual", "entries": "203.0.113.0/24"}, &lres)

	cond := func(field, op, value string) map[string]any {
		return map[string]any{"field": field, "op": op, "value": value}
	}
	rule := func(name, action string, conds ...map[string]any) map[string]any {
		return map[string]any{"name": name, "enabled": true, "action": action, "groups": []map[string]any{{"conditions": conds}}}
	}
	var prof Resource
	r.call("GET", "/profiles/balanced", nil, &prof)
	var pdata map[string]any
	jsonInto(t, prof.Data, &pdata)
	pdata["customRules"] = []map[string]any{rule("Broken", "block", cond("path", "regex", "("))}
	if msg := r.fail(422, "PUT", "/profiles/balanced", map[string]any{"data": pdata}); !strings.Contains(msg, "customRules[0].groups[0].conditions[0].value") {
		t.Fatalf("broken regex: %s", msg)
	}
	pdata["customRules"] = []map[string]any{rule("Missing list", "block", map[string]any{"field": "ip", "op": "inList", "listId": "nope"})}
	if msg := r.fail(422, "PUT", "/profiles/balanced", map[string]any{"data": pdata}); !strings.Contains(msg, "does not exist") {
		t.Fatalf("missing list: %s", msg)
	}
	pdata["customRules"] = []map[string]any{
		rule("No admin panel", "block", cond("path", "contains", "/admin-panel")),
		rule("Partners only on /partner", "block", cond("path", "startsWith", "/partner"), map[string]any{"field": "ip", "op": "notInList", "listId": lres.List.ID}),
	}
	r.call("PUT", "/profiles/balanced", map[string]any{"data": pdata}, nil)
	site := staticSite("Shop", "shop.test")
	site["profileId"] = "balanced"
	site["customRules"] = []map[string]any{rule("Old page", "redirect", cond("path", "equals", "/old"))}
	site["customRules"].([]map[string]any)[0]["redirectTo"] = "/new"
	r.create("sites", site)
	r.publish()

	if resp, _ := r.edge("GET", "http://shop.test/admin-panel/", "User-Agent", "Mozilla/5.0"); resp.StatusCode != 403 {
		t.Fatalf("block: %d", resp.StatusCode)
	}
	if resp, _ := r.edge("GET", "http://shop.test/partner/x", "User-Agent", "Mozilla/5.0"); resp.StatusCode != 403 {
		t.Fatalf("not a partner: %d", resp.StatusCode)
	}
	if resp, _ := r.edge("GET", "http://shop.test/old", "User-Agent", "Mozilla/5.0"); resp.StatusCode != 302 || resp.Header.Get("Location") != "/new" {
		t.Fatalf("redirect: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	var hits map[string]int64
	r.call("GET", "/custom-rules/hits", nil, &hits)
	n := int64(0)
	for k, v := range hits {
		if strings.HasPrefix(k, "profile:balanced:") {
			n += v
		}
	}
	if n != 2 {
		t.Errorf("hits: %v", hits)
	}
	// The list cannot go while a rule uses it, also once it is only in the published version.
	if msg := r.fail(409, "DELETE", "/ip-lists/"+lres.List.ID, nil); !strings.Contains(msg, "Balanced") {
		t.Fatalf("delete: %s", msg)
	}

	// Try a rule on a described request.
	var test struct {
		Matches  []ruleTestMatch
		Decision string
	}
	r.call("POST", "/custom-rules/test", map[string]any{"rules": pdata["customRules"], "method": "GET", "url": "/partner/a?x=1", "ip": "203.0.113.5"}, &test)
	if len(test.Matches) != 0 {
		t.Fatalf("partner must pass: %+v", test)
	}
	r.call("POST", "/custom-rules/test", map[string]any{"rules": pdata["customRules"], "url": "https://shop.test/partner/a", "ip": "198.51.100.5"}, &test)
	if len(test.Matches) != 1 || test.Decision == "" || test.Matches[0].Name != "Partners only on /partner" {
		t.Fatalf("not a partner: %+v", test)
	}
}

func TestCDNGroupFromAList(t *testing.T) {
	r := newRig(t)
	r.login()
	var lres struct{ List listView }
	r.call("POST", "/ip-lists", map[string]any{"name": "Cloudflare", "source": "manual", "entries": "127.0.0.0/8"}, &lres)
	r.fail(422, "PUT", "/settings/engine", map[string]any{"proxies": []map[string]any{{"name": "CF", "lists": []string{"nope"}, "header": "CF-Connecting-IP"}}})
	r.call("PUT", "/settings/engine", map[string]any{"proxies": []map[string]any{{"name": "Cloudflare", "lists": []string{lres.List.ID}, "header": "CF-Connecting-IP"}}}, nil)
	r.create("sites", staticSite("Shop", "shop.test"))
	r.publish()
	r.waitEngineList(lres.List.ID, 1)
	r.create("ip-rules", map[string]any{"cidr": "198.51.100.9", "action": "deny"})
	waitFor(t, "the visitor behind the CDN to be blocked", func() bool {
		resp, _ := r.edge("GET", "http://shop.test/", "CF-Connecting-IP", "198.51.100.9")
		return resp.StatusCode == 403
	})
	if resp, _ := r.edge("GET", "http://shop.test/", "CF-Connecting-IP", "198.51.100.10"); resp.StatusCode != 200 {
		t.Fatalf("other visitor: %d", resp.StatusCode)
	}
	if msg := r.fail(409, "DELETE", "/ip-lists/"+lres.List.ID, nil); !strings.Contains(msg, "CDN Cloudflare") {
		t.Fatalf("delete: %s", msg)
	}
}

func jsonInto(t *testing.T, raw []byte, v any) {
	t.Helper()
	if err := json.Unmarshal(raw, v); err != nil {
		t.Fatal(err)
	}
}

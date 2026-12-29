package manager

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The console behind its own engine, with a blocking security profile on that website: saving
// through it must work, while the same profile still stops an attack on another app.
func TestConsoleBehindItself(t *testing.T) {
	r := newRig(t)
	r.login()
	var profiles []struct {
		ID, Name string
		Data     struct {
			WAF struct{ Mode string }
		}
	}
	r.call("GET", "/profiles", nil, &profiles)
	prof := ""
	for _, p := range profiles {
		if p.Data.WAF.Mode == "block" {
			prof = p.ID
		}
	}
	if prof == "" {
		t.Fatalf("no blocking profile among %+v", profiles)
	}
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "app") }))
	defer app.Close()

	withProfile := func(m map[string]any) map[string]any { m["profileId"] = prof; return m }
	self := r.create("pools", poolFor("console", r.base))
	other := r.create("pools", poolFor("app", app.URL))
	r.create("sites", withProfile(proxySite("Console", "console.test", self)))
	r.create("sites", withProfile(proxySite("App", "app.test", other)))
	var rev struct{ Warnings []string }
	r.call("POST", "/config/publish", map[string]string{"comment": "test"}, &rev)
	if len(rev.Warnings) != 1 || !strings.Contains(rev.Warnings[0], "Console") || !strings.Contains(rev.Warnings[0], "firewall") {
		t.Errorf("publish warnings: %q", rev.Warnings)
	}

	var tok struct{ Token string }
	r.call("POST", "/tokens", map[string]any{"name": "through", "role": "admin"}, &tok)
	// through sends an API request to the engine's public port, as a browser on the proxied name would.
	through := func(host, method, path, body string) (int, string) {
		t.Helper()
		tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "tcp", r.eng.Addr("http"))
		}}
		defer tr.CloseIdleConnections()
		req, _ := http.NewRequest(method, "http://"+host+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+tok.Token)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh) AppleWebKit/605.1.15 Safari/605.1.15")
		req.Header.Set("Accept", "*/*")
		resp, err := (&http.Client{Transport: tr}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(raw)
	}

	// What the firewall refused on a real server: a pool (an address in the body), a website (a
	// folder path), a change (PUT) and a delete.
	code, raw := through("console.test", "POST", "/api/v1/pools", string(mustJSON(map[string]any{"data": poolFor("second", "http://192.0.2.10:8080/../../etc/passwd")})))
	if code/100 != 2 {
		t.Fatalf("creating a pool through the proxy: %d %s", code, raw)
	}
	var made struct {
		ID      string
		Version int
		Data    map[string]any
	}
	json.Unmarshal([]byte(raw), &made)
	site := staticSite("Files", "files.test")
	site["routes"].([]map[string]any)[0]["action"].(map[string]any)["static"].(map[string]any)["root"] = "/mounts/etc/passwd; cat /etc/shadow"
	if code, raw := through("console.test", "POST", "/api/v1/sites", string(mustJSON(map[string]any{"data": site}))); code == 403 {
		t.Errorf("creating a website through the proxy was refused by the firewall: %s", raw)
	}
	if code, raw := through("console.test", "PUT", "/api/v1/pools/"+made.ID, string(mustJSON(map[string]any{"version": made.Version, "data": made.Data}))); code/100 != 2 {
		t.Errorf("changing a pool through the proxy: %d %s", code, raw)
	}
	if code, raw := through("console.test", "DELETE", "/api/v1/pools/"+made.ID, ""); code/100 != 2 {
		t.Errorf("deleting a pool through the proxy: %d %s", code, raw)
	}

	// The same profile still protects the other app.
	if code, _ := through("app.test", "POST", "/login", `{"q":"1' OR '1'='1' UNION SELECT username, password FROM users--"}`); code != 403 {
		t.Errorf("the firewall let an attack through to the other app: %d", code)
	}
	if code, _ := through("app.test", "GET", "/", ""); code != 200 {
		t.Errorf("the other app: %d", code)
	}
}

func TestIsThisMachine(t *testing.T) {
	for host, want := range map[string]bool{"127.0.0.1": true, "localhost": true, "::1": true, "0.0.0.0": true, "::": true, "::ffff:0.0.0.0": true, "192.0.2.10": false, "example.invalid": false, "": false} {
		if got, _ := isThisMachine(host); got != want {
			t.Errorf("isThisMachine(%q) = %v, want %v", host, got, want)
		}
	}
}

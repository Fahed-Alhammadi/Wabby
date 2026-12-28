package manager

import (
	"strings"
	"testing"
)

// The header a CDN gives the visitor's address in is a setting of the engine and reaches the
// published configuration.
func TestVisitorAddressHeaderSetting(t *testing.T) {
	r := newRig(t)
	r.login()
	var e struct {
		Settings struct{ ClientIPHeader string }
	}
	r.call("PUT", "/settings/engine", map[string]any{"trustedProxies": []string{"173.245.48.0/20"}, "clientIPHeader": " CF-Connecting-IP "}, nil)
	r.call("GET", "/settings/engine", nil, &e)
	if e.Settings.ClientIPHeader != "CF-Connecting-IP" {
		t.Fatalf("stored header: %q", e.Settings.ClientIPHeader)
	}
	d, err := r.m.loadDraft(t.Context(), r.m.db)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := r.m.compile(d, "test")
	if err != nil {
		t.Fatal(err)
	}
	if snap.Global.ClientIPHeader != "CF-Connecting-IP" {
		t.Errorf("header in the configuration for the engine: %q", snap.Global.ClientIPHeader)
	}
	// X-Forwarded-For is the default and is stored as "not set".
	r.call("PUT", "/settings/engine", map[string]any{"clientIPHeader": "x-forwarded-for"}, nil)
	r.call("GET", "/settings/engine", nil, &e)
	if e.Settings.ClientIPHeader != "" {
		t.Errorf("X-Forwarded-For was stored as %q", e.Settings.ClientIPHeader)
	}
	if msg := r.fail(422, "PUT", "/settings/engine", map[string]any{"clientIPHeader": "Not A Header"}); !strings.Contains(msg, "clientIPHeader") {
		t.Errorf("a broken name: %s", msg)
	}
}

// Each CDN in front of Wabby can have a header of its own. The list is cleaned, checked and
// reaches the published configuration; settings from before it still work without it.
func TestCDNHeadersSetting(t *testing.T) {
	r := newRig(t)
	r.login()
	var e struct {
		Settings struct {
			Proxies []struct {
				Name   string
				Ranges []string
				Header string
			}
		}
	}
	r.call("GET", "/settings/engine", nil, &e)
	if e.Settings.Proxies == nil || len(e.Settings.Proxies) != 0 {
		t.Fatalf("a new install should have an empty list, got %+v", e.Settings.Proxies)
	}
	r.call("PUT", "/settings/engine", map[string]any{"proxies": []map[string]any{
		{"name": " Cloudflare ", "ranges": []string{" 173.245.48.0/20 ", ""}, "header": " CF-Connecting-IP "},
		{"name": "LightCDN", "ranges": []string{"198.51.100.7"}, "header": "x-forwarded-for"},
	}}, nil)
	r.call("GET", "/settings/engine", nil, &e)
	p := e.Settings.Proxies
	if len(p) != 2 || p[0].Name != "Cloudflare" || len(p[0].Ranges) != 1 || p[0].Ranges[0] != "173.245.48.0/20" || p[0].Header != "CF-Connecting-IP" || p[1].Header != "" {
		t.Fatalf("stored list: %+v", p)
	}
	d, err := r.m.loadDraft(t.Context(), r.m.db)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := r.m.compile(d, "test")
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Global.Proxies) != 2 || snap.Global.Proxies[0].Header != "CF-Connecting-IP" {
		t.Errorf("CDNs in the configuration for the engine: %+v", snap.Global.Proxies)
	}
	for _, bad := range []map[string]any{
		{"name": "No ranges", "ranges": []string{}, "header": "CF-Connecting-IP"},
		{"ranges": []string{"not a range"}},
		{"ranges": []string{"10.0.0.0/8"}, "header": "Not A Header"},
	} {
		if msg := r.fail(422, "PUT", "/settings/engine", map[string]any{"proxies": []map[string]any{bad}}); !strings.Contains(msg, "proxies.0") {
			t.Errorf("%v: %s", bad, msg)
		}
	}
}

// The space for uploads to PHP websites reaches the engine. The default is stored as "not set", so an
// update shows no change that nobody made.
func TestPHPUploadSpaceSetting(t *testing.T) {
	r := newRig(t)
	r.login()
	r.publish()
	var e struct {
		Settings struct{ PHPUploadSpaceMB int }
	}
	for _, c := range []struct{ put, stored int }{{0, 0}, {2048, 2048}, {4096, 0}} {
		if c.put != 0 {
			r.call("PUT", "/settings/engine", map[string]any{"phpUploadSpaceMB": c.put}, nil)
		}
		r.call("PUT", "/settings/engine", map[string]any{"http3": false}, nil) // leaves it alone
		r.call("GET", "/settings/engine", nil, &e)
		d, err := r.m.loadDraft(t.Context(), r.m.db)
		if err != nil {
			t.Fatal(err)
		}
		snap, err := r.m.compile(d, "test")
		if err != nil {
			t.Fatal(err)
		}
		want := c.put
		if want == 0 {
			want = 4096
		}
		if e.Settings.PHPUploadSpaceMB != want || d.Engine.PHPUploadSpaceMB != c.stored || snap.Global.PHPUploadSpaceBytes != int64(c.stored)<<20 {
			t.Errorf("%+v: shown %d, stored %d, for the engine %d", c, e.Settings.PHPUploadSpaceMB, d.Engine.PHPUploadSpaceMB, snap.Global.PHPUploadSpaceBytes)
		}
		if strings.Contains(mustJSON(d.Engine), "phpUploadSpaceMB") != (c.stored != 0) {
			t.Errorf("%+v: stored as %s", c, mustJSON(d.Engine))
		}
	}
	for _, bad := range []int{0, 1023, 1<<20 + 1} {
		if msg := r.fail(422, "PUT", "/settings/engine", map[string]any{"phpUploadSpaceMB": bad}); !strings.Contains(msg, "phpUploadSpaceMB") {
			t.Errorf("%d: %s", bad, msg)
		}
	}
}

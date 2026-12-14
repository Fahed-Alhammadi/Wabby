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

package manager

import (
	"bytes"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/maxmind/mmdbwriter"
	"github.com/maxmind/mmdbwriter/mmdbtype"
)

// countryDB makes a small country database of the given type.
func countryDB(t *testing.T, kind string) []byte {
	t.Helper()
	tree, err := mmdbwriter.New(mmdbwriter.Options{DatabaseType: kind, RecordSize: 24, IncludeReservedNetworks: true})
	if err != nil {
		t.Fatal(err)
	}
	_, network, _ := net.ParseCIDR("127.0.0.0/8")
	tree.Insert(network, mmdbtype.Map{"country": mmdbtype.Map{"iso_code": mmdbtype.String("ZZ")}})
	var buf bytes.Buffer
	if _, err := tree.WriteTo(&buf); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// The image comes with a country database. It is in use until the administrator uploads
// another, the upload outlives the control folder, and removing it brings the built-in one back.
func TestBuiltinCountryDatabase(t *testing.T) {
	builtin := filepath.Join(t.TempDir(), "country.mmdb")
	if err := os.WriteFile(builtin, countryDB(t, "DBIP-Country-Lite"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := newRig(t, func(o *Options) { o.BuiltinGeoIP = builtin })
	r.login()
	info := func() (source, kind string) {
		var g struct{ Source, Type string }
		r.call("GET", "/settings/geoip", nil, &g)
		return g.Source, g.Type
	}
	if s, k := info(); s != "builtin" || k != "DBIP-Country-Lite" {
		t.Fatalf("at first start: source %q type %q, want the built-in database", s, k)
	}
	// With a database in place, country lookup can be switched on without an upload.
	r.call("PUT", "/settings/engine", map[string]any{"geoip": true}, nil)
	// The built-in database cannot be removed.
	r.fail(409, "DELETE", "/settings/geoip", nil)

	r.call("PUT", "/settings/geoip", countryDB(t, "GeoLite2-Country"), nil)
	if s, k := info(); s != "uploaded" || k != "GeoLite2-Country" {
		t.Errorf("after an upload: source %q type %q", s, k)
	}
	// The control folder is not a volume: after the container is created again it is empty.
	os.Remove(r.m.geoipPath())
	r.m.installGeoIP()
	if s, k := info(); s != "uploaded" || k != "GeoLite2-Country" {
		t.Errorf("after a new container: source %q type %q, want the uploaded database back", s, k)
	}
	// Removing the upload works while lookup is on, because the built-in one takes over.
	r.call("DELETE", "/settings/geoip", nil, nil)
	if s, k := info(); s != "builtin" || k != "DBIP-Country-Lite" {
		t.Errorf("after removing the upload: source %q type %q", s, k)
	}
}

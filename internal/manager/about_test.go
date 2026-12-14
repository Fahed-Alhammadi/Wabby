package manager

import (
	"strings"
	"testing"

	"github.com/fahed-alhammadi/wabby/internal/version"
)

// About shows the version without a build number, and the license, the notices and the
// changelog are read from the program itself.
func TestAboutTexts(t *testing.T) {
	r := newRig(t)
	r.login()
	var a map[string]any
	r.call("GET", "/system/about", nil, &a)
	if a["version"] != version.Version || a["copyright"] != "© 2026 Fahed Alhammadi" || a["developer"] != "Fahed Alhammadi" || a["source"] == "" {
		t.Errorf("about: %v", a)
	}
	for name, want := range map[string]string{"license": "MIT License", "third-party": "DB-IP", "changelog": "## " + version.Version + " ("} {
		var out struct{ Text string }
		r.call("GET", "/system/about/"+name, nil, &out)
		if !strings.Contains(out.Text, want) {
			t.Errorf("%s does not contain %q", name, want)
		}
	}
	r.fail(404, "GET", "/system/about/passwords", nil)
}

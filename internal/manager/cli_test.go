package manager

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestCommandLineTool builds wabby-cli and runs it against a real console, so the tool and the
// API cannot drift apart unnoticed.
func TestCommandLineTool(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a program")
	}
	bin := filepath.Join(t.TempDir(), "wabby-cli")
	if out, err := exec.Command("go", "build", "-o", bin, "../../cmd/wabby-cli").CombinedOutput(); err != nil {
		t.Fatalf("building wabby-cli: %v\n%s", err, out)
	}
	r := newRig(t)
	r.login()
	var tok struct{ Token string }
	r.call("POST", "/tokens", map[string]any{"name": "cli", "role": "operator"}, &tok)
	if tok.Token == "" {
		t.Fatal("no token")
	}
	// cli runs the tool and returns what it printed and whether it ended with an error.
	cli := func(env []string, args ...string) (string, bool) {
		t.Helper()
		cmd := exec.Command(bin, args...)
		cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir()}, env...)
		var out bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &out
		err := cmd.Run()
		return out.String(), err != nil
	}
	conn := []string{"WABBY_URL=" + r.base, "WABBY_TOKEN=" + tok.Token}
	ok := func(want string, args ...string) string {
		t.Helper()
		out, failed := cli(conn, args...)
		if failed || !strings.Contains(out, want) {
			t.Fatalf("wabby-cli %s: failed=%v, want %q in:\n%s", strings.Join(args, " "), failed, want, out)
		}
		return out
	}
	bad := func(env []string, want string, args ...string) {
		t.Helper()
		out, failed := cli(env, args...)
		if !failed || !strings.Contains(out, want) {
			t.Errorf("wabby-cli %s: failed=%v, want %q in:\n%s", strings.Join(args, " "), failed, want, out)
		}
		if strings.Contains(out, tok.Token) {
			t.Errorf("wabby-cli %s printed the token", strings.Join(args, " "))
		}
	}

	ok("wabby-cli ", "version")
	ok("Usage:", "help")
	bad(nil, "WABBY_URL and WABBY_TOKEN", "status")
	bad([]string{"WABBY_URL=ftp://x", "WABBY_TOKEN=x"}, "must start with http", "status")
	bad([]string{"WABBY_URL=" + r.base, "WABBY_TOKEN=wrong"}, "wabby-cli:", "status")
	bad([]string{"WABBY_URL=http://127.0.0.1:1", "WABBY_TOKEN=x"}, "cannot be reached", "status")
	bad(conn, "unknown command", "frobnicate")
	bad(conn, "usage:", "rollback")

	ok("no unpublished changes", "status")
	r.create("sites", staticSite("One", "one.test"))
	ok("unpublished change", "status")
	ok("The draft is valid.", "validate")
	ok("Published as", "publish", "first", "from", "the", "tool")
	if out := ok("first from the tool", "revisions"); !strings.Contains(out, "active") {
		t.Errorf("revisions shows no active one:\n%s", out)
	}
	if resp, _ := r.edge("GET", "http://one.test/"); resp.StatusCode != 200 {
		t.Errorf("the published site: %d", resp.StatusCode)
	}

	// Export, change nothing, apply and publish: the same site is still served.
	file := filepath.Join(t.TempDir(), "config.json")
	ok("secrets are not included", "config", "export", file)
	if raw, _ := os.ReadFile(file); !strings.Contains(string(raw), "one.test") {
		t.Fatalf("the export does not hold the site")
	}
	if out := ok("one.test", "config", "export"); !strings.HasPrefix(strings.TrimSpace(out), "{") {
		t.Errorf("export to the screen is not JSON")
	}
	r.create("sites", staticSite("Two", "two.test"))
	ok("Published as", "publish", "second")
	ok("Nothing is live yet", "config", "apply", file)
	ok("Published as", "config", "apply", file, "--publish")
	if resp, _ := r.edge("GET", "http://two.test/"); resp.StatusCode == 200 {
		t.Errorf("a site that is not in the applied file is still served")
	}
	notJSON := filepath.Join(t.TempDir(), "bad.json")
	os.WriteFile(notJSON, []byte("{nope"), 0o600)
	bad(conn, "not valid JSON", "config", "apply", notJSON)
	bad(conn, "usage:", "config", "apply")

	// Back to the first revision.
	ok("Rolled back", "rollback", "r1")
	bad(conn, "wabby-cli:", "rollback", "9999")
	ok("DOMAINS", "cert", "status")

	// A viewer's token may look but not publish.
	var viewer struct{ Token string }
	r.call("POST", "/tokens", map[string]any{"name": "look", "role": "viewer"}, &viewer)
	v := []string{"WABBY_URL=" + r.base, "WABBY_TOKEN=" + viewer.Token}
	if out, failed := cli(v, "status"); failed {
		t.Errorf("a viewer cannot read the status:\n%s", out)
	}
	bad(v, "wabby-cli:", "publish", "nope")
}

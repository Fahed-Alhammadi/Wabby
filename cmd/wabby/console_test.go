package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fahed-alhammadi/wabby/internal/door"
)

// files lists every file below a folder with its content.
func files(t *testing.T, dir string) string {
	t.Helper()
	var out strings.Builder
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		out.WriteString(p + "=" + string(b) + "\n")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestConsoleCommand(t *testing.T) {
	run, data := t.TempDir(), t.TempDir()
	t.Setenv("WABBY_CONTROL_SOCKET", filepath.Join(run, "control.sock"))
	t.Setenv("WABBY_DATA_DIR", data)
	t.Setenv("WABBY_PUBLIC_HTTP_PORT", "")
	// A restore that waits for the next start of the console must go on waiting.
	os.MkdirAll(filepath.Join(data, "restore-pending"), 0o700)
	for _, name := range []string{"wabby.db", "access.json", "restore-pending/manifest.json", "restore-pending/wabby.db"} {
		if err := os.WriteFile(filepath.Join(data, name), []byte("content of "+name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	before := files(t, data)
	do := func(want int, args ...string) (string, string) {
		t.Helper()
		var out, errOut strings.Builder
		if got := consoleCommand(args, &out, &errOut); got != want {
			t.Errorf("console %v: exit %d, want %d: %s%s", args, got, want, out.String(), errOut.String())
		}
		return out.String(), errOut.String()
	}
	window := filepath.Join(run, door.WindowName)
	isOpen := func() (door.Window, bool) { return door.NewWindowReader(window).Current() }

	out, _ := do(0, "open")
	w, ok := isOpen()
	if !ok {
		t.Fatal("the window is not open")
	}
	for _, s := range []string{"http://SERVER-IP\n", "30 minutes, until " + w.Until.Local().Format("15:04 MST"), "reset-password", "wabby console close"} {
		if !strings.Contains(out, s) {
			t.Errorf("the text does not say %q:\n%s", s, out)
		}
	}
	t.Setenv("WABBY_PUBLIC_HTTP_PORT", "8080")
	if out, _ := do(0, "open"); !strings.Contains(out, "http://SERVER-IP:8080\n") {
		t.Errorf("the address does not have the port:\n%s", out)
	}
	do(0, "close")
	if _, ok := isOpen(); ok {
		t.Error("open after close")
	}
	do(0, "close")
	for _, args := range [][]string{nil, {"opened"}, {"open", "60"}} {
		if _, msg := do(64, args...); !strings.Contains(msg, "wabby console open") {
			t.Errorf("console %v says %q", args, msg)
		}
		if _, ok := isOpen(); ok {
			t.Errorf("console %v opened a window", args)
		}
	}
	if after := files(t, data); after != before {
		t.Errorf("the data folder changed from\n%s\nto\n%s", before, after)
	}

	t.Setenv("WABBY_CONTROL_SOCKET", filepath.Join(run, "missing", "control.sock"))
	if _, msg := do(1, "open"); !strings.Contains(msg, door.OpenCommand) {
		t.Errorf("without the folder it says %q", msg)
	}
}

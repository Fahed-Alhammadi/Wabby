package control

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The request counts once and for a short time, so a start without the websites never comes as a
// surprise.
func TestWithoutWebsitesIsAskedOnce(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, withoutWebsitesName)
	take := func(why string, want bool) {
		t.Helper()
		if got := WithoutWebsitesAsked(dir); got != want {
			t.Errorf("%s: asked = %v", why, got)
		}
		if got, err := TakeWithoutWebsites(dir); got != want || err != nil {
			t.Errorf("%s: %v %v, want %v", why, got, err, want)
		}
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Errorf("%s: the file is still there", why)
		}
	}
	ask := func(age time.Duration) {
		t.Helper()
		if err := AskWithoutWebsites(dir); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(-age)
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	take("nobody asked", false)
	ask(0)
	take("asked", true)
	take("the start after it", false)
	ask(withoutWebsitesFor + time.Second)
	take("asked long ago", false)
	ask(-time.Hour)
	take("a time in the future", false)
	ask(withoutWebsitesFor + time.Second)
	if err := AskWithoutWebsites(dir); err != nil {
		t.Fatal(err)
	}
	take("asked again", true)

	// A file that cannot be removed would hold for every start, so it holds for none.
	if err := os.MkdirAll(filepath.Join(path, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	if got, err := TakeWithoutWebsites(dir); got || err == nil {
		t.Errorf("not removable: %v %v", got, err)
	}
}

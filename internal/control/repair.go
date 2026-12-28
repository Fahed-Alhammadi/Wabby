package control

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// A saved configuration can stop the engine at every start. The console then cannot send it
// another one, so it leaves a file next to the control socket: the next start of the engine takes
// it away and begins without the saved configuration, and with that without the websites.
const withoutWebsitesName = "start-without-websites"

// withoutWebsitesFor is how long the file counts. The next try of the engine is seconds away, and
// a file that was left behind must not switch the websites off at some later start.
const withoutWebsitesFor = 10 * time.Minute

// AskWithoutWebsites asks the engine to start once without the websites. dir is the folder of the
// control socket.
func AskWithoutWebsites(dir string) error {
	return os.WriteFile(filepath.Join(dir, withoutWebsitesName), []byte("1\n"), 0o600)
}

// WithoutWebsitesAsked says whether the next start of the engine will be without the websites.
func WithoutWebsitesAsked(dir string) bool {
	_, asked := WithoutWebsitesAskedAt(dir)
	return asked
}

// WithoutWebsitesAskedAt says when somebody asked for that.
func WithoutWebsitesAskedAt(dir string) (time.Time, bool) {
	fi, err := os.Stat(filepath.Join(dir, withoutWebsitesName))
	if err != nil {
		return time.Time{}, false
	}
	age := time.Since(fi.ModTime())
	return fi.ModTime(), age > -time.Minute && age < withoutWebsitesFor
}

// TakeWithoutWebsites says whether this start is to be without the websites. The file is gone
// after it. One that cannot be removed does not count, or it would hold for every later start too.
func TakeWithoutWebsites(dir string) (bool, error) {
	asked := WithoutWebsitesAsked(dir)
	err := ForgetWithoutWebsites(dir)
	return asked && err == nil, err
}

// ForgetWithoutWebsites takes the request back.
func ForgetWithoutWebsites(dir string) error {
	if err := os.Remove(filepath.Join(dir, withoutWebsitesName)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

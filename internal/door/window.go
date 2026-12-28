package door

import (
	"crypto/rand"
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// OpenCommand is the command that opens the console at the IP address for a while, as log entries
// and messages name it.
const OpenCommand = "docker exec wabby wabby console open"

// WindowName is the file next to the control socket that opens the console at the IP address for
// a while, in every mode. The command `wabby console open` writes it. Only the user Wabby runs as can write there, so it comes from somebody
// who already has the server. Every program reads the file itself: it then works while any one
// of them is down, and nobody has to pass it on.
const WindowName = "console-window.json"

// MaxWindow is the longest a window can last. One that claims more is not believed.
const MaxWindow = 30 * time.Minute

// windowCache is how long an answer is kept, so that requests do not each read the file.
const windowCache = time.Second

// Window is the content of the file. It ends when either of the two ends is reached: the time of
// day alone would let a clock that is set back make it longer. It also ends when the machine
// restarts: the uptime begins again then, and on a machine without a battery so does the clock.
type Window struct {
	ID          string    `json:"id"` // random, new for every window
	Until       time.Time `json:"until"`
	UptimeUntil int64     `json:"uptimeUntil"` // in seconds of the machine's uptime (/proc/uptime)
	Boot        string    `json:"boot"`        // the start of the machine it was opened in
}

// OpenWindow opens the console at the IP address for MaxWindow from now, also when it is open
// already.
func OpenWindow(path string) (Window, error) {
	w := Window{ID: rand.Text(), Until: time.Now().Add(MaxWindow).UTC().Truncate(time.Second), Boot: systemBoot()}
	if up, ok := systemUptime(); ok {
		w.UptimeUntil = int64((up + MaxWindow) / time.Second)
	}
	return w, writeFile(path, w)
}

// CloseWindow ends the window now. It is no error when there is none.
func CloseWindow(path string) error {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// WindowReader answers whether a window is open now.
type WindowReader struct {
	path   string
	now    func() time.Time
	uptime func() (time.Duration, bool)
	boot   string

	mu   sync.Mutex
	read time.Time
	win  Window
}

func NewWindowReader(path string) *WindowReader {
	return &WindowReader{path: path, now: time.Now, uptime: systemUptime, boot: systemBoot()}
}

// Current returns the window that is open now, if there is one.
func (r *WindowReader) Current() (Window, bool) {
	r.mu.Lock()
	if r.read.IsZero() || time.Since(r.read) >= windowCache {
		r.win, r.read = Window{}, time.Now()
		if b, err := readFile(r.path); err == nil {
			var w Window
			if json.Unmarshal(b, &w) == nil {
				r.win = w
			}
		}
	}
	w := r.win
	r.mu.Unlock()
	if w.ID == "" || w.Boot != r.boot || !within(w.Until.Sub(r.now())) {
		return Window{}, false
	}
	// Without /proc/uptime (development on a Mac) the time of day has to do.
	if up, ok := r.uptime(); ok && !within(time.Duration(w.UptimeUntil)*time.Second-up) {
		return Window{}, false
	}
	return w, true
}

func within(left time.Duration) bool { return left > 0 && left <= MaxWindow }

// systemUptime is how long the machine has been running. It does not follow the clock.
func systemUptime() (time.Duration, bool) {
	b, err := readFile("/proc/uptime")
	if err != nil {
		return 0, false
	}
	first, _, _ := strings.Cut(string(b), " ")
	s, err := strconv.ParseFloat(first, 64)
	return time.Duration(s * float64(time.Second)), err == nil
}

// systemBoot is a random name for this start of the machine, empty where there is none.
func systemBoot() string {
	b, _ := readFile("/proc/sys/kernel/random/boot_id")
	return strings.TrimSpace(string(b))
}

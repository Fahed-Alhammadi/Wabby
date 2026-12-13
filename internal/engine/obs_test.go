package engine

import (
	"sync"
	"testing"

	"github.com/fahed-alhammadi/wabby/internal/control"
)

// A request that finishes while the engine shuts down logs after the logger was closed. That
// must drop the entry, not send on a closed queue (which would crash the engine).
func TestAccessLoggerLogAfterClose(t *testing.T) {
	l := newAccessLogger(t.TempDir())
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 2000 {
				l.log(control.LogEntry{})
			}
		}()
	}
	l.close()
	wg.Wait()
	l.log(control.LogEntry{})
	l.close() // a second close is harmless
}

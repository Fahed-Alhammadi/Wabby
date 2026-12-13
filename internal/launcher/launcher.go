// Package launcher runs Wabby's programs side by side in one container and keeps them running.
//
// Each program is its own process. When one stops, it is started again after a short wait and the
// others are left alone: websites keep being served while the console is down or restarting.
// The launcher is process 1 in the container, so it also collects every finished child process.
package launcher

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"
)

// Program is one process the launcher keeps running.
type Program struct {
	Name string
	Path string
	Args []string
	Env  []string
}

const (
	firstDelay = time.Second
	maxDelay   = 30 * time.Second
	// A program that ran this long before stopping starts again with the shortest wait.
	steadyAfter = time.Minute
)

type running struct {
	pid     int
	started time.Time
	delay   time.Duration
	next    time.Time
}

// Run starts every program and returns after ctx is cancelled and all of them have stopped.
// On cancel each program gets SIGTERM, and SIGKILL if it is still there after grace.
func Run(ctx context.Context, log *slog.Logger, programs []Program, grace time.Duration) error {
	if len(programs) == 0 {
		return errors.New("launcher: nothing to run")
	}
	null, err := os.Open(os.DevNull)
	if err != nil {
		return err
	}
	defer null.Close()

	chld := make(chan os.Signal, 1)
	signal.Notify(chld, syscall.SIGCHLD)
	defer signal.Stop(chld)

	state := make([]running, len(programs))
	start := func(i int) {
		p := programs[i]
		proc, err := os.StartProcess(p.Path, append([]string{p.Path}, p.Args...), &os.ProcAttr{
			Env:   p.Env,
			Files: []*os.File{null, os.Stdout, os.Stderr},
		})
		s := &state[i]
		if err != nil {
			s.delay = nextDelay(s.delay)
			s.next = time.Now().Add(s.delay)
			log.Error("could not start "+p.Name, "error", err, "retry_in", s.delay.String())
			return
		}
		s.pid, s.started = proc.Pid, time.Now()
		// Children are collected with wait4 below, not through this handle.
		_ = proc.Release()
		log.Info("started "+p.Name, "pid", s.pid)
	}
	// reap collects every finished child: Wabby's programs and, as process 1, any orphan.
	reap := func(stopping bool) {
		for {
			var ws syscall.WaitStatus
			pid, err := syscall.Wait4(-1, &ws, syscall.WNOHANG, nil)
			if errors.Is(err, syscall.EINTR) {
				continue
			}
			if err != nil || pid <= 0 {
				return
			}
			for i := range state {
				s := &state[i]
				if s.pid != pid {
					continue
				}
				s.pid = 0
				if stopping {
					continue
				}
				if time.Since(s.started) >= steadyAfter {
					s.delay = 0
				}
				s.delay = nextDelay(s.delay)
				s.next = time.Now().Add(s.delay)
				log.Warn(programs[i].Name+" stopped; starting it again", "status", describe(ws), "in", s.delay.String())
			}
		}
	}

	for i := range programs {
		start(i)
	}
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()

loop:
	for {
		select {
		case <-ctx.Done():
			break loop
		case <-chld:
		case <-tick.C:
		}
		reap(false)
		now := time.Now()
		for i := range state {
			if state[i].pid == 0 && !now.Before(state[i].next) {
				start(i)
			}
		}
	}

	alive := func() bool {
		for i := range state {
			if state[i].pid != 0 {
				return true
			}
		}
		return false
	}
	send := func(sig syscall.Signal) {
		for i := range state {
			if state[i].pid != 0 {
				_ = syscall.Kill(state[i].pid, sig)
			}
		}
	}
	send(syscall.SIGTERM)
	deadline := time.Now().Add(grace)
	killed := false
	for alive() {
		reap(true)
		if !alive() {
			break
		}
		if !killed && time.Now().After(deadline) {
			log.Warn("programs did not stop in time; ending them")
			send(syscall.SIGKILL)
			killed = true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return nil
}

func nextDelay(d time.Duration) time.Duration {
	if d <= 0 {
		return firstDelay
	}
	if d *= 2; d > maxDelay {
		return maxDelay
	}
	return d
}

func describe(ws syscall.WaitStatus) string {
	if ws.Signaled() {
		return "signal " + ws.Signal().String()
	}
	return "exit " + itoa(ws.ExitStatus())
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

// WithoutAdmin returns env without the administrator's bootstrap credentials. The engine faces the
// internet and has no use for them.
func WithoutAdmin(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if hasPrefix(kv, "WABBY_ADMIN_USERNAME=") || hasPrefix(kv, "WABBY_ADMIN_PASSWORD=") {
			continue
		}
		out = append(out, kv)
	}
	return out
}

func hasPrefix(s, p string) bool { return len(s) >= len(p) && s[:len(p)] == p }

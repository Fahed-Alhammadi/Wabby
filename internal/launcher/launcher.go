// Package launcher runs Wabby's programs side by side in one container and keeps them running.
//
// Each program is its own process. When one stops, it is started again after a short wait and the
// others are left alone: websites keep being served while the console is down or restarting.
// The launcher is process 1 in the container, so it also collects every finished child process.
package launcher

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"
)

// Program is one process the launcher keeps running.
type Program struct {
	Name string
	Path string
	Args []string
	Env  []string
	// Input, when set, is handed to the program at every start on file descriptor 3, and
	// WABBY_BOOTSTRAP_FD=3 is added to its environment. It is how the console gets the first
	// administrator's credentials without them being in any process environment, where every
	// process of the same user could read them (/proc/<pid>/environ).
	Input []byte
}

// BootstrapEnv names the variable that tells a program on which file descriptor its input waits.
const BootstrapEnv = "WABBY_BOOTSTRAP_FD"

// maxInput keeps Input far below the size a pipe takes without a reader.
const maxInput = 4096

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
		s := &state[i]
		files, env := []*os.File{null, os.Stdout, os.Stderr}, p.Env
		var input *os.File
		var err error
		if p.Input != nil {
			if input, err = inputPipe(p.Input); err == nil {
				files = append(files, input)
				env = append(append([]string{}, p.Env...), BootstrapEnv+"=3")
			}
		}
		var proc *os.Process
		if err == nil {
			proc, err = os.StartProcess(p.Path, append([]string{p.Path}, p.Args...), &os.ProcAttr{Env: env, Files: files})
		}
		if input != nil {
			input.Close()
		}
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
	return "exit " + strconv.Itoa(ws.ExitStatus())
}

// WithoutAdmin returns env without the administrator's bootstrap credentials and without the
// descriptor variable that points at them.
func WithoutAdmin(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if hasPrefix(kv, "WABBY_ADMIN_USERNAME=") || hasPrefix(kv, "WABBY_ADMIN_PASSWORD=") || hasPrefix(kv, BootstrapEnv+"=") {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// inputPipe returns the reading end of a pipe that already holds data and is closed for writing.
func inputPipe(data []byte) (*os.File, error) {
	if len(data) > maxInput {
		return nil, errors.New("launcher: input is too large")
	}
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	_, err = w.Write(data)
	if cerr := w.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		r.Close()
		return nil, err
	}
	return r, nil
}

type admin struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// EncodeAdmin packs the first administrator's credentials for Program.Input.
func EncodeAdmin(username, password string) []byte {
	b, _ := json.Marshal(admin{username, password})
	return b
}

// DecodeAdmin is the reverse of EncodeAdmin.
func DecodeAdmin(b []byte) (username, password string, err error) {
	var a admin
	err = json.Unmarshal(b, &a)
	return a.Username, a.Password, err
}

// ReadBootstrap reads what waits on the descriptor named by WABBY_BOOTSTRAP_FD, closes it and
// removes the variable. ok is false when the variable is not set or nothing could be read.
func ReadBootstrap() (data []byte, ok bool) {
	v := os.Getenv(BootstrapEnv)
	if v == "" {
		return nil, false
	}
	os.Unsetenv(BootstrapEnv)
	fd, err := strconv.Atoi(v)
	if err != nil || fd < 3 {
		return nil, false
	}
	f := os.NewFile(uintptr(fd), "bootstrap")
	if f == nil {
		return nil, false
	}
	defer f.Close()
	data, err = io.ReadAll(io.LimitReader(f, maxInput))
	return data, err == nil && len(data) > 0
}

// Reexec replaces this process with a fresh copy of itself whose environment is env, with data
// waiting on a descriptor named by WABBY_BOOTSTRAP_FD. It returns only when that failed.
func Reexec(self string, args, env []string, data []byte) error {
	r, err := inputPipe(data)
	if err != nil {
		return err
	}
	defer r.Close()
	fd, err := syscall.Dup(int(r.Fd())) // the copy stays open across exec
	if err != nil {
		return err
	}
	err = syscall.Exec(self, args, append(append([]string{}, env...), BootstrapEnv+"="+strconv.Itoa(fd)))
	syscall.Close(fd)
	return err
}

func hasPrefix(s, p string) bool { return len(s) >= len(p) && s[:len(p)] == p }

package launcher

import (
	"context"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The test program also plays the programs that need a port. It says in a file what happened:
// "engine" or "standby" when the port was free, "engine-busy" or "standby-busy" when not.
func TestMain(m *testing.M) {
	role := os.Getenv("LAUNCHER_TEST_ROLE")
	if role == "" {
		os.Exit(m.Run())
	}
	if os.Getenv("LAUNCHER_TEST_STUBBORN") != "" {
		signal.Ignore(syscall.SIGTERM)
	}
	said := role
	if _, err := net.Listen("tcp", os.Getenv("LAUNCHER_TEST_ADDR")); err != nil {
		said += "-busy"
	}
	f, _ := os.OpenFile(os.Getenv("LAUNCHER_TEST_LOG"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	f.WriteString(said + "\n")
	f.Close()
	if role == "engine" {
		os.Exit(3)
	}
	time.Sleep(5 * time.Minute)
}

func script(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func lines(path string) []string {
	b, _ := os.ReadFile(path)
	return strings.Fields(string(b))
}

func waitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func gone(pid string) bool {
	var n int
	for _, c := range pid {
		n = n*10 + int(c-'0')
	}
	return syscall.Kill(n, 0) != nil
}

// One program stops again and again; the other must never be restarted because of it.
func TestRestartsOnlyTheStoppedProgram(t *testing.T) {
	dir := t.TempDir()
	steadyLog, flakyLog := filepath.Join(dir, "steady"), filepath.Join(dir, "flaky")
	programs := []Program{
		{Name: "steady", Path: script(t, dir, "steady.sh", "echo $$ >> "+steadyLog+"\nexec sleep 300"), Env: os.Environ()},
		{Name: "flaky", Path: script(t, dir, "flaky.sh", "echo $$ >> "+flakyLog+"\nexit 3"), Env: os.Environ()},
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, slog.New(slog.NewTextHandler(io.Discard, nil)), programs, 5*time.Second) }()

	waitUntil(t, "a second start of the stopped program", func() bool { return len(lines(flakyLog)) >= 2 })
	steady := lines(steadyLog)
	if len(steady) != 1 {
		t.Fatalf("the steady program was started %d times, want 1", len(steady))
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
	if !gone(steady[0]) {
		t.Fatalf("the steady program (pid %s) is still running after Run returned", steady[0])
	}
}

// A program that ignores SIGTERM is ended after the grace period.
func TestKillsAfterGrace(t *testing.T) {
	dir := t.TempDir()
	pidLog := filepath.Join(dir, "pid")
	programs := []Program{{
		Name: "stubborn", Env: os.Environ(),
		Path: script(t, dir, "stubborn.sh", "trap '' TERM\necho $$ >> "+pidLog+"\nwhile :; do sleep 1; done"),
	}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, slog.New(slog.NewTextHandler(io.Discard, nil)), programs, 300*time.Millisecond)
	}()
	waitUntil(t, "the program to start", func() bool { return len(lines(pidLog)) == 1 })
	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return after the grace period")
	}
	if pid := lines(pidLog)[0]; !gone(pid) {
		t.Fatalf("pid %s survived", pid)
	}
}

// Input reaches the program on descriptor 3 at every start, and never through its environment.
func TestInputOnDescriptorThree(t *testing.T) {
	dir := t.TempDir()
	got := filepath.Join(dir, "got")
	input := EncodeAdmin("admin", "a long test password")
	programs := []Program{{
		Name: "reader", Env: os.Environ(), Input: input,
		Path: script(t, dir, "reader.sh", "env | grep -c 'a long test password' >> "+got+"\necho \"fd=$WABBY_BOOTSTRAP_FD\" >> "+got+"\ncat <&3 >> "+got+"\necho >> "+got+"\nexit 0"),
	}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, slog.New(slog.NewTextHandler(io.Discard, nil)), programs, time.Second) }()
	waitUntil(t, "two starts", func() bool { b, _ := os.ReadFile(got); return strings.Count(string(b), string(input)) >= 2 })
	cancel()
	<-done
	b, _ := os.ReadFile(got)
	if !strings.HasPrefix(string(b), "0\nfd=3\n"+string(input)) {
		t.Fatalf("unexpected output:\n%s", b)
	}
	if u, p, err := DecodeAdmin(input); err != nil || u != "admin" || p != "a long test password" {
		t.Fatalf("decode: %q %q %v", u, p, err)
	}
}

// failingEngine is a program that takes a port and stops at once, with a standby on the same port.
func failingEngine(t *testing.T, dir, stubborn string) (p Program, log string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	log = filepath.Join(dir, "log")
	env := append(os.Environ(), "LAUNCHER_TEST_ADDR="+addr, "LAUNCHER_TEST_LOG="+log, "LAUNCHER_TEST_STUBBORN="+stubborn)
	return Program{Name: "engine", Path: self, Env: append(slices.Clone(env), "LAUNCHER_TEST_ROLE=engine"),
		Standby: &Program{Name: "standby", Path: self, Env: append(slices.Clone(env), "LAUNCHER_TEST_ROLE=standby")}}, log
}

func faster(t *testing.T, first, steady time.Duration) {
	f, s := firstDelay, steadyAfter
	firstDelay, steadyAfter = first, steady
	t.Cleanup(func() { firstDelay, steadyAfter = f, s })
}

// The standby takes over at the fourth failure in a row and is gone before every new try, so the
// program always finds its port free. Neither a standby that ignores the stop signal nor another
// program that hangs may delay that.
func TestStandby(t *testing.T) {
	for _, stubborn := range []string{"", "yes"} {
		t.Run("stubborn="+stubborn, func(t *testing.T) {
			faster(t, 50*time.Millisecond, time.Minute)
			dir := t.TempDir()
			engine, log := failingEngine(t, dir, stubborn)
			programs := []Program{engine, {Name: "frozen", Env: os.Environ(), Path: script(t, dir, "frozen.sh", "kill -STOP $$\nexec sleep 300")}}
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			go func() { done <- Run(ctx, slog.New(slog.NewTextHandler(io.Discard, nil)), programs, 2*time.Second) }()
			want := "engine engine engine engine standby engine standby engine standby"
			waitUntil(t, want, func() bool { return len(lines(log)) >= 9 })
			// Stopping while the standby runs ends it too: its port is free again.
			cancel()
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("Run did not return")
			}
			if got := strings.Join(lines(log), " "); got != want {
				t.Fatalf("got  %s\nwant %s", got, want)
			}
			addr := ""
			for _, kv := range engine.Env {
				if a, ok := strings.CutPrefix(kv, "LAUNCHER_TEST_ADDR="); ok {
					addr = a
				}
			}
			ln, err := net.Listen("tcp", addr)
			if err != nil {
				t.Fatalf("something still holds the port after Run returned: %v", err)
			}
			ln.Close()
		})
	}
}

// A program that stops now and then, after running well in between, never needs the standby.
func TestNoStandbyAfterASteadyRun(t *testing.T) {
	faster(t, 10*time.Millisecond, 50*time.Millisecond)
	dir := t.TempDir()
	starts, stand := filepath.Join(dir, "starts"), filepath.Join(dir, "stand")
	programs := []Program{{Name: "now-and-then", Env: os.Environ(), Path: script(t, dir, "p.sh", "echo $$ >> "+starts+"\nsleep 0.2"),
		Standby: &Program{Name: "standby", Env: os.Environ(), Path: script(t, dir, "s.sh", "echo $$ >> "+stand+"\nexec sleep 300")}}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, slog.New(slog.NewTextHandler(io.Discard, nil)), programs, time.Second) }()
	waitUntil(t, "seven starts", func() bool { return len(lines(starts)) >= 7 })
	cancel()
	<-done
	if n := len(lines(stand)); n != 0 {
		t.Fatalf("the standby was started %d times", n)
	}
}

// A program that cannot be started at all counts as failing too.
func TestStandbyForAMissingProgram(t *testing.T) {
	faster(t, 10*time.Millisecond, time.Minute)
	dir := t.TempDir()
	stand := filepath.Join(dir, "stand")
	programs := []Program{{Name: "missing", Env: os.Environ(), Path: filepath.Join(dir, "missing"),
		Standby: &Program{Name: "standby", Env: os.Environ(), Path: script(t, dir, "s.sh", "echo $$ >> "+stand+"\nexec sleep 300")}}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, slog.New(slog.NewTextHandler(io.Discard, nil)), programs, time.Second) }()
	waitUntil(t, "the standby", func() bool { return len(lines(stand)) >= 1 })
	cancel()
	<-done
	for _, pid := range lines(stand) {
		if !gone(pid) {
			t.Fatalf("the standby (pid %s) is still running", pid)
		}
	}
}

func TestWithoutAdmin(t *testing.T) {
	got := WithoutAdmin([]string{"PATH=/bin", "WABBY_ADMIN_USERNAME=a", "WABBY_ADMIN_PASSWORD=b", "WABBY_BOOTSTRAP_FD=5", "WABBY_LOG_LEVEL=info"})
	if strings.Join(got, " ") != "PATH=/bin WABBY_LOG_LEVEL=info" {
		t.Fatalf("got %v", got)
	}
}

func TestNextDelay(t *testing.T) {
	d := time.Duration(0)
	for range 10 {
		d = nextDelay(d)
	}
	if d != maxDelay {
		t.Fatalf("delay settled at %s, want %s", d, maxDelay)
	}
}

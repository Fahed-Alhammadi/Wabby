package launcher

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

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

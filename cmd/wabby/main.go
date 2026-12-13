// wabby is what the container runs: it starts wabby-engine and wabby-console as two separate
// processes and keeps both running. If the console stops, the engine goes on serving websites
// while the console is started again.
//
//	wabby               run the engine and the console
//	wabby healthcheck   exit 0 when both answer
//	wabby version
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/launcher"
	"github.com/fahed-alhammadi/wabby/internal/version"
)

func main() {
	self, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, "wabby:", err)
		os.Exit(1)
	}
	// The two programs are installed next to this one.
	dir := filepath.Dir(self)
	engine, console := filepath.Join(dir, "wabby-engine"), filepath.Join(dir, "wabby-console")

	switch arg := firstArg(); arg {
	case "":
	case "version":
		fmt.Printf("wabby %s (%s)\n", version.Version, version.Build)
		return
	case "healthcheck":
		for _, p := range []string{engine, console} {
			cmd := exec.Command(p, "healthcheck")
			cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
			if err := cmd.Run(); err != nil {
				fmt.Fprintf(os.Stderr, "%s is not healthy: %v\n", filepath.Base(p), err)
				os.Exit(1)
			}
		}
		return
	default:
		fmt.Fprintf(os.Stderr, "wabby: unknown command %q (use: wabby, wabby healthcheck, wabby version)\n", arg)
		os.Exit(64)
	}

	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	env := os.Environ()
	programs := []launcher.Program{
		{Name: "wabby-engine", Path: engine, Env: launcher.WithoutAdmin(env)},
		{Name: "wabby-console", Path: console, Env: env},
	}
	// Docker waits 10 seconds after `docker stop` before it ends the container by force.
	if err := launcher.Run(ctx, log, programs, 8*time.Second); err != nil {
		log.Error("wabby stopped", "error", err)
		os.Exit(1)
	}
}

func firstArg() string {
	if len(os.Args) > 1 {
		return os.Args[1]
	}
	return ""
}

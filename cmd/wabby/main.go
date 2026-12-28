// wabby is what the container runs: it starts wabby-engine and wabby-console as two separate
// processes and keeps both running. If the console stops, the engine goes on serving websites
// while the console is started again. If the engine keeps failing, `wabby-console rescue` answers
// on port 80 between the tries, so the console can still be reached (internal/door).
//
//	wabby               run the engine and the console
//	wabby healthcheck   exit 0 when both answer
//	wabby console open  open the console at the server's IP address for 30 minutes
//	wabby console close end that now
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
	case "console":
		os.Exit(consoleCommand(os.Args[2:], os.Stdout, os.Stderr))
	default:
		fmt.Fprintf(os.Stderr, "wabby: unknown command %q (use: wabby, wabby console open, wabby console close, wabby healthcheck, wabby version)\n", arg)
		os.Exit(64)
	}

	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	// The first administrator's credentials arrive in the environment (from .env). Every process
	// of the same user can read a process's starting environment, and the engine faces the
	// internet. So this program starts itself again with the credentials taken out of the
	// environment, and from then on hands them to the console alone, on a pipe.
	env := os.Environ()
	clean := launcher.WithoutAdmin(env)
	admin, viaPipe := launcher.ReadBootstrap()
	if !viaPipe {
		if u, p := os.Getenv("WABBY_ADMIN_USERNAME"), os.Getenv("WABBY_ADMIN_PASSWORD"); u != "" || p != "" {
			err := launcher.Reexec(self, os.Args, clean, launcher.EncodeAdmin(u, p))
			log.Warn("could not take the administrator's credentials out of the environment; continuing with them in it", "error", err)
		}
	}
	programs := []launcher.Program{{Name: "wabby-engine", Path: engine, Env: clean,
		Standby: &launcher.Program{Name: "wabby-console rescue", Path: console, Args: []string{"rescue"}, Env: clean}}}
	if viaPipe {
		programs = append(programs, launcher.Program{Name: "wabby-console", Path: console, Env: clean, Input: admin})
	} else {
		programs = append(programs, launcher.Program{Name: "wabby-console", Path: console, Env: env})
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

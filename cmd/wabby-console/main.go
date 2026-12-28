// wabby-console is the control plane: the web interface, the API, the configuration database
// and the certificate jobs. It is reachable on the local network only and never serves public
// traffic; the engine keeps running when the console is stopped.
package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/door"
	"github.com/fahed-alhammadi/wabby/internal/launcher"
	"github.com/fahed-alhammadi/wabby/internal/manager"
	"github.com/fahed-alhammadi/wabby/internal/version"
)

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func main() {
	addr := flag.String("addr", env("WABBY_CONSOLE_ADDR", ":8080"), "address of the web interface")
	dataDir := flag.String("data", env("WABBY_DATA_DIR", "/data/console"), "folder for the database, the master key and backups")
	sitesDir := flag.String("sites", env("WABBY_SITES_DIR", "/sites"), "folder for website files (shared with the engine)")
	mountsDir := flag.String("mounts", env("WABBY_MOUNTS_DIR", "/mounts"), "folder with the user's own mounted folders")
	sock := flag.String("control", env("WABBY_CONTROL_SOCKET", "/run/wabby/control.sock"), "path of the engine's control socket")
	logDir := flag.String("logs", env("WABBY_LOG_DIR", "/data/logs"), "the engine's log folder")
	publicHTTP := flag.Int("public-http-port", envInt("WABBY_PUBLIC_HTTP_PORT", 80), "HTTP port of the websites as visitors see it")
	publicHTTPS := flag.Int("public-https-port", envInt("WABBY_PUBLIC_HTTPS_PORT", 443), "HTTPS port of the websites as visitors see it")
	builtinGeo := flag.String("geoip-builtin", env("WABBY_GEOIP_BUILTIN", ""), "country database that comes with the image (.mmdb), used until another is uploaded")
	logLevel := flag.String("log-level", env("WABBY_LOG_LEVEL", "info"), "debug, info, warn or error")
	flag.Parse()

	var level slog.Level
	_ = level.UnmarshalText([]byte(*logLevel))
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))

	switch flag.Arg(0) {
	case "version":
		fmt.Printf("wabby-console %s (%s)\n", version.Version, version.Build)
		return
	case "healthcheck":
		port := (*addr)[strings.LastIndex(*addr, ":")+1:]
		c := http.Client{Timeout: 5 * time.Second}
		resp, err := c.Get("http://127.0.0.1:" + port + "/api/healthz")
		if err != nil || resp.StatusCode != 200 {
			fmt.Fprintln(os.Stderr, "unhealthy")
			os.Exit(1)
		}
		fmt.Println("healthy")
		return
	case "rescue":
		// Started by `wabby` in place of an engine that keeps failing. It opens no database and
		// reads no secrets, and must stay before anything that does.
		run := filepath.Dir(*sock)
		h := door.NewRescue(filepath.Join(*dataDir, door.AccessName), filepath.Join(env("WABBY_ENGINE_STATE", "/data/engine"), "iprules.json"), filepath.Join(run, door.WindowName), filepath.Join(run, "console.sock"), log)
		// The next try of the engine is at most 30 seconds away, and `wabby` ends this program
		// before it. Should nobody do that, it leaves by itself: the engine must get its port back.
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if err := door.Serve(ctx, env("WABBY_HTTP_ADDR", ":8080"), h, log); err != nil {
			log.Error("the rescue cannot listen", "error", err.Error())
			os.Exit(1)
		}
		return
	}

	if err := manager.ApplyPendingRestore(*dataDir, *sitesDir, func(msg string) { log.Info(msg) }); err != nil {
		log.Error("a prepared restore could not be applied", "error", err.Error())
		os.Exit(1)
	}
	var trusted []string
	for _, p := range strings.Split(os.Getenv("WABBY_TRUSTED_PROXIES"), ",") {
		if p = strings.TrimSpace(p); p != "" {
			trusted = append(trusted, p)
		}
	}
	// Started by `wabby`, the first administrator's credentials come on a pipe; otherwise from
	// the environment.
	adminUser, adminPass := os.Getenv("WABBY_ADMIN_USERNAME"), os.Getenv("WABBY_ADMIN_PASSWORD")
	if b, ok := launcher.ReadBootstrap(); ok {
		if u, p, err := launcher.DecodeAdmin(b); err == nil {
			adminUser, adminPass = u, p
		}
	}
	restart := make(chan struct{}, 1)
	opt := manager.Options{Addr: *addr, DataDir: *dataDir, SitesDir: *sitesDir, MountsDir: *mountsDir, ControlSocket: *sock, LogDir: *logDir,
		AdminUsername: adminUser, AdminPassword: adminPass, TrustedProxies: trusted, Logger: log,
		PublicHTTPPort: *publicHTTP, PublicHTTPSPort: *publicHTTPS, BuiltinGeoIP: *builtinGeo,
		OnRestart: func() {
			select {
			case restart <- struct{}{}:
			default:
			}
		}}
	m, err := manager.New(opt)
	if err != nil {
		log.Error("cannot start", "error", err.Error())
		os.Exit(1)
	}

	if flag.Arg(0) == "reset-password" {
		// Recovery for a locked-out administrator: run inside the container, type the new password.
		user := flag.Arg(1)
		if user == "" {
			fmt.Fprintln(os.Stderr, "usage: wabby-console reset-password <username>   (the new password is read from standard input)")
			os.Exit(2)
		}
		fmt.Fprint(os.Stderr, "New password: ")
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if err := m.ResetPassword(context.Background(), user, strings.TrimRight(line, "\r\n")); err != nil {
			fmt.Fprintln(os.Stderr, err.Error())
			m.Close()
			os.Exit(1)
		}
		fmt.Fprintln(os.Stderr, "Password changed. Two-factor sign-in was turned off for this user, their passkeys were removed and all their sessions were ended.")
		m.Close()
		return
	}

	if err := m.Start(); err != nil {
		log.Error("cannot listen", "address", *addr, "error", err.Error())
		os.Exit(1)
	}
	log.Info("wabby-console is ready", "version", version.Version, "address", *addr)

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	select {
	case <-sig:
		log.Info("shutting down")
	case <-restart:
		// A restore was prepared. Exiting lets the container runtime start the console again,
		// and the restore is applied before the database is opened.
		log.Info("restarting to apply the restore")
	}
	m.Close()
}

// envInt reads a port number from the environment; anything else gives the default.
func envInt(name string, def int) int {
	if n, err := strconv.Atoi(os.Getenv(name)); err == nil && n > 0 && n < 65536 {
		return n
	}
	return def
}

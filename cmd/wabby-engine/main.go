// wabby-engine is the public-facing data plane: it serves websites, proxies requests and applies
// the security policy. It has no database and no secrets beyond the certificates it serves.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/control"
	"github.com/fahed-alhammadi/wabby/internal/engine"
	"github.com/fahed-alhammadi/wabby/internal/version"
)

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func main() {
	httpAddr := flag.String("http", env("WABBY_HTTP_ADDR", ":8080"), "address for plain HTTP")
	httpsAddr := flag.String("https", env("WABBY_HTTPS_ADDR", ":8443"), "address for HTTPS (TCP, and UDP for HTTP/3)")
	stateDir := flag.String("state", env("WABBY_ENGINE_STATE", "/data/engine"), "folder for the last good configuration and certificates")
	logDir := flag.String("logs", env("WABBY_LOG_DIR", "/data/logs"), "folder for access and event logs")
	cacheDir := flag.String("cache", env("WABBY_CACHE_DIR", "/data/cache"), "folder for the response cache on disk (used only when switched on in Settings)")
	sock := flag.String("control", env("WABBY_CONTROL_SOCKET", "/run/wabby/control.sock"), "path of the private control socket")
	roots := flag.String("site-roots", env("WABBY_SITE_ROOTS", "/sites,/mounts"), "comma-separated folders websites may be served from")
	publicPort := flag.String("public-https-port", env("WABBY_PUBLIC_HTTPS_PORT", "443"), "HTTPS port as visitors see it")
	logLevel := flag.String("log-level", env("WABBY_LOG_LEVEL", "info"), "debug, info, warn or error")
	flag.Parse()

	if flag.Arg(0) == "healthcheck" {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		st, err := control.NewClient(*sock).Status(ctx)
		if err != nil {
			fmt.Fprintln(os.Stderr, "unhealthy:", err)
			os.Exit(1)
		}
		fmt.Println("healthy, revision", st.Revision)
		return
	}
	if flag.Arg(0) == "version" {
		fmt.Printf("wabby-engine %s (%s)\n", version.Version, version.Build)
		return
	}

	var level slog.Level
	_ = level.UnmarshalText([]byte(*logLevel))
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
	port, _ := strconv.Atoi(*publicPort)
	var siteRoots []string
	for _, r := range strings.Split(*roots, ",") {
		if r = strings.TrimSpace(r); r != "" {
			siteRoots = append(siteRoots, r)
		}
	}
	e, err := engine.New(engine.Options{HTTPAddr: *httpAddr, HTTPSAddr: *httpsAddr, StateDir: *stateDir, LogDir: *logDir, CacheDir: *cacheDir,
		ControlSocket: *sock, SiteRoots: siteRoots, PublicHTTPSPort: port, Version: version.Version, Logger: log})
	if err != nil {
		log.Error("cannot start", "error", err)
		os.Exit(1)
	}
	if err := e.Start(); err != nil {
		log.Error("cannot start", "error", err)
		os.Exit(1)
	}
	st := e.Status()
	log.Info("wabby-engine is serving", "version", version.Version, "http", *httpAddr, "https", *httpsAddr,
		"revision", st.Revision, "sites", st.Sites)

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig
	log.Info("shutting down, waiting for running requests")
	// Under 8 s: the container's launcher kills the engine after that (cmd/wabby), and Docker
	// itself after 10 s. Requests still running then are cut off either way.
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	if err := e.Shutdown(ctx); err != nil {
		log.Warn("shutdown was not clean", "error", err)
	}
}

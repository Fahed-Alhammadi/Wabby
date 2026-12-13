package engine

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The container listens on the usual ports and on the ones older compose files map. Every address
// that opens serves; one that cannot open is skipped as long as another does.
func TestSeveralListenAddresses(t *testing.T) {
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	dir := shortTempDir(t)
	start := func(httpAddr, httpsAddr string) (*Engine, error) {
		e, err := New(Options{HTTPAddr: httpAddr, HTTPSAddr: httpsAddr, StateDir: filepath.Join(dir, "state"),
			LogDir: filepath.Join(dir, "logs"), Version: "test"})
		if err != nil {
			return nil, err
		}
		if err := e.Start(); err != nil {
			return nil, err
		}
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			e.Shutdown(ctx)
		})
		return e, nil
	}

	// The first HTTP address is taken: the engine still starts on the others.
	e, err := start(busy.Addr().String()+", 127.0.0.1:0,127.0.0.1:0", "127.0.0.1:0,127.0.0.1:0")
	if err != nil {
		t.Fatalf("start with one busy address: %v", err)
	}
	client := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	for _, name := range []string{"http", "http-2", "https", "https-2"} {
		addr := e.Addr(name)
		if addr == "" {
			t.Fatalf("no listener %q", name)
		}
		scheme := "http"
		if strings.HasPrefix(name, "https") {
			scheme = "https"
		}
		resp, err := client.Get(scheme + "://" + addr + "/")
		// Without a certificate the engine ends the handshake itself; that it answers is the point.
		if err != nil && scheme == "https" && strings.Contains(err.Error(), "remote error: tls") {
			continue
		}
		if err != nil {
			t.Errorf("%s on %s: %v", name, addr, err)
			continue
		}
		resp.Body.Close()
		if resp.StatusCode != 404 { // no website configured: the engine's own answer
			t.Errorf("%s on %s answered %d", name, addr, resp.StatusCode)
		}
	}
	if e.Addr("http") == e.Addr("http-2") || e.Addr("http-3") != "" {
		t.Errorf("listeners: %q %q %q", e.Addr("http"), e.Addr("http-2"), e.Addr("http-3"))
	}

	// No address at all can open: that is an error.
	dir = shortTempDir(t)
	if _, err := start(busy.Addr().String(), "127.0.0.1:0"); err == nil {
		t.Errorf("the engine started without any HTTP address")
	}
}

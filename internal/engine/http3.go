package engine

import (
	"fmt"
	"net"
	"time"

	"github.com/quic-go/quic-go/http3"
)

// http3Server is the optional QUIC listener. It shares the handler and the certificate lookup
// with the TCP listeners and uses the same port number over UDP.
type http3Server struct {
	srv  *http3.Server
	conn net.PacketConn
}

// reconcileHTTP3 starts or stops the HTTP/3 listener to match the configuration. Clients learn
// about it from the Alt-Svc header, which is only sent while the listener is really up.
func (e *Engine) reconcileHTTP3(on bool) []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !on || e.httpsSrv == nil {
		e.stopHTTP3Locked()
		return nil
	}
	if e.h3 != nil {
		return nil
	}
	addr := e.listeners["https"].Address
	conn, err := net.ListenPacket("udp", addr)
	if err != nil {
		e.listeners["http3"] = controlListener("http3", addr, err)
		return []string{fmt.Sprintf("HTTP/3 could not start on UDP %s: %v. HTTP/1.1 and HTTP/2 are not affected.", addr, err)}
	}
	g := e.rt.Load().snap.Global
	srv := &http3.Server{Handler: e, TLSConfig: http3.ConfigureTLSConfig(e.tlsConfig()), MaxHeaderBytes: g.MaxHeaderBytes,
		IdleTimeout: time.Duration(g.IdleTimeoutSec) * time.Second}
	e.h3 = &http3Server{srv: srv, conn: conn}
	port := e.opt.PublicHTTPSPort
	if port == 0 {
		port = 443
	}
	alt := fmt.Sprintf(`h3=":%d"; ma=86400`, port)
	e.altSvc.Store(&alt)
	e.listeners["http3"] = controlListener("http3", conn.LocalAddr().String(), nil)
	go srv.Serve(conn)
	return nil
}

func (e *Engine) stopHTTP3() {
	e.mu.Lock()
	e.stopHTTP3Locked()
	e.mu.Unlock()
}

func (e *Engine) stopHTTP3Locked() {
	if e.h3 == nil {
		delete(e.listeners, "http3")
		return
	}
	e.altSvc.Store(nil)
	e.h3.srv.Close()
	e.h3.conn.Close()
	e.h3 = nil
	delete(e.listeners, "http3")
}

package engine

import (
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/quic-go/quic-go/http3"
)

// http3Server is the optional QUIC listener. It shares the handler and the certificate lookup
// with the TCP listeners and uses the same port number over UDP.
type http3Server struct {
	srv   *http3.Server
	conns []net.PacketConn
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
	// One UDP port for each HTTPS port that is open. It is enough that one of them opens.
	var conns []net.PacketConn
	var warn []string
	for _, addr := range e.listenerAddrsLocked("https") {
		conn, err := net.ListenPacket("udp", addr)
		if err != nil {
			warn = append(warn, fmt.Sprintf("HTTP/3 could not start on UDP %s: %v. HTTP/1.1 and HTTP/2 are not affected.", addr, err))
			continue
		}
		conns = append(conns, conn)
	}
	if len(conns) == 0 {
		e.listeners["http3"] = controlListener("http3", e.listeners["https"].Address, errors.New("no UDP port could be opened"))
		return warn
	}
	g := e.rt.Load().snap.Global
	srv := &http3.Server{Handler: e, TLSConfig: http3.ConfigureTLSConfig(e.tlsConfig()), MaxHeaderBytes: g.MaxHeaderBytes,
		IdleTimeout: time.Duration(g.IdleTimeoutSec) * time.Second}
	e.h3 = &http3Server{srv: srv, conns: conns}
	port := e.opt.PublicHTTPSPort
	if port == 0 {
		port = 443
	}
	alt := fmt.Sprintf(`h3=":%d"; ma=86400`, port)
	e.altSvc.Store(&alt)
	e.listeners["http3"] = controlListener("http3", conns[0].LocalAddr().String(), nil)
	for _, conn := range conns {
		go srv.Serve(conn)
	}
	return warn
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
	for _, conn := range e.h3.conns {
		conn.Close()
	}
	e.h3 = nil
	delete(e.listeners, "http3")
}

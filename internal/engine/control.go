package engine

import (
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/config"
	"github.com/fahed-alhammadi/wabby/internal/control"
)

// startControl opens the private control socket. Access needs both the file permission of the
// socket (owner only) and the token stored next to it.
func (e *Engine) startControl() error {
	sock := e.opt.ControlSocket
	dir := filepath.Dir(sock)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("control folder: %v", err)
	}
	token, err := loadOrCreateToken(filepath.Join(dir, "control.token"))
	if err != nil {
		return err
	}
	if err := os.Remove(sock); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("control socket: %v", err)
	}
	ln, err := net.Listen("unix", sock)
	if err != nil {
		return fmt.Errorf("control socket: %v", err)
	}
	if err := os.Chmod(sock, 0o600); err != nil {
		ln.Close()
		return fmt.Errorf("control socket: %v", err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/status", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, e.Status()) })
	mux.HandleFunc("POST /v1/validate", e.ctlValidate)
	mux.HandleFunc("POST /v1/apply", e.ctlApply)
	mux.HandleFunc("PUT /v1/certificates", e.ctlCertificates)
	mux.HandleFunc("PUT /v1/iprules", e.ctlIPRules)
	mux.HandleFunc("PUT /v1/console-access", e.ctlConsoleAccess)
	mux.HandleFunc("PUT /v1/challenges/http", e.ctlPutHTTPChallenge)
	mux.HandleFunc("DELETE /v1/challenges/http", e.ctlDeleteHTTPChallenge)
	mux.HandleFunc("PUT /v1/challenges/tlsalpn", e.ctlPutALPNChallenge)
	mux.HandleFunc("DELETE /v1/challenges/tlsalpn", e.ctlDeleteALPNChallenge)
	mux.HandleFunc("GET /v1/stats", func(w http.ResponseWriter, r *http.Request) {
		after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
		writeJSON(w, 200, e.stats.export(after))
	})
	mux.HandleFunc("GET /v1/stats/current", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, e.stats.current()) })
	mux.HandleFunc("GET /v1/logs", func(w http.ResponseWriter, r *http.Request) {
		after, _ := strconv.ParseUint(r.URL.Query().Get("after"), 10, 64)
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		entries := e.logs.after(after, limit)
		res := control.LogsResponse{Entries: entries, LastSeq: e.logs.seq.Load()}
		writeJSON(w, 200, res)
	})
	mux.HandleFunc("GET /v1/events", func(w http.ResponseWriter, r *http.Request) {
		after, _ := strconv.ParseUint(r.URL.Query().Get("after"), 10, 64)
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		evs := e.events.after(after, limit)
		res := control.EventsResponse{Events: evs, LastSeq: after}
		if len(evs) > 0 {
			res.LastSeq = evs[len(evs)-1].Seq
		}
		writeJSON(w, 200, res)
	})
	e.controlExtra(mux)
	e.controlLists(mux)
	e.controlVisitors(mux)

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(control.VersionHeader, strconv.Itoa(control.ProtocolVersion))
		got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if subtle.ConstantTimeCompare([]byte(got), []byte(token)) != 1 {
			writeJSON(w, http.StatusUnauthorized, control.ErrorResponse{Error: "invalid control token"})
			return
		}
		if v := r.Header.Get(control.VersionHeader); v != strconv.Itoa(control.ProtocolVersion) {
			writeJSON(w, http.StatusConflict, control.ErrorResponse{
				Error: fmt.Sprintf("control protocol mismatch: engine speaks version %d, console sent %q; run the same Wabby release for both", control.ProtocolVersion, v)})
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, control.MaxBodyBytes)
		mux.ServeHTTP(w, r)
	})
	e.controlSrv = &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	go e.controlSrv.Serve(ln)
	return nil
}

func loadOrCreateToken(path string) (string, error) {
	if b, err := os.ReadFile(path); err == nil && len(strings.TrimSpace(string(b))) >= 32 {
		return strings.TrimSpace(string(b)), nil
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	token := hex.EncodeToString(raw[:])
	if err := os.WriteFile(path, []byte(token+"\n"), 0o600); err != nil {
		return "", fmt.Errorf("control token: %v", err)
	}
	return token, nil
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func readBody(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(v); err != nil {
		writeJSON(w, http.StatusBadRequest, control.ErrorResponse{Error: "invalid request body: " + err.Error()})
		return false
	}
	return true
}

func applyError(err error) control.ApplyResponse {
	res := control.ApplyResponse{Message: err.Error()}
	var fe config.Errors
	if errors.As(err, &fe) {
		res.Errors = fe
		res.Message = "The configuration is not valid."
	}
	return res
}

func (e *Engine) ctlValidate(w http.ResponseWriter, r *http.Request) {
	var req control.ApplyRequest
	if !readBody(w, r, &req) {
		return
	}
	if req.Snapshot == nil {
		writeJSON(w, 400, control.ErrorResponse{Error: "snapshot is required"})
		return
	}
	if err := e.Validate(req.Snapshot); err != nil {
		writeJSON(w, 200, applyError(err))
		return
	}
	hash, _ := req.Snapshot.Hash()
	writeJSON(w, 200, control.ApplyResponse{OK: true, Revision: req.Snapshot.Revision, Hash: hash})
}

func (e *Engine) ctlApply(w http.ResponseWriter, r *http.Request) {
	var req control.ApplyRequest
	if !readBody(w, r, &req) {
		return
	}
	if req.Snapshot == nil || req.Hash == "" {
		writeJSON(w, 400, control.ErrorResponse{Error: "snapshot and hash are required"})
		return
	}
	warnings, err := e.Apply(req.Snapshot, req.Hash)
	if err != nil {
		writeJSON(w, 200, applyError(err))
		return
	}
	writeJSON(w, 200, control.ApplyResponse{OK: true, Revision: req.Snapshot.Revision, Hash: req.Hash, Warnings: warnings})
}

func (e *Engine) ctlCertificates(w http.ResponseWriter, r *http.Request) {
	var req control.CertificatesRequest
	if !readBody(w, r, &req) {
		return
	}
	if err := e.SetCertificates(req.Certificates); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, control.ErrorResponse{Error: err.Error()})
		return
	}
	writeJSON(w, 200, map[string]int{"certificates": len(req.Certificates)})
}

func (e *Engine) ctlIPRules(w http.ResponseWriter, r *http.Request) {
	var req control.IPRulesRequest
	if !readBody(w, r, &req) {
		return
	}
	if err := e.SetIPRules(req.Rules); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, control.ErrorResponse{Error: err.Error()})
		return
	}
	writeJSON(w, 200, map[string]int{"rules": len(req.Rules)})
}

func (e *Engine) ctlConsoleAccess(w http.ResponseWriter, r *http.Request) {
	var req control.ConsoleAccess
	if !readBody(w, r, &req) {
		return
	}
	if err := e.SetConsoleAccess(req); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, control.ErrorResponse{Error: err.Error()})
		return
	}
	writeJSON(w, 200, map[string]bool{"open": req.Open})
}

func challengeTTL(sec int) time.Duration {
	if sec <= 0 || sec > 3600 {
		sec = 600
	}
	return time.Duration(sec) * time.Second
}

func (e *Engine) ctlPutHTTPChallenge(w http.ResponseWriter, r *http.Request) {
	var c control.HTTPChallenge
	if !readBody(w, r, &c) {
		return
	}
	host, err := config.NormalizeDomain(c.Host)
	if err != nil || strings.HasPrefix(host, "*.") || !validToken(c.Token) || c.KeyAuth == "" || len(c.KeyAuth) > 512 {
		writeJSON(w, http.StatusUnprocessableEntity, control.ErrorResponse{Error: "invalid challenge"})
		return
	}
	if err := e.challenges.putHTTP(host, c.Token, c.KeyAuth, challengeTTL(c.TTLSec)); err != nil {
		writeJSON(w, http.StatusTooManyRequests, control.ErrorResponse{Error: err.Error()})
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (e *Engine) ctlDeleteHTTPChallenge(w http.ResponseWriter, r *http.Request) {
	var c control.HTTPChallenge
	if !readBody(w, r, &c) {
		return
	}
	host, _ := config.NormalizeDomain(c.Host)
	e.challenges.deleteHTTP(host, c.Token)
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (e *Engine) ctlPutALPNChallenge(w http.ResponseWriter, r *http.Request) {
	var c control.ALPNChallenge
	if !readBody(w, r, &c) {
		return
	}
	domain, err := config.NormalizeDomain(c.Domain)
	if err != nil || strings.HasPrefix(domain, "*.") {
		writeJSON(w, http.StatusUnprocessableEntity, control.ErrorResponse{Error: "invalid domain"})
		return
	}
	pair, err := tls.X509KeyPair([]byte(c.CertPEM), []byte(c.KeyPEM))
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, control.ErrorResponse{Error: "invalid challenge certificate"})
		return
	}
	if err := e.challenges.putALPN(domain, &pair, challengeTTL(c.TTLSec)); err != nil {
		writeJSON(w, http.StatusTooManyRequests, control.ErrorResponse{Error: err.Error()})
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (e *Engine) ctlDeleteALPNChallenge(w http.ResponseWriter, r *http.Request) {
	var c control.ALPNChallenge
	if !readBody(w, r, &c) {
		return
	}
	domain, _ := config.NormalizeDomain(c.Domain)
	e.challenges.deleteALPN(domain)
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// validToken accepts the base64url alphabet ACME tokens use, nothing that could be a path.
func validToken(t string) bool {
	if len(t) < 8 || len(t) > 256 {
		return false
	}
	for _, c := range t {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_':
		default:
			return false
		}
	}
	return true
}

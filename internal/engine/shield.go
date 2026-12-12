package engine

import (
	"net/http"

	"github.com/fahed-alhammadi/wabby/internal/config"
)

// shieldRT holds the security machinery built from one snapshot.
type shieldRT struct{}

// policyRT is the chain of checks one route runs before its handler.
type policyRT struct{}

func (e *Engine) buildShield(snap *config.Snapshot) (*shieldRT, error) { return &shieldRT{}, nil }

func (s *shieldRT) close() {}

func (s *shieldRT) policyFor(site *config.Site, route *config.Route) *policyRT { return &policyRT{} }

// check runs the chain. It returns false when it has already answered the request.
func (p *policyRT) check(w http.ResponseWriter, r *http.Request, info *reqInfo) bool { return true }

// headers adds the policy's response headers.
func (p *policyRT) headers(h http.Header, r *http.Request) {}

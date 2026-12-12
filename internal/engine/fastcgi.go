package engine

import (
	"errors"
	"net/http"

	"github.com/fahed-alhammadi/wabby/internal/config"
)

type fastcgiHandler struct{}

func newFastCGIHandler(cfg *config.FastCGIAction, route *config.Route) (*fastcgiHandler, error) {
	return nil, errors.New("FastCGI is not available in this build")
}

func (h *fastcgiHandler) close() {}

func (h *fastcgiHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {}

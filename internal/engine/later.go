package engine

import (
	"log/slog"
	"net/netip"

	"github.com/fahed-alhammadi/wabby/internal/config"
)

type geoDB struct{}

func (g *geoDB) load(path string, log *slog.Logger) {}
func (g *geoDB) loaded() bool                       { return false }
func (g *geoDB) country(ip netip.Addr) string       { return "" }

type http3Server struct{}

func (e *Engine) reconcileHTTP3(on bool) []string { return nil }
func (e *Engine) stopHTTP3()                      {}

type streamManager struct{}

func newStreamManager(e *Engine) *streamManager                      { return &streamManager{} }
func (m *streamManager) reconcile(streams []config.Stream) []string { return nil }
func (m *streamManager) closeAll()                                   {}

type crowdsecClient struct{}

func (c *crowdsecClient) blocked(ip netip.Addr) bool { return false }

func (e *Engine) reconcileCrowdSec(cfg *config.CrowdSec) {}

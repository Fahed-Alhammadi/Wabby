package engine

import (
	"log/slog"

	"github.com/fahed-alhammadi/wabby/internal/config"
)

type ipRuleStore struct{}

func newIPRuleStore() *ipRuleStore                    { return &ipRuleStore{} }
func (s *ipRuleStore) set(rules []config.IPRule) error { return nil }

type banList struct{}

func newBanList() *banList    { return &banList{} }
func (b *banList) count() int { return 0 }

type geoDB struct{}

func (g *geoDB) load(path string, log *slog.Logger) {}
func (g *geoDB) loaded() bool                       { return false }

type http3Server struct{}

func (e *Engine) reconcileHTTP3(on bool) []string { return nil }
func (e *Engine) stopHTTP3()                      {}

type streamManager struct{}

func newStreamManager(e *Engine) *streamManager                      { return &streamManager{} }
func (m *streamManager) reconcile(streams []config.Stream) []string { return nil }
func (m *streamManager) closeAll()                                   {}

type crowdsecClient struct{}

func (e *Engine) reconcileCrowdSec(cfg *config.CrowdSec) {}

func (e *Engine) controlExtra(mux interface{}) {}

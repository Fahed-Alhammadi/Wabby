package manager

import (
	"context"
	"errors"
	"path/filepath"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/control"
)

// When the configuration itself stops the engine at every start, nothing can be published, because
// that needs the engine. An administrator then has it start once without the websites, and goes
// back to an earlier revision.

// steadyEngine is how long the engine must run to count as well. The launcher takes the same time:
// one that stops earlier is still failing.
var steadyEngine = time.Minute // changed only by a test

func (m *Manager) controlDir() string { return filepath.Dir(m.opt.ControlSocket) }

func (m *Manager) repairRoutes() {
	m.route("POST", "/engine/start-without-websites", roleAdmin, "Engine", "Have an engine that keeps stopping start once without the websites", func(c *ctx) error {
		sctx, cancel := context.WithTimeout(c.r.Context(), 3*time.Second)
		defer cancel()
		if _, err := m.engine.Status(sctx); err == nil {
			return errConflict("The engine is running. This is only for an engine that keeps stopping.")
		}
		if err := control.AskWithoutWebsites(m.controlDir()); err != nil {
			return err
		}
		c.audit("engine.start", "engine", "", "", "The engine was asked to start without the websites")
		m.hub.publish("engine", nil)
		return c.json(202, map[string]any{"startsWithoutWebsites": true})
	})
	m.route("DELETE", "/engine/start-without-websites", roleAdmin, "Engine", "Take back that the engine starts once without the websites", func(c *ctx) error {
		if err := control.ForgetWithoutWebsites(m.controlDir()); err != nil {
			return err
		}
		c.audit("engine.start", "engine", "", "", "The engine is no longer asked to start without the websites")
		m.hub.publish("engine", nil)
		return c.noContent()
	})
	m.route("POST", "/engine/start-websites", roleOperator, "Engine", "Send the active revision to an engine that was started without the websites", func(c *ctx) error {
		if err := m.startWebsites(c.r.Context()); err != nil {
			return err
		}
		c.audit("engine.start", "engine", "", "", "The websites were started again with the active revision")
		return c.noContent()
	})
}

// startWebsites tries the active revision again in an engine that runs without the websites.
func (m *Manager) startWebsites(ctx context.Context) error {
	m.publishMu.Lock()
	defer m.publishMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	st, err := m.engine.Status(ctx)
	if err != nil {
		return errUnavailableEngine()
	}
	if !st.WithoutWebsites {
		return errConflict("The engine already has a configuration.")
	}
	if err := m.sendActive(ctx); errors.Is(err, control.ErrUnavailable) {
		return errUnavailable("The engine stopped while it loaded the configuration. Start it without the websites again, then go back to an earlier revision.")
	} else if err != nil {
		return errConflict("The engine did not take the configuration, so the websites stay off: %v", err)
	}
	m.kick()
	m.hub.publish("config", nil)
	return nil
}

package engine

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/config"
	"github.com/fahed-alhammadi/wabby/internal/control"
)

// crowdsecClient follows the decision stream of a CrowdSec Local API and keeps the current ban
// decisions in memory. If the API cannot be reached the last known list stays in use.
type crowdsecClient struct {
	cfg    config.CrowdSec
	cancel context.CancelFunc

	mu     sync.RWMutex
	addrs  map[netip.Addr]bool
	ranges map[netip.Prefix]bool
}

type csDecision struct {
	Scope string `json:"scope"`
	Type  string `json:"type"`
	Value string `json:"value"`
}

func (c *crowdsecClient) blocked(ip netip.Addr) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.addrs[ip] {
		return true
	}
	for p := range c.ranges {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

func (c *crowdsecClient) apply(list []csDecision, add bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, d := range list {
		if !strings.EqualFold(d.Type, "ban") {
			continue
		}
		switch strings.ToLower(d.Scope) {
		case "ip":
			if a, err := netip.ParseAddr(d.Value); err == nil {
				if add {
					c.addrs[a.Unmap()] = true
				} else {
					delete(c.addrs, a.Unmap())
				}
			}
		case "range":
			if p, err := netip.ParsePrefix(d.Value); err == nil {
				if add {
					c.ranges[p.Masked()] = true
				} else {
					delete(c.ranges, p.Masked())
				}
			}
		}
	}
}

func (c *crowdsecClient) run(ctx context.Context, events *eventLog) {
	interval := time.Duration(c.cfg.IntervalSec) * time.Second
	if interval < 5*time.Second {
		interval = 30 * time.Second
	}
	// The key is for this server: Go would send it along to wherever a redirect leads.
	client := &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	startup, failing := true, false
	for {
		url := strings.TrimSuffix(c.cfg.URL, "/") + "/v1/decisions/stream"
		if startup {
			url += "?startup=true"
		}
		err := func() error {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
			if err != nil {
				return err
			}
			req.Header.Set("X-Api-Key", c.cfg.APIKey)
			req.Header.Set("User-Agent", "wabby-bouncer")
			resp, err := client.Do(req)
			if err != nil {
				return err
			}
			defer resp.Body.Close()
			if resp.StatusCode/100 == 3 {
				return &statusError{resp.Status + ", a redirect. Enter the address it leads to"}
			}
			if resp.StatusCode != http.StatusOK {
				io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
				return &statusError{resp.Status}
			}
			var body struct {
				New     []csDecision `json:"new"`
				Deleted []csDecision `json:"deleted"`
			}
			if err := json.NewDecoder(io.LimitReader(resp.Body, 256<<20)).Decode(&body); err != nil {
				return err
			}
			c.apply(body.Deleted, false)
			c.apply(body.New, true)
			return nil
		}()
		if ctx.Err() != nil {
			return
		}
		if err != nil && !failing {
			failing = true
			events.add(control.Event{Type: "crowdsec", Action: "info", Severity: "warning",
				Message: "CrowdSec decisions could not be fetched: " + sanitizeErr(err)})
		} else if err == nil {
			if failing {
				events.add(control.Event{Type: "crowdsec", Action: "info", Severity: "info", Message: "CrowdSec decisions are being fetched again"})
			}
			failing, startup = false, false
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}
	}
}

type statusError struct{ status string }

func (e *statusError) Error() string { return "the API answered " + e.status }

// reconcileCrowdSec starts, restarts or stops the decision stream to match the configuration.
func (e *Engine) reconcileCrowdSec(cfg *config.CrowdSec) {
	cur := e.crowdsec.Load()
	if cfg == nil {
		if cur != nil {
			cur.cancel()
			e.crowdsec.Store(nil)
		}
		return
	}
	if cur != nil && cur.cfg == *cfg {
		return
	}
	if cur != nil {
		cur.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	c := &crowdsecClient{cfg: *cfg, cancel: cancel, addrs: map[netip.Addr]bool{}, ranges: map[netip.Prefix]bool{}}
	e.crowdsec.Store(c)
	go c.run(ctx, e.events)
}

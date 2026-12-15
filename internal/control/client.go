package control

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/config"
)

// ErrUnavailable means the engine could not be reached at all.
var ErrUnavailable = errors.New("engine is not reachable")

// Client talks to the engine over its control socket.
type Client struct {
	socket    string
	tokenPath string
	hc        *http.Client
}

// NewClient returns a client for the given socket path. The token is read from control.token
// in the same folder on every call, so an engine restart that renews it is picked up.
func NewClient(socket string) *Client {
	c := &Client{socket: socket, tokenPath: filepath.Join(filepath.Dir(socket), "control.token")}
	c.hc = &http.Client{
		Timeout: 60 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", socket)
			},
			MaxIdleConns: 4, IdleConnTimeout: 30 * time.Second,
		},
	}
	return c
}

func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	token, err := os.ReadFile(c.tokenPath)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://engine"+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	req.Header.Set(VersionHeader, strconv.Itoa(ProtocolVersion))
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxBodyBytes))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		var er ErrorResponse
		if json.Unmarshal(data, &er) == nil && er.Error != "" {
			return errors.New(er.Error)
		}
		return fmt.Errorf("engine answered %s", resp.Status)
	}
	if out != nil {
		return json.Unmarshal(data, out)
	}
	return nil
}

// Status returns the engine's state.
func (c *Client) Status(ctx context.Context) (*Status, error) {
	var s Status
	return &s, c.do(ctx, http.MethodGet, "/v1/status", nil, &s)
}

// Validate asks the engine to build a snapshot without activating it.
func (c *Client) Validate(ctx context.Context, snap *config.Snapshot) (*ApplyResponse, error) {
	var res ApplyResponse
	return &res, c.do(ctx, http.MethodPost, "/v1/validate", ApplyRequest{Snapshot: snap}, &res)
}

// Apply activates a snapshot.
func (c *Client) Apply(ctx context.Context, snap *config.Snapshot, hash string) (*ApplyResponse, error) {
	var res ApplyResponse
	return &res, c.do(ctx, http.MethodPost, "/v1/apply", ApplyRequest{Snapshot: snap, Hash: hash}, &res)
}

// SetCertificates replaces the engine's certificate store.
func (c *Client) SetCertificates(ctx context.Context, certs []config.Certificate) error {
	if certs == nil {
		certs = []config.Certificate{}
	}
	return c.do(ctx, http.MethodPut, "/v1/certificates", CertificatesRequest{Certificates: certs}, nil)
}

// SetIPRules replaces the engine's manual IP rules.
func (c *Client) SetIPRules(ctx context.Context, rules []config.IPRule) error {
	if rules == nil {
		rules = []config.IPRule{}
	}
	return c.do(ctx, http.MethodPut, "/v1/iprules", IPRulesRequest{Rules: rules}, nil)
}

// PutHTTPChallenge hands an HTTP-01 answer to the engine.
func (c *Client) PutHTTPChallenge(ctx context.Context, ch HTTPChallenge) error {
	return c.do(ctx, http.MethodPut, "/v1/challenges/http", ch, nil)
}

// DeleteHTTPChallenge removes an HTTP-01 answer.
func (c *Client) DeleteHTTPChallenge(ctx context.Context, ch HTTPChallenge) error {
	return c.do(ctx, http.MethodDelete, "/v1/challenges/http", ch, nil)
}

// PutALPNChallenge hands a TLS-ALPN-01 certificate to the engine.
func (c *Client) PutALPNChallenge(ctx context.Context, ch ALPNChallenge) error {
	return c.do(ctx, http.MethodPut, "/v1/challenges/tlsalpn", ch, nil)
}

// DeleteALPNChallenge removes a TLS-ALPN-01 certificate.
func (c *Client) DeleteALPNChallenge(ctx context.Context, ch ALPNChallenge) error {
	return c.do(ctx, http.MethodDelete, "/v1/challenges/tlsalpn", ch, nil)
}

// Stats returns complete traffic minutes after the cursor.
func (c *Client) Stats(ctx context.Context, after int64) (*StatsResponse, error) {
	var res StatsResponse
	return &res, c.do(ctx, http.MethodGet, "/v1/stats?after="+strconv.FormatInt(after, 10), nil, &res)
}

// CurrentStats returns the minute in progress.
func (c *Client) CurrentStats(ctx context.Context) ([]Bucket, error) {
	var res []Bucket
	return res, c.do(ctx, http.MethodGet, "/v1/stats/current", nil, &res)
}

// Logs returns access log entries after the cursor.
func (c *Client) Logs(ctx context.Context, after uint64, limit int) (*LogsResponse, error) {
	var res LogsResponse
	return &res, c.do(ctx, http.MethodGet, fmt.Sprintf("/v1/logs?after=%d&limit=%d", after, limit), nil, &res)
}

// Events returns events after the cursor.
func (c *Client) Events(ctx context.Context, after uint64, limit int) (*EventsResponse, error) {
	var res EventsResponse
	return &res, c.do(ctx, http.MethodGet, fmt.Sprintf("/v1/events?after=%d&limit=%d", after, limit), nil, &res)
}

// PurgeCache drops cached answers and says how many there were.
func (c *Client) PurgeCache(ctx context.Context, p CachePurge) (int, error) {
	var res struct {
		Removed int `json:"removed"`
	}
	return res.Removed, c.do(ctx, http.MethodPost, "/v1/cache/purge", p, &res)
}

// Bans lists the automatic bans the engine holds.
func (c *Client) Bans(ctx context.Context) ([]Ban, error) {
	var res []Ban
	return res, c.do(ctx, http.MethodGet, "/v1/bans", nil, &res)
}

// Unban lifts an automatic ban.
func (c *Client) Unban(ctx context.Context, ip string) error {
	return c.do(ctx, http.MethodDelete, "/v1/bans", Ban{IP: ip}, nil)
}

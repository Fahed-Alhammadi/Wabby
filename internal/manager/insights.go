package manager

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/control"
	"github.com/fahed-alhammadi/wabby/internal/hll"
)

// The engine counts requests in memory, one bucket per minute, site and route. The console
// pulls finished minutes, stores them, and adds them up into hours for long ranges. Individual
// visitors are never stored: unique counts come from a HyperLogLog sketch.

type agg struct {
	Requests, BytesIn, BytesOut                       int64
	S                                                 [6]int64
	Latency                                           []int64
	LatencySum                                        float64
	WAFDetected, WAFBlocked, RateLimited, BotBlocked  int64
	IPBlocked, GeoBlocked, AuthDenied, UpstreamErrors int64
	Visitors                                          hll.Sketch
}

func (a *agg) addBucket(b *control.Bucket) {
	a.Requests += b.Requests
	a.BytesIn += b.BytesIn
	a.BytesOut += b.BytesOut
	for i := range a.S {
		a.S[i] += b.Status[i]
	}
	a.mergeLatency(b.Latency)
	a.LatencySum += b.LatencySumMs
	a.WAFDetected += b.WAFDetected
	a.WAFBlocked += b.WAFBlocked
	a.RateLimited += b.RateLimited
	a.BotBlocked += b.BotBlocked
	a.IPBlocked += b.IPBlocked
	a.GeoBlocked += b.GeoBlocked
	a.AuthDenied += b.AuthDenied
	a.UpstreamErrors += b.UpstreamErrors
	a.mergeVisitors(b.Visitors)
}

func (a *agg) mergeLatency(l []int64) {
	if len(a.Latency) < len(l) {
		a.Latency = append(a.Latency, make([]int64, len(l)-len(a.Latency))...)
	}
	for i, v := range l {
		a.Latency[i] += v
	}
}

func (a *agg) mergeVisitors(v []byte) {
	if len(v) != hll.Size {
		return
	}
	if a.Visitors == nil {
		a.Visitors = hll.New()
	}
	a.Visitors.Merge(hll.Sketch(v))
}

func (a *agg) blocked() int64 {
	return a.WAFBlocked + a.RateLimited + a.BotBlocked + a.IPBlocked + a.GeoBlocked
}

// percentile estimates a latency percentile from the histogram (upper bound of the bucket).
func (a *agg) percentile(p float64) float64 {
	var total int64
	for _, v := range a.Latency {
		total += v
	}
	if total == 0 {
		return 0
	}
	target := int64(float64(total)*p + 0.5)
	if target < 1 {
		target = 1
	}
	var seen int64
	for i, v := range a.Latency {
		seen += v
		if seen >= target {
			if i < len(control.LatencyBoundsMs) {
				return control.LatencyBoundsMs[i]
			}
			return control.LatencyBoundsMs[len(control.LatencyBoundsMs)-1] * 2
		}
	}
	return 0
}

const statCols = `requests, bytes_in, bytes_out, s1, s2, s3, s4, s5, s0, latency, latency_sum, waf_detected, waf_blocked,
	rate_limited, bot_blocked, ip_blocked, geo_blocked, auth_denied, upstream_errors, visitors`

func scanAgg(row interface{ Scan(...any) error }, extra ...any) (*agg, error) {
	var a agg
	var lat string
	var vis []byte
	dest := append(extra, &a.Requests, &a.BytesIn, &a.BytesOut, &a.S[1], &a.S[2], &a.S[3], &a.S[4], &a.S[5], &a.S[0], &lat, &a.LatencySum,
		&a.WAFDetected, &a.WAFBlocked, &a.RateLimited, &a.BotBlocked, &a.IPBlocked, &a.GeoBlocked, &a.AuthDenied, &a.UpstreamErrors, &vis)
	if err := row.Scan(dest...); err != nil {
		return nil, err
	}
	json.Unmarshal([]byte(lat), &a.Latency)
	if len(vis) == hll.Size {
		a.Visitors = hll.Sketch(vis)
	}
	return &a, nil
}

func (m *Manager) writeAgg(ctx context.Context, q querier, table string, ts int64, site, route string, a *agg) error {
	var vis []byte
	if a.Visitors != nil {
		vis = []byte(a.Visitors)
	}
	_, err := q.ExecContext(ctx, `INSERT OR REPLACE INTO `+table+` (ts, site, route, `+statCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		ts, site, route, a.Requests, a.BytesIn, a.BytesOut, a.S[1], a.S[2], a.S[3], a.S[4], a.S[5], a.S[0], mustJSON(a.Latency), a.LatencySum,
		a.WAFDetected, a.WAFBlocked, a.RateLimited, a.BotBlocked, a.IPBlocked, a.GeoBlocked, a.AuthDenied, a.UpstreamErrors, vis)
	return err
}

func (m *Manager) cursor(ctx context.Context, name string) string {
	var v string
	m.insights.QueryRowContext(ctx, "SELECT value FROM cursors WHERE name = ?", name).Scan(&v)
	return v
}

func (m *Manager) setCursor(ctx context.Context, q querier, name, value string) {
	q.ExecContext(ctx, "INSERT INTO cursors (name, value) VALUES (?, ?) ON CONFLICT(name) DO UPDATE SET value = excluded.value", name, value)
}

// collect pulls finished statistics and new events from the engine.
func (m *Manager) collect(ctx context.Context) {
	m.collectMu.Lock()
	defer m.collectMu.Unlock()
	if !m.engineOnline.Load() {
		return
	}
	st := m.engineStatus.Load()
	if st == nil {
		return
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	after, _ := strconv.ParseInt(m.cursor(ctx, "stats_minute"), 10, 64)
	if resp, err := m.engine.Stats(cctx, after); err == nil && len(resp.Buckets) > 0 {
		tx, err := m.insights.BeginTx(ctx, nil)
		if err == nil {
			ok := true
			for i := range resp.Buckets {
				b := &resp.Buckets[i]
				var a agg
				a.addBucket(b)
				ts := b.Minute * 60
				// The same minute can arrive twice after an engine restart: add, do not replace.
				if prev, err := scanAgg(tx.QueryRowContext(ctx, "SELECT "+statCols+" FROM stats_minute WHERE ts = ? AND site = ? AND route = ?", ts, b.SiteID, b.RouteID)); err == nil {
					a.merge(prev)
				}
				if m.writeAgg(ctx, tx, "stats_minute", ts, b.SiteID, b.RouteID, &a) != nil {
					ok = false
					break
				}
				hour := ts - ts%3600
				var h agg
				h.addBucket(b)
				if prev, err := scanAgg(tx.QueryRowContext(ctx, "SELECT "+statCols+" FROM stats_hour WHERE ts = ? AND site = ? AND route = ?", hour, b.SiteID, b.RouteID)); err == nil {
					h.merge(prev)
				}
				if m.writeAgg(ctx, tx, "stats_hour", hour, b.SiteID, b.RouteID, &h) != nil {
					ok = false
					break
				}
			}
			if ok {
				m.setCursor(ctx, tx, "stats_minute", strconv.FormatInt(resp.LastMinute, 10))
				tx.Commit()
			} else {
				tx.Rollback()
			}
		}
	}

	// Event sequence numbers restart with the engine, so the cursor remembers which run it is from.
	run := st.StartedAt.UTC().Format(time.RFC3339Nano)
	var seq uint64
	if parts := strings.SplitN(m.cursor(ctx, "events"), "|", 2); len(parts) == 2 && parts[0] == run {
		seq, _ = strconv.ParseUint(parts[1], 10, 64)
	}
	for i := 0; i < 5; i++ {
		resp, err := m.engine.Events(cctx, seq, 1000)
		if err != nil || len(resp.Events) == 0 {
			break
		}
		tx, err := m.insights.BeginTx(ctx, nil)
		if err != nil {
			break
		}
		for _, e := range resp.Events {
			tx.ExecContext(ctx, `INSERT INTO events (time, type, action, severity, site, route, host, path, method, request_id, client_ip, country, rule_id, message)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, e.Time.Unix(), e.Type, e.Action, e.Severity, e.SiteID, e.RouteID, e.Host,
				truncate(e.Path, 500), e.Method, e.RequestID, e.ClientIP, e.Country, e.RuleID, truncate(e.Message, 1000))
			if e.Seq > seq {
				seq = e.Seq
			}
		}
		m.setCursor(ctx, tx, "events", run+"|"+strconv.FormatUint(seq, 10))
		tx.Commit()
		m.hub.publish("events", map[string]any{"count": len(resp.Events)})
		if len(resp.Events) < 1000 {
			break
		}
	}
	m.collectTop(ctx, cctx, run)
}

func (a *agg) merge(o *agg) {
	a.Requests += o.Requests
	a.BytesIn += o.BytesIn
	a.BytesOut += o.BytesOut
	for i := range a.S {
		a.S[i] += o.S[i]
	}
	a.mergeLatency(o.Latency)
	a.LatencySum += o.LatencySum
	a.WAFDetected += o.WAFDetected
	a.WAFBlocked += o.WAFBlocked
	a.RateLimited += o.RateLimited
	a.BotBlocked += o.BotBlocked
	a.IPBlocked += o.IPBlocked
	a.GeoBlocked += o.GeoBlocked
	a.AuthDenied += o.AuthDenied
	a.UpstreamErrors += o.UpstreamErrors
	if o.Visitors != nil {
		a.mergeVisitors(o.Visitors)
	}
}

type rangeSpec struct {
	dur   time.Duration
	table string
	step  int64 // seconds per chart point
}

func parseRange(s string) rangeSpec {
	switch s {
	case "1h":
		return rangeSpec{time.Hour, "stats_minute", 60}
	case "6h":
		return rangeSpec{6 * time.Hour, "stats_minute", 300}
	case "7d":
		return rangeSpec{7 * 24 * time.Hour, "stats_hour", 3600}
	case "30d":
		return rangeSpec{30 * 24 * time.Hour, "stats_hour", 6 * 3600}
	case "90d":
		return rangeSpec{90 * 24 * time.Hour, "stats_hour", 24 * 3600}
	}
	return rangeSpec{24 * time.Hour, "stats_minute", 900}
}

func (a *agg) summary() map[string]any {
	errRate := 0.0
	if a.Requests > 0 {
		errRate = float64(a.S[5]) / float64(a.Requests) * 100
	}
	avg := 0.0
	if a.Requests > 0 {
		avg = a.LatencySum / float64(a.Requests)
	}
	var visitors uint64
	if a.Visitors != nil {
		visitors = a.Visitors.Count()
	}
	return map[string]any{"requests": a.Requests, "bytesIn": a.BytesIn, "bytesOut": a.BytesOut,
		"status":    map[string]int64{"1xx": a.S[1], "2xx": a.S[2], "3xx": a.S[3], "4xx": a.S[4], "5xx": a.S[5], "other": a.S[0]},
		"errorRate": errRate, "latencyAvgMs": avg, "p50Ms": a.percentile(0.50), "p95Ms": a.percentile(0.95), "p99Ms": a.percentile(0.99),
		"visitors": visitors, "blocked": a.blocked(),
		"shield": map[string]int64{"wafDetected": a.WAFDetected, "wafBlocked": a.WAFBlocked, "rateLimited": a.RateLimited, "botBlocked": a.BotBlocked,
			"ipBlocked": a.IPBlocked, "geoBlocked": a.GeoBlocked, "authDenied": a.AuthDenied},
		"upstreamErrors": a.UpstreamErrors}
}

// liveBuckets returns the engine's unfinished current minute, so charts include "now".
func (m *Manager) liveBuckets(ctx context.Context) []control.Bucket {
	if !m.engineOnline.Load() {
		return nil
	}
	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	b, _ := m.engine.CurrentStats(cctx)
	return b
}

func (m *Manager) insightRoutes() {
	m.route("GET", "/insights/overview", roleViewer, "Insights", "Totals and a time series for a range", func(c *ctx) error {
		rctx := c.r.Context()
		rs := parseRange(c.query("range"))
		site := c.query("site")
		end := time.Now().Unix()
		start := end - int64(rs.dur.Seconds())
		start -= start % rs.step
		where, args := "ts >= ? AND ts < ?", []any{start, end + 60}
		if site != "" {
			where, args = where+" AND site = ?", append(args, site)
		}
		rows, err := m.insights.QueryContext(rctx, "SELECT ts, site, "+statCols+" FROM "+rs.table+" WHERE "+where, args...)
		if err != nil {
			return err
		}
		total := &agg{}
		points := map[int64]*agg{}
		bySite := map[string]*agg{}
		add := func(ts int64, s string, a *agg) {
			total.merge(a)
			k := ts - ts%rs.step
			if points[k] == nil {
				points[k] = &agg{}
			}
			points[k].merge(a)
			if bySite[s] == nil {
				bySite[s] = &agg{}
			}
			bySite[s].merge(a)
		}
		for rows.Next() {
			var ts int64
			var s string
			a, err := scanAgg(rows, &ts, &s)
			if err != nil {
				rows.Close()
				return err
			}
			add(ts, s, a)
		}
		rows.Close()
		for _, b := range m.liveBuckets(rctx) {
			if site != "" && b.SiteID != site {
				continue
			}
			var a agg
			a.addBucket(&b)
			add(b.Minute*60, b.SiteID, &a)
		}
		// Previous period, for the "compared to before" figure.
		prev := &agg{}
		pargs := []any{start - int64(rs.dur.Seconds()), start}
		pwhere := "ts >= ? AND ts < ?"
		if site != "" {
			pwhere, pargs = pwhere+" AND site = ?", append(pargs, site)
		}
		if prow, err := m.insights.QueryContext(rctx, "SELECT "+statCols+" FROM "+rs.table+" WHERE "+pwhere, pargs...); err == nil {
			for prow.Next() {
				if a, err := scanAgg(prow); err == nil {
					prev.merge(a)
				}
			}
			prow.Close()
		}
		series := []map[string]any{}
		for ts := start; ts <= end; ts += rs.step {
			a := points[ts]
			if a == nil {
				a = &agg{}
			}
			series = append(series, map[string]any{"ts": ts, "requests": a.Requests, "s2": a.S[2], "s3": a.S[3], "s4": a.S[4], "s5": a.S[5],
				"blocked": a.blocked(), "bytesOut": a.BytesOut, "bytesIn": a.BytesIn, "p50Ms": a.percentile(0.50), "p95Ms": a.percentile(0.95), "detected": a.WAFDetected})
		}
		names := m.siteNames(rctx)
		sites := []map[string]any{}
		for id, a := range bySite {
			s := a.summary()
			s["id"], s["name"] = id, names[id]
			if id == "" {
				s["name"] = "Unknown host"
			} else if names[id] == "" {
				s["name"] = id
			}
			sites = append(sites, s)
		}
		sort.Slice(sites, func(i, j int) bool { return sites[i]["requests"].(int64) > sites[j]["requests"].(int64) })
		return c.ok(map[string]any{"range": c.query("range"), "start": start, "end": end, "step": rs.step, "total": total.summary(),
			"previous": map[string]any{"requests": prev.Requests, "blocked": prev.blocked(), "bytesOut": prev.BytesOut}, "series": series, "sites": sites})
	})
	m.route("GET", "/insights/routes", roleViewer, "Insights", "Totals per route of one site", func(c *ctx) error {
		rctx := c.r.Context()
		rs := parseRange(c.query("range"))
		start := time.Now().Unix() - int64(rs.dur.Seconds())
		rows, err := m.insights.QueryContext(rctx, "SELECT route, "+statCols+" FROM "+rs.table+" WHERE ts >= ? AND site = ?", start, c.query("site"))
		if err != nil {
			return err
		}
		defer rows.Close()
		by := map[string]*agg{}
		for rows.Next() {
			var route string
			a, err := scanAgg(rows, &route)
			if err != nil {
				return err
			}
			if by[route] == nil {
				by[route] = &agg{}
			}
			by[route].merge(a)
		}
		out := []map[string]any{}
		for id, a := range by {
			s := a.summary()
			s["id"] = id
			out = append(out, s)
		}
		sort.Slice(out, func(i, j int) bool { return out[i]["requests"].(int64) > out[j]["requests"].(int64) })
		return c.ok(out)
	})
	m.route("GET", "/insights/recent", roleViewer, "Insights", "Breakdown of the most recent requests the engine remembers", func(c *ctx) error {
		entries, err := m.recentLogs(c.r.Context())
		if err != nil {
			return errUnavailable("The engine is not reachable.")
		}
		site := c.query("site")
		type counter map[string]int
		paths, clients, agents, countries, referers, statuses := counter{}, counter{}, counter{}, counter{}, counter{}, counter{}
		n := 0
		var first, last time.Time
		for _, e := range entries {
			if site != "" && e.SiteID != site {
				continue
			}
			n++
			if first.IsZero() || e.Time.Before(first) {
				first = e.Time
			}
			if e.Time.After(last) {
				last = e.Time
			}
			paths[e.Host+e.Path]++
			clients[e.ClientIP]++
			if e.UserAgent != "" {
				agents[truncate(e.UserAgent, 120)]++
			}
			if e.Country != "" {
				countries[e.Country]++
			}
			if e.Referer != "" {
				referers[truncate(e.Referer, 120)]++
			}
			statuses[strconv.Itoa(e.Status)]++
		}
		top := func(cn counter, limit int) []map[string]any {
			out := make([]map[string]any, 0, len(cn))
			for k, v := range cn {
				out = append(out, map[string]any{"key": k, "count": v})
			}
			sort.Slice(out, func(i, j int) bool {
				if out[i]["count"].(int) != out[j]["count"].(int) {
					return out[i]["count"].(int) > out[j]["count"].(int)
				}
				return out[i]["key"].(string) < out[j]["key"].(string)
			})
			if len(out) > limit {
				out = out[:limit]
			}
			return out
		}
		return c.ok(map[string]any{"sample": n, "from": first, "to": last, "paths": top(paths, 10), "clients": top(clients, 10),
			"userAgents": top(agents, 10), "countries": top(countries, 20), "referers": top(referers, 10), "statuses": top(statuses, 20)})
	})
	m.route("GET", "/logs", roleViewer, "Logs", "Recent requests (live from the engine, or older ones from the log file)", func(c *ctx) error {
		rctx := c.r.Context()
		limit := c.queryInt("limit", 200, 1, 1000)
		var entries []control.LogEntry
		var err error
		if c.query("source") == "file" {
			entries, err = m.fileLogs(limit*20, 32<<20)
		} else {
			entries, err = m.recentLogs(rctx)
		}
		if err != nil {
			return errUnavailable("The log could not be read: %v", err)
		}
		site, q, ip, method := c.query("site"), strings.ToLower(c.query("q")), c.query("ip"), strings.ToUpper(c.query("method"))
		statusClass := c.query("status")
		after, _ := strconv.ParseUint(c.query("after"), 10, 64)
		shield := c.query("shield")
		out := []control.LogEntry{}
		for i := len(entries) - 1; i >= 0 && len(out) < limit; i-- {
			e := entries[i]
			if after > 0 && e.Seq <= after {
				continue
			}
			if site != "" && e.SiteID != site {
				continue
			}
			if ip != "" && e.ClientIP != ip {
				continue
			}
			if method != "" && e.Method != method {
				continue
			}
			if statusClass != "" {
				if len(statusClass) == 3 && strings.HasSuffix(statusClass, "xx") {
					if strconv.Itoa(e.Status/100) != statusClass[:1] {
						continue
					}
				} else if strconv.Itoa(e.Status) != statusClass {
					continue
				}
			}
			if shield == "any" && e.Shield == "" {
				continue
			}
			if q != "" && !strings.Contains(strings.ToLower(e.Host+e.Path+" "+e.UserAgent+" "+e.ID), q) {
				continue
			}
			out = append(out, e)
		}
		return c.ok(map[string]any{"entries": out})
	})
	m.route("GET", "/events", roleViewer, "Security events", "Stored security and system events", func(c *ctx) error {
		rctx := c.r.Context()
		limit := c.queryInt("limit", 100, 1, 500)
		where, args := []string{"1=1"}, []any{}
		for col, param := range map[string]string{"type": "type", "site": "site", "action": "action", "severity": "severity", "client_ip": "ip", "rule_id": "rule"} {
			if v := c.query(param); v != "" {
				where, args = append(where, col+" = ?"), append(args, v)
			}
		}
		if c.query("security") == "1" {
			where = append(where, "type IN ('waf','ratelimit','bot','ip','geo','auth','ban','hook','rule')")
		}
		message := "message"
		if roleRank(c.role()) < roleRank(roleOperator) { // who the visitors are is not for them
			message = "CASE WHEN type = 'auth' AND message LIKE '% may not open this' THEN 'Somebody who signed in may not open this' ELSE message END"
		}
		if v := c.query("q"); v != "" {
			where, args = append(where, "("+message+" LIKE ? OR path LIKE ? OR host LIKE ? OR request_id = ?)"), append(args, "%"+v+"%", "%"+v+"%", "%"+v+"%", v)
		}
		if v := c.queryInt("before", 0, 0, 1<<62); v > 0 {
			where, args = append(where, "id < ?"), append(args, v)
		}
		if h := c.queryInt("hours", 0, 0, 24*3650); h > 0 {
			where, args = append(where, "time >= ?"), append(args, time.Now().Add(-time.Duration(h)*time.Hour).Unix())
		}
		rows, err := m.insights.QueryContext(rctx, `SELECT id, time, type, action, severity, site, route, host, path, method, request_id, client_ip, country, rule_id, `+message+`
			FROM events WHERE `+strings.Join(where, " AND ")+" ORDER BY id DESC LIMIT ?", append(args, limit)...)
		if err != nil {
			return err
		}
		defer rows.Close()
		names := m.siteNames(rctx)
		out := []map[string]any{}
		for rows.Next() {
			var id, t int64
			var typ, action, sev, site, route, host, path, method, rid, ip, country, rule, msg string
			rows.Scan(&id, &t, &typ, &action, &sev, &site, &route, &host, &path, &method, &rid, &ip, &country, &rule, &msg)
			out = append(out, map[string]any{"id": id, "time": time.Unix(t, 0).UTC(), "type": typ, "action": action, "severity": sev, "siteId": site,
				"siteName": names[site], "routeId": route, "host": host, "path": path, "method": method, "requestId": rid, "clientIp": ip,
				"country": country, "ruleId": rule, "message": msg})
		}
		return c.ok(out)
	})
	m.route("GET", "/insights/security", roleViewer, "Insights", "Security events grouped by type, rule and client", func(c *ctx) error {
		rctx := c.r.Context()
		hours := c.queryInt("hours", 24, 1, 24*90)
		since := time.Now().Add(-time.Duration(hours) * time.Hour).Unix()
		where, args := "time >= ? AND type IN ('waf','ratelimit','bot','ip','geo','auth','ban','hook','rule')", []any{since}
		if v := c.query("site"); v != "" {
			where, args = where+" AND site = ?", append(args, v)
		}
		group := func(col string, limit int) []map[string]any {
			out := []map[string]any{}
			rows, err := m.insights.QueryContext(rctx, "SELECT "+col+", COUNT(*) n FROM events WHERE "+where+" AND "+col+" <> '' GROUP BY "+col+" ORDER BY n DESC LIMIT ?", append(args, limit)...)
			if err != nil {
				return out
			}
			defer rows.Close()
			for rows.Next() {
				var k string
				var n int
				rows.Scan(&k, &n)
				out = append(out, map[string]any{"key": k, "count": n})
			}
			return out
		}
		// The addresses come with the country of their latest event, for the flag beside them.
		clients := []map[string]any{}
		if rows, err := m.insights.QueryContext(rctx, "SELECT client_ip, COUNT(*) AS n, country, MAX(id) FROM events WHERE "+where+" AND client_ip <> '' GROUP BY client_ip ORDER BY n DESC LIMIT 15", args...); err == nil {
			for rows.Next() {
				var ip, country string
				var n int
				var latest int64
				rows.Scan(&ip, &n, &country, &latest)
				clients = append(clients, map[string]any{"key": ip, "count": n, "country": country})
			}
			rows.Close()
		}
		step := int64(3600)
		if hours <= 6 {
			step = 300
		} else if hours > 24*7 {
			step = 86400
		}
		series := []map[string]any{}
		rows, err := m.insights.QueryContext(rctx, "SELECT time - time % ? AS b, action, COUNT(*) FROM events WHERE "+where+" GROUP BY b, action ORDER BY b",
			append([]any{step}, args...)...)
		if err == nil {
			pts := map[int64]map[string]int{}
			for rows.Next() {
				var b int64
				var action string
				var n int
				rows.Scan(&b, &action, &n)
				if pts[b] == nil {
					pts[b] = map[string]int{}
				}
				pts[b][action] += n
			}
			rows.Close()
			for ts := since - since%step; ts <= time.Now().Unix(); ts += step {
				series = append(series, map[string]any{"ts": ts, "blocked": pts[ts]["block"], "detected": pts[ts]["detect"] + pts[ts]["log"]})
			}
		}
		var total int
		m.insights.QueryRowContext(rctx, "SELECT COUNT(*) FROM events WHERE "+where, args...).Scan(&total)
		return c.ok(map[string]any{"hours": hours, "total": total, "step": step, "series": series, "types": group("type", 10),
			"rules": group("rule_id", 15), "clients": clients, "countries": group("country", 20), "paths": group("path", 15)})
	})
}

func (m *Manager) siteNames(ctx context.Context) map[string]string {
	out := map[string]string{}
	rows, err := m.db.QueryContext(ctx, "SELECT kind, id, name FROM resources WHERE kind IN ('site', 'redirect')")
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var kind, id, name string
		rows.Scan(&kind, &id, &name)
		if kind == kindRedirect {
			id = "redirect-" + id
		}
		out[id] = name
	}
	return out
}

// recentLogs returns what the engine keeps in memory, oldest first.
func (m *Manager) recentLogs(ctx context.Context) ([]control.LogEntry, error) {
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	resp, err := m.engine.Logs(cctx, 0, 5000)
	if err != nil {
		return nil, err
	}
	return resp.Entries, nil
}

// fileLogs reads the tail of the engine's access log file, oldest first.
func (m *Manager) fileLogs(maxLines int, maxBytes int64) ([]control.LogEntry, error) {
	if m.opt.LogDir == "" {
		return nil, fmt.Errorf("the log folder is not available to the console")
	}
	f, err := os.Open(filepath.Join(m.opt.LogDir, "access.log"))
	if err != nil {
		if os.IsNotExist(err) {
			return []control.LogEntry{}, nil
		}
		return nil, err
	}
	defer f.Close()
	if fi, err := f.Stat(); err == nil && fi.Size() > maxBytes {
		f.Seek(fi.Size()-maxBytes, io.SeekStart)
	}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	out := []control.LogEntry{}
	for sc.Scan() {
		var e control.LogEntry
		if json.Unmarshal(sc.Bytes(), &e) == nil && !e.Time.IsZero() {
			out = append(out, e)
		}
	}
	if len(out) > maxLines {
		out = out[len(out)-maxLines:]
	}
	return out, nil
}

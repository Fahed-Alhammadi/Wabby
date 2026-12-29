package manager

import (
	"context"
	"strconv"
	"strings"
	"time"
)

// Top lists (pages, visitors, countries, browsers, referrers, status codes) used to come only
// from the requests the engine holds in memory, so a restart emptied them. The collector now
// counts every request it reads from the engine into hourly rows in the traffic database.

// topKeep is how many keys one hour keeps per website and kind once the hour is over. Scans
// and bots make thousands of different paths; the long tail says nothing and only takes room.
const topKeep = 200

var topKinds = []string{"path", "client", "agent", "country", "referer", "status"}

type topKey struct {
	ts         int64
	site, kind string
	key        string
}

// collectTop reads the requests the engine logged since the last call and adds them up per
// hour. The cursor holds the engine run, the sequence number and the latest time of a request
// counted. Within a run the sequence number is enough. The time is when a request began, and a slow one
// is logged after newer ones, so it only tells which entries a restarted engine read back from its file.
func (m *Manager) collectTop(ctx, cctx context.Context, run string) {
	var seq uint64
	var last, before int64
	if parts := strings.SplitN(m.cursor(ctx, "top"), "|", 3); len(parts) == 3 {
		last, _ = strconv.ParseInt(parts[2], 10, 64)
		if parts[0] == run {
			seq, _ = strconv.ParseUint(parts[1], 10, 64)
		} else {
			before = last
		}
	}
	// The engine answers with the newest entries when there are more than the limit, so ask for
	// more than its buffer holds: every entry since the cursor comes back in one answer.
	{
		resp, err := m.engine.Logs(cctx, seq, 5000)
		if err != nil || len(resp.Entries) == 0 {
			return
		}
		counts := map[topKey]int64{}
		for _, e := range resp.Entries {
			if e.Seq > seq {
				seq = e.Seq
			}
			t := e.Time.UnixNano()
			if t <= before {
				continue
			}
			last = max(last, t)
			hour := e.Time.Unix() - e.Time.Unix()%3600
			add := func(kind, key string) {
				if key != "" {
					counts[topKey{hour, e.SiteID, kind, key}]++
				}
			}
			add("path", truncate(e.Host+e.Path, 300))
			add("client", e.ClientIP)
			add("agent", truncate(e.UserAgent, 120))
			add("country", e.Country)
			add("referer", truncate(e.Referer, 120))
			add("status", strconv.Itoa(e.Status))
		}
		tx, err := m.insights.BeginTx(ctx, nil)
		if err != nil {
			return
		}
		for k, n := range counts {
			tx.ExecContext(ctx, `INSERT INTO top_hour (ts, site, kind, key, count) VALUES (?, ?, ?, ?, ?)
				ON CONFLICT(ts, site, kind, key) DO UPDATE SET count = count + excluded.count`, k.ts, k.site, k.kind, k.key, n)
		}
		m.setCursor(ctx, tx, "top", run+"|"+strconv.FormatUint(seq, 10)+"|"+strconv.FormatInt(last, 10))
		tx.Commit()
	}
}

// trimTopLists keeps the most frequent keys of every finished hour.
func (m *Manager) trimTopLists(ctx context.Context) {
	done := time.Now().Unix() - time.Now().Unix()%3600
	m.insights.ExecContext(ctx, `DELETE FROM top_hour WHERE ts < ? AND (ts, site, kind, key) IN (
		SELECT ts, site, kind, key FROM (SELECT ts, site, kind, key, ROW_NUMBER() OVER (PARTITION BY ts, site, kind ORDER BY count DESC, key) AS n
		FROM top_hour WHERE ts < ?) WHERE n > ?)`, done, done, topKeep)
}

func (m *Manager) topRoutes() {
	m.route("GET", "/insights/top", roleViewer, "Insights", "Most frequent pages, visitors, countries, browsers, referrers and status codes in a period", func(c *ctx) error {
		rs := parseRange(c.query("range"))
		now := time.Now().Unix()
		from := now - int64(rs.dur/time.Second)
		from -= from % 3600 // whole hours: the lists are kept per hour
		site := c.query("site")
		where := "ts >= ? AND kind = ?"
		args := func(kind string) []any {
			if site != "" {
				return []any{from, kind, site}
			}
			return []any{from, kind}
		}
		if site != "" {
			where += " AND site = ?"
		}
		out := map[string]any{"from": time.Unix(from, 0).UTC(), "to": time.Unix(now, 0).UTC()}
		names := map[string]string{"path": "paths", "client": "clients", "agent": "userAgents", "country": "countries", "referer": "referers", "status": "statuses"}
		limits := map[string]int{"path": 10, "client": 10, "agent": 10, "country": 20, "referer": 10, "status": 20}
		for _, kind := range topKinds {
			rows, err := m.insights.QueryContext(c.r.Context(), "SELECT key, SUM(count) AS n FROM top_hour WHERE "+where+
				" GROUP BY key ORDER BY n DESC, key LIMIT "+strconv.Itoa(limits[kind]), args(kind)...)
			if err != nil {
				return err
			}
			list := []map[string]any{}
			for rows.Next() {
				var k string
				var n int64
				if rows.Scan(&k, &n) == nil {
					list = append(list, map[string]any{"key": k, "count": n})
				}
			}
			rows.Close()
			out[names[kind]] = list
		}
		// The country of each visitor address, for the flag beside it. Without the engine there is none.
		clients := out["clients"].([]map[string]any)
		ips := make([]string, len(clients))
		for i, x := range clients {
			ips[i], x["country"] = x["key"].(string), ""
		}
		ectx, cancel := context.WithTimeout(c.r.Context(), 3*time.Second)
		defer cancel()
		if found, err := m.engine.Countries(ectx, ips); err == nil {
			for i, x := range clients {
				x["country"] = found[ips[i]]
			}
		}
		// Every request has a status code, so their sum is the number of requests counted.
		var total int64
		m.insights.QueryRowContext(c.r.Context(), "SELECT COALESCE(SUM(count), 0) FROM top_hour WHERE "+where, args("status")...).Scan(&total)
		out["sample"] = total
		return c.ok(out)
	})
}

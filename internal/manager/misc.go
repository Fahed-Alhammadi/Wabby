package manager

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

// ---- audit ----

func (m *Manager) auditRaw(ctx context.Context, actor, actorID, ip, action, kind, id, name, result, detail string) {
	_, err := m.db.ExecContext(ctx, `INSERT INTO audit_events (time, actor, actor_id, ip, action, object_kind, object_id, object_name, result, detail)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, now(), truncate(actor, 100), actorID, ip, action, kind, id, truncate(name, 200), result, truncate(detail, 1000))
	if err != nil {
		m.log.Error("audit event could not be written", "action", action, "error", err.Error())
	}
}

func (c *ctx) audit(action, kind, id, name, detail string) {
	actorID := ""
	if c.user != nil {
		actorID = c.user.ID
	}
	c.m.auditRaw(context.WithoutCancel(c.r.Context()), c.actor(), actorID, c.ip, action, kind, id, name, "ok", detail)
}

func (m *Manager) miscRoutes() {
	m.route("GET", "/audit", roleAdmin, "Audit", "Who changed what", func(c *ctx) error {
		limit, offset := c.queryInt("limit", 100, 1, 500), c.queryInt("offset", 0, 0, 1<<30)
		where, args := []string{"1=1"}, []any{}
		if v := c.query("actor"); v != "" {
			where, args = append(where, "actor LIKE ?"), append(args, "%"+v+"%")
		}
		if v := c.query("action"); v != "" {
			where, args = append(where, "action LIKE ?"), append(args, v+"%")
		}
		// area: one or more action groups, separated by commas. "site" matches site.create and
		// site.update, but not another group whose name only starts with the same letters.
		if v := c.query("area"); v != "" {
			any := []string{"0 = 1"} // a name that is not a group matches nothing
			for _, a := range strings.Split(v, ",") {
				if a = strings.TrimSpace(a); a != "" && !strings.ContainsAny(a, "%_") {
					any, args = append(any, "action = ? OR action LIKE ?"), append(args, a, a+".%")
				}
			}
			where = append(where, "("+strings.Join(any, " OR ")+")")
		}
		if v := c.query("q"); v != "" {
			where, args = append(where, "(detail LIKE ? OR object_name LIKE ?)"), append(args, "%"+v+"%", "%"+v+"%")
		}
		var total int
		m.db.QueryRowContext(c.r.Context(), "SELECT COUNT(*) FROM audit_events WHERE "+strings.Join(where, " AND "), args...).Scan(&total)
		rows, err := m.db.QueryContext(c.r.Context(), `SELECT id, time, actor, ip, action, object_kind, object_id, object_name, result, detail
			FROM audit_events WHERE `+strings.Join(where, " AND ")+" ORDER BY id DESC LIMIT ? OFFSET ?", append(args, limit, offset)...)
		if err != nil {
			return err
		}
		defer rows.Close()
		items := []map[string]any{}
		for rows.Next() {
			var id int64
			var t, actor, ip, action, kind, oid, name, result, detail string
			rows.Scan(&id, &t, &actor, &ip, &action, &kind, &oid, &name, &result, &detail)
			items = append(items, map[string]any{"id": id, "time": t, "actor": actor, "ip": ip, "action": action, "objectKind": kind,
				"objectId": oid, "objectName": name, "result": result, "detail": detail})
		}
		return c.ok(map[string]any{"items": items, "total": total})
	})
	m.route("GET", "/jobs", roleViewer, "Jobs", "Background jobs", func(c *ctx) error {
		rows, err := m.db.QueryContext(c.r.Context(), "SELECT "+jobCols+" FROM jobs ORDER BY created_at DESC LIMIT ?", c.queryInt("limit", 50, 1, 200))
		if err != nil {
			return err
		}
		defer rows.Close()
		out := []*Job{}
		for rows.Next() {
			j, err := scanJob(rows)
			if err != nil {
				return err
			}
			j.Log = ""
			out = append(out, j)
		}
		return c.ok(out)
	})
	m.route("GET", "/jobs/{id}", roleViewer, "Jobs", "One background job with its log", func(c *ctx) error {
		j, err := scanJob(m.db.QueryRowContext(c.r.Context(), "SELECT "+jobCols+" FROM jobs WHERE id = ?", c.param("id")))
		if err != nil {
			return errMissing
		}
		return c.ok(j)
	})
	m.route("GET", "/stream", roleAny, "System", "Live updates (server-sent events)", m.hStream)
	m.route("GET", "/openapi.json", rolePublic, "System", "This API as an OpenAPI document", func(c *ctx) error { return c.ok(m.openAPI()) })
	m.mux.HandleFunc("GET /api/healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := m.db.PingContext(r.Context()); err != nil {
			http.Error(w, "database unavailable", 503)
			return
		}
		w.Write([]byte("ok\n"))
	})
}

// ---- live updates ----

type hub struct {
	mu      sync.Mutex
	clients map[chan []byte]bool
}

func newHub() *hub { return &hub{clients: map[chan []byte]bool{}} }

// publish tells every open page that something changed. A page that is too slow misses the
// message instead of holding the console back; it catches up on its next poll.
func (h *hub) publish(event string, data any) {
	b, _ := json.Marshal(data)
	msg := []byte(fmt.Sprintf("event: %s\ndata: %s\n\n", event, b))
	h.mu.Lock()
	for ch := range h.clients {
		select {
		case ch <- msg:
		default:
		}
	}
	h.mu.Unlock()
}

func (h *hub) closeAll() {
	h.mu.Lock()
	for ch := range h.clients {
		close(ch)
		delete(h.clients, ch)
	}
	h.mu.Unlock()
}

func (m *Manager) hStream(c *ctx) error {
	fl, ok := c.w.(http.Flusher)
	if !ok {
		return errBad("Streaming is not supported on this connection.")
	}
	ch := make(chan []byte, 32)
	m.hub.mu.Lock()
	if len(m.hub.clients) >= 200 {
		m.hub.mu.Unlock()
		return errUnavailable("Too many open pages.")
	}
	m.hub.clients[ch] = true
	m.hub.mu.Unlock()
	defer func() {
		m.hub.mu.Lock()
		delete(m.hub.clients, ch)
		m.hub.mu.Unlock()
	}()
	// The list of trusted networks may have changed since the check, before this page was counted.
	if why := m.refuses(c.r); why != "" {
		return &apiError{Status: 403, Code: "network", Message: why}
	}
	if m.addressClosed(c.r) {
		return errMissing
	}
	c.w.Header().Set("Content-Type", "text/event-stream")
	c.w.Header().Set("Cache-Control", "no-store")
	c.w.Header().Set("X-Accel-Buffering", "no")
	c.w.WriteHeader(200)
	c.w.Write([]byte(": connected\n\n"))
	fl.Flush()
	beat := time.NewTicker(20 * time.Second)
	defer beat.Stop()
	for {
		select {
		case <-c.r.Context().Done():
			return nil
		case <-m.ctx.Done():
			return nil
		case msg, ok := <-ch:
			if !ok {
				return nil
			}
			c.w.Write(msg)
			fl.Flush()
		case <-beat.C:
			c.w.Write([]byte(": ping\n\n"))
			fl.Flush()
		}
	}
}

// ---- background jobs ----

// Job is a long task (issuing a certificate, a backup, a deployment) with visible progress.
type Job struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"`
	Status     string `json:"status"` // queued, running, done, failed
	Progress   int    `json:"progress"`
	Message    string `json:"message"`
	Log        string `json:"log,omitempty"`
	TargetID   string `json:"targetId"`
	Author     string `json:"author"`
	CreatedAt  string `json:"createdAt"`
	StartedAt  string `json:"startedAt"`
	FinishedAt string `json:"finishedAt"`
}

const jobCols = "id, kind, status, progress, message, log, target_id, author, created_at, started_at, finished_at"

func scanJob(row interface{ Scan(...any) error }) (*Job, error) {
	var j Job
	err := row.Scan(&j.ID, &j.Kind, &j.Status, &j.Progress, &j.Message, &j.Log, &j.TargetID, &j.Author, &j.CreatedAt, &j.StartedAt, &j.FinishedAt)
	return &j, err
}

type jobRun struct {
	m   *Manager
	id  string
	mu  sync.Mutex
	log strings.Builder
}

// logf adds a line to the job's log. Callers must never pass secrets.
func (j *jobRun) logf(format string, a ...any) {
	j.mu.Lock()
	if j.log.Len() < 256<<10 {
		fmt.Fprintf(&j.log, "%s  %s\n", time.Now().UTC().Format("15:04:05"), fmt.Sprintf(format, a...))
	}
	text := j.log.String()
	j.mu.Unlock()
	j.m.db.Exec("UPDATE jobs SET log = ? WHERE id = ?", text, j.id)
}

func (j *jobRun) progress(pct int, msg string) {
	j.m.db.Exec("UPDATE jobs SET progress = ?, message = ? WHERE id = ?", pct, msg, j.id)
	j.m.hub.publish("job", map[string]any{"id": j.id, "progress": pct, "message": msg, "status": "running"})
}

// startJob records a job and runs it in the background. The same idempotency key returns the
// job that already exists instead of starting a second one.
func (m *Manager) startJob(kind, target, author, idem string, fn func(ctx context.Context, j *jobRun) error) (*Job, error) {
	id, t := newID(), now()
	var key any
	if idem != "" {
		key = idem
	}
	_, err := m.db.Exec(`INSERT INTO jobs (id, kind, status, target_id, author, idempotency_key, created_at, started_at)
		VALUES (?, ?, 'running', ?, ?, ?, ?, ?)`, id, kind, target, author, key, t, t)
	if isUnique(err) {
		return scanJob(m.db.QueryRow("SELECT "+jobCols+" FROM jobs WHERE idempotency_key = ?", idem))
	}
	if err != nil {
		return nil, err
	}
	run := &jobRun{m: m, id: id}
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		var err error
		func() {
			defer func() {
				if p := recover(); p != nil {
					err = fmt.Errorf("internal error: %v", p)
				}
			}()
			err = fn(m.ctx, run)
		}()
		status, msg := "done", "Finished"
		if err != nil {
			status, msg = "failed", err.Error()
			run.logf("Failed: %s", err.Error())
		}
		m.db.Exec("UPDATE jobs SET status = ?, message = ?, progress = CASE WHEN ? = 'done' THEN 100 ELSE progress END, finished_at = ? WHERE id = ?",
			status, truncate(msg, 500), status, now(), id)
		m.hub.publish("job", map[string]any{"id": id, "status": status, "message": msg, "kind": kind, "targetId": target})
	}()
	return &Job{ID: id, Kind: kind, Status: "running", TargetID: target, Author: author, CreatedAt: t, StartedAt: t}, nil
}

// endCutJobs ends the jobs that were running when the console stopped, or when the backup was made that is now
// restored. Nothing else ends them, and as long as one runs, another of its kind does not start. A certificate waits
// a while before it is requested again, so that a server that keeps restarting does not use up the authority's limits.
func (m *Manager) endCutJobs() {
	later := time.Now().Add(5 * time.Minute).UTC().Format(time.RFC3339Nano)
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`UPDATE certificates SET next_attempt = ? WHERE source = 'acme' AND (status = 'issuing' OR id IN
			(SELECT target_id FROM jobs WHERE kind = 'certificate.issue' AND status = 'running'))`, []any{later}},
		{"UPDATE certificates SET status = 'pending' WHERE status = 'issuing'", nil},
		{"UPDATE jobs SET status = 'failed', message = 'Wabby stopped before this was finished.', finished_at = ? WHERE status = 'running'", []any{now()}},
	} {
		if _, err := m.db.Exec(q.sql, q.args...); err != nil {
			m.log.Error("cannot end the jobs that were cut off", "error", err.Error())
			return
		}
	}
}

// housekeeping removes what the retention settings say is too old.
func (m *Manager) housekeeping(ctx context.Context) {
	st := m.settings(ctx)
	cut := func(days int) string { return time.Now().AddDate(0, 0, -days).UTC().Format(time.RFC3339Nano) }
	m.db.ExecContext(ctx, "DELETE FROM sessions WHERE expires_at < ?", now())
	m.db.ExecContext(ctx, "DELETE FROM audit_events WHERE time < ?", cut(st.Retention.AuditDays))
	m.db.ExecContext(ctx, "DELETE FROM sign_in_addresses WHERE last_seen < ?", cut(signInMemoryDays))
	m.db.ExecContext(ctx, "DELETE FROM jobs WHERE created_at < ?", cut(30))
	m.db.ExecContext(ctx, "DELETE FROM notifications WHERE time < ?", cut(90))
	m.db.ExecContext(ctx, "DELETE FROM deliveries WHERE time < ?", cut(30))
	m.db.ExecContext(ctx, "DELETE FROM webhook_deliveries WHERE time < ?", cut(7))
	m.insights.ExecContext(ctx, "DELETE FROM stats_minute WHERE ts < ?", time.Now().AddDate(0, 0, -st.Retention.MinuteDays).Unix())
	m.insights.ExecContext(ctx, "DELETE FROM stats_hour WHERE ts < ?", time.Now().AddDate(0, 0, -st.Retention.HourDays).Unix())
	m.insights.ExecContext(ctx, "DELETE FROM events WHERE time < ?", time.Now().AddDate(0, 0, -st.Retention.EventDays).Unix())
	m.insights.ExecContext(ctx, "DELETE FROM top_hour WHERE ts < ?", time.Now().AddDate(0, 0, -st.Retention.TopDays).Unix())
	m.trimTopLists(ctx)
	m.scheduledBackup(ctx, st)
	m.removeUnusedSiteFolders(ctx)
	if m.freeFolderNames(ctx) {
		m.reapply(ctx)
	}
}

// openAPI describes every registered endpoint.
func (m *Manager) openAPI() map[string]any {
	paths := map[string]any{}
	for _, r := range m.routes {
		p := "/api/v1" + r.Path
		item, _ := paths[p].(map[string]any)
		if item == nil {
			item = map[string]any{}
			paths[p] = item
		}
		op := map[string]any{"summary": r.Summary, "tags": []string{r.Tag},
			"responses": map[string]any{"200": map[string]any{"description": "Success"}, "default": map[string]any{"description": "Error",
				"content": map[string]any{"application/json": map[string]any{"schema": map[string]any{"$ref": "#/components/schemas/Error"}}}}}}
		if r.Role != rolePublic {
			op["security"] = []any{map[string]any{"session": []string{}}, map[string]any{"token": []string{}}}
			op["x-min-role"] = r.Role
		}
		var params []any
		for _, seg := range strings.Split(r.Path, "/") {
			if strings.HasPrefix(seg, "{") {
				params = append(params, map[string]any{"name": strings.Trim(seg, "{}."), "in": "path", "required": true, "schema": map[string]any{"type": "string"}})
			}
		}
		if params != nil {
			op["parameters"] = params
		}
		if r.Method == "POST" || r.Method == "PUT" {
			op["requestBody"] = map[string]any{"content": map[string]any{"application/json": map[string]any{"schema": map[string]any{"type": "object"}}}}
		}
		item[strings.ToLower(r.Method)] = op
	}
	return map[string]any{"openapi": "3.0.3",
		"info": map[string]any{"title": "Wabby console API", "version": versionString(),
			"description": "Sign in to get a session cookie and send its CSRF token in X-CSRF-Token on writes, or send an API token as a Bearer token."},
		"paths": paths,
		"components": map[string]any{
			"securitySchemes": map[string]any{"session": map[string]any{"type": "apiKey", "in": "cookie", "name": m.sessionCookie()},
				"token": map[string]any{"type": "http", "scheme": "bearer"}},
			"schemas": map[string]any{"Error": map[string]any{"type": "object", "properties": map[string]any{"error": map[string]any{"type": "object",
				"properties": map[string]any{"code": map[string]any{"type": "string"}, "message": map[string]any{"type": "string"},
					"fields": map[string]any{"type": "array", "items": map[string]any{"type": "object"}}}}}}}}}
}

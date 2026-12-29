package manager

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/smtp"
	"strings"
	"syscall"
	"time"
)

func severityRank(s string) int {
	switch s {
	case "critical":
		return 3
	case "warning":
		return 2
	}
	return 1
}

// notify records something the administrator should know and queues it for every channel that
// wants it. dedupe, when set, suppresses the same message for six hours.
func (m *Manager) notify(ctx context.Context, severity, kind, title, body, dedupe string) {
	ctx = context.WithoutCancel(ctx)
	if dedupe != "" {
		var n int
		m.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM notifications WHERE dedupe = ? AND time > ?", dedupe,
			time.Now().Add(-6*time.Hour).UTC().Format(time.RFC3339Nano)).Scan(&n)
		if n > 0 {
			return
		}
	}
	t := now()
	if _, err := m.db.ExecContext(ctx, "INSERT INTO notifications (time, severity, kind, title, body, dedupe) VALUES (?, ?, ?, ?, ?, ?)",
		t, severity, kind, truncate(title, 200), truncate(body, 2000), dedupe); err != nil {
		m.log.Error("notification could not be stored", "error", err.Error())
		return
	}
	m.hub.publish("notification", map[string]any{"severity": severity, "kind": kind, "title": title})
	channels, err := listRes[ChannelRes](m, ctx, kindChannel)
	if err != nil {
		return
	}
	for _, ch := range channels {
		if !ch.Enabled || severityRank(severity) < severityRank(ch.MinSeverity) {
			continue
		}
		if len(ch.Kinds) > 0 {
			match := false
			for _, k := range ch.Kinds {
				match = match || k == kind
			}
			if !match {
				continue
			}
		}
		m.db.ExecContext(ctx, `INSERT INTO deliveries (time, channel_id, channel_name, kind, title, body, severity, status, next_attempt)
			VALUES (?, ?, ?, ?, ?, ?, ?, 'pending', ?)`, t, ch.ID, ch.Name, kind, truncate(title, 200), truncate(body, 2000), severity, t)
	}
}

// deliveryTick sends queued messages. A failed one is retried up to five times with growing pauses.
func (m *Manager) deliveryTick(ctx context.Context) {
	rows, err := m.db.QueryContext(ctx, `SELECT id, channel_id, kind, title, body, severity, attempts FROM deliveries
		WHERE status = 'pending' AND next_attempt <= ? ORDER BY id LIMIT 20`, now())
	if err != nil {
		return
	}
	type item struct {
		id                              int64
		channel, kind, title, body, sev string
		attempts                        int
	}
	var items []item
	for rows.Next() {
		var it item
		rows.Scan(&it.id, &it.channel, &it.kind, &it.title, &it.body, &it.sev, &it.attempts)
		items = append(items, it)
	}
	rows.Close()
	for _, it := range items {
		ch, err := loadRes[ChannelRes](m, ctx, kindChannel, it.channel)
		if err != nil {
			m.db.ExecContext(ctx, "UPDATE deliveries SET status = 'failed', error = 'The channel was deleted.' WHERE id = ?", it.id)
			continue
		}
		err = m.send(ctx, ch, it.sev, it.kind, it.title, it.body)
		switch {
		case err == nil:
			m.db.ExecContext(ctx, "UPDATE deliveries SET status = 'sent', attempts = attempts + 1, error = '' WHERE id = ?", it.id)
		case it.attempts+1 >= 5:
			m.db.ExecContext(ctx, "UPDATE deliveries SET status = 'failed', attempts = attempts + 1, error = ? WHERE id = ?", truncate(err.Error(), 500), it.id)
		default:
			next := time.Now().Add(time.Duration(1<<it.attempts) * time.Minute).UTC().Format(time.RFC3339Nano)
			m.db.ExecContext(ctx, "UPDATE deliveries SET attempts = attempts + 1, next_attempt = ?, error = ? WHERE id = ?", next, truncate(err.Error(), 500), it.id)
		}
	}
}

func (m *Manager) send(ctx context.Context, ch *ChannelRes, severity, kind, title, body string) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	switch ch.Type {
	case "smtp":
		return m.sendSMTP(ctx, ch, severity, title, body)
	case "ntfy":
		token, _ := m.unseal(ch.Ntfy.Token)
		req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(ch.Ntfy.URL, "/")+"/"+ch.Ntfy.Topic, strings.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("Title", mime.QEncoding.Encode("utf-8", title))
		req.Header.Set("Tags", "wabby,"+kind)
		req.Header.Set("Priority", map[string]string{"critical": "5", "warning": "4"}[severity])
		if req.Header.Get("Priority") == "" {
			req.Header.Set("Priority", "3")
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		return doSend(req)
	case "webhook":
		secret, _ := m.unseal(ch.Webhook.Secret)
		payload, _ := json.Marshal(map[string]any{"source": "wabby", "severity": severity, "kind": kind, "title": title, "body": body,
			"text": title + "\n" + body, "time": time.Now().UTC()})
		req, err := http.NewRequestWithContext(ctx, "POST", ch.Webhook.URL, bytes.NewReader(payload))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "wabby")
		if secret != "" {
			mac := hmac.New(sha256.New, []byte(secret))
			mac.Write(payload)
			req.Header.Set("X-Wabby-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
		}
		return doSend(req)
	}
	return fmt.Errorf("unknown channel type %q", ch.Type)
}

var sendClient = &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func doSend(req *http.Request) error {
	resp, err := sendClient.Do(req)
	if err != nil {
		return sanitizeNetErr(err)
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("the server answered %s", resp.Status)
	}
	return nil
}

// sanitizeNetErr drops the URL from an error, since webhook addresses often carry a secret.
func sanitizeNetErr(err error) error {
	s := err.Error()
	if i := strings.LastIndex(s, ": "); i >= 0 && strings.Contains(s[:i], "http") {
		return fmt.Errorf("request failed: %s", s[i+2:])
	}
	return err
}

func (m *Manager) sendSMTP(ctx context.Context, ch *ChannelRes, severity, title, body string) error {
	s := ch.SMTP
	password, _ := m.unseal(s.Password)
	addr := net.JoinHostPort(s.Host, fmt.Sprint(s.Port))
	d := net.Dialer{Timeout: 10 * time.Second}
	var conn net.Conn
	var err error
	tlsCfg := &tls.Config{ServerName: s.Host, MinVersion: tls.VersionTLS12}
	if s.Security == "tls" {
		conn, err = tls.DialWithDialer(&d, "tcp", addr, tlsCfg)
	} else {
		conn, err = d.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("cannot connect to the mail server: %v", err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(20 * time.Second))
	cl, err := smtp.NewClient(conn, s.Host)
	if err != nil {
		return err
	}
	defer cl.Close()
	if s.Security == "starttls" {
		if ok, _ := cl.Extension("STARTTLS"); !ok {
			return fmt.Errorf("the mail server does not offer STARTTLS; choose another security setting")
		}
		if err := cl.StartTLS(tlsCfg); err != nil {
			return err
		}
	}
	if s.Username != "" {
		if s.Security == "none" && !isLoopbackHost(s.Host) {
			return fmt.Errorf("refusing to send the mail password without encryption; choose STARTTLS or TLS")
		}
		if err := cl.Auth(plainAuth{s.Username, password}); err != nil {
			return fmt.Errorf("the mail server rejected the sign-in: %v", err)
		}
	}
	if err := cl.Mail(s.From); err != nil {
		return err
	}
	for _, to := range s.To {
		if err := cl.Rcpt(to); err != nil {
			return err
		}
	}
	w, err := cl.Data()
	if err != nil {
		return err
	}
	clean := func(v string) string { return strings.NewReplacer("\r", " ", "\n", " ").Replace(v) }
	subject := title
	if severity != "" { // an alert; mail to visitors is none
		subject = "[Wabby " + severity + "] " + title
	}
	msg := "From: Wabby <" + s.From + ">\r\nTo: " + strings.Join(s.To, ", ") + "\r\nSubject: " +
		mime.QEncoding.Encode("utf-8", clean(subject)) + "\r\nDate: " + time.Now().Format(time.RFC1123Z) +
		"\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\nAuto-Submitted: auto-generated\r\n\r\n" +
		strings.ReplaceAll(strings.ReplaceAll(title+"\n\n"+body, "\r\n", "\n"), "\n", "\r\n") + "\r\n"
	if _, err := w.Write([]byte(msg)); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return cl.Quit()
}

// plainAuth is PLAIN authentication. Encryption is checked by the caller, because the standard
// library's check does not know about connections that were TLS from the start.
type plainAuth struct{ user, pass string }

func (a plainAuth) Start(*smtp.ServerInfo) (string, []byte, error) {
	return "PLAIN", []byte("\x00" + a.user + "\x00" + a.pass), nil
}
func (a plainAuth) Next([]byte, bool) ([]byte, error) { return nil, nil }

func isLoopbackHost(h string) bool {
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

func (m *Manager) notifyRoutes() {
	m.route("GET", "/notifications", roleViewer, "Notifications", "Recent notifications", func(c *ctx) error {
		rows, err := m.db.QueryContext(c.r.Context(), "SELECT id, time, severity, kind, title, body, read FROM notifications ORDER BY id DESC LIMIT ?",
			c.queryInt("limit", 50, 1, 200))
		if err != nil {
			return err
		}
		defer rows.Close()
		items := []map[string]any{}
		for rows.Next() {
			var id int64
			var t, sev, kind, title, body string
			var read bool
			rows.Scan(&id, &t, &sev, &kind, &title, &body, &read)
			items = append(items, map[string]any{"id": id, "time": t, "severity": sev, "kind": kind, "title": title, "body": body, "read": read})
		}
		var unread int
		m.db.QueryRowContext(c.r.Context(), "SELECT COUNT(*) FROM notifications WHERE read = 0").Scan(&unread)
		return c.ok(map[string]any{"items": items, "unread": unread})
	})
	m.route("POST", "/notifications/read", roleViewer, "Notifications", "Mark all notifications as read", func(c *ctx) error {
		m.db.ExecContext(c.r.Context(), "UPDATE notifications SET read = 1 WHERE read = 0")
		return c.noContent()
	})
	m.route("GET", "/deliveries", roleAdmin, "Notifications", "What was sent to which channel", func(c *ctx) error {
		rows, err := m.db.QueryContext(c.r.Context(), `SELECT id, time, channel_name, kind, title, severity, status, attempts, error
			FROM deliveries ORDER BY id DESC LIMIT ?`, c.queryInt("limit", 50, 1, 200))
		if err != nil {
			return err
		}
		defer rows.Close()
		out := []map[string]any{}
		for rows.Next() {
			var id int64
			var attempts int
			var t, ch, kind, title, sev, status, e string
			rows.Scan(&id, &t, &ch, &kind, &title, &sev, &status, &attempts, &e)
			out = append(out, map[string]any{"id": id, "time": t, "channel": ch, "kind": kind, "title": title, "severity": sev, "status": status,
				"attempts": attempts, "error": e})
		}
		return c.ok(out)
	})
	m.route("POST", "/channels/{id}/test", roleAdmin, "Notification channel", "Send a test message now", func(c *ctx) error {
		ch, err := loadRes[ChannelRes](m, c.r.Context(), kindChannel, c.param("id"))
		if err != nil {
			return err
		}
		if err := m.send(c.r.Context(), ch, "info", "test", "Test message from Wabby", "If you can read this, the channel \""+ch.Name+"\" works."); err != nil {
			return &apiError{Status: 502, Code: "delivery_failed", Message: "The test message could not be delivered: " + err.Error()}
		}
		c.audit("channel.test", kindChannel, ch.ID, ch.Name, "Test message sent")
		return c.noContent()
	})
}

func diskFreePct(path string) (float64, bool) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil || st.Blocks == 0 {
		return 0, false
	}
	return float64(st.Bavail) / float64(st.Blocks) * 100, true
}

// outage is one upstream that is down, or came back a moment ago. It is never changed, only replaced.
type outage struct {
	since   time.Time // when it was first seen down
	upSince time.Time // zero while it is down
	told    bool      // the "is down" message went out
}

// outageSettle is how long an upstream must stay up before its outage is over. An app that
// starts and crashes again and again is up for a moment each time, and must still be reported.
const outageSettle = 2 * time.Minute

// look takes the state of an upstream now (o is nil when it was fine so far) and returns the
// outage to remember and the message to send: "down", "up" or none. A restart that is over
// within wait says nothing.
func (o *outage) look(down bool, at time.Time, wait time.Duration) (*outage, string) {
	if o == nil {
		if !down {
			return nil, ""
		}
		o = &outage{since: at}
	}
	next := *o
	if down {
		next.upSince = time.Time{}
		if !next.told && at.Sub(next.since) >= wait {
			next.told = true
			return &next, "down"
		}
		return &next, ""
	}
	if next.upSince.IsZero() {
		next.upSince = at
	}
	if at.Sub(next.upSince) < min(outageSettle, wait) {
		return &next, ""
	}
	if next.told {
		return nil, "up"
	}
	return nil, ""
}

// alertTick looks for conditions worth a notification.
func (m *Manager) alertTick(ctx context.Context) {
	st := m.settings(ctx)
	a := st.Alerts
	// Engine not reachable for more than a minute.
	if a.EngineOffline {
		if !m.engineOnline.Load() {
			first, _ := m.alertState.LoadOrStore("engine-offline", time.Now())
			if time.Since(first.(time.Time)) > time.Minute {
				m.notify(ctx, "critical", "engine", "The engine is not reachable",
					"The console cannot talk to the engine. While it is stopped, your websites are off. Wabby starts it again by itself. Check the container log.", "engine-offline")
			}
		} else if _, was := m.alertState.LoadAndDelete("engine-offline"); was {
			var n int
			m.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM notifications WHERE dedupe = 'engine-offline' AND time > ?",
				time.Now().Add(-6*time.Hour).UTC().Format(time.RFC3339Nano)).Scan(&n)
			if n > 0 {
				m.db.ExecContext(ctx, "UPDATE notifications SET dedupe = '' WHERE dedupe = 'engine-offline'")
				m.notify(ctx, "info", "engine", "The engine is reachable again", "", "")
			}
		}
	}
	if !a.UpstreamDown {
		m.alertState.Range(func(k, v any) bool {
			if _, ok := v.(*outage); ok {
				m.alertState.Delete(k) // turning the alert on again starts a new wait
			}
			return true
		})
	}
	if es := m.engineStatus.Load(); es != nil && m.engineOnline.Load() {
		if a.UpstreamDown {
			pools := map[string]string{}
			if rs, err := m.listResources(ctx, m.db, kindPool); err == nil {
				for _, r := range rs {
					pools[r.ID] = r.Name
				}
			}
			for _, u := range es.Upstreams {
				key := "upstream-" + u.PoolID + "-" + u.UpstreamID
				was, _ := m.alertState.Load(key)
				o, _ := was.(*outage)
				o, say := o.look(u.Checked && !u.Healthy, time.Now(), time.Duration(a.UpstreamDownMinutes)*time.Minute)
				if o == nil {
					m.alertState.Delete(key)
				} else {
					m.alertState.Store(key, o)
				}
				switch say {
				case "down":
					m.notify(ctx, "warning", "upstream", "Upstream "+u.URL+" is down", "Pool "+pools[u.PoolID]+": "+u.LastError, "")
				case "up":
					m.notify(ctx, "info", "upstream", "Upstream "+u.URL+" is healthy again", "Pool "+pools[u.PoolID], "")
				}
			}
		}
		for _, l := range es.Listeners {
			if l.Error != "" {
				m.notify(ctx, "critical", "engine", "Listener "+l.Name+" could not start", l.Error, "listener-"+l.Name)
			}
		}
	}
	if a.CertExpiryDays > 0 {
		if certs, err := m.listCerts(ctx); err == nil {
			for _, c := range certs {
				if c.DaysLeft == nil || c.certPEM == "" {
					continue
				}
				switch {
				case *c.DaysLeft < 0:
					m.notify(ctx, "critical", "certificate", "Certificate "+c.Name+" has expired", strings.Join(c.Domains, ", "), "cert-expired-"+c.ID)
				case *c.DaysLeft <= a.CertExpiryDays:
					sev := "warning"
					if *c.DaysLeft <= 3 {
						sev = "critical"
					}
					m.notify(ctx, sev, "certificate", fmt.Sprintf("Certificate %s expires in %d days", c.Name, *c.DaysLeft),
						strings.Join(c.Domains, ", ")+". "+c.LastError, fmt.Sprintf("cert-expiry-%s-%d", c.ID, *c.DaysLeft/3))
				}
			}
		}
	}
	since := time.Now().Add(-5 * time.Minute).Unix()
	if a.ErrorRatePct > 0 {
		var req, s5 int64
		m.insights.QueryRowContext(ctx, "SELECT COALESCE(SUM(requests), 0), COALESCE(SUM(s5), 0) FROM stats_minute WHERE ts >= ?", since).Scan(&req, &s5)
		if req >= 50 && float64(s5)/float64(req)*100 >= a.ErrorRatePct {
			m.notify(ctx, "warning", "traffic", fmt.Sprintf("%.0f%% of requests fail with a server error", float64(s5)/float64(req)*100),
				fmt.Sprintf("%d of %d requests in the last five minutes ended with a 5xx status.", s5, req), "error-rate")
		}
	}
	if a.SecuritySpike > 0 {
		var n int
		m.insights.QueryRowContext(ctx, "SELECT COUNT(*) FROM events WHERE time >= ? AND action = 'block'", since).Scan(&n)
		if n >= a.SecuritySpike {
			m.notify(ctx, "warning", "security", fmt.Sprintf("%d requests were blocked in five minutes", n),
				"Open Security events to see what is being blocked and from where.", "security-spike")
		}
	}
	if a.DiskFreePct > 0 {
		for name, dir := range map[string]string{"data": m.opt.DataDir, "sites": m.opt.SitesDir} {
			if pct, ok := diskFreePct(dir); ok && pct < a.DiskFreePct {
				m.notify(ctx, "critical", "system", fmt.Sprintf("The %s volume is almost full (%.0f%% free)", name, pct),
					"Free up space or enlarge the volume. With a full disk, logs, statistics and uploads stop.", "disk-"+name)
			}
		}
	}
}

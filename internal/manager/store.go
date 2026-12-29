// Package manager is Wabby's control plane: the console API, the configuration database, the
// certificate jobs and everything else an administrator touches. It never serves public
// traffic; it tells the engine what to do over the private control socket.
package manager

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// migrations run in order, each in its own transaction. Never edit one that has shipped: add a
// new one. The database keeps the number of the last one applied.
var migrations = []string{
	`CREATE TABLE users (
		id TEXT PRIMARY KEY, username TEXT NOT NULL UNIQUE COLLATE NOCASE, name TEXT NOT NULL DEFAULT '',
		email TEXT NOT NULL DEFAULT '', password_hash TEXT NOT NULL, role TEXT NOT NULL,
		totp_secret TEXT NOT NULL DEFAULT '', totp_enabled INTEGER NOT NULL DEFAULT 0,
		recovery_codes TEXT NOT NULL DEFAULT '[]', disabled INTEGER NOT NULL DEFAULT 0,
		can_export_certs INTEGER NOT NULL DEFAULT 0, can_manage_files INTEGER NOT NULL DEFAULT 1,
		theme TEXT NOT NULL DEFAULT 'system', oidc_subject TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL, updated_at TEXT NOT NULL, last_login_at TEXT NOT NULL DEFAULT '');
	CREATE TABLE sessions (
		id_hash TEXT PRIMARY KEY, user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		csrf TEXT NOT NULL, mfa_pending INTEGER NOT NULL DEFAULT 0, created_at TEXT NOT NULL,
		expires_at TEXT NOT NULL, last_seen TEXT NOT NULL, ip TEXT NOT NULL DEFAULT '', user_agent TEXT NOT NULL DEFAULT '');
	CREATE INDEX sessions_user ON sessions(user_id);
	CREATE TABLE api_tokens (
		id TEXT PRIMARY KEY, name TEXT NOT NULL, token_hash TEXT NOT NULL UNIQUE,
		user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE, role TEXT NOT NULL,
		created_at TEXT NOT NULL, last_used_at TEXT NOT NULL DEFAULT '', expires_at TEXT NOT NULL DEFAULT '');
	CREATE TABLE resources (
		kind TEXT NOT NULL, id TEXT NOT NULL, name TEXT NOT NULL COLLATE NOCASE, data TEXT NOT NULL,
		version INTEGER NOT NULL DEFAULT 1, created_at TEXT NOT NULL, updated_at TEXT NOT NULL,
		PRIMARY KEY (kind, id), UNIQUE (kind, name));
	CREATE TABLE revisions (
		id INTEGER PRIMARY KEY AUTOINCREMENT, created_at TEXT NOT NULL, author TEXT NOT NULL,
		comment TEXT NOT NULL DEFAULT '', status TEXT NOT NULL, hash TEXT NOT NULL DEFAULT '',
		snapshot TEXT NOT NULL, resources TEXT NOT NULL, error TEXT NOT NULL DEFAULT '',
		applied_at TEXT NOT NULL DEFAULT '', warnings TEXT NOT NULL DEFAULT '[]');
	CREATE TABLE certificates (
		id TEXT PRIMARY KEY, name TEXT NOT NULL, domains TEXT NOT NULL, source TEXT NOT NULL,
		issuer TEXT NOT NULL DEFAULT '', issuer_ref TEXT NOT NULL DEFAULT '', challenge TEXT NOT NULL DEFAULT '',
		dns_provider_id TEXT NOT NULL DEFAULT '', key_type TEXT NOT NULL DEFAULT 'ec256',
		not_before TEXT NOT NULL DEFAULT '', not_after TEXT NOT NULL DEFAULT '', fingerprint TEXT NOT NULL DEFAULT '',
		cert_pem TEXT NOT NULL DEFAULT '', key_secret TEXT NOT NULL DEFAULT '', status TEXT NOT NULL,
		auto_renew INTEGER NOT NULL DEFAULT 1, site_id TEXT NOT NULL DEFAULT '', last_error TEXT NOT NULL DEFAULT '', last_attempt TEXT NOT NULL DEFAULT '',
		next_attempt TEXT NOT NULL DEFAULT '', failures INTEGER NOT NULL DEFAULT 0,
		created_at TEXT NOT NULL, updated_at TEXT NOT NULL);
	CREATE TABLE acme_accounts (
		id TEXT PRIMARY KEY, directory_url TEXT NOT NULL, email TEXT NOT NULL, key_secret TEXT NOT NULL,
		registration TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL, UNIQUE (directory_url, email));
	CREATE TABLE secrets (id TEXT PRIMARY KEY, value TEXT NOT NULL, created_at TEXT NOT NULL);
	CREATE TABLE jobs (
		id TEXT PRIMARY KEY, kind TEXT NOT NULL, status TEXT NOT NULL, progress INTEGER NOT NULL DEFAULT 0,
		message TEXT NOT NULL DEFAULT '', log TEXT NOT NULL DEFAULT '', target_id TEXT NOT NULL DEFAULT '',
		author TEXT NOT NULL DEFAULT '', idempotency_key TEXT, created_at TEXT NOT NULL,
		started_at TEXT NOT NULL DEFAULT '', finished_at TEXT NOT NULL DEFAULT '', UNIQUE (idempotency_key));
	CREATE INDEX jobs_created ON jobs(created_at);
	CREATE TABLE audit_events (
		id INTEGER PRIMARY KEY AUTOINCREMENT, time TEXT NOT NULL, actor TEXT NOT NULL, actor_id TEXT NOT NULL DEFAULT '',
		ip TEXT NOT NULL DEFAULT '', action TEXT NOT NULL, object_kind TEXT NOT NULL DEFAULT '',
		object_id TEXT NOT NULL DEFAULT '', object_name TEXT NOT NULL DEFAULT '', result TEXT NOT NULL,
		detail TEXT NOT NULL DEFAULT '', revision TEXT NOT NULL DEFAULT '');
	CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT NOT NULL);
	CREATE TABLE releases (
		id TEXT PRIMARY KEY, site_id TEXT NOT NULL, number INTEGER NOT NULL, created_at TEXT NOT NULL,
		author TEXT NOT NULL, note TEXT NOT NULL DEFAULT '', size INTEGER NOT NULL DEFAULT 0,
		files INTEGER NOT NULL DEFAULT 0, source TEXT NOT NULL DEFAULT 'upload', UNIQUE (site_id, number));
	CREATE TABLE notifications (
		id INTEGER PRIMARY KEY AUTOINCREMENT, time TEXT NOT NULL, severity TEXT NOT NULL, kind TEXT NOT NULL,
		title TEXT NOT NULL, body TEXT NOT NULL DEFAULT '', read INTEGER NOT NULL DEFAULT 0, dedupe TEXT NOT NULL DEFAULT '');
	CREATE TABLE deliveries (
		id INTEGER PRIMARY KEY AUTOINCREMENT, time TEXT NOT NULL, channel_id TEXT NOT NULL, channel_name TEXT NOT NULL,
		kind TEXT NOT NULL, title TEXT NOT NULL, body TEXT NOT NULL, severity TEXT NOT NULL, status TEXT NOT NULL,
		attempts INTEGER NOT NULL DEFAULT 0, next_attempt TEXT NOT NULL DEFAULT '', error TEXT NOT NULL DEFAULT '');
	CREATE TABLE backups (
		id TEXT PRIMARY KEY, created_at TEXT NOT NULL, file TEXT NOT NULL, size INTEGER NOT NULL, checksum TEXT NOT NULL,
		encrypted INTEGER NOT NULL, kind TEXT NOT NULL, note TEXT NOT NULL DEFAULT '', includes TEXT NOT NULL DEFAULT '',
		version TEXT NOT NULL DEFAULT '', verified_at TEXT NOT NULL DEFAULT '');
	CREATE TABLE webhook_deliveries (id TEXT PRIMARY KEY, site_id TEXT NOT NULL, time TEXT NOT NULL);`,
	// The folder of a website under the sites folder, named after the website. Websites made
	// before this table keep the folder named by their id.
	`CREATE TABLE site_folders (site_id TEXT PRIMARY KEY, folder TEXT NOT NULL UNIQUE);`,
	// Passkeys of console users. credential is the public part as the WebAuthn library stores
	// it; rp_id is the address the passkey was made at, the only one where it works.
	`CREATE TABLE passkeys (
		id TEXT PRIMARY KEY, user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE, name TEXT NOT NULL,
		credential_id TEXT NOT NULL UNIQUE, credential TEXT NOT NULL, rp_id TEXT NOT NULL,
		created_at TEXT NOT NULL, last_used_at TEXT NOT NULL DEFAULT '');
	CREATE INDEX passkeys_user ON passkeys(user_id);`,
	// First and last name, and a profile picture. name stays as the full name, so everything
	// that shows a name keeps working; it is split once here at the first space.
	`ALTER TABLE users ADD COLUMN first_name TEXT NOT NULL DEFAULT '';
	ALTER TABLE users ADD COLUMN last_name TEXT NOT NULL DEFAULT '';
	ALTER TABLE users ADD COLUMN avatar BLOB;
	ALTER TABLE users ADD COLUMN avatar_type TEXT NOT NULL DEFAULT '';
	ALTER TABLE users ADD COLUMN avatar_at TEXT NOT NULL DEFAULT '';
	UPDATE users SET name = trim(name);
	UPDATE users SET
		first_name = CASE WHEN instr(name, ' ') > 0 THEN substr(name, 1, instr(name, ' ') - 1) ELSE name END,
		last_name = CASE WHEN instr(name, ' ') > 0 THEN trim(substr(name, instr(name, ' ') + 1)) ELSE '' END;`,
	// remove = 1: the website was deleted with its files. Its folder goes once the website is
	// in neither the draft nor the running configuration. Folders kept until now stay.
	`ALTER TABLE site_folders ADD COLUMN remove INTEGER NOT NULL DEFAULT 0;`,
	// wants: the plain folder name a website would have had, when a deleted website still held
	// it (deleted and created again before publishing). It gets that name once it is free.
	`ALTER TABLE site_folders ADD COLUMN wants TEXT NOT NULL DEFAULT '';`,
	// IP lists: data is what the administrator set (IPListRes), entries the addresses in use
	// (one per line), pending a downloaded change that waits for review.
	`CREATE TABLE ip_lists (
		id TEXT PRIMARY KEY, name TEXT NOT NULL UNIQUE COLLATE NOCASE, data TEXT NOT NULL,
		entries TEXT NOT NULL DEFAULT '', entry_count INTEGER NOT NULL DEFAULT 0, hash TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL, updated_at TEXT NOT NULL,
		synced_at TEXT NOT NULL DEFAULT '', checked_at TEXT NOT NULL DEFAULT '', sync_error TEXT NOT NULL DEFAULT '',
		pending TEXT, pending_count INTEGER NOT NULL DEFAULT 0, pending_added INTEGER NOT NULL DEFAULT 0,
		pending_removed INTEGER NOT NULL DEFAULT 0, pending_at TEXT NOT NULL DEFAULT '', pending_note TEXT NOT NULL DEFAULT '');`,
	// How the person signed in: password, mfa, passkey or sso. Empty (a session of an older
	// version) counts as password.
	`ALTER TABLE sessions ADD COLUMN method TEXT NOT NULL DEFAULT '';`,
	// The addresses each account signed in from, for the alert about a new one. Starts with what
	// the audit log knows, so an update does not report the addresses people already use.
	`CREATE TABLE sign_in_addresses (
		user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE, address TEXT NOT NULL,
		last_seen TEXT NOT NULL, PRIMARY KEY (user_id, address)) WITHOUT ROWID;
	INSERT INTO sign_in_addresses (user_id, address, last_seen)
		SELECT actor_id, ip, MAX(time) FROM audit_events
		WHERE action = 'auth.login' AND result = 'ok' AND ip <> '' AND actor_id IN (SELECT id FROM users)
		GROUP BY actor_id, ip;`,
	// Copies of scheduled backups at another place. place is where the copy went; status is
	// pending, done, failed or deleted (removed there because newer ones took its place).
	`CREATE TABLE backup_copies (
		id TEXT PRIMARY KEY, backup_id TEXT NOT NULL, file TEXT NOT NULL, place TEXT NOT NULL DEFAULT '',
		status TEXT NOT NULL, attempts INTEGER NOT NULL DEFAULT 0, next_attempt TEXT NOT NULL,
		error TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL, uploaded_at TEXT NOT NULL DEFAULT '');`,
	// Visitors: people who may open websites behind the sign-in page. They have nothing to do with
	// the users of the console. Times that are compared with the engine's are Unix milliseconds.
	// visitor_sessions.full = 0: the password was right, the two-factor code is still missing.
	`CREATE TABLE visitors (
		id TEXT PRIMARY KEY, username TEXT NOT NULL UNIQUE COLLATE NOCASE, name TEXT NOT NULL DEFAULT '',
		email TEXT NOT NULL DEFAULT '', password_hash TEXT NOT NULL DEFAULT '', totp_secret TEXT NOT NULL DEFAULT '', totp_next TEXT NOT NULL DEFAULT '',
		totp_enabled INTEGER NOT NULL DEFAULT 0, recovery_codes TEXT NOT NULL DEFAULT '[]', disabled INTEGER NOT NULL DEFAULT 0,
		not_before INTEGER NOT NULL DEFAULT 0, created_at TEXT NOT NULL, last_login_at TEXT NOT NULL DEFAULT '');
	CREATE TABLE visitor_groups (id TEXT PRIMARY KEY, name TEXT NOT NULL UNIQUE COLLATE NOCASE, created_at TEXT NOT NULL);
	CREATE TABLE visitor_members (
		visitor_id TEXT NOT NULL REFERENCES visitors(id) ON DELETE CASCADE,
		group_id TEXT NOT NULL REFERENCES visitor_groups(id) ON DELETE CASCADE, PRIMARY KEY (visitor_id, group_id)) WITHOUT ROWID;
	CREATE TABLE visitor_passkeys (
		id TEXT PRIMARY KEY, visitor_id TEXT NOT NULL REFERENCES visitors(id) ON DELETE CASCADE, name TEXT NOT NULL,
		credential_id TEXT NOT NULL UNIQUE, credential TEXT NOT NULL, rp_id TEXT NOT NULL,
		created_at TEXT NOT NULL, last_used_at TEXT NOT NULL DEFAULT '');
	CREATE TABLE visitor_sessions (
		id TEXT PRIMARY KEY, token_hash TEXT NOT NULL UNIQUE, visitor_id TEXT NOT NULL REFERENCES visitors(id) ON DELETE CASCADE,
		csrf TEXT NOT NULL, full INTEGER NOT NULL, signed_in_at INTEGER NOT NULL, ends_at INTEGER NOT NULL,
		last_seen INTEGER NOT NULL, ip TEXT NOT NULL DEFAULT '', user_agent TEXT NOT NULL DEFAULT '');
	CREATE INDEX visitor_sessions_visitor ON visitor_sessions(visitor_id);
	CREATE TABLE visitor_places (visitor_id TEXT NOT NULL REFERENCES visitors(id) ON DELETE CASCADE, network TEXT NOT NULL,
		seen_at INTEGER NOT NULL, PRIMARY KEY (visitor_id, network)) WITHOUT ROWID;
	CREATE TABLE visitor_ended (session_id TEXT PRIMARY KEY, visitor_id TEXT NOT NULL REFERENCES visitors(id) ON DELETE CASCADE, ends_at INTEGER NOT NULL);
	CREATE TABLE visitor_invites (
		token_hash TEXT PRIMARY KEY, visitor_id TEXT NOT NULL REFERENCES visitors(id) ON DELETE CASCADE,
		totp_secret TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL, expires_at TEXT NOT NULL);`,
	// email_trusted = 0: somebody who is no administrator chose the address of their own account, so
	// it proves nothing about whose it is, and single sign-on does not link the account by it.
	`ALTER TABLE users ADD COLUMN email_trusted INTEGER NOT NULL DEFAULT 1;`,
	// secure = 0: the session was made over plain HTTP, where its cookie could be read, so it does
	// not count over HTTPS.
	`ALTER TABLE sessions ADD COLUMN secure INTEGER NOT NULL DEFAULT 1;`,
	// host: the name or address at which the session was made. It counts nowhere else, and it ends
	// when that name stops leading to the console.
	`ALTER TABLE sessions ADD COLUMN host TEXT NOT NULL DEFAULT '';`,
	// The older sessions end: nobody knows where they were made, and their cookies had a name that every
	// Wabby used, so the engine could not tell them from those of another one.
	`DELETE FROM sessions WHERE host = '';`,
}

// insightsMigrations belong to the separate traffic database, so heavy statistics never bloat
// or lock the configuration database.
var insightsMigrations = []string{
	`CREATE TABLE stats_minute (
		ts INTEGER NOT NULL, site TEXT NOT NULL, route TEXT NOT NULL, requests INTEGER NOT NULL,
		bytes_in INTEGER NOT NULL, bytes_out INTEGER NOT NULL, s1 INTEGER NOT NULL, s2 INTEGER NOT NULL,
		s3 INTEGER NOT NULL, s4 INTEGER NOT NULL, s5 INTEGER NOT NULL, s0 INTEGER NOT NULL, latency TEXT NOT NULL,
		latency_sum REAL NOT NULL, waf_detected INTEGER NOT NULL, waf_blocked INTEGER NOT NULL,
		rate_limited INTEGER NOT NULL, bot_blocked INTEGER NOT NULL, ip_blocked INTEGER NOT NULL,
		geo_blocked INTEGER NOT NULL, auth_denied INTEGER NOT NULL, upstream_errors INTEGER NOT NULL,
		visitors BLOB, PRIMARY KEY (ts, site, route)) WITHOUT ROWID;
	CREATE TABLE stats_hour (
		ts INTEGER NOT NULL, site TEXT NOT NULL, route TEXT NOT NULL, requests INTEGER NOT NULL,
		bytes_in INTEGER NOT NULL, bytes_out INTEGER NOT NULL, s1 INTEGER NOT NULL, s2 INTEGER NOT NULL,
		s3 INTEGER NOT NULL, s4 INTEGER NOT NULL, s5 INTEGER NOT NULL, s0 INTEGER NOT NULL, latency TEXT NOT NULL,
		latency_sum REAL NOT NULL, waf_detected INTEGER NOT NULL, waf_blocked INTEGER NOT NULL,
		rate_limited INTEGER NOT NULL, bot_blocked INTEGER NOT NULL, ip_blocked INTEGER NOT NULL,
		geo_blocked INTEGER NOT NULL, auth_denied INTEGER NOT NULL, upstream_errors INTEGER NOT NULL,
		visitors BLOB, PRIMARY KEY (ts, site, route)) WITHOUT ROWID;
	CREATE TABLE events (
		id INTEGER PRIMARY KEY AUTOINCREMENT, time INTEGER NOT NULL, type TEXT NOT NULL, action TEXT NOT NULL,
		severity TEXT NOT NULL, site TEXT NOT NULL DEFAULT '', route TEXT NOT NULL DEFAULT '', host TEXT NOT NULL DEFAULT '',
		path TEXT NOT NULL DEFAULT '', method TEXT NOT NULL DEFAULT '', request_id TEXT NOT NULL DEFAULT '',
		client_ip TEXT NOT NULL DEFAULT '', country TEXT NOT NULL DEFAULT '', rule_id TEXT NOT NULL DEFAULT '',
		message TEXT NOT NULL);
	CREATE INDEX events_time ON events(time);
	CREATE INDEX events_type ON events(type, time);
	CREATE TABLE cursors (name TEXT PRIMARY KEY, value TEXT NOT NULL);`,
	// Top lists per hour (pages, visitors, countries, browsers, referrers, status codes), so
	// they survive a restart of the engine. Each hour keeps its most frequent keys only.
	`CREATE TABLE top_hour (
		ts INTEGER NOT NULL, site TEXT NOT NULL, kind TEXT NOT NULL, key TEXT NOT NULL, count INTEGER NOT NULL,
		PRIMARY KEY (ts, site, kind, key)) WITHOUT ROWID;
	CREATE INDEX top_hour_kind ON top_hour(kind, ts);`,
}

func openDB(path string, steps []string) (*sql.DB, error) {
	dsn := "file:" + path + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(10000)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)&_txlock=immediate"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// One writer: SQLite allows a single writer anyway, and one connection keeps every
	// transaction serialized without busy errors.
	db.SetMaxOpenConns(1)
	if err := migrate(db, steps); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func migrate(db *sql.DB, steps []string) error {
	var have int
	if err := db.QueryRow("PRAGMA user_version").Scan(&have); err != nil {
		return err
	}
	if have > len(steps) {
		return fmt.Errorf("the database was written by a newer Wabby (schema %d, this build knows %d); upgrade Wabby or restore a backup", have, len(steps))
	}
	for i := have; i < len(steps); i++ {
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(steps[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %v", i+1, err)
		}
		if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", i+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

func now() string { return time.Now().UTC().Format(time.RFC3339Nano) }

func parseTime(s string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, s)
	return t
}

func newID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func randomToken(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// tx runs fn in a transaction and rolls back on error or panic.
func (m *Manager) tx(ctx context.Context, fn func(tx *sql.Tx) error) (err error) {
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if p := recover(); p != nil {
			tx.Rollback()
			panic(p)
		}
		if err != nil {
			tx.Rollback()
			return
		}
		err = tx.Commit()
	}()
	return fn(tx)
}

type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func isUnique(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}

var errNotFound = errors.New("not found")

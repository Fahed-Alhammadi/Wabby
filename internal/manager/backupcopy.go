package manager

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Scheduled backups are copied to another place, so that a lost server does not take its
// backups with it. The queue is a table: a restart in the middle of a copy starts it again.

// copyWaits are the pauses before the second, third, fourth and fifth try.
var copyWaits = []time.Duration{5 * time.Minute, 15 * time.Minute, time.Hour, 3 * time.Hour}

// copyLimit is the longest a single copy may take, however slowly it goes on.
const copyLimit = 6 * time.Hour

// queueCopy plans the copy of a scheduled backup, when a place for copies is set.
func (m *Manager) queueCopy(ctx context.Context, b *Backup) {
	if m.settings(ctx).Backup.Remote.Type == "" {
		return
	}
	if _, err := m.db.ExecContext(ctx, "INSERT INTO backup_copies (id, backup_id, file, status, next_attempt, created_at) VALUES (?, ?, ?, 'pending', ?, ?)",
		newID(), b.ID, b.File, now(), now()); err != nil {
		m.log.Error("the backup copy could not be planned", "file", b.File, "error", err.Error())
	}
}

type queuedCopy struct {
	id, file string
	attempts int
}

// copyTick makes the copies that are due, one round at a time.
func (m *Manager) copyTick(ctx context.Context) {
	m.copyMu.Lock()
	defer m.copyMu.Unlock()
	m.copyRound(ctx)
}

func (m *Manager) copyRound(ctx context.Context) {
	remote := m.settings(ctx).Backup.Remote
	if remote.Type == "" {
		// Switched off: what was still waiting must not go to a place chosen later on.
		m.db.ExecContext(ctx, "DELETE FROM backup_copies WHERE status = 'pending'")
		return
	}
	rows, err := m.db.QueryContext(ctx, "SELECT id, file, attempts FROM backup_copies WHERE status = 'pending' AND next_attempt <= ? ORDER BY rowid", now())
	if err != nil {
		return
	}
	var due []queuedCopy
	for rows.Next() {
		var c queuedCopy
		rows.Scan(&c.id, &c.file, &c.attempts)
		due = append(due, c)
	}
	rows.Close()
	for _, c := range due {
		err := m.copyBackup(ctx, remote, c.file)
		if ctx.Err() != nil {
			return // the console stops; the copy is still pending and starts again
		}
		if err != nil {
			m.copyFailed(ctx, remote, c, err)
		} else {
			m.db.ExecContext(ctx, "UPDATE backup_copies SET status = 'done', attempts = attempts + 1, error = '', place = ?, uploaded_at = ? WHERE id = ?", remote.place(), now(), c.id)
			m.dropOldCopies(ctx, remote)
		}
		m.hub.publish("backups", nil)
	}
}

var errLocalBackupGone = errors.New("The local backup was deleted before it could be copied.")

func (m *Manager) copyBackup(ctx context.Context, remote BackupRemote, file string) error {
	ctx, cancel := context.WithTimeout(ctx, copyLimit)
	defer cancel()
	src, err := os.Open(filepath.Join(m.backupDir(), file))
	if err != nil {
		return errLocalBackupGone
	}
	defer src.Close()
	st, err := src.Stat()
	if err != nil {
		return err
	}
	t, err := m.connectRemote(ctx, remote)
	if err != nil {
		return err
	}
	defer t.Close()
	return t.Put(ctx, file, src, st.Size())
}

// connectRemote opens the place with the stored secrets.
func (m *Manager) connectRemote(ctx context.Context, remote BackupRemote) (backupTarget, error) {
	for _, s := range []*string{&remote.S3.SecretKey, &remote.SFTP.Password, &remote.SFTP.PrivateKey} {
		if *s != "" {
			plain, err := m.unseal(*s)
			if err != nil {
				return nil, errors.New("the stored password or key cannot be read; enter it again")
			}
			*s = plain
		}
	}
	return m.openTarget(ctx, remote)
}

func (m *Manager) copyFailed(ctx context.Context, remote BackupRemote, c queuedCopy, err error) {
	var hk *hostKeyError
	final := errors.Is(err, errLocalBackupGone) || errors.As(err, &hk) || c.attempts >= len(copyWaits)
	text := truncate(err.Error(), 500)
	if !final {
		next := time.Now().Add(copyWaits[c.attempts]).UTC().Format(time.RFC3339Nano)
		m.db.ExecContext(ctx, "UPDATE backup_copies SET attempts = attempts + 1, next_attempt = ?, error = ? WHERE id = ?", next, text, c.id)
		return
	}
	m.db.ExecContext(ctx, "UPDATE backup_copies SET status = 'failed', attempts = attempts + 1, error = ? WHERE id = ?", text, c.id)
	m.notify(ctx, "critical", "backup", "The backup copy failed",
		fmt.Sprintf("%s could not be copied to %s: %s The backup on this server is not affected.", c.file, remote.place(), endSentence(text)), "backup-copy-failed")
}

// endSentence closes a message with a full stop when it has none.
func endSentence(s string) string {
	if s == "" || s[len(s)-1] == '.' {
		return s
	}
	return s + "."
}

// dropOldCopies deletes the oldest copies at this place above the number to keep. Only copies
// Wabby recorded as its own are touched. One that cannot be deleted is tried again next time.
func (m *Manager) dropOldCopies(ctx context.Context, remote BackupRemote) {
	if remote.Keep == 0 {
		return
	}
	rows, err := m.db.QueryContext(ctx, "SELECT id, file FROM backup_copies WHERE status = 'done' AND place = ? ORDER BY rowid DESC LIMIT -1 OFFSET ?", remote.place(), remote.Keep)
	if err != nil {
		return
	}
	var old []queuedCopy
	for rows.Next() {
		var c queuedCopy
		rows.Scan(&c.id, &c.file)
		old = append(old, c)
	}
	rows.Close()
	if len(old) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	t, err := m.connectRemote(ctx, remote)
	if err != nil {
		return
	}
	defer t.Close()
	for _, c := range old {
		if err := t.Delete(ctx, c.file); err != nil {
			m.log.Warn("an old backup copy could not be deleted", "file", c.file, "error", err.Error())
			continue
		}
		m.db.ExecContext(ctx, "UPDATE backup_copies SET status = 'deleted' WHERE id = ?", c.id)
	}
}

package manager

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// fakeTarget stands in for the other place.
type fakeTarget struct {
	files     map[string]bool
	putErr    error
	deleteErr error
	onPut     func()
}

func (f *fakeTarget) Put(_ context.Context, name string, _ *os.File, _ int64) error {
	if f.onPut != nil {
		f.onPut()
	}
	if f.putErr == nil {
		f.files[name] = true
	}
	return f.putErr
}
func (f *fakeTarget) Delete(_ context.Context, name string) error {
	if f.deleteErr == nil {
		delete(f.files, name)
	}
	return f.deleteErr
}
func (f *fakeTarget) Check(context.Context) error { return nil }
func (f *fakeTarget) Close() error                { return nil }

type copyRow struct {
	File, Place, Status, Error, Uploaded, Next string
	Attempts                                   int
}

func (r *rig) copies() (out []copyRow) {
	r.t.Helper()
	rows, err := r.m.db.Query("SELECT file, place, status, error, uploaded_at, next_attempt, attempts FROM backup_copies ORDER BY rowid")
	if err != nil {
		r.t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var c copyRow
		rows.Scan(&c.File, &c.Place, &c.Status, &c.Error, &c.Uploaded, &c.Next, &c.Attempts)
		out = append(out, c)
	}
	return out
}

func (r *rig) setRemote(rem BackupRemote) {
	r.t.Helper()
	ctx := context.Background()
	st := r.m.settings(ctx)
	st.Backup.Remote = rem
	if err := r.m.saveSetting(ctx, r.m.db, "console", st); err != nil {
		r.t.Fatal(err)
	}
}

// copyRig is a console with a destination that is a fakeTarget.
func copyRig(t *testing.T) (*rig, *fakeTarget) {
	f := &fakeTarget{files: map[string]bool{}}
	r := newRig(t)
	// The console's own rounds wait while the test makes them.
	r.m.copyMu.Lock()
	t.Cleanup(r.m.copyMu.Unlock)
	r.m.openTarget = func(context.Context, BackupRemote) (backupTarget, error) { return f, nil }
	r.setRemote(BackupRemote{Type: "s3", Keep: 30, S3: RemoteS3{Endpoint: "s3.test", Bucket: "b"}})
	return r, f
}

// waitingCopy makes a local backup file and its place in the queue.
func (r *rig) waitingCopy(name string) {
	r.t.Helper()
	if err := os.WriteFile(filepath.Join(r.m.backupDir(), name), []byte("backup"), 0o600); err != nil {
		r.t.Fatal(err)
	}
	r.m.queueCopy(context.Background(), &Backup{ID: "id-" + name, File: name})
}

func (r *rig) copyAlerts() (bodies []string) {
	rows, _ := r.m.db.Query("SELECT body FROM notifications WHERE kind = 'backup' AND severity = 'critical' AND title = 'The backup copy failed' ORDER BY id")
	defer rows.Close()
	for rows.Next() {
		var b string
		rows.Scan(&b)
		bodies = append(bodies, b)
	}
	return bodies
}

func TestScheduledBackupIsCopied(t *testing.T) {
	r, f := copyRig(t)
	ctx := context.Background()
	st := r.m.settings(ctx)
	st.Backup.Enabled, st.Backup.Hour, st.Backup.Passphrase = true, time.Now().Hour(), r.m.seal("a long passphrase")
	r.m.scheduledBackup(ctx, st)
	waitFor(t, "the copy", func() bool { r.m.copyRound(ctx); c := r.copies(); return len(c) == 1 && c[0].Status == "done" })
	c := r.copies()[0]
	if c.Uploaded == "" || c.Place != "s3://s3.test/b" || !f.files[c.File] {
		t.Errorf("%+v, at the destination %v", c, f.files)
	}

	r.login()
	var job Job
	r.call("POST", "/backups", map[string]any{"passphrase": "a long passphrase"}, &job)
	r.waitJob(job.ID)
	if n := len(r.copies()); n != 1 {
		t.Errorf("a backup made by hand was queued too: %d", n)
	}
}

func TestBackupCopyWithoutDestination(t *testing.T) {
	r, f := copyRig(t)
	r.waitingCopy("a.wbk")
	r.setRemote(BackupRemote{})
	r.m.copyRound(context.Background())
	r.waitingCopy("b.wbk")
	if c := r.copies(); len(c) != 0 || len(f.files) != 0 {
		t.Errorf("without a destination: %v %v", c, f.files)
	}
}

func TestBackupCopyIsTriedAgain(t *testing.T) {
	r, f := copyRig(t)
	ctx := context.Background()
	f.putErr = errors.New("connection refused")
	r.waitingCopy("a.wbk")
	for i, wait := range []time.Duration{5 * time.Minute, 15 * time.Minute, time.Hour, 3 * time.Hour} {
		r.m.copyRound(ctx)
		c := r.copies()[0]
		if got := time.Until(parseTime(c.Next)); c.Status != "pending" || c.Attempts != i+1 || got > wait || got < wait-time.Minute {
			t.Fatalf("try %d: %+v, next in %v, want %v", i+1, c, got, wait)
		}
		r.m.copyRound(ctx) // not due yet
		if n := r.copies()[0].Attempts; n != i+1 {
			t.Fatalf("tried again too early: %d", n)
		}
		r.m.db.Exec("UPDATE backup_copies SET next_attempt = ?", now())
	}
	if n := len(r.copyAlerts()); n != 0 {
		t.Errorf("%d alerts before the last try", n)
	}
	r.m.copyRound(ctx)
	if c := r.copies()[0]; c.Status != "failed" || c.Attempts != 5 || !strings.Contains(c.Error, "connection refused") {
		t.Errorf("after the last try: %+v", c)
	}
	if a := r.copyAlerts(); len(a) != 1 || !contains(a[0], "a.wbk", "connection refused") {
		t.Errorf("alerts: %v", a)
	}
	if _, err := os.Stat(filepath.Join(r.m.backupDir(), "a.wbk")); err != nil {
		t.Error("the local backup is gone")
	}
}

func TestBackupCopyStopsAtAChangedServerKey(t *testing.T) {
	r, f := copyRig(t)
	f.putErr = nil
	r.m.openTarget = func(context.Context, BackupRemote) (backupTarget, error) { return nil, &hostKeyError{Changed: true} }
	r.waitingCopy("a.wbk")
	r.m.copyRound(context.Background())
	if c := r.copies()[0]; c.Status != "failed" || c.Error != "The server showed a different key. Nothing was sent." || len(r.copyAlerts()) != 1 {
		t.Errorf("%+v, alerts %v", c, r.copyAlerts())
	}
}

func TestBackupCopyInterruptedByAStop(t *testing.T) {
	r, f := copyRig(t)
	ctx, stop := context.WithCancel(context.Background())
	f.onPut, f.putErr = stop, context.Canceled
	r.waitingCopy("a.wbk")
	r.m.copyRound(ctx)
	if c := r.copies()[0]; c.Status != "pending" || c.Attempts != 0 {
		t.Errorf("a stop of the console used up a try: %+v", c)
	}
	f.onPut, f.putErr = nil, nil
	r.m.copyRound(context.Background())
	if c := r.copies()[0]; c.Status != "done" {
		t.Errorf("after the next start: %+v", c)
	}
}

func TestBackupCopyOfADeletedBackup(t *testing.T) {
	r, _ := copyRig(t)
	r.waitingCopy("a.wbk")
	os.Remove(filepath.Join(r.m.backupDir(), "a.wbk"))
	r.m.copyRound(context.Background())
	if c := r.copies()[0]; c.Status != "failed" || c.Error != "The local backup was deleted before it could be copied." {
		t.Errorf("%+v", c)
	}
}

func TestOldBackupCopiesAreDeleted(t *testing.T) {
	r, f := copyRig(t)
	ctx := context.Background()
	keep := func(n int) {
		r.setRemote(BackupRemote{Type: "s3", Keep: n, S3: RemoteS3{Endpoint: "s3.test", Bucket: "b"}})
	}
	add := func(names ...string) {
		for _, n := range names {
			r.waitingCopy(n)
			r.m.copyRound(ctx)
		}
	}
	there := func() []string {
		var out []string
		for n := range f.files {
			out = append(out, n)
		}
		slices.Sort(out)
		return out
	}
	f.files["somebody-elses.wbk"] = true
	keep(0)
	add("a", "b", "c")
	if got := there(); len(got) != 4 {
		t.Fatalf("0 keeps everything: %v", got)
	}
	// A copy made to another place is not this place's business.
	r.m.db.Exec("UPDATE backup_copies SET place = 's3://elsewhere/b' WHERE file = 'a'")
	keep(2)
	add("d")
	if got := there(); !slices.Equal(got, []string{"a", "c", "d", "somebody-elses.wbk"}) {
		t.Errorf("keep 2: %v", got)
	}
	f.deleteErr = errors.New("not allowed")
	add("e")
	if c := r.copies(); c[4].Status != "done" || c[2].Status != "done" {
		t.Errorf("a refused delete: %+v", c)
	}
	f.deleteErr = nil
	add("f")
	if got := there(); !slices.Equal(got, []string{"a", "e", "f", "somebody-elses.wbk"}) {
		t.Errorf("deleted later: %v", got)
	}
	if c := r.copies(); c[1].Status != "deleted" || c[2].Status != "deleted" {
		t.Errorf("statuses: %+v", c)
	}
}

package manager

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"golang.org/x/crypto/argon2"

	"github.com/fahed-alhammadi/wabby/internal/version"
)

// A backup is one encrypted file: a gzip-compressed tar archive holding the configuration
// database, the master key and, when asked, the site files. Because the master key is inside,
// a backup is always encrypted with a passphrase; there is no plain variant.
//
// File layout: "WABBYBK1", 16 bytes of salt, then chunks of up to 1 MiB, each written as a
// 4-byte length and AES-256-GCM ciphertext. The chunk counter is the nonce and the last chunk
// is marked in the authenticated data, so cutting the file short is detected.

const backupMagic = "WABBYBK1"
const backupChunk = 1 << 20

func backupKey(passphrase string, salt []byte) []byte {
	return argon2.IDKey([]byte(passphrase), salt, 3, 64<<10, 2, 32)
}

type sealWriter struct {
	w    io.Writer
	gcm  cipher.AEAD
	buf  []byte
	n    uint64
	done bool
}

func newSealWriter(w io.Writer, passphrase string) (*sealWriter, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	if _, err := w.Write(append([]byte(backupMagic), salt...)); err != nil {
		return nil, err
	}
	block, _ := aes.NewCipher(backupKey(passphrase, salt))
	gcm, _ := cipher.NewGCM(block)
	return &sealWriter{w: w, gcm: gcm, buf: make([]byte, 0, backupChunk)}, nil
}

func (s *sealWriter) flush(final bool) error {
	nonce := make([]byte, 12)
	binary.BigEndian.PutUint64(nonce[4:], s.n)
	s.n++
	aad := []byte{0}
	if final {
		aad[0] = 1
	}
	ct := s.gcm.Seal(nil, nonce, s.buf, aad)
	var l [4]byte
	binary.BigEndian.PutUint32(l[:], uint32(len(ct)))
	if _, err := s.w.Write(l[:]); err != nil {
		return err
	}
	_, err := s.w.Write(ct)
	s.buf = s.buf[:0]
	return err
}

func (s *sealWriter) Write(p []byte) (int, error) {
	total := len(p)
	for len(p) > 0 {
		n := min(backupChunk-len(s.buf), len(p))
		s.buf = append(s.buf, p[:n]...)
		p = p[n:]
		if len(s.buf) == backupChunk {
			if err := s.flush(false); err != nil {
				return 0, err
			}
		}
	}
	return total, nil
}

func (s *sealWriter) Close() error {
	if s.done {
		return nil
	}
	s.done = true
	return s.flush(true)
}

type openReader struct {
	r     io.Reader
	gcm   cipher.AEAD
	buf   []byte
	n     uint64
	final bool
}

var errBadPassphrase = errors.New("the passphrase is wrong or the backup file is damaged")

func newOpenReader(r io.Reader, passphrase string) (*openReader, error) {
	head := make([]byte, len(backupMagic)+16)
	if _, err := io.ReadFull(r, head); err != nil || string(head[:len(backupMagic)]) != backupMagic {
		return nil, errors.New("this is not a Wabby backup file")
	}
	block, _ := aes.NewCipher(backupKey(passphrase, head[len(backupMagic):]))
	gcm, _ := cipher.NewGCM(block)
	return &openReader{r: r, gcm: gcm}, nil
}

func (o *openReader) Read(p []byte) (int, error) {
	for len(o.buf) == 0 {
		if o.final {
			return 0, io.EOF
		}
		var l [4]byte
		if _, err := io.ReadFull(o.r, l[:]); err != nil {
			return 0, errors.New("the backup file ends too early")
		}
		size := binary.BigEndian.Uint32(l[:])
		if size > backupChunk+64 {
			return 0, errBadPassphrase
		}
		ct := make([]byte, size)
		if _, err := io.ReadFull(o.r, ct); err != nil {
			return 0, errors.New("the backup file ends too early")
		}
		nonce := make([]byte, 12)
		binary.BigEndian.PutUint64(nonce[4:], o.n)
		o.n++
		pt, err := o.gcm.Open(nil, nonce, ct, []byte{0})
		if err != nil {
			if pt, err = o.gcm.Open(nil, nonce, ct, []byte{1}); err != nil {
				return 0, errBadPassphrase
			}
			o.final = true
		}
		o.buf = pt
	}
	n := copy(p, o.buf)
	o.buf = o.buf[n:]
	return n, nil
}

type backupManifest struct {
	Format    string `json:"format"`
	Version   string `json:"version"`
	Schema    int    `json:"schema"`
	CreatedAt string `json:"createdAt"`
	Sites     bool   `json:"sites"`
}

// Backup is a stored backup file.
type Backup struct {
	ID         string `json:"id"`
	CreatedAt  string `json:"createdAt"`
	File       string `json:"file"`
	Size       int64  `json:"size"`
	Checksum   string `json:"checksum"`
	Kind       string `json:"kind"` // manual, scheduled, uploaded
	Note       string `json:"note"`
	Includes   string `json:"includes"`
	Version    string `json:"version"`
	VerifiedAt string `json:"verifiedAt"`
	Missing    bool   `json:"missing"`
}

func (m *Manager) backupDir() string { return filepath.Join(m.opt.DataDir, "backups") }

func (m *Manager) backupPassphrase(ctx context.Context, given string) (string, *apiError) {
	if given != "" {
		if len(given) < 12 {
			return "", errInvalid([]fieldError{{"passphrase", "Use at least 12 characters."}}, "The passphrase is too short.")
		}
		return given, nil
	}
	stored, _ := m.unseal(m.settings(ctx).Backup.Passphrase)
	if stored == "" {
		return "", errInvalid([]fieldError{{"passphrase", "Enter a passphrase, or save one under Settings, Backups."}}, "A backup needs a passphrase.")
	}
	return stored, nil
}

func addFile(tw *tar.Writer, name, src string) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: fi.Size(), ModTime: fi.ModTime(), Typeflag: tar.TypeReg}); err != nil {
		return err
	}
	_, err = io.CopyN(tw, f, fi.Size())
	return err
}

// createBackup writes a new backup file and records it.
func (m *Manager) createBackup(ctx context.Context, passphrase, kind, note string, includeSites bool, j *jobRun) (*Backup, error) {
	id := newID()
	name := fmt.Sprintf("wabby-%s-%s.wbk", time.Now().UTC().Format("20060102-150405"), id[:6])
	final := filepath.Join(m.backupDir(), name)
	tmpDB := filepath.Join(m.opt.DataDir, "tmp", "backup-"+id+".db")
	defer os.Remove(tmpDB)
	j.progress(10, "Copying the database")
	// VACUUM INTO writes a consistent copy while the console keeps working.
	if _, err := m.db.ExecContext(ctx, "VACUUM INTO ?", tmpDB); err != nil {
		return nil, fmt.Errorf("the database could not be copied: %v", err)
	}
	out, err := os.OpenFile(final+".part", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		out.Close()
		if !ok {
			os.Remove(final + ".part")
		}
	}()
	h := sha256.New()
	sw, err := newSealWriter(io.MultiWriter(out, h), passphrase)
	if err != nil {
		return nil, err
	}
	gz := gzip.NewWriter(sw)
	tw := tar.NewWriter(gz)
	man, _ := json.Marshal(backupManifest{Format: "wabby-backup", Version: version.Version, Schema: len(migrations), CreatedAt: now(), Sites: includeSites})
	tw.WriteHeader(&tar.Header{Name: "manifest.json", Mode: 0o600, Size: int64(len(man)), ModTime: time.Now(), Typeflag: tar.TypeReg})
	tw.Write(man)
	if err := addFile(tw, "wabby.db", tmpDB); err != nil {
		return nil, err
	}
	if err := addFile(tw, "master.key", filepath.Join(m.opt.DataDir, "master.key")); err != nil {
		return nil, err
	}
	if includeSites {
		j.progress(40, "Adding the site files")
		err := filepath.WalkDir(m.opt.SitesDir, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			rel, _ := filepath.Rel(m.opt.SitesDir, p)
			if rel == "." {
				return nil
			}
			if strings.HasPrefix(d.Name(), ".") && filepath.Dir(rel) == "." {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			name := "sites/" + filepath.ToSlash(rel)
			switch {
			case d.IsDir():
				return tw.WriteHeader(&tar.Header{Name: name + "/", Mode: 0o755, Typeflag: tar.TypeDir, ModTime: time.Now()})
			case d.Type()&os.ModeSymlink != 0:
				target, err := os.Readlink(p)
				if err != nil || d.Name() != "current" {
					return nil
				}
				return tw.WriteHeader(&tar.Header{Name: name, Linkname: filepath.ToSlash(target), Typeflag: tar.TypeSymlink, Mode: 0o777, ModTime: time.Now()})
			case d.Type().IsRegular():
				return addFile(tw, name, p)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	j.progress(85, "Finishing")
	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	if err := sw.Close(); err != nil {
		return nil, err
	}
	if err := out.Sync(); err != nil {
		return nil, err
	}
	if err := out.Close(); err != nil {
		return nil, err
	}
	if err := os.Rename(final+".part", final); err != nil {
		return nil, err
	}
	ok = true
	fi, _ := os.Stat(final)
	includes := "configuration"
	if includeSites {
		includes = "configuration, site files"
	}
	b := &Backup{ID: id, CreatedAt: now(), File: name, Size: fi.Size(), Checksum: hex.EncodeToString(h.Sum(nil)), Kind: kind, Note: note,
		Includes: includes, Version: version.Version}
	_, err = m.db.ExecContext(ctx, `INSERT INTO backups (id, created_at, file, size, checksum, encrypted, kind, note, includes, version) VALUES (?, ?, ?, ?, ?, 1, ?, ?, ?, ?)`,
		b.ID, b.CreatedAt, b.File, b.Size, b.Checksum, b.Kind, cutText(b.Note, 200), b.Includes, b.Version)
	return b, err
}

var releaseLinkRe = regexp.MustCompile(`^releases/\d+$`)

// readBackup decrypts a backup. With dataOut and sitesOut empty it only checks that the whole
// file can be read; otherwise it unpacks the database and key into dataOut and sites into sitesOut.
func readBackup(file, passphrase, dataOut, sitesOut string) (*backupManifest, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	or, err := newOpenReader(f, passphrase)
	if err != nil {
		return nil, err
	}
	gz, err := gzip.NewReader(or)
	if err != nil {
		return nil, errBadPassphrase
	}
	tr := tar.NewReader(gz)
	var man *backupManifest
	seen := map[string]bool{}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("the backup is damaged: %v", err)
		}
		name := path.Clean(hdr.Name)
		if strings.HasPrefix(name, "/") || name == ".." || strings.HasPrefix(name, "../") {
			return nil, errors.New("the backup contains a path that is not allowed")
		}
		switch {
		case name == "manifest.json":
			var mf backupManifest
			if err := json.NewDecoder(io.LimitReader(tr, 1<<20)).Decode(&mf); err != nil || mf.Format != "wabby-backup" {
				return nil, errors.New("the backup has no valid manifest")
			}
			man = &mf
		case name == "wabby.db" || name == "master.key":
			seen[name] = true
			if dataOut == "" {
				io.Copy(io.Discard, tr)
				continue
			}
			out, err := os.OpenFile(filepath.Join(dataOut, name), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
			if err != nil {
				return nil, err
			}
			_, err = io.Copy(out, tr)
			if cerr := out.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return nil, err
			}
		case strings.HasPrefix(name, "sites/"):
			rel := strings.TrimPrefix(name, "sites/")
			if sitesOut == "" {
				io.Copy(io.Discard, tr)
				continue
			}
			dst := filepath.Join(sitesOut, filepath.FromSlash(rel))
			switch hdr.Typeflag {
			case tar.TypeDir:
				if err := os.MkdirAll(dst, 0o755); err != nil {
					return nil, err
				}
			case tar.TypeSymlink:
				if path.Base(rel) != "current" || !releaseLinkRe.MatchString(hdr.Linkname) {
					continue
				}
				os.MkdirAll(filepath.Dir(dst), 0o755)
				os.Remove(dst)
				if err := os.Symlink(filepath.FromSlash(hdr.Linkname), dst); err != nil {
					return nil, err
				}
			case tar.TypeReg:
				os.MkdirAll(filepath.Dir(dst), 0o755)
				out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
				if err != nil {
					return nil, err
				}
				_, err = io.Copy(out, tr)
				if cerr := out.Close(); err == nil {
					err = cerr
				}
				if err != nil {
					return nil, err
				}
			}
		default:
			io.Copy(io.Discard, tr)
		}
	}
	// Read to the very end so a cut-off file is noticed.
	if _, err := io.Copy(io.Discard, or); err != nil {
		return nil, err
	}
	if man == nil || !seen["wabby.db"] || !seen["master.key"] {
		return nil, errors.New("the backup is incomplete")
	}
	return man, nil
}

const restoreMarker = "restore-pending"

// stageRestore unpacks a backup next to the live data. The swap itself happens at the next
// start, before the database is opened, so a running console never has its files pulled away.
func (m *Manager) stageRestore(ctx context.Context, file, passphrase string) (*backupManifest, error) {
	stage := filepath.Join(m.opt.DataDir, restoreMarker+".tmp")
	sitesStage := filepath.Join(m.opt.SitesDir, "."+restoreMarker)
	os.RemoveAll(stage)
	os.RemoveAll(sitesStage)
	if err := os.MkdirAll(stage, 0o700); err != nil {
		return nil, err
	}
	man, err := readBackup(file, passphrase, stage, sitesStage)
	if err != nil {
		os.RemoveAll(stage)
		os.RemoveAll(sitesStage)
		return nil, err
	}
	if man.Schema > len(migrations) {
		os.RemoveAll(stage)
		os.RemoveAll(sitesStage)
		return nil, fmt.Errorf("the backup was made by a newer Wabby (%s). Upgrade Wabby first, then restore", man.Version)
	}
	// The restored database must open and its secrets must fit the restored key.
	key, err := loadMasterKey(stage)
	if err == nil {
		var db *sql.DB
		if db, err = sql.Open("sqlite", "file:"+filepath.Join(stage, "wabby.db")+"?mode=ro"); err == nil {
			var users int
			err = db.QueryRowContext(ctx, "SELECT COUNT(*) FROM users").Scan(&users)
			var probe string
			if err == nil && db.QueryRowContext(ctx, "SELECT value FROM secrets LIMIT 1").Scan(&probe) == nil {
				_, err = openWith(key, probe)
			}
			db.Close()
		}
	}
	if err != nil {
		os.RemoveAll(stage)
		os.RemoveAll(sitesStage)
		return nil, fmt.Errorf("the backup cannot be used: %v", err)
	}
	mb, _ := json.Marshal(man)
	os.WriteFile(filepath.Join(stage, "manifest.json"), mb, 0o600)
	final := filepath.Join(m.opt.DataDir, restoreMarker)
	os.RemoveAll(final)
	if err := os.Rename(stage, final); err != nil {
		return nil, err
	}
	return man, nil
}

// ApplyPendingRestore swaps in a staged restore. It must run before the databases are opened.
// The data it replaces is kept in a "before-restore" folder.
func ApplyPendingRestore(dataDir, sitesDir string, log func(string)) error {
	stage := filepath.Join(dataDir, restoreMarker)
	raw, err := os.ReadFile(filepath.Join(stage, "manifest.json"))
	if err != nil {
		return nil
	}
	var man backupManifest
	if json.Unmarshal(raw, &man) != nil {
		return errors.New("the staged restore has no valid manifest; remove the restore-pending folder")
	}
	stamp := time.Now().UTC().Format("20060102-150405")
	keep := filepath.Join(dataDir, "before-restore-"+stamp)
	if err := os.MkdirAll(keep, 0o700); err != nil {
		return err
	}
	// The sessions of visitors in the backup are old: the console ends them when it opens the data.
	// Written before anything is moved, so that it holds also when this stops half-way.
	if err := os.WriteFile(filepath.Join(dataDir, signOutMarker), nil, 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dataDir, resendMarker), nil, 0o600); err != nil {
		return err
	}
	if err := accessAfterRestore(dataDir); err != nil {
		return err
	}
	for _, name := range []string{"wabby.db", "wabby.db-wal", "wabby.db-shm", "master.key"} {
		if _, err := os.Stat(filepath.Join(dataDir, name)); err == nil {
			if err := os.Rename(filepath.Join(dataDir, name), filepath.Join(keep, name)); err != nil {
				return err
			}
		}
	}
	for _, name := range []string{"wabby.db", "master.key"} {
		if err := os.Rename(filepath.Join(stage, name), filepath.Join(dataDir, name)); err != nil {
			return fmt.Errorf("restore failed half-way; the previous data is in %s: %v", keep, err)
		}
	}
	os.RemoveAll(stage)
	sitesStage := filepath.Join(sitesDir, "."+restoreMarker)
	if man.Sites {
		if entries, err := os.ReadDir(sitesStage); err == nil {
			old := filepath.Join(sitesDir, ".before-restore-"+stamp)
			os.MkdirAll(old, 0o755)
			for _, e := range entries {
				if _, err := os.Lstat(filepath.Join(sitesDir, e.Name())); err == nil {
					os.Rename(filepath.Join(sitesDir, e.Name()), filepath.Join(old, e.Name()))
				}
				if err := os.Rename(filepath.Join(sitesStage, e.Name()), filepath.Join(sitesDir, e.Name())); err != nil {
					return fmt.Errorf("site files could not be restored: %v", err)
				}
			}
		}
	}
	os.RemoveAll(sitesStage)
	log("Backup from " + man.CreatedAt + " restored. The previous data was kept in " + keep)
	return nil
}

func (m *Manager) getBackup(ctx context.Context, id string) (*Backup, error) {
	var b Backup
	err := m.db.QueryRowContext(ctx, "SELECT id, created_at, file, size, checksum, kind, note, includes, version, verified_at FROM backups WHERE id = ?", id).
		Scan(&b.ID, &b.CreatedAt, &b.File, &b.Size, &b.Checksum, &b.Kind, &b.Note, &b.Includes, &b.Version, &b.VerifiedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNotFound
	}
	return &b, err
}

// dropCutUploads removes uploads that a crash cut off. Only the console itself may do that, not a
// command that runs next to it, such as reset-password.
func (m *Manager) dropCutUploads() {
	parts, _ := filepath.Glob(filepath.Join(m.backupDir(), "wabby-uploaded-*.wbk.part"))
	for _, p := range parts {
		os.Remove(p)
	}
}

// adoptBackupFiles lists backup files the database does not know: files copied into the folder
// by hand, and those written after the backup that was just restored.
func (m *Manager) adoptBackupFiles(ctx context.Context) {
	entries, _ := os.ReadDir(m.backupDir())
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".wbk") {
			continue
		}
		var n int
		if m.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM backups WHERE file = ?", e.Name()).Scan(&n); n > 0 {
			continue
		}
		f, err := os.Open(filepath.Join(m.backupDir(), e.Name()))
		if err != nil {
			continue
		}
		head := make([]byte, len(backupMagic))
		io.ReadFull(f, head)
		h := sha256.New()
		h.Write(head)
		size, _ := io.Copy(h, f)
		f.Close()
		if string(head) != backupMagic {
			continue
		}
		created := now()
		if fi, err := e.Info(); err == nil {
			created = fi.ModTime().UTC().Format(time.RFC3339Nano)
		}
		m.db.ExecContext(ctx, `INSERT INTO backups (id, created_at, file, size, checksum, encrypted, kind, note, includes) VALUES (?, ?, ?, ?, ?, 1, 'found', '', 'unknown until verified')`,
			newID(), created, e.Name(), size+int64(len(head)), hex.EncodeToString(h.Sum(nil)))
	}
}

// uploadProblem says what stopped an upload: the limit, the disk or the connection.
func uploadProblem(err error) error {
	var limit *http.MaxBytesError
	var file *fs.PathError
	var rename *os.LinkError
	switch {
	case errors.Is(err, syscall.ENOSPC), errors.Is(err, syscall.EDQUOT):
		return &apiError{Status: 507, Code: "disk_full", Message: "The disk of the server is full. Make room, then upload the backup again."}
	case errors.As(err, &limit), errors.As(err, &file), errors.As(err, &rename):
		return err // the caller has an answer for the limit, and the log gets the rest
	}
	return errBad("The upload was interrupted. Try again.")
}

func (m *Manager) backupRoutes() {
	m.backupDestinationRoutes()
	m.route("GET", "/backups", roleAdmin, "Backups", "List backups", func(c *ctx) error {
		rows, err := m.db.QueryContext(c.r.Context(), "SELECT id, created_at, file, size, checksum, kind, note, includes, version, verified_at FROM backups ORDER BY created_at DESC")
		if err != nil {
			return err
		}
		defer rows.Close()
		out := []*Backup{}
		for rows.Next() {
			var b Backup
			rows.Scan(&b.ID, &b.CreatedAt, &b.File, &b.Size, &b.Checksum, &b.Kind, &b.Note, &b.Includes, &b.Version, &b.VerifiedAt)
			if _, err := os.Stat(filepath.Join(m.backupDir(), b.File)); err != nil {
				b.Missing = true
			}
			out = append(out, &b)
		}
		return c.ok(out)
	})
	m.route("POST", "/backups", roleAdmin, "Backups", "Create a backup now", func(c *ctx) error {
		var in struct {
			Passphrase, Note string
			IncludeSites     bool
		}
		if err := c.bind(&in); err != nil {
			return err
		}
		pass, ae := m.backupPassphrase(c.r.Context(), in.Passphrase)
		if ae != nil {
			return ae
		}
		job, err := m.startJob("backup.create", "", c.actor(), "", func(ctx context.Context, j *jobRun) error {
			b, err := m.createBackup(ctx, pass, "manual", in.Note, in.IncludeSites, j)
			if err != nil {
				return err
			}
			j.logf("Backup %s written (%d bytes)", b.File, b.Size)
			m.hub.publish("backups", nil)
			return nil
		})
		if err != nil {
			return err
		}
		c.audit("backup.create", "backup", job.ID, "", "Backup started")
		return c.json(202, job)
	})
	m.route("POST", "/backups/upload", roleAdmin, "Backups", "Add a backup file from your computer", func(c *ctx) error {
		// The marker comes first: a file of another kind is refused before it is sent and stored.
		body := http.MaxBytesReader(c.w, c.r.Body, 64<<30)
		head := make([]byte, len(backupMagic))
		if _, err := io.ReadFull(body, head); err != nil || string(head) != backupMagic {
			return errBad("This is not a Wabby backup file.")
		}
		id := newID()
		name := fmt.Sprintf("wabby-uploaded-%s-%s.wbk", time.Now().UTC().Format("20060102-150405"), id[:6])
		dst := filepath.Join(m.backupDir(), name)
		// It gets its name when it is whole: after a crash half a file must not look like a backup.
		part := dst + ".part"
		out, err := os.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return uploadProblem(err)
		}
		ok := false
		defer func() {
			if !ok {
				os.Remove(part)
				os.Remove(dst)
			}
		}()
		h := sha256.New()
		size, err := io.Copy(io.MultiWriter(out, h), io.MultiReader(bytes.NewReader(head), body))
		if err == nil {
			err = out.Sync() // some disks say only now that they are full
		}
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err == nil {
			err = os.Rename(part, dst)
		}
		if err != nil {
			return uploadProblem(err)
		}
		if _, err := m.db.ExecContext(c.r.Context(), `INSERT INTO backups (id, created_at, file, size, checksum, encrypted, kind, note, includes) VALUES (?, ?, ?, ?, ?, 1, 'uploaded', '', 'unknown until verified')`,
			id, now(), name, size, hex.EncodeToString(h.Sum(nil))); err != nil {
			return err
		}
		ok = true
		c.audit("backup.upload", "backup", id, name, "Backup file uploaded")
		b, _ := m.getBackup(c.r.Context(), id)
		return c.json(201, b)
	})
	m.route("GET", "/backups/{id}/download", roleAdmin, "Backups", "Download a backup file", func(c *ctx) error {
		b, err := m.getBackup(c.r.Context(), c.param("id"))
		if err != nil {
			return err
		}
		f, err := os.Open(filepath.Join(m.backupDir(), b.File))
		if err != nil {
			return errMissing
		}
		defer f.Close()
		c.audit("backup.download", "backup", b.ID, b.File, "Backup downloaded")
		c.w.Header().Set("Content-Type", "application/octet-stream")
		c.w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, b.File))
		http.ServeContent(c.w, c.r, "", time.Time{}, f)
		return nil
	})
	m.route("POST", "/backups/{id}/verify", roleAdmin, "Backups", "Check that a backup can be read completely", func(c *ctx) error {
		var in struct{ Passphrase string }
		c.bind(&in)
		rctx := c.r.Context()
		b, err := m.getBackup(rctx, c.param("id"))
		if err != nil {
			return err
		}
		pass, ae := m.backupPassphrase(rctx, in.Passphrase)
		if ae != nil {
			return ae
		}
		file := filepath.Join(m.backupDir(), b.File)
		h := sha256.New()
		if f, err := os.Open(file); err == nil {
			io.Copy(h, f)
			f.Close()
		} else {
			return errConflict("The backup file is missing from the backup folder.")
		}
		if hex.EncodeToString(h.Sum(nil)) != b.Checksum {
			return errConflict("The backup file changed since it was written. Do not rely on it.")
		}
		man, err := readBackup(file, pass, "", "")
		if err != nil {
			return errConflict("The backup cannot be read: %v.", err)
		}
		includes := "configuration"
		if man.Sites {
			includes = "configuration, site files"
		}
		m.db.ExecContext(rctx, "UPDATE backups SET verified_at = ?, includes = ?, version = ? WHERE id = ?", now(), includes, man.Version, b.ID)
		c.audit("backup.verify", "backup", b.ID, b.File, "Backup verified")
		return c.ok(map[string]any{"ok": true, "createdAt": man.CreatedAt, "version": man.Version, "sites": man.Sites})
	})
	m.route("POST", "/backups/{id}/restore", roleAdmin, "Backups", "Restore a backup (Wabby restarts)", func(c *ctx) error {
		var in struct {
			Passphrase string
			Confirm    string
		}
		c.bind(&in)
		rctx := c.r.Context()
		b, err := m.getBackup(rctx, c.param("id"))
		if err != nil {
			return err
		}
		if in.Confirm != "RESTORE" {
			return errBad("Type RESTORE to confirm. The current configuration will be replaced.")
		}
		pass, ae := m.backupPassphrase(rctx, in.Passphrase)
		if ae != nil {
			return ae
		}
		man, err := m.stageRestore(rctx, filepath.Join(m.backupDir(), b.File), pass)
		if err != nil {
			return errConflict("%v.", err)
		}
		c.audit("backup.restore", "backup", b.ID, b.File, "Restore of the backup from "+man.CreatedAt+" prepared; it is applied at the next start")
		restarting := m.opt.OnRestart != nil
		if restarting {
			go func() {
				time.Sleep(500 * time.Millisecond)
				m.opt.OnRestart()
			}()
		}
		return c.ok(map[string]any{"restarting": restarting, "createdAt": man.CreatedAt,
			"message": "The backup is ready. It replaces the current data when the console starts again."})
	})
	m.route("DELETE", "/backups/{id}", roleAdmin, "Backups", "Delete a backup", func(c *ctx) error {
		b, err := m.getBackup(c.r.Context(), c.param("id"))
		if err != nil {
			return err
		}
		os.Remove(filepath.Join(m.backupDir(), b.File))
		m.db.ExecContext(c.r.Context(), "DELETE FROM backups WHERE id = ?", b.ID)
		c.audit("backup.delete", "backup", b.ID, b.File, "Backup deleted")
		return c.noContent()
	})
}

// scheduledBackup makes the daily backup at the configured hour and removes the oldest ones.
func (m *Manager) scheduledBackup(ctx context.Context, st Settings) {
	if !st.Backup.Enabled || time.Now().Hour() != st.Backup.Hour {
		return
	}
	pass, _ := m.unseal(st.Backup.Passphrase)
	if pass == "" {
		m.notify(ctx, "warning", "backup", "The scheduled backup did not run", "No backup passphrase is saved. Set one under Settings, Backups.", "backup-nopass")
		return
	}
	var today int
	m.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM backups WHERE kind = 'scheduled' AND created_at >= ?",
		time.Now().Add(-20*time.Hour).UTC().Format(time.RFC3339Nano)).Scan(&today)
	if today > 0 {
		return
	}
	m.startJob("backup.create", "", "system", "scheduled-"+time.Now().Format("2006-01-02"), func(ctx context.Context, j *jobRun) error {
		b, err := m.createBackup(ctx, pass, "scheduled", "Daily backup", st.Backup.IncludeSites, j)
		if err != nil {
			m.notify(ctx, "critical", "backup", "The scheduled backup failed", err.Error(), "backup-failed")
			return err
		}
		j.logf("Backup %s written", b.File)
		m.queueCopy(ctx, b)
		rows, err := m.db.QueryContext(ctx, "SELECT id, file FROM backups WHERE kind = 'scheduled' ORDER BY created_at DESC LIMIT -1 OFFSET ?", st.Backup.Keep)
		if err == nil {
			var old [][2]string
			for rows.Next() {
				var id, file string
				rows.Scan(&id, &file)
				old = append(old, [2]string{id, file})
			}
			rows.Close()
			for _, o := range old {
				os.Remove(filepath.Join(m.backupDir(), o[1]))
				m.db.ExecContext(ctx, "DELETE FROM backups WHERE id = ?", o[0])
			}
		}
		return nil
	})
}

// BackupInfo is what a backup file says about itself once it has been read completely.
type BackupInfo struct {
	CreatedAt string
	Version   string
	Sites     bool
}

// VerifyBackupFile decrypts and reads a whole backup file without writing anything. It is what
// the command-line tool uses to check a backup away from the server.
func VerifyBackupFile(file, passphrase string) (*BackupInfo, error) {
	man, err := readBackup(file, passphrase, "", "")
	if err != nil {
		return nil, err
	}
	return &BackupInfo{CreatedAt: man.CreatedAt, Version: man.Version, Sites: man.Sites}, nil
}

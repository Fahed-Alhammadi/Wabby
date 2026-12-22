package manager

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// BackupRemote is the other place scheduled backups are copied to. The files are encrypted
// already; the place never sees what is in them.
type BackupRemote struct {
	Type string     `json:"type"` // "", s3, sftp
	Keep int        `json:"keep"` // copies kept there; 0: never delete one
	S3   RemoteS3   `json:"s3"`
	SFTP RemoteSFTP `json:"sftp"`
}

// RemoteS3 is storage that speaks the S3 protocol: Amazon, Backblaze, Cloudflare R2, MinIO.
type RemoteS3 struct {
	Endpoint     string `json:"endpoint"` // host or host:port; http:// in front only with AllowHTTP
	Region       string `json:"region"`   // empty: us-east-1
	Bucket       string `json:"bucket"`
	Folder       string `json:"folder"`
	AccessKey    string `json:"accessKey"`
	SecretKey    string `json:"secretKey"`
	SecretKeySet bool   `json:"secretKeySet"`
	PathStyle    bool   `json:"pathStyle"` // bucket in the path instead of the host name
	AllowHTTP    bool   `json:"allowHttp"`
}

// RemoteSFTP is a folder on a server reached over SSH, such as a NAS.
type RemoteSFTP struct {
	Host          string `json:"host"`
	Port          int    `json:"port"`
	Username      string `json:"username"`
	Folder        string `json:"folder"`
	Password      string `json:"password"`
	PasswordSet   bool   `json:"passwordSet"`
	PrivateKey    string `json:"privateKey"`
	PrivateKeySet bool   `json:"privateKeySet"`
	HostKey       string `json:"hostKey"` // the accepted key of the server, as in authorized_keys
}

// place names where copies go, without secrets. It is shown to the administrator, and copies
// made to another place are never deleted.
func (r BackupRemote) place() string {
	switch r.Type {
	case "s3":
		return "s3://" + path.Join(strings.TrimPrefix(strings.TrimPrefix(r.S3.Endpoint, "https://"), "http://"), r.S3.Bucket, r.S3.Folder)
	case "sftp":
		folder := r.SFTP.Folder
		if !strings.HasPrefix(folder, "/") {
			folder = path.Join("/~", folder) // in the home folder of the user
		}
		return fmt.Sprintf("sftp://%s@%s%s", r.SFTP.Username, net.JoinHostPort(r.SFTP.Host, strconv.Itoa(r.SFTP.Port)), folder)
	}
	return ""
}

type backupTarget interface {
	// Put stores a file under its name. Until all of it has arrived, nothing has that name.
	Put(ctx context.Context, name string, src *os.File, size int64) error
	// Delete removes a file. One that is not there is no error.
	Delete(ctx context.Context, name string) error
	// Check writes a small file, reads it back and deletes it.
	Check(ctx context.Context) error
	Close() error
}

// hostKeyError says that the server's key was not accepted yet, or is another one than the
// accepted. It comes before the sign-in, so no password was sent.
type hostKeyError struct {
	Key     ssh.PublicKey
	Changed bool
}

func (e *hostKeyError) Error() string {
	if e.Changed {
		return "The server showed a different key. Nothing was sent."
	}
	return "The server's key was not accepted yet. Nothing was sent."
}

// remoteIdle is how long a connection to the other place may stand still.
var remoteIdle = 60 * time.Second

// remoteRoots are the certificate authorities trusted for S3; nil means those of the system.
var remoteRoots *x509.CertPool

// idleConn ends a connection on which nothing moves any more. Every read and write gives the
// whole connection more time, so a long upload is fine as long as it goes on.
type idleConn struct {
	net.Conn
	idle time.Duration
}

func (c idleConn) Read(p []byte) (int, error) {
	c.SetDeadline(time.Now().Add(c.idle))
	return c.Conn.Read(p)
}

func (c idleConn) Write(p []byte) (int, error) {
	c.SetDeadline(time.Now().Add(c.idle))
	return c.Conn.Write(p)
}

// dialRemote connects to the other place. Private addresses are allowed on purpose, unlike for
// IP list downloads: a NAS in the same network is the usual place, and only administrators can
// choose it.
func dialRemote(ctx context.Context, network, addr string) (net.Conn, error) {
	d := net.Dialer{Timeout: 15 * time.Second}
	c, err := d.DialContext(ctx, network, addr)
	if err != nil {
		return nil, err
	}
	return idleConn{c, remoteIdle}, nil
}

// openBackupTarget connects to the place. The secrets in r are in clear text.
func openBackupTarget(ctx context.Context, r BackupRemote) (backupTarget, error) {
	switch r.Type {
	case "s3":
		return openS3(r.S3)
	case "sftp":
		return openSFTP(ctx, r.SFTP)
	}
	return nil, errors.New("no place for copies is set")
}

// checkTarget is Check for both kinds; read returns what is stored under a name.
func checkTarget(ctx context.Context, t backupTarget, read func(name string) (io.ReadCloser, error)) error {
	name, text := "wabby-test-"+randomToken(6), []byte("Wabby checks that backups can be copied here. You can delete this file.\n")
	tmp, err := os.CreateTemp("", "wabby-test-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if _, err := tmp.Write(text); err != nil {
		return err
	}
	if err := t.Put(ctx, name, tmp, int64(len(text))); err != nil {
		return fmt.Errorf("a file could not be written: %w", err)
	}
	var got []byte
	rc, err := read(name)
	if err == nil {
		got, err = io.ReadAll(io.LimitReader(rc, 4096))
		rc.Close()
	}
	derr := t.Delete(ctx, name)
	switch {
	case err != nil:
		return fmt.Errorf("the file could not be read back: %w", err)
	case !bytes.Equal(got, text):
		return errors.New("the file came back different")
	case derr != nil:
		return fmt.Errorf("the test file %s could not be deleted: %w", name, derr)
	}
	return nil
}

// ---- S3 ----

type s3Target struct {
	c              *minio.Client
	tr             *http.Transport
	bucket, folder string
}

func openS3(r RemoteS3) (backupTarget, error) {
	host, plain := strings.CutPrefix(r.Endpoint, "http://")
	host = strings.TrimRight(strings.TrimPrefix(host, "https://"), "/")
	if plain && !r.AllowHTTP {
		return nil, errors.New("the address starts with http://, which is not encrypted; allow it or use https")
	}
	lookup := minio.BucketLookupAuto
	if r.PathStyle {
		lookup = minio.BucketLookupPath
	}
	region := r.Region
	if region == "" {
		region = "us-east-1"
	}
	tr := &http.Transport{DialContext: dialRemote, TLSHandshakeTimeout: 15 * time.Second, IdleConnTimeout: 30 * time.Second,
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: remoteRoots}}
	// Copies have retries of their own, minutes apart; the client's would only hide a problem.
	c, err := minio.New(host, &minio.Options{Creds: credentials.NewStaticV4(r.AccessKey, r.SecretKey, ""), Secure: !plain,
		Region: region, BucketLookup: lookup, Transport: tr, MaxRetries: 1})
	if err != nil {
		return nil, err
	}
	return &s3Target{c, tr, r.Bucket, strings.Trim(r.Folder, "/")}, nil
}

func (t *s3Target) Put(ctx context.Context, name string, src *os.File, size int64) error {
	if _, err := src.Seek(0, io.SeekStart); err != nil {
		return err
	}
	key := path.Join(t.folder, name)
	if _, err := t.c.PutObject(ctx, t.bucket, key, src, size, minio.PutObjectOptions{ContentType: "application/octet-stream"}); err != nil {
		return err
	}
	st, err := t.c.StatObject(ctx, t.bucket, key, minio.StatObjectOptions{})
	if err != nil {
		return err
	}
	if st.Size != size {
		return fmt.Errorf("the copy has %d bytes instead of %d", st.Size, size)
	}
	return nil
}

func (t *s3Target) Delete(ctx context.Context, name string) error {
	return t.c.RemoveObject(ctx, t.bucket, path.Join(t.folder, name), minio.RemoveObjectOptions{})
}

func (t *s3Target) Check(ctx context.Context) error {
	return checkTarget(ctx, t, func(name string) (io.ReadCloser, error) {
		return t.c.GetObject(ctx, t.bucket, path.Join(t.folder, name), minio.GetObjectOptions{})
	})
}

func (t *s3Target) Close() error { t.tr.CloseIdleConnections(); return nil }

// ---- SFTP ----

type sftpTarget struct {
	conn   net.Conn
	ssh    ssh.Conn
	c      *sftp.Client
	folder string
	made   bool // the folder is there
}

func openSFTP(ctx context.Context, r RemoteSFTP) (backupTarget, error) {
	// Of a server with several keys the Ed25519 one is shown first: short and easy to compare.
	cfg := &ssh.ClientConfig{User: r.Username, HostKeyAlgorithms: []string{ssh.KeyAlgoED25519, ssh.KeyAlgoECDSA256, ssh.KeyAlgoECDSA384,
		ssh.KeyAlgoECDSA521, ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256}}
	if r.PrivateKey != "" {
		key, err := ssh.ParsePrivateKey([]byte(strings.TrimSpace(r.PrivateKey) + "\n"))
		var locked *ssh.PassphraseMissingError
		if errors.As(err, &locked) {
			return nil, errors.New("The private key has a passphrase. Use one without.")
		}
		if err != nil {
			return nil, errors.New("The private key cannot be read. Paste the whole file, with its first and last line.")
		}
		cfg.Auth = append(cfg.Auth, ssh.PublicKeys(key))
	}
	if r.Password != "" {
		cfg.Auth = append(cfg.Auth, ssh.Password(r.Password))
	}
	var accepted ssh.PublicKey
	if r.HostKey != "" {
		var err error
		if accepted, _, _, _, err = ssh.ParseAuthorizedKey([]byte(r.HostKey)); err != nil {
			return nil, errors.New("the accepted server key cannot be read; test the connection again")
		}
		// A server has keys of several kinds. Ask for the kind that was accepted.
		cfg.HostKeyAlgorithms = []string{accepted.Type()}
		if accepted.Type() == ssh.KeyAlgoRSA {
			cfg.HostKeyAlgorithms = []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256}
		}
	}
	var refused *hostKeyError
	cfg.HostKeyCallback = func(_ string, _ net.Addr, key ssh.PublicKey) error {
		if accepted != nil && bytes.Equal(key.Marshal(), accepted.Marshal()) {
			return nil
		}
		refused = &hostKeyError{key, accepted != nil}
		return refused
	}
	addr := net.JoinHostPort(r.Host, strconv.Itoa(r.Port))
	conn, err := dialRemote(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	sc, chans, reqs, err := ssh.NewClientConn(conn, addr, cfg)
	if err != nil {
		conn.Close()
		if refused != nil {
			return nil, refused
		}
		// The server has no key of the accepted kind any more. Ask once for the one it has now, so
		// the administrator sees it; this connection has no password to give away.
		var none *ssh.AlgorithmNegotiationError
		if accepted != nil && errors.As(err, &none) {
			var hk *hostKeyError
			if _, err2 := openSFTP(ctx, RemoteSFTP{Host: r.Host, Port: r.Port, Username: r.Username}); errors.As(err2, &hk) {
				return nil, &hostKeyError{hk.Key, true}
			}
		}
		if strings.Contains(err.Error(), "unable to authenticate") {
			return nil, errors.New("the server refused the username, password or key")
		}
		return nil, err
	}
	c, err := sftp.NewClient(ssh.NewClient(sc, chans, reqs), sftp.UseConcurrentWrites(true))
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("the server offers no SFTP: %w", err)
	}
	folder := r.Folder
	if folder == "" {
		folder = "."
	}
	return &sftpTarget{conn: conn, ssh: sc, c: c, folder: folder}, nil
}

func (t *sftpTarget) Put(ctx context.Context, name string, src *os.File, size int64) error {
	defer context.AfterFunc(ctx, func() { t.conn.Close() })()
	if _, err := src.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if !t.made {
		if err := t.c.MkdirAll(t.folder); err != nil {
			return fmt.Errorf("the folder %s could not be made: %w", t.folder, err)
		}
		t.made = true
	}
	final := path.Join(t.folder, name)
	part := final + ".part"
	f, err := t.c.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return err
	}
	_, err = f.ReadFromWithConcurrency(src, 0)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		var st os.FileInfo
		if st, err = t.c.Stat(part); err == nil && st.Size() != size {
			err = fmt.Errorf("the copy has %d bytes instead of %d", st.Size(), size)
		}
	}
	if err == nil {
		if err = t.c.PosixRename(part, final); err != nil {
			err = t.c.Rename(part, final) // a server without the OpenSSH extension
		}
	}
	if err != nil {
		t.c.Remove(part)
	}
	return err
}

func (t *sftpTarget) Delete(ctx context.Context, name string) error {
	defer context.AfterFunc(ctx, func() { t.conn.Close() })()
	if err := t.c.Remove(path.Join(t.folder, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (t *sftpTarget) Check(ctx context.Context) error {
	return checkTarget(ctx, t, func(name string) (io.ReadCloser, error) { return t.c.Open(path.Join(t.folder, name)) })
}

func (t *sftpTarget) Close() error {
	t.c.Close()
	return t.conn.Close()
}

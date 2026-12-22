package manager

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

const s3Key, s3Secret = "AKTEST", "s3 secret for the test"

// fakeS3 is as much of an S3 server as a backup copy needs. It checks the signature of every request.
type fakeS3 struct {
	*httptest.Server
	mu      sync.Mutex
	objects map[string][]byte
	parts   map[string][]byte
}

func hmac256(key []byte, s string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(s))
	return h.Sum(nil)
}

// signed recomputes the AWS signature (version 4) of a request.
func signed(r *http.Request) bool {
	f := map[string]string{}
	for _, p := range strings.Split(strings.TrimPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 "), ",") {
		k, v, _ := strings.Cut(strings.TrimSpace(p), "=")
		f[k] = v
	}
	cred := strings.Split(f["Credential"], "/")
	if len(cred) != 5 || cred[0] != s3Key {
		return false
	}
	var head strings.Builder
	for _, h := range strings.Split(f["SignedHeaders"], ";") {
		v := r.Header.Get(h)
		if h == "host" {
			v = r.Host
		} else if h == "content-length" {
			v = strconv.FormatInt(r.ContentLength, 10)
		}
		head.WriteString(h + ":" + strings.TrimSpace(v) + "\n")
	}
	canonical := strings.Join([]string{r.Method, r.URL.EscapedPath(), strings.ReplaceAll(r.URL.Query().Encode(), "+", "%20"),
		head.String(), f["SignedHeaders"], r.Header.Get("X-Amz-Content-Sha256")}, "\n")
	sum := sha256.Sum256([]byte(canonical))
	toSign := strings.Join([]string{"AWS4-HMAC-SHA256", r.Header.Get("X-Amz-Date"), strings.Join(cred[1:], "/"), hex.EncodeToString(sum[:])}, "\n")
	key := []byte("AWS4" + s3Secret)
	for _, part := range cred[1:] {
		key = hmac256(key, part)
	}
	return hex.EncodeToString(hmac256(key, toSign)) == f["Signature"]
}

func newFakeS3(t *testing.T) *fakeS3 {
	f := &fakeS3{objects: map[string][]byte{}, parts: map[string][]byte{}}
	f.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fail := func(code int, name string) {
			w.WriteHeader(code)
			fmt.Fprintf(w, "<Error><Code>%s</Code><Message>%s</Message></Error>", name, name)
		}
		if !signed(r) {
			fail(403, "SignatureDoesNotMatch")
			return
		}
		name, ok := strings.CutPrefix(r.URL.Path, "/bucket/")
		if !ok {
			fail(404, "NoSuchBucket")
			return
		}
		body, _ := io.ReadAll(r.Body)
		q := r.URL.Query()
		f.mu.Lock()
		defer f.mu.Unlock()
		switch {
		case r.Method == "POST" && q.Has("uploads"):
			fmt.Fprintf(w, "<InitiateMultipartUploadResult><Bucket>bucket</Bucket><Key>%s</Key><UploadId>u1</UploadId></InitiateMultipartUploadResult>", name)
		case r.Method == "PUT" && q.Get("partNumber") != "":
			f.parts[name+"#"+q.Get("partNumber")] = body
			w.Header().Set("ETag", `"part"`)
		case r.Method == "POST" && q.Has("uploadId"):
			var c struct {
				Part []struct{ PartNumber int }
			}
			xml.Unmarshal(body, &c)
			var all []byte
			for _, p := range c.Part {
				all = append(all, f.parts[name+"#"+strconv.Itoa(p.PartNumber)]...)
			}
			f.objects[name] = all
			fmt.Fprintf(w, "<CompleteMultipartUploadResult><Bucket>bucket</Bucket><Key>%s</Key><ETag>\"all\"</ETag></CompleteMultipartUploadResult>", name)
		case r.Method == "PUT":
			f.objects[name] = body
			w.Header().Set("ETag", `"one"`)
		case r.Method == "DELETE":
			delete(f.objects, name)
			w.WriteHeader(204)
		case r.Method == "GET" || r.Method == "HEAD":
			o, ok := f.objects[name]
			if !ok {
				fail(404, "NoSuchKey")
				return
			}
			w.Header().Set("ETag", `"one"`)
			w.Header().Set("Last-Modified", time.Now().UTC().Format(http.TimeFormat))
			w.Header().Set("Content-Length", strconv.Itoa(len(o)))
			if r.Method == "GET" {
				w.Write(o)
			}
		default:
			fail(400, "NotInThisTest")
		}
	}))
	t.Cleanup(f.Close)
	pool := x509.NewCertPool()
	pool.AddCert(f.Certificate())
	old := remoteRoots
	remoteRoots = pool
	t.Cleanup(func() { remoteRoots = old })
	return f
}

func (f *fakeS3) remote() BackupRemote {
	return BackupRemote{Type: "s3", S3: RemoteS3{Endpoint: f.Listener.Addr().String(), Bucket: "bucket", Folder: "wabby/home", AccessKey: s3Key, SecretKey: s3Secret, PathStyle: true}}
}

// fakeSFTP is a real SSH server with an SFTP folder in a temporary folder.
type fakeSFTP struct {
	addr     string
	dir      string
	auths    atomic.Int32 // sign-ins tried
	conns    atomic.Int32
	hostKeys []ssh.Signer
	userKey  ssh.Signer
	onlyRSA  atomic.Bool
	cut      atomic.Int64 // close the connection after this many bytes, when above 0
}

const sftpUser, sftpPassword = "backup", "sftp secret for the test"

func newFakeSFTP(t *testing.T) *fakeSFTP {
	t.Helper()
	rk, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	_, ek, _ := ed25519.GenerateKey(rand.Reader)
	_, uk, _ := ed25519.GenerateKey(rand.Reader)
	f := &fakeSFTP{dir: t.TempDir()}
	for _, k := range []any{ek, rk} {
		s, err := ssh.NewSignerFromKey(k)
		if err != nil {
			t.Fatal(err)
		}
		f.hostKeys = append(f.hostKeys, s)
	}
	f.userKey, _ = ssh.NewSignerFromKey(uk)
	cfg := &ssh.ServerConfig{
		PasswordCallback: func(c ssh.ConnMetadata, pw []byte) (*ssh.Permissions, error) {
			f.auths.Add(1)
			if c.User() == sftpUser && string(pw) == sftpPassword {
				return nil, nil
			}
			return nil, errors.New("no")
		},
		PublicKeyCallback: func(c ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			f.auths.Add(1)
			if bytes.Equal(key.Marshal(), f.userKey.PublicKey().Marshal()) {
				return nil, nil
			}
			return nil, errors.New("no")
		},
	}
	for _, s := range f.hostKeys {
		cfg.AddHostKey(s)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	f.addr = ln.Addr().String()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			f.conns.Add(1)
			use := cfg
			if f.onlyRSA.Load() {
				use = &ssh.ServerConfig{PasswordCallback: cfg.PasswordCallback}
				use.AddHostKey(f.hostKeys[1])
			}
			go f.serve(c, use)
		}
	}()
	return f
}

// cutConn breaks a connection once n bytes were read from it.
type cutConn struct {
	net.Conn
	left *atomic.Int64
}

func (c cutConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if c.left.Add(-int64(n)) <= 0 {
		c.Conn.Close()
		return 0, io.EOF
	}
	return n, err
}

func (f *fakeSFTP) serve(c net.Conn, cfg *ssh.ServerConfig) {
	defer c.Close()
	if f.cut.Load() > 0 {
		c = cutConn{c, &f.cut}
	}
	_, chans, reqs, err := ssh.NewServerConn(c, cfg)
	if err != nil {
		return
	}
	go ssh.DiscardRequests(reqs)
	for nc := range chans {
		ch, creqs, err := nc.Accept()
		if err != nil {
			return
		}
		go func() {
			for r := range creqs {
				r.Reply(r.Type == "subsystem", nil)
				if r.Type == "subsystem" {
					srv, err := sftp.NewServer(ch, sftp.WithServerWorkingDirectory(f.dir))
					if err == nil {
						go func() { srv.Serve(); ch.Close() }()
					}
				}
			}
		}()
	}
}

func (f *fakeSFTP) remote() BackupRemote {
	host, port, _ := net.SplitHostPort(f.addr)
	n, _ := strconv.Atoi(port)
	return BackupRemote{Type: "sftp", SFTP: RemoteSFTP{Host: host, Port: n, Username: sftpUser, Password: sftpPassword, Folder: "copies/wabby",
		HostKey: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(f.hostKeys[0].PublicKey())))}}
}

func testFile(t *testing.T, size int) (*os.File, []byte) {
	t.Helper()
	data := make([]byte, size)
	rand.Read(data)
	p := filepath.Join(t.TempDir(), "file")
	os.WriteFile(p, data, 0o600)
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f, data
}

func mustOpenTarget(t *testing.T, r BackupRemote) backupTarget {
	t.Helper()
	b, err := openBackupTarget(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	return b
}

func TestBackupTargetS3(t *testing.T) {
	f := newFakeS3(t)
	ctx := context.Background()
	b := mustOpenTarget(t, f.remote())
	file, data := testFile(t, 20<<20)
	if err := b.Put(ctx, "a.wbk", file, int64(len(data))); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(f.objects["wabby/home/a.wbk"], data) {
		t.Fatal("the stored copy differs")
	}
	for i := 0; i < 2; i++ {
		if err := b.Delete(ctx, "a.wbk"); err != nil {
			t.Errorf("delete %d: %v", i+1, err)
		}
	}
	if err := b.Check(ctx); err != nil {
		t.Error(err)
	}
	if len(f.objects) != 0 {
		t.Errorf("left behind: %d", len(f.objects))
	}

	bad := f.remote()
	bad.S3.SecretKey = "another secret"
	err := mustOpenTarget(t, bad).Check(ctx)
	if err == nil || strings.Contains(err.Error(), "another secret") {
		t.Errorf("wrong secret: %v", err)
	}
}

func TestBackupTargetS3PlainHTTP(t *testing.T) {
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { asked.Add(1); w.WriteHeader(403) }))
	defer srv.Close()
	r := BackupRemote{Type: "s3", S3: RemoteS3{Endpoint: srv.URL, Bucket: "bucket", AccessKey: "a", SecretKey: "b", PathStyle: true}}
	if _, err := openBackupTarget(context.Background(), r); err == nil {
		t.Error("plain HTTP was accepted without the switch")
	}
	if asked.Load() != 0 {
		t.Error("something was sent over plain HTTP")
	}
	r.S3.AllowHTTP = true
	if err := mustOpenTarget(t, r).Check(context.Background()); err == nil || asked.Load() == 0 {
		t.Errorf("with the switch the server must be asked: %v", err)
	}
}

func TestBackupTargetSFTP(t *testing.T) {
	f := newFakeSFTP(t)
	ctx := context.Background()
	b := mustOpenTarget(t, f.remote())
	file, data := testFile(t, 20<<20)
	if err := b.Put(ctx, "a.wbk", file, int64(len(data))); err != nil {
		t.Fatal(err)
	}
	stored := filepath.Join(f.dir, "copies/wabby/a.wbk")
	if got, _ := os.ReadFile(stored); !bytes.Equal(got, data) {
		t.Fatal("the stored copy differs")
	}
	for i := 0; i < 2; i++ {
		if err := b.Delete(ctx, "a.wbk"); err != nil {
			t.Errorf("delete %d: %v", i+1, err)
		}
	}
	if err := b.Check(ctx); err != nil {
		t.Error(err)
	}
	if left, _ := os.ReadDir(filepath.Dir(stored)); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}

	// A private key instead of the password; an RSA host key accepted on a server that has both.
	r := f.remote()
	r.SFTP.Password, r.SFTP.PrivateKey = "", userKeyPEM(t, f, "")
	r.SFTP.HostKey = string(ssh.MarshalAuthorizedKey(f.hostKeys[1].PublicKey()))
	if err := mustOpenTarget(t, r).Check(ctx); err != nil {
		t.Errorf("private key and RSA host key: %v", err)
	}
	r.SFTP.PrivateKey = userKeyPEM(t, f, "passphrase")
	if _, err := openBackupTarget(ctx, r); err == nil || !strings.Contains(err.Error(), "The private key has a passphrase. Use one without.") {
		t.Errorf("key with a passphrase: %v", err)
	}
	r = f.remote()
	r.SFTP.Password = "another secret"
	if _, err := openBackupTarget(ctx, r); err == nil || strings.Contains(err.Error(), "another secret") {
		t.Errorf("wrong password: %v", err)
	}
}

// userKeyPEM makes a new key for the user, tells the server about it and returns its file.
func userKeyPEM(t *testing.T, f *fakeSFTP, passphrase string) string {
	t.Helper()
	_, k, _ := ed25519.GenerateKey(rand.Reader)
	f.userKey, _ = ssh.NewSignerFromKey(k)
	var b *pem.Block
	var err error
	if passphrase == "" {
		b, err = ssh.MarshalPrivateKey(k, "")
	} else {
		b, err = ssh.MarshalPrivateKeyWithPassphrase(k, "", []byte(passphrase))
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(b))
}

// Before the server's key is accepted, and when it changed, no password leaves the console.
func TestBackupTargetSFTPHostKey(t *testing.T) {
	f, other := newFakeSFTP(t), newFakeSFTP(t)
	for _, changed := range []bool{false, true} {
		r := f.remote()
		r.SFTP.HostKey = ""
		if changed {
			r.SFTP.HostKey = other.remote().SFTP.HostKey
		}
		_, err := openBackupTarget(context.Background(), r)
		var hk *hostKeyError
		if !errors.As(err, &hk) || hk.Changed != changed || hk.Key == nil {
			t.Errorf("changed %v: %v", changed, err)
		}
	}
	if n := f.auths.Load(); n != 0 {
		t.Errorf("%d sign-ins were tried", n)
	}
}

// The accepted key was Ed25519 and the server, set up again, has only RSA now.
func TestBackupTargetSFTPOtherKindOfKey(t *testing.T) {
	f := newFakeSFTP(t)
	r := f.remote()
	r.SFTP.HostKey = string(ssh.MarshalAuthorizedKey(f.hostKeys[0].PublicKey()))
	f.onlyRSA.Store(true)
	_, err := openBackupTarget(context.Background(), r)
	var hk *hostKeyError
	if !errors.As(err, &hk) || !hk.Changed || hk.Key == nil || hk.Key.Type() != ssh.KeyAlgoRSA {
		t.Errorf("%v", err)
	}
	if n := f.auths.Load(); n != 0 {
		t.Errorf("%d sign-ins were tried", n)
	}
}

func TestBackupTargetSFTPCutConnection(t *testing.T) {
	f := newFakeSFTP(t)
	f.cut.Store(3 << 20)
	b := mustOpenTarget(t, f.remote())
	file, data := testFile(t, 8<<20)
	if err := b.Put(context.Background(), "a.wbk", file, int64(len(data))); err == nil {
		t.Fatal("a cut connection was reported as a copy")
	}
	if _, err := os.Stat(filepath.Join(f.dir, "copies/wabby/a.wbk")); err == nil {
		t.Error("half a copy has the name of a whole one")
	}
}

// A server that takes the connection and then says nothing must not hold the console forever.
func TestBackupTargetSilentServer(t *testing.T) {
	old := remoteIdle
	remoteIdle = 300 * time.Millisecond
	defer func() { remoteIdle = old }()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			defer c.Close()
		}
	}()
	host, port, _ := net.SplitHostPort(ln.Addr().String())
	n, _ := strconv.Atoi(port)
	for _, r := range []BackupRemote{
		{Type: "sftp", SFTP: RemoteSFTP{Host: host, Port: n, Username: "x", Password: "y"}},
		{Type: "s3", S3: RemoteS3{Endpoint: ln.Addr().String(), Bucket: "bucket", AccessKey: "a", SecretKey: "b", PathStyle: true}},
	} {
		start := time.Now()
		b, err := openBackupTarget(context.Background(), r)
		if err == nil {
			err = b.Check(context.Background())
		}
		if err == nil || time.Since(start) > 10*time.Second {
			t.Errorf("%s: %v after %v", r.Type, err, time.Since(start))
		}
	}
}

// TestRealBackupTargets runs against real servers named in the environment (JSON of BackupRemote).
func TestRealBackupTargets(t *testing.T) {
	ran := false
	for _, name := range []string{"WABBY_TEST_S3", "WABBY_TEST_SFTP"} {
		conf := os.Getenv(name)
		if conf == "" {
			continue
		}
		ran = true
		var r BackupRemote
		if err := json.Unmarshal([]byte(conf), &r); err != nil {
			t.Fatal(err)
		}
		ctx := context.Background()
		b, err := openBackupTarget(ctx, r)
		var hk *hostKeyError
		if errors.As(err, &hk) && !hk.Changed {
			r.SFTP.HostKey = string(ssh.MarshalAuthorizedKey(hk.Key))
			b, err = openBackupTarget(ctx, r)
		}
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		defer b.Close()
		file, data := testFile(t, 40<<20)
		if err := b.Check(ctx); err != nil {
			t.Errorf("%s: check: %v", name, err)
		}
		if err := b.Put(ctx, "wabby-real-test.wbk", file, int64(len(data))); err != nil {
			t.Errorf("%s: put: %v", name, err)
		}
		if err := b.Delete(ctx, "wabby-real-test.wbk"); err != nil {
			t.Errorf("%s: delete: %v", name, err)
		}
		if err := b.Delete(ctx, "wabby-real-test.wbk"); err != nil {
			t.Errorf("%s: delete again: %v", name, err)
		}
	}
	if !ran {
		t.Skip("set WABBY_TEST_S3 or WABBY_TEST_SFTP")
	}
}

func TestRemotePlaceHoldsNoSecret(t *testing.T) {
	r := BackupRemote{Type: "sftp", SFTP: RemoteSFTP{Host: "nas", Port: 22, Username: "u", Password: "pw", PrivateKey: "pk", Folder: "/b"}}
	s := BackupRemote{Type: "s3", S3: RemoteS3{Endpoint: "s3.example.com", Bucket: "b", Folder: "f", AccessKey: "ak", SecretKey: "sk"}}
	// A folder at the root and one of the same name in the home folder are two places.
	home := r
	home.SFTP.Folder = "b"
	got := []string{r.place(), home.place(), s.place()}
	if !slices.Equal(got, []string{"sftp://u@nas:22/b", "sftp://u@nas:22/~/b", "s3://s3.example.com/b/f"}) {
		t.Errorf("%v", got)
	}
	if _, err := url.Parse(got[0]); err != nil {
		t.Error(err)
	}
}

package manager

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// The secret store encrypts everything sensitive (certificate keys, DNS tokens, mail passwords,
// two-factor secrets) with AES-256-GCM. The master key is a file next to the database, created
// on first start. It is deliberately not inside the database, so a copy of the database alone
// reveals nothing.

func loadMasterKey(dir string) ([]byte, error) {
	path := filepath.Join(dir, "master.key")
	if b, err := os.ReadFile(path); err == nil {
		key, err := base64.StdEncoding.DecodeString(string(trimSpace(b)))
		if err != nil || len(key) != 32 {
			return nil, fmt.Errorf("%s is not a valid master key; restore it from your backup", path)
		}
		return key, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, []byte(base64.StdEncoding.EncodeToString(key)+"\n"), 0o600); err != nil {
		return nil, fmt.Errorf("cannot create the master key: %v", err)
	}
	return key, nil
}

// loadInstance reads the short random name of this installation, or makes one. It is a file of this
// machine and not in a backup, so a copy of the installation gets another one.
func loadInstance(dir string) (string, error) {
	path := filepath.Join(dir, "instance")
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if id := string(trimSpace(b)); len(id) == 12 && strings.Trim(id, "0123456789abcdef") == "" {
		return id, nil
	}
	id := randomToken(6)
	if err := os.WriteFile(path, []byte(id+"\n"), 0o600); err != nil {
		return "", fmt.Errorf("cannot save the name of this installation: %v", err)
	}
	return id, nil
}

func trimSpace(b []byte) []byte {
	for len(b) > 0 && (b[len(b)-1] == '\n' || b[len(b)-1] == '\r' || b[len(b)-1] == ' ') {
		b = b[:len(b)-1]
	}
	return b
}

func sealWith(key, plaintext []byte) (string, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	return "v1:" + base64.StdEncoding.EncodeToString(gcm.Seal(nonce, nonce, plaintext, nil)), nil
}

func openWith(key []byte, sealed string) ([]byte, error) {
	if len(sealed) < 3 || sealed[:3] != "v1:" {
		return nil, errors.New("unknown secret format")
	}
	raw, err := base64.StdEncoding.DecodeString(sealed[3:])
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(raw) < gcm.NonceSize() {
		return nil, errors.New("secret is truncated")
	}
	out, err := gcm.Open(nil, raw[:gcm.NonceSize()], raw[gcm.NonceSize():], nil)
	if err != nil {
		return nil, errors.New("secret cannot be decrypted: the master key does not match this database")
	}
	return out, nil
}

func (m *Manager) seal(plaintext string) string {
	s, err := sealWith(m.masterKey, []byte(plaintext))
	if err != nil {
		panic(err)
	}
	return s
}

func (m *Manager) unseal(sealed string) (string, error) {
	if sealed == "" {
		return "", nil
	}
	b, err := openWith(m.masterKey, sealed)
	return string(b), err
}

// putSecret stores a value and returns the opaque id other records refer to. An existing id is
// replaced in place.
func (m *Manager) putSecret(ctx context.Context, q querier, id, value string) (string, error) {
	if id == "" {
		id = newID()
	}
	_, err := q.ExecContext(ctx, `INSERT INTO secrets (id, value, created_at) VALUES (?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET value = excluded.value`, id, m.seal(value), now())
	return id, err
}

func (m *Manager) getSecret(ctx context.Context, id string) (string, error) {
	if id == "" {
		return "", nil
	}
	var sealed string
	if err := m.db.QueryRowContext(ctx, "SELECT value FROM secrets WHERE id = ?", id).Scan(&sealed); err != nil {
		return "", err
	}
	return m.unseal(sealed)
}

func (m *Manager) deleteSecret(ctx context.Context, q querier, id string) {
	if id != "" {
		q.ExecContext(ctx, "DELETE FROM secrets WHERE id = ?", id)
	}
}

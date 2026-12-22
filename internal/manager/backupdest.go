package manager

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

// The settings of the place backups are copied to: checking them, keeping the stored secrets,
// and trying the connection.

const newServerNeedsSecret = "Enter the password or key again for the new server."

// mergeRemote checks what the administrator entered and fills in the stored secrets for fields
// left empty. The answer holds sealed secrets only. A stored secret belongs to the server it was
// entered for: with another server it is never used, it must be entered again.
func (m *Manager) mergeRemote(in, old BackupRemote, needHostKey bool) (BackupRemote, *apiError) {
	s3, sf := &in.S3, &in.SFTP
	for _, s := range []*string{&s3.Endpoint, &s3.Region, &s3.Bucket, &s3.Folder, &s3.AccessKey, &s3.SecretKey, &sf.Host, &sf.Username, &sf.Folder, &sf.PrivateKey, &sf.HostKey} {
		*s = strings.TrimSpace(*s)
	}
	s3.Endpoint = strings.TrimRight(s3.Endpoint, "/")
	if sf.Port == 0 {
		sf.Port = 22
	}
	s3.SecretKeySet, sf.PasswordSet, sf.PrivateKeySet = false, false, false

	sameS3 := s3.Endpoint == old.S3.Endpoint
	sameSFTP := sf.Host == old.SFTP.Host && sf.Port == old.SFTP.Port && sf.Username == old.SFTP.Username
	if s3.SecretKey != "" {
		s3.SecretKey = m.seal(s3.SecretKey)
	} else if sameS3 {
		s3.SecretKey = old.S3.SecretKey
	}
	// A new password or a new key replaces whatever was stored, so nothing old stays behind.
	switch {
	case sf.Password != "" || sf.PrivateKey != "":
		if sf.Password != "" {
			sf.Password = m.seal(sf.Password)
		}
		if sf.PrivateKey != "" {
			sf.PrivateKey = m.seal(sf.PrivateKey)
		}
	case sameSFTP:
		sf.Password, sf.PrivateKey = old.SFTP.Password, old.SFTP.PrivateKey
	}

	var fe []fieldError
	add := func(field, msg string) { fe = append(fe, fieldError{"backup.remote." + field, msg}) }
	folder := func(field, v string) {
		if slices.Contains(strings.Split(v, "/"), "..") || strings.ContainsAny(v, "\\\x00\n\r") {
			add(field, "Write a plain folder, without \"..\".")
		}
	}
	switch in.Type {
	case "s3":
		host, plain := strings.CutPrefix(s3.Endpoint, "http://")
		host = strings.TrimPrefix(host, "https://")
		u, err := url.Parse("https://" + host)
		switch {
		case host == "" || err != nil || u.Host != host || u.Hostname() == "":
			add("s3.endpoint", "Write the address of the storage service, such as s3.eu-central-1.amazonaws.com.")
		case plain && !s3.AllowHTTP:
			add("s3.endpoint", "This address is not encrypted. Allow plain HTTP below, or use https.")
		}
		if s3.Bucket == "" || strings.ContainsAny(s3.Bucket, "/ \\?#") {
			add("s3.bucket", "Write the name of the bucket.")
		}
		folder("s3.folder", s3.Folder)
		if s3.AccessKey == "" {
			add("s3.accessKey", "Enter the access key.")
		}
		if s3.SecretKey == "" {
			if old.S3.SecretKey != "" && !sameS3 {
				add("s3.secretKey", newServerNeedsSecret)
			} else {
				add("s3.secretKey", "Enter the secret key.")
			}
		}
	case "sftp":
		if sf.Host == "" || strings.ContainsAny(sf.Host, "/ @\\?#") {
			add("sftp.host", "Write the name or address of the server.")
		}
		if sf.Port < 1 || sf.Port > 65535 {
			add("sftp.port", "Choose a port between 1 and 65535.")
		}
		if sf.Username == "" {
			add("sftp.username", "Enter the username.")
		}
		folder("sftp.folder", sf.Folder)
		if sf.Password == "" && sf.PrivateKey == "" {
			if old.SFTP.Password+old.SFTP.PrivateKey != "" && !sameSFTP {
				add("sftp.password", newServerNeedsSecret)
			} else {
				add("sftp.password", "Enter a password or a private key.")
			}
		}
		if needHostKey {
			if _, _, _, _, err := ssh.ParseAuthorizedKey([]byte(sf.HostKey)); err != nil {
				add("sftp.hostKey", "Test the connection and accept the server's key first.")
			}
		}
	}
	if len(fe) > 0 {
		msg := "Check where backups are copied to."
		if len(fe) == 1 {
			msg = fe[0].Message
		}
		return in, errInvalid(fe, "%s", msg)
	}
	return in, nil
}

// hide takes the secrets out before the settings leave the console.
func (r *BackupRemote) hide() {
	r.S3.SecretKeySet, r.S3.SecretKey = r.S3.SecretKey != "", ""
	r.SFTP.PasswordSet, r.SFTP.Password = r.SFTP.Password != "", ""
	r.SFTP.PrivateKeySet, r.SFTP.PrivateKey = r.SFTP.PrivateKey != "", ""
}

func (m *Manager) backupDestinationRoutes() {
	m.route("POST", "/settings/backup-destination/test", roleAdmin, "Backups", "Try the place backups are copied to, without saving it", func(c *ctx) error {
		var in BackupRemote
		if err := c.bind(&in); err != nil {
			return err
		}
		if in.Type != "s3" && in.Type != "sftp" {
			return errBad("Choose S3 or SFTP first.")
		}
		remote, ae := m.mergeRemote(in, m.settings(c.r.Context()).Backup.Remote, false)
		if ae != nil {
			return ae
		}
		ctx, cancel := context.WithTimeout(c.r.Context(), time.Minute)
		defer cancel()
		t, err := m.connectRemote(ctx, remote)
		if err == nil {
			err = t.Check(ctx)
			t.Close()
		}
		var hk *hostKeyError
		switch {
		case errors.As(err, &hk) && hk.Key != nil:
			c.audit("backup.destination", "settings", "backup", remote.place(), "Connection tested: the server's key is not accepted")
			return c.ok(map[string]any{"ok": false, "changed": hk.Changed, "fingerprint": ssh.FingerprintSHA256(hk.Key),
				"hostKey": strings.TrimSpace(string(ssh.MarshalAuthorizedKey(hk.Key)))})
		case err != nil:
			c.audit("backup.destination", "settings", "backup", remote.place(), "Connection tested: failed")
			return errConflict("The test did not work: %s", endSentence(truncate(err.Error(), 500)))
		}
		c.audit("backup.destination", "settings", "backup", remote.place(), "Connection tested: works")
		return c.ok(map[string]any{"ok": true})
	})
	m.route("GET", "/backups/copies", roleAdmin, "Backups", "Copies of backups at another place", func(c *ctx) error {
		type item struct {
			BackupID   string `json:"backupId"`
			Status     string `json:"status"`
			Attempts   int    `json:"attempts"`
			Error      string `json:"error"`
			UploadedAt string `json:"uploadedAt"`
		}
		remote := m.settings(c.r.Context()).Backup.Remote
		rows, err := m.db.QueryContext(c.r.Context(), "SELECT backup_id, status, attempts, error, uploaded_at FROM backup_copies ORDER BY rowid DESC LIMIT 1000")
		if err != nil {
			return err
		}
		defer rows.Close()
		list, last, lastError := []item{}, "", ""
		for rows.Next() {
			var i item
			rows.Scan(&i.BackupID, &i.Status, &i.Attempts, &i.Error, &i.UploadedAt)
			if len(list) == 0 {
				lastError = i.Error // the newest copy; empty again once it worked
			}
			last = max(last, i.UploadedAt)
			list = append(list, i)
		}
		return c.ok(map[string]any{"configured": remote.Type != "", "place": remote.place(), "lastSuccess": last, "lastError": lastError, "copies": list})
	})
}

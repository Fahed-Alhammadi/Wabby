package manager

import (
	"bytes"
	"database/sql"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"net/http"
	"strings"
	"unicode/utf8"
)

const (
	maxAvatarBytes = 1 << 20
	maxAvatarSide  = 1024
	maxNamePart    = 60
)

// personName cleans a first and last name. When neither is given but an older client sent a
// full name, that name is split at its first space. It returns the parts and the full name.
func personName(first, last, full string) (string, string, string, error) {
	first, last = strings.Join(strings.Fields(first), " "), strings.Join(strings.Fields(last), " ")
	if first == "" && last == "" {
		full = strings.Join(strings.Fields(full), " ")
		first, last, _ = strings.Cut(full, " ")
	}
	if utf8.RuneCountInString(first) > maxNamePart || utf8.RuneCountInString(last) > maxNamePart {
		return "", "", "", errInvalid([]fieldError{{"firstName", "Use at most 60 characters for each name."}}, "The name is too long.")
	}
	return first, last, strings.TrimSpace(first + " " + last), nil
}

// cleanAvatar checks that the picture is a real PNG or JPEG of a sensible size and encodes it
// again. Encoding it again drops everything but the pixels, such as the place a photo was taken.
func cleanAvatar(b []byte) ([]byte, string, *apiError) {
	bad := errBad("Use a PNG or JPEG picture.")
	cfg, format, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil || (format != "png" && format != "jpeg") {
		return nil, "", bad
	}
	if cfg.Width < 16 || cfg.Height < 16 || cfg.Width > maxAvatarSide || cfg.Height > maxAvatarSide {
		return nil, "", errBad("The picture must be between 16 and 1024 pixels wide and high.")
	}
	img, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, "", bad
	}
	var out bytes.Buffer
	if format == "png" {
		err = png.Encode(&out, img)
	} else {
		err = jpeg.Encode(&out, img, &jpeg.Options{Quality: 90})
	}
	if err != nil {
		return nil, "", bad
	}
	return out.Bytes(), "image/" + format, nil
}

func (m *Manager) hAvatarSet(c *ctx) error {
	body, err := c.readBody(maxAvatarBytes)
	if err != nil {
		return errBad("The picture is larger than 1 MB.")
	}
	pic, typ, aerr := cleanAvatar(body)
	if aerr != nil {
		return aerr
	}
	t := now()
	if _, err := m.db.ExecContext(c.r.Context(), "UPDATE users SET avatar = ?, avatar_type = ?, avatar_at = ?, updated_at = ? WHERE id = ?",
		pic, typ, t, t, c.user.ID); err != nil {
		return err
	}
	c.audit("user.avatar", "user", c.user.ID, c.user.Username, "Profile picture changed")
	u, _ := m.userByID(c.r.Context(), c.user.ID)
	return c.ok(u)
}

func (m *Manager) removeAvatar(c *ctx, u *User) error {
	if _, err := m.db.ExecContext(c.r.Context(), "UPDATE users SET avatar = NULL, avatar_type = '', avatar_at = '', updated_at = ? WHERE id = ?",
		now(), u.ID); err != nil {
		return err
	}
	c.audit("user.avatar", "user", u.ID, u.Username, "Profile picture removed")
	u, _ = m.userByID(c.r.Context(), u.ID)
	return c.ok(u)
}

func (m *Manager) hAvatarDelete(c *ctx) error { return m.removeAvatar(c, c.user) }

func (m *Manager) hUserAvatarDelete(c *ctx) error {
	u, err := m.userByID(c.r.Context(), c.param("id"))
	if err != nil {
		return err
	}
	return m.removeAvatar(c, u)
}

// hAvatarGet serves a picture to its owner and to administrators. It was checked and encoded
// again when it was stored, and is sent with a type the browser must not second-guess.
func (m *Manager) hAvatarGet(c *ctx) error {
	id := c.param("id")
	if id != c.user.ID && c.role() != roleAdmin {
		return errMissing
	}
	var pic []byte
	var typ string
	err := m.db.QueryRowContext(c.r.Context(), "SELECT avatar, avatar_type FROM users WHERE id = ?", id).Scan(&pic, &typ)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && len(pic) == 0) {
		return errMissing
	}
	if err != nil {
		return err
	}
	if typ != "image/png" && typ != "image/jpeg" {
		return errMissing
	}
	h := c.w.Header()
	h.Set("Content-Type", typ)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Content-Disposition", "inline")
	// The address carries the time of the picture, so a new picture gets a new address.
	h.Set("Cache-Control", "private, max-age=31536000, immutable")
	c.w.WriteHeader(http.StatusOK)
	_, err = c.w.Write(pic)
	return err
}

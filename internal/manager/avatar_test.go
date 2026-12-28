package manager

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
)

func TestPersonName(t *testing.T) {
	cases := []struct{ first, last, full, wantFirst, wantLast, wantFull string }{
		{"  Fahed ", " Al  Hammadi ", "", "Fahed", "Al Hammadi", "Fahed Al Hammadi"},
		{"", "", "Ada Lovelace King", "Ada", "Lovelace King", "Ada Lovelace King"},
		{"", "", "Plato", "Plato", "", "Plato"},
		{"", "Smith", "ignored", "", "Smith", "Smith"},
		{"", "", "", "", "", ""},
	}
	for _, c := range cases {
		f, l, n, err := personName(c.first, c.last, c.full)
		if err != nil || f != c.wantFirst || l != c.wantLast || n != c.wantFull {
			t.Errorf("personName(%q, %q, %q) = %q, %q, %q, %v", c.first, c.last, c.full, f, l, n, err)
		}
	}
	if _, _, _, err := personName(strings.Repeat("a", 61), "", ""); err == nil {
		t.Error("a first name of 61 characters was taken")
	}
}

func testPNG(side int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, side, side))
	for i := range img.Pix {
		img.Pix[i] = byte(i)
	}
	img.Set(0, 0, color.RGBA{255, 0, 0, 255})
	var b bytes.Buffer
	png.Encode(&b, img)
	return b.Bytes()
}

func TestProfileNameAndPicture(t *testing.T) {
	r := newRig(t)
	r.login()

	var u User
	r.call("PUT", "/auth/profile", map[string]any{"firstName": " Fahed ", "lastName": "Alhammadi", "email": "f@example.com", "theme": "dark", "password": testPassword}, &u)
	if u.FirstName != "Fahed" || u.LastName != "Alhammadi" || u.Name != "Fahed Alhammadi" || u.Avatar != "" {
		t.Fatalf("profile: %+v", u)
	}
	// An older client that sends only name still works.
	r.call("PUT", "/auth/profile", map[string]any{"name": "Ada Lovelace", "email": "", "theme": "dark", "password": testPassword}, &u)
	if u.FirstName != "Ada" || u.LastName != "Lovelace" {
		t.Fatalf("old client: %+v", u)
	}

	// Not a picture, a picture in a type we do not take, and one too large.
	if msg := r.fail(400, "PUT", "/auth/avatar", []byte("<svg xmlns='http://www.w3.org/2000/svg'/>")); !strings.Contains(msg, "PNG or JPEG") {
		t.Fatal(msg)
	}
	if msg := r.fail(400, "PUT", "/auth/avatar", testPNG(2000)); !strings.Contains(msg, "1024") {
		t.Fatal(msg)
	}
	if code, _, _ := r.do("PUT", "/auth/avatar", bytes.Repeat([]byte{1}, maxAvatarBytes+1)); code != 400 {
		t.Fatalf("too large: %d", code)
	}

	r.call("PUT", "/auth/avatar", testPNG(64), &u)
	if !strings.HasPrefix(u.Avatar, "/api/v1/users/"+u.ID+"/avatar?v=") {
		t.Fatalf("avatar address: %q", u.Avatar)
	}
	code, body, h := r.do("GET", strings.TrimPrefix(u.Avatar, "/api/v1"), nil)
	if code != 200 || h.Get("Content-Type") != "image/png" || h.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("get: %d %v", code, h)
	}
	if img, err := png.Decode(bytes.NewReader(body)); err != nil || img.Bounds().Dx() != 64 {
		t.Fatalf("served picture: %v", err)
	}
	var me struct{ User User }
	r.call("GET", "/auth/me", nil, &me)
	if me.User.Avatar != u.Avatar {
		t.Fatalf("me: %+v", me.User)
	}

	// Another user sees neither the picture nor that it exists; an administrator does.
	var other User
	r.call("POST", "/users", map[string]any{"username": "olivia", "firstName": "Olivia", "lastName": "Stone", "role": "viewer", "password": "another-long-password"}, &other)
	if other.Name != "Olivia Stone" {
		t.Fatalf("create: %+v", other)
	}
	r.call("PUT", "/users/"+other.ID, map[string]any{"lastName": "Reed"}, &other)
	if other.FirstName != "Olivia" || other.LastName != "Reed" || other.Name != "Olivia Reed" {
		t.Fatalf("update keeps the first name: %+v", other)
	}
	r.loginAs("olivia", "another-long-password")
	r.fail(404, "GET", strings.TrimPrefix(u.Avatar, "/api/v1"), nil)
	r.call("PUT", "/auth/avatar", testPNG(32), &other)
	r.fail(403, "DELETE", "/users/"+u.ID+"/avatar", nil)

	r.login()
	if code, _, _ := r.do("GET", strings.TrimPrefix(other.Avatar, "/api/v1"), nil); code != 200 {
		t.Fatalf("admin could not see the picture: %d", code)
	}
	r.call("DELETE", "/users/"+other.ID+"/avatar", nil, &other)
	r.call("DELETE", "/auth/avatar", nil, &u)
	if u.Avatar != "" || other.Avatar != "" {
		t.Fatalf("removed: %q %q", u.Avatar, other.Avatar)
	}
	r.fail(404, "GET", "/users/"+u.ID+"/avatar", nil)
}

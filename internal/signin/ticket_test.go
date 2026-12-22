package signin

import (
	"crypto/ed25519"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestTicket(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	other, _, _ := ed25519.GenerateKey(nil)
	now := time.Now()
	in := Ticket{ID: "1", Host: "app.test", Path: "/x?y=1", Visitor: "v", Session: "s", Try: TryHash("abc"), At: 5, Ends: 9, Exp: now.Add(time.Minute).UnixMilli()}
	s := Sign(priv, in)
	if got, err := Open(pub, s, now); err != nil || got != in {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := Open(other, s, now); err == nil {
		t.Error("another key opened it")
	}
	if got, err := Open(pub, s, now.Add(61*time.Second)); !errors.Is(err, ErrLate) || got != in {
		t.Errorf("too late: %v", err)
	}
	head, sig, _ := strings.Cut(s, ".")
	in.Host = "evil.test"
	forged, _, _ := strings.Cut(Sign(priv, in), ".")
	for _, bad := range []string{"", ".", head, head + ".", forged + "." + sig, s + "x", "x" + s} {
		if _, err := Open(pub, bad, now); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	if TryHash("abc") == "abc" || TryHash("abc") == TryHash("abd") {
		t.Error("the value for the address must hide the value of the cookie")
	}
}

func TestSafePath(t *testing.T) {
	for in, want := range map[string]string{"/a?b=c": "/a?b=c", "": "/", "a": "/", "//evil.test": "/", "/\\evil.test": "/", "/a\r\nX: y": "/", "https://evil.test": "/",
		"/" + strings.Repeat("a", 3000): "/", "/ok//x": "/ok//x"} {
		if got := SafePath(in); got != want {
			t.Errorf("%.30q: %.30q", in, got)
		}
	}
}

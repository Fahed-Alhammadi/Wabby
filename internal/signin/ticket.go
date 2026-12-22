// Package signin is what the console and the engine share for the sign-in page: the ticket with
// which the console vouches for a visitor.
package signin

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// Path is where the engine takes a ticket, on every website behind the sign-in page.
const Path = "/.well-known/wabby/signin"

// TicketLife is how long a ticket is good for: the time a browser needs for one redirect.
const TicketLife = time.Minute

// Ticket says that a visitor signed in. It is for one website, for a minute and for one use.
type Ticket struct {
	ID      string `json:"id"`
	Host    string `json:"host"`
	Path    string `json:"path"` // where the visitor wanted to go
	Visitor string `json:"visitor"`
	Session string `json:"session"`
	// Try is TryHash of the random value the engine left in the browser that asked. A ticket in
	// any other browser is worth nothing.
	Try  string `json:"try"`
	At   int64  `json:"at"`   // when the visitor signed in (Unix milliseconds, as all times here)
	Ends int64  `json:"ends"` // when the session ends
	Exp  int64  `json:"exp"`  // when the ticket ends
}

const context = "wabby sign-in ticket v1\x00"

var errTicket = errors.New("the sign-in ticket is not valid")

// ErrLate comes with a ticket that is genuine but older than its minute.
var ErrLate = errors.New("the sign-in ticket is too old")

// Sign writes a ticket that fits in an address.
func Sign(key ed25519.PrivateKey, t Ticket) string {
	b, _ := json.Marshal(t)
	enc := base64.RawURLEncoding
	return enc.EncodeToString(b) + "." + enc.EncodeToString(ed25519.Sign(key, append([]byte(context), b...)))
}

// Open checks the signature and the time of a ticket. A late one is returned with ErrLate. Host, Try and the one use are for the
// caller to check.
func Open(key ed25519.PublicKey, s string, now time.Time) (Ticket, error) {
	var t Ticket
	if len(key) != ed25519.PublicKeySize || len(s) > 8192 {
		return t, errTicket
	}
	head, tail, ok := strings.Cut(s, ".")
	enc := base64.RawURLEncoding.Strict()
	b, err := enc.DecodeString(head)
	sig, serr := enc.DecodeString(tail)
	if !ok || err != nil || serr != nil || !ed25519.Verify(key, append([]byte(context), b...), sig) {
		return t, errTicket
	}
	if json.Unmarshal(b, &t) != nil {
		return Ticket{}, errTicket
	}
	if now.UnixMilli() > t.Exp {
		return t, ErrLate
	}
	return t, nil
}

// TryHash is the form of the browser's random value that travels in addresses.
func TryHash(v string) string {
	h := sha256.Sum256([]byte("wabby sign-in try\x00" + v))
	return hex.EncodeToString(h[:16])
}

// SafePath returns a path (with query) that stays on its website, or "/".
func SafePath(p string) string {
	if len(p) > 2048 || p == "" || p[0] != '/' || strings.HasPrefix(p, "//") || strings.Contains(p, "\\") {
		return "/"
	}
	for i := 0; i < len(p); i++ {
		if p[i] < 0x20 || p[i] == 0x7f {
			return "/"
		}
	}
	return p
}

package engine

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/config"
)

// certEntry is one usable certificate with its parsed leaf.
type certEntry struct {
	id   string
	cert *tls.Certificate
	leaf *x509.Certificate
	// yieldsAt are names that this certificate leaves to any other valid one.
	yieldsAt []string
}

// certIndex maps server names to certificates. It is immutable once built.
type certIndex struct {
	exact    map[string][]*certEntry
	wildcard map[string][]*certEntry // key is the domain after "*."
	all      []*certEntry
}

// certStore holds the certificates the engine serves. A new set is swapped in as a whole, so a
// renewal never interrupts running connections.
type certStore struct {
	idx atomic.Pointer[certIndex]
}

func newCertStore() *certStore {
	s := &certStore{}
	s.idx.Store(&certIndex{exact: map[string][]*certEntry{}, wildcard: map[string][]*certEntry{}})
	return s
}

// buildCertIndex parses and checks every certificate. One bad entry fails the whole set, so
// the previous set stays active.
func buildCertIndex(certs []config.Certificate) (*certIndex, error) {
	idx := &certIndex{exact: map[string][]*certEntry{}, wildcard: map[string][]*certEntry{}}
	seen := map[string]bool{}
	for _, c := range certs {
		if c.ID == "" || seen[c.ID] {
			return nil, fmt.Errorf("certificate id %q is empty or used twice", c.ID)
		}
		seen[c.ID] = true
		pair, err := tls.X509KeyPair([]byte(c.CertPEM), []byte(c.KeyPEM))
		if err != nil {
			return nil, fmt.Errorf("certificate %s: %v", c.ID, err)
		}
		leaf, err := x509.ParseCertificate(pair.Certificate[0])
		if err != nil {
			return nil, fmt.Errorf("certificate %s: %v", c.ID, err)
		}
		pair.Leaf = leaf
		e := &certEntry{id: c.ID, cert: &pair, leaf: leaf, yieldsAt: c.YieldsAt}
		idx.all = append(idx.all, e)
		for _, name := range leaf.DNSNames {
			name = strings.ToLower(name)
			if strings.HasPrefix(name, "*.") {
				idx.wildcard[name[2:]] = append(idx.wildcard[name[2:]], e)
			} else {
				idx.exact[name] = append(idx.exact[name], e)
			}
		}
	}
	return idx, nil
}

func (s *certStore) set(idx *certIndex) { s.idx.Store(idx) }

// lookup returns the best certificate for a server name: a currently valid one with the latest
// expiry, an exact name before a wildcard. If nothing is valid it returns the newest expired
// one, so the visitor sees an expiry error rather than a broken handshake.
func (s *certStore) lookup(name string) *certEntry {
	idx := s.idx.Load()
	now := time.Now()
	exact, wildcard := idx.exact[name], []*certEntry(nil)
	if i := strings.IndexByte(name, '.'); i > 0 {
		wildcard = idx.wildcard[name[i+1:]]
	}
	yields := func(e *certEntry) bool { return coveredBy(e.yieldsAt, name) }
	if slices.ContainsFunc(exact, yields) || slices.ContainsFunc(wildcard, yields) {
		if e := lookupIn(slices.DeleteFunc(slices.Clone(exact), yields), slices.DeleteFunc(slices.Clone(wildcard), yields), now); e != nil && certValid(e, now) {
			return e
		}
	}
	return lookupIn(exact, wildcard, now)
}

// coveredBy says whether a list has the name, itself or with a wildcard.
func coveredBy(list []string, name string) bool {
	_, parent, _ := strings.Cut(name, ".")
	return slices.Contains(list, name) || slices.Contains(list, "*."+parent)
}

func lookupIn(exact, wildcard []*certEntry, now time.Time) *certEntry {
	best := pickCert(exact, now)
	if best != nil && certValid(best, now) {
		return best
	}
	if w := pickCert(wildcard, now); w != nil && (best == nil || certValid(w, now)) {
		return w
	}
	return best
}

func certValid(e *certEntry, now time.Time) bool {
	return !now.Before(e.leaf.NotBefore) && now.Before(e.leaf.NotAfter)
}

func pickCert(list []*certEntry, now time.Time) *certEntry {
	var best *certEntry
	for _, e := range list {
		switch {
		case best == nil:
			best = e
		case certValid(e, now) != certValid(best, now):
			if certValid(e, now) {
				best = e
			}
		case e.leaf.NotAfter.After(best.leaf.NotAfter):
			best = e
		}
	}
	return best
}

// has reports whether a certificate covers the name.
func (s *certStore) has(name string) bool { return s.lookup(name) != nil }

// CertInfo describes a stored certificate without its key.
type CertInfo struct {
	ID        string    `json:"id"`
	Domains   []string  `json:"domains"`
	NotBefore time.Time `json:"notBefore"`
	NotAfter  time.Time `json:"notAfter"`
	Issuer    string    `json:"issuer"`
}

func (s *certStore) info() []CertInfo {
	idx := s.idx.Load()
	out := make([]CertInfo, 0, len(idx.all))
	for _, e := range idx.all {
		out = append(out, CertInfo{ID: e.id, Domains: e.leaf.DNSNames, NotBefore: e.leaf.NotBefore,
			NotAfter: e.leaf.NotAfter, Issuer: e.leaf.Issuer.CommonName})
	}
	return out
}

// challengeStore keeps the short-lived ACME challenge answers the console hands to the engine.
type challengeStore struct {
	mu   sync.Mutex
	http map[string]challengeEntry // key host + "\x00" + token
	alpn map[string]alpnEntry      // key domain
}

type challengeEntry struct {
	keyAuth string
	expires time.Time
}

type alpnEntry struct {
	cert    *tls.Certificate
	expires time.Time
}

func newChallengeStore() *challengeStore {
	return &challengeStore{http: map[string]challengeEntry{}, alpn: map[string]alpnEntry{}}
}

const maxChallenges = 512

func (c *challengeStore) putHTTP(host, token, keyAuth string, ttl time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gc()
	if len(c.http) >= maxChallenges {
		return errors.New("too many pending challenges")
	}
	c.http[host+"\x00"+token] = challengeEntry{keyAuth: keyAuth, expires: time.Now().Add(ttl)}
	return nil
}

func (c *challengeStore) deleteHTTP(host, token string) {
	c.mu.Lock()
	delete(c.http, host+"\x00"+token)
	c.mu.Unlock()
}

func (c *challengeStore) getHTTP(host, token string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.http[host+"\x00"+token]
	if !ok || time.Now().After(e.expires) {
		return "", false
	}
	return e.keyAuth, true
}

func (c *challengeStore) putALPN(domain string, cert *tls.Certificate, ttl time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gc()
	if len(c.alpn) >= maxChallenges {
		return errors.New("too many pending challenges")
	}
	c.alpn[domain] = alpnEntry{cert: cert, expires: time.Now().Add(ttl)}
	return nil
}

func (c *challengeStore) deleteALPN(domain string) {
	c.mu.Lock()
	delete(c.alpn, domain)
	c.mu.Unlock()
}

func (c *challengeStore) getALPN(domain string) *tls.Certificate {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.alpn[domain]
	if !ok || time.Now().After(e.expires) {
		return nil
	}
	return e.cert
}

func (c *challengeStore) gc() {
	now := time.Now()
	for k, e := range c.http {
		if now.After(e.expires) {
			delete(c.http, k)
		}
	}
	for k, e := range c.alpn {
		if now.After(e.expires) {
			delete(c.alpn, k)
		}
	}
}

const acmeALPN = "acme-tls/1"

// tls12Suites is what TLS 1.2 clients may use: forward secrecy with AES-GCM or ChaCha20 only.
// Go's defaults also allow two CBC suites, which only very old clients (Safari 8 and older) need.
// TLS 1.3 suites are fixed by Go and are not listed here.
var tls12Suites = []uint16{
	tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256,
	tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
	tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
	tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
	tls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256,
	tls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256,
}

// tlsConfig builds the listener's TLS configuration. Everything that can change is looked up
// per handshake from the current runtime and certificate store.
func (e *Engine) tlsConfig() *tls.Config {
	base := &tls.Config{
		MinVersion:   tls.VersionTLS12,
		CipherSuites: tls12Suites,
		NextProtos:   []string{"h2", "http/1.1"},
		GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
			name := strings.ToLower(hello.ServerName)
			if name == "" {
				return nil, errors.New("no server name")
			}
			if ce := e.certs.lookup(name); ce != nil {
				return ce.cert, nil
			}
			return nil, errors.New("no certificate for server name")
		},
	}
	base.GetConfigForClient = func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
		name := strings.ToLower(hello.ServerName)
		for _, p := range hello.SupportedProtos {
			if p == acmeALPN {
				cert := e.challenges.getALPN(name)
				if cert == nil {
					return nil, errors.New("no pending TLS-ALPN challenge")
				}
				return &tls.Config{MinVersion: tls.VersionTLS12, NextProtos: []string{acmeALPN},
					Certificates: []tls.Certificate{*cert}}, nil
			}
		}
		rt := e.rt.Load()
		if rt == nil {
			return nil, nil
		}
		site := rt.findSite(name)
		if site == nil || site.tlsOverride == nil {
			return nil, nil
		}
		cfg := site.tlsOverride.Clone()
		cfg.GetCertificate = base.GetCertificate
		return cfg, nil
	}
	return base
}

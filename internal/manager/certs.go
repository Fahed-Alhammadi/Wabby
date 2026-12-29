package manager

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/go-acme/lego/v4/certcrypto"
	"github.com/go-acme/lego/v4/certificate"
	"github.com/go-acme/lego/v4/challenge/dns01"
	"github.com/go-acme/lego/v4/challenge/tlsalpn01"
	"github.com/go-acme/lego/v4/lego"
	"github.com/go-acme/lego/v4/registration"

	"github.com/fahed-alhammadi/wabby/internal/config"
	"github.com/fahed-alhammadi/wabby/internal/control"
)

// Certificate is a TLS certificate Wabby stores. The private key never leaves the secret store
// except to the engine and, for users with the export right, as an audited download.
type Certificate struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Domains       []string `json:"domains"`
	Source        string   `json:"source"` // acme, internal, imported
	Issuer        string   `json:"issuer"`
	Challenge     string   `json:"challenge"`
	DNSProviderID string   `json:"dnsProviderId"`
	KeyType       string   `json:"keyType"` // what the certificate has; before the first issue, what was asked for
	NotBefore     string   `json:"notBefore"`
	NotAfter      string   `json:"notAfter"`
	Fingerprint   string   `json:"fingerprint"`
	Status        string   `json:"status"` // pending, issuing, valid, failed, expired
	AutoRenew     bool     `json:"autoRenew"`
	SiteID        string   `json:"siteId"`
	LastError     string   `json:"lastError"`
	LastAttempt   string   `json:"lastAttempt"`
	NextAttempt   string   `json:"nextAttempt"`
	Failures      int      `json:"failures"`
	CreatedAt     string   `json:"createdAt"`
	UpdatedAt     string   `json:"updatedAt"`
	DaysLeft      *int     `json:"daysLeft"`
	certPEM       string
	keySecret     string
	// retired: Wabby's own certificate of a website that is set to use another one now. It is shown only
	// while there is no other.
	retired bool
}

// markRetired finds these certificates for a configuration. Once it is published, certificateTick lets go
// of such a certificate: it belongs to no website then and is not renewed.
func markRetired(certs []*Certificate, d *Dump) {
	manual := map[string][]string{} // names by website
	for _, r := range d.Resources[kindSite] {
		var s SiteRes
		if json.Unmarshal(r.Data, &s) == nil && s.CertMode == "manual" {
			manual[r.ID] = s.Domains
		}
	}
	for _, r := range d.Resources[kindRedirect] {
		var s RedirectRes
		if json.Unmarshal(r.Data, &s) == nil && s.CertMode == "manual" {
			manual["redirect-"+r.ID] = s.Domains
		}
	}
	for _, c := range certs {
		if c.retired = false; c.Source != "internal" {
			continue
		}
		if c.SiteID != "" {
			_, c.retired = manual[c.SiteID]
			continue
		}
		for _, names := range manual {
			c.retired = c.retired || !c.AutoRenew && slices.ContainsFunc(names, func(n string) bool { return hasName(c.Domains, n) })
		}
	}
}

const certCols = `id, name, domains, source, issuer, challenge, dns_provider_id, key_type, not_before, not_after, fingerprint, cert_pem,
	key_secret, status, auto_renew, site_id, last_error, last_attempt, next_attempt, failures, created_at, updated_at`

func scanCert(row interface{ Scan(...any) error }) (*Certificate, error) {
	var c Certificate
	var domains string
	err := row.Scan(&c.ID, &c.Name, &domains, &c.Source, &c.Issuer, &c.Challenge, &c.DNSProviderID, &c.KeyType, &c.NotBefore, &c.NotAfter,
		&c.Fingerprint, &c.certPEM, &c.keySecret, &c.Status, &c.AutoRenew, &c.SiteID, &c.LastError, &c.LastAttempt, &c.NextAttempt,
		&c.Failures, &c.CreatedAt, &c.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNotFound
	}
	if err != nil {
		return nil, err
	}
	json.Unmarshal([]byte(domains), &c.Domains)
	if c.Domains == nil {
		c.Domains = []string{}
	}
	if c.NotAfter != "" {
		end := parseTime(c.NotAfter)
		days := int(time.Until(end).Hours() / 24)
		c.DaysLeft = &days
		if c.Status == "valid" && time.Now().After(end) {
			c.Status = "expired"
		}
	}
	return &c, nil
}

func (m *Manager) listCerts(ctx context.Context) ([]*Certificate, error) {
	rows, err := m.db.QueryContext(ctx, "SELECT "+certCols+" FROM certificates ORDER BY name COLLATE NOCASE")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Certificate{}
	for rows.Next() {
		c, err := scanCert(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (m *Manager) getCert(ctx context.Context, id string) (*Certificate, error) {
	return scanCert(m.db.QueryRowContext(ctx, "SELECT "+certCols+" FROM certificates WHERE id = ?", id))
}

// activeCertificates is what the engine gets: every certificate that has key material.
func (m *Manager) activeCertificates(ctx context.Context) ([]config.Certificate, error) {
	certs, err := m.listCerts(ctx)
	if err != nil {
		return nil, err
	}
	d, err := m.runningDump(ctx)
	if err != nil {
		return nil, err
	}
	markRetired(certs, d)
	m.accessMu.Lock()
	a := m.access
	m.accessMu.Unlock()
	out := []config.Certificate{}
	for _, c := range certs {
		if c.certPEM == "" || c.keySecret == "" {
			continue
		}
		key, err := m.getSecret(ctx, c.keySecret)
		if err != nil || key == "" {
			m.log.Warn("certificate key cannot be read", "certificate", c.Name)
			continue
		}
		yields := yieldsAt(a, c)
		if c.retired {
			yields = c.Domains
		}
		out = append(out, config.Certificate{ID: c.ID, Domains: c.Domains, CertPEM: c.certPEM, KeyPEM: key, YieldsAt: yields})
	}
	return out, nil
}

// parseChain reads a PEM chain and returns the leaf.
func parseChain(pemData string) (*x509.Certificate, error) {
	var leaf *x509.Certificate
	rest := []byte(pemData)
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		c, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("the certificate cannot be read: %v", err)
		}
		if leaf == nil {
			leaf = c
		}
	}
	if leaf == nil {
		return nil, errors.New("no certificate found; paste the PEM text starting with -----BEGIN CERTIFICATE-----")
	}
	return leaf, nil
}

func certDomains(leaf *x509.Certificate) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, d := range leaf.DNSNames {
		d = strings.ToLower(d)
		if !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	for _, ip := range leaf.IPAddresses {
		out = append(out, ip.String())
	}
	if len(out) == 0 && leaf.Subject.CommonName != "" {
		out = append(out, strings.ToLower(leaf.Subject.CommonName))
	}
	return out
}

// storeCertMaterial saves a new certificate chain and key on a record and hands it to the engine.
func (m *Manager) storeCertMaterial(ctx context.Context, id, certPEM, keyPEM string) error {
	leaf, err := parseChain(certPEM)
	if err != nil {
		return err
	}
	if _, err := tls.X509KeyPair([]byte(certPEM), []byte(keyPEM)); err != nil {
		return errors.New("the private key does not belong to this certificate")
	}
	cur, err := m.getCert(ctx, id)
	if err != nil {
		return err
	}
	keyID, err := m.putSecret(ctx, m.db, cur.keySecret, keyPEM)
	if err != nil {
		return err
	}
	fp := sha256.Sum256(leaf.Raw)
	issuer := leaf.Issuer.CommonName
	if issuer == "" && len(leaf.Issuer.Organization) > 0 {
		issuer = leaf.Issuer.Organization[0]
	}
	_, err = m.db.ExecContext(ctx, `UPDATE certificates SET cert_pem = ?, key_secret = ?, domains = ?, issuer = ?, key_type = ?, not_before = ?, not_after = ?,
		fingerprint = ?, status = 'valid', last_error = '', failures = 0, next_attempt = '', updated_at = ? WHERE id = ?`,
		certPEM, keyID, mustJSON(certDomains(leaf)), issuer, keyTypeOf(leaf), leaf.NotBefore.UTC().Format(time.RFC3339Nano), leaf.NotAfter.UTC().Format(time.RFC3339Nano),
		hex.EncodeToString(fp[:]), now(), id)
	if err != nil {
		return err
	}
	m.certsDirty.Store(true)
	m.kick()
	m.hub.publish("certificates", nil)
	return nil
}

// ---- internal certificate authority ----

func (m *Manager) internalCA(ctx context.Context) (*x509.Certificate, *ecdsa.PrivateKey, string, error) {
	m.acmeMu.Lock()
	defer m.acmeMu.Unlock()
	var certPEM string
	m.loadSetting(ctx, m.db, "internal_ca", &certPEM)
	if certPEM != "" {
		keyPEM, err := m.getSecret(ctx, "internal-ca-key")
		if err != nil {
			return nil, nil, "", errors.New("the key of the internal certificate authority cannot be read")
		}
		cb, _ := pem.Decode([]byte(certPEM))
		kb, _ := pem.Decode([]byte(keyPEM))
		if cb == nil || kb == nil {
			return nil, nil, "", errors.New("the internal certificate authority is damaged")
		}
		cert, err1 := x509.ParseCertificate(cb.Bytes)
		key, err2 := x509.ParseECPrivateKey(kb.Bytes)
		if err1 != nil || err2 != nil {
			return nil, nil, "", errors.New("the internal certificate authority is damaged")
		}
		return cert, key, certPEM, nil
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, "", err
	}
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 126))
	tpl := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "Wabby Internal CA", Organization: []string{"Wabby"}},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(10, 0, 0), IsCA: true, BasicConstraintsValid: true,
		MaxPathLen: 0, MaxPathLenZero: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		return nil, nil, "", err
	}
	kder, _ := x509.MarshalECPrivateKey(key)
	certPEM = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	if _, err := m.putSecret(ctx, m.db, "internal-ca-key", string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kder}))); err != nil {
		return nil, nil, "", err
	}
	if err := m.saveSetting(ctx, m.db, "internal_ca", certPEM); err != nil {
		return nil, nil, "", err
	}
	cert, _ := x509.ParseCertificate(der)
	return cert, key, certPEM, nil
}

// issueInternal signs a 90-day certificate with the internal authority. It is for private
// names and test setups: browsers trust it only after the authority is installed on the device.
func (m *Manager) issueInternal(ctx context.Context, domains []string, keyType string) (certPEM, keyPEM string, err error) {
	ca, caKey, caPEM, err := m.internalCA(ctx)
	if err != nil {
		return "", "", err
	}
	key, err := certcrypto.GeneratePrivateKey(legoKeyType(keyType))
	if err != nil {
		return "", "", err
	}
	signer, ok := key.(crypto.Signer)
	if !ok {
		return "", "", errors.New("this key type cannot sign")
	}
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 126))
	tpl := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: domains[0]}, NotBefore: time.Now().Add(-time.Hour),
		NotAfter: time.Now().AddDate(0, 0, 90), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	if _, isRSA := key.(*rsa.PrivateKey); isRSA {
		tpl.KeyUsage |= x509.KeyUsageKeyEncipherment
	}
	for _, d := range domains {
		if ip := net.ParseIP(d); ip != nil {
			tpl.IPAddresses = append(tpl.IPAddresses, ip)
		} else {
			tpl.DNSNames = append(tpl.DNSNames, d)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, ca, signer.Public(), caKey)
	if err != nil {
		return "", "", err
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})) + caPEM, string(certcrypto.PEMEncode(key)), nil
}

// ---- key types ----

// keyTypes are the private key types a certificate can be asked for. Let's Encrypt issues for
// these and no others: it has no P-521 and no RSA above 4096 bits.
var keyTypes = []struct {
	ID    string
	Label string
	lego  certcrypto.KeyType
}{
	{"ec256", "ECDSA P-256", certcrypto.EC256},
	{"ec384", "ECDSA P-384", certcrypto.EC384},
	{"rsa2048", "RSA 2048", certcrypto.RSA2048},
	{"rsa3072", "RSA 3072", certcrypto.RSA3072},
	{"rsa4096", "RSA 4096", certcrypto.RSA4096},
}

const defaultKeyType = "ec256"

func legoKeyType(id string) certcrypto.KeyType {
	for _, k := range keyTypes {
		if k.ID == id {
			return k.lego
		}
	}
	return certcrypto.EC256
}

// checkKeyType fills in the default and reports a type that is not offered.
func checkKeyType(kt *string, f *[]fieldError) {
	if *kt == "" {
		*kt = defaultKeyType
		return
	}
	for _, k := range keyTypes {
		if k.ID == *kt {
			return
		}
	}
	*f = append(*f, fe("keyType", "Choose ECDSA P-256, ECDSA P-384, RSA 2048, RSA 3072 or RSA 4096."))
}

// keyTypeOf names the key of a certificate in the same form, also for imported certificates
// with a type Wabby does not issue itself (for example "ec521" or "ed25519").
func keyTypeOf(leaf *x509.Certificate) string {
	switch k := leaf.PublicKey.(type) {
	case *ecdsa.PublicKey:
		return fmt.Sprintf("ec%d", k.Curve.Params().BitSize)
	case *rsa.PublicKey:
		return fmt.Sprintf("rsa%d", k.N.BitLen())
	case ed25519.PublicKey:
		return "ed25519"
	}
	return "other"
}

// ---- ACME ----

type acmeUser struct {
	email string
	reg   *registration.Resource
	key   crypto.PrivateKey
}

func (u *acmeUser) GetEmail() string                        { return u.email }
func (u *acmeUser) GetRegistration() *registration.Resource { return u.reg }
func (u *acmeUser) GetPrivateKey() crypto.PrivateKey        { return u.key }

func (m *Manager) acmeDirectory(st Settings) string {
	switch st.ACME.Directory {
	case "letsencrypt-staging":
		return lego.LEDirectoryStaging
	case "custom":
		return st.ACME.CustomURL
	}
	return lego.LEDirectoryProduction
}

// acmeClient returns a client with a registered account for the configured authority.
func (m *Manager) acmeClient(ctx context.Context, st Settings, keyType string) (*lego.Client, error) {
	dir := m.acmeDirectory(st)
	user := &acmeUser{email: st.ACME.Email}
	var accID, keySecret, regJSON string
	err := m.db.QueryRowContext(ctx, "SELECT id, key_secret, registration FROM acme_accounts WHERE directory_url = ? AND email = ?", dir, st.ACME.Email).
		Scan(&accID, &keySecret, &regJSON)
	if err == nil {
		keyPEM, err := m.getSecret(ctx, keySecret)
		if err != nil {
			return nil, errors.New("the ACME account key cannot be read")
		}
		if user.key, err = certcrypto.ParsePEMPrivateKey([]byte(keyPEM)); err != nil {
			return nil, errors.New("the ACME account key is damaged")
		}
		if regJSON != "" {
			var reg registration.Resource
			if json.Unmarshal([]byte(regJSON), &reg) == nil {
				user.reg = &reg
			}
		}
	} else {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return nil, err
		}
		user.key = key
	}
	cfg := lego.NewConfig(user)
	cfg.CADirURL = dir
	cfg.Certificate.KeyType = legoKeyType(keyType)
	cfg.UserAgent = "wabby"
	if len(m.opt.ACMETestRoots) > 0 {
		pool := x509.NewCertPool()
		pool.AppendCertsFromPEM(m.opt.ACMETestRoots)
		cfg.HTTPClient = &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}}
	}
	client, err := lego.NewClient(cfg)
	if err != nil {
		return nil, fmt.Errorf("the certificate authority at %s cannot be reached: %v", dir, err)
	}
	if user.reg == nil {
		reg, err := client.Registration.Register(registration.RegisterOptions{TermsOfServiceAgreed: true})
		if err != nil {
			return nil, fmt.Errorf("the account could not be registered: %v", err)
		}
		user.reg = reg
		keyPEM := certcrypto.PEMEncode(user.key)
		sid, err := m.putSecret(ctx, m.db, "", string(keyPEM))
		if err != nil {
			return nil, err
		}
		regB, _ := json.Marshal(reg)
		if _, err := m.db.ExecContext(ctx, `INSERT INTO acme_accounts (id, directory_url, email, key_secret, registration, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
			newID(), dir, st.ACME.Email, sid, string(regB), now()); err != nil {
			return nil, err
		}
	}
	return client, nil
}

// httpSolver and alpnSolver hand challenge answers to the engine, which serves them on the
// public ports. The console itself is never reachable from the internet.
type httpSolver struct{ m *Manager }

func (s httpSolver) Present(domain, token, keyAuth string) error {
	return s.m.engine.PutHTTPChallenge(s.m.ctx, control.HTTPChallenge{Host: domain, Token: token, KeyAuth: keyAuth, TTLSec: 600})
}
func (s httpSolver) CleanUp(domain, token, keyAuth string) error {
	return s.m.engine.DeleteHTTPChallenge(s.m.ctx, control.HTTPChallenge{Host: domain, Token: token})
}

type alpnSolver struct{ m *Manager }

func (s alpnSolver) Present(domain, token, keyAuth string) error {
	certPEM, keyPEM, err := tlsalpn01.ChallengeBlocks(domain, keyAuth)
	if err != nil {
		return err
	}
	return s.m.engine.PutALPNChallenge(s.m.ctx, control.ALPNChallenge{Domain: domain, CertPEM: string(certPEM), KeyPEM: string(keyPEM), TTLSec: 600})
}
func (s alpnSolver) CleanUp(domain, token, keyAuth string) error {
	return s.m.engine.DeleteALPNChallenge(s.m.ctx, control.ALPNChallenge{Domain: domain})
}

func (m *Manager) issueACME(ctx context.Context, c *Certificate, j *jobRun) (certPEM, keyPEM string, err error) {
	st := m.settings(ctx)
	if !st.ACME.AgreeTOS {
		return "", "", errors.New("accept the certificate authority's terms of service in Settings, Certificates first")
	}
	if !strings.Contains(st.ACME.Email, "@") {
		return "", "", errors.New("enter a contact email address in Settings, Certificates first")
	}
	if !m.engineOnline.Load() && c.Challenge != "dns-01" {
		return "", "", errors.New("the engine is not reachable, so the challenge cannot be answered")
	}
	j.logf("Certificate authority: %s", m.acmeDirectory(st))
	j.logf("Key type: %s", keyTypeLabel(c.KeyType))
	client, err := m.acmeClient(ctx, st, c.KeyType)
	if err != nil {
		return "", "", err
	}
	switch c.Challenge {
	case "tls-alpn-01":
		j.logf("Proving control of the names over port 443 (TLS-ALPN-01)")
		err = client.Challenge.SetTLSALPN01Provider(alpnSolver{m})
	case "dns-01":
		p, perr := loadRes[DNSProviderRes](m, ctx, kindDNS, c.DNSProviderID)
		if perr != nil {
			return "", "", errors.New("the DNS provider of this certificate no longer exists")
		}
		provider, perr := m.dnsSolver(p)
		if perr != nil {
			return "", "", fmt.Errorf("DNS provider %s: %v", p.Name, perr)
		}
		j.logf("Proving control of the names through DNS at %s (DNS-01)", p.Name)
		err = client.Challenge.SetDNS01Provider(provider, dns01.AddRecursiveNameservers([]string{"1.1.1.1:53", "8.8.8.8:53"}))
	default:
		j.logf("Proving control of the names over port 80 (HTTP-01)")
		err = client.Challenge.SetHTTP01Provider(httpSolver{m})
	}
	if err != nil {
		return "", "", err
	}
	j.progress(30, "Waiting for the certificate authority")
	res, err := client.Certificate.Obtain(certificate.ObtainRequest{Domains: c.Domains, Bundle: true})
	if err != nil {
		return "", "", errors.New(explainACME(err))
	}
	return string(res.Certificate), string(res.PrivateKey), nil
}

// explainACME turns the most common failures into a sentence that says what to check.
func explainACME(err error) string {
	s := err.Error()
	switch {
	case strings.Contains(s, "rateLimited"):
		return "The certificate authority's rate limit was reached. Wabby will try again later. (" + truncate(s, 300) + ")"
	case strings.Contains(s, "NXDOMAIN") || strings.Contains(s, "no valid A records") || strings.Contains(s, "DNS problem"):
		return "A domain does not point to this server yet. Check its DNS record. (" + truncate(s, 300) + ")"
	case strings.Contains(s, "connection refused") || strings.Contains(s, "Timeout during connect") || strings.Contains(s, "unauthorized"):
		return "The certificate authority could not reach this server on the public port. Check port forwarding and the firewall. (" + truncate(s, 300) + ")"
	}
	return truncate(s, 600)
}

// startIssue runs issuance or renewal of one certificate as a background job.
func (m *Manager) startIssue(c *Certificate, author string) (*Job, error) {
	// The job runs on its own; work on a copy so the caller may go on changing its value.
	cp := *c
	cp.Domains = append([]string(nil), c.Domains...)
	c = &cp
	return m.startJob("certificate.issue", c.ID, author, "", func(ctx context.Context, j *jobRun) error {
		m.db.ExecContext(ctx, "UPDATE certificates SET status = CASE WHEN cert_pem = '' THEN 'issuing' ELSE status END, last_attempt = ? WHERE id = ?", now(), c.ID)
		j.logf("Certificate %s for %s", c.Name, strings.Join(c.Domains, ", "))
		j.progress(10, "Starting")
		var certPEM, keyPEM string
		var err error
		switch c.Source {
		case "internal":
			certPEM, keyPEM, err = m.issueInternal(ctx, c.Domains, c.KeyType)
		case "acme":
			certPEM, keyPEM, err = m.issueACME(ctx, c, j)
		default:
			err = errors.New("an imported certificate cannot be renewed by Wabby; import the new one")
		}
		if err == nil {
			j.progress(80, "Installing")
			err = m.storeCertMaterial(ctx, c.ID, certPEM, keyPEM)
		}
		if err != nil {
			failures := c.Failures + 1
			wait := time.Duration(5<<min(failures, 7)) * time.Minute
			if wait > 12*time.Hour {
				wait = 12 * time.Hour
			}
			m.db.ExecContext(ctx, `UPDATE certificates SET status = CASE WHEN cert_pem = '' THEN 'failed' ELSE status END, last_error = ?, failures = ?,
				next_attempt = ?, updated_at = ? WHERE id = ?`, truncate(err.Error(), 1000), failures,
				time.Now().Add(wait).UTC().Format(time.RFC3339Nano), now(), c.ID)
			m.hub.publish("certificates", nil)
			m.notify(ctx, "warning", "certificate", "Certificate for "+c.Name+" could not be issued", err.Error(), "cert-fail-"+c.ID)
			return err
		}
		j.logf("Installed. The engine serves it from now on.")
		m.notify(ctx, "info", "certificate", "Certificate for "+c.Name+" issued", strings.Join(c.Domains, ", "), "")
		return nil
	})
}

func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	x, y := append([]string{}, a...), append([]string{}, b...)
	sort.Strings(x)
	sort.Strings(y)
	for i := range x {
		if x[i] != y[i] {
			return false
		}
	}
	return true
}

func keyTypeLabel(id string) string {
	for _, k := range keyTypes {
		if k.ID == id {
			return k.Label
		}
	}
	return id
}

type certWant struct {
	id, name, mode, challenge, dns, keyType string
	domains                                 []string
}

// wantKeyType reads the key type of a published site. Sites saved before the choice existed
// have none, which means the default.
func wantKeyType(kt string) string {
	if kt == "" {
		return defaultKeyType
	}
	return kt
}

// certificateTick creates the certificates that published sites ask for, renews the ones that
// are close to their end and retries failures with growing pauses.
func (m *Manager) certificateTick(ctx context.Context) {
	m.certMu.Lock()
	defer m.certMu.Unlock()
	rev, err := m.activeRevision(ctx)
	if err != nil {
		return
	}
	d, err := rev.load()
	if err != nil {
		return
	}
	var wants []certWant
	for _, r := range d.Resources[kindSite] {
		var s SiteRes
		if json.Unmarshal(r.Data, &s) == nil && s.Enabled && s.TLS.Enabled && (s.CertMode == "auto" || s.CertMode == "internal") {
			wants = append(wants, certWant{s.ID, s.Name, s.CertMode, s.ACMEChallenge, s.DNSProviderID, wantKeyType(s.KeyType), s.Domains})
		}
	}
	for _, r := range d.Resources[kindRedirect] {
		var s RedirectRes
		if json.Unmarshal(r.Data, &s) == nil && s.Enabled && s.TLS && (s.CertMode == "auto" || s.CertMode == "internal") {
			wants = append(wants, certWant{"redirect-" + s.ID, s.Name, s.CertMode, s.ACMEChallenge, s.DNSProviderID, wantKeyType(s.KeyType), s.Domains})
		}
	}
	certs, err := m.listCerts(ctx)
	if err != nil {
		return
	}
	bySite := map[string]*Certificate{}
	for _, c := range certs {
		if c.SiteID != "" {
			bySite[c.SiteID] = c
		}
	}
	running := map[string]bool{}
	rows, err := m.db.QueryContext(ctx, "SELECT target_id FROM jobs WHERE kind = 'certificate.issue' AND status = 'running'")
	if err == nil {
		for rows.Next() {
			var id string
			rows.Scan(&id)
			running[id] = true
		}
		rows.Close()
	}
	wanted := map[string]bool{}
	for _, w := range wants {
		wanted[w.id] = true
		source := "acme"
		if w.mode == "internal" {
			source = "internal"
		}
		c := bySite[w.id]
		if c == nil {
			id, t := newID(), now()
			if _, err := m.db.ExecContext(ctx, `INSERT INTO certificates (id, name, domains, source, challenge, dns_provider_id, key_type, status, site_id, created_at, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, 'pending', ?, ?, ?)`, id, w.name, mustJSON(w.domains), source, w.challenge, w.dns, w.keyType, w.id, t, t); err != nil {
				continue
			}
			if c, err = m.getCert(ctx, id); err == nil {
				m.startIssue(c, "system")
			}
			continue
		}
		if running[c.ID] {
			continue
		}
		if c.Source != source || c.Challenge != w.challenge || c.DNSProviderID != w.dns || c.Name != w.name || c.KeyType != w.keyType || !coversAll(c.Domains, w.domains) {
			// A new key type needs a new certificate, like new names do.
			changedNames := !coversAll(c.Domains, w.domains) || c.Source != source || c.KeyType != w.keyType
			m.db.ExecContext(ctx, "UPDATE certificates SET name = ?, source = ?, challenge = ?, dns_provider_id = ?, key_type = ?, updated_at = ? WHERE id = ?",
				w.name, source, w.challenge, w.dns, w.keyType, now(), c.ID)
			if changedNames {
				c.Source, c.Challenge, c.DNSProviderID, c.KeyType, c.Domains, c.Failures = source, w.challenge, w.dns, w.keyType, w.domains, 0
				m.startIssue(c, "system")
				continue
			}
		}
	}
	st := m.settings(ctx)
	for _, c := range certs {
		if c.SiteID != "" && !wanted[c.SiteID] {
			// The site no longer asks for it: keep the certificate, stop managing it.
			m.db.ExecContext(ctx, "UPDATE certificates SET site_id = '', auto_renew = 0 WHERE id = ?", c.ID)
			continue
		}
		if running[c.ID] || c.Source == "imported" || !c.AutoRenew {
			continue
		}
		if c.NextAttempt != "" && time.Now().Before(parseTime(c.NextAttempt)) {
			continue
		}
		due := c.certPEM == "" && (c.Status == "failed" || c.Status == "pending")
		if c.NotAfter != "" && time.Until(parseTime(c.NotAfter)) < time.Duration(st.ACME.RenewDays)*24*time.Hour {
			due = true
		}
		if c.SiteID != "" {
			for _, w := range wants {
				if w.id == c.SiteID {
					c.Domains = w.domains
				}
			}
		}
		if due {
			m.startIssue(c, "system")
		}
	}
}

func coversAll(have, want []string) bool {
	set := map[string]bool{}
	for _, d := range have {
		set[d] = true
	}
	for _, d := range want {
		if !set[d] {
			return false
		}
	}
	return len(have) == len(want)
}

func (m *Manager) certRoutes() {
	m.route("GET", "/certificates", roleViewer, "Certificates", "List certificates", func(c *ctx) error {
		certs, err := m.listCerts(c.r.Context())
		if err != nil {
			return err
		}
		return c.ok(certs)
	})
	m.route("GET", "/dns-provider-types", roleViewer, "Certificates", "The DNS services Wabby can use, with the fields each one needs", func(c *ctx) error {
		return c.ok(dnsProviderTypes)
	})
	// The account Wabby requests public certificates with. It lives in the console settings; these
	// two routes let the certificate screens show and complete it in place, so a first request
	// does not start with a detour through Settings.
	m.route("GET", "/certificates/account", roleViewer, "Certificates", "Whether the certificate authority account is ready", func(c *ctx) error {
		st := m.settings(c.r.Context())
		out := map[string]any{
			"ready":     st.ACME.AgreeTOS && strings.Contains(st.ACME.Email, "@"),
			"emailSet":  strings.Contains(st.ACME.Email, "@"),
			"agreeTos":  st.ACME.AgreeTOS,
			"directory": st.ACME.Directory,
			"canEdit":   c.role() == roleAdmin,
		}
		if c.role() == roleAdmin {
			out["email"] = st.ACME.Email
		}
		return c.ok(out)
	})
	m.route("PUT", "/certificates/account", roleAdmin, "Certificates", "Set the contact email and accept the certificate authority's terms", func(c *ctx) error {
		var in struct {
			Email    string `json:"email"`
			AgreeTOS bool   `json:"agreeTos"`
		}
		if err := c.bind(&in); err != nil {
			return err
		}
		in.Email = strings.TrimSpace(in.Email)
		var f []fieldError
		if at := strings.Index(in.Email, "@"); at < 1 || at == len(in.Email)-1 || strings.ContainsAny(in.Email, " \t\r\n") || len(in.Email) > 254 {
			f = append(f, fe("email", "Enter an email address."))
		}
		if !in.AgreeTOS {
			f = append(f, fe("agreeTos", "The certificate authority issues certificates only to people who accept its terms."))
		}
		if len(f) > 0 {
			return errInvalid(f, "Check the marked fields.")
		}
		st := m.settings(c.r.Context())
		st.ACME.Email, st.ACME.AgreeTOS = in.Email, true
		if err := m.saveSetting(c.r.Context(), m.db, "console", st); err != nil {
			return err
		}
		c.audit("settings.update", "settings", "console", "Console settings", "Certificate account set")
		return c.noContent()
	})
	m.route("GET", "/certificates/ca", roleViewer, "Certificates", "The internal certificate authority (public part)", func(c *ctx) error {
		_, _, pemText, err := m.internalCA(c.r.Context())
		if err != nil {
			return err
		}
		if c.query("download") == "1" {
			c.w.Header().Set("Content-Type", "application/x-pem-file")
			c.w.Header().Set("Content-Disposition", `attachment; filename="wabby-internal-ca.pem"`)
			c.w.Write([]byte(pemText))
			return nil
		}
		leaf, _ := parseChain(pemText)
		fp := sha256.Sum256(leaf.Raw)
		return c.ok(map[string]any{"pem": pemText, "notAfter": leaf.NotAfter, "fingerprint": hex.EncodeToString(fp[:])})
	})
	m.route("GET", "/certificates/{id}", roleViewer, "Certificates", "One certificate", func(c *ctx) error {
		cert, err := m.getCert(c.r.Context(), c.param("id"))
		if err != nil {
			return err
		}
		return c.ok(map[string]any{"certificate": cert, "pem": cert.certPEM})
	})
	m.route("POST", "/certificates/import", roleOperator, "Certificates", "Import a certificate and its key", func(c *ctx) error {
		var in struct{ Name, CertPEM, KeyPEM string }
		if err := c.bind(&in); err != nil {
			return err
		}
		rctx := c.r.Context()
		leaf, err := parseChain(in.CertPEM)
		if err != nil {
			return errInvalid([]fieldError{{"certPem", err.Error()}}, "%s", err.Error())
		}
		if _, err := tls.X509KeyPair([]byte(in.CertPEM), []byte(in.KeyPEM)); err != nil {
			return errInvalid([]fieldError{{"keyPem", "The private key does not belong to this certificate, or it is protected by a password."}}, "The key does not match.")
		}
		if err := c.keepsConsoleCert(certDomains(leaf)); err != nil {
			return err
		}
		if strings.TrimSpace(in.Name) == "" {
			in.Name = leaf.Subject.CommonName
			if in.Name == "" && len(leaf.DNSNames) > 0 {
				in.Name = leaf.DNSNames[0]
			}
		}
		id, t := newID(), now()
		if _, err := m.db.ExecContext(rctx, `INSERT INTO certificates (id, name, domains, source, status, auto_renew, created_at, updated_at)
			VALUES (?, ?, '[]', 'imported', 'pending', 0, ?, ?)`, id, cutText(in.Name, 100), t, t); err != nil {
			return err
		}
		if err := m.storeCertMaterial(rctx, id, in.CertPEM, in.KeyPEM); err != nil {
			m.db.ExecContext(rctx, "DELETE FROM certificates WHERE id = ?", id)
			return errInvalid(nil, "%s", err.Error())
		}
		c.audit("certificate.import", "certificate", id, in.Name, "Certificate imported")
		cert, _ := m.getCert(rctx, id)
		return c.json(201, cert)
	})
	m.route("POST", "/certificates/request", roleOperator, "Certificates", "Request a certificate (Let's Encrypt or internal)", func(c *ctx) error {
		var in struct {
			Name, Source, Challenge, DNSProviderID, KeyType string
			Domains                                         []string
		}
		if err := c.bind(&in); err != nil {
			return err
		}
		rctx := c.r.Context()
		var f []fieldError
		domains := normDomains(in.Domains, &f)
		if len(domains) == 0 {
			f = append(f, fe("domains", "Enter at least one domain."))
		}
		if in.Source != "acme" && in.Source != "internal" {
			f = append(f, fe("source", "Choose acme or internal."))
		}
		mode := map[string]string{"acme": "auto", "internal": "internal"}[in.Source]
		checkCertMode(&mode, &in.Challenge, &in.DNSProviderID, domains, true, &f)
		if in.Source == "internal" {
			in.Challenge, in.DNSProviderID = "", ""
		}
		checkKeyType(&in.KeyType, &f)
		if len(f) > 0 {
			return errInvalid(f, "Check the marked fields.")
		}
		if err := c.keepsConsoleCert(domains); err != nil {
			return err
		}
		if strings.TrimSpace(in.Name) == "" {
			in.Name = domains[0]
		}
		id, t := newID(), now()
		if _, err := m.db.ExecContext(rctx, `INSERT INTO certificates (id, name, domains, source, challenge, dns_provider_id, key_type, status, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, 'pending', ?, ?)`, id, cutText(in.Name, 100), mustJSON(domains), in.Source, in.Challenge, in.DNSProviderID, in.KeyType, t, t); err != nil {
			return err
		}
		cert, _ := m.getCert(rctx, id)
		job, err := m.startIssue(cert, c.actor())
		if err != nil {
			return err
		}
		c.audit("certificate.request", "certificate", id, in.Name, "Certificate requested for "+strings.Join(domains, ", "))
		return c.json(202, map[string]any{"certificate": cert, "job": job})
	})
	m.route("POST", "/certificates/{id}/renew", roleOperator, "Certificates", "Renew now", func(c *ctx) error {
		cert, err := m.getCert(c.r.Context(), c.param("id"))
		if err != nil {
			return err
		}
		if cert.Source == "imported" {
			return errConflict("Wabby cannot renew an imported certificate. Import the new one instead.")
		}
		var busy int
		m.db.QueryRowContext(c.r.Context(), "SELECT COUNT(*) FROM jobs WHERE kind = 'certificate.issue' AND status = 'running' AND target_id = ?", cert.ID).Scan(&busy)
		if busy > 0 {
			return errConflict("This certificate is already being issued.")
		}
		job, err := m.startIssue(cert, c.actor())
		if err != nil {
			return err
		}
		c.audit("certificate.renew", "certificate", cert.ID, cert.Name, "Renewal started")
		return c.json(202, job)
	})
	m.route("PUT", "/certificates/{id}", roleOperator, "Certificates", "Rename or change automatic renewal", func(c *ctx) error {
		var in struct {
			Name      string
			AutoRenew bool
		}
		if err := c.bind(&in); err != nil {
			return err
		}
		cert, err := m.getCert(c.r.Context(), c.param("id"))
		if err != nil {
			return err
		}
		if strings.TrimSpace(in.Name) == "" {
			in.Name = cert.Name
		}
		if cert.Source == "imported" {
			in.AutoRenew = false
		}
		if cert.AutoRenew && !in.AutoRenew { // later nobody could open the console any more
			if err := c.keepsConsoleCert(cert.Domains); err != nil {
				return err
			}
		}
		if _, err := m.db.ExecContext(c.r.Context(), "UPDATE certificates SET name = ?, auto_renew = ?, updated_at = ? WHERE id = ?",
			cutText(in.Name, 100), in.AutoRenew, now(), cert.ID); err != nil {
			return err
		}
		c.audit("certificate.update", "certificate", cert.ID, in.Name, "Certificate settings changed")
		cert, _ = m.getCert(c.r.Context(), cert.ID)
		return c.ok(cert)
	})
	m.route("DELETE", "/certificates/{id}", roleOperator, "Certificates", "Delete a certificate", func(c *ctx) error {
		rctx := c.r.Context()
		cert, err := m.getCert(rctx, c.param("id"))
		if err != nil {
			return err
		}
		if cert.SiteID != "" {
			return errConflict("This certificate is managed for a site with automatic certificates. Change the site's certificate setting first, then publish.")
		}
		if err := c.keepsConsoleCert(cert.Domains); err != nil {
			return err
		}
		if _, err := m.db.ExecContext(rctx, "DELETE FROM certificates WHERE id = ?", cert.ID); err != nil {
			return err
		}
		m.deleteSecret(rctx, m.db, cert.keySecret)
		m.certsDirty.Store(true)
		m.kick()
		c.audit("certificate.delete", "certificate", cert.ID, cert.Name, "Certificate deleted")
		return c.noContent()
	})
	m.route("GET", "/certificates/{id}/export", roleAdmin, "Certificates", "Download a certificate with its private key", func(c *ctx) error {
		rctx := c.r.Context()
		if c.user == nil || !c.user.CanExportCerts {
			return errForbidden("Your account does not have the right to export private keys. An administrator can grant it under Users.")
		}
		cert, err := m.getCert(rctx, c.param("id"))
		if err != nil {
			return err
		}
		key, err := m.getSecret(rctx, cert.keySecret)
		if err != nil || key == "" {
			return errConflict("This certificate has no key yet.")
		}
		c.audit("certificate.export", "certificate", cert.ID, cert.Name, "Private key exported")
		c.w.Header().Set("Content-Type", "application/x-pem-file")
		c.w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.pem"`, safeFileName(cert.Name)))
		c.w.Header().Set("Cache-Control", "no-store")
		c.w.Write([]byte(cert.certPEM + "\n" + key))
		return nil
	})
}

func safeFileName(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "file"
	}
	return b.String()
}

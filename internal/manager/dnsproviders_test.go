package manager

import (
	"context"
	"crypto/ecdsa"
	"crypto/rsa"
	"strings"
	"testing"
)

// dummyValue is a made-up value of the right shape for a field. Nothing here is a real credential.
func dummyValue(typeID, key string) string {
	switch {
	case typeID == "gcloud":
		return `{"type":"service_account","project_id":"example-project","client_email":"wabby@example-project.iam.gserviceaccount.com","private_key":"not-a-real-key","token_uri":"https://oauth2.googleapis.com/token"}`
	case key == "endpoint" && typeID == "httpreq":
		return "https://dns-hook.example.com"
	case key == "endpoint":
		return "ovh-eu"
	case key == "clientIp":
		return "203.0.113.10"
	case key == "nameserver":
		return "ns1.example.com:53"
	case key == "tsigAlgorithm":
		return "hmac-sha256"
	case key == "tsigSecret":
		return "c2VjcmV0LXZhbHVl"
	case key == "region":
		return "eu-west-1"
	case typeID == "scaleway":
		return "11111111-2222-3333-4444-555555555555"
	case typeID == "ionos":
		return "prefix.value"
	}
	return "example-" + key
}

// Every provider in the list must build from the fields the interface asks for, without any
// environment variable and without a network call.
func TestDNSProviderTypesBuild(t *testing.T) {
	ids := map[string]bool{}
	secret := map[string]bool{}
	for _, typ := range dnsProviderTypes {
		if ids[typ.ID] || typ.Label == "" || len(typ.Fields) == 0 {
			t.Errorf("%s: duplicate, or without a label or fields", typ.ID)
		}
		ids[typ.ID] = true
		v := map[string]string{}
		for _, f := range typ.Fields {
			// A key is sealed by its path, so it must be secret in every type or in none.
			if was, seen := secret[f.Key]; seen && was != f.Secret {
				t.Errorf("%s: field %q is secret in one provider and plain in another", typ.ID, f.Key)
			}
			secret[f.Key] = f.Secret
			v[f.Key] = dummyValue(typ.ID, f.Key)
		}
		// Without the required fields it must refuse, not fall back to something else.
		if _, err := typ.solver(map[string]string{}); err == nil {
			t.Errorf("%s builds without any credentials", typ.ID)
		}
		if typ.online {
			continue
		}
		if p, err := typ.solver(v); err != nil || p == nil {
			t.Errorf("%s does not build from its fields: %v", typ.ID, err)
		}
	}
	if len(dnsProviderTypes) < 25 || dnsProviderTypes[0].ID != "cloudflare" {
		t.Errorf("%d types, first %s", len(dnsProviderTypes), dnsProviderTypes[0].ID)
	}
}

func TestDNSProviderFields(t *testing.T) {
	r := newRig(t)
	r.login()
	var types []dnsProviderType
	r.call("GET", "/dns-provider-types", nil, &types)
	if len(types) != len(dnsProviderTypes) || len(types[0].Fields) == 0 {
		t.Fatalf("type list: %d entries", len(types))
	}
	const key, secret = "godaddy-key-that-must-not-leak", "godaddy-secret-that-must-not-leak"
	id := r.create("dns-providers", map[string]any{"name": "GoDaddy", "type": "godaddy",
		"credentials": map[string]any{"apiKey": key, "apiSecret": secret, "unknown": "dropped"}})
	_, raw, _ := r.do("GET", "/dns-providers/"+id, nil)
	body := string(raw)
	if strings.Contains(body, key) || strings.Contains(body, secret) || strings.Contains(body, "dropped") ||
		!strings.Contains(body, `"apiKeySet":true`) || !strings.Contains(body, `"apiSecretSet":true`) {
		t.Errorf("provider answer: %s", body)
	}
	// Stored sealed, and the provider can be built from what is stored.
	ctx := context.Background()
	p, _ := loadRes[DNSProviderRes](r.m, ctx, kindDNS, id)
	if p.Credentials["apiKey"] == key || p.Credentials["apiSecret"] == secret || p.Token != "" {
		t.Errorf("stored in the clear: %+v", p)
	}
	if _, err := r.m.dnsSolver(p); err != nil {
		t.Errorf("build from the stored provider: %v", err)
	}
	// Saving again with empty secrets keeps them.
	r.call("PUT", "/dns-providers/"+id, map[string]any{"data": map[string]any{"name": "GoDaddy DNS", "type": "godaddy",
		"credentials": map[string]any{"apiKey": "", "apiSecret": ""}}}, nil)
	p, _ = loadRes[DNSProviderRes](r.m, ctx, kindDNS, id)
	if got, _ := r.m.unseal(p.Credentials["apiSecret"]); got != secret || p.Name != "GoDaddy DNS" {
		t.Errorf("after an edit without retyping: %q %q", got, p.Name)
	}
	// A plain field next to a secret one, and optional fields left out.
	aws := r.create("dns-providers", map[string]any{"name": "AWS", "type": "route53",
		"credentials": map[string]any{"accessKeyId": " AKIAEXAMPLE ", "secretAccessKey": "aws-secret-example"}})
	p, _ = loadRes[DNSProviderRes](r.m, ctx, kindDNS, aws)
	if p.Credentials["accessKeyId"] != "AKIAEXAMPLE" || p.Credentials["secretAccessKey"] == "aws-secret-example" || len(p.Credentials) != 2 {
		t.Errorf("route53 stored as %+v", p.Credentials)
	}
	// Missing fields, unknown types and a bad address are refused with the field named.
	if msg := r.fail(422, "POST", "/dns-providers", map[string]any{"data": map[string]any{"name": "x", "type": "godaddy", "credentials": map[string]any{"apiKey": "k"}}}); !strings.Contains(msg, "marked") && !strings.Contains(msg, "API secret") {
		t.Errorf("missing secret: %s", msg)
	}
	r.fail(422, "POST", "/dns-providers", map[string]any{"data": map[string]any{"name": "x", "type": "nothing", "token": "t"}})
	r.fail(422, "POST", "/dns-providers", map[string]any{"data": map[string]any{"name": "x", "type": "httpreq", "credentials": map[string]any{"endpoint": "ftp://example.com"}}})
	// Changing the type does not carry the old secrets along.
	r.fail(422, "PUT", "/dns-providers/"+id, map[string]any{"data": map[string]any{"name": "CF", "type": "cloudflare", "token": ""}})
	r.call("PUT", "/dns-providers/"+id, map[string]any{"data": map[string]any{"name": "CF", "type": "cloudflare", "token": "cf-token-example"}}, nil)
	p, _ = loadRes[DNSProviderRes](r.m, ctx, kindDNS, id)
	if len(p.Credentials) != 0 || p.Token == "" {
		t.Errorf("after changing the type: %+v", p)
	}
}

func TestCertificateKeyTypes(t *testing.T) {
	r := newRig(t)
	r.login()
	want := map[string]func(any) bool{
		"ec256":   func(k any) bool { e, ok := k.(*ecdsa.PublicKey); return ok && e.Curve.Params().BitSize == 256 },
		"ec384":   func(k any) bool { e, ok := k.(*ecdsa.PublicKey); return ok && e.Curve.Params().BitSize == 384 },
		"rsa2048": func(k any) bool { e, ok := k.(*rsa.PublicKey); return ok && e.N.BitLen() == 2048 },
		"rsa3072": func(k any) bool { e, ok := k.(*rsa.PublicKey); return ok && e.N.BitLen() == 3072 },
		"rsa4096": func(k any) bool { e, ok := k.(*rsa.PublicKey); return ok && e.N.BitLen() == 4096 },
	}
	if len(want) != len(keyTypes) {
		t.Fatalf("%d key types offered, %d tested", len(keyTypes), len(want))
	}
	for id, check := range want {
		var req struct {
			Certificate Certificate
			Job         Job
		}
		r.call("POST", "/certificates/request", map[string]any{"source": "internal", "domains": []string{id + ".test"}, "keyType": id}, &req)
		if j := r.waitJob(req.Job.ID); j.Status != "done" {
			t.Fatalf("%s: job %+v", id, j)
		}
		var got struct {
			Certificate Certificate
			PEM         string
		}
		r.call("GET", "/certificates/"+req.Certificate.ID, nil, &got)
		leaf, err := parseChain(got.PEM)
		if err != nil || !check(leaf.PublicKey) || got.Certificate.KeyType != id {
			t.Errorf("%s: certificate has key type %q (%T), %v", id, got.Certificate.KeyType, leaf.PublicKey, err)
		}
	}
	// Without a choice it is ECDSA P-256; a type that is not offered is refused.
	var req struct{ Certificate Certificate }
	r.call("POST", "/certificates/request", map[string]any{"source": "internal", "domains": []string{"plain.test"}}, &req)
	if req.Certificate.KeyType != "ec256" {
		t.Errorf("default key type %q", req.Certificate.KeyType)
	}
	r.fail(422, "POST", "/certificates/request", map[string]any{"source": "internal", "domains": []string{"bad.test"}, "keyType": "ec521"})
	bad := staticSite("Bad", "bad-site.test")
	bad["keyType"] = "rsa1024"
	r.fail(422, "POST", "/sites", map[string]any{"data": bad})

	// A site's choice is used for its certificate, and changing it issues a new certificate.
	site := staticSite("Keyed", "keyed.test")
	site["tls"] = map[string]any{"enabled": true}
	site["certMode"] = "internal"
	site["keyType"] = "rsa2048"
	siteID := r.create("sites", site)
	r.publish()
	r.m.certificateTick(context.Background())
	find := func() *Certificate {
		var certs []Certificate
		r.call("GET", "/certificates", nil, &certs)
		for i := range certs {
			if certs[i].SiteID == siteID {
				return &certs[i]
			}
		}
		return nil
	}
	waitFor(t, "the RSA certificate", func() bool { c := find(); return c != nil && c.Status == "valid" && c.KeyType == "rsa2048" })
	first := find().Fingerprint
	r.m.certificateTick(context.Background())
	if find().Fingerprint != first {
		t.Errorf("a second tick issued the certificate again")
	}
	site["keyType"] = "ec384"
	r.call("PUT", "/sites/"+siteID, map[string]any{"data": site}, nil)
	r.publish()
	r.m.certificateTick(context.Background())
	waitFor(t, "the new certificate", func() bool { c := find(); return c != nil && c.KeyType == "ec384" && c.Fingerprint != first })
}

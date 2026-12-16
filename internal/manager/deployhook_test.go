package manager

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"
)

// edgeSend is edge with a body.
func (r *rig) edgeSend(method, rawURL, body string, hdr ...string) (int, string) {
	r.t.Helper()
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "tcp", r.eng.Addr("http"))
	}}
	defer tr.CloseIdleConnections()
	req, _ := http.NewRequest(method, rawURL, strings.NewReader(body))
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	c := &http.Client{Transport: tr, Timeout: 10 * time.Second}
	resp, err := c.Do(req)
	if err != nil {
		r.t.Fatalf("%s %s: %v", method, rawURL, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// The webhook at the website's own address reaches the console's webhook of that site, also
// when the website is on the Strict profile, whose firewall refuses GitHub's JSON elsewhere.
func TestDeployWebhookOnTheWebsite(t *testing.T) {
	g := newGitServer(t, map[string]string{"index.html": "<h1>From Git</h1>"})
	r := newRig(t, func(o *Options) { o.GitTestCA = g.caFile })
	r.login()

	site := staticSite("Blog", "blog.test")
	site["profileId"] = "strict"
	site["deploy"] = map[string]any{"repo": g.URL + "/site.git", "branch": "main", "autoActivate": true}
	id := r.create("sites", site)
	r.publish()

	var dep struct {
		WebhookAddress, WebhookSecret string
	}
	r.call("GET", "/sites/"+id+"/deploy", nil, &dep)
	if !regexp.MustCompile(`^http://blog\.test/\.well-known/wabby/deploy/[0-9a-f]{32}$`).MatchString(dep.WebhookAddress) {
		t.Fatalf("webhook address %q", dep.WebhookAddress)
	}
	if strings.Contains(dep.WebhookAddress, dep.WebhookSecret) || strings.Contains(dep.WebhookAddress, id) {
		t.Errorf("the address gives away the secret or the website id: %s", dep.WebhookAddress)
	}

	// What GitHub sends: full of links, which the firewall reads as remote file inclusion.
	body := `{"ref":"refs/heads/main","after":"abc","compare":"https://github.com/me/site/compare/1...2",` +
		`"repository":{"html_url":"https://github.com/me/site","clone_url":"https://github.com/me/site.git"},` +
		`"head_commit":{"url":"https://github.com/me/site/commit/abc","message":"Update http://example.com/page"}}`
	mac := hmac.New(sha256.New, []byte(dep.WebhookSecret))
	mac.Write([]byte(body))
	good := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	gh := []string{"Content-Type", "application/json", "User-Agent", "GitHub-Hookshot/abc", "X-GitHub-Event", "push"}

	if code, _ := r.edgeSend("POST", "http://blog.test/anything", body, append(gh, "X-Hub-Signature-256", good)...); code != 403 {
		t.Errorf("the same body elsewhere on the website: %d, want 403 from the firewall", code)
	}

	if code, out := r.edgeSend("POST", dep.WebhookAddress, body, append(gh, "X-Hub-Signature-256", good)...); code != 202 {
		t.Fatalf("signed delivery at the website address: %d %s", code, out)
	}
	waitFor(t, "the deployed page", func() bool {
		resp, page := r.edge("GET", "http://blog.test/")
		return resp.StatusCode == 200 && strings.Contains(page, "From Git")
	})

	// What cannot be a delivery is refused by the engine; a wrong signature by the console.
	for _, c := range []struct {
		name, method, ctype, sig string
		want                     int
	}{
		{"wrong signature", "POST", "application/json", "sha256=" + strings.Repeat("0", 64), 401},
		{"no signature", "POST", "application/json", "", 401},
		{"GET", "GET", "", "", 405},
		{"not JSON", "POST", "text/plain", "sha256=x", 415},
	} {
		hdr := []string{"User-Agent", "GitHub-Hookshot/abc"}
		if c.ctype != "" {
			hdr = append(hdr, "Content-Type", c.ctype)
		}
		if c.sig != "" {
			hdr = append(hdr, "X-Hub-Signature-256", c.sig)
		}
		if code, _ := r.edgeSend(c.method, dep.WebhookAddress, body, hdr...); code != c.want {
			t.Errorf("%s: %d, want %d", c.name, code, c.want)
		}
	}
	// Nothing else of the console is reachable through the website.
	for _, p := range []string{"/.well-known/wabby/deploy/" + strings.Repeat("0", 32), "/.well-known/wabby/deploy/", "/api/v1/system/state"} {
		if code, out := r.edgeSend("POST", "http://blog.test"+p, body, append(gh, "X-Hub-Signature-256", good)...); code == 202 || code == 200 || strings.Contains(out, "signature") {
			t.Errorf("%s reached the console: %d %s", p, code, out)
		}
	}

	// The console reads at most two deliveries at a time.
	hookSlots <- struct{}{}
	hookSlots <- struct{}{}
	code, _ := r.edgeSend("POST", dep.WebhookAddress, body, append(gh, "X-Hub-Signature-256", good)...)
	<-hookSlots
	<-hookSlots
	if code != 429 {
		t.Errorf("a third delivery at the same time: %d, want 429", code)
	}
}

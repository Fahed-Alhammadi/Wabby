package engine

import (
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/fahed-alhammadi/wabby/internal/config"
)

// fakeConsole listens where the engine expects the console and answers like its webhook:
// 202 for the signature "sha256=good", 401 for anything else.
type fakeConsole struct {
	mu    sync.Mutex
	calls []*http.Request
}

func startFakeConsole(t *testing.T, te *testEngine) *fakeConsole {
	t.Helper()
	fc := &fakeConsole{}
	ln, err := net.Listen("unix", filepath.Join(te.dir, "ctl", "console.sock"))
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		fc.mu.Lock()
		fc.calls = append(fc.calls, r)
		fc.mu.Unlock()
		if r.Header.Get("X-Hub-Signature-256") != "sha256=good" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	})}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return fc
}

func (fc *fakeConsole) count() int {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	return len(fc.calls)
}

func (fc *fakeConsole) last() *http.Request {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	return fc.calls[len(fc.calls)-1]
}

const hookToken = "0123456789abcdef0123456789abcdef"

func hookSnapshot(te *testEngine, mod func(*config.Site, *config.SecurityProfile)) {
	te.writeFile("w/index.html", "site")
	s := site("w", []string{"w.test"}, staticRoute("r", "/", filepath.Join(te.sites, "w")))
	s.DeployHook = &config.DeployHook{Token: hookToken}
	prof := profile("p", "block")
	prof.Bots = config.BotPolicy{Mode: "block", Deny: []string{"hookshot"}}
	s.ProfileID = "p"
	if mod != nil {
		mod(&s, &prof)
	}
	snap := snapshot("r1", []config.Site{s})
	snap.Profiles = []config.SecurityProfile{prof}
	te.apply(snap)
}

func TestDeployHook(t *testing.T) {
	te := newTestEngine(t)
	fc := startFakeConsole(t, te)
	hookSnapshot(te, nil)
	addr := "http://w.test" + config.DeployHookPrefix + hookToken
	body := `{"repository":{"url":"https://github.com/me/site"}}`
	send := func(sig string, ctype ...string) int {
		t.Helper()
		ct := "application/json"
		if len(ctype) > 0 {
			ct = ctype[0]
		}
		h := []string{"Content-Type", ct, "User-Agent", "GitHub-Hookshot/1", "Cookie", "s=1", "Authorization", "Bearer x"}
		if sig != "" {
			h = append(h, "X-Hub-Signature-256", sig)
		}
		resp, _ := te.do("POST", addr+"?x=1", strings.NewReader(body), h...)
		return resp.StatusCode
	}

	// Passed on with the bot rule and the firewall left out, to the one webhook of the site.
	if code := send("sha256=good"); code != 202 {
		t.Fatalf("signed delivery: %d", code)
	}
	got := fc.last()
	if got.URL.Path != "/api/v1/hooks/deploy/w" || got.URL.RawQuery != "" {
		t.Errorf("console got %s", got.URL.String())
	}
	if got.Header.Get("Cookie") != "" || got.Header.Get("Authorization") != "" {
		t.Errorf("cookie or authorization passed on")
	}
	// Elsewhere the bot rule still applies.
	if resp, _ := te.get("http://w.test/", "User-Agent", "GitHub-Hookshot/1"); resp.StatusCode != 403 {
		t.Errorf("bot rule on the website: %d", resp.StatusCode)
	}

	// Refused by the engine without asking the console.
	n := fc.count()
	if code := send(""); code != 401 {
		t.Errorf("no signature: %d", code)
	}
	if resp, _ := te.get(addr); resp.StatusCode != 405 {
		t.Errorf("GET: %d", resp.StatusCode)
	}
	if code := send("sha256=good", "text/plain"); code != 415 {
		t.Errorf("not JSON: %d", code)
	}
	if fc.count() != n {
		t.Errorf("the console was asked for a request the engine should refuse")
	}
	if resp, _ := te.do("POST", "http://w.test"+config.DeployHookPrefix+"ffffffffffffffffffffffffffffffff", strings.NewReader(body),
		"Content-Type", "application/json", "X-Hub-Signature-256", "sha256=good"); resp.StatusCode == 202 || fc.count() != n {
		t.Errorf("another token reached the console: %d", resp.StatusCode)
	}

	// Works while the website is in maintenance.
	hookSnapshot(te, func(s *config.Site, _ *config.SecurityProfile) { s.Maintenance = &config.Maintenance{Enabled: true} })
	if code := send("sha256=good"); code != 202 {
		t.Errorf("during maintenance: %d", code)
	}
}

func TestDeployHookFlood(t *testing.T) {
	t.Run("rate limit", func(t *testing.T) {
		te := newTestEngine(t)
		startFakeConsole(t, te)
		hookSnapshot(te, nil)
		limited := 0
		for i := 0; i < hookPerIPBurst+5; i++ {
			resp, _ := te.do("POST", "http://w.test"+config.DeployHookPrefix+hookToken, strings.NewReader("{}"),
				"Content-Type", "application/json", "X-Hub-Signature-256", "sha256=good")
			if resp.StatusCode == 429 {
				limited++
				if resp.Header.Get("Retry-After") == "" {
					t.Errorf("429 without Retry-After")
				}
			}
		}
		if limited == 0 {
			t.Errorf("%d quick deliveries were never limited", hookPerIPBurst+5)
		}
	})
	t.Run("wrong signatures lead to a ban", func(t *testing.T) {
		te := newTestEngine(t)
		fc := startFakeConsole(t, te)
		hookSnapshot(te, func(_ *config.Site, p *config.SecurityProfile) {
			p.AutoBan = &config.AutoBan{Threshold: 3, WindowSec: 60, BanSec: 600}
		})
		post := func(sig string) int {
			resp, _ := te.do("POST", "http://w.test"+config.DeployHookPrefix+hookToken, strings.NewReader("{}"),
				"Content-Type", "application/json", "X-Hub-Signature-256", sig)
			return resp.StatusCode
		}
		for i := 0; i < 3; i++ {
			if code := post("sha256=bad"); code != 401 {
				t.Fatalf("wrong signature %d: %d", i, code)
			}
		}
		n := fc.count()
		if code := post("sha256=good"); code != 403 {
			t.Errorf("after three wrong signatures: %d, want 403 (banned)", code)
		}
		if fc.count() != n {
			t.Errorf("a banned address still reached the console")
		}
		if eventsOf(te, "hook") == 0 {
			t.Errorf("no security event for the refused deliveries")
		}
	})
}

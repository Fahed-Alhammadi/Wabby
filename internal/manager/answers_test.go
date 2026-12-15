package manager

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestAppAnswerSettings saves the answer settings of a profile through the API, publishes, and
// checks that the engine acts on them. It also checks that the Strict profile of a new install
// has the light layer on.
func TestAppAnswerSettings(t *testing.T) {
	r := newRig(t)
	r.login()
	var strict struct {
		Data struct {
			Responses struct{ HideServer, HideErrors bool }
		}
	}
	r.call("GET", "/profiles/strict", nil, &strict)
	if !strict.Data.Responses.HideServer || !strict.Data.Responses.HideErrors {
		t.Errorf("Strict profile: %+v", strict.Data.Responses)
	}

	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		w.Header().Set("Server", "nginx/1.18.0")
		w.Header().Set("Content-Type", "text/html")
		if q.URL.Path == "/crash" {
			w.WriteHeader(500)
			fmt.Fprint(w, "Fatal error: Uncaught PDOException in /var/www/db.php:12")
			return
		}
		fmt.Fprint(w, "<html><head><title>Index of /private</title></head><body><h1>Index of /private</h1><a href=\"keys.txt\">keys.txt</a></body></html>")
	}))
	defer app.Close()
	prof := r.create("profiles", map[string]any{"name": "Answers", "waf": map[string]any{"mode": "off"}, "bots": map[string]any{"mode": "off"},
		"geo": map[string]any{"mode": "off"}, "responses": map[string]any{"hideServer": true, "hideErrors": true, "inspect": "block", "inspectLimitBytes": 65536}})
	site := proxySite("App", "app.test", r.create("pools", poolFor("app", app.URL)))
	site["profileId"] = prof
	r.create("sites", site)
	r.publish()

	resp, body := r.edge("GET", "http://app.test/crash", "Accept", "text/html")
	if resp.StatusCode != 500 || strings.Contains(body, "PDOException") || resp.Header.Get("Server") != "" {
		t.Errorf("app error: %d server=%q %q", resp.StatusCode, resp.Header.Get("Server"), body)
	}
	resp, body = r.edge("GET", "http://app.test/", "Accept", "text/html")
	if resp.StatusCode != 502 || strings.Contains(body, "keys.txt") {
		t.Errorf("directory listing: %d %q", resp.StatusCode, body)
	}
	// A limit outside 4 KiB to 16 MiB, or an unknown mode, is refused when the profile is saved.
	msg := r.fail(422, "POST", "/profiles", map[string]any{"data": map[string]any{"name": "Bad", "waf": map[string]any{"mode": "off"}, "bots": map[string]any{"mode": "off"},
		"geo": map[string]any{"mode": "off"}, "responses": map[string]any{"inspect": "sometimes", "inspectLimitBytes": 10}}})
	if !strings.Contains(msg, "responses.inspect") || !strings.Contains(msg, "inspectLimitBytes") {
		t.Errorf("validation: %s", msg)
	}
}

package manager

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// The web interface is built by Vite into webui/dist and compiled into the console binary.
//
//go:embed all:webui/dist
var webFS embed.FS

func (m *Manager) serveUI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	dist, _ := fs.Sub(webFS, "webui/dist")
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if name == "" {
		name = "index.html"
	}
	if fi, err := fs.Stat(dist, name); err != nil || fi.IsDir() {
		// Unknown paths are pages of the single-page app, except things that look like files.
		if strings.HasPrefix(name, "assets/") || (path.Ext(name) != "" && path.Ext(name) != ".html") {
			http.NotFound(w, r)
			return
		}
		name = "index.html"
	}
	if _, err := fs.Stat(dist, "index.html"); err != nil {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusServiceUnavailable)
		w.Write([]byte("The web interface is not part of this build. Build it with \"make web\" and rebuild the console. The API is available under /api/v1.\n"))
		return
	}
	if strings.HasPrefix(name, "assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	http.ServeFileFS(w, r, dist, name)
}

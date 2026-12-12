package engine

import (
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"strings"

	"github.com/fahed-alhammadi/wabby/internal/config"
)

// staticHandler serves files from one folder. The folder is opened as an os.Root, so the
// operating system itself refuses any path or symbolic link that leads outside it.
type staticHandler struct {
	root   *os.Root
	cfg    *config.StaticAction
	prefix string
}

func newStaticHandler(cfg *config.StaticAction, route *config.Route) (*staticHandler, error) {
	root, err := os.OpenRoot(cfg.Root)
	if err != nil {
		return nil, fmt.Errorf("cannot open site folder %s: %v", cfg.Root, err)
	}
	h := &staticHandler{root: root, cfg: cfg}
	if cfg.StripPrefix && route.Match.PathType == config.PathPrefix {
		h.prefix = strings.TrimSuffix(route.Match.Path, "/")
	}
	return h, nil
}

func (h *staticHandler) close() { h.root.Close() }

// mimeTypes is a fixed table so the answer does not depend on the host's mime database.
var mimeTypes = map[string]string{
	".html": "text/html; charset=utf-8", ".htm": "text/html; charset=utf-8", ".css": "text/css; charset=utf-8",
	".js": "text/javascript; charset=utf-8", ".mjs": "text/javascript; charset=utf-8", ".json": "application/json",
	".map": "application/json", ".xml": "application/xml", ".txt": "text/plain; charset=utf-8",
	".md": "text/markdown; charset=utf-8", ".csv": "text/csv; charset=utf-8", ".svg": "image/svg+xml",
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp",
	".avif": "image/avif", ".ico": "image/x-icon", ".bmp": "image/bmp", ".woff": "font/woff", ".woff2": "font/woff2",
	".ttf": "font/ttf", ".otf": "font/otf", ".eot": "application/vnd.ms-fontobject", ".pdf": "application/pdf",
	".zip": "application/zip", ".gz": "application/gzip", ".tar": "application/x-tar", ".wasm": "application/wasm",
	".mp4": "video/mp4", ".webm": "video/webm", ".mp3": "audio/mpeg", ".ogg": "audio/ogg", ".wav": "audio/wav",
	".m4a": "audio/mp4", ".mov": "video/quicktime", ".webmanifest": "application/manifest+json",
	".rss": "application/rss+xml", ".atom": "application/atom+xml", ".yaml": "text/yaml; charset=utf-8",
	".yml": "text/yaml; charset=utf-8", ".ics": "text/calendar; charset=utf-8", ".apk": "application/vnd.android.package-archive",
	".dmg": "application/x-apple-diskimage", ".7z": "application/x-7z-compressed", ".epub": "application/epub+zip",
}

func contentType(name string) string {
	if t, ok := mimeTypes[strings.ToLower(path.Ext(name))]; ok {
		return t
	}
	return "application/octet-stream"
}

func compressible(ctype string) bool {
	return strings.HasPrefix(ctype, "text/") || strings.HasPrefix(ctype, "application/json") ||
		strings.HasPrefix(ctype, "application/xml") || strings.HasPrefix(ctype, "image/svg+xml") ||
		strings.HasPrefix(ctype, "application/manifest+json") || strings.HasPrefix(ctype, "application/wasm") ||
		strings.HasPrefix(ctype, "application/rss+xml") || strings.HasPrefix(ctype, "application/atom+xml")
}

// secretExt lists file types that are never served, whatever the folder contains.
var secretExt = map[string]bool{".pem": true, ".key": true, ".p12": true, ".pfx": true, ".jks": true,
	".keystore": true, ".kdbx": true}

// servable reports whether a relative path may be served: no hidden files or folders (except
// .well-known), no key material, no editor backups.
func servable(rel string) bool {
	if rel == "" {
		return true
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == "" {
			continue
		}
		if strings.HasPrefix(seg, ".") && seg != ".well-known" {
			return false
		}
		if strings.HasSuffix(seg, "~") {
			return false
		}
	}
	return !secretExt[strings.ToLower(path.Ext(rel))]
}

func (h *staticHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		plainError(w, r, http.StatusMethodNotAllowed, "")
		return
	}
	upath := r.URL.Path
	if h.prefix != "" {
		upath = strings.TrimPrefix(upath, h.prefix)
		if !strings.HasPrefix(upath, "/") {
			upath = "/" + upath
		}
	}
	// Collapse repeated slashes; dot segments were rejected before routing.
	for strings.Contains(upath, "//") {
		upath = strings.ReplaceAll(upath, "//", "/")
	}
	rel := strings.Trim(upath, "/")
	if !servable(rel) {
		h.notFound(w, r, upath)
		return
	}
	name := rel
	if name == "" {
		name = "."
	}
	f, err := h.root.Open(name)
	if err != nil {
		h.notFound(w, r, upath)
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		h.notFound(w, r, upath)
		return
	}
	if fi.IsDir() {
		if !strings.HasSuffix(r.URL.Path, "/") {
			target := r.URL.EscapedPath() + "/"
			for strings.HasPrefix(target, "//") {
				target = target[1:]
			}
			if r.URL.RawQuery != "" {
				target += "?" + r.URL.RawQuery
			}
			w.Header().Set("Location", target)
			w.WriteHeader(http.StatusPermanentRedirect)
			return
		}
		index := h.cfg.Index
		if len(index) == 0 {
			index = []string{"index.html"}
		}
		for _, ix := range index {
			iname := path.Join(rel, ix)
			if !servable(iname) {
				continue
			}
			if inf, err := h.root.Open(iname); err == nil {
				if ifi, err := inf.Stat(); err == nil && ifi.Mode().IsRegular() {
					h.serveFile(w, r, inf, ifi, iname, http.StatusOK)
					inf.Close()
					return
				}
				inf.Close()
			}
		}
		h.notFound(w, r, upath) // directory listings are never produced
		return
	}
	if !fi.Mode().IsRegular() || strings.HasSuffix(upath, "/") {
		h.notFound(w, r, upath)
		return
	}
	h.serveFile(w, r, f, fi, rel, http.StatusOK)
}

func acceptsEncoding(r *http.Request, enc string) bool {
	for _, part := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
		name, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		if strings.EqualFold(strings.TrimSpace(name), enc) {
			q := strings.TrimSpace(params)
			return q != "q=0" && q != "q=0.0" && q != "q=0.00" && q != "q=0.000"
		}
	}
	return false
}

func (h *staticHandler) serveFile(w http.ResponseWriter, r *http.Request, f *os.File, fi fs.FileInfo, rel string, status int) {
	hd := w.Header()
	ctype := contentType(rel)
	hd.Set("Content-Type", ctype)
	hd.Set("X-Content-Type-Options", "nosniff")
	if h.cfg.CacheControl != "" {
		hd.Set("Cache-Control", h.cfg.CacheControl)
	} else if strings.HasPrefix(ctype, "text/html") {
		hd.Set("Cache-Control", "no-cache")
	}
	etag := fmt.Sprintf(`W/"%x-%x"`, fi.Size(), fi.ModTime().UnixNano())

	if status != http.StatusOK {
		// Error documents are written as they are, with the error status.
		hd.Set("Cache-Control", "no-store")
		hd.Set("Content-Length", fmt.Sprint(fi.Size()))
		w.WriteHeader(status)
		if r.Method != http.MethodHead {
			io.Copy(w, f)
		}
		return
	}

	if h.cfg.Precompressed && r.Header.Get("Range") == "" {
		for _, v := range [][2]string{{"br", ".br"}, {"gzip", ".gz"}} {
			if !acceptsEncoding(r, v[0]) {
				continue
			}
			pf, err := h.root.Open(rel + v[1])
			if err != nil {
				continue
			}
			pfi, err := pf.Stat()
			if err != nil || !pfi.Mode().IsRegular() || pfi.ModTime().Before(fi.ModTime()) {
				pf.Close()
				continue
			}
			hd.Set("Content-Encoding", v[0])
			hd.Add("Vary", "Accept-Encoding")
			hd.Set("ETag", fmt.Sprintf(`W/"%x-%x-%s"`, pfi.Size(), pfi.ModTime().UnixNano(), v[0]))
			http.ServeContent(w, r, "", fi.ModTime(), pf)
			pf.Close()
			return
		}
	}
	if (h.cfg.Compress || h.cfg.Precompressed) && compressible(ctype) {
		hd.Add("Vary", "Accept-Encoding")
	}
	if h.cfg.Compress && compressible(ctype) && fi.Size() >= 1024 && fi.Size() <= 16<<20 &&
		r.Header.Get("Range") == "" && acceptsEncoding(r, "gzip") {
		gzTag := strings.TrimSuffix(etag, `"`) + `-gz"`
		hd.Set("ETag", gzTag)
		hd.Set("Last-Modified", fi.ModTime().UTC().Format(http.TimeFormat))
		if inm := r.Header.Get("If-None-Match"); inm != "" && etagListed(inm, gzTag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		hd.Set("Content-Encoding", "gzip")
		hd.Del("Content-Length")
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodHead {
			return
		}
		gz, _ := gzip.NewWriterLevel(w, gzip.BestSpeed)
		io.Copy(gz, f)
		gz.Close()
		return
	}
	hd.Set("ETag", etag)
	http.ServeContent(w, r, "", fi.ModTime(), f)
}

func etagListed(header, tag string) bool {
	if strings.TrimSpace(header) == "*" {
		return true
	}
	want := strings.TrimPrefix(tag, "W/")
	for _, t := range strings.Split(header, ",") {
		if strings.TrimPrefix(strings.TrimSpace(t), "W/") == want {
			return true
		}
	}
	return false
}

// notFound answers a missing file: the single-page-app fallback for page navigations, then the
// custom error document, then a plain 404.
func (h *staticHandler) notFound(w http.ResponseWriter, r *http.Request, upath string) {
	if h.cfg.SPA && wantsHTML(r) && path.Ext(upath) == "" {
		index := "index.html"
		if len(h.cfg.Index) > 0 {
			index = h.cfg.Index[0]
		}
		if f, fi, err := h.openRegular(index); err == nil {
			defer f.Close()
			w.Header().Set("Cache-Control", "no-cache")
			h.serveFile(w, r, f, fi, index, http.StatusOK)
			return
		}
	}
	if doc := strings.Trim(h.cfg.ErrorDocument, "/"); doc != "" && servable(doc) {
		if f, fi, err := h.openRegular(doc); err == nil {
			defer f.Close()
			h.serveFile(w, r, f, fi, doc, http.StatusNotFound)
			return
		}
	}
	plainError(w, r, http.StatusNotFound, "")
}

func (h *staticHandler) openRegular(name string) (*os.File, fs.FileInfo, error) {
	f, err := h.root.Open(name)
	if err != nil {
		return nil, nil, err
	}
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		f.Close()
		return nil, nil, errors.New("not a regular file")
	}
	return f, fi, nil
}

// wantsHTML is true for a browser page navigation: GET or HEAD that accepts text/html.
func wantsHTML(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	return strings.Contains(r.Header.Get("Accept"), "text/html")
}

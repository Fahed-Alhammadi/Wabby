package manager

import (
	"archive/zip"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/fahed-alhammadi/wabby/internal/config"
)

// A managed site's files live in numbered release folders:
//
//	<sites>/<site id>/releases/<n>/...
//	<sites>/<site id>/current -> releases/<n>
//
// The engine serves "current". Switching the link and asking the engine to reopen its folders
// makes a new release live in one step, and going back is the same step in reverse. Every file
// operation goes through os.Root, so a crafted path or a planted symlink cannot leave the folder.

const starterPage = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>%s</title>
<style>
  body { font: 16px/1.5 system-ui, sans-serif; margin: 0; min-height: 100vh; display: grid; place-items: center; background: #0B1220; color: #E5EAF3; }
  main { max-width: 32rem; padding: 2rem; text-align: center; }
  h1 { font-size: 1.5rem; margin: 0 0 .5rem; }
  p { color: #9AA7BD; margin: 0; }
</style>
</head>
<body>
<main>
  <h1>%s is online</h1>
  <p>This site has no content yet. Upload your files in the Wabby console under Sites, Files.</p>
</main>
</body>
</html>
`

// siteFolder is the name of a website's folder under the sites folder: the one given when its
// files were first created (after the website's name), or the id for older websites.
func (m *Manager) siteFolder(id string) string {
	var f string
	if m.db.QueryRow("SELECT folder FROM site_folders WHERE site_id = ?", id).Scan(&f) == nil && f != "" {
		return f
	}
	return id
}

func (m *Manager) siteDir(id string) string { return filepath.Join(m.opt.SitesDir, m.siteFolder(id)) }

// folderName turns a website's name into its folder name, as close to the name as typed as a
// folder allows: letters of any language, digits, spaces, dots, dashes and underscores stay, in
// their case; anything else (slashes, control characters, ...) becomes one dash. Spaces, dots and
// dashes at either end go, so the name is never hidden, "." or "..". It stays under 200 bytes, well
// below the 255 a folder name may have, leaving room for a "-2".
func folderName(name string) string {
	var b strings.Builder
	dash, n := false, 0
	for _, r := range strings.TrimSpace(name) {
		if n >= 64 || b.Len()+utf8.RuneLen(r) > 200 {
			break
		}
		switch {
		case unicode.IsSpace(r):
			if strings.HasSuffix(b.String(), " ") {
				continue // runs of spaces become one
			}
			b.WriteByte(' ')
			dash = false
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' || r == '-' || r == '_':
			b.WriteRune(r)
			dash = r == '-'
		case !dash:
			b.WriteByte('-')
			dash = true
		default:
			continue
		}
		n++
	}
	return strings.Trim(b.String(), " .-")
}

// nameSiteFolder gives a website without files yet a folder named after it. The name stays when
// the website is renamed later, so its files never move.
func (m *Manager) nameSiteFolder(ctx context.Context, siteID, name string) {
	var have int
	if m.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM site_folders WHERE site_id = ?", siteID).Scan(&have); have > 0 {
		return
	}
	if _, err := os.Lstat(filepath.Join(m.opt.SitesDir, siteID)); err == nil {
		return // an older website: its files are in the folder named by its id
	}
	base := folderName(name)
	if base == "" {
		return
	}
	// The plain name held by a website that is deleted but not yet published: wait for it.
	wants := ""
	var leaving int
	if m.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM site_folders WHERE folder = ? AND remove = 1", base).Scan(&leaving); leaving > 0 {
		wants = base
	}
	for i := 1; i < 1000; i++ {
		f := base
		if i > 1 {
			f = fmt.Sprintf("%s-%d", base, i)
		}
		if _, err := os.Lstat(filepath.Join(m.opt.SitesDir, f)); err == nil {
			continue
		}
		w := wants
		if f == base {
			w = ""
		}
		if _, err := m.db.ExecContext(ctx, "INSERT INTO site_folders (site_id, folder, wants) VALUES (?, ?, ?)", siteID, f, w); err == nil {
			return
		} else if !isUnique(err) {
			return
		}
	}
}

type leftoverFolder struct {
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Files    int    `json:"files"`
	Modified string `json:"modified"`
}

// leftoverFolders lists the folders in the sites folder that no website uses: left behind by a
// website deleted with its files kept (before 1.0.1 that was the default), or put there by hand.
// A folder still waiting to go with a deleted website is not one: it belongs to that website
// until the deletion is published.
func (m *Manager) leftoverFolders(ctx context.Context) []leftoverFolder {
	out := []leftoverFolder{}
	used := map[string]bool{}
	if rows, err := m.db.QueryContext(ctx, "SELECT folder FROM site_folders"); err == nil {
		for rows.Next() {
			var f string
			if rows.Scan(&f) == nil {
				used[f] = true
			}
		}
		rows.Close()
	}
	sites, _ := m.listResources(ctx, m.db, kindSite)
	for _, r := range sites {
		used[r.ID] = true // older websites keep the folder named by their id
	}
	entries, err := os.ReadDir(m.opt.SitesDir)
	if err != nil {
		return out
	}
	for _, e := range entries {
		n := e.Name()
		if !e.IsDir() || used[n] || strings.HasPrefix(n, ".") {
			continue
		}
		size, files := treeSize(filepath.Join(m.opt.SitesDir, n))
		mod := ""
		if fi, err := e.Info(); err == nil {
			mod = fi.ModTime().UTC().Format(time.RFC3339)
		}
		out = append(out, leftoverFolder{Name: n, Size: size, Files: files, Modified: mod})
	}
	return out
}

// removeDeletedSiteFolders removes the folders of websites deleted with their files, once the
// website is in neither the draft nor the running configuration, so nothing still serves them.
// A rollback to a revision that has the website again finds its folder gone.
// It reports whether it removed one, so a folder name became free.
func (m *Manager) removeDeletedSiteFolders(ctx context.Context) (removed bool) {
	rows, err := m.db.QueryContext(ctx, "SELECT site_id FROM site_folders WHERE remove = 1")
	if err != nil {
		return false
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	if len(ids) == 0 {
		return false
	}
	live := map[string]bool{}
	if rev, err := m.activeRevision(ctx); err == nil && rev != nil {
		d, err := rev.load()
		if err != nil {
			return false // unsure what runs: keep everything for now
		}
		for _, r := range d.Resources[kindSite] {
			live[r.ID] = true
		}
	}
	for _, id := range ids {
		if _, err := m.getResource(ctx, m.db, kindSite, id); err == nil || live[id] || !validID(id) {
			continue // back in the draft (a discarded draft), or still running
		}
		dir := m.siteDir(id)
		if err := os.RemoveAll(dir); err != nil {
			m.log.Warn("cannot remove the folder of a deleted website", "site", id, "error", err.Error())
			continue
		}
		m.db.ExecContext(ctx, "DELETE FROM releases WHERE site_id = ?", id)
		m.db.ExecContext(ctx, "DELETE FROM site_folders WHERE site_id = ?", id)
		m.log.Info("removed the folder of a deleted website", "site", id, "folder", filepath.Base(dir))
		removed = true
	}
	return removed
}

// reclaimFolderNames gives a website its plain folder name back when it got "name-2" only
// because a deleted website still held "name" (deleted and created again before publishing;
// site_folders.wants). Only a folder that still holds nothing but the untouched starter page is
// renamed: once it has files, they never move, and the wish is dropped. It reports whether a
// folder was renamed; the engine then needs the configuration again, since it knows each website
// by its folder's path.
func (m *Manager) reclaimFolderNames(ctx context.Context) (renamed bool) {
	rows, err := m.db.QueryContext(ctx, "SELECT site_id, folder, wants FROM site_folders WHERE remove = 0 AND wants != ''")
	if err != nil {
		return false
	}
	type row struct{ id, folder, wants string }
	var all []row
	for rows.Next() {
		var x row
		if rows.Scan(&x.id, &x.folder, &x.wants) == nil {
			all = append(all, x)
		}
	}
	rows.Close()
	for _, x := range all {
		base := x.wants
		var taken int
		m.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM site_folders WHERE folder = ?", base).Scan(&taken)
		if taken > 0 {
			continue
		}
		if _, err := os.Lstat(filepath.Join(m.opt.SitesDir, base)); err == nil {
			continue
		}
		if r, err := m.getResource(ctx, m.db, kindSite, x.id); err != nil || folderName(r.Name) != base {
			continue // not a website named like this any more
		}
		from := filepath.Join(m.opt.SitesDir, x.folder)
		if !onlyStarterPage(from) {
			m.db.ExecContext(ctx, "UPDATE site_folders SET wants = '' WHERE site_id = ?", x.id)
			continue
		}
		if err := os.Rename(from, filepath.Join(m.opt.SitesDir, base)); err != nil {
			continue
		}
		if _, err := m.db.ExecContext(ctx, "UPDATE site_folders SET folder = ?, wants = '' WHERE site_id = ?", base, x.id); err != nil {
			os.Rename(filepath.Join(m.opt.SitesDir, base), from)
			continue
		}
		m.log.Info("gave a website its folder name back", "site", x.id, "from", x.folder, "to", base)
		renamed = true
	}
	return renamed
}

// freeFolderNames removes the folders of deleted websites and gives their names back. It says
// whether the engine must load the configuration again.
func (m *Manager) freeFolderNames(ctx context.Context) bool {
	return m.removeDeletedSiteFolders(ctx) && m.reclaimFolderNames(ctx)
}

// starterPageRE matches the starter page of any website name, as initSiteFiles wrote it.
var starterPageRE = regexp.MustCompile("^" + strings.ReplaceAll(regexp.QuoteMeta(starterPage), "%s", "[^<]*") + "$")

// removeUnusedSiteFolders removes the folder of a website that serves no files of its own (it
// only passes requests on) when the folder holds nothing but the starter page Wabby put there.
// Earlier versions made such a folder for every website. A folder with anything else in it,
// a second release or a Git connection is never touched.
func (m *Manager) removeUnusedSiteFolders(ctx context.Context) {
	m.editMu.Lock()
	defer m.editMu.Unlock()
	draft, err := m.listResources(ctx, m.db, kindSite)
	if err != nil {
		return
	}
	inUse := map[string]bool{} // websites whose running configuration still serves their folder
	if rev, err := m.activeRevision(ctx); err == nil && rev != nil {
		if d, err := rev.load(); err == nil {
			for _, r := range d.Resources[kindSite] {
				inUse[r.ID] = siteUsesFiles(r.Data)
			}
		}
	}
	for _, r := range draft {
		var s SiteRes
		if json.Unmarshal(r.Data, &s) != nil || s.Deploy != nil || siteUsesFiles(r.Data) || inUse[r.ID] {
			continue
		}
		dir := m.siteDir(r.ID)
		if !onlyStarterPage(dir) {
			continue
		}
		var releases int
		if m.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM releases WHERE site_id = ? AND NOT (number = 1 AND source = 'system')", r.ID).Scan(&releases) != nil || releases > 0 {
			continue
		}
		if err := os.RemoveAll(dir); err != nil {
			m.log.Warn("cannot remove an unused site folder", "site", r.ID, "error", err.Error())
			continue
		}
		m.db.ExecContext(ctx, "DELETE FROM releases WHERE site_id = ?", r.ID)
		m.db.ExecContext(ctx, "DELETE FROM site_folders WHERE site_id = ?", r.ID)
		m.log.Info("removed the unused folder of a website that serves no files", "site", r.ID, "name", r.Name)
	}
}

// onlyStarterPage says whether a website folder is exactly what initSiteFiles made: the link
// "current", and release 1 with the untouched starter page.
func onlyStarterPage(dir string) bool {
	top, err := os.ReadDir(dir)
	if err != nil || len(top) != 2 {
		return false
	}
	for _, e := range top {
		if n := e.Name(); n != "current" && n != "releases" {
			return false
		}
	}
	if activeRelease(dir) != 1 {
		return false
	}
	if rels, err := os.ReadDir(filepath.Join(dir, "releases")); err != nil || len(rels) != 1 || rels[0].Name() != "1" || !rels[0].IsDir() {
		return false
	}
	files, err := os.ReadDir(filepath.Join(dir, "releases", "1"))
	if err != nil || len(files) != 1 || files[0].Name() != "index.html" || !files[0].Type().IsRegular() {
		return false
	}
	page, err := os.ReadFile(filepath.Join(dir, "releases", "1", "index.html"))
	return err == nil && len(page) < 4096 && starterPageRE.Match(page)
}

// uploadName is the name a browser sent for an uploaded file, with its folders when a whole
// folder was chosen. (Part.FileName drops the folders.)
func uploadName(part *multipart.Part) string {
	if _, params, err := mime.ParseMediaType(part.Header.Get("Content-Disposition")); err == nil && params["filename"] != "" {
		return params["filename"]
	}
	return part.FileName()
}

func htmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(s)
}

// initSiteFiles creates the first release of a new site with a small starter page.
func (m *Manager) initSiteFiles(ctx context.Context, siteID, author string) error {
	if !validID(siteID) {
		return errors.New("invalid site id")
	}
	name := siteID
	if r, err := m.getResource(ctx, m.db, kindSite, siteID); err == nil {
		name = r.Name
	}
	m.nameSiteFolder(ctx, siteID, name)
	dir := m.siteDir(siteID)
	if _, err := os.Lstat(filepath.Join(dir, "current")); err == nil {
		return nil
	}
	rel := filepath.Join(dir, "releases", "1")
	if err := os.MkdirAll(rel, 0o755); err != nil {
		return err
	}
	if entries, _ := os.ReadDir(rel); len(entries) == 0 {
		os.WriteFile(filepath.Join(rel, "index.html"), []byte(fmt.Sprintf(starterPage, htmlEscape(name), htmlEscape(name))), 0o644)
	}
	if err := switchLink(dir, 1); err != nil {
		return err
	}
	m.db.ExecContext(ctx, `INSERT OR IGNORE INTO releases (id, site_id, number, created_at, author, note, source) VALUES (?, ?, 1, ?, ?, 'Starter page', 'system')`,
		newID(), siteID, now(), author)
	return nil
}

// switchLink points "current" at a release in one atomic rename.
func switchLink(siteDir string, number int) error {
	tmp := filepath.Join(siteDir, fmt.Sprintf(".current-%s", randomToken(4)))
	if err := os.Symlink(filepath.Join("releases", strconv.Itoa(number)), tmp); err != nil {
		return err
	}
	if err := os.Rename(tmp, filepath.Join(siteDir, "current")); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func activeRelease(siteDir string) int {
	target, err := os.Readlink(filepath.Join(siteDir, "current"))
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(filepath.Base(target))
	return n
}

// reapply asks the engine to load the active revision again, which reopens every site folder.
func (m *Manager) reapply(ctx context.Context) error {
	m.publishMu.Lock()
	defer m.publishMu.Unlock()
	return m.reapplyLocked(ctx)
}

// reapplyLocked is reapply for a caller that holds publishMu. An engine that was started without
// the websites is left alone: it loads the folders when it gets a configuration again.
func (m *Manager) reapplyLocked(ctx context.Context) error {
	if st, err := m.engine.Status(ctx); err != nil || st.WithoutWebsites {
		return err
	}
	return m.sendActive(ctx)
}

// sendActive sends the active revision to the engine. The caller holds publishMu.
func (m *Manager) sendActive(ctx context.Context) error {
	rev, err := m.activeRevision(ctx)
	if err != nil {
		return nil
	}
	d, err := rev.load()
	if err != nil {
		return err
	}
	snap, err := m.compile(d, rev.Name)
	if err != nil {
		return err
	}
	hash, _ := snap.Hash()
	resp, err := m.engine.Apply(ctx, snap, hash)
	if err != nil {
		return err
	}
	if !resp.OK {
		return errors.New(resp.Message)
	}
	return nil
}

// cleanRel turns a path from the client into a clean path relative to the release folder.
func cleanRel(p string) (string, *apiError) {
	if strings.ContainsRune(p, 0) || !utf8.ValidString(p) || strings.Contains(p, "\\") {
		return "", errBad("This path is not allowed.")
	}
	c := strings.TrimPrefix(path.Clean("/"+p), "/")
	if c == "" {
		return ".", nil
	}
	if len(c) > 1024 {
		return "", errBad("This path is too long.")
	}
	return c, nil
}

// siteRoot opens the folder of a release (the active one when number is 0).
func (m *Manager) siteRoot(c *ctx, needWrite bool) (*os.Root, string, int, *apiError) {
	id := c.param("id")
	if !validID(id) {
		return nil, "", 0, errMissing
	}
	if _, err := m.getResource(c.r.Context(), m.db, kindSite, id); err != nil {
		return nil, "", 0, errMissing
	}
	if needWrite && (c.user == nil || !c.user.CanManageFiles) {
		return nil, "", 0, errForbidden("Your account may not change site files. An administrator can allow it under Users.")
	}
	if needWrite {
		if ae := c.keepsFiles(id); ae != nil {
			return nil, "", 0, ae
		}
	}
	dir := m.siteDir(id)
	n := c.queryInt("release", 0, 0, 1<<30)
	if n == 0 {
		n = activeRelease(dir)
	}
	if n == 0 {
		if err := m.initSiteFiles(c.r.Context(), id, c.actor()); err != nil {
			return nil, "", 0, &apiError{Status: 500, Code: "internal", Message: "The site folder could not be created."}
		}
		n = activeRelease(dir)
	}
	root, err := os.OpenRoot(filepath.Join(dir, "releases", strconv.Itoa(n)))
	if err != nil {
		return nil, "", 0, errMissing
	}
	return root, id, n, nil
}

var textExt = map[string]bool{".html": true, ".htm": true, ".css": true, ".js": true, ".mjs": true, ".json": true, ".txt": true, ".md": true,
	".xml": true, ".svg": true, ".csv": true, ".yml": true, ".yaml": true, ".toml": true, ".ini": true, ".php": true, ".map": true,
	".webmanifest": true, ".htaccess": true, ".ts": true, ".tsx": true, ".jsx": true, ".vue": true, ".conf": true}

func dirSize(root *os.Root, rel string) (size int64, files int) {
	fs.WalkDir(root.FS(), rel, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if fi, err := d.Info(); err == nil && fi.Mode().IsRegular() {
			size += fi.Size()
			files++
		}
		return nil
	})
	return
}

func (m *Manager) fileRoutes() {
	m.route("GET", "/site-folders/leftover", roleOperator, "Files", "Folders in the sites folder that belong to no website", func(c *ctx) error {
		return c.ok(m.leftoverFolders(c.r.Context()))
	})
	m.route("DELETE", "/site-folders/leftover/{name}", roleOperator, "Files", "Delete a folder that belongs to no website", func(c *ctx) error {
		if c.user == nil || !c.user.CanManageFiles {
			return errForbidden("Your account may not change site files.")
		}
		name := c.param("name")
		m.editMu.Lock()
		defer m.editMu.Unlock()
		for _, f := range m.leftoverFolders(c.r.Context()) {
			if f.Name == name {
				if err := os.RemoveAll(filepath.Join(m.opt.SitesDir, name)); err != nil {
					return errUnavailable("The folder could not be deleted: %v", err)
				}
				c.audit("file.leftover.delete", "folder", name, name, fmt.Sprintf("Folder without a website deleted (%d files)", f.Files))
				return c.noContent()
			}
		}
		return errMissing
	})
	m.route("GET", "/system/mounts", roleViewer, "Files", "Folders under /mounts that a website can be served from", func(c *ctx) error {
		rel, ae := cleanRel(c.query("path"))
		if ae != nil {
			return ae
		}
		out := []map[string]any{}
		root, err := os.OpenRoot(m.opt.MountsDir)
		if err != nil {
			return c.ok(map[string]any{"base": m.opt.MountsDir, "path": rel, "folders": out, "files": 0})
		}
		defer root.Close()
		f, err := root.Open(rel)
		if err != nil {
			return errMissing
		}
		defer f.Close()
		entries, _ := f.ReadDir(2000)
		files := 0
		for _, e := range entries {
			if e.IsDir() {
				out = append(out, map[string]any{"name": e.Name()})
			} else {
				files++
			}
		}
		sort.Slice(out, func(i, j int) bool { return out[i]["name"].(string) < out[j]["name"].(string) })
		return c.ok(map[string]any{"base": m.opt.MountsDir, "path": rel, "folders": out, "files": files})
	})
	m.route("GET", "/sites/{id}/files", roleViewer, "Files", "List a folder of a site", func(c *ctx) error {
		root, _, n, ae := m.siteRoot(c, false)
		if ae != nil {
			return ae
		}
		defer root.Close()
		rel, ae := cleanRel(c.query("path"))
		if ae != nil {
			return ae
		}
		f, err := root.Open(rel)
		if err != nil {
			return errMissing
		}
		defer f.Close()
		entries, err := f.ReadDir(5000)
		if err != nil && err != io.EOF {
			return errBad("This is not a folder.")
		}
		out := []map[string]any{}
		for _, e := range entries {
			fi, err := e.Info()
			if err != nil {
				continue
			}
			kind := "file"
			if e.IsDir() {
				kind = "dir"
			} else if fi.Mode()&os.ModeSymlink != 0 {
				kind = "link"
			}
			out = append(out, map[string]any{"name": e.Name(), "type": kind, "size": fi.Size(), "modTime": fi.ModTime().UTC(),
				"editable": kind == "file" && (textExt[strings.ToLower(path.Ext(e.Name()))] || strings.HasPrefix(e.Name(), ".")) && fi.Size() <= 2<<20})
		}
		sort.Slice(out, func(i, j int) bool {
			if out[i]["type"] != out[j]["type"] {
				return out[i]["type"] == "dir"
			}
			return strings.ToLower(out[i]["name"].(string)) < strings.ToLower(out[j]["name"].(string))
		})
		return c.ok(map[string]any{"path": rel, "release": n, "entries": out, "folder": m.siteFolder(c.param("id"))})
	})
	m.route("GET", "/sites/{id}/files/content", roleViewer, "Files", "Download a file", func(c *ctx) error {
		root, _, _, ae := m.siteRoot(c, false)
		if ae != nil {
			return ae
		}
		defer root.Close()
		rel, ae := cleanRel(c.query("path"))
		if ae != nil {
			return ae
		}
		f, err := root.Open(rel)
		if err != nil {
			return errMissing
		}
		defer f.Close()
		fi, err := f.Stat()
		if err != nil || !fi.Mode().IsRegular() {
			return errMissing
		}
		// Files are sent as downloads or plain text, never as HTML, so a site's own pages
		// cannot run scripts inside the console.
		if c.query("text") == "1" {
			if fi.Size() > 2<<20 {
				return errBad("This file is too large to edit here. Download it instead.")
			}
			c.w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		} else {
			c.w.Header().Set("Content-Type", "application/octet-stream")
			c.w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(rel)}))
		}
		c.w.Header().Set("Cache-Control", "no-store")
		http.ServeContent(c.w, c.r, "", fi.ModTime(), f)
		return nil
	})
	m.route("PUT", "/sites/{id}/files/content", roleOperator, "Files", "Save a text file", func(c *ctx) error {
		root, id, _, ae := m.siteRoot(c, true)
		if ae != nil {
			return ae
		}
		defer root.Close()
		rel, ae := cleanRel(c.query("path"))
		if ae != nil || rel == "." {
			return errBad("Choose a file name.")
		}
		body, err := io.ReadAll(http.MaxBytesReader(c.w, c.r.Body, 2<<20))
		if err != nil {
			return errBad("The file is larger than 2 MB. Upload it instead.")
		}
		if err := writeFileAtomic(root, rel, strings.NewReader(string(body)), -1); err != nil {
			return errBad("The file could not be saved: %v", pathErr(err))
		}
		c.audit("file.write", kindSite, id, rel, "File saved")
		return c.noContent()
	})
	m.route("POST", "/sites/{id}/files/upload", roleOperator, "Files", "Upload files into a folder", func(c *ctx) error {
		root, id, _, ae := m.siteRoot(c, true)
		if ae != nil {
			return ae
		}
		defer root.Close()
		dir, ae := cleanRel(c.query("path"))
		if ae != nil {
			return ae
		}
		limit := int64(m.settings(c.r.Context()).UploadMaxMB) << 20
		c.r.Body = http.MaxBytesReader(c.w, c.r.Body, limit)
		mr, err := c.r.MultipartReader()
		if err != nil {
			return errBad("Send the files as a multipart form.")
		}
		count := 0
		for {
			part, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				return err
			}
			if part.FileName() == "" {
				continue
			}
			// A browser sends a relative path for folder uploads; keep it, cleaned.
			name := uploadName(part)
			if rp := part.Header.Get("X-Relative-Path"); rp != "" {
				name = rp
			}
			rel, ae := cleanRel(path.Join(dir, filepath.ToSlash(name)))
			if ae != nil || rel == "." {
				return errBad("The file name %q is not allowed.", part.FileName())
			}
			if d := path.Dir(rel); d != "." {
				if err := root.MkdirAll(d, 0o755); err != nil {
					return errBad("The folder %s could not be created: %v", d, pathErr(err))
				}
			}
			if err := writeFileAtomic(root, rel, part, -1); err != nil {
				return err
			}
			count++
		}
		if count == 0 {
			return errBad("No file was sent.")
		}
		c.audit("file.upload", kindSite, id, dir, fmt.Sprintf("%d files uploaded", count))
		return c.ok(map[string]any{"files": count})
	})
	m.route("POST", "/sites/{id}/files/mkdir", roleOperator, "Files", "Create a folder", func(c *ctx) error {
		var in struct{ Path string }
		if err := c.bind(&in); err != nil {
			return err
		}
		root, id, _, ae := m.siteRoot(c, true)
		if ae != nil {
			return ae
		}
		defer root.Close()
		rel, ae := cleanRel(in.Path)
		if ae != nil || rel == "." {
			return errBad("Enter a folder name.")
		}
		if err := root.MkdirAll(rel, 0o755); err != nil {
			return errBad("The folder could not be created: %v", pathErr(err))
		}
		c.audit("file.mkdir", kindSite, id, rel, "Folder created")
		return c.noContent()
	})
	m.route("POST", "/sites/{id}/files/rename", roleOperator, "Files", "Rename or move a file or folder", func(c *ctx) error {
		var in struct{ From, To string }
		if err := c.bind(&in); err != nil {
			return err
		}
		root, id, _, ae := m.siteRoot(c, true)
		if ae != nil {
			return ae
		}
		defer root.Close()
		from, ae1 := cleanRel(in.From)
		to, ae2 := cleanRel(in.To)
		if ae1 != nil || ae2 != nil || from == "." || to == "." {
			return errBad("Enter both names.")
		}
		if _, err := root.Lstat(to); err == nil {
			return errConflict("%s already exists.", to)
		}
		if err := root.Rename(from, to); err != nil {
			return errBad("Renaming failed: %v", pathErr(err))
		}
		c.audit("file.rename", kindSite, id, from, "Renamed to "+to)
		return c.noContent()
	})
	m.route("DELETE", "/sites/{id}/files", roleOperator, "Files", "Delete a file or folder", func(c *ctx) error {
		root, id, _, ae := m.siteRoot(c, true)
		if ae != nil {
			return ae
		}
		defer root.Close()
		rel, ae := cleanRel(c.query("path"))
		if ae != nil || rel == "." {
			return errBad("Choose what to delete.")
		}
		if _, err := root.Lstat(rel); err != nil {
			return errMissing
		}
		if err := root.RemoveAll(rel); err != nil {
			return errBad("Deleting failed: %v", pathErr(err))
		}
		c.audit("file.delete", kindSite, id, rel, "Deleted")
		return c.noContent()
	})

	m.route("GET", "/sites/{id}/releases", roleViewer, "Releases", "Releases of a site", func(c *ctx) error {
		id := c.param("id")
		if _, err := m.getResource(c.r.Context(), m.db, kindSite, id); err != nil || !validID(id) {
			return errMissing
		}
		active := activeRelease(m.siteDir(id))
		rows, err := m.db.QueryContext(c.r.Context(), "SELECT number, created_at, author, note, size, files, source FROM releases WHERE site_id = ? ORDER BY number DESC", id)
		if err != nil {
			return err
		}
		defer rows.Close()
		out := []map[string]any{}
		for rows.Next() {
			var n, files int
			var size int64
			var created, author, note, source string
			rows.Scan(&n, &created, &author, &note, &size, &files, &source)
			out = append(out, map[string]any{"number": n, "createdAt": created, "author": author, "note": note, "size": size, "files": files,
				"source": source, "active": n == active})
		}
		return c.ok(out)
	})
	m.route("POST", "/sites/{id}/releases", roleOperator, "Releases", "Create a release from a ZIP file, or as a copy of the active one", func(c *ctx) error {
		id := c.param("id")
		rctx := c.r.Context()
		if _, err := m.getResource(rctx, m.db, kindSite, id); err != nil || !validID(id) {
			return errMissing
		}
		if c.user == nil || !c.user.CanManageFiles {
			return errForbidden("Your account may not change site files.")
		}
		if ae := c.keepsFiles(c.param("id")); ae != nil {
			return ae
		}
		note, activate := cutText(c.query("note"), 200), c.query("activate") == "1"
		var n int
		var replaced bool
		var err error
		if c.query("copy") == "1" {
			n, replaced, err = m.newRelease(rctx, id, c.actor(), note, "copy", func(dst string) error {
				src := filepath.Join(m.siteDir(id), "releases", strconv.Itoa(activeRelease(m.siteDir(id))))
				return copyTree(src, dst)
			})
		} else {
			limit := int64(m.settings(rctx).UploadMaxMB) << 20
			tmp, terr := os.CreateTemp(filepath.Join(m.opt.DataDir, "tmp"), "upload-*.zip")
			if terr != nil {
				return terr
			}
			defer os.Remove(tmp.Name())
			defer tmp.Close()
			size, cerr := io.Copy(tmp, http.MaxBytesReader(c.w, c.r.Body, limit))
			if cerr != nil {
				return cerr
			}
			n, replaced, err = m.newRelease(rctx, id, c.actor(), note, "zip", func(dst string) error {
				return extractZip(tmp, size, dst, limit*10)
			})
		}
		if err != nil {
			var ae *apiError
			if errors.As(err, &ae) {
				return ae
			}
			return errBad("The release could not be created: %v", err)
		}
		c.audit("release.create", kindSite, id, fmt.Sprintf("version %d", n), "Version created. "+note)
		if replaced {
			activate = true // it took the place of the starter page, which was live
		}
		if activate {
			if err := m.activateRelease(rctx, id, n); err != nil {
				return errUnavailable("Version %d was created but could not be made live: %v", n, err)
			}
			c.audit("release.activate", kindSite, id, fmt.Sprintf("version %d", n), "Version made live")
		}
		return c.json(201, map[string]any{"number": n, "active": activate, "replacedStarter": replaced})
	})
	m.route("POST", "/sites/{id}/releases/{n}/activate", roleOperator, "Releases", "Make a release live", func(c *ctx) error {
		id := c.param("id")
		n, _ := strconv.Atoi(c.param("n"))
		if _, err := m.getResource(c.r.Context(), m.db, kindSite, id); err != nil || !validID(id) || n < 1 {
			return errMissing
		}
		if c.user == nil || !c.user.CanManageFiles {
			return errForbidden("Your account may not change site files.")
		}
		if ae := c.keepsFiles(c.param("id")); ae != nil {
			return ae
		}
		if fi, err := os.Stat(filepath.Join(m.siteDir(id), "releases", strconv.Itoa(n))); err != nil || !fi.IsDir() {
			return errMissing
		}
		if err := m.activateRelease(c.r.Context(), id, n); err != nil {
			return errUnavailable("The release could not be made live: %v", err)
		}
		c.audit("release.activate", kindSite, id, fmt.Sprintf("version %d", n), "Version made live")
		return c.noContent()
	})
	m.route("DELETE", "/sites/{id}/releases/{n}", roleOperator, "Releases", "Delete a release that is not live", func(c *ctx) error {
		id := c.param("id")
		n, _ := strconv.Atoi(c.param("n"))
		if _, err := m.getResource(c.r.Context(), m.db, kindSite, id); err != nil || !validID(id) || n < 1 {
			return errMissing
		}
		if c.user == nil || !c.user.CanManageFiles {
			return errForbidden("Your account may not change site files.")
		}
		if ae := c.keepsFiles(c.param("id")); ae != nil {
			return ae
		}
		if activeRelease(m.siteDir(id)) == n {
			return errConflict("This release is live. Make another one live first.")
		}
		os.RemoveAll(filepath.Join(m.siteDir(id), "releases", strconv.Itoa(n)))
		m.db.ExecContext(c.r.Context(), "DELETE FROM releases WHERE site_id = ? AND number = ?", id, n)
		c.audit("release.delete", kindSite, id, fmt.Sprintf("version %d", n), "Version deleted")
		return c.noContent()
	})

	m.route("GET", "/sites/{id}/deploy", roleOperator, "Deployments", "Git settings and the webhook address of a site", func(c *ctx) error {
		s, err := loadRes[SiteRes](m, c.r.Context(), kindSite, c.param("id"))
		if err != nil {
			return errMissing
		}
		if s.Deploy == nil {
			return c.ok(map[string]any{"configured": false})
		}
		secret, _ := m.unseal(s.Deploy.WebhookSecret)
		_, gitErr := exec.LookPath("git")
		return c.ok(map[string]any{"configured": true, "repo": s.Deploy.Repo, "branch": s.Deploy.Branch, "subdir": s.Deploy.Subdir,
			"webhookPath": "/api/v1/hooks/deploy/" + s.ID, "webhookSecret": secret, "gitAvailable": gitErr == nil,
			"webhookAddress": m.siteHookAddress(s, secret)})
	})
	m.route("POST", "/sites/{id}/deploy", roleOperator, "Deployments", "Fetch the repository now and create a release", func(c *ctx) error {
		if c.user == nil || !c.user.CanManageFiles {
			return errForbidden("Your account may not change site files.")
		}
		if ae := c.keepsFiles(c.param("id")); ae != nil {
			return ae
		}
		job, ae := m.startDeploy(c.r.Context(), c.param("id"), c.actor())
		if ae != nil {
			return ae
		}
		c.audit("deploy.start", kindSite, c.param("id"), "", "Deployment started")
		return c.json(202, job)
	})
	// The webhook is public by nature: the forge calls it. It is protected by the per-site
	// secret, and the same delivery is accepted only once.
	m.route("POST", "/hooks/deploy/{id}", rolePublic, "Deployments", "Webhook for GitHub, GitLab, Gitea or Forgejo", func(c *ctx) error {
		// At most two deliveries are read at a time: a flood of fake ones is answered at once
		// and cannot keep the console busy for the people using it.
		select {
		case hookSlots <- struct{}{}:
			defer func() { <-hookSlots }()
		default:
			c.w.Header().Set("Retry-After", "5")
			return &apiError{Status: 429, Code: "busy", Message: "Wabby is handling other deliveries. Try again shortly."}
		}
		rctx := c.r.Context()
		body, err := c.readBody(config.MaxDeployHookBytes)
		if err != nil {
			return errBad("The request is too large.")
		}
		s, err := loadRes[SiteRes](m, rctx, kindSite, c.param("id"))
		if err != nil || s.Deploy == nil {
			return errMissing
		}
		secret, _ := m.unseal(s.Deploy.WebhookSecret)
		ok := false
		if sig := c.r.Header.Get("X-Hub-Signature-256"); sig != "" && secret != "" {
			mac := hmac.New(sha256.New, []byte(secret))
			mac.Write(body)
			ok = hmac.Equal([]byte(sig), []byte("sha256="+hex.EncodeToString(mac.Sum(nil))))
		} else if tok := c.r.Header.Get("X-Gitlab-Token"); tok != "" && secret != "" {
			ok = constEq(tok, secret)
		}
		if !ok {
			m.auditRaw(rctx, "webhook", "", c.ip, "deploy.webhook", kindSite, s.ID, s.Name, "denied", "Webhook with a wrong or missing signature")
			return &apiError{Status: 401, Code: "unauthorized", Message: "The signature is not valid."}
		}
		// Only a push to the branch Wabby deploys starts a deployment. A CI workflow that builds
		// main and pushes the result to a deploy branch sends two pushes; the first one is not ours.
		if ev := c.r.Header.Get("X-GitHub-Event"); ev == "ping" {
			return c.json(200, map[string]any{"status": "Wabby received the test delivery."})
		}
		var push struct {
			Ref string `json:"ref"`
		}
		if json.Unmarshal(body, &push) == nil && push.Ref != "" && push.Ref != "refs/heads/"+s.Deploy.Branch {
			return c.json(200, map[string]any{"status": "Ignored: a push to " + strings.TrimPrefix(push.Ref, "refs/heads/") + ", not to " + s.Deploy.Branch + "."})
		}
		// A delivery is recognised by its content, not by the delivery id header: that header is
		// outside the signature, so a captured request could be sent again under a new id.
		sum := sha256.Sum256(body)
		if _, err := m.db.ExecContext(rctx, "INSERT INTO webhook_deliveries (id, site_id, time) VALUES (?, ?, ?)",
			s.ID+":"+hex.EncodeToString(sum[:]), s.ID, now()); isUnique(err) {
			return c.json(200, map[string]any{"status": "This delivery was already handled."})
		}
		job, ae := m.startDeploy(rctx, s.ID, "webhook")
		if ae != nil {
			return ae
		}
		m.auditRaw(rctx, "webhook", "", c.ip, "deploy.webhook", kindSite, s.ID, s.Name, "ok", "Deployment started by webhook")
		return c.json(202, map[string]any{"job": job.ID})
	})
}

// hookSlots limits how many webhook deliveries the console reads at the same time.
var hookSlots = make(chan struct{}, 2)

// siteHookAddress is the webhook address at the website's own first domain (not a wildcard),
// or "" when the website has none.
func (m *Manager) siteHookAddress(s *SiteRes, secret string) string {
	if secret == "" {
		return ""
	}
	for _, d := range s.Domains {
		if strings.HasPrefix(d, "*.") {
			continue
		}
		scheme, port, def := "http", m.opt.PublicHTTPPort, 80
		if s.TLS.Enabled {
			scheme, port, def = "https", m.opt.PublicHTTPSPort, 443
		}
		host := d
		if port != 0 && port != def {
			host = net.JoinHostPort(d, strconv.Itoa(port))
		}
		return scheme + "://" + host + config.DeployHookPrefix + deployHookToken(secret)
	}
	return ""
}

// deployHookToken is the last part of a website's own webhook address. It comes from the
// webhook secret, so a new secret also moves the address, and it tells nothing about the secret.
func deployHookToken(secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("wabby deploy webhook address"))
	return hex.EncodeToString(mac.Sum(nil))[:32]
}

func pathErr(err error) string {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}

// writeFileAtomic writes to a temporary name and renames, so a half-written file is never served.
func writeFileAtomic(root *os.Root, rel string, src io.Reader, limit int64) error {
	tmp := path.Join(path.Dir(rel), ".wabby-upload-"+randomToken(6))
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	if limit >= 0 {
		src = io.LimitReader(src, limit)
	}
	_, err = io.Copy(f, src)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = root.Rename(tmp, rel)
	}
	if err != nil {
		root.Remove(tmp)
	}
	return err
}

// newRelease creates the next numbered folder and fills it with fill.
// newRelease makes a new version from fill. While the website still holds only Wabby's untouched
// starter page, the first real version (an upload or a deploy, not a copy) takes its place as
// version 1; replaced says so, and the caller makes it live, since the starter page was.
func (m *Manager) newRelease(ctx context.Context, siteID, author, note, source string, fill func(dst string) error) (n int, replaced bool, err error) {
	dir := m.siteDir(siteID)
	if err := os.MkdirAll(filepath.Join(dir, "releases"), 0o755); err != nil {
		return 0, false, err
	}
	if source != "copy" && onlyStarterPage(dir) {
		var others int
		m.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM releases WHERE site_id = ? AND NOT (number = 1 AND source = 'system')", siteID).Scan(&others)
		if others == 0 {
			if err := m.replaceStarter(ctx, dir, siteID, author, note, source, fill); err != nil {
				return 0, false, err
			}
			return 1, true, nil
		}
	}
	m.db.QueryRowContext(ctx, "SELECT COALESCE(MAX(number), 0) FROM releases WHERE site_id = ?", siteID).Scan(&n)
	for {
		n++
		if _, err := os.Lstat(filepath.Join(dir, "releases", strconv.Itoa(n))); os.IsNotExist(err) {
			break
		}
	}
	staging := filepath.Join(dir, "releases", fmt.Sprintf(".staging-%d-%s", n, randomToken(4)))
	if err := os.MkdirAll(staging, 0o755); err != nil {
		return 0, false, err
	}
	if err := fill(staging); err != nil {
		os.RemoveAll(staging)
		return 0, false, err
	}
	final := filepath.Join(dir, "releases", strconv.Itoa(n))
	if err := os.Rename(staging, final); err != nil {
		os.RemoveAll(staging)
		return 0, false, err
	}
	ctx = context.WithoutCancel(ctx) // the version is there now, also when Wabby stops at this moment
	size, files := treeSize(final)
	_, err = m.db.ExecContext(ctx, `INSERT INTO releases (id, site_id, number, created_at, author, note, size, files, source) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		newID(), siteID, n, now(), author, note, size, files, source)
	return n, false, err
}

// replaceStarter fills a new folder, then puts it where the starter page was (version 1, which
// "current" already points to). Visitors see the starter page or the new site, at most a
// missing page for the moment between the two renames.
func (m *Manager) replaceStarter(ctx context.Context, dir, siteID, author, note, source string, fill func(dst string) error) error {
	tag := randomToken(4)
	staging := filepath.Join(dir, "releases", ".staging-1-"+tag)
	if err := os.MkdirAll(staging, 0o755); err != nil {
		return err
	}
	if err := fill(staging); err != nil {
		os.RemoveAll(staging)
		return err
	}
	one := filepath.Join(dir, "releases", "1")
	old := filepath.Join(dir, "releases", ".starter-"+tag)
	ctx = context.WithoutCancel(ctx) // from here on to the end, also when Wabby stops meanwhile
	if err := os.Rename(one, old); err != nil {
		os.RemoveAll(staging)
		return err
	}
	if err := os.Rename(staging, one); err != nil {
		os.Rename(old, one)
		os.RemoveAll(staging)
		return err
	}
	os.RemoveAll(old)
	size, files := treeSize(one)
	m.db.ExecContext(ctx, "DELETE FROM releases WHERE site_id = ?", siteID)
	_, err := m.db.ExecContext(ctx, `INSERT INTO releases (id, site_id, number, created_at, author, note, size, files, source) VALUES (?, ?, 1, ?, ?, ?, ?, ?, ?)`,
		newID(), siteID, now(), author, note, size, files, source)
	return err
}

func treeSize(root string) (size int64, files int) {
	filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if fi, err := d.Info(); err == nil {
				size += fi.Size()
				files++
			}
		}
		return nil
	})
	return size, files
}

func (m *Manager) activateRelease(ctx context.Context, siteID string, n int) error {
	dir := m.siteDir(siteID)
	prev := activeRelease(dir)
	if err := switchLink(dir, n); err != nil {
		return err
	}
	if !m.engineOnline.Load() {
		// The link is switched; the engine picks it up when it next loads the configuration.
		return nil
	}
	if err := m.reapply(ctx); err != nil {
		if prev > 0 {
			switchLink(dir, prev)
		}
		return err
	}
	m.hub.publish("releases", map[string]any{"site": siteID})
	return nil
}

// extractZip unpacks an uploaded archive. It refuses anything that would leave the folder,
// links, device files, and archives that unpack to far more than they claim.
func extractZip(f *os.File, size int64, dst string, maxBytes int64) error {
	zr, err := zip.NewReader(f, size)
	if err != nil {
		return errBad("This is not a valid ZIP file.")
	}
	if len(zr.File) > 100000 {
		return errBad("The archive holds more than 100,000 entries.")
	}
	// If everything sits in one top folder (as most archives do), that folder is dropped.
	prefix := ""
	for i, zf := range zr.File {
		name := strings.TrimPrefix(path.Clean("/"+strings.ReplaceAll(zf.Name, "\\", "/")), "/")
		if strings.HasPrefix(name, "__MACOSX/") || name == "" {
			continue
		}
		top, _, found := strings.Cut(name, "/")
		if !found && !zf.FileInfo().IsDir() {
			prefix = ""
			break
		}
		if i == 0 || prefix == "" {
			prefix = top
		} else if prefix != top {
			prefix = ""
			break
		}
	}
	root, err := os.OpenRoot(dst)
	if err != nil {
		return err
	}
	defer root.Close()
	var written int64
	count := 0
	for _, zf := range zr.File {
		raw := strings.ReplaceAll(zf.Name, "\\", "/")
		if strings.HasPrefix(raw, "/") || strings.Contains("/"+raw+"/", "/../") {
			return errBad("The archive contains a path that points outside the site folder (%s).", truncate(zf.Name, 80))
		}
		name := path.Clean(raw)
		if strings.HasPrefix(name, "__MACOSX/") || path.Base(name) == ".DS_Store" || name == "." {
			continue
		}
		if prefix != "" {
			if name == prefix {
				continue
			}
			name = strings.TrimPrefix(name, prefix+"/")
		}
		mode := zf.Mode()
		switch {
		case mode.IsDir():
			if err := root.MkdirAll(name, 0o755); err != nil {
				return err
			}
			continue
		case mode&os.ModeSymlink != 0:
			return errBad("The archive contains a link (%s). Links are not allowed in a site.", truncate(name, 80))
		case !mode.IsRegular():
			return errBad("The archive contains a special file (%s).", truncate(name, 80))
		}
		if d := path.Dir(name); d != "." {
			if err := root.MkdirAll(d, 0o755); err != nil {
				return err
			}
		}
		rc, err := zf.Open()
		if err != nil {
			return errBad("The archive is damaged (%s).", truncate(name, 80))
		}
		out, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
		if err != nil {
			rc.Close()
			return err
		}
		n, err := io.Copy(out, io.LimitReader(rc, maxBytes-written+1))
		out.Close()
		rc.Close()
		if err != nil {
			return errBad("The archive is damaged (%s).", truncate(name, 80))
		}
		written += n
		if written > maxBytes {
			return errBad("The archive unpacks to more than %d MB, which is over the limit.", maxBytes>>20)
		}
		count++
	}
	if count == 0 {
		return errBad("The archive holds no files.")
	}
	return nil
}

// copyTree copies regular files and folders. Links and special files are left out.
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		if rel == "." {
			return nil
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(filepath.Join(dst, rel), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			return err
		}
		_, err = io.Copy(out, in)
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		return err
	})
}

// startDeploy fetches a site's repository and turns it into a release. Nothing from the
// repository is executed: no hooks, no build step, no submodules.
func (m *Manager) startDeploy(ctx context.Context, siteID, author string) (*Job, *apiError) {
	s, err := loadRes[SiteRes](m, ctx, kindSite, siteID)
	if err != nil {
		return nil, errMissing
	}
	if s.Deploy == nil {
		return nil, errConflict("This site has no repository configured.")
	}
	gitPath, err := exec.LookPath("git")
	if err != nil {
		return nil, errUnavailable("Git is not installed in the console, so repositories cannot be fetched.")
	}
	var busy int
	m.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM jobs WHERE kind = 'deploy.git' AND status = 'running' AND target_id = ?", siteID).Scan(&busy)
	if busy > 0 {
		return nil, errConflict("A deployment of this site is already running.")
	}
	dep := *s.Deploy
	token, _ := m.unseal(dep.Token)
	job, err := m.startJob("deploy.git", siteID, author, "", func(ctx context.Context, j *jobRun) error {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		defer cancel()
		work, err := os.MkdirTemp(filepath.Join(m.opt.DataDir, "tmp"), "git-*")
		if err != nil {
			return err
		}
		defer os.RemoveAll(work)
		j.logf("Fetching %s (branch %s)", dep.Repo, dep.Branch)
		j.progress(10, "Fetching the repository")
		args := []string{"-c", "protocol.allow=never", "-c", "protocol.https.allow=always", "-c", "core.symlinks=false",
			"-c", "core.hooksPath=/dev/null", "-c", "credential.helper="}
		if m.opt.GitTestCA != "" {
			args = append(args, "-c", "http.sslCAInfo="+m.opt.GitTestCA)
		}
		args = append(args, "clone", "--depth", "1", "--single-branch", "--no-tags",
			"--no-recurse-submodules", "--branch", dep.Branch, "--", dep.Repo, filepath.Join(work, "repo"))
		cmd := exec.CommandContext(ctx, gitPath, args...)
		// Git starts a program of its own for the network. Both end together, or stopping Wabby would wait for the server.
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
		cmd.WaitDelay = 5 * time.Second
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + work, "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
			"GIT_ASKPASS=/bin/false", "LC_ALL=C"}
		if token != "" {
			// The token travels in the environment, not on the command line, so it does not
			// show up in the process list or in the job log. Git would send it to wherever the server
			// redirects, so with a token it follows no redirect.
			cmd.Env = append(cmd.Env, "GIT_CONFIG_COUNT=2", "GIT_CONFIG_KEY_0=http.extraHeader",
				"GIT_CONFIG_VALUE_0=Authorization: Basic "+base64.StdEncoding.EncodeToString([]byte("x-access-token:"+token)),
				"GIT_CONFIG_KEY_1=http.followRedirects", "GIT_CONFIG_VALUE_1=false")
		}
		out, err := cmd.CombinedOutput()
		if err != nil {
			msg := string(out)
			if token != "" {
				msg = strings.ReplaceAll(msg, token, "***")
			}
			j.logf("%s", truncate(strings.TrimSpace(msg), 2000))
			if token != "" && strings.Contains(msg, "The requested URL returned error: 3") {
				j.logf("The server redirects to another address. With a token Wabby does not follow. Enter the address it leads to.")
			}
			return errors.New("the repository could not be fetched; the job log has git's answer")
		}
		rev, _ := exec.CommandContext(ctx, gitPath, "-C", filepath.Join(work, "repo"), "rev-parse", "--short", "HEAD").Output()
		commit := strings.TrimSpace(string(rev))
		// With core.symlinks=false git writes a link as a small text file holding its target.
		// Such a file is not content: leave links out of the release altogether.
		if ls, err := exec.CommandContext(ctx, gitPath, "-C", filepath.Join(work, "repo"), "ls-files", "-s", "-z").Output(); err == nil {
			for _, entry := range strings.Split(string(ls), "\x00") {
				meta, name, ok := strings.Cut(entry, "\t")
				if ok && strings.HasPrefix(meta, "120000 ") && filepath.IsLocal(name) {
					os.Remove(filepath.Join(work, "repo", filepath.FromSlash(name)))
				}
			}
		}
		src := filepath.Join(work, "repo", filepath.FromSlash(dep.Subdir))
		if fi, err := os.Stat(src); err != nil || !fi.IsDir() {
			return fmt.Errorf("the folder %q does not exist in the repository", dep.Subdir)
		}
		j.progress(60, "Creating the release")
		n, replaced, err := m.newRelease(ctx, siteID, author, "Commit "+commit, "git", func(dst string) error { return copyTree(src, dst) })
		if err != nil {
			return err
		}
		if replaced {
			j.logf("Version 1 created from commit %s, in place of the starter page", commit)
		} else {
			j.logf("Version %d created from commit %s", n, commit)
		}
		if dep.AutoActivate || replaced {
			j.progress(90, "Making the release live")
			if err := m.activateRelease(ctx, siteID, n); err != nil {
				return fmt.Errorf("version %d was created but could not be made live: %v", n, err)
			}
			j.logf("Version %d is live", n)
		}
		m.notify(ctx, "info", "deploy", fmt.Sprintf("%s deployed (version %d)", s.Name, n), "Commit "+commit, "")
		return nil
	})
	if err != nil {
		return nil, &apiError{Status: 500, Code: "internal", Message: "The deployment could not be started."}
	}
	return job, nil
}

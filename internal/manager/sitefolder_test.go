package manager

import (
	"bytes"
	"context"
	"mime/multipart"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFolderName(t *testing.T) {
	for in, want := range map[string]string{
		"My Blog":               "my-blog",
		"  Shop -- 2026!  ":     "shop-2026",
		"../../etc/passwd":      "etc-passwd",
		"مدونتي":                "",
		"CON":                   "con",
		strings.Repeat("a", 90): strings.Repeat("a", 48),
	} {
		if got := folderName(in); got != want {
			t.Errorf("folderName(%q) = %q, want %q", in, got, want)
		}
	}
}

// A website's folder is named after the website, a reverse proxy has none, and a folder chosen
// in the browser arrives with its structure.
func TestSiteFolders(t *testing.T) {
	r := newRig(t)
	r.login()
	sites := r.opt.SitesDir
	exists := func(parts ...string) bool {
		_, err := os.Stat(filepath.Join(append([]string{sites}, parts...)...))
		return err == nil
	}

	blog := r.create("sites", staticSite("My Blog", "blog.test"))
	if !exists("my-blog", "current", "index.html") {
		t.Fatalf("no folder named after the website; the sites folder holds %v", dirNames(sites))
	}
	if exists(blog) {
		t.Errorf("a folder named by the id was made as well")
	}
	// The same folder name again gets a number; a name without usable letters falls back to the id.
	r.create("sites", staticSite("My  blog!", "blog2.test"))
	if !exists("my-blog-2", "current") {
		t.Errorf("the second website did not get my-blog-2: %v", dirNames(sites))
	}
	arabic := r.create("sites", staticSite("مدونتي", "ar.test"))
	if !exists(arabic, "current") {
		t.Errorf("a name without Latin letters should use the id: %v", dirNames(sites))
	}

	// Published, the engine serves from the named folder.
	r.publish()
	if resp, body := r.edge("GET", "http://blog.test/"); resp.StatusCode != 200 || !strings.Contains(body, "My Blog") {
		t.Fatalf("the website from its named folder: %d", resp.StatusCode)
	}

	// A pure reverse proxy gets no folder.
	pool := r.create("pools", poolFor("app", "http://127.0.0.1:9"))
	before := len(dirNames(sites))
	r.create("sites", proxySite("Console", "console.test", pool))
	if n := len(dirNames(sites)); n != before {
		t.Errorf("a reverse proxy got a folder: %v", dirNames(sites))
	}

	// Uploading a folder keeps its structure; a path that tries to leave is refused or kept inside.
	var mp bytes.Buffer
	mw := multipart.NewWriter(&mp)
	for name, text := range map[string]string{"site/index.html": "<h1>home</h1>", "site/css/app.css": "body{}", "site/img/a/b.txt": "deep"} {
		fw, _ := mw.CreateFormFile("file", name)
		fw.Write([]byte(text))
	}
	mw.Close()
	if code, raw, _ := r.do("POST", "/sites/"+blog+"/files/upload?path=.", &mp, "Content-Type", mw.FormDataContentType()); code != 200 {
		t.Fatalf("folder upload: %d %s", code, raw)
	}
	for _, p := range []string{"site/index.html", "site/css/app.css", "site/img/a/b.txt"} {
		if !exists("my-blog", "current", filepath.FromSlash(p)) {
			t.Errorf("%s is missing after the folder upload", p)
		}
	}
	if resp, body := r.edge("GET", "http://blog.test/site/css/app.css"); resp.StatusCode != 200 || body != "body{}" {
		t.Errorf("an uploaded file in a folder is not served: %d", resp.StatusCode)
	}
	mp.Reset()
	mw = multipart.NewWriter(&mp)
	fw, _ := mw.CreateFormFile("file", "../../../escape.txt")
	fw.Write([]byte("x"))
	mw.Close()
	r.do("POST", "/sites/"+blog+"/files/upload?path=.", &mp, "Content-Type", mw.FormDataContentType())
	if exists("escape.txt") || exists("..", "escape.txt") || exists("my-blog", "escape.txt") {
		t.Errorf("an upload left the release folder")
	}

	// The files list names the folder.
	var list struct{ Folder string }
	r.call("GET", "/sites/"+blog+"/files", nil, &list)
	if list.Folder != "my-blog" {
		t.Errorf("the files list names folder %q", list.Folder)
	}

	// Renaming the website does not move its files.
	var site struct {
		Version int
		Data    map[string]any
	}
	r.call("GET", "/sites/"+blog, nil, &site)
	site.Data["name"] = "Journal"
	r.call("PUT", "/sites/"+blog, map[string]any{"version": site.Version, "data": site.Data}, nil)
	if !exists("my-blog", "current", "site", "index.html") || exists("journal") {
		t.Errorf("renaming moved the files: %v", dirNames(sites))
	}

	// Deleting with its files removes the folder once that is published, and frees the name.
	if code, raw, _ := r.do("DELETE", "/sites/"+blog+"?deleteFiles=1", nil); code/100 != 2 {
		t.Fatalf("delete: %d %s", code, raw)
	}
	r.publish()
	if exists("my-blog") {
		t.Errorf("the folder is still there after deleting the website with its files")
	}
	if !exists("my-blog-2") {
		t.Errorf("deleting one website removed another's folder")
	}
	r.create("sites", staticSite("My Blog", "blog3.test"))
	if !exists("my-blog", "current") {
		t.Errorf("the freed folder name was not used again: %v", dirNames(sites))
	}
}

// A website made by an older Wabby keeps the folder named by its id.
func TestOldSiteFolderStays(t *testing.T) {
	r := newRig(t)
	r.login()
	id := r.create("sites", staticSite("Old", "old.test"))
	sites := r.opt.SitesDir
	// Put it back the way an older version left it.
	if err := os.Rename(filepath.Join(sites, "old"), filepath.Join(sites, id)); err != nil {
		t.Fatal(err)
	}
	r.m.db.Exec("DELETE FROM site_folders WHERE site_id = ?", id)
	if got := r.m.siteDir(id); got != filepath.Join(sites, id) {
		t.Fatalf("siteDir = %s", got)
	}
	r.publish()
	if resp, _ := r.edge("GET", "http://old.test/"); resp.StatusCode != 200 {
		t.Errorf("the old website is not served from its id folder: %d", resp.StatusCode)
	}
	var list struct{ Folder string }
	r.call("GET", "/sites/"+id+"/files", nil, &list)
	if list.Folder != id {
		t.Errorf("folder %q, want the id", list.Folder)
	}
	if _, err := os.Stat(filepath.Join(sites, "old")); err == nil {
		t.Errorf("a second folder was made for the old website")
	}
}

func dirNames(dir string) []string {
	var out []string
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

// A published website deleted with its files keeps its folder until the deletion is published,
// since the running configuration still serves it. Kept files stay after publishing.
func TestDeletedSiteFolderGoesOnPublish(t *testing.T) {
	r := newRig(t)
	r.login()
	exists := func(name string) bool {
		_, err := os.Stat(filepath.Join(r.opt.SitesDir, name))
		return err == nil
	}
	gone := r.create("sites", staticSite("Gone", "gone.test"))
	kept := r.create("sites", staticSite("Kept", "kept.test"))
	r.publish()
	if !exists("gone") || !exists("kept") {
		t.Fatalf("folders missing after publishing")
	}

	r.call("DELETE", "/sites/"+gone+"?deleteFiles=1", nil, nil)
	r.call("DELETE", "/sites/"+kept, nil, nil)
	if !exists("gone") {
		t.Errorf("the folder went before the deletion was published, while the website still runs")
	}
	// Housekeeping before publishing leaves it too.
	r.m.removeDeletedSiteFolders(context.Background())
	if !exists("gone") {
		t.Errorf("housekeeping removed the folder of a website that still runs")
	}

	r.publish()
	if exists("gone") {
		t.Errorf("the folder is still there after publishing the deletion")
	}
	if !exists("kept") {
		t.Errorf("files the person chose to keep were removed")
	}
	var n int
	r.m.db.QueryRow("SELECT COUNT(*) FROM releases WHERE site_id = ?", gone).Scan(&n)
	if n != 0 {
		t.Errorf("%d versions of the deleted website are still listed", n)
	}

	// Deleted with files, then the draft discarded: the website is back, and so are its files.
	back := r.create("sites", staticSite("Back", "back.test"))
	r.publish()
	r.call("DELETE", "/sites/"+back+"?deleteFiles=1", nil, nil)
	r.call("POST", "/config/discard", nil, nil)
	r.publish()
	r.m.removeDeletedSiteFolders(context.Background())
	if !exists("back") {
		t.Errorf("a discarded deletion still removed the folder")
	}
}

// An edited starter page is the owner's content: the first upload then becomes version 2 and
// waits, as every later one does.
func TestEditedStarterPageStays(t *testing.T) {
	r := newRig(t)
	r.login()
	id := r.create("sites", staticSite("Mine", "mine.test"))
	r.publish()
	base := "/sites/" + id
	if code, raw, _ := r.do("PUT", base+"/files/content?path=index.html", []byte("<h1>my own page</h1>")); code != 204 {
		t.Fatalf("edit: %d %s", code, raw)
	}
	var rel struct {
		Number          int
		Active          bool
		ReplacedStarter bool
	}
	r.call("POST", base+"/releases", zipOf(map[string]string{"index.html": "<h1>new</h1>"}), &rel)
	if rel.Number != 2 || rel.Active || rel.ReplacedStarter {
		t.Errorf("upload after an edit: %+v", rel)
	}
	if _, body := r.edge("GET", "http://mine.test/"); body != "<h1>my own page</h1>" {
		t.Errorf("the edited page was replaced: %q", body)
	}
}

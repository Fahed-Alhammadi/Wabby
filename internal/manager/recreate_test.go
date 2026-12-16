package manager

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A website deleted with its files and created again under the same name gets the same folder
// name, whether or not the deletion was published first. A folder that already holds files is
// never moved.
func TestRecreateSiteSameName(t *testing.T) {
	folders := func(r *rig) []string {
		e, _ := os.ReadDir(r.opt.SitesDir)
		var n []string
		for _, x := range e {
			n = append(n, x.Name())
		}
		return n
	}
	for _, publishBetween := range []bool{true, false} {
		name := map[bool]string{true: "deletion published first", false: "created again before publishing"}[publishBetween]
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.login()
			id := r.create("sites", staticSite("uaealhamadi.com", "uaealhamadi.com"))
			r.publish()
			r.call("DELETE", "/sites/"+id+"?deleteFiles=1", nil, nil)
			if publishBetween {
				r.publish()
			}
			id2 := r.create("sites", staticSite("uaealhamadi.com", "uaealhamadi.com"))
			r.publish()
			if got := filepath.Base(r.m.siteDir(id2)); got != "uaealhamadi.com" {
				t.Errorf("folder of the new website: %s (all: %v)", got, folders(r))
			}
			if f := folders(r); len(f) != 1 {
				t.Errorf("folders left: %v", f)
			}
			// The engine serves the renamed folder.
			if resp, body := r.edge("GET", "http://uaealhamadi.com/"); resp.StatusCode != 200 || !strings.Contains(body, "uaealhamadi.com") {
				t.Errorf("the new website after the rename: %d %q", resp.StatusCode, body)
			}
			// And its files work in the console.
			if code, raw, _ := r.do("PUT", "/sites/"+id2+"/files/content?path=hello.txt", []byte("hi")); code != 204 {
				t.Errorf("writing a file: %d %s", code, raw)
			}
			if _, err := os.Stat(filepath.Join(r.opt.SitesDir, "uaealhamadi.com", "current", "hello.txt")); err != nil {
				t.Errorf("the file is not in the folder: %v", err)
			}
		})
	}

	t.Run("files uploaded before publishing stay put", func(t *testing.T) {
		r := newRig(t)
		r.login()
		id := r.create("sites", staticSite("Shop", "shop.test"))
		r.publish()
		r.call("DELETE", "/sites/"+id+"?deleteFiles=1", nil, nil)
		id2 := r.create("sites", staticSite("Shop", "shop.test"))
		if filepath.Base(r.m.siteDir(id2)) != "Shop-2" {
			t.Fatalf("expected Shop-2 while the old website still runs, got %s", filepath.Base(r.m.siteDir(id2)))
		}
		r.call("POST", "/sites/"+id2+"/releases", zipOf(map[string]string{"index.html": "<h1>mine</h1>"}), nil)
		r.publish()
		if got := filepath.Base(r.m.siteDir(id2)); got != "Shop-2" {
			t.Errorf("a folder with files was moved to %s", got)
		}
		if _, body := r.edge("GET", "http://shop.test/"); body != "<h1>mine</h1>" {
			t.Errorf("the new website: %q", body)
		}
	})
}

// Folders that belong to no website are listed and can be deleted; the folders of websites, and
// one still waiting for a deletion to be published, are never offered.
func TestLeftoverFolders(t *testing.T) {
	r := newRig(t)
	r.login()
	live := r.create("sites", staticSite("Live", "live.test"))
	leaving := r.create("sites", staticSite("Leaving", "leaving.test"))
	r.publish()
	r.call("DELETE", "/sites/"+leaving+"?deleteFiles=1", nil, nil) // not published yet
	os.MkdirAll(filepath.Join(r.opt.SitesDir, "uaealhamadi.com", "releases", "1"), 0o755)
	os.WriteFile(filepath.Join(r.opt.SitesDir, "uaealhamadi.com", "releases", "1", "index.html"), []byte("old"), 0o644)
	os.MkdirAll(filepath.Join(r.opt.SitesDir, ".hidden"), 0o755)

	var list []struct {
		Name  string
		Files int
	}
	r.call("GET", "/site-folders/leftover", nil, &list)
	if len(list) != 1 || list[0].Name != "uaealhamadi.com" || list[0].Files != 1 {
		t.Fatalf("leftover folders: %+v", list)
	}
	for _, name := range []string{"Live", "Leaving", ".hidden", "..", "../x"} {
		if code, _, _ := r.do("DELETE", "/site-folders/leftover/"+url.PathEscape(name), nil); code/100 == 2 {
			t.Errorf("deleting %q was accepted (%d)", name, code)
		}
	}
	r.call("DELETE", "/site-folders/leftover/uaealhamadi.com", nil, nil)
	if _, err := os.Stat(filepath.Join(r.opt.SitesDir, "uaealhamadi.com")); err == nil {
		t.Errorf("the leftover folder is still there")
	}
	if _, err := os.Stat(r.m.siteDir(live)); err != nil {
		t.Errorf("a live website's folder went: %v", err)
	}
	// With the name free, a new website gets it.
	id := r.create("sites", staticSite("uaealhamadi.com", "uaealhamadi.com"))
	if got := filepath.Base(r.m.siteDir(id)); got != "uaealhamadi.com" {
		t.Errorf("new website folder: %s", got)
	}
}

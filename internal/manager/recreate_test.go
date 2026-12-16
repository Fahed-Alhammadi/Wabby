package manager

import (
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
			if got := filepath.Base(r.m.siteDir(id2)); got != "uaealhamadi-com" {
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
			if _, err := os.Stat(filepath.Join(r.opt.SitesDir, "uaealhamadi-com", "current", "hello.txt")); err != nil {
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
		if filepath.Base(r.m.siteDir(id2)) != "shop-2" {
			t.Fatalf("expected shop-2 while the old website still runs, got %s", filepath.Base(r.m.siteDir(id2)))
		}
		r.call("POST", "/sites/"+id2+"/releases", zipOf(map[string]string{"index.html": "<h1>mine</h1>"}), nil)
		r.publish()
		if got := filepath.Base(r.m.siteDir(id2)); got != "shop-2" {
			t.Errorf("a folder with files was moved to %s", got)
		}
		if _, body := r.edge("GET", "http://shop.test/"); body != "<h1>mine</h1>" {
			t.Errorf("the new website: %q", body)
		}
	})
}

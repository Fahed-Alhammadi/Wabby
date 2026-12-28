package door

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// AccessName is the file in the console's data folder that says whether the console may be
// opened at the IP address. The console writes it and the rescue reads it; the engine has a copy
// of what follows from it. It belongs to this machine: it is in no backup, so an old backup
// cannot decide whether this machine can be reached.
const AccessName = "access.json"

// The modes in that file.
const (
	ModeOff    = "off"    // never opened by Wabby itself; every install made before 1.6
	ModeSetup  = "setup"  // open until an administrator has signed in at the console's own name
	ModeClosed = "closed" // closed, because the console was reached at its own name
)

// Access is the content of the file. The zero value opens nothing.
type Access struct {
	Mode     string        `json:"mode"`
	Names    []ProvenName  `json:"names,omitempty"`    // where an administrator reached the console over HTTPS, the last one first
	KeepOpen bool          `json:"keepOpen,omitempty"` // the administrator wants the IP address open, in every mode
	Networks []string      `json:"networks,omitempty"` // who may open the console; empty: everyone
	Proxies  []ProxyRanges `json:"proxies,omitempty"`  // who may say where a visitor is, while there are networks
}

// ProvenName is a name of the console and who issued its certificate then. The issuer is empty when
// a proxy in front of Wabby had the certificate.
type ProvenName struct {
	Host   string `json:"host"`
	Issuer string `json:"issuer,omitempty"`
}

// ProxyRanges are proxies that give the address of a visitor in the same header. An empty header
// means X-Forwarded-For.
type ProxyRanges struct {
	Header string   `json:"header,omitempty"`
	Ranges []string `json:"ranges"`
}

// Host is the name the console was reached at last, or nothing.
func (a Access) Host() string {
	if len(a.Names) == 0 {
		return ""
	}
	return a.Names[0].Host
}

// ReadAccess reads the file. With an error the caller must treat the IP address as closed.
func ReadAccess(path string) (Access, error) {
	b, err := readFile(path)
	if err != nil {
		return Access{}, err
	}
	var a Access
	if err := json.Unmarshal(b, &a); err != nil {
		return Access{}, err
	}
	switch a.Mode {
	case ModeOff, ModeSetup, ModeClosed:
		return a, nil
	}
	return Access{}, fmt.Errorf("unknown mode %q", a.Mode)
}

// WriteAccess replaces the file.
func WriteAccess(path string, a Access) error { return writeFile(path, a) }

// writeFile replaces a file by v as JSON. A crash leaves the old or the new content, never a mix.
func writeFile(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".tmp-*") // 0600
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(b)
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		return err
	}
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		d.Close()
	}
	return nil
}

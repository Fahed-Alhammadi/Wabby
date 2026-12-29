// wabby-cli manages a Wabby installation from a terminal or a script. It talks to the console's
// API with an API token; "backup verify" works on a file alone, without a server.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/fahed-alhammadi/wabby/internal/manager"
	"github.com/fahed-alhammadi/wabby/internal/version"
)

const usage = `wabby-cli - manage Wabby from the command line

Usage:
  wabby-cli status                     engine and configuration state
  wabby-cli validate                   check the draft without publishing
  wabby-cli publish [comment]          publish the draft
  wabby-cli revisions                  list published revisions
  wabby-cli rollback <number>          return to an earlier revision
  wabby-cli config export [file]       write the configuration (without secrets) as JSON
  wabby-cli config apply <file> [--publish]
                                       replace the draft with an exported configuration
  wabby-cli cert status                certificates and their expiry
  wabby-cli backup verify <file>       read a backup file completely (asks for the passphrase)
  wabby-cli version

Connection (not needed for "backup verify" and "version"):
  WABBY_URL     address of the console, for example https://wabby.example.com
  WABBY_TOKEN   an API token created under Settings, API tokens

"backup verify" reads the passphrase from WABBY_BACKUP_PASSPHRASE or from standard input.
`

type client struct {
	base, token string
	http        *http.Client
}

type apiErr struct {
	Error struct {
		Message string `json:"message"`
		Fields  []struct {
			Field   string `json:"field"`
			Message string `json:"message"`
		} `json:"fields"`
	} `json:"error"`
}

func newClient() (*client, error) {
	base, token := strings.TrimRight(os.Getenv("WABBY_URL"), "/"), os.Getenv("WABBY_TOKEN")
	if base == "" || token == "" {
		return nil, errors.New("set WABBY_URL and WABBY_TOKEN first (see wabby-cli help)")
	}
	if !strings.HasPrefix(base, "http://") && !strings.HasPrefix(base, "https://") {
		return nil, errors.New("WABBY_URL must start with http:// or https://")
	}
	return &client{base: base, token: token, http: &http.Client{Timeout: 60 * time.Second}}, nil
}

func (c *client) call(method, path string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, c.base+"/api/v1"+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("the console at %s cannot be reached: %v", c.base, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		var e apiErr
		if json.Unmarshal(raw, &e) == nil && e.Error.Message != "" {
			msg := e.Error.Message
			for _, f := range e.Error.Fields {
				msg += "\n  " + f.Field + ": " + f.Message
			}
			return errors.New(msg)
		}
		return fmt.Errorf("the console answered %s", resp.Status)
	}
	if out == nil || len(raw) == 0 {
		return nil
	}
	if p, ok := out.(*[]byte); ok {
		*p = raw
		return nil
	}
	return json.Unmarshal(raw, out)
}

func table() *tabwriter.Writer { return tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0) }

func short(t string) string {
	if ts, err := time.Parse(time.RFC3339Nano, t); err == nil {
		return ts.Local().Format("2006-01-02 15:04")
	}
	return t
}

func run(args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Print(usage)
		return nil
	}
	sub := ""
	if len(args) > 1 {
		sub = args[1]
	}
	switch {
	case args[0] == "version":
		fmt.Printf("wabby-cli %s (%s)\n", version.Version, version.Build)
		return nil
	case args[0] == "backup" && sub == "verify":
		if len(args) < 3 {
			return errors.New("usage: wabby-cli backup verify <file>")
		}
		pass := os.Getenv("WABBY_BACKUP_PASSPHRASE")
		if pass == "" {
			fmt.Fprint(os.Stderr, "Passphrase: ")
			line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
			pass = strings.TrimRight(line, "\r\n")
		}
		info, err := manager.VerifyBackupFile(args[2], pass)
		if err != nil {
			return err
		}
		what := "configuration"
		if info.Sites {
			what = "configuration and site files"
		}
		fmt.Printf("The backup is complete and readable.\n  Created:  %s\n  Version:  %s\n  Contains: %s\n", short(info.CreatedAt), info.Version, what)
		return nil
	}

	c, err := newClient()
	if err != nil {
		return err
	}
	switch {
	case args[0] == "status":
		var st struct {
			EngineOnline   bool   `json:"engineOnline"`
			Pending        bool   `json:"pending"`
			Changes        int    `json:"changes"`
			EngineRevision string `json:"engineRevision"`
			InSync         bool   `json:"inSync"`
			Active         *struct {
				Name, Comment, Author, CreatedAt string
			} `json:"active"`
		}
		if err := c.call("GET", "/config/status", nil, &st); err != nil {
			return err
		}
		w := table()
		if st.EngineOnline {
			fmt.Fprintf(w, "Engine\tonline, running %s\n", st.EngineRevision)
		} else {
			fmt.Fprintf(w, "Engine\tOFFLINE (the console cannot reach it)\n")
		}
		if st.Active != nil {
			fmt.Fprintf(w, "Published\t%s by %s on %s\n", st.Active.Name, st.Active.Author, short(st.Active.CreatedAt))
		}
		if st.Pending {
			fmt.Fprintf(w, "Draft\t%d unpublished change(s)\n", st.Changes)
		} else {
			fmt.Fprintf(w, "Draft\tno unpublished changes\n")
		}
		w.Flush()
		if !st.EngineOnline {
			return errors.New("the engine is offline")
		}
		return nil
	case args[0] == "validate":
		if err := c.call("POST", "/config/validate", nil, nil); err != nil {
			return err
		}
		fmt.Println("The draft is valid.")
		return nil
	case args[0] == "publish":
		var rev struct{ Name string }
		if err := c.call("POST", "/config/publish", map[string]string{"comment": strings.Join(args[1:], " ")}, &rev); err != nil {
			return err
		}
		fmt.Printf("Published as %s.\n", rev.Name)
		return nil
	case args[0] == "revisions":
		var revs []struct {
			ID                                       int64
			Name, Comment, Author, CreatedAt, Status string
			Active                                   bool
		}
		if err := c.call("GET", "/config/revisions", nil, &revs); err != nil {
			return err
		}
		w := table()
		fmt.Fprintln(w, "NUMBER\tPUBLISHED\tBY\tSTATE\tCOMMENT")
		for _, r := range revs {
			state := r.Status
			if r.Active {
				state = "active"
			}
			fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%s\n", r.ID, short(r.CreatedAt), r.Author, state, r.Comment)
		}
		return w.Flush()
	case args[0] == "rollback":
		if sub == "" {
			return errors.New("usage: wabby-cli rollback <number>   (see wabby-cli revisions)")
		}
		var rev struct{ Name string }
		if err := c.call("POST", "/config/revisions/"+strings.TrimPrefix(sub, "r")+"/rollback", nil, &rev); err != nil {
			return err
		}
		fmt.Printf("Rolled back. The engine now runs %s.\n", rev.Name)
		return nil
	case args[0] == "config" && sub == "export":
		var raw []byte
		if err := c.call("GET", "/config/export", nil, &raw); err != nil {
			return err
		}
		if len(args) > 2 {
			if err := os.WriteFile(args[2], raw, 0o600); err != nil {
				return err
			}
			fmt.Printf("Configuration written to %s (secrets are not included).\n", args[2])
			return nil
		}
		_, err := os.Stdout.Write(raw)
		return err
	case args[0] == "config" && sub == "apply":
		if len(args) < 3 {
			return errors.New("usage: wabby-cli config apply <file> [--publish]")
		}
		raw, err := os.ReadFile(args[2])
		if err != nil {
			return err
		}
		var doc json.RawMessage
		if err := json.Unmarshal(raw, &doc); err != nil {
			return fmt.Errorf("%s is not valid JSON: %v", args[2], err)
		}
		var res struct{ Objects int }
		if err := c.call("POST", "/config/import", doc, &res); err != nil {
			return err
		}
		fmt.Printf("The draft now holds %d objects from %s.\n", res.Objects, args[2])
		if len(args) > 3 && args[3] == "--publish" {
			var rev struct{ Name string }
			if err := c.call("POST", "/config/publish", map[string]string{"comment": "Applied from " + args[2]}, &rev); err != nil {
				return err
			}
			fmt.Printf("Published as %s.\n", rev.Name)
		} else {
			fmt.Println("Nothing is live yet. Review it in the console, or run: wabby-cli publish")
		}
		return nil
	case args[0] == "cert" && sub == "status":
		var certs []struct {
			Name, Source, Status, NotAfter, LastError string
			Domains                                   []string
			DaysLeft                                  *int
		}
		if err := c.call("GET", "/certificates", nil, &certs); err != nil {
			return err
		}
		w := table()
		fmt.Fprintln(w, "DOMAINS\tSOURCE\tSTATE\tEXPIRES\tDAYS LEFT")
		bad := 0
		for _, ct := range certs {
			days := "-"
			if ct.DaysLeft != nil {
				days = fmt.Sprint(*ct.DaysLeft)
			}
			state := ct.Status
			if ct.Status != "valid" {
				bad++
				if ct.LastError != "" {
					state += " (" + ct.LastError + ")"
				}
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", strings.Join(ct.Domains, ", "), ct.Source, state, short(ct.NotAfter), days)
		}
		w.Flush()
		if bad > 0 {
			return fmt.Errorf("%d certificate(s) need attention", bad)
		}
		return nil
	}
	return fmt.Errorf("unknown command %q (see wabby-cli help)", strings.Join(args, " "))
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "wabby-cli: "+err.Error())
		os.Exit(1)
	}
}

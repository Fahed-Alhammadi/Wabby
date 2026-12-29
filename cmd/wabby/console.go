package main

import (
	"cmp"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/fahed-alhammadi/wabby/internal/door"
)

// consoleCommand is `wabby console open` and `wabby console close`, the way back for an owner who
// cannot reach the console any more. It only writes or removes one small file, which the engine,
// the console and the rescue read by themselves, so it works while any of them is down. It must
// never open the database or apply a waiting restore. It returns the exit code.
func consoleCommand(args []string, out, errOut io.Writer) int {
	// The same folder as in the engine and the console.
	path := filepath.Join(filepath.Dir(cmp.Or(os.Getenv("WABBY_CONTROL_SOCKET"), "/run/wabby/control.sock")), door.WindowName)
	do := ""
	if len(args) == 1 {
		do = args[0]
	}
	switch do {
	case "open":
		w, err := door.OpenWindow(path)
		if err != nil {
			fmt.Fprintf(errOut, "The console could not be opened: %v\nRun this command on the server, inside Wabby's container: %s\n", err, door.OpenCommand)
			return 1
		}
		address := "http://SERVER-IP"
		if p := os.Getenv("WABBY_PUBLIC_HTTP_PORT"); p != "" && p != "80" {
			address += ":" + p
		}
		fmt.Fprintf(out, `The Wabby console is open at the IP address of this server for %d minutes, until %s.

1. Open this address in the browser. Put the IP address of the server in place of SERVER-IP:

     %s

   Use the IP address, not a name, and type http:// in front of it. If you gave port 80 another
   number on the server, add it, for example http://SERVER-IP:8080. If the page does not come up,
   wait a minute and try again.

2. Sign in with your username and password. Passkeys do not work at an IP
   address, and single sign-on usually does not either. If you have no password or forgot it, set
   a new one. This also removes the passkeys and two-factor codes of the account:

     docker exec -it wabby wabby-console reset-password USERNAME

While it is open, IP rules and bans do not apply to the console at this address. Sign-ins that were
locked after wrong passwords work again. The page is not encrypted, so use a network you trust.

To close it earlier: docker exec wabby wabby console close
`, int(door.MaxWindow.Minutes()), w.Until.Local().Format("15:04 MST"), address)
		return 0
	case "close":
		if err := door.CloseWindow(path); err != nil {
			fmt.Fprintf(errOut, "The console could not be closed: %v\n", err)
			return 1
		}
		fmt.Fprint(out, `The command "wabby console open" no longer keeps the console open at the IP address.
Where the IP address leads to the console anyway, as on a new installation, it still does.
`)
		return 0
	}
	fmt.Fprint(errOut, `Use one of these on the server:
  docker exec wabby wabby console open    open the console at the server's IP address for 30 minutes
  docker exec wabby wabby console close   end that now
`)
	return 64
}

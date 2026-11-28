// Command rak-engine runs an app from its app.yaml.
//
//	rak-engine serve  [-app backend/app.yaml]   the app's server (PORT, DATABASE_URL, ADMIN_STAFF, RAK Kit's settings)
//	rak-engine check  [-app backend/app.yaml]   what is wrong with the file, one problem a line, exit 1 if any
//	rak-engine client [-app …] [-o src/rak/api.js]  the typed client for the app's frontend
//
// Owner: the api agent (serve), the spec agent (check), the client agent (client).
package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "rak-engine: not built yet")
	os.Exit(2)
}

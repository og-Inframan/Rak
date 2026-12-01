// Command rak-engine runs an app from its app.yaml.
//
//	rak-engine serve  [app.yaml]              the app's server
//	rak-engine check  [app.yaml]              what is wrong with the file, one problem a line; exit 1 if any
//	rak-engine client [app.yaml] [-o file]    the typed TypeScript client for the app's frontend
//	rak-engine tools                          check, client and the format over HTTP, on PORT (tools.go)
//	rak-engine format                         the app.yaml format, FORMAT.md
//
// The file is the argument, else -app, else ENGINE_APP, else
// backend/app.yaml.
//
// serve reads the environment a RAK app's Go server was given, under the
// same names (serve.go's readSettings): DATABASE_URL (Postgres; without it
// the data is kept in memory, for a laptop), PORT (8080), ADMIN_STAFF,
// ADMIN_PIN (or the variable the app's auth.admin_pin names), RAK Kit's
// RAK_KIT_URL, RAK_KIT_KEY and APP_PUBLIC_URL; and its own: ENGINE_APP,
// ENGINE_FRONTEND_DIR, ENGINE_IMPORT_SQL, ENGINE_DB_MAX_CONNS, RAK_ORIGIN,
// ENGINE_HOST (the address to listen on: every one where unset), and for
// tests and a run's own machine alone ENGINE_TEST_AUTH=1,
// ENGINE_TEST_TIMERS=1 and ENGINE_LOCAL_SIGNIN=1 (the named test people's
// sign-in, api's local.go), both served on loopback alone. It
// listens first and answers 503 "starting" until the database is ready.
//
// Owner: the api agent.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	engine "github.com/og-inframan/rak/engine"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

const usage = `rak-engine runs an app from its app.yaml.

  rak-engine serve  [app.yaml]             the app's server
  rak-engine check  [app.yaml]             what is wrong with the file, one problem a line
  rak-engine client [app.yaml] [-o file]   the typed client for the app's frontend
  rak-engine tools                         check, client and the format over HTTP, on PORT
  rak-engine format                        the app.yaml format (FORMAT.md)

The file is the argument, else -app, else ENGINE_APP, else backend/app.yaml.
`

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	switch args[0] {
	case "serve":
		return serve(args[1:], stderr)
	case "check":
		return check(args[1:], stdout, stderr)
	case "client":
		return clientCmd(args[1:], stdout, stderr)
	case "tools":
		return tools(args[1:], stderr)
	case "format":
		if len(args) > 1 {
			fmt.Fprintf(stderr, "rak-engine format takes no arguments\n")
			return 2
		}
		fmt.Fprint(stdout, engine.Format)
		return 0
	case "help", "-h", "-help", "--help":
		fmt.Fprint(stdout, usage)
		return 0
	}
	fmt.Fprintf(stderr, "rak-engine: %q is not a command\n\n%s", args[0], usage)
	return 2
}

// appFlags are the flags every command takes, and its app.yaml.
type appFlags struct {
	fs  *flag.FlagSet
	app *string
}

func newFlags(name string, stderr io.Writer) appFlags {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	return appFlags{fs: fs, app: fs.String("app", "", "the app.yaml (else ENGINE_APP, else backend/app.yaml)")}
}

// parse reads args, the file the first argument left over where there is one.
func (f appFlags) parse(args []string) (string, error) {
	// Flags may come after the file: rak-engine client app.yaml -o x.ts.
	var files []string
	for len(args) > 0 {
		if err := f.fs.Parse(args); err != nil {
			return "", err
		}
		args = f.fs.Args()
		if len(args) > 0 {
			files = append(files, args[0])
			args = args[1:]
		}
	}
	if len(files) > 1 {
		return "", fmt.Errorf("one app.yaml, not %s", strings.Join(files, " "))
	}
	switch {
	case len(files) == 1:
		return files[0], nil
	case *f.app != "":
		return *f.app, nil
	case os.Getenv("ENGINE_APP") != "":
		return os.Getenv("ENGINE_APP"), nil
	}
	return "backend/app.yaml", nil
}

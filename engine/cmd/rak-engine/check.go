package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/og-inframan/rak/engine/core"
	"github.com/og-inframan/rak/engine/expr"
	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store"
	"github.com/og-inframan/rak/engine/store/mem"
)

// check prints what is wrong with an app.yaml, one problem a line ("path:
// sentence"), and answers 1 where anything is: the planner's check tool.
func check(args []string, stdout, stderr io.Writer) int {
	f := newFlags("check", stderr)
	path, err := f.parse(args)
	if err != nil {
		return 2
	}
	problems := checkFile(path)
	for _, p := range problems {
		fmt.Fprintln(stdout, p)
	}
	if len(problems) > 0 {
		return 1
	}
	fmt.Fprintf(stderr, "%s: no problems\n", path)
	return 0
}

// checkFile is everything wrong with the app.yaml at path, each a line,
// exactly what serve refuses (checkData's problems).
func checkFile(path string) []string {
	data, err := os.ReadFile(path)
	if err != nil {
		return []string{"The app.yaml cannot be read: " + strings.TrimRight(strings.TrimSpace(err.Error()), ".") + "."}
	}
	var out []string
	for _, p := range checkData(data) {
		out = append(out, p.String())
	}
	return out
}

// checkData is everything wrong with an app.yaml's bytes, each problem on
// one line, as `rak-engine check` prints them and the tools' /v1/check
// answers them: spec.Check's problems (the file's shape, then its
// structure, every expression checked where it stands by expr.Checker),
// then what the store's tables refuse (store.Tables: what Migrate refuses
// of every database, a column two names share), then the engine's own
// compile check (core.New), each at any place nothing before it named.
// Tables is the same plan both stores migrate by, so a file this passes
// is never refused by the engine's boot for its tables' shape; only what
// rows already there hold can refuse it then.
func checkData(data []byte) []spec.Problem {
	var env *expr.Env
	// A file that does not parse is spec.Check's to say.
	app, parseErr := spec.Parse(data)
	var out []spec.Problem
	seen := map[string]bool{}   // a problem's line
	places := map[string]bool{} // a problem's path, as core writes paths
	add := func(path, msg string) {
		p := spec.Problem{Path: path, Message: oneLine(msg)}
		line := p.String()
		if p.Message == "" || seen[line] {
			return
		}
		seen[line] = true
		places[normPath(path)] = true
		out = append(out, p)
	}
	if parseErr == nil {
		e, err := expr.New(app)
		if err != nil {
			add("", err.Error())
			return out
		}
		env = e
	}
	compile := func(where, src string) error {
		if env == nil {
			return nil
		}
		return env.Check(where, src)
	}
	for _, p := range spec.Check(data, compile) {
		add(p.Path, p.Message)
	}
	if app == nil {
		return out
	}
	// The tables the stores make of it: what the boot's migration refuses of
	// any database, empty or not (a flow's state in a column a field takes).
	if _, err := store.Tables(app); err != nil {
		var me *store.MigrateError
		if !errors.As(err, &me) {
			add("", strings.TrimPrefix(err.Error(), "store: "))
		} else {
			for _, p := range me.Problems {
				path, what, found := strings.Cut(p, ": ")
				if !found {
					path, what = "", p
				}
				if path != "" && places[normPath(path)] {
					continue
				}
				add(path, what) // as the boot's migration says it
			}
		}
	}
	// The engine's own checks: it lists each problem as "\n  path: what".
	if _, err := core.New(app, mem.New(), core.Options{}); err != nil {
		msg := err.Error()
		_, rest, ok := strings.Cut(msg, "not valid:\n  ")
		if !ok {
			add("", strings.TrimPrefix(msg, "core: "))
			return out
		}
		for _, p := range strings.Split(rest, "\n  ") {
			path, what, found := strings.Cut(p, ": ")
			if !found {
				path, what = "", p
			}
			if path != "" && places[normPath(path)] {
				continue
			}
			add(path, what)
		}
	}
	return out
}

// oneLine is s on one line.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// normPath is a path with its indexes written as core writes them
// ("rules.0" for "rules[0]").
func normPath(p string) string {
	p = strings.ReplaceAll(p, "[", ".")
	return strings.ReplaceAll(p, "]", "")
}

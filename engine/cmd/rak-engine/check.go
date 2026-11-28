package main

import (
	"fmt"
	"io"
	"strings"

	"github.com/og-inframan/rak/engine/core"
	"github.com/og-inframan/rak/engine/expr"
	"github.com/og-inframan/rak/engine/spec"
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
// exactly what serve refuses: spec.CheckFile's problems (the file's shape,
// then its structure, every expression checked where it stands by
// expr.Checker), then the engine's own compile check (core.New) at any
// place CheckFile named nothing.
func checkFile(path string) []string {
	var env *expr.Env
	// A file that does not parse or cannot be read is CheckFile's to say.
	app, loadErr := spec.Load(path)
	var out []string
	seen := map[string]bool{}   // a problem's line
	places := map[string]bool{} // a problem's path, as core writes paths
	add := func(path, msg string) {
		line := oneLine(msg)
		if path != "" {
			line = path + ": " + line
		}
		if line == "" || seen[line] {
			return
		}
		seen[line] = true
		places[normPath(path)] = true
		out = append(out, line)
	}
	if loadErr == nil {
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
	for _, p := range spec.CheckFile(path, compile) {
		add(p.Path, p.Message)
	}
	if app == nil {
		return out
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

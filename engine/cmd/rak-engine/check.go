package main

import (
	"errors"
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
	problems, err := checkFile(path)
	if err != nil {
		fmt.Fprintf(stderr, "rak-engine check: %v\n", err)
		return 2
	}
	for _, p := range problems {
		fmt.Fprintln(stdout, p)
	}
	if len(problems) > 0 {
		return 1
	}
	fmt.Fprintf(stderr, "%s: no problems\n", path)
	return 0
}

// checkFile is everything wrong with the app.yaml at path, each a line:
// its shape (Parse), its structure (Validate), every expression compiling,
// and whatever else the engine refuses to run. err is only a file that
// cannot be read.
func checkFile(path string) ([]string, error) {
	app, err := spec.Load(path)
	var pe *spec.ParseError
	switch {
	case errors.As(err, &pe):
		var out []string
		for _, p := range pe.Problems {
			out = append(out, p.String())
		}
		return out, nil
	case err != nil:
		return nil, err
	}
	return appProblems(app), nil
}

// appProblems is what is wrong with a parsed app, each once and each on
// one line: Validate's, then the engine's own (an expression it runs that
// Validate did not reach, a pattern) at a place Validate named nothing.
func appProblems(app *spec.App) []string {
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
	env, err := expr.New(app)
	if err != nil {
		add("", err.Error())
		return out
	}
	compile := func(where, src string) error {
		_, err := env.Compile(src)
		return err
	}
	for _, p := range spec.Validate(app, compile) {
		add(p.Path, p.Message)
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

package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/og-inframan/rak/engine/client"
	"github.com/og-inframan/rak/engine/spec"
)

// clientCmd prints the app's typed client (or writes it to -o).
func clientCmd(args []string, stdout, stderr io.Writer) int {
	f := newFlags("client", stderr)
	out := f.fs.String("o", "", "write the client to this file (else it is printed)")
	path, err := f.parse(args)
	if err != nil {
		return 2
	}
	app, err := spec.Load(path)
	if err != nil {
		fmt.Fprintf(stderr, "rak-engine client: %s: %v\n", path, err)
		return 1
	}
	src, err := client.Generate(app)
	if err != nil {
		fmt.Fprintf(stderr, "rak-engine client: %v\n", err)
		return 1
	}
	if *out == "" {
		_, _ = stdout.Write(src)
		return 0
	}
	if err := os.MkdirAll(filepath.Dir(*out), 0o755); err != nil {
		fmt.Fprintf(stderr, "rak-engine client: %v\n", err)
		return 1
	}
	if err := os.WriteFile(*out, src, 0o644); err != nil {
		fmt.Fprintf(stderr, "rak-engine client: %v\n", err)
		return 1
	}
	return 0
}

// Package template is the files RAK commits to a new project's repository:
// inframan.yaml declaring the builder agent alone, and a README. Their content
// is files/; __APP__ is the project's slug.
package template

import (
	"embed"
	"io/fs"
	"strings"
)

//go:embed files
var files embed.FS

// Render is the template's files for app, path → content, ".tmpl" taken off.
func Render(app string) (map[string][]byte, error) {
	out := map[string][]byte{}
	err := fs.WalkDir(files, "files", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := files.ReadFile(path)
		if err != nil {
			return err
		}
		name := strings.TrimSuffix(strings.TrimPrefix(path, "files/"), ".tmpl")
		out[name] = []byte(strings.ReplaceAll(string(raw), "__APP__", app))
		return nil
	})
	return out, err
}

// Package admin is the auto-admin every rak-engine app gets: a React app
// (this directory's src/) that reads /api/me and /api/_schema and draws the
// app's admin screens from the schema alone. Its build, dist/, is committed
// and embedded here, so building the engine needs no Node; the api serves it
// at /admin/ (index.html for any path under it that is not a file).
//
// After changing src/: npm ci && npm run build (engine/README.md, "Building it").
package admin

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// FS is the built admin, rooted at dist: index.html and assets/.
func FS() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err) // dist is embedded at build time; it is always there
	}
	return sub
}

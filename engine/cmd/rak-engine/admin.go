package main

import (
	"io/fs"

	"github.com/og-inframan/rak/engine/admin"
)

// adminFS is the auto-admin's build, served at /admin.
func adminFS() fs.FS { return admin.FS() }

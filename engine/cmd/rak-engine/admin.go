package main

import "io/fs"

// adminFS is the auto-admin's build, served at /admin: package admin's
// embedded build (github.com/og-inframan/rak/engine/admin, func FS()
// fs.FS) once it lands, merged here as `return admin.FS()`. Until then nil,
// which the api serves as a placeholder page.
func adminFS() fs.FS { return nil }

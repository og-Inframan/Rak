// The engine's dependencies, named here so the module keeps them while the
// packages that use them are being built. Delete a line once a package
// imports it for real.
package engine

import (
	_ "cel.dev/cel-go/cel"
	_ "github.com/gofiber/fiber/v3"
	_ "github.com/jackc/pgx/v5/pgxpool"
	_ "gopkg.in/yaml.v3"
)

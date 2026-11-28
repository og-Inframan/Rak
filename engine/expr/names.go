package expr

import (
	"cel.dev/cel-go/cel"
	"cel.dev/cel-go/common/types"

	"github.com/og-inframan/rak/engine/spec"
)

// provider is the type provider: CEL's registry, and each collection's row
// as an object type for the checker (CompileFor).
type provider struct {
	*types.Registry
	app *spec.App
}

func newProvider(reg *types.Registry, app *spec.App) *provider {
	return &provider{Registry: reg, app: app}
}

func (p *provider) overloads() []cel.EnvOption { return nil }

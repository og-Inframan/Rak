package template

import (
	"errors"

	"github.com/og-inframan/rak/api/internal/plans"
)

// A project's repository is written in its owner's plan's shape
// (docs/plans/plans-and-credits.md, Template): the light agents or the full
// ones, and an app that scales to zero or is always on. Track C of that plan
// writes these two; until then RenderShape is Render and ApplyShape refuses.

// FullShape is the shape every repository had before plans.
var FullShape = plans.Shape{Agents: plans.AgentsFull, Hosting: plans.HostingAlwaysOn}

// RenderShape is Render in a shape.
func RenderShape(app string, vars Vars, shape plans.Shape) (map[string][]byte, error) {
	return Render(app, vars)
}

// ErrShapeNotYet is ApplyShape before track C.
var ErrShapeNotYet = errors.New("template: shapes are not written yet")

// ApplyShape rewrites a project's inframan.yaml (the file as its repository
// holds it, builders' changes and all) to shape: the builders' models,
// efforts and budgets, and the scaling of the app's web services. Everything
// else is left as it is, comments included. changed is false when the file
// is in the shape already.
func ApplyShape(file []byte, app string, shape plans.Shape) (out []byte, changed bool, err error) {
	return file, false, ErrShapeNotYet
}

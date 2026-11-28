package spec

import "errors"

// ErrNotBuilt is what a part of the skeleton answers until its agent builds it.
var ErrNotBuilt = errors.New("spec: not built yet")

// Problem is one thing wrong with an app.yaml: where (a path such as
// "collections.orders.flows.status.transitions.cancel.by.customer.when")
// and what, in a sentence the planner can act on.
type Problem struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

// Load reads an app.yaml from a file. Owner: the spec agent.
func Load(path string) (*App, error) { return nil, ErrNotBuilt }

// Parse reads an app.yaml's bytes into the normalized model, refusing a key
// the format does not have (naming it) and a value of the wrong shape.
// Owner: the spec agent.
func Parse(data []byte) (*App, error) { return nil, ErrNotBuilt }

// Validate is everything wrong with an app beyond its shape: refs to
// collections, roles and fields that exist, flows whose states are reached,
// a checkout whose lines collection has its refs, every expression
// compiling (through the check it is given, so spec does not import expr),
// and the rest of the format's rules. None is a valid app.
// Owner: the spec agent.
func Validate(a *App, compile func(where, expr string) error) []Problem { return nil }

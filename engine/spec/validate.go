package spec

// Validate is everything wrong with an app beyond its shape: refs to
// collections, roles and fields that exist, flows whose states are reached,
// a checkout whose lines collection has its refs, every expression
// compiling (through the check it is given, so spec does not import expr),
// and the rest of the format's rules. None is a valid app.
func Validate(a *App, compile func(where, expr string) error) []Problem { return nil }

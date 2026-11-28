package expr

import (
	"github.com/og-inframan/rak/engine/filter"
	"github.com/og-inframan/rak/engine/spec"
)

func (e *Env) toFilter(coll *spec.Collection, src string, consts Scope) (*filter.Filter, error) {
	return nil, ErrNotBuilt
}

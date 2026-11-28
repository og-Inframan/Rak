// Package pg is the Postgres store: what an app runs on. Owner: the store
// agent. It must behave as store/mem does for everything the engine asks.
package pg

import (
	"context"
	"errors"

	"github.com/og-inframan/rak/engine/store"
)

// ErrNotBuilt is what the skeleton answers.
var ErrNotBuilt = errors.New("pg: not built yet")

// Open connects to url (DATABASE_URL) with a pool of at most maxConns.
func Open(ctx context.Context, url string, maxConns int) (store.DB, error) { return nil, ErrNotBuilt }

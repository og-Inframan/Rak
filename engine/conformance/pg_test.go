package conformance

import (
	"context"
	"testing"

	"github.com/og-inframan/rak/engine/store"
	"github.com/og-inframan/rak/engine/store/pg"
	"github.com/og-inframan/rak/engine/store/pg/pgtest"
)

// The Postgres backend: a fresh database on pgtest's throwaway server for
// each server the suite boots.
func init() {
	openPG = func(t *testing.T) store.DB {
		t.Helper()
		url := pgtest.URL(t)
		db, err := pg.Open(context.Background(), url, 32)
		if err != nil {
			if part, ok := notBuilt(err, "pg"); ok {
				skipBoot(t, part, "pg.Open: "+err.Error())
			}
			t.Fatalf("boot: pg.Open (owner: pg): %v", err)
		}
		return db
	}
}

package pg_test

import (
	"context"
	"testing"
	"time"

	"github.com/og-inframan/rak/engine/store"
	"github.com/og-inframan/rak/engine/store/pg"
	"github.com/og-inframan/rak/engine/store/pg/pgtest"
	"github.com/og-inframan/rak/engine/store/storetest"
)

func TestMain(m *testing.M) { pgtest.Main(m) }

// open is a store on a fresh database.
func open(t *testing.T) store.DB {
	t.Helper()
	url := pgtest.URL(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db, err := pg.Open(ctx, url, 4)
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func TestStore(t *testing.T) { storetest.Run(t, open) }

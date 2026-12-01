package core

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/og-inframan/rak/engine/kit"
	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store"
	"github.com/og-inframan/rak/engine/store/pg"
	"github.com/og-inframan/rak/engine/store/pg/pgtest"
)

// kitPeople is RAK Kit's users on Postgres, as the api gives an import them.
type kitPeople struct{ k *kit.Kit }

func (p kitPeople) ImportUser(ctx context.Context, name, email, phone string) (string, bool, error) {
	u, made, err := p.k.ImportUser(ctx, name, email, phone)
	return u.ID, made, err
}

// TestImportOnPostgres is the import on the store an app runs on: RAK Kit's
// users made in public.users, a profile naming one, a changed row's values
// kept as jsonb and put back by the undo, and a sequence moved on.
func TestImportOnPostgres(t *testing.T) {
	if !pgtest.Enabled() {
		t.Skip("Postgres tests run with ENGINE_TEST_PG=1")
	}
	ctx := context.Background()
	url := pgtest.URL(t)
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	k := kit.New(kit.NewPGStore(pool), kit.Config{})
	if err := k.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	db, err := pg.Open(ctx, url, 4)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	app, err := spec.Parse([]byte(importApp))
	if err != nil {
		t.Fatal(err)
	}
	e, err := New(app, db, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Boot(ctx); err != nil {
		t.Fatal(err)
	}
	people := kitPeople{k}
	res, err := e.ImportRows(ctx, customersBatch(), people)
	if err != nil || res.Made != 2 || res.UsersMade != 2 {
		t.Fatalf("customers: %+v %v", res, err)
	}
	// The same person a second time is the same user.
	u, made, err := k.ImportUser(ctx, "", "asha@example.in", "")
	if err != nil || made || u.Phone != "+919876543210" {
		t.Fatalf("Asha again: %+v made %v %v", u, made, err)
	}
	// A category there before, changed by the import, and put back.
	owner := Me{User: User{ID: "00000000-0000-4000-8000-000000000001", Email: "owner@test.in"}, Roles: []string{"owner"}, Scope: map[string]string{}}
	e.Staff = []string{"owner@test.in"}
	if _, err := e.Create(ctx, owner, "categories", Record{"slug": "sweets", "name": "Sweets"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ImportRows(ctx, ImportBatch{Import: "imp-1", Collection: "categories", Rows: []ImportRow{
		{N: 2, Source: "9", Values: Record{"slug": "sweets", "name": "Mithai"}},
	}}, people); err != nil {
		t.Fatal(err)
	}
	res, err = e.ImportRows(ctx, ImportBatch{Import: "imp-1", Collection: "orders", Refs: map[string]string{"customer": RefBySource},
		Rows: []ImportRow{{N: 2, Source: "o1", Values: Record{"order_code": "AD-2000", "customer": "c-1", "amount": "12.5",
			"status": "delivered", "created_at": "2024-01-02T03:04:05Z", "category": "sweets"}}}}, people)
	if err != nil || res.Made != 1 {
		t.Fatalf("orders: %+v %v", res, err)
	}
	var next any
	err = db.Tx(ctx, func(tx store.Tx) error {
		n, err := tx.NextSequence(ctx, "orders.order_code", 1001)
		next = n
		return err
	})
	if err != nil || next != int64(2001) {
		t.Fatalf("the next order's number %v %v, want 2001", next, err)
	}
	undo, err := e.UndoImport(ctx, "imp-1")
	if err != nil || undo.Deleted != 3 || undo.Restored != 1 {
		t.Fatalf("undo %+v %v", undo, err)
	}
	err = db.Tx(ctx, func(tx store.Tx) error {
		row, err := tx.GetBy(ctx, "categories", "slug", "sweets")
		if err != nil {
			return err
		}
		if row["name"] != "Sweets" {
			t.Errorf("sweets after the undo: %v", row)
		}
		if row["created_at"].(time.Time).IsZero() {
			t.Errorf("created_at lost")
		}
		n, err := tx.Count(ctx, "customers", nil)
		if n != 0 {
			t.Errorf("%d customers after the undo", n)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

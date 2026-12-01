package store

import (
	"context"
	"errors"
	"testing"
)

// A project's payments connection: kept with its mode, connected again,
// forgotten, and deleted with its project. Never a key.
func TestAProjectsPaymentsConnection(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "rosa@example.com")
	pr := newProject(t, st, u, "Rosa's Bakery")

	if _, err := st.AppPayment(ctx, pr.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("before one: %v", err)
	}
	if _, err := st.AppPayment(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no ID: %v", err)
	}
	a, err := st.SetAppPayment(ctx, AppPayment{ProjectID: pr.ID, Mode: "test"})
	if err != nil || a.Provider != "razorpay" || a.Mode != "test" || a.ConnectedAt.IsZero() {
		t.Fatalf("connected: %+v %v", a, err)
	}
	b, err := st.SetAppPayment(ctx, AppPayment{ProjectID: pr.ID, Mode: "live"})
	if err != nil || b.Mode != "live" || b.ConnectedAt.Before(a.ConnectedAt) {
		t.Fatalf("connected again: %+v %v", b, err)
	}
	if _, err := st.SetAppPayment(ctx, AppPayment{ProjectID: pr.ID, Mode: "prod"}); err == nil {
		t.Fatal("a mode that is not one")
	}
	if got, err := st.AppPayment(ctx, pr.ID); err != nil || got.Mode != "live" {
		t.Fatalf("read: %+v %v", got, err)
	}
	if err := st.DeleteAppPayment(ctx, pr.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppPayment(ctx, pr.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("disconnected: %v", err)
	}
	if err := st.DeleteAppPayment(ctx, pr.ID); err != nil {
		t.Fatalf("forgotten twice: %v", err)
	}
	if _, err := st.SetAppPayment(ctx, AppPayment{ProjectID: pr.ID, Mode: "test"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.pool.Exec(ctx, "DELETE FROM projects WHERE id = $1", pr.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppPayment(ctx, pr.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted with its project: %v", err)
	}
}

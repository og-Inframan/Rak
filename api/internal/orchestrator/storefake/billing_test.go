package storefake

import (
	"context"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

func TestBillingInMemoryKeepsTheContract(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
	s := New(func() time.Time { return now })
	u, _ := s.UpsertGoogleUser(ctx, "a@example.com", "A", "sub")

	a, _ := s.Account(ctx, u.ID, now)
	p, _ := s.CurrentPeriod(ctx, u.ID, now)
	if a.Plan != plans.Free || p.GrantedMilli != 8000 || p.BalanceMilli() != 8000 {
		t.Fatalf("a new account: %+v %+v", a, p)
	}
	e, made, _ := s.Charge(ctx, store.CreditEntry{UserID: u.ID, Milli: 1500, Ref: store.RefPlannerTurn, RefID: "c/1"}, now)
	if !made || e.PeriodID != p.ID {
		t.Fatalf("the charge %+v %v", e, made)
	}
	if _, made, _ := s.Charge(ctx, store.CreditEntry{UserID: u.ID, Milli: 1500, Ref: store.RefPlannerTurn, RefID: "c/1"}, now); made {
		t.Fatal("charged twice")
	}
	if p, _ = s.CurrentPeriod(ctx, u.ID, now); p.BalanceMilli() != 6500 {
		t.Fatalf("balance %d", p.BalanceMilli())
	}

	// A month on: a new period, granted again; the old one's charge stays in it.
	later := now.AddDate(0, 1, 2)
	if p2, _ := s.CurrentPeriod(ctx, u.ID, later); p2.ID == p.ID || p2.BalanceMilli() != 8000 {
		t.Fatalf("the next month %+v", p2)
	}

	// Pro bought: a new period with 100 credits, until 30 days on.
	pro, _ := plans.ProductOf(plans.ProMonth)
	a, p3, err := s.Activate(ctx, u.ID, pro, later)
	if err != nil || a.Plan != plans.Pro || !a.PlanUntil.Equal(later.Add(30*24*time.Hour)) || p3.GrantedMilli != 100_000 || !p3.StartsAt.Equal(later) {
		t.Fatalf("pro: %+v %+v %v", a, p3, err)
	}
	// Bought again before it ends: 30 days more, the same period.
	a, p4, _ := s.Activate(ctx, u.ID, pro, later.Add(time.Hour))
	if !a.PlanUntil.Equal(later.Add(60*24*time.Hour)) || p4.ID != p3.ID {
		t.Fatalf("renewed: %+v %+v", a, p4)
	}
	// Past its end, the account reads Free again.
	if a, _ := s.Account(ctx, u.ID, later.Add(61*24*time.Hour)); a.Plan != plans.Free {
		t.Fatalf("expired: %+v", a)
	}

	// A payment marked paid gives its product once.
	gl, _ := plans.ProductOf(plans.GoLiveMonth)
	_, _ = s.CreatePayment(ctx, store.Payment{UserID: u.ID, Product: gl.ID, AmountPaise: plans.WithGST(gl.PricePaise), OrderID: "order_1"})
	if _, a, made, _ := s.MarkPaymentPaid(ctx, "order_1", "pay_1", later); !made || a.Plan != plans.GoLive {
		t.Fatalf("paid: %+v %v", a, made)
	}
	if _, _, made, _ := s.MarkPaymentPaid(ctx, "order_1", "pay_1", later); made {
		t.Fatal("paid twice")
	}
	if n, _ := s.SpentSince(ctx, now.Add(-time.Hour), plans.Free); n != 1500 {
		t.Fatalf("spent on free %d", n)
	}
}

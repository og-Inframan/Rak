package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/plans"
)

// t0 is a moment to count months from: the start of a month of 31 days, so
// a plan bought then (30 days) ends a day before the month does.
var t0 = time.Date(2026, 12, 1, 10, 30, 0, 0, time.UTC)

func periodCount(t *testing.T, st *Postgres, userID string) int {
	t.Helper()
	var n int
	if err := st.pool.QueryRow(context.Background(), "SELECT count(*) FROM credit_periods WHERE user_id = $1", userID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func charge(t *testing.T, st *Postgres, userID, refID string, milli int64, at time.Time) CreditEntry {
	t.Helper()
	e, made, err := st.Charge(context.Background(), CreditEntry{UserID: userID, Milli: milli, Ref: RefPlannerTurn, RefID: refID,
		Note: "Planning chat"}, at)
	if err != nil || !made {
		t.Fatalf("charge %s: %v %v", refID, made, err)
	}
	return e
}

func TestANewAccountIsFreeWithItsCredits(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "rosa@example.com")

	a := must(st.Account(ctx, u.ID, t0))
	if a.UserID != u.ID || a.Plan != plans.Free || a.PlanUntil != nil {
		t.Fatalf("a new account %+v", a)
	}
	if periodCount(t, st, u.ID) != 0 {
		t.Fatal("a period before anything asked for one")
	}
	p := must(st.CurrentPeriod(ctx, u.ID, t0))
	if p.Plan != plans.Free || p.GrantedMilli != 8*plans.MilliPerCredit || p.SpentMilli != 0 || p.BalanceMilli() != 8000 ||
		!p.StartsAt.Equal(t0) || !p.EndsAt.Equal(t0.AddDate(0, 1, 0)) || p.UserID != u.ID || !isID(p.ID) {
		t.Fatalf("its first period %+v", p)
	}
	again := must(st.CurrentPeriod(ctx, u.ID, t0.Add(48*time.Hour)))
	if again.ID != p.ID || periodCount(t, st, u.ID) != 1 {
		t.Fatalf("read again in the month: %+v", again)
	}

	// One that is not there is not found, as one not written as an ID.
	for _, id := range []string{"", "nope", newID()} {
		if _, err := st.Account(ctx, id, t0); !errors.Is(err, ErrNotFound) {
			t.Fatalf("Account(%q): %v", id, err)
		}
		if _, err := st.CurrentPeriod(ctx, id, t0); !errors.Is(err, ErrNotFound) {
			t.Fatalf("CurrentPeriod(%q): %v", id, err)
		}
	}

	// An account that existed before plans reads Free too: the column's
	// default.
	if _, err := st.pool.Exec(ctx, "UPDATE users SET plan = DEFAULT, plan_until = NULL WHERE id = $1", u.ID); err != nil {
		t.Fatal(err)
	}
	if a := must(st.Account(ctx, u.ID, t0)); a.Plan != plans.Free {
		t.Fatalf("the default plan %+v", a)
	}

	sums := must(st.AccountSummaries(ctx, t0))
	if len(sums) != 1 || sums[0].User.ID != u.ID || sums[0].User.Email != u.Email || sums[0].Account.Plan != plans.Free ||
		sums[0].Period.ID != p.ID || sums[0].Period.GrantedMilli != 8000 || sums[0].Projects != 0 {
		t.Fatalf("summaries %+v", sums)
	}
}

func TestChargesAreMadeOnce(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "rosa@example.com")
	pr := newProject(t, st, u, "Bakery")

	e, made, err := st.Charge(ctx, CreditEntry{UserID: u.ID, ProjectID: pr.ID, Milli: 1500, Ref: RefBuildRun, RefID: "run-1",
		Note: "Building step 1"}, t0)
	if err != nil || !made {
		t.Fatalf("a charge: %v %v", made, err)
	}
	p := must(st.CurrentPeriod(ctx, u.ID, t0))
	if e.ID == 0 || e.PeriodID != p.ID || e.ProjectID != pr.ID || e.Milli != 1500 || e.Ref != RefBuildRun || e.RefID != "run-1" ||
		e.Note != "Building step 1" || !e.CreatedAt.Equal(t0) || e.UserID != u.ID {
		t.Fatalf("the charge %+v of %+v", e, p)
	}
	if p.SpentMilli != 1500 || p.BalanceMilli() != 6500 {
		t.Fatalf("the period after it %+v", p)
	}

	// The same ref is the same charge, whatever else it says.
	again, made, err := st.Charge(ctx, CreditEntry{UserID: u.ID, Milli: 9999, Ref: RefBuildRun, RefID: "run-1"}, t0.Add(time.Hour))
	if err != nil || made || again.ID != e.ID || again.Milli != 1500 {
		t.Fatalf("charged again: %+v %v %v", again, made, err)
	}
	// Another ref of the same ID is another charge.
	sms, made, err := st.Charge(ctx, CreditEntry{UserID: u.ID, Milli: 25, Ref: RefSMS, RefID: "run-1", Note: "Sign-in code by SMS"},
		t0.Add(time.Minute))
	if err != nil || !made || sms.ID == e.ID || sms.ProjectID != "" {
		t.Fatalf("an SMS: %+v %v %v", sms, made, err)
	}

	// Many at once of one ref: one entry.
	var wg sync.WaitGroup
	var mu sync.Mutex
	mades := 0
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, made, err := st.Charge(ctx, CreditEntry{UserID: u.ID, Milli: 300, Ref: RefPlannerTurn, RefID: "CONV1/7"}, t0.Add(2*time.Minute))
			if err != nil {
				t.Error(err)
				return
			}
			if made {
				mu.Lock()
				mades++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if mades != 1 {
		t.Fatalf("%d charges of one turn made", mades)
	}
	if p := must(st.CurrentPeriod(ctx, u.ID, t0.Add(3*time.Minute))); p.SpentMilli != 1500+25+300 {
		t.Fatalf("spent %d", p.SpentMilli)
	}

	// Newest first, and limited.
	es := must(st.CreditEntries(ctx, u.ID, 0))
	if len(es) != 3 || es[0].RefID != "CONV1/7" || es[1].Ref != RefSMS || es[2].ID != e.ID {
		t.Fatalf("entries %+v", es)
	}
	if es := must(st.CreditEntries(ctx, u.ID, 2)); len(es) != 2 || es[0].RefID != "CONV1/7" {
		t.Fatalf("two entries %+v", es)
	}
	if es := must(st.CreditEntries(ctx, newUser(t, st, "eve@example.com").ID, 20)); len(es) != 0 || es == nil {
		t.Fatalf("another customer's %+v", es)
	}

	// A charge may take the balance below zero.
	charge(t, st, u.ID, "CONV1/8", 7000, t0.Add(4*time.Minute))
	if p := must(st.CurrentPeriod(ctx, u.ID, t0.Add(5*time.Minute))); p.BalanceMilli() != 8000-1500-25-300-7000 {
		t.Fatalf("balance %d", p.BalanceMilli())
	}

	// A project that is not there is kept as none.
	gone, made, err := st.Charge(ctx, CreditEntry{UserID: u.ID, ProjectID: newID(), Milli: 1, Ref: RefBuildRun, RefID: "run-2"}, t0)
	if err != nil || !made || gone.ProjectID != "" {
		t.Fatalf("a charge of a project gone: %+v %v %v", gone, made, err)
	}

	for _, bad := range []CreditEntry{
		{UserID: u.ID, Milli: 1, Ref: RefBuildRun},
		{UserID: u.ID, Milli: 1, RefID: "x"},
		{UserID: u.ID, Milli: 1, Ref: "gift", RefID: "x"},
	} {
		if _, _, err := st.Charge(ctx, bad, t0); err == nil || errors.Is(err, ErrNotFound) {
			t.Fatalf("charged %+v: %v", bad, err)
		}
	}
	for _, bad := range []CreditEntry{
		{UserID: newID(), Milli: 1, Ref: RefBuildRun, RefID: "y"},
		{UserID: "nope", Milli: 1, Ref: RefBuildRun, RefID: "y"},
		{UserID: u.ID, ProjectID: "nope", Milli: 1, Ref: RefBuildRun, RefID: "y"},
	} {
		if _, _, err := st.Charge(ctx, bad, t0); !errors.Is(err, ErrNotFound) {
			t.Fatalf("charged %+v: %v", bad, err)
		}
	}
}

func TestAMonthPasses(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "rosa@example.com")
	first := must(st.CurrentPeriod(ctx, u.ID, t0))
	charge(t, st, u.ID, "a", 7900, t0.Add(time.Hour))

	// The next month starts where the last ended, granted again in full:
	// credits do not carry over.
	next := must(st.CurrentPeriod(ctx, u.ID, first.EndsAt))
	if next.ID == first.ID || !next.StartsAt.Equal(first.EndsAt) || !next.EndsAt.Equal(first.EndsAt.AddDate(0, 1, 0)) ||
		next.GrantedMilli != 8000 || next.SpentMilli != 0 {
		t.Fatalf("the next month %+v after %+v", next, first)
	}
	// What was spent stays with its month.
	if es := must(st.CreditEntries(ctx, u.ID, 0)); len(es) != 1 || es[0].PeriodID != first.ID {
		t.Fatalf("entries %+v", es)
	}
	// A charge goes into the month running when it is charged.
	if e := charge(t, st, u.ID, "b", 10, next.StartsAt.Add(time.Minute)); e.PeriodID != next.ID {
		t.Fatalf("charged into %s, not %s", e.PeriodID, next.ID)
	}

	// Months missed while nobody asked are not made: only the one now falls
	// in, still counted from where the last ended.
	later := next.EndsAt.AddDate(0, 2, 5)
	p := must(st.CurrentPeriod(ctx, u.ID, later))
	want := next.EndsAt.AddDate(0, 2, 0)
	if !p.StartsAt.Equal(want) || !p.EndsAt.Equal(want.AddDate(0, 1, 0)) || periodCount(t, st, u.ID) != 3 {
		t.Fatalf("after months away %+v, %d periods", p, periodCount(t, st, u.ID))
	}

	// A charge made after a month ends, when none has asked for the next,
	// makes it.
	v := newUser(t, st, "eve@example.com")
	vp := must(st.CurrentPeriod(ctx, v.ID, t0))
	e := charge(t, st, v.ID, "c", 100, vp.EndsAt.Add(time.Hour))
	if e.PeriodID == vp.ID {
		t.Fatal("charged into a month that had ended")
	}
	if p := must(st.CurrentPeriod(ctx, v.ID, vp.EndsAt.Add(2*time.Hour))); p.ID != e.PeriodID || p.SpentMilli != 100 {
		t.Fatalf("the month the charge made %+v", p)
	}

	// AccountSummaries makes the month of now for whoever needs it.
	sums := must(st.AccountSummaries(ctx, later.AddDate(0, 1, 0)))
	if len(sums) != 2 || sums[0].User.ID != v.ID || sums[1].User.ID != u.ID {
		t.Fatalf("summaries newest first %+v", sums)
	}
	for _, s := range sums {
		if !s.Period.StartsAt.Before(later.AddDate(0, 1, 1)) || !later.AddDate(0, 1, 0).Before(s.Period.EndsAt) {
			t.Fatalf("%s's period %+v", s.User.Email, s.Period)
		}
	}
}

func TestReadersMakingOnePeriodMakeOne(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	for _, step := range []string{"first", "next"} {
		u := newUser(t, st, step+"@example.com")
		at := t0
		if step == "next" {
			first := must(st.CurrentPeriod(ctx, u.ID, t0))
			at = first.EndsAt.Add(time.Hour)
		}
		var wg sync.WaitGroup
		ids := make([]string, 12)
		for i := range ids {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				// Each with a clock of its own, a little apart.
				p, err := st.CurrentPeriod(ctx, u.ID, at.Add(time.Duration(i)*time.Millisecond))
				if err != nil {
					t.Error(err)
					return
				}
				ids[i] = p.ID
			}(i)
		}
		wg.Wait()
		for _, id := range ids {
			if id != ids[0] {
				t.Fatalf("%s: periods %v", step, ids)
			}
		}
		want := 1
		if step == "next" {
			want = 2
		}
		if n := periodCount(t, st, u.ID); n != want {
			t.Fatalf("%s: %d periods", step, n)
		}
	}
}

func TestActivate(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "rosa@example.com")
	free := must(st.CurrentPeriod(ctx, u.ID, t0))
	charge(t, st, u.ID, "a", 3000, t0.Add(time.Hour))
	pro, _ := plans.ProductOf(plans.ProMonth)

	// Off the plan: the plan until a month from now, the month ended now and
	// a new one started with the plan's credits.
	t1 := t0.Add(10 * 24 * time.Hour)
	a, p, err := st.Activate(ctx, u.ID, pro, t1)
	if err != nil {
		t.Fatal(err)
	}
	if a.Plan != plans.Pro || a.PlanUntil == nil || !a.PlanUntil.Equal(t1.Add(30*24*time.Hour)) {
		t.Fatalf("activated %+v", a)
	}
	if p.ID == free.ID || p.Plan != plans.Pro || !p.StartsAt.Equal(t1) || !p.EndsAt.Equal(t1.AddDate(0, 1, 0)) ||
		p.GrantedMilli != 100*plans.MilliPerCredit || p.SpentMilli != 0 {
		t.Fatalf("its period %+v", p)
	}
	var freeEnds time.Time
	if err := st.pool.QueryRow(ctx, "SELECT ends_at FROM credit_periods WHERE id = $1", free.ID).Scan(&freeEnds); err != nil || !freeEnds.Equal(t1) {
		t.Fatalf("the Free month ends at %v: %v", freeEnds, err)
	}
	if got := must(st.Account(ctx, u.ID, t1.Add(time.Hour))); got.Plan != plans.Pro || !got.PlanUntil.Equal(*a.PlanUntil) {
		t.Fatalf("read %+v", got)
	}
	if got := must(st.CurrentPeriod(ctx, u.ID, t1.Add(time.Hour))); got.ID != p.ID {
		t.Fatalf("the period of now %+v", got)
	}
	charge(t, st, u.ID, "b", 2000, t1.Add(2*time.Hour))

	// On the plan before its end: the end moves on, and the month is left
	// as it is.
	t2 := t1.Add(5 * 24 * time.Hour)
	a2, p2, err := st.Activate(ctx, u.ID, pro, t2)
	if err != nil {
		t.Fatal(err)
	}
	if a2.Plan != plans.Pro || !a2.PlanUntil.Equal(a.PlanUntil.Add(30*24*time.Hour)) {
		t.Fatalf("renewed %+v", a2)
	}
	if p2.ID != p.ID || p2.SpentMilli != 2000 || p2.GrantedMilli != 100000 {
		t.Fatalf("the month after renewing %+v", p2)
	}
	if n := periodCount(t, st, u.ID); n != 2 {
		t.Fatalf("%d periods", n)
	}

	// Another plan is the first case again.
	goLive, _ := plans.ProductOf(plans.GoLiveYear)
	t3 := t2.Add(time.Hour)
	a3, p3, err := st.Activate(ctx, u.ID, goLive, t3)
	if err != nil {
		t.Fatal(err)
	}
	if a3.Plan != plans.GoLive || !a3.PlanUntil.Equal(t3.Add(12*30*24*time.Hour)) || p3.Plan != plans.GoLive ||
		p3.GrantedMilli != 30000 || !p3.StartsAt.Equal(t3) {
		t.Fatalf("another plan %+v %+v", a3, p3)
	}

	// Given at the moment a month started, that month is the new one, its
	// charges kept in it.
	v := newUser(t, st, "eve@example.com")
	vp := must(st.CurrentPeriod(ctx, v.ID, t0))
	charge(t, st, v.ID, "c", 500, t0)
	_, vp2, err := st.Activate(ctx, v.ID, pro, t0)
	if err != nil {
		t.Fatal(err)
	}
	if vp2.ID != vp.ID || vp2.Plan != plans.Pro || vp2.GrantedMilli != 100000 || vp2.SpentMilli != 500 || periodCount(t, st, v.ID) != 1 {
		t.Fatalf("given at its month's start %+v", vp2)
	}

	if _, _, err := st.Activate(ctx, newID(), pro, t0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no user: %v", err)
	}
	if _, _, err := st.Activate(ctx, u.ID, plans.Product{ID: "gift", Plan: plans.Pro, Months: 1}, t0); err == nil {
		t.Fatal("a product that is not one")
	}
}

func TestAPaidPlanEnds(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "rosa@example.com")
	pro, _ := plans.ProductOf(plans.ProMonth)
	a, p, err := st.Activate(ctx, u.ID, pro, t0)
	if err != nil {
		t.Fatal(err)
	}

	// At its end the account reads Free, and the month it started goes on
	// with the plan's credits.
	end := *a.PlanUntil
	if got := must(st.Account(ctx, u.ID, end.Add(-time.Second))); got.Plan != plans.Pro {
		t.Fatalf("before its end %+v", got)
	}
	got := must(st.Account(ctx, u.ID, end))
	if got.Plan != plans.Free || got.PlanUntil != nil {
		t.Fatalf("at its end %+v", got)
	}
	if cur := must(st.CurrentPeriod(ctx, u.ID, end)); cur.ID != p.ID || cur.Plan != plans.Pro {
		t.Fatalf("the month at its end %+v", cur)
	}
	// The next month is Free's.
	next := must(st.CurrentPeriod(ctx, u.ID, p.EndsAt))
	if next.Plan != plans.Free || next.GrantedMilli != 8000 {
		t.Fatalf("the month after %+v", next)
	}
	// Bought again once it ended, it is a new plan, not a renewal.
	a2, p2, err := st.Activate(ctx, u.ID, pro, p.EndsAt.Add(time.Hour))
	if err != nil || !a2.PlanUntil.Equal(p.EndsAt.Add(time.Hour+30*24*time.Hour)) || p2.Plan != plans.Pro || p2.ID == next.ID {
		t.Fatalf("bought again %+v %+v %v", a2, p2, err)
	}

	// An admin's plan ends alike; Free has no end.
	v := newUser(t, st, "eve@example.com")
	until := t0.Add(3 * 24 * time.Hour)
	av, pv, err := st.SetPlan(ctx, v.ID, plans.GoLive, &until, t0)
	if err != nil || av.Plan != plans.GoLive || !av.PlanUntil.Equal(until) || pv.Plan != plans.GoLive || pv.GrantedMilli != 30000 {
		t.Fatalf("set %+v %+v %v", av, pv, err)
	}
	if got := must(st.Account(ctx, v.ID, until)); got.Plan != plans.Free {
		t.Fatalf("after an admin's plan %+v", got)
	}
	af, pf, err := st.SetPlan(ctx, v.ID, plans.Free, &until, t0.Add(time.Hour))
	if err != nil || af.Plan != plans.Free || af.PlanUntil != nil || pf.Plan != plans.Free || pf.GrantedMilli != 8000 {
		t.Fatalf("set Free %+v %+v %v", af, pf, err)
	}
	for _, bad := range []*time.Time{nil, &t0} {
		if _, _, err := st.SetPlan(ctx, v.ID, plans.Pro, bad, t0.Add(2*time.Hour)); err == nil {
			t.Fatalf("a paid plan ending %v", bad)
		}
	}
	if _, _, err := st.SetPlan(ctx, v.ID, "gold", &until, t0); err == nil {
		t.Fatal("a plan that is not one")
	}
	if _, _, err := st.SetPlan(ctx, newID(), plans.Free, nil, t0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no user: %v", err)
	}
}

func TestAPaymentIsGivenOnce(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "rosa@example.com")
	price := plans.WithGST(499_00)
	pay, err := st.CreatePayment(ctx, Payment{UserID: u.ID, Product: plans.GoLiveMonth, AmountPaise: price,
		GSTPaise: plans.GSTOf(499_00), OrderID: "order_1"})
	if err != nil || !isID(pay.ID) || pay.Status != PaymentCreated || pay.AmountPaise != price || pay.PaidAt != nil || pay.CreatedAt.IsZero() {
		t.Fatalf("made %+v %v", pay, err)
	}
	if _, err := st.CreatePayment(ctx, Payment{UserID: u.ID, Product: plans.GoLiveMonth, AmountPaise: 1, OrderID: "order_1"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("an order twice: %v", err)
	}
	for _, bad := range []Payment{
		{UserID: u.ID, Product: plans.GoLiveMonth, AmountPaise: 1},
		{UserID: u.ID, Product: "gift", AmountPaise: 1, OrderID: "o"},
		{UserID: u.ID, Product: plans.GoLiveMonth, AmountPaise: 0, OrderID: "o"},
	} {
		if _, err := st.CreatePayment(ctx, bad); err == nil {
			t.Fatalf("made %+v", bad)
		}
	}
	if _, err := st.CreatePayment(ctx, Payment{UserID: newID(), Product: plans.GoLiveMonth, AmountPaise: 1, OrderID: "o"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no user: %v", err)
	}
	if got := must(st.PaymentByOrder(ctx, "order_1")); got.ID != pay.ID {
		t.Fatalf("read %+v", got)
	}
	if _, err := st.PaymentByOrder(ctx, "order_none"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no order: %v", err)
	}

	// The browser's verify and the gateway's webhook at once: given once.
	var wg sync.WaitGroup
	var mu sync.Mutex
	mades := 0
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p, a, made, err := st.MarkPaymentPaid(ctx, "order_1", "pay_1", t0)
			if err != nil {
				t.Error(err)
				return
			}
			if p.Status != PaymentPaid || a.Plan != plans.GoLive {
				t.Errorf("marked %+v %+v", p, a)
			}
			if made {
				mu.Lock()
				mades++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if mades != 1 {
		t.Fatalf("given %d times", mades)
	}
	a := must(st.Account(ctx, u.ID, t0))
	if a.Plan != plans.GoLive || !a.PlanUntil.Equal(t0.Add(30*24*time.Hour)) {
		t.Fatalf("the account %+v", a)
	}
	got := must(st.PaymentByOrder(ctx, "order_1"))
	if got.Status != PaymentPaid || got.PaymentID != "pay_1" || got.PaidAt == nil || !got.PaidAt.Equal(t0) {
		t.Fatalf("paid %+v", got)
	}

	// Marked again later, nothing more is given.
	p, a2, made, err := st.MarkPaymentPaid(ctx, "order_1", "pay_1", t0.Add(time.Hour))
	if err != nil || made || p.ID != pay.ID || !a2.PlanUntil.Equal(*a.PlanUntil) {
		t.Fatalf("marked again %+v %+v %v %v", p, a2, made, err)
	}
	// A failure told after it was paid leaves it paid.
	if err := st.MarkPaymentFailed(ctx, "order_1"); err != nil {
		t.Fatal(err)
	}
	if got := must(st.PaymentByOrder(ctx, "order_1")); got.Status != PaymentPaid {
		t.Fatalf("after a late failure %+v", got)
	}

	// One that failed is failed; a second order is a renewal.
	must(st.CreatePayment(ctx, Payment{UserID: u.ID, Product: plans.GoLiveYear, AmountPaise: 2, OrderID: "order_2"}))
	if err := st.MarkPaymentFailed(ctx, "order_2"); err != nil {
		t.Fatal(err)
	}
	if got := must(st.PaymentByOrder(ctx, "order_2")); got.Status != PaymentFailed {
		t.Fatalf("failed %+v", got)
	}
	must(st.CreatePayment(ctx, Payment{UserID: u.ID, Product: plans.GoLiveMonth, AmountPaise: 3, OrderID: "order_3"}))
	_, a3, made, err := st.MarkPaymentPaid(ctx, "order_3", "pay_3", t0.Add(24*time.Hour))
	if err != nil || !made || !a3.PlanUntil.Equal(a.PlanUntil.Add(30*24*time.Hour)) {
		t.Fatalf("renewed %+v %v %v", a3, made, err)
	}

	// An order that failed can be paid by a later attempt: it is marked paid
	// and its product given, once.
	p2, a4, made, err := st.MarkPaymentPaid(ctx, "order_2", "pay_2b", t0.Add(25*time.Hour))
	if err != nil || !made || p2.Status != PaymentPaid || p2.PaymentID != "pay_2b" ||
		!a4.PlanUntil.Equal(a3.PlanUntil.Add(12*30*24*time.Hour)) {
		t.Fatalf("a failed order paid %+v %+v %v %v", p2, a4, made, err)
	}
	if _, a5, made, err := st.MarkPaymentPaid(ctx, "order_2", "pay_2b", t0.Add(26*time.Hour)); err != nil || made ||
		!a5.PlanUntil.Equal(*a4.PlanUntil) {
		t.Fatalf("a failed order paid again %+v %v %v", a5, made, err)
	}
	if err := st.MarkPaymentFailed(ctx, "order_2"); err != nil {
		t.Fatal(err)
	}
	if got := must(st.PaymentByOrder(ctx, "order_2")); got.Status != PaymentPaid {
		t.Fatalf("a paid order failed after %+v", got)
	}
	if err := st.MarkPaymentFailed(ctx, "order_none"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no order failed: %v", err)
	}
	if _, _, _, err := st.MarkPaymentPaid(ctx, "order_none", "x", t0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no order paid: %v", err)
	}

	pays := must(st.PaymentsOf(ctx, u.ID))
	if len(pays) != 3 || pays[0].OrderID != "order_3" || pays[2].OrderID != "order_1" {
		t.Fatalf("payments %+v", pays)
	}
	if pays := must(st.PaymentsOf(ctx, "nope")); len(pays) != 0 {
		t.Fatalf("no one's %+v", pays)
	}
}

func TestSpentSinceByPlan(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	free := newUser(t, st, "free@example.com")
	paid := newUser(t, st, "paid@example.com")
	pro, _ := plans.ProductOf(plans.ProMonth)
	must2(st.Activate(ctx, paid.ID, pro, t0))

	day := t0.Add(24 * time.Hour)
	charge(t, st, free.ID, "f-yesterday", 1000, t0.Add(time.Hour))
	charge(t, st, free.ID, "f-today", 200, day.Add(time.Hour))
	charge(t, st, paid.ID, "p-today", 4000, day.Add(2*time.Hour))
	// An admin's gift is spent below zero.
	if _, _, err := st.Charge(ctx, CreditEntry{UserID: free.ID, Milli: -50, Ref: RefAdmin, RefID: "gift-1"}, day.Add(3*time.Hour)); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		since time.Time
		plan  plans.ID
		want  int64
	}{
		{day, plans.Free, 150},
		{day, plans.Pro, 4000},
		{day, plans.GoLive, 0},
		{day, "", 4150},
		{t0, plans.Free, 1150},
		{t0, "", 5150},
		{day.Add(24 * time.Hour), "", 0},
	} {
		if got := must(st.SpentSince(ctx, c.since, c.plan)); got != c.want {
			t.Fatalf("since %v on %q: %d, not %d", c.since, c.plan, got, c.want)
		}
	}

	// A charge counts for the plan of the period it went into: a Pro month
	// still running after Pro ended is Pro's.
	end := t0.Add(30 * 24 * time.Hour)
	charge(t, st, paid.ID, "p-after", 100, end.Add(time.Hour))
	if got := must(st.SpentSince(ctx, end, plans.Pro)); got != 100 {
		t.Fatalf("after Pro's end %d", got)
	}
}

func TestTestNumbers(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "rosa@example.com")
	pr := newProject(t, st, u, "Bakery")
	other := newProject(t, st, u, "Cafe")

	a := must(st.AddTestNumber(ctx, TestNumber{ProjectID: pr.ID, Phone: "9876543210", CodeHash: []byte("h1")}))
	if a.ProjectID != pr.ID || a.Phone != "9876543210" || string(a.CodeHash) != "h1" || a.CreatedAt.IsZero() {
		t.Fatalf("added %+v", a)
	}
	b := must(st.AddTestNumber(ctx, TestNumber{ProjectID: pr.ID, Phone: "9123456780", CodeHash: []byte("h2")}))
	must(st.AddTestNumber(ctx, TestNumber{ProjectID: other.ID, Phone: "9876543210", CodeHash: []byte("h3")}))

	// Added again, it keeps when it was added and takes the new code.
	again := must(st.AddTestNumber(ctx, TestNumber{ProjectID: pr.ID, Phone: "9876543210", CodeHash: []byte("h4")}))
	if !again.CreatedAt.Equal(a.CreatedAt) || string(again.CodeHash) != "h4" {
		t.Fatalf("replaced %+v", again)
	}
	ns := must(st.TestNumbers(ctx, pr.ID))
	if len(ns) != 2 || ns[0].Phone != a.Phone || ns[1].Phone != b.Phone || string(ns[0].CodeHash) != "h4" {
		t.Fatalf("numbers %+v", ns)
	}

	if err := st.DeleteTestNumber(ctx, pr.ID, a.Phone); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteTestNumber(ctx, pr.ID, a.Phone); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted twice: %v", err)
	}
	if ns := must(st.TestNumbers(ctx, other.ID)); len(ns) != 1 {
		t.Fatalf("another app's numbers went too: %+v", ns)
	}
	if err := st.DeleteTestNumber(ctx, "nope", a.Phone); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no project: %v", err)
	}

	for _, bad := range []TestNumber{
		{ProjectID: pr.ID, Phone: "12345", CodeHash: []byte("h")},
		{ProjectID: pr.ID, Phone: "98765abc10", CodeHash: []byte("h")},
		{ProjectID: pr.ID, Phone: "9876543210"},
	} {
		if _, err := st.AddTestNumber(ctx, bad); err == nil || errors.Is(err, ErrNotFound) {
			t.Fatalf("added %+v: %v", bad, err)
		}
	}
	for _, id := range []string{"nope", newID()} {
		if _, err := st.AddTestNumber(ctx, TestNumber{ProjectID: id, Phone: "9876543210", CodeHash: []byte("h")}); !errors.Is(err, ErrNotFound) {
			t.Fatalf("no project %q: %v", id, err)
		}
	}

	// Within a limit, at once: no more than it.
	cafe := newProject(t, st, u, "Cafe two")
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := st.AddTestNumberWithin(ctx, TestNumber{ProjectID: cafe.ID, Phone: fmt.Sprintf("98000000%02d", i), CodeHash: []byte("h")}, 3)
			if err != nil && !errors.Is(err, ErrLimit) {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	ns = must(st.TestNumbers(ctx, cafe.ID))
	if len(ns) != 3 {
		t.Fatalf("%d numbers within 3", len(ns))
	}
	// At the limit a number it has takes a new code; a new one is refused.
	if got, err := st.AddTestNumberWithin(ctx, TestNumber{ProjectID: cafe.ID, Phone: ns[0].Phone, CodeHash: []byte("new")}, 3); err != nil ||
		string(got.CodeHash) != "new" {
		t.Fatalf("a new code at the limit: %+v %v", got, err)
	}
	if _, err := st.AddTestNumberWithin(ctx, TestNumber{ProjectID: cafe.ID, Phone: "9111111111", CodeHash: []byte("h")}, 3); !errors.Is(err, ErrLimit) {
		t.Fatalf("past the limit: %v", err)
	}
	if _, err := st.AddTestNumberWithin(ctx, TestNumber{ProjectID: newID(), Phone: "9111111111", CodeHash: []byte("h")}, 3); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no project within: %v", err)
	}
}

func TestAConversationsPlanner(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "rosa@example.com")
	pr := newProject(t, st, u, "Bakery")

	c := must(st.AddConversation(ctx, pr.ID, "CONV1"))
	if c.Planner != PlannerFull {
		t.Fatalf("a new conversation's planner %q", c.Planner)
	}
	if err := st.SetConversationPlanner(ctx, "CONV1", PlannerLite); err != nil {
		t.Fatal(err)
	}
	if cur := must(st.CurrentConversation(ctx, pr.ID)); cur.ID != "CONV1" || cur.Planner != PlannerLite {
		t.Fatalf("read %+v", cur)
	}
	if again := must(st.AddConversation(ctx, pr.ID, "CONV1")); again.Planner != PlannerLite {
		t.Fatalf("added again %+v", again)
	}
	// A design turn's conversation is the designer's, which the database
	// takes too (migration 0015).
	if err := st.SetConversationPlanner(ctx, "CONV1", PlannerDesign); err != nil {
		t.Fatal(err)
	}
	if cur := must(st.CurrentConversation(ctx, pr.ID)); cur.Planner != PlannerDesign {
		t.Fatalf("a designer's conversation read %+v", cur)
	}
	if err := st.SetConversationPlanner(ctx, "CONV1", "medium"); err == nil {
		t.Fatal("a planner that is not one")
	}
	if _, err := st.pool.Exec(ctx, "UPDATE conversations SET planner = 'medium' WHERE id = 'CONV1'"); err == nil {
		t.Fatal("the database took a planner that is not one")
	}
	for _, id := range []string{"", "CONV9"} {
		if err := st.SetConversationPlanner(ctx, id, PlannerFull); !errors.Is(err, ErrNotFound) {
			t.Fatalf("no conversation %q: %v", id, err)
		}
	}
}

func TestAProjectsAppliedShape(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "rosa@example.com")
	pr := newProject(t, st, u, "Bakery")
	if pr.AppliedShape != "" {
		t.Fatalf("a new project's shape %q", pr.AppliedShape)
	}

	shape := plans.Of(plans.Free).Shape().String()
	pr.AppliedShape = shape
	if err := st.UpdateProject(ctx, pr); err != nil {
		t.Fatal(err)
	}
	if got := must(st.Project(ctx, pr.ID)); got.AppliedShape != shape {
		t.Fatalf("read %q", got.AppliedShape)
	}
	if got := must(st.ProjectsOf(ctx, u.ID)); len(got) != 1 || got[0].AppliedShape != shape {
		t.Fatalf("listed %+v", got)
	}
	must(st.AddConversation(ctx, pr.ID, "CONV1"))
	if got := must(st.ProjectOfConversation(ctx, "CONV1")); got.AppliedShape != shape {
		t.Fatalf("by its conversation %q", got.AppliedShape)
	}
	// A write that keeps the shape keeps it; "" clears it.
	got := must(st.Project(ctx, pr.ID))
	got.LiveURL = "https://bakery.example"
	if err := st.UpdateProject(ctx, got); err != nil {
		t.Fatal(err)
	}
	if got := must(st.Project(ctx, pr.ID)); got.AppliedShape != shape || got.LiveURL == "" {
		t.Fatalf("after another write %+v", got)
	}
	got.AppliedShape = ""
	if err := st.UpdateProject(ctx, got); err != nil {
		t.Fatal(err)
	}
	if got := must(st.Project(ctx, pr.ID)); got.AppliedShape != "" {
		t.Fatalf("cleared %q", got.AppliedShape)
	}
	got.AppliedShape = "huge/forever"
	if err := st.UpdateProject(ctx, got); err == nil {
		t.Fatal("a shape that is not one")
	}
	if got := must(st.AccountSummaries(ctx, t0)); len(got) != 1 || got[0].Projects != 1 {
		t.Fatalf("summaries count the project %+v", got)
	}
}

// Migration 0015 takes every project last written in the full shape as one
// not written yet, so the plan sync writes its inframan.yaml again and puts
// its first builder on Sonnet; a project of the light shape, or of none, is
// left as it is.
func TestAFullShapeIsWrittenAgainForSonnet(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "sonnet@example.com")
	shapes := map[string]string{
		"Pro bakery":  plans.Of(plans.Pro).Shape().String(),
		"Pro café":    plans.Of(plans.Pro).ShapeOn(false).String(),
		"Free bakery": plans.Of(plans.Free).Shape().String(),
		"New bakery":  "",
	}
	ids := map[string]string{}
	for name, shape := range shapes {
		pr := newProject(t, st, u, name)
		pr.AppliedShape = shape
		if err := st.UpdateProject(ctx, pr); err != nil {
			t.Fatal(err)
		}
		ids[name] = pr.ID
	}
	// The migration again, as a database from before it is migrated.
	if _, err := st.pool.Exec(ctx, "DELETE FROM rak_schema_migrations WHERE version = 15"); err != nil {
		t.Fatal(err)
	}
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	for name, shape := range shapes {
		want := shape
		if strings.HasPrefix(shape, string(plans.AgentsFull)+"/") {
			want = ""
		}
		if got := must(st.Project(ctx, ids[name])); got.AppliedShape != want {
			t.Errorf("%s's shape is %q after the migration, not %q", name, got.AppliedShape, want)
		}
	}
}

// Every plan RAK may give is one the database takes: an account on it, and
// its credit period. Showcase failed on 0006's checks until 0025.
func TestEveryPlanGivenIsOneTheDatabaseTakes(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	for i, p := range plans.Given() {
		u := newUser(t, st, fmt.Sprintf("given%d@example.com", i))
		var until *time.Time
		if p.ID != plans.Free {
			end := t0.Add(30 * 24 * time.Hour)
			until = &end
		}
		a, period, err := st.SetPlan(ctx, u.ID, p.ID, until, t0.Add(time.Hour))
		if err != nil {
			t.Fatalf("%s: %v", p.ID, err)
		}
		if a.Plan != p.ID || period.Plan != p.ID || period.GrantedMilli != p.MonthlyCredits*plans.MilliPerCredit {
			t.Fatalf("%s: %+v %+v", p.ID, a, period)
		}
		if got := must(st.Account(ctx, u.ID, t0.Add(2*time.Hour))); got.Plan != p.ID {
			t.Fatalf("%s read as %s", p.ID, got.Plan)
		}
	}
}

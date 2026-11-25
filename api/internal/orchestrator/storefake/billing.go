package storefake

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// Billing in memory: the rules of store.Billing's contract, kept as the
// Postgres store keeps them (docs/plans/plans-and-credits.md).

type billing struct {
	accounts map[string]store.Account         // by user; none is Free
	periods  map[string][]*store.CreditPeriod // by user, oldest first
	entries  []store.CreditEntry
	entrySeq int64
	payments map[string]*store.Payment // by order
	numbers  map[[2]string]store.TestNumber
}

func (s *Store) bill() *billing {
	if s.billing == nil {
		s.billing = &billing{
			accounts: map[string]store.Account{}, periods: map[string][]*store.CreditPeriod{},
			payments: map[string]*store.Payment{}, numbers: map[[2]string]store.TestNumber{},
		}
	}
	return s.billing
}

const month = 30 * 24 * time.Hour

func (s *Store) accountLocked(userID string, now time.Time) (store.Account, error) {
	if _, ok := s.users[userID]; !ok {
		return store.Account{}, store.ErrNotFound
	}
	a, ok := s.bill().accounts[userID]
	if !ok || a.Plan == plans.Free || a.PlanUntil == nil || !a.PlanUntil.After(now) {
		return store.Account{UserID: userID, Plan: plans.Free}, nil
	}
	return a, nil
}

func (s *Store) spentLocked(periodID string) int64 {
	var n int64
	for _, e := range s.bill().entries {
		if e.PeriodID == periodID {
			n += e.Milli
		}
	}
	return n
}

func (s *Store) periodLocked(userID string, now time.Time) (store.CreditPeriod, error) {
	if _, ok := s.users[userID]; !ok {
		return store.CreditPeriod{}, store.ErrNotFound
	}
	b := s.bill()
	ps := b.periods[userID]
	if n := len(ps); n > 0 {
		last := ps[n-1]
		if !now.Before(last.StartsAt) && now.Before(last.EndsAt) {
			out := *last
			out.SpentMilli = s.spentLocked(last.ID)
			return out, nil
		}
	}
	start := now
	if n := len(ps); n > 0 {
		start = ps[n-1].EndsAt
		// The periods missed while nobody asked are not made.
		for !now.Before(start.AddDate(0, 1, 0)) {
			start = start.AddDate(0, 1, 0)
		}
	}
	a, err := s.accountLocked(userID, start)
	if err != nil {
		return store.CreditPeriod{}, err
	}
	p := &store.CreditPeriod{
		ID: newID(), UserID: userID, Plan: a.Plan, StartsAt: start, EndsAt: start.AddDate(0, 1, 0),
		GrantedMilli: plans.Of(a.Plan).MonthlyCredits * plans.MilliPerCredit,
	}
	b.periods[userID] = append(ps, p)
	return *p, nil
}

func (s *Store) Account(_ context.Context, userID string, now time.Time) (store.Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.accountLocked(userID, now)
}

func (s *Store) CurrentPeriod(_ context.Context, userID string, now time.Time) (store.CreditPeriod, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.periodLocked(userID, now)
}

// newPlanLocked puts the user on plan until until, ends the current period at
// now and starts one with the plan's credits.
func (s *Store) newPlanLocked(userID string, plan plans.ID, until *time.Time, now time.Time) (store.Account, store.CreditPeriod, error) {
	if _, ok := s.users[userID]; !ok {
		return store.Account{}, store.CreditPeriod{}, store.ErrNotFound
	}
	if !plans.Known(plan) {
		return store.Account{}, store.CreditPeriod{}, fmt.Errorf("store: no plan %q", plan)
	}
	b := s.bill()
	a := store.Account{UserID: userID, Plan: plan, PlanUntil: until}
	if plan == plans.Free {
		a.PlanUntil = nil
	}
	b.accounts[userID] = a
	ps := b.periods[userID]
	if n := len(ps); n > 0 && ps[n-1].EndsAt.After(now) {
		ps[n-1].EndsAt = now
		if !ps[n-1].EndsAt.After(ps[n-1].StartsAt) {
			// A period that would be empty is dropped, its entries moved to
			// the new one.
			old := ps[n-1].ID
			ps = ps[:n-1]
			defer func() {
				for i := range b.entries {
					if b.entries[i].PeriodID == old {
						b.entries[i].PeriodID = ps[len(ps)-1].ID
					}
				}
			}()
		}
	}
	p := &store.CreditPeriod{
		ID: newID(), UserID: userID, Plan: plan, StartsAt: now, EndsAt: now.AddDate(0, 1, 0),
		GrantedMilli: plans.Of(plan).MonthlyCredits * plans.MilliPerCredit,
	}
	ps = append(ps, p)
	b.periods[userID] = ps
	return a, *p, nil
}

func (s *Store) Activate(_ context.Context, userID string, product plans.Product, now time.Time) (store.Account, store.CreditPeriod, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.activateLocked(userID, product, now)
}

func (s *Store) activateLocked(userID string, product plans.Product, now time.Time) (store.Account, store.CreditPeriod, error) {
	a, err := s.accountLocked(userID, now)
	if err != nil {
		return store.Account{}, store.CreditPeriod{}, err
	}
	add := time.Duration(product.Months) * month
	if a.Plan == product.Plan && a.PlanUntil != nil && a.PlanUntil.After(now) {
		until := a.PlanUntil.Add(add)
		a.PlanUntil = &until
		s.bill().accounts[userID] = a
		p, err := s.periodLocked(userID, now)
		return a, p, err
	}
	until := now.Add(add)
	a2, p, err := s.newPlanLocked(userID, product.Plan, &until, now)
	if err != nil {
		return store.Account{}, store.CreditPeriod{}, err
	}
	p.SpentMilli = s.spentLocked(p.ID)
	return a2, p, nil
}

func (s *Store) SetPlan(_ context.Context, userID string, plan plans.ID, until *time.Time, now time.Time) (store.Account, store.CreditPeriod, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, p, err := s.newPlanLocked(userID, plan, until, now)
	if err != nil {
		return a, p, err
	}
	p.SpentMilli = s.spentLocked(p.ID)
	return a, p, nil
}

func (s *Store) Charge(_ context.Context, e store.CreditEntry, now time.Time) (store.CreditEntry, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("Charge"); err != nil {
		return store.CreditEntry{}, false, err
	}
	if e.Ref == "" || e.RefID == "" {
		return store.CreditEntry{}, false, errors.New("store: a charge needs its ref")
	}
	b := s.bill()
	for _, have := range b.entries {
		if have.Ref == e.Ref && have.RefID == e.RefID {
			return have, false, nil
		}
	}
	p, err := s.periodLocked(e.UserID, now)
	if err != nil {
		return store.CreditEntry{}, false, err
	}
	b.entrySeq++
	e.ID, e.PeriodID, e.CreatedAt = b.entrySeq, p.ID, now
	b.entries = append(b.entries, e)
	return e, true, nil
}

func (s *Store) CreditEntries(_ context.Context, userID string, limit int) ([]store.CreditEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []store.CreditEntry
	for i := len(s.bill().entries) - 1; i >= 0 && (limit <= 0 || len(out) < limit); i-- {
		if e := s.bill().entries[i]; e.UserID == userID {
			out = append(out, e)
		}
	}
	return out, nil
}

func (s *Store) SpentSince(_ context.Context, since time.Time, plan plans.ID) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	planOf := map[string]plans.ID{}
	for _, ps := range s.bill().periods {
		for _, p := range ps {
			planOf[p.ID] = p.Plan
		}
	}
	var n int64
	for _, e := range s.bill().entries {
		if !e.CreatedAt.Before(since) && (plan == "" || planOf[e.PeriodID] == plan) {
			n += e.Milli
		}
	}
	return n, nil
}

func (s *Store) AccountSummaries(_ context.Context, now time.Time) ([]store.AccountSummary, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []store.AccountSummary
	for _, u := range s.users {
		a, err := s.accountLocked(u.ID, now)
		if err != nil {
			return nil, err
		}
		p, err := s.periodLocked(u.ID, now)
		if err != nil {
			return nil, err
		}
		n := 0
		for _, pr := range s.projects {
			if pr.UserID == u.ID {
				n++
			}
		}
		out = append(out, store.AccountSummary{User: u, Account: a, Period: p, Projects: n})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].User.CreatedAt.After(out[j].User.CreatedAt) })
	return out, nil
}

func (s *Store) CreatePayment(_ context.Context, p store.Payment) (store.Payment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.users[p.UserID]; !ok {
		return store.Payment{}, store.ErrNotFound
	}
	if p.OrderID == "" {
		return store.Payment{}, errors.New("store: a payment needs its order")
	}
	if _, ok := s.bill().payments[p.OrderID]; ok {
		return store.Payment{}, store.ErrConflict
	}
	p.ID, p.Status, p.CreatedAt = newID(), store.PaymentCreated, s.now()
	s.bill().payments[p.OrderID] = &p
	return p, nil
}

func (s *Store) PaymentByOrder(_ context.Context, orderID string) (store.Payment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.bill().payments[orderID]
	if !ok {
		return store.Payment{}, store.ErrNotFound
	}
	return *p, nil
}

func (s *Store) MarkPaymentPaid(_ context.Context, orderID, paymentID string, now time.Time) (store.Payment, store.Account, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.bill().payments[orderID]
	if !ok {
		return store.Payment{}, store.Account{}, false, store.ErrNotFound
	}
	if p.Status == store.PaymentPaid {
		a, err := s.accountLocked(p.UserID, now)
		return *p, a, false, err
	}
	product, ok := plans.ProductOf(p.Product)
	if !ok {
		return store.Payment{}, store.Account{}, false, fmt.Errorf("store: no product %q", p.Product)
	}
	a, _, err := s.activateLocked(p.UserID, product, now)
	if err != nil {
		return store.Payment{}, store.Account{}, false, err
	}
	p.Status, p.PaymentID = store.PaymentPaid, paymentID
	paid := now
	p.PaidAt = &paid
	return *p, a, true, nil
}

func (s *Store) MarkPaymentFailed(_ context.Context, orderID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.bill().payments[orderID]
	if !ok {
		return store.ErrNotFound
	}
	if p.Status == store.PaymentCreated {
		p.Status = store.PaymentFailed
	}
	return nil
}

func (s *Store) PaymentsOf(_ context.Context, userID string) ([]store.Payment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []store.Payment
	for _, p := range s.bill().payments {
		if p.UserID == userID {
			out = append(out, *p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
}

func (s *Store) TestNumbers(_ context.Context, projectID string) ([]store.TestNumber, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []store.TestNumber
	for k, n := range s.bill().numbers {
		if k[0] == projectID {
			out = append(out, n)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, nil
}

func (s *Store) AddTestNumber(_ context.Context, n store.TestNumber) (store.TestNumber, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.projects[n.ProjectID]; !ok {
		return store.TestNumber{}, store.ErrNotFound
	}
	k := [2]string{n.ProjectID, n.Phone}
	if have, ok := s.bill().numbers[k]; ok {
		n.CreatedAt = have.CreatedAt
	} else {
		n.CreatedAt = s.now()
	}
	s.bill().numbers[k] = n
	return n, nil
}

func (s *Store) DeleteTestNumber(_ context.Context, projectID, phone string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := [2]string{projectID, phone}
	if _, ok := s.bill().numbers[k]; !ok {
		return store.ErrNotFound
	}
	delete(s.bill().numbers, k)
	return nil
}

func (s *Store) SetConversationPlanner(_ context.Context, conversationID, planner string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.convs[conversationID]
	if !ok {
		return store.ErrNotFound
	}
	if planner != store.PlannerFull && planner != store.PlannerLite {
		return fmt.Errorf("store: no planner %q", planner)
	}
	c.Planner = planner
	return nil
}

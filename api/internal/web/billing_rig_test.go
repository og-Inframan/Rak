package web

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// billedStore is the Postgres store with plans and credits kept in memory
// where Postgres refuses them: the Postgres side of Billing is track A's
// (docs/plans/plans-and-credits.md), and until it is in the tree the web
// API's gates and charges read these. Where Postgres keeps them, every call
// goes to it.
type billedStore struct {
	*store.Postgres
	mem *memBilling
}

func newBilledStore(pg *store.Postgres) *billedStore {
	return &billedStore{Postgres: pg, mem: &memBilling{
		accounts: map[string]store.Account{}, periods: map[string]*store.CreditPeriod{}, planOf: map[string]plans.ID{},
		planners: map[string]string{},
	}}
}

// notYet is Postgres saying Billing is not written yet.
func notYet(err error) bool { return err != nil && strings.Contains(err.Error(), "not written yet") }

func (b *billedStore) Account(ctx context.Context, userID string, now time.Time) (store.Account, error) {
	if a, err := b.Postgres.Account(ctx, userID, now); !notYet(err) {
		return a, err
	}
	return b.mem.account(userID, now), nil
}

func (b *billedStore) CurrentPeriod(ctx context.Context, userID string, now time.Time) (store.CreditPeriod, error) {
	if p, err := b.Postgres.CurrentPeriod(ctx, userID, now); !notYet(err) {
		return p, err
	}
	return b.mem.period(userID, now), nil
}

func (b *billedStore) SetPlan(ctx context.Context, userID string, plan plans.ID, until *time.Time, now time.Time) (store.Account, store.CreditPeriod, error) {
	if a, p, err := b.Postgres.SetPlan(ctx, userID, plan, until, now); !notYet(err) {
		return a, p, err
	}
	a, p := b.mem.setPlan(userID, plan, until, now)
	return a, p, nil
}

func (b *billedStore) Charge(ctx context.Context, e store.CreditEntry, now time.Time) (store.CreditEntry, bool, error) {
	if got, made, err := b.Postgres.Charge(ctx, e, now); !notYet(err) {
		return got, made, err
	}
	got, made := b.mem.charge(e, now)
	return got, made, nil
}

func (b *billedStore) CreditEntries(ctx context.Context, userID string, limit int) ([]store.CreditEntry, error) {
	if es, err := b.Postgres.CreditEntries(ctx, userID, limit); !notYet(err) {
		return es, err
	}
	return b.mem.entriesOf(userID, limit), nil
}

func (b *billedStore) SpentSince(ctx context.Context, since time.Time, plan plans.ID) (int64, error) {
	if n, err := b.Postgres.SpentSince(ctx, since, plan); !notYet(err) {
		return n, err
	}
	return b.mem.spentSince(since, plan), nil
}

func (b *billedStore) SetConversationPlanner(ctx context.Context, conversationID, planner string) error {
	if err := b.Postgres.SetConversationPlanner(ctx, conversationID, planner); !notYet(err) {
		return err
	}
	if planner != store.PlannerFull && planner != store.PlannerLite {
		return errors.New("no such planner")
	}
	b.mem.mu.Lock()
	defer b.mem.mu.Unlock()
	b.mem.planners[conversationID] = planner
	return nil
}

// CurrentConversation is Postgres's, with the planner kept in memory where
// it was.
func (b *billedStore) CurrentConversation(ctx context.Context, projectID string) (store.Conversation, error) {
	c, err := b.Postgres.CurrentConversation(ctx, projectID)
	if err != nil {
		return c, err
	}
	b.mem.mu.Lock()
	defer b.mem.mu.Unlock()
	if p, ok := b.mem.planners[c.ID]; ok {
		c.Planner = p
	}
	return c, nil
}

// memBilling is plans and credits in memory, as store.Billing's contract
// says them, for the accounts of a test (each a month of credits at most).
type memBilling struct {
	mu       sync.Mutex
	accounts map[string]store.Account
	periods  map[string]*store.CreditPeriod // each user's newest
	planOf   map[string]plans.ID            // every period's plan, by its ID
	entries  []store.CreditEntry
	planners map[string]string
	seq      int64
	ids      int
}

func (m *memBilling) account(userID string, now time.Time) store.Account {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.accountLocked(userID, now)
}

func (m *memBilling) accountLocked(userID string, now time.Time) store.Account {
	a, ok := m.accounts[userID]
	if !ok || a.Plan == plans.Free || a.PlanUntil == nil || !a.PlanUntil.After(now) {
		return store.Account{UserID: userID, Plan: plans.Free}
	}
	return a
}

func (m *memBilling) period(userID string, now time.Time) store.CreditPeriod {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.periodLocked(userID, now)
}

func (m *memBilling) newPeriodLocked(userID string, plan plans.ID, start time.Time) *store.CreditPeriod {
	m.ids++
	p := &store.CreditPeriod{ID: fmt.Sprintf("period-%d", m.ids), UserID: userID, Plan: plan, StartsAt: start,
		EndsAt: start.AddDate(0, 1, 0), GrantedMilli: plans.Of(plan).MonthlyCredits * plans.MilliPerCredit}
	m.periods[userID] = p
	m.planOf[p.ID] = plan
	return p
}

func (m *memBilling) periodLocked(userID string, now time.Time) store.CreditPeriod {
	p, ok := m.periods[userID]
	if !ok || now.Before(p.StartsAt) || !now.Before(p.EndsAt) {
		start := now
		if ok {
			start = p.EndsAt
			for !now.Before(start.AddDate(0, 1, 0)) {
				start = start.AddDate(0, 1, 0)
			}
		}
		p = m.newPeriodLocked(userID, m.accountLocked(userID, start).Plan, start)
	}
	out := *p
	for _, e := range m.entries {
		if e.PeriodID == p.ID {
			out.SpentMilli += e.Milli
		}
	}
	return out
}

func (m *memBilling) setPlan(userID string, plan plans.ID, until *time.Time, now time.Time) (store.Account, store.CreditPeriod) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a := store.Account{UserID: userID, Plan: plan, PlanUntil: until}
	if plan == plans.Free {
		a.PlanUntil = nil
	}
	m.accounts[userID] = a
	if p, ok := m.periods[userID]; ok && p.EndsAt.After(now) {
		p.EndsAt = now
	}
	m.newPeriodLocked(userID, plan, now)
	return a, m.periodLocked(userID, now)
}

func (m *memBilling) charge(e store.CreditEntry, now time.Time) (store.CreditEntry, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, have := range m.entries {
		if have.Ref == e.Ref && have.RefID == e.RefID {
			return have, false
		}
	}
	p := m.periodLocked(e.UserID, now)
	m.seq++
	e.ID, e.PeriodID, e.CreatedAt = m.seq, p.ID, now
	m.entries = append(m.entries, e)
	return e, true
}

func (m *memBilling) entriesOf(userID string, limit int) []store.CreditEntry {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []store.CreditEntry
	for i := len(m.entries) - 1; i >= 0 && (limit <= 0 || len(out) < limit); i-- {
		if m.entries[i].UserID == userID {
			out = append(out, m.entries[i])
		}
	}
	return out
}

func (m *memBilling) spentSince(since time.Time, plan plans.ID) int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	var n int64
	for _, e := range m.entries {
		if !e.CreatedAt.Before(since) && (plan == "" || m.planOf[e.PeriodID] == plan) {
			n += e.Milli
		}
	}
	return n
}

package main

import (
	"context"
	"errors"
	"time"

	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// Billing in the evals: every customer is on Pro, the plan the full planner
// and builders serve, with credits that never run out. The evals judge the
// planner and the builders' work, not plans and credits
// (rak/docs/plans/plans-and-credits.md), which RAK's own tests hold.

var errNotKept = errors.New("evals: plans and credits are not kept in the evals")

func (s *memStore) Account(_ context.Context, userID string, now time.Time) (store.Account, error) {
	until := now.AddDate(1, 0, 0)
	return store.Account{UserID: userID, Plan: plans.Pro, PlanUntil: &until}, nil
}

func (s *memStore) CurrentPeriod(_ context.Context, userID string, now time.Time) (store.CreditPeriod, error) {
	return store.CreditPeriod{
		ID: "evals", UserID: userID, Plan: plans.Pro, StartsAt: now, EndsAt: now.AddDate(0, 1, 0),
		GrantedMilli: 1_000_000 * plans.MilliPerCredit,
	}, nil
}

func (s *memStore) Activate(context.Context, string, plans.Product, time.Time) (store.Account, store.CreditPeriod, error) {
	return store.Account{}, store.CreditPeriod{}, errNotKept
}

func (s *memStore) SetPlan(context.Context, string, plans.ID, *time.Time, time.Time) (store.Account, store.CreditPeriod, error) {
	return store.Account{}, store.CreditPeriod{}, errNotKept
}

func (s *memStore) Charge(_ context.Context, e store.CreditEntry, now time.Time) (store.CreditEntry, bool, error) {
	e.PeriodID, e.CreatedAt = "evals", now
	return e, true, nil
}

func (s *memStore) CreditEntries(context.Context, string, int) ([]store.CreditEntry, error) {
	return nil, nil
}

func (s *memStore) SpentSince(context.Context, time.Time, plans.ID) (int64, error) { return 0, nil }

func (s *memStore) AccountSummaries(context.Context, time.Time) ([]store.AccountSummary, error) {
	return nil, errNotKept
}

func (s *memStore) CreatePayment(context.Context, store.Payment) (store.Payment, error) {
	return store.Payment{}, errNotKept
}

func (s *memStore) PaymentByOrder(context.Context, string) (store.Payment, error) {
	return store.Payment{}, store.ErrNotFound
}

func (s *memStore) MarkPaymentPaid(context.Context, string, string, time.Time) (store.Payment, store.Account, bool, error) {
	return store.Payment{}, store.Account{}, false, errNotKept
}

func (s *memStore) MarkPaymentFailed(context.Context, string) error { return errNotKept }

func (s *memStore) PaymentsOf(context.Context, string) ([]store.Payment, error) { return nil, nil }

func (s *memStore) TestNumbers(context.Context, string) ([]store.TestNumber, error) { return nil, nil }

func (s *memStore) AddTestNumber(context.Context, store.TestNumber) (store.TestNumber, error) {
	return store.TestNumber{}, errNotKept
}

func (s *memStore) DeleteTestNumber(context.Context, string, string) error { return store.ErrNotFound }

func (s *memStore) SetConversationPlanner(_ context.Context, conversationID, planner string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.conversations[conversationID]
	if !ok {
		return store.ErrNotFound
	}
	c.Planner = planner
	s.conversations[conversationID] = c
	return nil
}

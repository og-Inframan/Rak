package store

import (
	"context"
	"errors"
	"time"

	"github.com/og-inframan/rak/api/internal/plans"
)

// The Postgres side of Billing (plans.go): track A of
// docs/plans/plans-and-credits.md writes it. Until then every method says
// so.

var errBillingNotYet = errors.New("store: plans and credits are not written yet")

func (p *Postgres) Account(ctx context.Context, userID string, now time.Time) (Account, error) {
	return Account{}, errBillingNotYet
}

func (p *Postgres) CurrentPeriod(ctx context.Context, userID string, now time.Time) (CreditPeriod, error) {
	return CreditPeriod{}, errBillingNotYet
}

func (p *Postgres) Activate(ctx context.Context, userID string, product plans.Product, now time.Time) (Account, CreditPeriod, error) {
	return Account{}, CreditPeriod{}, errBillingNotYet
}

func (p *Postgres) SetPlan(ctx context.Context, userID string, plan plans.ID, until *time.Time, now time.Time) (Account, CreditPeriod, error) {
	return Account{}, CreditPeriod{}, errBillingNotYet
}

func (p *Postgres) Charge(ctx context.Context, e CreditEntry, now time.Time) (CreditEntry, bool, error) {
	return CreditEntry{}, false, errBillingNotYet
}

func (p *Postgres) CreditEntries(ctx context.Context, userID string, limit int) ([]CreditEntry, error) {
	return nil, errBillingNotYet
}

func (p *Postgres) SpentSince(ctx context.Context, since time.Time, plan plans.ID) (int64, error) {
	return 0, errBillingNotYet
}

func (p *Postgres) AccountSummaries(ctx context.Context, now time.Time) ([]AccountSummary, error) {
	return nil, errBillingNotYet
}

func (p *Postgres) CreatePayment(ctx context.Context, pay Payment) (Payment, error) {
	return Payment{}, errBillingNotYet
}

func (p *Postgres) PaymentByOrder(ctx context.Context, orderID string) (Payment, error) {
	return Payment{}, errBillingNotYet
}

func (p *Postgres) MarkPaymentPaid(ctx context.Context, orderID, paymentID string, now time.Time) (Payment, Account, bool, error) {
	return Payment{}, Account{}, false, errBillingNotYet
}

func (p *Postgres) MarkPaymentFailed(ctx context.Context, orderID string) error {
	return errBillingNotYet
}

func (p *Postgres) PaymentsOf(ctx context.Context, userID string) ([]Payment, error) {
	return nil, errBillingNotYet
}

func (p *Postgres) TestNumbers(ctx context.Context, projectID string) ([]TestNumber, error) {
	return nil, errBillingNotYet
}

func (p *Postgres) AddTestNumber(ctx context.Context, n TestNumber) (TestNumber, error) {
	return TestNumber{}, errBillingNotYet
}

func (p *Postgres) DeleteTestNumber(ctx context.Context, projectID, phone string) error {
	return errBillingNotYet
}

func (p *Postgres) SetConversationPlanner(ctx context.Context, conversationID, planner string) error {
	return errBillingNotYet
}

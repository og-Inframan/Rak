package store

import (
	"context"
	"time"

	"github.com/og-inframan/rak/api/internal/plans"
)

// Plans and credits (docs/plans/plans-and-credits.md): each customer's plan,
// the credits it grants each month, what each piece of work was charged, the
// payments that buy a plan, and each app's test phone numbers.

// Account is a customer's plan.
type Account struct {
	UserID string   `json:"user_id"`
	Plan   plans.ID `json:"plan"`
	// PlanUntil is when a paid plan ends; nil on Free. Account reads a paid
	// plan whose PlanUntil has passed as Free.
	PlanUntil *time.Time `json:"plan_until,omitempty"`
}

// CreditPeriod is a month of an account's credits: granted at its start for
// the plan the account was on then, spent through it, and gone at its end.
type CreditPeriod struct {
	ID           string    `json:"id"`
	UserID       string    `json:"user_id"`
	Plan         plans.ID  `json:"plan"`
	StartsAt     time.Time `json:"starts_at"`
	EndsAt       time.Time `json:"ends_at"`
	GrantedMilli int64     `json:"granted_milli"`
	// SpentMilli is the sum of the period's entries: charges less refunds.
	SpentMilli int64 `json:"spent_milli"`
}

// BalanceMilli is what is left of the period's credits; below zero when the
// last piece of work cost more than was left.
func (p CreditPeriod) BalanceMilli() int64 { return p.GrantedMilli - p.SpentMilli }

// CreditRef is what a charge was for.
type CreditRef string

const (
	// RefPlannerTurn is one answer of the planner: RefID is the
	// conversation and the customer's message ("<conversation>/<message id>").
	RefPlannerTurn CreditRef = "planner_turn"
	// RefBuildRun is one run of a builder: RefID is the run's ID.
	RefBuildRun CreditRef = "build_run"
	// RefSMS is one sign-in code sent by SMS: RefID is the kit's code row.
	RefSMS CreditRef = "sms"
	// RefAdmin is credits an admin gave (Milli below zero) or took: RefID
	// is unique per adjustment.
	RefAdmin CreditRef = "admin"
)

// CreditEntry is one charge (or refund) in a period.
type CreditEntry struct {
	ID        int64  `json:"id"`
	UserID    string `json:"user_id"`
	PeriodID  string `json:"period_id"`
	ProjectID string `json:"project_id,omitempty"`
	// Milli is what it spent: above zero a charge, below zero a refund or
	// an admin's gift.
	Milli int64     `json:"milli"`
	Ref   CreditRef `json:"ref"`
	// RefID makes a charge once: a second Charge of the same Ref and RefID
	// changes nothing.
	RefID string `json:"ref_id"`
	// Note is what the customer reads: "Planning chat", "Building step 1".
	Note      string    `json:"note"`
	CreatedAt time.Time `json:"created_at"`
}

// PaymentStatus is where a payment is.
type PaymentStatus string

const (
	PaymentCreated PaymentStatus = "created" // an order made, not paid yet
	PaymentPaid    PaymentStatus = "paid"    // paid, and its product given
	PaymentFailed  PaymentStatus = "failed"
)

// Payment is one purchase of a product, through the payment gateway.
type Payment struct {
	ID      string          `json:"id"`
	UserID  string          `json:"user_id"`
	Product plans.ProductID `json:"product"`
	// AmountPaise is what was charged, GST included; GSTPaise is its GST.
	AmountPaise int64         `json:"amount_paise"`
	GSTPaise    int64         `json:"gst_paise"`
	Status      PaymentStatus `json:"status"`
	// OrderID is the gateway's order, unique; PaymentID its payment once
	// paid.
	OrderID   string     `json:"order_id"`
	PaymentID string     `json:"payment_id,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
	PaidAt    *time.Time `json:"paid_at,omitempty"`
}

// AccountSummary is one customer as RAK's admins see them.
type AccountSummary struct {
	User     User         `json:"user"`
	Account  Account      `json:"account"`
	Period   CreditPeriod `json:"period"`
	Projects int          `json:"projects"`
}

// TestNumber is a phone number an app's owner added, with a fixed sign-in
// code: phone sign-in on a plan without phone codes works for these alone,
// and no SMS is sent (docs/plans/plans-and-credits.md, Kit).
type TestNumber struct {
	ProjectID string `json:"project_id"`
	// Phone is the number as RAK Kit normalizes it (kit.NormalizePhone):
	// ten digits, with no country code.
	Phone string `json:"phone"`
	// CodeHash is kit.TestCodeHash of the code; the code itself is shown
	// once, as it is set, and kept nowhere.
	CodeHash  []byte    `json:"-"`
	CreatedAt time.Time `json:"created_at"`
}

// Billing is the part of Store that keeps plans, credits, payments and test
// numbers.
type Billing interface {
	// Account is the user's plan at now: Free for one that never paid, and
	// Free for one whose paid plan's PlanUntil is not after now.
	Account(ctx context.Context, userID string, now time.Time) (Account, error)
	// CurrentPeriod is the user's credit period that now falls in. When it
	// does not exist yet it is made, starting where the last one ended (or
	// at now, for a user with none) and a month long, and granted the
	// credits of the plan the account is on at its start. Periods missed
	// while nobody asked are not made: only the one now falls in.
	CurrentPeriod(ctx context.Context, userID string, now time.Time) (CreditPeriod, error)
	// Activate gives the user a product they paid for. On the plan already
	// and before its PlanUntil, PlanUntil moves on by the product's months
	// (30 days each) and the period is left as it is. Otherwise the plan
	// becomes the product's until now plus its months, the current period
	// ends at now, and a new one starts at now with the plan's credits.
	Activate(ctx context.Context, userID string, product plans.Product, now time.Time) (Account, CreditPeriod, error)
	// SetPlan is an admin's change of plan: as Activate's second case, with
	// until nil for Free.
	SetPlan(ctx context.Context, userID string, plan plans.ID, until *time.Time, now time.Time) (Account, CreditPeriod, error)
	// Charge adds an entry to the user's current period (made as
	// CurrentPeriod makes it). made is false, and the entry the one made
	// before, for a Ref and RefID charged already.
	Charge(ctx context.Context, e CreditEntry, now time.Time) (entry CreditEntry, made bool, err error)
	// CreditEntries is the user's newest entries, newest first.
	CreditEntries(ctx context.Context, userID string, limit int) ([]CreditEntry, error)
	// SpentSince is the milli-credits charged since, by every account whose
	// period was on plan (every plan for ""): what RAK's caps on its own
	// spending read.
	SpentSince(ctx context.Context, since time.Time, plan plans.ID) (int64, error)
	// AccountSummaries is every customer, newest first, each with their
	// current period (made as CurrentPeriod makes it).
	AccountSummaries(ctx context.Context, now time.Time) ([]AccountSummary, error)

	// CreatePayment keeps an order made at the gateway.
	CreatePayment(ctx context.Context, p Payment) (Payment, error)
	PaymentByOrder(ctx context.Context, orderID string) (Payment, error)
	// MarkPaymentPaid marks the order's payment paid and Activates its
	// product, in one transaction. made is false for a payment marked paid
	// before, which gives nothing again.
	MarkPaymentPaid(ctx context.Context, orderID, paymentID string, now time.Time) (p Payment, a Account, made bool, err error)
	MarkPaymentFailed(ctx context.Context, orderID string) error
	// PaymentsOf is the user's payments, newest first.
	PaymentsOf(ctx context.Context, userID string) ([]Payment, error)

	// TestNumbers is the project's test numbers, oldest first.
	TestNumbers(ctx context.Context, projectID string) ([]TestNumber, error)
	// AddTestNumber keeps a test number, or replaces the code of one the
	// project has.
	AddTestNumber(ctx context.Context, n TestNumber) (TestNumber, error)
	// DeleteTestNumber removes one; ErrNotFound for one the project does
	// not have.
	DeleteTestNumber(ctx context.Context, projectID, phone string) error

	// SetConversationPlanner records which planner a conversation is with:
	// "full", "lite" or "design". A conversation made before plans reads
	// "full".
	SetConversationPlanner(ctx context.Context, conversationID, planner string) error
}

// Planners a conversation can be with.
const (
	PlannerFull = "full"
	PlannerLite = "lite"
	// PlannerDesign is the designer: a design turn's conversation (the
	// customer's palette choice), on Opus, which RAK keeps for UI design.
	PlannerDesign = "design"
)

// KnownPlanner says a conversation can be with planner.
func KnownPlanner(planner string) bool {
	return planner == PlannerFull || planner == PlannerLite || planner == PlannerDesign
}

package kit

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// Plans and credits in the kit (docs/plans/plans-and-credits.md, Kit). An
// app is on its project's owner's plan. On a plan without phone codes a code
// goes to the owner's test numbers alone, and none is texted; on a paid plan
// each code texted is charged to the owner, and none is texted while the
// owner has no credits left. A test number is never texted, on any plan: its
// code is the one the owner set.

// Accounts reads a person's plan: store.Billing's Account.
type Accounts interface {
	// Account is the user's plan at now (store.Billing.Account).
	Account(ctx context.Context, userID string, now time.Time) (store.Account, error)
}

// Billing is what the kit needs of RAK's billing: an app owner's plan, what
// is left of their credits, and a charge for each code texted. store.Billing
// is one (store.Postgres among them), and so is the memory store the other
// tracks test against.
type Billing interface {
	Accounts
	// CurrentPeriod is the user's credits this month (store.Billing).
	CurrentPeriod(ctx context.Context, userID string, now time.Time) (store.CreditPeriod, error)
	// Charge adds one charge, once per Ref and RefID (store.Billing).
	Charge(ctx context.Context, e store.CreditEntry, now time.Time) (store.CreditEntry, bool, error)
}

// RAK's own billing is the kit's.
var _ Billing = store.Billing(nil)

// planLifetime is how long the directory keeps an owner's plan: a plan
// bought, given or lowered reaches the kit within it.
const planLifetime = time.Minute

// maxKeptPlans is the most owners' plans the directory keeps at once.
const maxKeptPlans = 10_000

// smsNote is what the owner reads of a code's charge.
const smsNote = "Sign-in code by SMS"

// planCache is the owners' plans, each kept a minute, or until its paid
// plan ends where that is sooner.
type planCache struct {
	accounts Accounts
	now      func() time.Time

	mu   sync.Mutex
	kept map[string]keptPlan
}

type keptPlan struct {
	plan  plans.Plan
	until time.Time
}

func newPlanCache(accounts Accounts, now func() time.Time) *planCache {
	if now == nil {
		now = time.Now
	}
	return &planCache{accounts: accounts, now: now, kept: map[string]keptPlan{}}
}

// planOf is the owner's plan. One that could not be read is not kept, and is
// an error: an app whose plan is not known is not given what a plan gives.
func (c *planCache) planOf(ctx context.Context, owner string) (plans.Plan, error) {
	now := c.now()
	c.mu.Lock()
	if k, ok := c.kept[owner]; ok && now.Before(k.until) {
		c.mu.Unlock()
		return k.plan, nil
	}
	c.mu.Unlock()

	a, err := c.accounts.Account(ctx, owner, now)
	if err != nil {
		return plans.Plan{}, fmt.Errorf("kit: the plan of the app's owner could not be read: %w", err)
	}
	p := plans.Of(a.Plan)
	until := now.Add(planLifetime)
	if a.Plan != plans.Free && a.PlanUntil != nil && a.PlanUntil.Before(until) {
		until = *a.PlanUntil
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.kept) >= maxKeptPlans {
		for k, v := range c.kept {
			if !now.Before(v.until) {
				delete(c.kept, k)
			}
		}
		if len(c.kept) >= maxKeptPlans {
			c.kept = map[string]keptPlan{}
		}
	}
	c.kept[owner] = keptPlan{plan: p, until: until}
	return p, nil
}

// TestNumber is one of an app's test numbers as the kit reads it
// (store.TestNumber): the hash of the code its owner set (TestCodeHash).
type TestNumber struct {
	CodeHash []byte
}

// TestNumbers reads the test numbers an app's owner added, which RAK's api
// keeps in project_test_numbers: each number as NormalizePhone gives it, its
// 10 digits.
type TestNumbers interface {
	// TestNumber is the app's test number for an Indian mobile number's 10
	// digits (normalizePhone's); ok false where the app has none.
	TestNumber(ctx context.Context, slug, digits string) (n TestNumber, ok bool, err error)
}

// testCodeMatches says whether code is the test number's: TestCodeHash of
// the app, the number's 10 digits and the code, under the kit's key secret,
// as RAK's api keeps it, compared in constant time.
func testCodeMatches(secret []byte, slug, digits string, n TestNumber, code string) bool {
	return hmac.Equal(TestCodeHash(secret, slug, digits, code), n.CodeHash)
}

// MemoryTestNumbers is TestNumbers in memory, for tests. Its zero value is
// ready.
type MemoryTestNumbers struct {
	mu      sync.Mutex
	numbers map[[2]string]TestNumber // by slug and the 10 digits
}

var _ TestNumbers = (*MemoryTestNumbers)(nil)

// Set adds a test number to the app, or replaces its code's hash: digits
// as RAK's api keeps them, NormalizePhone's.
func (m *MemoryTestNumbers) Set(slug, digits string, hash []byte) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.numbers == nil {
		m.numbers = map[[2]string]TestNumber{}
	}
	m.numbers[[2]string{slug, digits}] = TestNumber{CodeHash: append([]byte(nil), hash...)}
}

// Delete removes one of the app's test numbers.
func (m *MemoryTestNumbers) Delete(slug, digits string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.numbers, [2]string{slug, digits})
}

func (m *MemoryTestNumbers) TestNumber(_ context.Context, slug, digits string) (TestNumber, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n, ok := m.numbers[[2]string{slug, digits}]
	if !ok {
		return TestNumber{}, false, nil
	}
	n.CodeHash = append([]byte(nil), n.CodeHash...)
	return n, true, nil
}

// PostgresTestNumbers is TestNumbers in RAK's own database: the rows of
// project_test_numbers of the project the app is, by the number's 10 digits.
type PostgresTestNumbers struct {
	pool *pgxpool.Pool
}

// NewPostgresTestNumbers reads the test numbers of the database pool is of.
func NewPostgresTestNumbers(pool *pgxpool.Pool) *PostgresTestNumbers {
	return &PostgresTestNumbers{pool: pool}
}

func (p *PostgresTestNumbers) TestNumber(ctx context.Context, slug, digits string) (TestNumber, bool, error) {
	var n TestNumber
	err := p.pool.QueryRow(ctx, `
		SELECT t.code_hash FROM project_test_numbers t
		JOIN projects p ON p.id = t.project_id
		WHERE p.slug = $1 AND t.phone = $2`,
		slug, digits).Scan(&n.CodeHash)
	if errors.Is(err, pgx.ErrNoRows) {
		return TestNumber{}, false, nil
	}
	if err != nil {
		return TestNumber{}, false, fmt.Errorf("kit: the test numbers of %q could not be read: %w", slug, err)
	}
	return n, true, nil
}

// smsCharge is the charge of one code texted for the app: one SMS, at
// RAK_SMS_PAISE, to its owner, once for the code's row.
func (s *Server) smsCharge(app App, codeID string) store.CreditEntry {
	return store.CreditEntry{
		UserID:    app.Owner,
		ProjectID: app.ProjectID,
		Milli:     s.cfg.Rates.MilliOfPaise(s.cfg.Rates.SMSPaise),
		Ref:       store.RefSMS,
		RefID:     codeID,
		Note:      smsNote,
	}
}

// newCodeID is a code row's ID, a random UUID: what the code's charge is
// made once for.
func newCodeID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

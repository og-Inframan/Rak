package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/og-inframan/rak/api/internal/plans"
)

// The Postgres side of Billing (plans.go; docs/plans/plans-and-credits.md,
// Store).
//
// What changes a customer's plan or periods takes their users row first
// (lockUser), so two replicas never make two periods, or give one payment
// twice: Activate, SetPlan, MarkPaymentPaid, Charge, and CurrentPeriod when
// it has to make a period. A period that already holds now is read with no
// lock.

// planMonth is the length of a month a product buys: 30 days.
const planMonth = 30 * 24 * time.Hour

// dbTime is t as the database keeps it, to the microsecond, in UTC: what is
// compared and returned is what was stored.
func dbTime(t time.Time) time.Time { return t.UTC().Truncate(time.Microsecond) }

// nextMonth is a period's end from its start: a month on, in UTC.
func nextMonth(t time.Time) time.Time { return t.UTC().AddDate(0, 1, 0) }

// grantOf is the milli-credits a period on plan is granted.
func grantOf(plan plans.ID) int64 { return plans.Of(plan).MonthlyCredits * plans.MilliPerCredit }

// accountAt is the account a users row reads as at now: a paid plan whose
// end is not after now, or that has none, is Free.
func accountAt(userID, plan string, until *time.Time, now time.Time) Account {
	if plans.ID(plan) == plans.Free || !plans.Known(plans.ID(plan)) || until == nil || !until.After(now) {
		return Account{UserID: userID, Plan: plans.Free}
	}
	u := *until
	return Account{UserID: userID, Plan: plans.ID(plan), PlanUntil: &u}
}

// db is what a pool and a transaction both are.
type db interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// lockUser takes the user's row for the transaction and reads their plan as
// it is stored; ErrNotFound for no user.
func lockUser(ctx context.Context, tx pgx.Tx, userID string) (plan string, until *time.Time, err error) {
	err = tx.QueryRow(ctx, "SELECT plan, plan_until FROM users WHERE id = $1 FOR UPDATE", userID).Scan(&plan, &until)
	return plan, until, mapErr(err)
}

// ---- Accounts and periods ----

func (p *Postgres) Account(ctx context.Context, userID string, now time.Time) (Account, error) {
	if !isID(userID) {
		return Account{}, ErrNotFound
	}
	var plan string
	var until *time.Time
	if err := p.pool.QueryRow(ctx, "SELECT plan, plan_until FROM users WHERE id = $1", userID).Scan(&plan, &until); err != nil {
		return Account{}, mapErr(err)
	}
	return accountAt(userID, plan, until, now), nil
}

// periodCols reads a period with what its entries spent.
const periodCols = `cp.id::text, cp.user_id::text, cp.plan, cp.starts_at, cp.ends_at, cp.granted_milli,
	COALESCE((SELECT sum(e.milli) FROM credit_entries e WHERE e.period_id = cp.id), 0)::bigint`

func scanPeriod(row pgx.Row) (CreditPeriod, error) {
	var c CreditPeriod
	var plan string
	err := row.Scan(&c.ID, &c.UserID, &plan, &c.StartsAt, &c.EndsAt, &c.GrantedMilli, &c.SpentMilli)
	c.Plan = plans.ID(plan)
	return c, mapErr(err)
}

// latestPeriod is the user's period that starts last; ok false for none.
func latestPeriod(ctx context.Context, q db, userID string) (CreditPeriod, bool, error) {
	c, err := scanPeriod(q.QueryRow(ctx, "SELECT "+periodCols+` FROM credit_periods cp
		WHERE cp.user_id = $1 ORDER BY cp.starts_at DESC LIMIT 1`, userID))
	if errors.Is(err, ErrNotFound) {
		return CreditPeriod{}, false, nil
	}
	return c, err == nil, err
}

func periodByID(ctx context.Context, q db, id string) (CreditPeriod, error) {
	return scanPeriod(q.QueryRow(ctx, "SELECT "+periodCols+" FROM credit_periods cp WHERE cp.id = $1", id))
}

// holds says whether last is the period of now. A period that starts after
// now is one another replica made with a clock a little ahead, and is the
// current one all the same.
func holds(last CreditPeriod, now time.Time) bool { return now.Before(last.EndsAt) }

// periodLocked is the user's period of now, made where there is none, for a
// transaction holding the user's row (lockUser, which read plan and until).
// It starts where the last ended, moved on by whole months so that it holds
// now (the months missed while nobody asked are not made), or at now for a
// user with none, and is granted the plan the account is on at its start.
func periodLocked(ctx context.Context, tx pgx.Tx, userID, plan string, until *time.Time, now time.Time) (CreditPeriod, error) {
	last, ok, err := latestPeriod(ctx, tx, userID)
	if err != nil {
		return CreditPeriod{}, err
	}
	if ok && holds(last, now) {
		return last, nil
	}
	start := now
	if ok {
		start = last.EndsAt.UTC()
		for !now.Before(nextMonth(start)) {
			start = nextMonth(start)
		}
	}
	a := accountAt(userID, plan, until, start)
	var id string
	err = tx.QueryRow(ctx, `INSERT INTO credit_periods (id, user_id, plan, starts_at, ends_at, granted_milli)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (user_id, starts_at) DO NOTHING RETURNING id::text`,
		newID(), userID, string(a.Plan), start, nextMonth(start), grantOf(a.Plan)).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		// Made already: the period of that start is the one there is.
		return scanPeriod(tx.QueryRow(ctx, "SELECT "+periodCols+` FROM credit_periods cp
			WHERE cp.user_id = $1 AND cp.starts_at = $2`, userID, start))
	}
	if err != nil {
		return CreditPeriod{}, mapErr(err)
	}
	return periodByID(ctx, tx, id)
}

// periodTx is periodLocked with the user's row taken first.
func periodTx(ctx context.Context, tx pgx.Tx, userID string, now time.Time) (CreditPeriod, error) {
	plan, until, err := lockUser(ctx, tx, userID)
	if err != nil {
		return CreditPeriod{}, err
	}
	return periodLocked(ctx, tx, userID, plan, until, now)
}

// CurrentPeriod reads the period of now with no lock, and only where there
// is none takes the user's row to make it: of two readers making one, the
// second finds the first's once it has the row.
func (p *Postgres) CurrentPeriod(ctx context.Context, userID string, now time.Time) (CreditPeriod, error) {
	if !isID(userID) {
		return CreditPeriod{}, ErrNotFound
	}
	now = dbTime(now)
	last, ok, err := latestPeriod(ctx, p.pool, userID)
	if err != nil {
		return CreditPeriod{}, err
	}
	if ok && holds(last, now) {
		return last, nil
	}
	var out CreditPeriod
	err = p.inTx(ctx, func(tx pgx.Tx) error {
		out, err = periodTx(ctx, tx, userID, now)
		return err
	})
	return out, err
}

// inTx runs f in a transaction, committed where f returns nil.
func (p *Postgres) inTx(ctx context.Context, f func(pgx.Tx) error) error {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if err := f(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// newPlanLocked puts the user on plan until until (nil on Free), ends the
// period of now at now, and starts one at now with the plan's credits, for a
// transaction holding the user's row. A period that starts at now (or after
// it, made by a clock ahead) is the new one: its entries are kept in it.
func newPlanLocked(ctx context.Context, tx pgx.Tx, userID string, plan plans.ID, until *time.Time, now time.Time) (Account, CreditPeriod, error) {
	if plan == plans.Free {
		until = nil
	}
	if until != nil {
		u := dbTime(*until)
		until = &u
	}
	if _, err := tx.Exec(ctx, "UPDATE users SET plan = $2, plan_until = $3 WHERE id = $1", userID, string(plan), until); err != nil {
		return Account{}, CreditPeriod{}, mapErr(err)
	}
	var id string
	if err := tx.QueryRow(ctx, `INSERT INTO credit_periods (id, user_id, plan, starts_at, ends_at, granted_milli)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (user_id, starts_at) DO UPDATE
			SET plan = EXCLUDED.plan, ends_at = EXCLUDED.ends_at, granted_milli = EXCLUDED.granted_milli
		RETURNING id::text`,
		newID(), userID, string(plan), now, nextMonth(now), grantOf(plan)).Scan(&id); err != nil {
		return Account{}, CreditPeriod{}, mapErr(err)
	}
	if _, err := tx.Exec(ctx, `UPDATE credit_entries SET period_id = $3
		WHERE period_id IN (SELECT id FROM credit_periods WHERE user_id = $1 AND starts_at > $2)`, userID, now, id); err != nil {
		return Account{}, CreditPeriod{}, err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM credit_periods WHERE user_id = $1 AND starts_at > $2", userID, now); err != nil {
		return Account{}, CreditPeriod{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE credit_periods SET ends_at = $2
		WHERE user_id = $1 AND starts_at < $2 AND ends_at > $2`, userID, now); err != nil {
		return Account{}, CreditPeriod{}, err
	}
	c, err := periodByID(ctx, tx, id)
	if err != nil {
		return Account{}, CreditPeriod{}, err
	}
	return accountAt(userID, string(plan), until, now), c, nil
}

// activateLocked is Activate for a transaction holding the user's row.
func activateLocked(ctx context.Context, tx pgx.Tx, userID, plan string, until *time.Time, product plans.Product, now time.Time) (Account, CreditPeriod, error) {
	a := accountAt(userID, plan, until, now)
	add := time.Duration(product.Months) * planMonth
	if a.Plan == product.Plan && a.PlanUntil != nil && a.PlanUntil.After(now) {
		later := dbTime(a.PlanUntil.Add(add))
		if _, err := tx.Exec(ctx, "UPDATE users SET plan_until = $2 WHERE id = $1", userID, later); err != nil {
			return Account{}, CreditPeriod{}, mapErr(err)
		}
		c, err := periodLocked(ctx, tx, userID, plan, &later, now)
		if err != nil {
			return Account{}, CreditPeriod{}, err
		}
		a.PlanUntil = &later
		return a, c, nil
	}
	end := now.Add(add)
	return newPlanLocked(ctx, tx, userID, product.Plan, &end, now)
}

func checkProduct(product plans.Product) error {
	if have, ok := plans.ProductOf(product.ID); !ok || have.Plan != product.Plan || product.Months <= 0 {
		return fmt.Errorf("store: no product %q", product.ID)
	}
	return nil
}

func (p *Postgres) Activate(ctx context.Context, userID string, product plans.Product, now time.Time) (Account, CreditPeriod, error) {
	if !isID(userID) {
		return Account{}, CreditPeriod{}, ErrNotFound
	}
	if err := checkProduct(product); err != nil {
		return Account{}, CreditPeriod{}, err
	}
	now = dbTime(now)
	var a Account
	var c CreditPeriod
	err := p.inTx(ctx, func(tx pgx.Tx) error {
		plan, until, err := lockUser(ctx, tx, userID)
		if err != nil {
			return err
		}
		a, c, err = activateLocked(ctx, tx, userID, plan, until, product, now)
		return err
	})
	return a, c, err
}

func (p *Postgres) SetPlan(ctx context.Context, userID string, plan plans.ID, until *time.Time, now time.Time) (Account, CreditPeriod, error) {
	if !isID(userID) {
		return Account{}, CreditPeriod{}, ErrNotFound
	}
	if !plans.Known(plan) {
		return Account{}, CreditPeriod{}, fmt.Errorf("store: no plan %q", plan)
	}
	now = dbTime(now)
	if plan != plans.Free && (until == nil || !until.After(now)) {
		return Account{}, CreditPeriod{}, fmt.Errorf("store: the %s plan needs an end after now", plan)
	}
	var a Account
	var c CreditPeriod
	err := p.inTx(ctx, func(tx pgx.Tx) error {
		if _, _, err := lockUser(ctx, tx, userID); err != nil {
			return err
		}
		var err error
		a, c, err = newPlanLocked(ctx, tx, userID, plan, until, now)
		return err
	})
	return a, c, err
}

// ---- Charges ----

const entryCols = `id, user_id::text, period_id::text, COALESCE(project_id::text, ''), milli, ref, ref_id, note, created_at`

func scanEntry(row pgx.Row) (CreditEntry, error) {
	var e CreditEntry
	var ref string
	err := row.Scan(&e.ID, &e.UserID, &e.PeriodID, &e.ProjectID, &e.Milli, &ref, &e.RefID, &e.Note, &e.CreatedAt)
	e.Ref = CreditRef(ref)
	return e, mapErr(err)
}

func validRef(r CreditRef) bool {
	switch r {
	case RefPlannerTurn, RefBuildRun, RefSMS, RefAdmin:
		return true
	}
	return false
}

func entryByRef(ctx context.Context, q db, ref CreditRef, refID string) (CreditEntry, error) {
	return scanEntry(q.QueryRow(ctx, "SELECT "+entryCols+" FROM credit_entries WHERE ref = $1 AND ref_id = $2", string(ref), refID))
}

// Charge keeps the entry in the period of now, made as CurrentPeriod makes
// it, holding the user's row so a plan changing at the same moment does not
// move the period under it. A project the entry names that is not there is
// kept as none: the charge stands.
func (p *Postgres) Charge(ctx context.Context, e CreditEntry, now time.Time) (CreditEntry, bool, error) {
	if !validRef(e.Ref) || e.RefID == "" {
		return CreditEntry{}, false, errors.New("store: a charge needs its ref")
	}
	if !isID(e.UserID) || (e.ProjectID != "" && !isID(e.ProjectID)) {
		return CreditEntry{}, false, ErrNotFound
	}
	if have, err := entryByRef(ctx, p.pool, e.Ref, e.RefID); err == nil {
		return have, false, nil
	} else if !errors.Is(err, ErrNotFound) {
		return CreditEntry{}, false, err
	}
	now = dbTime(now)
	var out CreditEntry
	made := false
	err := p.inTx(ctx, func(tx pgx.Tx) error {
		c, err := periodTx(ctx, tx, e.UserID, now)
		if err != nil {
			return err
		}
		out, err = scanEntry(tx.QueryRow(ctx, `INSERT INTO credit_entries
			(user_id, period_id, project_id, milli, ref, ref_id, note, created_at)
			VALUES ($1, $2, (SELECT id FROM projects WHERE id = $3::uuid), $4, $5, $6, $7, $8)
			ON CONFLICT (ref, ref_id) DO NOTHING RETURNING `+entryCols,
			e.UserID, c.ID, nullID(e.ProjectID), e.Milli, string(e.Ref), e.RefID, e.Note, now))
		if errors.Is(err, ErrNotFound) && !isFKErr(err) {
			// Charged by another at the same moment.
			out, err = entryByRef(ctx, tx, e.Ref, e.RefID)
			return err
		}
		made = err == nil
		return err
	})
	if err != nil {
		return CreditEntry{}, false, err
	}
	return out, made, nil
}

func (p *Postgres) CreditEntries(ctx context.Context, userID string, limit int) ([]CreditEntry, error) {
	if !isID(userID) {
		return []CreditEntry{}, nil
	}
	var lim any
	if limit > 0 {
		lim = limit
	}
	rows, err := p.pool.Query(ctx, "SELECT "+entryCols+" FROM credit_entries WHERE user_id = $1 ORDER BY id DESC LIMIT $2", userID, lim)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CreditEntry{}
	for rows.Next() {
		e, err := scanEntry(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// SpentSince counts each entry by the plan of the period it went into.
func (p *Postgres) SpentSince(ctx context.Context, since time.Time, plan plans.ID) (int64, error) {
	var n int64
	err := p.pool.QueryRow(ctx, `SELECT COALESCE(sum(e.milli), 0)::bigint
		FROM credit_entries e JOIN credit_periods cp ON cp.id = e.period_id
		WHERE e.created_at >= $1 AND ($2 = '' OR cp.plan = $2)`, since, string(plan)).Scan(&n)
	return n, err
}

// AccountSummaries reads every customer with their newest period in one
// query, and makes the period of now only for those who have none.
func (p *Postgres) AccountSummaries(ctx context.Context, now time.Time) ([]AccountSummary, error) {
	now = dbTime(now)
	rows, err := p.pool.Query(ctx, `SELECT u.id::text, u.email, u.name, u.google_sub, u.created_at, u.plan, u.plan_until,
		(SELECT count(*) FROM projects pr WHERE pr.user_id = u.id),
		cp.id::text, cp.plan, cp.starts_at, cp.ends_at, cp.granted_milli,
		COALESCE((SELECT sum(e.milli) FROM credit_entries e WHERE e.period_id = cp.id), 0)::bigint
		FROM users u LEFT JOIN LATERAL (
			SELECT * FROM credit_periods c WHERE c.user_id = u.id ORDER BY c.starts_at DESC LIMIT 1
		) cp ON true
		ORDER BY u.created_at DESC, u.id DESC`)
	if err != nil {
		return nil, err
	}
	out := []AccountSummary{}
	for rows.Next() {
		var s AccountSummary
		var plan string
		var until *time.Time
		var pid, pplan *string
		var starts, ends *time.Time
		var granted *int64
		var spent int64
		if err := rows.Scan(&s.User.ID, &s.User.Email, &s.User.Name, &s.User.GoogleSub, &s.User.CreatedAt, &plan, &until,
			&s.Projects, &pid, &pplan, &starts, &ends, &granted, &spent); err != nil {
			rows.Close()
			return nil, err
		}
		s.Account = accountAt(s.User.ID, plan, until, now)
		if pid != nil {
			s.Period = CreditPeriod{ID: *pid, UserID: s.User.ID, Plan: plans.ID(*pplan), StartsAt: *starts, EndsAt: *ends,
				GrantedMilli: *granted, SpentMilli: spent}
		}
		out = append(out, s)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].Period.ID != "" && holds(out[i].Period, now) {
			continue
		}
		c, err := p.CurrentPeriod(ctx, out[i].User.ID, now)
		if err != nil {
			return nil, err
		}
		out[i].Period = c
	}
	return out, nil
}

// ---- Payments ----

const paymentCols = `id::text, user_id::text, product, amount_paise, gst_paise, status, order_id, payment_id, created_at, paid_at`

func scanPayment(row pgx.Row) (Payment, error) {
	var pay Payment
	var product, status string
	err := row.Scan(&pay.ID, &pay.UserID, &product, &pay.AmountPaise, &pay.GSTPaise, &status, &pay.OrderID, &pay.PaymentID,
		&pay.CreatedAt, &pay.PaidAt)
	pay.Product, pay.Status = plans.ProductID(product), PaymentStatus(status)
	return pay, mapErr(err)
}

func (p *Postgres) CreatePayment(ctx context.Context, pay Payment) (Payment, error) {
	if !isID(pay.UserID) {
		return Payment{}, ErrNotFound
	}
	if pay.OrderID == "" {
		return Payment{}, errors.New("store: a payment needs its order")
	}
	if _, ok := plans.ProductOf(pay.Product); !ok {
		return Payment{}, fmt.Errorf("store: no product %q", pay.Product)
	}
	if pay.AmountPaise <= 0 || pay.GSTPaise < 0 {
		return Payment{}, errors.New("store: a payment needs its amount")
	}
	return scanPayment(p.pool.QueryRow(ctx, `INSERT INTO payments (id, user_id, product, amount_paise, gst_paise, order_id)
		VALUES ($1, $2, $3, $4, $5, $6) RETURNING `+paymentCols,
		newID(), pay.UserID, string(pay.Product), pay.AmountPaise, pay.GSTPaise, pay.OrderID))
}

func (p *Postgres) PaymentByOrder(ctx context.Context, orderID string) (Payment, error) {
	if orderID == "" {
		return Payment{}, ErrNotFound
	}
	return scanPayment(p.pool.QueryRow(ctx, "SELECT "+paymentCols+" FROM payments WHERE order_id = $1", orderID))
}

// MarkPaymentPaid takes the payer's row, then the payment's, so two at once
// (the browser's verify and the gateway's webhook) give the product once. An
// order marked failed is paid all the same: a later attempt on it succeeded.
func (p *Postgres) MarkPaymentPaid(ctx context.Context, orderID, paymentID string, now time.Time) (Payment, Account, bool, error) {
	first, err := p.PaymentByOrder(ctx, orderID)
	if err != nil {
		return Payment{}, Account{}, false, err
	}
	now = dbTime(now)
	var pay Payment
	var a Account
	made := false
	err = p.inTx(ctx, func(tx pgx.Tx) error {
		plan, until, err := lockUser(ctx, tx, first.UserID)
		if err != nil {
			return err
		}
		pay, err = scanPayment(tx.QueryRow(ctx, "SELECT "+paymentCols+" FROM payments WHERE order_id = $1 FOR UPDATE", orderID))
		if err != nil {
			return err
		}
		if pay.Status == PaymentPaid {
			a = accountAt(pay.UserID, plan, until, now)
			return nil
		}
		product, ok := plans.ProductOf(pay.Product)
		if !ok {
			return fmt.Errorf("store: no product %q", pay.Product)
		}
		if a, _, err = activateLocked(ctx, tx, pay.UserID, plan, until, product, now); err != nil {
			return err
		}
		pay, err = scanPayment(tx.QueryRow(ctx, `UPDATE payments SET status = 'paid', payment_id = $2, paid_at = $3
			WHERE order_id = $1 RETURNING `+paymentCols, orderID, paymentID, now))
		made = err == nil
		return err
	})
	if err != nil {
		return Payment{}, Account{}, false, err
	}
	return pay, a, made, nil
}

// MarkPaymentFailed marks an order not paid yet failed; a paid one stays
// paid, since the gateway can tell of a failed attempt after a captured one.
func (p *Postgres) MarkPaymentFailed(ctx context.Context, orderID string) error {
	var id string
	err := p.pool.QueryRow(ctx, `UPDATE payments SET status = CASE WHEN status = 'created' THEN 'failed' ELSE status END
		WHERE order_id = $1 RETURNING id::text`, orderID).Scan(&id)
	return mapErr(err)
}

func (p *Postgres) PaymentsOf(ctx context.Context, userID string) ([]Payment, error) {
	if !isID(userID) {
		return []Payment{}, nil
	}
	rows, err := p.pool.Query(ctx, "SELECT "+paymentCols+" FROM payments WHERE user_id = $1 ORDER BY created_at DESC, id DESC", userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Payment{}
	for rows.Next() {
		pay, err := scanPayment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, pay)
	}
	return out, rows.Err()
}

// ---- Test numbers ----

const testNumberCols = `project_id::text, phone, code_hash, created_at`

func scanTestNumber(row pgx.Row) (TestNumber, error) {
	var n TestNumber
	err := row.Scan(&n.ProjectID, &n.Phone, &n.CodeHash, &n.CreatedAt)
	return n, mapErr(err)
}

func (p *Postgres) TestNumbers(ctx context.Context, projectID string) ([]TestNumber, error) {
	if !isID(projectID) {
		return []TestNumber{}, nil
	}
	rows, err := p.pool.Query(ctx, "SELECT "+testNumberCols+` FROM project_test_numbers
		WHERE project_id = $1 ORDER BY created_at, phone`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TestNumber{}
	for rows.Next() {
		n, err := scanTestNumber(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// checkTestNumber refuses a number the table would: digits, 8 to 15 of
// them, and a code's hash.
func checkTestNumber(n TestNumber) error {
	if !isID(n.ProjectID) {
		return ErrNotFound
	}
	if len(n.Phone) < 8 || len(n.Phone) > 15 {
		return fmt.Errorf("store: %q is no phone number", n.Phone)
	}
	for i := 0; i < len(n.Phone); i++ {
		if n.Phone[i] < '0' || n.Phone[i] > '9' {
			return fmt.Errorf("store: %q is no phone number", n.Phone)
		}
	}
	if len(n.CodeHash) == 0 {
		return errors.New("store: a test number needs its code")
	}
	return nil
}

func upsertTestNumber(ctx context.Context, q db, n TestNumber) (TestNumber, error) {
	return scanTestNumber(q.QueryRow(ctx, `INSERT INTO project_test_numbers (project_id, phone, code_hash) VALUES ($1, $2, $3)
		ON CONFLICT (project_id, phone) DO UPDATE SET code_hash = EXCLUDED.code_hash
		RETURNING `+testNumberCols, n.ProjectID, n.Phone, n.CodeHash))
}

// AddTestNumber keeps the number; one the project has keeps when it was
// added, with the new code.
func (p *Postgres) AddTestNumber(ctx context.Context, n TestNumber) (TestNumber, error) {
	if err := checkTestNumber(n); err != nil {
		return TestNumber{}, err
	}
	return upsertTestNumber(ctx, p.pool, n)
}

// AddTestNumberWithin is AddTestNumber refused with ErrLimit where the
// number is new and the project has max already, counted and kept holding
// the project's row so two at once cannot pass it. A number the project has
// is given its new code whatever the count.
func (p *Postgres) AddTestNumberWithin(ctx context.Context, n TestNumber, max int) (TestNumber, error) {
	if err := checkTestNumber(n); err != nil {
		return TestNumber{}, err
	}
	var out TestNumber
	err := p.inTx(ctx, func(tx pgx.Tx) error {
		if _, err := lockProject(ctx, tx, n.ProjectID); err != nil {
			return err
		}
		var have bool
		var count int
		if err := tx.QueryRow(ctx, `SELECT bool_or(phone = $2) IS TRUE, count(*) FROM project_test_numbers
			WHERE project_id = $1`, n.ProjectID, n.Phone).Scan(&have, &count); err != nil {
			return err
		}
		if !have && count >= max {
			return ErrLimit
		}
		var err error
		out, err = upsertTestNumber(ctx, tx, n)
		return err
	})
	return out, err
}

func (p *Postgres) DeleteTestNumber(ctx context.Context, projectID, phone string) error {
	if !isID(projectID) {
		return ErrNotFound
	}
	var got string
	err := p.pool.QueryRow(ctx, "DELETE FROM project_test_numbers WHERE project_id = $1 AND phone = $2 RETURNING phone",
		projectID, phone).Scan(&got)
	return mapErr(err)
}

// ---- Conversations ----

func (p *Postgres) SetConversationPlanner(ctx context.Context, conversationID, planner string) error {
	if planner != PlannerFull && planner != PlannerLite {
		return fmt.Errorf("store: no planner %q", planner)
	}
	if conversationID == "" {
		return ErrNotFound
	}
	var id string
	err := p.pool.QueryRow(ctx, "UPDATE conversations SET planner = $2 WHERE id = $1 RETURNING id", conversationID, planner).Scan(&id)
	return mapErr(err)
}

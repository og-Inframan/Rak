package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/og-inframan/rak/api/internal/plans"
)

// The admin console's reads and its audit log (admin.go). Every list is one
// statement for its page and one for its count, whatever the page holds:
// what each row needs of other tables is read in the same statement.

var _ Admin = (*Postgres)(nil)

// allTime is the start of a period that is all time: before RAK.
var allTime = time.Unix(0, 0).UTC()

// sinceOr is t as the database keeps it, or allTime for none.
func sinceOr(t time.Time) time.Time {
	if t.IsZero() {
		return allTime
	}
	return dbTime(t)
}

// likeArg is a search as ILIKE matches it anywhere ("%rosa%"), its own % _
// and \ matched as themselves; "" for no search.
func likeArg(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(s) + "%"
}

// planWhere holds an account (u) to plan $p at $now, as accountAt reads its
// row: Free is Free or a paid plan that has ended; a paid plan is one that
// has not. "" is any plan.
func planWhere(p, now string) string {
	return `(` + p + ` = '' OR (` + p + ` = 'free' AND (u.plan = 'free' OR u.plan_until IS NULL OR u.plan_until <= ` + now + `))
		OR (` + p + ` <> 'free' AND u.plan = ` + p + ` AND u.plan_until > ` + now + `))`
}

// lastSeen is when RAK last saw account u: a sign-in, a message of theirs,
// a project's page in front of them.
const lastSeen = `GREATEST(
	(SELECT max(s.created_at) FROM sessions s WHERE s.user_id = u.id),
	(SELECT m.created_at FROM messages m WHERE m.user_id = u.id AND m.role = 'user' ORDER BY m.created_at DESC LIMIT 1),
	(SELECT max(pp.visible_at) FROM project_presence pp WHERE pp.user_id = u.id))`

// adminAccountCols reads an account (u) with its projects, its apps (each
// project's main app and its others: what a plan's limit counts), its newest
// period (cp, a LATERAL join) and what that spent, and when it was last
// seen; the column after them is the spending the list sorts by.
const adminAccountCols = `u.id::text, u.email, u.name, u.google_sub, u.created_at, u.plan, u.plan_until,
	(SELECT count(*) FROM projects pr WHERE pr.user_id = u.id),
	(SELECT count(*) FROM apps ap JOIN projects pr ON pr.id = ap.project_id WHERE pr.user_id = u.id),
	cp.id::text, cp.plan, cp.starts_at, cp.ends_at, cp.granted_milli,
	COALESCE((SELECT sum(e.milli) FROM credit_entries e WHERE e.period_id = cp.id), 0)::bigint,
	` + lastSeen

const newestPeriod = ` LEFT JOIN LATERAL (
	SELECT c.id, c.plan, c.starts_at, c.ends_at, c.granted_milli FROM credit_periods c
	WHERE c.user_id = u.id ORDER BY c.starts_at DESC LIMIT 1) cp ON true`

// spentSince is what account u's work was charged since $5, less refunds;
// an admin's gift or take is no spending.
const spentSince = `COALESCE((SELECT sum(e.milli) FROM credit_entries e
	WHERE e.user_id = u.id AND e.ref <> 'admin' AND e.created_at >= $5), 0)::bigint`

func scanAdminAccount(row pgx.Row, now time.Time) (AdminAccount, error) {
	var a AdminAccount
	var plan string
	var until *time.Time
	var pid, pplan *string
	var starts, ends *time.Time
	var granted *int64
	var spent int64
	err := row.Scan(&a.User.ID, &a.User.Email, &a.User.Name, &a.User.GoogleSub, &a.User.CreatedAt, &plan, &until,
		&a.Projects, &a.Apps, &pid, &pplan, &starts, &ends, &granted, &spent, &a.LastSeenAt, &a.SpentMilli)
	if err != nil {
		return AdminAccount{}, mapErr(err)
	}
	a.Account = accountAt(a.User.ID, plan, until, now)
	if pid != nil {
		a.Period = CreditPeriod{ID: *pid, UserID: a.User.ID, Plan: plans.ID(*pplan), StartsAt: *starts, EndsAt: *ends,
			GrantedMilli: *granted, SpentMilli: spent}
		a.PeriodOpen = !now.Before(a.Period.StartsAt) && holds(a.Period, now)
	}
	return a, nil
}

// AdminAccounts reads the page's accounts first, by the list's order, and
// only then what each shows: the rest of the accounts cost a row each of
// the order alone.
func (p *Postgres) AdminAccounts(ctx context.Context, q AccountQuery, now time.Time) ([]AdminAccount, int, error) {
	now = dbTime(now)
	limit, offset := q.Page.norm()
	var since any
	if !q.Since.IsZero() {
		since = dbTime(q.Since)
	}
	where := `($1 = '' OR u.email ILIKE $1 OR u.name ILIKE $1) AND ` + planWhere("$2", "$3") + `
		AND ($4::timestamptz IS NULL OR u.created_at >= $4)`
	args := []any{likeArg(q.Search), string(q.Plan), now, since}
	var total int
	if err := p.pool.QueryRow(ctx, "SELECT count(*) FROM users u WHERE "+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	page := `SELECT u.id, u.created_at FROM users u WHERE ` + where + `
		ORDER BY u.created_at DESC, u.id DESC LIMIT $6 OFFSET $7`
	spent, order := spentSince, `u.created_at DESC, u.id DESC`
	if q.Sort == "spent" {
		page = `SELECT id, created_at, spent FROM (SELECT u.id, u.created_at, ` + spentSince + ` AS spent
			FROM users u WHERE ` + where + `) s ORDER BY spent DESC, created_at DESC, id DESC LIMIT $6 OFFSET $7`
		spent, order = `page.spent`, `page.spent DESC, u.created_at DESC, u.id DESC`
	}
	rows, err := p.pool.Query(ctx, `WITH page AS (`+page+`)
		SELECT `+adminAccountCols+`, `+spent+` FROM page JOIN users u ON u.id = page.id`+newestPeriod+`
		ORDER BY `+order, append(args, sinceOr(q.SpentSince), limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []AdminAccount{}
	for rows.Next() {
		a, err := scanAdminAccount(rows, now)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, a)
	}
	return out, total, rows.Err()
}

func (p *Postgres) AdminAccount(ctx context.Context, userID string, now time.Time) (AdminAccount, error) {
	if !isID(userID) {
		return AdminAccount{}, ErrNotFound
	}
	now = dbTime(now)
	// The list's spending column is the period's admin entries here.
	a, err := scanAdminAccount(p.pool.QueryRow(ctx, `SELECT `+adminAccountCols+`,
		COALESCE((SELECT sum(e.milli) FROM credit_entries e WHERE e.period_id = cp.id AND e.ref = 'admin'), 0)::bigint
		FROM users u`+newestPeriod+`
		WHERE u.id = $1`, userID), now)
	a.PeriodAdminMilli, a.SpentMilli = a.SpentMilli, 0
	return a, err
}

// AdminLedger reads each entry with its project's name, and an admin's
// entry with the reason they gave (their audit row names the entry).
func (p *Postgres) AdminLedger(ctx context.Context, userID string, page Page) ([]AdminLedgerEntry, bool, error) {
	if !isID(userID) {
		return []AdminLedgerEntry{}, false, nil
	}
	limit, offset := page.norm()
	rows, err := p.pool.Query(ctx, `SELECT e.id, e.user_id::text, e.period_id::text, COALESCE(e.project_id::text, ''),
		e.milli, e.ref, e.ref_id, e.note, e.created_at, COALESCE(pr.name, ''), COALESCE(a.reason, ''), COALESCE(a.admin_email, '')
		FROM credit_entries e
		LEFT JOIN projects pr ON pr.id = e.project_id
		LEFT JOIN LATERAL (SELECT x.reason, x.admin_email FROM admin_audit x
			WHERE e.ref = 'admin' AND x.user_id = e.user_id AND x.action = 'credits.give' AND x.details->>'ref_id' = e.ref_id
			ORDER BY x.id LIMIT 1) a ON true
		WHERE e.user_id = $1 ORDER BY e.id DESC LIMIT $2 OFFSET $3`, userID, limit+1, offset)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	out := []AdminLedgerEntry{}
	for rows.Next() {
		var e AdminLedgerEntry
		var ref string
		if err := rows.Scan(&e.ID, &e.UserID, &e.PeriodID, &e.ProjectID, &e.Milli, &ref, &e.RefID, &e.Note, &e.CreatedAt,
			&e.ProjectName, &e.Reason, &e.AdminEmail); err != nil {
			return nil, false, err
		}
		e.Ref = CreditRef(ref)
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	more := len(out) > limit
	if more {
		out = out[:limit]
	}
	return out, more, nil
}

// adminProjectCols reads a project (p) and its owner (u).
var adminProjectCols = `p.id::text, p.user_id::text, p.name, p.slug, p.status, p.repo_full_name, p.app_id,
	p.builder_app_id, p.builder_service_id, p.steps_service_id, p.applied_shape, p.live_url, p.error, p.created_at, p.updated_at,
	p.backend, ` + projectAppsCol("p") + `, u.id::text, u.email, u.name, u.google_sub, u.created_at, u.plan, u.plan_until`

// projectActive is when project p was last active: written, messaged in,
// or a build of it written. Each is an index's newest row.
const projectActive = `GREATEST(p.updated_at,
	(SELECT m.created_at FROM messages m WHERE m.project_id = p.id ORDER BY m.id DESC LIMIT 1),
	(SELECT b.updated_at FROM builds b WHERE b.project_id = p.id ORDER BY b.updated_at DESC LIMIT 1))`

// projectCost is what project p's builds cost since $5, in dollar micros.
const projectCost = `COALESCE((SELECT sum(b.cost_micros) FROM builds b
	WHERE b.project_id = p.id AND COALESCE(b.finished_at, b.updated_at) >= $5), 0)::bigint`

func scanAdminProject(row pgx.Row, now time.Time) (AdminProject, error) {
	var a AdminProject
	var status, backend, plan string
	var until *time.Time
	var apps []byte
	err := row.Scan(&a.Project.ID, &a.Project.UserID, &a.Project.Name, &a.Project.Slug, &status, &a.Project.RepoFullName,
		&a.Project.AppID, &a.Project.BuilderAppID, &a.Project.BuilderServiceID, &a.Project.StepsServiceID,
		&a.Project.AppliedShape, &a.Project.LiveURL, &a.Project.Error, &a.Project.CreatedAt, &a.Project.UpdatedAt,
		&backend, &apps, &a.Owner.ID, &a.Owner.Email, &a.Owner.Name, &a.Owner.GoogleSub, &a.Owner.CreatedAt, &plan, &until,
		&a.ActiveAt, &a.CostMicros)
	if err != nil {
		return AdminProject{}, mapErr(err)
	}
	a.Project.Status, a.Project.Backend = ProjectStatus(status), Backend(backend)
	if a.Project.Apps, err = readApps(apps, "a project"); err != nil {
		return AdminProject{}, err
	}
	a.OwnerAccount = accountAt(a.Owner.ID, plan, until, now)
	return a, nil
}

// statesOf is the statuses of a list's state, none for any.
func statesOf(state string) []string {
	out := []string{}
	for _, s := range ProjectStates[state] {
		out = append(out, string(s))
	}
	return out
}

func (p *Postgres) AdminProjects(ctx context.Context, q ProjectQuery, now time.Time) ([]AdminProject, int, error) {
	now = dbTime(now)
	limit, offset := q.Page.norm()
	statuses := statesOf(q.State)
	if q.State != "" && len(statuses) == 0 {
		return []AdminProject{}, 0, nil
	}
	where := `($1 = '' OR p.name ILIKE $1 OR p.slug ILIKE $1 OR u.email ILIKE $1 OR u.name ILIKE $1)
		AND (cardinality($2::text[]) = 0 OR p.status = ANY($2::text[])) AND ` + planWhere("$3", "$4")
	args := []any{likeArg(q.Search), statuses, string(q.Plan), now}
	var total int
	if err := p.pool.QueryRow(ctx, "SELECT count(*) FROM projects p JOIN users u ON u.id = p.user_id WHERE "+where, args...).
		Scan(&total); err != nil {
		return nil, 0, err
	}
	page := `SELECT p.id, ` + projectActive + ` AS active_at, 0::bigint AS cost
		FROM projects p JOIN users u ON u.id = p.user_id WHERE ` + where + `
		ORDER BY active_at DESC, p.id DESC LIMIT $6 OFFSET $7`
	cost, order := projectCost, `page.active_at DESC, p.id DESC`
	if q.Sort == "cost" {
		page = `SELECT id, active_at, cost FROM (SELECT p.id, ` + projectActive + ` AS active_at, ` + projectCost + ` AS cost
			FROM projects p JOIN users u ON u.id = p.user_id WHERE ` + where + `) s
			ORDER BY cost DESC, active_at DESC, id DESC LIMIT $6 OFFSET $7`
		cost, order = `page.cost`, `page.cost DESC, page.active_at DESC, p.id DESC`
	}
	rows, err := p.pool.Query(ctx, `WITH page AS (`+page+`)
		SELECT `+adminProjectCols+`, page.active_at, `+cost+`
		FROM page JOIN projects p ON p.id = page.id JOIN users u ON u.id = p.user_id
		ORDER BY `+order, append(args, sinceOr(q.CostSince), limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []AdminProject{}
	for rows.Next() {
		a, err := scanAdminProject(rows, now)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, a)
	}
	return out, total, rows.Err()
}

// AdminProject reads the project with its owner, what all its builds cost,
// and how much its conversation holds, never what it says.
func (p *Postgres) AdminProject(ctx context.Context, projectID string, now time.Time) (AdminProject, ProjectFacts, error) {
	if !isID(projectID) {
		return AdminProject{}, ProjectFacts{}, ErrNotFound
	}
	now = dbTime(now)
	a, err := scanAdminProject(p.pool.QueryRow(ctx, `SELECT `+adminProjectCols+`, `+projectActive+`,
		COALESCE((SELECT sum(b.cost_micros) FROM builds b WHERE b.project_id = p.id), 0)::bigint
		FROM projects p JOIN users u ON u.id = p.user_id WHERE p.id = $1`, projectID), now)
	if err != nil {
		return AdminProject{}, ProjectFacts{}, err
	}
	f := ProjectFacts{ActiveAt: a.ActiveAt}
	err = p.pool.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM messages WHERE project_id = $1),
		(SELECT count(*) FROM messages WHERE project_id = $1 AND role = 'user'),
		(SELECT count(*) FROM conversations WHERE project_id = $1),
		(SELECT count(*) FROM project_test_numbers WHERE project_id = $1)`, projectID).
		Scan(&f.Messages, &f.UserMessages, &f.Conversations, &f.TestNumbers)
	if err != nil {
		return AdminProject{}, ProjectFacts{}, err
	}
	return a, f, nil
}

// adminBuildFrom reads a build with its project and owner (o, whose columns
// are named apart from the build's, so the build's read unqualified).
const adminBuildFrom = ` FROM builds LEFT JOIN LATERAL (
	SELECT pr.name AS o_project, pr.slug AS o_slug, pr.builder_service_id AS o_builder, pr.steps_service_id AS o_steps,
		u.id::text AS o_uid, u.email AS o_email, u.name AS o_uname
	FROM projects pr JOIN users u ON u.id = pr.user_id WHERE pr.id = builds.project_id) o ON true`

// adminBuildCols are a build's columns, then its project's and owner's, and
// the credits charged for its runs: the run it holds, and every run its
// activity was read from (a build tried again keeps its newest run alone).
const adminBuildCols = buildCols + `,
	COALESCE(o.o_project, ''), COALESCE(o.o_slug, ''), COALESCE(o.o_builder, ''), COALESCE(o.o_steps, ''),
	COALESCE(o.o_uid, ''), COALESCE(o.o_email, ''), COALESCE(o.o_uname, ''),
	COALESCE((SELECT sum(e.milli) FROM credit_entries e WHERE e.ref = 'build_run' AND (e.ref_id = builds.run_id
		OR e.ref_id IN (SELECT a.run_id FROM build_activity a WHERE a.build_id = builds.id AND a.run_id <> ''))), 0)::bigint`

func scanAdminBuilds(rows pgx.Rows, limit int) ([]AdminBuild, bool, error) {
	defer rows.Close()
	out := []AdminBuild{}
	for rows.Next() {
		var a AdminBuild
		b := &a.Build
		var kind, status, stage, task string
		if err := rows.Scan(&b.ID, &b.ProjectID, &kind, &b.SpecID, &b.ChangeID, &b.Step, &b.Attempt, &status, &stage,
			&b.RunID, &b.PRNumber, &b.PRURL, &b.MergedSHA, &b.Revision, &b.CostMicros, &b.Error,
			&b.NotBefore, &b.StartedAt, &b.FinishedAt, &b.CreatedAt, &b.UpdatedAt,
			&b.FirstStep, &b.LiveThrough, &task, &b.TaskChangeID, &b.TaskError, &b.TaskSeq, &b.TasksLive,
			&b.LastPR, &b.RunFixes, &b.PublishedPR, &b.PublishedSeq, &b.PublishedNone, &b.ChangeStep,
			&b.PublishedWhere, &b.PublishedScreens,
			&a.ProjectName, &a.ProjectSlug, &a.BuilderServiceID, &a.StepsServiceID,
			&a.OwnerID, &a.OwnerEmail, &a.OwnerName, &a.CreditsMilli); err != nil {
			return nil, false, err
		}
		b.Kind, b.Status, b.Stage, b.Task = BuildKind(kind), BuildStatus(status), BuildStage(stage), BuildTask(task)
		if len(b.PublishedScreens) == 0 {
			b.PublishedScreens = nil
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	more := len(out) > limit
	if more {
		out = out[:limit]
	}
	return out, more, nil
}

func (p *Postgres) AdminProjectBuilds(ctx context.Context, projectID string, page Page) ([]AdminBuild, bool, error) {
	if !isID(projectID) {
		return []AdminBuild{}, false, nil
	}
	limit, offset := page.norm()
	rows, err := p.pool.Query(ctx, "SELECT "+adminBuildCols+adminBuildFrom+`
		WHERE builds.project_id = $1 ORDER BY builds.created_at DESC, builds.id DESC LIMIT $2 OFFSET $3`,
		projectID, limit+1, offset)
	if err != nil {
		return nil, false, err
	}
	return scanAdminBuilds(rows, limit)
}

// AdminBuilds is the builds queued or running across RAK, oldest first, or
// those that failed since a time, newest first.
func (p *Postgres) AdminBuilds(ctx context.Context, q BuildQuery) ([]AdminBuild, bool, error) {
	limit, offset := q.Page.norm()
	var rows pgx.Rows
	var err error
	if q.Active {
		rows, err = p.pool.Query(ctx, "SELECT "+adminBuildCols+adminBuildFrom+`
			WHERE builds.status IN ('queued', 'running') ORDER BY builds.created_at, builds.id LIMIT $1 OFFSET $2`,
			limit+1, offset)
	} else {
		rows, err = p.pool.Query(ctx, "SELECT "+adminBuildCols+adminBuildFrom+`
			WHERE builds.status = 'failed' AND builds.finished_at >= $1
			ORDER BY builds.finished_at DESC, builds.id DESC LIMIT $2 OFFSET $3`, sinceOr(q.Since), limit+1, offset)
	}
	if err != nil {
		return nil, false, err
	}
	return scanAdminBuilds(rows, limit)
}

func (p *Postgres) AdminPayments(ctx context.Context, q PaymentQuery) ([]AdminPayment, int, error) {
	limit, offset := q.Page.norm()
	var since any
	if !q.Since.IsZero() {
		since = dbTime(q.Since)
	}
	where := `($1 = '' OR pay.status = $1) AND ($2::timestamptz IS NULL OR COALESCE(pay.paid_at, pay.created_at) >= $2)
		AND ($3 = '' OR u.email ILIKE $3 OR u.name ILIKE $3 OR pay.order_id ILIKE $3)`
	args := []any{string(q.Status), since, likeArg(q.Search)}
	var total int
	if err := p.pool.QueryRow(ctx, "SELECT count(*) FROM payments pay JOIN users u ON u.id = pay.user_id WHERE "+where, args...).
		Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := p.pool.Query(ctx, `SELECT pay.id::text, pay.user_id::text, pay.product, pay.amount_paise, pay.gst_paise,
		pay.status, pay.order_id, pay.payment_id, pay.created_at, pay.paid_at, u.email, u.name
		FROM payments pay JOIN users u ON u.id = pay.user_id WHERE `+where+`
		ORDER BY pay.created_at DESC, pay.id DESC LIMIT $4 OFFSET $5`, append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []AdminPayment{}
	for rows.Next() {
		var a AdminPayment
		var product, status string
		if err := rows.Scan(&a.ID, &a.UserID, &product, &a.AmountPaise, &a.GSTPaise, &status, &a.OrderID, &a.PaymentID,
			&a.CreatedAt, &a.PaidAt, &a.UserEmail, &a.UserName); err != nil {
			return nil, 0, err
		}
		a.Product, a.Status = plans.ProductID(product), PaymentStatus(status)
		out = append(out, a)
	}
	return out, total, rows.Err()
}

// AddAudit keeps an audit row. An account or a project that is no UUID is
// kept as none.
func (p *Postgres) AddAudit(ctx context.Context, e AuditEntry) (AuditEntry, error) {
	e.AdminEmail = strings.TrimSpace(e.AdminEmail)
	if e.AdminEmail == "" || e.Action == "" {
		return AuditEntry{}, errors.New("store: an audit row needs its admin and its action")
	}
	if len([]rune(e.Reason)) > MaxAuditReason {
		return AuditEntry{}, errors.New("store: an audit row's reason is too long")
	}
	details := []byte(e.Details)
	if len(details) == 0 || string(details) == "null" {
		details = []byte("{}")
	}
	var probe map[string]json.RawMessage
	if json.Unmarshal(details, &probe) != nil {
		return AuditEntry{}, errors.New("store: an audit row's details are a JSON object")
	}
	uuidOr := func(s string) any {
		if isID(s) {
			return s
		}
		return nil
	}
	err := p.pool.QueryRow(ctx, `INSERT INTO admin_audit (admin_id, admin_email, action, user_id, project_id, reason, details)
		VALUES ($1, $2, $3, $4, $5, $6, $7::jsonb) RETURNING id, at`,
		uuidOr(e.AdminID), e.AdminEmail, e.Action, uuidOr(e.UserID), uuidOr(e.ProjectID), e.Reason, string(details)).
		Scan(&e.ID, &e.At)
	if err != nil {
		return AuditEntry{}, mapErr(err)
	}
	if !isID(e.UserID) {
		e.UserID = ""
	}
	if !isID(e.ProjectID) {
		e.ProjectID = ""
	}
	e.Details = json.RawMessage(details)
	return e, nil
}

func (p *Postgres) AuditLog(ctx context.Context, q AuditQuery) ([]AuditEntry, bool, error) {
	limit, offset := q.Page.norm()
	idOr := func(s string) any {
		if s == "" {
			return nil
		}
		return s
	}
	if (q.UserID != "" && !isID(q.UserID)) || (q.ProjectID != "" && !isID(q.ProjectID)) {
		return []AuditEntry{}, false, nil
	}
	rows, err := p.pool.Query(ctx, `SELECT a.id, a.at, COALESCE(a.admin_id::text, ''), a.admin_email, a.action,
		COALESCE(a.user_id::text, ''), COALESCE(a.project_id::text, ''), a.reason, a.details,
		COALESCE(u.email, ''), COALESCE(u.name, ''), COALESCE(pr.name, '')
		FROM admin_audit a LEFT JOIN users u ON u.id = a.user_id LEFT JOIN projects pr ON pr.id = a.project_id
		WHERE ($1 = '' OR a.action = $1 OR starts_with(a.action, $1 || '.'))
			AND ($2::uuid IS NULL OR a.user_id = $2) AND ($3::uuid IS NULL OR a.project_id = $3)
		ORDER BY a.at DESC, a.id DESC LIMIT $4 OFFSET $5`, q.Action, idOr(q.UserID), idOr(q.ProjectID), limit+1, offset)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	out := []AuditEntry{}
	for rows.Next() {
		var e AuditEntry
		var details []byte
		if err := rows.Scan(&e.ID, &e.At, &e.AdminID, &e.AdminEmail, &e.Action, &e.UserID, &e.ProjectID, &e.Reason, &details,
			&e.UserEmail, &e.UserName, &e.ProjectName); err != nil {
			return nil, false, err
		}
		e.Details = json.RawMessage(details)
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	more := len(out) > limit
	if more {
		out = out[:limit]
	}
	return out, more, nil
}

// AdminOverview counts in a statement a table: the accounts, the payments,
// the credits, what the models cost, the projects and the builds.
func (p *Postgres) AdminOverview(ctx context.Context, q OverviewQuery) (Overview, error) {
	now := dbTime(q.Now)
	since := sinceOr(q.Since)
	dayAgo := now.Add(-24 * time.Hour)
	o := Overview{ByPlan: map[plans.ID]int{}, ProjectsByStatus: map[ProjectStatus]int{}}
	var goLive, pro, showcase int
	if err := p.pool.QueryRow(ctx, `SELECT count(*),
		count(*) FILTER (WHERE created_at >= $1), count(*) FILTER (WHERE created_at >= $2),
		count(*) FILTER (WHERE created_at >= $3), count(*) FILTER (WHERE created_at >= $4),
		count(*) FILTER (WHERE plan = 'go_live' AND plan_until > $5),
		count(*) FILTER (WHERE plan = 'pro' AND plan_until > $5),
		count(*) FILTER (WHERE plan = 'showcase' AND plan_until > $5)
		FROM users`, sinceOr(q.Day), sinceOr(q.Week), sinceOr(q.Month), since, now).
		Scan(&o.People, &o.SignupsDay, &o.SignupsWeek, &o.SignupsMonth, &o.SignupsPeriod, &goLive, &pro, &showcase); err != nil {
		return Overview{}, err
	}
	o.ByPlan[plans.Free], o.ByPlan[plans.GoLive], o.ByPlan[plans.Pro] = o.People-goLive-pro-showcase, goLive, pro
	o.ByPlan[plans.Showcase] = showcase

	if err := p.pool.QueryRow(ctx, `SELECT count(DISTINCT user_id), COALESCE(sum(amount_paise), 0)::bigint,
		COALESCE(sum(gst_paise), 0)::bigint, count(*)
		FROM payments WHERE status = 'paid' AND paid_at >= $1`, since).
		Scan(&o.Paying, &o.RevenuePaise, &o.GSTPaise, &o.Payments); err != nil {
		return Overview{}, err
	}

	if err := p.pool.QueryRow(ctx, `SELECT
		COALESCE((SELECT sum(granted_milli) FROM credit_periods WHERE starts_at >= $1), 0)::bigint,
		COALESCE(-sum(milli) FILTER (WHERE ref = 'admin' AND milli < 0), 0)::bigint,
		COALESCE(sum(milli) FILTER (WHERE ref = 'admin' AND milli > 0), 0)::bigint,
		COALESCE(sum(milli) FILTER (WHERE ref <> 'admin'), 0)::bigint,
		COALESCE(sum(milli) FILTER (WHERE ref = 'planner_turn'), 0)::bigint,
		COALESCE(sum(milli) FILTER (WHERE ref = 'build_run'), 0)::bigint,
		COALESCE(sum(milli) FILTER (WHERE ref = 'sms'), 0)::bigint
		FROM credit_entries WHERE created_at >= $1`, since).
		Scan(&o.GrantedMilli, &o.GivenMilli, &o.TakenMilli, &o.SpentMilli, &o.SpentPlannerMilli, &o.SpentBuildsMilli,
			&o.SpentSMSMilli); err != nil {
		return Overview{}, err
	}

	if err := p.pool.QueryRow(ctx, `SELECT
		COALESCE((SELECT sum(cost_micros) FROM builds WHERE COALESCE(finished_at, updated_at) >= $1), 0)::bigint,
		COALESCE((SELECT sum(cost_micros) FROM pro_previews WHERE updated_at >= $1), 0)::bigint`, since).
		Scan(&o.BuildCostMicros, &o.PreviewCostMicros); err != nil {
		return Overview{}, err
	}

	rows, err := p.pool.Query(ctx, `SELECT status, count(*), count(*) FILTER (WHERE live_url <> '') FROM projects GROUP BY status`)
	if err != nil {
		return Overview{}, err
	}
	for rows.Next() {
		var status string
		var n, live int
		if err := rows.Scan(&status, &n, &live); err != nil {
			rows.Close()
			return Overview{}, err
		}
		o.ProjectsByStatus[ProjectStatus(status)] = n
		if ProjectStatus(status) == ProjectLive || ProjectStatus(status) == ProjectChanging {
			o.AppsLive += live
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return Overview{}, err
	}

	if err := p.pool.QueryRow(ctx, `SELECT
		count(*) FILTER (WHERE status = 'running' AND NOT (kind = 'initial' AND spec_id IS NULL)),
		count(*) FILTER (WHERE status = 'queued' AND NOT (kind = 'initial' AND spec_id IS NULL)),
		count(*) FILTER (WHERE kind = 'initial' AND spec_id IS NULL),
		(SELECT count(*) FROM builds WHERE status = 'failed' AND finished_at >= $1)
		FROM builds WHERE status IN ('queued', 'running')`, dayAgo).
		Scan(&o.BuildsRunning, &o.BuildsQueued, &o.BuildsBackground, &o.FailedDay); err != nil {
		return Overview{}, err
	}
	o.Failures, _, err = p.AdminBuilds(ctx, BuildQuery{Since: dayAgo, Page: Page{Limit: OverviewFailures}})
	if err != nil {
		return Overview{}, err
	}
	return o, nil
}

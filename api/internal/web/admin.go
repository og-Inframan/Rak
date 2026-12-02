package web

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/og-inframan/rak/api/internal/auth"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// RAK's admin console: what the person who runs RAK reads of the whole
// business, and the few things they do (a plan given, credits given or
// taken, an app hidden from the gallery). Every route is an admin's alone
// (s.admin), every list is paged in the store's SQL, and every action, and
// every reading of a customer's conversation, is kept in the audit log
// (store.Admin). Nothing of a customer is written to the logs: their IDs at
// most.

// adminRoutes is the admin console's API. The gallery's is showcase.go's.
func (s *Server) adminRoutes(m *http.ServeMux) {
	m.Handle("GET /api/admin/overview", s.admin(s.handleAdminOverview))
	m.Handle("GET /api/admin/accounts", s.admin(s.handleAdminAccounts))
	m.Handle("GET /api/admin/accounts/{userId}", s.admin(s.handleAdminPerson))
	m.Handle("GET /api/admin/accounts/{userId}/ledger", s.admin(s.handleAdminLedger))
	m.Handle("POST /api/admin/accounts/{userId}/plan", s.admin(s.handleAdminPlan))
	m.Handle("POST /api/admin/accounts/{userId}/credits", s.admin(s.handleAdminCredits))
	m.Handle("GET /api/admin/projects", s.admin(s.handleAdminProjects))
	m.Handle("GET /api/admin/projects/{projectId}", s.admin(s.handleAdminProject))
	m.Handle("GET /api/admin/projects/{projectId}/builds", s.admin(s.handleAdminProjectBuilds))
	m.Handle("GET /api/admin/projects/{projectId}/builds/{buildId}/events", s.admin(s.handleAdminBuildEvents))
	m.Handle("POST /api/admin/projects/{projectId}/conversation", s.admin(s.handleAdminConversation))
	// The planner asked again for its answer to the customer's last message,
	// on their behalf (retry.go).
	m.Handle("POST /api/admin/projects/{projectId}/conversation/retry", s.admin(s.handleAdminRetry))
	// The planner's pending change, accepted on the customer's behalf, their
	// credits paying (admin_changes.go).
	s.adminChangeRoutes(m)
	// A first build that stopped part-way, tried again on the customer's
	// behalf, their credits paying (first_build_resume.go).
	m.Handle("POST /api/admin/projects/{projectId}/build/resume", s.admin(s.adminProject(s.handleAdminResumeBuild)))
	// A live app's Android app, as its owner builds it (android_admin.go):
	// of the app ?app= names, its main app's where none.
	m.Handle("GET /api/admin/projects/{projectId}/android", s.admin(s.adminProject(s.androidOfApp(s.handleGetAndroid))))
	m.Handle("POST /api/admin/projects/{projectId}/android/builds", s.admin(s.adminProject(s.androidOfApp(s.handleAndroidBuildStart))))
	m.Handle("GET /api/admin/projects/{projectId}/android/builds/{build}/file", s.admin(s.adminProject(s.androidOfApp(s.handleAndroidBuildFile))))
	m.Handle("GET /api/admin/builds", s.admin(s.handleAdminBuilds))
	m.Handle("GET /api/admin/payments", s.admin(s.handleAdminPayments))
	m.Handle("GET /api/admin/audit", s.admin(s.handleAdminAudit))
	m.Handle("POST /api/admin/builders/refresh", s.admin(s.handleAdminRefreshBuilders))
	m.Handle("POST /api/admin/migrations/engine", s.admin(s.handleAdminMoveToEngine))
	m.Handle("GET /api/admin/migrations/engine", s.admin(s.handleAdminMoves))
	m.Handle("GET /api/admin/migrations/engine/{moveId}", s.admin(s.handleAdminMove))
	s.adminInvestigationRoutes(m)
	// The app's walkthrough, read, and made whole or again (walkthrough.go).
	s.adminWalkthroughRoutes(m)
}

// ---- Who may, and what is kept of what they do ----

// auditMark says a handler has written its own audit row, so the request's
// is not written too.
type auditMark struct{ done bool }

type auditKey struct{}

// admin is next for a signed-in customer whose email is one of
// Config.AdminEmails; to anyone else the route is not there. A request that
// changes something, and that succeeds, is kept in the audit log: by its
// handler, with what it did and why (s.audit), or else here, as its route and
// what it was sent (auditRequest).
func (s *Server) admin(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, ok, err := s.auth.User(r)
		if err != nil {
			s.failed(w, "a session could not be read", err)
			return
		}
		if !ok || !s.isAdmin(u.Email) {
			writeError(w, http.StatusNotFound, "not_found", "There is no such API route.")
			return
		}
		ctx := auth.WithUser(r.Context(), u)
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			next(w, r.WithContext(ctx))
			return
		}
		mark := &auditMark{}
		ctx = context.WithValue(ctx, auditKey{}, mark)
		if isUpload(r) {
			// An upload (files of a customer's records) is read by its
			// handler alone, which keeps its own audit row.
			rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
			next(rec, r.WithContext(ctx))
			if !mark.done && rec.status < 300 {
				s.auditRequest(ctx, r, nil)
			}
			return
		}
		// The body is read once here and handed on as it was, for the audit
		// row of a handler that writes none.
		body, err := io.ReadAll(io.LimitReader(r.Body, 128<<10+1))
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request", "The request's body could not be read.")
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next(rec, r.WithContext(ctx))
		if !mark.done && rec.status < 300 {
			s.auditRequest(ctx, r, body)
		}
	})
}

// statusRecorder keeps the status a handler answered with.
type statusRecorder struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (r *statusRecorder) WriteHeader(status int) {
	if !r.wrote {
		r.status, r.wrote = status, true
	}
	r.ResponseWriter.WriteHeader(status)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	r.wrote = true
	return r.ResponseWriter.Write(b)
}

// Unwrap is the writer it records, so an answer streamed through it (an
// admin's retry) is flushed as it is written.
func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// adminStore is the store's admin console, nil where it keeps none.
func (s *Server) adminStore() store.Admin {
	a, _ := s.store.(store.Admin)
	return a
}

// errNoAudit is a store that keeps no audit log: no action is taken there.
var errNoAudit = errors.New("web: the store keeps no audit log")

// audit keeps an audit row of what the signed-in admin did, and marks the
// request as kept. It fails where it could not be kept.
func (s *Server) audit(ctx context.Context, e store.AuditEntry) error {
	if mark, ok := ctx.Value(auditKey{}).(*auditMark); ok {
		mark.done = true
	}
	a := s.adminStore()
	if a == nil {
		return errNoAudit
	}
	admin, _ := auth.UserFrom(ctx)
	e.AdminID, e.AdminEmail = admin.ID, admin.Email
	_, err := a.AddAudit(ctx, e)
	return err
}

// auditAfter keeps the audit row of an action already taken; a row that
// cannot be kept is said in the log (its IDs alone), and the action stands.
func (s *Server) auditAfter(ctx context.Context, e store.AuditEntry) {
	if err := s.audit(ctx, e); err != nil {
		s.log.Error("an admin's action could not be kept in the audit log", "action", e.Action,
			"user", e.UserID, "project", e.ProjectID, "error", err.Error())
	}
}

// requestActions names the actions of the admin routes that keep no row of
// their own, from what they were sent: the gallery's hide and show.
var requestActions = map[string]func(body []byte) (string, map[string]any){
	"POST /api/admin/projects/{projectId}/gallery": func(body []byte) (string, map[string]any) {
		var b struct {
			Hidden *bool `json:"hidden"`
		}
		_ = json.Unmarshal(body, &b)
		if b.Hidden != nil && *b.Hidden {
			return "gallery.hide", map[string]any{"hidden": true}
		}
		return "gallery.show", map[string]any{"hidden": false}
	},
}

// auditRequest keeps the row of an admin request whose handler kept none:
// its action by its route, what it was about (the account and the project
// its path names, the project's owner), and what it was sent.
func (s *Server) auditRequest(ctx context.Context, r *http.Request, body []byte) {
	e := store.AuditEntry{UserID: r.PathValue("userId"), ProjectID: r.PathValue("projectId")}
	if action, ok := requestActions[r.Pattern]; ok {
		var details map[string]any
		e.Action, details = action(body)
		e.Details, _ = json.Marshal(details)
	} else {
		e.Action = "admin.request"
		details := map[string]any{"route": r.Pattern}
		if json.Valid(body) && len(body) <= 4<<10 {
			details["body"] = json.RawMessage(body)
		}
		e.Details, _ = json.Marshal(details)
	}
	if e.UserID == "" && e.ProjectID != "" {
		if pr, err := s.store.Project(ctx, e.ProjectID); err == nil {
			e.UserID = pr.UserID
		}
	}
	s.auditAfter(ctx, e)
}

// reasonOf is an admin's reason as it is kept: one line, at most
// store.MaxAuditReason characters; ok is false for a longer one.
func reasonOf(v string) (string, bool) {
	reason := strings.Join(strings.Fields(v), " ")
	return reason, utf8.RuneCountInString(reason) <= store.MaxAuditReason
}

// ---- What every list reads ----

// adminPageOf is a list's page from ?page= and ?limit=; ok is false (and the
// refusal said) for one that is not a number in range.
func adminPageOf(w http.ResponseWriter, r *http.Request) (store.Page, bool) {
	q := r.URL.Query()
	var p store.Page
	for _, f := range []struct {
		name string
		max  int
		to   *int
	}{{"page", 1 << 20, &p.Page}, {"limit", store.MaxAdminLimit, &p.Limit}} {
		v := strings.TrimSpace(q.Get(f.name))
		if v == "" {
			continue
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > f.max {
			writeError(w, http.StatusBadRequest, "invalid_page", fmt.Sprintf("?%s is a whole number from 1 to %d.", f.name, f.max))
			return store.Page{}, false
		}
		*f.to = n
	}
	if p.Page == 0 {
		p.Page = 1
	}
	if p.Limit == 0 {
		p.Limit = store.DefaultAdminLimit
	}
	return p, true
}

// Periods the admin console counts and lists by.
var adminPeriods = []string{"today", "7d", "30d", "all"}

// periodStart is when a period began: today (India's), the last 7 or 30
// days, or all time (a zero time); ok is false for no such period.
func periodStart(id string, now time.Time) (time.Time, bool) {
	switch id {
	case "today":
		in := now.In(ist)
		return time.Date(in.Year(), in.Month(), in.Day(), 0, 0, 0, 0, ist), true
	case "7d":
		return now.Add(-7 * 24 * time.Hour), true
	case "30d":
		return now.Add(-30 * 24 * time.Hour), true
	case "all", "":
		return time.Time{}, true
	}
	return time.Time{}, false
}

// periodOfQuery is ?<name>= as a period's start, def where it is empty; ok
// is false (and the refusal said) for no such period.
func periodOfQuery(w http.ResponseWriter, r *http.Request, name, def string, now time.Time) (id string, since time.Time, ok bool) {
	id = strings.TrimSpace(r.URL.Query().Get(name))
	if id == "" {
		id = def
	}
	since, ok = periodStart(id, now)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_period", fmt.Sprintf("?%s is one of %s.", name, strings.Join(adminPeriods, ", ")))
	}
	return id, since, ok
}

// planOfQuery is ?plan=, "" for any; ok is false (and the refusal said) for
// no such plan.
func planOfQuery(w http.ResponseWriter, r *http.Request) (plans.ID, bool) {
	p := plans.ID(strings.TrimSpace(r.URL.Query().Get("plan")))
	if p != "" && !plans.Known(p) {
		writeError(w, http.StatusBadRequest, "invalid_plan", fmt.Sprintf("There is no plan %q.", p))
		return "", false
	}
	return p, true
}

// listAnswer is a page of a list: its rows under name, how many match (where
// counted), and whether there are more.
func listAnswer(name string, rows any, p store.Page, total int, more bool) map[string]any {
	out := map[string]any{name: rows, "page": p.Page, "limit": p.Limit, "has_more": more}
	if total >= 0 {
		out["total"] = total
	}
	return out
}

// moreThan says a page of a counted list is not its last.
func moreThan(p store.Page, total int) bool { return p.Page*p.Limit < total }

// adminStoreOr is the store's admin console, or the refusal said where it
// keeps none.
func (s *Server) adminStoreOr(w http.ResponseWriter) store.Admin {
	a := s.adminStore()
	if a == nil {
		writeError(w, http.StatusNotFound, "not_found", "There is no such API route.")
	}
	return a
}

// maskPhone is a phone number as a list shows it: its last four digits.
func maskPhone(phone string) string {
	digits := []rune(phone)
	if len(digits) <= 4 {
		return strings.Repeat("•", len(digits))
	}
	return strings.Repeat("•", len(digits)-4) + string(digits[len(digits)-4:])
}

// ---- Accounts ----

type adminUser struct {
	ID    string `json:"id"`
	Email string `json:"email"`
	Name  string `json:"name"`
}

// adminAccount is one customer as an admin sees them: their plan, their
// credits this month, when they came and were last seen, and how they sign
// in. Spent is what they spent in the list's period, where it is sorted by
// it.
type adminAccount struct {
	User      adminUser  `json:"user"`
	Plan      plans.ID   `json:"plan"`
	PlanUntil *time.Time `json:"plan_until"`
	Balance   float64    `json:"balance"`
	Granted   float64    `json:"granted"`
	Projects  int        `json:"projects"`
	// Apps are its apps across its projects, each project's main app among
	// them, and the most its plan has room for: what the plan's limit
	// counts, as the customer's own account reads it.
	Apps       appCount   `json:"apps"`
	CreatedAt  time.Time  `json:"created_at"`
	LastSeenAt *time.Time `json:"last_seen_at"`
	SignIns    []string   `json:"sign_ins"`
	Spent      *float64   `json:"spent,omitempty"`
}

// adminAccountOf is an account as an admin sees it, its credits those of
// period. A list's account whose period has ended reads its plan's credits,
// which its next work is granted.
func (s *Server) adminAccountOf(a store.AdminAccount, period store.CreditPeriod, open bool) adminAccount {
	v := adminAccount{
		User: adminUser{ID: a.User.ID, Email: a.User.Email, Name: a.User.Name},
		Plan: a.Account.Plan, PlanUntil: a.Account.PlanUntil, Projects: a.Projects,
		Apps:      appCount{Count: a.Apps, Max: s.maxAppsOf(plans.Of(a.Account.Plan))},
		CreatedAt: a.User.CreatedAt, LastSeenAt: a.LastSeenAt, SignIns: a.SignIns(),
	}
	if open {
		v.Balance, v.Granted = plans.CreditsFloat(period.BalanceMilli()), plans.CreditsFloat(period.GrantedMilli)
	} else {
		grant := float64(plans.Of(a.Account.Plan).MonthlyCredits)
		v.Balance, v.Granted = grant, grant
	}
	return v
}

// handleAdminAccounts is a page of accounts, newest first, or those who spent
// most in a period (?sort=spent&period=): found by part of a name or an email
// (?q=), on a plan now (?plan=), made in a period (?since=).
func (s *Server) handleAdminAccounts(w http.ResponseWriter, r *http.Request) {
	a := s.adminStoreOr(w)
	if a == nil {
		return
	}
	now := s.cfg.Now()
	page, ok := adminPageOf(w, r)
	if !ok {
		return
	}
	plan, ok := planOfQuery(w, r)
	if !ok {
		return
	}
	_, since, ok := periodOfQuery(w, r, "since", "all", now)
	if !ok {
		return
	}
	sort := strings.TrimSpace(r.URL.Query().Get("sort"))
	if sort != "" && sort != "spent" {
		writeError(w, http.StatusBadRequest, "invalid_sort", "?sort is spent, or none for the newest first.")
		return
	}
	_, spentSince, ok := periodOfQuery(w, r, "period", "30d", now)
	if !ok {
		return
	}
	rows, total, err := a.AdminAccounts(r.Context(), store.AccountQuery{
		Search: r.URL.Query().Get("q"), Plan: plan, Since: since, Sort: sort, SpentSince: spentSince, Page: page,
	}, now)
	if err != nil {
		s.failed(w, "accounts could not be read", err)
		return
	}
	out := make([]adminAccount, 0, len(rows))
	for _, row := range rows {
		v := s.adminAccountOf(row, row.Period, row.PeriodOpen)
		if sort == "spent" {
			spent := plans.CreditsFloat(row.SpentMilli)
			v.Spent = &spent
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, listAnswer("accounts", out, page, total, moreThan(page, total)))
}

// adminEntry is a credit entry as an admin reads it: what it spent (below
// zero for credits given), for what, and for an admin's, who and why.
type adminEntry struct {
	ID          int64     `json:"id"`
	At          time.Time `json:"at"`
	Credits     float64   `json:"credits"`
	Ref         string    `json:"ref"`
	Note        string    `json:"note"`
	ProjectID   string    `json:"project_id,omitempty"`
	ProjectName string    `json:"project_name,omitempty"`
	Reason      string    `json:"reason,omitempty"`
	AdminEmail  string    `json:"admin_email,omitempty"`
}

func adminEntries(rows []store.AdminLedgerEntry) []adminEntry {
	out := make([]adminEntry, 0, len(rows))
	for _, e := range rows {
		out = append(out, adminEntry{
			ID: e.ID, At: e.CreatedAt, Credits: plans.CreditsFloat(e.Milli), Ref: string(e.Ref), Note: e.Note,
			ProjectID: e.ProjectID, ProjectName: e.ProjectName, Reason: e.Reason, AdminEmail: e.AdminEmail,
		})
	}
	return out
}

type adminPayment struct {
	ID          string              `json:"id"`
	User        adminUser           `json:"user"`
	Product     plans.ProductID     `json:"product"`
	ProductName string              `json:"product_name"`
	Plan        plans.ID            `json:"plan"`
	AmountPaise int64               `json:"amount_paise"`
	GSTPaise    int64               `json:"gst_paise"`
	Status      store.PaymentStatus `json:"status"`
	OrderID     string              `json:"order_id"`
	PaymentID   string              `json:"payment_id,omitempty"`
	CreatedAt   time.Time           `json:"created_at"`
	PaidAt      *time.Time          `json:"paid_at"`
}

func adminPaymentOf(p store.Payment, u adminUser) adminPayment {
	v := adminPayment{
		ID: p.ID, User: u, Product: p.Product, ProductName: string(p.Product), AmountPaise: p.AmountPaise, GSTPaise: p.GSTPaise,
		Status: p.Status, OrderID: p.OrderID, PaymentID: p.PaymentID, CreatedAt: p.CreatedAt, PaidAt: p.PaidAt,
	}
	if prod, ok := plans.ProductOf(p.Product); ok {
		v.ProductName, v.Plan = prod.Name, prod.Plan
	}
	return v
}

// adminProjectRow is a project as a list shows it: what it is, where it is,
// its owner, and when it was last active.
type adminProjectRow struct {
	ID         string              `json:"id"`
	Name       string              `json:"name"`
	Slug       string              `json:"slug"`
	Status     store.ProjectStatus `json:"status"`
	State      string              `json:"state"`
	LiveURL    string              `json:"live_url,omitempty"`
	RepoURL    string              `json:"repo_url,omitempty"`
	Error      string              `json:"error,omitempty"`
	CreatedAt  time.Time           `json:"created_at"`
	ActiveAt   *time.Time          `json:"active_at,omitempty"`
	Owner      *adminOwner         `json:"owner,omitempty"`
	CostMicros *int64              `json:"cost_micros,omitempty"`
	// Backend is what serves the app's API: "" for none, "go" for a Go
	// backend the builder wrote, "engine" for rak-engine; Move is its
	// newest move onto the engine (admin_migrations.go).
	Backend string     `json:"backend"`
	Move    *adminMove `json:"move,omitempty"`
	// Apps are the project's apps besides its main one, each with its
	// address once a release gave it one (docs/plans/several-apps.md).
	Apps []store.App `json:"apps"`
}

// adminOwner is a project's owner, with their plan now.
type adminOwner struct {
	adminUser
	Plan      plans.ID   `json:"plan"`
	PlanUntil *time.Time `json:"plan_until"`
}

func repoURL(fullName string) string {
	if fullName == "" {
		return ""
	}
	return "https://github.com/" + fullName
}

func adminProjectRowOf(p store.Project) adminProjectRow {
	return adminProjectRow{
		ID: p.ID, Name: p.Name, Slug: p.Slug, Status: p.Status, State: store.StateOf(p.Status),
		LiveURL: p.LiveURL, RepoURL: repoURL(p.RepoFullName), Error: p.Error, CreatedAt: p.CreatedAt,
		Apps: appsOrNone(p.Apps),
	}
}

// appsOrNone is apps, an empty list where there are none, so a reader
// never meets a null.
func appsOrNone(apps []store.App) []store.App {
	if apps == nil {
		return []store.App{}
	}
	return apps
}

func adminOwnerOf(a store.AdminProject) *adminOwner {
	return &adminOwner{
		adminUser: adminUser{ID: a.Owner.ID, Email: a.Owner.Email, Name: a.Owner.Name},
		Plan:      a.OwnerAccount.Plan, PlanUntil: a.OwnerAccount.PlanUntil,
	}
}

// adminAuditRow is an audit row as the log shows it.
type adminAuditRow struct {
	ID          int64           `json:"id"`
	At          time.Time       `json:"at"`
	AdminEmail  string          `json:"admin_email"`
	Action      string          `json:"action"`
	UserID      string          `json:"user_id,omitempty"`
	UserEmail   string          `json:"user_email,omitempty"`
	UserName    string          `json:"user_name,omitempty"`
	ProjectID   string          `json:"project_id,omitempty"`
	ProjectName string          `json:"project_name,omitempty"`
	Reason      string          `json:"reason"`
	Details     json.RawMessage `json:"details"`
}

func adminAuditRows(rows []store.AuditEntry) []adminAuditRow {
	out := make([]adminAuditRow, 0, len(rows))
	for _, e := range rows {
		details := e.Details
		if len(details) == 0 {
			details = json.RawMessage("{}")
		}
		out = append(out, adminAuditRow{
			ID: e.ID, At: e.At, AdminEmail: e.AdminEmail, Action: e.Action, UserID: e.UserID, UserEmail: e.UserEmail,
			UserName: e.UserName, ProjectID: e.ProjectID, ProjectName: e.ProjectName, Reason: e.Reason, Details: details,
		})
	}
	return out
}

// adminAccountAnswer answers an admin's change with the customer's account as
// it is now, its credits those of the period of now (made where it must be).
func (s *Server) adminAccountAnswer(ctx context.Context, w http.ResponseWriter, userID string) {
	v, err := s.adminAccountNow(ctx, userID)
	if err != nil {
		s.failed(w, "an account could not be read", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"account": v})
}

// adminAccountNow is an account with its current period, and that period.
func (s *Server) adminAccountNow(ctx context.Context, userID string) (adminAccount, error) {
	a := s.adminStore()
	if a == nil {
		return adminAccount{}, errNoAudit
	}
	row, err := a.AdminAccount(ctx, userID, s.cfg.Now())
	if err != nil {
		return adminAccount{}, err
	}
	period, err := s.store.CurrentPeriod(ctx, userID, s.cfg.Now())
	if err != nil {
		return adminAccount{}, err
	}
	return s.adminAccountOf(row, period, true), nil
}

// adminPeriodView is a customer's period with its spending split: Work is
// what their work was charged, Given what admins gave (below zero for what
// they took). The customer's own page reads Spent alone, the two together.
type adminPeriodView struct {
	periodView
	Work  float64 `json:"work"`
	Given float64 `json:"given"`
}

// adminPeriodOf is period split by what admins gave in it, which row read
// of the account's newest period: a period made since (the account's first
// look this month) has none.
func adminPeriodOf(period store.CreditPeriod, row store.AdminAccount) adminPeriodView {
	var admin int64
	if row.Period.ID == period.ID {
		admin = row.PeriodAdminMilli
	}
	return adminPeriodView{
		periodView: periodOf(period),
		Work:       plans.CreditsFloat(period.SpentMilli - admin),
		Given:      plans.CreditsFloat(-admin),
	}
}

// personAuditRows is how many of the newest audit rows a person's and a
// project's pages show.
const personAuditRows = 20

// handleAdminPerson is one customer: their account, this month's credits
// and its newest entries, their payments and projects, and what admins did
// about them.
func (s *Server) handleAdminPerson(w http.ResponseWriter, r *http.Request) {
	a := s.adminStoreOr(w)
	if a == nil {
		return
	}
	ctx := r.Context()
	userID := r.PathValue("userId")
	row, err := a.AdminAccount(ctx, userID, s.cfg.Now())
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "There is no such account.")
		return
	}
	if err != nil {
		s.failed(w, "an account could not be read", err)
		return
	}
	period, err := s.store.CurrentPeriod(ctx, userID, s.cfg.Now())
	if err != nil {
		s.failed(w, "an account's credits could not be read", err)
		return
	}
	ledger, more, err := a.AdminLedger(ctx, userID, store.Page{Page: 1, Limit: store.DefaultAdminLimit})
	if err != nil {
		s.failed(w, "an account's credits could not be read", err)
		return
	}
	pays, err := s.store.PaymentsOf(ctx, userID)
	if err != nil {
		s.failed(w, "an account's payments could not be read", err)
		return
	}
	projects, err := s.store.ProjectsOf(ctx, userID)
	if err != nil {
		s.failed(w, "an account's projects could not be read", err)
		return
	}
	audit, _, err := a.AuditLog(ctx, store.AuditQuery{UserID: userID, Page: store.Page{Page: 1, Limit: personAuditRows}})
	if err != nil {
		s.failed(w, "an account's audit log could not be read", err)
		return
	}
	who := adminUser{ID: row.User.ID, Email: row.User.Email, Name: row.User.Name}
	payments := make([]adminPayment, 0, len(pays))
	for _, p := range pays {
		payments = append(payments, adminPaymentOf(p, who))
	}
	ps := make([]adminProjectRow, 0, len(projects))
	for _, p := range projects {
		v := adminProjectRowOf(p)
		updated := p.UpdatedAt
		v.ActiveAt = &updated
		ps = append(ps, v)
	}
	if err := s.withBackends(ctx, ps); err != nil {
		s.failed(w, "the projects' backends could not be read", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"account": s.adminAccountOf(row, period, true), "period": adminPeriodOf(period, row),
		"ledger": adminEntries(ledger), "ledger_more": more,
		"payments": payments, "projects": ps, "audit": adminAuditRows(audit),
		// The plans an admin may give, Showcase among them, which the
		// pricing page's list leaves out.
		"plans": plans.Given(),
	})
}

// handleAdminLedger is a page of a customer's credit entries, newest first.
func (s *Server) handleAdminLedger(w http.ResponseWriter, r *http.Request) {
	a := s.adminStoreOr(w)
	if a == nil {
		return
	}
	page, ok := adminPageOf(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	userID := r.PathValue("userId")
	if _, err := a.AdminAccount(ctx, userID, s.cfg.Now()); errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "There is no such account.")
		return
	} else if err != nil {
		s.failed(w, "an account could not be read", err)
		return
	}
	rows, more, err := a.AdminLedger(ctx, userID, page)
	if err != nil {
		s.failed(w, "an account's credits could not be read", err)
		return
	}
	writeJSON(w, http.StatusOK, listAnswer("entries", adminEntries(rows), page, -1, more))
}

// maxAdminDays is the longest plan an admin gives at once: ten years.
const maxAdminDays = 3660

// handleAdminPlan gives a customer a plan for days days, Free for none, and
// keeps why in the audit log.
func (s *Server) handleAdminPlan(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID := r.PathValue("userId")
	var body struct {
		Plan   plans.ID `json:"plan"`
		Days   int      `json:"days"`
		Reason string   `json:"reason"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if !plans.Known(body.Plan) {
		writeError(w, http.StatusBadRequest, "invalid_plan", fmt.Sprintf("There is no plan %q.", body.Plan))
		return
	}
	reason, ok := reasonOf(body.Reason)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_reason", fmt.Sprintf("A reason is %d characters at most.", store.MaxAuditReason))
		return
	}
	now := s.cfg.Now()
	var until *time.Time
	if body.Plan != plans.Free {
		if body.Days < 1 || body.Days > maxAdminDays {
			writeError(w, http.StatusBadRequest, "invalid_days", fmt.Sprintf("A paid plan is given for 1 to %d days.", maxAdminDays))
			return
		}
		end := now.Add(time.Duration(body.Days) * 24 * time.Hour)
		until = &end
	}
	if _, _, err := s.store.SetPlan(ctx, userID, body.Plan, until, now); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "There is no such account.")
			return
		}
		s.failed(w, "a plan could not be given", err)
		return
	}
	details := map[string]any{"plan": body.Plan, "days": body.Days}
	if until != nil {
		details["until"] = until.UTC()
	} else {
		details["days"] = 0
	}
	raw, _ := json.Marshal(details)
	s.auditAfter(ctx, store.AuditEntry{Action: "plan.give", UserID: userID, Reason: reason, Details: raw})
	admin, _ := auth.UserFrom(ctx)
	s.log.Info("an admin gave a plan", "admin", admin.ID, "user", userID, "plan", body.Plan, "days", body.Days)
	s.adminAccountAnswer(ctx, w, userID)
}

// maxAdminCredits is the most credits an admin gives or takes at once.
const maxAdminCredits = 100_000

// handleAdminCredits gives a customer credits (above zero) or takes them
// (below): an entry spending minus the credits, with a note the customer
// reads; why, which the customer does not read, is kept in the audit log
// with the entry it made.
func (s *Server) handleAdminCredits(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID := r.PathValue("userId")
	var body struct {
		Credits float64 `json:"credits"`
		Note    string  `json:"note"`
		Reason  string  `json:"reason"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	milli := int64(0)
	if math.Abs(body.Credits) <= maxAdminCredits {
		milli = int64(math.Round(body.Credits * plans.MilliPerCredit))
	}
	if milli == 0 {
		writeError(w, http.StatusBadRequest, "invalid_credits",
			fmt.Sprintf("Give or take between 0.001 and %d credits.", maxAdminCredits))
		return
	}
	note := strings.Join(strings.Fields(body.Note), " ")
	if utf8.RuneCountInString(note) > 200 {
		writeError(w, http.StatusBadRequest, "invalid_note", "A note is 200 characters at most.")
		return
	}
	reason, ok := reasonOf(body.Reason)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_reason", fmt.Sprintf("A reason is %d characters at most.", store.MaxAuditReason))
		return
	}
	if note == "" {
		note = "Credits from RAK"
		if milli < 0 {
			note = "Credits taken back by RAK"
		}
	}
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		s.failed(w, "an adjustment could not be named", err)
		return
	}
	refID := hex.EncodeToString(raw[:])
	_, _, err := s.store.Charge(ctx, store.CreditEntry{
		UserID: userID, Milli: -milli, Ref: store.RefAdmin, RefID: refID, Note: note,
	}, s.cfg.Now())
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "There is no such account.")
		return
	}
	if err != nil {
		s.failed(w, "credits could not be given", err)
		return
	}
	details, _ := json.Marshal(map[string]any{"credits": plans.CreditsFloat(milli), "note": note, "ref_id": refID})
	s.auditAfter(ctx, store.AuditEntry{Action: "credits.give", UserID: userID, Reason: reason, Details: details})
	admin, _ := auth.UserFrom(ctx)
	s.log.Info("an admin gave credits", "admin", admin.ID, "user", userID, "milli", milli)
	s.adminAccountAnswer(ctx, w, userID)
}

// ---- Projects ----

var projectSorts = map[string]bool{"": true, "cost": true}

// handleAdminProjects is a page of projects, the newest activity first, or
// what their builds cost in a period (?sort=cost&period=): found by part of
// their name, their slug or their owner (?q=), in a state (?state=), their
// owner on a plan (?plan=).
func (s *Server) handleAdminProjects(w http.ResponseWriter, r *http.Request) {
	a := s.adminStoreOr(w)
	if a == nil {
		return
	}
	now := s.cfg.Now()
	page, ok := adminPageOf(w, r)
	if !ok {
		return
	}
	plan, ok := planOfQuery(w, r)
	if !ok {
		return
	}
	state := strings.TrimSpace(r.URL.Query().Get("state"))
	if _, known := store.ProjectStates[state]; state != "" && !known {
		writeError(w, http.StatusBadRequest, "invalid_state", "?state is planning, building, live or failed.")
		return
	}
	sort := strings.TrimSpace(r.URL.Query().Get("sort"))
	if !projectSorts[sort] {
		writeError(w, http.StatusBadRequest, "invalid_sort", "?sort is cost, or none for the newest activity first.")
		return
	}
	_, costSince, ok := periodOfQuery(w, r, "period", "30d", now)
	if !ok {
		return
	}
	rows, total, err := a.AdminProjects(r.Context(), store.ProjectQuery{
		Search: r.URL.Query().Get("q"), State: state, Plan: plan, Sort: sort, CostSince: costSince, Page: page,
	}, now)
	if err != nil {
		s.failed(w, "projects could not be read", err)
		return
	}
	out := make([]adminProjectRow, 0, len(rows))
	for _, row := range rows {
		v := adminProjectRowOf(row.Project)
		active := row.ActiveAt
		v.ActiveAt, v.Owner = &active, adminOwnerOf(row)
		if sort == "cost" {
			cost := row.CostMicros
			v.CostMicros = &cost
		}
		out = append(out, v)
	}
	if err := s.withBackends(r.Context(), out); err != nil {
		s.failed(w, "the projects' backends could not be read", err)
		return
	}
	writeJSON(w, http.StatusOK, listAnswer("projects", out, page, total, moreThan(page, total)))
}

// adminSpec is a project's newest spec as an admin reads it: the plan the
// customer agreed to, not their words.
type adminSpec struct {
	ID        string           `json:"id"`
	Version   int              `json:"version"`
	Kind      store.SpecKind   `json:"kind"`
	Title     string           `json:"title"`
	Summary   string           `json:"summary"`
	Markdown  string           `json:"markdown"`
	Steps     []store.Step     `json:"steps"`
	Status    store.SpecStatus `json:"status"`
	CreatedAt time.Time        `json:"created_at"`
}

// adminBuild is a build as an admin reads it: what it built, where it is,
// how long it took, what it cost RAK and was charged, its Inframan run and
// pull request, and why it failed.
type adminBuild struct {
	ID              string            `json:"id"`
	ProjectID       string            `json:"project_id"`
	Project         *adminProjectRef  `json:"project,omitempty"`
	Owner           *adminUser        `json:"owner,omitempty"`
	Kind            store.BuildKind   `json:"kind"`
	Title           string            `json:"title"`
	Step            int               `json:"step,omitempty"`
	Attempt         int               `json:"attempt"`
	Status          store.BuildStatus `json:"status"`
	Stage           store.BuildStage  `json:"stage"`
	Background      bool              `json:"background"`
	CreatedAt       time.Time         `json:"created_at"`
	StartedAt       *time.Time        `json:"started_at"`
	FinishedAt      *time.Time        `json:"finished_at"`
	DurationSeconds *int64            `json:"duration_seconds"`
	CostMicros      int64             `json:"cost_micros"`
	CostPaise       int64             `json:"cost_paise"`
	Credits         float64           `json:"credits"`
	RunID           string            `json:"run_id,omitempty"`
	RunURL          string            `json:"run_url,omitempty"`
	PRNumber        int               `json:"pr_number,omitempty"`
	PRURL           string            `json:"pr_url,omitempty"`
	Revision        int               `json:"revision,omitempty"`
	Error           string            `json:"error,omitempty"`
}

type adminProjectRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Slug string `json:"slug"`
}

// buildTitle is what a build builds, in words.
func buildTitle(b store.Build) string {
	switch {
	case b.Kind == store.BuildInitial && b.SpecID == "":
		return "Getting ready (before Build it)"
	case b.ChangeRun():
		if first, last := b.ChangeRunFirst(), b.ChangeRunLive(); last > first {
			return fmt.Sprintf("A change, steps %d–%d", first, last)
		}
		return fmt.Sprintf("A change, steps from %d", b.ChangeRunFirst())
	case b.Kind == store.BuildSteps:
		if b.LiveThrough > b.FirstStep {
			return fmt.Sprintf("Steps %d–%d", b.FirstStep, b.LiveThrough)
		}
		return fmt.Sprintf("Steps from %d", max(b.FirstStep, 1))
	case b.Kind == store.BuildChange:
		return "A change"
	case b.Kind == store.BuildMoveToEngine:
		return "Moving to rak-engine"
	case b.Kind == store.BuildRestore:
		return "Going back to an earlier version"
	case b.Kind == store.BuildWalkthrough:
		return "Making the walkthrough"
	case b.Kind == store.BuildFix && b.ChangeID != "":
		return "Fixing a change"
	case b.Kind == store.BuildFix:
		return fmt.Sprintf("Fixing step %d", max(b.Step, 1))
	}
	return fmt.Sprintf("Step %d", max(b.Step, 1))
}

// runAgent is the builder agent a build's run is of, as the orchestrator
// picks it: step 1 and a fix of it on the first builder, everything else on
// the steps agent where the project has one.
func runAgent(b store.Build, builder, steps string) string {
	if steps == "" {
		return builder
	}
	step := b.Step
	if step == 0 && b.Kind == store.BuildInitial {
		step = 1
	}
	if b.Kind == store.BuildInitial || (b.Kind == store.BuildFix && b.ChangeID == "" && step == 1) {
		return builder
	}
	return steps
}

// runURL is where Inframan's console shows a run, "" where RAK does not know
// its console or the run's agent.
func (s *Server) runURL(b store.Build, builder, steps string) string {
	agent := runAgent(b, builder, steps)
	if s.cfg.InframanConsoleURL == "" || b.RunID == "" || agent == "" {
		return ""
	}
	return strings.TrimRight(s.cfg.InframanConsoleURL, "/") + "/agents/" + agent + "/runs/" + b.RunID
}

func (s *Server) adminBuildOf(a store.AdminBuild, withProject bool) adminBuild {
	b := a.Build
	v := adminBuild{
		ID: b.ID, ProjectID: b.ProjectID, Kind: b.Kind, Title: buildTitle(b), Step: b.Step, Attempt: b.Attempt,
		Status: b.Status, Stage: b.Stage, Background: b.Kind == store.BuildInitial && b.SpecID == "",
		CreatedAt: b.CreatedAt, StartedAt: b.StartedAt, FinishedAt: b.FinishedAt,
		CostMicros: b.CostMicros, CostPaise: costPaise(s.cfg.Rates, b.CostMicros), Credits: plans.CreditsFloat(a.CreditsMilli),
		RunID: b.RunID, RunURL: s.runURL(b, a.BuilderServiceID, a.StepsServiceID),
		PRNumber: b.PRNumber, PRURL: b.PRURL, Revision: b.Revision, Error: b.Error,
	}
	if b.StartedAt != nil {
		end := s.cfg.Now()
		if b.FinishedAt != nil {
			end = *b.FinishedAt
		}
		d := int64(max(end.Sub(*b.StartedAt), 0) / time.Second)
		v.DurationSeconds = &d
	}
	if withProject {
		v.Project = &adminProjectRef{ID: b.ProjectID, Name: a.ProjectName, Slug: a.ProjectSlug}
		v.Owner = &adminUser{ID: a.OwnerID, Email: a.OwnerEmail, Name: a.OwnerName}
	}
	return v
}

func (s *Server) adminBuilds(rows []store.AdminBuild, withProject bool) []adminBuild {
	out := make([]adminBuild, 0, len(rows))
	for _, row := range rows {
		out = append(out, s.adminBuildOf(row, withProject))
	}
	return out
}

// costPaise is dollar micros in paise, at RAK's rate.
func costPaise(r plans.Rates, micros int64) int64 {
	return int64(math.Round(float64(micros) * float64(r.PaisePerDollar) / 1_000_000))
}

// projectBuildsPage is how many of a project's builds its page shows first.
const projectBuildsPage = 20

// handleAdminProject is one project: what it is and whose, its plan (the
// spec), its builds, its place in the gallery and how much its conversation
// holds; the conversation itself is read apart (handleAdminConversation).
func (s *Server) handleAdminProject(w http.ResponseWriter, r *http.Request) {
	a := s.adminStoreOr(w)
	if a == nil {
		return
	}
	ctx := r.Context()
	now := s.cfg.Now()
	projectID := r.PathValue("projectId")
	row, facts, err := a.AdminProject(ctx, projectID, now)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "There is no such project.")
		return
	}
	if err != nil {
		s.failed(w, "a project could not be read", err)
		return
	}
	var spec *adminSpec
	switch sp, err := s.store.LatestSpec(ctx, projectID); {
	case err == nil:
		steps := sp.Steps
		if steps == nil {
			steps = []store.Step{}
		}
		spec = &adminSpec{ID: sp.ID, Version: sp.Version, Kind: sp.Kind.OrDefault(), Title: sp.Title, Summary: sp.Summary,
			Markdown: sp.Markdown, Steps: steps, Status: sp.Status, CreatedAt: sp.CreatedAt}
	case !errors.Is(err, store.ErrNotFound):
		s.failed(w, "a project's spec could not be read", err)
		return
	}
	builds, more, err := a.AdminProjectBuilds(ctx, projectID, store.Page{Page: 1, Limit: projectBuildsPage})
	if err != nil {
		s.failed(w, "a project's builds could not be read", err)
		return
	}
	numbers, err := s.store.TestNumbers(ctx, projectID)
	if err != nil {
		s.failed(w, "a project's test numbers could not be read", err)
		return
	}
	audit, _, err := a.AuditLog(ctx, store.AuditQuery{ProjectID: projectID, Page: store.Page{Page: 1, Limit: personAuditRows}})
	if err != nil {
		s.failed(w, "a project's audit log could not be read", err)
		return
	}
	project := adminProjectRowOf(row.Project)
	active, cost := row.ActiveAt, row.CostMicros
	project.ActiveAt, project.CostMicros, project.Owner = &active, &cost, adminOwnerOf(row)
	withMove := []adminProjectRow{project}
	if err := s.withBackends(ctx, withMove); err != nil {
		s.failed(w, "a project's backend could not be read", err)
		return
	}
	project = withMove[0]
	if moves := s.moves(); moves != nil && project.Move != nil {
		// The project's page reads its newest move whole, report and all.
		if m, err := moves.EngineMigration(ctx, project.Move.ID); err == nil {
			v := s.adminMoveOf(m, true)
			project.Move = &v
		}
	}
	tests := make([]map[string]any, 0, len(numbers))
	for _, n := range numbers {
		tests = append(tests, map[string]any{"phone": maskPhone(n.Phone), "created_at": n.CreatedAt})
	}
	// A first build that stopped part-way, which support can try again for
	// the customer (first_build_resume.go); null where there is none.
	all, err := s.store.BuildsOf(ctx, projectID)
	if err != nil {
		s.failed(w, "a project's builds could not be read", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"project": project, "spec": spec,
		"builds": s.adminBuilds(builds, false), "builds_more": more, "first_build_resume": s.firstBuildResumeOf(ctx, all),
		"gallery": s.adminGalleryOf(ctx, row.Project),
		"conversation": map[string]int{
			"messages": facts.Messages, "customer_messages": facts.UserMessages, "conversations": facts.Conversations,
		},
		"cost_paise":   costPaise(s.cfg.Rates, row.CostMicros),
		"test_numbers": tests,
		"audit":        adminAuditRows(audit),
	})
}

// adminGalleryOf is where a project stands in the gallery: whether it serves
// an app, is shown, and was hidden by RAK's staff. Nil where the store keeps
// no gallery or it could not be read (logged).
func (s *Server) adminGalleryOf(ctx context.Context, pr store.Project) map[string]any {
	if s.gallery.st == nil {
		return nil
	}
	g, err := s.gallery.st.GalleryProject(ctx, pr.ID)
	if err != nil {
		s.log.Warn("a project's place in the gallery could not be read", "project", pr.ID, "error", err.Error())
		return nil
	}
	return map[string]any{"live": g.Live(), "shown": galleryShows(g, s.cfg.Now()), "hidden": g.HiddenAt != nil, "hidden_at": g.HiddenAt}
}

// handleAdminProjectBuilds is a page of a project's builds, newest first.
func (s *Server) handleAdminProjectBuilds(w http.ResponseWriter, r *http.Request) {
	a := s.adminStoreOr(w)
	if a == nil {
		return
	}
	page, ok := adminPageOf(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	projectID := r.PathValue("projectId")
	if _, err := s.store.Project(ctx, projectID); errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "There is no such project.")
		return
	} else if err != nil {
		s.failed(w, "a project could not be read", err)
		return
	}
	rows, more, err := a.AdminProjectBuilds(ctx, projectID, page)
	if err != nil {
		s.failed(w, "a project's builds could not be read", err)
		return
	}
	writeJSON(w, http.StatusOK, listAnswer("builds", s.adminBuilds(rows, false), page, -1, more))
}

// handleAdminBuildEvents is a build's stages, as the orchestrator wrote them.
func (s *Server) handleAdminBuildEvents(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	b, err := s.store.Build(ctx, r.PathValue("buildId"))
	if errors.Is(err, store.ErrNotFound) || (err == nil && b.ProjectID != r.PathValue("projectId")) {
		writeError(w, http.StatusNotFound, "not_found", "There is no such build.")
		return
	}
	if err != nil {
		s.failed(w, "a build could not be read", err)
		return
	}
	events, err := s.store.BuildEvents(ctx, b.ID, 0)
	if err != nil {
		s.failed(w, "a build's events could not be read", err)
		return
	}
	if events == nil {
		events = []store.BuildEvent{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": events})
}

// conversationMessages is the most of a conversation an admin reads at once:
// its newest messages.
const conversationMessages = 500

type adminMessage struct {
	ID        int64             `json:"id"`
	Role      store.MessageRole `json:"role"`
	Kind      store.MessageKind `json:"kind"`
	Text      string            `json:"text"`
	CreatedAt time.Time         `json:"created_at"`
	// ReplacedAt is when a retry replaced it, and ReplacedBy that retry: a
	// part of an answer the customer no longer sees.
	ReplacedAt *time.Time `json:"replaced_at,omitempty"`
	ReplacedBy int64      `json:"replaced_by,omitempty"`
	// ViaWhatsApp is a customer's message sent on WhatsApp.
	ViaWhatsApp bool `json:"via_whatsapp,omitempty"`
}

// handleAdminConversation is a project's conversation with the planner, the
// customer's own words: given only for a reason, which is kept in the audit
// log first. Where it cannot be kept, nothing is given. The answers retries
// replaced are in their places, marked, with the retries (who asked, and
// when), and whether the last message may be asked again now (retry, null
// where there is nothing to ask again).
func (s *Server) handleAdminConversation(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var body struct {
		Reason string `json:"reason"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	reason, ok := reasonOf(body.Reason)
	if !ok || utf8.RuneCountInString(reason) < 3 {
		writeError(w, http.StatusBadRequest, "reason_required",
			fmt.Sprintf("Say why you are reading this customer's conversation, in 3 to %d characters.", store.MaxAuditReason))
		return
	}
	pr, err := s.store.Project(ctx, r.PathValue("projectId"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "There is no such project.")
		return
	}
	if err != nil {
		s.failed(w, "a project could not be read", err)
		return
	}
	read := s.store.Messages
	rs := s.retryStore()
	if rs != nil {
		read = rs.MessagesWithReplaced
	}
	msgs, err := read(ctx, pr.ID, conversationMessages+1)
	if err != nil {
		s.failed(w, "a conversation could not be read", err)
		return
	}
	retries := []store.ChatRetry{}
	var retry *retryState
	if rs != nil {
		if retries, err = rs.RetriesOf(ctx, pr.ID, conversationMessages); err != nil {
			s.failed(w, "a conversation's retries could not be read", err)
			return
		}
		if retry, err = s.adminRetryState(ctx, pr); err != nil {
			s.failed(w, "a conversation's last message could not be read", err)
			return
		}
	}
	cut := len(msgs) > conversationMessages
	if cut {
		msgs = msgs[1:]
	}
	details, _ := json.Marshal(map[string]any{"messages": len(msgs), "cut": cut})
	if err := s.audit(ctx, store.AuditEntry{Action: "conversation.view", UserID: pr.UserID, ProjectID: pr.ID,
		Reason: reason, Details: details}); err != nil {
		s.log.Error("a conversation was not shown: its reading could not be kept in the audit log", "project", pr.ID, "error", err.Error())
		writeError(w, http.StatusInternalServerError, "audit_failed",
			"RAK could not record that you read this conversation, so it is not shown. Try again in a moment.")
		return
	}
	out := make([]adminMessage, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, adminMessage{ID: m.ID, Role: m.Role, Kind: m.Kind, Text: m.Text, CreatedAt: m.CreatedAt,
			ReplacedAt: m.ReplacedAt, ReplacedBy: m.ReplacedBy, ViaWhatsApp: m.ViaWhatsApp})
	}
	writeJSON(w, http.StatusOK, map[string]any{"messages": out, "cut": cut, "retries": s.adminRetries(retries), "retry": retry})
}

// ---- Builds, payments and the audit log ----

// activeBuildsMax is the most builds queued or running the builds page shows.
const activeBuildsMax = store.MaxAdminLimit

// handleAdminBuilds is every build queued or running across RAK, oldest
// first, and a page of those that failed in a period (?since=, the last 7
// days unless said), newest first, with why.
func (s *Server) handleAdminBuilds(w http.ResponseWriter, r *http.Request) {
	a := s.adminStoreOr(w)
	if a == nil {
		return
	}
	now := s.cfg.Now()
	page, ok := adminPageOf(w, r)
	if !ok {
		return
	}
	sinceID := strings.TrimSpace(r.URL.Query().Get("since"))
	var since time.Time
	switch sinceID {
	case "1d":
		since = now.Add(-24 * time.Hour)
	case "", "7d":
		sinceID, since = "7d", now.Add(-7*24*time.Hour)
	case "30d":
		since = now.Add(-30 * 24 * time.Hour)
	default:
		writeError(w, http.StatusBadRequest, "invalid_period", "?since is 1d, 7d or 30d.")
		return
	}
	ctx := r.Context()
	active, activeMore, err := a.AdminBuilds(ctx, store.BuildQuery{Active: true, Page: store.Page{Page: 1, Limit: activeBuildsMax}})
	if err != nil {
		s.failed(w, "builds could not be read", err)
		return
	}
	failed, more, err := a.AdminBuilds(ctx, store.BuildQuery{Since: since, Page: page})
	if err != nil {
		s.failed(w, "builds could not be read", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"active": s.adminBuilds(active, true), "active_more": activeMore,
		"failures": s.adminBuilds(failed, true), "since": sinceID, "page": page.Page, "limit": page.Limit, "has_more": more,
		"at": now.UTC(),
	})
}

var paymentStatuses = map[store.PaymentStatus]bool{"": true, store.PaymentCreated: true, store.PaymentPaid: true, store.PaymentFailed: true}

// handleAdminPayments is a page of payments, newest first: of a status
// (?status=), made or paid in a period (?period=), found by the payer or the
// gateway's order (?q=).
func (s *Server) handleAdminPayments(w http.ResponseWriter, r *http.Request) {
	a := s.adminStoreOr(w)
	if a == nil {
		return
	}
	page, ok := adminPageOf(w, r)
	if !ok {
		return
	}
	status := store.PaymentStatus(strings.TrimSpace(r.URL.Query().Get("status")))
	if !paymentStatuses[status] {
		writeError(w, http.StatusBadRequest, "invalid_status", "?status is created, paid or failed.")
		return
	}
	_, since, ok := periodOfQuery(w, r, "period", "all", s.cfg.Now())
	if !ok {
		return
	}
	rows, total, err := a.AdminPayments(r.Context(), store.PaymentQuery{Status: status, Since: since, Search: r.URL.Query().Get("q"), Page: page})
	if err != nil {
		s.failed(w, "payments could not be read", err)
		return
	}
	out := make([]adminPayment, 0, len(rows))
	for _, p := range rows {
		out = append(out, adminPaymentOf(p.Payment, adminUser{ID: p.UserID, Email: p.UserEmail, Name: p.UserName}))
	}
	writeJSON(w, http.StatusOK, listAnswer("payments", out, page, total, moreThan(page, total)))
}

var auditAction = regexp.MustCompile(`^[a-z][a-z_]*(\.[a-z][a-z_]*)*$`)

// handleAdminAudit is a page of the audit log, newest first: of an action or
// its kind (?action=plan), about an account (?user=) or a project
// (?project=).
func (s *Server) handleAdminAudit(w http.ResponseWriter, r *http.Request) {
	a := s.adminStoreOr(w)
	if a == nil {
		return
	}
	page, ok := adminPageOf(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	action := strings.TrimSpace(q.Get("action"))
	if action != "" && !auditAction.MatchString(action) {
		writeError(w, http.StatusBadRequest, "invalid_action", "?action is an action, like plan.give, or its kind, like plan.")
		return
	}
	rows, more, err := a.AuditLog(r.Context(), store.AuditQuery{
		Action: action, UserID: strings.TrimSpace(q.Get("user")), ProjectID: strings.TrimSpace(q.Get("project")), Page: page,
	})
	if err != nil {
		s.failed(w, "the audit log could not be read", err)
		return
	}
	writeJSON(w, http.StatusOK, listAnswer("entries", adminAuditRows(rows), page, -1, more))
}

// ---- The overview ----

// handleAdminOverview is RAK's business in numbers, for a period (?period=
// today, 7d, 30d or all; 7d unless said): signups, plans, payments and
// revenue, credits granted and spent and what the models really cost, and
// what is being built, live, and failing now.
func (s *Server) handleAdminOverview(w http.ResponseWriter, r *http.Request) {
	a := s.adminStoreOr(w)
	if a == nil {
		return
	}
	now := s.cfg.Now()
	periodID, since, ok := periodOfQuery(w, r, "period", "7d", now)
	if !ok {
		return
	}
	day, _ := periodStart("today", now)
	ctx := r.Context()
	o, err := a.AdminOverview(ctx, store.OverviewQuery{
		Since: since, Day: day, Week: now.Add(-7 * 24 * time.Hour), Month: now.Add(-30 * 24 * time.Hour), Now: now,
	})
	if err != nil {
		s.failed(w, "the overview could not be read", err)
		return
	}
	var onWall *int
	if s.gallery.st != nil {
		rows, err := s.gallery.st.GalleryProjects(ctx)
		if err != nil {
			s.failed(w, "the gallery could not be read", err)
			return
		}
		n := 0
		for _, p := range rows {
			if galleryShows(p, now) {
				n++
			}
		}
		onWall = &n
	}
	rates := s.cfg.Rates
	recorded := o.BuildCostMicros + o.PreviewCostMicros
	byPlan := map[plans.ID]int{}
	for _, p := range plans.Given() {
		byPlan[p.ID] = o.ByPlan[p.ID]
	}
	projects := map[string]int{}
	for state := range store.ProjectStates {
		projects[state] = 0
	}
	total := 0
	for status, n := range o.ProjectsByStatus {
		projects[store.StateOf(status)] += n
		total += n
	}
	var periodStartAt *time.Time
	if !since.IsZero() {
		t := since.UTC()
		periodStartAt = &t
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"period": map[string]any{"id": periodID, "since": periodStartAt, "until": now.UTC()},
		"signups": map[string]int{
			"today": o.SignupsDay, "week": o.SignupsWeek, "month": o.SignupsMonth, "period": o.SignupsPeriod,
		},
		"people":  map[string]any{"total": o.People, "by_plan": byPlan},
		"paying":  o.Paying,
		"revenue": map[string]any{"paise": o.RevenuePaise, "gst_paise": o.GSTPaise, "payments": o.Payments},
		"credits": map[string]any{
			"granted": plans.CreditsFloat(o.GrantedMilli), "given": plans.CreditsFloat(o.GivenMilli),
			"taken": plans.CreditsFloat(o.TakenMilli), "spent": plans.CreditsFloat(o.SpentMilli),
			"spent_by": map[string]float64{
				"planner": plans.CreditsFloat(o.SpentPlannerMilli), "builds": plans.CreditsFloat(o.SpentBuildsMilli),
				"sms": plans.CreditsFloat(o.SpentSMSMilli),
			},
			// What the credits spent are worth at a credit's real cost.
			"spent_paise": rates.PaiseOfMilli(o.SpentMilli),
		},
		"cost": map[string]any{
			"builds_micros": o.BuildCostMicros, "previews_micros": o.PreviewCostMicros, "micros": recorded,
			"paise": costPaise(rates, recorded),
			// The planner's turns are kept as the credits they were charged
			// alone: their cost, at a credit's real cost.
			"planner_paise": rates.PaiseOfMilli(o.SpentPlannerMilli),
		},
		"projects": map[string]any{"by_state": projects, "total": total},
		"builds": map[string]int{
			"running": o.BuildsRunning, "queued": o.BuildsQueued, "background": o.BuildsBackground,
		},
		"failures": map[string]any{"day": o.FailedDay, "recent": s.adminBuilds(o.Failures, true)},
		"apps":     map[string]any{"live": o.AppsLive, "on_wall": onWall},
	})
}

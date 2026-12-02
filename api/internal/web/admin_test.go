package web

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/auth"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// adminRig is a rig with one admin, its log kept for what it must never
// say, and Inframan's console known so a build's run is linked.
func adminRig(t *testing.T) (*rig, *customer, *syncBuffer) {
	t.Helper()
	logs := &syncBuffer{}
	r := newAccountRig(t, Config{
		AdminEmails: []string{"boss@rak.example"}, InframanConsoleURL: "https://alpha.inframan.example/",
		Now: time.Now, Logger: slog.New(slog.NewTextHandler(logs, nil)),
	})
	return r, r.customer("boss@rak.example"), logs
}

// auditRows is the audit log as the admin reads it.
func auditRows(t *testing.T, boss *customer, query string) []map[string]any {
	t.Helper()
	var out struct {
		Entries []map[string]any `json:"entries"`
	}
	if status := boss.do("GET", "/api/admin/audit"+query, nil, &out); status != 200 {
		t.Fatalf("the audit log %d", status)
	}
	return out.Entries
}

func TestEveryAdminRouteIsAnAdminsAlone(t *testing.T) {
	r, boss, _ := adminRig(t)
	rosa := r.customer("rosa@example.com")
	pr := rosa.project("Bakery")
	b := must(r.store.CreateBuild(context.Background(), store.Build{ProjectID: pr.ID, Kind: store.BuildInitial, Step: 1}))
	routes := []struct {
		method, path string
		body         any
	}{
		{"GET", "/api/admin/overview", nil},
		{"GET", "/api/admin/accounts", nil},
		{"GET", "/api/admin/accounts/" + rosa.user.ID, nil},
		{"GET", "/api/admin/accounts/" + rosa.user.ID + "/ledger", nil},
		{"POST", "/api/admin/accounts/" + rosa.user.ID + "/plan", map[string]any{"plan": "pro", "days": 30}},
		{"POST", "/api/admin/accounts/" + rosa.user.ID + "/credits", map[string]any{"credits": 5}},
		{"GET", "/api/admin/projects", nil},
		{"GET", "/api/admin/projects/" + pr.ID, nil},
		{"GET", "/api/admin/projects/" + pr.ID + "/builds", nil},
		{"GET", "/api/admin/projects/" + pr.ID + "/builds/" + b.ID + "/events", nil},
		{"POST", "/api/admin/projects/" + pr.ID + "/conversation", map[string]any{"reason": "To read it"}},
		{"GET", "/api/admin/builds", nil},
		{"GET", "/api/admin/payments", nil},
		{"GET", "/api/admin/audit", nil},
		{"GET", "/api/admin/migrations/engine", nil},
		{"GET", "/api/admin/projects/" + pr.ID + "/android", nil},
		{"GET", "/api/admin/projects/" + pr.ID + "/walkthrough", nil},
	}
	// Routes whose answer to the admin is tried elsewhere (an app not live
	// has no Android build: android_admin_test.go), refused all the same.
	refusedOnly := []struct {
		method, path string
		body         any
	}{
		{"POST", "/api/admin/projects/" + pr.ID + "/android/builds", map[string]any{"kind": "apk"}},
		{"GET", "/api/admin/projects/" + pr.ID + "/android/builds/" + b.ID + "/file", nil},
		// Without RAK's GitHub App here it writes nothing: admin_builders_test.go.
		{"POST", "/api/admin/builders/refresh", map[string]any{"project_ids": []string{pr.ID}, "reason": "Refresh them"}},
		// With nothing said, nothing to ask again: retry_test.go.
		{"POST", "/api/admin/projects/" + pr.ID + "/conversation/retry", map[string]any{"message_id": 1, "reason": "To try"}},
		// An app not live has no walkthrough to make: walkthrough_test.go.
		{"POST", "/api/admin/projects/" + pr.ID + "/walkthrough", map[string]any{"reason": "To make it"}},
		{"GET", "/api/admin/projects/" + pr.ID + "/walkthrough/images/1", nil},
		// Its build is queued, so nothing to try again: first_build_resume_test.go.
		{"POST", "/api/admin/projects/" + pr.ID + "/build/resume", nil},
	}
	// To a customer, and to no one signed in, every route is not there: it
	// says nothing of what is behind it, and does nothing.
	for _, c := range append(routes, refusedOnly...) {
		if status, code := rosa.refused(c.method, c.path, c.body); status != 404 || code != "not_found" {
			t.Fatalf("a customer %s %s: %d %s", c.method, c.path, status, code)
		}
		if c.method == "GET" {
			var e apiError
			if status := r.getWithoutSession(c.path, &e); status != 404 || e.Code != "not_found" {
				t.Fatalf("signed out %s: %d %+v", c.path, status, e)
			}
		}
	}
	if a := rosa.account(); a.Plan.ID != plans.Free || len(a.Recent) != 0 {
		t.Fatalf("a customer's admin requests changed something: %+v", a)
	}
	if rows := auditRows(t, boss, ""); len(rows) != 0 {
		t.Fatalf("a customer's requests were kept as an admin's: %+v", rows)
	}
	// To the admin, each answers.
	for _, c := range routes {
		var out map[string]any
		if status := boss.do(c.method, c.path, c.body, &out); status != 200 {
			t.Fatalf("the admin %s %s: %d %v", c.method, c.path, status, out)
		}
	}
}

func TestTheAccountsListIsPagedAndFound(t *testing.T) {
	r, boss, _ := adminRig(t)
	for _, email := range []string{"rosa@bakery.example", "sam@salon.example", "pria@dairy.example"} {
		r.customer(email)
	}
	r.customer("raj@salon.example").onPlan(plans.Pro)

	type page struct {
		Accounts []adminAnswer `json:"accounts"`
		Total    int           `json:"total"`
		Page     int           `json:"page"`
		Limit    int           `json:"limit"`
		HasMore  bool          `json:"has_more"`
	}
	var p page
	if status := boss.do("GET", "/api/admin/accounts?limit=2", nil, &p); status != 200 || len(p.Accounts) != 2 ||
		p.Total != 5 || !p.HasMore || p.Page != 1 || p.Limit != 2 {
		t.Fatalf("the first page %d %+v", status, p)
	}
	if p.Accounts[0].User.Email != "raj@salon.example" {
		t.Fatalf("not newest first %+v", p.Accounts)
	}
	if boss.do("GET", "/api/admin/accounts?limit=2&page=3", nil, &p); len(p.Accounts) != 1 || p.HasMore ||
		p.Accounts[0].User.Email != "boss@rak.example" {
		t.Fatalf("the last page %+v", p)
	}
	if boss.do("GET", "/api/admin/accounts?q=SALON", nil, &p); p.Total != 2 || len(p.Accounts) != 2 {
		t.Fatalf("found by email %+v", p)
	}
	if boss.do("GET", "/api/admin/accounts?plan=pro", nil, &p); p.Total != 1 || p.Accounts[0].User.Email != "raj@salon.example" ||
		p.Accounts[0].Plan != plans.Pro {
		t.Fatalf("on Pro %+v", p)
	}
	if boss.do("GET", "/api/admin/accounts?since=today", nil, &p); p.Total != 5 {
		t.Fatalf("made today %+v", p)
	}
	var raw map[string]any
	boss.do("GET", "/api/admin/accounts?q=rosa", nil, &raw)
	row := raw["accounts"].([]any)[0].(map[string]any)
	if row["sign_ins"].([]any)[0] != "dev" || row["created_at"] == nil || row["last_seen_at"] == nil {
		t.Fatalf("an account's row %+v", row)
	}
	for _, q := range []struct{ query, code string }{
		{"?page=0", "invalid_page"}, {"?limit=500", "invalid_page"}, {"?page=x", "invalid_page"},
		{"?plan=gold", "invalid_plan"}, {"?since=yesterday", "invalid_period"}, {"?sort=name", "invalid_sort"},
		{"?sort=spent&period=1y", "invalid_period"},
	} {
		if status, code := boss.refused("GET", "/api/admin/accounts"+q.query, nil); status != 400 || code != q.code {
			t.Fatalf("%s: %d %s", q.query, status, code)
		}
	}
}

func TestAPersonsPageAndWhatIsDoneThereIsAudited(t *testing.T) {
	r, boss, logs := adminRig(t)
	ctx := context.Background()
	rosa := r.customer("rosa@example.com")
	pr := rosa.project("Bakery")
	must(r.pg.CreatePayment(ctx, store.Payment{UserID: rosa.user.ID, Product: plans.GoLiveMonth, AmountPaise: 58882, GSTPaise: 8982, OrderID: "order_rosa"}))
	if _, _, _, err := r.pg.MarkPaymentPaid(ctx, "order_rosa", "pay_rosa", time.Now()); err != nil {
		t.Fatal(err)
	}
	path := "/api/admin/accounts/" + rosa.user.ID

	// The plan and the credits, each with why.
	var got struct{ Account adminAnswer }
	if status := boss.do("POST", path+"/plan", map[string]any{"plan": "pro", "days": 30, "reason": " A month   to try Pro "}, &got); status != 200 ||
		got.Account.Plan != plans.Pro {
		t.Fatalf("a plan %d %+v", status, got)
	}
	if status := boss.do("POST", path+"/credits", map[string]any{"credits": 5, "note": "Sorry about the outage", "reason": "Tuesday's outage"}, &got); status != 200 ||
		got.Account.Balance != 105 {
		t.Fatalf("credits %d %+v", status, got)
	}
	// A reason too long is refused before anything is done.
	if status, code := boss.refused("POST", path+"/credits", map[string]any{"credits": 1, "reason": strings.Repeat("x", 501)}); status != 400 ||
		code != "invalid_reason" {
		t.Fatalf("a long reason %d %s", status, code)
	}

	var person struct {
		Account    adminAnswer `json:"account"`
		Period     struct{ Balance, Granted, Spent, Work, Given float64 }
		Ledger     []adminEntry
		LedgerMore bool `json:"ledger_more"`
		Payments   []adminPayment
		Projects   []adminProjectRow
		Audit      []adminAuditRow
	}
	if status := boss.do("GET", path, nil, &person); status != 200 {
		t.Fatalf("the person %d", status)
	}
	if person.Account.User.Email != "rosa@example.com" || person.Account.Plan != plans.Pro || person.Period.Balance != 105 {
		t.Fatalf("the account %+v", person)
	}
	// The gift is the month's admins', not negative spending.
	if person.Period.Spent != -5 || person.Period.Work != 0 || person.Period.Given != 5 {
		t.Fatalf("the month %+v", person.Period)
	}
	if len(person.Ledger) != 1 || person.Ledger[0].Credits != -5 || person.Ledger[0].Note != "Sorry about the outage" ||
		person.Ledger[0].Reason != "Tuesday's outage" || person.Ledger[0].AdminEmail != "boss@rak.example" || person.LedgerMore {
		t.Fatalf("the ledger %+v", person.Ledger)
	}
	if len(person.Payments) != 1 || person.Payments[0].ProductName != "Go Live, one month" || person.Payments[0].Status != store.PaymentPaid {
		t.Fatalf("the payments %+v", person.Payments)
	}
	if len(person.Projects) != 1 || person.Projects[0].ID != pr.ID || person.Projects[0].State != "planning" {
		t.Fatalf("the projects %+v", person.Projects)
	}
	if len(person.Audit) != 2 || person.Audit[0].Action != "credits.give" || person.Audit[1].Action != "plan.give" ||
		person.Audit[1].Reason != "A month to try Pro" || person.Audit[0].AdminEmail != "boss@rak.example" {
		t.Fatalf("the audit %+v", person.Audit)
	}
	var plan map[string]any
	_ = json.Unmarshal(person.Audit[1].Details, &plan)
	if plan["plan"] != "pro" || plan["days"] != 30.0 || plan["until"] == nil {
		t.Fatalf("what the plan's row says %+v", plan)
	}

	var ledger struct {
		Entries []adminEntry `json:"entries"`
		HasMore bool         `json:"has_more"`
	}
	if status := boss.do("GET", path+"/ledger?page=2&limit=1", nil, &ledger); status != 200 || len(ledger.Entries) != 0 || ledger.HasMore {
		t.Fatalf("the ledger's second page %d %+v", status, ledger)
	}
	if status, _ := boss.refused("GET", "/api/admin/accounts/"+"00000000-0000-4000-8000-000000000000", nil); status != 404 {
		t.Fatalf("no such person %d", status)
	}
	if strings.Contains(logs.String(), "rosa@example.com") {
		t.Fatalf("the log names a customer: %s", logs.String())
	}
}

func TestAProjectsPageAndItsConversationReadOnlyForAReason(t *testing.T) {
	r, boss, logs := adminRig(t)
	ctx := context.Background()
	rosa := r.customer("rosa@example.com")
	pr := rosa.project("Bakery")
	spec := must(r.pg.ProposeSpec(ctx, pr.ID, store.SpecWebApp, "Cake orders", "Customers order cakes.", "# Cakes",
		[]store.Step{{Title: "Order a cake"}, {Title: "Pay"}}))
	must(r.pg.AcceptSpec(ctx, spec.ID))
	pr = must(r.pg.Project(ctx, pr.ID))
	pr.Status, pr.LiveURL, pr.RepoFullName = store.ProjectLive, "https://web-bakery.prod.inframan.live", "rak-apps/bakery"
	pr.BuilderServiceID, pr.StepsServiceID = "svc-builder", "svc-steps"
	if err := r.pg.UpdateProject(ctx, pr); err != nil {
		t.Fatal(err)
	}
	b := must(r.store.CreateBuild(ctx, store.Build{ProjectID: pr.ID, Kind: store.BuildInitial, SpecID: spec.ID, Step: 1}))
	started, finished := time.Now().Add(-20*time.Minute), time.Now().Add(-5*time.Minute)
	b.Status, b.Stage, b.RunID, b.CostMicros, b.StartedAt, b.FinishedAt = store.BuildFailed, store.StageRelease, "run-1", 1_000_000, &started, &finished
	b.Error = "The release failed: the api did not start."
	must0(t, r.store.UpdateBuild(ctx, b))
	must2(r.pg.Charge(ctx, store.CreditEntry{UserID: rosa.user.ID, ProjectID: pr.ID, Milli: 8800, Ref: store.RefBuildRun, RefID: "run-1", Note: "Building step 1"}, time.Now()))
	must0(t, r.pg.AddBuildEvent(ctx, b.ID, store.StageRelease, "The release failed."))
	must(r.pg.AddTestNumber(ctx, store.TestNumber{ProjectID: pr.ID, Phone: "9876543210", CodeHash: []byte("h")}))
	must(r.pg.AddMessage(ctx, store.Message{ProjectID: pr.ID, Role: store.RoleUser, Text: "My secret cake recipe is lemon"}))
	must(r.pg.AddMessage(ctx, store.Message{ProjectID: pr.ID, Role: store.RoleAssistant, Text: "Lovely, tell me more."}))

	path := "/api/admin/projects/" + pr.ID
	resp := boss.request("GET", path, nil, true)
	raw := readBody(t, resp)
	if resp.StatusCode != 200 {
		t.Fatalf("the project %d %s", resp.StatusCode, raw)
	}
	// The conversation's words are never in the project's page.
	if strings.Contains(raw, "lemon") || strings.Contains(raw, "tell me more") {
		t.Fatalf("the project's page says the conversation: %s", raw)
	}
	if strings.Contains(raw, "9876543210") || !strings.Contains(raw, "••••••3210") {
		t.Fatalf("a test number not masked: %s", raw)
	}
	var page struct {
		Project      adminProjectRow
		Spec         *adminSpec
		Builds       []adminBuild
		Gallery      map[string]any
		Conversation map[string]int
		TestNumbers  []map[string]any `json:"test_numbers"`
	}
	_ = json.Unmarshal([]byte(raw), &page)
	if page.Project.State != "live" || page.Project.RepoURL != "https://github.com/rak-apps/bakery" || page.Project.Owner.Email != "rosa@example.com" ||
		page.Spec == nil || page.Spec.Title != "Cake orders" || len(page.Spec.Steps) != 2 {
		t.Fatalf("the project %+v", page)
	}
	if len(page.Builds) != 1 {
		t.Fatalf("the builds %+v", page.Builds)
	}
	if got := page.Builds[0]; got.Title != "Step 1" || got.Credits != 8.8 || got.CostMicros != 1_000_000 || got.CostPaise != 8800 ||
		got.RunURL != "https://alpha.inframan.example/agents/svc-builder/runs/run-1" || got.Error == "" ||
		got.DurationSeconds == nil || *got.DurationSeconds != 900 {
		t.Fatalf("the build %+v", got)
	}
	if page.Gallery["live"] != true || page.Gallery["shown"] != true || page.Gallery["hidden"] != false {
		t.Fatalf("the gallery %+v", page.Gallery)
	}
	if page.Conversation["messages"] != 2 || page.Conversation["customer_messages"] != 1 {
		t.Fatalf("the conversation's size %+v", page.Conversation)
	}
	var events struct{ Events []store.BuildEvent }
	if status := boss.do("GET", path+"/builds/"+b.ID+"/events", nil, &events); status != 200 || len(events.Events) != 1 {
		t.Fatalf("the build's events %d %+v", status, events)
	}
	other := r.customer("sam@example.com").project("Salon")
	if status, _ := boss.refused("GET", "/api/admin/projects/"+other.ID+"/builds/"+b.ID+"/events", nil); status != 404 {
		t.Fatalf("another project's build %d", status)
	}

	// The conversation: only for a reason, and the reading is kept first.
	for _, body := range []any{map[string]any{}, map[string]any{"reason": "  hi "}, map[string]any{"reason": strings.Repeat("x", 501)}} {
		if status, code := boss.refused("POST", path+"/conversation", body); status != 400 || code != "reason_required" {
			t.Fatalf("no reason %v: %d %s", body, status, code)
		}
	}
	if rows := auditRows(t, boss, "?action=conversation"); len(rows) != 0 {
		t.Fatalf("a refused reading was kept %+v", rows)
	}
	var convo struct {
		Messages []adminMessage
		Cut      bool
	}
	if status := boss.do("POST", path+"/conversation", map[string]any{"reason": "She asked why the planner stopped"}, &convo); status != 200 ||
		len(convo.Messages) != 2 || convo.Messages[0].Text != "My secret cake recipe is lemon" || convo.Cut {
		t.Fatalf("the conversation %d %+v", status, convo)
	}
	rows := auditRows(t, boss, "?action=conversation.view")
	if len(rows) != 1 || rows[0]["reason"] != "She asked why the planner stopped" || rows[0]["project_id"] != pr.ID ||
		rows[0]["user_id"] != rosa.user.ID || rows[0]["admin_email"] != "boss@rak.example" || rows[0]["project_name"] != "Bakery" {
		t.Fatalf("the reading's row %+v", rows)
	}
	if strings.Contains(logs.String(), "lemon") || strings.Contains(logs.String(), "rosa@example.com") {
		t.Fatalf("the log says a customer's words: %s", logs.String())
	}

	// Hidden from the gallery: the gallery's own route, kept in the log too,
	// with the project's owner.
	if status := boss.do("POST", "/api/admin/projects/"+pr.ID+"/gallery", map[string]bool{"hidden": true}, nil); status != 200 {
		t.Fatalf("hide %d", status)
	}
	rows = auditRows(t, boss, "?project="+pr.ID)
	if len(rows) != 2 || rows[0]["action"] != "gallery.hide" || rows[0]["user_id"] != rosa.user.ID {
		t.Fatalf("the hide's row %+v", rows)
	}
	if rows := auditRows(t, boss, "?action=gallery&user="+rosa.user.ID); len(rows) != 1 {
		t.Fatalf("by kind and account %+v", rows)
	}
	if status, code := boss.refused("GET", "/api/admin/audit?action=DROP", nil); status != 400 || code != "invalid_action" {
		t.Fatalf("a bad action %d %s", status, code)
	}
}

// failingAudit is a store whose audit log refuses every row.
type failingAudit struct{ *store.Postgres }

func (failingAudit) AddAudit(context.Context, store.AuditEntry) (store.AuditEntry, error) {
	return store.AuditEntry{}, errors.New("the audit log is down")
}

func TestAConversationIsNotShownWhereItsReadingCannotBeKept(t *testing.T) {
	pg := testStore(t)
	fr := newRigOver(t, failingAudit{pg}, pg, Config{AdminEmails: []string{"boss@rak.example"}, Now: time.Now})
	boss := fr.customer("boss@rak.example")
	rosa := fr.customer("rosa@example.com")
	pr := rosa.project("Bakery")
	must(pg.AddMessage(context.Background(), store.Message{ProjectID: pr.ID, Role: store.RoleUser, Text: "private words"}))
	resp := boss.request("POST", "/api/admin/projects/"+pr.ID+"/conversation", map[string]any{"reason": "Checking a complaint"}, true)
	raw := readBody(t, resp)
	if resp.StatusCode != http.StatusInternalServerError || strings.Contains(raw, "private words") || !strings.Contains(raw, "audit_failed") {
		t.Fatalf("shown unkept: %d %s", resp.StatusCode, raw)
	}
	// An action already taken stands, its row's failure said in the log.
	var got struct{ Account adminAnswer }
	if status := boss.do("POST", "/api/admin/accounts/"+rosa.user.ID+"/credits", map[string]any{"credits": 1}, &got); status != 200 ||
		got.Account.Balance != 9 {
		t.Fatalf("credits given %d %+v", status, got)
	}
}

// newRigOver is a rig whose web API is over st, a store made over pg.
func newRigOver(t *testing.T, st store.Store, pg *store.Postgres, cfg Config) *rig {
	t.Helper()
	pl := &fakePlanner{}
	au := auth.New(auth.Config{PublicURL: "https://rak.example", DevLogin: true}, st)
	cfg.Heartbeat, cfg.CardPoll = 20*time.Millisecond, 10*time.Millisecond
	srv := httptest.NewTLSServer(New(cfg, st, pl, au))
	t.Cleanup(srv.Close)
	return &rig{t: t, store: st, pg: pg, planner: pl, srv: srv}
}

func readBody(t *testing.T, resp *http.Response) string {
	t.Helper()
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func must0(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func must2[A, B any](a A, b B, err error) (A, B) {
	if err != nil {
		panic(err)
	}
	return a, b
}

func TestTheBuildsPaymentsAndOverviewLists(t *testing.T) {
	r, boss, _ := adminRig(t)
	ctx := context.Background()
	rosa := r.customer("rosa@example.com")
	pr := rosa.project("Bakery")
	spec := must(r.pg.ProposeSpec(ctx, pr.ID, store.SpecWebApp, "Cakes", "s", "m", nil))
	must(r.pg.AcceptSpec(ctx, spec.ID))
	running := must(r.store.CreateBuild(ctx, store.Build{ProjectID: pr.ID, Kind: store.BuildInitial, SpecID: spec.ID, Step: 1}))
	started := time.Now().Add(-3 * time.Minute)
	running.Status, running.StartedAt, running.Stage = store.BuildRunning, &started, store.StageRun
	must0(t, r.store.UpdateBuild(ctx, running))
	salon := r.customer("sam@example.com").project("Salon")
	failed := must(r.store.CreateBuild(ctx, store.Build{ProjectID: salon.ID, Kind: store.BuildChange}))
	done := time.Now().Add(-2 * time.Hour)
	failed.Status, failed.FinishedAt, failed.Error = store.BuildFailed, &done, "out_of_credits: The builder needs 2 credits to start."
	must0(t, r.store.UpdateBuild(ctx, failed))
	must(r.pg.CreatePayment(ctx, store.Payment{UserID: rosa.user.ID, Product: plans.ProMonth, AmountPaise: 207680, GSTPaise: 31680, OrderID: "o1"}))
	if _, _, _, err := r.pg.MarkPaymentPaid(ctx, "o1", "p1", time.Now()); err != nil {
		t.Fatal(err)
	}

	var builds struct {
		Active   []adminBuild
		Failures []adminBuild
		Since    string
		HasMore  bool `json:"has_more"`
	}
	if status := boss.do("GET", "/api/admin/builds", nil, &builds); status != 200 || len(builds.Active) != 1 || len(builds.Failures) != 1 ||
		builds.Since != "7d" {
		t.Fatalf("the builds %d %+v", status, builds)
	}
	if a := builds.Active[0]; a.ID != running.ID || a.Project.Name != "Bakery" || a.Owner.Email != "rosa@example.com" ||
		a.DurationSeconds == nil || *a.DurationSeconds < 170 {
		t.Fatalf("the running build %+v", a)
	}
	if f := builds.Failures[0]; f.ID != failed.ID || f.Title != "A change" || !strings.HasPrefix(f.Error, "out_of_credits") {
		t.Fatalf("the failure %+v", f)
	}
	if boss.do("GET", "/api/admin/builds?since=1d", nil, &builds); len(builds.Failures) != 1 {
		t.Fatalf("today's failures %+v", builds)
	}
	if status, code := boss.refused("GET", "/api/admin/builds?since=2y", nil); status != 400 || code != "invalid_period" {
		t.Fatalf("a bad period %d %s", status, code)
	}

	var pays struct {
		Payments []adminPayment
		Total    int
	}
	if status := boss.do("GET", "/api/admin/payments?status=paid&period=today", nil, &pays); status != 200 || pays.Total != 1 ||
		pays.Payments[0].User.Email != "rosa@example.com" || pays.Payments[0].Plan != plans.Pro || pays.Payments[0].AmountPaise != 207680 {
		t.Fatalf("the payments %d %+v", status, pays)
	}
	if status, code := boss.refused("GET", "/api/admin/payments?status=refunded", nil); status != 400 || code != "invalid_status" {
		t.Fatalf("a bad status %d %s", status, code)
	}

	var projects struct {
		Projects []adminProjectRow
		Total    int
	}
	if boss.do("GET", "/api/admin/projects?q=salon", nil, &projects); projects.Total != 1 || projects.Projects[0].Owner.Email != "sam@example.com" {
		t.Fatalf("projects found %+v", projects)
	}
	if status, code := boss.refused("GET", "/api/admin/projects?state=sleeping", nil); status != 400 || code != "invalid_state" {
		t.Fatalf("a bad state %d %s", status, code)
	}

	var o struct {
		Period  struct{ ID string }
		Signups map[string]int
		People  struct {
			Total  int
			ByPlan map[string]int `json:"by_plan"`
		}
		Paying   int
		Revenue  struct{ Paise int64 }
		Projects struct {
			ByState map[string]int `json:"by_state"`
			Total   int
		}
		Builds   map[string]int
		Failures struct {
			Day    int
			Recent []adminBuild
		}
		Apps struct {
			Live   int
			OnWall *int `json:"on_wall"`
		}
	}
	if status := boss.do("GET", "/api/admin/overview?period=30d", nil, &o); status != 200 {
		t.Fatalf("the overview %d", status)
	}
	if o.Period.ID != "30d" || o.Signups["today"] != 3 || o.People.Total != 3 || o.People.ByPlan["pro"] != 1 || o.Paying != 1 ||
		o.Revenue.Paise != 207680 || o.Projects.Total != 2 || o.Projects.ByState["planning"] != 2 || o.Builds["running"] != 1 ||
		o.Builds["background"] != 0 ||
		o.Failures.Day != 1 || len(o.Failures.Recent) != 1 || o.Apps.OnWall == nil || *o.Apps.OnWall != 0 {
		t.Fatalf("the overview %+v", o)
	}
	if boss.do("GET", "/api/admin/overview", nil, &o); o.Period.ID != "7d" {
		t.Fatalf("the default period %+v", o.Period)
	}
	if status, code := boss.refused("GET", "/api/admin/overview?period=forever", nil); status != 400 || code != "invalid_period" {
		t.Fatalf("a bad period %d %s", status, code)
	}
}

func TestPhonesAreMaskedToTheirLastFour(t *testing.T) {
	for in, want := range map[string]string{"9876543210": "••••••3210", "123": "•••", "": "", "1234": "••••", "12345": "•2345"} {
		if got := maskPhone(in); got != want {
			t.Fatalf("maskPhone(%q) = %q", in, got)
		}
	}
}

func TestARunIsLinkedOnTheAgentThatRanIt(t *testing.T) {
	for _, c := range []struct {
		b     store.Build
		steps string
		want  string
	}{
		{store.Build{Kind: store.BuildInitial}, "steps", "builder"},
		{store.Build{Kind: store.BuildFix, Step: 1}, "steps", "builder"},
		{store.Build{Kind: store.BuildFix, Step: 2}, "steps", "steps"},
		{store.Build{Kind: store.BuildFix, Step: 1, ChangeID: "c"}, "steps", "steps"},
		{store.Build{Kind: store.BuildSteps, Step: 2}, "steps", "steps"},
		{store.Build{Kind: store.BuildChange}, "", "builder"},
	} {
		if got := runAgent(c.b, "builder", c.steps); got != c.want {
			t.Fatalf("%+v: %s", c.b, got)
		}
	}
}

package store

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/plans"
)

// exec runs a statement of a test's own, the test failing where it fails.
func exec(t *testing.T, st *Postgres, sql string, args ...any) {
	t.Helper()
	if _, err := st.pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

// madeAt sets when an account was made.
func madeAt(t *testing.T, st *Postgres, u User, at time.Time) {
	t.Helper()
	exec(t, st, "UPDATE users SET created_at = $2 WHERE id = $1", u.ID, at)
}

func TestTheAdminsAccountsArePagedFoundAndSorted(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	rosa := newUser(t, st, "rosa@bakery.example")
	exec(t, st, "UPDATE users SET name = 'Rosa Baker' WHERE id = $1", rosa.ID)
	sam := newUser(t, st, "sam@salon.example")
	pria := newUser(t, st, "pria@dairy.example")
	old := newUser(t, st, "old_100%@example.com")
	dev := must(st.UpsertGoogleUser(ctx, "dev@example.com", "Dev", "dev:dev@example.com"))
	madeAt(t, st, old, now.Add(-90*24*time.Hour))
	madeAt(t, st, rosa, now.Add(-20*24*time.Hour))
	madeAt(t, st, sam, now.Add(-3*24*time.Hour))
	madeAt(t, st, pria, now.Add(-2*time.Hour))
	madeAt(t, st, dev, now.Add(-time.Hour))

	// Sam is on Pro; Pria's Go Live has ended, so she reads as Free.
	until := now.Add(30 * 24 * time.Hour)
	must2(st.SetPlan(ctx, sam.ID, plans.Pro, &until, now))
	ended := now.Add(-time.Hour)
	must2(st.SetPlan(ctx, pria.ID, plans.GoLive, &ended, now.Add(-48*time.Hour)))

	// Rosa spent 3 credits this week, and was given 5 (no spending).
	bakery := newProject(t, st, rosa, "Bakery")
	// Her bakery has a partner app beside its main one: two apps, one project.
	giveApps(t, st, bakery.ID, partner)
	must2(st.Charge(ctx, CreditEntry{UserID: rosa.ID, Milli: 3000, Ref: RefBuildRun, RefID: "run-rosa", Note: "Building step 1"}, now.Add(-24*time.Hour)))
	must2(st.Charge(ctx, CreditEntry{UserID: rosa.ID, Milli: -5000, Ref: RefAdmin, RefID: "gift-rosa", Note: "Sorry"}, now.Add(-24*time.Hour)))
	// Sam spent 1, long ago.
	must2(st.Charge(ctx, CreditEntry{UserID: sam.ID, Milli: 1000, Ref: RefPlannerTurn, RefID: "c/1", Note: "Planning chat"}, now.Add(-24*time.Hour)))
	exec(t, st, "UPDATE credit_entries SET created_at = $1 WHERE ref_id = 'c/1'", now.Add(-20*24*time.Hour))

	// Last seen: a sign-in, a message, a page in front of them.
	must(st.CreateSession(ctx, sam.ID, time.Hour))
	exec(t, st, "UPDATE sessions SET created_at = $2 WHERE user_id = $1", sam.ID, now.Add(-5*time.Hour))

	all, total, err := st.AdminAccounts(ctx, AccountQuery{}, now)
	if err != nil || total != 5 || len(all) != 5 {
		t.Fatalf("every account %d %d %v", total, len(all), err)
	}
	wantOrder := []string{dev.ID, pria.ID, sam.ID, rosa.ID, old.ID}
	for i, id := range wantOrder {
		if all[i].User.ID != id {
			t.Fatalf("not newest first at %d: %+v", i, all[i].User)
		}
	}
	byID := map[string]AdminAccount{}
	for _, a := range all {
		byID[a.User.ID] = a
	}
	if a := byID[sam.ID]; a.Account.Plan != plans.Pro || !a.PeriodOpen || a.Period.GrantedMilli != 100_000 ||
		a.LastSeenAt == nil || !a.LastSeenAt.Equal(now.Add(-5*time.Hour)) {
		t.Fatalf("sam %+v", a)
	}
	if a := byID[pria.ID]; a.Account.Plan != plans.Free || a.Account.PlanUntil != nil {
		t.Fatalf("pria's ended plan %+v", a.Account)
	}
	if a := byID[rosa.ID]; a.Projects != 1 || a.Apps != 2 || a.Period.SpentMilli != -2000 || !a.PeriodOpen {
		t.Fatalf("rosa %+v", a)
	}
	if a := byID[old.ID]; a.Apps != 0 || a.Period.ID != "" || a.PeriodOpen || a.LastSeenAt != nil {
		t.Fatalf("an account never read has no period %+v", a)
	}
	if got := byID[dev.ID].SignIns(); len(got) != 1 || got[0] != "dev" {
		t.Fatalf("dev's sign-ins %v", got)
	}
	if got := byID[rosa.ID].SignIns(); len(got) != 1 || got[0] != "google" {
		t.Fatalf("rosa's sign-ins %v", got)
	}

	for _, c := range []struct {
		name string
		q    AccountQuery
		want []string
	}{
		{"by a part of the email, any case", AccountQuery{Search: "SALON"}, []string{sam.ID}},
		{"by a part of the name", AccountQuery{Search: "baker"}, []string{rosa.ID}},
		{"a % matched as itself", AccountQuery{Search: "100%"}, []string{old.ID}},
		{"a _ matched as itself", AccountQuery{Search: "d_"}, []string{old.ID}},
		{"on Pro now", AccountQuery{Plan: plans.Pro}, []string{sam.ID}},
		{"on Go Live now: none, Pria's ended", AccountQuery{Plan: plans.GoLive}, nil},
		{"on Free now", AccountQuery{Plan: plans.Free}, []string{dev.ID, pria.ID, rosa.ID, old.ID}},
		{"made this week", AccountQuery{Since: now.Add(-7 * 24 * time.Hour)}, []string{dev.ID, pria.ID, sam.ID}},
		{"a page", AccountQuery{Page: Page{Page: 2, Limit: 2}}, []string{sam.ID, rosa.ID}},
		{"the last page", AccountQuery{Page: Page{Page: 3, Limit: 2}}, []string{old.ID}},
	} {
		rows, n, err := st.AdminAccounts(ctx, c.q, now)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		var got []string
		for _, r := range rows {
			got = append(got, r.User.ID)
		}
		if len(got) != len(c.want) {
			t.Fatalf("%s: %v", c.name, got)
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Fatalf("%s: %v", c.name, got)
			}
		}
		if c.q.Page.Page == 0 && n != len(c.want) {
			t.Fatalf("%s: counted %d", c.name, n)
		}
		if c.q.Page.Page > 0 && n != 5 {
			t.Fatalf("%s: counted %d of every account", c.name, n)
		}
	}

	// Who spent most this week: an admin's gift is no spending.
	spent, _, err := st.AdminAccounts(ctx, AccountQuery{Sort: "spent", SpentSince: now.Add(-7 * 24 * time.Hour)}, now)
	if err != nil || spent[0].User.ID != rosa.ID || spent[0].SpentMilli != 3000 || spent[1].SpentMilli != 0 {
		t.Fatalf("by spending %+v %v", spent, err)
	}
	// Over a month, Sam's turn counts too.
	spent, _, _ = st.AdminAccounts(ctx, AccountQuery{Sort: "spent", SpentSince: now.Add(-30 * 24 * time.Hour), Page: Page{Limit: 2}}, now)
	if len(spent) != 2 || spent[0].User.ID != rosa.ID || spent[1].User.ID != sam.ID || spent[1].SpentMilli != 1000 {
		t.Fatalf("by a month's spending %+v", spent)
	}

	one, err := st.AdminAccount(ctx, sam.ID, now)
	if err != nil || one.User.Email != "sam@salon.example" || one.Account.Plan != plans.Pro {
		t.Fatalf("one account %+v %v", one, err)
	}
	if _, err := st.AdminAccount(ctx, newID(), now); err != ErrNotFound {
		t.Fatalf("no such account %v", err)
	}
	if _, err := st.AdminAccount(ctx, "nope", now); err != ErrNotFound {
		t.Fatalf("no ID %v", err)
	}
}

func TestALedgerSaysWhyAnAdminGaveCredits(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	now := time.Now()
	rosa := newUser(t, st, "rosa@example.com")
	pr := newProject(t, st, rosa, "Bakery")
	must2(st.Charge(ctx, CreditEntry{UserID: rosa.ID, ProjectID: pr.ID, Milli: 1500, Ref: RefBuildRun, RefID: "run-1", Note: "Building step 1"}, now))
	must2(st.Charge(ctx, CreditEntry{UserID: rosa.ID, Milli: -5000, Ref: RefAdmin, RefID: "gift-1", Note: "Sorry about the outage"}, now))
	must2(st.Charge(ctx, CreditEntry{UserID: rosa.ID, Milli: -1000, Ref: RefAdmin, RefID: "gift-2", Note: "A thank you"}, now))
	details, _ := json.Marshal(map[string]any{"ref_id": "gift-1", "credits": 5})
	must(st.AddAudit(ctx, AuditEntry{AdminEmail: "boss@rak.example", Action: "credits.give", UserID: rosa.ID,
		Reason: "The outage on Tuesday", Details: details}))
	// Another account's row of the same entry name is not hers.
	sam := newUser(t, st, "sam@example.com")
	other, _ := json.Marshal(map[string]any{"ref_id": "gift-2"})
	must(st.AddAudit(ctx, AuditEntry{AdminEmail: "boss@rak.example", Action: "credits.give", UserID: sam.ID, Reason: "Not hers", Details: other}))

	rows, more, err := st.AdminLedger(ctx, rosa.ID, Page{Limit: 2})
	if err != nil || !more || len(rows) != 2 {
		t.Fatalf("the first page %+v %v %v", rows, more, err)
	}
	if rows[0].RefID != "gift-2" || rows[0].Reason != "" || rows[1].RefID != "gift-1" ||
		rows[1].Reason != "The outage on Tuesday" || rows[1].AdminEmail != "boss@rak.example" {
		t.Fatalf("the reasons %+v", rows)
	}
	rows, more, _ = st.AdminLedger(ctx, rosa.ID, Page{Page: 2, Limit: 2})
	if more || len(rows) != 1 || rows[0].RefID != "run-1" || rows[0].ProjectName != "Bakery" || rows[0].Milli != 1500 {
		t.Fatalf("the last page %+v %v", rows, more)
	}
	// Her month's gifts are apart from its work.
	acct, err := st.AdminAccount(ctx, rosa.ID, now)
	if err != nil || acct.PeriodAdminMilli != -6000 || acct.Period.SpentMilli != -4500 || acct.SpentMilli != 0 {
		t.Fatalf("her month %+v %v", acct, err)
	}
}

func TestTheAdminsProjectsAreFoundByStateAndActivity(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	rosa := newUser(t, st, "rosa@example.com")
	sam := newUser(t, st, "sam@example.com")
	until := now.Add(30 * 24 * time.Hour)
	must2(st.SetPlan(ctx, sam.ID, plans.Pro, &until, now))

	bakery := newProject(t, st, rosa, "Rosie's Bakery")
	salon := newProject(t, st, sam, "Studio Noor")
	shop := newProject(t, st, sam, "Night Market")
	exec(t, st, "UPDATE projects SET status = 'live', live_url = 'https://salon.example', updated_at = $2 WHERE id = $1", salon.ID, now.Add(-10*time.Hour))
	exec(t, st, "UPDATE projects SET status = 'failed', error = 'The release failed.', updated_at = $2 WHERE id = $1", shop.ID, now.Add(-9*time.Hour))
	exec(t, st, "UPDATE projects SET updated_at = $2 WHERE id = $1", bakery.ID, now.Add(-8*time.Hour))
	// The salon's newest build was written an hour ago: it is the newest
	// activity.
	b := must(st.CreateBuild(ctx, Build{ProjectID: salon.ID, Kind: BuildChange}))
	exec(t, st, "UPDATE builds SET status = 'succeeded', cost_micros = 2500000, finished_at = $2, updated_at = $2 WHERE id = $1", b.ID, now.Add(-time.Hour))
	// The bakery's customer wrote two hours ago.
	must(st.AddMessage(ctx, Message{ProjectID: bakery.ID, Role: RoleUser, Text: "A cake shop"}))
	exec(t, st, "UPDATE messages SET created_at = $2 WHERE project_id = $1", bakery.ID, now.Add(-2*time.Hour))

	rows, total, err := st.AdminProjects(ctx, ProjectQuery{}, now)
	if err != nil || total != 3 || len(rows) != 3 || rows[0].Project.ID != salon.ID || rows[1].Project.ID != bakery.ID ||
		rows[2].Project.ID != shop.ID {
		t.Fatalf("by activity %+v %d %v", rows, total, err)
	}
	if !rows[0].ActiveAt.Equal(now.Add(-time.Hour).Truncate(time.Microsecond)) || rows[0].Owner.Email != "sam@example.com" ||
		rows[0].OwnerAccount.Plan != plans.Pro || rows[0].CostMicros != 2_500_000 {
		t.Fatalf("the salon %+v", rows[0])
	}
	for _, c := range []struct {
		name string
		q    ProjectQuery
		want []string
	}{
		{"live", ProjectQuery{State: "live"}, []string{salon.ID}},
		{"failed", ProjectQuery{State: "failed"}, []string{shop.ID}},
		{"planning", ProjectQuery{State: "planning"}, []string{bakery.ID}},
		{"building", ProjectQuery{State: "building"}, nil},
		{"no such state", ProjectQuery{State: "gone"}, nil},
		{"by its owner", ProjectQuery{Search: "rosa@"}, []string{bakery.ID}},
		{"by its name", ProjectQuery{Search: "noor"}, []string{salon.ID}},
		{"its owner on Pro", ProjectQuery{Plan: plans.Pro}, []string{salon.ID, shop.ID}},
		{"its owner on Free", ProjectQuery{Plan: plans.Free}, []string{bakery.ID}},
		{"a page", ProjectQuery{Page: Page{Page: 2, Limit: 1}}, []string{bakery.ID}},
		{"what it cost, most first", ProjectQuery{Sort: "cost", CostSince: now.Add(-24 * time.Hour), Page: Page{Limit: 1}}, []string{salon.ID}},
		{"none cost anything in the period", ProjectQuery{Sort: "cost", CostSince: now.Add(-time.Minute), Page: Page{Limit: 1}}, []string{salon.ID}},
	} {
		rows, _, err := st.AdminProjects(ctx, c.q, now)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if len(rows) != len(c.want) {
			t.Fatalf("%s: %+v", c.name, rows)
		}
		for i := range rows {
			if rows[i].Project.ID != c.want[i] {
				t.Fatalf("%s: %+v", c.name, rows)
			}
		}
	}

	one, facts, err := st.AdminProject(ctx, bakery.ID, now)
	if err != nil || one.Project.Name != "Rosie's Bakery" || one.Owner.ID != rosa.ID || facts.Messages != 1 ||
		facts.UserMessages != 1 || facts.Conversations != 0 || facts.TestNumbers != 0 {
		t.Fatalf("the bakery %+v %+v %v", one, facts, err)
	}
	if _, _, err := st.AdminProject(ctx, newID(), now); err != ErrNotFound {
		t.Fatalf("no such project %v", err)
	}
}

func TestABuildSaysWhatItsRunsWereCharged(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	rosa := newUser(t, st, "rosa@example.com")
	pr := newProject(t, st, rosa, "Bakery")
	exec(t, st, "UPDATE projects SET builder_service_id = 'svc-builder', steps_service_id = 'svc-steps' WHERE id = $1", pr.ID)

	first := must(st.CreateBuild(ctx, Build{ProjectID: pr.ID, Kind: BuildInitial, Step: 1}))
	// Its first run ended without a pull request; it is on its second.
	exec(t, st, `UPDATE builds SET status = 'failed', run_id = 'run-2', cost_micros = 900000, started_at = $2, finished_at = $3,
		error = 'The release failed: the tests did not pass.' WHERE id = $1`, first.ID, now.Add(-2*time.Hour), now.Add(-time.Hour))
	must0(t, st.AddActivity(ctx, first.ID, []Activity{{RunID: "run-1", Seq: 1, Words: "Reading the spec"}, {RunID: "run-2", Seq: 1, Words: "Again"}}))
	must2(st.Charge(ctx, CreditEntry{UserID: rosa.ID, ProjectID: pr.ID, Milli: 500, Ref: RefBuildRun, RefID: "run-1", Note: "Building step 1"}, now))
	must2(st.Charge(ctx, CreditEntry{UserID: rosa.ID, ProjectID: pr.ID, Milli: 800, Ref: RefBuildRun, RefID: "run-2", Note: "Building step 1"}, now))
	queued := must(st.CreateBuild(ctx, Build{ProjectID: pr.ID, Kind: BuildFix, Step: 1}))

	rows, more, err := st.AdminProjectBuilds(ctx, pr.ID, Page{})
	if err != nil || more || len(rows) != 2 || rows[0].Build.ID != queued.ID || rows[1].Build.ID != first.ID {
		t.Fatalf("the project's builds %+v %v %v", rows, more, err)
	}
	if b := rows[1]; b.CreditsMilli != 1300 || b.Build.CostMicros != 900000 || b.ProjectName != "Bakery" ||
		b.BuilderServiceID != "svc-builder" || b.StepsServiceID != "svc-steps" || b.OwnerEmail != "rosa@example.com" ||
		b.Build.Error == "" {
		t.Fatalf("the failed build %+v", b)
	}

	active, _, err := st.AdminBuilds(ctx, BuildQuery{Active: true})
	if err != nil || len(active) != 1 || active[0].Build.ID != queued.ID || active[0].CreditsMilli != 0 {
		t.Fatalf("active %+v %v", active, err)
	}
	failed, _, err := st.AdminBuilds(ctx, BuildQuery{Since: now.Add(-24 * time.Hour)})
	if err != nil || len(failed) != 1 || failed[0].Build.ID != first.ID {
		t.Fatalf("failed today %+v %v", failed, err)
	}
	if failed, _, _ := st.AdminBuilds(ctx, BuildQuery{Since: now.Add(-time.Minute)}); len(failed) != 0 {
		t.Fatalf("failed in the last minute %+v", failed)
	}
}

func must0(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestTheAdminsPaymentsAreFoundAndCounted(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	rosa := newUser(t, st, "rosa@example.com")
	sam := newUser(t, st, "sam@example.com")
	must(st.CreatePayment(ctx, Payment{UserID: rosa.ID, Product: plans.GoLiveMonth, AmountPaise: 58882, GSTPaise: 8982, OrderID: "order_rosa"}))
	must(st.CreatePayment(ctx, Payment{UserID: sam.ID, Product: plans.ProMonth, AmountPaise: 207680, GSTPaise: 31680, OrderID: "order_sam"}))
	must(st.CreatePayment(ctx, Payment{UserID: sam.ID, Product: plans.ProMonth, AmountPaise: 207680, GSTPaise: 31680, OrderID: "order_sam_2"}))
	if _, _, _, err := st.MarkPaymentPaid(ctx, "order_sam", "pay_1", now); err != nil {
		t.Fatal(err)
	}
	must0(t, st.MarkPaymentFailed(ctx, "order_sam_2"))
	exec(t, st, "UPDATE payments SET created_at = $1 WHERE order_id = 'order_rosa'", now.Add(-40*24*time.Hour))

	rows, total, err := st.AdminPayments(ctx, PaymentQuery{})
	if err != nil || total != 3 || len(rows) != 3 || rows[2].OrderID != "order_rosa" {
		t.Fatalf("every payment %+v %d %v", rows, total, err)
	}
	for _, c := range []struct {
		name string
		q    PaymentQuery
		want []string
	}{
		{"paid", PaymentQuery{Status: PaymentPaid}, []string{"order_sam"}},
		{"failed", PaymentQuery{Status: PaymentFailed}, []string{"order_sam_2"}},
		{"this month", PaymentQuery{Since: now.Add(-30 * 24 * time.Hour)}, []string{"order_sam_2", "order_sam"}},
		{"by the payer", PaymentQuery{Search: "rosa"}, []string{"order_rosa"}},
		{"by the order", PaymentQuery{Search: "SAM_2"}, []string{"order_sam_2"}},
	} {
		rows, n, err := st.AdminPayments(ctx, c.q)
		if err != nil || n != len(c.want) || len(rows) != len(c.want) {
			t.Fatalf("%s: %+v %d %v", c.name, rows, n, err)
		}
		for i := range rows {
			if rows[i].OrderID != c.want[i] {
				t.Fatalf("%s: %+v", c.name, rows)
			}
		}
	}
	if rows, _, _ := st.AdminPayments(ctx, PaymentQuery{Status: PaymentPaid}); rows[0].UserEmail != "sam@example.com" ||
		rows[0].PaidAt == nil || rows[0].PaymentID != "pay_1" {
		t.Fatalf("a paid payment %+v", rows[0])
	}
}

func TestTheAuditLogKeepsWhatAdminsDidAndOutlivesIt(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	rosa := newUser(t, st, "rosa@example.com")
	boss := newUser(t, st, "boss@rak.example")
	pr := newProject(t, st, rosa, "Bakery")

	first := must(st.AddAudit(ctx, AuditEntry{AdminID: boss.ID, AdminEmail: "boss@rak.example", Action: "plan.give", UserID: rosa.ID,
		Reason: "A month of Pro to try", Details: json.RawMessage(`{"plan":"pro","days":30}`)}))
	if first.ID == 0 || first.At.IsZero() || string(first.Details) != `{"plan":"pro","days":30}` {
		t.Fatalf("kept %+v", first)
	}
	must(st.AddAudit(ctx, AuditEntry{AdminID: boss.ID, AdminEmail: "boss@rak.example", Action: "conversation.view", UserID: rosa.ID,
		ProjectID: pr.ID, Reason: "She wrote that the planner stopped"}))
	must(st.AddAudit(ctx, AuditEntry{AdminEmail: "boss@rak.example", Action: "gallery.hide", ProjectID: "not-an-id"}))

	for _, bad := range []AuditEntry{
		{Action: "plan.give"},
		{AdminEmail: "boss@rak.example"},
		{AdminEmail: "boss@rak.example", Action: "Plan Give"},
		{AdminEmail: "boss@rak.example", Action: "plan.give", Reason: string(make([]rune, MaxAuditReason+1))},
		{AdminEmail: "boss@rak.example", Action: "plan.give", Details: json.RawMessage(`[1]`)},
	} {
		if _, err := st.AddAudit(ctx, bad); err == nil {
			t.Fatalf("kept %+v", bad)
		}
	}

	all, more, err := st.AuditLog(ctx, AuditQuery{})
	if err != nil || more || len(all) != 3 || all[0].Action != "gallery.hide" || all[0].ProjectID != "" {
		t.Fatalf("the log %+v %v %v", all, more, err)
	}
	if all[1].UserEmail != "rosa@example.com" || all[1].ProjectName != "Bakery" || all[1].AdminID != boss.ID {
		t.Fatalf("what a row names %+v", all[1])
	}
	for _, c := range []struct {
		q    AuditQuery
		want int
	}{
		{AuditQuery{Action: "plan"}, 1},
		{AuditQuery{Action: "plan.give"}, 1},
		{AuditQuery{Action: "pla"}, 0},
		{AuditQuery{UserID: rosa.ID}, 2},
		{AuditQuery{ProjectID: pr.ID}, 1},
		{AuditQuery{UserID: "nope"}, 0},
		{AuditQuery{Page: Page{Page: 2, Limit: 2}}, 1},
	} {
		rows, _, err := st.AuditLog(ctx, c.q)
		if err != nil || len(rows) != c.want {
			t.Fatalf("%+v: %+v %v", c.q, rows, err)
		}
	}

	// The project and its owner go; what was done stays, naming neither.
	exec(t, st, "DELETE FROM users WHERE id = $1", rosa.ID)
	kept, _, _ := st.AuditLog(ctx, AuditQuery{Action: "conversation"})
	if len(kept) != 1 || kept[0].UserID != rosa.ID || kept[0].UserEmail != "" || kept[0].ProjectName != "" ||
		kept[0].Reason != "She wrote that the planner stopped" {
		t.Fatalf("after the account went %+v", kept)
	}
}

func TestTheOverviewCountsTheBusiness(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	day := now.Add(-3 * time.Hour)
	q := OverviewQuery{Since: now.Add(-7 * 24 * time.Hour), Day: day, Week: now.Add(-7 * 24 * time.Hour),
		Month: now.Add(-30 * 24 * time.Hour), Now: now}

	rosa := newUser(t, st, "rosa@example.com")
	sam := newUser(t, st, "sam@example.com")
	old := newUser(t, st, "old@example.com")
	madeAt(t, st, rosa, now.Add(-time.Hour))
	madeAt(t, st, sam, now.Add(-5*24*time.Hour))
	madeAt(t, st, old, now.Add(-60*24*time.Hour))
	until := now.Add(30 * 24 * time.Hour)
	must2(st.SetPlan(ctx, sam.ID, plans.Pro, &until, now.Add(-2*24*time.Hour)))

	must(st.CreatePayment(ctx, Payment{UserID: sam.ID, Product: plans.ProMonth, AmountPaise: 207680, GSTPaise: 31680, OrderID: "o1"}))
	if _, _, _, err := st.MarkPaymentPaid(ctx, "o1", "p1", now.Add(-2*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	must(st.CreatePayment(ctx, Payment{UserID: rosa.ID, Product: plans.GoLiveMonth, AmountPaise: 58882, GSTPaise: 8982, OrderID: "o2"}))

	must2(st.Charge(ctx, CreditEntry{UserID: rosa.ID, Milli: 1200, Ref: RefPlannerTurn, RefID: "c/1"}, now))
	must2(st.Charge(ctx, CreditEntry{UserID: rosa.ID, Milli: 3000, Ref: RefBuildRun, RefID: "r1"}, now))
	must2(st.Charge(ctx, CreditEntry{UserID: rosa.ID, Milli: 25, Ref: RefSMS, RefID: "s1"}, now))
	must2(st.Charge(ctx, CreditEntry{UserID: rosa.ID, Milli: -5000, Ref: RefAdmin, RefID: "a1"}, now))
	must2(st.Charge(ctx, CreditEntry{UserID: rosa.ID, Milli: 1000, Ref: RefAdmin, RefID: "a2"}, now))

	live := newProject(t, st, sam, "Salon")
	exec(t, st, "UPDATE projects SET status = 'live', live_url = 'https://salon.example' WHERE id = $1", live.ID)
	failed := newProject(t, st, rosa, "Bakery")
	exec(t, st, "UPDATE projects SET status = 'failed' WHERE id = $1", failed.ID)
	planning := newProject(t, st, old, "Dairy")

	running := must(st.CreateBuild(ctx, Build{ProjectID: live.ID, Kind: BuildChange}))
	exec(t, st, "UPDATE builds SET status = 'running', cost_micros = 1000000 WHERE id = $1", running.ID)
	bad := must(st.CreateBuild(ctx, Build{ProjectID: failed.ID, Kind: BuildInitial, Step: 1}))
	exec(t, st, "UPDATE builds SET status = 'failed', error = 'It broke.', cost_micros = 500000, finished_at = $2 WHERE id = $1", bad.ID, now.Add(-2*time.Hour))
	background := must2b(st.PrewarmBuild(ctx, planning.ID))
	_ = background

	o, err := st.AdminOverview(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if o.People != 3 || o.SignupsDay != 1 || o.SignupsWeek != 2 || o.SignupsMonth != 2 || o.SignupsPeriod != 2 {
		t.Fatalf("signups %+v", o)
	}
	if o.ByPlan[plans.Free] != 2 || o.ByPlan[plans.Pro] != 1 || o.ByPlan[plans.GoLive] != 0 {
		t.Fatalf("by plan %+v", o.ByPlan)
	}
	if o.Paying != 1 || o.RevenuePaise != 207680 || o.GSTPaise != 31680 || o.Payments != 1 {
		t.Fatalf("revenue %+v", o)
	}
	if o.SpentMilli != 4225 || o.SpentPlannerMilli != 1200 || o.SpentBuildsMilli != 3000 || o.SpentSMSMilli != 25 ||
		o.GivenMilli != 5000 || o.TakenMilli != 1000 {
		t.Fatalf("credits %+v", o)
	}
	// Periods begun this week: rosa's (at her first charge) and sam's two
	// (Free when first read, then Pro).
	if o.GrantedMilli == 0 {
		t.Fatalf("granted %+v", o)
	}
	if o.BuildCostMicros != 1_500_000 || o.PreviewCostMicros != 0 {
		t.Fatalf("cost %+v", o)
	}
	if o.ProjectsByStatus[ProjectLive] != 1 || o.ProjectsByStatus[ProjectFailed] != 1 || o.ProjectsByStatus[ProjectChatting] != 1 ||
		o.AppsLive != 1 {
		t.Fatalf("projects %+v %d", o.ProjectsByStatus, o.AppsLive)
	}
	if o.BuildsRunning != 1 || o.BuildsQueued != 0 || o.BuildsBackground != 1 {
		t.Fatalf("builds %+v", o)
	}
	if o.FailedDay != 1 || len(o.Failures) != 1 || o.Failures[0].Build.ID != bad.ID || o.Failures[0].ProjectName != "Bakery" ||
		o.Failures[0].Build.Error != "It broke." {
		t.Fatalf("failures %+v", o.Failures)
	}

	// All time counts what came before the week.
	q.Since = time.Time{}
	all, _ := st.AdminOverview(ctx, q)
	if all.SignupsPeriod != 3 {
		t.Fatalf("all time %+v", all)
	}
}

func must2b(b Build, made bool, err error) Build {
	if err != nil || !made {
		panic(err)
	}
	return b
}

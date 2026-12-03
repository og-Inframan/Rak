package web

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/auth"
	"github.com/og-inframan/rak/api/internal/kit"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// accountNow is the account tests' clock.
var accountNow = time.Date(2026, 12, 1, 10, 30, 0, 0, time.UTC)

var testKitSecret = []byte("kit-key-secret-for-tests")

// newAccountRig is a rig whose web API has cfg's plans settings.
func newAccountRig(t *testing.T, cfg Config) *rig {
	t.Helper()
	pg := testStore(t)
	pl := &fakePlanner{}
	au := auth.New(auth.Config{PublicURL: "https://rak.example", DevLogin: true}, pg)
	if cfg.Now == nil {
		cfg.Now = func() time.Time { return accountNow }
	}
	cfg.Heartbeat, cfg.CardPoll = 20*time.Millisecond, 10*time.Millisecond
	srv := httptest.NewTLSServer(New(cfg, pg, pl, au))
	t.Cleanup(srv.Close)
	return &rig{t: t, store: pg, pg: pg, planner: pl, srv: srv}
}

// accountClock is a clock a test moves on while the server reads it.
type accountClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *accountClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *accountClock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// readyPayments is a gateway that is there: the account says payments are
// ready.
type readyPayments struct{}

func (readyPayments) KeyID() string { return "rzp_test" }
func (readyPayments) CreateOrder(context.Context, int64, string, map[string]string) (string, error) {
	return "order_1", nil
}
func (readyPayments) VerifyPayment(string, string, string) bool { return true }
func (readyPayments) VerifyWebhook([]byte, string) bool         { return true }

// getWithoutSession is a GET with no session.
func (r *rig) getWithoutSession(path string, out any) int {
	r.t.Helper()
	resp, err := r.srv.Client().Get(r.srv.URL + path)
	if err != nil {
		r.t.Fatal(err)
	}
	defer resp.Body.Close()
	if out != nil {
		raw, _ := io.ReadAll(resp.Body)
		if err := json.Unmarshal(raw, out); err != nil {
			r.t.Fatalf("GET %s answered %d: %s", path, resp.StatusCode, raw)
		}
	}
	return resp.StatusCode
}

func TestThePlansArePublic(t *testing.T) {
	r := newAccountRig(t, Config{})
	var out struct {
		Plans    []plans.Plan
		Products []map[string]any
		GST      int  `json:"gst_percent"`
		Ready    bool `json:"payments_ready"`
	}
	if status := r.getWithoutSession("/api/plans", &out); status != 200 {
		t.Fatalf("plans %d", status)
	}
	if len(out.Plans) != 3 || out.Plans[0].ID != plans.Free || out.Plans[1].ID != plans.GoLive || out.Plans[2].ID != plans.Pro ||
		out.Plans[0].MonthlyCredits != 8 || out.Plans[2].MaxSteps != 6 || out.Plans[0].PhoneCodes ||
		out.Plans[0].Android || !out.Plans[1].Android || !out.Plans[2].Android {
		t.Fatalf("plans %+v", out.Plans)
	}
	if out.GST != 18 || out.Ready {
		t.Fatalf("gst %d, ready %v", out.GST, out.Ready)
	}
	if len(out.Products) != 4 {
		t.Fatalf("products %+v", out.Products)
	}
	first := out.Products[0]
	if first["id"] != "go_live_month" || first["name"] != "Go Live, one month" || first["plan"] != "go_live" ||
		first["months"] != 1.0 || first["one_time"] != false || first["price_paise"] != 49900.0 ||
		first["gst_paise"] != 8982.0 || first["total_paise"] != 58882.0 || first["price_words"] != "₹499" {
		t.Fatalf("the first product %+v", first)
	}
	if p := out.Products[2]; p["id"] != "pro_month" || p["price_words"] != "₹1,760" {
		t.Fatalf("Pro %+v", p)
	}
	if p := out.Products[3]; p["id"] != "done_for_you" || p["one_time"] != true || p["plan"] != "pro" {
		t.Fatalf("Done for you %+v", p)
	}

	ready := newAccountRig(t, Config{Payments: readyPayments{}})
	if ready.getWithoutSession("/api/plans", &out); !out.Ready {
		t.Fatal("payments ready not said")
	}
}

type accountAnswer struct {
	Plan      plans.Plan `json:"plan"`
	PlanUntil *time.Time `json:"plan_until"`
	Shape     string     `json:"shape"`
	Period    struct {
		StartsAt     time.Time `json:"starts_at"`
		EndsAt       time.Time `json:"ends_at"`
		Granted      float64   `json:"granted"`
		Spent        float64   `json:"spent"`
		Balance      float64   `json:"balance"`
		BalanceWords string    `json:"balance_words"`
	} `json:"period"`
	Recent []struct {
		At        time.Time `json:"at"`
		Credits   float64   `json:"credits"`
		Note      string    `json:"note"`
		ProjectID *string   `json:"project_id"`
	} `json:"recent"`
	Apps struct {
		Count int `json:"count"`
		Max   int `json:"max"`
	} `json:"apps"`
	Projects int `json:"projects"`
	Payments []struct {
		Product     string    `json:"product"`
		AmountPaise int64     `json:"amount_paise"`
		Status      string    `json:"status"`
		CreatedAt   time.Time `json:"created_at"`
	} `json:"payments"`
	PaymentsReady bool `json:"payments_ready"`
	Admin         bool `json:"admin"`
}

func (c *customer) account() accountAnswer {
	c.rig.t.Helper()
	var a accountAnswer
	if status := c.do("GET", "/api/account", nil, &a); status != 200 {
		c.rig.t.Fatalf("account %d", status)
	}
	return a
}

func TestTheAccount(t *testing.T) {
	r := newAccountRig(t, Config{AdminEmails: []string{"boss@rak.example"}})
	ctx := context.Background()
	rosa := r.customer("rosa@example.com")

	// Its JSON as it is written: nulls and empty lists, not missing keys.
	resp := rosa.request("GET", "/api/account", nil, false)
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	for _, want := range []string{`"plan_until":null`, `"recent":[]`, `"payments":[]`, `"payments_ready":false`, `"admin":false`} {
		if !bytes.Contains(raw, []byte(want)) {
			t.Fatalf("the account %s lacks %s", raw, want)
		}
	}

	a := rosa.account()
	if a.Plan.ID != plans.Free || a.Plan.Name != "Free" || a.PlanUntil != nil || a.Shape != "lite/always_on" {
		t.Fatalf("a new account %+v", a)
	}
	if !a.Period.StartsAt.Equal(accountNow) || !a.Period.EndsAt.Equal(accountNow.AddDate(0, 1, 0)) || a.Period.Granted != 8 ||
		a.Period.Spent != 0 || a.Period.Balance != 8 || a.Period.BalanceWords != "8.0" {
		t.Fatalf("its period %+v", a.Period)
	}
	if a.Apps.Count != 0 || a.Apps.Max != 1 || len(a.Payments) != 0 || len(a.Recent) != 0 {
		t.Fatalf("its projects, payments and entries %+v", a)
	}

	pr := rosa.project("Bakery")
	if _, _, err := r.store.Charge(ctx, store.CreditEntry{UserID: rosa.user.ID, ProjectID: pr.ID, Milli: 1600, Ref: store.RefBuildRun,
		RefID: "run-1", Note: "Building step 1"}, accountNow.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.store.Charge(ctx, store.CreditEntry{UserID: rosa.user.ID, Milli: 20, Ref: store.RefSMS,
		RefID: "sms-1", Note: "Sign-in code by SMS"}, accountNow.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.CreatePayment(ctx, store.Payment{UserID: rosa.user.ID, Product: plans.GoLiveMonth,
		AmountPaise: plans.WithGST(499_00), GSTPaise: plans.GSTOf(499_00), OrderID: "order_1"}); err != nil {
		t.Fatal(err)
	}
	a = rosa.account()
	if a.Period.Spent != 1.62 || a.Period.Balance != 6.38 || a.Period.BalanceWords != "6.3" || a.Apps.Count != 1 {
		t.Fatalf("after charges %+v", a)
	}
	if len(a.Recent) != 2 || a.Recent[0].Note != "Sign-in code by SMS" || a.Recent[0].ProjectID != nil || a.Recent[0].Credits != 0.02 ||
		a.Recent[1].Credits != 1.6 || a.Recent[1].ProjectID == nil || *a.Recent[1].ProjectID != pr.ID ||
		!a.Recent[1].At.Equal(accountNow.Add(time.Minute)) {
		t.Fatalf("recent %+v", a.Recent)
	}
	if len(a.Payments) != 1 || a.Payments[0].Product != "go_live_month" || a.Payments[0].AmountPaise != 58882 || a.Payments[0].Status != "created" {
		t.Fatalf("payments %+v", a.Payments)
	}

	// The newest 20 entries alone.
	for i := 0; i < 25; i++ {
		if _, _, err := r.store.Charge(ctx, store.CreditEntry{UserID: rosa.user.ID, Milli: 1, Ref: store.RefPlannerTurn,
			RefID: fmt.Sprintf("CONV1/%d", i), Note: "Planning chat"}, accountNow.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	if a := rosa.account(); len(a.Recent) != 20 {
		t.Fatalf("%d recent entries", len(a.Recent))
	}

	if boss := r.customer("Boss@RAK.example"); !boss.account().Admin {
		t.Fatal("an admin not said to be one")
	}
	var e apiError
	if status := r.getWithoutSession("/api/account", &e); status != 401 || e.Code != "unauthenticated" {
		t.Fatalf("signed out %d %+v", status, e)
	}

	// The shape is the plan's as RAK can give it: scale to zero once Knative
	// is there; and the projects within RAK's own bound.
	k := newAccountRig(t, Config{KnativeReady: true, MaxApps: 3, Payments: readyPayments{}})
	eve := k.customer("eve@example.com")
	if a := eve.account(); a.Shape != "lite/scale_to_zero" || !a.PaymentsReady {
		t.Fatalf("with Knative %+v", a)
	}
	until := accountNow.Add(30 * 24 * time.Hour)
	if _, _, err := k.store.SetPlan(ctx, eve.user.ID, plans.Pro, &until, accountNow); err != nil {
		t.Fatal(err)
	}
	a = eve.account()
	if a.Plan.ID != plans.Pro || a.PlanUntil == nil || !a.PlanUntil.Equal(until) || a.Shape != "haiku/always_on" ||
		a.Apps.Max != 3 || a.Period.Granted != 100 {
		t.Fatalf("on Pro %+v", a)
	}
}

type testNumberAnswer struct {
	Phone     string    `json:"phone"`
	Code      string    `json:"code"`
	CreatedAt time.Time `json:"created_at"`
}

func TestAnAppsTestNumbers(t *testing.T) {
	r := newAccountRig(t, Config{KitKeySecret: testKitSecret})
	ctx := context.Background()
	rosa, eve := r.customer("rosa@example.com"), r.customer("eve@example.com")
	pr := rosa.project("Bakery")
	path := "/api/projects/" + pr.ID + "/test-numbers"

	var list struct {
		Numbers    []testNumberAnswer `json:"numbers"`
		Max        int                `json:"max"`
		PhoneCodes bool               `json:"phone_codes"`
	}
	if status := rosa.do("GET", path, nil, &list); status != 200 || list.Numbers == nil || len(list.Numbers) != 0 ||
		list.Max != 10 || list.PhoneCodes {
		t.Fatalf("none yet %d %+v", status, list)
	}

	// A code given is kept hashed as the kit compares a try with it, and
	// answered once.
	var n testNumberAnswer
	if status := rosa.do("POST", path, map[string]string{"phone": "+91 98765 43210", "code": "482916"}, &n); status != 201 ||
		n.Phone != "9876543210" || n.Code != "482916" || n.CreatedAt.IsZero() {
		t.Fatalf("added %d %+v", status, n)
	}
	kept, err := r.store.TestNumbers(ctx, pr.ID)
	if err != nil || len(kept) != 1 || !bytes.Equal(kept[0].CodeHash, kit.TestCodeHash(testKitSecret, pr.Slug, "9876543210", "482916")) {
		t.Fatalf("kept %+v %v", kept, err)
	}

	// Without one RAK picks six digits no guess would try first.
	var picked testNumberAnswer
	if status := rosa.do("POST", path, map[string]string{"phone": "9123456780"}, &picked); status != 201 ||
		!sixDigits(picked.Code) || weakCode(picked.Code) || picked.Phone != "9123456780" {
		t.Fatalf("picked %d %+v", status, picked)
	}
	kept, _ = r.store.TestNumbers(ctx, pr.ID)
	if len(kept) != 2 || !bytes.Equal(kept[1].CodeHash, kit.TestCodeHash(testKitSecret, pr.Slug, "9123456780", picked.Code)) {
		t.Fatalf("kept %+v", kept)
	}

	for _, c := range []struct {
		body map[string]string
		code string
	}{
		{map[string]string{"phone": "9000000001", "code": "111111"}, "weak_code"},
		{map[string]string{"phone": "9000000001", "code": "123456"}, "weak_code"},
		{map[string]string{"phone": "9000000001", "code": "654321"}, "weak_code"},
		{map[string]string{"phone": "9000000001", "code": "250690"}, "weak_code"},
		{map[string]string{"phone": "9000000001", "code": "900625"}, "weak_code"},
		{map[string]string{"phone": "9000000001", "code": "062590"}, "weak_code"},
		{map[string]string{"phone": "9000000001", "code": "12345"}, "invalid_code"},
		{map[string]string{"phone": "9000000001", "code": "12a456"}, "invalid_code"},
		{map[string]string{"phone": "12345", "code": "482916"}, "invalid_phone"},
		{map[string]string{"phone": "", "code": "482916"}, "invalid_phone"},
	} {
		if status, code := rosa.refused("POST", path, c.body); status != 400 || code != c.code {
			t.Fatalf("%v: %d %s", c.body, status, code)
		}
	}

	if rosa.do("GET", path, nil, &list); len(list.Numbers) != 2 || list.Numbers[0].Phone != "9876543210" ||
		list.Numbers[1].Phone != "9123456780" || list.Numbers[0].Code != "" {
		t.Fatalf("listed %+v", list)
	}

	// Up to the plan's ten; a number it has takes a new code at the limit.
	for i := 2; i < 10; i++ {
		if status := rosa.do("POST", path, map[string]string{"phone": fmt.Sprintf("98000000%02d", i), "code": "482916"}, nil); status != 201 {
			t.Fatalf("number %d: %d", i, status)
		}
	}
	if status, code := rosa.refused("POST", path, map[string]string{"phone": "9811111111", "code": "482916"}); status != 403 || code != "plan_limit" {
		t.Fatalf("past the limit %d %s", status, code)
	}
	if status := rosa.do("POST", path, map[string]string{"phone": "9876543210", "code": "730488"}, &n); status != 201 || n.Code != "730488" {
		t.Fatalf("a new code at the limit %d %+v", status, n)
	}
	kept, _ = r.store.TestNumbers(ctx, pr.ID)
	if len(kept) != 10 || !bytes.Equal(kept[0].CodeHash, kit.TestCodeHash(testKitSecret, pr.Slug, "9876543210", "730488")) {
		t.Fatalf("after a new code %d numbers", len(kept))
	}

	// Removed by the number, written as the kit reads it or not.
	if resp := rosa.request("DELETE", path+"/"+url.PathEscape("+91 98765 43210"), nil, true); resp.StatusCode != 204 {
		t.Fatalf("removed %d", resp.StatusCode)
	}
	for _, phone := range []string{"9876543210", "12345"} {
		if status, code := rosa.refused("DELETE", path+"/"+phone, nil); status != 404 || code != "not_found" {
			t.Fatalf("removed %s again %d %s", phone, status, code)
		}
	}
	if status := rosa.do("POST", path, map[string]string{"phone": "9811111111", "code": "482916"}, nil); status != 201 {
		t.Fatalf("under the limit again %d", status)
	}

	// Another customer's app is not there; a change needs X-RAK.
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{"GET", path, nil},
		{"POST", path, map[string]string{"phone": "9000000002"}},
		{"DELETE", path + "/9123456780", nil},
	} {
		if status, code := eve.refused(c.method, c.path, c.body); status != 404 || code != "not_found" {
			t.Fatalf("eve %s %s: %d %s", c.method, c.path, status, code)
		}
	}
	if resp := rosa.request("POST", path, map[string]string{"phone": "9000000002"}, false); resp.StatusCode != 403 {
		t.Fatalf("without X-RAK %d", resp.StatusCode)
	}

	// With no key to hash codes under, none is kept.
	bare := newAccountRig(t, Config{})
	someone := bare.customer("rosa@example.com")
	other := someone.project("Bakery")
	if status, code := someone.refused("POST", "/api/projects/"+other.ID+"/test-numbers", map[string]string{"phone": "9876543210"}); status != 503 || code != "unavailable" {
		t.Fatalf("with no kit secret %d %s", status, code)
	}
}

func TestWeakCodes(t *testing.T) {
	for code, weak := range map[string]bool{
		"000000": true, "999999": true,
		"123456": true, "234567": true, "890123": true, "654321": true, "098765": true,
		"010190": true, "311299": true, "290200": true, // DDMMYY
		"991231": true, "000101": true, // YYMMDD
		"123199": true, "022999": true, // MMDDYY
		"482916": false, "730488": false, "135792": false, "313299": false, "320199": false, "000000x": false,
	} {
		if len(code) != 6 {
			if sixDigits(code) {
				t.Fatalf("%q is six digits", code)
			}
			continue
		}
		if got := weakCode(code); got != weak {
			t.Fatalf("weakCode(%q) = %v", code, got)
		}
	}
	for i := 0; i < 200; i++ {
		c, err := newTestCode()
		if err != nil || !sixDigits(c) || weakCode(c) {
			t.Fatalf("picked %q %v", c, err)
		}
	}
}

type adminAnswer struct {
	User struct {
		ID, Email, Name string
	} `json:"user"`
	Plan      plans.ID   `json:"plan"`
	PlanUntil *time.Time `json:"plan_until"`
	Balance   float64    `json:"balance"`
	Granted   float64    `json:"granted"`
	Projects  int        `json:"projects"`
	Apps      appCount   `json:"apps"`
}

func TestTheAdminRoutes(t *testing.T) {
	clock := &accountClock{t: accountNow}
	r := newAccountRig(t, Config{AdminEmails: []string{" Boss@RAK.example "}, Now: clock.now})
	rosa := r.customer("rosa@example.com")
	bakery := rosa.project("Bakery")
	boss := r.customer("boss@rak.example")
	plan := "/api/admin/accounts/" + rosa.user.ID + "/plan"
	credits := "/api/admin/accounts/" + rosa.user.ID + "/credits"

	// To anyone but an admin, the routes are not there.
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{"GET", "/api/admin/accounts", nil},
		{"POST", plan, map[string]any{"plan": "pro", "days": 30}},
		{"POST", credits, map[string]any{"credits": 5}},
	} {
		if status, code := rosa.refused(c.method, c.path, c.body); status != 404 || code != "not_found" {
			t.Fatalf("a customer %s %s: %d %s", c.method, c.path, status, code)
		}
	}
	var e apiError
	if status := r.getWithoutSession("/api/admin/accounts", &e); status != 404 || e.Code != "not_found" {
		t.Fatalf("signed out %d %+v", status, e)
	}

	var list struct{ Accounts []adminAnswer }
	if status := boss.do("GET", "/api/admin/accounts", nil, &list); status != 200 || len(list.Accounts) != 2 {
		t.Fatalf("accounts %d %+v", status, list)
	}
	if a := list.Accounts[1]; a.User.ID != rosa.user.ID || a.User.Email != "rosa@example.com" || a.Plan != plans.Free ||
		a.PlanUntil != nil || a.Balance != 8 || a.Granted != 8 || a.Projects != 1 || a.Apps != (appCount{Count: 1, Max: 1}) {
		t.Fatalf("rosa %+v", a)
	}
	if list.Accounts[0].User.ID != boss.user.ID {
		t.Fatalf("not newest first %+v", list.Accounts)
	}

	// A plan for days.
	var got struct{ Account adminAnswer }
	if status := boss.do("POST", plan, map[string]any{"plan": "pro", "days": 30}, &got); status != 200 ||
		got.Account.Plan != plans.Pro || got.Account.PlanUntil == nil || !got.Account.PlanUntil.Equal(accountNow.Add(30*24*time.Hour)) ||
		got.Account.Balance != 100 || got.Account.Granted != 100 || got.Account.Projects != 1 || got.Account.Apps != (appCount{Count: 1, Max: 3}) {
		t.Fatalf("given Pro %d %+v", status, got)
	}
	if a := rosa.account(); a.Plan.ID != plans.Pro || a.Shape != "haiku/always_on" || a.Apps.Max != 3 {
		t.Fatalf("rosa on Pro %+v", a)
	}
	// A plan's limit counts apps, not projects: an admin reads the apps
	// across the account's projects, each project's main app among them,
	// beside how many projects there are.
	ctx := context.Background()
	spec := must(r.pg.ProposeSpec(ctx, bakery.ID, store.SpecWebApp, "Bakery", "s", "m", nil))
	must(r.pg.SetSpecApps(ctx, spec.ID, []store.App{{Name: "partner", Title: "Partner app", For: "Shopkeepers."}}))
	must(r.pg.AcceptSpec(ctx, spec.ID))
	if status := boss.do("GET", "/api/admin/accounts", nil, &list); status != 200 ||
		list.Accounts[1].Apps != (appCount{Count: 2, Max: 3}) || list.Accounts[1].Projects != 1 {
		t.Fatalf("rosa's apps %d %+v", status, list.Accounts)
	}

	// Credits given and taken, each an entry the customer reads.
	if status := boss.do("POST", credits, map[string]any{"credits": 5, "note": " Sorry   about the outage "}, &got); status != 200 ||
		got.Account.Balance != 105 {
		t.Fatalf("given credits %d %+v", status, got)
	}
	if status := boss.do("POST", credits, map[string]any{"credits": -2.5}, &got); status != 200 || got.Account.Balance != 102.5 {
		t.Fatalf("taken credits %d %+v", status, got)
	}
	a := rosa.account()
	if len(a.Recent) != 2 || a.Recent[0].Credits != 2.5 || a.Recent[0].Note != "Credits taken back by RAK" ||
		a.Recent[1].Credits != -5 || a.Recent[1].Note != "Sorry about the outage" || a.Period.BalanceWords != "102.5" {
		t.Fatalf("rosa's entries %+v", a)
	}
	entries, _ := r.store.CreditEntries(context.Background(), rosa.user.ID, 0)
	if len(entries) != 2 || entries[0].Ref != store.RefAdmin || entries[0].RefID == entries[1].RefID || entries[1].Milli != -5000 {
		t.Fatalf("the entries kept %+v", entries)
	}

	// Free again, an hour on: a month of Free's credits from then.
	clock.add(time.Hour)
	if status := boss.do("POST", plan, map[string]any{"plan": "free", "days": 0}, &got); status != 200 ||
		got.Account.Plan != plans.Free || got.Account.PlanUntil != nil || got.Account.Balance != 8 {
		t.Fatalf("given Free %d %+v", status, got)
	}

	for _, c := range []struct {
		path string
		body any
		want int
		code string
	}{
		{plan, map[string]any{"plan": "gold", "days": 30}, 400, "invalid_plan"},
		{plan, map[string]any{"plan": "pro", "days": 0}, 400, "invalid_days"},
		{plan, map[string]any{"plan": "go_live", "days": 99999}, 400, "invalid_days"},
		{credits, map[string]any{"credits": 0}, 400, "invalid_credits"},
		{credits, map[string]any{"credits": 0.0001}, 400, "invalid_credits"},
		{credits, map[string]any{"credits": 1e9}, 400, "invalid_credits"},
		{"/api/admin/accounts/00000000-0000-4000-8000-000000000000/plan", map[string]any{"plan": "pro", "days": 1}, 404, "not_found"},
		{"/api/admin/accounts/nope/credits", map[string]any{"credits": 1}, 404, "not_found"},
	} {
		if status, code := boss.refused("POST", c.path, c.body); status != c.want || code != c.code {
			t.Fatalf("%s %v: %d %s", c.path, c.body, status, code)
		}
	}
}

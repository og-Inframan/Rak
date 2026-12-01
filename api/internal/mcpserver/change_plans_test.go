package mcpserver

import (
	"context"
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/store"
)

// threeSteps are a change plan's steps, as the planner sends them.
var threeSteps = []any{
	map[string]any{"title": "Sellers sign in", "description": "A sign-in page for sellers (/sell)."},
	map[string]any{"title": "List your products", "description": "A page where a seller adds products (/sell/products)."},
	map[string]any{"title": "Orders", "description": "The seller's orders (/sell/orders)."},
}

func portal() map[string]any {
	return map[string]any{"title": "Seller portal", "description": "Sellers run their own shop on the app.", "steps": threeSteps}
}

// queuedPlan is a seller portal accepted on a live app, its step 1 built (a
// change build of step 1, queued).
func queuedPlan(t *testing.T, f *fixture) (store.ChangeRequest, store.Build) {
	t.Helper()
	ctx := context.Background()
	f.status(t, store.ProjectLive)
	text, isErr, res := toolResult(t, f.post(t, call("propose_change", portal()), nil))
	if isErr {
		t.Fatal(text)
	}
	c, b, err := f.st.QueueChangeBuild(ctx, res["change_id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if b.ChangeStep != 1 {
		t.Fatalf("the plan's first build is of step %d", b.ChangeStep)
	}
	return c, b
}

// ended is b ended with status, its error err.
func ended(t *testing.T, f *fixture, b store.Build, status store.BuildStatus, err string) store.Build {
	t.Helper()
	b.Status, b.Error = status, err
	if status != store.BuildQueued && status != store.BuildRunning {
		b.Stage = store.StageDone
	}
	if e := f.st.UpdateBuild(context.Background(), b); e != nil {
		t.Fatal(e)
	}
	return b
}

func TestProposeAChangePlan(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.status(t, store.ProjectLive)
	text, isErr, res := toolResult(t, f.post(t, call("propose_change", portal()), nil))
	if isErr {
		t.Fatal(text)
	}
	note := res["note"].(string)
	if res["steps"] != float64(3) || !strings.Contains(note, "its 3 steps on one card") || !strings.Contains(note, "one after another") ||
		!strings.Contains(note, "as far as their credits pay") || !strings.Contains(note, "as each step goes live") {
		t.Fatalf("result %v", res)
	}
	c, _ := f.st.Change(ctx, res["change_id"].(string))
	if c.Title != "Seller portal" || c.Description != "Sellers run their own shop on the app." || len(c.Steps) != 3 ||
		c.Steps[1] != (store.ChangeStep{Title: "List your products", Description: "A page where a seller adds products (/sell/products)."}) {
		t.Fatalf("change %+v", c)
	}
	// get_project gives it with its steps, each pending.
	_, _, proj := toolResult(t, f.post(t, call("get_project", nil), nil))
	cv := proj["change"].(map[string]any)
	steps := cv["steps"].([]any)
	if cv["id"] != c.ID || cv["title"] != "Seller portal" || cv["status"] != "proposed" || len(steps) != 3 ||
		steps[2].(map[string]any)["title"] != "Orders" || steps[2].(map[string]any)["state"] != "pending" ||
		steps[2].(map[string]any)["description"] != "The seller's orders (/sell/orders)." || cv["step_now"] != nil {
		t.Fatalf("change = %v", cv)
	}
	if proj["changes"] != nil {
		t.Fatalf("a plan only proposed is listed: %v", proj["changes"])
	}
	// The old shape is one step, told as before.
	text, isErr, res = toolResult(t, f.post(t, call("propose_change", map[string]any{"description": "A bigger logo."}), nil))
	if isErr || res["steps"] != float64(1) || !strings.HasPrefix(res["note"].(string), "The change is shown to the customer to accept.") {
		t.Fatalf("one step: %v %q %v", isErr, text, res)
	}
	c, _ = f.st.LatestChange(ctx, f.project.ID)
	if c.Title != "" || len(c.Steps) != 1 || c.Steps[0].Description != "A bigger logo." || !c.Unplanned() {
		t.Fatalf("one step: %+v", c)
	}
	_, _, proj = toolResult(t, f.post(t, call("get_project", nil), nil))
	if s := proj["change"].(map[string]any)["steps"].([]any); len(s) != 1 || s[0].(map[string]any)["description"] != nil {
		t.Fatalf("a change of one step repeats its description: %v", s)
	}
}

func TestProposeChangeRefusesAPlanItCannotKeep(t *testing.T) {
	f := newFixture(t)
	f.status(t, store.ProjectLive)
	long := func(n int) string { return strings.Repeat("a", n) }
	step := func(title, description any) map[string]any {
		return map[string]any{"title": title, "description": description}
	}
	seven := []any{}
	for range 7 {
		seven = append(seven, step("a", "b"))
	}
	with := func(over map[string]any) map[string]any {
		args := portal()
		for k, v := range over {
			if v == nil {
				delete(args, k)
				continue
			}
			args[k] = v
		}
		return args
	}
	for name, c := range map[string]struct {
		args map[string]any
		want string
	}{
		"seven steps": {with(map[string]any{"steps": seven}),
			"A change is at most 6 steps; this one has 7. Propose the first 6 now, the most useful first, and the rest as the next change once this one is done."},
		"no step":                 {with(map[string]any{"steps": []any{}}), "steps holds at least 1; this one holds 0."},
		"steps of words":          {with(map[string]any{"steps": "one"}), "steps must be a list."},
		"a step not an object":    {with(map[string]any{"steps": []any{"a"}}), "steps[0] must be an object."},
		"a step with no title":    {with(map[string]any{"steps": []any{step("a", "b"), step(nil, "b")}}), "steps[1].title is required."},
		"a step with no words":    {with(map[string]any{"steps": []any{step("a", " ")}}), "steps[0].description is required."},
		"a step's title too long": {with(map[string]any{"steps": []any{step(long(81), "b")}}), "steps[0].title is at most 80 characters; this one is 81."},
		"a step too long":         {with(map[string]any{"steps": []any{step("a", "b"), step("a", long(2001))}}), "steps[1].description is at most 2000 characters; this one is 2001."},
		"a step's extra field":    {with(map[string]any{"steps": []any{map[string]any{"title": "a", "description": "b", "when": 1}}}), "steps[0] takes no field when."},
		"a title too long":        {with(map[string]any{"title": long(81)}), "title is at most 80 characters; this one is 81."},
		"steps with no title":     {with(map[string]any{"title": nil}), "title is required with steps"},
		"an overview too long":    {with(map[string]any{"description": long(4001)}), "description is at most 4000 characters; this one is 4001."},
		"no overview":             {with(map[string]any{"description": nil}), "description is required."},
		"an extra field":          {with(map[string]any{"build": true}), "The tool takes no argument build."},
		"amends of none":          {with(map[string]any{"amends": "a0000000-0000-0000-0000-000000000000"}), "amends names no change plan of this project"},
	} {
		text, isErr, _ := toolResult(t, f.post(t, call("propose_change", c.args), nil))
		if !isErr || !strings.Contains(text, c.want) {
			t.Errorf("%s: %v %q", name, isErr, text)
		}
	}
	if _, err := f.st.LatestChange(context.Background(), f.project.ID); err == nil {
		t.Fatal("a refused plan was kept")
	}
	// At its limits it is taken.
	six := []any{step(long(80), long(2000))}
	for range 5 {
		six = append(six, step("a", "b"))
	}
	if text, isErr, _ := toolResult(t, f.post(t, call("propose_change", map[string]any{"title": long(80), "description": long(4000),
		"steps": six}), nil)); isErr {
		t.Fatalf("at its limits: %s", text)
	}
}

// While a plan is being made, a new change is refused, saying where it is and
// how to amend it; its steps left are amended, the step being built kept.
func TestOnePlanAtATime(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	plan, b := queuedPlan(t, f)
	text, isErr, _ := toolResult(t, f.post(t, call("propose_change", map[string]any{"description": "A bigger logo."}), nil))
	for _, want := range []string{"being made now", "the change Seller portal: step 1 of 3 (Sellers sign in) is being built, and 0 of its 3 steps are live",
		"waits until it is done", `amends: "` + plan.ID + `"`} {
		if !isErr || !strings.Contains(text, want) {
			t.Errorf("a new change while a plan is made does not say %q: %v %q", want, isErr, text)
		}
	}
	// Step 1 goes live, step 2 builds: the planner reads where it is.
	ended(t, f, b, store.BuildSucceeded, "")
	if _, err := f.st.CreateBuild(ctx, store.Build{ProjectID: f.project.ID, Kind: store.BuildChange, ChangeID: plan.ID, ChangeStep: 2}); err != nil {
		t.Fatal(err)
	}
	_, _, status := toolResult(t, f.post(t, call("get_build_status", nil), nil))
	if status["step"] != "step 2 of 3 of the change Seller portal: List your products" {
		t.Fatalf("get_build_status's step %v", status["step"])
	}
	cv := status["change"].(map[string]any)
	steps := cv["steps"].([]any)
	if cv["id"] != plan.ID || cv["step_now"] != float64(2) || steps[0].(map[string]any)["state"] != "live" ||
		steps[1].(map[string]any)["state"] != "building" || steps[2].(map[string]any)["state"] != "pending" ||
		steps[1].(map[string]any)["description"] != nil {
		t.Fatalf("get_build_status's change %v", cv)
	}
	_, _, proj := toolResult(t, f.post(t, call("get_project", nil), nil))
	if cs := proj["changes"].([]any); len(cs) != 1 || cs[0].(map[string]any)["id"] != plan.ID || cs[0].(map[string]any)["step_now"] != float64(2) {
		t.Fatalf("get_project's changes %v", proj["changes"])
	}
	// Five steps more than the two kept is too many.
	five := []any{}
	for range 5 {
		five = append(five, map[string]any{"title": "a", "description": "b"})
	}
	text, isErr, _ = toolResult(t, f.post(t, call("propose_change", map[string]any{"description": "More.", "steps": five, "amends": plan.ID}), nil))
	if !isErr || !strings.Contains(text, "keeps its 2 steps built or being built, and a plan is at most 6, so its new steps are at most 4; this amendment has 5") {
		t.Fatalf("too many steps: %v %q", isErr, text)
	}
	// An amendment replaces step 3.
	amend := map[string]any{"description": "Orders and payouts.", "amends": plan.ID, "steps": []any{
		map[string]any{"title": "Orders", "description": "The seller's orders (/sell/orders)."},
		map[string]any{"title": "Payouts", "description": "What each seller is owed (/sell/payouts)."},
	}}
	text, isErr, res := toolResult(t, f.post(t, call("propose_change", amend), nil))
	if isErr || !strings.Contains(res["note"].(string), "they replace the change Seller portal's steps from step 3 on, those not started; steps 1 to 2") ||
		!strings.Contains(res["note"].(string), "The 2 new steps are") {
		t.Fatalf("an amendment: %v %q %v", isErr, text, res)
	}
	a, _ := f.st.Change(ctx, res["change_id"].(string))
	if a.Amends != plan.ID || a.Title != "" {
		t.Fatalf("the amendment %+v", a)
	}
	_, _, proj = toolResult(t, f.post(t, call("get_project", nil), nil))
	if cv := proj["change"].(map[string]any); cv["id"] != a.ID || cv["amends"] != plan.ID || cv["status"] != "proposed" {
		t.Fatalf("the amendment proposed: %v", cv)
	}
	if _, err := f.st.AcceptChange(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	// Accepted, get_project's change is the plan, its steps now four.
	_, _, proj = toolResult(t, f.post(t, call("get_project", nil), nil))
	cv = proj["change"].(map[string]any)
	steps = cv["steps"].([]any)
	if cv["id"] != plan.ID || cv["title"] != "Seller portal" || len(steps) != 4 || steps[3].(map[string]any)["title"] != "Payouts" ||
		steps[1].(map[string]any)["state"] != "building" {
		t.Fatalf("the plan amended: %v", cv)
	}
}

// A plan stopped at a step that failed is no plan being made: a new change
// is proposed, and the failed plan can be amended.
func TestAFailedPlanTakesAnAmendmentOrANewChange(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	plan, b := queuedPlan(t, f)
	ended(t, f, b, store.BuildFailed, "The release did not go live: the app did not answer.")
	if err := f.st.MarkChangeFailed(ctx, plan.ID); err != nil {
		t.Fatal(err)
	}
	f.status(t, store.ProjectLive)
	_, _, status := toolResult(t, f.post(t, call("get_build_status", nil), nil))
	step := status["change"].(map[string]any)["steps"].([]any)[0].(map[string]any)
	if step["state"] != "failed" || step["error"] != "The release did not go live: the app did not answer." {
		t.Fatalf("the step that failed: %v", step)
	}
	amend := map[string]any{"description": "Sign in with a phone code.", "amends": plan.ID, "steps": []any{
		map[string]any{"title": "Sellers sign in", "description": "A phone-code sign-in for sellers (/sell)."}}}
	text, isErr, res := toolResult(t, f.post(t, call("propose_change", amend), nil))
	if isErr || !strings.Contains(res["note"].(string), "none of which has started") || !strings.Contains(res["note"].(string), "The new step is") {
		t.Fatalf("an amendment of a failed plan: %v %q %v", isErr, text, res)
	}
	if text, isErr, _ := toolResult(t, f.post(t, call("propose_change", map[string]any{"description": "A bigger logo."}), nil)); isErr {
		t.Fatalf("a new change after a plan failed: %s", text)
	}
}

func TestAnAmendmentOfAPlanWithNoStepsLeftIsRefused(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	plan, b := queuedPlan(t, f)
	ended(t, f, b, store.BuildSucceeded, "")
	if err := f.st.MarkChangeDone(ctx, plan.ID); err != nil {
		t.Fatal(err)
	}
	text, isErr, _ := toolResult(t, f.post(t, call("propose_change", map[string]any{"description": "More.", "amends": plan.ID}), nil))
	if !isErr || !strings.Contains(text, "amends names the change Seller portal, which is done, so it has no steps left to change") {
		t.Fatalf("a plan done: %v %q", isErr, text)
	}
	// A change another project made is none of this one's.
	g := newFixture(t)
	g.status(t, store.ProjectLive)
	text, isErr, _ = toolResult(t, g.post(t, call("propose_change", map[string]any{"description": "More.", "amends": plan.ID}), nil))
	if !isErr || !strings.Contains(text, "amends names no change plan of this project") {
		t.Fatalf("another project's plan: %v %q", isErr, text)
	}
}

// A change of one step built as a task of a steps build has no step left to
// change while the run builds it.
func TestAnAmendmentOfAChangeARunBuildsIsRefused(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	sp, _ := f.st.ProposeSpec(ctx, f.project.ID, store.SpecWebApp, "Shops", "s", "m", []store.Step{{Title: "Browse shops"}, {Title: "List your shop"}})
	_, _ = f.st.AcceptSpec(ctx, sp.ID)
	f.status(t, store.ProjectChanging)
	ch, _ := f.st.ProposeChange(ctx, f.project.ID, "A bigger logo.")
	ch, _ = f.st.AcceptChange(ctx, ch.ID)
	if _, err := f.st.CreateBuild(ctx, store.Build{ProjectID: f.project.ID, Kind: store.BuildSteps, SpecID: sp.ID, Step: 2, FirstStep: 2,
		Task: store.TaskChange, TaskChangeID: ch.ID}); err != nil {
		t.Fatal(err)
	}
	text, isErr, _ := toolResult(t, f.post(t, call("propose_change", map[string]any{"description": "More.", "amends": ch.ID}), nil))
	if !isErr || !strings.Contains(text, "is being built in one run with the app's steps") {
		t.Fatalf("%v %q", isErr, text)
	}
}

// project_now names each change plan's steps and their states.
func TestProjectNowGivesThePlansSteps(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	sp, _ := f.st.ProposeSpec(ctx, f.project.ID, store.SpecWebApp, "Ana's Bakery", "Cakes", "# Ana's Bakery",
		[]store.Step{{Title: "See the cakes"}})
	_, _ = f.st.AcceptSpec(ctx, sp.ID)
	first, _ := f.st.CreateBuild(ctx, store.Build{ProjectID: f.project.ID, Kind: store.BuildInitial, Step: 1, SpecID: sp.ID})
	ended(t, f, first, store.BuildSucceeded, "")
	plan, b := queuedPlan(t, f)
	ended(t, f, b, store.BuildSucceeded, "")
	if _, err := f.st.CreateBuild(ctx, store.Build{ProjectID: f.project.ID, Kind: store.BuildChange, ChangeID: plan.ID, ChangeStep: 2,
		Error: store.OutOfCreditsPrefix + "The account is out of credits."}); err != nil {
		t.Fatal(err)
	}
	f.attach(t, store.ReferenceMidProject, nil, nil, "")
	_, _, res := toolResult(t, f.post(t, call("get_reference", nil), nil))
	changes := res["project_now"].(map[string]any)["changes"].([]any)
	c := changes[len(changes)-1].(map[string]any)
	steps := c["steps"].([]any)
	if c["title"] != "Seller portal" || c["status"] != "accepted" || len(steps) != 3 || steps[0].(map[string]any)["state"] != "live" ||
		steps[1].(map[string]any)["state"] != "waiting_credits" || steps[2].(map[string]any)["state"] != "pending" {
		t.Fatalf("project_now's plan %v", c)
	}
	// While a step waits for credits, a new change says so.
	text, _, _ := toolResult(t, f.post(t, call("propose_change", map[string]any{"description": "A bigger logo."}), nil))
	if !strings.Contains(text, "step 2 of 3 (List your products) waits for credits") {
		t.Fatalf("%q", text)
	}
}

// A change's steps run (one run builds a plan's steps after its first) is
// told as the plan's step it is at, and an amendment of the plan's steps not
// started is taken while it builds: it reads the plan as each step begins.
func TestAChangesStepsRunIsToldAsItsStepAndTakesAnAmendment(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	plan, b := queuedPlan(t, f)
	ended(t, f, b, store.BuildSucceeded, "")
	if _, err := f.st.CreateBuild(ctx, store.Build{ProjectID: f.project.ID, Kind: store.BuildSteps, ChangeID: plan.ID, ChangeStep: 2,
		Task: store.TaskChange, TaskChangeID: plan.ID, Status: store.BuildRunning, Stage: store.StageRun}); err != nil {
		t.Fatal(err)
	}
	_, _, status := toolResult(t, f.post(t, call("get_build_status", nil), nil))
	if status["step"] != "step 2 of 3 of the change Seller portal: List your products (one run builds its steps from step 2)" {
		t.Fatalf("get_build_status's step %v", status["step"])
	}
	if _, ok := status["live_steps"]; ok && status["live_steps"] != float64(0) {
		t.Fatalf("get_build_status's live steps %v", status["live_steps"])
	}
	cv := status["change"].(map[string]any)
	steps := cv["steps"].([]any)
	if cv["id"] != plan.ID || cv["step_now"] != float64(2) || steps[0].(map[string]any)["state"] != "live" ||
		steps[1].(map[string]any)["state"] != "building" || steps[2].(map[string]any)["state"] != "pending" {
		t.Fatalf("get_build_status's change %v", cv)
	}
	amend := map[string]any{"description": "Payouts in place of orders.", "amends": plan.ID, "steps": []any{
		map[string]any{"title": "Payouts", "description": "What each seller is owed (/sell/payouts)."},
	}}
	text, isErr, res := toolResult(t, f.post(t, call("propose_change", amend), nil))
	if isErr || !strings.Contains(res["note"].(string), "they replace the change Seller portal's steps from step 3 on, those not started") {
		t.Fatalf("an amendment while the run builds: %v %q %v", isErr, text, res)
	}
}

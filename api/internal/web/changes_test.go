package web

import (
	"context"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/store"
)

// Change plans in the web API (docs/plans/change-plans.md): the change JSON
// with its steps, progress and estimate, the plans listed, an amendment
// accepted, and a failed plan resumed.

var portalPlan = store.ChangePlan{Title: "Seller portal", Description: "Sellers run their own shop.", Steps: []store.ChangeStep{
	{Title: "Sellers sign in", Description: "A sign-in page for sellers (/sell)."},
	{Title: "List your products", Description: "A page where a seller adds products (/sell/products)."},
	{Title: "Orders", Description: "The seller's orders (/sell/orders)."},
}}

// liveProject is a project of c's, live.
func (r *rig) liveProject(c *customer, name string) store.Project {
	r.t.Helper()
	ctx := context.Background()
	pr := c.project(name)
	p, _ := r.store.Project(ctx, pr.ID)
	p.Status, p.LiveURL = store.ProjectLive, "https://web-"+name+".example"
	if err := r.store.UpdateProject(ctx, p); err != nil {
		r.t.Fatal(err)
	}
	return p
}

// finish ends the project's build running or queued with status, and
// queues next.
func (r *rig) finish(projectID string, status store.BuildStatus, errText string, next store.Build) {
	r.t.Helper()
	ctx := context.Background()
	b, err := r.store.ActiveBuild(ctx, projectID)
	if err != nil {
		r.t.Fatal(err)
	}
	at := time.Now()
	b.Status, b.Stage, b.Error, b.FinishedAt = status, store.StageDone, errText, &at
	if _, err := r.store.FinishBuildAndQueue(ctx, b, next); err != nil {
		r.t.Fatal(err)
	}
}

func TestAChangePlanAccepted(t *testing.T) {
	r := newRig(t, options{})
	ctx := context.Background()
	c := r.customer("plan@example.com")
	pr := r.liveProject(c, "plan")
	ch, err := r.store.ProposeChangePlan(ctx, pr.ID, portalPlan)
	if err != nil {
		t.Fatal(err)
	}
	// Proposed, the project says it with its steps and its estimate.
	var got struct{ Change map[string]any }
	c.do("GET", "/api/projects/"+pr.ID, nil, &got)
	steps, _ := got.Change["steps"].([]any)
	est, _ := got.Change["estimate"].(map[string]any)
	if got.Change["id"] != ch.ID || got.Change["title"] != "Seller portal" || len(steps) != 3 || got.Change["status"] != "proposed" ||
		got.Change["accepted_at"] != nil || got.Change["step_now"] != float64(0) || len(got.Change["progress"].([]any)) != 3 ||
		est["credits_low"] != float64(6) || est["credits_high"] != float64(18) {
		t.Fatalf("the project's change %v", got.Change)
	}
	var out map[string]any
	if status := c.do("POST", "/api/projects/"+pr.ID+"/changes/"+ch.ID+"/accept", nil, &out); status != 202 {
		t.Fatalf("accept %d %v", status, out)
	}
	build, view := out["build"].(map[string]any), out["change"].(map[string]any)
	progress := view["progress"].([]any)
	if build["change_id"] != ch.ID || build["change_step"] != float64(1) || view["status"] != "accepted" || view["accepted_at"] == nil ||
		view["step_now"] != float64(1) || progress[0].(map[string]any)["state"] != "building" || progress[1].(map[string]any)["state"] != "pending" {
		t.Fatalf("accepted %v", out)
	}
	// Step 1 goes live: two steps are left to pay for.
	r.finish(pr.ID, store.BuildSucceeded, "", store.Build{Kind: store.BuildChange, ChangeID: ch.ID, ChangeStep: 2})
	var list struct{ Changes []map[string]any }
	if status := c.do("GET", "/api/projects/"+pr.ID+"/changes", nil, &list); status != 200 || len(list.Changes) != 1 {
		t.Fatalf("the plans %d %v", status, list)
	}
	plan := list.Changes[0]
	progress = plan["progress"].([]any)
	if plan["id"] != ch.ID || plan["step_now"] != float64(2) || progress[0].(map[string]any)["state"] != "live" ||
		progress[0].(map[string]any)["live_at"] == nil || plan["estimate"].(map[string]any)["credits_high"] != float64(12) {
		t.Fatalf("the plan listed %v", plan)
	}
	// Another customer reads none of them.
	if status, code := r.customer("other@example.com").refused("GET", "/api/projects/"+pr.ID+"/changes", nil); status != 404 || code != "not_found" {
		t.Fatalf("another customer: %d %s", status, code)
	}
}

// An amendment accepted is its plan, its steps left replaced; one that
// would make it more than six steps is refused, and nothing changes.
func TestAnAmendmentAccepted(t *testing.T) {
	r := newRig(t, options{})
	ctx := context.Background()
	c := r.customer("amend@example.com")
	pr := r.liveProject(c, "amend")
	ch, _ := r.store.ProposeChangePlan(ctx, pr.ID, portalPlan)
	if _, _, err := r.store.(changeQueuer).QueueChangeBuild(ctx, ch.ID); err != nil {
		t.Fatal(err)
	}
	five := make([]store.ChangeStep, 6)
	for i := range five {
		five[i] = store.ChangeStep{Title: "a", Description: "b"}
	}
	long, _ := r.store.ProposeChangePlan(ctx, pr.ID, store.ChangePlan{Description: "More.", Amends: ch.ID, Steps: five})
	if status, code := c.refused("POST", "/api/projects/"+pr.ID+"/changes/"+long.ID+"/accept", nil); status != 409 || code != "plan_too_long" {
		t.Fatalf("too long: %d %s", status, code)
	}
	a, _ := r.store.ProposeChangePlan(ctx, pr.ID, store.ChangePlan{Description: "Payouts.", Amends: ch.ID, Steps: []store.ChangeStep{
		{Title: "Payouts", Description: "What each seller is owed."}}})
	var out map[string]any
	if status := c.do("POST", "/api/projects/"+pr.ID+"/changes/"+a.ID+"/accept", nil, &out); status != 202 {
		t.Fatalf("accept %d %v", status, out)
	}
	view := out["change"].(map[string]any)
	steps := view["steps"].([]any)
	if out["amended"] != true || view["id"] != ch.ID || len(steps) != 2 || steps[1].(map[string]any)["title"] != "Payouts" ||
		out["build"].(map[string]any)["change_id"] != ch.ID {
		t.Fatalf("accepted %v", out)
	}
	// The project shows the plan, not the amendment.
	var got struct{ Change map[string]any }
	c.do("GET", "/api/projects/"+pr.ID, nil, &got)
	if got.Change["id"] != ch.ID || len(got.Change["steps"].([]any)) != 2 {
		t.Fatalf("the project's change %v", got.Change)
	}
	if a, _ = r.store.Change(ctx, a.ID); a.Status != store.ChangeDone || a.AcceptedAt == nil {
		t.Fatalf("the amendment %+v", a)
	}
}

// A plan stopped at a step that failed is tried again from that step.
func TestResumingAPlan(t *testing.T) {
	r := newRig(t, options{})
	ctx := context.Background()
	c := r.customer("resume@example.com")
	pr := r.liveProject(c, "resume")
	ch, _ := r.store.ProposeChangePlan(ctx, pr.ID, portalPlan)
	_, _, _ = r.store.(changeQueuer).QueueChangeBuild(ctx, ch.ID)
	resume := func(id string) (int, map[string]any) {
		var out map[string]any
		status := c.do("POST", "/api/projects/"+pr.ID+"/changes/"+id+"/resume", nil, &out)
		return status, out
	}
	if status, out := resume(ch.ID); status != 409 || out["code"] != "change_not_resumable" {
		t.Fatalf("while its step builds: %d %v", status, out)
	}
	r.finish(pr.ID, store.BuildSucceeded, "", store.Build{Kind: store.BuildChange, ChangeID: ch.ID, ChangeStep: 2})
	r.finish(pr.ID, store.BuildFailed, "The release did not go live.", store.Build{})
	if err := r.store.MarkChangeFailed(ctx, ch.ID); err != nil {
		t.Fatal(err)
	}
	p, _ := r.store.Project(ctx, pr.ID)
	p.Status = store.ProjectLive
	_ = r.store.UpdateProject(ctx, p)
	var got struct{ Change map[string]any }
	c.do("GET", "/api/projects/"+pr.ID, nil, &got)
	if got.Change["status"] != "failed" || got.Change["progress"].([]any)[1].(map[string]any)["error"] != "The release did not go live." {
		t.Fatalf("failed %v", got.Change)
	}
	status, out := resume(ch.ID)
	if status != 202 || out["build"].(map[string]any)["change_step"] != float64(2) || out["change"].(map[string]any)["status"] != "accepted" ||
		out["change"].(map[string]any)["step_now"] != float64(2) {
		t.Fatalf("resumed: %d %v", status, out)
	}
	if got, _ := r.store.Project(ctx, pr.ID); got.Status != store.ProjectChanging {
		t.Fatalf("project %s", got.Status)
	}
	if status, out := resume("a0000000-0000-0000-0000-000000000000"); status != 404 || out["code"] != "change_not_found" {
		t.Fatalf("no change: %d %v", status, out)
	}
	// A plan done has nothing to build again.
	r.finish(pr.ID, store.BuildSucceeded, "", store.Build{Kind: store.BuildChange, ChangeID: ch.ID, ChangeStep: 3})
	r.finish(pr.ID, store.BuildSucceeded, "", store.Build{})
	_ = r.store.MarkChangeDone(ctx, ch.ID)
	if status, out := resume(ch.ID); status != 409 || out["code"] != "change_not_resumable" {
		t.Fatalf("a plan done: %d %v", status, out)
	}
}

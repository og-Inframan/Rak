package web

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// A change the planner proposed, accepted from the admin console on the
// customer's behalf (admin_changes.go): the customer's accept, its checks,
// refusals and queueing, their credits paying; kept in the audit log; and
// said in the chat as RAK support's.

// pendingChangeAnswer is the project's pending change as the admin console
// reads it.
type pendingChangeAnswer struct {
	Change  *adminPendingChange `json:"change"`
	Plan    plans.ID            `json:"plan"`
	Balance float64             `json:"balance"`
}

func pendingChangeOf(t *testing.T, boss *customer, projectID string) pendingChangeAnswer {
	t.Helper()
	var out pendingChangeAnswer
	if status := boss.do("GET", "/api/admin/projects/"+projectID+"/changes/pending", nil, &out); status != 200 {
		t.Fatalf("the pending change %d", status)
	}
	return out
}

// acceptAs accepts a change by path, as whoever c is: its status and its
// answer.
func acceptAs(c *customer, path string) (int, map[string]any) {
	c.rig.t.Helper()
	var out map[string]any
	status := c.do("POST", path, nil, &out)
	return status, out
}

func customerAccept(projectID, changeID string) string {
	return "/api/projects/" + projectID + "/changes/" + changeID + "/accept"
}

func adminAccept(projectID, changeID string) string {
	return "/api/admin/projects/" + projectID + "/changes/" + changeID + "/accept"
}

func lastNote(t *testing.T, r *rig, projectID string) store.Message {
	t.Helper()
	msgs, err := r.store.Messages(context.Background(), projectID, 0)
	if err != nil || len(msgs) == 0 {
		t.Fatalf("the transcript %v %+v", err, msgs)
	}
	return msgs[len(msgs)-1]
}

func detailsOf(t *testing.T, row map[string]any) map[string]any {
	t.Helper()
	d, ok := row["details"].(map[string]any)
	if !ok {
		raw, _ := json.Marshal(row["details"])
		t.Fatalf("an audit row's details %s", raw)
	}
	return d
}

// An admin accepts the pending change for the customer: queued as the
// customer's accept queues it, said in the chat as RAK support's, and kept in
// the audit log with who accepted which change; the next one, while that one
// builds, waits for it.
func TestAnAdminAcceptsAChangeForTheCustomer(t *testing.T) {
	r, boss, _ := adminRig(t)
	ctx := context.Background()
	owner := r.customer("owner@example.com")
	pr := r.liveProject(owner, "shop")

	if got := pendingChangeOf(t, boss, pr.ID); got.Change != nil {
		t.Fatalf("a pending change before any: %+v", got.Change)
	}
	ch, err := r.store.ProposeChangePlan(ctx, pr.ID, portalPlan)
	if err != nil {
		t.Fatal(err)
	}
	got := pendingChangeOf(t, boss, pr.ID)
	if got.Change == nil || got.Change.ID != ch.ID || got.Change.Title != "Seller portal" || len(got.Change.Steps) != 3 ||
		got.Change.Estimate.CreditsLow == 0 || got.Change.FixesReport || got.Plan != plans.Free || got.Balance <= 0 {
		t.Fatalf("the pending change %+v", got)
	}

	// To the customer, and to no one signed in, the routes are not there,
	// and nothing is accepted.
	if status, code := owner.refused("GET", "/api/admin/projects/"+pr.ID+"/changes/pending", nil); status != 404 || code != "not_found" {
		t.Fatalf("the customer read it: %d %s", status, code)
	}
	if status, code := owner.refused("POST", adminAccept(pr.ID, ch.ID), nil); status != 404 || code != "not_found" {
		t.Fatalf("the customer used the admin's accept: %d %s", status, code)
	}
	var e apiError
	if status := r.getWithoutSession("/api/admin/projects/"+pr.ID+"/changes/pending", &e); status != 404 || e.Code != "not_found" {
		t.Fatalf("signed out: %d %+v", status, e)
	}
	if c, _ := r.store.Change(ctx, ch.ID); c.Status != store.ChangeProposed {
		t.Fatalf("a refused accept accepted the change: %s", c.Status)
	}
	if rows := auditRows(t, boss, "?action=change.accept"); len(rows) != 0 {
		t.Fatalf("a customer's request kept as an admin's: %+v", rows)
	}

	status, out := acceptAs(boss, adminAccept(pr.ID, ch.ID))
	if status != 202 {
		t.Fatalf("the admin's accept %d %v", status, out)
	}
	build, view := out["build"].(map[string]any), out["change"].(map[string]any)
	if build["kind"] != "change" || build["change_id"] != ch.ID || build["project_id"] != pr.ID || view["status"] != "accepted" ||
		out["waits_for"] != nil || out["amended"] != nil {
		t.Fatalf("accepted %v", out)
	}
	if p, _ := r.store.Project(ctx, pr.ID); p.Status != store.ProjectChanging {
		t.Fatalf("the project is %s", p.Status)
	}
	if note := lastNote(t, r, pr.ID); note.Role != store.RoleSystem || note.Text != supportChangeStarted {
		t.Fatalf("the chat's note %+v", note)
	}
	// The customer reads the note as any of RAK's.
	if msgs := transcriptOf(t, owner, pr.ID); len(msgs) == 0 || msgs[len(msgs)-1].Text != "Change started by RAK support, on your behalf." {
		t.Fatalf("the customer's transcript %+v", msgs)
	}
	rows := auditRows(t, boss, "?action=change.accept")
	if len(rows) != 1 || rows[0]["admin_email"] != "boss@rak.example" || rows[0]["project_id"] != pr.ID ||
		rows[0]["user_id"] != owner.user.ID {
		t.Fatalf("the audit log %+v", rows)
	}
	if d := detailsOf(t, rows[0]); d["change_id"] != ch.ID || d["outcome"] != "started" || d["build_id"] != build["id"] ||
		d["title"] != "Seller portal" {
		t.Fatalf("the audit row's details %v", d)
	}
	// Accepted, it is pending no more, and is not accepted again.
	if got := pendingChangeOf(t, boss, pr.ID); got.Change != nil {
		t.Fatalf("still pending: %+v", got.Change)
	}
	if status, out := acceptAs(boss, adminAccept(pr.ID, ch.ID)); status != 409 || out["code"] != "change_not_current" {
		t.Fatalf("accepted again: %d %v", status, out)
	}

	// The next change, accepted while that one builds, waits for it.
	running, _ := r.store.ActiveBuild(ctx, pr.ID)
	next, _ := r.store.ProposeChange(ctx, pr.ID, "A bigger logo")
	status, out = acceptAs(boss, adminAccept(pr.ID, next.ID))
	if status != 202 || out["build"] != nil || out["waits_for"].(map[string]any)["id"] != running.ID {
		t.Fatalf("accepted while a build runs: %d %v", status, out)
	}
	if note := lastNote(t, r, pr.ID); note.Text != supportChangeWaits {
		t.Fatalf("the chat's note %+v", note)
	}
	rows = auditRows(t, boss, "?action=change.accept")
	if d := detailsOf(t, rows[0]); len(rows) != 2 || d["change_id"] != next.ID || d["outcome"] != "waits" || d["waits_for"] != running.ID {
		t.Fatalf("the audit log %+v", rows)
	}
}

// An amendment accepted for the customer is applied to its plan, said so.
func TestAnAdminAcceptsAnAmendmentForTheCustomer(t *testing.T) {
	r, boss, _ := adminRig(t)
	ctx := context.Background()
	owner := r.customer("owner@example.com")
	pr := r.liveProject(owner, "shop")
	ch, _ := r.store.ProposeChangePlan(ctx, pr.ID, portalPlan)
	if _, _, err := r.store.(changeQueuer).QueueChangeBuild(ctx, ch.ID); err != nil {
		t.Fatal(err)
	}
	a, _ := r.store.ProposeChangePlan(ctx, pr.ID, store.ChangePlan{Description: "Payouts.", Amends: ch.ID, Steps: []store.ChangeStep{
		{Title: "Payouts", Description: "What each seller is owed."}}})
	if got := pendingChangeOf(t, boss, pr.ID); got.Change == nil || got.Change.ID != a.ID || got.Change.Amends != ch.ID {
		t.Fatalf("the pending amendment %+v", got.Change)
	}
	status, out := acceptAs(boss, adminAccept(pr.ID, a.ID))
	if status != 202 || out["amended"] != true || out["change"].(map[string]any)["id"] != ch.ID {
		t.Fatalf("accepted %d %v", status, out)
	}
	if note := lastNote(t, r, pr.ID); note.Text != supportChangeAmended {
		t.Fatalf("the chat's note %+v", note)
	}
	rows := auditRows(t, boss, "?action=change.accept")
	if d := detailsOf(t, rows[0]); len(rows) != 1 || d["change_id"] != a.ID || d["outcome"] != "amended" || d["plan_id"] != ch.ID {
		t.Fatalf("the audit log %+v", rows)
	}
}

// An admin's accept is refused as the customer's is, with the same JSON: the
// app not live, a change that is not the newest, another project's, and the
// owner's credits short, which their own pay for whatever the admin's are.
// Nothing refused is kept in the audit log.
func TestAnAdminsAcceptIsRefusedAsTheCustomersIs(t *testing.T) {
	r, boss, _ := adminRig(t)
	ctx := context.Background()
	owner := r.customer("owner@example.com")
	pr := owner.project("shop")
	ch, _ := r.store.ProposeChange(ctx, pr.ID, "A red button")

	same := func(what, changeID string, wantStatus int, wantCode string) {
		t.Helper()
		cs, cout := acceptAs(owner, customerAccept(pr.ID, changeID))
		as, aout := acceptAs(boss, adminAccept(pr.ID, changeID))
		if cs != wantStatus || cout["code"] != wantCode || as != cs || !reflect.DeepEqual(aout, cout) {
			t.Fatalf("%s: the customer's %d %v, the admin's %d %v", what, cs, cout, as, aout)
		}
	}
	same("not live", ch.ID, 409, "project_not_live")

	p, _ := r.store.Project(ctx, pr.ID)
	p.Status, p.LiveURL = store.ProjectLive, "https://web-shop.example"
	_ = r.store.UpdateProject(ctx, p)
	stale := ch
	ch, _ = r.store.ProposeChange(ctx, pr.ID, "A blue button")
	same("superseded", stale.ID, 409, "change_not_current")
	same("no such change", "00000000-0000-0000-0000-000000000000", 404, "change_not_found")
	other, _ := r.store.ProposeChange(ctx, r.customer("someone@example.com").project("other").ID, "A green button")
	same("another project's", other.ID, 404, "change_not_found")

	// The owner's credits pay: short of them, refused, though the admin has
	// plenty; the admin's own credits spent, it goes as the owner's allow.
	need := plans.Of(plans.Free).MinToBuild()
	owner.spend(owner.balance() - need + 1)
	same("out of credits", ch.ID, 402, "out_of_credits")
	if c, _ := r.store.Change(ctx, ch.ID); c.Status != store.ChangeProposed {
		t.Fatalf("a refused accept accepted the change: %s", c.Status)
	}
	if rows := auditRows(t, boss, "?action=change.accept"); len(rows) != 0 {
		t.Fatalf("a refusal kept in the audit log: %+v", rows)
	}
	if status, code := boss.refused("POST", adminAccept("00000000-0000-0000-0000-000000000000", ch.ID), nil); status != 404 || code != "not_found" {
		t.Fatalf("no such project: %d %s", status, code)
	}

	owner.spend(-1)
	boss.spend(boss.balance())
	if status, out := acceptAs(boss, adminAccept(pr.ID, ch.ID)); status != 202 {
		t.Fatalf("with the owner's credits: %d %v", status, out)
	}
	if rows := auditRows(t, boss, "?action=change.accept"); len(rows) != 1 {
		t.Fatalf("the audit log %+v", rows)
	}
}

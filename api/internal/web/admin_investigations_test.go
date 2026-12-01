package web

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/store"
)

// An operator starts an investigation of a project's reported bug from the
// admin console (the operator API): RAK's own, one at a time, kept with
// why in the audit log, and read back.
func TestAnOperatorInvestigatesAReportedBug(t *testing.T) {
	r, boss, gh := builderRig(t)
	rosa := r.customer("rosa@example.com")
	dukaan := r.builtProject(rosa, gh, "Apni Dukaan")
	path := "/api/admin/projects/" + dukaan.ID + "/investigations"
	complaint := "I registered as a delivery partner in the Partner app, but it never reached the owner for approval."
	body := map[string]any{"complaint": complaint, "reason": "The owner wrote in"}
	if status, code := rosa.refused("POST", path, body); status != 404 || code != "not_found" {
		t.Fatalf("a customer: %d %s", status, code)
	}
	for _, c := range []struct {
		body map[string]any
		code string
	}{
		{map[string]any{"complaint": "  "}, "no_complaint"},
		{map[string]any{"complaint": strings.Repeat("a", 4001)}, "complaint_too_long"},
	} {
		if status, code := boss.refused("POST", path, c.body); status != 400 || code != c.code {
			t.Errorf("%v: %d %s", c.body, status, code)
		}
	}
	var started struct {
		Investigation store.Investigation `json:"investigation"`
	}
	if status := boss.do("POST", path, body, &started); status != 202 {
		t.Fatalf("start: %d", status)
	}
	inv := started.Investigation
	if inv.ProjectID != dukaan.ID || inv.Trigger != store.InvestigateOperator || inv.Complaint != complaint ||
		inv.Status != store.InvestigationQueued || inv.RequestedBy == "" {
		t.Fatalf("the investigation is %+v", inv)
	}
	// One at a time.
	if status, code := boss.refused("POST", path, body); status != 409 || code != "investigation_open" {
		t.Fatalf("a second: %d %s", status, code)
	}
	var list struct {
		Investigations []store.Investigation `json:"investigations"`
	}
	if status := boss.do("GET", path, nil, &list); status != 200 || len(list.Investigations) != 1 || list.Investigations[0].ID != inv.ID {
		t.Fatalf("the list: %d %+v", status, list)
	}
	var one struct {
		Investigation store.Investigation `json:"investigation"`
	}
	if status := boss.do("GET", "/api/admin/investigations/"+inv.ID, nil, &one); status != 200 || one.Investigation.ID != inv.ID {
		t.Fatalf("one: %d %+v", status, one)
	}
	if status, code := boss.refused("GET", "/api/admin/investigations/00000000-0000-4000-8000-000000000000", nil); status != 404 || code != "not_found" {
		t.Fatalf("none: %d %s", status, code)
	}
	entries, _, err := r.pg.AuditLog(context.Background(), store.AuditQuery{})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range entries {
		found = found || (e.Action == "investigation.start" && e.ProjectID == dukaan.ID && e.Reason == "The owner wrote in")
	}
	if !found {
		t.Fatal("the investigation was not kept in the audit log")
	}
}

// Each investigation the admin console reads says the changes that used its
// finding: the change's own investigation, and the earlier one it started
// from as its lead, each with the change named.
func TestTheAdminConsoleSaysWhichChangesUsedAnInvestigation(t *testing.T) {
	r, boss, gh := builderRig(t)
	ctx := context.Background()
	rosa := r.customer("rosa@example.com")
	dukaan := r.builtProject(rosa, gh, "Apni Dukaan")
	path := "/api/admin/projects/" + dukaan.ID + "/investigations"
	complaint := "A delivery partner signed up, but the owner never saw them to approve."
	var started struct {
		Investigation store.Investigation `json:"investigation"`
	}
	if status := boss.do("POST", path, map[string]any{"complaint": complaint, "reason": "The owner wrote in"}, &started); status != 202 {
		t.Fatalf("start: %d", status)
	}
	op := started.Investigation
	claimed, ok, err := r.pg.ClaimInvestigation(ctx, "w1", time.Minute)
	if err != nil || !ok || claimed.ID != op.ID {
		t.Fatalf("the claim: %v %v", ok, err)
	}
	if err := r.pg.ReportInvestigation(ctx, op.ID, store.InvestigationReport{Reproduced: true,
		Cause: "The sign-ups are filed under the owner's own account.", FixTask: "Keep them to their member by access.", Summary: "Signed up as a partner, then looked as the owner."}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	claimed.Status, claimed.FinishedAt = store.InvestigationReported, &now
	if err := r.pg.SaveInvestigation(ctx, claimed, 0); err != nil {
		t.Fatal(err)
	}

	type use struct {
		ChangeID string `json:"change_id"`
		Change   string `json:"change"`
		How      string `json:"how"`
	}
	type view struct {
		ID     string `json:"id"`
		UsedBy []use  `json:"used_by"`
	}
	var one struct {
		Investigation view `json:"investigation"`
	}
	if status := boss.do("GET", "/api/admin/investigations/"+op.ID, nil, &one); status != 200 || one.Investigation.UsedBy == nil ||
		len(one.Investigation.UsedBy) != 0 {
		t.Fatalf("unused: %d %+v", status, one)
	}

	ch, err := r.pg.ProposeChangePlan(ctx, dukaan.ID, store.ChangePlan{Title: "Partners reach the owner",
		Description: "Show partners' sign-ups to the owner.", BugReport: complaint, InvestigationID: op.ID})
	if err != nil {
		t.Fatal(err)
	}
	own, err := r.pg.CreateInvestigation(ctx, store.Investigation{ProjectID: dukaan.ID, ChangeID: ch.ID,
		Trigger: store.InvestigateReport, Complaint: complaint, LeadID: op.ID})
	if err != nil {
		t.Fatal(err)
	}

	var list struct {
		Investigations []view `json:"investigations"`
	}
	if status := boss.do("GET", path, nil, &list); status != 200 || len(list.Investigations) != 2 {
		t.Fatalf("the list: %d %+v", status, list)
	}
	if v := list.Investigations[0]; v.ID != own.ID || len(v.UsedBy) != 0 {
		t.Errorf("the change's own, not reported yet: %+v", v)
	}
	want := use{ChangeID: ch.ID, Change: "Partners reach the owner", How: store.UsedLead}
	if v := list.Investigations[1]; v.ID != op.ID || len(v.UsedBy) != 1 || v.UsedBy[0] != want {
		t.Errorf("the operator's: %+v", v)
	}
	if status := boss.do("GET", "/api/admin/investigations/"+op.ID, nil, &one); status != 200 ||
		len(one.Investigation.UsedBy) != 1 || one.Investigation.UsedBy[0] != want {
		t.Fatalf("one: %d %+v", status, one)
	}
}

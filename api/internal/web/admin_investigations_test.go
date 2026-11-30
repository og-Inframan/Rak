package web

import (
	"context"
	"strings"
	"testing"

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

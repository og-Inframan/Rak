package mcpserver

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/store"
)

const ridersBug = "A rider signed up, but the owner never saw them to approve."

// reportedInvestigation is an operator's investigation of what, ended with
// its report: reproduced, with cause.
func reportedInvestigation(t *testing.T, f *fixture, projectID, what, cause string) store.Investigation {
	t.Helper()
	ctx := context.Background()
	inv, err := f.st.CreateInvestigation(ctx, store.Investigation{ProjectID: projectID, Trigger: store.InvestigateOperator,
		RequestedBy: "boss", Complaint: what})
	if err != nil {
		t.Fatal(err)
	}
	claimed, ok, err := f.st.ClaimInvestigation(ctx, "w1", time.Minute)
	if err != nil || !ok || claimed.ID != inv.ID {
		t.Fatalf("the claim: %v %v", ok, err)
	}
	if err := f.st.ReportInvestigation(ctx, inv.ID, store.InvestigationReport{Reproduced: true, Cause: cause,
		FixTask: "Keep rider_signups to their member by access, not an owner key.", Summary: "Signed up, then looked as the owner."}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	claimed.Status, claimed.FinishedAt = store.InvestigationReported, &now
	if err := f.st.SaveInvestigation(ctx, claimed, 0); err != nil {
		t.Fatal(err)
	}
	got, _ := f.st.Investigation(ctx, inv.ID)
	return got
}

// get_project lists the project's investigations, the operator's and the
// customer's alike, newest first: who asked, what was reported, what was
// found, the lead one started from, and the changes that used each.
func TestGetProjectListsTheInvestigations(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.status(t, store.ProjectLive)
	if _, _, res := toolResult(t, f.post(t, call("get_project", nil), nil)); res["investigations"] != nil {
		t.Fatalf("a project with none lists %v", res["investigations"])
	}
	cause := "rider_signups is owned by the user who made it, so the owner's admin files it under Your own account."
	op := reportedInvestigation(t, f, f.project.ID, ridersBug, cause)
	text, isErr, res := toolResult(t, f.post(t, call("propose_change", map[string]any{"title": "Riders reach the owner",
		"description": "Show riders' sign-ups to the owner.", "bug_report": ridersBug + "\n\nRAK found: " + cause,
		"investigation_id": op.ID}), nil))
	if isErr {
		t.Fatal(text)
	}
	ch, _ := f.st.Change(ctx, res["change_id"].(string))
	if ch.InvestigationID != op.ID {
		t.Fatalf("the change names %q", ch.InvestigationID)
	}
	own, err := f.st.CreateInvestigation(ctx, store.Investigation{ProjectID: f.project.ID, ChangeID: ch.ID, Trigger: store.InvestigateReport,
		Complaint: ch.BugReport, LeadID: op.ID})
	if err != nil {
		t.Fatal(err)
	}

	_, _, res = toolResult(t, f.post(t, call("get_project", nil), nil))
	list, _ := res["investigations"].([]any)
	if len(list) != 2 {
		t.Fatalf("investigations: %v", res["investigations"])
	}
	newest, older := list[0].(map[string]any), list[1].(map[string]any)
	if newest["id"] != own.ID || newest["by"] != "the customer" || newest["status"] != "queued" || newest["lead"] != op.ID ||
		len(newest["used_by"].([]any)) != 0 || newest["cause"] != nil {
		t.Errorf("the change's investigation: %v", newest)
	}
	if older["id"] != op.ID || older["by"] != "RAK's operator" || older["status"] != "reproduced" || older["complaint"] != ridersBug ||
		older["cause"] != cause || !strings.HasPrefix(older["fix_task"].(string), "Keep rider_signups") || older["when"] == "" {
		t.Errorf("the operator's investigation: %v", older)
	}
	used, _ := older["used_by"].([]any)
	if len(used) != 1 || used[0].(map[string]any)["change_id"] != ch.ID || used[0].(map[string]any)["change"] != "Riders reach the owner" ||
		used[0].(map[string]any)["how"] != "as a lead" {
		t.Errorf("the operator's investigation was used by %v", used)
	}
	if c := res["change"].(map[string]any); c["investigation_id"] != op.ID {
		t.Errorf("the change: %v", c)
	}
}

// propose_change names an earlier investigation only with a bug report, and
// only one of this project's that reported.
func TestProposeChangeNamesAnInvestigationThatReported(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.status(t, store.ProjectLive)
	other, err := f.st.CreateProject(ctx, f.project.UserID, "Another app")
	if err != nil {
		t.Fatal(err)
	}
	theirs := reportedInvestigation(t, f, other.ID, ridersBug, "Theirs.")
	queued, err := f.st.CreateInvestigation(ctx, store.Investigation{ProjectID: f.project.ID, Trigger: store.InvestigateOperator,
		RequestedBy: "boss", Complaint: ridersBug})
	if err != nil {
		t.Fatal(err)
	}
	change := func(args map[string]any) map[string]any {
		out := map[string]any{"description": "Show riders' sign-ups to the owner."}
		for k, v := range args {
			out[k] = v
		}
		return out
	}
	for _, c := range []struct {
		args map[string]any
		says string
	}{
		{change(map[string]any{"investigation_id": queued.ID}), "investigation_id goes with bug_report"},
		{change(map[string]any{"bug_report": ridersBug, "investigation_id": "no-such-investigation"}), "names no investigation of this project"},
		{change(map[string]any{"bug_report": ridersBug, "investigation_id": theirs.ID}), "names no investigation of this project"},
		{change(map[string]any{"bug_report": ridersBug, "investigation_id": queued.ID}), "has no report (it is waiting to start)"},
	} {
		text, isErr, _ := toolResult(t, f.post(t, call("propose_change", c.args), nil))
		if !isErr || !strings.Contains(text, c.says) {
			t.Errorf("%v: %v %q", c.args, isErr, text)
		}
	}
	if _, err := f.st.LatestChange(ctx, f.project.ID); err == nil {
		t.Fatal("a change was kept")
	}
	// A bug report alone, as before.
	text, isErr, res := toolResult(t, f.post(t, call("propose_change", change(map[string]any{"bug_report": ridersBug})), nil))
	if isErr {
		t.Fatal(text)
	}
	if ch, _ := f.st.Change(ctx, res["change_id"].(string)); ch.BugReport != ridersBug || ch.InvestigationID != "" {
		t.Fatalf("the change: %+v", ch)
	}
}

// propose_change's input schema takes bug_report and investigation_id as
// properties, beside the plan's.
func TestProposeChangesSchemaTakesTheBugReport(t *testing.T) {
	f := newFixture(t)
	a := f.post(t, rpc("tools/list", nil), nil)
	tools := a.body["result"].(map[string]any)["tools"].([]any)
	for _, raw := range tools {
		tl := raw.(map[string]any)
		if tl["name"] != "propose_change" {
			continue
		}
		schema := tl["inputSchema"].(map[string]any)
		props := schema["properties"].(map[string]any)
		for _, name := range []string{"title", "description", "steps", "amends", "apps", "bug_report", "investigation_id"} {
			if props[name] == nil {
				t.Errorf("propose_change's properties have no %s", name)
			}
		}
		for key := range schema {
			if key != "type" && key != "properties" && key != "required" && key != "additionalProperties" {
				t.Errorf("propose_change's schema has %q beside its properties", key)
			}
		}
		return
	}
	t.Fatal("no propose_change")
}

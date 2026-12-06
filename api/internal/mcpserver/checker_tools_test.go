package mcpserver

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/buildtask"
	"github.com/og-inframan/rak/api/internal/engine"
	"github.com/og-inframan/rak/api/internal/store"
	"github.com/og-inframan/rak/api/internal/template"
)

// binaryEngine is the engine's tools with their binary: whole, in chunks.
type binaryEngine struct {
	fakeEngine
	whole []byte
}

func (e *binaryEngine) Binary(_ context.Context, offset, length int64) (engine.BinaryChunk, error) {
	end := min(offset+length, int64(len(e.whole)))
	if offset > end {
		offset = end
	}
	return engine.BinaryChunk{Data: e.whole[offset:end], Offset: offset, Total: int64(len(e.whole)), SHA256: "abc"}, nil
}

// checkerCall calls tool as the project's checker, in run.
func (f *builderFixture) checkerCall(t *testing.T, run, tool string, args any) (string, bool, map[string]any) {
	t.Helper()
	return toolResult(t, f.post(t, call(tool, args), map[string]string{
		AgentHeader: f.agent(template.CheckerAgent(f.project.Slug)), RunHeader: run, ConversationHeader: ""}))
}

// The checker is listed its own tools, and its reports are kept of the
// check or investigation its run is; no one else may report, and no
// checker reports of another app's run.
func TestTheCheckerReportsItsCheckAndItsInvestigation(t *testing.T) {
	be := &binaryEngine{whole: bytes.Repeat([]byte("engine!"), 1000)}
	f := newBuilderFixture(t, func(o *Options) { o.EngineTools = be })
	ctx := context.Background()
	slug := f.project.Slug
	a := f.post(t, rpc("tools/list", nil), map[string]string{AgentHeader: f.agent(template.CheckerAgent(slug))})
	if got := strings.Join(toolNamesOf(t, a), " "); got != "report_check report_investigation engine_binary" {
		t.Fatalf("the checker is listed %q", got)
	}
	b := f.steps(t, "run-b")
	c, err := f.st.CreateCheck(ctx, store.Check{ProjectID: f.project.ID, BuildID: b.ID, Seq: 1, Subject: "spec:x:step:2", Round: 1})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.st.SetCheckRun(ctx, c.ID, "run-c"); err != nil {
		t.Fatal(err)
	}
	issues := map[string]any{"verdict": "issues", "summary": "Tried the orders page.",
		"issues": []any{map[string]any{"what": "The orders page lists nothing.", "where": "/admin/orders", "reproduce": "Open it."}}}
	for _, bad := range []map[string]any{
		{"verdict": "maybe", "summary": "x"},
		{"verdict": "issues", "summary": "x"},
		{"verdict": "pass", "summary": "x", "issues": []any{map[string]any{"what": "y"}}},
		{"verdict": "pass"},
		{"verdict": "issues", "summary": "x", "issues": []any{map[string]any{"when": "y"}}},
	} {
		if _, isErr, _ := f.checkerCall(t, "run-c", "report_check", bad); !isErr {
			t.Errorf("%v was kept", bad)
		}
	}
	if text, isErr, _ := f.checkerCall(t, "run-c", "report_check", issues); isErr {
		t.Fatalf("the check's report: %s", text)
	}
	got, _ := f.st.CheckOfRun(ctx, "run-c")
	if got.Verdict != store.VerdictIssues || len(got.Issues) != 1 || got.Issues[0].Where != "/admin/orders" {
		t.Fatalf("the check: %+v", got)
	}
	// A builder may not report, nor a checker of another app's run.
	if text, isErr, _ := toolResult(t, f.post(t, call("report_check", issues), map[string]string{
		AgentHeader: f.agent(template.StepsAgent(slug)), RunHeader: "run-c"})); !isErr || text != NotTheCheckers {
		t.Fatalf("a builder's report: %s", text)
	}
	if text, isErr, _ := toolResult(t, f.post(t, call("report_check", issues), map[string]string{
		AgentHeader: "other-builder/checker-other", RunHeader: "run-c"})); !isErr || !strings.Contains(text, "not a check of this app's") {
		t.Fatalf("another app's checker: %s", text)
	}
	if text, isErr, _ := f.checkerCall(t, "run-c", "next_task", map[string]any{}); !isErr || text != CheckerToolsAlone {
		t.Fatalf("the checker's next_task: %s", text)
	}

	inv, _ := f.st.CreateInvestigation(ctx, store.Investigation{ProjectID: f.project.ID, Trigger: store.InvestigateOperator,
		Complaint: "The owner never sees a new partner."})
	inv, _, _ = f.st.ClaimInvestigation(ctx, "w1", 60e9)
	inv.RunID = "run-i"
	if err := f.st.SaveInvestigation(ctx, inv, 60e9); err != nil {
		t.Fatal(err)
	}
	report := map[string]any{"reproduced": true, "cause": "The owner may not list partner_accounts.",
		"evidence": []any{"GET /api/c/partner_accounts as owner: 200 []"}, "fix_task": "Let owner list partner_accounts.",
		"summary": "Registered as delivery, listed as owner."}
	if text, isErr, _ := f.checkerCall(t, "run-i", "report_investigation", map[string]any{"reproduced": true, "summary": "x"}); !isErr ||
		!strings.Contains(text, "Cause is why") {
		t.Fatalf("a reproduced bug with no cause: %s", text)
	}
	if text, isErr, _ := f.checkerCall(t, "run-i", "report_check", issues); !isErr || !strings.Contains(text, "not a check of RAK's") {
		t.Fatalf("a check's report of an investigation: %s", text)
	}
	if text, isErr, _ := f.checkerCall(t, "run-i", "report_investigation", report); isErr {
		t.Fatalf("the investigation's report: %s", text)
	}
	if got, _ := f.st.Investigation(ctx, inv.ID); got.Reproduced == nil || !*got.Reproduced || got.FixTask != "Let owner list partner_accounts." {
		t.Fatalf("the investigation: %+v", got)
	}

	// The engine, a chunk at a time, for .rak/engine.sh.
	var whole []byte
	for off := 0; ; {
		_, isErr, res := f.checkerCall(t, "run-i", "engine_binary", map[string]any{"offset": off})
		if isErr {
			t.Fatalf("engine_binary: %v", res)
		}
		data, _ := base64.StdEncoding.DecodeString(res["data"].(string))
		whole = append(whole, data...)
		off = int(res["offset"].(float64) + res["length"].(float64))
		if res["done"] == true {
			break
		}
		if len(data) == 0 {
			t.Fatal("a chunk of nothing before the end")
		}
	}
	if !bytes.Equal(whole, be.whole) {
		t.Fatalf("read %d bytes of %d", len(whole), len(be.whole))
	}
}

// A publish is taken only of the task the build is at: one naming another
// task (a run that started over, reading its first task again), or a steps
// build's that names none, is refused, and nothing of it is kept.
func TestAPublishOfAnotherTaskIsRefused(t *testing.T) {
	f := newBuilderFixture(t)
	b := f.steps(t, "run-1")
	b.Task, b.TaskSeq = store.TaskStep, 3
	f.set(t, b)
	for _, args := range []map[string]any{
		{"published": map[string]any{"none": "Step 2 is live already."}},
		{"published": map[string]any{"task_id": "t1", "none": "Step 2 is live already."}},
		{"published": map[string]any{"task_id": "t2", "pr": 9}},
	} {
		text, isErr, _ := f.nextAsIs(t, "run-1", args)
		if !isErr || !strings.Contains(text, `"t3"`) {
			t.Fatalf("%v: %s", args, text)
		}
	}
	if got, _ := f.st.Build(context.Background(), b.ID); got.PublishedNone != "" || got.PublishedPR != 0 {
		t.Fatalf("a refused publish was kept: %+v", got)
	}
	// The current task's, with its id, is taken; its answer names its id.
	_, isErr, res := f.nextAsIs(t, "run-1", map[string]any{})
	if isErr || res["task_id"] != buildtask.TaskID(b) {
		t.Fatalf("the current task: %v", res)
	}
}

// A change that fixes a reported bug waits for its investigation, and is
// answered with what it found.
func TestAChangeTaskWaitsForItsInvestigation(t *testing.T) {
	f := newBuilderFixture(t)
	ctx := context.Background()
	c, _ := f.st.ProposeChangePlan(ctx, f.project.ID, store.ChangePlan{Description: "Partners reach the owner.",
		BugReport: "My registration never reached the owner."})
	c, _ = f.st.AcceptChange(ctx, c.ID)
	b := f.steps(t, "run-1")
	b.Task, b.TaskChangeID, b.TaskSeq = store.TaskChange, c.ID, 2
	f.set(t, b)
	inv, _ := f.st.CreateInvestigation(ctx, store.Investigation{ProjectID: f.project.ID, ChangeID: c.ID,
		Trigger: store.InvestigateReport, Complaint: c.BugReport})
	f.onSleep = func(n int) {
		if n != 3 {
			return
		}
		claimed, _, _ := f.st.ClaimInvestigation(ctx, "w1", 60e9)
		_ = f.st.ReportInvestigation(ctx, inv.ID, store.InvestigationReport{Reproduced: true, Cause: "The owner may not list them.",
			FixTask: "Let the owner list partner_accounts.", Summary: "Reproduced."})
		claimed.Status = store.InvestigationReported
		_ = f.st.SaveInvestigation(ctx, claimed, 0)
	}
	_, isErr, res := f.nextAsIs(t, "run-1", map[string]any{})
	if isErr || res["task"] != "change" || !strings.Contains(res["investigation"].(string), "The cause: The owner may not list them.") ||
		!strings.Contains(res["what_to_do"].(string), "Let the owner list partner_accounts.") {
		t.Fatalf("the change's task: %v", res)
	}
	if f.slept < 3 {
		t.Fatalf("it did not wait for the investigation: %d polls", f.slept)
	}
}

func TestAcceptanceAndDesignReviewAreRequiredForAChosenHomePass(t *testing.T) {
	f := newBuilderFixture(t)
	ctx := context.Background()
	b := f.steps(t, "run-b")
	subject := store.CheckSubjectOfStep("spec-id", 2)
	create := func(subject, run string, designRequired bool) store.Check {
		t.Helper()
		c, err := f.st.CreateCheck(ctx, store.Check{ProjectID: f.project.ID, BuildID: b.ID,
			Seq: 1, Subject: subject, Round: 1, RunID: run, DesignRequired: designRequired})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}

	prep := create(store.AcceptanceSubject(subject), "run-prep", false)
	create(subject, "run-verify", true)
	acceptance := map[string]any{"acceptance_test": "#!/bin/sh\nset -eu\ntest -f README.md\n"}
	pass := map[string]any{"verdict": "pass", "summary": "Tests passed, 390 and 1280 pixels compared."}
	if _, isErr, _ := f.checkerCall(t, "run-prep", "report_check", pass); !isErr {
		t.Fatal("preparation accepted an ordinary pass without a suite")
	}
	if _, isErr, _ := f.checkerCall(t, "run-verify", "report_check", acceptance); !isErr {
		t.Fatal("verification accepted a replacement suite")
	}
	if msg, isErr, _ := f.checkerCall(t, "run-prep", "report_check", acceptance); isErr {
		t.Fatal(msg)
	}
	if err := f.st.FinishCheck(ctx, prep.ID, store.CheckPassed, 0); err != nil {
		t.Fatal(err)
	}
	pass["acceptance_passed"] = true
	if _, isErr, _ := f.checkerCall(t, "run-verify", "report_check", pass); !isErr {
		t.Fatal("verification accepted test results without the design review")
	}
	delete(pass, "acceptance_passed")
	pass["design_reviewed"] = true
	if _, isErr, _ := f.checkerCall(t, "run-verify", "report_check", pass); !isErr {
		t.Fatal("verification accepted the design review without test results")
	}
	pass["acceptance_passed"] = true
	if msg, isErr, _ := f.checkerCall(t, "run-verify", "report_check", pass); isErr {
		t.Fatal(msg)
	}
}

// A checker that finds the acceptance tests themselves wrong, not the app,
// sends them corrected: RAK keeps them as the step's newest tests, once,
// and refuses a correction that is no script or of a step with no tests.
func TestTheCheckerCorrectsAcceptanceTestsThatAreWrong(t *testing.T) {
	f := newBuilderFixture(t)
	ctx := context.Background()
	b := f.steps(t, "run-b")
	subject := store.CheckSubjectOfStep("spec-id", 2)
	suites := func() []store.Check {
		t.Helper()
		all, err := f.st.ChecksOf(ctx, f.project.ID, store.AcceptanceSubject(subject))
		if err != nil {
			t.Fatal(err)
		}
		return all
	}
	if _, err := f.st.CreateCheck(ctx, store.Check{ProjectID: f.project.ID, BuildID: b.ID, Seq: 1, Subject: subject, Round: 1, RunID: "run-v1"}); err != nil {
		t.Fatal(err)
	}
	fixed := "#!/bin/sh\nset -eu\ninframan-browser console http://localhost:5197/\n"
	pass := map[string]any{"verdict": "pass", "summary": "The test grepped the clean report; corrected.",
		"acceptance_passed": true, "acceptance_fix": fixed}
	if _, isErr, _ := f.checkerCall(t, "run-v1", "report_check", pass); !isErr {
		t.Fatal("a correction of no tests was taken")
	}

	prep, err := f.st.CreateCheck(ctx, store.Check{ProjectID: f.project.ID, BuildID: b.ID, Seq: 1,
		Subject: store.AcceptanceSubject(subject), Round: 1, RunID: "run-prep"})
	if err != nil {
		t.Fatal(err)
	}
	old := "#!/bin/sh\nset -eu\ninframan-browser console http://localhost:5197/ | grep -qi uncaught && exit 1\n"
	if msg, isErr, _ := f.checkerCall(t, "run-prep", "report_check", map[string]any{"acceptance_test": old}); isErr {
		t.Fatal(msg)
	}
	if err := f.st.FinishCheck(ctx, prep.ID, store.CheckPassed, 0); err != nil {
		t.Fatal(err)
	}
	bad := map[string]any{"verdict": "pass", "summary": "s", "acceptance_passed": true, "acceptance_fix": "echo hi"}
	if _, isErr, _ := f.checkerCall(t, "run-v1", "report_check", bad); !isErr {
		t.Fatal("a correction that is no script was taken")
	}
	if msg, isErr, _ := f.checkerCall(t, "run-v1", "report_check", pass); isErr {
		t.Fatal(msg)
	}
	got := suites()
	if len(got) != 2 || got[1].Status != store.CheckPassed || got[1].Summary != fixed+"\n" || got[1].Round != 2 {
		t.Fatalf("the tests kept: %+v", got)
	}
	// The same correction again is kept once.
	if _, err := f.st.CreateCheck(ctx, store.Check{ProjectID: f.project.ID, BuildID: b.ID, Seq: 2, Subject: subject, Round: 2, RunID: "run-v2"}); err != nil {
		t.Fatal(err)
	}
	if msg, isErr, _ := f.checkerCall(t, "run-v2", "report_check", pass); isErr {
		t.Fatal(msg)
	}
	if got := suites(); len(got) != 2 {
		t.Fatalf("the same correction kept twice: %+v", got)
	}
	if !strings.Contains(buildtask.CheckFixNoneLine, `"none"`) {
		t.Fatal("a fix of the checker's issues is not told how to say none")
	}
}

// A correction must be the script with its wrong lines changed, and a run
// keeps only its last one: a placeholder for the script is refused, and a
// draft the run sent before is set aside, so neither stands as a version of
// the step's tests.
func TestACorrectionIsTheWholeScriptAndARunKeepsItsLast(t *testing.T) {
	f := newBuilderFixture(t)
	ctx := context.Background()
	b := f.steps(t, "run-b")
	subject := store.CheckSubjectOfStep("spec-id", 2)
	passed := func() []string {
		t.Helper()
		all, err := f.st.ChecksOf(ctx, f.project.ID, store.AcceptanceSubject(subject))
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, c := range all {
			if c.Status == store.CheckPassed {
				out = append(out, c.Summary)
			}
		}
		return out
	}
	prep, err := f.st.CreateCheck(ctx, store.Check{ProjectID: f.project.ID, BuildID: b.ID, Seq: 1,
		Subject: store.AcceptanceSubject(subject), Round: 1, RunID: "run-prep"})
	if err != nil {
		t.Fatal(err)
	}
	var body []string
	for i := 1; i <= 10; i++ {
		body = append(body, fmt.Sprintf("curl -fsS http://localhost:5197/api/c/orders/%d >/dev/null", i))
	}
	old := "#!/bin/sh\nset -eu\n" + strings.Join(body, "\n") + "\n" +
		"curl -fsS http://localhost:5197/api/_schema | jq -e '.filters | map(.name) | .[0] == \"open\"'\n"
	if msg, isErr, _ := f.checkerCall(t, "run-prep", "report_check", map[string]any{"acceptance_test": old}); isErr {
		t.Fatal(msg)
	}
	if err := f.st.FinishCheck(ctx, prep.ID, store.CheckPassed, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.CreateCheck(ctx, store.Check{ProjectID: f.project.ID, BuildID: b.ID, Seq: 1, Subject: subject, Round: 1, RunID: "run-v1"}); err != nil {
		t.Fatal(err)
	}
	report := func(fix string) (string, bool) {
		msg, isErr, _ := f.checkerCall(t, "run-v1", "report_check", map[string]any{"verdict": "pass",
			"summary": "The script's jq could not read plain names; corrected.", "acceptance_passed": true, "acceptance_fix": fix})
		return msg, isErr
	}

	placeholder := "#!/bin/sh\n# The same script as before, with the jq line reading strings or objects.\nset -eu\n"
	if msg, isErr := report(placeholder); !isErr || !strings.Contains(msg, "keeps 1 of the 12 lines") {
		t.Fatalf("a placeholder for the script was taken: %s", msg)
	}
	if got := passed(); len(got) != 1 || got[0] != old {
		t.Fatalf("a refused correction was kept: %q", got)
	}

	draft := strings.Replace(old, "map(.name)", "map(.name // .)", 1)
	if msg, isErr := report(draft); isErr {
		t.Fatal(msg)
	}
	final := strings.Replace(old, "map(.name)", "map(if type == \"object\" then .name else . end)", 1)
	if msg, isErr := report(final); isErr {
		t.Fatal(msg)
	}
	if got := passed(); len(got) != 2 || got[0] != old || got[1] != final+"\n" {
		t.Fatalf("the run's draft stands beside its last correction: %q", got)
	}

	// A later check's correction leaves the earlier check's in place.
	if _, err := f.st.CreateCheck(ctx, store.Check{ProjectID: f.project.ID, BuildID: b.ID, Seq: 2, Subject: subject, Round: 2, RunID: "run-v2"}); err != nil {
		t.Fatal(err)
	}
	later := strings.Replace(final, "set -eu", "set -eu\ncd \"$(dirname \"$0\")/../..\"", 1)
	if msg, isErr, _ := f.checkerCall(t, "run-v2", "report_check", map[string]any{"verdict": "pass",
		"summary": "Ran from anywhere.", "acceptance_passed": true, "acceptance_fix": later}); isErr {
		t.Fatal(msg)
	}
	if got := passed(); len(got) != 3 || got[1] != final+"\n" || got[2] != later+"\n" {
		t.Fatalf("a later check's correction set aside an earlier check's: %q", got)
	}
}

func TestCorrectsScript(t *testing.T) {
	script := "#!/bin/sh\nset -eu\na\nb\nc\nd\n"
	for _, c := range []struct {
		fix  string
		ok   bool
		name string
	}{
		{"#!/bin/sh\nset -eu\na\nb\nc\nD\n", true, "one line changed"},
		{"#!/bin/sh\nset -eu\na\nb\nY\nZ\n", true, "more than half kept"},
		{"#!/bin/sh\nset -eu\na\nX\nY\nZ\n", false, "less than half kept"},
		{"#!/bin/sh\nset -eu\nW\nX\nY\nZ\n", false, "a rewrite"},
		{"#!/bin/sh\n# the same script, fixed\n", false, "a placeholder"},
		{"#!/bin/sh\n\n  set -eu\n  a\n  b\n  c\n", true, "indentation and blank lines"},
	} {
		if got := correctsScript(script, c.fix) == ""; got != c.ok {
			t.Errorf("%s: taken %v, want %v", c.name, got, c.ok)
		}
	}
}

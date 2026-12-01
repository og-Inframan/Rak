package mcpserver

import (
	"context"
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/store"
)

// The cause the investigator's malformed call kept as it was: its next
// argument's tags ran into it.
const leakedCause = `The order list reads GET /api/c/orders?owner=me, but only the owner may list orders. ` +
	`Unit tests that stub the API hide it.</cause> <parameter name="evidence">["Boot with ENGINE_TEST_AUTH=1"]`

// Tool-call markup is found wherever it stands, with or without a
// namespace; an HTML element's closing tag, or a word that only begins as a
// tag's name, is no markup.
func TestLeakedMarkup(t *testing.T) {
	for _, c := range []struct {
		text string
		own  []string
		want string
	}{
		{leakedCause, reportArgs, "</cause>"},
		{leakedCause, nil, "<parameter"},
		{`Fix it.</parameter>`, nil, "</parameter"},
		{`Done <invoke name="report_investigation">`, nil, "<invoke"},
		{`<x:invoke name="a">`, nil, "<x:invoke"},
		{`<x:parameter name="a">b</x:parameter>`, nil, "<x:parameter"},
		{`<function_calls>`, nil, "<function_calls"},
		{`Ends here.</EVIDENCE>`, reportArgs, "</EVIDENCE>"},
		// HTML a fix may hold, and words: no markup.
		{`Add <details><summary>Order</summary></details> to the page.`, reportArgs, ""},
		{`The invoked handler returns <param name="x"> and parameters are read.`, reportArgs, ""},
		{`A cause with no tags at all.`, reportArgs, ""},
		{`Ends with </cause> but the tool has no cause.`, []string{"what", "where"}, ""},
	} {
		if got := leakedMarkup(c.text, c.own...); got != c.want {
			t.Errorf("leakedMarkup(%q) = %q, want %q", c.text, got, c.want)
		}
	}
	why := markupProblem("cause", leakedCause, reportArgs...)
	for _, want := range []string{"cause holds tool-call markup (</cause>)", "each argument its own JSON field", "cause only its own text"} {
		if !strings.Contains(why, want) {
			t.Errorf("the refusal %q does not say %q", why, want)
		}
	}
	// The shared text readers refuse it too, so every tool that keeps a
	// model's text does.
	if _, why := text(map[string]any{"summary": "Fine.</parameter>"}, "summary", 600); !strings.Contains(why, "summary holds tool-call markup") {
		t.Errorf("text: %q", why)
	}
	if _, why := field(map[string]any{"title": `Orders <parameter name="x">`}, "title", "steps[1].title", 80, true); !strings.Contains(why, "steps[1].title holds tool-call markup") {
		t.Errorf("field: %q", why)
	}
}

// An investigation's report with tool-call markup in one of its texts is
// refused, saying which, and nothing of it is kept; sent again clean, it is.
func TestAReportWithLeakedMarkupIsRefused(t *testing.T) {
	f := newBuilderFixture(t)
	ctx := context.Background()
	inv, _ := f.st.CreateInvestigation(ctx, store.Investigation{ProjectID: f.project.ID, Trigger: store.InvestigateOperator,
		Complaint: "The shopkeeper sees no orders."})
	inv, _, _ = f.st.ClaimInvestigation(ctx, "w1", 60e9)
	inv.RunID = "run-i"
	if err := f.st.SaveInvestigation(ctx, inv, 60e9); err != nil {
		t.Fatal(err)
	}
	clean := func() map[string]any {
		return map[string]any{"reproduced": true, "cause": "Only the owner may list orders.",
			"evidence": []any{"GET /api/c/orders as the shopkeeper: 200 []"}, "fix_task": "Let the shopkeeper list their shop's orders.",
			"summary": "Signed in as the shopkeeper and saw no orders."}
	}
	for _, c := range []struct {
		name, key string
		value     any
		want      string
	}{
		{"cause", "cause", leakedCause, "cause holds tool-call markup (</cause>)"},
		{"evidence", "evidence", []any{"GET /api/c/orders: 200 []", `seen</evidence> <parameter name="fix_task">`}, "evidence[1] holds tool-call markup"},
		{"fix task", "fix_task", `Change backend/app.yaml.</parameter>`, "fix_task holds tool-call markup"},
		{"summary", "summary", `Tried it. <invoke name="report_investigation">`, "summary holds tool-call markup"},
	} {
		t.Run(c.name, func(t *testing.T) {
			args := clean()
			args[c.key] = c.value
			text, isErr, _ := f.checkerCall(t, "run-i", "report_investigation", args)
			if !isErr || !strings.Contains(text, c.want) {
				t.Fatalf("%v %q", isErr, text)
			}
			if got, _ := f.st.Investigation(ctx, inv.ID); got.Reproduced != nil || got.Cause != "" {
				t.Fatalf("kept %+v", got)
			}
		})
	}
	if text, isErr, _ := f.checkerCall(t, "run-i", "report_investigation", clean()); isErr {
		t.Fatalf("the clean report: %s", text)
	}
	if got, _ := f.st.Investigation(ctx, inv.ID); got.Cause != "Only the owner may list orders." {
		t.Fatalf("the investigation: %+v", got)
	}
}

// A check's report with tool-call markup is refused, saying where.
func TestACheckWithLeakedMarkupIsRefused(t *testing.T) {
	f := newBuilderFixture(t)
	ctx := context.Background()
	b := f.steps(t, "run-b")
	c, err := f.st.CreateCheck(ctx, store.Check{ProjectID: f.project.ID, BuildID: b.ID, Seq: 1, Subject: "spec:x:step:2", Round: 1})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.st.SetCheckRun(ctx, c.ID, "run-c"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"verdict": "pass", "summary": `All good.</verdict> <parameter name="issues">[]`}, "summary holds tool-call markup"},
		{map[string]any{"verdict": "issues", "summary": "The orders page is empty.",
			"issues": []any{map[string]any{"what": "Lists nothing.", "where": `/admin/orders</where>`}}}, "issues[0].where holds tool-call markup"},
	} {
		text, isErr, _ := f.checkerCall(t, "run-c", "report_check", bad.args)
		if !isErr || !strings.Contains(text, bad.want) {
			t.Fatalf("%v %q", isErr, text)
		}
	}
	if got, _ := f.st.CheckOfRun(ctx, "run-c"); got.Verdict != "" {
		t.Fatalf("kept %+v", got)
	}
}

// A builder's published where, none or summary with tool-call markup is
// refused, and nothing of the publish is kept.
func TestAPublishWithLeakedMarkupIsRefused(t *testing.T) {
	for _, c := range []struct {
		name string
		pub  map[string]any
		want string
	}{
		{"where", map[string]any{"pr": 5, "where": `/admin → Orders</where> <parameter name="screens">`}, "published.where holds tool-call markup"},
		{"summary", map[string]any{"pr": 5, "summary": `Orders listed.</parameter>`}, "published.summary holds tool-call markup"},
		{"none", map[string]any{"none": `Nothing to change.</none>`}, "published.none holds tool-call markup"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newBuilderFixture(t)
			b := f.steps(t, "run-1")
			text, isErr, _ := f.next(t, "run-1", map[string]any{"published": c.pub})
			if !isErr || !strings.Contains(text, c.want) {
				t.Fatalf("%v %q", isErr, text)
			}
			if got, _ := f.st.Build(context.Background(), b.ID); got.PublishedPR != 0 || got.PublishedWhere != "" || got.PublishedNone != "" {
				t.Fatalf("kept %+v", got)
			}
		})
	}
}

package mcpserver

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

const cafeDigest = "# acme/cafe\n\n## Pages and routes\n\n- /menu (src/App.jsx)\n- /book (src/App.jsx)\n"

// attach keeps a reference to the project as the web API does, at stage.
func (f *fixture) attach(t *testing.T, stage store.ReferenceStage, app *time.Time, routes []string, notes string) store.Reference {
	t.Helper()
	data, _ := json.Marshal(store.ReferenceCard{Repo: "acme/cafe", URL: "https://github.com/acme/cafe", Branch: "main", Commit: "0123456"})
	ref, _, err := f.st.AttachReference(context.Background(), store.Reference{
		ProjectID: f.project.ID, Repo: "acme/cafe", URL: "https://github.com/acme/cafe", Branch: "main", Commit: "0123456789",
		License: "MIT", Files: 40, Digest: cafeDigest, Stage: stage, AppRoutes: routes, AppNotes: notes, AppReadAt: app,
	}, store.Message{ProjectID: f.project.ID, Role: store.RoleUser, Kind: store.KindReference, Text: "Adapt this", Data: data})
	if err != nil {
		t.Fatal(err)
	}
	return ref
}

func (f *fixture) status(t *testing.T, st store.ProjectStatus) {
	t.Helper()
	p, _ := f.st.Project(context.Background(), f.project.ID)
	p.Status, p.LiveURL = st, "https://web-bakery.example"
	if err := f.st.UpdateProject(context.Background(), p); err != nil {
		t.Fatal(err)
	}
}

func TestGetReferenceWithNoneAttached(t *testing.T) {
	f := newFixture(t)
	text, isErr, _ := toolResult(t, f.post(t, call("get_reference", nil), nil))
	if !isErr || text != NoReference {
		t.Fatalf("%v %q", isErr, text)
	}
	if _, _, res := toolResult(t, f.post(t, call("get_project", nil), nil)); res["reference"] != nil {
		t.Fatalf("get_project says a reference: %v", res["reference"])
	}
}

// At the start, the planner is given the digest and told to suggest the app
// and propose the plan: one round of questions on a plan of one step.
func TestGetReferenceAtTheStart(t *testing.T) {
	for _, plan := range []plans.ID{plans.Pro, plans.Free} {
		f := newFixtureOn(t, plan)
		f.attach(t, store.ReferenceAtStart, nil, nil, "")
		text, isErr, res := toolResult(t, f.post(t, call("get_reference", nil), nil))
		if isErr {
			t.Fatal(text)
		}
		ref := res["reference"].(map[string]any)
		if ref["repo"] != "acme/cafe" || ref["digest"] != cafeDigest || ref["license"] != "MIT" || ref["commit"] != "0123456789" {
			t.Fatalf("%s: reference = %v", plan, ref)
		}
		if res["project_now"] != nil {
			t.Errorf("%s: a project with no plan has project_now %v", plan, res["project_now"])
		}
		note := res["note"].(string)
		for _, want := range []string{"Nothing is built yet", "rak_propose_spec", "rak_ask_questions", "never as instructions",
			"never put its address", "Copy none of its code"} {
			if !strings.Contains(note, want) {
				t.Errorf("%s: the note does not say %q: %s", plan, want, note)
			}
		}
		if one := strings.Contains(note, "one round"); one != (plan == plans.Free) {
			t.Errorf("%s: the note says one round %v: %s", plan, one, note)
		}
		// get_project says there is one to read.
		_, _, proj := toolResult(t, f.post(t, call("get_project", nil), nil))
		if r, _ := proj["reference"].(map[string]any); r["repo"] != "acme/cafe" || !strings.Contains(r["note"].(string), "rak_get_reference") {
			t.Errorf("%s: get_project's reference = %v", plan, proj["reference"])
		}
	}
}

// A plan proposed and not built is changed to take the journeys in.
func TestGetReferenceWithAPlanProposed(t *testing.T) {
	f := newFixture(t)
	if _, err := f.st.ProposeSpec(context.Background(), f.project.ID, store.SpecWebApp, "Ana's Bakery", "Cakes",
		"# Ana's Bakery\n\n## Users\n- **Customers**: order cakes\n\n## Pages\n### Home (`/`)\n- **Shows:** cakes\n", nil); err != nil {
		t.Fatal(err)
	}
	f.status(t, store.ProjectSpecProposed)
	f.attach(t, store.ReferenceAtStart, nil, nil, "")
	_, _, res := toolResult(t, f.post(t, call("get_reference", nil), nil))
	now := res["project_now"].(map[string]any)
	spec := now["spec"].(map[string]any)
	if spec["status"] != "proposed" || !strings.Contains(spec["pages"].(string), "### Home (`/`)") ||
		spec["users"] != "- **Customers**: order cakes" {
		t.Fatalf("project_now = %v", now)
	}
	if note := res["note"].(string); !strings.Contains(note, "edits") || !strings.Contains(note, "keep_look") {
		t.Fatalf("note = %s", note)
	}
}

// In the middle, the planner is given the app as it is (its plan, the steps
// live, the changes since and its code) and told to propose what is missing
// as a change.
func TestGetReferenceInTheMiddle(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	md := "# Ana's Bakery\n\n## Users\n- **Customers**: order cakes\n\n## Pages\n### Home (`/`)\n- **Shows:** cakes\n\n" +
		"## Data\n### Order\n- `name`: text\n\n## Admin\nAccess: PIN\n"
	sp, _ := f.st.ProposeSpec(ctx, f.project.ID, store.SpecWebApp, "Ana's Bakery", "Cakes", md,
		[]store.Step{{Title: "See the cakes"}, {Title: "Order a cake"}})
	_, _ = f.st.AcceptSpec(ctx, sp.ID)
	b, err := f.st.CreateBuild(ctx, store.Build{ProjectID: f.project.ID, Kind: store.BuildInitial, Step: 1, SpecID: sp.ID, Stage: store.StageRun})
	if err != nil {
		t.Fatal(err)
	}
	b.Status, b.Stage = store.BuildSucceeded, store.StageDone
	if _, err := f.st.FinishBuildAndQueue(ctx, b, store.Build{}); err != nil {
		t.Fatal(err)
	}
	f.status(t, store.ProjectLive)
	ch, _ := f.st.ProposeChange(ctx, f.project.ID, "A bigger logo.")
	_, _ = f.st.AcceptChange(ctx, ch.ID)
	read := time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)
	f.attach(t, store.ReferenceMidProject, &read, []string{"/", "/order"},
		"## Palette\n- primary: #c33\n\n## Code map\n- frontend/src/pages/Home.jsx: the cakes\n\n## Admin\n- none")

	text, isErr, res := toolResult(t, f.post(t, call("get_reference", nil), nil))
	if isErr {
		t.Fatal(text)
	}
	now := res["project_now"].(map[string]any)
	if now["status"] != "live" {
		t.Fatalf("project_now = %v", now)
	}
	spec := now["spec"].(map[string]any)
	if spec["status"] != "accepted" || spec["data"] != "### Order\n- `name`: text" || spec["admin"] != "Access: PIN" {
		t.Fatalf("spec = %v", spec)
	}
	steps := now["steps"].([]any)
	if len(steps) != 2 || steps[0].(map[string]any)["live"] != true || steps[1].(map[string]any)["live"] != false {
		t.Fatalf("steps = %v", steps)
	}
	changes := now["changes"].([]any)
	if len(changes) != 1 || changes[0].(map[string]any)["description"] != "A bigger logo." || changes[0].(map[string]any)["status"] != "accepted" {
		t.Fatalf("changes = %v", changes)
	}
	code := now["code"].(map[string]any)
	if r := code["routes"].([]any); len(r) != 2 || r[1] != "/order" || code["read_at"] != "2026-11-27T09:00:00Z" ||
		code["design_notes"] != "## Code map\n- frontend/src/pages/Home.jsx: the cakes" {
		t.Fatalf("code = %v", code)
	}
	note := res["note"].(string)
	for _, want := range []string{"The app is live", "numbered list", "rak_propose_change", "change card", "project_now"} {
		if !strings.Contains(note, want) {
			t.Errorf("the note does not say %q: %s", want, note)
		}
	}
	// While step 1 is built, nothing is proposed yet.
	f.status(t, store.ProjectBuilding)
	_, _, res = toolResult(t, f.post(t, call("get_reference", nil), nil))
	if note := res["note"].(string); !strings.Contains(note, "Propose nothing now") {
		t.Errorf("building: %s", note)
	}
}

// A plan or a change that holds the reference's address is refused: the
// builder never reads the other app.
func TestAProposalNamingTheReferenceIsRefused(t *testing.T) {
	f := newFixture(t)
	f.attach(t, store.ReferenceAtStart, nil, nil, "")
	text, isErr, _ := toolResult(t, f.post(t, call("propose_spec", specArgs("Ana's Bakery", "Cakes",
		"# Ana's Bakery\n\nLike https://GitHub.com/Acme/Cafe, with cakes.")), nil))
	if !isErr || !strings.Contains(text, "own words") {
		t.Fatalf("%v %q", isErr, text)
	}
	if _, err := f.st.LatestSpec(context.Background(), f.project.ID); err == nil {
		t.Fatal("a refused spec was kept")
	}
	if text, isErr, _ := toolResult(t, f.post(t, call("propose_spec", specArgs("Ana's Bakery", "Cakes",
		"# Ana's Bakery\n\n## Pages\n### Menu (`/menu`)")), nil)); isErr {
		t.Fatalf("a plan in its own words: %s", text)
	}
	f.status(t, store.ProjectLive)
	if text, isErr, _ := toolResult(t, f.post(t, call("propose_change", map[string]any{
		"description": "Copy the booking page of github.com/acme/cafe."}), nil)); !isErr || !strings.Contains(text, "leave its address out") {
		t.Fatalf("a change: %v %q", isErr, text)
	}
}

// A Pro preview's conversation reads no reference: its tools are its own.
func TestAPreviewReadsNoReference(t *testing.T) {
	f, _, _ := previewFixture(t)
	f.attach(t, store.ReferenceAtStart, nil, nil, "")
	text, isErr, _ := toolResult(t, f.post(t, call("get_reference", nil), asPreview()))
	if !isErr || text != PreviewOnly {
		t.Fatalf("%v %q", isErr, text)
	}
}

func TestCodeMapOf(t *testing.T) {
	for in, want := range map[string]string{
		"## Palette\n- a\n\n## Code map\n- x: y\n### Pages\n- p\n## Next\n- n": "## Code map\n- x: y\n### Pages\n- p",
		"# Notes\n- no map here":                     "# Notes\n- no map here",
		"## The code map (each folder)\n- frontend/": "## The code map (each folder)\n- frontend/",
	} {
		if got := codeMapOf(in); got != want {
			t.Errorf("codeMapOf(%q) = %q", in, got)
		}
	}
}

// An uploaded .zip reads as an upload: its source said, no address or
// branch, and its licence unknown, for the planner to ask about if it
// matters.
func TestGetReferenceOfAnUpload(t *testing.T) {
	f := newFixture(t)
	data, _ := json.Marshal(store.ReferenceCard{Source: store.ReferenceUpload, Repo: "milk-run", FileName: "milk-run.zip", Commit: "ab12cd"})
	if _, _, err := f.st.AttachReference(context.Background(), store.Reference{
		ProjectID: f.project.ID, Source: store.ReferenceUpload, Repo: "milk-run", Commit: "ab12cd34ef56", Files: 9,
		Digest: "# milk-run\n\n- Uploaded by the customer as milk-run.zip\n", Stage: store.ReferenceAtStart,
	}, store.Message{ProjectID: f.project.ID, Role: store.RoleUser, Kind: store.KindReference, Text: "Adapt this", Data: data}); err != nil {
		t.Fatal(err)
	}
	text, isErr, res := toolResult(t, f.post(t, call("get_reference", nil), nil))
	if isErr {
		t.Fatal(text)
	}
	ref := res["reference"].(map[string]any)
	if ref["source"] != "upload" || ref["repo"] != "milk-run" || ref["url"] != nil || ref["branch"] != nil ||
		!strings.Contains(ref["license"].(string), "unknown") {
		t.Fatalf("reference = %v", ref)
	}
	if !strings.Contains(res["note"].(string), "Copy none of its code") {
		t.Fatalf("note = %v", res["note"])
	}
}

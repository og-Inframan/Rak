package mcpserver

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/buildtask"
	"github.com/og-inframan/rak/api/internal/store"
	"github.com/og-inframan/rak/api/internal/template"
)

// The app's walkthrough (store/walkthrough.go) at RAK's MCP server: a
// builder says where its task's change is found as it publishes it, a
// walkthrough build's run is told to shoot every screen, and the planner
// reads the walkthrough's words in get_project.

// What a builder says of where its change is found is kept with the task it
// published, as its pull request is.
func TestNextTaskKeepsWhereTheChangeIs(t *testing.T) {
	f := newBuilderFixture(t)
	b := f.steps(t, "run-1")
	f.runPRs(t, "run-1", 5)
	_, isErr, _ := f.next(t, "run-1", map[string]any{"published": map[string]any{"pr": 5, "summary": "Partners approved",
		"where": "/admin → Partner accounts → Pending", "screens": []any{"admin-home", "partners", "pending"}}})
	if isErr {
		t.Fatal("refused")
	}
	got, _ := f.st.Build(context.Background(), b.ID)
	if got.PublishedPR != 5 || got.PublishedSeq != b.TaskSeq || got.PublishedWhere != "/admin → Partner accounts → Pending" ||
		!slices.Equal(got.PublishedScreens, []string{"admin-home", "partners", "pending"}) {
		t.Fatalf("kept %+v", got)
	}
}

// What is not where a change is found is refused, and nothing is kept.
func TestNextTaskRefusesAWhereItCannotRead(t *testing.T) {
	for _, c := range []struct {
		name string
		pub  map[string]any
		want string
	}{
		{"a long where", map[string]any{"pr": 5, "where": strings.Repeat("a", 301)}, "published.where is a line of 300 characters at most"},
		{"a where that is no text", map[string]any{"pr": 5, "where": 3}, "published.where is a line of text"},
		{"screens that are no list", map[string]any{"pr": 5, "screens": "home"}, "published.screens is a list"},
		{"a screen that is no id", map[string]any{"pr": 5, "screens": []any{"Admin Home"}}, "is not a screen's id"},
		{"seven screens", map[string]any{"pr": 5, "screens": []any{"a", "b", "c", "d", "e", "f", "g"}}, "6 at most"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newBuilderFixture(t)
			b := f.steps(t, "run-1")
			text, isErr, _ := f.next(t, "run-1", map[string]any{"published": c.pub})
			if !isErr || !strings.Contains(text, c.want) {
				t.Fatalf("%v %q", isErr, text)
			}
			if got, _ := f.st.Build(context.Background(), b.ID); got.PublishedPR != 0 || got.PublishedWhere != "" {
				t.Fatalf("kept %+v", got)
			}
		})
	}
}

// A walkthrough build's run is answered its task: every screen of every app,
// one pull request of .rak/walkthrough alone.
func TestAWalkthroughRunIsToldToShootEveryScreen(t *testing.T) {
	f := newBuilderFixture(t)
	ctx := context.Background()
	b, err := f.st.CreateBuild(ctx, store.Build{ProjectID: f.project.ID, Kind: store.BuildWalkthrough, Stage: store.StageRun, RunID: "run-w"})
	if err != nil {
		t.Fatal(err)
	}
	f.runPRs(t, "run-w", 9)
	_, isErr, got := toolResult(t, f.post(t, call("next_task", map[string]any{}), map[string]string{
		AgentHeader: f.agent(template.StepsAgent(f.project.Slug)), RunHeader: "run-w", ConversationHeader: ""}))
	if isErr {
		t.Fatal("refused")
	}
	todo, _ := got["what_to_do"].(string)
	if got["task"] != string(buildtask.KindWalkthrough) || got["task_id"] != buildtask.TaskID(b) ||
		!strings.Contains(todo, "every screen of every app of this project") || !strings.Contains(todo, ".rak/walkthrough.md") ||
		!strings.Contains(todo, `titled "Walkthrough: every screen"`) || !strings.Contains(todo, "-highlight") {
		t.Fatalf("the answer is %+v", got)
	}
	// Its pull request published, the run is done.
	_, isErr, got = toolResult(t, f.post(t, call("next_task", map[string]any{"published": map[string]any{"task_id": buildtask.TaskID(b), "pr": 9}}),
		map[string]string{AgentHeader: f.agent(template.StepsAgent(f.project.Slug)), RunHeader: "run-w", ConversationHeader: ""}))
	if isErr || got["task"] != string(buildtask.KindDone) {
		t.Fatalf("after its pull request: %+v", got)
	}
}

// The planner reads the app's walkthrough in get_project: its sections and
// its screens' words, never a picture.
func TestGetProjectGivesTheWalkthroughsWords(t *testing.T) {
	f := newBuilderFixture(t)
	ctx := context.Background()
	read := func() map[string]any {
		_, isErr, got := toolResult(t, f.post(t, call("get_project", nil), map[string]string{AgentHeader: "rak/planner", ConversationHeader: "conv-1"}))
		if isErr {
			t.Fatal("refused")
		}
		return got
	}
	if got := read(); got["walkthrough"] != nil {
		t.Fatalf("a walkthrough before there is one: %v", got["walkthrough"])
	}
	m, err := store.ParseWalkthrough([]byte(`{"sections": ["Admin"], "screens": [{"id": "partners", "section": "admin",
"title": "Partner accounts", "say": "Every partner.", "how": ["Open /admin", "Tap Partner accounts"],
"shot": ".rak/walkthrough/partners.png", "url_path": "/admin/c/partner_accounts", "role": "owner"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.st.SaveWalkthrough(ctx, store.WalkthroughSave{ProjectID: f.project.ID, CommitSHA: "abc", Manifest: m,
		Shots: map[string]store.WalkthroughShot{"partners": {BlobSHA: strings.Repeat("a", 40),
			Image: &store.WalkthroughImage{ContentType: "image/png", Width: 1, Height: 1, Data: []byte("p"), Thumb: []byte("t"), ThumbType: "image/png"}}}}); err != nil {
		t.Fatal(err)
	}
	got := read()
	raw, _ := json.Marshal(got["walkthrough"])
	var wt walkthroughView
	if err := json.Unmarshal(raw, &wt); err != nil {
		t.Fatal(err)
	}
	if wt.Version != 1 || len(wt.Sections) != 1 || wt.Sections[0].Title != "Admin" || len(wt.Screens) != 1 ||
		wt.Screens[0].URLPath != "/admin/c/partner_accounts" || !slices.Equal(wt.Screens[0].How, []string{"Open /admin", "Tap Partner accounts"}) ||
		!strings.Contains(wt.Note, "there is no /admin/<page>") {
		t.Fatalf("the walkthrough is %s", raw)
	}
	if strings.Contains(string(raw), "image") || strings.Contains(string(raw), "shot") {
		t.Fatalf("the planner is given its pictures: %s", raw)
	}
}

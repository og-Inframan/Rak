package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// TestTheMigrationReadsRowsFromBefore applies 0001 alone, keeps rows as the
// first schema kept them, then migrates: every row reads as it did, and the
// new values are taken.
func TestTheMigrationReadsRowsFromBefore(t *testing.T) {
	url := testDatabase(t)
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	first := must(migrationFiles.ReadFile("migrations/0001_init.sql"))
	if _, err := conn.Exec(ctx, string(first)); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `CREATE TABLE rak_schema_migrations (version integer PRIMARY KEY, name text NOT NULL,
		applied_at timestamptz NOT NULL DEFAULT now());
		INSERT INTO rak_schema_migrations (version, name) VALUES (1, '0001_init.sql')`); err != nil {
		t.Fatal(err)
	}
	user, project, spec, change := newID(), newID(), newID(), newID()
	initial, fix, changeBuild, changeFix := newID(), newID(), newID(), newID()
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{"INSERT INTO users (id, email, google_sub) VALUES ($1, 'old@example.com', 'old')", []any{user}},
		{"INSERT INTO projects (id, user_id, name, slug, status, app_id, builder_service_id) VALUES ($1, $2, 'Old', 'old-app', 'live', 'app-old', 'svc-old-builder')", []any{project, user}},
		{"INSERT INTO messages (project_id, user_id, role, text) VALUES ($1, $2, 'user', 'I sell bread'), ($1, $2, 'assistant', 'Noted.')", []any{project, user}},
		{"INSERT INTO specs (id, project_id, version, title, summary, markdown, status) VALUES ($1, $2, 1, 'T', 'S', '# M', 'accepted')", []any{spec, project}},
		{"INSERT INTO changes (id, project_id, seq, description, status) VALUES ($1, $2, 1, 'a red button', 'done')", []any{change, project}},
		{"INSERT INTO builds (id, project_id, kind, spec_id, status, stage) VALUES ($1, $2, 'initial', $3, 'failed', 'release')", []any{initial, project, spec}},
		{"INSERT INTO builds (id, project_id, kind, spec_id, attempt, status, stage) VALUES ($1, $2, 'fix', $3, 2, 'succeeded', 'done')", []any{fix, project, spec}},
		{"INSERT INTO builds (id, project_id, kind, change_id, status, stage) VALUES ($1, $2, 'change', $3, 'failed', 'release')", []any{changeBuild, project, change}},
		{"INSERT INTO builds (id, project_id, kind, change_id, attempt, status, stage) VALUES ($1, $2, 'fix', $3, 2, 'succeeded', 'done')", []any{changeFix, project, change}},
	} {
		if _, err := conn.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatalf("%s: %v", q.sql, err)
		}
	}

	st := must(OpenPostgres(ctx, url))
	defer st.Close()
	// A project from before has one application holding its builder: no
	// builder application of its own.
	if p := must(st.Project(ctx, project)); p.AppID != "app-old" || p.BuilderAppID != "" || p.BuilderServiceID != "svc-old-builder" {
		t.Fatalf("a project from before %+v", p)
	}
	msgs := must(st.Messages(ctx, project, 0))
	if len(msgs) != 2 || msgs[0].Kind != KindText || msgs[0].Data != nil || msgs[0].Text != "I sell bread" || msgs[1].Kind != KindText {
		t.Fatalf("messages from before %+v", msgs)
	}
	sp := must(st.Spec(ctx, spec))
	if sp.Steps == nil || len(sp.Steps) != 0 || sp.StepCount() != 1 || sp.Palette != nil || sp.Design != nil || sp.Status != SpecAccepted {
		t.Fatalf("a spec from before %+v", sp)
	}
	if raw, _ := json.Marshal(sp); !strings.Contains(string(raw), `"steps":[]`) || strings.Contains(string(raw), `"palette"`) {
		t.Fatalf("a spec from before is written %s", raw)
	}
	for id, step := range map[string]int{initial: 1, fix: 1, changeBuild: 0, changeFix: 0} {
		if b := must(st.Build(ctx, id)); b.Step != step || b.NotBefore != nil {
			t.Errorf("build %s (%s): step %d, not before %v", id, b.Kind, b.Step, b.NotBefore)
		}
	}
	// What the first schema refused is taken now.
	b := must(st.CreateBuild(ctx, Build{ProjectID: project, Kind: BuildStep, Step: 2, SpecID: spec, Stage: StageGo}))
	b.Status = BuildCancelled
	if err := st.UpdateBuild(ctx, b); err != nil {
		t.Fatalf("a cancelled build at go: %v", err)
	}
	if _, err := st.AddMessage(ctx, Message{ProjectID: project, Role: RoleAssistant, Kind: KindQuestions,
		Text: "Questions", Data: json.RawMessage(`{"questions":[]}`)}); err != nil {
		t.Fatalf("a card: %v", err)
	}
	// And the database still refuses what is not a value.
	if _, err := st.pool.Exec(ctx, "UPDATE builds SET status = 'paused' WHERE id = $1", b.ID); err == nil {
		t.Fatal("a status that is none was kept")
	}
	if _, err := st.pool.Exec(ctx, "UPDATE messages SET kind = 'poem' WHERE project_id = $1", project); err == nil {
		t.Fatal("a kind that is none was kept")
	}
}

func designData(t *testing.T, name, html string) json.RawMessage {
	t.Helper()
	return must(json.Marshal(DesignCard{Name: name, Idea: "the idea of " + name, Palette: testPalette, HTML: html}))
}

var testPalette = Palette{Name: "Sunrise", Mood: "warm",
	Colors: PaletteColors{Background: "#fff8f0", Surface: "#ffffff", Text: "#2b1d14", Muted: "#7a6a5d", Primary: "#c2410c", Accent: "#0f766e"},
	Fonts:  Fonts{Heading: "Fraunces", Body: "Inter"}}

func TestCards(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "cards@example.com")
	pr := newProject(t, st, u, "cards")
	other := newProject(t, st, u, "other")
	const page = "<!doctype html><html><body>Café</body></html>"

	q := must(st.AddMessage(ctx, Message{ProjectID: pr.ID, Role: RoleAssistant, Kind: KindQuestions, Text: "Questions: who?",
		Data: json.RawMessage(` {"questions":[{"id":"who","text":"Who?","multiple":false,"options":[{"label":"Me"},{"label":"You"}],"other":true}]} `)}))
	if q.Kind != KindQuestions || q.Role != RoleAssistant || !strings.Contains(string(q.Data), `"who"`) {
		t.Fatalf("a questions card %+v", q)
	}
	d := must(st.AddMessage(ctx, Message{ProjectID: pr.ID, Role: RoleAssistant, Kind: KindDesign, Text: "Design: Search first",
		Data: designData(t, "Search first", page)}))
	var card DesignCard
	if err := json.Unmarshal(d.Data, &card); err != nil || card.HTML != "" || !card.HasHTML || card.Name != "Search first" || card.Palette != testPalette {
		t.Fatalf("a design as added %s", d.Data)
	}
	if strings.Contains(string(d.Data), "Café") {
		t.Fatalf("the design's HTML is in what was returned: %s", d.Data)
	}
	text := must(st.AddMessage(ctx, Message{ProjectID: pr.ID, Role: RoleUser, Text: "plain", Data: json.RawMessage("null")}))
	if text.Kind != KindText || text.Data != nil {
		t.Fatalf("a text message %+v", text)
	}

	for _, m := range must(st.Messages(ctx, pr.ID, 0)) {
		if strings.Contains(string(m.Data), "Café") {
			t.Fatalf("Messages gave a design's HTML: %s", m.Data)
		}
	}
	got := must(st.MessageByID(ctx, pr.ID, d.ID))
	card = DesignCard{}
	if err := json.Unmarshal(got.Data, &card); err != nil || got.ID != d.ID || got.Kind != KindDesign || card.HTML != "" || !card.HasHTML {
		t.Fatalf("MessageByID %+v", got)
	}
	if html := must(st.DesignHTML(ctx, pr.ID, d.ID)); html != page {
		t.Fatalf("DesignHTML %q", html)
	}
	if _, err := st.MessageByID(ctx, other.ID, d.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another project's message: %v", err)
	}
	if _, err := st.DesignHTML(ctx, other.ID, d.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another project's design: %v", err)
	}
	if _, err := st.DesignHTML(ctx, pr.ID, q.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("the HTML of a card that is no design: %v", err)
	}
	for _, id := range []int64{0, -1, 1 << 50} {
		if _, err := st.MessageByID(ctx, pr.ID, id); !errors.Is(err, ErrNotFound) {
			t.Errorf("MessageByID(%d): %v", id, err)
		}
	}

	// A card's kind, role and data go together.
	for name, m := range map[string]Message{
		"a card of the customer's": {Role: RoleUser, Kind: KindQuestions, Data: json.RawMessage(`{"questions":[]}`)},
		"a reply of the planner's": {Role: RoleAssistant, Kind: KindAnswers, Data: json.RawMessage(`{"message_id":1,"answers":[]}`)},
		"a card with no data":      {Role: RoleAssistant, Kind: KindPalettes},
		"a card's data a list":     {Role: RoleAssistant, Kind: KindPalettes, Data: json.RawMessage(`[1]`)},
		"a card's data not its":    {Role: RoleAssistant, Kind: KindPalettes, Data: json.RawMessage(`{"palettes":"three"}`)},
		"words with data":          {Role: RoleUser, Kind: KindText, Data: json.RawMessage(`{"a":1}`)},
		"a kind that is none":      {Role: RoleUser, Kind: "poem", Data: json.RawMessage(`{}`)},
	} {
		m.ProjectID, m.Text = pr.ID, "x"
		if _, err := st.AddMessage(ctx, m); err == nil {
			t.Errorf("%s was kept", name)
		}
	}
	for kind, m := range map[MessageKind]Message{
		KindPalettes: {Role: RoleAssistant, Data: must(json.Marshal(PalettesCard{Palettes: []Palette{testPalette}}))},
		KindAnswers:  {Role: RoleUser, Data: must(json.Marshal(AnswersCard{MessageID: q.ID, Answers: []Answer{{QuestionID: "who", Choices: []string{"Me"}}}}))},
		KindChoice:   {Role: RoleUser, Data: must(json.Marshal(ChoiceCard{MessageID: 1, Index: 0, Palette: testPalette}))},
	} {
		m.ProjectID, m.Kind, m.Text = pr.ID, kind, "x"
		if got, err := st.AddMessage(ctx, m); err != nil || got.Kind != kind {
			t.Errorf("a %s card: %+v %v", kind, got, err)
		}
	}
}

func TestSpecStepsAndPalette(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	pr := newProject(t, st, newUser(t, st, "steps@example.com"), "s")
	steps := []Step{{Title: "Browse shops", Description: "The home page lists the shops."}, {Title: "List your shop", Description: "A form."}}
	s1 := must(st.ProposeSpec(ctx, pr.ID, SpecWebApp, "Shops", "s", "# Shops", steps))
	if len(s1.Steps) != 2 || s1.Steps[1] != steps[1] || s1.StepCount() != 2 || s1.Palette != nil {
		t.Fatalf("proposed %+v", s1)
	}
	if got := must(st.LatestSpec(ctx, pr.ID)); len(got.Steps) != 2 || got.Steps[0].Title != "Browse shops" {
		t.Fatalf("read %+v", got)
	}

	chosen := must(st.ChooseSpecPalette(ctx, s1.ID, testPalette))
	if chosen.Palette == nil || *chosen.Palette != testPalette || chosen.Status != SpecProposed {
		t.Fatalf("chosen %+v", chosen)
	}
	other := testPalette
	other.Name = "Night"
	again := must(st.ChooseSpecPalette(ctx, s1.ID, other))
	if again.Palette.Name != "Night" || must(st.LatestSpec(ctx, pr.ID)).Palette.Name != "Night" {
		t.Fatalf("chosen again %+v", again)
	}
	s2 := must(st.ProposeSpec(ctx, pr.ID, SpecWebApp, "Shops 2", "s", "# Shops", steps))
	if s2.Palette != nil {
		t.Fatal("a new spec comes with a palette")
	}
	if _, err := st.ChooseSpecPalette(ctx, s1.ID, testPalette); !errors.Is(err, ErrConflict) {
		t.Fatalf("a palette for a superseded spec: %v", err)
	}
	if _, err := st.ChooseSpecPalette(ctx, newID(), testPalette); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a palette for no spec: %v", err)
	}
	must(st.AcceptSpec(ctx, s2.ID))
	if _, err := st.ChooseSpecPalette(ctx, s2.ID, testPalette); !errors.Is(err, ErrConflict) {
		t.Fatalf("a palette for an accepted spec: %v", err)
	}
}

// designOf keeps a design card of the project and returns it as the web
// API's Build with this design reads it: its HTML left out.
func designOf(t *testing.T, st *Postgres, projectID, name, html string) ChosenDesign {
	t.Helper()
	m := must(st.AddMessage(context.Background(), Message{ProjectID: projectID, Role: RoleAssistant, Kind: KindDesign,
		Text: "Design: " + name, Data: designData(t, name, html)}))
	var card DesignCard
	if err := json.Unmarshal(m.Data, &card); err != nil {
		t.Fatal(err)
	}
	return ChosenDesign{MessageID: m.ID, DesignCard: card}
}

func TestQueueDesignBuildGivesTheBackgroundBuildItsSpec(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	pr := newProject(t, st, newUser(t, st, "bg@example.com"), "bg")
	spec := must(st.ProposeSpec(ctx, pr.ID, SpecWebApp, "Shops", "s", "# Shops", []Step{{Title: "One"}, {Title: "Two"}}))
	must(st.ChooseSpecPalette(ctx, spec.ID, testPalette))
	bg, made := must2(st.PrewarmBuild(ctx, pr.ID))
	if !made || bg.Kind != BuildInitial || bg.Step != 1 || bg.SpecID != "" || bg.Status != BuildQueued || bg.Stage != StageRepo {
		t.Fatalf("the background build %+v %v", bg, made)
	}
	// It runs to go, and is handed back to wait.
	claimed, _, _ := st.ClaimBuild(ctx, "w1", time.Minute)
	later := time.Now().Add(time.Hour)
	claimed.Stage, claimed.Status, claimed.NotBefore = StageGo, BuildQueued, &later
	if err := st.UpdateBuild(WithLeaseHolder(ctx, "w1"), claimed); err != nil {
		t.Fatal(err)
	}

	d := designOf(t, st, pr.ID, "Search first", "<!doctype html><html>page</html>")
	s, b, err := st.QueueDesignBuild(ctx, spec.ID, d)
	if err != nil {
		t.Fatal(err)
	}
	if b.ID != bg.ID || b.SpecID != spec.ID || b.NotBefore != nil || b.Stage != StageGo || b.Step != 1 {
		t.Fatalf("the background build given the spec %+v", b)
	}
	if s.Status != SpecAccepted || s.Design == nil || s.Design.MessageID != d.MessageID || s.Design.Name != "Search first" ||
		s.Design.HTML != "" || !s.Design.HasHTML || s.Palette == nil {
		t.Fatalf("the spec accepted %+v", s)
	}
	if got := must(st.Spec(ctx, spec.ID)); got.Design.HTML != "<!doctype html><html>page</html>" || got.Design.Palette != testPalette {
		t.Fatalf("Spec gives the design's HTML: %+v", got.Design)
	}
	if got := must(st.LatestSpec(ctx, pr.ID)); got.Design.HTML != "" || !got.Design.HasHTML {
		t.Fatalf("LatestSpec leaves it out: %+v", got.Design)
	}
	if got := must(st.Project(ctx, pr.ID)); got.Status != ProjectBuilding {
		t.Fatalf("project %s", got.Status)
	}
	// Claimable at once, its wait let go of.
	if got, ok, _ := st.ClaimBuild(ctx, "w2", time.Minute); !ok || got.ID != bg.ID || got.SpecID != spec.ID {
		t.Fatalf("claimed %+v %v", got, ok)
	}
	// A holder that read it before it had a spec keeps the spec on its update,
	// and cannot cancel it.
	stale := claimed
	stale.Status, stale.Stage, stale.SpecID = BuildRunning, StageGo, ""
	if err := st.UpdateBuild(ctx, stale); err != nil {
		t.Fatal(err)
	}
	if got := must(st.Build(ctx, bg.ID)); got.SpecID != spec.ID {
		t.Fatalf("a stale update took the spec: %+v", got)
	}
	stale.Status = BuildCancelled
	if err := st.UpdateBuild(ctx, stale); !errors.Is(err, ErrGivenASpec) || !errors.Is(err, ErrConflict) {
		t.Fatalf("cancelling a build given a spec: %v", err)
	}
	if _, err := st.FinishBuildAndQueue(ctx, stale, Build{}); !errors.Is(err, ErrGivenASpec) {
		t.Fatalf("finishing as cancelled a build given a spec: %v", err)
	}
	if got := must(st.Build(ctx, bg.ID)); got.Status != BuildRunning {
		t.Fatalf("the build given a spec became %s", got.Status)
	}
}

func must2[T, U any](a T, b U, err error) (T, U) {
	if err != nil {
		panic(err)
	}
	return a, b
}

func TestQueueDesignBuildWithNoBackgroundBuild(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	pr := newProject(t, st, newUser(t, st, "nobg@example.com"), "nobg")
	other := newProject(t, st, newUser(t, st, "nobg2@example.com"), "other")
	old := must(st.ProposeSpec(ctx, pr.ID, SpecWebApp, "Old", "s", "m", nil))
	spec := must(st.ProposeSpec(ctx, pr.ID, SpecWebApp, "Shops", "s", "m", []Step{{Title: "One"}, {Title: "Two"}}))
	must(st.ChooseSpecPalette(ctx, spec.ID, testPalette))
	d := designOf(t, st, pr.ID, "Cards", "<!doctype html><html>cards</html>")

	if _, _, err := st.QueueDesignBuild(ctx, old.ID, d); !errors.Is(err, ErrConflict) {
		t.Fatalf("a superseded spec: %v", err)
	}
	elsewhere := designOf(t, st, other.ID, "Theirs", "<!doctype html><html>theirs</html>")
	if _, _, err := st.QueueDesignBuild(ctx, spec.ID, elsewhere); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another project's design: %v", err)
	}
	// Another build active (a change's, say) is refused, and nothing is written.
	ch := must(st.ProposeChange(ctx, pr.ID, "x"))
	must(st.AcceptChange(ctx, ch.ID))
	running := must(st.CreateBuild(ctx, Build{ProjectID: pr.ID, Kind: BuildChange, ChangeID: ch.ID}))
	if _, _, err := st.QueueDesignBuild(ctx, spec.ID, d); !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "builds_one_active") {
		t.Fatalf("another build active: %v", err)
	}
	if got := must(st.Spec(ctx, spec.ID)); got.Status != SpecProposed || got.Design != nil {
		t.Fatalf("a refused Build wrote the spec %+v", got)
	}
	running.Status = BuildSucceeded
	if err := st.UpdateBuild(ctx, running); err != nil {
		t.Fatal(err)
	}

	s, b, err := st.QueueDesignBuild(ctx, spec.ID, ChosenDesign{MessageID: d.MessageID})
	if err != nil {
		t.Fatal(err)
	}
	if b.Kind != BuildInitial || b.Step != 1 || b.SpecID != spec.ID || b.Status != BuildQueued || b.Stage != StageRepo {
		t.Fatalf("a new initial build %+v", b)
	}
	// A design named by its card alone is the card, read from the store.
	if s.Design.Name != "Cards" || s.Design.Palette != testPalette || must(st.Spec(ctx, spec.ID)).Design.HTML != "<!doctype html><html>cards</html>" {
		t.Fatalf("the design taken from its card %+v", s.Design)
	}
	if _, _, err := st.QueueDesignBuild(ctx, spec.ID, d); !errors.Is(err, ErrConflict) {
		t.Fatalf("Build with this design twice: %v", err)
	}
	if _, _, err := st.QueueDesignBuild(ctx, newID(), d); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no spec: %v", err)
	}
}

func TestPrewarmBuild(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	pr := newProject(t, st, newUser(t, st, "pre@example.com"), "pre")
	b, made := must2(st.PrewarmBuild(ctx, pr.ID))
	if !made || b.SpecID != "" || b.Kind != BuildInitial || b.Step != 1 {
		t.Fatalf("made %+v %v", b, made)
	}
	again, made := must2(st.PrewarmBuild(ctx, pr.ID))
	if made || again.ID != b.ID {
		t.Fatalf("a second prewarm made %+v %v", again, made)
	}
	// It ended (cancelled after a day, say) having made the repository: no
	// other is made.
	b.Status = BuildCancelled
	if err := st.UpdateBuild(ctx, b); err != nil {
		t.Fatal(err)
	}
	p := must(st.Project(ctx, pr.ID))
	p.RepoFullName = "og-inframan/pre"
	if err := st.UpdateProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	if none, made := must2(st.PrewarmBuild(ctx, pr.ID)); made || none.ID != "" {
		t.Fatalf("a project with a repository got %+v %v", none, made)
	}
	if _, _, err := st.PrewarmBuild(ctx, newID()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no project: %v", err)
	}
}

func TestAWaitingBuildIsNotClaimedBeforeItsTime(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	pr := newProject(t, st, newUser(t, st, "wait@example.com"), "wait")
	must(st.CreateBuild(ctx, Build{ProjectID: pr.ID, Kind: BuildInitial}))
	b, _, _ := st.ClaimBuild(ctx, "w1", time.Minute)
	soon := time.Now().Add(300 * time.Millisecond)
	b.Status, b.Stage, b.NotBefore = BuildQueued, StageGo, &soon
	if err := st.UpdateBuild(WithLeaseHolder(ctx, "w1"), b); err != nil {
		t.Fatal(err)
	}
	var owner string
	var until *time.Time
	if err := st.pool.QueryRow(ctx, "SELECT lease_owner, lease_until FROM builds WHERE id = $1", b.ID).Scan(&owner, &until); err != nil {
		t.Fatal(err)
	}
	if owner != "" || until != nil {
		t.Fatalf("a build handed back holds a lease: %q until %v", owner, until)
	}
	got := must(st.Build(ctx, b.ID))
	if got.NotBefore == nil || got.NotBefore.Sub(soon).Abs() > time.Millisecond || got.Status != BuildQueued {
		t.Fatalf("handed back %+v", got)
	}
	if _, ok, _ := st.ClaimBuild(ctx, "w2", time.Minute); ok {
		t.Fatal("a build claimed before its not_before")
	}
	time.Sleep(400 * time.Millisecond)
	again, ok, err := st.ClaimBuild(ctx, "w2", time.Minute)
	if err != nil || !ok || again.ID != b.ID || again.Stage != StageGo || !again.StartedAt.Equal(*b.StartedAt) {
		t.Fatalf("claimed once its time came: %+v %v %v", again, ok, err)
	}
	// A running build whose lease ran out is taken whatever its not_before.
	far := time.Now().Add(time.Hour)
	again.NotBefore = &far
	if err := st.UpdateBuild(ctx, again); err != nil {
		t.Fatal(err)
	}
	if _, err := st.pool.Exec(ctx, "UPDATE builds SET lease_until = clock_timestamp() - interval '1 second' WHERE id = $1", b.ID); err != nil {
		t.Fatal(err)
	}
	if got, ok, _ := st.ClaimBuild(ctx, "w3", time.Minute); !ok || got.ID != b.ID {
		t.Fatal("a running build with a run-out lease waited for its not_before")
	}
	// And a step is written by an update.
	again.Step = 3
	if err := st.UpdateBuild(ctx, again); err != nil {
		t.Fatal(err)
	}
	if got := must(st.Build(ctx, b.ID)); got.Step != 3 {
		t.Fatalf("step %d", got.Step)
	}
	again.Step = -1
	if err := st.UpdateBuild(ctx, again); err == nil {
		t.Fatal("a step below 0")
	}
}

func TestBuildsOfAStep(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	pr := newProject(t, st, newUser(t, st, "kinds@example.com"), "k")
	for name, b := range map[string]Build{
		"an initial build of step 2": {Kind: BuildInitial, Step: 2},
		"a step build of step 1":     {Kind: BuildStep, Step: 1},
		"a change build of a step":   {Kind: BuildChange, Step: 2},
		"a step below 0":             {Kind: BuildFix, Step: -1},
	} {
		b.ProjectID = pr.ID
		if _, err := st.CreateBuild(ctx, b); err == nil || errors.Is(err, ErrConflict) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if b := must(st.CreateBuild(ctx, Build{ProjectID: pr.ID, Kind: BuildInitial})); b.Step != 1 {
		t.Fatalf("an initial build builds step %d", b.Step)
	}
}

func TestNextAcceptedChange(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	pr := newProject(t, st, newUser(t, st, "next@example.com"), "next")
	if _, err := st.NextAcceptedChange(ctx, pr.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("none: %v", err)
	}
	accept := func(d string) ChangeRequest {
		return must(st.AcceptChange(ctx, must(st.ProposeChange(ctx, pr.ID, d)).ID))
	}
	first := accept("first")
	second := accept("second")
	must(st.ProposeChange(ctx, pr.ID, "proposed, not accepted"))
	if got := must(st.NextAcceptedChange(ctx, pr.ID)); got.ID != first.ID {
		t.Fatalf("the oldest is %s, got %s", first.Description, got.Description)
	}
	// A change with its build made is being built: one plan at a time, so
	// the next waits for it, whatever the build's end, until it is done or
	// failed.
	b := must(st.CreateBuild(ctx, Build{ProjectID: pr.ID, Kind: BuildChange, ChangeID: first.ID}))
	if _, err := st.NextAcceptedChange(ctx, pr.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("while the first is built: %v", err)
	}
	b.Status = BuildFailed
	if err := st.UpdateBuild(ctx, b); err != nil {
		t.Fatal(err)
	}
	if _, err := st.NextAcceptedChange(ctx, pr.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after its build failed, the first is still accepted: %v", err)
	}
	if err := st.MarkChangeFailed(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	if got := must(st.NextAcceptedChange(ctx, pr.ID)); got.ID != second.ID || got.NextStep() != 1 || got.StepNow != 0 {
		t.Fatalf("once the first failed, the next is %s", got.Description)
	}
	if err := st.MarkChangeDone(ctx, second.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.NextAcceptedChange(ctx, pr.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a change done: %v", err)
	}
	if _, err := st.NextAcceptedChange(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no project: %v", err)
	}
}

func TestFinishingAStepQueuesWhatComesNext(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	pr := newProject(t, st, newUser(t, st, "after@example.com"), "after")
	spec := must(st.ProposeSpec(ctx, pr.ID, SpecWebApp, "t", "s", "m", []Step{{Title: "One"}, {Title: "Two"}, {Title: "Three"}}))
	must(st.CreateBuild(ctx, Build{ProjectID: pr.ID, Kind: BuildInitial, SpecID: spec.ID}))
	finish := func(worker string, next Build) Build {
		t.Helper()
		b, ok, err := st.ClaimBuild(ctx, worker, time.Minute)
		if err != nil || !ok {
			t.Fatalf("nothing to claim: %v", err)
		}
		b.Status, b.Stage = BuildSucceeded, StageDone
		made, err := st.FinishBuildAndQueue(WithLeaseHolder(ctx, worker), b, next)
		if err != nil {
			t.Fatal(err)
		}
		return made
	}

	// Step 1 done: step 2 queued.
	step2 := finish("w1", Build{Kind: BuildStep, SpecID: spec.ID, Step: 2})
	if step2.Kind != BuildStep || step2.Step != 2 || step2.SpecID != spec.ID || step2.Status != BuildQueued {
		t.Fatalf("step 2 %+v", step2)
	}
	// A change accepted while step 2 runs waits; step 2 done, the caller
	// queues step 3, and the change is made in its place.
	ch := must(st.ProposeChange(ctx, pr.ID, "a bigger logo"))
	c, waits, err := st.QueueChangeBuild(ctx, ch.ID)
	if err != nil || c.Status != ChangeAccepted || waits.ID != step2.ID {
		t.Fatalf("accepted while a step runs: %+v waits for %+v, %v", c, waits, err)
	}
	change := finish("w1", Build{Kind: BuildStep, SpecID: spec.ID, Step: 3})
	if change.Kind != BuildChange || change.ChangeID != ch.ID || change.Step != 0 {
		t.Fatalf("the change before the steps left %+v", change)
	}
	if _, err := st.NextAcceptedChange(ctx, pr.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("the change has its build: %v", err)
	}
	step3 := finish("w1", Build{Kind: BuildStep, SpecID: spec.ID, Step: 3})
	if step3.Kind != BuildStep || step3.Step != 3 {
		t.Fatalf("step 3 %+v", step3)
	}
	// The last step done: nothing to queue, nothing made.
	none := finish("w1", Build{})
	if none.ID != "" {
		t.Fatalf("made %+v after the last step", none)
	}
	if _, err := st.ActiveBuild(ctx, pr.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a build active after the last: %v", err)
	}
	if got := must(st.Build(ctx, step3.ID)); got.Status != BuildSucceeded {
		t.Fatalf("the last step %s", got.Status)
	}
	// A next build that is no fix, change or step.
	bg := must(st.CreateBuild(ctx, Build{ProjectID: pr.ID, Kind: BuildInitial}))
	bg.Status = BuildCancelled
	if _, err := st.FinishBuildAndQueue(ctx, bg, Build{Kind: BuildInitial}); err == nil {
		t.Fatal("an initial build queued after another")
	}
	if made, err := st.FinishBuildAndQueue(ctx, bg, Build{}); err != nil || made.ID != "" {
		t.Fatalf("a background build cancelled: %+v %v", made, err)
	}
	if got := must(st.Build(ctx, bg.ID)); got.Status != BuildCancelled {
		t.Fatalf("cancelled %s", got.Status)
	}
}

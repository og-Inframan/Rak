package orchestrator

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
	"github.com/og-inframan/rak/api/internal/template"
)

// The plan sync (docs/plans/plans-and-credits.md, Plan sync) keeps each
// project's repository in its owner's plan's shape.

// fakeShape is template.ApplyShape as the tests see it: the shape written as
// the file's last line, changed where it was not there.
func fakeShape(t *testing.T) *[]string {
	t.Helper()
	var calls []string
	applyShape = func(file []byte, app string, shape plans.Shape) ([]byte, bool, error) {
		calls = append(calls, app+" "+shape.String())
		line := []byte("# shape: " + shape.String() + "\n")
		if bytes.HasSuffix(file, line) {
			return file, false, nil
		}
		return append(append([]byte{}, file...), line...), true, nil
	}
	t.Cleanup(func() { applyShape = template.ApplyShape })
	return &calls
}

// repoProject is a project of a customer on plan with a repository whose
// inframan.yaml holds yaml, written with shape (its AppliedShape).
func (e *env) repoProject(name string, plan plans.ID, shape, yaml string) store.Project {
	e.t.Helper()
	ctx := context.Background()
	u, err := e.st.UpsertGoogleUser(ctx, strings.ToLower(name)+"@example.com", name, "sub-"+name)
	if err != nil {
		e.t.Fatal(err)
	}
	if plan != plans.Free {
		until := e.clock.Now().AddDate(1, 0, 0)
		if _, _, err := e.st.SetPlan(ctx, u.ID, plan, &until, e.clock.Now()); err != nil {
			e.t.Fatal(err)
		}
	}
	p, err := e.st.CreateProject(ctx, u.ID, name)
	if err != nil {
		e.t.Fatal(err)
	}
	repo, err := e.gh.CreateRepo(ctx, p.Slug, "Made by RAK for "+name)
	if err != nil {
		e.t.Fatal(err)
	}
	if yaml != "" {
		if _, err := e.gh.PutFiles(ctx, repo.FullName, "main", map[string][]byte{"inframan.yaml": []byte(yaml)}, "RAK: the template"); err != nil {
			e.t.Fatal(err)
		}
	}
	p.RepoFullName, p.AppliedShape = repo.FullName, shape
	if err := e.st.UpdateProject(ctx, p); err != nil {
		e.t.Fatal(err)
	}
	return p
}

func (e *env) appliedShape(id string) string {
	e.t.Helper()
	p, err := e.st.Project(context.Background(), id)
	if err != nil {
		e.t.Fatal(err)
	}
	return p.AppliedShape
}

const tinyYAML = "version: v1\n# the builder's comment\napplication: x\n"

func TestThePlanSyncRewritesARepositoryToItsPlansShape(t *testing.T) {
	calls := fakeShape(t)
	e := newBareEnv(t)
	ctx := context.Background()
	free := e.repoProject("Florist", plans.Free, "", tinyYAML) // made before plans
	pro := e.repoProject("Garage", plans.Pro, "lite/always_on", tinyYAML)
	inShape := e.repoProject("Tailor", plans.GoLive, "lite/always_on", tinyYAML)
	commits := e.gh.commits

	n, err := e.engine("w1").SyncShapes(ctx)
	if err != nil || n != 2 {
		t.Fatalf("took %d, %v", n, err)
	}
	if got := e.appliedShape(free.ID); got != "lite/always_on" {
		t.Fatalf("Free's shape %q", got)
	}
	if got := e.appliedShape(pro.ID); got != "haiku/always_on" {
		t.Fatalf("Pro's shape %q", got)
	}
	if e.appliedShape(inShape.ID) != "lite/always_on" {
		t.Fatal("a project in its shape was changed")
	}
	if e.gh.file(free.RepoFullName, "inframan.yaml") != tinyYAML+"# shape: lite/always_on\n" ||
		e.gh.file(pro.RepoFullName, "inframan.yaml") != tinyYAML+"# shape: haiku/always_on\n" {
		t.Fatal("the files were not rewritten")
	}
	if e.gh.commits != commits+2 {
		t.Fatalf("%d commits", e.gh.commits-commits)
	}
	msgs := strings.Join(e.gh.messages[len(e.gh.messages)-2:], " | ")
	if !strings.Contains(msgs, "RAK: the Free plan's agents and hosting") || !strings.Contains(msgs, "RAK: the Pro plan's agents and hosting") {
		t.Fatalf("the commits' messages %q", msgs)
	}
	for _, c := range *calls {
		if strings.HasPrefix(c, inShape.Slug+" ") {
			t.Fatalf("a project in its shape was read: %v", *calls)
		}
	}
	// A second look finds nothing to do.
	if n, err := e.engine("w1").SyncShapes(ctx); err != nil || n != 0 {
		t.Fatalf("again: %d %v", n, err)
	}
}

// Once Knative runs, Free's apps scale to zero.
func TestThePlanSyncScalesFreeToZeroOnceKnativeIsReady(t *testing.T) {
	fakeShape(t)
	e := newBareEnv(t)
	free := e.repoProject("Florist", plans.Free, "lite/always_on", tinyYAML)
	golive := e.repoProject("Garage", plans.GoLive, "lite/always_on", tinyYAML)
	c := e.config("w1")
	c.KnativeReady = true
	if n, err := New(c, e.st, e.pf, e.gh).SyncShapes(context.Background()); err != nil || n != 1 {
		t.Fatalf("took %d, %v", n, err)
	}
	if e.appliedShape(free.ID) != "lite/scale_to_zero" || e.appliedShape(golive.ID) != "lite/always_on" {
		t.Fatalf("shapes %q %q", e.appliedShape(free.ID), e.appliedShape(golive.ID))
	}
}

func TestThePlanSyncLeavesAProjectWithABuildOrNoRepository(t *testing.T) {
	calls := fakeShape(t)
	e := newBareEnv(t)
	ctx := context.Background()
	building := e.repoProject("Florist", plans.Free, "", tinyYAML)
	if _, err := e.st.CreateBuild(ctx, store.Build{ProjectID: building.ID, Kind: store.BuildChange}); err != nil {
		t.Fatal(err)
	}
	// e.project has no repository yet.
	if n, err := e.engine("w1").SyncShapes(ctx); err != nil || n != 0 || len(*calls) != 0 {
		t.Fatalf("took %d, %v, %v", n, err, *calls)
	}
	// Its build done, it is rewritten.
	b, _ := e.st.ActiveBuild(ctx, building.ID)
	b.Status = store.BuildSucceeded
	_ = e.st.UpdateBuild(ctx, b)
	if n, _ := e.engine("w1").SyncShapes(ctx); n != 1 || e.appliedShape(building.ID) != "lite/always_on" {
		t.Fatalf("took %d, shape %q", n, e.appliedShape(building.ID))
	}
}

func TestThePlanSyncTakesFiveALook(t *testing.T) {
	fakeShape(t)
	e := newBareEnv(t)
	ctx := context.Background()
	var ids []string
	for i := 0; i < 7; i++ {
		ids = append(ids, e.repoProject(fmt.Sprintf("Shop%d", i), plans.Free, "", tinyYAML).ID)
	}
	eng := e.engine("w1")
	for look, want := range []int{5, 2, 0} {
		if n, err := eng.SyncShapes(ctx); err != nil || n != want {
			t.Fatalf("look %d took %d, %v", look+1, n, err)
		}
	}
	for _, id := range ids {
		if e.appliedShape(id) != "lite/always_on" {
			t.Fatalf("project %s is %q", id, e.appliedShape(id))
		}
	}
}

// A file in its shape already is not committed again, and the shape is
// recorded; a file that cannot be read is tried again at the next look.
func TestThePlanSyncRecordsAFileInShapeAndTriesAFailureAgain(t *testing.T) {
	fakeShape(t)
	e := newBareEnv(t)
	ctx := context.Background()
	shaped := e.repoProject("Florist", plans.Free, "", tinyYAML+"# shape: lite/always_on\n")
	missing := e.repoProject("Garage", plans.Free, "", "")
	commits := e.gh.commits
	if _, err := e.engine("w1").SyncShapes(ctx); err != nil {
		t.Fatal(err)
	}
	if e.appliedShape(shaped.ID) != "lite/always_on" || e.gh.commits != commits {
		t.Fatalf("shape %q, %d commits", e.appliedShape(shaped.ID), e.gh.commits-commits)
	}
	if e.appliedShape(missing.ID) != "" {
		t.Fatal("a file that could not be read was recorded in shape")
	}
	if _, err := e.gh.PutFiles(ctx, missing.RepoFullName, "main", map[string][]byte{"inframan.yaml": []byte(tinyYAML)}, "x"); err != nil {
		t.Fatal(err)
	}
	if n, _ := e.engine("w1").SyncShapes(ctx); n != 1 || e.appliedShape(missing.ID) != "lite/always_on" {
		t.Fatalf("again: %d, %q", n, e.appliedShape(missing.ID))
	}
}

func TestRunPlanSyncLooksEveryPeriod(t *testing.T) {
	fakeShape(t)
	e := newBareEnv(t)
	p := e.repoProject("Florist", plans.Free, "", tinyYAML)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var slept []time.Duration
	c := e.config("w1")
	c.PlanSyncEvery = 7 * time.Minute
	c.Sleep = func(ctx context.Context, d time.Duration) error {
		slept = append(slept, d)
		if len(slept) == 2 {
			cancel()
		}
		return ctx.Err()
	}
	if err := New(c, e.st, e.pf, e.gh).RunPlanSync(ctx); err != nil {
		t.Fatal(err)
	}
	if len(slept) != 2 || slept[0] != 7*time.Minute || e.appliedShape(p.ID) != "lite/always_on" {
		t.Fatalf("slept %v, shape %q", slept, e.appliedShape(p.ID))
	}
}

// An app with a database of its own is moved to the shared one, once, on
// every plan; while no shared install is set, none is.
func TestThePlanSyncMovesEveryAppToTheSharedDatabase(t *testing.T) {
	e := newBareEnv(t)
	ctx := context.Background()
	own := func(slug string) string {
		return "version: v1\napplication: " + slug + "\nappstore:\n  " + slug + "-db: {app: postgres}\nservices:\n  api:\n    type: web\n    connections:\n      DATABASE_URL: postgres/" + slug + "-db   # its own\n"
	}
	free := e.repoProject("Florist", plans.Free, "", "")
	pro := e.repoProject("Garage", plans.Pro, "", "")
	// A Showcase app that never served: its own database holds nothing.
	showcase := e.repoProject("Studio", plans.Showcase, "", "")
	for _, p := range []store.Project{free, pro, showcase} {
		if _, err := e.gh.PutFiles(ctx, p.RepoFullName, "main", map[string][]byte{"inframan.yaml": []byte(own(p.Slug))}, "RAK: the template"); err != nil {
			t.Fatal(err)
		}
	}
	// The Free and Pro apps have served: their own databases are kept
	// declared.
	for _, p := range []*store.Project{&free, &pro} {
		p.Status, p.LiveURL = store.ProjectLive, "https://web-"+p.Slug+".example"
		if err := e.st.UpdateProject(ctx, *p); err != nil {
			t.Fatal(err)
		}
	}

	done := map[string]bool{}
	e.freeDB = ""
	if n, err := e.engine("w1").MoveToSharedDatabase(ctx, done); err != nil || n != 0 {
		t.Fatalf("with no shared install: %d %v", n, err)
	}

	// Where apps are given databases of their own, none is moved: its own
	// database is where its data is.
	c := e.config("w1")
	c.FreeDBInstall = "rak-free-db"
	c.OwnAppDatabases = true
	commits := e.gh.commits
	if n, err := New(c, e.st, e.pf, e.gh).MoveToSharedDatabase(ctx, map[string]bool{}); err != nil || n != 0 || e.gh.commits != commits {
		t.Fatalf("with apps' own databases: moved %d, %d commits, %v", n, e.gh.commits-commits, err)
	}

	c.OwnAppDatabases = false
	eng := New(c, e.st, e.pf, e.gh)
	if n, err := eng.MoveToSharedDatabase(ctx, done); err != nil || n != 3 {
		t.Fatalf("moved %d, %v", n, err)
	}
	for _, p := range []store.Project{free, pro} {
		want := strings.Replace(own(p.Slug), "postgres/"+p.Slug+"-db   #", "postgres/rak-free-db   #", 1)
		if got := e.gh.file(p.RepoFullName, "inframan.yaml"); got != want {
			t.Fatalf("%s's file:\n%s", p.Name, got)
		}
	}
	wantShowcase := "version: v1\napplication: " + showcase.Slug + "\nservices:\n  api:\n    type: web\n    connections:\n      DATABASE_URL: postgres/rak-free-db   # its own\n"
	if got := e.gh.file(showcase.RepoFullName, "inframan.yaml"); got != wantShowcase {
		t.Fatalf("Showcase's file:\n%s", got)
	}
	if e.gh.commits != commits+3 {
		t.Fatalf("%d commits", e.gh.commits-commits)
	}
	var plain, dropped int
	for _, m := range e.gh.messages[len(e.gh.messages)-3:] {
		switch {
		case m == "RAK: the shared database":
			plain++
		case strings.HasPrefix(m, "RAK: the shared database, and the app's own taken out") && strings.Contains(m, showcase.Slug+"-db"):
			dropped++
		}
	}
	if plain != 2 || dropped != 1 {
		t.Fatalf("the messages: %q", e.gh.messages[len(e.gh.messages)-3:])
	}
	if n, err := eng.MoveToSharedDatabase(ctx, map[string]bool{}); err != nil || n != 0 {
		t.Fatalf("again: %d %v", n, err)
	}
}

// The plan sync migrates a Pro repository from its formerly applied Sonnet
// shape to Haiku for both builders, even when the account's plan did not change.
func TestThePlanSyncPutsExistingProProjectsOnHaiku(t *testing.T) {
	e := newBareEnv(t)
	ctx := context.Background()
	pro := e.repoProject("Bakery", plans.Pro, "full/always_on", "")
	files, err := template.RenderShape(pro.Slug, template.Vars{template.VarKitURL: "https://kit.example",
		template.VarKitKey: "rkp_" + pro.Slug + "_key", template.VarRAKOrigin: "https://rak.example"}, plans.Of(plans.Pro).Shape())
	if err != nil {
		t.Fatal(err)
	}
	sonnet := "          model: anthropic/claude-sonnet-5-5\n"
	haiku := "          model: anthropic/claude-haiku-5-5\n"
	now := string(files["inframan.yaml"])
	if strings.Count(now, haiku) != 2 || strings.Contains(now, sonnet) {
		t.Fatalf("the template's builders are not both Haiku:\n%s", now)
	}
	// An existing Pro project has both builders on Sonnet.
	before := strings.ReplaceAll(now, haiku, sonnet)
	if _, err := e.gh.PutFiles(ctx, pro.RepoFullName, "main", map[string][]byte{"inframan.yaml": []byte(before)}, "RAK: the template"); err != nil {
		t.Fatal(err)
	}

	if n, err := e.engine("w1").SyncShapes(ctx); err != nil || n != 1 {
		t.Fatalf("took %d, %v", n, err)
	}
	if got := e.gh.file(pro.RepoFullName, "inframan.yaml"); got != now {
		t.Fatalf("the file is not the template's in Pro's shape:\n%s", got)
	}
	if got := e.appliedShape(pro.ID); got != "haiku/always_on" {
		t.Fatalf("the shape %q", got)
	}
	if n, err := e.engine("w1").SyncShapes(ctx); err != nil || n != 0 {
		t.Fatalf("again: %d %v", n, err)
	}
}

// An engine app that had a database of its own has the engine's import
// turned off on the shared database (its import copies the old app's tables,
// which only its own database has, and stops the engine from starting
// there): in the commit that moves it, or in one of its own where it moved
// before. A Go app, and an engine app born on the shared database, are left
// as they are.
func TestThePlanSyncTurnsTheEnginesImportOffOnTheSharedDatabase(t *testing.T) {
	e := newBareEnv(t)
	ctx := context.Background()
	file := func(slug, db string, declared bool) string {
		f := "version: v1\napplication: " + slug + "\n"
		if declared {
			f += "appstore:\n  " + slug + "-db: {app: postgres}\n"
		}
		return f + "services:\n  web:\n    type: web\n    port: 8080\n    connections:\n      DATABASE_URL: postgres/" + db + "\n"
	}
	moving := e.repoProject("Dairy", plans.Free, "", "")
	movedBefore := e.repoProject("Dukaan", plans.Free, "", "")
	born := e.repoProject("Bakery", plans.Free, "", "")
	goApp := e.repoProject("Clinic", plans.Free, "", "")
	files := map[string]string{
		moving.ID:      file(moving.Slug, moving.Slug+"-db", true),
		movedBefore.ID: file(movedBefore.Slug, "rak-free-db", true),
		born.ID:        file(born.Slug, "rak-free-db", false),
		goApp.ID:       file(goApp.Slug, goApp.Slug+"-db", true),
	}
	for _, p := range []store.Project{moving, movedBefore, born, goApp} {
		if _, err := e.gh.PutFiles(ctx, p.RepoFullName, "main", map[string][]byte{"inframan.yaml": []byte(files[p.ID])}, "RAK: the template"); err != nil {
			t.Fatal(err)
		}
		p.Status, p.LiveURL = store.ProjectLive, "https://web-"+p.Slug+".example"
		if err := e.st.UpdateProject(ctx, p); err != nil {
			t.Fatal(err)
		}
		if p.ID != goApp.ID {
			if err := e.st.SetProjectBackend(ctx, p.ID, store.BackendEngine); err != nil {
				t.Fatal(err)
			}
		}
	}

	c := e.config("w1")
	c.FreeDBInstall = "rak-free-db"
	eng := New(c, e.st, e.pf, e.gh)
	commits, messages := e.gh.commits, len(e.gh.messages)
	if n, err := eng.MoveToSharedDatabase(ctx, map[string]bool{}); err != nil || n != 3 {
		t.Fatalf("committed %d, %v", n, err)
	}
	noImport := "    env:\n      ENGINE_IMPORT_SQL: none\n"
	if got, want := e.gh.file(moving.RepoFullName, "inframan.yaml"),
		strings.Replace(strings.Replace(files[moving.ID], "postgres/"+moving.Slug+"-db", "postgres/rak-free-db", 1), "    port: 8080\n", "    port: 8080\n"+noImport, 1); got != want {
		t.Fatalf("the engine app moved now:\n%s\nwant:\n%s", got, want)
	}
	if got, want := e.gh.file(movedBefore.RepoFullName, "inframan.yaml"),
		strings.Replace(files[movedBefore.ID], "    port: 8080\n", "    port: 8080\n"+noImport, 1); got != want {
		t.Fatalf("the engine app moved before:\n%s", got)
	}
	if got := e.gh.file(born.RepoFullName, "inframan.yaml"); got != files[born.ID] {
		t.Fatalf("an engine app born on the shared database was changed:\n%s", got)
	}
	if got := e.gh.file(goApp.RepoFullName, "inframan.yaml"); strings.Contains(got, "ENGINE_IMPORT_SQL") ||
		!strings.Contains(got, "postgres/rak-free-db") {
		t.Fatalf("the Go app:\n%s", got)
	}
	if e.gh.commits != commits+3 {
		t.Fatalf("%d commits", e.gh.commits-commits)
	}
	got := map[string]bool{}
	for _, m := range e.gh.messages[messages:] {
		got[strings.SplitN(m, "\n", 2)[0]] = true
		if strings.Contains(m, "import") && !strings.Contains(m, "only the app's own database has") {
			t.Errorf("a message that does not say why: %q", m)
		}
	}
	for _, want := range []string{"RAK: the shared database, without the engine's import", "RAK: no engine import on the shared database", "RAK: the shared database"} {
		if !got[want] {
			t.Errorf("no commit %q among %q", want, e.gh.messages[messages:])
		}
	}
	// Looked at again, nothing more is committed.
	if n, err := eng.MoveToSharedDatabase(ctx, map[string]bool{}); err != nil || n != 0 {
		t.Fatalf("again: %d %v", n, err)
	}
}

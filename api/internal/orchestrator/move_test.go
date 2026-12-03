package orchestrator

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/og-inframan/rak/api/internal/buildtask"
	"github.com/og-inframan/rak/api/internal/githubapp"
	"github.com/og-inframan/rak/api/internal/inframan"
	"github.com/og-inframan/rak/api/internal/store"
	"github.com/og-inframan/rak/api/internal/template"
)

// moveGitHub is the fake GitHub a move reads and writes: the builder's pull
// request holds files of its own at its head (head: a path's content, nil
// for a path it deletes), its merge puts them on main, and main can be put
// back as it was before the merge (Reverter).
type moveGitHub struct {
	*fakeGitHub
	mu sync.Mutex
	// head is what the pull request's head changes of main.
	head map[string][]byte
	// before is main as it was before each merge, by the merge's commit.
	before  map[string]map[string][]byte
	reverts []string
}

func newMoveGitHub(gh *fakeGitHub) *moveGitHub {
	return &moveGitHub{fakeGitHub: gh, head: map[string][]byte{}, before: map[string]map[string][]byte{}}
}

// File overlays the move's files on the fake pull request's head.
func (g *moveGitHub) File(ctx context.Context, repo, ref, path string) ([]byte, error) {
	if strings.HasPrefix(ref, "pull-") && strings.HasSuffix(ref, "-head") {
		g.mu.Lock()
		content, changed := g.head[path]
		g.mu.Unlock()
		if changed {
			if content == nil {
				return nil, &githubapp.Error{Method: "GET", Path: "/repos/" + repo + "/contents/" + path, Status: 404, Message: "Not Found"}
			}
			return append([]byte(nil), content...), nil
		}
		ref = "main"
	}
	return g.fakeGitHub.File(ctx, repo, ref, path)
}

func (g *moveGitHub) MergePullRequest(ctx context.Context, repo string, number int, title string) (string, error) {
	g.fakeGitHub.mu.Lock()
	was := map[string][]byte{}
	for p, c := range g.fakeGitHub.repos[repo].files {
		was[p] = c
	}
	g.fakeGitHub.mu.Unlock()
	sha, err := g.fakeGitHub.MergePullRequest(ctx, repo, number, title)
	if err != nil {
		return "", err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.fakeGitHub.mu.Lock()
	defer g.fakeGitHub.mu.Unlock()
	for p, c := range g.head {
		if c == nil {
			delete(g.fakeGitHub.repos[repo].files, p)
		} else {
			g.fakeGitHub.repos[repo].files[p] = c
		}
	}
	g.before[sha] = was
	return sha, nil
}

func (g *moveGitHub) RevertHead(_ context.Context, repo, branch, sha, message string) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.fakeGitHub.mu.Lock()
	defer g.fakeGitHub.mu.Unlock()
	r := g.fakeGitHub.repos[repo]
	if branch != "main" || r.head != sha {
		return "", &githubapp.Error{Status: 409, Message: "main has moved on"}
	}
	was, ok := g.before[sha]
	if !ok {
		return "", &githubapp.Error{Status: 422, Message: "no merge of that commit"}
	}
	r.files = was
	r.head = g.fakeGitHub.newSHA()
	g.fakeGitHub.messages = append(g.fakeGitHub.messages, message)
	g.reverts = append(g.reverts, sha)
	return r.head, nil
}

// fakeEngine is rak-engine's image and tools: a check that finds what an
// app.yaml says it should ("problem: <why>" lines).
type fakeEngine struct {
	mu     sync.Mutex
	checks int
}

const engineImage = "ghcr.io/og-inframan/rak-engine@sha256:1111"

func (f *fakeEngine) Image(context.Context) (string, error) { return engineImage, nil }

func (f *fakeEngine) Format(context.Context) (string, error) {
	return "# app.yaml\n\nCollections, flows, routes and rules.\n", nil
}

func (f *fakeEngine) Check(_ context.Context, appYAML string) ([]EngineProblem, error) {
	f.mu.Lock()
	f.checks++
	f.mu.Unlock()
	var out []EngineProblem
	for _, line := range strings.Split(appYAML, "\n") {
		if why, ok := strings.CutPrefix(strings.TrimSpace(line), "# problem: "); ok {
			out = append(out, EngineProblem{Path: "routes", Message: why})
		}
	}
	return out, nil
}

func (f *fakeEngine) Dockerfile(image string, withImport bool) ([]byte, error) {
	s := "FROM " + image + "\nCOPY backend/app.yaml /app/app.yaml\n"
	if withImport {
		s += "COPY backend/import.sql /app/import.sql\n"
	}
	return []byte(s), nil
}

// fakeCounter counts a moved app's rows as set.
type fakeCounter struct {
	old, moved map[string]int64
	asked      [][]string
}

func (c *fakeCounter) RowCounts(_ context.Context, _ store.Project, tables, collections []string) (map[string]int64, map[string]int64, error) {
	c.asked = append(c.asked, append(append([]string{}, tables...), collections...))
	return c.old, c.moved, nil
}

// The bakery's Go backend, and what its move writes.
const (
	goMigrations = "package db\n\nvar Migrations = []string{\n" +
		"\t`CREATE TABLE IF NOT EXISTS products (id uuid PRIMARY KEY, name text, price int, created_at timestamptz)`,\n" +
		"\t`CREATE TABLE IF NOT EXISTS orders (id uuid PRIMARY KEY, code text, status text, created_at timestamptz)`,\n}\n"
	movedAppYAML = "app: bakery\ncollections:\n  products:\n    fields: {name: text, price: money}\n  orders:\n    fields: {code: text}\n"
	movedImport  = "INSERT INTO app.products (id, name, price, created_at) SELECT id::text, name, price, created_at FROM public.products ORDER BY created_at, id;\n" +
		"INSERT INTO app.orders (id, code, created_at) SELECT id::text, code, created_at FROM public.orders ORDER BY created_at, id;\n" +
		"DO $$ BEGIN\n" +
		"  IF (SELECT count(*) FROM public.products) <> (SELECT count(*) FROM app.products) THEN RAISE EXCEPTION 'rak-move: products'; END IF;\n" +
		"  IF (SELECT count(*) FROM public.orders) <> (SELECT count(*) FROM app.orders) THEN RAISE EXCEPTION 'rak-move: orders'; END IF;\n" +
		"END $$;\n"
)

// moveRig is a live bakery on a Go backend, its move asked for, and an
// engine to run it with.
type moveRig struct {
	*env
	mg      *moveGitHub
	engine  *fakeEngine
	counter *fakeCounter
	move    store.EngineMigration
	merges  int
	balance int64
}

func newMoveRig(t *testing.T) *moveRig {
	t.Helper()
	e := newEnv(t)
	e.runAll(e.engine("w0"))
	if p, _ := e.reload(); p.Status != store.ProjectLive {
		t.Fatalf("the first build did not go live: %+v", p)
	}
	ctx := context.Background()
	e.gh.mu.Lock()
	files := e.gh.repos["rak-apps/bakery"].files
	files[buildtask.GoMigrations] = []byte(goMigrations)
	files[buildtask.GoModule] = []byte("module bakery\n")
	files["backend/main.go"] = []byte("package main\n")
	files["Dockerfile"] = []byte("FROM golang:1.26 AS build\n")
	// web the app's one server, as RAK declared it where a step first
	// needed the server: the form a live Go app has.
	served, changed, err := template.ApplyBackend(files["inframan.yaml"], "bakery", template.Backend{Vars: template.Vars{
		template.VarKitURL: "https://kit.rak.example", template.VarKitKey: "rkp_bakery_key"}})
	if err != nil || !changed {
		e.gh.mu.Unlock()
		t.Fatalf("the rig's app could not be given its Go server: changed %v, %v", changed, err)
	}
	files["inframan.yaml"] = served
	e.gh.mu.Unlock()
	if err := e.st.SetProjectBackend(ctx, e.project.ID, store.BackendGo); err != nil {
		t.Fatal(err)
	}
	r := &moveRig{env: e, mg: newMoveGitHub(e.gh), engine: &fakeEngine{}}
	r.counter = &fakeCounter{old: map[string]int64{"products": 3, "orders": 5}, moved: map[string]int64{"products": 3, "orders": 6}}
	dockerfile, _ := r.engine.Dockerfile(engineImage, true)
	// What a builder that maps the backend writes.
	r.mg.head = map[string][]byte{
		"Dockerfile":               dockerfile,
		buildtask.AppYAML:          []byte(movedAppYAML),
		buildtask.ImportSQL:        []byte(movedImport),
		buildtask.EngineClient:     []byte("export const engine = {}\n"),
		buildtask.GoModule:         nil,
		buildtask.GoMigrations:     nil,
		"backend/main.go":          nil,
		buildtask.MoveDockerfile:   nil,
		buildtask.MoveDir + "keep": nil,
	}
	e.pf.scripts = append(e.pf.scripts, runScript{status: inframan.RunSucceeded, cost: 4_000_000, pr: true, files: 9, polls: 2,
		summary: "Moved 6 routes and 2 collections; every refusal says what the Go code said."})
	r.merges = e.gh.merges
	period, err := e.st.CurrentPeriod(ctx, e.project.UserID, e.clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	r.balance = period.BalanceMilli()
	return r
}

// orchestrator is the engine the move runs on.
func (r *moveRig) orchestrator() *Engine {
	cfg := r.config("mover")
	cfg.MoveEngine = r.engine
	if r.counter != nil {
		cfg.RowCounts = r.counter
	}
	return New(cfg, r.st, r.pf, r.mg)
}

// ask queues the bakery's move and starts it, as RunEngineMigrations would.
func (r *moveRig) ask(eng *Engine) {
	r.t.Helper()
	ctx := context.Background()
	asked, err := r.st.QueueEngineMigrations(ctx, []store.MigrationAsk{{ProjectID: r.project.ID,
		Reason: "Move the bakery first", AskedBy: "admin-1", AskedByEmail: "boss@rak.example"}})
	if err != nil {
		r.t.Fatal(err)
	}
	started, err := eng.StepEngineMigrations(ctx)
	if err != nil || !started {
		r.t.Fatalf("the move did not start: %v %v", started, err)
	}
	r.move, _ = r.st.EngineMigration(ctx, asked[0].ID)
	r.build, _ = r.st.Build(ctx, r.move.BuildID)
}

func (r *moveRig) moved() store.EngineMigration {
	r.t.Helper()
	m, err := r.st.EngineMigration(context.Background(), r.move.ID)
	if err != nil {
		r.t.Fatal(err)
	}
	return m
}

func (r *moveRig) backend() store.Backend {
	b, _ := r.st.ProjectBackend(context.Background(), r.project.ID)
	return b
}

// notices are the notices of the move's build, as kept in the chat.
func (r *moveRig) notices() []store.Message {
	msgs, err := r.st.Messages(context.Background(), r.project.ID, 200)
	if err != nil {
		r.t.Fatal(err)
	}
	var out []store.Message
	for _, m := range msgs {
		if m.Kind == store.KindNotice && strings.Contains(string(m.Data), r.build.ID) {
			out = append(out, m)
		}
	}
	return out
}

// charged says whether a credit entry names the move's run.
func (r *moveRig) charged() bool {
	ctx := context.Background()
	entries, err := r.st.CreditEntries(ctx, r.project.UserID, 100)
	if err != nil {
		r.t.Fatal(err)
	}
	_, b := r.reload()
	for _, e := range entries {
		if e.Ref == store.RefBuildRun && e.RefID == b.RunID {
			return true
		}
	}
	period, _ := r.st.CurrentPeriod(ctx, r.project.UserID, r.clock.Now())
	return period.BalanceMilli() != r.balance
}

func TestAMoveTheBuilderMapsGoesLiveOnTheEngine(t *testing.T) {
	r := newMoveRig(t)
	eng := r.orchestrator()
	r.ask(eng)
	if r.move.State != store.MigrationRunning || r.build.Kind != store.BuildMoveToEngine {
		t.Fatalf("the move %+v, its build %+v", r.move, r.build)
	}
	r.runAll(eng)

	p, b := r.reload()
	m := r.moved()
	if m.State != store.MigrationLive || m.Error != "" || m.FinishedAt == nil || b.Status != store.BuildSucceeded {
		t.Fatalf("the move %+v, its build %s %q", m, b.Status, b.Error)
	}
	if r.backend() != store.BackendEngine {
		t.Fatalf("the backend %q", r.backend())
	}
	// The move's tables were read from the Go migrations, and the builder
	// was given the brief naming them.
	if strings.Join(m.OldTables, ",") != "products,orders" {
		t.Fatalf("its tables %v", m.OldTables)
	}
	inputs := r.pf.inputs()
	in := inputs[len(inputs)-1]
	for _, want := range []string{buildtask.MoveStep1, buildtask.MoveStep4, "products, orders", runMarker(b.ID, 1)} {
		if !strings.Contains(in, want) {
			t.Fatalf("the run's input does not say %q", want)
		}
	}
	// The engine's format and Dockerfile were committed, releasing nothing,
	// before the run.
	found := false
	for _, msg := range r.gh.messages {
		if msg == moveCommitMessage && strings.Contains(msg, "[skip ci]") {
			found = true
		}
	}
	if !found {
		t.Fatalf("no commit of the engine's files: %v", r.gh.messages)
	}
	// web, the app's one server, was given the engine's env with them: RAK's
	// origin, which may frame its pages, and the engine's pool.
	var shape struct {
		Applications map[string]struct {
			Services map[string]struct {
				Env map[string]string `yaml:"env"`
			} `yaml:"services"`
		} `yaml:"applications"`
	}
	if err := yaml.Unmarshal([]byte(r.gh.file("rak-apps/bakery", "inframan.yaml")), &shape); err != nil {
		t.Fatal(err)
	}
	if env := shape.Applications["bakery"].Services["web"].Env; env["RAK_ORIGIN"] != eng.cfg.RAKOrigin ||
		env["ENGINE_DB_MAX_CONNS"] != "4" || env["RAK_KIT_KEY"] == "" {
		t.Fatalf("web's env on main is %v", env)
	}
	// Main is the engine's: app.yaml and the import, the Go module gone.
	if r.gh.file("rak-apps/bakery", buildtask.AppYAML) != movedAppYAML || r.gh.file("rak-apps/bakery", buildtask.GoModule) != "" ||
		!strings.HasPrefix(r.gh.file("rak-apps/bakery", "Dockerfile"), "FROM "+engineImage) {
		t.Fatal("main is not the move's")
	}
	if r.gh.merges != r.merges+1 || len(r.mg.reverts) != 0 {
		t.Fatalf("merges %d, reverts %v", r.gh.merges-r.merges, r.mg.reverts)
	}
	// RAK's checks: the engine answered, and the rows are there.
	r.pathsMu.Lock()
	paths := strings.Join(r.paths, " ")
	r.pathsMu.Unlock()
	if !strings.Contains(paths, "/healthz /api/_schema") {
		t.Fatalf("asked %s", paths)
	}
	if len(r.counter.asked) == 0 {
		t.Fatal("the rows were not counted")
	}
	for _, want := range []string{"The app is live on rak-engine", "Moved 6 routes and 2 collections",
		"public.products: 3 rows → app.products: 3 rows", "public.orders: 5 rows → app.orders: 6 rows", "Pull request #"} {
		if !strings.Contains(m.Report, want) {
			t.Fatalf("the report does not say %q:\n%s", want, m.Report)
		}
	}
	// RAK's, never the owner's: no credits charged, the cost kept.
	if r.charged() {
		t.Fatal("the owner was charged for the move")
	}
	if m.CostMicros != 4_000_000 || b.CostMicros != 4_000_000 {
		t.Fatalf("the move's cost %d, the build's %d", m.CostMicros, b.CostMicros)
	}
	// The app stayed live throughout, and its owner is told it has moved.
	if p.Status != store.ProjectLive || p.Error != "" || p.LiveURL == "" {
		t.Fatalf("the project %+v", p)
	}
	notices := r.notices()
	if len(notices) != 1 || !strings.Contains(string(notices[0].Data), `"event":"moved"`) ||
		!strings.Contains(notices[0].Text, "works as before, with all its data") || !strings.Contains(notices[0].Text, p.LiveURL+"/admin") {
		t.Fatalf("the notices %+v", notices)
	}
	// Nothing more starts, and a look ends nothing again.
	if started, err := eng.StepEngineMigrations(context.Background()); err != nil || started {
		t.Fatalf("another move started: %v %v", started, err)
	}
	if got := r.moved(); got.State != store.MigrationLive {
		t.Fatalf("a look ended it again %+v", got)
	}
}

func TestAMoveTheBuilderStopsChangesNothingAndTheNextOneStarts(t *testing.T) {
	r := newMoveRig(t)
	r.pf.scripts[len(r.pf.scripts)-1] = runScript{status: inframan.RunSucceeded, cost: 900_000, polls: 2,
		none:    "Stopped: backend/internal/api/courier.go:42 calls the courier's API to book a pickup, which app.yaml cannot say.",
		summary: "Read 6 routes; the courier's booking (courier.go:42) has no engine form."}
	ctx := context.Background()
	// A second Go app waits its turn.
	salon, err := r.st.CreateProject(ctx, r.project.UserID, "Salon")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.st.SetProjectBackend(ctx, salon.ID, store.BackendGo); err != nil {
		t.Fatal(err)
	}
	eng := r.orchestrator()
	r.ask(eng)
	next, err := r.st.QueueEngineMigrations(ctx, []store.MigrationAsk{{ProjectID: salon.ID, Reason: "Then the salon"}})
	if err != nil {
		t.Fatal(err)
	}
	if started, _ := eng.StepEngineMigrations(ctx); started {
		t.Fatal("a second move started while one runs")
	}
	before := len(r.gh.messages)
	r.runAll(eng)

	p, b := r.reload()
	m := r.moved()
	if m.State != store.MigrationStopped || b.Status != store.BuildCancelled {
		t.Fatalf("the move %+v, its build %s", m, b.Status)
	}
	for _, want := range []string{"courier.go:42", "Nothing of the app changed", "has no engine form"} {
		if !strings.Contains(m.Report, want) {
			t.Fatalf("the report does not say %q:\n%s", want, m.Report)
		}
	}
	if !strings.HasPrefix(m.Error, "The builder stopped the move: backend/internal/api/courier.go:42") {
		t.Fatalf("its sentence %q", m.Error)
	}
	// Nothing of the app changed: nothing merged or put back, the Go
	// backend still on main, the project's backend Go.
	if r.gh.merges != r.merges || len(r.mg.reverts) != 0 || r.backend() != store.BackendGo {
		t.Fatalf("merges %d, reverts %v, backend %q", r.gh.merges-r.merges, r.mg.reverts, r.backend())
	}
	if r.gh.file("rak-apps/bakery", buildtask.GoModule) == "" || r.gh.file("rak-apps/bakery", buildtask.AppYAML) != "" {
		t.Fatal("main changed")
	}
	for _, msg := range r.gh.messages[before:] {
		if msg != moveCommitMessage && msg != instructionsMessage+skipCI && msg != instructionsMessage {
			t.Fatalf("a commit beyond RAK's own files: %q", msg)
		}
	}
	if p.Status != store.ProjectLive || p.Error != "" || len(r.notices()) != 0 || r.charged() {
		t.Fatalf("the project %+v, notices %v, charged %v", p, r.notices(), r.charged())
	}
	// The next move started once this one ended, and failed alone: the
	// salon has no repository.
	salonMove, _ := r.st.EngineMigration(ctx, next[0].ID)
	if salonMove.State != store.MigrationFailed || salonMove.StartedAt == nil || salonMove.StartedAt.Before(*m.FinishedAt) ||
		!strings.Contains(salonMove.Error, "no repository") {
		t.Fatalf("the salon's move %+v", salonMove)
	}
}

func TestAMoveWhoseReleaseFailsLeavesTheOldVersionServing(t *testing.T) {
	r := newMoveRig(t)
	r.pf.releases = []string{"succeeded", "failed"}
	eng := r.orchestrator()
	r.ask(eng)
	r.runAll(eng)

	p, b := r.reload()
	m := r.moved()
	if m.State != store.MigrationFailed || b.Status != store.BuildFailed {
		t.Fatalf("the move %+v, its build %s", m, b.Status)
	}
	if !strings.Contains(m.Error, "release 2 on rak-engine failed") || !strings.Contains(m.Error, "The version before it goes on serving") ||
		!strings.Contains(m.Error, "put main back as it was before the move") {
		t.Fatalf("its sentence %q", m.Error)
	}
	// No fix: the move ends there, and main says what serves.
	for _, built := range r.builds() {
		if built.Kind == store.BuildFix {
			t.Fatal("a move's failed release started a fix")
		}
	}
	if len(r.mg.reverts) != 1 || r.gh.file("rak-apps/bakery", buildtask.GoModule) == "" || r.gh.file("rak-apps/bakery", buildtask.AppYAML) != "" {
		t.Fatalf("main was not put back: reverts %v", r.mg.reverts)
	}
	if r.backend() != store.BackendGo {
		t.Fatalf("a failed move changed the backend: %q", r.backend())
	}
	// The owner's app is as it was, and they are not told of RAK's own work.
	if p.Status != store.ProjectLive || p.Error != "" || len(r.notices()) != 0 || r.charged() {
		t.Fatalf("the project %+v, notices %v", p, r.notices())
	}
}

func TestAMovesChecksAfterItsRelease(t *testing.T) {
	t.Run("the engine never reads its schema", func(t *testing.T) {
		r := newMoveRig(t)
		r.schema.Store(503)
		eng := r.orchestrator()
		r.ask(eng)
		r.runAll(eng)
		m := r.moved()
		if m.State != store.MigrationFailed || !strings.Contains(m.Error, "/api/_schema still answered 503") ||
			len(r.mg.reverts) != 1 || r.backend() != store.BackendGo {
			t.Fatalf("the move %+v, reverts %v", m, r.mg.reverts)
		}
	})
	t.Run("rows are missing", func(t *testing.T) {
		r := newMoveRig(t)
		r.counter.moved = map[string]int64{"products": 3, "orders": 4}
		eng := r.orchestrator()
		r.ask(eng)
		r.runAll(eng)
		m := r.moved()
		if m.State != store.MigrationFailed || !strings.Contains(m.Error, "app.orders has 4 rows, and public.orders had 5") ||
			len(r.mg.reverts) != 1 || r.backend() != store.BackendGo {
			t.Fatalf("the move %+v", m)
		}
	})
	t.Run("the import's own checks stand where no rows are read", func(t *testing.T) {
		r := newMoveRig(t)
		r.counter = nil
		eng := r.orchestrator()
		r.ask(eng)
		r.runAll(eng)
		m := r.moved()
		if m.State != store.MigrationLive || !strings.Contains(m.Report, "public.orders → app.orders: counted equal by the import as the engine started") {
			t.Fatalf("the move %+v", m)
		}
	})
}

func TestAMovesPullRequestIsCheckedBeforeItIsMerged(t *testing.T) {
	r := newMoveRig(t)
	// An import that counts the products alone, an app.yaml the engine
	// refuses, and the Go module left.
	r.mg.head[buildtask.ImportSQL] = []byte(strings.Replace(movedImport,
		"  IF (SELECT count(*) FROM public.orders) <> (SELECT count(*) FROM app.orders) THEN RAISE EXCEPTION 'rak-move: orders'; END IF;\n", "", 1))
	r.mg.head[buildtask.AppYAML] = []byte(movedAppYAML + "# problem: POST /api/orders is not declared\n")
	delete(r.mg.head, buildtask.GoModule)
	eng := r.orchestrator()
	r.ask(eng)
	r.runAll(eng)
	m := r.moved()
	if m.State != store.MigrationFailed {
		t.Fatalf("the move %+v", m)
	}
	for _, want := range []string{"is not ready to merge", "app.yaml at routes: POST /api/orders is not declared",
		"neither copies nor counts orders", buildtask.GoModule + " is still there"} {
		if !strings.Contains(m.Error, want) {
			t.Fatalf("its sentence does not say %q: %s", want, m.Error)
		}
	}
	if r.gh.merges != r.merges || len(r.mg.reverts) != 0 || r.backend() != store.BackendGo {
		t.Fatal("a pull request that failed its checks was merged")
	}
	if !strings.Contains(m.Error, "Nothing was merged") {
		t.Fatalf("its sentence %q", m.Error)
	}
}

// A move started again after RAK's checks refused the last one's pull
// request, still open, checks that pull request again (mended meanwhile)
// rather than run the builder from the start.
func TestAMoveStartedAgainChecksTheRefusedPullRequestAgain(t *testing.T) {
	r := newMoveRig(t)
	good := r.mg.head[buildtask.ImportSQL]
	r.mg.head[buildtask.ImportSQL] = []byte(strings.Replace(movedImport,
		"  IF (SELECT count(*) FROM public.orders) <> (SELECT count(*) FROM app.orders) THEN RAISE EXCEPTION 'rak-move: orders'; END IF;\n", "", 1))
	eng := r.orchestrator()
	r.ask(eng)
	r.runAll(eng)
	first := r.moved()
	_, b1 := r.reload()
	if first.State != store.MigrationFailed || !strings.Contains(first.Error, "is not ready to merge") {
		t.Fatalf("the first move %+v", first)
	}
	runs := len(r.pf.inputs())

	r.mg.head[buildtask.ImportSQL] = good
	r.ask(eng)
	r.runAll(eng)
	m := r.moved()
	_, b := r.reload()
	if m.State != store.MigrationLive || b.Status != store.BuildSucceeded {
		t.Fatalf("the move started again %+v, its build %s %q", m, b.Status, b.Error)
	}
	if got := len(r.pf.inputs()); got != runs {
		t.Fatalf("the builder ran again: %d runs, %d before", got, runs)
	}
	if b.PRNumber != b1.PRNumber || b.ID == b1.ID {
		t.Fatalf("the move started again checked pull request #%d (build %s), the refused one was #%d (build %s)", b.PRNumber, b.ID, b1.PRNumber, b1.ID)
	}
	said := false
	for _, ev := range r.events(b.ID) {
		if strings.Contains(ev.Message, fmt.Sprintf("RAK checks the move's pull request #%d again", b1.PRNumber)) {
			said = true
		}
	}
	if !said {
		t.Fatal("the build does not say it checks the pull request again")
	}
}

func TestAMoveWithNoEngineToMoveWithFailsAtOnce(t *testing.T) {
	r := newMoveRig(t)
	cfg := r.config("mover")
	eng := New(cfg, r.st, r.pf, r.mg)
	r.ask(eng)
	runs := len(r.pf.inputs())
	r.runAll(eng)
	m := r.moved()
	if m.State != store.MigrationFailed || !strings.Contains(m.Error, "cannot move an app onto the engine yet") {
		t.Fatalf("the move %+v", m)
	}
	if len(r.pf.inputs()) != runs || r.backend() != store.BackendGo {
		t.Fatal("a move with no engine ran the builder")
	}
}

// An app whose server is an api service of its own, from before web was
// the app's one server, is not moved: the engine's image at the root would
// not be what web builds, and a move cannot take a service out. It fails at
// once, saying so, and writes nothing to the repository.
func TestAMoveOfAnAppWithAnAPIServiceFailsAtOnce(t *testing.T) {
	r := newMoveRig(t)
	r.gh.mu.Lock()
	r.gh.repos["rak-apps/bakery"].files["inframan.yaml"] = []byte("version: v1\napplications:\n  bakery:\n    services:\n" +
		"      api:\n        type: web\n        path: backend\n      web:\n        type: web\n        path: frontend\n")
	commits := len(r.gh.messages)
	r.gh.mu.Unlock()
	eng := r.orchestrator()
	r.ask(eng)
	runs := len(r.pf.inputs())
	r.runAll(eng)
	m := r.moved()
	if m.State != store.MigrationFailed || !strings.Contains(m.Error, "a service of its own from before") {
		t.Fatalf("the move %+v", m)
	}
	r.gh.mu.Lock()
	wrote := r.gh.messages[commits:]
	r.gh.mu.Unlock()
	for _, msg := range wrote {
		if msg == moveCommitMessage {
			t.Fatalf("the move wrote to the repository: %v", wrote)
		}
	}
	if len(r.pf.inputs()) != runs || r.backend() != store.BackendGo || r.gh.merges != r.merges {
		t.Fatal("a move of an app with an api service ran the builder or merged")
	}
}

func TestALookEndsAMoveWhoseBuildEndedWithoutIt(t *testing.T) {
	r := newMoveRig(t)
	eng := r.orchestrator()
	r.ask(eng)
	ctx := context.Background()
	// The process stopped between the build's end and the move's.
	b := r.build
	t0 := r.clock.Now()
	b.Status, b.Error, b.FinishedAt = store.BuildFailed, "The builder could not finish the move.", &t0
	if err := r.st.UpdateBuild(ctx, b); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.StepEngineMigrations(ctx); err != nil {
		t.Fatal(err)
	}
	if m := r.moved(); m.State != store.MigrationFailed || m.Error != "The builder could not finish the move." {
		t.Fatalf("the move %+v", m)
	}
}

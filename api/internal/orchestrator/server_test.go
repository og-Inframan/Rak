package orchestrator

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/buildtask"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
	"github.com/og-inframan/rak/api/internal/template"
)

// The frontend first, the server when a step needs it (server.go,
// docs/plans/live-build.md).

// pagesThenServer is the bakery's plan, frontend first: its pages, then the
// steps that save and have an admin page.
var pagesThenServer = []store.Step{
	{Title: "Browse cakes", Description: "The home page with the cakes and their prices."},
	{Title: "Order a cake", Description: "A form to order one, saved, confirmed with a reference.", Backend: true},
	{Title: "See the orders", Description: "The admin page, behind the PIN.", Backend: true},
}

// mustSave is a plan whose smallest version saves what people send.
var mustSave = []store.Step{
	{Title: "Order a cake", Description: "The cakes, and a form to order one, saved.", Backend: true},
	{Title: "See the orders", Description: "The admin page of orders.", Backend: true},
}

// serverCommits is how many commits gave the app its server.
func (e *env) serverCommits() int {
	e.gh.mu.Lock()
	defer e.gh.mu.Unlock()
	n := 0
	for _, m := range e.gh.messages {
		if m == serverCommitMessage {
			n++
		}
	}
	return n
}

// checkout is what run i's checkout held: whether its app had its server,
// and its inframan.yaml.
func (e *env) checkout(i int) (bool, string) {
	e.t.Helper()
	e.pf.mu.Lock()
	yaml := e.pf.runs[i].yaml
	e.pf.mu.Unlock()
	has, err := template.HasServer([]byte(yaml), e.project.Slug)
	if err != nil {
		e.t.Fatalf("run %d's inframan.yaml: %v", i, err)
	}
	return has, yaml
}

func (e *env) askedPaths() []string {
	e.pathsMu.Lock()
	defer e.pathsMu.Unlock()
	return append([]string(nil), e.paths...)
}

// On Pro, step 1 is built as the frontend alone; before the first step that
// needs the server is built, RAK commits its declaration, once: web the
// app's one server, connected to a database of its own on the Postgres
// every app shares, as on every plan, and no Postgres of its own. The smoke
// stage asks its API once it has one.
func TestTheServerIsDeclaredBeforeTheFirstStepThatNeedsIt(t *testing.T) {
	e := stepsEnv(t, pagesThenServer, false, true)
	e.runAll(e.engine("w1"))
	if got := e.kinds(); got != "initial:1:succeeded step:2:succeeded step:3:succeeded" {
		t.Fatalf("the builds ran as %s", got)
	}
	if has, yaml := e.checkout(0); has || strings.Contains(yaml, `RAK_KIT_KEY: "`) {
		t.Fatalf("step 1 was built on a server:\n%s", yaml)
	}
	has, yaml := e.checkout(1)
	if !has || !strings.Contains(yaml, "        path: .\n") || !strings.Contains(yaml, "DATABASE_URL: postgres/"+testSharedDB) ||
		strings.Contains(yaml, "bakery-db") || strings.Contains(yaml, "\n    appstore:\n") || strings.Contains(yaml, "\n      api:\n") {
		t.Fatalf("step 2's checkout has no server, or not one service:\n%s", yaml)
	}
	if has, _ := e.checkout(2); !has {
		t.Fatal("step 3's checkout has no server")
	}
	if n := e.serverCommits(); n != 1 {
		t.Fatalf("the server was committed %d times", n)
	}
	// The server is rak-engine: the root Dockerfile FROM its image, the
	// app's backend its app.yaml, the Go starter's backend gone, and the
	// project recorded as an engine app.
	repo := e.project1().RepoFullName
	if docker := e.gh.file(repo, "Dockerfile"); !strings.Contains(docker, "FROM "+testEngineImage+" AS engine\n") ||
		!strings.Contains(docker, "rak-engine client /app.yaml -o src/rak/engine.ts") {
		t.Fatalf("the root Dockerfile:\n%s", docker)
	}
	if app := e.gh.file(repo, "backend/app.yaml"); !strings.Contains(app, "\napp: bakery\n") {
		t.Fatalf("backend/app.yaml:\n%s", app)
	}
	if e.gh.file(repo, "backend/go.mod") != "" || e.gh.file(repo, "backend/main.go") != "" || e.gh.file(repo, ".rak/engine.md") == "" {
		t.Fatal("the Go starter's backend is still there, or the engine's format is not")
	}
	if !strings.Contains(yaml, "ENGINE_DB_MAX_CONNS: \"4\"") || !strings.Contains(yaml, "RAK_ORIGIN: \"") {
		t.Fatalf("web's env has not what the engine reads:\n%s", yaml)
	}
	if b := e.project1().Backend; b != store.BackendEngine {
		t.Fatalf("the project's backend is %q", b)
	}
	// What each step's builder is told: an engine app's server line.
	in := e.pf.inputs()
	if strings.Contains(in[0], buildtask.EngineServerLine) || !strings.Contains(in[1], buildtask.EngineServerLine) ||
		!strings.Contains(in[2], buildtask.EngineServerLine) || strings.Contains(in[1], buildtask.ServerLine) {
		t.Fatalf("the inputs:\n%s", strings.Join(in, "\n---\n"))
	}
	// Step 1 is told it is the frontend alone, so its run never builds or
	// tests the backend; a step on the server is not.
	if !strings.Contains(in[0], buildtask.FrontendLine) || strings.Contains(in[1], buildtask.FrontendLine) {
		t.Fatalf("the inputs:\n%s", strings.Join(in, "\n---\n"))
	}
	step2 := e.builds()[1]
	if !hasLine(e.messages(step2.ID), "run: Gave the app its server and a database: Step 2 of 3, Order a cake, needs them.") {
		t.Fatalf("step 2's events:\n%s", strings.Join(e.messages(step2.ID), "\n"))
	}
	// Step 1 was asked its page alone; once it had a server, its API too.
	paths := e.askedPaths()
	if len(paths) < 3 || paths[0] != "/" || paths[1] == "/api/health" || !slices.Contains(paths, "/api/health") {
		t.Fatalf("the smoke asked %v", paths)
	}
}

// A stage begun again commits nothing twice: the file read again has it.
func TestTheServerIsDeclaredOnceWhateverIsTriedAgain(t *testing.T) {
	e := stepsEnv(t, mustSave, false, true)
	e.onPlan(plans.GoLive, 50*plans.MilliPerCredit)
	// The first run is lost as it is started: the build is left, and the
	// next claim starts it again.
	e.pf.loseOne = true
	for i := 0; i < 20; i++ {
		ok, _ := e.engine("w1").RunOnce(t.Context())
		if !ok {
			break
		}
	}
	if got := e.kinds(); got != "initial:1:succeeded step:2:succeeded" {
		t.Fatalf("the builds ran as %s", got)
	}
	if n := e.serverCommits(); n != 1 {
		t.Fatalf("the server was committed %d times", n)
	}
	// Go Live is paid, and shares the Postgres as every plan does.
	if _, yaml := e.checkout(len(e.pf.runs) - 1); !strings.Contains(yaml, "DATABASE_URL: postgres/"+testSharedDB) || strings.Contains(yaml, "\n    appstore:\n") {
		t.Fatalf("the checkout:\n%s", yaml)
	}
}

// On Free, a plan's step 1 that must save is given a server connected to
// the Postgres every Free app shares: a database of its own there, and no
// appstore entry. Its credits spent, step 2 waits for more.
func TestAFreeAppThatMustSaveUsesTheSharedDatabase(t *testing.T) {
	e := stepsEnv(t, mustSave, false, true)
	e.onPlan(plans.Free, 8*plans.MilliPerCredit)
	e.freeDB = "rak-free-apps"
	e.runAll(e.engine("w1"))
	if got := e.kinds(); got != "initial:1:succeeded step:2:queued" {
		t.Fatalf("the builds ran as %s", got)
	}
	has, yaml := e.checkout(0)
	if !has || !strings.Contains(yaml, "DATABASE_URL: postgres/rak-free-apps") || strings.Contains(yaml, "\n    appstore:\n") {
		t.Fatalf("the checkout:\n%s", yaml)
	}
	if !strings.Contains(e.pf.inputs()[0], buildtask.EngineServerLine) {
		t.Fatalf("the input: %s", e.pf.inputs()[0])
	}
	if !slices.Contains(e.askedPaths(), "/api/health") {
		t.Fatalf("the smoke asked %v", e.askedPaths())
	}
}

// A Showcase app, RAK's own, is built by Pro's agents and saves to the
// shared database as a Free app does: it needs no Postgres, and no disk, of
// its own.
func TestAShowcaseAppThatMustSaveUsesTheSharedDatabase(t *testing.T) {
	e := stepsEnv(t, mustSave, false, true)
	e.onPlan(plans.Showcase, 100*plans.MilliPerCredit)
	e.freeDB = "rak-free-apps"
	e.runAll(e.engine("w1"))
	if got := e.kinds(); got != "initial:1:succeeded step:2:succeeded" {
		t.Fatalf("the builds ran as %s", got)
	}
	has, yaml := e.checkout(0)
	if !has || !strings.Contains(yaml, "DATABASE_URL: postgres/rak-free-apps") || strings.Contains(yaml, "\n    appstore:\n") {
		t.Fatalf("the checkout:\n%s", yaml)
	}
}

// While no shared Postgres is set, a Free app is its pages alone: a step 1
// that would save is built as the frontend, told so, and nothing is shared.
func TestAFreeAppWithNoSharedDatabaseIsItsPagesAlone(t *testing.T) {
	e := stepsEnv(t, mustSave, false, true)
	e.onPlan(plans.Free, 8*plans.MilliPerCredit)
	e.freeDB = ""
	e.runAll(e.engine("w1"))
	if got := e.kinds(); got != "initial:1:succeeded step:2:queued" {
		t.Fatalf("the builds ran as %s", got)
	}
	if has, yaml := e.checkout(0); has || strings.Contains(yaml, "DATABASE_URL: postgres") {
		t.Fatalf("the checkout:\n%s", yaml)
	}
	if n := e.serverCommits(); n != 0 {
		t.Fatalf("the server was committed %d times", n)
	}
	in := e.pf.inputs()[0]
	if !strings.Contains(in, buildtask.NoServerLine) || strings.Contains(in, buildtask.ServerLine) ||
		strings.Contains(in, buildtask.EngineServerLine) {
		t.Fatalf("the input: %s", in)
	}
	if !hasLine(e.messages(e.build.ID), "run: Step 1 of 2, Order a cake, is built as the app's pages alone: its plan gives the app no server yet.") {
		t.Fatalf("events:\n%s", strings.Join(e.messages(e.build.ID), "\n"))
	}
	if slices.Contains(e.askedPaths(), "/api/health") {
		t.Fatalf("the smoke asked %v", e.askedPaths())
	}
}

// A Free app of pages alone is never given a server, whatever is set.
func TestAFreeAppOfPagesIsItsPagesAlone(t *testing.T) {
	e := stepsEnv(t, pagesThenServer, false, true)
	e.onPlan(plans.Free, 8*plans.MilliPerCredit)
	e.freeDB = "rak-free-apps"
	e.runAll(e.engine("w1"))
	if has, _ := e.checkout(0); has || e.serverCommits() != 0 {
		t.Fatalf("a Free app of pages was given a server")
	}
}

// A Free project builds every step of its plan, as Pro does, as far as its
// credits pay: a step that cannot start for them waits, says so plainly,
// and goes on once they come.
func TestAFreeProjectBuildsEveryStepAsFarAsItsCreditsPay(t *testing.T) {
	steps := append(append([]store.Step{}, pagesThenServer...), store.Step{Title: "Gallery", Description: "Photos of the cakes Ana made.", Backend: true})
	for _, plan := range []plans.ID{plans.Free, plans.GoLive} {
		t.Run(string(plan), func(t *testing.T) {
			e := stepsEnv(t, steps, false, true)
			e.onPlan(plan, 8*plans.MilliPerCredit)
			e.runAll(e.engine("w1"))
			if got := e.kinds(); got != "initial:1:succeeded step:2:queued" {
				t.Fatalf("the builds ran as %s", got)
			}
			step2 := e.builds()[1]
			if !strings.HasPrefix(step2.Error, store.OutOfCreditsPrefix) || step2.RunID != "" || step2.NotBefore == nil {
				t.Fatalf("step 2 is %+v", step2)
			}
			p := e.project1()
			if p.Status != store.ProjectLive || !strings.HasPrefix(p.Error, "Waiting for credits: ") {
				t.Fatalf("the project is %+v", p)
			}
			ns := e.noticeTexts()
			if len(ns) != 2 || ns[0] != "Step 1 of 4, Browse cakes, is live: https://web-bakery.prod-1234abcd.inframan.live. Now building step 2 of 4: Order a cake." ||
				!strings.HasPrefix(ns[1], "Step 2 of 4, Order a cake, waits for credits, so RAK has not started building it. The builder needs 2 credits to start") ||
				!strings.Contains(ns[1], "It starts by itself once you have them. Your app stays live with the steps before it: https://web-bakery") {
				t.Fatalf("the notices:\n%s", strings.Join(ns, "\n"))
			}
			// Looked at again while short, it waits on, told once.
			e.clock.Add(10 * time.Minute)
			e.runAll(e.engine("w1"))
			if got := e.kinds(); got != "initial:1:succeeded step:2:queued" || len(e.noticeTexts()) != 2 {
				t.Fatalf("the builds ran as %s, the notices %q", got, e.noticeTexts())
			}
			// Credits come: the step goes on, and the steps after it.
			e.giveCredits(500)
			e.clock.Add(10 * time.Minute)
			e.runAll(e.engine("w1"))
			if got := e.kinds(); got != "initial:1:succeeded step:2:succeeded step:3:succeeded step:4:succeeded" {
				t.Fatalf("with credits the builds ran as %s", got)
			}
			if p := e.project1(); p.Status != store.ProjectLive || p.Error != "" {
				t.Fatalf("the project is %+v", p)
			}
			if !hasLine(e.messages(step2.ID), "The credits came: the builder starts.") {
				t.Fatalf("step 2's events:\n%s", strings.Join(e.messages(step2.ID), "\n"))
			}
		})
	}
}

// A spec accepted before change plans keeps building what its owner's plan
// built then (Spec.BuiltStepsCap): its waiting steps do not start by
// themselves, not even as a change build ends.
func TestASpecFromBeforeBuildsOnlyWhatItDid(t *testing.T) {
	e := stepsEnv(t, bakerySteps, false, true)
	e.st.SetSpecBuiltStepsCap(e.spec.ID, 1)
	e.runAll(e.engine("w1"))
	if got := e.kinds(); got != "initial:1:succeeded" {
		t.Fatalf("the builds ran as %s", got)
	}
	e.wantNotices("Step 1 of 3, Browse cakes, is live: https://web-bakery.prod-1234abcd.inframan.live. Steps 2 to 3 are not built yet: ask the planner when you want them.")
	ctx := context.Background()
	ch, _ := e.st.ProposeChange(ctx, e.project.ID, "Show prices in rupees.")
	if _, _, err := e.st.QueueChangeBuild(ctx, ch.ID); err != nil {
		t.Fatal(err)
	}
	e.runAll(e.engine("w1"))
	if got := e.kinds(); got != "initial:1:succeeded change:0:succeeded" {
		t.Fatalf("after the change the builds ran as %s", got)
	}
}

// One run building the steps after the first ends before a step that needs
// a server the app does not have, and the next run builds it on a checkout
// that has it.
func TestAStepsRunEndsBeforeAStepThatNeedsTheServer(t *testing.T) {
	steps := []store.Step{
		{Title: "Browse cakes", Description: "The home page with the cakes."},
		{Title: "Our story", Description: "A page about the bakery."},
		{Title: "Order a cake", Description: "A form to order one, saved.", Backend: true},
		{Title: "See the orders", Description: "The admin page, behind the PIN.", Backend: true},
	}
	e := stepsEnv(t, steps, true, true)
	e.runAll(e.engine("w1"))
	if got := e.kinds(); got != "initial:1:succeeded steps:2:succeeded steps:3:succeeded" {
		t.Fatalf("the builds ran as %s", got)
	}
	runs := e.stepsRuns()
	if len(runs) != 2 || taskWords(runs[0]) != "step:2" || taskWords(runs[1]) != "step:3 step:4" {
		t.Fatalf("the runs' tasks: %d runs", len(runs))
	}
	if has, _ := e.checkout(1); has {
		t.Fatal("the first steps run was built on a server")
	}
	if has, _ := e.checkout(2); !has {
		t.Fatal("the second steps run's checkout has no server")
	}
	if n := e.serverCommits(); n != 1 {
		t.Fatalf("the server was committed %d times", n)
	}
	// The second run's first task is told the server is the engine's.
	if in := e.pf.inputs(); !strings.Contains(in[len(in)-1], buildtask.EngineServerLine) {
		t.Fatalf("the second steps run's input: %s", in[len(in)-1])
	}
	first := e.builds()[1]
	if !hasLine(e.messages(first.ID), "Step 3 of 4, Order a cake, needs the app's server: RAK gives the app one before a new run builds it.") {
		t.Fatalf("events:\n%s", strings.Join(e.messages(first.ID), "\n"))
	}
}

// A project made before has its api: it is built as it was, and no server
// is declared for it.
func TestAProjectMadeBeforeIsGivenNoServer(t *testing.T) {
	e := newBareEnv(t)
	e.madeWithOneApplication()
	e.proposeWithSteps(pagesThenServer)
	e.build = e.buildWithDesign()
	e.runAll(e.engine("w1"))
	if got := e.kinds(); got != "initial:1:succeeded step:2:succeeded step:3:succeeded" {
		t.Fatalf("the builds ran as %s", got)
	}
	if n := e.serverCommits(); n != 0 || e.gh.file(e.project1().RepoFullName, "inframan.yaml") != "" {
		t.Fatalf("the server was committed %d times", n)
	}
	// Its steps, planned before steps said what needs the server, are not
	// told they are the frontend alone: its api may be what they need.
	for _, in := range e.pf.inputs() {
		if strings.Contains(in, buildtask.FrontendLine) {
			t.Fatalf("a step of a project made before was told %q", in)
		}
	}
	// Its API is asked as before.
	if paths := e.askedPaths(); len(paths) < 2 || paths[1] != "/api/health" {
		t.Fatalf("the smoke asked %v", paths)
	}
}

// The smoke stage asks an app of pages alone its page, and an app with its
// server its API's health too.
func TestTheSmokeAsksTheAPIOnlyOfAServer(t *testing.T) {
	pages := newEnv(t)
	pages.health.Store(502)
	pages.runAll(pages.engine("w1"))
	if _, b := pages.reload(); b.Status != store.BuildSucceeded {
		t.Fatalf("an app of pages failed its smoke: %+v", b)
	}
	server := stepsEnv(t, mustSave, false, true)
	server.onPlan(plans.GoLive, 50*plans.MilliPerCredit)
	server.health.Store(502)
	server.runAll(server.engine("w1"))
	if _, b := server.reload(); b.Status != store.BuildFailed ||
		b.Error != "The app was released, but after 5 minutes https://web-bakery.prod-1234abcd.inframan.live/api/health still answered 502, not 200." {
		t.Fatalf("a server's smoke: %+v", b)
	}
}

// Where RAK gives apps databases of their own (Config.OwnAppDatabases), the
// server is connected to the app's own, declared in its section's appstore
// by its app alone: on Prod a database of its own in the infrastructure's
// shared Postgres. The Postgres every app shares is not used, though set.
func TestTheServerIsGivenADatabaseOfItsOwnWhereRAKGivesThem(t *testing.T) {
	e := stepsEnv(t, pagesThenServer, false, true)
	e.ownDB = true
	e.runAll(e.engine("w1"))
	if got := e.kinds(); got != "initial:1:succeeded step:2:succeeded step:3:succeeded" {
		t.Fatalf("the builds ran as %s", got)
	}
	has, yaml := e.checkout(1)
	if !has || !strings.Contains(yaml, "DATABASE_URL: postgres/bakery-db\n") || strings.Contains(yaml, testSharedDB) ||
		!strings.Contains(yaml, "\n    appstore:\n      bakery-db:\n        app: postgres\n\n") || strings.Contains(yaml, "instance_type") {
		t.Fatalf("step 2's checkout is not connected to a database of its own:\n%s", yaml)
	}
	if n := e.serverCommits(); n != 1 {
		t.Fatalf("the server was committed %d times", n)
	}
}

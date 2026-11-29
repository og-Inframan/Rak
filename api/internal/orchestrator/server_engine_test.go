package orchestrator

import (
	"context"
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/buildtask"
	"github.com/og-inframan/rak/api/internal/engine"
	"github.com/og-inframan/rak/api/internal/store"
	"github.com/og-inframan/rak/api/internal/template"
)

// A project whose app has a Go backend keeps it (docs/plans/engine-switch.md):
// where a step first needs the server it is given ApplyBackend's, the
// Go starter and its Dockerfile left as they are, its builder told the Go
// backend's line, and the engine never read.
func TestAGoAppIsGivenAGoServer(t *testing.T) {
	e := stepsEnv(t, pagesThenServer, false, true)
	if err := e.st.SetProjectBackend(context.Background(), e.project.ID, store.BackendGo); err != nil {
		t.Fatal(err)
	}
	e.runAll(e.engine("w1"))
	if got := e.kinds(); got != "initial:1:succeeded step:2:succeeded step:3:succeeded" {
		t.Fatalf("the builds ran as %s", got)
	}
	has, yaml := e.checkout(1)
	if !has || !strings.Contains(yaml, "DATABASE_URL: postgres/"+testSharedDB) || strings.Contains(yaml, "ENGINE_DB_MAX_CONNS") {
		t.Fatalf("step 2's checkout:\n%s", yaml)
	}
	repo := e.project1().RepoFullName
	if e.gh.file(repo, "backend/go.mod") == "" || e.gh.file(repo, "backend/app.yaml") != "" ||
		strings.Contains(e.gh.file(repo, "Dockerfile"), "rak-engine") {
		t.Fatal("a Go app was given the engine")
	}
	in := e.pf.inputs()
	if !strings.Contains(in[1], buildtask.ServerLine) || strings.Contains(in[1], buildtask.EngineServerLine) {
		t.Fatalf("step 2's input: %s", in[1])
	}
	if n := e.engineReads.Load(); n != 0 {
		t.Fatalf("the engine's image was read %d times", n)
	}
	if b := e.project1().Backend; b != store.BackendGo {
		t.Fatalf("the project's backend is %q", b)
	}
}

// A project RAK gave a server before it kept which (its backend ”), found
// with one, is recorded as Go and given nothing.
func TestAServerRAKGaveBeforeIsGo(t *testing.T) {
	e := stepsEnv(t, pagesThenServer, false, true)
	if ok, err := e.engine("w1").RunOnce(t.Context()); !ok || err != nil {
		t.Fatalf("step 1: %v, %v", ok, err)
	}
	repo := e.project1().RepoFullName
	served, changed, err := template.ApplyBackend([]byte(e.gh.file(repo, "inframan.yaml")), e.project.Slug,
		template.Backend{Vars: template.Vars{template.VarKitURL: testKitURL, template.VarKitKey: "rkp_bakery_key"}})
	if err != nil || !changed {
		t.Fatalf("the Go server: %v, %v", changed, err)
	}
	if _, err := e.gh.PutFiles(t.Context(), repo, "main", map[string][]byte{"inframan.yaml": served}, "a server from before"); err != nil {
		t.Fatal(err)
	}
	e.runAll(e.engine("w1"))
	if got := e.kinds(); got != "initial:1:succeeded step:2:succeeded step:3:succeeded" {
		t.Fatalf("the builds ran as %s", got)
	}
	if b := e.project1().Backend; b != store.BackendGo {
		t.Fatalf("the project's backend is %q", b)
	}
	if n := e.serverCommits(); n != 0 || e.gh.file(repo, "backend/app.yaml") != "" || e.engineReads.Load() != 0 {
		t.Fatalf("a server was given again: %d commits", n)
	}
}

// A project made before has its api: it is recorded as Go.
func TestAProjectMadeBeforeIsGo(t *testing.T) {
	e := newBareEnv(t)
	e.madeWithOneApplication()
	e.proposeWithSteps(pagesThenServer)
	e.build = e.buildWithDesign()
	e.runAll(e.engine("w1"))
	if b := e.project1().Backend; b != store.BackendGo {
		t.Fatalf("the project's backend is %q", b)
	}
}

// RAK's engine not serving yet fails the step that needs the server,
// saying so, and gives the app nothing; asked again once it serves, the
// step is built on the engine.
func TestAnEngineNotReleasedIsSaid(t *testing.T) {
	e := stepsEnv(t, mustSave, false, true)
	e.engineErr = &engine.NotReleasedError{Why: "the service engine has no release serving"}
	e.runAll(e.engine("w1"))
	_, b := e.reload()
	if b.Status != store.BuildFailed || b.Error !=
		"RAK could not give the app its server: RAK's engine service is not released yet: the service engine has no release serving. Build again once it is." {
		t.Fatalf("the build: %s, %q", b.Status, b.Error)
	}
	if e.serverCommits() != 0 || e.project1().Backend != store.BackendNone {
		t.Fatalf("the app was given a server, or recorded as %q", e.project1().Backend)
	}
}

// An engine app's builders are given the engine's format as RAK has it now,
// before every build after the first.
func TestAnEngineAppsFormatIsBroughtUpToDate(t *testing.T) {
	e := stepsEnv(t, pagesThenServer, false, true)
	before := engineFiles
	t.Cleanup(func() { engineFiles = before })
	// The engine's format as it is after a release of it: step 2's commit
	// of the server wrote the template's, and step 3's refresh brings it on.
	calls := 0
	engineFiles = func() (map[string][]byte, error) {
		calls++
		files, err := before()
		files[template.EngineFormatPath] = []byte("# The app.yaml format, v2\n")
		return files, err
	}
	e.runAll(e.engine("w1"))
	if got := e.kinds(); got != "initial:1:succeeded step:2:succeeded step:3:succeeded" {
		t.Fatalf("the builds ran as %s", got)
	}
	repo := e.project1().RepoFullName
	if got := e.gh.file(repo, template.EngineFormatPath); got != "# The app.yaml format, v2\n" {
		t.Fatalf(".rak/engine.md is %q", got)
	}
	// Looked at for step 3 alone: step 2's build began before the app was
	// an engine app.
	if calls != 1 {
		t.Fatalf("an engine app's format was looked at %d times", calls)
	}
}

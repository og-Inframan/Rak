package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/og-inframan/rak/api/internal/buildtask"
	"github.com/og-inframan/rak/api/internal/engine"
	"github.com/og-inframan/rak/api/internal/inframan"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
	"github.com/og-inframan/rak/api/internal/template"
)

// The frontend first, the server when a step needs it
// (docs/plans/live-build.md). A new project's app is one service, web, the
// frontend alone, its content in the frontend's own files: the fastest
// working thing. Its spec's steps say which need the app's server
// (store.Step.Backend). Before the builder builds the first that does, RAK
// commits the backend's declaration to the app's inframan.yaml
// (template.ApplyBackend): web becomes the app's one server, with RAK Kit's
// settings and its database, its own on a paid plan, and on Free a
// database of its own on the Postgres every Free app shares
// (Config.FreeDBInstall), or no server at all while that is not set. A
// project made before has its api already, and is given nothing.
//
// The server RAK gives now is rak-engine (docs/plans/engine-switch.md;
// template.ApplyEngineBackend): web built FROM the engine's image, the
// backend the app's backend/app.yaml, and the project's backend recorded as
// engine before its commit, so a stage begun again gives the same. A project
// whose app has a Go backend (store.BackendGo, every app with a server
// before the engine) keeps it, and is given ApplyBackend's where it lacks
// one; one found with a server RAK never recorded is recorded as Go.
//
// A plan's MaxSteps is how many of a spec's steps are built: a Free
// project's step 1 goes live, and its later steps wait for a paid plan.

// serverNeed is what a step's build does about the app's server.
type serverNeed int

const (
	// serverNone is a step that needs no server.
	serverNone serverNeed = iota
	// serverGiven is a step that needs the server, which the app is given
	// before the step's run where it has none yet.
	serverGiven
	// serverWithheld is a step that needs the server on a plan that gives
	// the app none yet (Free, with no shared Postgres): it is built as the
	// frontend alone.
	serverWithheld
	// serverFrontend is a step of the frontend alone in an app built
	// frontend first: its run never builds or tests the backend.
	serverFrontend
	// serverEngine is serverGiven of an app whose server is rak-engine, as
	// the step's input says it.
	serverEngine
)

// backend is what the app's server is given on its owner's plan; ok is false
// where the plan gives no server.
func (w *work) backend(ctx context.Context) (b template.Backend, ok bool, err error) {
	plan, err := w.plan(ctx)
	if err != nil {
		return template.Backend{}, false, err
	}
	shared := ""
	if plan.ID == plans.Free {
		if shared = w.e.cfg.FreeDBInstall; shared == "" {
			return template.Backend{}, false, nil
		}
	}
	vars, err := w.templateVars()
	if err != nil {
		return template.Backend{}, false, err
	}
	return template.Backend{Vars: vars, SharedDatabase: shared}, true, nil
}

// stepServer is what step n of sp does about the app's server, and what the
// server is given where it is.
func (w *work) stepServer(ctx context.Context, sp store.Spec, n int) (serverNeed, template.Backend, error) {
	steps := stepsOf(sp)
	if n < 1 || n > len(steps) || !steps[n-1].Backend {
		return serverNone, template.Backend{}, nil
	}
	b, ok, err := w.backend(ctx)
	switch {
	case err != nil:
		return serverNone, template.Backend{}, err
	case !ok:
		return serverWithheld, template.Backend{}, nil
	}
	return serverGiven, b, nil
}

// buildStep is the spec and the step a build builds now, where it builds
// one: a first build's, a step build's, a fix of a step, a steps build's
// task that is a step. ok is false for a change, a fix of one, and a
// background build.
func (w *work) buildStep(ctx context.Context) (sp store.Spec, n int, ok bool, err error) {
	if w.b.Kind == store.BuildSteps && w.b.Task != store.TaskStep {
		return store.Spec{}, 0, false, nil
	}
	spec, err := w.buildSpec(ctx)
	if err != nil || spec == nil {
		return store.Spec{}, 0, false, err
	}
	return *spec, stepOf(w.b), true, nil
}

// inframanYAML is the app's inframan.yaml on its branch.
func (w *work) inframanYAML(ctx context.Context) ([]byte, error) {
	var file []byte
	refused, err := w.try(ctx, func() error {
		var err error
		file, err = w.e.github.File(ctx, w.p.RepoFullName, w.e.cfg.Branch, shapeFile)
		return err
	})
	if refused != nil {
		return nil, fail("RAK could not read the app's inframan.yaml: %s.", cause(refused))
	}
	return file, err
}

// declareServer gives the app its server before the build's run, where the
// step it builds needs one the app does not have yet: the backend's
// declaration committed to its inframan.yaml, as the run's checkout reads
// it. The file read again finds it there, so a stage begun again commits
// nothing twice. A step whose server the plan withholds is said once.
func (w *work) declareServer(ctx context.Context) error {
	sp, n, ok, err := w.buildStep(ctx)
	if err != nil || !ok {
		return err
	}
	need, backend, err := w.stepServer(ctx, sp, n)
	switch {
	case err != nil:
		return err
	case need == serverWithheld:
		return w.eventOnce(ctx, fmt.Sprintf("%s is built as the app's pages alone: its plan gives the app no server yet.", w.stepWords(sp, n)))
	case need != serverGiven:
		return nil
	}
	if api, err := w.appHasAPI(ctx); err != nil || api {
		if err != nil {
			return err
		}
		// A project made before has its server, an api of its own: Go.
		return w.setBackend(ctx, store.BackendGo)
	}
	file, err := w.inframanYAML(ctx)
	if err != nil {
		return err
	}
	if w.p.Backend == store.BackendNone {
		has, err := template.HasServer(file, w.p.Slug)
		if err != nil {
			return fail("RAK could not give the app its server: %s.", strings.TrimPrefix(err.Error(), "template: "))
		}
		if has {
			// A server RAK gave before it kept which it was: Go's.
			return w.setBackend(ctx, store.BackendGo)
		}
	}
	files := map[string][]byte{}
	var remove []string
	if w.p.Backend == store.BackendGo {
		out, changed, err := template.ApplyBackend(file, w.p.Slug, backend)
		if err != nil {
			return fail("RAK could not give the app its server: %s.", strings.TrimPrefix(err.Error(), "template: "))
		}
		if !changed {
			return nil
		}
		files[shapeFile] = out
	} else {
		image, err := w.engineImage(ctx)
		if err != nil {
			return err
		}
		srv, changed, err := template.ApplyEngineBackend(file, w.p.Slug, backend, image)
		if err != nil {
			return fail("RAK could not give the app its server: %s.", strings.TrimPrefix(err.Error(), "template: "))
		}
		if !changed {
			return nil
		}
		// Recorded before the commit: a stage begun again after it finds the
		// server declared, and an engine app's.
		if err := w.setBackend(ctx, store.BackendEngine); err != nil {
			return err
		}
		files, remove = srv.Files, srv.Remove
	}
	refused, err := w.try(ctx, func() error {
		_, err := w.e.github.CommitFiles(ctx, w.p.RepoFullName, w.e.cfg.Branch, files, remove, serverCommitMessage)
		return err
	})
	if refused != nil {
		return fail("RAK could not write to the app's repository: %s.", cause(refused))
	}
	if err != nil {
		return err
	}
	return w.event(ctx, "Gave the app its server and a database: %s needs them.", w.stepWords(sp, n))
}

// setBackend records what the app has for a server, where it is not that.
func (w *work) setBackend(ctx context.Context, b store.Backend) error {
	if w.p.Backend == b {
		return nil
	}
	if err := w.e.store.SetProjectBackend(ctx, w.p.ID, b); err != nil {
		return err
	}
	w.p.Backend = b
	return nil
}

// engineImage is the image an engine app's image is made FROM: RAK's engine
// service's, pinned by its digest (Config.EngineImage). One RAK's engine does
// not serve yet fails the build, saying so.
func (w *work) engineImage(ctx context.Context) (string, error) {
	if w.e.cfg.EngineImage == nil {
		return "", fail("RAK could not give the app its server: RAK's engine is not set up.")
	}
	var image string
	refused, err := w.try(ctx, func() error {
		var err error
		image, err = w.e.cfg.EngineImage(ctx)
		return err
	})
	switch {
	case refused != nil:
		return "", fail("RAK could not read its engine's image: %s.", cause(refused))
	case errors.Is(err, engine.ErrNotReleased):
		return "", fail("RAK could not give the app its server: %s. Build again once it is.", strings.TrimPrefix(err.Error(), "engine: "))
	case err != nil:
		return "", err
	}
	return image, nil
}

// serverCommitMessage is the commit that gives the app its server.
const serverCommitMessage = "RAK: the app's server and its database"

// stepWords is "Step 2 of 4, Book a table," or "The app", for its events.
func (w *work) stepWords(sp store.Spec, n int) string {
	if name := stepName(sp, n); name != "" {
		return upperFirst(name) + ","
	}
	return "The app"
}

// eventOnce writes the build's event at its stage unless it has it already.
func (w *work) eventOnce(ctx context.Context, msg string) error {
	events, err := w.e.store.BuildEvents(ctx, w.b.ID, 0)
	if err != nil {
		return err
	}
	for _, ev := range events {
		if ev.Stage == w.b.Stage && ev.Message == msg {
			return nil
		}
	}
	return w.event(ctx, "%s", msg)
}

// serverWanted says step n of sp needs a server the app does not have yet:
// a steps build's run is ended before it, so a new run builds it on a
// checkout that has the server declared.
func (w *work) serverWanted(ctx context.Context, sp store.Spec, n int) (bool, error) {
	need, _, err := w.stepServer(ctx, sp, n)
	if err != nil || need != serverGiven {
		return false, err
	}
	if api, err := w.appHasAPI(ctx); err != nil || api {
		return false, err
	}
	has, err := w.hasServer(ctx)
	return !has, err
}

// appHasAPI says the app's application, where it is made, has an api
// service: a project made before, which has its server.
func (w *work) appHasAPI(ctx context.Context) (bool, error) {
	if w.p.AppID == "" {
		return false, nil
	}
	app, err := w.application(ctx, w.p.AppID)
	if err != nil {
		return false, err
	}
	return hasAPI(app), nil
}

// hasAPI says an application has an api service.
func hasAPI(app inframan.Application) bool {
	for _, s := range app.Services {
		if s.Name == "api" {
			return true
		}
	}
	return false
}

// hasServer says the app's inframan.yaml declares its server: web as one,
// or the api of a project made before. A file that is not there, or cannot
// be read as one, is taken to declare none.
func (w *work) hasServer(ctx context.Context) (bool, error) {
	var file []byte
	refused, err := w.try(ctx, func() error {
		var err error
		file, err = w.e.github.File(ctx, w.p.RepoFullName, w.e.cfg.Branch, shapeFile)
		return err
	})
	if err != nil {
		return false, err
	}
	if refused != nil {
		w.e.cfg.Log.Warn("orchestrator: the app's inframan.yaml could not be read", "project", w.p.ID, "err", refused)
		return false, nil
	}
	has, err := template.HasServer(file, w.p.Slug)
	if err != nil {
		w.e.cfg.Log.Warn("orchestrator: the app's inframan.yaml does not say whether it has a server", "project", w.p.ID, "err", err)
		return false, nil
	}
	return has, nil
}

// stepInputFor is the run's input for step n of sp, with what the step does
// about the app's server: a step that needs none is told it is the
// frontend alone, but in a project made before, whose api its steps (planned
// before steps said what needs the server) may all need.
func (w *work) stepInputFor(ctx context.Context, sp store.Spec, n int) (string, error) {
	need, _, err := w.stepServer(ctx, sp, n)
	if err != nil {
		return "", err
	}
	if need == serverNone && n >= 1 && n <= len(stepsOf(sp)) {
		api, err := w.appHasAPI(ctx)
		if err != nil {
			return "", err
		}
		if !api {
			need = serverFrontend
		}
	}
	if need == serverGiven && w.p.Backend == store.BackendEngine {
		need = serverEngine
	}
	return stepInput(sp, n, need), nil
}

// builtSteps is how many of sp's steps the owner's plan builds: all of them,
// or the plan's MaxSteps where that is fewer.
func (w *work) builtSteps(ctx context.Context, sp store.Spec) (int, error) {
	plan, err := w.plan(ctx)
	if err != nil {
		return 0, err
	}
	n := len(stepsOf(sp))
	if plan.MaxSteps > 0 && plan.MaxSteps < n {
		return plan.MaxSteps, nil
	}
	return n, nil
}

// serverLine is what a step's input says of the app's server.
func serverLine(need serverNeed) string {
	switch need {
	case serverGiven:
		return " " + buildtask.ServerLine
	case serverEngine:
		return " " + buildtask.EngineServerLine
	case serverWithheld:
		return " " + buildtask.NoServerLine
	case serverFrontend:
		return " " + buildtask.FrontendLine
	}
	return ""
}

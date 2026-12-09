package orchestrator

import (
	"context"
	"errors"
	"fmt"

	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
	"github.com/og-inframan/rak/api/internal/template"
)

// The plan sync (docs/plans/plans-and-credits.md, Plan sync) keeps each
// project's repository in the shape of its owner's plan: the agents that
// build it and how its app runs. A plan changed, or a repository made
// before plans, is rewritten: its inframan.yaml read from the default
// branch, the shape applied (template.ApplyShape), and the file committed
// there, which releases both the project's applications.

// applyShape is template.ApplyShape, which the tests replace.
var applyShape = template.ApplyShape

// shapeFile is the file a repository's shape is in.
const shapeFile = "inframan.yaml"

// RunPlanSync syncs the projects' shapes every PlanSyncEvery until ctx ends;
// a look that fails is logged, and the next one tries again.
func (e *Engine) RunPlanSync(ctx context.Context) error {
	moved, said := map[string]bool{}, map[string]string{}
	for {
		if _, err := e.SyncShapes(ctx); err != nil && ctx.Err() == nil {
			e.cfg.Log.Error("orchestrator: the plan sync could not look at the projects", "err", err)
		}
		if _, err := e.MoveToSharedDatabase(ctx, moved); err != nil && ctx.Err() == nil {
			e.cfg.Log.Error("orchestrator: the plan sync could not move the apps' databases", "err", err)
		}
		if _, err := e.MoveOffFreeDatabase(ctx, said); err != nil && ctx.Err() == nil {
			e.cfg.Log.Error("orchestrator: the plan sync could not move the apps off the Free database", "err", err)
		}
		if e.cfg.Sleep(ctx, e.cfg.PlanSyncEvery) != nil {
			return nil
		}
	}
}

// SyncShapes is one look of the plan sync: each project with a repository
// and no build under way, whose shape (Project.AppliedShape) is not its
// owner's plan's as the infrastructure can give it (Plan.ShapeOn), has its
// repository rewritten to it, PlanSyncBatch of them at most. It returns how
// many it took; one that fails is logged, and taken again at the next look.
func (e *Engine) SyncShapes(ctx context.Context) (int, error) {
	accounts, err := e.store.AccountSummaries(ctx, e.cfg.Now())
	if err != nil {
		return 0, err
	}
	taken := 0
	for _, a := range accounts {
		if a.Projects == 0 {
			continue
		}
		plan := plans.Of(a.Account.Plan)
		want := plan.ShapeOn(e.cfg.KnativeReady)
		projects, err := e.store.ProjectsOf(ctx, a.User.ID)
		if err != nil {
			e.cfg.Log.Error("orchestrator: the plan sync could not read a customer's projects", "user", a.User.ID, "err", err)
			continue
		}
		for _, p := range projects {
			if p.RepoFullName == "" || p.AppliedShape == want.String() {
				continue
			}
			if taken >= e.cfg.PlanSyncBatch {
				return taken, nil
			}
			_, err := e.store.ActiveBuild(ctx, p.ID)
			switch {
			case err == nil:
				// Its build writes the repository: the next look, once it is
				// done.
				continue
			case !errors.Is(err, store.ErrNotFound):
				e.cfg.Log.Error("orchestrator: the plan sync could not read a project's build", "project", p.ID, "err", err)
				continue
			}
			taken++
			err = e.syncShape(ctx, p, plan, want)
			switch {
			case err != nil:
				e.cfg.Log.Error("orchestrator: the plan sync could not rewrite a project", "project", p.ID,
					"repository", p.RepoFullName, "shape", want.String(), "err", err)
			default:
				e.cfg.Log.Info("orchestrator: a project's repository is in its plan's shape", "project", p.ID,
					"repository", p.RepoFullName, "plan", plan.ID, "shape", want.String())
			}
		}
	}
	return taken, nil
}

// syncShape rewrites a project's inframan.yaml on the default branch to
// shape, the plan's, and records the shape on the project. A file in the
// shape already is not committed again.
func (e *Engine) syncShape(ctx context.Context, p store.Project, plan plans.Plan, shape plans.Shape) error {
	file, err := e.github.File(ctx, p.RepoFullName, e.cfg.Branch, shapeFile)
	if err != nil {
		return fmt.Errorf("read %s: %w", shapeFile, err)
	}
	out, changed, err := applyShape(file, p.Slug, shape)
	if err != nil {
		return err
	}
	if changed {
		message := fmt.Sprintf("RAK: the %s plan's agents and hosting", plan.Name)
		if _, err := e.github.PutFiles(ctx, p.RepoFullName, e.cfg.Branch, map[string][]byte{shapeFile: out}, message); err != nil {
			return fmt.Errorf("commit %s: %w", shapeFile, err)
		}
	}
	// Read again: the web API and the builds write projects too.
	cur, err := e.store.Project(ctx, p.ID)
	if err != nil {
		return err
	}
	cur.AppliedShape = shape.String()
	return e.store.UpdateProject(ctx, cur)
}

// applySharedDatabase is template.ApplySharedDatabase, dropOwnDatabase
// template.DropOwnDatabase and applyNoEngineImport
// template.ApplyNoEngineImport, which the tests replace.
var (
	applySharedDatabase = template.ApplySharedDatabase
	dropOwnDatabase     = template.DropOwnDatabase
	applyNoEngineImport = template.ApplyNoEngineImport
)

// noImportWhy is what a commit that turns the engine's import off says.
const noImportWhy = "The engine's import (backend/import.sql) copies the old app's tables, which only the app's own " +
	"database has: on the shared database it is turned off (" + template.EngineImportEnv + ": " + template.NoEngineImport +
	"), and the engine starts on tables of its own there. The app's data stays in its own database, which stays declared."

// neverServed says the project's app has never been live: its first build
// has not finished, so a database of its own holds nothing.
func neverServed(p store.Project) bool {
	return p.Status != store.ProjectLive && p.Status != store.ProjectChanging && p.LiveURL == ""
}

// MoveToSharedDatabase moves the app of each project, on every plan, from a
// database of its own to the Postgres every app shares
// (Config.FreeDBInstall), where it has one: its inframan.yaml's
// DATABASE_URL pointed there and committed to
// the default branch, which releases the app on a new, empty database of its
// own there; its data is not copied, and its old database stays declared
// until a person deletes it. An app that never served has its own database
// taken out of the file too, as it holds nothing (moveFreeDatabase). A project is looked at once a process (done records it),
// but for one whose build is under way, taken at a later look. It returns how
// many it committed; one that fails is logged, and taken again later. Where
// apps are given databases of their own (Config.OwnAppDatabases) it moves
// none: an app's own database is where its data is.
func (e *Engine) MoveToSharedDatabase(ctx context.Context, done map[string]bool) (int, error) {
	install := e.cfg.FreeDBInstall
	if install == "" || e.cfg.OwnAppDatabases {
		return 0, nil
	}
	accounts, err := e.store.AccountSummaries(ctx, e.cfg.Now())
	if err != nil {
		return 0, err
	}
	committed := 0
	for _, a := range accounts {
		if a.Projects == 0 {
			continue
		}
		projects, err := e.store.ProjectsOf(ctx, a.User.ID)
		if err != nil {
			e.cfg.Log.Error("orchestrator: the plan sync could not read a customer's projects", "user", a.User.ID, "err", err)
			continue
		}
		for _, p := range projects {
			if p.RepoFullName == "" || done[p.ID] {
				continue
			}
			switch _, err := e.store.ActiveBuild(ctx, p.ID); {
			case err == nil:
				continue // its build writes the repository: a later look
			case !errors.Is(err, store.ErrNotFound):
				e.cfg.Log.Error("orchestrator: the plan sync could not read a project's build", "project", p.ID, "err", err)
				continue
			}
			changed, err := e.moveFreeDatabase(ctx, p, install)
			if err != nil {
				e.cfg.Log.Error("orchestrator: the plan sync could not move an app's database", "project", p.ID,
					"repository", p.RepoFullName, "install", install, "err", err)
				continue
			}
			done[p.ID] = true
			if changed {
				committed++
				e.cfg.Log.Info("orchestrator: an app's database is the shared one", "project", p.ID,
					"repository", p.RepoFullName, "install", install)
			}
		}
	}
	return committed, nil
}

// moveFreeDatabase points a project's app at install on the default branch,
// and for an app that never served takes its own database out of the file.
// An engine app that had a database of its own has the engine's import
// turned off on install, moved now or before (template.ApplyNoEngineImport):
// the import copies the old app's tables, which only its own database has,
// and the engine makes its own tables on install.
func (e *Engine) moveFreeDatabase(ctx context.Context, p store.Project, install string) (bool, error) {
	file, err := e.github.File(ctx, p.RepoFullName, e.cfg.Branch, shapeFile)
	if err != nil {
		return false, fmt.Errorf("read %s: %w", shapeFile, err)
	}
	out, changed, err := applySharedDatabase(file, p.Slug, install)
	if err != nil {
		return false, err
	}
	noImport := false
	if p.Backend == store.BackendEngine && template.DeclaresOwnDatabase(out, p.Slug) {
		if out, noImport, err = applyNoEngineImport(out, p.Slug, install); err != nil {
			return false, err
		}
	}
	dropped := false
	if neverServed(p) {
		if out, dropped, err = dropOwnDatabase(out, p.Slug); err != nil {
			return false, err
		}
	}
	if !changed && !dropped && !noImport {
		return false, nil
	}
	message := "RAK: the shared database"
	switch {
	case noImport && !changed:
		message = "RAK: no engine import on the shared database\n\n" + noImportWhy
	case noImport:
		message = "RAK: the shared database, without the engine's import\n\n" + noImportWhy
	}
	if dropped {
		message = "RAK: the shared database, and the app's own taken out, as it never served\n\n" +
			"Inframan releases this once the deletion of the app's own database (" + template.AppDatabase(p.Slug) +
			") is approved, where it was installed: it holds nothing."
		e.cfg.Log.Warn("orchestrator: an app's own database is taken out of its file; approve its deletion on Inframan",
			"project", p.ID, "repository", p.RepoFullName, "database", template.AppDatabase(p.Slug))
	}
	if _, err := e.github.PutFiles(ctx, p.RepoFullName, e.cfg.Branch, map[string][]byte{shapeFile: out}, message); err != nil {
		return false, fmt.Errorf("commit %s: %w", shapeFile, err)
	}
	return true, nil
}

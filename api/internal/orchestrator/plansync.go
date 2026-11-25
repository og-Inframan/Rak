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
	for {
		if _, err := e.SyncShapes(ctx); err != nil && ctx.Err() == nil {
			e.cfg.Log.Error("orchestrator: the plan sync could not look at the projects", "err", err)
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
// While template.ApplyShape cannot write a shape yet (ErrShapeNotYet) it
// takes none.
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
			case errors.Is(err, template.ErrShapeNotYet):
				e.cfg.Log.Debug("orchestrator: the plan sync waits for the template to write shapes")
				return taken - 1, nil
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

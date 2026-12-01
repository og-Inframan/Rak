package orchestrator

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"

	"github.com/og-inframan/rak/api/internal/githubapp"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
	"github.com/og-inframan/rak/api/internal/template"
)

// A project's builders are told how to build by what RAK writes in its
// repository: their instructions in inframan.yaml's builder section, their
// tools and guides under .rak/. The template is committed once, at the first
// build, and RAK changes it since, so before every later build the builder
// stage brings them to the template's (refreshBuilders): one commit on the
// default branch, which releases the builder's application where its
// section changed, and nothing else; and the run waits for that release, as
// a run started before it would build with the old instructions. The same
// commit brings the repository's files of the project's apps to the
// project's (apps.go): a change of the app's section releases the app, which
// the run does not wait for. Nothing of it fails a build: what cannot be
// read, written or released is logged, and the build goes on with what the
// repository has.
//
// The same commit gives the project its owner's plan's shape where it has
// another (applyShape): the plan sync (plansync.go) passes a project over
// while a build of it is under way, and a change's steps are builds one
// after another, so an account moved to another plan while a change is
// built would otherwise keep the old plan's builders to its last step. Here
// it gets the new plan's from the next step, and the run waits for the
// builder's release of them where the plan's agents changed.

// applyInstructions and builderFiles are the template's, which the tests
// replace.
var (
	applyInstructions   = template.ApplyInstructions
	applyBuilderTools   = template.ApplyBuilderTools
	builderToolsMissing = template.BuilderToolsMissing
	builderFiles        = template.BuilderFiles
	engineFiles         = template.EngineFiles
)

// instructionsMessage is the commit's message; skipCI is added where
// inframan.yaml is not in it, as nothing it changes runs until a builder
// reads it.
const (
	instructionsMessage = "RAK: the builders' instructions and tools"
	skipCI              = " [skip ci]"
)

// refreshBuilders brings the project's builder instructions and tools to the
// template's, and the repository's apps to the project's (apps.go), and
// waits for the builder's release of new instructions.
func (w *work) refreshBuilders(ctx context.Context) error {
	if w.b.Kind == store.BuildInitial || w.p.RepoFullName == "" {
		// The first build wrote the template as it is now.
		return nil
	}
	log := w.e.cfg.Log.With("build", w.b.ID, "repository", w.p.RepoFullName)
	repo, branch := w.p.RepoFullName, w.e.cfg.Branch
	files := map[string][]byte{}
	// A move's commit gave the app's section the engine's settings, which
	// nothing releases until the move's pull request merges: its apps wait
	// for the build after it, as a commit of the app's section would
	// release them.
	var apps []store.App
	withApps := !w.moving()
	if withApps {
		var err error
		if apps, err = w.projectApps(ctx); err != nil {
			return err
		}
	}
	// The owner's plan's shape, where the project was last written in
	// another. A move's builds keep the shape they began with: its commit
	// gave the app's section the engine's settings.
	var plan plans.Plan
	var shape plans.Shape
	reshape := false
	if !w.moving() {
		var err error
		switch plan, err = w.plan(ctx); {
		case err != nil:
			log.Warn("orchestrator: could not read the owner's plan to give the project its shape", "err", err)
		default:
			shape = plan.ShapeOn(w.e.cfg.KnativeReady)
			reshape = shape.String() != "" && w.p.AppliedShape != shape.String()
		}
	}
	// The repository's inframan.yaml, and the file as the commit writes it.
	var file, yaml []byte
	if w.p.BuilderAppID != "" || len(apps) > 0 || reshape {
		var err error
		file, err = w.e.github.File(ctx, repo, branch, shapeFile)
		if err != nil {
			log.Warn("orchestrator: could not read inframan.yaml to bring the builders' instructions up to date", "err", err)
			return nil
		}
		yaml = file
	}
	instructions := false
	if w.p.BuilderAppID != "" {
		// A builder of an application of its own; one that is a service of
		// the app's, from before, keeps its instructions.
		out, changed, err := applyInstructions(yaml, w.p.Slug)
		switch {
		case err != nil:
			log.Warn("orchestrator: could not bring the builders' instructions up to date", "err", err)
		case changed:
			yaml, instructions = out, true
		}
	}
	// shaped is a commit of the plan's shape; recordShape that the project is
	// in it once nothing more is to be written, or the commit is made.
	shaped, recordShape := false, false
	if reshape {
		out, changed, err := applyShape(yaml, w.p.Slug, shape)
		switch {
		case err != nil:
			log.Warn("orchestrator: could not give the project its plan's shape", "shape", shape.String(), "err", err)
		case changed:
			yaml, shaped, recordShape = out, true, true
		default:
			recordShape = true
		}
	}
	appsChanged := false
	if withApps {
		out, changed, front, err := w.appsFiles(ctx, yaml, apps)
		if err != nil {
			return err
		}
		if changed {
			yaml, appsChanged = out, true
		}
		for name, raw := range front {
			files[name], appsChanged = raw, true
		}
	}
	if instructions || shaped || (appsChanged && !bytes.Equal(yaml, file)) {
		files[shapeFile] = yaml
	}
	tools := false
	for name, raw := range staleBuilderTools(ctx, w.e.github, repo, branch, w.p, log) {
		files[name], tools = raw, true
	}
	if len(files) == 0 {
		// Up to date. (Where a process before this one committed them and
		// stopped, their release is not waited for: the builder stage's
		// wait for the builder to be ready is all.)
		if recordShape {
			return w.recordShape(ctx, shape)
		}
		return nil
	}
	message := instructionsMessage
	switch {
	case instructions || tools:
	case shaped:
		message = fmt.Sprintf("RAK: the %s plan's agents and hosting", plan.Name)
	default:
		message = appsMessage
	}
	if _, ok := files[shapeFile]; !ok {
		message += skipCI
	}
	var sha string
	refused, err := w.try(ctx, func() error {
		var err error
		sha, err = w.e.github.PutFiles(ctx, repo, branch, files, message)
		return err
	})
	if refused != nil || err != nil {
		if errors.Is(err, context.Canceled) {
			return err
		}
		log.Warn("orchestrator: could not commit the builders' instructions", "refused", refused, "err", err)
		return nil
	}
	if instructions || tools {
		if err := w.event(ctx, "Brought the builder's instructions and its code map up to date."); err != nil {
			return err
		}
	}
	if appsChanged {
		if err := w.appsEvent(ctx, apps); err != nil {
			return err
		}
	}
	// The builder's agents are new where the plan's agents are not the ones
	// the project was last written with.
	newAgents := false
	if recordShape {
		was, _ := plans.ParseShape(w.p.AppliedShape)
		newAgents = shaped && was.Agents != shape.Agents
		if err := w.recordShape(ctx, shape); err != nil {
			return err
		}
		if shaped {
			if err := w.event(ctx, "Gave the app its %s plan's builders and hosting.", plan.Name); err != nil {
				return err
			}
		}
	}
	if !instructions && !newAgents {
		// Only new instructions, or the plan's new agents, release the
		// builder's application: the app's section, where its apps or its
		// plan's hosting changed it, releases the app.
		return nil
	}
	return w.waitBuilderRelease(ctx, sha)
}

// staleBuilderTools are the builders' tools under .rak/ (and an engine app's
// copy of the engine's format) the repository does not have as the
// template has them now: path → what to write. One that cannot be read is
// logged and left.
func staleBuilderTools(ctx context.Context, gh githubapp.GitHub, repo, branch string, p store.Project, log *slog.Logger) map[string][]byte {
	want, err := builderFiles(p.Slug)
	if err != nil {
		log.Warn("orchestrator: the builders' tools", "err", err)
		want = nil
	}
	if p.Backend == store.BackendEngine {
		// An engine app's builders read the app.yaml format as the engine
		// has it now.
		format, err := engineFiles()
		if err != nil {
			log.Warn("orchestrator: the engine's format", "err", err)
		}
		for name, raw := range format {
			if want == nil {
				want = map[string][]byte{}
			}
			want[name] = raw
		}
	}
	names := make([]string, 0, len(want))
	for name := range want {
		names = append(names, name)
	}
	sort.Strings(names)
	stale := map[string][]byte{}
	for _, name := range names {
		cur, err := gh.File(ctx, repo, branch, name)
		if err != nil && !isNotFound(err) {
			log.Warn("orchestrator: could not read a builder's tool", "file", name, "err", err)
			continue
		}
		if !bytes.Equal(cur, want[name]) {
			stale[name] = want[name]
		}
	}
	return stale
}

// BuilderRefresh is what RefreshBuilderFiles committed: its commit, "" where
// the repository had them already, and the files it wrote.
type BuilderRefresh struct {
	Commit string
	Files  []string
}

// ErrNoBuilderApp is a project with no repository, or whose builders are
// no application of their own: its builders' instructions are its app's,
// and nothing refreshes them.
var ErrNoBuilderApp = errors.New("orchestrator: the project has no builder application of its own")

// RefreshBuilderFiles brings a project's builder instructions and tools to
// the template's outside a build, as the admin console asks for it: the
// commit refreshBuilders makes before a build (the builder's section of
// inframan.yaml, template.ApplyInstructions, and .rak/'s tools), on the
// default branch, and nothing of the project's apps or plan. Its push
// releases the builder's application where the section changed; it is not
// waited for. The caller sees that no build of the project is under way: a
// build makes this commit itself.
func RefreshBuilderFiles(ctx context.Context, gh githubapp.GitHub, branch string, p store.Project, log *slog.Logger) (BuilderRefresh, error) {
	if p.RepoFullName == "" || p.BuilderAppID == "" {
		return BuilderRefresh{}, ErrNoBuilderApp
	}
	log = log.With("project", p.ID, "repository", p.RepoFullName)
	file, err := gh.File(ctx, p.RepoFullName, branch, shapeFile)
	if err != nil {
		return BuilderRefresh{}, fmt.Errorf("read %s: %w", shapeFile, err)
	}
	files := map[string][]byte{}
	out, changed, err := applyInstructions(file, p.Slug)
	if err != nil {
		return BuilderRefresh{}, err
	}
	if changed {
		files[shapeFile] = out
	}
	for name, raw := range staleBuilderTools(ctx, gh, p.RepoFullName, branch, p, log) {
		files[name] = raw
	}
	if len(files) == 0 {
		return BuilderRefresh{}, nil
	}
	message := instructionsMessage
	if !changed {
		message += skipCI
	}
	sha, err := gh.PutFiles(ctx, p.RepoFullName, branch, files, message)
	if err != nil {
		return BuilderRefresh{}, fmt.Errorf("commit the builders' instructions: %w", err)
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	return BuilderRefresh{Commit: sha, Files: names}, nil
}

// recordShape records that the project's repository is in shape, its
// owner's plan's, as the plan sync records it (syncShape).
func (w *work) recordShape(ctx context.Context, shape plans.Shape) error {
	cur, err := w.e.store.Project(ctx, w.p.ID)
	if err != nil {
		return err
	}
	cur.AppliedShape = shape.String()
	if err := w.e.store.UpdateProject(ctx, cur); err != nil {
		return err
	}
	w.p.AppliedShape = cur.AppliedShape
	return nil
}

// isNotFound says err is GitHub's 404.
func isNotFound(err error) bool {
	var s interface{ HTTPStatus() int }
	return errors.As(err, &s) && s.HTTPStatus() == 404
}

// releaseEnded says a release's status is final.
func releaseEnded(status string) bool {
	return status == "succeeded" || status == "failed" || status == "superseded"
}

// waitBuilderRelease waits, for BuilderWait at most, for the builder's
// application to release sha. One that fails, or does not end in time, is
// said and passed over: the builder serving builds with what it had.
func (w *work) waitBuilderRelease(ctx context.Context, sha string) error {
	if w.p.BuilderAppID == "" {
		return nil
	}
	start := w.now()
	failed := 0
	for {
		rels, err := w.e.infra.Releases(ctx, w.p.BuilderAppID)
		if err != nil {
			if permanent(err) || readFailed(&failed, err) != nil {
				w.e.cfg.Log.Warn("orchestrator: could not read the builder's releases", "build", w.b.ID, "err", err)
				return nil
			}
		} else {
			failed = 0
			if rel, ok := releaseOf(rels, sha); ok && releaseEnded(rel.Status) {
				if rel.Status == "failed" {
					return w.event(ctx, "The builder's new instructions did not release, so it builds with the ones it had.")
				}
				return nil
			}
		}
		if w.now().Sub(start) >= w.e.cfg.BuilderWait {
			return w.event(ctx, "The builder's new instructions were not released within %s, so it builds with the ones it had.",
				minutes(w.e.cfg.BuilderWait))
		}
		if err := w.wait(ctx); err != nil {
			return err
		}
	}
}

package orchestrator

import (
	"bytes"
	"context"
	"errors"
	"sort"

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

// applyInstructions and builderFiles are the template's, which the tests
// replace.
var (
	applyInstructions = template.ApplyInstructions
	builderFiles      = template.BuilderFiles
	engineFiles       = template.EngineFiles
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
	// The repository's inframan.yaml, and the file as the commit writes it.
	var file, yaml []byte
	if w.p.BuilderAppID != "" || len(apps) > 0 {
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
	if instructions || (appsChanged && !bytes.Equal(yaml, file)) {
		files[shapeFile] = yaml
	}
	want, err := builderFiles(w.p.Slug)
	if err != nil {
		log.Warn("orchestrator: the builders' tools", "err", err)
		want = nil
	}
	if w.p.Backend == store.BackendEngine {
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
	tools := false
	for _, name := range names {
		cur, err := w.e.github.File(ctx, repo, branch, name)
		if err != nil && !isNotFound(err) {
			log.Warn("orchestrator: could not read a builder's tool", "file", name, "err", err)
			continue
		}
		if !bytes.Equal(cur, want[name]) {
			files[name], tools = want[name], true
		}
	}
	if len(files) == 0 {
		// Up to date. (Where a process before this one committed them and
		// stopped, their release is not waited for: the builder stage's
		// wait for the builder to be ready is all.)
		return nil
	}
	message := instructionsMessage
	if !instructions && !tools {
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
	if !instructions {
		// Only new instructions release the builder's application: the
		// app's section, where its apps changed it, releases the app.
		return nil
	}
	return w.waitBuilderRelease(ctx, sha)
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

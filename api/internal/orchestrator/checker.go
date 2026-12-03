package orchestrator

import (
	"bytes"
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/og-inframan/rak/api/internal/inframan"
	"github.com/og-inframan/rak/api/internal/store"
	"github.com/og-inframan/rak/api/internal/template"
)

// RAK's checker (docs/plans/haiku-checker.md): the agent checker-<slug> of a
// project's builder application, which checks what a build just released
// (check.go) and investigates a reported bug (investigate.go). It is not in
// the template: its egress is the app's own addresses, which only a release
// gives, so RAK writes it into the repository's inframan.yaml when it first
// needs it, and again when the app has more addresses (an app of the
// project given its own): one commit, with the builders' tools of .rak/ the
// template has now (.rak/engine.sh, which it boots the app with) and the
// tools of RAK's MCP server the builders' agents lack of the template's
// (rak_engine_binary, which .rak/engine.sh fetches the engine with), which
// releases the builder application alone, waited for.

// applyChecker is the template's, which the tests replace.
var applyChecker = template.ApplyChecker

// checkerMessage is the commit's message.
const checkerMessage = "RAK: the checker, and the builders' tools"

// appHosts are the addresses of the project's apps, its main one first.
func appHosts(app inframan.Application) []string {
	var out []string
	if h := webHost(app); h != "" {
		out = append(out, h)
	}
	var more []string
	for _, h := range webHosts(app) {
		if h != "" && h != webHost(app) {
			more = append(more, h)
		}
	}
	sort.Strings(more)
	return append(out, more...)
}

// checkerReady is the checker of project p, its egress the app's addresses
// as they are now: its service's ID; or why there is none to run ("" and a
// sentence), which nothing waits on. wait is a poll of whoever waits for it
// (a build's, renewing its lease), and say tells them a line of what it does.
func (e *Engine) checkerReady(ctx context.Context, p store.Project, wait func(context.Context) error,
	say func(string) error) (service, why string, err error) {
	return e.prepareChecker(ctx, p, true, wait, say)
}

// prepareChecker can release the same checker before the project has a live address.
func (e *Engine) prepareChecker(ctx context.Context, p store.Project, requireAddress bool,
	wait func(context.Context) error, say func(string) error) (service, why string, err error) {
	if p.BuilderAppID == "" || p.RepoFullName == "" {
		return "", "its builders are not an application of their own", nil
	}
	log := e.cfg.Log.With("project", p.ID, "repository", p.RepoFullName)
	var hosts []string
	if p.AppID != "" {
		app, err := e.infra.Application(ctx, p.AppID)
		if err != nil {
			if permanent(err) {
				return "", "Inframan could not read the app: " + cause(err), nil
			}
			return "", "", err
		}
		hosts = appHosts(app)
	}
	if requireAddress && len(hosts) == 0 {
		return "", "the app has no address yet", nil
	}
	repo, branch := p.RepoFullName, e.cfg.Branch
	file, err := e.github.File(ctx, repo, branch, shapeFile)
	if err != nil {
		if isNotFound(err) {
			return "", "the repository has no inframan.yaml", nil
		}
		return "", "", err
	}
	// The checker, and the builders' tools of RAK's MCP server they lack
	// (rak_engine_binary, which .rak/engine.sh fetches the engine with),
	// which ApplyChecker gives them in the same commit.
	out, changed, err := applyChecker(file, p.Slug, hosts)
	if err != nil {
		log.Warn("orchestrator: could not give the project its checker", "err", err)
		return "", "its inframan.yaml could not be given the checker", nil
	}
	files := staleBuilderTools(ctx, e.github, repo, branch, p, log)
	if changed {
		files[shapeFile] = out
	}
	if len(files) > 0 && !changed {
		if _, err := e.github.PutFiles(ctx, repo, branch, files, checkerMessage+skipCI); err != nil {
			return "", "", fmt.Errorf("commit the checker: %w", err)
		}
	}
	if changed {
		said := "RAK gave the app's checker its addresses, and waits for its release."
		if len(hosts) == 0 {
			said = "RAK prepared the app's checker and waits for its release."
		}
		if tools, toolsChanged, terr := applyBuilderTools(file, p.Slug); terr == nil && toolsChanged && bytes.Equal(tools, out) {
			// The checker was as it is: the builders' tools alone.
			missing, _ := builderToolsMissing(file, p.Slug)
			said = fmt.Sprintf("RAK gave the builders %s, and waits for their release.", toolWords(missing))
		}
		sha, released, err := e.releaseBuilders(ctx, p, files, checkerMessage, said, wait, say)
		switch {
		case err != nil && sha == "":
			return "", "", fmt.Errorf("commit the checker: %w", err)
		case err != nil:
			return "", "", err
		case !released:
			return "", "the checker's release did not come", nil
		}
	}
	builders, err := e.infra.Application(ctx, p.BuilderAppID)
	if err != nil {
		if permanent(err) {
			return "", "Inframan could not read the builders: " + cause(err), nil
		}
		return "", "", err
	}
	for _, s := range builders.Services {
		if s.Type == "agent" && s.Name == template.CheckerAgent(p.Slug) {
			return s.ID, "", nil
		}
	}
	return "", "Inframan has no checker of the app yet", nil
}

// releaseBuilders commits files, the builders' section of inframan.yaml
// among them, to the project's repository with message, says said, and
// waits for the builder application to release the commit (waitRelease):
// released false where it failed or did not come in time. sha is "" where
// GitHub did not take the commit, err why.
func (e *Engine) releaseBuilders(ctx context.Context, p store.Project, files map[string][]byte, message, said string,
	wait func(context.Context) error, say func(string) error) (sha string, released bool, err error) {
	sha, err = e.github.PutFiles(ctx, p.RepoFullName, e.cfg.Branch, files, message)
	if err != nil {
		return "", false, err
	}
	if err := say(said); err != nil {
		return sha, false, err
	}
	released, err = e.waitRelease(ctx, p.BuilderAppID, sha, wait)
	return sha, released, err
}

// waitRelease waits, for BuilderWait at most, for appID to release sha: ok
// once it has, false once it failed or did not come in time.
func (e *Engine) waitRelease(ctx context.Context, appID, sha string, wait func(context.Context) error) (bool, error) {
	start := e.cfg.Now()
	failed := 0
	for {
		rels, err := e.infra.Releases(ctx, appID)
		if err != nil {
			if permanent(err) || readFailed(&failed, err) != nil {
				return false, nil
			}
		} else {
			failed = 0
			if rel, ok := releaseOf(rels, sha); ok && releaseEnded(rel.Status) {
				return rel.Status == "succeeded", nil
			}
		}
		if e.cfg.Now().Sub(start) >= e.cfg.BuilderWait {
			return false, nil
		}
		if err := wait(ctx); err != nil {
			return false, err
		}
	}
}

// startAgentRun starts a run of service with input, which ends with marker,
// or finds the one started with marker already (a worker that stopped
// between starting it and keeping it).
func (e *Engine) startAgentRun(ctx context.Context, service, input, marker string) (inframan.Run, error) {
	if finder, ok := e.infra.(RunFinder); ok {
		run, found, err := finder.FindRun(ctx, service, marker)
		if err != nil {
			return inframan.Run{}, err
		}
		if found {
			e.remember(run.ID, service)
			return run, nil
		}
	}
	run, err := e.infra.RunAgent(ctx, service, strings.TrimSpace(input)+"\n\n"+marker)
	if err != nil {
		return inframan.Run{}, err
	}
	e.remember(run.ID, service)
	return run, nil
}

// remember tells a platform that needs it whose agent a run is.
func (e *Engine) remember(runID, service string) {
	if o, ok := e.infra.(runOwner); ok {
		o.RememberRun(runID, service)
	}
}

// followAgentRun waits for run runID of service to end, wait between looks.
func (e *Engine) followAgentRun(ctx context.Context, runID, service string, wait func(context.Context) error) (inframan.Run, error) {
	e.remember(runID, service)
	failed := 0
	for {
		run, err := e.infra.AgentRun(ctx, runID)
		switch {
		case err != nil && permanent(err):
			return inframan.Run{ID: runID, Status: inframan.RunFailed, Error: cause(err)}, nil
		case err != nil:
			if lerr := readFailed(&failed, err); lerr != nil {
				return inframan.Run{}, lerr
			}
		default:
			failed = 0
			if run.Status.Finished() {
				if run.ID == "" {
					run.ID = runID
				}
				return run, nil
			}
		}
		if err := wait(ctx); err != nil {
			return inframan.Run{}, err
		}
	}
}

// appBackendWords is the app's server in words, for the checker's input.
func appBackendWords(p store.Project) string {
	switch p.Backend {
	case store.BackendEngine:
		return "rak-engine, which runs backend/app.yaml (boot it in your run with `sh .rak/engine.sh start`); /admin and " +
			"every path under it are its admin, so a page of the app's own there never shows, and the fix moves it under " +
			"/owner/ or makes the admin show it (.rak/engine.md's The admin)"
	case store.BackendGo:
		return "a Go server (backend/)"
	}
	return "none: the app is its frontend alone"
}

// addressesWords is the app's addresses, a line each.
func addressesWords(hosts []string) string {
	var b strings.Builder
	for i, h := range hosts {
		if i == 0 {
			fmt.Fprintf(&b, "- https://%s (the app)\n", h)
			continue
		}
		fmt.Fprintf(&b, "- https://%s\n", h)
	}
	return strings.TrimRight(b.String(), "\n")
}

package orchestrator

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/og-inframan/rak/api/internal/store"
	"github.com/og-inframan/rak/api/internal/template"
)

// A project's builders call RAK's MCP server for their tasks
// (rak_next_task), and an engine app's builders for the engine's tools:
// rak_engine_binary among them, which .rak/engine.sh fetches the engine with
// to run the app in their run. The Inframan agent gateway lets an agent call
// only what its inframan.yaml lists, read from the release that serves, and
// the template's list has grown since most projects were made. So before a
// builder's run starts, and before a steps run is handed its next task (a
// step, a change or a fix), RAK gives the builders what their list lacks of
// the template's (template.ApplyBuilderTools), in a commit that releases
// the builder application alone, and waits for that release as it waits
// for the checker's (releaseBuilders): a run going on can call what a
// release lists once it is out. Where nothing is missing it is one read of
// the file, and nothing written. Nothing of it holds a build: what cannot
// be read, written or released is logged or said, and the run goes on with
// the tools it has.

// builderToolsMessage is the commit's message.
const builderToolsMessage = "RAK: the builders' tools"

// builderToolsReady gives project p's builders the tools of RAK's MCP server
// their inframan.yaml lacks of the template's, and waits for the builder
// application's release of them. lacking is what the agent named (the one
// a run is of) is left without, as far as RAK can say: nil where its
// serving release has them all, or the file cannot be read. wait is a poll
// of whoever waits (a build's, renewing its lease), and say tells them a
// line of what it does.
func (e *Engine) builderToolsReady(ctx context.Context, p store.Project, agent string, wait func(context.Context) error,
	say func(string) error) (lacking []string, err error) {
	if p.BuilderAppID == "" || p.RepoFullName == "" {
		// A builder that is a service of the app's, from before: its
		// tools are its own.
		return nil, nil
	}
	log := e.cfg.Log.With("project", p.ID, "repository", p.RepoFullName)
	file, err := e.github.File(ctx, p.RepoFullName, e.cfg.Branch, shapeFile)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if !isNotFound(err) {
			log.Warn("orchestrator: could not read inframan.yaml to give the builders their tools", "err", err)
		}
		return nil, nil
	}
	missing, err := builderToolsMissing(file, p.Slug)
	if err != nil {
		log.Warn("orchestrator: could not read the builders' tools in inframan.yaml", "err", err)
		return nil, nil
	}
	if len(missing) == 0 {
		return nil, nil
	}
	lacking = missing[agent]
	out, changed, err := applyBuilderTools(file, p.Slug)
	if err != nil || !changed {
		log.Warn("orchestrator: could not give the builders their tools", "missing", missing, "err", err)
		return lacking, nil
	}
	words := toolWords(missing)
	sha, released, err := e.releaseBuilders(ctx, p, map[string][]byte{shapeFile: out}, builderToolsMessage,
		fmt.Sprintf("RAK gave the builders %s, and waits for their release.", words), wait, say)
	switch {
	case err != nil && sha == "":
		if ctx.Err() != nil {
			return lacking, ctx.Err()
		}
		log.Warn("orchestrator: could not commit the builders' tools", "err", err)
		return lacking, nil
	case err != nil:
		return lacking, err
	case !released:
		them := "it"
		if strings.Contains(words, " and ") {
			them = "them"
		}
		return lacking, say(fmt.Sprintf("The builders' release of %s did not come, so they go on without %s.", words, them))
	}
	return nil, nil
}

// toolWords are the tools of RAK's MCP server missing names, once each, as
// a builder calls them ("rak_engine_binary").
func toolWords(missing map[string][]string) string {
	// The agent missing most first, each one's in the template's order.
	agents := make([]string, 0, len(missing))
	for a := range missing {
		agents = append(agents, a)
	}
	sort.Slice(agents, func(i, j int) bool {
		if len(missing[agents[i]]) != len(missing[agents[j]]) {
			return len(missing[agents[i]]) > len(missing[agents[j]])
		}
		return agents[i] < agents[j]
	})
	var names []string
	for _, a := range agents {
		for _, n := range missing[a] {
			if n = "rak_" + n; !slices.Contains(names, n) {
				names = append(names, n)
			}
		}
	}
	switch len(names) {
	case 0:
		return "their tools"
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// agentName is the name of the agent the build runs (agentService): its
// steps agent, or its first builder.
func (w *work) agentName() string {
	if w.p.StepsServiceID != "" && w.agentService() == w.p.StepsServiceID {
		return template.StepsAgent(w.p.Slug)
	}
	return template.BuilderAgent(w.p.Slug)
}

// builderTools gives the builders the tools of RAK's MCP server they lack
// (builderToolsReady), before the build's run starts or is handed its next
// task: what its agent is left without.
func (w *work) builderTools(ctx context.Context) ([]string, error) {
	return w.e.builderToolsReady(ctx, w.p, w.agentName(), w.wait, func(line string) error { return w.event(ctx, "%s", line) })
}

// toolsBeforeTask gives the builders their tools before the steps run is
// handed next, its next task ("" for none: the run ends).
func (w *work) toolsBeforeTask(ctx context.Context, next store.BuildTask) error {
	if next == "" {
		return nil
	}
	_, err := w.builderTools(ctx)
	return err
}

// The run input's word of an engine its run cannot run.
const (
	noEngineBinary = "RAK's tools cannot hand this run the engine (your tools of RAK's MCP server lack rak_engine_binary), " +
		"so `sh .rak/engine.sh` cannot run the app here: do not try it. Test with `sh .rak/tc.sh check` instead."
	notAnEngineApp = "The app's server is not rak-engine, so `sh .rak/engine.sh` cannot run it in your run: do not try it. " +
		"Reproduce on the live app, and test with `sh .rak/tc.sh check`."
)

// engineNote is what the run's input, input, says of the engine where its
// run cannot run it ("" where it can, or nothing asks it to): an engine
// app's (or a move's) whose agent lacks rak_engine_binary, lacking being
// what it lacks; or one whose server is not the engine, where input names
// .rak/engine.sh.
func (w *work) engineNote(input string, lacking []string) string {
	engine := w.p.Backend == store.BackendEngine || w.moving()
	switch {
	case engine && slices.Contains(lacking, template.EngineBinaryTool):
		return noEngineBinary
	case !engine && strings.Contains(input, ".rak/engine.sh"):
		return notAnEngineApp
	}
	return ""
}

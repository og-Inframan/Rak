package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/og-inframan/rak/api/internal/engine"
	"github.com/og-inframan/rak/api/internal/store"
	"github.com/og-inframan/rak/api/internal/template"
)

// The engine's tools (docs/plans/engine-switch.md): an engine app's
// builders check its backend/app.yaml (rak_check_app_yaml) and make the
// typed client the UI calls the server through (rak_engine_client), both
// through RAK's engine service's tools. They are listed only to the
// builders of an app whose server is rak-engine, and served to them alone.

// EngineTools is rak-engine's tools, as engine.Tools serves them.
type EngineTools interface {
	Check(ctx context.Context, appYAML string) ([]engine.Problem, error)
	Client(ctx context.Context, appYAML string) (string, []engine.Problem, error)
}

// maxAppYAMLChars is the most of an app.yaml the tools' schema takes: a
// request carries 1 MiB at most.
const maxAppYAMLChars = 900000

const appYAMLSchema = `{"type":"object","properties":{
"app_yaml":{"type":"string","minLength":1,"maxLength":900000,"description":"The whole of backend/app.yaml, as the file is now."}},
"required":["app_yaml"],"additionalProperties":false}`

// engineTools are an engine app's builders' tools beside next_task.
var engineTools = []tool{
	{
		Name: "check_app_yaml",
		Description: "Checks the app's backend/app.yaml as rak-engine runs it: send the whole file as app_yaml. It answers ok, or " +
			"each problem: where (a path such as collections.orders.fields.total) and what is wrong, in a sentence. Call it " +
			"before every commit that changes the file, and again after each fix, until it answers ok: the app's image is built " +
			"only from a file it passes.",
		InputSchema: json.RawMessage(appYAMLSchema),
	},
	{
		Name: "engine_client",
		Description: "Makes the typed TypeScript client of the app's backend from its backend/app.yaml (send the whole file as " +
			"app_yaml): the one way the UI calls the server. `sh .rak/client.sh` calls this tool with backend/app.yaml and writes " +
			"its client to " + template.EngineClientPath + " as it comes: run that rather than writing the client out, and run it " +
			"again whenever a collection, field, flow, action, view, report or export is added, renamed or taken out. Never edit " +
			"the client by hand. A file the engine refuses is answered with its problems instead.",
		InputSchema: json.RawMessage(appYAMLSchema),
	},
}

// isEngineTool says a tool is one of the engine's.
func isEngineTool(t tool) bool {
	for _, e := range engineTools {
		if e.Name == t.Name {
			return true
		}
	}
	return false
}

// The engine tools' refusals.
const (
	NotAnEngineAppsBuilders = "rak_check_app_yaml and rak_engine_client are the builders' tools of an app whose server is " +
		"rak-engine: RAK's builders of such an app call them, and no one else."
	NotAnEngineApp = "This app's server is not rak-engine, so it has no backend/app.yaml to check or make a client of."
	noEngineTools  = "RAK's engine tools are not set up here, so the file cannot be checked now. Commit nothing that " +
		"changes backend/app.yaml until they are."
	engineUnreachable = "RAK could not reach the engine's tools just now. Try again in a moment."
	engineTooLarge    = "backend/app.yaml is more than the engine's tools take (900 KiB, its newlines and quotes " +
		"counted twice): an app's file is far smaller, so look for what was repeated or pasted into it."
)

// servesEngineTools says the engine's tools are a project's builders': its
// server is rak-engine, or it has a Go backend that is moving onto it now
// (a move queued or running), whose builder writes its app.yaml and client.
func (s *server) servesEngineTools(ctx context.Context, p store.Project) bool {
	switch p.Backend {
	case store.BackendEngine:
		return true
	case store.BackendGo:
		return s.moving(ctx, p.ID)
	}
	return false
}

// moving says the project has a move onto the engine queued or running. A
// store that keeps no moves, or that cannot say now, says no.
func (s *server) moving(ctx context.Context, projectID string) bool {
	moves, ok := s.store.(store.EngineMigrations)
	if !ok {
		return false
	}
	latest, err := moves.LatestEngineMigrations(ctx, []string{projectID})
	if err != nil {
		s.log.Warn("mcp: the project's move could not be read; its builders are listed without the engine's tools", "project", projectID, "err", err)
		return false
	}
	m, ok := latest[projectID]
	return ok && !m.State.Ended()
}

// engineApp says the app of slug's builders are listed the engine's tools.
// A project that cannot be read now is listed without them.
func (s *server) engineApp(ctx context.Context, slug string) bool {
	if s.opts.EngineTools == nil {
		return false
	}
	p, err := s.store.ProjectBySlug(ctx, slug)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			s.log.Warn("mcp: the builder's project could not be read; it is listed without the engine's tools", "slug", slug, "err", err)
		}
		return false
	}
	return s.servesEngineTools(ctx, p)
}

// engineTool answers a builder of slug's call of one of the engine's tools.
func (s *server) engineTool(ctx context.Context, slug string, t tool, raw json.RawMessage) map[string]any {
	args := map[string]any{}
	if trimmed := bytes.TrimSpace(raw); len(trimmed) > 0 && string(trimmed) != "null" {
		if json.Unmarshal(raw, &args) != nil {
			return refusal("The tool's arguments are not a JSON object.")
		}
	}
	if why := unexpected(args, "app_yaml"); why != "" {
		return refusal(why)
	}
	appYAML, ok := args["app_yaml"].(string)
	switch {
	case !ok || strings.TrimSpace(appYAML) == "":
		return refusal("app_yaml is required: the whole of backend/app.yaml, as text.")
	case len(appYAML) > maxAppYAMLChars:
		return refusal("app_yaml is over 900,000 characters, more than the engine's tools take.")
	}
	p, err := s.store.ProjectBySlug(ctx, slug)
	if errors.Is(err, store.ErrNotFound) {
		return refusal("RAK has no project of this app.")
	}
	if err != nil {
		s.log.Error("mcp: the builder's project could not be read", "slug", slug, "err", err)
		return refusal(unreadable)
	}
	if !s.servesEngineTools(ctx, p) {
		return refusal(NotAnEngineApp)
	}
	if s.opts.EngineTools == nil {
		return refusal(noEngineTools)
	}
	switch t.Name {
	case "check_app_yaml":
		problems, err := s.opts.EngineTools.Check(ctx, appYAML)
		if errors.Is(err, engine.ErrTooLarge) {
			return refusal(engineTooLarge)
		}
		if err != nil {
			s.log.Warn("mcp: the engine's check", "project", p.ID, "err", err)
			return refusal(engineUnreachable)
		}
		out := map[string]any{"ok": len(problems) == 0, "problems": problemsOf(problems)}
		if len(problems) == 0 {
			out["next"] = "The engine runs the file as it is: commit it."
		} else {
			out["next"] = "Fix each problem, then check the whole file again."
		}
		return result(out)
	case "engine_client":
		client, problems, err := s.opts.EngineTools.Client(ctx, appYAML)
		if errors.Is(err, engine.ErrTooLarge) {
			return refusal(engineTooLarge)
		}
		if err != nil {
			s.log.Warn("mcp: the engine's client", "project", p.ID, "err", err)
			return refusal(engineUnreachable)
		}
		if len(problems) > 0 {
			lines := []string{"The engine makes no client of this app.yaml: fix each problem, then ask again."}
			for _, pr := range problems {
				lines = append(lines, "- "+pr.String())
			}
			return refusal(strings.Join(lines, "\n"))
		}
		return result(map[string]any{"path": template.EngineClientPath, "client": client,
			"next": "Write client to " + template.EngineClientPath + " as it is, replacing what is there: `sh .rak/client.sh` " +
				"does it for you, without typing it out."})
	}
	return refusal("Unknown tool: " + cleanName(t.Name))
}

// problemsOf is the problems as the tool answers them: never null.
func problemsOf(ps []engine.Problem) []engine.Problem {
	if ps == nil {
		return []engine.Problem{}
	}
	return ps
}

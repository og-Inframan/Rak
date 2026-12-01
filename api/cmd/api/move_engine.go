package main

import (
	"context"
	"errors"

	"github.com/og-inframan/rak/api/internal/engine"
	"github.com/og-inframan/rak/api/internal/orchestrator"
	"github.com/og-inframan/rak/api/internal/template"
)

// moveEngine is what a move onto rak-engine is made with
// (orchestrator.MoveEngine): the engine image RAK's engine service serves,
// its tools' check and format, and the engine form's Dockerfile.
type moveEngine struct {
	images *engine.Images
	tools  *engine.Tools
}

var _ orchestrator.MoveEngine = moveEngine{}

// errNoEngineTools is a move asked of an api with no ENGINE_TOOLS_URL.
var errNoEngineTools = errors.New("RAK's api has no engine tools to move with (ENGINE_TOOLS_URL is not set)")

func (m moveEngine) Image(ctx context.Context) (string, error) { return m.images.Image(ctx) }

func (m moveEngine) Format(ctx context.Context) (string, error) {
	if m.tools == nil {
		return "", errNoEngineTools
	}
	return m.tools.Format(ctx)
}

func (m moveEngine) Check(ctx context.Context, appYAML string) ([]orchestrator.EngineProblem, error) {
	if m.tools == nil {
		return nil, errNoEngineTools
	}
	found, err := m.tools.Check(ctx, appYAML)
	if err != nil {
		return nil, err
	}
	out := make([]orchestrator.EngineProblem, 0, len(found))
	for _, p := range found {
		out = append(out, orchestrator.EngineProblem{Path: p.Path, Message: p.Message})
	}
	return out, nil
}

func (m moveEngine) Dockerfile(image string, withImport bool) ([]byte, error) {
	if withImport {
		return template.EngineDockerfileImporting(image)
	}
	return template.EngineDockerfile(image)
}

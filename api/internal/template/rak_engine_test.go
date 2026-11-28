package template

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/og-inframan/rak/api/internal/engine"
)

// RAK's own engine service (docs/plans/engine-switch.md): the image every
// new app's server is built FROM, which runs the engine's tools itself, with
// no domain, and which the mcp server, whose builders' tools call it, is
// connected to. The api finds it by the names engine.ImageOptions defaults
// to, so the two are held alike here.
func TestRAKsEngineService(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(repoRoot, "inframan.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Application string `yaml:"application"`
		Services    map[string]*struct {
			Type            string            `yaml:"type"`
			RolloutStrategy string            `yaml:"rollout_strategy"`
			Path            string            `yaml:"path"`
			Port            int               `yaml:"port"`
			StartCommand    string            `yaml:"start_command"`
			AutoDomain      *bool             `yaml:"auto_domain"`
			Domain          string            `yaml:"domain"`
			Domains         []any             `yaml:"domains"`
			Scaling         map[string]any    `yaml:"scaling"`
			Resources       map[string]string `yaml:"resources"`
			Network         map[string]any    `yaml:"network"`
			Build           map[string]any    `yaml:"build"`
			Env             map[string]string `yaml:"env"`
			Connections     map[string]string `yaml:"connections"`
			Secrets         map[string]string `yaml:"secrets"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	names := engine.NewImages(nil, engine.ImageOptions{}).Names()
	if m.Application != names.Application {
		t.Fatalf("RAK's application is %q; the api looks for its engine in %q", m.Application, names.Application)
	}
	e, ok := m.Services[names.Service]
	if !ok {
		t.Fatalf("RAK's inframan.yaml has no service %q, where the api reads the engine's image", names.Service)
	}
	// No start command: Inframan runs one through /bin/sh, which the
	// engine's distroless image has none of. Its image's own is tools.
	if e.Type != "web" || e.Path != "engine" || e.Port != 8080 || e.StartCommand != "" ||
		e.Build["method"] != "docker" || e.Build["dockerfile"] != "./Dockerfile.tools" {
		t.Errorf("the engine service is %+v", e)
	}
	if e.Scaling["type"] != "off" || e.Scaling["min_replicas"] != 1 {
		t.Errorf("the engine service scales %v: one replica, always", e.Scaling)
	}
	if e.AutoDomain != nil || e.Domain != "" || len(e.Domains) > 0 {
		t.Error("the engine service has an address outside the cluster: only the mcp server calls it")
	}
	if len(e.Env) > 0 || len(e.Connections) > 0 || len(e.Secrets) > 0 {
		t.Error("the engine's tools are given settings: they read a file and answer, and need none")
	}
	if e.Resources["memory_limit"] == "" || e.Resources["cpu_limit"] == "" {
		t.Errorf("the engine service's resources: %v", e.Resources)
	}
	for _, probe := range []string{"readiness_probe", "liveness_probe"} {
		p, _ := e.Network[probe].(map[string]any)
		if p["path"] != "/healthz" {
			t.Errorf("the engine service's %s is %v", probe, e.Network[probe])
		}
	}
	if e.RolloutStrategy != m.Services["mcp"].RolloutStrategy {
		t.Errorf("the engine service rolls out %q, RAK's other services %q", e.RolloutStrategy, m.Services["mcp"].RolloutStrategy)
	}
	if got := m.Services["mcp"].Connections["ENGINE_TOOLS_URL"]; got != "service/rak/"+names.Service {
		t.Errorf("the mcp server's ENGINE_TOOLS_URL is %q", got)
	}
}

// The engine service's image is the engine's own (engine/Dockerfile) but
// for its command, tools: Inframan runs a start command through /bin/sh,
// which the engine's distroless image has none of. Every line of
// Dockerfile.tools but its comments is the engine's Dockerfile's, CMD
// ["serve"] written CMD ["tools"]; and the image apps are built FROM is
// that one, each app's Dockerfile saying serve itself.
func TestRAKsEngineServiceCanStart(t *testing.T) {
	read := func(name string) string {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(repoRoot, "engine", name))
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	// code is a Dockerfile's lines but its comments (its syntax line kept).
	code := func(raw string) string {
		var out []string
		for _, line := range strings.Split(raw, "\n") {
			if strings.HasPrefix(line, "#") && !strings.HasPrefix(line, "# syntax=") {
				continue
			}
			out = append(out, line)
		}
		return strings.Join(out, "\n")
	}
	engineDF, toolsDF := read("Dockerfile"), read("Dockerfile.tools")
	if strings.Count(engineDF, `CMD ["serve"]`) != 1 {
		t.Fatal(`the engine's Dockerfile no longer says CMD ["serve"] once: write Dockerfile.tools again from it`)
	}
	if want := strings.Replace(code(engineDF), `CMD ["serve"]`, `CMD ["tools"]`, 1); code(toolsDF) != want {
		t.Fatal("engine/Dockerfile.tools is not engine/Dockerfile with CMD [\"tools\"]: copy it again")
	}
	if !strings.HasPrefix(toolsDF, "# syntax=") {
		t.Error("Dockerfile.tools does not begin with its syntax line")
	}
	// The app's image says serve, so it never runs the tools.
	docker := string(must(EngineDockerfile("example.com/rak/engine:1@sha256:" + strings.Repeat("a", 64))))
	if !regexp.MustCompile(`(?m)^CMD \["serve"\]$`).MatchString(docker) {
		t.Error("an app's Dockerfile does not say its command, serve")
	}
}

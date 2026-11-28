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
	if e.Type != "web" || e.Path != "engine" || e.Port != 8080 || e.StartCommand != "exec /rak-engine tools" ||
		e.Build["method"] != "docker" || e.Build["dockerfile"] != "./Dockerfile" {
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

// The engine service's start command runs through a shell (Inframan renders
// one as /bin/sh -c), so the engine's image must have one. A distroless or
// scratch image has none, and the service would never start. Where the
// engine's Dockerfile is beside RAK's, its last image is held to that.
func TestRAKsEngineServiceCanStart(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(repoRoot, "engine", "Dockerfile"))
	if os.IsNotExist(err) {
		t.Skip("the engine's Dockerfile is not in this tree")
	}
	if err != nil {
		t.Fatal(err)
	}
	froms := regexp.MustCompile(`(?mi)^FROM\s+(\S+)`).FindAllStringSubmatch(string(raw), -1)
	if len(froms) == 0 {
		t.Fatal("the engine's Dockerfile has no FROM")
	}
	last := froms[len(froms)-1][1]
	manifest, err := os.ReadFile(filepath.Join(repoRoot, "inframan.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	startsWithShell := regexp.MustCompile(`(?m)^    start_command: exec /rak-engine tools$`).Match(manifest)
	if startsWithShell && (strings.Contains(last, "distroless") || last == "scratch") {
		t.Fatalf("the engine service starts with start_command, which runs /bin/sh -c, but its image is %s, which has "+
			"no shell: give the engine's image a way to run its tools with no start command, or a shell", last)
	}
}

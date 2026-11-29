package template

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"gopkg.in/yaml.v3"
)

// RAK's Android service (docs/plans/android-app.md): a web service of RAK's
// own inframan.yaml with no address outside the cluster (only the api calls
// it), scaled to zero while idle and to one copy at most, released by a push
// to android/ alone, and the api connected to it as ANDROID_URL.
func TestRAKsAndroidService(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(repoRoot, "inframan.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Services map[string]*struct {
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
	a, ok := m.Services["android"]
	if !ok {
		t.Fatal("RAK's inframan.yaml has no android service")
	}
	if a.Type != "web" || a.Path != "android" || a.Port != 8080 || a.StartCommand != "" {
		t.Errorf("the android service is %s at %s:%d, started with %q", a.Type, a.Path, a.Port, a.StartCommand)
	}
	if a.AutoDomain != nil || a.Domain != "" || len(a.Domains) > 0 {
		t.Error("the android service has an address outside the cluster: only the api calls it")
	}
	// Scaled to zero while idle, one copy at most, one request a copy: the
	// service builds one app at a time.
	if want := map[string]any{"type": "concurrency", "min_replicas": 0, "max_replicas": 1, "target": 1}; !reflect.DeepEqual(a.Scaling, want) {
		t.Errorf("the android service scales %v, not %v", a.Scaling, want)
	}
	// concurrency is Knative's: a release of a service of it is refused on an
	// infrastructure without the Knative app. The api's RAK_KNATIVE_READY is
	// RAK's word that Prod runs it (TestRAKsPlannersAreThePlans holds it
	// true), and a scale-to-zero plan's apps are given it on its word.
	if got := m.Services["api"].Env["RAK_KNATIVE_READY"]; got != "true" {
		t.Errorf("the android service scales by concurrency, and RAK_KNATIVE_READY is %q", got)
	}
	for k := range a.Scaling {
		if k != "type" && k != "min_replicas" && k != "max_replicas" && k != "target" {
			t.Errorf("concurrency scaling has no %s", k)
		}
	}
	if a.Resources["memory_request"] != "1536Mi" || a.Resources["memory_limit"] != "3Gi" || a.Resources["cpu_request"] != "500m" {
		t.Errorf("the android service's resources: %v", a.Resources)
	}
	for _, probe := range []string{"readiness_probe", "liveness_probe"} {
		p, _ := a.Network[probe].(map[string]any)
		if p["path"] != "/healthz" {
			t.Errorf("the android service's %s is %v", probe, a.Network[probe])
		}
	}
	if a.Build["method"] != "docker" || a.Build["dockerfile"] != "./Dockerfile" ||
		!reflect.DeepEqual(a.Build["watch_paths"], []any{"android"}) {
		t.Errorf("the android service is built %v: from android/, released by a push there alone", a.Build)
	}
	if len(a.Env) > 0 || len(a.Connections) > 0 || len(a.Secrets) > 0 {
		t.Error("the android service is given settings: it is given what it builds, and keeps nothing")
	}
	if got := m.Services["api"].Connections["ANDROID_URL"]; got != "service/rak/android" {
		t.Errorf("the api's ANDROID_URL is %q", got)
	}
	// No other service connects to it, and it to none: the api alone asks it.
	for name, s := range m.Services {
		for k, v := range s.Connections {
			if v == "service/rak/android" && name != "api" {
				t.Errorf("%s connects to the android service as %s", name, k)
			}
		}
	}
}

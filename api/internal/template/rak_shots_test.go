package template

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// RAK's picture taker (shots/, docs/plans/whatsapp.md): the service the
// WhatsApp bot's designs are drawn by. It has no address outside the
// cluster, scales to zero between pictures, takes two at once in its one
// replica, is released for its own files alone, and the api is connected
// to it.
func TestRAKsShotsService(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(repoRoot, "inframan.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Services map[string]*struct {
			Type        string            `yaml:"type"`
			Path        string            `yaml:"path"`
			Port        int               `yaml:"port"`
			AutoDomain  *bool             `yaml:"auto_domain"`
			Domain      string            `yaml:"domain"`
			Domains     []any             `yaml:"domains"`
			Scaling     map[string]any    `yaml:"scaling"`
			Resources   map[string]string `yaml:"resources"`
			Network     map[string]any    `yaml:"network"`
			Build       map[string]any    `yaml:"build"`
			Connections map[string]string `yaml:"connections"`
			Secrets     map[string]string `yaml:"secrets"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	s := m.Services["shots"]
	if s == nil {
		t.Fatal("RAK's inframan.yaml has no shots service")
	}
	if s.Type != "web" || s.Path != "shots" || s.Port != 8080 {
		t.Errorf("the shots service is %s at %s:%d", s.Type, s.Path, s.Port)
	}
	if s.AutoDomain != nil || s.Domain != "" || len(s.Domains) > 0 {
		t.Error("the shots service has an address outside the cluster: only the api calls it")
	}
	if want := map[string]any{"type": "concurrency", "min_replicas": 0, "max_replicas": 1, "target": 2}; !reflect.DeepEqual(s.Scaling, want) {
		t.Errorf("the shots service scales %v", s.Scaling)
	}
	if s.Resources["memory_limit"] == "" || s.Resources["memory_request"] == "" || s.Resources["cpu_request"] == "" {
		t.Errorf("the shots service's resources: %v", s.Resources)
	}
	// Ready once Chromium runs; alive while it starts, which on a node just
	// made takes longer than the liveness probe waits.
	for probe, path := range map[string]string{"readiness_probe": "/healthz", "liveness_probe": "/livez"} {
		if p, _ := s.Network[probe].(map[string]any); p["path"] != path {
			t.Errorf("the shots service's %s is %v, not %s", probe, s.Network[probe], path)
		}
	}
	if s.Resources["cpu_limit"] == "" {
		t.Error("the shots service has no cpu_limit: at the chart's 500m, Chromium was slow to start")
	}
	if s.Build["method"] != "docker" || s.Build["dockerfile"] != "./Dockerfile" ||
		!reflect.DeepEqual(s.Build["watch_paths"], []any{"shots"}) {
		t.Errorf("the shots service builds %v", s.Build)
	}
	if len(s.Connections) > 0 || len(s.Secrets) > 0 {
		t.Error("the shots service is given a connection or a secret: it takes a page and answers, and may reach nothing of RAK's")
	}
	if got := m.Services["api"].Connections["SHOTS_URL"]; got != "service/rak/shots" {
		t.Errorf("the api's SHOTS_URL is %q", got)
	}
	// Its image runs as a user that is not root, with fonts for India's
	// scripts.
	df, err := os.ReadFile(filepath.Join(repoRoot, "shots", "Dockerfile"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"USER 65532:65532", "fonts-noto-core", "FROM chromedp/headless-shell:"} {
		if !strings.Contains(string(df), want) {
			t.Errorf("shots/Dockerfile has no %q", want)
		}
	}
	if strings.Contains(string(df), "headless-shell:latest") || strings.Contains(string(df), "headless-shell:stable") {
		t.Error("shots/Dockerfile's Chromium is not pinned")
	}
}

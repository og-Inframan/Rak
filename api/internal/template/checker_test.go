package template

import (
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// checkerAgentSpec is the checker's agent as inframan.yaml says it.
type checkerAgentSpec struct {
	Run        string   `yaml:"run"`
	Model      string   `yaml:"model"`
	Repository bool     `yaml:"repository"`
	Cache      *bool    `yaml:"cache"`
	Inframan   string   `yaml:"inframan"`
	Tools      []string `yaml:"tools"`
	Egress     []string `yaml:"egress"`
	MCP        []struct {
		Name  string   `yaml:"name"`
		Tools []string `yaml:"tools"`
	} `yaml:"mcp"`
	Budget struct {
		Run string `yaml:"run"`
	} `yaml:"budget"`
	Prompt string `yaml:"prompt"`
}

// checkerOf is the checker agent of the builders' section of file.
func checkerOf(t *testing.T, file []byte) *checkerAgentSpec {
	t.Helper()
	var m struct {
		Applications map[string]struct {
			Services map[string]struct {
				Type  string            `yaml:"type"`
				Agent *checkerAgentSpec `yaml:"agent"`
			} `yaml:"services"`
		} `yaml:"applications"`
	}
	if err := yaml.Unmarshal(file, &m); err != nil {
		t.Fatal(err)
	}
	s, ok := m.Applications[BuilderApplication(slug)].Services[CheckerAgent(slug)]
	if !ok || s.Type != "agent" {
		return nil
	}
	return s.Agent
}

// TestApplyCheckerAddsTheCheckerToTheBuildersSection: the checker is added
// to the builders' section with the app's own addresses (after Node's
// downloads) as its egress, everything else of the file as it was; the
// same hosts again change nothing, new ones rewrite its egress alone.
func TestApplyCheckerAddsTheCheckerToTheBuildersSection(t *testing.T) {
	file := rendered(t)["inframan.yaml"]
	if HasChecker(file, slug) {
		t.Fatal("the template has the checker already")
	}
	hosts := []string{"web-" + slug + ".prod-1.inframan.live"}
	out, changed, err := ApplyChecker(file, slug, hosts)
	if err != nil || !changed {
		t.Fatalf("ApplyChecker: %v %v", changed, err)
	}
	if !HasChecker(out, slug) || !strings.HasPrefix(string(out), string(file[:strings.Index(string(file), "      builder-")])) {
		t.Fatalf("the checker was not added after the builders:\n%s", out)
	}
	ag := checkerOf(t, out)
	if ag == nil || ag.Run != "on_demand" || !ag.Repository || ag.Inframan != "none" || ag.Cache == nil || *ag.Cache {
		t.Fatalf("the checker is %+v", ag)
	}
	if want := append(append([]string{}, CheckerToolchainHosts...), hosts...); !slices.Equal(ag.Egress, want) {
		t.Fatalf("its egress is %v, not %v", ag.Egress, want)
	}
	if len(ag.MCP) != 1 || !slices.Equal(ag.MCP[0].Tools, []string{"report_check", "report_investigation", "engine_binary"}) {
		t.Fatalf("its MCP server is %+v", ag.MCP)
	}
	if !strings.Contains(ag.Model, "sonnet") || !strings.Contains(ag.Prompt, "rak_report_investigation") ||
		!strings.Contains(ag.Prompt, "You change nothing") || slices.Contains(ag.Tools, "edit") || slices.Contains(ag.Tools, "write") {
		t.Fatalf("the checker's model or prompt or tools are not the template's: %s %v", ag.Model, ag.Tools)
	}

	// Again: nothing to write.
	if again, changed, err := ApplyChecker(out, slug, hosts); err != nil || changed || string(again) != string(out) {
		t.Fatalf("again: %v %v", changed, err)
	}
	// An app given another address: its egress alone rewritten.
	more := append(hosts, "partner-"+slug+".prod-1.inframan.live")
	out2, changed, err := ApplyChecker(out, slug, more)
	if err != nil || !changed {
		t.Fatalf("more hosts: %v %v", changed, err)
	}
	if got := checkerOf(t, out2).Egress; !slices.Equal(got, append(append([]string{}, CheckerToolchainHosts...), more...)) {
		t.Fatalf("its egress is %v", got)
	}
	if strings.Count(string(out2), "checker-"+slug+":") != 1 {
		t.Fatalf("the checker is written twice:\n%s", out2)
	}
	// The builders' instructions are kept to the template's with it there.
	if _, _, err := ApplyInstructions(out2, slug); err != nil {
		t.Fatalf("ApplyInstructions with the checker: %v", err)
	}
	// A host that is not one, and a file with no builders' section.
	if _, _, err := ApplyChecker(out, slug, []string{"*.inframan.live"}); err == nil {
		t.Fatal("a wildcard was let in")
	}
	if _, _, err := ApplyChecker([]byte("applications:\n  "+slug+":\n    services: {}\n"), slug, hosts); err == nil {
		t.Fatal("a file with no builders' section was given a checker")
	}
}

func TestCheckerOfReadsTheName(t *testing.T) {
	if app, ok := CheckerOf(CheckerAgent("sunrise-bakery")); !ok || app != "sunrise-bakery" {
		t.Fatalf("%q %v", app, ok)
	}
	for _, n := range []string{"builder-x", "checker-", "checker-Not A Slug"} {
		if _, ok := CheckerOf(n); ok {
			t.Errorf("%q read as a checker", n)
		}
	}
}

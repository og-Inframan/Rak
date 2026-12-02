package template

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/og-inframan/rak/api/internal/plans"
)

// before is a repository's inframan.yaml as the template wrote it before the
// builders' instructions moved to .rak/guide.md (testdata), for the slug.
func before(t *testing.T) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "before-run-fixes.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func builders(t *testing.T, file []byte) map[string]string {
	t.Helper()
	var m manifest
	if err := yaml.Unmarshal(file, &m); err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for name, s := range m.Applications[BuilderApplication(slug)].Services {
		if s.Agent != nil {
			out[name] = s.Agent.Prompt
		}
	}
	return out
}

// A repository from before: its builders are given the template's
// instructions and compact where it does, in those lines alone; the file
// written again is the same.
func TestApplyInstructionsBringsABuilderFromBefore(t *testing.T) {
	// The owner's own line in a prompt, a limit of their own, and the app
	// given its server: all a project's, which a refresh keeps but the prompt.
	old := mustReplace(t, string(before(t)), "            a person should check once it is live.\n        resources:\n",
		"            a person should check once it is live. And use ./Dockerfile always.\n             \n        resources:\n")
	old = mustReplace(t, old, "          max_turns: 400\n", "          max_turns: 400\n          limits:\n            concurrency: 1\n")
	served, _, err := ApplyBackend([]byte(old), slug, Backend{Vars: vars})
	if err != nil {
		t.Fatal(err)
	}
	out, changed, err := ApplyInstructions(served, slug)
	if err != nil || !changed {
		t.Fatalf("changed %v, %v", changed, err)
	}
	want := builders(t, rendered(t)["inframan.yaml"])
	got := builders(t, out)
	for _, agent := range []string{BuilderAgent(slug), StepsAgent(slug)} {
		if got[agent] != want[agent] {
			t.Errorf("%s's prompt is not the template's:\n%s", agent, got[agent])
		}
	}
	var m manifest
	if err := yaml.Unmarshal(out, &m); err != nil {
		t.Fatal(err)
	}
	for _, agent := range []string{BuilderAgent(slug), StepsAgent(slug)} {
		ag := m.Applications[BuilderApplication(slug)].Services[agent].Agent
		if c := ag.Limits.CompactAt; c != compactAt(agent) {
			t.Errorf("%s compacts at %d", agent, c)
		}
		// The tools of RAK's MCP server are the template's: the engine's
		// check, client and binary beside rak_next_task, on the line they were.
		if tools := ag.MCP[0].Tools; strings.Join(tools, " ") != "next_task check_app_yaml engine_client engine_binary" {
			t.Errorf("%s calls %v of RAK's MCP server", agent, tools)
		}
	}
	if strings.Count(string(out), "              tools: [next_task, check_app_yaml, engine_client, engine_binary]\n") != 2 {
		t.Errorf("the builders' tools are not written on their line:\n%s", out)
	}
	// Neither builder has a cache disk of Inframan's: cache: false, on the
	// line after its repository.
	if strings.Count(string(out), "          repository: true\n          cache: false\n") != 2 {
		t.Errorf("the builders' cache is not turned off after their repository:\n%s", out)
	}
	// The owner's limit is kept, and the comment comes with limits added.
	if !strings.Contains(string(out), "          limits:\n            concurrency: 1\n            compact_at: 128000\n") ||
		strings.Count(string(out), "before Inframan\n          # compacts it") != 1 {
		t.Errorf("the limits are not kept and added:\n%s", out)
	}
	// The app's section, its server, is as it was.
	if !bytes.Contains(out, []byte("DATABASE_URL: postgres/"+slug+"-db")) || bytes.Contains(out, []byte("And use ./Dockerfile")) {
		t.Error("the app's section changed, or the owner's line stayed")
	}
	again, changed, err := ApplyInstructions(out, slug)
	if err != nil || changed || !bytes.Equal(again, out) {
		t.Fatalf("written again: changed %v, %v", changed, err)
	}
	// The plan sync still puts it in a shape.
	lite := plans.Shape{Agents: plans.AgentsLite, Hosting: plans.HostingAlwaysOn}
	if _, _, err := ApplyShape(out, slug, lite); err != nil {
		t.Fatalf("the plan sync cannot rewrite it: %v", err)
	}
}

// A builder whose file turned its cache on, or names it in quotes, is given
// the template's cache: false, written over the value where it stands.
func TestApplyInstructionsTurnsTheBuildersCacheOff(t *testing.T) {
	file := string(rendered(t)["inframan.yaml"])
	on := strings.Replace(file, "          cache: false\n", "          cache: true\n", 1)
	if on == file {
		t.Fatal("the template has no cache: false")
	}
	out, changed, err := ApplyInstructions([]byte(on), slug)
	if err != nil || !changed {
		t.Fatalf("changed %v, %v", changed, err)
	}
	if !bytes.Equal(out, []byte(file)) {
		t.Errorf("the cache turned off is not the template's file:\n%s", out)
	}
	if _, changed, err := ApplyInstructions(out, slug); err != nil || changed {
		t.Fatalf("written again: changed %v, %v", changed, err)
	}
}

// A builder from before Google Fonts was on its egress is given the
// template's two hosts, each on its line with its comment after the
// builder's last host; a host the owner added is kept; a list written
// another way is left; written again, nothing changes.
func TestApplyInstructionsAddsTheTemplatesHosts(t *testing.T) {
	file := string(rendered(t)["inframan.yaml"])
	fonts := "            - fonts.googleapis.com           # Google Fonts, which the app's pages load: a screenshot\n" +
		"            - fonts.gstatic.com              # shows them in their real fonts\n"
	if strings.Count(file, fonts) != 2 {
		t.Fatal("the template's builders do not reach Google Fonts")
	}
	without := strings.ReplaceAll(file, fonts, "")
	own := strings.Replace(without, "            - objects.githubusercontent.com\n",
		"            - objects.githubusercontent.com\n            - api.example.com   # the owner's\n", 1)
	out, changed, err := ApplyInstructions([]byte(own), slug)
	if err != nil || !changed {
		t.Fatalf("changed %v, %v", changed, err)
	}
	if strings.Count(string(out), fonts) != 2 ||
		!strings.Contains(string(out), "            - api.example.com   # the owner's\n"+fonts) {
		t.Errorf("the hosts are not added after each builder's last:\n%s", out)
	}
	if again, changed, err := ApplyInstructions(out, slug); err != nil || changed || !bytes.Equal(again, out) {
		t.Fatalf("written again: changed %v, %v", changed, err)
	}
	// Without the owner's host, the file is the template's.
	if out, _, err := ApplyInstructions([]byte(without), slug); err != nil || !bytes.Equal(out, []byte(file)) {
		t.Errorf("the hosts added are not the template's file: %v\n%s", err, out)
	}
	// A list written on one line is left as it is: the prompt is still brought.
	flow := strings.Replace(without, "          egress:\n            - unofficial-builds.nodejs.org", "          egress: [example.org]\n          x-was:\n            - unofficial-builds.nodejs.org", 1)
	if flow == without {
		t.Fatal("the template's builder egress is not where the test looks")
	}
	if _, _, err := ApplyInstructions([]byte(flow), slug); err != nil {
		t.Errorf("a list written on one line: %v", err)
	}
}

// The template's own file, in every shape, is in the template's
// instructions already: nothing to write.
func TestApplyInstructionsLeavesTheTemplatesAsItIs(t *testing.T) {
	for _, shape := range allShapes {
		file := renderedIn(t, shape)["inframan.yaml"]
		out, changed, err := ApplyInstructions(file, slug)
		if err != nil || changed || !bytes.Equal(out, file) {
			t.Fatalf("%s: changed %v, %v", shape, changed, err)
		}
	}
	// A shape applied after it keeps them.
	lite := plans.Shape{Agents: plans.AgentsLite, Hosting: plans.HostingScaleToZero}
	shaped, _, err := ApplyShape(before(t), slug, lite)
	if err != nil {
		t.Fatal(err)
	}
	out, changed, err := ApplyInstructions(shaped, slug)
	if err != nil || !changed {
		t.Fatalf("changed %v, %v", changed, err)
	}
	if !bytes.Contains(out, []byte(liteAgent.model)) {
		t.Error("the shape's model went")
	}
}

// A project made before the steps agent keeps its one builder as it is.
func TestApplyInstructionsLeavesTheBuilderOfBefore(t *testing.T) {
	file := []byte("version: v1\napplication: " + slug + "\nservices:\n  builder:\n    type: agent\n    agent:\n      run: on_demand\n" +
		"      model: anthropic/claude-sonnet-5-5\n      max_turns: 200\n      prompt: |\n        You build the app.\n")
	out, changed, err := ApplyInstructions(file, slug)
	if err != nil || changed || !bytes.Equal(out, file) {
		t.Fatalf("changed %v, %v", changed, err)
	}
}

// What .rak/ keeps for the builders is the template's, for the slug.
func TestBuilderFilesAreTheTemplates(t *testing.T) {
	got, err := BuilderFiles(slug)
	if err != nil {
		t.Fatal(err)
	}
	out := rendered(t)
	// .rak/frontend.md says how an app made before the frame brings it in.
	for _, name := range []string{".rak/tc.sh", ".rak/map.sh", ".rak/admin-routes.sh", ".rak/client.sh", ".rak/engine.sh", ".rak/guide.md", ".rak/platform.md", ".rak/walkthrough.md", ".rak/frontend.md",
		".rak/icons.sh", ".rak/icons.mjs"} {
		if !bytes.Equal(got[name], out[name]) || len(got[name]) == 0 {
			t.Errorf("%s is not the template's", name)
		}
	}
	if len(got) != 11 {
		t.Errorf("BuilderFiles keeps %d files", len(got))
	}
	if _, err := BuilderFiles("Not A Slug"); err == nil {
		t.Error("a name that is no slug is taken")
	}
}

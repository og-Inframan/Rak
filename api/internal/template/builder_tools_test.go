package template

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// templateToolsLine is the builders' line of RAK's MCP server's tools in the
// template.
const templateToolsLine = "              tools: [next_task, check_app_yaml, engine_client, engine_binary]\n"

// beforeEngineBinary is the line the builders had before rak_engine_binary.
const beforeEngineBinary = "              tools: [next_task, check_app_yaml, engine_client]\n"

// withChecker is the template's inframan.yaml given its checker.
func withChecker(t *testing.T, hosts []string) []byte {
	t.Helper()
	out, changed, err := ApplyChecker(rendered(t)["inframan.yaml"], slug, hosts)
	if err != nil || !changed {
		t.Fatalf("ApplyChecker: %v %v", changed, err)
	}
	return out
}

// rakToolsOf are the tools of RAK's MCP server each builder of file lists.
func rakToolsOf(t *testing.T, file []byte) map[string][]string {
	t.Helper()
	var m manifest
	if err := yaml.Unmarshal(file, &m); err != nil {
		t.Fatal(err)
	}
	out := map[string][]string{}
	for _, agent := range []string{BuilderAgent(slug), StepsAgent(slug)} {
		s, ok := m.Applications[BuilderApplication(slug)].Services[agent]
		if !ok || s.Agent == nil || len(s.Agent.MCP) == 0 {
			t.Fatalf("%s has no MCP server", agent)
		}
		out[agent] = s.Agent.MCP[0].Tools
	}
	return out
}

// A project's file from before rak_engine_binary, its checker given
// already (Apni Dukaan's): ApplyChecker, as RAK runs it before a check or an
// investigation, gives both builders the engine's tool, and the file is
// then the template's with its checker, byte for byte; ApplyBuilderTools,
// as RAK runs it before a builder's run, does the same alone. Written again,
// nothing changes.
func TestABuildersFileFromBeforeIsGivenTheEngine(t *testing.T) {
	hosts := []string{"web-" + slug + ".prod-1.inframan.live"}
	now := withChecker(t, hosts)
	if strings.Count(string(now), templateToolsLine) != 2 {
		t.Fatalf("the template's builders do not list the engine's tool:\n%s", now)
	}
	old := []byte(strings.ReplaceAll(string(now), templateToolsLine, beforeEngineBinary))
	if !HasChecker(old, slug) {
		t.Fatal("the file from before has no checker")
	}
	missing, err := BuilderToolsMissing(old, slug)
	if err != nil || len(missing) != 2 {
		t.Fatalf("the builders lack %v (%v)", missing, err)
	}
	for _, agent := range []string{BuilderAgent(slug), StepsAgent(slug)} {
		if !slices.Equal(missing[agent], []string{EngineBinaryTool}) {
			t.Fatalf("%s lacks %v", agent, missing[agent])
		}
	}
	if missing, err := BuilderToolsMissing(now, slug); err != nil || len(missing) != 0 {
		t.Fatalf("the template's builders lack %v (%v)", missing, err)
	}

	out, changed, err := ApplyChecker(old, slug, hosts)
	if err != nil || !changed {
		t.Fatalf("ApplyChecker: %v %v", changed, err)
	}
	if !bytes.Equal(out, now) {
		t.Fatalf("ApplyChecker did more than give the builders the engine:\n%s", lineDiff(string(now), string(out)))
	}
	for agent, tools := range rakToolsOf(t, out) {
		if !slices.Equal(tools, []string{"next_task", "check_app_yaml", "engine_client", "engine_binary"}) {
			t.Errorf("%s calls %v of RAK's MCP server", agent, tools)
		}
	}

	// A file with no checker yet is given both in one.
	noChecker := []byte(strings.ReplaceAll(string(rendered(t)["inframan.yaml"]), templateToolsLine, beforeEngineBinary))
	if both, changed, err := ApplyChecker(noChecker, slug, hosts); err != nil || !changed || !bytes.Equal(both, now) {
		t.Fatalf("ApplyChecker with no checker: %v %v\n%s", changed, err, lineDiff(string(now), string(both)))
	}

	alone, changed, err := ApplyBuilderTools(old, slug)
	if err != nil || !changed || !bytes.Equal(alone, now) {
		t.Fatalf("ApplyBuilderTools: %v %v\n%s", changed, err, lineDiff(string(now), string(alone)))
	}

	for name, f := range map[string]func([]byte) ([]byte, bool, error){
		"ApplyChecker":      func(b []byte) ([]byte, bool, error) { return ApplyChecker(b, slug, hosts) },
		"ApplyBuilderTools": func(b []byte) ([]byte, bool, error) { return ApplyBuilderTools(b, slug) },
	} {
		again, changed, err := f(out)
		if err != nil || changed || !bytes.Equal(again, out) {
			t.Errorf("%s again: changed %v, %v", name, changed, err)
		}
	}
	// The builders' instructions are still brought to the template's.
	if _, _, err := ApplyInstructions(out, slug); err != nil {
		t.Fatalf("ApplyInstructions: %v", err)
	}
}

// A file whose builders list the engine's tool already is left as it is,
// with or without its checker.
func TestABuildersFileWithTheEngineIsLeftAsItIs(t *testing.T) {
	file := rendered(t)["inframan.yaml"]
	out, changed, err := ApplyBuilderTools(file, slug)
	if err != nil || changed || !bytes.Equal(out, file) {
		t.Fatalf("ApplyBuilderTools: changed %v, %v", changed, err)
	}
	hosts := []string{"web-" + slug + ".prod-1.inframan.live"}
	now := withChecker(t, hosts)
	again, changed, err := ApplyChecker(now, slug, hosts)
	if err != nil || changed || !bytes.Equal(again, now) {
		t.Fatalf("ApplyChecker: changed %v, %v", changed, err)
	}
}

// The tools are added as the list is written: after its last name in
// brackets (quoted, or across lines), or a line each after its last line,
// written as that one is, a comment after it kept; and only what it lacks
// of the template's, in the template's order, after its own.
func TestBuilderToolsAreAddedAsTheListIsWritten(t *testing.T) {
	file := string(rendered(t)["inframan.yaml"])
	first, steps := BuilderAgent(slug), StepsAgent(slug)
	// The builder's list a line each, a comment after its last; the steps
	// agent's from before the engine's tools, quoted.
	block := "              tools:\n" +
		"                - next_task\n" +
		"                -   check_app_yaml   # the engine's check\n" +
		"              secret: rak-mcp-token\n"
	old := strings.Replace(file, templateToolsLine+"              secret: rak-mcp-token\n", block, 1)
	old = strings.Replace(old, templateToolsLine, "              tools: [\"next_task\"]\n", 1)
	if old == file || strings.Contains(old, templateToolsLine) {
		t.Fatal("the fixture did not take")
	}
	out, changed, err := ApplyBuilderTools([]byte(old), slug)
	if err != nil || !changed {
		t.Fatalf("ApplyBuilderTools: %v %v", changed, err)
	}
	want := strings.Replace(old, "                -   check_app_yaml   # the engine's check\n",
		"                -   check_app_yaml   # the engine's check\n"+
			"                -   engine_client\n"+
			"                -   engine_binary\n", 1)
	want = strings.Replace(want, "              tools: [\"next_task\"]\n",
		"              tools: [\"next_task\", check_app_yaml, engine_client, engine_binary]\n", 1)
	if string(out) != want {
		t.Fatalf("the tools were not added as the lists are written:\n%s", lineDiff(want, string(out)))
	}
	got := rakToolsOf(t, out)
	for _, agent := range []string{first, steps} {
		if !slices.Equal(got[agent], []string{"next_task", "check_app_yaml", "engine_client", "engine_binary"}) {
			t.Errorf("%s calls %v", agent, got[agent])
		}
	}

	// In brackets across lines: after the last name, on its line.
	across := strings.Replace(file, templateToolsLine, "              tools: [next_task,\n                check_app_yaml]\n", 1)
	out, changed, err = ApplyBuilderTools([]byte(across), slug)
	if err != nil || !changed {
		t.Fatalf("across lines: %v %v", changed, err)
	}
	if !strings.Contains(string(out), "              tools: [next_task,\n                check_app_yaml, engine_client, engine_binary]\n") {
		t.Fatalf("across lines:\n%s", out)
	}

	// Windows line breaks are kept.
	crlf := strings.ReplaceAll(strings.Replace(file, templateToolsLine+"              secret: rak-mcp-token\n", block, 1), "\n", "\r\n")
	out, changed, err = ApplyBuilderTools([]byte(crlf), slug)
	if err != nil || !changed || !strings.Contains(string(out), "                -   engine_binary\r\n") || strings.Contains(strings.ReplaceAll(string(out), "\r\n", ""), "\n") {
		t.Fatalf("CRLF: %v %v", changed, err)
	}
}

// What is not a builder's list of names is left as it is: a builder that
// calls no rak server, or lists no tools of it (every tool, to the
// gateway), or none ([]); and a list RAK cannot add to is refused, never
// written over.
func TestBuilderToolsLeaveWhatIsNotAListOfNames(t *testing.T) {
	file := string(rendered(t)["inframan.yaml"])
	for name, line := range map[string]string{
		"every tool": "",
		"none":       "              tools: []\n",
	} {
		f := strings.Replace(file, templateToolsLine, line, 1)
		f = strings.Replace(f, templateToolsLine, beforeEngineBinary, 1)
		out, changed, err := ApplyBuilderTools([]byte(f), slug)
		if err != nil || !changed {
			t.Fatalf("%s: %v %v", name, changed, err)
		}
		// The other builder alone is given the engine's tool.
		if want := strings.Replace(f, beforeEngineBinary, templateToolsLine, 1); string(out) != want {
			t.Errorf("%s:\n%s", name, lineDiff(want, string(out)))
		}
	}
	noServer := strings.Replace(file, "            - name: rak\n", "            - name: someone-elses\n", 2)
	noServer = strings.ReplaceAll(noServer, templateToolsLine, beforeEngineBinary)
	if out, changed, err := ApplyBuilderTools([]byte(noServer), slug); err != nil || changed || string(out) != noServer {
		t.Errorf("no rak server: changed %v, %v", changed, err)
	}
	anchored := strings.Replace(file, templateToolsLine, "              tools: &t [next_task]\n", 1)
	if _, _, err := ApplyBuilderTools([]byte(anchored), slug); err == nil {
		t.Error("a list under an anchor was written")
	}
	mapping := strings.Replace(file, templateToolsLine, "              tools: {next_task: true}\n", 1)
	if _, _, err := ApplyBuilderTools([]byte(mapping), slug); err == nil {
		t.Error("tools that are no list were written")
	}
	if _, _, err := ApplyBuilderTools([]byte(file), "Not A Slug"); err == nil {
		t.Error("a slug that is none was taken")
	}
	if _, _, err := ApplyBuilderTools([]byte("applications:\n  x: {}\n"), slug); err == nil {
		t.Error("a file with no builders was taken")
	}
}

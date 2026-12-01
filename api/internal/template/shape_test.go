package template

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/og-inframan/rak/api/internal/plans"
)

var (
	fullAlwaysOn     = plans.Shape{Agents: plans.AgentsFull, Hosting: plans.HostingAlwaysOn}
	fullScaleToZero  = plans.Shape{Agents: plans.AgentsFull, Hosting: plans.HostingScaleToZero}
	liteAlwaysOn     = plans.Shape{Agents: plans.AgentsLite, Hosting: plans.HostingAlwaysOn}
	liteScaleToZero  = plans.Shape{Agents: plans.AgentsLite, Hosting: plans.HostingScaleToZero}
	haikuAlwaysOn    = plans.Shape{Agents: plans.AgentsHaiku, Hosting: plans.HostingAlwaysOn}
	haikuScaleToZero = plans.Shape{Agents: plans.AgentsHaiku, Hosting: plans.HostingScaleToZero}
	allShapes        = []plans.Shape{fullAlwaysOn, fullScaleToZero, liteAlwaysOn, liteScaleToZero, haikuAlwaysOn, haikuScaleToZero}
)

func renderedIn(t *testing.T, shape plans.Shape) map[string][]byte {
	t.Helper()
	files, err := RenderShape(slug, vars, shape)
	if err != nil {
		t.Fatalf("%s: %v", shape, err)
	}
	return files
}

func applied(t *testing.T, file []byte, shape plans.Shape) ([]byte, bool) {
	t.Helper()
	out, changed, err := ApplyShape(file, slug, shape)
	if err != nil {
		t.Fatalf("%s: %v", shape, err)
	}
	return out, changed
}

// expectedIn is the template's inframan.yaml in shape, written from Render's
// by the plan's words alone (docs/plans/plans-and-credits.md, Template): each
// line a shape changes, changed as many times as the file has it.
func expectedIn(t *testing.T, shape plans.Shape) string {
	t.Helper()
	s := string(rendered(t)["inframan.yaml"])
	replace := func(old, new string, times int) {
		t.Helper()
		if n := strings.Count(s, old); n != times {
			t.Fatalf("the template has %q %d times, not %d", old, n, times)
		}
		s = strings.ReplaceAll(s, old, new)
	}
	if shape.Agents == plans.AgentsLite {
		lite := "          model: openrouter/deepseek/deepseek-v4.1-flash\n"
		// Both full builders are Sonnet (RAK keeps Opus for UI design).
		replace("          model: anthropic/claude-sonnet-5-5\n          effort: medium\n", lite, 2)
		budget := "          budget:\n            run: \"$0.60\"\n"
		replace("          budget:\n            run: \"$8\"\n            month: \"$40\"\n", budget, 1)
		replace("          budget:\n            run: \"$20\"\n            month: \"$40\"\n", budget, 1)
	}
	if shape.Agents == plans.AgentsHaiku {
		// Showcase's builders: the full ones on Haiku, nothing else changed.
		replace("          model: anthropic/claude-sonnet-5-5\n", "          model: anthropic/claude-haiku-5-5\n", 2)
	}
	if shape.Hosting == plans.HostingScaleToZero {
		replace("        scaling: {type: \"off\", min_replicas: 1}\n", "        scaling: {type: concurrency, min_replicas: 0, max_replicas: 1}\n", 1)
	}
	return s
}

// shaped is what a shape decides of a file, read back: each builder's model,
// effort and budget, and each web service's scaling.
type shaped struct {
	agents  map[string]string // name → "model effort budget"
	scaling map[string]string // web service → its scaling
}

func readShaped(t *testing.T, raw []byte, app string) shaped {
	t.Helper()
	l, err := locate(raw, app)
	if err != nil {
		t.Fatal(err)
	}
	str := func(n *yaml.Node) string {
		if n == nil {
			return "<none>"
		}
		var v any
		if err := n.Decode(&v); err != nil {
			t.Fatal(err)
		}
		return fmt.Sprint(v)
	}
	s := shaped{agents: map[string]string{}, scaling: map[string]string{}}
	for _, b := range l.builders {
		s.agents[b.name] = str(valueOf(b.agent, "model")) + " " + str(valueOf(b.agent, "effort")) + " " + str(valueOf(b.agent, "budget"))
	}
	for _, w := range l.web {
		s.scaling[w.name] = str(valueOf(w.service, "scaling"))
	}
	return s
}

const (
	liteRead        = "openrouter/deepseek/deepseek-v4.1-flash <none> map[run:$0.60]"
	fullFirstRead   = "anthropic/claude-sonnet-5-5 medium map[month:$40 run:$8]"
	fullStepsRead   = "anthropic/claude-sonnet-5-5 medium map[month:$40 run:$20]"
	alwaysOnRead    = "map[min_replicas:1 type:off]"
	scaleToZeroRead = "map[max_replicas:1 min_replicas:0 type:concurrency]"
)

func wantAgents(shape plans.Shape, first, steps string) map[string]string {
	want := map[string]string{}
	if first != "" {
		want[first] = fullFirstRead
	}
	if steps != "" {
		want[steps] = fullStepsRead
	}
	if shape.Agents == plans.AgentsLite {
		for name := range want {
			want[name] = liteRead
		}
	}
	if shape.Agents == plans.AgentsHaiku {
		for name, read := range want {
			want[name] = strings.Replace(read, "claude-sonnet-5-5", "claude-haiku-5-5", 1)
		}
	}
	return want
}

func wantScaling(shape plans.Shape) string {
	if shape.Hosting == plans.HostingScaleToZero {
		return scaleToZeroRead
	}
	return alwaysOnRead
}

func checkShaped(t *testing.T, name string, raw []byte, app string, shape plans.Shape, agents map[string]string, web []string) {
	t.Helper()
	got := readShaped(t, raw, app)
	if fmt.Sprint(got.agents) != fmt.Sprint(agents) {
		t.Errorf("%s in %s: the builders are %v, want %v", name, shape, got.agents, agents)
	}
	want := map[string]string{}
	for _, w := range web {
		want[w] = wantScaling(shape)
	}
	if fmt.Sprint(got.scaling) != fmt.Sprint(want) {
		t.Errorf("%s in %s: the web services scale as %v, want %v", name, shape, got.scaling, want)
	}
}

// Render is the full, always-on shape, as every repository had before plans.
func TestRenderIsTheFullShape(t *testing.T) {
	if FullShape != fullAlwaysOn {
		t.Fatalf("FullShape is %s", FullShape)
	}
	full, in := rendered(t), renderedIn(t, FullShape)
	if len(full) != len(in) {
		t.Fatalf("%d files rendered, %d in the full shape", len(full), len(in))
	}
	for name, content := range full {
		if !bytes.Equal(in[name], content) {
			t.Errorf("%s differs in the full shape", name)
		}
	}
	out, changed := applied(t, full["inframan.yaml"], FullShape)
	if changed || !bytes.Equal(out, full["inframan.yaml"]) {
		t.Error("Render's inframan.yaml is not in the full shape already")
	}
}

// What a shape writes of the full builders and the always-on scaling is the
// template's own.
func TestTheFullShapeIsTheTemplates(t *testing.T) {
	checkShaped(t, "Render", rendered(t)["inframan.yaml"], slug, FullShape,
		wantAgents(FullShape, BuilderAgent(slug), StepsAgent(slug)), []string{"web"})
}

// Each shape changes the lines the plan says, and nothing else of the
// repository.
func TestEachShapeRendersAsThePlanSays(t *testing.T) {
	full := rendered(t)
	for _, shape := range allShapes {
		files := renderedIn(t, shape)
		if got, want := string(files["inframan.yaml"]), expectedIn(t, shape); got != want {
			t.Errorf("%s: inframan.yaml is\n%s", shape, lineDiff(want, got))
		}
		checkShaped(t, "the template", files["inframan.yaml"], slug, shape,
			wantAgents(shape, BuilderAgent(slug), StepsAgent(slug)), []string{"web"})
		for name, content := range full {
			if name != "inframan.yaml" && !bytes.Equal(files[name], content) {
				t.Errorf("%s: %s differs from Render's", shape, name)
			}
		}
		if len(files) != len(full) {
			t.Errorf("%s: %d files, Render %d", shape, len(files), len(full))
		}
	}
}

// Every shape keeps the builders' prompts as Render writes them: a shape is
// their model, effort and budget alone.
func TestEveryShapeKeepsThePrompts(t *testing.T) {
	prompts := func(raw []byte) map[string]string {
		var m manifest
		if err := yaml.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for name, s := range m.Applications[BuilderApplication(slug)].Services {
			out[name] = s.Agent.Prompt
		}
		return out
	}
	want := prompts(rendered(t)["inframan.yaml"])
	for _, shape := range allShapes {
		got := prompts(renderedIn(t, shape)["inframan.yaml"])
		for name, p := range want {
			if got[name] != p {
				t.Errorf("%s: %s's prompt differs from Render's", shape, name)
			}
		}
	}
}

// Rendering in one shape and applying another is rendering in the other:
// the plan sync's rewrite of a new project is the project its new plan
// would have made. Applying the shape a file is in changes nothing.
func TestApplyingAShapeToARenderIsRenderingInIt(t *testing.T) {
	for _, from := range allShapes {
		file := renderedIn(t, from)["inframan.yaml"]
		for _, to := range allShapes {
			out, changed := applied(t, file, to)
			if want := renderedIn(t, to)["inframan.yaml"]; !bytes.Equal(out, want) {
				t.Errorf("%s then %s:\n%s", from, to, lineDiff(string(want), string(out)))
			}
			if changed != (from != to) {
				t.Errorf("%s then %s: changed is %v", from, to, changed)
			}
			// And back again.
			back, _ := applied(t, out, from)
			if !bytes.Equal(back, file) {
				t.Errorf("%s to %s and back:\n%s", from, to, lineDiff(string(file), string(back)))
			}
		}
	}
}

// A project made before the steps agent, its app and its builder one
// application, its builders having added services of their own.
const oneApplication = `version: v1
application: sunrise-bakery   # immutable — managed by Inframan, do not edit
namespace: sunrise-bakery     # immutable — managed by Inframan, do not edit

# The app's database.
appstore:
  sunrise-bakery-db:
    app: postgres
    version: "18"

services:
  # The app's API (backend/).
  api:
    type: web
    path: backend
    port: 8080
    scaling: {type: "off", min_replicas: 1}   # one copy
    build: {method: docker, dockerfile: ./Dockerfile}
    env:
      ADMIN_PIN: "482913"

  # The app's web pages (frontend/), at its public HTTPS address.
  web:
    type: web
    path: frontend
    port: 8080
    auto_domain: true
    scaling: {type: "off", min_replicas: 1}
    build: {method: docker, dockerfile: ./Dockerfile}
    connections:
      API_URL: service/sunrise-bakery/api

  # Added by the builder: the staff's pages, with no scaling of their own.
  staff:
    type: web
    path: staff
    port: 8080
    build: {method: docker, dockerfile: ./Dockerfile}

  # Added by the builder: a shop front scaled on its CPU.
  shop:
    type: "web"
    path: shop
    port: 8080
    scaling:
      type: hpa
      # two at least, for the lunch rush
      min_replicas: 2
      max_replicas: 4
      cpu: 70

    build: {method: docker, dockerfile: ./Dockerfile}

  # Added by the builder: closes past orders each night.
  nightly:
    type: worker
    path: backend
    scaling: {type: "off", min_replicas: 1}

  # RAK's builder agent, which writes the app: leave it as it is.
  builder:
    type: agent
    agent:
      run: on_demand
      model: anthropic/claude-opus-5-5
      effort: high
      repository: true
      tools: [read, grep, glob, edit, write, bash, todo]
      budget:
        run: "$15"
        month: "$60"
      timeout_minutes: 60
      prompt: |
        You build and change full-stack web apps.
        model: anthropic/claude-opus-5-5
        scaling: {type: "off", min_replicas: 1}
    resources:
      cpu_request: "500m"
`

// oneApplicationLite is oneApplication in the light, scale-to-zero shape, as
// a person writes it: every comment and every other line kept.
const oneApplicationLite = `version: v1
application: sunrise-bakery   # immutable — managed by Inframan, do not edit
namespace: sunrise-bakery     # immutable — managed by Inframan, do not edit

# The app's database.
appstore:
  sunrise-bakery-db:
    app: postgres
    version: "18"

services:
  # The app's API (backend/).
  api:
    type: web
    path: backend
    port: 8080
    scaling: {type: concurrency, min_replicas: 0, max_replicas: 1}   # one copy
    build: {method: docker, dockerfile: ./Dockerfile}
    env:
      ADMIN_PIN: "482913"

  # The app's web pages (frontend/), at its public HTTPS address.
  web:
    type: web
    path: frontend
    port: 8080
    auto_domain: true
    scaling: {type: concurrency, min_replicas: 0, max_replicas: 1}
    build: {method: docker, dockerfile: ./Dockerfile}
    connections:
      API_URL: service/sunrise-bakery/api

  # Added by the builder: the staff's pages, with no scaling of their own.
  staff:
    type: web
    path: staff
    port: 8080
    scaling: {type: concurrency, min_replicas: 0, max_replicas: 1}
    build: {method: docker, dockerfile: ./Dockerfile}

  # Added by the builder: a shop front scaled on its CPU.
  shop:
    type: "web"
    path: shop
    port: 8080
    scaling:
      type: concurrency
      min_replicas: 0
      max_replicas: 1

    build: {method: docker, dockerfile: ./Dockerfile}

  # Added by the builder: closes past orders each night.
  nightly:
    type: worker
    path: backend
    scaling: {type: "off", min_replicas: 1}

  # RAK's builder agent, which writes the app: leave it as it is.
  builder:
    type: agent
    agent:
      run: on_demand
      model: openrouter/deepseek/deepseek-v4.1-flash
      repository: true
      tools: [read, grep, glob, edit, write, bash, todo]
      budget:
        run: "$0.60"
      timeout_minutes: 60
      prompt: |
        You build and change full-stack web apps.
        model: anthropic/claude-opus-5-5
        scaling: {type: "off", min_replicas: 1}
    resources:
      cpu_request: "500m"
`

// A project of the two applications, its builders' section holding the one
// builder of before the steps agent, in a namespace of its own.
const twoSectionsOneBuilder = `version: v1

# Two Inframan applications from this one file.
applications:
  # The app itself.
  sunrise-bakery:
    application: sunrise-bakery   # immutable — managed by Inframan, do not edit
    namespace: sunrise-bakery     # immutable — managed by Inframan, do not edit

    services:
      api:
        type: web
        path: backend
        port: 8080
        scaling: {type: "off", min_replicas: 1}
      web:
        type: web
        path: frontend
        port: 8080
        auto_domain: true
        scaling: {type: "off", min_replicas: 1}
      # An agent of the app's own, which no shape changes.
      helper:
        type: agent
        agent:
          run: always
          model: anthropic/claude-sonnet-5-5
          effort: medium
          budget: {conversation: "$1"}
          prompt: You answer questions about the bakery.

  # RAK's builder agent, which writes the app, alone. Leave this section as it is.
  sunrise-bakery-builder:
    application: sunrise-bakery-builder   # immutable — managed by Inframan, do not edit
    namespace: sunrise-bakery-builder     # immutable — managed by Inframan, do not edit

    services:
      builder:
        type: agent
        agent:
          run: on_demand
          model: anthropic/claude-opus-5-5
          effort: high
          repository: true
          budget:
            run: "$15"
            month: "$60"
          timeout_minutes: 60
          max_turns: 200
          prompt: You build and change the app.
`

// Each older form is rewritten to every shape: its builders, by the role
// each has, and every web service of the app, the ones builders added too;
// nothing else.
func TestApplyShapeRewritesEveryOlderForm(t *testing.T) {
	inAppSection := mustReplace(t, twoSectionsOneBuilder,
		"  # RAK's builder agent, which writes the app, alone. Leave this section as it is.\n"+
			"  sunrise-bakery-builder:\n"+
			"    application: sunrise-bakery-builder   # immutable — managed by Inframan, do not edit\n"+
			"    namespace: sunrise-bakery-builder     # immutable — managed by Inframan, do not edit\n\n"+
			"    services:\n", "")
	firstOnly := mustReplace(t, twoSectionsOneBuilder, "      builder:\n", "      builder-sunrise-bakery:\n")
	bothBuilders := mustReplace(t, firstOnly, "          prompt: You build and change the app.\n",
		"          prompt: You build and change the app.\n      steps-sunrise-bakery:\n        type: agent\n        agent:\n"+
			"          run: on_demand\n          model: anthropic/claude-sonnet-5-5\n          effort: medium\n"+
			"          budget:\n            run: \"$20\"\n            month: \"$40\"\n          prompt: You build every later step.\n")
	for _, c := range []struct {
		name, file   string
		first, steps string
		web          []string
	}{
		{"one application", oneApplication, legacyBuilder, "", []string{"api", "web", "staff", "shop"}},
		{"two sections, one builder", twoSectionsOneBuilder, legacyBuilder, "", []string{"api", "web"}},
		{"the builder in the app's section", inAppSection, legacyBuilder, "", []string{"api", "web"}},
		{"the first builder alone", firstOnly, BuilderAgent(slug), "", []string{"api", "web"}},
		{"both builders", bothBuilders, BuilderAgent(slug), StepsAgent(slug), []string{"api", "web"}},
	} {
		for _, to := range allShapes {
			out, changed := applied(t, []byte(c.file), to)
			if !changed {
				t.Errorf("%s in %s: unchanged", c.name, to)
			}
			checkShaped(t, c.name, out, slug, to, wantAgents(to, c.first, c.steps), c.web)
			// The rest of the file reads as it did.
			for _, keep := range []string{"# immutable — managed by Inframan, do not edit", "tools: [read, grep, glob", "run: on_demand"} {
				if strings.Count(string(out), keep) != strings.Count(c.file, keep) {
					t.Errorf("%s in %s: %q is not kept", c.name, to, keep)
				}
			}
			if again, changed := applied(t, out, to); changed || !bytes.Equal(again, out) {
				t.Errorf("%s in %s: applying it again changes it", c.name, to)
			}
			// Applied in one shape and then another, it is applied in the
			// other.
			for _, then := range allShapes {
				next, _ := applied(t, out, then)
				direct, _ := applied(t, []byte(c.file), then)
				if !bytes.Equal(next, direct) {
					t.Errorf("%s in %s then %s:\n%s", c.name, to, then, lineDiff(string(direct), string(next)))
				}
			}
		}
	}
	// The app's own agent is no shape's, nor is a worker.
	out, _ := applied(t, []byte(twoSectionsOneBuilder), liteScaleToZero)
	if !strings.Contains(string(out), "          model: anthropic/claude-sonnet-5-5\n          effort: medium\n          budget: {conversation: \"$1\"}\n") {
		t.Error("the app's own agent was changed")
	}
	out, _ = applied(t, []byte(oneApplication), liteScaleToZero)
	if !strings.Contains(string(out), "    type: worker\n    path: backend\n    scaling: {type: \"off\", min_replicas: 1}\n") {
		t.Error("the worker's scaling was changed")
	}
}

// The older form, rewritten, is the file as a person would edit it: every
// comment and every line it does not change kept.
func TestApplyShapeKeepsEveryOtherLine(t *testing.T) {
	out, changed := applied(t, []byte(oneApplication), liteScaleToZero)
	if !changed || string(out) != oneApplicationLite {
		t.Errorf("one application, light and scale to zero:\n%s", lineDiff(oneApplicationLite, string(out)))
	}
	// A file with Windows' line breaks keeps them.
	crlf := func(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") }
	out, _ = applied(t, []byte(crlf(oneApplication)), liteScaleToZero)
	if string(out) != crlf(oneApplicationLite) {
		t.Errorf("with CRLF:\n%s", lineDiff(crlf(oneApplicationLite), string(out)))
	}
}

// A value in the shape already is left as it is written, however it is
// quoted or ordered.
func TestAValueInShapeIsLeftAsWritten(t *testing.T) {
	file := `application: sunrise-bakery
services:
  web:
    type: web
    scaling:
      max_replicas: 1
      type: 'concurrency'
      min_replicas: 0
  builder:
    type: agent
    agent:
      run: on_demand
      model: "openrouter/deepseek/deepseek-v4.1-flash"
      budget: {run: $0.60}
`
	if out, changed := applied(t, []byte(file), liteScaleToZero); changed || string(out) != file {
		t.Errorf("a file in the shape was changed:\n%s", lineDiff(file, string(out)))
	}
	// Changed, each keeps its quoting, and the effort the light agents have
	// none of comes back after the model.
	out, _ := applied(t, []byte(file), fullAlwaysOn)
	for _, want := range []string{"model: \"anthropic/claude-sonnet-5-5\"\n      effort: medium\n", `budget: {run: "$8", month: "$40"}`,
		"    scaling:\n      type: \"off\"\n      min_replicas: 1\n  builder:"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("the rewrite does not say %q:\n%s", want, out)
		}
	}
}

// What a file lacks, a shape adds: a model, an effort, a budget, a scaling.
func TestApplyShapeAddsWhatAFileLacks(t *testing.T) {
	file := `application: sunrise-bakery
services:
  api:
    type: web
    port: 8080   # the api's
    network:
      readiness_probe: {type: http, path: /api/health}
  web:
    type: web
    scaling:
    path: frontend
  builder:
    type: agent
    agent:
      run: on_demand
      repository: true
  steps-sunrise-bakery:
    type: agent
    agent:
      run: on_demand
      model: anthropic/claude-sonnet-5-5
      budget: ~`
	want := `application: sunrise-bakery
services:
  api:
    type: web
    port: 8080   # the api's
    scaling: {type: concurrency, min_replicas: 0, max_replicas: 1}
    network:
      readiness_probe: {type: http, path: /api/health}
  web:
    type: web
    scaling:
      type: concurrency
      min_replicas: 0
      max_replicas: 1
    path: frontend
  builder:
    type: agent
    agent:
      run: on_demand
      model: openrouter/deepseek/deepseek-v4.1-flash
      budget:
        run: "$0.60"
      repository: true
  steps-sunrise-bakery:
    type: agent
    agent:
      run: on_demand
      model: openrouter/deepseek/deepseek-v4.1-flash
      budget: {run: "$0.60"}`
	out, changed := applied(t, []byte(file), liteScaleToZero)
	if !changed || string(out) != want {
		t.Errorf("the rewrite:\n%s", lineDiff(want, string(out)))
	}
	checkShaped(t, "a file lacking them", out, slug, liteScaleToZero,
		map[string]string{legacyBuilder: liteRead, StepsAgent(slug): liteRead}, []string{"api", "web"})
}

// What ApplyShape cannot edit in place it refuses, saying what.
func TestApplyShapeRefuses(t *testing.T) {
	agent := "  builder:\n    type: agent\n    agent:\n      run: on_demand\n      model: anthropic/claude-opus-5-5\n"
	for _, c := range []struct{ name, file, says string }{
		{"not YAML", "services: [", "does not read as YAML"},
		{"a list", "- a\n- b\n", "is not a mapping"},
		{"another app's section", "applications:\n  other:\n    services:\n      api:\n        type: web\n", "no section sunrise-bakery under applications:"},
		{"another application", "application: other\nservices:\n" + agent, `the application "other"`},
		{"no services", "application: sunrise-bakery\n", "has no services: mapping"},
		{"no builder", "application: sunrise-bakery\nservices:\n  api:\n    type: web\n", "declares no builder agent"},
		{"a builder on one line", "services:\n  builder: {type: agent, agent: {run: on_demand}}\n", "the agent builder is written on one line"},
		{"a builder's agent on one line", "services:\n  builder:\n    type: agent\n    agent: {run: on_demand}\n", "builder's agent: is written on one line"},
		{"a web service on one line", "services:\n  api: {type: web, port: 8080}\n" + agent, "the service api is written on one line"},
		{"a scaling of words", "services:\n  api:\n    type: web\n    scaling: fast\n" + agent, "the service api's scaling is not a mapping"},
		{"a scaling across lines", "services:\n  api:\n    type: web\n    scaling: {type: \"off\",\n      min_replicas: 1}\n" + agent, "the service api's scaling is written in braces across lines"},
		{"a model as a block", "services:\n  builder:\n    type: agent\n    agent:\n      run: on_demand\n      model: |\n        anthropic/claude-opus-5-5\n", "the agent builder's model is not written as one value on its line"},
		{"an anchored budget", "services:\n" + agent + "      budget: &b {run: \"$1\"}\n", "the agent builder's budget is an anchor or an alias"},
		{"nothing to add a model after", "services:\n  builder:\n    type: agent\n    agent:\n      repository: true\n", "the agent builder has no model, and no run on a line of its own"},
	} {
		_, _, err := ApplyShape([]byte(c.file), slug, liteScaleToZero)
		if err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v; want it to say %q", c.name, err, c.says)
		}
	}
	file := rendered(t)["inframan.yaml"]
	for _, shape := range []plans.Shape{{}, {Agents: "huge", Hosting: plans.HostingAlwaysOn}, {Agents: plans.AgentsLite}} {
		if _, _, err := ApplyShape(file, slug, shape); err == nil || !strings.Contains(err.Error(), "is not a shape") {
			t.Errorf("the shape %+v: %v", shape, err)
		}
		if _, err := RenderShape(slug, vars, shape); err == nil {
			t.Errorf("rendered in the shape %+v", shape)
		}
	}
	if _, _, err := ApplyShape(file, "Sunrise Bakery", liteScaleToZero); err == nil {
		t.Error("a name that is no slug was taken")
	}
	// The app's slug decides which section is the app's.
	if _, _, err := ApplyShape(file, "other-bakery", liteScaleToZero); err == nil || !strings.Contains(err.Error(), "no section other-bakery") {
		t.Errorf("another slug: %v", err)
	}
}

func mustReplace(t *testing.T, s, old, new string) string {
	t.Helper()
	if strings.Count(s, old) != 1 {
		t.Fatalf("the fixture has %q %d times", old, strings.Count(s, old))
	}
	return strings.Replace(s, old, new, 1)
}

// lineDiff shows where got differs from want, a line of each at a time.
func lineDiff(want, got string) string {
	w, g := strings.Split(want, "\n"), strings.Split(got, "\n")
	var b strings.Builder
	for i := 0; i < max(len(w), len(g)); i++ {
		var wl, gl string
		if i < len(w) {
			wl = w[i]
		}
		if i < len(g) {
			gl = g[i]
		}
		if wl != gl {
			fmt.Fprintf(&b, "line %d:\n  want %q\n  got  %q\n", i+1, wl, gl)
			if b.Len() > 2000 {
				break
			}
		}
	}
	return b.String()
}

// The light agents have no effort: a file's effort is taken out, its line
// alone, the comment after it with it and the comment above it kept; and the
// full agents' comes back after the model. An effort a line cannot be taken
// out of is refused.
func TestTheLightShapeTakesTheEffortOut(t *testing.T) {
	file := `application: sunrise-bakery
services:
  builder:
    type: agent
    agent:
      run: on_demand
      model: anthropic/claude-haiku-5-5
      # How hard it thinks.
      effort: low   # the small model's
      repository: true
      budget: {run: "$0.60"}
  steps-sunrise-bakery:
    type: agent
    agent:
      run: on_demand
      model: anthropic/claude-haiku-5-5
      effort:
      budget: {run: "$0.60"}
`
	want := `application: sunrise-bakery
services:
  builder:
    type: agent
    agent:
      run: on_demand
      model: openrouter/deepseek/deepseek-v4.1-flash
      # How hard it thinks.
      repository: true
      budget: {run: "$0.60"}
  steps-sunrise-bakery:
    type: agent
    agent:
      run: on_demand
      model: openrouter/deepseek/deepseek-v4.1-flash
      budget: {run: "$0.60"}
`
	out, changed := applied(t, []byte(file), liteAlwaysOn)
	if !changed || string(out) != want {
		t.Fatalf("the rewrite:\n%s", lineDiff(want, string(out)))
	}
	if again, changed := applied(t, out, liteAlwaysOn); changed || !bytes.Equal(again, out) {
		t.Error("applying the light shape again changes it")
	}
	full, _ := applied(t, out, fullAlwaysOn)
	for _, w := range []string{"      model: anthropic/claude-sonnet-5-5\n      effort: medium\n      # How hard it thinks.\n",
		"      model: anthropic/claude-sonnet-5-5\n      effort: medium\n      budget: {run: \"$20\", month: \"$40\"}\n"} {
		if !strings.Contains(string(full), w) {
			t.Errorf("the full shape does not say %q:\n%s", w, full)
		}
	}

	agent := "application: sunrise-bakery\nservices:\n  builder:\n    type: agent\n"
	for _, c := range []struct{ name, file, says string }{
		{"a block", agent + "    agent:\n      run: on_demand\n      model: m\n      effort: |\n        low\n", "builder's effort is not written as one value on its line"},
		{"a flow mapping", agent + "    agent: {run: on_demand, model: m, effort: low}\n", "is written on one line"},
		{"an anchor", agent + "    agent:\n      run: on_demand\n      model: m\n      effort: &e low\n", "builder's effort is not written as one value on its line"},
	} {
		if _, _, err := ApplyShape([]byte(c.file), slug, liteAlwaysOn); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

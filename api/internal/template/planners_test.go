package template

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/og-inframan/rak/api/internal/config"
	"github.com/og-inframan/rak/api/internal/plans"
)

// RAK's two planners are services of RAK's own inframan.yaml, at the root of
// this repository, and their knowledge is this package's files: the design
// skills every app's repository is given. They are held here to the plan
// (docs/plans/plans-and-credits.md, The planners), and the light planner's
// instructions to the full one's spec.

// repoRoot is RAK's repository, three folders up from this package.
const repoRoot = "../../.."

type rakAgent struct {
	Run          string   `yaml:"run"`
	Instructions string   `yaml:"instructions"`
	Model        string   `yaml:"model"`
	Effort       string   `yaml:"effort"`
	Tools        []string `yaml:"tools"`
	Knowledge    []struct {
		Path string `yaml:"path"`
	} `yaml:"knowledge"`
	Inframan string            `yaml:"inframan"`
	Egress   []string          `yaml:"egress"`
	MCP      []map[string]any  `yaml:"mcp"`
	Budget   map[string]string `yaml:"budget"`
	Limits   map[string]any    `yaml:"limits"`
}

type rakService struct {
	Type        string            `yaml:"type"`
	Agent       *rakAgent         `yaml:"agent"`
	Scaling     map[string]any    `yaml:"scaling"`
	Env         map[string]string `yaml:"env"`
	Connections map[string]string `yaml:"connections"`
	Secrets     map[string]string `yaml:"secrets"`
}

func rakManifest(t *testing.T) (raw []byte, services map[string]*rakService) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(repoRoot, "inframan.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Application string                 `yaml:"application"`
		Services    map[string]*rakService `yaml:"services"`
	}
	if err := yaml.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if m.Application != "rak" {
		t.Fatalf("RAK's inframan.yaml is the application %q", m.Application)
	}
	return raw, m.Services
}

// The light planner is the planner on DeepSeek through Prod's OpenRouter
// connection, with no effort, and budgets of its own; everything else of it
// is the planner's.
func TestRAKsPlannersAreThePlans(t *testing.T) {
	raw, services := rakManifest(t)
	full, lite := services["planner"], services["planner-lite"]
	if full == nil || full.Agent == nil || lite == nil || lite.Agent == nil {
		t.Fatalf("RAK's inframan.yaml has no planner and planner-lite: %v", services)
	}
	for _, c := range []struct {
		name                        string
		s                           *rakService
		instructions, model, effort string
		budget                      map[string]string
	}{
		{"planner", full, "planner/AGENT.md", "anthropic/claude-opus-5-5", "medium",
			map[string]string{"conversation": "$8", "day": "$30", "month": "$150"}},
		{"planner-lite", lite, "planner/AGENT-lite.md", "openrouter/deepseek/deepseek-v4-pro-0813", "",
			map[string]string{"conversation": "$0.15", "day": "$5", "month": "$25"}},
	} {
		a := c.s.Agent
		if c.s.Type != "agent" || a.Run != "always" || a.Instructions != c.instructions || a.Model != c.model || a.Effort != c.effort {
			t.Errorf("%s is %s, %s, %s on %s at %s", c.name, c.s.Type, a.Run, a.Instructions, a.Model, a.Effort)
		}
		if !reflect.DeepEqual(a.Budget, c.budget) {
			t.Errorf("%s's budgets are %v, not %v", c.name, a.Budget, c.budget)
		}
		// Its instructions are a file of RAK's repository, which a release
		// reads whole (64 KiB at most).
		info, err := os.Stat(filepath.Join(repoRoot, filepath.FromSlash(a.Instructions)))
		if err != nil || info.Size() == 0 || info.Size() > 64<<10 {
			t.Errorf("%s's instructions %s: %v", c.name, a.Instructions, err)
		}
		// Its knowledge is this package's skills.
		for _, k := range a.Knowledge {
			got, err := filepath.Abs(filepath.Join(repoRoot, filepath.FromSlash(k.Path)))
			want, _ := filepath.Abs(filepath.Join("files", ".rak", "skills"))
			if err != nil || got != want {
				t.Errorf("%s's knowledge %s is not this package's skills", c.name, k.Path)
			}
		}
	}
	for _, same := range []struct {
		what       string
		full, lite any
	}{
		{"tools", full.Agent.Tools, lite.Agent.Tools},
		{"knowledge", full.Agent.Knowledge, lite.Agent.Knowledge},
		{"inframan", full.Agent.Inframan, lite.Agent.Inframan},
		{"egress", full.Agent.Egress, lite.Agent.Egress},
		{"MCP servers", full.Agent.MCP, lite.Agent.MCP},
		{"limits", full.Agent.Limits, lite.Agent.Limits},
		{"scaling", full.Scaling, lite.Scaling},
	} {
		if !reflect.DeepEqual(same.full, same.lite) {
			t.Errorf("the planners' %s differ: %v and %v", same.what, same.full, same.lite)
		}
	}
	if len(full.Agent.Knowledge) != 1 || len(full.Agent.MCP) != 1 {
		t.Errorf("the planner reads %v and calls %v", full.Agent.Knowledge, full.Agent.MCP)
	}

	// The api asks either, and counts credits at the plans' rates; the kit
	// charges an SMS at them.
	api, kit := services["api"], services["kit"]
	if api.Connections["PLANNER_URL"] != "service/rak/planner" || api.Connections["PLANNER_LITE_URL"] != "service/rak/planner-lite" {
		t.Errorf("the api's connections are %v", api.Connections)
	}
	rates := map[string]string{
		"RAK_PAISE_PER_DOLLAR": "8800", "RAK_PAISE_PER_CREDIT": "1000", "RAK_SMS_PAISE": "25",
	}
	if d := plans.DefaultRates; d.PaisePerDollar != 8800 || d.PaisePerCredit != 1000 || d.SMSPaise != 25 {
		t.Errorf("the plans' rates are %+v, not what RAK's inframan.yaml sets", d)
	}
	apiEnv := map[string]string{
		"RAK_KNATIVE_READY": "true", "RAK_FREE_DB_INSTALL": "", "RAK_ADMIN_EMAILS": "", "RAK_FREE_DAY_CAP_RUPEES": "500",
		"RAK_FREE_MONTH_CAP_RUPEES": "10000", "RAK_PLAN_SYNC_EVERY": "5m",
		// The origin a new app lets frame its pages, where none is set.
		"RAK_PUBLIC_URL": config.DefaultPublicURL,
	}
	for k, v := range rates {
		apiEnv[k] = v
	}
	for k, v := range apiEnv {
		if got, ok := api.Env[k]; !ok || got != v {
			t.Errorf("the api's %s is %q, not %q", k, got, v)
		}
	}
	for k, v := range rates {
		if got, ok := kit.Env[k]; !ok || got != v {
			t.Errorf("the kit's %s is %q, not %q", k, got, v)
		}
	}
	// A release naming a secret Prod lacks fails: Razorpay's are named once
	// a person has made them.
	if strings.Contains(strings.ToUpper(string(raw)), "RAZORPAY") {
		t.Error("RAK's inframan.yaml names Razorpay before its secrets exist")
	}
}

// specBlock is the spec a planner's instructions show, in its ```markdown
// block.
func specBlock(t *testing.T, doc, name string) string {
	t.Helper()
	start := strings.Index(doc, "```markdown\n")
	if start < 0 {
		t.Fatalf("%s shows no spec", name)
	}
	end := strings.Index(doc[start+len("```markdown\n"):], "\n```\n")
	if end < 0 {
		t.Fatalf("%s's spec does not end", name)
	}
	return doc[start : start+len("```markdown\n")+end]
}

// The light planner's instructions are the planner's for the bare minimum:
// much shorter, the same spec for the builders, every tool it has, and the
// limits the tools hold it to.
func TestTheLightPlannersInstructions(t *testing.T) {
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(repoRoot, "planner", name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	full, lite := read("AGENT.md"), read("AGENT-lite.md")
	if len(lite) > len(full)/2 {
		t.Errorf("AGENT-lite.md is %d bytes of AGENT.md's %d: it is for a small model", len(lite), len(full))
	}
	if specBlock(t, lite, "AGENT-lite.md") != specBlock(t, full, "AGENT.md") {
		t.Error("the light planner's spec is not the planner's: the builders read one spec")
	}
	words := strings.Join(strings.Fields(lite), " ")
	_, services := rakManifest(t)
	for _, server := range services["planner-lite"].Agent.MCP {
		tools, _ := server["tools"].([]any)
		for _, tool := range tools {
			if name := "rak_" + tool.(string); !strings.Contains(words, "`"+name+"`") {
				t.Errorf("AGENT-lite.md never names %s", name)
			}
		}
	}
	for _, want := range []string{
		"**one round of questions**, at most four", "**a plan of one to six steps, of which their plan builds step 1**",
		"**three palettes, then exactly one design**", "the later steps wait for Pro",
		"`backend: true` only where that version must save what people send", "a few words each",
		"`rak_propose_design` refuses a second", "`rak_get_project`'s `plan`",
		"exactly one", "Something else", "`other: false`", "`keep_look: true`", "`edits`", "Build with this design",
		"Never ask about technology", "Write in the customer's language",
	} {
		if !strings.Contains(words, want) {
			t.Errorf("AGENT-lite.md does not say %q", want)
		}
	}
	// The planner plans the whole app, frontend first, step 1 the frontend
	// alone, as RAK's tools hold it to.
	fullWords := strings.Join(strings.Fields(full), " ")
	for _, want := range []string{"`steps`: 1 to 6 steps, the whole app, frontend first", "and it is the frontend alone** (`backend: false`)",
		"`rak_propose_spec` refuses a step 1 that needs it", "`backend: true` where it needs the server",
		"every step `backend: false`, and never has a server or a database"} {
		if !strings.Contains(fullWords, want) {
			t.Errorf("AGENT.md does not say %q", want)
		}
	}
	// Every plan it plans for builds one step and shows one design, as it
	// says.
	for _, p := range plans.All() {
		if p.Agents == plans.AgentsLite && (p.MaxSteps != 1 || p.Designs != 1) {
			t.Errorf("%s is planned by the light planner, but has %d steps and %d designs", p.Name, p.MaxSteps, p.Designs)
		}
	}
	// What it reads from its knowledge, two short references, is in it.
	refs := regexp.MustCompile("`(reference/[a-z-]+\\.md)` of\\s+`(\\.rak/skills/[a-z-]+/)`").FindAllStringSubmatch(lite, -1)
	if n := len(regexp.MustCompile("`reference/[a-z-]+\\.md`").FindAllString(lite, -1)); len(refs) != 2 || n != 2 {
		t.Errorf("AGENT-lite.md reads %d references of its knowledge, %d of them by their skill", n, len(refs))
	}
	for _, ref := range refs {
		if _, err := os.Stat(filepath.Join("files", filepath.FromSlash(ref[2]+ref[1]))); err != nil {
			t.Errorf("AGENT-lite.md reads %s%s, which its knowledge does not have", ref[2], ref[1])
		}
	}
}

// Both planners tell a landing page from a web app (rak_propose_spec's
// kind) and design each with its own skill: a landing page with
// landing-page-design, a web app with Impeccable. Every skill file they name
// is in their knowledge.
func TestThePlannersKnowALandingPageFromAWebApp(t *testing.T) {
	for _, name := range []string{"AGENT.md", "AGENT-lite.md"} {
		b, err := os.ReadFile(filepath.Join(repoRoot, "planner", name))
		if err != nil {
			t.Fatal(err)
		}
		doc := string(b)
		words := strings.Join(strings.Fields(doc), " ")
		for _, want := range []string{"`kind`", "`landing_page`", "`web_app`", "landing-page-design", "Never invent proof",
			"one action", "sign in, order, book, search"} {
			if !strings.Contains(words, want) {
				t.Errorf("%s does not say %q", name, want)
			}
		}
		named := 0
		for _, m := range regexp.MustCompile("(\\.rak/skills/[a-z-]+/)([A-Za-z0-9_/-]+\\.md)").FindAllStringSubmatch(doc, -1) {
			named++
			if _, err := os.Stat(filepath.Join("files", filepath.FromSlash(m[1]+m[2]))); err != nil {
				t.Errorf("%s reads %s%s, which its knowledge does not have", name, m[1], m[2])
			}
		}
		for _, m := range regexp.MustCompile("`([A-Za-z0-9_/-]+\\.md)` of\\s+`(\\.rak/skills/[a-z-]+/)`").FindAllStringSubmatch(doc, -1) {
			named++
			if _, err := os.Stat(filepath.Join("files", filepath.FromSlash(m[2]+m[1]))); err != nil {
				t.Errorf("%s reads %s%s, which its knowledge does not have", name, m[2], m[1])
			}
		}
		if !strings.Contains(doc, ".rak/skills/landing-page-design/") || named < 2 {
			t.Errorf("%s names %d skill files, landing-page-design's not among them", name, named)
		}
	}
	b, err := os.ReadFile(filepath.Join(repoRoot, "planner", "AGENT.md"))
	if err != nil {
		t.Fatal(err)
	}
	words := strings.Join(strings.Fields(string(b)), " ")
	for _, want := range []string{"## A landing page or a web app", "- `kind`: `landing_page` or `web_app` (above);",
		"Ask only when it could be either", "**For a landing page, three ways the page persuades**",
		"for a landing page, `.rak/skills/landing-page-design/SKILL.md` (once in a conversation) and nothing of Impeccable",
		"A landing page is one step, or two"} {
		if !strings.Contains(words, want) {
			t.Errorf("AGENT.md does not say %q", want)
		}
	}
}

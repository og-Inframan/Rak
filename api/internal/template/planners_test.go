package template

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/og-inframan/rak/api/internal/config"
	"github.com/og-inframan/rak/api/internal/plans"
)

// RAK's two planners and its designer are services of RAK's own
// inframan.yaml, at the root of this repository, and their knowledge is this
// package's files: the design skills every app's repository is given. They
// are held here to the plan (docs/plans/plans-and-credits.md, The planners;
// docs/plans/opus-for-designs.md), and the light planner's instructions to
// the full one's spec.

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
	Inframan       string            `yaml:"inframan"`
	Egress         []string          `yaml:"egress"`
	MCP            []map[string]any  `yaml:"mcp"`
	Budget         map[string]string `yaml:"budget"`
	Limits         map[string]any    `yaml:"limits"`
	Repository     bool              `yaml:"repository"`
	Approve        []string          `yaml:"approve"`
	On             []map[string]any  `yaml:"on"`
	TimeoutMinutes int               `yaml:"timeout_minutes"`
	MaxTurns       int               `yaml:"max_turns"`
}

type rakService struct {
	Type        string            `yaml:"type"`
	Agent       *rakAgent         `yaml:"agent"`
	Scaling     map[string]any    `yaml:"scaling"`
	Env         map[string]string `yaml:"env"`
	Connections map[string]string `yaml:"connections"`
	Secrets     map[string]string `yaml:"secrets"`
	Resources   map[string]string `yaml:"resources"`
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

// The light planner is the planner on DeepSeek's flash model, the light
// builders' (liteAgent), through Prod's OpenRouter connection, with no
// effort, and budgets of its own; everything else of it is the planner's.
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
		// The planner is Sonnet: RAK keeps Opus for UI design, the
		// designer's (TestRAKsDesignerIsThePlannerOnOpus).
		{"planner", full, "planner/AGENT.md", "anthropic/claude-sonnet-5-5", "medium",
			map[string]string{"conversation": "$8", "day": "$30", "month": "$150"}},
		// The light planner is on the light builders' model.
		{"planner-lite", lite, "planner/AGENT-lite.md", liteAgent.model, "",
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
	if api.Connections["PLANNER_URL"] != "service/rak/planner" || api.Connections["PLANNER_LITE_URL"] != "service/rak/planner-lite" ||
		api.Connections["DESIGNER_URL"] != "service/rak/designer" {
		t.Errorf("the api's connections are %v", api.Connections)
	}
	rates := map[string]string{
		"RAK_PAISE_PER_DOLLAR": "8800", "RAK_PAISE_PER_CREDIT": "1000", "RAK_SMS_PAISE": "25",
	}
	if d := plans.DefaultRates; d.PaisePerDollar != 8800 || d.PaisePerCredit != 1000 || d.SMSPaise != 25 {
		t.Errorf("the plans' rates are %+v, not what RAK's inframan.yaml sets", d)
	}
	apiEnv := map[string]string{
		"RAK_KNATIVE_READY": "true", "RAK_FREE_DB_INSTALL": "rak-free-db", "RAK_FREE_DAY_CAP_RUPEES": "500",
		"RAK_FREE_MONTH_CAP_RUPEES": "10000", "RAK_PLAN_SYNC_EVERY": "5m",
		// The origin a new app lets frame its pages, where none is set.
		"RAK_PUBLIC_URL": config.DefaultPublicURL,
	}
	for k, v := range rates {
		apiEnv[k] = v
	}
	// The admin console has its admins, named by address.
	if got := api.Env["RAK_ADMIN_EMAILS"]; !strings.Contains(got, "@") {
		t.Errorf("the api's RAK_ADMIN_EMAILS is %q, not the admins' addresses", got)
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

// RAK's designer is the planner on Opus, which RAK keeps for UI design
// (docs/plans/opus-for-designs.md): the planner's instructions, knowledge,
// tools, MCP server, limits, replicas and resources, a budget of its own
// that fits three designs of a home screen in a conversation, and Opus at
// medium effort. No other always-on agent of RAK's is Opus.
func TestRAKsDesignerIsThePlannerOnOpus(t *testing.T) {
	_, services := rakManifest(t)
	planner, designer := services["planner"], services["designer"]
	if designer == nil || designer.Agent == nil || designer.Type != "agent" {
		t.Fatalf("RAK's inframan.yaml has no designer agent: %+v", designer)
	}
	a := designer.Agent
	if a.Run != "always" || a.Model != "anthropic/claude-opus-5-5" || a.Effort != "medium" {
		t.Errorf("the designer is %s on %s at %s", a.Run, a.Model, a.Effort)
	}
	if want := map[string]string{"conversation": "$3", "day": "$30", "month": "$150"}; !reflect.DeepEqual(a.Budget, want) {
		t.Errorf("the designer's budgets are %v, not %v", a.Budget, want)
	}
	for _, same := range []struct {
		what              string
		planner, designer any
	}{
		{"instructions", planner.Agent.Instructions, a.Instructions},
		{"tools", planner.Agent.Tools, a.Tools},
		{"knowledge", planner.Agent.Knowledge, a.Knowledge},
		{"inframan", planner.Agent.Inframan, a.Inframan},
		{"egress", planner.Agent.Egress, a.Egress},
		{"MCP servers", planner.Agent.MCP, a.MCP},
		{"limits", planner.Agent.Limits, a.Limits},
		{"scaling", planner.Scaling, designer.Scaling},
		// Resources are each sized by what it uses (#121), not held alike.
	} {
		if !reflect.DeepEqual(same.planner, same.designer) {
			t.Errorf("the planner's and the designer's %s differ: %v and %v", same.what, same.planner, same.designer)
		}
	}
	if designer.Scaling["min_replicas"] != 1 {
		t.Errorf("the designer runs %v replicas: a conversation lives in one pod", designer.Scaling["min_replicas"])
	}
	for name, s := range services {
		if s.Agent != nil && s.Agent.Run == "always" && name != "designer" && strings.Contains(s.Agent.Model, "opus") {
			t.Errorf("%s is %s: only the designer is Opus", name, s.Agent.Model)
		}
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
		"**one round of questions**, at most four", "**a plan of one to six steps** (`plan.max_steps`), every one of them built",
		"**three palettes, then exactly one design**", "as far as their credits pay",
		"`rak_propose_spec` refuses a step 1 that needs the server", "its `description` for the builder too",
		// Every change is a plan of steps, one made at a time.
		"every change is a plan", "`steps`, one to six", "A small ask is one step", "`amends`",
		"`rak_propose_design` refuses a second", "`rak_get_project`'s `plan`",
		"exactly one", "Something else", "`other: false`", "`keep_look: true`", "`edits`", "Build with this design",
		"Never ask about technology", "Write in the customer's language",
		// Step 1's description names its pages and data, for the builder.
		"its pages by name and path", "the Data it adds, each entity with its fields",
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
		"every step `backend: false`, and never has a server or a database",
		// A step's description names its pages and data: the builder reads
		// those sections of SPEC.md alone (buildtask.StepSections).
		"the pages it builds by their names and paths, as Pages names them", "the Data it adds, each entity with its main fields",
		// Every step is built on every plan, and every change is a plan.
		"on every plan, as far as their credits pay", "Pro does not build more steps", "every change is a plan",
		"A small ask (a bigger logo, a new price) is a plan of one step", "send `amends` with its `id`",
		"past six, propose the first six"} {
		if !strings.Contains(fullWords, want) {
			t.Errorf("AGENT.md does not say %q", want)
		}
	}
	// Every plan it plans for plans up to six steps, each built, and shows
	// one design, as it says.
	for _, p := range plans.All() {
		if p.Agents == plans.AgentsLite && (p.MaxSteps != 6 || p.Designs != 1) {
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

// Both planners tell the owner of Try again from step N only where the reads
// say there is one (first_build_resume), else that RAK's team restarts the
// build, and never say they restart one themselves.
func TestThePlannersTellOfTryAgainOnlyWhereItIs(t *testing.T) {
	for _, name := range []string{"AGENT.md", "AGENT-lite.md"} {
		b, err := os.ReadFile(filepath.Join(repoRoot, "planner", name))
		if err != nil {
			t.Fatal(err)
		}
		words := strings.Join(strings.Fields(string(b)), " ")
		for _, want := range []string{"`first_build_resume`", "**Try again from step N**", "RAK's team will restart",
			"yourself"} {
			if !strings.Contains(words, want) {
				t.Errorf("%s does not say %q", name, want)
			}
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

// RAK's own builder is an on-demand agent that changes this repository: a
// person runs it from the console and merges its pull request. It needs no
// approval and has no trigger, works in the repository with a shell, and
// reaches the hosts its toolchain (builder/tc.sh) downloads from, which are
// the versions the template's builders download.
func TestRAKsOwnBuilder(t *testing.T) {
	_, services := rakManifest(t)
	b := services["builder"]
	if b == nil || b.Type != "agent" || b.Agent == nil {
		t.Fatalf("RAK's inframan.yaml has no builder agent: %+v", b)
	}
	a := b.Agent
	if a.Run != "on_demand" || a.Instructions != "builder/AGENT.md" || a.Model != "anthropic/claude-opus-5-5" ||
		a.Effort != "high" || !a.Repository || a.Inframan != "none" || len(a.MCP) != 0 || len(a.Knowledge) != 0 {
		t.Errorf("RAK's builder is %+v", a)
	}
	if len(a.Approve) != 0 || len(a.On) != 0 {
		t.Errorf("RAK's builder waits for %v or starts on %v: a person runs it, and reads its pull request", a.Approve, a.On)
	}
	if want := []string{"read", "grep", "glob", "edit", "write", "bash", "todo"}; !reflect.DeepEqual(a.Tools, want) {
		t.Errorf("RAK's builder has the tools %v", a.Tools)
	}
	if want := map[string]string{"run": "$30", "month": "$150"}; !reflect.DeepEqual(a.Budget, want) || a.TimeoutMinutes != 60 || a.MaxTurns != 400 {
		t.Errorf("RAK's builder's budget %v, timeout %d, turns %d", a.Budget, a.TimeoutMinutes, a.MaxTurns)
	}
	if b.Resources["memory_limit"] == "" {
		t.Error("RAK's builder has no memory limit of its own: a Go build needs more than an agent's default")
	}
	// Its instructions, which a release reads whole (64 KiB at most).
	doc, err := os.ReadFile(filepath.Join(repoRoot, "builder", "AGENT.md"))
	if err != nil || len(doc) > 64<<10 {
		t.Fatalf("builder/AGENT.md: %d bytes, %v", len(doc), err)
	}
	words := strings.Join(strings.Fields(string(doc)), " ")
	for _, want := range []string{"og-Inframan/Rak", "`api/`", "`web/`", "`planner/`", "`api/internal/template/files/`",
		"`inframan.yaml`", "Read README.md", "`docs/plans/`", "smallest change", "`sh builder/tc.sh setup`",
		"`go test ./...`", "npx vitest run", "`npm run build`", "Never write a secret, a token or a model's name into a commit",
		"never change a budget, a model, a connection, a secret", "call `open_pull_request` once", "`partial: true`"} {
		if !strings.Contains(words, want) {
			t.Errorf("builder/AGENT.md does not say %q", want)
		}
	}
	// Its toolchain: the template's versions, from hosts it may reach.
	tc, err := os.ReadFile(filepath.Join(repoRoot, "builder", "tc.sh"))
	if err != nil {
		t.Fatal(err)
	}
	template, err := os.ReadFile(filepath.Join("files", ".rak", "tc.sh"))
	if err != nil {
		t.Fatal(err)
	}
	urls := regexp.MustCompile(`https://[^ "]+\.tar\.gz`)
	if got, want := urls.FindAllString(string(tc), -1), urls.FindAllString(string(template), -1); !reflect.DeepEqual(got, want) || len(got) != 2 {
		t.Errorf("builder/tc.sh downloads %v; the template's tc.sh, %v", got, want)
	}
	for _, u := range urls.FindAllString(string(tc), -1) {
		host := strings.SplitN(strings.TrimPrefix(u, "https://"), "/", 2)[0]
		if !slices.Contains(a.Egress, host) {
			t.Errorf("RAK's builder cannot reach %s, which its toolchain downloads from", host)
		}
	}
	for _, host := range []string{"registry.npmjs.org", "proxy.golang.org", "sum.golang.org"} {
		if !slices.Contains(a.Egress, host) {
			t.Errorf("RAK's builder cannot reach %s", host)
		}
	}
	for _, want := range []string{"cd \"$W/web\" && npm ci", "cd \"$W/api\" && go mod download", "GOWORK=off", "/.toolchain/"} {
		if !strings.Contains(string(tc), want) {
			t.Errorf("builder/tc.sh does not say %q", want)
		}
	}
}

// Both planners ask, or offer, the app's languages, and write them on the
// spec's Language line, its default first: the line the builders set the
// app's LANGUAGES from (.rak/frontend.md). A business in India is offered
// Hindi, English and Hinglish together.
func TestThePlannersAskTheAppsLanguages(t *testing.T) {
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(repoRoot, "planner", name))
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(strings.Fields(string(b)), " ")
	}
	full, lite := read("AGENT.md"), read("AGENT-lite.md")
	for name, doc := range map[string]string{"AGENT.md": full, "AGENT-lite.md": lite} {
		for _, want := range []string{
			"- Language: <the app's languages, its default first: one, such as English, or the ones people switch between, such as Hinglish, Hindi, English>",
			"Hindi, English and Hinglish", "in every language the spec gives",
		} {
			if !strings.Contains(doc, want) {
				t.Errorf("%s does not say %q", name, want)
			}
		}
	}
	for _, want := range []string{"## The app's languages", "the default first (the one the customer writes in",
		"`- Language: Hinglish, Hindi, English`", "the builder writes each other language", "the app's languages, as \"The app's languages\" below says"} {
		if !strings.Contains(full, want) {
			t.Errorf("AGENT.md does not say %q", want)
		}
	}
	if !strings.Contains(lite, "offer Hindi, English and Hinglish, all three, the one they write in first") {
		t.Error("AGENT-lite.md does not offer Hindi, English and Hinglish")
	}
	frame := strings.Join(strings.Fields(string(rendered(t)[".rak/frontend.md"])), " ")
	if !strings.Contains(frame, "app.js's LANGUAGES is SPEC.md's Language line, its default first") {
		t.Error(".rak/frontend.md does not set LANGUAGES from SPEC.md's Language line")
	}
}

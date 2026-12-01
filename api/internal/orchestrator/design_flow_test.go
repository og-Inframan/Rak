package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/buildtask"
	"github.com/og-inframan/rak/api/internal/store"
)

// The design flow (docs/plans/design-flow.md): a background build begun as a
// palette is chosen waits at go for Build with this design, then commits the
// spec, the design and the plan; the spec's steps are built one build each,
// a change accepted meanwhile first.

const stepsMarkdown = `# Ana's Bakery

## Overview

Ana's bakery in Pune sells cakes to order. Asia/Kolkata, INR, English.

## Users

People in town who want a cake for an occasion, and Ana, who bakes them.

## Pages

### Home (` + "`/`" + `)

The cakes, with prices.
`

var bakerySteps = []store.Step{
	{Title: "Browse cakes", Description: "The home page with the cakes and their prices."},
	{Title: "Order a cake", Description: "A form to order one, confirmed with a reference."},
	{Title: "See the orders", Description: "The admin page, behind the PIN."},
}

var warmPalette = store.Palette{
	Name: "Warm crust", Mood: "Golden and calm, like a bakery at dawn",
	Colors: store.PaletteColors{Background: "#FBF7F2", Surface: "#ffffff", Text: "#2b211b", Muted: "#6e5e53", Primary: "#9a3412", Accent: "#d97706"},
	Fonts:  store.Fonts{Heading: "Young Serif", Body: "Work Sans"},
}

const designHTML = "<!doctype html><html><head><title>Home</title></head><body><h1>Cakes, baked to order</h1></body></html>"

// proposeWithSteps proposes the bakery's spec in steps and chooses its
// palette, as the customer does before the designs.
func (e *env) proposeWithSteps(steps []store.Step) store.Spec {
	e.t.Helper()
	ctx := context.Background()
	sp, err := e.st.ProposeSpec(ctx, e.project.ID, store.SpecWebApp, "Bakery", "Cakes, ordered online.", stepsMarkdown, steps)
	if err != nil {
		e.t.Fatal(err)
	}
	if sp, err = e.st.ChooseSpecPalette(ctx, sp.ID, warmPalette); err != nil {
		e.t.Fatal(err)
	}
	e.spec = sp
	return sp
}

// buildWithDesign is the planner's design card and the customer's Build with
// this design: the spec accepted with it, and the build that goes on.
func (e *env) buildWithDesign() store.Build {
	e.t.Helper()
	ctx := context.Background()
	data, _ := json.Marshal(store.DesignCard{Name: "Counter", Idea: "The cakes first, as on the counter.", Palette: warmPalette, HTML: designHTML})
	m, err := e.st.AddMessage(ctx, store.Message{ProjectID: e.project.ID, Role: store.RoleAssistant, Kind: store.KindDesign, Text: "Counter", Data: data})
	if err != nil {
		e.t.Fatal(err)
	}
	_, b, err := e.st.QueueDesignBuild(ctx, e.spec.ID, store.ChosenDesign{MessageID: m.ID})
	if err != nil {
		e.t.Fatal(err)
	}
	return b
}

func (e *env) build1(id string) store.Build {
	e.t.Helper()
	b, err := e.st.Build(context.Background(), id)
	if err != nil {
		e.t.Fatal(err)
	}
	return b
}

func (e *env) project1() store.Project {
	e.t.Helper()
	p, err := e.st.Project(context.Background(), e.project.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	return p
}

const bakeryRepo = "rak-apps/bakery"

func TestTheBackgroundBuildWaitsAtGoAndBuildsWithTheDesign(t *testing.T) {
	e := newBareEnv(t)
	ctx := context.Background()
	e.proposeWithSteps(bakerySteps)
	bg, made, err := e.st.PrewarmBuild(ctx, e.project.ID)
	if err != nil || !made || bg.SpecID != "" {
		t.Fatalf("the background build is %+v, made %v, %v", bg, made, err)
	}
	e.build = bg

	// Repository and the builder's application, then a wait at go that
	// holds no worker: the app's own application waits for its first
	// version.
	e.runAll(e.engine("w1"))
	b := e.build1(bg.ID)
	if b.Status != store.BuildQueued || b.Stage != store.StageGo || b.NotBefore == nil || !b.NotBefore.Equal(e.clock.Now().Add(5*time.Second)) {
		t.Fatalf("the waiting build is %+v", b)
	}
	if w, _ := e.st.Worker(bg.ID); w != "" {
		t.Fatalf("%s holds a build that waits", w)
	}
	if p := e.project1(); p.Status != store.ProjectSpecProposed || p.RepoFullName != bakeryRepo || p.AppID != "" ||
		p.BuilderAppID == "" || p.Error != "" {
		t.Fatalf("the project is %+v", p)
	}
	if len(e.pf.made) != 1 || e.pf.made[0].Name != "bakery-builder" {
		t.Fatalf("applications made %+v", e.pf.made)
	}
	if e.gh.commits != 1 || e.gh.file(bakeryRepo, "SPEC.md") != "" || e.gh.file(bakeryRepo, "frontend/src/App.jsx") == "" {
		t.Fatalf("commits %d: the template with its starter app, and no SPEC.md", e.gh.commits)
	}
	// The app is the frontend alone: the kit's settings come with its
	// server (server_test.go), and its page may reach the kit already.
	if yaml := e.gh.file(bakeryRepo, "inframan.yaml"); strings.Contains(yaml, `RAK_KIT_KEY: "`) || strings.Contains(yaml, "\n    appstore:\n") {
		t.Fatalf("inframan.yaml gives the app a server before a step needs one:\n%s", yaml)
	}
	if !strings.Contains(e.gh.file(bakeryRepo, "frontend/nginx.conf"), "connect-src 'self' "+testKitURL+";") {
		t.Fatal("the frontend's CSP does not let it reach RAK Kit")
	}
	if len(e.pf.runs) != 0 {
		t.Fatal("the builder ran before a design was chosen")
	}

	// Not before its time; then a look that hands it back again, with no
	// second event.
	if ok, _ := e.engine("w1").RunOnce(ctx); ok {
		t.Fatal("a build was claimed before its not_before")
	}
	e.clock.Add(5 * time.Second)
	e.runAll(e.engine("w2"))
	if b := e.build1(bg.ID); b.Status != store.BuildQueued || b.Stage != store.StageGo {
		t.Fatalf("after a second look the build is %+v", b)
	}
	waits := 0
	for _, l := range e.messages(bg.ID) {
		if strings.HasPrefix(l, "go: The app's home is ready; waiting for a design to be chosen.") {
			waits++
		}
	}
	if waits != 1 {
		t.Fatalf("%d wait events", waits)
	}

	// Build with this design: the same build, given its spec, goes on at
	// once.
	given := e.buildWithDesign()
	if given.ID != bg.ID || given.SpecID != e.spec.ID || given.NotBefore != nil {
		t.Fatalf("Build with this design gave %+v", given)
	}
	if p := e.project1(); p.Status != store.ProjectBuilding {
		t.Fatalf("the project is %s", p.Status)
	}
	if _, err := e.engine("w1").RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	b = e.build1(bg.ID)
	if b.Status != store.BuildSucceeded || b.Step != 1 {
		t.Fatalf("the build is %+v", b)
	}
	// The go commit: one, that releases nothing.
	if e.gh.commits != 2 || !strings.Contains(e.gh.messages[1], "[skip ci]") || strings.Contains(e.gh.messages[0], "[skip ci]") {
		t.Fatalf("commits %d, %q", e.gh.commits, e.gh.messages)
	}
	if got := strings.Join(e.gh.committed[1], " "); got != "DESIGN.md PRODUCT.md SPEC.md design/home.html frontend/src/theme.css" {
		t.Fatalf("the go commit wrote %s", got)
	}
	if in := e.pf.inputs()[0]; !strings.HasPrefix(in, "Build step 1 of 3: Browse cakes. The home page with the cakes and their prices. "+
		buildtask.FrontendLine+" Later steps are for later runs: don't build them now, but don't make them harder.") {
		t.Fatalf("the builder was asked %q", in)
	}
	// It starts from the code map, and its own sections of SPEC.md.
	if in := e.pf.inputs()[0]; !strings.Contains(in, " "+buildtask.StepStart(e.spec, 1)+taskLines(1)+"\n\n(RAK build ") ||
		!strings.Contains(in, "`sh .rak/map.sh`") {
		t.Fatalf("the builder's start is not the code map's: %q", in)
	}
	lines := e.messages(bg.ID)
	for _, want := range []string{
		"go: Wrote SPEC.md, the design and the plan to rak-apps/bakery.",
		"run: The builder is building step 1 of 3, Browse cakes.",
		"done: Step 1 of 3, Browse cakes, is live at https://web-bakery.prod-1234abcd.inframan.live.",
	} {
		if !hasLine(lines, want) {
			t.Errorf("no event %q in\n%s", want, strings.Join(lines, "\n"))
		}
	}
	// Step 1 is live, and step 2 queued as it ended.
	p := e.project1()
	if p.Status != store.ProjectChanging || p.LiveURL == "" || p.Error != "" {
		t.Fatalf("the project is %+v", p)
	}
	bs := e.builds()
	if len(bs) != 2 || bs[1].Kind != store.BuildStep || bs[1].Step != 2 || bs[1].SpecID != e.spec.ID || bs[1].Status != store.BuildQueued {
		t.Fatalf("the builds are %+v", bs)
	}
}

func TestTheGoCommitsFiles(t *testing.T) {
	e := newBareEnv(t)
	e.proposeWithSteps(bakerySteps)
	e.build = e.buildWithDesign()
	if _, err := e.engine("w1").RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	spec := e.gh.file(bakeryRepo, "SPEC.md")
	if !strings.HasPrefix(spec, strings.TrimSpace(stepsMarkdown)+"\n\n## Kind\n\nA web app: ") || !strings.Contains(spec, "(.rak/skills/impeccable/SKILL.md).\n\n## Steps\n") ||
		!strings.Contains(spec, "1. **Browse cakes** The home page with the cakes and their prices.\n2. **Order a cake**") ||
		!strings.Contains(spec, "3. **See the orders** The admin page, behind the PIN.\n") {
		t.Fatalf("SPEC.md:\n%s", spec)
	}
	product := e.gh.file(bakeryRepo, "PRODUCT.md")
	for _, want := range []string{"<!-- impeccable:product-schema 1 -->", "## Users\n\nPeople in town who want a cake", "## Product Purpose\n\nAna's bakery in Pune", "RAK Kit"} {
		if !strings.Contains(product, want) {
			t.Errorf("PRODUCT.md does not say %q:\n%s", want, product)
		}
	}
	design := e.gh.file(bakeryRepo, "DESIGN.md")
	for _, want := range []string{"---\nname: \"Bakery\"", `  primary: "#9a3412"`, `fontFamily: "\"Young Serif\", system-ui, sans-serif"`,
		"The owner chose the palette **Warm crust**", "And the design **Counter**: The cakes first, as on the counter.",
		"The home screen follows design/home.html", "Surface mode (Impeccable): **Operate**"} {
		if !strings.Contains(design, want) {
			t.Errorf("DESIGN.md does not say %q:\n%s", want, design)
		}
	}
	if got := e.gh.file(bakeryRepo, "design/home.html"); got != designHTML+"\n" {
		t.Errorf("design/home.html is %q", got)
	}
	theme := e.gh.file(bakeryRepo, "frontend/src/theme.css")
	for _, want := range []string{
		`@import url("https://fonts.googleapis.com/css2?family=Young+Serif&family=Work+Sans&display=swap");`,
		"--color-background: #fbf7f2;", "--color-primary: #9a3412;", "--color-on-primary: #ffffff;",
		`--font-heading: "Young Serif", system-ui, sans-serif;`, `--font-body: "Work Sans", system-ui, sans-serif;`,
	} {
		if !strings.Contains(theme, want) {
			t.Errorf("theme.css does not say %q:\n%s", want, theme)
		}
	}
	// The go commit is the spec's alone, made again the same: a go stage
	// resumed elsewhere commits nothing more.
	before := e.gh.commits
	if _, err := e.gh.PutFiles(context.Background(), bakeryRepo, "main", goFiles(e.mustSpec()), goCommitMessage); err != nil || e.gh.commits != before {
		t.Fatalf("the go commit made again made a commit: %v", err)
	}
}

func (e *env) mustSpec() store.Spec {
	e.t.Helper()
	sp, err := e.st.Spec(context.Background(), e.spec.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	return sp
}

func TestABackgroundBuildNoOneBuildsWithIsCancelledAfterADay(t *testing.T) {
	e := newBareEnv(t)
	ctx := context.Background()
	e.proposeWithSteps(bakerySteps)
	bg, _, _ := e.st.PrewarmBuild(ctx, e.project.ID)
	e.build = bg
	e.runAll(e.engine("w1"))
	for i := 0; i < 3; i++ {
		e.clock.Add(8 * time.Hour)
		e.runAll(e.engine("w1"))
	}
	b := e.build1(bg.ID)
	if b.Status != store.BuildCancelled || b.FinishedAt == nil || !strings.Contains(b.Error, "No design was chosen within a day") {
		t.Fatalf("after a day the build is %+v", b)
	}
	if w, _ := e.st.Worker(bg.ID); w != "" {
		t.Fatalf("%s holds a cancelled build", w)
	}
	if !hasLine(e.messages(bg.ID), "go: No design was chosen within a day, so RAK stopped getting the app's home ready.") {
		t.Fatalf("events:\n%s", strings.Join(e.messages(bg.ID), "\n"))
	}
	if p := e.project1(); p.Status != store.ProjectSpecProposed || p.Error != "" {
		t.Fatalf("the project is %+v", p)
	}
	if ok, _ := e.engine("w1").RunOnce(ctx); ok {
		t.Fatal("a cancelled build was claimed")
	}

	// A design chosen later builds from where the background build got to:
	// a new build, the same repository and application.
	nb := e.buildWithDesign()
	if nb.ID == bg.ID || nb.Kind != store.BuildInitial || nb.Step != 1 {
		t.Fatalf("Build with this design queued %+v", nb)
	}
	e.build = nb
	e.runAll(e.engine("w1"))
	if e.gh.created != 1 || e.pf.created != e.appsPerProject() {
		t.Fatalf("repositories made %d, applications %d", e.gh.created, e.pf.created)
	}
	bs := e.builds()
	if len(bs) != 4 || bs[1].Status != store.BuildSucceeded || bs[3].Step != 3 || bs[3].Status != store.BuildSucceeded {
		t.Fatalf("the builds are %+v", bs)
	}
	if p := e.project1(); p.Status != store.ProjectLive {
		t.Fatalf("the project is %s", p.Status)
	}
}

// givenAsCancelled is the store as Build with this design reaches it at the
// moment the background build's cancel is written.
type givenAsCancelled struct {
	store.Store
	give func()
}

func (g *givenAsCancelled) UpdateBuild(ctx context.Context, b store.Build) error {
	if b.Status == store.BuildCancelled && g.give != nil {
		g.give()
		g.give = nil
	}
	return g.Store.UpdateBuild(ctx, b)
}

func TestADesignChosenAsTheWaitIsCancelledIsBuilt(t *testing.T) {
	e := newBareEnv(t)
	ctx := context.Background()
	e.proposeWithSteps(bakerySteps[:1])
	bg, _, _ := e.st.PrewarmBuild(ctx, e.project.ID)
	e.build = bg
	e.runAll(e.engine("w1"))
	e.clock.Add(25 * time.Hour)
	st := &givenAsCancelled{Store: e.st, give: func() { e.buildWithDesign() }}
	eng := New(e.config("w1"), st, e.pf, e.gh)
	if _, err := eng.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	b := e.build1(bg.ID)
	if b.Status != store.BuildSucceeded || b.SpecID != e.spec.ID {
		t.Fatalf("the build given a spec as it was cancelled is %+v", b)
	}
	if hasLine(e.messages(bg.ID), "No design was chosen") {
		t.Fatal("a build that went on says it was cancelled")
	}
	if p := e.project1(); p.Status != store.ProjectLive || len(e.builds()) != 1 {
		t.Fatalf("the project is %s with %d builds", p.Status, len(e.builds()))
	}
}

func TestADesignChosenWhileTheBuilderIsReleasedGoesStraightOn(t *testing.T) {
	e := newBareEnv(t)
	ctx := context.Background()
	e.proposeWithSteps(bakerySteps[:2])
	bg, _, _ := e.st.PrewarmBuild(ctx, e.project.ID)
	e.build = bg
	// Build with this design as the background build waits for its builder:
	// the spec it is given is not undone by its next write.
	e.pf.onAgent = func(looks int) {
		if looks == 2 {
			e.buildWithDesign()
		}
	}
	if _, err := e.engine("w1").RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	b := e.build1(bg.ID)
	if b.Status != store.BuildSucceeded || b.SpecID != e.spec.ID || b.Step != 1 {
		t.Fatalf("the build is %+v", b)
	}
	if hasLine(e.messages(bg.ID), "waiting for a design") {
		t.Fatal("the build waited for a design it had")
	}
	if !strings.Contains(e.gh.file(bakeryRepo, "SPEC.md"), "## Steps") {
		t.Fatal("no SPEC.md was committed")
	}
}

func TestStepsAreBuiltInTurn(t *testing.T) {
	e := newBareEnv(t)
	ctx := context.Background()
	e.proposeWithSteps(bakerySteps)
	e.build = e.buildWithDesign()
	eng := e.engine("w1")
	for n := 1; n <= 3; n++ {
		ok, err := eng.RunOnce(ctx)
		if !ok || err != nil {
			t.Fatalf("step %d: %v, %v", n, ok, err)
		}
		bs := e.builds()
		b := bs[n-1]
		if b.Status != store.BuildSucceeded || b.Step != n {
			t.Fatalf("step %d's build is %+v", n, b)
		}
		p := e.project1()
		if n < 3 {
			if p.Status != store.ProjectChanging || len(bs) != n+1 || bs[n].Kind != store.BuildStep || bs[n].Step != n+1 {
				t.Fatalf("after step %d: project %s, builds %+v", n, p.Status, bs)
			}
		} else if p.Status != store.ProjectLive || len(bs) != 3 || p.Error != "" {
			t.Fatalf("after the last step: project %+v, %d builds", p, len(bs))
		}
	}
	in := e.pf.inputs()
	if !strings.HasPrefix(in[1], "Build step 2 of 3: Order a cake. A form to order one, confirmed with a reference. "+buildtask.FrontendLine+
		" The steps before it are built and live: extend what is there. Later steps are for later runs") {
		t.Errorf("step 2's input is %q", in[1])
	}
	if !strings.HasPrefix(in[2], "Build step 3 of 3: See the orders. The admin page, behind the PIN. "+buildtask.FrontendLine+
		" The steps before it are built and live: extend what is there. It is the last step") {
		t.Errorf("step 3's input is %q", in[2])
	}
	// A later step is the builder's work on what is there: no commit of
	// RAK's.
	if e.gh.commits != 2 || e.gh.merges != 3 || e.pf.created != e.appsPerProject() {
		t.Fatalf("commits %d, merges %d, applications %d", e.gh.commits, e.gh.merges, e.pf.created)
	}
	if ok, _ := eng.RunOnce(ctx); ok {
		t.Fatal("a build after the last step")
	}
}

func TestAChangeAcceptedMidStepsRunsNext(t *testing.T) {
	e := newBareEnv(t)
	ctx := context.Background()
	e.proposeWithSteps(bakerySteps)
	e.build = e.buildWithDesign()
	var change store.ChangeRequest
	// The customer accepts a change while step 2 is being built: it waits,
	// and runs before step 3.
	e.pf.onAgent = func(looks int) {
		if looks == 4 {
			c, _ := e.st.ProposeChange(ctx, e.project.ID, "Show the cakes' sizes.")
			change, _ = e.st.AcceptChange(ctx, c.ID)
		}
	}
	e.runAll(e.engine("w1"))
	bs := e.builds()
	var kinds []string
	for _, b := range bs {
		if b.Status != store.BuildSucceeded {
			t.Fatalf("a build did not succeed: %+v", b)
		}
		kinds = append(kinds, fmt.Sprintf("%s:%d", b.Kind, b.Step))
	}
	if got := strings.Join(kinds, " "); got != "initial:1 step:2 change:0 step:3" {
		t.Fatalf("the builds ran as %s", got)
	}
	if bs[2].ChangeID != change.ID {
		t.Fatalf("the change build is of %q", bs[2].ChangeID)
	}
	if c, _ := e.st.Change(ctx, change.ID); c.Status != store.ChangeDone {
		t.Fatalf("the change is %s", c.Status)
	}
	if !strings.Contains(e.gh.file(bakeryRepo, "CHANGES.md"), "Show the cakes' sizes.") {
		t.Fatal("CHANGES.md does not say the change")
	}
	if p := e.project1(); p.Status != store.ProjectLive {
		t.Fatalf("the project is %s", p.Status)
	}
}

func TestAChangeTitledStepsPutsThoseStepsLive(t *testing.T) {
	e := newBareEnv(t)
	ctx := context.Background()
	e.proposeWithSteps(bakerySteps)
	e.build = e.buildWithDesign()
	// The customer asks for the rest of the app as a change while step 1 is
	// built, and the builder builds steps 2 and 3 in its pull request.
	e.pf.onAgent = func(looks int) {
		if looks == 1 {
			c, _ := e.st.ProposeChange(ctx, e.project.ID, "Build the rest of the app.")
			_, _ = e.st.AcceptChange(ctx, c.ID)
		}
	}
	titled := success
	titled.title = "Steps 2-3: Order a cake, and see the orders"
	e.pf.scripts = []runScript{success, titled}
	e.runAll(e.engine("w1"))
	bs := e.builds()
	var kinds []string
	for _, b := range bs {
		if b.Status != store.BuildSucceeded {
			t.Fatalf("a build did not succeed: %+v", b)
		}
		kinds = append(kinds, fmt.Sprintf("%s:%d", b.Kind, b.Step))
	}
	// No build of step 2 or 3 is queued after the change.
	if got := strings.Join(kinds, " "); got != "initial:1 change:0" {
		t.Fatalf("the builds ran as %s", got)
	}
	if bs[1].LiveThrough != 3 {
		t.Fatalf("the change put steps live through %d", bs[1].LiveThrough)
	}
	if n := store.LiveSteps(bs, e.spec.ID); n != 3 {
		t.Fatalf("%d steps are live", n)
	}
	if p := e.project1(); p.Status != store.ProjectLive || p.Error != "" {
		t.Fatalf("the project is %+v", p)
	}
}

func TestAStepsFailedReleaseIsFixedAsTheStep(t *testing.T) {
	e := newBareEnv(t)
	e.proposeWithSteps(bakerySteps[:2])
	e.build = e.buildWithDesign()
	// Step 1's release, step 2's (which fails), its fix's.
	e.pf.releases = []string{"succeeded", "failed", "succeeded"}
	e.runAll(e.engine("w1"))
	bs := e.builds()
	if len(bs) != 3 || bs[1].Kind != store.BuildStep || bs[1].Status != store.BuildFailed ||
		bs[2].Kind != store.BuildFix || bs[2].Step != 2 || bs[2].SpecID != e.spec.ID || bs[2].Status != store.BuildSucceeded {
		t.Fatalf("the builds are %+v", bs)
	}
	in := e.pf.inputs()[2]
	if !strings.HasPrefix(in, "You were building step 2 of 2, Order a cake, and its release failed.") || !strings.Contains(in, "npm ERR! build failed") {
		t.Fatalf("the fix was asked %q", in)
	}
	if !hasLine(e.messages(bs[2].ID), "done: Step 2 of 2, Order a cake, is live at") {
		t.Fatalf("the fix's events:\n%s", strings.Join(e.messages(bs[2].ID), "\n"))
	}
	if p := e.project1(); p.Status != store.ProjectLive || p.Error != "" {
		t.Fatalf("the project is %+v", p)
	}
}

func TestAStepThatFailsForGoodLeavesTheAppLive(t *testing.T) {
	e := newBareEnv(t)
	e.proposeWithSteps(bakerySteps)
	e.build = e.buildWithDesign()
	// Step 2's release and both its fixes fail.
	e.pf.releases = []string{"succeeded", "failed", "failed", "failed"}
	e.runAll(e.engine("w1"))
	bs := e.builds()
	if len(bs) != 4 {
		t.Fatalf("%d builds: %+v", len(bs), bs)
	}
	for _, b := range bs[1:] {
		if b.Status != store.BuildFailed || b.Step != 2 {
			t.Fatalf("a build of step 2: %+v", b)
		}
	}
	p := e.project1()
	if p.Status != store.ProjectLive || p.LiveURL == "" || !strings.HasPrefix(p.Error, "Step 2 of 3, Order a cake, did not go live: The app's release 4 failed, and RAK's 2 fixes did not mend it") {
		t.Fatalf("the project is %+v", p)
	}
	if ok, _ := e.engine("w1").RunOnce(context.Background()); ok {
		t.Fatal("step 3 was built after step 2 failed for good")
	}
}

func TestAnOldSpecWithNoStepsIsOneStep(t *testing.T) {
	e := newEnv(t) // a spec from before steps, accepted with no design
	e.runAll(e.engine("w1"))
	_, b := e.reload()
	e.checkLive(b, 1, 1)
	if len(e.builds()) != 1 || b.Step != 1 {
		t.Fatalf("builds %+v", e.builds())
	}
	if !strings.HasPrefix(e.pf.inputs()[0], "Build the app SPEC.md describes. "+buildtask.SpecStart+"\n") {
		t.Fatalf("the builder was asked %q", e.pf.inputs()[0])
	}
	if got := e.gh.file(bakeryRepo, "SPEC.md"); got != strings.TrimSpace(specMarkdown)+"\n\n"+kindSection(store.Spec{}) || e.gh.file(bakeryRepo, "DESIGN.md") != "" {
		t.Fatalf("SPEC.md %q, and a DESIGN.md of no palette", got)
	}
	if !hasLine(e.messages(b.ID), "done: The app is live at") {
		t.Fatal("the build says nothing of a step")
	}
}

func TestABackgroundBuildThatFailsLeavesTheProjectAlone(t *testing.T) {
	e := newBareEnv(t)
	ctx := context.Background()
	e.proposeWithSteps(bakerySteps)
	e.pf.status, e.pf.statusWhy = "failing", "Its release failed: the image could not be built."
	bg, _, _ := e.st.PrewarmBuild(ctx, e.project.ID)
	e.build = bg
	e.runAll(e.engine("w1"))
	b := e.build1(bg.ID)
	if b.Status != store.BuildFailed || b.Stage != store.StageBuilder {
		t.Fatalf("the build is %+v", b)
	}
	if p := e.project1(); p.Status != store.ProjectSpecProposed || p.Error != "" {
		t.Fatalf("a background build's failure is the project's: %+v", p)
	}
	// Build with this design starts again from what it made.
	e.pf.status = ""
	e.build = e.buildWithDesign()
	e.runAll(e.engine("w1"))
	if p := e.project1(); p.Status != store.ProjectLive || e.gh.created != 1 || e.pf.created != e.appsPerProject() {
		t.Fatalf("project %s; repositories %d, applications %d", p.Status, e.gh.created, e.pf.created)
	}
}

func TestAnAppWithNoKitSecretIsNotMade(t *testing.T) {
	e := newEnv(t)
	cfg := e.config("w1")
	cfg.KitKeySecret = nil
	if _, err := New(cfg, e.st, e.pf, e.gh).RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	_, b := e.reload()
	if b.Status != store.BuildFailed || !strings.Contains(b.Error, "RAK Kit") || e.gh.commits != 0 {
		t.Fatalf("the build is %+v, %d commits", b, e.gh.commits)
	}
}

func TestTheStoreRefusesToCancelABuildGivenASpec(t *testing.T) {
	e := newBareEnv(t)
	ctx := context.Background()
	e.proposeWithSteps(bakerySteps)
	bg, _, _ := e.st.PrewarmBuild(ctx, e.project.ID)
	e.buildWithDesign()
	bg.Status = store.BuildCancelled
	if err := e.st.UpdateBuild(ctx, bg); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("a build given a spec was cancelled: %v", err)
	}
}

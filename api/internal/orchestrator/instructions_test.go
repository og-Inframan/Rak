package orchestrator

import (
	"bytes"
	"context"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
	"github.com/og-inframan/rak/api/internal/template"
)

// builtBefore is a project live since before the builders' instructions
// last changed: its builders' prompts are another's, they compact where
// Inframan does, and .rak/ has no code map or guide and an older toolchain.
// A change is queued.
func (e *env) builtBefore() {
	e.t.Helper()
	e.runAll(e.engine("w0"))
	if p, _ := e.reload(); p.Status != store.ProjectLive {
		e.t.Fatalf("the first build did not go live: %+v", p)
	}
	e.gh.mu.Lock()
	files := e.gh.repos[bakeryRepo].files
	yaml := regexp.MustCompile(`(?m)^          # How large[^\n]*\n(          #[^\n]*\n)*          limits:\n            compact_at: [0-9]+\n`).
		ReplaceAllString(string(files["inframan.yaml"]), "")
	yaml = regexp.MustCompile(`(?m)^          prompt: \|\n((            [^\n]*)?\n)+`).ReplaceAllString(yaml, "          prompt: |\n            You build the app, as RAK said once.\n")
	files["inframan.yaml"] = []byte(yaml)
	delete(files, ".rak/map.sh")
	delete(files, ".rak/guide.md")
	files[".rak/tc.sh"] = []byte("#!/bin/sh\n# an older toolchain\n")
	e.gh.mu.Unlock()
	ctx := context.Background()
	ch, _ := e.st.ProposeChange(ctx, e.project.ID, "Show prices in rupees.")
	ch, _ = e.st.AcceptChange(ctx, ch.ID)
	b, err := e.st.CreateBuild(ctx, store.Build{ProjectID: e.project.ID, Kind: store.BuildChange, ChangeID: ch.ID})
	if err != nil {
		e.t.Fatal(err)
	}
	e.build = b
}

// A project built before is given the builders' instructions and tools as
// the template has them now at its next build, in one commit that releases
// the builder's application, and its run waits for that release.
func TestABuildBringsTheBuildersUpToDate(t *testing.T) {
	e := newEnv(t)
	e.builtBefore()
	commits, calls := e.gh.commits, len(e.pf.calls)
	e.runAll(e.engine("w1"))
	p, b := e.reload()
	if b.Status != store.BuildSucceeded || p.Status != store.ProjectLive {
		t.Fatalf("build %+v, project %+v", b, p)
	}
	i := slices.Index(e.gh.messages, instructionsMessage)
	if i < commits || !slices.Equal(e.gh.committed[i], []string{".rak/guide.md", ".rak/map.sh", ".rak/tc.sh", "inframan.yaml"}) {
		t.Fatalf("commits %q, of %q", e.gh.messages, e.gh.committed)
	}
	// What it committed is the template's.
	if _, changed, err := template.ApplyInstructions([]byte(e.gh.file(bakeryRepo, "inframan.yaml")), "bakery"); err != nil || changed {
		t.Fatalf("the builders' instructions are not the template's: changed %v, %v", changed, err)
	}
	want, _ := template.BuilderFiles("bakery")
	for name, content := range want {
		if e.gh.file(bakeryRepo, name) != string(content) {
			t.Errorf("%s is not the template's", name)
		}
	}
	// The builder's release of it was waited for before the run.
	after := e.pf.calls[calls:]
	released := slices.Index(after, "Releases app-bakery-builder")
	run := slices.IndexFunc(after, func(c string) bool { return strings.HasPrefix(c, "RunAgent ") })
	if released < 0 || run < released {
		t.Fatalf("the calls after the commit: %q", after)
	}
	if !hasLine(e.messages(b.ID), "builder: Brought the builder's instructions and its code map up to date.") {
		t.Fatalf("events %v", e.messages(b.ID))
	}

	// The next build has nothing to bring: no commit of them.
	ctx := context.Background()
	ch, _ := e.st.ProposeChange(ctx, e.project.ID, "Show the prices in bold.")
	ch, _ = e.st.AcceptChange(ctx, ch.ID)
	e.build, _ = e.st.CreateBuild(ctx, store.Build{ProjectID: e.project.ID, Kind: store.BuildChange, ChangeID: ch.ID})
	e.runAll(e.engine("w1"))
	if n := strings.Count(strings.Join(e.gh.messages, "\n"), instructionsMessage); n != 1 {
		t.Fatalf("the instructions were committed %d times", n)
	}
}

// Tools alone up to date are a commit Inframan releases nothing for, and
// nothing is waited for.
func TestToolsAloneAreCommittedWithoutARelease(t *testing.T) {
	e := newEnv(t)
	e.runAll(e.engine("w0"))
	e.gh.mu.Lock()
	delete(e.gh.repos[bakeryRepo].files, ".rak/map.sh")
	e.gh.mu.Unlock()
	ctx := context.Background()
	ch, _ := e.st.ProposeChange(ctx, e.project.ID, "Show prices in rupees.")
	ch, _ = e.st.AcceptChange(ctx, ch.ID)
	e.build, _ = e.st.CreateBuild(ctx, store.Build{ProjectID: e.project.ID, Kind: store.BuildChange, ChangeID: ch.ID})
	_, before := releasesAsked(e.pf.calls)
	e.runAll(e.engine("w1"))
	i := slices.Index(e.gh.messages, instructionsMessage+skipCI)
	if i < 0 || !slices.Equal(e.gh.committed[i], []string{".rak/map.sh"}) {
		t.Fatalf("commits %q, of %q", e.gh.messages, e.gh.committed)
	}
	if _, builder := releasesAsked(e.pf.calls); builder != before {
		t.Fatalf("the builder's releases were read %d times", builder-before)
	}
}

// A release of the instructions that does not end, or fails, holds no build
// up for long: the builder builds with the ones it had.
func TestABuilderReleaseThatDoesNotEndIsPassedOver(t *testing.T) {
	for _, status := range []string{"pending", "failed"} {
		e := newEnv(t)
		e.builtBefore()
		e.pf.builderRelease = status
		e.runAll(e.engine("w1"))
		_, b := e.reload()
		if b.Status != store.BuildSucceeded {
			t.Fatalf("%s: build %+v", status, b)
		}
		want := "builder: The builder's new instructions did not release, so it builds with the ones it had."
		if status == "pending" {
			want = "builder: The builder's new instructions were not released within 20 minutes, so it builds with the ones it had."
		}
		if !hasLine(e.messages(b.ID), want) {
			t.Fatalf("%s: events %v", status, e.messages(b.ID))
		}
	}
}

// A file RAK cannot rewrite in place is left as it is, and the build goes
// on: the tools still come.
func TestAnInframanYAMLOfItsOwnIsLeft(t *testing.T) {
	e := newEnv(t)
	e.runAll(e.engine("w0"))
	e.gh.mu.Lock()
	files := e.gh.repos[bakeryRepo].files
	files["inframan.yaml"] = bytes.ReplaceAll(files["inframan.yaml"], []byte("      steps-bakery:\n        type: agent\n"), []byte("      steps-bakery: {type: agent}\n      x:\n        type: agent\n"))
	delete(files, ".rak/guide.md")
	before := string(files["inframan.yaml"])
	e.gh.mu.Unlock()
	ctx := context.Background()
	ch, _ := e.st.ProposeChange(ctx, e.project.ID, "Show prices in rupees.")
	ch, _ = e.st.AcceptChange(ctx, ch.ID)
	e.build, _ = e.st.CreateBuild(ctx, store.Build{ProjectID: e.project.ID, Kind: store.BuildChange, ChangeID: ch.ID})
	e.runAll(e.engine("w1"))
	if e.gh.file(bakeryRepo, "inframan.yaml") != before {
		t.Fatal("an inframan.yaml RAK cannot rewrite in place was rewritten")
	}
	if e.gh.file(bakeryRepo, ".rak/guide.md") == "" {
		t.Fatal("the tools did not come")
	}
}

// An account moved to another plan while its project's change is built (the
// plan sync passes a building project over) gets the plan's builders and
// hosting from the change's next step: that step's build commits the
// plan's shape, records it, and its run waits for the builder's release of
// the plan's agents. The next build has nothing to give.
func TestAPlanChangedWhileAChangeIsBuiltReachesItsNextStep(t *testing.T) {
	e := newEnv(t)
	e.onPlan(plans.Free, 8*plans.MilliPerCredit)
	e.runAll(e.engine("w0"))
	if p, _ := e.reload(); p.Status != store.ProjectLive || !strings.HasPrefix(p.AppliedShape, "lite/") {
		t.Fatalf("the first build: %+v", p)
	}
	// Moved to Pro, with a change's next step queued.
	e.onPlan(plans.Pro, 100*plans.MilliPerCredit)
	ctx := context.Background()
	ch, _ := e.st.ProposeChange(ctx, e.project.ID, "Show prices in rupees.")
	ch, _ = e.st.AcceptChange(ctx, ch.ID)
	b, err := e.st.CreateBuild(ctx, store.Build{ProjectID: e.project.ID, Kind: store.BuildChange, ChangeID: ch.ID})
	if err != nil {
		t.Fatal(err)
	}
	e.build = b
	commits, calls := e.gh.commits, len(e.pf.calls)
	e.runAll(e.engine("w1"))
	p, b := e.reload()
	if b.Status != store.BuildSucceeded || p.AppliedShape != "full/always_on" {
		t.Fatalf("build %+v, shape %q", b, p.AppliedShape)
	}
	i := slices.Index(e.gh.messages, "RAK: the Pro plan's agents and hosting")
	if i < commits || !slices.Equal(e.gh.committed[i], []string{"inframan.yaml"}) {
		t.Fatalf("commits %q, of %q", e.gh.messages[commits:], e.gh.committed[commits:])
	}
	full, _ := plans.ParseShape("full/always_on")
	if _, changed, err := template.ApplyShape([]byte(e.gh.file(bakeryRepo, "inframan.yaml")), "bakery", full); err != nil || changed {
		t.Fatalf("the file is not in Pro's shape: changed %v, %v", changed, err)
	}
	// The builder's release of Pro's agents was waited for before the run.
	after := e.pf.calls[calls:]
	released := slices.Index(after, "Releases app-bakery-builder")
	run := slices.IndexFunc(after, func(c string) bool { return strings.HasPrefix(c, "RunAgent ") })
	if released < 0 || run < released {
		t.Fatalf("the calls after the commit: %q", after)
	}
	if !hasLine(e.messages(b.ID), "builder: Gave the app its Pro plan's builders and hosting.") {
		t.Fatalf("events %v", e.messages(b.ID))
	}

	// The next build has nothing to give.
	ch, _ = e.st.ProposeChange(ctx, e.project.ID, "Show the prices in bold.")
	ch, _ = e.st.AcceptChange(ctx, ch.ID)
	e.build, _ = e.st.CreateBuild(ctx, store.Build{ProjectID: e.project.ID, Kind: store.BuildChange, ChangeID: ch.ID})
	e.runAll(e.engine("w1"))
	if n := strings.Count(strings.Join(e.gh.messages, "\n"), "RAK: the Pro plan's agents and hosting"); n != 1 {
		t.Fatalf("the shape was committed %d times", n)
	}
}

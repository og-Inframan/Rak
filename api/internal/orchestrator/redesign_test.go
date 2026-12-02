package orchestrator

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/store"
)

var nightPalette = store.Palette{
	Name: "Night shift", Mood: "Dark and quiet, a bakery after hours",
	Colors: store.PaletteColors{Background: "#14110f", Surface: "#1f1a17", Text: "#f5efe8", Muted: "#a39486", Primary: "#f59e0b", Accent: "#38bdf8"},
	Fonts:  store.Fonts{Heading: "Fraunces", Body: "Inter"},
}

const redesignHTML = "<!doctype html><html><body><h1>After hours</h1></body></html>"

// A change that builds a redesign commits the design the customer chose
// with CHANGES.md, at its first step, as a first build commits its own.
func TestARedesignsChangeCommitsItsDesign(t *testing.T) {
	e := newEnv(t)
	e.runAll(e.engine("w0"))
	if p, _ := e.reload(); p.Status != store.ProjectLive {
		t.Fatalf("the first build did not go live: %+v", p)
	}
	ctx := context.Background()
	r, err := e.st.StartRedesign(ctx, e.project.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.ChooseRedesignPalette(ctx, r.ID, nightPalette); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(store.DesignCard{Name: "Lamplight", Idea: "One cake at a time, under a lamp.", Palette: nightPalette, HTML: redesignHTML})
	m, err := e.st.AddMessage(ctx, store.Message{ProjectID: e.project.ID, Role: store.RoleAssistant, Kind: store.KindDesign, Text: "Lamplight", Data: data})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.PickRedesignDesign(ctx, r.ID, m.ID); err != nil {
		t.Fatal(err)
	}
	plan := store.ChangePlan{Title: "A new look", Description: "The app in its new design.", Steps: []store.ChangeStep{
		{Title: "The new look", Description: "The home screen as design/home.html shows it."},
		{Title: "Every other screen", Description: "The rest in the same language."},
	}}
	c, err := e.st.ProposeChangePlan(ctx, e.project.ID, plan)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.LinkRedesignChange(ctx, r.ID, c.ID); err != nil {
		t.Fatal(err)
	}
	if _, e.build, err = e.st.QueueChangeBuild(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	e.runAll(e.engine("w1"))
	if got := e.planKinds(); got != "initial:0:succeeded change:1:succeeded change:2:succeeded" {
		t.Fatalf("the builds ran as %s", got)
	}
	md := e.gh.file(bakeryRepo, "DESIGN.md")
	if !strings.Contains(md, "**Night shift**") || !strings.Contains(md, "**Lamplight**") || !strings.Contains(md, "#f59e0b") {
		t.Fatalf("DESIGN.md = %q", md)
	}
	if css := e.gh.file(bakeryRepo, "frontend/src/theme.css"); !strings.Contains(css, "--color-primary: #f59e0b;") || !strings.Contains(css, "Fraunces") {
		t.Fatalf("theme.css = %q", css)
	}
	if home := e.gh.file(bakeryRepo, "design/home.html"); home != redesignHTML+"\n" {
		t.Fatalf("design/home.html = %q", home)
	}
	if rs, _ := e.st.RedesignsOf(ctx, e.project.ID); len(rs) != 1 || rs[0].Status != store.RedesignDone {
		t.Fatalf("the redesigns %+v", rs)
	}
	if got := strings.Join(e.messages(e.build.ID), "\n"); !strings.Contains(got, "and the new design,") {
		t.Fatalf("the first step's events %q", got)
	}
}

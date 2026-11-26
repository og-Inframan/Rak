package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/store"
)

// The in-memory store keeps the Store interface's rules the orchestrator
// relies on.
func TestTheMemoryStoreKeepsTheStoresRules(t *testing.T) {
	ctx := context.Background()
	st := newMemStore()
	clock := time.Date(2026, 11, 25, 9, 0, 0, 0, time.UTC)
	st.now = func() time.Time { return clock }

	u, _ := st.UpsertGoogleUser(ctx, "A@Example.com", "A", "sub-1")
	if again, _ := st.UpsertGoogleUser(ctx, "a@example.com", "A", "sub-1"); again.ID != u.ID || u.Email != "a@example.com" {
		t.Errorf("a user signed in twice is %+v and %+v", u, again)
	}
	secret, _ := st.CreateSession(ctx, u.ID, time.Hour)
	if got, err := st.UserBySession(ctx, secret); err != nil || got.ID != u.ID {
		t.Errorf("a session's user is %+v, %v", got, err)
	}
	clock = clock.Add(2 * time.Hour)
	if _, err := st.UserBySession(ctx, secret); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("an expired session read as %v", err)
	}

	p1, _ := st.CreateProject(ctx, u.ID, "Sunrise Bakery!")
	p2, _ := st.CreateProject(ctx, u.ID, "sunrise bakery")
	if p1.Slug != "sunrise-bakery" || p2.Slug != "sunrise-bakery-2" || p1.Status != store.ProjectChatting {
		t.Errorf("slugs are %q and %q", p1.Slug, p2.Slug)
	}

	// A project is named from its plan while it has no repository, its slug
	// as Postgres makes one; kept once its repository is made.
	named, err := st.RenameProjectSlug(ctx, p2.ID, "Snip & Shine")
	if err != nil || named.Name != "Snip & Shine" || !store.SlugHasBase(named.Slug, "snip-shine") {
		t.Errorf("named %+v, %v", named, err)
	}
	if again, _ := st.RenameProjectSlug(ctx, p2.ID, "Snip  & Shine"); again.Slug != named.Slug {
		t.Errorf("named again %q, was %q", again.Slug, named.Slug)
	}
	named.RepoFullName = "rak-apps/" + named.Slug
	_ = st.UpdateProject(ctx, named)
	if _, err := st.RenameProjectSlug(ctx, p2.ID, "Glam"); !errors.Is(err, store.ErrConflict) {
		t.Errorf("a project with its repository renamed: %v", err)
	}
	if _, err := st.RenameProjectSlug(ctx, "nope", "Glam"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("no project: %v", err)
	}

	// Specs: a later proposal supersedes; only the newest is accepted, once.
	s1, _ := st.ProposeSpec(ctx, p1.ID, store.SpecWebApp, "One", "s", "m", nil)
	if p, _ := st.Project(ctx, p1.ID); p.Status != store.ProjectSpecProposed {
		t.Errorf("a project with a spec proposed is %s", p.Status)
	}
	s2, _ := st.ProposeSpec(ctx, p1.ID, store.SpecWebApp, "Two", "s", "m", nil)
	if s2.Version != 2 {
		t.Errorf("the second spec is version %d", s2.Version)
	}
	if _, err := st.AcceptSpec(ctx, s1.ID); !errors.Is(err, store.ErrConflict) {
		t.Errorf("a superseded spec was accepted: %v", err)
	}
	if _, err := st.AcceptSpec(ctx, s2.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AcceptSpec(ctx, s2.ID); !errors.Is(err, store.ErrConflict) {
		t.Errorf("a spec was accepted twice: %v", err)
	}

	// Builds: one at a time a project; a claim's lease; an expired lease
	// claimed again.
	b, err := st.CreateBuild(ctx, store.Build{ProjectID: p1.ID, Kind: store.BuildInitial, SpecID: s2.ID})
	if err != nil || b.Status != store.BuildQueued || b.Stage != store.StageRepo || b.Attempt != 1 {
		t.Fatalf("a new build is %+v, %v", b, err)
	}
	if _, err := st.CreateBuild(ctx, store.Build{ProjectID: p1.ID, Kind: store.BuildChange}); !errors.Is(err, store.ErrConflict) {
		t.Errorf("a second build of a project was made: %v", err)
	}
	claimed, ok, _ := st.ClaimBuild(ctx, "w1", 2*time.Minute)
	if !ok || claimed.ID != b.ID || claimed.Status != store.BuildRunning || claimed.StartedAt == nil {
		t.Fatalf("the claim is %+v, %v", claimed, ok)
	}
	if _, ok, _ := st.ClaimBuild(ctx, "w2", 2*time.Minute); ok {
		t.Error("a leased build was claimed again")
	}
	clock = clock.Add(time.Minute)
	claimed.Stage = store.StageApp
	_ = st.UpdateBuild(ctx, claimed) // renews the lease to 2 minutes from now
	clock = clock.Add(90 * time.Second)
	if _, ok, _ := st.ClaimBuild(ctx, "w2", 2*time.Minute); ok {
		t.Error("a build whose lease was renewed was claimed")
	}
	clock = clock.Add(time.Minute)
	again, ok, _ := st.ClaimBuild(ctx, "w2", 2*time.Minute)
	if !ok || again.ID != b.ID || again.Stage != store.StageApp {
		t.Errorf("a build whose lease ran out is %+v, %v", again, ok)
	}
	again.Status = store.BuildSucceeded
	_ = st.UpdateBuild(ctx, again)
	if _, err := st.ActiveBuild(ctx, p1.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a project whose build ended has an active build: %v", err)
	}
	if _, err := st.CreateBuild(ctx, store.Build{ProjectID: p1.ID, Kind: store.BuildFix}); err != nil {
		t.Errorf("a fix build after the last ended: %v", err)
	}

	// Conversations and messages.
	_, _ = st.AddConversation(ctx, p1.ID, "conv-1")
	if p, err := st.ProjectOfConversation(ctx, "conv-1"); err != nil || p.ID != p1.ID {
		t.Errorf("conv-1 is %+v's, %v", p, err)
	}
	_ = st.EndConversation(ctx, "conv-1")
	if _, err := st.CurrentConversation(ctx, p1.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("an ended conversation is current: %v", err)
	}
	for _, text := range []string{"a", "b", "c"} {
		_, _ = st.AddMessage(ctx, store.Message{ProjectID: p1.ID, Role: store.RoleUser, Text: text})
	}
	if ms, _ := st.Messages(ctx, p1.ID, 2); len(ms) != 2 || ms[0].Text != "b" || ms[1].Text != "c" {
		t.Errorf("the newest two messages are %+v", ms)
	}
}

// The design flow's rules (docs/plans/design-flow.md), as the orchestrator
// relies on them.
func TestTheMemoryStoreKeepsTheDesignFlowsRules(t *testing.T) {
	ctx := context.Background()
	st := newMemStore()
	clock := time.Date(2026, 11, 25, 9, 0, 0, 0, time.UTC)
	st.now = func() time.Time { return clock }
	u, _ := st.UpsertGoogleUser(ctx, "a@example.com", "A", "sub-1")
	p, _ := st.CreateProject(ctx, u.ID, "Bakery")

	// A design card's HTML is read by DesignHTML alone.
	data, _ := json.Marshal(store.DesignCard{Name: "Counter", Idea: "Cakes first.", HTML: "<!doctype html><html></html>"})
	m, _ := st.AddMessage(ctx, store.Message{ProjectID: p.ID, Role: store.RoleAssistant, Kind: store.KindDesign, Text: "Counter", Data: data})
	if strings.Contains(string(m.Data), "doctype") || !strings.Contains(string(m.Data), `"has_html":true`) {
		t.Errorf("a design card was answered with its HTML: %s", m.Data)
	}
	if got, _ := st.MessageByID(ctx, p.ID, m.ID); strings.Contains(string(got.Data), "doctype") {
		t.Errorf("MessageByID gave the HTML: %s", got.Data)
	}
	if html, err := st.DesignHTML(ctx, p.ID, m.ID); err != nil || html != "<!doctype html><html></html>" {
		t.Errorf("DesignHTML is %q, %v", html, err)
	}
	if text, _ := st.AddMessage(ctx, store.Message{ProjectID: p.ID, Role: store.RoleUser, Text: "hi"}); text.Kind != store.KindText {
		t.Errorf("a message of no kind is %q", text.Kind)
	}

	// Steps and a palette; a palette of an older spec refused.
	old, _ := st.ProposeSpec(ctx, p.ID, store.SpecWebApp, "One", "s", "m", nil)
	sp, _ := st.ProposeSpec(ctx, p.ID, store.SpecWebApp, "Two", "s", "m", []store.Step{{Title: "Browse"}, {Title: "Order"}})
	if sp.StepCount() != 2 {
		t.Errorf("the spec has %d steps", sp.StepCount())
	}
	if _, err := st.ChooseSpecPalette(ctx, old.ID, store.Palette{Name: "x"}); !errors.Is(err, store.ErrConflict) {
		t.Errorf("an older spec's palette was chosen: %v", err)
	}
	if got, _ := st.ChooseSpecPalette(ctx, sp.ID, store.Palette{Name: "Warm"}); got.Palette == nil || got.Palette.Name != "Warm" {
		t.Errorf("the palette chosen is %+v", got.Palette)
	}

	// The background build: one, with no spec; a wait handed back is not
	// claimed before its time, and no one holds it.
	bg, made, _ := st.PrewarmBuild(ctx, p.ID)
	if !made || bg.SpecID != "" || bg.Step != 1 || bg.Kind != store.BuildInitial {
		t.Fatalf("the background build is %+v, %v", bg, made)
	}
	if again, made, _ := st.PrewarmBuild(ctx, p.ID); made || again.ID != bg.ID {
		t.Errorf("a second background build: %+v", again)
	}
	claimed, _, _ := st.ClaimBuild(ctx, "w1", 2*time.Minute)
	later := clock.Add(5 * time.Second)
	claimed.Status, claimed.Stage, claimed.NotBefore = store.BuildQueued, store.StageGo, &later
	_ = st.UpdateBuild(ctx, claimed)
	if _, ok, _ := st.ClaimBuild(ctx, "w2", 2*time.Minute); ok {
		t.Error("a wait was claimed before its not_before")
	}

	// Build with this design: the background build given the spec, at once.
	_, given, err := st.QueueDesignBuild(ctx, sp.ID, store.ChosenDesign{MessageID: m.ID})
	if err != nil || given.ID != bg.ID || given.SpecID != sp.ID || given.NotBefore != nil {
		t.Fatalf("Build with this design gave %+v, %v", given, err)
	}
	full, _ := st.Spec(ctx, sp.ID)
	if full.Status != store.SpecAccepted || full.Design == nil || full.Design.Name != "Counter" || full.Design.HTML == "" {
		t.Errorf("the spec accepted is %+v", full)
	}
	if latest, _ := st.LatestSpec(ctx, p.ID); latest.Design == nil || latest.Design.HTML != "" {
		t.Errorf("LatestSpec gave the design's HTML")
	}
	if pr, _ := st.Project(ctx, p.ID); pr.Status != store.ProjectBuilding {
		t.Errorf("the project is %s", pr.Status)
	}
	// A cancel written by a holder that read the build before it was given
	// its spec is refused.
	claimed.Status, claimed.SpecID = store.BuildCancelled, ""
	if err := st.UpdateBuild(ctx, claimed); !errors.Is(err, store.ErrConflict) {
		t.Errorf("a build given a spec was cancelled: %v", err)
	}
	b, ok, _ := st.ClaimBuild(ctx, "w2", 2*time.Minute)
	if !ok || b.ID != bg.ID || b.SpecID != sp.ID {
		t.Fatalf("the build given its spec is claimed as %+v, %v", b, ok)
	}

	// A change accepted while it runs waits, and is what comes next in
	// place of the step.
	c, _ := st.ProposeChange(ctx, p.ID, "Bigger photos.")
	c, _ = st.AcceptChange(ctx, c.ID)
	if next, err := st.NextAcceptedChange(ctx, p.ID); err != nil || next.ID != c.ID {
		t.Errorf("the change waiting is %+v, %v", next, err)
	}
	b.Status = store.BuildSucceeded
	next, err := st.FinishBuildAndQueue(ctx, b, store.Build{Kind: store.BuildStep, SpecID: sp.ID, Step: 2})
	if err != nil || next.Kind != store.BuildChange || next.ChangeID != c.ID || next.Step != 0 {
		t.Fatalf("after the step came %+v, %v", next, err)
	}
	if _, err := st.NextAcceptedChange(ctx, p.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a change with its build still waits: %v", err)
	}
	cb, _, _ := st.ClaimBuild(ctx, "w1", 2*time.Minute)
	cb.Status = store.BuildSucceeded
	if made, err := st.FinishBuildAndQueue(ctx, cb, store.Build{}); err != nil || made.ID != "" {
		t.Errorf("nothing to queue made %+v, %v", made, err)
	}
	if _, err := st.ActiveBuild(ctx, p.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a build is active: %v", err)
	}
	if _, err := st.CreateBuild(ctx, store.Build{ProjectID: p.ID, Kind: store.BuildStep, Step: 1}); err == nil {
		t.Error("a step build of step 1 was made")
	}
}

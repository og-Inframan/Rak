package main

import (
	"context"
	"errors"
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

	// Specs: a later proposal supersedes; only the newest is accepted, once.
	s1, _ := st.ProposeSpec(ctx, p1.ID, "One", "s", "m", nil)
	if p, _ := st.Project(ctx, p1.ID); p.Status != store.ProjectSpecProposed {
		t.Errorf("a project with a spec proposed is %s", p.Status)
	}
	s2, _ := st.ProposeSpec(ctx, p1.ID, "Two", "s", "m", nil)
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

package main

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/store"
)

// The in-memory store keeps a notice once by its key, as the Postgres store
// does, and keeps a build's notice as it ends it.
func TestTheMemoryStoreKeepsNoticesOnce(t *testing.T) {
	ctx := context.Background()
	st := newMemStore()
	u, _ := st.UpsertGoogleUser(ctx, "a@example.com", "A", "sub-1")
	p, _ := st.CreateProject(ctx, u.ID, "Bakery")
	data, _ := json.Marshal(store.NoticeCard{Event: store.NoticeAllLive, Sentence: "Your app is live: https://web.example."})
	n := store.Notice{Key: "end:1", Message: store.Message{ProjectID: p.ID, Text: "Your app is live: https://web.example.", Data: data}}
	first, made, err := st.AddNotice(ctx, n)
	if err != nil || !made || first.Kind != store.KindNotice || first.Role != store.RoleAssistant {
		t.Fatalf("a notice %+v, %v, %v", first, made, err)
	}
	if again, made, err := st.AddNotice(ctx, n); err != nil || made || again.ID != first.ID {
		t.Fatalf("a notice kept again %+v, %v, %v", again, made, err)
	}
	if _, _, err := st.AddNotice(ctx, store.Notice{Key: "", Message: n.Message}); err == nil {
		t.Fatal("a notice with no key was kept")
	}

	sp, _ := st.ProposeSpec(ctx, p.ID, store.SpecWebApp, "t", "s", "m", []store.Step{{Title: "One"}, {Title: "Two"}})
	sp, _ = st.AcceptSpec(ctx, sp.ID)
	if _, err := st.CreateBuild(ctx, store.Build{ProjectID: p.ID, Kind: store.BuildInitial, SpecID: sp.ID}); err != nil {
		t.Fatal(err)
	}
	b, _, _ := st.ClaimBuild(ctx, "w1", 2*time.Minute)
	b.Status, b.Stage = store.BuildSucceeded, store.StageDone
	var given store.Build
	made2, err := st.FinishBuildAndNotify(ctx, b, store.Build{Kind: store.BuildStep, SpecID: sp.ID, Step: 2},
		func(m store.Build, _ *store.ChangeRequest) *store.Notice {
			given = m
			return &store.Notice{Key: "end:" + b.ID, Message: store.Message{Text: "Step 1 of 2, One, is live.", Data: data}}
		})
	if err != nil || made2.Step != 2 || given.ID != made2.ID {
		t.Fatalf("the step made %+v, the notice given %+v, %v", made2, given, err)
	}
	notices, _ := st.MessagesAfter(ctx, p.ID, first.ID, store.KindNotice)
	if len(notices) != 1 || notices[0].Text != "Step 1 of 2, One, is live." || notices[0].ProjectID != p.ID {
		t.Fatalf("the notices after the first %+v", notices)
	}
}

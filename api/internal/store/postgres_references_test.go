package store

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"
)

func referenceMessage(projectID, repo string) Message {
	data, _ := json.Marshal(ReferenceCard{Repo: repo, URL: "https://github.com/" + repo, Branch: "main", Commit: "0123456", Note: "the booking flow"})
	return Message{ProjectID: projectID, Role: RoleUser, Kind: KindReference, Text: "I'd like my app to do what this one does.", Data: data}
}

// A reference and the message attaching it are kept together, the message's
// card naming the reference; the project's newest is its current one, and
// another project's is never it.
func TestAReferenceIsAttachedWithItsMessage(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "ana@bakery.example")
	p, other := newProject(t, st, u, "Bakery"), newProject(t, st, u, "Salon")

	if _, err := st.CurrentReference(ctx, p.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a project with none: %v", err)
	}
	read := time.Date(2026, 11, 27, 9, 30, 0, 0, time.UTC)
	ref, msg, err := st.AttachReference(ctx, Reference{ProjectID: p.ID, Repo: "acme/cafe", URL: "https://github.com/acme/cafe",
		Branch: "main", Commit: "0123456789abcdef", License: "MIT", Description: "A café.", Files: 12, Digest: "# acme/cafe",
		Stage: ReferenceMidProject, AppRoutes: []string{"/", "/order"}, AppNotes: "## Code map", AppReadAt: &read},
		referenceMessage(p.ID, "acme/cafe"))
	if err != nil {
		t.Fatal(err)
	}
	if ref.ID == 0 || ref.Repo != "acme/cafe" || ref.Commit != "0123456789abcdef" || ref.Stage != ReferenceMidProject ||
		!reflect.DeepEqual(ref.AppRoutes, []string{"/", "/order"}) || ref.AppReadAt == nil || !ref.AppReadAt.Equal(read) {
		t.Fatalf("kept %+v", ref)
	}
	var card ReferenceCard
	if err := json.Unmarshal(msg.Data, &card); err != nil || card.ReferenceID != ref.ID || card.Note != "the booking flow" ||
		msg.Kind != KindReference || msg.Role != RoleUser || msg.ID == 0 {
		t.Fatalf("message %+v (%+v), %v", msg, card, err)
	}
	if msgs, _ := st.Messages(ctx, p.ID, 0); len(msgs) != 1 || msgs[0].ID != msg.ID || msgs[0].Kind != KindReference {
		t.Fatalf("the transcript is %+v", msgs)
	}
	got, err := st.CurrentReference(ctx, p.ID)
	if err != nil || got.ID != ref.ID || got.Digest != "# acme/cafe" || got.AppNotes != "## Code map" || got.License != "MIT" {
		t.Fatalf("current %+v, %v", got, err)
	}

	// Another one attached is the current one; the first is kept.
	second, _, err := st.AttachReference(ctx, Reference{ProjectID: p.ID, Repo: "acme/salon", URL: "https://github.com/acme/salon",
		Branch: "dev", Commit: "fedcba9876543210", Digest: "# acme/salon", Stage: ReferenceAtStart}, referenceMessage(p.ID, "acme/salon"))
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := st.CurrentReference(ctx, p.ID); got.ID != second.ID || got.AppReadAt != nil || len(got.AppRoutes) != 0 {
		t.Fatalf("current after another %+v", got)
	}
	if _, err := st.CurrentReference(ctx, other.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another project's: %v", err)
	}
}

// What a reference cannot be is refused, and nothing is kept of it.
func TestAReferenceRefusedKeepsNothing(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "ana@bakery.example")
	p, other := newProject(t, st, u, "Bakery"), newProject(t, st, u, "Salon")
	good := Reference{ProjectID: p.ID, Repo: "acme/cafe", URL: "https://github.com/acme/cafe", Branch: "main", Commit: "0123456",
		Digest: "# acme/cafe", Stage: ReferenceAtStart}
	for name, c := range map[string]struct {
		ref Reference
		msg Message
	}{
		"no digest":         {Reference{ProjectID: p.ID, Repo: "acme/cafe", Stage: ReferenceAtStart}, referenceMessage(p.ID, "acme/cafe")},
		"no stage":          {Reference{ProjectID: p.ID, Repo: "acme/cafe", Digest: "x"}, referenceMessage(p.ID, "acme/cafe")},
		"a text message":    {good, Message{ProjectID: p.ID, Role: RoleUser, Text: "hi"}},
		"the planner's":     {good, func() Message { m := referenceMessage(p.ID, "acme/cafe"); m.Role = RoleAssistant; return m }()},
		"another's message": {good, referenceMessage(other.ID, "acme/cafe")},
		"no project":        {Reference{ProjectID: newID(), Repo: "acme/cafe", Digest: "x", Stage: ReferenceAtStart}, referenceMessage(newID(), "x/y")},
	} {
		if _, _, err := st.AttachReference(ctx, c.ref, c.msg); err == nil {
			t.Errorf("%s was kept", name)
		}
	}
	if _, err := st.CurrentReference(ctx, p.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a refused reference was kept: %v", err)
	}
	if msgs, _ := st.Messages(ctx, p.ID, 0); len(msgs) != 0 {
		t.Fatalf("a refused reference's message was kept: %+v", msgs)
	}
}

// An uploaded .zip is kept as a reference with no address or branch, its
// source saying so; one with no source given is a repository's, and a source
// that is neither is refused.
func TestAnUploadIsKeptAsAReference(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "ravi@dairy.example")
	p := newProject(t, st, u, "Dairy")

	card, _ := json.Marshal(ReferenceCard{Source: ReferenceUpload, Repo: "milk-run", FileName: "milk-run.zip", Commit: "ab12cd34"})
	msg := Message{ProjectID: p.ID, Role: RoleUser, Kind: KindReference, Text: "I'd like my app to do what this one does.", Data: card}
	ref, kept, err := st.AttachReference(ctx, Reference{ProjectID: p.ID, Source: ReferenceUpload, Repo: "milk-run",
		Commit: "ab12cd34ef56", Files: 3, Digest: "# milk-run", Stage: ReferenceAtStart}, msg)
	if err != nil {
		t.Fatal(err)
	}
	if ref.Source != ReferenceUpload || ref.URL != "" || ref.Branch != "" || ref.Repo != "milk-run" {
		t.Fatalf("kept %+v", ref)
	}
	var said ReferenceCard
	if err := json.Unmarshal(kept.Data, &said); err != nil || said.Source != ReferenceUpload || said.FileName != "milk-run.zip" ||
		said.ReferenceID != ref.ID {
		t.Fatalf("card %+v, %v", said, err)
	}
	if got, err := st.CurrentReference(ctx, p.ID); err != nil || got.Source != ReferenceUpload {
		t.Fatalf("current %+v, %v", got, err)
	}

	repo, _, err := st.AttachReference(ctx, Reference{ProjectID: p.ID, Repo: "acme/cafe", URL: "https://github.com/acme/cafe",
		Branch: "main", Commit: "0123456", Digest: "# acme/cafe", Stage: ReferenceAtStart}, referenceMessage(p.ID, "acme/cafe"))
	if err != nil || repo.Source != ReferenceGitHub {
		t.Fatalf("a repository with no source given: %+v, %v", repo, err)
	}
	if _, _, err := st.AttachReference(ctx, Reference{ProjectID: p.ID, Source: "ftp", Repo: "x", Digest: "# x",
		Stage: ReferenceAtStart}, referenceMessage(p.ID, "x/y")); err == nil {
		t.Fatal("a source that is neither GitHub nor an upload was kept")
	}
}

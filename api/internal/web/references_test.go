package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/reference"
	"github.com/og-inframan/rak/api/internal/store"
)

// fakeReader is GitHub as the web API's reader of repositories: a snapshot,
// or an error, and what it was asked.
type fakeReader struct {
	mu     sync.Mutex
	err    error
	asked  []reference.Repo
	tokens []string
}

// Read answers a private snapshot where it is given a token.
func (f *fakeReader) Read(_ context.Context, repo reference.Repo, token string) (reference.Snapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, repo)
	f.tokens = append(f.tokens, token)
	if f.err != nil {
		return reference.Snapshot{}, f.err
	}
	return reference.Snapshot{Repo: "Acme/" + repo.Name, URL: "https://github.com/Acme/" + repo.Name, Branch: "main",
		Commit: "0123456789abcdef0123456789abcdef01234567", License: "MIT", Description: "A café's app.", Files: 40,
		Private: token != "",
		Digest:  "# Acme/" + repo.Name + "\n\n## Pages and routes\n\n- /menu (src/App.jsx)\n"}, nil
}

func (f *fakeReader) times() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.asked)
}

// fakeProjectFiles is RAK's GitHub App reading a project's own repository.
type fakeProjectFiles struct{ files map[string]string }

func (f fakeProjectFiles) File(_ context.Context, repo, branch, path string) ([]byte, error) {
	if text, ok := f.files[repo+"@"+branch+":"+path]; ok {
		return []byte(text), nil
	}
	return nil, errors.New("404")
}

func referenceRig(t *testing.T, reader *fakeReader, files fakeProjectFiles) *rig {
	t.Helper()
	return newRig(t, options{references: reader, projectFiles: files, ownOrg: "Rakthesoftwarebuilder"})
}

// At the start, the repository is read before the planner is asked, kept
// with the customer's message, and the planner is sent what to do with it.
func TestAttachingARepositoryAtTheStart(t *testing.T) {
	reader := &fakeReader{}
	r := referenceRig(t, reader, fakeProjectFiles{})
	c := r.customer("ana@bakery.example")
	pr := c.project("Ana's Bakery")

	events := c.send(pr.ID, map[string]any{"reference": map[string]string{
		"url": "https://github.com/acme/cafe/tree/main", "note": " The way it takes table bookings. "}})
	msg, ok := eventNamed(events, "message")
	if !ok {
		t.Fatalf("no message event: %v", events)
	}
	m := msg.data["message"].(map[string]any)
	if m["kind"] != "reference" || m["role"] != "user" {
		t.Fatalf("message = %v", m)
	}
	data := m["data"].(map[string]any)
	if data["repo"] != "Acme/cafe" || data["url"] != "https://github.com/Acme/cafe" || data["license"] != "MIT" ||
		data["note"] != "The way it takes table bookings." || data["reference_id"] == float64(0) {
		t.Fatalf("its card = %v", data)
	}
	if _, ok := eventNamed(events, "done"); !ok {
		t.Fatalf("the planner did not answer: %v", events)
	}
	if len(reader.asked) != 1 || reader.asked[0] != (reference.Repo{Owner: "acme", Name: "cafe", Branch: "main"}) {
		t.Fatalf("asked %+v", reader.asked)
	}
	sent := r.planner.sentMessages()
	if len(sent) != 1 || !strings.Contains(sent[0].text, "github.com/Acme/cafe") || !strings.Contains(sent[0].text, "rak_get_reference") ||
		!strings.Contains(sent[0].text, "suggest how its pages and journeys") ||
		!strings.Contains(sent[0].text, "What I like about it: The way it takes table bookings.") {
		t.Fatalf("the planner was sent %q", sent)
	}
	ref, err := r.store.CurrentReference(context.Background(), pr.ID)
	if err != nil || ref.Stage != store.ReferenceAtStart || ref.Repo != "Acme/cafe" || !strings.Contains(ref.Digest, "/menu") ||
		ref.AppReadAt != nil {
		t.Fatalf("kept %+v, %v", ref, err)
	}
}

// In the middle, the project's own app is read too, and the planner is asked
// to plan what it is missing.
func TestAttachingARepositoryInTheMiddle(t *testing.T) {
	reader := &fakeReader{}
	r := referenceRig(t, reader, fakeProjectFiles{files: map[string]string{
		"Rakthesoftwarebuilder/ana-s-bakery@main:frontend/src/App.jsx": `<Route index element={<Home />} /><Route path="/order" element={<Order />} />`,
		"Rakthesoftwarebuilder/ana-s-bakery@main:.rak/design-notes.md": "## Code map\n- frontend/src/pages/Order.jsx: the order form",
	}})
	c := r.customer("ana@bakery.example")
	pr := c.project("Ana's Bakery")
	p, _ := r.store.Project(context.Background(), pr.ID)
	p.Status, p.RepoFullName, p.LiveURL = store.ProjectLive, "Rakthesoftwarebuilder/ana-s-bakery", "https://web-bakery.example"
	if err := r.store.UpdateProject(context.Background(), p); err != nil {
		t.Fatal(err)
	}

	c.send(pr.ID, map[string]any{"reference": map[string]string{"url": "github.com/acme/cafe"}})
	ref, err := r.store.CurrentReference(context.Background(), pr.ID)
	if err != nil || ref.Stage != store.ReferenceMidProject || len(ref.AppRoutes) != 2 || ref.AppRoutes[1] != "/order" ||
		!strings.Contains(ref.AppNotes, "the order form") || ref.AppReadAt == nil {
		t.Fatalf("kept %+v, %v", ref, err)
	}
	if sent := r.planner.sentMessages(); len(sent) != 1 || !strings.Contains(sent[0].text, "compare its journeys with my app's") ||
		strings.Contains(sent[0].text, "What I like about it") {
		t.Fatalf("the planner was sent %q", sent)
	}
}

// What cannot be attached is refused before the planner is asked, and
// GitHub is asked nothing where the address alone refuses it.
func TestARepositoryThatCannotBeAttachedIsRefused(t *testing.T) {
	reader := &fakeReader{}
	r := referenceRig(t, reader, fakeProjectFiles{})
	c := r.customer("ana@bakery.example")
	pr := c.project("Ana's Bakery")
	path := "/api/projects/" + pr.ID + "/messages"

	for name, want := range map[string]struct {
		body   any
		status int
		code   string
	}{
		"not GitHub":    {map[string]any{"reference": map[string]string{"url": "https://gitlab.com/acme/cafe"}}, 400, "invalid_reference"},
		"no address":    {map[string]any{"reference": map[string]string{}}, 400, "invalid_reference"},
		"a long note":   {map[string]any{"reference": map[string]string{"url": "github.com/acme/cafe", "note": strings.Repeat("a", 601)}}, 400, "invalid_reference"},
		"RAK's own":     {map[string]any{"reference": map[string]string{"url": "https://github.com/rakthesoftwarebuilder/x"}}, 403, "reference_refused"},
		"with text too": {map[string]any{"text": "hi", "reference": map[string]string{"url": "github.com/acme/cafe"}}, 400, "invalid_message"},
		"not a token":   {map[string]any{"reference": map[string]string{"url": "github.com/acme/cafe", "token": "hunter2"}}, 400, "invalid_reference"},
	} {
		if status, code := c.refused("POST", path, want.body); status != want.status || code != want.code {
			t.Errorf("%s: %d %s", name, status, code)
		}
	}
	if reader.times() != 0 {
		t.Fatalf("GitHub was asked %d times", reader.times())
	}

	for name, want := range map[string]struct {
		err    error
		status int
		code   string
	}{
		"not public": {reference.ErrNotFound, 404, "reference_not_found"},
		"no token":   {reference.ErrTokenRefused, 403, "reference_token_refused"},
		"no access":  {reference.ErrTokenCannotRead, 403, "reference_token_no_access"},
		"no branch":  {reference.ErrNoBranch, 409, "reference_empty"},
		"empty":      {reference.ErrEmpty, 409, "reference_empty"},
		"busy":       {&reference.BusyError{RetryAfter: 90 * time.Second}, 503, "reference_unavailable"},
		"down":       {reference.ErrUnreachable, 503, "reference_unavailable"},
	} {
		reader.err = want.err
		resp := c.request("POST", path, map[string]any{"reference": map[string]string{"url": "https://github.com/acme/cafe"}}, true)
		var e apiError
		_ = json.NewDecoder(resp.Body).Decode(&e)
		resp.Body.Close()
		if resp.StatusCode != want.status || e.Code != want.code || e.Error == "" {
			t.Errorf("%s: %d %+v", name, resp.StatusCode, e)
		}
		if name == "busy" && resp.Header.Get("Retry-After") != "90" {
			t.Errorf("busy: Retry-After %q", resp.Header.Get("Retry-After"))
		}
		if name == "not public" && !strings.Contains(e.Error, "If the repository is private, give RAK a read-only token") {
			t.Errorf("not public: %q", e.Error)
		}
	}
	if sent := r.planner.sentMessages(); len(sent) != 0 {
		t.Fatalf("the planner was asked %q", sent)
	}
	if _, err := r.store.CurrentReference(context.Background(), pr.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("a refused repository was kept: %v", err)
	}
	msgs, _ := r.store.Messages(context.Background(), pr.ID, 0)
	for _, m := range msgs {
		if m.Kind == store.KindReference {
			t.Fatalf("a refused repository's message was kept: %+v", m)
		}
	}
}

// A server with no reader refuses one, saying so.
func TestNoReaderRefusesARepository(t *testing.T) {
	r := newRig(t, options{})
	c := r.customer("ana@bakery.example")
	pr := c.project("Ana's Bakery")
	if status, code := c.refused("POST", "/api/projects/"+pr.ID+"/messages",
		map[string]any{"reference": map[string]string{"url": "https://github.com/acme/cafe"}}); status != http.StatusServiceUnavailable ||
		code != "reference_unavailable" {
		t.Fatalf("%d %s", status, code)
	}
}

// The repository's message is seeded as the customer's, so a conversation
// started again knows it was attached.
func TestAReferenceIsSeededAsTheCustomersWords(t *testing.T) {
	msgs := []store.Message{{ID: 1, Role: store.RoleUser, Kind: store.KindReference,
		Text: "I'd like my app to do what this one does: github.com/acme/cafe."}}
	if seed := Seed(msgs, 2); !strings.Contains(seed, "Customer: I'd like my app to do what this one does: github.com/acme/cafe.") {
		t.Fatalf("seed = %q", seed)
	}
}

// A private repository is read with the customer's token, which reaches the
// reader alone: it is in no answer, message, kept row or log line.
func TestAPrivateRepositoryIsReadWithTheTokenAndTheTokenIsKeptNowhere(t *testing.T) {
	token := "github_pat_" + strings.Repeat("Q", 22) + "_" + strings.Repeat("w", 59)
	var logs bytes.Buffer
	reader := &fakeReader{}
	r := newRig(t, options{references: reader, ownOrg: "Rakthesoftwarebuilder",
		logger: slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))})
	c := r.customer("ana@bakery.example")
	pr := c.project("Ana's Bakery")

	resp := c.request("POST", "/api/projects/"+pr.ID+"/messages", map[string]any{"reference": map[string]string{
		"url": "https://github.com/acme/cafe", "token": " " + token + " "}}, true)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "event: done") {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	if len(reader.tokens) != 1 || reader.tokens[0] != token {
		t.Fatalf("the reader was given %q", reader.tokens)
	}
	ref, err := r.store.CurrentReference(context.Background(), pr.ID)
	if err != nil || !ref.Private {
		t.Fatalf("kept %+v, %v", ref, err)
	}
	msgs, _ := r.store.Messages(context.Background(), pr.ID, 0)
	var card store.ReferenceCard
	for _, m := range msgs {
		if m.Kind == store.KindReference {
			_ = json.Unmarshal(m.Data, &card)
			if !strings.Contains(m.Text, "a private repository I gave RAK access to") {
				t.Errorf("the planner is not told it is private: %q", m.Text)
			}
		}
	}
	if !card.Private {
		t.Errorf("the card does not say private: %+v", card)
	}
	if sent := r.planner.sentMessages(); len(sent) != 1 || strings.Contains(sent[0].text, token) {
		t.Fatalf("the planner was sent %q", sent)
	}
	// Anywhere a token could be left: the answer, every message and the
	// row as the store reads them back, and the logs.
	rows := fmt.Sprintf("%+v %+v %s", ref, msgs, ref.Digest)
	for where, text := range map[string]string{"answer": string(body), "store": rows, "logs": logs.String()} {
		if strings.Contains(text, token) || strings.Contains(text, strings.Repeat("w", 59)) {
			t.Errorf("the token is in the %s", where)
		}
	}
	if !strings.Contains(logs.String(), "private=true") {
		t.Errorf("the attach is not logged as private:\n%s", logs.String())
	}
}

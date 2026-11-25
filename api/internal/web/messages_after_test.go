package web

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/planner"
	"github.com/og-inframan/rak/api/internal/store"
)

// notice keeps a notice of the orchestrator's in the project's transcript.
func notice(t *testing.T, r *rig, projectID, key, sentence string) store.Message {
	t.Helper()
	data, _ := json.Marshal(store.NoticeCard{Event: store.NoticeLive, BuildID: key, BuildKind: store.BuildInitial,
		Step: 1, Steps: 2, Title: "Browse", URL: "https://web.example", Sentence: sentence})
	m, _, err := r.store.AddNotice(context.Background(), store.Notice{Key: key,
		Message: store.Message{ProjectID: projectID, Role: store.RoleAssistant, Kind: store.KindNotice, Text: sentence, Data: data}})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestMessagesAfterAPoint(t *testing.T) {
	r := newRig(t, options{})
	c := r.customer("after@example.com")
	pr := c.project("Bakery")
	c.chat(pr.ID, "I run a bakery.")
	n1 := notice(t, r, pr.ID, "end:one", "Step 1 of 2, Browse, is live: https://web.example. Now building step 2 of 2: Order.")
	c.chat(pr.ID, "Nice!")
	n2 := notice(t, r, pr.ID, "end:two", "All 2 steps are live: https://web.example.")

	var all struct{ Messages []store.Message }
	if status := c.do("GET", "/api/projects/"+pr.ID+"/messages", nil, &all); status != 200 || len(all.Messages) != 6 {
		t.Fatalf("the transcript %d: %+v", status, all.Messages)
	}
	if m := all.Messages[2]; m.ID != n1.ID || m.Kind != store.KindNotice || m.Role != store.RoleAssistant || !strings.Contains(string(m.Data), `"url":"https://web.example"`) {
		t.Fatalf("the notice in the transcript %+v", m)
	}

	// After the first notice: every message since, oldest first.
	var after struct {
		Messages []store.Message
		More     bool
	}
	if status := c.do("GET", fmt.Sprintf("/api/projects/%s/messages?after=%d", pr.ID, n1.ID), nil, &after); status != 200 ||
		len(after.Messages) != 3 || after.Messages[0].Text != "Nice!" || after.Messages[2].ID != n2.ID || after.More {
		t.Fatalf("after the first notice %d: %+v", status, after)
	}
	// The notices alone, and those after one.
	var notices struct{ Messages []store.Message }
	if status := c.do("GET", "/api/projects/"+pr.ID+"/messages?kind=notice", nil, &notices); status != 200 ||
		len(notices.Messages) != 2 || notices.Messages[0].ID != n1.ID || notices.Messages[1].ID != n2.ID {
		t.Fatalf("the notices %d: %+v", status, notices.Messages)
	}
	notices.Messages = nil
	if status := c.do("GET", fmt.Sprintf("/api/projects/%s/messages?kind=notice&after=%d", pr.ID, n1.ID), nil, &notices); status != 200 ||
		len(notices.Messages) != 1 || notices.Messages[0].ID != n2.ID {
		t.Fatalf("the notices after the first %d: %+v", status, notices.Messages)
	}
	notices.Messages = nil
	if status := c.do("GET", fmt.Sprintf("/api/projects/%s/messages?kind=notice&after=%d", pr.ID, n2.ID), nil, &notices); status != 200 ||
		notices.Messages == nil || len(notices.Messages) != 0 {
		t.Fatalf("after the newest %d: %+v", status, notices.Messages)
	}

	// What it refuses, and another customer's.
	for _, q := range []string{"after=-1", "after=x", "kind=poem"} {
		if status, code := c.refused("GET", "/api/projects/"+pr.ID+"/messages?"+q, nil); status != 400 || (code != "invalid_after" && code != "invalid_kind") {
			t.Errorf("%s: %d %s", q, status, code)
		}
	}
	other := r.customer("other@example.com")
	if status, code := other.refused("GET", "/api/projects/"+pr.ID+"/messages?kind=notice", nil); status != 404 || code != "not_found" {
		t.Fatalf("another customer's: %d %s", status, code)
	}
}

func TestASeedSaysANoticeIsRAKs(t *testing.T) {
	msgs := []store.Message{
		{ID: 1, Role: store.RoleUser, Text: "A booking page, please."},
		{ID: 2, Role: store.RoleAssistant, Text: "Here is the plan."},
		{ID: 3, Role: store.RoleAssistant, Kind: store.KindNotice, Text: "Step 1 of 2, Book, is live: https://web.example."},
		{ID: 4, Role: store.RoleUser, Text: "What's next?"},
	}
	seed := Seed(msgs, 4)
	want := SeedHeader + "\n\nCustomer: A booking page, please.\n\nPlanner: Here is the plan.\n\nRAK told the customer: Step 1 of 2, Book, is live: https://web.example."
	if seed != want {
		t.Fatalf("the seed is\n%s", seed)
	}
}

func TestANoticeKeptWhileThePlannerAnswersIsNoCardOfItsOwn(t *testing.T) {
	r := newRig(t, options{})
	c := r.customer("cards@example.com")
	pr := c.project("Bakery")
	r.planner.then(func(_, _ string, emit func(planner.Event)) error {
		emit(planner.Event{Kind: "tool", Tool: "rak_ask_questions", Summary: "Asked"})
		notice(t, r, pr.ID, "end:mid", "Your change is live: https://web.example.")
		emit(planner.Event{Kind: "text", Delta: "Here you are."})
		emit(planner.Event{Kind: "done"})
		return nil
	})
	events := c.chat(pr.ID, "Hello")
	if strings.Contains(names(events), "card") {
		t.Fatalf("a notice was streamed as the planner's card: %s", names(events))
	}
	msgs, _ := r.store.Messages(context.Background(), pr.ID, 0)
	var kinds []string
	for _, m := range msgs {
		kinds = append(kinds, string(m.Role)+":"+string(m.Kind))
	}
	if got := strings.Join(kinds, " "); got != "user:text tool:text assistant:notice assistant:text" {
		t.Fatalf("the transcript is %s", got)
	}
}

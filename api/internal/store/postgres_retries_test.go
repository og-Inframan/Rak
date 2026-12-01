package store

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

// retryRig is a project with a customer's message and the planner's answer
// to it: a step, a questions card, its words, and a notice of RAK's after.
type retryRig struct {
	st                      *Postgres
	u                       User
	p                       Project
	ask, step, card, answer Message
	notice                  Message
	staleBefore             time.Time
}

func newRetryRig(t *testing.T) *retryRig {
	t.Helper()
	st := testStore(t)
	ctx := context.Background()
	r := &retryRig{st: st, u: newUser(t, st, "retry@example.com")}
	r.p = newProject(t, st, r.u, "Retry")
	must(st.AddMessage(ctx, Message{ProjectID: r.p.ID, Role: RoleUser, Text: "An earlier message."}))
	must(st.AddMessage(ctx, Message{ProjectID: r.p.ID, Role: RoleAssistant, Text: "An earlier answer."}))
	r.ask = must(st.AddMessage(ctx, Message{ProjectID: r.p.ID, Role: RoleUser, Text: "A cake shop, please."}))
	r.step = must(st.AddMessage(ctx, Message{ProjectID: r.p.ID, Role: RoleTool, Text: "Looked at the plan"}))
	q := must(json.Marshal(QuestionsCard{Questions: []Question{{ID: "q1", Text: "Delivery?", Options: []Option{{Label: "Yes"}, {Label: "No"}}}}}))
	r.card = must(st.AddMessage(ctx, Message{ProjectID: r.p.ID, Role: RoleAssistant, Kind: KindQuestions, Text: "Questions", Data: q}))
	r.answer = must(st.AddMessage(ctx, Message{ProjectID: r.p.ID, Role: RoleAssistant, Text: "A first answer."}))
	n := noticeMessage(t, newID(), "Step 1 is live.")
	n.ProjectID = r.p.ID
	r.notice, _ = must2(st.AddNotice(ctx, Notice{Key: "live-1", Message: n}))
	r.staleBefore = time.Now().Add(-time.Hour)
	return r
}

func (r *retryRig) start(t *testing.T, in RetryStart) (ChatRetry, error) {
	t.Helper()
	in.ProjectID = r.p.ID
	if in.MessageID == 0 {
		in.MessageID = r.ask.ID
	}
	if in.Through == 0 {
		in.Through = r.answer.ID
	}
	if in.StaleBefore.IsZero() {
		in.StaleBefore = r.staleBefore
	}
	return r.st.StartRetry(context.Background(), in)
}

func ids(msgs []Message) []int64 {
	out := make([]int64, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, m.ID)
	}
	return out
}

func sameIDs(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// A retry marks the answer it replaces, which every read of the transcript
// then leaves out (a card of it too) but the admin console's, keeps RAK's
// notices, and ends with the planner's new answer.
func TestARetryReplacesTheLastAnswer(t *testing.T) {
	r := newRetryRig(t)
	st, ctx := r.st, context.Background()

	ex := must(st.LastExchange(ctx, r.p.ID))
	if ex.Message.ID != r.ask.ID || !sameIDs(ids(ex.After), []int64{r.step.ID, r.card.ID, r.answer.ID, r.notice.ID}) || ex.Retry != nil {
		t.Fatalf("the exchange is %+v", ex)
	}
	retry, err := r.start(t, RetryStart{Replace: []int64{r.step.ID, r.card.ID, r.answer.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if retry.Status != RetryRunning || retry.MessageID != r.ask.ID || retry.ByAdmin || retry.AfterMessageID != r.notice.ID ||
		retry.FinishedAt != nil || retry.UserID != r.u.ID {
		t.Fatalf("the retry is %+v", retry)
	}

	msgs := must(st.Messages(ctx, r.p.ID, 0))
	if got := ids(msgs); !sameIDs(got, []int64{msgs[0].ID, msgs[1].ID, r.ask.ID, r.notice.ID}) {
		t.Fatalf("the transcript is %v", got)
	}
	if _, err := st.MessageByID(ctx, r.p.ID, r.card.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a replaced card was read: %v", err)
	}
	if after := must(st.MessagesAfter(ctx, r.p.ID, r.ask.ID, "")); !sameIDs(ids(after), []int64{r.notice.ID}) {
		t.Fatalf("after the message: %v", ids(after))
	}
	all := must(st.MessagesWithReplaced(ctx, r.p.ID, 0))
	if len(all) != 7 {
		t.Fatalf("the admin's read is %d messages", len(all))
	}
	for _, m := range all {
		replaced := m.ID == r.step.ID || m.ID == r.card.ID || m.ID == r.answer.ID
		if replaced != (m.ReplacedAt != nil) || (replaced && m.ReplacedBy != retry.ID) || (!replaced && m.ReplacedBy != 0) {
			t.Fatalf("message %d reads %+v", m.ID, m)
		}
	}
	// The customer's last message is still theirs to see, and the exchange
	// is it with the notice after it, and the retry.
	ex = must(st.LastExchange(ctx, r.p.ID))
	if ex.Message.ID != r.ask.ID || !sameIDs(ids(ex.After), []int64{r.notice.ID}) || ex.Retry == nil || ex.Retry.ID != retry.ID {
		t.Fatalf("the exchange is %+v", ex)
	}
	if got, ok, err := st.RunningRetry(ctx, r.p.ID, r.staleBefore); err != nil || !ok || got.ID != retry.ID {
		t.Fatalf("the retry running is %+v, %v, %v", got, ok, err)
	}

	// Twice at once: refused.
	if _, err := r.start(t, RetryStart{Through: r.notice.ID}); !errors.Is(err, ErrRetryRunning) || !errors.Is(err, ErrConflict) {
		t.Fatalf("a second retry: %v", err)
	}

	reply := must(st.AddMessage(ctx, Message{ProjectID: r.p.ID, Role: RoleAssistant, Text: "A better answer."}))
	if err := st.FinishRetry(ctx, retry.ID, RetryAnswered, reply.ID, 4200); err != nil {
		t.Fatal(err)
	}
	// One ended already is left as it is.
	if err := st.FinishRetry(ctx, retry.ID, RetryFailed, 0, 0); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := st.RunningRetry(ctx, r.p.ID, r.staleBefore); ok {
		t.Fatal("still running")
	}
	got := must(st.RetriesOf(ctx, r.p.ID, 0))
	if len(got) != 1 || got[0].Status != RetryAnswered || got[0].ReplyID != reply.ID || got[0].CostMicros != 4200 || got[0].FinishedAt == nil {
		t.Fatalf("the retries are %+v", got)
	}
	if err := st.FinishRetry(ctx, retry.ID, RetryRunning, 0, 0); err == nil {
		t.Fatal("a retry was ended running")
	}
}

// A retry is refused where the conversation has moved on since it was read:
// another message of the customer's, another message the planner kept, or
// the message named not the last; a notice of RAK's is no move.
func TestARetryIsRefusedWhereTheConversationMovedOn(t *testing.T) {
	r := newRetryRig(t)
	st, ctx := r.st, context.Background()

	if _, err := r.start(t, RetryStart{MessageID: r.ask.ID - 1}); !errors.Is(err, ErrRetryMoved) {
		t.Fatalf("not the last message: %v", err)
	}
	// Read through the answer, and a notice kept since: not a move.
	n := noticeMessage(t, newID(), "Step 2 is live.")
	n.ProjectID = r.p.ID
	must2(st.AddNotice(ctx, Notice{Key: "live-2", Message: n}))
	step := must(st.AddMessage(ctx, Message{ProjectID: r.p.ID, Role: RoleTool, Text: "Another step"}))
	if _, err := r.start(t, RetryStart{Through: r.answer.ID}); !errors.Is(err, ErrRetryMoved) {
		t.Fatalf("a step kept since it was read: %v", err)
	}
	if _, err := r.start(t, RetryStart{Through: step.ID, Replace: []int64{r.step.ID, r.card.ID, r.answer.ID, step.ID}}); err != nil {
		t.Fatalf("read through it: %v", err)
	}
	if err := st.FinishRetry(ctx, must(st.LastExchange(ctx, r.p.ID)).Retry.ID, RetryFailed, 0, 0); err != nil {
		t.Fatal(err)
	}
	next := must(st.AddMessage(ctx, Message{ProjectID: r.p.ID, Role: RoleUser, Text: "Something else."}))
	if _, err := r.start(t, RetryStart{Through: next.ID}); !errors.Is(err, ErrRetryMoved) {
		t.Fatalf("another message of the customer's: %v", err)
	}
	if _, err := r.start(t, RetryStart{MessageID: next.ID, Through: next.ID}); err != nil {
		t.Fatalf("its own retry: %v", err)
	}
	// None of the customer's messages is ever replaced.
	if msgs := must(st.Messages(ctx, r.p.ID, 0)); len(msgs) == 0 || msgs[len(msgs)-1].ID != next.ID {
		t.Fatalf("the transcript is %v", ids(msgs))
	}
}

// A retry still running from before StaleBefore was lost with its process:
// it is ended failed, and another begins.
func TestALostRetryIsEndedByTheNext(t *testing.T) {
	r := newRetryRig(t)
	st, ctx := r.st, context.Background()
	lost, err := r.start(t, RetryStart{Replace: []int64{r.answer.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := st.RunningRetry(ctx, r.p.ID, time.Now().Add(time.Minute)); ok {
		t.Fatal("a retry begun before since read as running")
	}
	next, err := r.start(t, RetryStart{Through: r.notice.ID, StaleBefore: time.Now().Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	got := must(st.RetriesOf(ctx, r.p.ID, 0))
	if len(got) != 2 || got[0].ID != lost.ID || got[0].Status != RetryFailed || got[1].ID != next.ID || got[1].Status != RetryRunning {
		t.Fatalf("the retries are %+v", got)
	}
	if newest := must(st.RetriesOf(ctx, r.p.ID, 1)); len(newest) != 1 || newest[0].ID != next.ID {
		t.Fatalf("the newest is %+v", newest)
	}
}

// What the answer proposed is superseded as the retry begins, a project
// whose spec it was back to chatting; what the customer accepted of it, or
// built with one of its designs, keeps the answer.
func TestARetrySupersedesWhatTheAnswerProposed(t *testing.T) {
	r := newRetryRig(t)
	st, ctx := r.st, context.Background()
	spec := must(st.ProposeSpec(ctx, r.p.ID, SpecWebApp, "Cakes", "Order cakes", "# Cakes", nil))
	change := must(st.ProposeChange(ctx, r.p.ID, "A menu page"))
	if pr := must(st.Project(ctx, r.p.ID)); pr.Status != ProjectSpecProposed {
		t.Fatalf("the project is %s", pr.Status)
	}
	ex := must(st.LastExchange(ctx, r.p.ID))
	if len(ex.Specs) != 1 || ex.Specs[0].ID != spec.ID || len(ex.Changes) != 1 || ex.Changes[0].ID != change.ID {
		t.Fatalf("the proposals are %+v and %+v", ex.Specs, ex.Changes)
	}
	if _, err := r.start(t, RetryStart{Replace: []int64{r.answer.ID}}); err != nil {
		t.Fatal(err)
	}
	if got := must(st.Spec(ctx, spec.ID)); got.Status != SpecSuperseded {
		t.Fatalf("the spec is %s", got.Status)
	}
	if got := must(st.Change(ctx, change.ID)); got.Status != ChangeSuperseded {
		t.Fatalf("the change is %s", got.Status)
	}
	if pr := must(st.Project(ctx, r.p.ID)); pr.Status != ProjectChatting {
		t.Fatalf("the project is %s", pr.Status)
	}
	if _, err := st.AcceptSpec(ctx, spec.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("a replaced answer's spec was accepted: %v", err)
	}
	if _, err := st.AcceptChange(ctx, change.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("a replaced answer's change was accepted: %v", err)
	}
}

func TestARetryKeepsAnAnswerWhoseProposalWasAccepted(t *testing.T) {
	t.Run("its spec", func(t *testing.T) {
		r := newRetryRig(t)
		ctx := context.Background()
		spec := must(r.st.ProposeSpec(ctx, r.p.ID, SpecWebApp, "Cakes", "Order cakes", "# Cakes", nil))
		must(r.st.AcceptSpec(ctx, spec.ID))
		if _, err := r.start(t, RetryStart{Replace: []int64{r.answer.ID}}); !errors.Is(err, ErrRetryAccepted) {
			t.Fatalf("retried: %v", err)
		}
		if msgs := must(r.st.Messages(ctx, r.p.ID, 0)); len(msgs) != 7 {
			t.Fatalf("something was replaced: %v", ids(msgs))
		}
	})
	t.Run("its change", func(t *testing.T) {
		r := newRetryRig(t)
		ctx := context.Background()
		change := must(r.st.ProposeChange(ctx, r.p.ID, "A menu page"))
		must(r.st.AcceptChange(ctx, change.ID))
		if _, err := r.start(t, RetryStart{Replace: []int64{r.answer.ID}}); !errors.Is(err, ErrRetryAccepted) {
			t.Fatalf("retried: %v", err)
		}
	})
	t.Run("a design of it built with", func(t *testing.T) {
		st := testStore(t)
		ctx := context.Background()
		u := newUser(t, st, "design@example.com")
		p := newProject(t, st, u, "Designs")
		spec := must(st.ProposeSpec(ctx, p.ID, SpecWebApp, "Cakes", "Order cakes", "# Cakes", nil))
		must(st.ChooseSpecPalette(ctx, spec.ID, testPalette))
		choice := must(st.AddMessage(ctx, Message{ProjectID: p.ID, Role: RoleUser, Kind: KindChoice, Text: "I choose Sunrise.",
			Data: must(json.Marshal(ChoiceCard{MessageID: 1, Index: 0, Palette: testPalette}))}))
		design := must(st.AddMessage(ctx, Message{ProjectID: p.ID, Role: RoleAssistant, Kind: KindDesign, Text: "Search first",
			Data: designData(t, "Search first", "<html></html>")}))
		answer := must(st.AddMessage(ctx, Message{ProjectID: p.ID, Role: RoleAssistant, Text: "Here is a design."}))
		if _, _, err := st.QueueDesignBuild(ctx, spec.ID, ChosenDesign{MessageID: design.ID}); err != nil {
			t.Fatal(err)
		}
		_, err := st.StartRetry(ctx, RetryStart{ProjectID: p.ID, MessageID: choice.ID, Through: answer.ID,
			Replace: []int64{design.ID, answer.ID}, StaleBefore: time.Now().Add(-time.Hour)})
		if !errors.Is(err, ErrRetryAccepted) {
			t.Fatalf("retried: %v", err)
		}
	})
	t.Run("a design of a replaced answer is not built with", func(t *testing.T) {
		st := testStore(t)
		ctx := context.Background()
		u := newUser(t, st, "replaced@example.com")
		p := newProject(t, st, u, "Replaced")
		spec := must(st.ProposeSpec(ctx, p.ID, SpecWebApp, "Cakes", "Order cakes", "# Cakes", nil))
		must(st.ChooseSpecPalette(ctx, spec.ID, testPalette))
		choice := must(st.AddMessage(ctx, Message{ProjectID: p.ID, Role: RoleUser, Kind: KindChoice, Text: "I choose Sunrise.",
			Data: must(json.Marshal(ChoiceCard{MessageID: 1, Index: 0, Palette: testPalette}))}))
		design := must(st.AddMessage(ctx, Message{ProjectID: p.ID, Role: RoleAssistant, Kind: KindDesign, Text: "Search first",
			Data: designData(t, "Search first", "<html></html>")}))
		if _, err := st.StartRetry(ctx, RetryStart{ProjectID: p.ID, MessageID: choice.ID, Through: design.ID,
			Replace: []int64{design.ID}, StaleBefore: time.Now().Add(-time.Hour)}); err != nil {
			t.Fatal(err)
		}
		// The spec, proposed before the choice, is still the customer's.
		if got := must(st.Spec(ctx, spec.ID)); got.Status != SpecProposed {
			t.Fatalf("the spec is %s", got.Status)
		}
		if _, _, err := st.QueueDesignBuild(ctx, spec.ID, ChosenDesign{MessageID: design.ID}); !errors.Is(err, ErrNotFound) {
			t.Fatalf("built with a replaced design: %v", err)
		}
	})
}

// The customer's hourly limit counts their retries as messages; an admin's
// retry is not theirs.
func TestTheCustomersRetriesCountAsMessages(t *testing.T) {
	r := newRetryRig(t)
	st, ctx := r.st, context.Background()
	since := time.Now().Add(-time.Hour)
	before, _ := must2(st.CustomerMessagesSince(ctx, r.u.ID, since))
	retry, err := r.start(t, RetryStart{Replace: []int64{r.answer.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := must2(st.CustomerMessagesSince(ctx, r.u.ID, since)); n != before+1 {
		t.Fatalf("%d messages, %d before", n, before)
	}
	if err := st.FinishRetry(ctx, retry.ID, RetryFailed, 0, 0); err != nil {
		t.Fatal(err)
	}
	admin := newUser(t, st, "staff@rak.example")
	byAdmin, err := r.start(t, RetryStart{Through: r.notice.ID, ByAdmin: true, AdminID: admin.ID, AdminEmail: admin.Email})
	if err != nil {
		t.Fatal(err)
	}
	if !byAdmin.ByAdmin || byAdmin.AdminEmail != admin.Email || byAdmin.AdminID != admin.ID {
		t.Fatalf("the admin's retry is %+v", byAdmin)
	}
	if n, _ := must2(st.CustomerMessagesSince(ctx, r.u.ID, since)); n != before+1 {
		t.Fatalf("an admin's retry was counted: %d", n)
	}
	if _, err := r.start(t, RetryStart{ByAdmin: true}); err == nil || IsRetryRefusal(err) {
		t.Fatalf("an admin's retry that names no admin: %v", err)
	}
}

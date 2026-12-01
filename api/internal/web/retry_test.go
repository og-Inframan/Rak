package web

import (
	"context"
	"encoding/json"
	"io"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/og-inframan/rak/api/internal/planner"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// retry asks the planner again for its answer to the project's last message,
// as the web app does, and reads the answer's events; a refusal before the
// stream is its status and code.
func (c *customer) retry(projectID string, messageID int64) (int, string, []event) {
	c.rig.t.Helper()
	resp := c.request("POST", "/api/projects/"+projectID+"/messages/retry", map[string]any{"message_id": messageID}, true)
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		var e apiError
		_ = json.NewDecoder(resp.Body).Decode(&e)
		return resp.StatusCode, e.Code, nil
	}
	return 200, "", readEvents(c.rig.t, resp.Body)
}

// retryState is the project's Retry, as the chat reads it.
func (c *customer) retryState(projectID string) *retryState {
	c.rig.t.Helper()
	var out struct {
		Retry *retryState `json:"retry"`
	}
	if status := c.do("GET", "/api/projects/"+projectID+"/retry", nil, &out); status != 200 {
		c.rig.t.Fatalf("the retry's state %d", status)
	}
	return out.Retry
}

func idOf(v any) int64 {
	m, _ := v.(map[string]any)
	f, _ := m["id"].(float64)
	return int64(f)
}

func replacedOf(t *testing.T, events []event) []int64 {
	t.Helper()
	e, ok := eventNamed(events, "retry")
	if !ok {
		t.Fatalf("no retry event: %s", names(events))
	}
	var out []int64
	for _, v := range e.data["replaced"].([]any) {
		out = append(out, int64(v.(float64)))
	}
	return out
}

func transcriptOf(t *testing.T, c *customer, projectID string) []store.Message {
	t.Helper()
	var msgs struct{ Messages []store.Message }
	if status := c.do("GET", "/api/projects/"+projectID+"/messages", nil, &msgs); status != 200 {
		t.Fatalf("the transcript %d", status)
	}
	return msgs.Messages
}

// The customer's Retry sends their last message to the planner again, in a
// conversation of its own that is told what came before it and never the
// answer it replaces; the new answer takes the old one's place in the
// transcript, and is charged as a message is.
func TestTheCustomerAsksTheLastMessageAgain(t *testing.T) {
	r := newRig(t, options{})
	c := r.customer("again@example.com")
	pr := c.project("bakery")
	r.planner.then(says("Hello."), func(_, _ string, emit func(planner.Event)) error {
		emit(planner.Event{Kind: "tool", Tool: "rak_get_project", Summary: "Read the project"})
		emit(planner.Event{Kind: "text", Delta: "A first answer."})
		emit(planner.Event{Kind: "done", CostMicros: 1200})
		return nil
	}, says("A better answer."))
	c.chat(pr.ID, "Hi there")
	first := c.chat(pr.ID, "I sell bread")
	ask := idOf(first[0].data["message"])
	done, _ := eventNamed(first, "done")
	answer := idOf(done.data["message"])

	st := c.retryState(pr.ID)
	if st == nil || !st.Allowed || st.MessageID != ask || st.ReplyID != answer {
		t.Fatalf("the retry's state %+v", st)
	}
	before := c.balance()
	status, code, events := c.retry(pr.ID, ask)
	if status != 200 {
		t.Fatalf("retry %d %s", status, code)
	}
	if got := names(events); got != "retry,text,done" {
		t.Fatalf("events %s", got)
	}
	replaced := replacedOf(t, events)
	if len(replaced) != 2 || replaced[1] != answer {
		t.Fatalf("replaced %v (the answer %d)", replaced, answer)
	}
	retried, _ := eventNamed(events, "retry")
	if idOf(retried.data["message"]) != ask || retried.data["retry"].(map[string]any)["by_admin"] != false {
		t.Fatalf("the retry event %v", retried.data)
	}

	// A fresh conversation, told what was said before the message, then the
	// message once; never the answer it replaced.
	sent := r.planner.sentMessages()
	if len(sent) != 3 || sent[2].conv == sent[1].conv || sent[2].conv != "CONV2" {
		t.Fatalf("sent %+v", sent)
	}
	retry := sent[2].text
	if strings.Count(retry, "I sell bread") != 1 || !strings.HasSuffix(retry, "I sell bread") || strings.Contains(retry, "A first answer") ||
		!strings.Contains(retry, "Customer: Hi there") || !strings.Contains(retry, "Planner: Hello.") {
		t.Fatalf("the planner was sent %q", retry)
	}
	if conv, _ := r.store.CurrentConversation(context.Background(), pr.ID); conv.ID != "CONV2" {
		t.Fatalf("the conversation now is %s", conv.ID)
	}

	msgs := transcriptOf(t, c, pr.ID)
	var got []string
	for _, m := range msgs {
		got = append(got, string(m.Role)+":"+m.Text)
	}
	if strings.Join(got, "|") != "user:Hi there|assistant:Hello.|user:I sell bread|assistant:A better answer." {
		t.Fatalf("the transcript %v", got)
	}
	// Charged as a message is, once more.
	if after := c.balance(); after != before-11 {
		t.Fatalf("the balance went %d to %d", before, after)
	}
	entries, _ := r.store.CreditEntries(context.Background(), c.user.ID, 10)
	if len(entries) != 3 || !strings.HasSuffix(entries[0].RefID, "/retry-"+strconv.FormatInt(int64(mustEvent(t, events, "retry").data["retry"].(map[string]any)["id"].(float64)), 10)) {
		t.Fatalf("entries %+v", entries)
	}
	// Answered: it may be asked again.
	if st := c.retryState(pr.ID); st == nil || !st.Allowed || st.ReplyID != idOf(mustEvent(t, events, "done").data["message"]) {
		t.Fatalf("after the retry %+v", st)
	}
	retries, _ := r.pg.RetriesOf(context.Background(), pr.ID, 0)
	if len(retries) != 1 || retries[0].Status != store.RetryAnswered || retries[0].CostMicros != 1200 || retries[0].ByAdmin {
		t.Fatalf("the retries %+v", retries)
	}
}

func mustEvent(t *testing.T, events []event, name string) event {
	t.Helper()
	e, ok := eventNamed(events, name)
	if !ok {
		t.Fatalf("no %s event: %s", name, names(events))
	}
	return e
}

// A message the planner could not answer is retried from the customer's own
// message: RAK's note that it could not is replaced with the answer.
func TestAMessageWithNoAnswerIsAskedAgain(t *testing.T) {
	r := newRig(t, options{})
	c := r.customer("noanswer@example.com")
	pr := c.project("p")
	r.planner.then(func(_, _ string, emit func(planner.Event)) error {
		emit(planner.Event{Kind: "text", Delta: "Half an ans"})
		emit(planner.Event{Kind: "error", Code: "planner_failed", Message: "The planner stopped."})
		return nil
	}, says("A whole answer."))
	first := c.chat(pr.ID, "Make me an app")
	ask := idOf(first[0].data["message"])
	st := c.retryState(pr.ID)
	if st == nil || !st.Allowed || st.MessageID != ask || st.ReplyID != 0 {
		t.Fatalf("the retry's state %+v", st)
	}
	status, code, events := c.retry(pr.ID, ask)
	if status != 200 || names(events) != "retry,text,done" {
		t.Fatalf("retry %d %s %s", status, code, names(events))
	}
	if replaced := replacedOf(t, events); len(replaced) != 1 {
		t.Fatalf("replaced %v", replaced)
	}
	msgs := transcriptOf(t, c, pr.ID)
	if len(msgs) != 2 || msgs[1].Text != "A whole answer." {
		t.Fatalf("the transcript %+v", msgs)
	}
	// The note is kept for the admin console.
	all, _ := r.pg.MessagesWithReplaced(context.Background(), pr.ID, 0)
	if len(all) != 3 || all[1].Role != store.RoleSystem || !strings.HasPrefix(all[1].Text, PlannerFailedNote) || all[1].ReplacedAt == nil {
		t.Fatalf("everything %+v", all)
	}
}

// A retry waits its turn: not while the planner answers, not twice at once,
// and a new message waits for it.
func TestARetryWaitsItsTurn(t *testing.T) {
	r := newRig(t, options{})
	c := r.customer("turn@example.com")
	pr := c.project("p")

	// While the first answer is being written.
	release, started := make(chan struct{}), make(chan struct{})
	hold := func(words string) func(string, string, func(planner.Event)) error {
		return func(_, _ string, emit func(planner.Event)) error {
			emit(planner.Event{Kind: "text", Delta: words})
			close(started)
			<-release
			emit(planner.Event{Kind: "done", CostMicros: 1200})
			return nil
		}
	}
	r.planner.then(hold("Thinking."))
	var wg sync.WaitGroup
	wg.Add(1)
	var first []event
	go func() {
		defer wg.Done()
		_, _, first = c.chatWith(pr.ID, map[string]string{"text": "Hello"})
	}()
	<-started
	msgs := transcriptOf(t, c, pr.ID)
	ask := msgs[0].ID
	if status, code, _ := c.retry(pr.ID, ask); status != 409 || code != "answering" {
		t.Fatalf("while answering: %d %s", status, code)
	}
	if st := c.retryState(pr.ID); st == nil || st.Allowed || st.Code != "answering" || st.Reason == "" {
		t.Fatalf("the state while answering %+v", st)
	}
	close(release)
	wg.Wait()
	if names(first) != "message,text,done" {
		t.Fatalf("the first answer %s", names(first))
	}

	// While a retry runs.
	release, started = make(chan struct{}), make(chan struct{})
	r.planner.then(hold("Again."))
	wg.Add(1)
	var again []event
	go func() {
		defer wg.Done()
		_, _, again = c.retry(pr.ID, ask)
	}()
	<-started
	if status, code, _ := c.retry(pr.ID, ask); status != 409 || code != "retry_running" {
		t.Fatalf("twice at once: %d %s", status, code)
	}
	if status, code, _ := c.chatWith(pr.ID, map[string]string{"text": "Something else"}); status != 409 || code != "retry_running" {
		t.Fatalf("a new message while it runs: %d %s", status, code)
	}
	if st := c.retryState(pr.ID); st == nil || st.Allowed || st.Code != "retry_running" {
		t.Fatalf("the state while it runs %+v", st)
	}
	close(release)
	wg.Wait()
	if names(again) != "retry,text,done" {
		t.Fatalf("the retry %s", names(again))
	}
	if len(r.planner.sentMessages()) != 2 {
		t.Fatalf("sent %+v", r.planner.sentMessages())
	}
	// Ended: the next message goes.
	if status, code, _ := c.chatWith(pr.ID, map[string]string{"text": "Something else"}); status != 200 {
		t.Fatalf("after it: %d %s", status, code)
	}
}

// A retry names the customer's last message: none, another, or another
// customer's project is refused, and nothing reaches the planner.
func TestARetryNamesTheLastMessage(t *testing.T) {
	r := newRig(t, options{})
	c, eve := r.customer("last@example.com"), r.customer("eve@example.com")
	pr := c.project("p")
	if status, code, _ := c.retry(pr.ID, 1); status != 409 || code != "nothing_to_retry" {
		t.Fatalf("nothing said: %d %s", status, code)
	}
	if st := c.retryState(pr.ID); st != nil {
		t.Fatalf("a state with nothing said %+v", st)
	}
	first := c.chat(pr.ID, "One")
	c.chat(pr.ID, "Two")
	if status, code, _ := c.retry(pr.ID, idOf(first[0].data["message"])); status != 409 || code != "not_last" {
		t.Fatalf("not the last: %d %s", status, code)
	}
	if status, code, _ := c.retry(pr.ID, 0); status != 400 || code != "invalid_retry" {
		t.Fatalf("no message: %d %s", status, code)
	}
	if status, code, _ := eve.retry(pr.ID, 1); status != 404 || code != "not_found" {
		t.Fatalf("another customer: %d %s", status, code)
	}
	if status, code := eve.refused("GET", "/api/projects/"+pr.ID+"/retry", nil); status != 404 || code != "not_found" {
		t.Fatalf("another customer's state: %d %s", status, code)
	}
	if len(r.planner.sentMessages()) != 2 {
		t.Fatalf("sent %+v", r.planner.sentMessages())
	}
}

// What the answer replaced proposed is superseded as the retry begins: its
// spec, its change, its cards; none of them can be acted on after, and the
// new answer's proposal is the one shown.
func TestARetrySupersedesWhatItsAnswerProposed(t *testing.T) {
	r := newRig(t, options{plan: plans.Pro})
	ctx := context.Background()
	c := r.customer("supersede@example.com")
	pr := c.project("bakery")
	var oldSpec store.Spec
	var oldPalettes store.Message
	r.planner.then(func(_, _ string, emit func(planner.Event)) error {
		emit(planner.Event{Kind: "tool", Tool: "rak_propose_spec", Summary: "Wrote the plan"})
		oldSpec, _ = r.store.ProposeSpec(ctx, pr.ID, store.SpecWebApp, "Bakery v1", "s", "m", twoSteps)
		emit(planner.Event{Kind: "tool", Tool: "rak_propose_palettes", Summary: "Proposed palettes"})
		oldPalettes = palettesCard(t, r, pr.ID)
		emit(planner.Event{Kind: "text", Delta: "Here is a plan."})
		emit(planner.Event{Kind: "done", CostMicros: 1200})
		return nil
	}, func(_, _ string, emit func(planner.Event)) error {
		emit(planner.Event{Kind: "tool", Tool: "rak_propose_spec", Summary: "Wrote the plan"})
		if _, err := r.store.ProposeSpec(ctx, pr.ID, store.SpecWebApp, "Bakery v2", "s", "m", twoSteps); err != nil {
			t.Error(err)
		}
		emit(planner.Event{Kind: "text", Delta: "Here is a better plan."})
		emit(planner.Event{Kind: "done", CostMicros: 1200})
		return nil
	})
	first := c.chat(pr.ID, "A cake shop")
	ask := idOf(first[0].data["message"])
	if got, _ := r.store.Project(ctx, pr.ID); got.Status != store.ProjectSpecProposed {
		t.Fatalf("the project is %s", got.Status)
	}

	status, code, events := c.retry(pr.ID, ask)
	if status != 200 {
		t.Fatalf("retry %d %s", status, code)
	}
	if got := names(events); got != "retry,tool,spec,text,done" {
		t.Fatalf("events %s", got)
	}
	spec := mustEvent(t, events, "spec").data["spec"].(map[string]any)
	if spec["title"] != "Bakery v2" || spec["status"] != "proposed" {
		t.Fatalf("the new spec %v", spec)
	}
	if got, _ := r.store.Spec(ctx, oldSpec.ID); got.Status != store.SpecSuperseded {
		t.Fatalf("the old spec is %s", got.Status)
	}
	// The old card's palettes are no card to choose from.
	status, code, _ = c.chatWith(pr.ID, map[string]any{"choose": map[string]any{"message_id": oldPalettes.ID, "index": 0}})
	if status != 404 || code != "card_not_found" {
		t.Fatalf("a replaced card's palette chosen: %d %s", status, code)
	}
	// The transcript has the new answer's steps alone.
	var steps []string
	for _, m := range transcriptOf(t, c, pr.ID) {
		if m.Role == store.RoleTool || m.Kind == store.KindPalettes {
			steps = append(steps, m.Text)
		}
	}
	if strings.Join(steps, "|") != "Wrote the plan" {
		t.Fatalf("the steps %v", steps)
	}
}

// A change the answer proposed is superseded by its retry: it cannot be
// accepted after.
func TestARetrySupersedesTheChangeItsAnswerProposed(t *testing.T) {
	r := newRig(t, options{plan: plans.Pro})
	ctx := context.Background()
	c := r.customer("change@example.com")
	pr := c.project("bakery")
	pr.Status = store.ProjectLive
	if err := r.store.UpdateProject(ctx, pr); err != nil {
		t.Fatal(err)
	}
	var change store.ChangeRequest
	r.planner.then(func(_, _ string, emit func(planner.Event)) error {
		emit(planner.Event{Kind: "tool", Tool: "rak_propose_change", Summary: "Proposed a change"})
		change, _ = r.store.ProposeChange(ctx, pr.ID, "A menu page")
		emit(planner.Event{Kind: "text", Delta: "A menu page, then."})
		emit(planner.Event{Kind: "done", CostMicros: 1200})
		return nil
	}, says("Shall I add a menu page?"))
	first := c.chat(pr.ID, "Add a menu")
	if status, code, _ := c.retry(pr.ID, idOf(first[0].data["message"])); status != 200 {
		t.Fatalf("retry %d %s", status, code)
	}
	if got, _ := r.store.Change(ctx, change.ID); got.Status != store.ChangeSuperseded {
		t.Fatalf("the change is %s", got.Status)
	}
	if status, code := c.refused("POST", "/api/projects/"+pr.ID+"/changes/"+change.ID+"/accept", nil); status != 409 || code != "change_not_current" {
		t.Fatalf("a replaced answer's change accepted: %d %s", status, code)
	}
}

// Once the customer built with what the answer proposed, the answer stays:
// its retry is refused, saying why; a design of an answer replaced is not
// built with.
func TestAnAnswerBuiltWithIsNotAskedAgain(t *testing.T) {
	setUp := func(t *testing.T) (*rig, *customer, store.Project, store.Spec, store.Message, store.Message) {
		r := newRig(t, options{plan: plans.Pro})
		c := r.customer("built@example.com")
		pr := c.project("bakery")
		spec, _ := r.store.ProposeSpec(context.Background(), pr.ID, store.SpecWebApp, "Bakery", "s", "m", twoSteps)
		choice := chosen(t, r, pr.ID, spec.ID, sunrise)
		design := designCard(t, r, pr.ID, "Search first", sunrise)
		card(t, r, pr.ID, store.KindText, "Here is a design.", nil)
		return r, c, pr, spec, choice, design
	}
	t.Run("building", func(t *testing.T) {
		r, c, pr, spec, choice, design := setUp(t)
		if status, out := buildIt(c, pr.ID, spec.ID, design.ID); status != 202 {
			t.Fatalf("Build it: %d %v", status, out)
		}
		st := c.retryState(pr.ID)
		if st == nil || st.Allowed || st.Code != "answer_building" || !strings.Contains(st.Reason, "being built from this answer") {
			t.Fatalf("the state %+v", st)
		}
		if status, code, _ := c.retry(pr.ID, choice.ID); status != 409 || code != "answer_building" {
			t.Fatalf("retry %d %s", status, code)
		}
		if len(r.planner.sentMessages()) != 0 {
			t.Fatal("the planner was asked")
		}
		// Its build ended: the app was built from it.
		b, _ := r.store.ActiveBuild(context.Background(), pr.ID)
		b.Status = store.BuildFailed
		if _, err := r.store.FinishBuildAndQueue(context.Background(), b, store.Build{}); err != nil {
			t.Fatal(err)
		}
		if st := c.retryState(pr.ID); st == nil || st.Allowed || st.Code != "answer_built" {
			t.Fatalf("the state after %+v", st)
		}
	})
	t.Run("replaced", func(t *testing.T) {
		r, c, pr, spec, choice, design := setUp(t)
		r.planner.then(func(_, text string, emit func(planner.Event)) error {
			if !strings.Contains(text, "I choose Sunrise") {
				t.Errorf("the choice asked again: %q", text)
			}
			designCard(t, r, pr.ID, "Order first", sunrise)
			emit(planner.Event{Kind: "text", Delta: "Here is another."})
			emit(planner.Event{Kind: "done", CostMicros: 1200})
			return nil
		})
		status, code, events := c.retry(pr.ID, choice.ID)
		if status != 200 {
			t.Fatalf("retry %d %s", status, code)
		}
		if _, ok := eventNamed(events, "card"); !ok {
			t.Fatalf("no card: %s", names(events))
		}
		if status, out := buildIt(c, pr.ID, spec.ID, design.ID); status != 404 || out["code"] != "design_not_found" {
			t.Fatalf("built with a replaced design: %d %v", status, out)
		}
		// The spec, proposed before the choice, is the customer's still.
		if got, _ := r.store.Spec(context.Background(), spec.ID); got.Status != store.SpecProposed {
			t.Fatalf("the spec is %s", got.Status)
		}
	})
}

// The images a message carried are sent with it again.
func TestARetrySendsTheImagesAgain(t *testing.T) {
	r := newRig(t, options{plan: plans.Pro})
	c := r.customer("pictures@example.com")
	pr := c.project("bakery")
	id := c.imageID(pr.ID, "logo.png", logoPNG(t, 200, 200))
	first := c.send(pr.ID, map[string]any{"text": "My logo", "images": []string{id}})
	if status, code, _ := c.retry(pr.ID, idOf(first[0].data["message"])); status != 200 {
		t.Fatalf("retry %d %s", status, code)
	}
	sent := r.planner.sentMessages()
	if len(sent) != 2 || !strings.Contains(sent[1].text, "[image "+id+": logo.png") || strings.Count(sent[1].text, "My logo") != 1 {
		t.Fatalf("sent %+v", sent)
	}
}

// The customer's retries count against their hour's messages.
func TestARetryIsAMessageOfTheHour(t *testing.T) {
	r := newRig(t, options{messagesPerHour: 2})
	c := r.customer("hour@example.com")
	pr := c.project("p")
	first := c.chat(pr.ID, "One")
	ask := idOf(first[0].data["message"])
	if status, code, _ := c.retry(pr.ID, ask); status != 200 {
		t.Fatalf("the first retry %d %s", status, code)
	}
	if status, code, _ := c.retry(pr.ID, ask); status != 429 || code != "rate_limited" {
		t.Fatalf("past the hour's messages: %d %s", status, code)
	}
}

// askAgainAsAdmin asks again as the admin, and reads the answer's events.
func askAgainAsAdmin(t *testing.T, boss *customer, projectID string, body map[string]any) (int, string, []event) {
	t.Helper()
	resp := boss.request("POST", "/api/admin/projects/"+projectID+"/conversation/retry", body, true)
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		raw, _ := io.ReadAll(resp.Body)
		var e apiError
		_ = json.Unmarshal(raw, &e)
		return resp.StatusCode, e.Code, nil
	}
	return 200, "", readEvents(t, resp.Body)
}

// An admin asks again on the customer's behalf: for a reason the audit log
// keeps, with who asked; RAK pays, and the customer sees the answer as any
// other. The admin console shows the answer replaced, marked, and the retry.
func TestAnAdminAsksAgainForTheCustomer(t *testing.T) {
	r, boss, _ := adminRig(t)
	rosa := r.customer("rosa@example.com")
	pr := rosa.project("Bakery")
	r.planner.then(says("A first answer."), says("A better answer."))
	first := rosa.chat(pr.ID, "I sell bread")
	ask := idOf(first[0].data["message"])
	ctx := context.Background()
	entries, _ := r.store.CreditEntries(ctx, rosa.user.ID, 10)
	path := "/api/admin/projects/" + pr.ID

	var convo struct {
		Messages []adminMessage `json:"messages"`
		Retries  []adminRetry   `json:"retries"`
		Retry    *retryState    `json:"retry"`
	}
	if status := boss.do("POST", path+"/conversation", map[string]any{"reason": "She says it stopped"}, &convo); status != 200 ||
		convo.Retry == nil || !convo.Retry.Allowed || convo.Retry.MessageID != ask || len(convo.Retries) != 0 {
		t.Fatalf("the conversation %d %+v", status, convo)
	}
	// For a reason, and of the last message.
	if status, code, _ := askAgainAsAdmin(t, boss, pr.ID, map[string]any{"message_id": ask}); status != 400 || code != "reason_required" {
		t.Fatalf("no reason: %d %s", status, code)
	}
	if status, code, _ := askAgainAsAdmin(t, boss, pr.ID, map[string]any{"message_id": ask + 99, "reason": "She says it stopped"}); status != 409 || code != "not_last" {
		t.Fatalf("not the last: %d %s", status, code)
	}
	// A customer's request of it is no route.
	if status, code := rosa.refused("POST", path+"/conversation/retry", map[string]any{"message_id": ask, "reason": "Mine"}); status != 404 || code != "not_found" {
		t.Fatalf("a customer: %d %s", status, code)
	}

	status, code, events := askAgainAsAdmin(t, boss, pr.ID, map[string]any{"message_id": ask, "reason": "She says it stopped"})
	if status != 200 || names(events) != "retry,text,done" {
		t.Fatalf("retry %d %s %s", status, code, names(events))
	}
	if _, charged := eventNamed(events, "credits"); charged {
		t.Fatal("the customer was charged")
	}
	if after, _ := r.store.CreditEntries(ctx, rosa.user.ID, 10); len(after) != len(entries) {
		t.Fatalf("credit entries went %d to %d", len(entries), len(after))
	}
	// The customer sees the new answer as any other.
	msgs := transcriptOf(t, rosa, pr.ID)
	if len(msgs) != 2 || msgs[1].Text != "A better answer." || msgs[1].ReplacedAt != nil {
		t.Fatalf("the customer's transcript %+v", msgs)
	}
	// The audit log keeps who asked, and why.
	rows := auditRows(t, boss, "?action=conversation.retry")
	if len(rows) != 1 || rows[0]["reason"] != "She says it stopped" || rows[0]["admin_email"] != "boss@rak.example" {
		t.Fatalf("the audit log %+v", rows)
	}
	// The admin reads the answer replaced, marked, and the retry.
	if status := boss.do("POST", path+"/conversation", map[string]any{"reason": "To see the retry"}, &convo); status != 200 {
		t.Fatalf("the conversation %d", status)
	}
	if len(convo.Messages) != 3 || convo.Messages[1].Text != "A first answer." || convo.Messages[1].ReplacedAt == nil ||
		convo.Messages[2].Text != "A better answer." || convo.Messages[2].ReplacedAt != nil {
		t.Fatalf("the messages %+v", convo.Messages)
	}
	if len(convo.Retries) != 1 || !convo.Retries[0].ByAdmin || convo.Retries[0].AdminEmail != "boss@rak.example" ||
		convo.Retries[0].Status != store.RetryAnswered || convo.Retries[0].ReplyID != convo.Messages[2].ID ||
		convo.Messages[1].ReplacedBy != convo.Retries[0].ID || convo.Retries[0].AfterMessageID != convo.Messages[1].ID {
		t.Fatalf("the retries %+v", convo.Retries)
	}
	if convo.Retry == nil || !convo.Retry.Allowed || convo.Retry.ReplyID != convo.Messages[2].ID {
		t.Fatalf("the retry now %+v", convo.Retry)
	}
}

// An admin's retry refused says why in an admin's words.
func TestAnAdminsRetryRefusedSaysWhy(t *testing.T) {
	r, boss, _ := adminRig(t)
	rosa := r.customer("rosa@example.com")
	pr := rosa.project("Bakery")
	if status, code, _ := askAgainAsAdmin(t, boss, pr.ID, map[string]any{"message_id": 1, "reason": "To try"}); status != 409 || code != "nothing_to_retry" {
		t.Fatalf("nothing said: %d %s", status, code)
	}
	if status, code, _ := askAgainAsAdmin(t, boss, "00000000-0000-0000-0000-000000000000", map[string]any{"message_id": 1, "reason": "To try"}); status != 404 {
		t.Fatalf("no project: %d %s", status, code)
	}
}

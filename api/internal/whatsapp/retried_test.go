package whatsapp

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/auth"
	"github.com/og-inframan/rak/api/internal/planner"
	"github.com/og-inframan/rak/api/internal/store"
)

// retryOnTheWeb is the person pressing Retry on the web app: the planner's
// answer to their last message, streamed to the browser to its end.
func (r *rig) retryOnTheWeb(u store.User, projectID string, messageID int64) string {
	r.t.Helper()
	secret, err := r.st.CreateSession(context.Background(), u.ID, time.Hour)
	if err != nil {
		r.t.Fatal(err)
	}
	body := strings.NewReader(`{"message_id":` + itoa(int(messageID)) + `}`)
	req, _ := http.NewRequest(http.MethodPost, r.srv.URL+"/api/projects/"+projectID+"/messages/retry", body)
	req.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: secret})
	req.Header.Set(auth.CSRFHeader, "1")
	req.Header.Set("Content-Type", "application/json")
	resp, err := r.srv.Client().Do(req)
	if err != nil {
		r.t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		r.t.Fatalf("the retry %d", resp.StatusCode)
	}
	var names []string
	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() {
		if name, ok := strings.CutPrefix(sc.Text(), "event: "); ok {
			names = append(names, name)
		}
	}
	return strings.Join(names, ",")
}

// takeWithin is what RAK sent within a few seconds: a retry's answer is told
// here in the background.
func (r *rig) takeWithin(d time.Duration) []sentMessage {
	deadline := time.Now().Add(d)
	var sent []sentMessage
	for time.Now().Before(deadline) {
		sent = append(sent, r.f.take()...)
		if len(sent) > 0 && strings.Contains(bodies(sent), "again") {
			time.Sleep(100 * time.Millisecond)
			return append(sent, r.f.take()...)
		}
		time.Sleep(20 * time.Millisecond)
	}
	return sent
}

func lastCustomerMessage(t *testing.T, st *store.Postgres, projectID string) store.Message {
	t.Helper()
	msgs, err := st.Messages(context.Background(), projectID, 0)
	if err != nil {
		t.Fatal(err)
	}
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == store.RoleUser {
			return msgs[i]
		}
	}
	t.Fatal("no message of the customer's")
	return store.Message{}
}

// The person's message sent here, asked again on the web: its new answer is
// told here too, as any answer of the planner's, after a line saying why;
// the answer it replaced is no longer theirs to act on.
func TestARetryOfAMessageSentHereIsToldHere(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	var projectID string
	r.pl.then(func(conv, _ string, emit func(planner.Event)) error {
		projectID = r.projectOf(conv).ID
		emit(planner.Event{Kind: "text", Delta: "A first answer."})
		emit(planner.Event{Kind: "done", CostMicros: 1000})
		return nil
	})
	mustSay(t, r.say(rosie, "I want an app for my bakery"), "A first answer.")
	_, u, _, err := r.st.WhatsAppPerson(ctx, rosie, "")
	if err != nil {
		t.Fatal(err)
	}
	asked := lastCustomerMessage(t, r.st, projectID)
	if !asked.ViaWhatsApp {
		t.Fatalf("the message sent here was kept as %+v", asked)
	}

	r.pl.then(func(_, text string, emit func(planner.Event)) error {
		if strings.Count(text, "I want an app for my bakery") != 1 {
			t.Errorf("the planner was sent %q", text)
		}
		emit(planner.Event{Kind: "text", Delta: "A better answer."})
		emit(planner.Event{Kind: "done", CostMicros: 1000})
		return nil
	})
	if got := r.retryOnTheWeb(u, projectID, asked.ID); got != "retry,text,credits,done" {
		t.Fatalf("the retry's events %s", got)
	}
	sent := r.takeWithin(5 * time.Second)
	mustSay(t, sent, RetriedIntro, "A better answer.")
	if strings.Contains(bodies(sent), "A first answer.") {
		t.Fatalf("the answer replaced was sent again:\n%s", bodies(sent))
	}
}

// A message sent on the web, asked again there, is not told here: its
// answers are the web's.
func TestARetryOfAMessageSentOnTheWebIsNotToldHere(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	mustSay(t, r.say(rosie, "Hi"), "I'm RAK")
	_, u, _, err := r.st.WhatsAppPerson(ctx, rosie, "")
	if err != nil {
		t.Fatal(err)
	}
	pr, err := r.st.CreateProject(ctx, u.ID, "Bakery")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.st.SetWhatsAppProject(ctx, rosie, pr.ID); err != nil {
		t.Fatal(err)
	}
	asked, err := r.st.AddMessage(ctx, store.Message{ProjectID: pr.ID, Role: store.RoleUser, Text: "Sent on the web"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.st.AddMessage(ctx, store.Message{ProjectID: pr.ID, Role: store.RoleAssistant, Text: "An answer."}); err != nil {
		t.Fatal(err)
	}
	if got := r.retryOnTheWeb(u, pr.ID, asked.ID); !strings.HasSuffix(got, "done") {
		t.Fatalf("the retry's events %s", got)
	}
	if sent := r.takeWithin(500 * time.Millisecond); len(sent) != 0 {
		t.Fatalf("RAK sent:\n%s", bodies(sent))
	}
}

// An answer that did not end, or a number outside WhatsApp's window, is not
// told here.
func TestARetrysAnswerIsToldOnlyWhereItCanBe(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	mustSay(t, r.say(rosie, "Hi"), "I'm RAK")
	_, u, _, err := r.st.WhatsAppPerson(ctx, rosie, "")
	if err != nil {
		t.Fatal(err)
	}
	replay := func(events ...string) func(on func(string, json.RawMessage)) {
		return func(on func(string, json.RawMessage)) {
			for i := 0; i+1 < len(events); i += 2 {
				on(events[i], json.RawMessage(events[i+1]))
			}
		}
	}
	r.bot.TellAnswer(ctx, u.ID, "p1", replay("text", `{"delta":"Half"}`, "error", `{"code":"planner_failed","message":"It stopped."}`))
	if sent := r.f.take(); len(sent) != 0 {
		t.Fatalf("an answer that did not end was told:\n%s", bodies(sent))
	}
	r.clock.add(25 * time.Hour)
	r.bot.TellAnswer(ctx, u.ID, "p1", replay("text", `{"delta":"Done."}`, "done", `{"message":{"id":9,"role":"assistant","text":"Done."}}`))
	if sent := r.f.take(); len(sent) != 0 {
		t.Fatalf("told outside the window:\n%s", bodies(sent))
	}
}

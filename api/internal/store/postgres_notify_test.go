package store

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"
)

func newSub(user User, n int) PushSubscription {
	return PushSubscription{UserID: user.ID, Endpoint: fmt.Sprintf("https://fcm.googleapis.com/fcm/send/%d", n),
		P256DH: "BKEY", Auth: "AUTH", UserAgent: "a phone"}
}

func TestPushSubscriptionsOneABrowser(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	rosie, ravi := newUser(t, st, "rosie@example.com"), newUser(t, st, "ravi@example.com")

	a := must(st.SavePushSubscription(ctx, newSub(rosie, 1)))
	again := newSub(rosie, 1)
	again.P256DH = "BNEWKEY"
	b := must(st.SavePushSubscription(ctx, again))
	if a.ID != b.ID {
		t.Fatal("a browser subscribed again is a second row")
	}
	subs := must(st.PushSubscriptionsOf(ctx, rosie.ID))
	if len(subs) != 1 || subs[0].P256DH != "BNEWKEY" {
		t.Fatalf("subs %+v", subs)
	}

	// The same browser, signed in as Ravi, is his.
	must(st.SavePushSubscription(ctx, newSub(ravi, 1)))
	if subs := must(st.PushSubscriptionsOf(ctx, rosie.ID)); len(subs) != 0 {
		t.Fatalf("Rosie still has the browser Ravi subscribed: %+v", subs)
	}

	// The newest ten are kept.
	for i := 2; i <= MaxPushSubscriptions+3; i++ {
		must(st.SavePushSubscription(ctx, newSub(rosie, i)))
	}
	subs = must(st.PushSubscriptionsOf(ctx, rosie.ID))
	if len(subs) != MaxPushSubscriptions || subs[0].Endpoint != newSub(rosie, MaxPushSubscriptions+3).Endpoint {
		t.Fatalf("%d subs, newest %s", len(subs), subs[0].Endpoint)
	}

	// Rosie deletes hers; not Ravi's.
	if !must(st.DeletePushSubscription(ctx, rosie.ID, subs[0].Endpoint)) {
		t.Fatal("not deleted")
	}
	if must(st.DeletePushSubscription(ctx, rosie.ID, newSub(ravi, 1).Endpoint)) {
		t.Fatal("deleted another's")
	}
	must(0, st.PushSent(ctx, subs[1].ID, time.Now()))
	must(0, st.ForgetPushSubscription(ctx, subs[1].ID))
	if n := len(must(st.PushSubscriptionsOf(ctx, rosie.ID))); n != MaxPushSubscriptions-2 {
		t.Fatalf("%d left", n)
	}
}

func TestEmailNoticesAreOnUntilTurnedOff(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "rosie@example.com")
	if !must(st.EmailNotices(ctx, u.ID)) {
		t.Fatal("off by default")
	}
	must(0, st.SetEmailNotices(ctx, u.ID, false))
	if must(st.EmailNotices(ctx, u.ID)) {
		t.Fatal("still on")
	}
	if err := st.SetEmailNotices(ctx, "00000000-0000-0000-0000-000000000000", false); err != ErrNotFound {
		t.Fatalf("a customer not there: %v", err)
	}
}

func TestPresence(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "rosie@example.com")
	p := newProject(t, st, u, "Rosie's Bakery")
	if pr := must(st.PresenceOf(ctx, u.ID, p.ID)); pr.VisibleAt != nil {
		t.Fatal("seen before the page was opened")
	}
	t0 := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
	must(0, st.SeenProject(ctx, u.ID, p.ID, true, t0))
	must(0, st.SeenProject(ctx, u.ID, p.ID, true, t0.Add(-time.Minute))) // a late beat
	pr := must(st.PresenceOf(ctx, u.ID, p.ID))
	if !pr.VisibleAt.Equal(t0) || !pr.Watching(t0.Add(30*time.Second), 75*time.Second) {
		t.Fatalf("%+v", pr)
	}
	must(0, st.SeenProject(ctx, u.ID, p.ID, false, t0.Add(10*time.Second)))
	pr = must(st.PresenceOf(ctx, u.ID, p.ID))
	if pr.Watching(t0.Add(20*time.Second), 75*time.Second) {
		t.Fatal("watching once hidden")
	}
	if !pr.Saw(t0.Add(5*time.Second), 75*time.Second) || pr.Saw(t0.Add(15*time.Second), 75*time.Second) {
		t.Fatal("what was seen")
	}
}

func TestMomentsAreReadOnceAndEmailedWithinTheThrottle(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "rosie@example.com")
	p := newProject(t, st, u, "Rosie's Bakery")
	since := time.Now().Add(-time.Hour)

	// A question card, then the planner's answer that ends the turn; words
	// with no card before them; a notice.
	must(st.AddMessage(ctx, Message{ProjectID: p.ID, Role: RoleUser, Text: "a bakery"}))
	must(st.AddMessage(ctx, Message{ProjectID: p.ID, Role: RoleAssistant, Kind: KindQuestions,
		Data: []byte(`{"questions":[{"id":"q1","text":"What do you sell?","multiple":false,"options":[]}]}`), Text: "Questions"}))
	answer := must(st.AddMessage(ctx, Message{ProjectID: p.ID, Role: RoleAssistant, Text: "Tell me more."}))
	must(st.AddMessage(ctx, Message{ProjectID: p.ID, Role: RoleUser, Text: "bread"}))
	must(st.AddMessage(ctx, Message{ProjectID: p.ID, Role: RoleAssistant, Text: "Lovely."}))
	notice := noticeMessage(t, "b1", "Step 1 of 2, One, is live: https://web.example.")
	notice.ProjectID = p.ID
	nm, _ := must2(st.AddNotice(ctx, Notice{Key: "end:b1", Message: notice}))

	srcs := must(st.MomentSources(ctx, since, 10))
	if len(srcs) != 2 || srcs[0].MessageID != answer.ID || srcs[1].MessageID != nm.ID {
		t.Fatalf("sources %+v", srcs)
	}
	if len(srcs[0].Cards) != 1 || srcs[0].Cards[0] != KindQuestions || srcs[0].UserID != u.ID || srcs[1].Data == nil {
		t.Fatalf("the sources' fields %+v", srcs)
	}

	// Claimed once, whoever claims.
	due := time.Now().Add(-time.Second)
	m := Moment{MessageID: nm.ID, ProjectID: p.ID, UserID: u.ID, Kind: MomentLive, At: srcs[1].At,
		Words: []byte(`{"title":"Step 1 of 2 is live"}`), EmailState: EmailDue, EmailDueAt: &due}
	var wg sync.WaitGroup
	wins := make(chan bool, 4)
	for range 4 {
		wg.Add(1)
		go func() { defer wg.Done(); wins <- must(st.ClaimMoment(ctx, m)) }()
	}
	wg.Wait()
	close(wins)
	n := 0
	for w := range wins {
		if w {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("claimed %d times", n)
	}
	must(st.ClaimMoment(ctx, Moment{MessageID: answer.ID, ProjectID: p.ID, UserID: u.ID, Kind: MomentWaits, At: srcs[0].At}))
	if srcs := must(st.MomentSources(ctx, since, 10)); len(srcs) != 0 {
		t.Fatalf("claimed sources read again: %+v", srcs)
	}
	must(0, st.SetMomentPush(ctx, nm.ID, 2, ""))
	if n := must(st.PushedSince(ctx, p.ID, since)); n != 1 {
		t.Fatalf("pushed %d", n)
	}

	// The email due is claimed by one, under a lease.
	now := time.Now()
	got := must(st.ClaimDueEmails(ctx, now, time.Minute, 10))
	if len(got) != 1 || got[0].EmailState != EmailSending || string(got[0].Words) != `{"title": "Step 1 of 2 is live"}` {
		t.Fatalf("claimed %+v", got)
	}
	if again := must(st.ClaimDueEmails(ctx, now, time.Minute, 10)); len(again) != 0 {
		t.Fatal("claimed under another's lease")
	}
	if again := must(st.ClaimDueEmails(ctx, now.Add(2*time.Minute), time.Minute, 10)); len(again) != 1 {
		t.Fatal("not claimed again once the lease ran out")
	}
	if !must(st.ReserveEmail(ctx, nm.ID, p.ID, 1, time.Hour, now)) {
		t.Fatal("not reserved")
	}

	// A second moment of the project past the hour's one is throttled.
	other := notice
	other.Text = "Step 2 of 2 is live."
	nm2, _ := must2(st.AddNotice(ctx, Notice{Key: "end:b2", Message: other}))
	must(st.ClaimMoment(ctx, Moment{MessageID: nm2.ID, ProjectID: p.ID, UserID: u.ID, Kind: MomentAllLive, At: now,
		EmailState: EmailDue, EmailDueAt: &due}))
	must(st.ClaimDueEmails(ctx, now, time.Minute, 10))
	if must(st.ReserveEmail(ctx, nm2.ID, p.ID, 1, time.Hour, now)) {
		t.Fatal("sent past the throttle")
	}
	var state, note string
	if err := st.pool.QueryRow(ctx, "SELECT email_state, email_note FROM notify_moments WHERE message_id = $1", nm2.ID).Scan(&state, &note); err != nil || state != "skipped" || note != "throttled" {
		t.Fatalf("%s %s %v", state, note, err)
	}

	// Tried again later, or failed.
	later := now.Add(5 * time.Minute)
	must(0, st.SetMomentEmail(ctx, nm.ID, EmailDue, "the server could not be reached", &later))
	if got := must(st.ClaimDueEmails(ctx, later, time.Minute, 10)); len(got) != 1 || got[0].EmailAttempts != 1 {
		t.Fatalf("%+v", got)
	}
	must(0, st.SetMomentEmail(ctx, nm.ID, EmailFailed, "refused", nil))
	if err := st.SetMomentEmail(ctx, nm.ID, EmailSent, "", nil); err == nil {
		t.Fatal("set sent by hand")
	}
}

// TestNoMomentFromBeforeNotificationsBegan: a database migrated with
// messages in it tells none of them.
func TestNoMomentFromBeforeNotificationsBegan(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "rosie@example.com")
	p := newProject(t, st, u, "Rosie's Bakery")
	n := noticeMessage(t, "b1", "Step 1 of 2 is live.")
	n.ProjectID = p.ID
	must2(st.AddNotice(ctx, Notice{Key: "end:b1", Message: n}))
	if _, err := st.pool.Exec(ctx, "UPDATE notify_state SET started_at = now() + interval '1 second'"); err != nil {
		t.Fatal(err)
	}
	if srcs := must(st.MomentSources(ctx, time.Now().Add(-time.Hour), 10)); len(srcs) != 0 {
		t.Fatalf("%+v", srcs)
	}
}

package store

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	waPhone  = "919876543210"
	waPhone2 = "919812345678"
)

func TestAWhatsAppNumberIsAPersonOnce(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()

	// Two messages of a new number at once make one account.
	var wg sync.WaitGroup
	users := make([]string, 4)
	made := make([]bool, 4)
	for i := range users {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, u, m, err := st.WhatsAppPerson(ctx, waPhone, "  Rosie   Baker ")
			if err != nil {
				t.Error(err)
				return
			}
			users[i], made[i] = u.ID, m
		}(i)
	}
	wg.Wait()
	madeOnce := 0
	for i := range users {
		if users[i] != users[0] {
			t.Fatalf("one number made two accounts: %v", users)
		}
		if made[i] {
			madeOnce++
		}
	}
	if madeOnce != 1 {
		t.Fatalf("made %d times", madeOnce)
	}
	u := must(st.User(ctx, users[0]))
	if u.Email != "" || u.Name != "Rosie Baker" || !u.IsWhatsAppOnly() {
		t.Fatalf("the account %+v", u)
	}
	// It is on Free, as any new account.
	if a := must(st.Account(ctx, u.ID, time.Now())); a.Plan != "free" {
		t.Fatalf("its plan %s", a.Plan)
	}
	n := must(st.WhatsAppOf(ctx, u.ID))
	if n.Phone != waPhone || n.OptedOut || n.ProjectID != "" {
		t.Fatalf("its number %+v", n)
	}
	if _, _, _, err := st.WhatsAppPerson(ctx, "+919876543210", "x"); err == nil {
		t.Fatal("a number with a + is not one as WhatsApp gives it")
	}

	// Its project, its updates.
	pr := newProject(t, st, u, "Bakery")
	if err := st.SetWhatsAppProject(ctx, waPhone, pr.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.SetWhatsAppOptOut(ctx, waPhone, true); err != nil {
		t.Fatal(err)
	}
	n = must(st.WhatsAppOf(ctx, u.ID))
	if n.ProjectID != pr.ID || !n.OptedOut {
		t.Fatalf("its number %+v", n)
	}
	if err := st.SetWhatsAppOptOut(ctx, waPhone2, true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a number not known: %v", err)
	}
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	if ok := must(st.WarnWhatsAppCredits(ctx, waPhone, now)); !ok {
		t.Fatal("the first warning")
	}
	if ok := must(st.WarnWhatsAppCredits(ctx, waPhone, now.Add(23*time.Hour))); ok {
		t.Fatal("warned twice in a day")
	}
	if ok := must(st.WarnWhatsAppCredits(ctx, waPhone, now.Add(25*time.Hour))); !ok {
		t.Fatal("a day on, warned again")
	}
}

func TestLinkingAWhatsAppNumber(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	web := newUser(t, st, "rosie@example.com")

	code, expires := must2(st.NewWhatsAppLinkCode(ctx, web.ID, 10*time.Minute, now))
	if !strings.HasPrefix(code, "RAK-") || len(code) != 4+LinkCodeLen || !expires.Equal(now.Add(10*time.Minute)) {
		t.Fatalf("the code %q, %v", code, expires)
	}
	if FindLinkCode("Connect my RAK account: "+strings.ToLower(code)+" please") != code {
		t.Fatal("the code in a message")
	}
	if FindLinkCode("hello there") != "" {
		t.Fatal("a code where there is none")
	}
	// A wrong code, and the right one ran out.
	if out, _ := must2(st.LinkWhatsApp(ctx, "RAK-2222222222", waPhone, now)); out != LinkBadCode {
		t.Fatalf("a wrong code: %s", out)
	}
	if out, _ := must2(st.LinkWhatsApp(ctx, code, waPhone, now.Add(11*time.Minute))); out != LinkBadCode {
		t.Fatalf("a code run out: %s", out)
	}
	// Spent by that try.
	code, _ = must2(st.NewWhatsAppLinkCode(ctx, web.ID, 10*time.Minute, now))
	out, u := must2(st.LinkWhatsApp(ctx, code, waPhone, now))
	if out != LinkDone || u.ID != web.ID {
		t.Fatalf("linked: %s %+v", out, u)
	}
	if out, _ := must2(st.LinkWhatsApp(ctx, code, waPhone, now)); out != LinkBadCode {
		t.Fatalf("a code used twice: %s", out)
	}
	n := must(st.WhatsAppOf(ctx, web.ID))
	if n.Phone != waPhone || n.LastInboundAt == nil || !n.LastInboundAt.Equal(now) {
		t.Fatalf("the link %+v", n)
	}
	// The number is that account now.
	_, person, made, err := st.WhatsAppPerson(ctx, waPhone, "Someone")
	if err != nil || made || person.ID != web.ID {
		t.Fatalf("the person: %+v %v %v", person, made, err)
	}
	code, _ = must2(st.NewWhatsAppLinkCode(ctx, web.ID, 10*time.Minute, now))
	if out, _ := must2(st.LinkWhatsApp(ctx, code, waPhone, now)); out != LinkAlready {
		t.Fatalf("again: %s", out)
	}

	// Another web account cannot take it.
	other := newUser(t, st, "sam@example.com")
	code, _ = must2(st.NewWhatsAppLinkCode(ctx, other.ID, 10*time.Minute, now))
	if out, _ := must2(st.LinkWhatsApp(ctx, code, waPhone, now)); out != LinkTaken {
		t.Fatalf("taken: %s", out)
	}
	if n := must(st.WhatsAppOf(ctx, web.ID)); n.Phone != waPhone {
		t.Fatal("the number moved")
	}

	// A number that made its own account, with no app, is let go of for a web
	// account; the account it made goes.
	_, waOnly, _, _ := st.WhatsAppPerson(ctx, waPhone2, "Sam")
	code, _ = must2(st.NewWhatsAppLinkCode(ctx, other.ID, 10*time.Minute, now))
	if out, _ := must2(st.LinkWhatsApp(ctx, code, waPhone2, now)); out != LinkDone {
		t.Fatalf("from a WhatsApp-only account: %s", out)
	}
	if _, err := st.User(ctx, waOnly.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("the WhatsApp-only account: %v", err)
	}
	// One with an app keeps it.
	third := newUser(t, st, "kim@example.com")
	const waPhone3 = "15551234567"
	_, kept, _, _ := st.WhatsAppPerson(ctx, waPhone3, "Kim")
	newProject(t, st, kept, "Kim's app")
	code, _ = must2(st.NewWhatsAppLinkCode(ctx, third.ID, 10*time.Minute, now))
	if out, _ := must2(st.LinkWhatsApp(ctx, code, waPhone3, now)); out != LinkTaken {
		t.Fatalf("a WhatsApp-only account with an app: %s", out)
	}
	// Linking another number replaces the account's own.
	code, _ = must2(st.NewWhatsAppLinkCode(ctx, web.ID, 10*time.Minute, now))
	const waPhone4 = "447700900123"
	if out, _ := must2(st.LinkWhatsApp(ctx, code, waPhone4, now)); out != LinkDone {
		t.Fatalf("another number: %s", out)
	}
	if n := must(st.WhatsAppOf(ctx, web.ID)); n.Phone != waPhone4 {
		t.Fatalf("the number %s", n.Phone)
	}

	if ok := must(st.UnlinkWhatsApp(ctx, web.ID)); !ok {
		t.Fatal("unlinked")
	}
	if ok := must(st.UnlinkWhatsApp(ctx, web.ID)); ok {
		t.Fatal("unlinked twice")
	}
	if _, err := st.WhatsAppOf(ctx, web.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after: %v", err)
	}
}

func TestAWhatsAppSignInLinkIsUsedOnce(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	_, u, _, _ := st.WhatsAppPerson(ctx, waPhone, "Rosie")

	token := must(st.NewWhatsAppSignIn(ctx, u.ID, "/projects/abc", 30*time.Minute, now))
	if len(token) < 40 {
		t.Fatalf("a short token %q", token)
	}
	if _, _, err := st.UseWhatsAppSignIn(ctx, token, now.Add(31*time.Minute)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("run out: %v", err)
	}
	token = must(st.NewWhatsAppSignIn(ctx, u.ID, "/projects/abc", 30*time.Minute, now))
	id, next, err := st.UseWhatsAppSignIn(ctx, token, now.Add(time.Minute))
	if err != nil || id != u.ID || next != "/projects/abc" {
		t.Fatalf("used: %q %q %v", id, next, err)
	}
	if _, _, err := st.UseWhatsAppSignIn(ctx, token, now.Add(time.Minute)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("used twice: %v", err)
	}
	if _, _, err := st.UseWhatsAppSignIn(ctx, "nope", now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
	// It opens RAK's own pages alone.
	for _, next := range []string{"//evil.example", "https://evil.example", "/\\evil", "", "/"} {
		token := must(st.NewWhatsAppSignIn(ctx, u.ID, next, time.Minute, now))
		if _, got, _ := st.UseWhatsAppSignIn(ctx, token, now); got != "/projects" {
			t.Fatalf("%q opens %q", next, got)
		}
	}
}

func TestTheWhatsAppInbox(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	_, u, _, _ := st.WhatsAppPerson(ctx, waPhone, "Rosie")
	limits := WhatsAppLimits{PerMinute: 3, PerHour: 5}
	msg := func(id, phone string, at time.Time) WhatsAppInbound {
		return WhatsAppInbound{ID: id, Phone: phone, Kind: InboundText, Text: "hello " + id, Name: "Rosie", ReceivedAt: at}
	}

	if out := must(st.EnqueueWhatsApp(ctx, msg("w1", waPhone, now), limits)); out != Enqueued {
		t.Fatalf("w1: %s", out)
	}
	if out := must(st.EnqueueWhatsApp(ctx, msg("w1", waPhone, now), limits)); out != Duplicate {
		t.Fatalf("w1 again: %s", out)
	}
	// The window opens with it.
	if n := must(st.WhatsAppOf(ctx, u.ID)); n.LastInboundAt == nil || !n.LastInboundAt.Equal(now) {
		t.Fatalf("the window %+v", n)
	}
	must(st.EnqueueWhatsApp(ctx, msg("w2", waPhone, now.Add(time.Second)), limits))
	must(st.EnqueueWhatsApp(ctx, msg("x1", waPhone2, now.Add(2*time.Second)), limits))
	must(st.EnqueueWhatsApp(ctx, msg("w3", waPhone, now.Add(3*time.Second)), limits))
	if out := must(st.EnqueueWhatsApp(ctx, msg("w4", waPhone, now.Add(4*time.Second)), limits)); out != FirstLimited {
		t.Fatalf("the fourth in a minute: %s", out)
	}
	if out := must(st.EnqueueWhatsApp(ctx, msg("w5", waPhone, now.Add(5*time.Second)), limits)); out != Limited {
		t.Fatalf("the fifth in a minute: %s", out)
	}

	// One number's messages, one at a time and in order; another's beside.
	lease := 25 * time.Minute
	a, ok := must2(st.ClaimWhatsApp(ctx, lease, 6*time.Hour, now.Add(time.Minute)))
	if !ok || a.ID != "w1" || a.Text != "hello w1" || a.Attempts != 1 || a.Name != "Rosie" {
		t.Fatalf("first: %+v %v", a, ok)
	}
	b, ok := must2(st.ClaimWhatsApp(ctx, lease, 6*time.Hour, now.Add(time.Minute)))
	if !ok || b.ID != "x1" {
		t.Fatalf("second: %+v %v", b, ok)
	}
	if _, ok := must2(st.ClaimWhatsApp(ctx, lease, 6*time.Hour, now.Add(time.Minute))); ok {
		t.Fatal("w2 taken while w1 is handled")
	}
	if err := st.FinishWhatsApp(ctx, "x1", InboxDone, "answered", now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishWhatsApp(ctx, "w1", InboxDone, "answered", now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	c, ok := must2(st.ClaimWhatsApp(ctx, lease, 6*time.Hour, now.Add(2*time.Minute)))
	if !ok || c.ID != "w2" {
		t.Fatalf("third: %+v %v", c, ok)
	}
	// Its handler dies: it is handled again once its lease is over, then
	// given up.
	later := now.Add(30 * time.Minute)
	d, ok := must2(st.ClaimWhatsApp(ctx, lease, 6*time.Hour, later))
	if !ok || d.ID != "w2" || d.Attempts != 2 {
		t.Fatalf("again: %+v %v", d, ok)
	}
	e, ok := must2(st.ClaimWhatsApp(ctx, lease, 6*time.Hour, later.Add(30*time.Minute)))
	if !ok || e.ID != "w3" {
		t.Fatalf("after w2 was given up: %+v %v", e, ok)
	}
	var state, text string
	if err := st.pool.QueryRow(ctx, "SELECT state, text FROM whatsapp_inbox WHERE id = 'w2'").Scan(&state, &text); err != nil {
		t.Fatal(err)
	}
	if state != "failed" || text != "" {
		t.Fatalf("w2: %s %q", state, text)
	}
	if err := st.pool.QueryRow(ctx, "SELECT state, text FROM whatsapp_inbox WHERE id = 'w1'").Scan(&state, &text); err != nil {
		t.Fatal(err)
	}
	if state != "done" || text != "" {
		t.Fatalf("w1 is forgotten once done: %s %q", state, text)
	}
	if err := st.pool.QueryRow(ctx, "SELECT state, text FROM whatsapp_inbox WHERE id = 'w4'").Scan(&state, &text); err != nil {
		t.Fatal(err)
	}
	if state != "dropped" || text != "" {
		t.Fatalf("w4 is dropped: %s %q", state, text)
	}
	if err := st.FinishWhatsApp(ctx, "w3", InboxWorking, "", now); err == nil {
		t.Fatal("finished as working")
	}

	// A message queued too long is dropped.
	must(st.EnqueueWhatsApp(ctx, msg("y1", "15551234567", now), limits))
	if _, ok := must2(st.ClaimWhatsApp(ctx, lease, time.Hour, now.Add(2*time.Hour))); ok {
		t.Fatal("a stale message taken")
	}

	// What was sent, and its statuses.
	if err := st.KeepWhatsAppSent(ctx, WhatsAppSent{ID: "wamid.1", Phone: waPhone, Kind: "template", Ref: "moment:7"}); err != nil {
		t.Fatal(err)
	}
	if ok := must(st.SetWhatsAppStatus(ctx, "wamid.1", "delivered", "")); !ok {
		t.Fatal("its status")
	}
	if ok := must(st.SetWhatsAppStatus(ctx, "wamid.other", "read", "")); ok {
		t.Fatal("another's status")
	}
	if n := must(st.WhatsAppSentSince(ctx, waPhone, "moment:", now.Add(-time.Hour))); n != 1 {
		t.Fatalf("sent %d", n)
	}
	if n := must(st.WhatsAppSentSince(ctx, waPhone, "answer", now.Add(-time.Hour))); n != 0 {
		t.Fatalf("answers %d", n)
	}

	// Pruned once old.
	if err := st.PruneWhatsApp(ctx, now.Add(48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := st.pool.QueryRow(ctx, "SELECT count(*) FROM whatsapp_inbox WHERE state IN ('done', 'dropped', 'failed')").Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != 0 {
		t.Fatalf("%d left", left)
	}
}

func TestAMomentToldOnWhatsApp(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "rosie@example.com")
	pr := newProject(t, st, u, "Bakery")
	m := must(st.AddMessage(ctx, Message{ProjectID: pr.ID, Role: RoleAssistant, Text: "Live"}))
	if _, err := st.ClaimMoment(ctx, Moment{MessageID: m.ID, ProjectID: pr.ID, UserID: u.ID, Kind: MomentAllLive, At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetMomentWhatsApp(ctx, m.ID, true, "template"); err != nil {
		t.Fatal(err)
	}
	var sent bool
	var note string
	if err := st.pool.QueryRow(ctx, "SELECT whatsapp_sent, whatsapp_note FROM notify_moments WHERE message_id = $1", m.ID).Scan(&sent, &note); err != nil {
		t.Fatal(err)
	}
	if !sent || note != "template" {
		t.Fatalf("%v %q", sent, note)
	}
}

// A whole spec pasted into WhatsApp is kept as the web takes one, received and
// held: 20,000 characters (not bytes), and no more.
func TestALongWhatsAppMessageIsKeptWhole(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	st.WhatsAppPerson(ctx, waPhone, "Rosie")
	limits := WhatsAppLimits{PerMinute: 3, PerHour: 5}
	spec := strings.Repeat("é", MaxWhatsAppText)

	for id, text := range map[string]string{"whole": spec, "longer": spec + "and more"} {
		if out := must(st.EnqueueWhatsApp(ctx, WhatsAppInbound{ID: id, Phone: waPhone, Kind: InboundText, Text: text, ReceivedAt: now}, limits)); out != Enqueued {
			t.Fatalf("%s: %s", id, out)
		}
		m, ok := must2(st.ClaimWhatsApp(ctx, time.Minute, 6*time.Hour, now))
		if !ok || m.ID != id || m.Text != spec {
			t.Fatalf("%s: claimed %q, %d characters", id, m.ID, len([]rune(m.Text)))
		}
		if err := st.FinishWhatsApp(ctx, id, InboxDone, "answered", now); err != nil {
			t.Fatal(err)
		}
		now = now.Add(time.Minute)
	}

	if err := st.HoldWhatsAppText(ctx, waPhone, spec+"and more", now); err != nil {
		t.Fatal(err)
	}
	if held := must(st.TakeWhatsAppHeld(ctx, waPhone, now.Add(-time.Hour))); held != spec {
		t.Fatalf("held: %d characters", len([]rune(held)))
	}
}

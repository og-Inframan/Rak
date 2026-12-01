package store

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"
)

func whatsNewEntries(ids ...string) []WhatsNewEntry {
	out := make([]WhatsNewEntry, 0, len(ids))
	for _, id := range ids {
		out = append(out, WhatsNewEntry{ID: id, Line: "Line of " + id + "."})
	}
	return out
}

func TestEachWhatsNewEntryIsToldByOneBatch(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	now := time.Now()

	b, made, err := st.TellWhatsNew(ctx, whatsNewEntries("own-domain", "roll-back"), 41, now)
	if err != nil || !made {
		t.Fatalf("the first release's news: %v, made %v", err, made)
	}
	if !reflect.DeepEqual(b.Entries, []string{"own-domain", "roll-back"}) ||
		!reflect.DeepEqual(b.Lines, []string{"Line of own-domain.", "Line of roll-back."}) || b.Revision != 41 {
		t.Errorf("the batch: %+v", b)
	}

	// The next release tells only what it added, its lines as they read now.
	b2, made, err := st.TellWhatsNew(ctx, []WhatsNewEntry{
		{ID: "own-domain", Line: "Reworded."}, {ID: "payments", Line: "Take payments."}, {ID: "roll-back", Line: "x."},
	}, 0, now.Add(time.Hour))
	if err != nil || !made || !reflect.DeepEqual(b2.Entries, []string{"payments"}) || !reflect.DeepEqual(b2.Lines, []string{"Take payments."}) ||
		b2.Revision != 0 {
		t.Fatalf("the second release's news: %+v, made %v, %v", b2, made, err)
	}
	// And a release that adds nothing, or a webhook delivered again, none.
	if _, made, err := st.TellWhatsNew(ctx, whatsNewEntries("own-domain", "payments", "roll-back"), 43, now); err != nil || made {
		t.Fatalf("nothing new made a batch: made %v, %v", made, err)
	}
	if _, made, err := st.TellWhatsNew(ctx, nil, 0, now); err != nil || made {
		t.Fatalf("no entries made a batch: made %v, %v", made, err)
	}

	batches, err := st.WhatsNewBatchesSince(ctx, now.Add(-time.Minute))
	if err != nil || len(batches) != 2 || batches[0].ID != b.ID || batches[1].ID != b2.ID {
		t.Fatalf("the batches since: %+v, %v", batches, err)
	}
	if later, err := st.WhatsNewBatchesSince(ctx, now.Add(30*time.Minute)); err != nil || len(later) != 1 || later[0].ID != b2.ID {
		t.Errorf("the batches since half an hour on: %+v, %v", later, err)
	}

	for _, bad := range [][]WhatsNewEntry{
		{{ID: "Own Domain", Line: "x"}},
		{{ID: "a", Line: "too short an ID"}},
		{{ID: "twice", Line: "x"}, {ID: "twice", Line: "y"}},
	} {
		if _, _, err := st.TellWhatsNew(ctx, bad, 0, now); err == nil {
			t.Errorf("%+v was kept", bad)
		}
	}
}

func TestTwoReplicasToldOfOneReleaseMakeOneBatch(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	var wg sync.WaitGroup
	var mu sync.Mutex
	made := 0
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, ok, err := st.TellWhatsNew(ctx, whatsNewEntries("own-domain", "payments"), 7, time.Now())
			if err != nil {
				t.Error(err)
			}
			if ok {
				mu.Lock()
				made++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if made != 1 {
		t.Fatalf("%d batches were made of one release", made)
	}
}

func TestWhatsNewIsClaimedOnceAndTriedAgainAFewTimes(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()

	asha := newUser(t, st, "asha@example.com")
	// A number of its own, which made a WhatsApp-only account.
	at := time.Now().Add(-time.Hour)
	if _, err := st.EnqueueWhatsApp(ctx, WhatsAppInbound{ID: "wamid.1", Phone: "919800000001", Kind: InboundText, Text: "hi",
		ReceivedAt: at}, WhatsAppLimits{PerMinute: 20, PerHour: 120}); err != nil {
		t.Fatal(err)
	}
	_, ravi, _, err := st.WhatsAppPerson(ctx, "919800000001", "Ravi")
	if err != nil {
		t.Fatal(err)
	}
	b, _, err := st.TellWhatsNew(ctx, whatsNewEntries("own-domain"), 0, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	// One who signed up after the release is not told its news.
	newUser(t, st, "late@example.com")

	emails := must(st.WhatsNewCandidates(ctx, b.ID, WhatsNewEmail, 10))
	if len(emails) != 1 || emails[0].UserID != asha.ID || emails[0].Email != "asha@example.com" || !emails[0].EmailNotices || emails[0].Phone != "" {
		t.Fatalf("the email candidates: %+v", emails)
	}
	was := must(st.WhatsNewCandidates(ctx, b.ID, WhatsNewWhatsApp, 10))
	if len(was) != 1 || was[0].UserID != ravi.ID || was[0].Phone != "919800000001" || was[0].OptedOut ||
		was[0].LastInboundAt == nil || was[0].LastInboundAt.Sub(at).Abs() > time.Second {
		t.Fatalf("the WhatsApp candidates: %+v", was)
	}

	now := time.Now()
	if ok := must(st.KeepWhatsNew(ctx, b.ID, asha.ID, WhatsNewEmail, WhatsNewSending, "", now)); !ok {
		t.Fatal("the first claim was refused")
	}
	if ok := must(st.KeepWhatsNew(ctx, b.ID, asha.ID, WhatsNewEmail, WhatsNewSending, "", now)); ok {
		t.Fatal("a second claim was taken")
	}
	if ok := must(st.KeepWhatsNew(ctx, b.ID, ravi.ID, WhatsNewWhatsApp, WhatsNewSkipped, "stopped", now)); !ok {
		t.Fatal("a skip was not kept")
	}
	if c := must(st.WhatsNewCandidates(ctx, b.ID, WhatsNewEmail, 10)); len(c) != 0 {
		t.Errorf("a claimed account is still a candidate: %+v", c)
	}
	if c := must(st.WhatsNewCandidates(ctx, b.ID, WhatsNewWhatsApp, 10)); len(c) != 0 {
		t.Errorf("a skipped number is still a candidate: %+v", c)
	}
	if n := must(st.WhatsNewEmailsSince(ctx, now.Add(-time.Minute))); n != 1 {
		t.Errorf("%d emails are counted, while one is being sent", n)
	}
	if _, err := st.KeepWhatsNew(ctx, b.ID, asha.ID, WhatsNewWhatsApp, WhatsNewSent, "", now); err == nil {
		t.Error("a row was kept as sent before it was claimed")
	}

	// It failed: tried again after a while, a few times, and never while
	// another holds it.
	if err := st.FinishWhatsNew(ctx, b.ID, asha.ID, WhatsNewEmail, WhatsNewFailed, "451 try later", now); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishWhatsNew(ctx, b.ID, asha.ID, WhatsNewEmail, WhatsNewSent, "", now); !errors.Is(err, ErrNotFound) {
		t.Errorf("a row not being sent was finished: %v", err)
	}
	if r := must(st.RetryWhatsNew(ctx, b.ID, WhatsNewEmail, 3, now.Add(-time.Minute), now, 10)); len(r) != 0 {
		t.Fatalf("a failure was tried again at once: %+v", r)
	}
	later := now.Add(time.Hour)
	r := must(st.RetryWhatsNew(ctx, b.ID, WhatsNewEmail, 3, later.Add(-30*time.Minute), later, 10))
	if len(r) != 1 || r[0].UserID != asha.ID || r[0].Attempts != 2 || r[0].Email != "asha@example.com" {
		t.Fatalf("the retry: %+v", r)
	}
	if again := must(st.RetryWhatsNew(ctx, b.ID, WhatsNewEmail, 3, later, later, 10)); len(again) != 0 {
		t.Fatalf("a row being tried again was claimed twice: %+v", again)
	}
	if err := st.FinishWhatsNew(ctx, b.ID, asha.ID, WhatsNewEmail, WhatsNewFailed, "451 again", later); err != nil {
		t.Fatal(err)
	}
	r = must(st.RetryWhatsNew(ctx, b.ID, WhatsNewEmail, 3, later.Add(time.Hour), later.Add(time.Hour), 10))
	if len(r) != 1 || r[0].Attempts != 3 {
		t.Fatalf("the third try: %+v", r)
	}
	if err := st.FinishWhatsNew(ctx, b.ID, asha.ID, WhatsNewEmail, WhatsNewFailed, "451 still", later); err != nil {
		t.Fatal(err)
	}
	if r := must(st.RetryWhatsNew(ctx, b.ID, WhatsNewEmail, 3, later.Add(2*time.Hour), later.Add(2*time.Hour), 10)); len(r) != 0 {
		t.Fatalf("a fourth try: %+v", r)
	}

	tally := must(st.WhatsNewTally(ctx, b.ID))
	want := map[WhatsNewChannel]map[WhatsNewState]int{
		WhatsNewEmail:    {WhatsNewFailed: 1},
		WhatsNewWhatsApp: {WhatsNewSkipped: 1},
	}
	if !reflect.DeepEqual(tally, want) {
		t.Errorf("the tally: %v", tally)
	}
}

func TestWhatsNewByEmailGoesToTheAccountsWithAnAddress(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	a := newUser(t, st, "a@example.com")
	off := newUser(t, st, "off@example.com")
	if err := st.SetEmailNotices(ctx, off.ID, false); err != nil {
		t.Fatal(err)
	}
	// A web account that linked its number has both.
	code, _, err := st.NewWhatsAppLinkCode(ctx, a.ID, time.Hour, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if out, _, err := st.LinkWhatsApp(ctx, code, "919800000002", time.Now()); err != nil || out != LinkDone {
		t.Fatalf("the link: %v, %v", out, err)
	}
	b, _, err := st.TellWhatsNew(ctx, whatsNewEntries("own-domain"), 0, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	emails := must(st.WhatsNewCandidates(ctx, b.ID, WhatsNewEmail, 10))
	got := map[string]WhatsNewRecipient{}
	for _, r := range emails {
		got[r.UserID] = r
	}
	if len(got) != 2 || !got[a.ID].EmailNotices || got[off.ID].EmailNotices || got[a.ID].Phone != "919800000002" {
		t.Fatalf("the email candidates: %+v", emails)
	}
	if was := must(st.WhatsNewCandidates(ctx, b.ID, WhatsNewWhatsApp, 10)); len(was) != 1 || was[0].UserID != a.ID {
		t.Fatalf("the WhatsApp candidates: %+v", was)
	}
	if one := must(st.WhatsNewCandidates(ctx, b.ID, WhatsNewEmail, 1)); len(one) != 1 {
		t.Errorf("a limit of one read %d", len(one))
	}
}

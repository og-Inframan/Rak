package notify

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/store"
)

// fakeWhatsApp is the WhatsApp channel: a customer chatting there or not,
// and what it was told.
type fakeWhatsApp struct {
	mu       sync.Mutex
	chatting bool
	takes    bool
	told     []WhatsAppMoment
}

func (f *fakeWhatsApp) Chatting(context.Context, string, string, time.Time) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.chatting
}

func (f *fakeWhatsApp) Tell(_ context.Context, m WhatsAppMoment) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.told = append(f.told, m)
	return f.takes
}

func whatsAppRig(t *testing.T, withPush, withMail bool) (*rig, *fakeWhatsApp) {
	r := newRig(t, withPush, withMail)
	wa := &fakeWhatsApp{takes: true}
	r.n.cfg.WhatsApp = wa
	return r, wa
}

func TestAMomentIsToldOnWhatsAppToo(t *testing.T) {
	r, wa := whatsAppRig(t, false, true)
	if !New(Config{WhatsApp: wa}, r.st).On() {
		t.Fatal("a notifier with WhatsApp alone is off")
	}
	m := r.notice("end:b1", stepLive)
	r.tick()
	r.tick()
	if len(wa.told) != 1 {
		t.Fatalf("told %d times", len(wa.told))
	}
	got := wa.told[0]
	if got.Kind != store.MomentLive || got.MessageID != m.ID || got.UserID != r.user.ID || got.ProjectName != "Rosie's Bakery" ||
		got.Words.Title != "Step 2 of 4 is live ✨" || got.Card == nil || got.Card.Step != 2 {
		t.Fatalf("%+v", got)
	}
	// Told on WhatsApp, a step is not emailed too.
	if mo := r.moment(m.ID); mo.EmailState != store.EmailSkipped || mo.EmailNote != "on WhatsApp" {
		t.Fatalf("the email %s %q", mo.EmailState, mo.EmailNote)
	}
	// The app live is emailed all the same.
	live := r.notice("end:b2", allLive)
	r.tick()
	if mo := r.moment(live.ID); mo.EmailState != store.EmailDue {
		t.Fatalf("the app live's email %s %q", mo.EmailState, mo.EmailNote)
	}
}

func TestChattingOnWhatsAppIsToldThereAlone(t *testing.T) {
	r, wa := whatsAppRig(t, true, true)
	r.subscribe(0)
	wa.chatting = true
	ctx := context.Background()
	// The planner's answer of a turn on WhatsApp: it reached her there.
	if _, err := r.st.AddMessage(ctx, store.Message{ProjectID: r.project.ID, Role: store.RoleUser, Text: "a bakery"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.st.AddMessage(ctx, store.Message{ProjectID: r.project.ID, Role: store.RoleAssistant, Kind: store.KindQuestions,
		Text: "Questions", Data: []byte(`{"questions":[]}`)}); err != nil {
		t.Fatal(err)
	}
	waits, err := r.st.AddMessage(ctx, store.Message{ProjectID: r.project.ID, Role: store.RoleAssistant, Text: "A few questions."})
	if err != nil {
		t.Fatal(err)
	}
	live := r.notice("end:b1", stepLive)
	r.tick()
	if len(r.pusher.sent) != 0 {
		t.Fatalf("pushed %d while she chats on WhatsApp", len(r.pusher.sent))
	}
	if len(wa.told) != 1 || wa.told[0].MessageID != live.ID {
		t.Fatalf("told %+v", wa.told)
	}
	for _, id := range []int64{waits.ID, live.ID} {
		if mo := r.moment(id); mo.PushNote != "on WhatsApp" || mo.EmailState != store.EmailSkipped {
			t.Fatalf("moment %d: %+v", id, mo)
		}
	}
}

func TestOnThePageNothingGoesToWhatsApp(t *testing.T) {
	r, wa := whatsAppRig(t, false, false)
	if err := r.st.SeenProject(context.Background(), r.user.ID, r.project.ID, true, r.clock.now()); err != nil {
		t.Fatal(err)
	}
	r.notice("end:b2", allLive)
	r.tick()
	if len(wa.told) != 0 {
		t.Fatal("told on WhatsApp while on the page")
	}
}

// The planner waiting is told on WhatsApp with the kinds of the cards that
// wait, so WhatsApp can send them themselves.
func TestAWaitsMomentCarriesItsCardsToWhatsApp(t *testing.T) {
	r, wa := whatsAppRig(t, false, false)
	ctx := context.Background()
	if _, err := r.st.AddMessage(ctx, store.Message{ProjectID: r.project.ID, Role: store.RoleUser, Text: "a bakery"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.st.AddMessage(ctx, store.Message{ProjectID: r.project.ID, Role: store.RoleAssistant, Kind: store.KindPalettes,
		Text: "Palettes", Data: []byte(`{"palettes":[]}`)}); err != nil {
		t.Fatal(err)
	}
	waits, err := r.st.AddMessage(ctx, store.Message{ProjectID: r.project.ID, Role: store.RoleAssistant, Text: "Pick the colours you like."})
	if err != nil {
		t.Fatal(err)
	}
	r.tick()
	if len(wa.told) != 1 {
		t.Fatalf("told %d", len(wa.told))
	}
	got := wa.told[0]
	if got.MessageID != waits.ID || got.Kind != store.MomentWaits || len(got.Cards) != 1 || got.Cards[0] != store.KindPalettes {
		t.Fatalf("%+v", got)
	}
}

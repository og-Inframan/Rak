package notify

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	netmail "net/mail"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/mail"
	"github.com/og-inframan/rak/api/internal/mail/mailtest"
	"github.com/og-inframan/rak/api/internal/orchestrator/storefake"
	"github.com/og-inframan/rak/api/internal/push"
	"github.com/og-inframan/rak/api/internal/store"
)

// clock is the test's time, which the store and the notifier both read.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

type fakePusher struct {
	mu     sync.Mutex
	answer push.Result
	sent   []push.Message
	to     []push.Subscription
}

func (f *fakePusher) Send(_ context.Context, sub push.Subscription, m push.Message) (push.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent, f.to = append(f.sent, m), append(f.to, sub)
	return f.answer, nil
}

type fakeMailer struct {
	mu   sync.Mutex
	err  error
	sent []mail.Message
}

func (f *fakeMailer) Send(_ context.Context, m mail.Message) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.sent = append(f.sent, m)
	return nil
}

type rig struct {
	t       *testing.T
	clock   *clock
	st      *storefake.Store
	pusher  *fakePusher
	mailer  *fakeMailer
	n       *Notifier
	user    store.User
	project store.Project
	secret  []byte
}

func newRig(t *testing.T, withPush, withMail bool) *rig {
	t.Helper()
	c := &clock{t: time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)}
	st := storefake.New(c.now)
	r := &rig{t: t, clock: c, st: st, pusher: &fakePusher{answer: push.Result{Status: 201, Accepted: true}},
		mailer: &fakeMailer{}, secret: []byte("a session secret of thirty-two bytes!")}
	cfg := Config{PublicURL: "https://rak.example", Secret: r.secret, Now: c.now}
	if withPush {
		cfg.Push = r.pusher
	}
	if withMail {
		cfg.Mail = r.mailer
	}
	r.n = New(cfg, st)
	ctx := context.Background()
	r.user, _ = st.UpsertGoogleUser(ctx, "rosie@example.com", "Rosie", "sub-rosie")
	r.project, _ = st.CreateProject(ctx, r.user.ID, "Rosie's Bakery")
	return r
}

func (r *rig) subscribe(n int) {
	r.t.Helper()
	if _, err := r.st.SavePushSubscription(context.Background(), store.PushSubscription{
		UserID: r.user.ID, Endpoint: "https://fcm.googleapis.com/fcm/send/" + string(rune('a'+n)), P256DH: "k", Auth: "a",
	}); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) notice(key string, card store.NoticeCard) store.Message {
	r.t.Helper()
	data, _ := json.Marshal(card)
	m, _, err := r.st.AddNotice(context.Background(), store.Notice{Key: key, Message: store.Message{
		ProjectID: r.project.ID, Role: store.RoleAssistant, Kind: store.KindNotice, Text: card.Sentence, Data: data,
	}})
	if err != nil {
		r.t.Fatal(err)
	}
	return m
}

func (r *rig) tick() { r.n.Tick(context.Background()) }

func (r *rig) moment(id int64) store.Moment {
	r.t.Helper()
	m, ok := r.st.Moment(id)
	if !ok {
		r.t.Fatalf("no moment of message %d", id)
	}
	return m
}

var stepLive = store.NoticeCard{Event: store.NoticeLive, BuildID: "b1", Step: 2, Steps: 4, Title: "add the cart",
	URL: "https://bakery.example", Next: &store.NoticeNext{Step: 3}, Sentence: "Step 2 of 4, add the cart, is live: https://bakery.example."}

var allLive = store.NoticeCard{Event: store.NoticeAllLive, BuildID: "b2", Step: 4, Steps: 4, URL: "https://bakery.example",
	Sentence: "All 4 steps are live: https://bakery.example."}

func TestAStepLiveIsPushedOnceAndNotEmailed(t *testing.T) {
	r := newRig(t, true, true)
	r.subscribe(0)
	r.subscribe(1)
	m := r.notice("end:b1", stepLive)
	r.tick()
	r.tick()
	if len(r.pusher.sent) != 2 {
		t.Fatalf("%d pushes, want one a browser", len(r.pusher.sent))
	}
	msg := r.pusher.sent[0]
	var p payload
	if err := json.Unmarshal(msg.Payload, &p); err != nil {
		t.Fatal(err)
	}
	if p.Title != "Step 2 of 4 is live ✨" || p.Body != "Add the cart works now in Rosie's Bakery. Now RAK is on step 3." ||
		p.URL != "https://rak.example/projects/"+r.project.ID || p.Tag != "rak-project-"+r.project.ID {
		t.Fatalf("the push %+v", p)
	}
	if msg.Topic != push.Topic(r.project.ID) || msg.Urgency != "normal" {
		t.Fatalf("topic %q urgency %q", msg.Topic, msg.Urgency)
	}
	got := r.moment(m.ID)
	if got.Kind != store.MomentLive || got.Pushed != 2 || got.EmailState != store.EmailSkipped || got.EmailNote != "pushed" {
		t.Fatalf("the moment %+v", got)
	}
	r.clock.add(3 * time.Minute)
	r.tick()
	if len(r.mailer.sent) != 0 {
		t.Fatal("a pushed step was emailed too")
	}
}

func TestTheAppLiveIsPushedAndEmailedWithItsUnsubscribeLink(t *testing.T) {
	r := newRig(t, true, true)
	r.subscribe(0)
	m := r.notice("end:b2", allLive)
	r.tick()
	if len(r.pusher.sent) != 1 || r.pusher.sent[0].Urgency != "high" {
		t.Fatalf("pushes %+v", r.pusher.sent)
	}
	if got := r.moment(m.ID); got.EmailState != store.EmailDue {
		t.Fatalf("the email %s %s", got.EmailState, got.EmailNote)
	}
	// Not before its two minutes.
	r.clock.add(time.Minute)
	r.tick()
	if len(r.mailer.sent) != 0 {
		t.Fatal("emailed at once")
	}
	r.clock.add(90 * time.Second)
	r.tick()
	r.tick()
	if len(r.mailer.sent) != 1 {
		t.Fatalf("%d emails", len(r.mailer.sent))
	}
	e := r.mailer.sent[0]
	if e.To != "rosie@example.com" || e.Subject != "Rosie's Bakery is live 🎉" || !strings.Contains(e.HTML, `href="https://rak.example/projects/`+r.project.ID+`"`) {
		t.Fatalf("the email %+v", e)
	}
	u, err := url.Parse(e.Unsubscribe)
	if err != nil || u.Path != UnsubscribePath {
		t.Fatalf("the unsubscribe link %q", e.Unsubscribe)
	}
	if id, ok := ReadUnsubscribeToken(r.secret, u.Query().Get("t")); !ok || id != r.user.ID {
		t.Fatal("the unsubscribe token does not name Rosie")
	}
	if !strings.Contains(e.Text, e.Unsubscribe) || !strings.Contains(e.HTML, "Stop these emails") {
		t.Fatal("the unsubscribe link is not in the email")
	}
	if got := r.moment(m.ID); got.EmailState != store.EmailSent {
		t.Fatalf("the email %s", got.EmailState)
	}
}

func TestNothingWhileTheCustomerIsOnThePage(t *testing.T) {
	r := newRig(t, true, true)
	r.subscribe(0)
	ctx := context.Background()
	_ = r.st.SeenProject(ctx, r.user.ID, r.project.ID, true, r.clock.now())
	r.clock.add(20 * time.Second)
	m := r.notice("end:b2", allLive)
	r.tick()
	r.clock.add(5 * time.Minute)
	r.tick()
	if len(r.pusher.sent) != 0 || len(r.mailer.sent) != 0 {
		t.Fatalf("%d pushes, %d emails while on the page", len(r.pusher.sent), len(r.mailer.sent))
	}
	if got := r.moment(m.ID); got.PushNote != "on the page" || got.EmailState != store.EmailSkipped {
		t.Fatalf("%+v", got)
	}

	// Hidden, the next moment is told.
	_ = r.st.SeenProject(ctx, r.user.ID, r.project.ID, false, r.clock.now())
	r.clock.add(time.Second)
	r.notice("end:b1", stepLive)
	r.tick()
	if len(r.pusher.sent) != 1 {
		t.Fatalf("%d pushes once the page was left", len(r.pusher.sent))
	}
}

func TestAMomentSeenBeforeItsEmailIsNotEmailed(t *testing.T) {
	r := newRig(t, false, true)
	m := r.notice("end:b1", stepLive)
	r.tick()
	if got := r.moment(m.ID); got.EmailState != store.EmailDue || got.PushNote != "push is off" {
		t.Fatalf("%+v", got)
	}
	r.clock.add(time.Minute)
	_ = r.st.SeenProject(context.Background(), r.user.ID, r.project.ID, true, r.clock.now())
	r.clock.add(2 * time.Minute)
	r.tick()
	if len(r.mailer.sent) != 0 {
		t.Fatal("emailed what the customer came back to see")
	}
	if got := r.moment(m.ID); got.EmailState != store.EmailSkipped || got.EmailNote != "seen on the page" {
		t.Fatalf("%+v", got)
	}
}

func TestEmailsAreAFewAnHourAndTheLastIsKeptForTheAppLive(t *testing.T) {
	r := newRig(t, false, true)
	for i := 1; i <= 4; i++ {
		c := stepLive
		c.BuildID, c.Step = string(rune('a'+i)), i
		r.notice("end:"+c.BuildID, c)
		r.clock.add(time.Second)
	}
	r.tick()
	r.clock.add(3 * time.Minute)
	r.tick()
	if len(r.mailer.sent) != 2 {
		t.Fatalf("%d emails of steps, want 2", len(r.mailer.sent))
	}
	m := r.notice("end:b2", allLive)
	r.tick()
	r.clock.add(3 * time.Minute)
	r.tick()
	if len(r.mailer.sent) != 3 || r.mailer.sent[2].Subject != "Rosie's Bakery is live 🎉" {
		t.Fatalf("the app live was not emailed: %d", len(r.mailer.sent))
	}
	if got := r.moment(m.ID); got.EmailState != store.EmailSent {
		t.Fatalf("%+v", got)
	}
	throttled := 0
	for _, mo := range r.st.Moments() {
		if mo.EmailNote == "throttled" {
			throttled++
		}
	}
	if throttled != 2 {
		t.Fatalf("%d throttled", throttled)
	}
}

func TestEmailsOffAndNoSettingsSendNothing(t *testing.T) {
	r := newRig(t, true, true)
	_ = r.st.SetEmailNotices(context.Background(), r.user.ID, false)
	m := r.notice("end:b2", allLive)
	r.tick()
	r.clock.add(5 * time.Minute)
	r.tick()
	if len(r.mailer.sent) != 0 {
		t.Fatal("emailed one who turned emails off")
	}
	if got := r.moment(m.ID); got.EmailState != store.EmailNone || got.PushNote != "no subscription" {
		t.Fatalf("%+v", got)
	}

	off := newRig(t, false, false)
	if off.n.On() {
		t.Fatal("on with neither push nor email")
	}
	if err := off.n.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestAFailedEmailIsTriedAgainThenGivenUp(t *testing.T) {
	r := newRig(t, false, true)
	r.mailer.err = errorString("mail: the SMTP server could not be reached")
	m := r.notice("end:b2", allLive)
	r.tick()
	for range 3 {
		r.clock.add(20 * time.Minute)
		r.tick()
	}
	if got := r.moment(m.ID); got.EmailState != store.EmailFailed || got.EmailAttempts != 3 {
		t.Fatalf("%+v", got)
	}
}

type errorString string

func (e errorString) Error() string { return string(e) }

func TestThePlannerWaitingAndCreditsAreMoments(t *testing.T) {
	r := newRig(t, true, false)
	r.subscribe(0)
	ctx := context.Background()
	add := func(m store.Message) store.Message {
		m.ProjectID = r.project.ID
		out, err := r.st.AddMessage(ctx, m)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	add(store.Message{Role: store.RoleUser, Text: "a bakery"})
	add(store.Message{Role: store.RoleAssistant, Kind: store.KindDesign, Text: "Designs", Data: []byte(`{"title":"Home"}`)})
	waits := add(store.Message{Role: store.RoleAssistant, Text: "Pick the one you like."})
	add(store.Message{Role: store.RoleUser, Kind: store.KindChoice, Text: "This one", Data: []byte(`{"design_id":1}`)})
	plain := add(store.Message{Role: store.RoleAssistant, Text: "No card in this turn."})
	credits := r.notice("end:b3", store.NoticeCard{Event: store.NoticeFailed, BuildID: "b3",
		Sentence: "Your app waits for credits, so RAK has not started building it."})
	r.tick()
	if got := r.moment(waits.ID); got.Kind != store.MomentWaits {
		t.Fatalf("%+v", got)
	}
	if _, ok := r.st.Moment(plain.ID); ok {
		t.Fatal("words with no card are a moment")
	}
	if got := r.moment(credits.ID); got.Kind != store.MomentCredits {
		t.Fatalf("%+v", got)
	}
	var titles []string
	for _, m := range r.pusher.sent {
		var p payload
		_ = json.Unmarshal(m.Payload, &p)
		titles = append(titles, p.Title)
	}
	if strings.Join(titles, "|") != "Your designs are ready 👀|Rosie's Bakery is waiting for credits ⏳" {
		t.Fatalf("pushed %q", titles)
	}
}

func TestPushesOfStepsAreThrottledButNotTheAppLive(t *testing.T) {
	r := newRig(t, true, false)
	r.n.cfg.PushesPerHour = 2
	r.subscribe(0)
	for i := 1; i <= 3; i++ {
		c := stepLive
		c.BuildID = string(rune('a' + i))
		r.notice("end:"+c.BuildID, c)
		r.tick()
	}
	r.notice("end:b2", allLive)
	r.tick()
	if len(r.pusher.sent) != 3 {
		t.Fatalf("%d pushes, want two steps and the app live", len(r.pusher.sent))
	}
}

// TestAGoneSubscriptionIsForgotten: the real sender, against a push service
// that says the subscription is gone (404, 410).
func TestAGoneSubscriptionIsForgotten(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusGone} {
		var bodies [][]byte
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			b, _ := io.ReadAll(req.Body)
			bodies = append(bodies, b)
			w.WriteHeader(status)
		}))
		keys, _ := push.GenerateKeys()
		sender := &push.Sender{Keys: keys, Subject: "https://rak.example", Client: srv.Client(),
			AllowEndpoint: func(u *url.URL) bool { return "https://"+u.Host == srv.URL }}
		r := newRig(t, true, false)
		r.n.cfg.Push = sender
		ua, _ := ecdh.P256().GenerateKey(nil)
		if _, err := r.st.SavePushSubscription(context.Background(), store.PushSubscription{UserID: r.user.ID,
			Endpoint: srv.URL + "/push/1", P256DH: base64.RawURLEncoding.EncodeToString(ua.PublicKey().Bytes()),
			Auth: base64.RawURLEncoding.EncodeToString([]byte("0123456789abcdef"))}); err != nil {
			t.Fatal(err)
		}
		m := r.notice("end:b2", allLive)
		r.tick()
		srv.Close()
		if len(bodies) != 1 {
			t.Fatalf("%d: %d posts", status, len(bodies))
		}
		if subs, _ := r.st.PushSubscriptionsOf(context.Background(), r.user.ID); len(subs) != 0 {
			t.Fatalf("%d: the gone subscription is kept", status)
		}
		got, _ := push.Decrypt(ua, []byte("0123456789abcdef"), bodies[0])
		if !bytes.Contains(got, []byte(`"title":"Rosie's Bakery is live 🎉"`)) {
			t.Fatalf("the browser read %s", got)
		}
		if mo := r.moment(m.ID); mo.Pushed != 0 || !strings.Contains(mo.PushNote, "1 gone") {
			t.Fatalf("%+v", mo)
		}
	}
}

// TestAnEmailOverSMTP: the real mailer, to an SMTP server speaking STARTTLS
// with a certificate of its own: what a mail client reads.
func TestAnEmailOverSMTP(t *testing.T) {
	srv, pool := mailtest.New(t, false, true)
	mailer, err := mail.New(mail.Config{Host: "127.0.0.1", Port: srv.Port, Username: "rak@example.com",
		Password: mailtest.Password, From: "hello@rak.example", FromName: "RAK", HelloName: "rak.example", RootCAs: pool})
	if err != nil {
		t.Fatal(err)
	}
	r := newRig(t, false, true)
	r.n.cfg.Mail = mailer
	r.notice("end:b2", allLive)
	r.tick()
	r.clock.add(3 * time.Minute)
	r.tick()
	s := srv.Last()
	if s == nil || !s.TLS || s.AuthBeforeTLS || s.Pass != mailtest.Password {
		t.Fatalf("the session %+v", s)
	}
	msg, err := netmail.ReadMessage(bytes.NewReader(s.Data))
	if err != nil {
		t.Fatal(err)
	}
	subject, _ := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))
	unsub := msg.Header.Get("List-Unsubscribe")
	if subject != "Rosie's Bakery is live 🎉" || !strings.HasPrefix(unsub, "<https://rak.example/api/email/unsubscribe?t=") ||
		msg.Header.Get("List-Unsubscribe-Post") != "List-Unsubscribe=One-Click" || msg.Header.Get("To") != "rosie@example.com" {
		t.Fatalf("the headers %v", msg.Header)
	}
	_, params, _ := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	mr := multipart.NewReader(msg.Body, params["boundary"])
	var kinds []string
	for {
		p, err := mr.NextPart()
		if err != nil {
			break
		}
		body, _ := io.ReadAll(p)
		kind, _, _ := mime.ParseMediaType(p.Header.Get("Content-Type"))
		kinds = append(kinds, kind)
		if !strings.Contains(string(body), "https://rak.example/projects/"+r.project.ID) {
			t.Errorf("the %s part has no link to the project", kind)
		}
	}
	if strings.Join(kinds, ",") != "text/plain,text/html" {
		t.Fatalf("parts %v", kinds)
	}
}

func TestUnsubscribeTokens(t *testing.T) {
	secret := []byte("a session secret of thirty-two bytes!")
	tok := UnsubscribeToken(secret, "user-1")
	if id, ok := ReadUnsubscribeToken(secret, tok); !ok || id != "user-1" {
		t.Fatal("a token does not read back")
	}
	forged := UnsubscribeToken([]byte("another secret, also thirty-two!!"), "user-1")
	other := base64.RawURLEncoding.EncodeToString([]byte("user-2")) + tok[strings.Index(tok, "."):]
	for _, bad := range []string{"", "x", forged, other, tok + "x", strings.Repeat("a", 300)} {
		if _, ok := ReadUnsubscribeToken(secret, bad); ok {
			t.Errorf("%q read", bad)
		}
	}
	if _, ok := ReadUnsubscribeToken(nil, tok); ok {
		t.Fatal("read with no secret")
	}
}

func TestAnAppMovedOntoTheEngineIsToldOnce(t *testing.T) {
	r := newRig(t, true, true)
	r.subscribe(0)
	m := r.notice("end:b9", store.NoticeCard{Event: store.NoticeMoved, BuildID: "b9", BuildKind: store.BuildMoveToEngine,
		URL:      "https://web-rosies-bakery.prod-1.inframan.live",
		Sentence: "RAK moved your app onto its new engine: it works as before, with all its data."})
	r.tick()
	got := r.moment(m.ID)
	if got.Kind != store.MomentMoved || got.EmailState != store.EmailDue {
		t.Fatalf("the moment %+v", got)
	}
	var p payload
	if len(r.pusher.sent) != 1 || json.Unmarshal(r.pusher.sent[0].Payload, &p) != nil ||
		p.Title != "Rosie's Bakery has moved to RAK's new engine 🚀" {
		t.Fatalf("pushed %+v", r.pusher.sent)
	}
	// Pushed, and emailed all the same: it happens once.
	r.clock.add(3 * time.Minute)
	r.tick()
	r.tick()
	if len(r.mailer.sent) != 1 || !strings.Contains(r.mailer.sent[0].Text, "works as before, with all its data") {
		t.Fatalf("emails %+v", r.mailer.sent)
	}
	// Told once.
	r.tick()
	if len(r.pusher.sent) != 1 || len(r.mailer.sent) != 1 {
		t.Fatalf("told again: %d pushes, %d emails", len(r.pusher.sent), len(r.mailer.sent))
	}
}

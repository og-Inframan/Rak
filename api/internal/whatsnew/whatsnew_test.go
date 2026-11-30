package whatsnew

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/og-inframan/rak/api/internal/mail"
	"github.com/og-inframan/rak/api/internal/notify"
	"github.com/og-inframan/rak/api/internal/store"
	"github.com/og-inframan/rak/api/internal/whatsapp"
)

const testSecret = "release-webhook-secret-0123456789abcdef"

var testSessionSecret = []byte("session-secret-0123456789abcdef0123456789")

// testStore is a Postgres of its own, made in the server
// RAK_TEST_DATABASE_URL names and dropped afterwards; skipped without it.
func testStore(t *testing.T) *store.Postgres {
	t.Helper()
	base := os.Getenv("RAK_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("RAK_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatalf("the test database server: %v", err)
	}
	name := fmt.Sprintf("rak_test_whatsnew_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
		_ = admin.Close(context.Background())
	})
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	st, err := store.OpenPostgres(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	return st
}

// fakeMail is the SMTP server: what it was sent, and the addresses it
// refuses a number of times.
type fakeMail struct {
	mu     sync.Mutex
	sent   []mail.Message
	refuse map[string]int
}

func (f *fakeMail) Send(_ context.Context, m mail.Message) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.refuse[m.To] > 0 {
		f.refuse[m.To]--
		return fmt.Errorf("mail: the server refused %s: 451 try again later", m.To)
	}
	f.sent = append(f.sent, m)
	return nil
}

func (f *fakeMail) to() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, m := range f.sent {
		out = append(out, m.To)
	}
	sort.Strings(out)
	return out
}

// fakeWhatsApp is the bot: what it sent, the numbers whose 24 hours Meta
// says are over, and those it fails a number of times.
type fakeWhatsApp struct {
	mu      sync.Mutex
	ready   bool
	sent    []sentWhatsApp
	outside map[string]bool
	fail    map[string]int
}

type sentWhatsApp struct{ phone, text, ref string }

func (f *fakeWhatsApp) Ready() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.ready
}

func (f *fakeWhatsApp) Announce(_ context.Context, phone, text, ref string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.outside[phone] {
		return &whatsapp.APIError{Status: 400, Code: whatsapp.CodeOutsideWindow, Message: "Re-engagement message to " + phone}
	}
	if f.fail[phone] > 0 {
		f.fail[phone]--
		return errors.New("fast2sms whatsapp: the request to " + phone + " timed out")
	}
	f.sent = append(f.sent, sentWhatsApp{phone, text, ref})
	return nil
}

func (f *fakeWhatsApp) to() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, s := range f.sent {
		out = append(out, s.phone)
	}
	sort.Strings(out)
	return out
}

// clock is a time that moves when the test says.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func newAnnouncer(st store.WhatsNew, m *fakeMail, wa *fakeWhatsApp, c *clock, entries ...store.WhatsNewEntry) *Announcer {
	cfg := Config{
		Entries:       entries,
		PublicURL:     "https://rak.inframan.live",
		Secret:        testSessionSecret,
		WebhookSecret: testSecret,
		EmailGap:      time.Millisecond,
		WhatsAppGap:   time.Millisecond,
		ReadyWait:     10 * time.Millisecond,
		Now:           c.Now,
	}
	if m != nil {
		cfg.Mail = m
	}
	if wa != nil {
		cfg.WhatsApp = wa
	}
	return New(cfg, st)
}

// release is Inframan's release_success webhook, as its sender sends it.
func release(t *testing.T, a *Announcer, token, body string) (int, map[string]any) {
	return releaseOf(t, a, token, ReleaseEvent, body)
}

// releaseOf is a webhook of event.
func releaseOf(t *testing.T, a *Announcer, token, event, body string) (int, map[string]any) {
	t.Helper()
	mux := http.NewServeMux()
	a.Routes(mux)
	r := httptest.NewRequest(http.MethodPost, WebhookPath, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	if event != "" {
		r.Header.Set("X-Inframan-Event", event)
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

const releaseBodyJSON = `{"event":"release_success","delivery_id":"d-1","application":"rak","infrastructure_id":"f498","revision":57,"images":{"api":"x"}}`

var (
	ownDomain = store.WhatsNewEntry{ID: "own-domain", Line: "Use your own domain for your app."}
	rollBack  = store.WhatsNewEntry{ID: "roll-back", Line: "Roll back your app to an earlier version whenever you want."}
	payments  = store.WhatsNewEntry{ID: "payments", Line: "Take online payments in your app with Razorpay."}
)

func TestTheWebhookNeedsItsSecretAndAReleaseServed(t *testing.T) {
	c := &clock{t: time.Now()}
	a := newAnnouncer(nil, nil, nil, c) // no entries: nothing reaches a store
	if code, _ := release(t, a, "", releaseBodyJSON); code != http.StatusUnauthorized {
		t.Errorf("no token: %d", code)
	}
	if code, _ := release(t, a, "wrong-wrong-wrong-wrong-wrong-wrong", releaseBodyJSON); code != http.StatusUnauthorized {
		t.Errorf("a wrong token: %d", code)
	}
	if code, out := release(t, a, testSecret, releaseBodyJSON); code != http.StatusAccepted || out["status"] != "nothing_new" {
		t.Errorf("a release of no entries: %d %v", code, out)
	}
	if code, out := releaseOf(t, a, testSecret, "deploy_success", `{"event":"deploy_success","service":"api"}`); code != http.StatusAccepted || out["status"] != "ignored" {
		t.Errorf("a service deployed, its traffic not moved: %d %v", code, out)
	}
	if code, out := releaseOf(t, a, testSecret, "", `{"event":"scan_blocked"}`); code != http.StatusAccepted || out["status"] != "ignored" {
		t.Errorf("another event in the body alone: %d %v", code, out)
	}
	if code, out := releaseOf(t, a, testSecret, "", `{"release":{"revision":3}}`); code != http.StatusAccepted || out["status"] != "nothing_new" {
		t.Errorf("a release stage's webhook, no event named: %d %v", code, out)
	}

	off := New(Config{Now: c.Now}, nil)
	if code, _ := release(t, off, testSecret, releaseBodyJSON); code != http.StatusServiceUnavailable {
		t.Errorf("no secret set: %d", code)
	}
	mux := http.NewServeMux()
	a.Routes(mux)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, WebhookPath, nil))
	if w.Code != http.StatusMethodNotAllowed {
		t.Errorf("a GET: %d", w.Code)
	}
}

func TestARevisionIsReadWhereverTheBodyPutsIt(t *testing.T) {
	for _, tc := range []struct {
		body string
		want int
	}{
		{`{"event":"release_success","revision":57}`, 57},
		{`{"release":{"revision":"58"}}`, 58},
		{`{"release": {"revision": 60} }`, 60},
		{`{"revision":"x"}`, 0},
		{`{"revision":-3}`, 0},
		{`{"release":{"revision":59.5}}`, 0},
		{`not json`, 0},
	} {
		var b releaseBody
		_ = json.Unmarshal([]byte(tc.body), &b)
		got := revision(b.Revision)
		if got == 0 {
			got = revision(b.Release.Revision)
		}
		if got != tc.want {
			t.Errorf("%s: %d, want %d", tc.body, got, tc.want)
		}
	}
}

// people are the accounts of a test: the release's news goes to some, by
// some channel, and not to others.
type people struct {
	asha, off, meera, ravi, sita, stop, late store.User
}

func makePeople(t *testing.T, st *store.Postgres) people {
	t.Helper()
	now := time.Now()
	ctx := context.Background()
	user := func(email string) store.User {
		u, err := st.UpsertGoogleUser(ctx, email, "Someone", "sub-"+email)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	// A WhatsApp-only account whose number last wrote at at.
	n := 0
	number := func(phone string, at time.Time) store.User {
		n++
		if _, err := st.EnqueueWhatsApp(ctx, store.WhatsAppInbound{ID: fmt.Sprintf("wamid.%d", n), Phone: phone, Kind: store.InboundText,
			Text: "hi", ReceivedAt: at}, store.WhatsAppLimits{PerMinute: 20, PerHour: 120}); err != nil {
			t.Fatal(err)
		}
		_, u, _, err := st.WhatsAppPerson(ctx, phone, "Someone")
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	var p people
	p.asha = user("asha@example.com")
	p.off = user("off@example.com")
	if err := st.SetEmailNotices(ctx, p.off.ID, false); err != nil {
		t.Fatal(err)
	}
	// Meera has both: an address, and a number linked that wrote just now.
	p.meera = user("meera@example.com")
	code, _, err := st.NewWhatsAppLinkCode(ctx, p.meera.ID, time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	if out, _, err := st.LinkWhatsApp(ctx, code, "919800000004", now); err != nil || out != store.LinkDone {
		t.Fatalf("the link: %v, %v", out, err)
	}
	p.ravi = number("919800000001", now.Add(-time.Hour))
	p.sita = number("919800000002", now.Add(-30*time.Hour)) // her 24 hours are over
	p.stop = number("919800000003", now.Add(-time.Minute))
	if err := st.SetWhatsAppOptOut(ctx, "919800000003", true); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestAReleasesNewsGoesToEveryCustomerOnceByEmailAndWhatsApp(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	p := makePeople(t, st)
	c := &clock{t: time.Now()}
	m := &fakeMail{}
	wa := &fakeWhatsApp{ready: true}
	a := newAnnouncer(st, m, wa, c, ownDomain, rollBack)

	code, out := release(t, a, testSecret, releaseBodyJSON)
	if code != http.StatusAccepted || out["status"] != "queued" {
		t.Fatalf("the release: %d %v", code, out)
	}
	// One who signs up after the release is not told what it brought.
	if _, err := st.UpsertGoogleUser(ctx, "late@example.com", "Late", "sub-late"); err != nil {
		t.Fatal(err)
	}
	c.add(time.Second)
	if err := a.Pass(ctx); err != nil {
		t.Fatal(err)
	}

	if got, want := strings.Join(m.to(), ","), "asha@example.com,meera@example.com"; got != want {
		t.Errorf("emailed %s, want %s", got, want)
	}
	if got, want := strings.Join(wa.to(), ","), "919800000001,919800000004"; got != want {
		t.Errorf("sent on WhatsApp to %s, want %s", got, want)
	}
	for _, e := range m.sent {
		if !strings.Contains(e.Text, ownDomain.Line) || !strings.Contains(e.Text, rollBack.Line) ||
			!strings.Contains(e.Text, "https://rak.inframan.live\n") || e.Unsubscribe == "" {
			t.Errorf("the email to %s:\n%s", e.To, e.Text)
		}
		// Its unsubscribe link names the account it went to.
		u, _ := url.Parse(e.Unsubscribe)
		id, ok := notify.ReadUnsubscribeToken(testSessionSecret, u.Query().Get("t"))
		if !ok || (id != p.asha.ID && id != p.meera.ID) {
			t.Errorf("the unsubscribe link of %s names %q", e.To, id)
		}
	}
	for _, s := range wa.sent {
		if s.text != WhatsAppText(store.WhatsNewBatch{Lines: []string{ownDomain.Line, rollBack.Line}}, "https://rak.inframan.live") ||
			!strings.HasPrefix(s.ref, "whatsnew:") {
			t.Errorf("the WhatsApp message to %s: %q (%s)", s.phone, s.text, s.ref)
		}
	}

	// The webhook again (Inframan tries again), a restart, a later look: no
	// one is sent anything twice.
	if code, out := release(t, a, testSecret, releaseBodyJSON); code != http.StatusAccepted || out["status"] != "nothing_new" {
		t.Errorf("the webhook again: %d %v", code, out)
	}
	c.add(2 * time.Hour)
	if err := a.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	restarted := newAnnouncer(st, m, wa, c, ownDomain, rollBack)
	if err := restarted.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if len(m.sent) != 2 || len(wa.sent) != 2 {
		t.Fatalf("sent again: %d emails, %d WhatsApp messages", len(m.sent), len(wa.sent))
	}

	// The next release tells only what it added.
	next := newAnnouncer(st, m, wa, c, ownDomain, payments, rollBack)
	if code, out := release(t, next, testSecret, `{"release":{"revision":58}}`); code != http.StatusAccepted || out["status"] != "queued" {
		t.Fatalf("the next release: %d %v", code, out)
	}
	if err := next.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	// Late, who signed up between the two releases, is told the second's
	// news alone; Ravi's and Meera's numbers are still inside their 24 hours.
	var second []string
	for _, e := range m.sent[2:] {
		second = append(second, e.To)
		if !strings.Contains(e.Text, payments.Line) || strings.Contains(e.Text, ownDomain.Line) || strings.Contains(e.Text, rollBack.Line) {
			t.Errorf("the second email to %s:\n%s", e.To, e.Text)
		}
	}
	sort.Strings(second)
	if got, want := strings.Join(second, ","), "asha@example.com,late@example.com,meera@example.com"; got != want {
		t.Errorf("the second release emailed %s, want %s", got, want)
	}
	if len(wa.sent) != 4 {
		t.Fatalf("after the next release: %d WhatsApp messages", len(wa.sent))
	}
	for _, s := range wa.sent[2:] {
		if !strings.Contains(s.text, payments.Line) || strings.Contains(s.text, rollBack.Line) {
			t.Errorf("the second WhatsApp message: %+v", s)
		}
	}
	batches, err := st.WhatsNewBatchesSince(ctx, time.Time{})
	if err != nil || len(batches) != 2 || batches[0].Revision != 57 || batches[1].Revision != 58 {
		t.Errorf("the batches: %+v, %v", batches, err)
	}

	tally, err := st.WhatsNewTally(ctx, batches[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	// Emails: Asha and Meera sent, Off skipped (turned off); the WhatsApp-only
	// accounts have no address, so no row. WhatsApp: Ravi and Meera sent,
	// Sita (outside) and Stop skipped.
	if tally[store.WhatsNewEmail][store.WhatsNewSent] != 2 || tally[store.WhatsNewEmail][store.WhatsNewSkipped] != 1 ||
		tally[store.WhatsNewWhatsApp][store.WhatsNewSent] != 2 || tally[store.WhatsNewWhatsApp][store.WhatsNewSkipped] != 2 {
		t.Errorf("the first batch's tally: %v", tally)
	}
}

func TestASendThatFailedIsTriedAgainLaterAndOneOutsideThe24HoursIsNot(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	makePeople(t, st)
	c := &clock{t: time.Now()}
	m := &fakeMail{refuse: map[string]int{"asha@example.com": 1}}
	wa := &fakeWhatsApp{ready: true, fail: map[string]int{"919800000001": 1}, outside: map[string]bool{"919800000004": true}}
	a := newAnnouncer(st, m, wa, c, ownDomain)
	if code, _ := release(t, a, testSecret, releaseBodyJSON); code != http.StatusAccepted {
		t.Fatal(code)
	}
	if err := a.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(m.to(), ","); got != "meera@example.com" {
		t.Errorf("emailed %s", got)
	}
	if got := strings.Join(wa.to(), ","); got != "" {
		t.Errorf("sent on WhatsApp to %s", got)
	}

	// Too soon to try again.
	c.add(10 * time.Minute)
	if err := a.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if len(m.sent) != 1 || len(wa.sent) != 0 {
		t.Fatalf("tried again at once: %d, %d", len(m.sent), len(wa.sent))
	}
	c.add(time.Hour)
	if err := a.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(m.to(), ","); got != "asha@example.com,meera@example.com" {
		t.Errorf("emailed %s after a while", got)
	}
	// Ravi wrote an hour before the release; an hour and ten minutes on he
	// is still inside his 24 hours. Meera's number was outside by Meta's word,
	// and is not tried again.
	if got := strings.Join(wa.to(), ","); got != "919800000001" {
		t.Errorf("sent on WhatsApp to %s after a while", got)
	}
	b, _ := st.WhatsNewBatchesSince(ctx, time.Time{})
	tally, _ := st.WhatsNewTally(ctx, b[0].ID)
	if tally[store.WhatsNewWhatsApp][store.WhatsNewSkipped] != 3 || tally[store.WhatsNewEmail][store.WhatsNewFailed] != 0 {
		t.Errorf("the tally: %v", tally)
	}
}

func TestADaysEmailsAreCountedAndTheRestGoLater(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	makePeople(t, st)
	c := &clock{t: time.Now()}
	m := &fakeMail{}
	a := newAnnouncer(st, m, nil, c, ownDomain)
	a.cfg.EmailsPerDay = 1
	if code, _ := release(t, a, testSecret, releaseBodyJSON); code != http.StatusAccepted {
		t.Fatal(code)
	}
	if err := a.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if len(m.sent) != 1 {
		t.Fatalf("%d emails sent, the day's count one", len(m.sent))
	}
	c.add(time.Hour)
	if err := a.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if len(m.sent) != 1 {
		t.Fatalf("%d emails within the day", len(m.sent))
	}
	c.add(24 * time.Hour)
	if err := a.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(m.to(), ","); got != "asha@example.com,meera@example.com" {
		t.Errorf("emailed %s a day on", got)
	}
}

func TestWhatsAppWaitsWhileTheBotDoesNotKnowItsNumber(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	makePeople(t, st)
	c := &clock{t: time.Now()}
	wa := &fakeWhatsApp{}
	a := newAnnouncer(st, nil, wa, c, ownDomain)
	if code, _ := release(t, a, testSecret, releaseBodyJSON); code != http.StatusAccepted {
		t.Fatal(code)
	}
	if err := a.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	b, _ := st.WhatsNewBatchesSince(ctx, time.Time{})
	if tally, _ := st.WhatsNewTally(ctx, b[0].ID); len(tally) != 0 || len(wa.sent) != 0 {
		t.Fatalf("WhatsApp went before the bot was ready: %v, %d", tally, len(wa.sent))
	}
	wa.mu.Lock()
	wa.ready = true
	wa.mu.Unlock()
	if err := a.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(wa.to(), ","); got != "919800000001,919800000004" {
		t.Errorf("sent on WhatsApp to %s once the bot was ready", got)
	}
}

func TestOldNewsIsNotSent(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	makePeople(t, st)
	c := &clock{t: time.Now()}
	m := &fakeMail{}
	a := newAnnouncer(st, nil, nil, c, ownDomain) // no channel at the release
	if code, _ := release(t, a, testSecret, releaseBodyJSON); code != http.StatusAccepted {
		t.Fatal(code)
	}
	c.add(15 * 24 * time.Hour)
	later := newAnnouncer(st, m, nil, c, ownDomain)
	if err := later.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if len(m.sent) != 0 {
		t.Errorf("news of 15 days ago was emailed to %v", m.to())
	}
}

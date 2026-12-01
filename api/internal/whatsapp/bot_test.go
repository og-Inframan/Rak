package whatsapp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/og-inframan/rak/api/internal/auth"
	"github.com/og-inframan/rak/api/internal/planner"
	"github.com/og-inframan/rak/api/internal/store"
	"github.com/og-inframan/rak/api/internal/web"
)

// testStore is RAK's Postgres store on a database of the test's own, on the
// server RAK_TEST_DATABASE_URL names, as RAK runs its store tests; without
// it the test is skipped.
func testStore(t *testing.T) *store.Postgres {
	t.Helper()
	base := os.Getenv("RAK_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("RAK_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("rak_watest_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(base)
	u.Path = "/" + name
	st, err := store.OpenPostgres(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		st.Close()
		_, _ = admin.Exec(context.Background(), "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
		_ = admin.Close(context.Background())
	})
	return st
}

// fakePlanner answers each message with its next answer function, writing
// its cards to the store as RAK's MCP server would, and keeps what it was
// sent.
type fakePlanner struct {
	mu      sync.Mutex
	next    int
	sent    []string
	answers []func(conv, text string, emit func(planner.Event)) error
}

func (f *fakePlanner) NewConversation(context.Context) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.next++
	return fmt.Sprintf("CONV%d", f.next), nil
}

func (f *fakePlanner) Send(_ context.Context, conv, text string, emit func(planner.Event)) error {
	f.mu.Lock()
	f.sent = append(f.sent, text)
	var answer func(string, string, func(planner.Event)) error
	if len(f.answers) > 0 {
		answer, f.answers = f.answers[0], f.answers[1:]
	}
	f.mu.Unlock()
	if answer == nil {
		emit(planner.Event{Kind: "text", Delta: "ok"})
		emit(planner.Event{Kind: "done"})
		return nil
	}
	return answer(conv, text, emit)
}

func (f *fakePlanner) then(a ...func(conv, text string, emit func(planner.Event)) error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answers = append(f.answers, a...)
}

func (f *fakePlanner) last() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.sent) == 0 {
		return ""
	}
	return f.sent[len(f.sent)-1]
}

func (f *fakePlanner) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.sent)
}

const (
	rosie     = "919876543210"
	sam       = "919812345678"
	secret    = "a-webhook-secret-of-forty-or-so-characters-0123"
	publicURL = "https://rak.example"
)

type rig struct {
	t     *testing.T
	st    *store.Postgres
	f     *fakeF2S
	pl    *fakePlanner
	au    *auth.Auth
	bot   *Bot
	srv   *httptest.Server
	clock *clock
	n     int
}

type clock struct {
	mu sync.Mutex
	d  time.Duration
}

func (c *clock) now() time.Time      { c.mu.Lock(); defer c.mu.Unlock(); return time.Now().Add(c.d) }
func (c *clock) add(d time.Duration) { c.mu.Lock(); c.d += d; c.mu.Unlock() }

func newRig(t *testing.T, tune ...func(*Config)) *rig {
	t.Helper()
	st := testStore(t)
	au := auth.New(auth.Config{PublicURL: publicURL, StateSecret: []byte("a state secret of thirty-two bytes!!")}, st)
	pl := &fakePlanner{}
	f := newFakeF2S(t)
	c := &clock{}
	cfg := Config{Sender: f.client(), WebhookSecret: []byte(secret), PublicURL: publicURL, Auth: au, Now: c.now}
	for _, fn := range tune {
		fn(&cfg)
	}
	b := New(cfg, st)
	// A retry's answer to a message sent here is told here (retried.go), as
	// RAK's api wires the two.
	h := web.New(web.Config{Heartbeat: 20 * time.Millisecond, CardPoll: 10 * time.Millisecond, Answers: b}, st, pl, au)
	b.SetWeb(h)
	if err := b.findNumber(context.Background()); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	b.Routes(mux)
	mux.Handle("/", h)
	srv := httptest.NewTLSServer(mux)
	t.Cleanup(srv.Close)
	return &rig{t: t, st: st, f: f, pl: pl, au: au, bot: b, srv: srv, clock: c}
}

// webhook posts Fast2SMS's webhook as it would.
func (r *rig) webhook(body string) int {
	r.t.Helper()
	req, _ := http.NewRequest(http.MethodPost, r.srv.URL+WebhookPath, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(SecretHeader, secret)
	resp, err := r.srv.Client().Do(req)
	if err != nil {
		r.t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

// drain answers every message queued.
func (r *rig) drain() {
	for r.bot.workOne(context.Background()) {
	}
}

// say is the person sending words, answered: what RAK sent them.
func (r *rig) say(phone, text string) []sentMessage {
	r.t.Helper()
	r.n++
	if status := r.webhook(metaWebhook(testNumberID, textMessage(fmt.Sprintf("wamid.in.%d", r.n), phone, text), "")); status != 200 {
		r.t.Fatalf("the webhook: %d", status)
	}
	r.drain()
	return r.f.take()
}

// tap is the person tapping a button or a list row.
func (r *rig) tap(phone, id, title string) []sentMessage {
	r.t.Helper()
	r.n++
	if status := r.webhook(metaWebhook(testNumberID, tapMessage(fmt.Sprintf("wamid.in.%d", r.n), phone, id, title), "")); status != 200 {
		r.t.Fatalf("the webhook: %d", status)
	}
	r.drain()
	return r.f.take()
}

// card keeps a planner's card, as RAK's MCP server does.
func (r *rig) card(projectID string, kind store.MessageKind, text string, data any) store.Message {
	r.t.Helper()
	raw, _ := json.Marshal(data)
	m, err := r.st.AddMessage(context.Background(), store.Message{ProjectID: projectID, Role: store.RoleAssistant, Kind: kind, Text: text, Data: raw})
	if err != nil {
		r.t.Fatal(err)
	}
	return m
}

func (r *rig) projectOf(conv string) store.Project {
	r.t.Helper()
	pr, err := r.st.ProjectOfConversation(context.Background(), conv)
	if err != nil {
		r.t.Fatal(err)
	}
	return pr
}

func bodies(sent []sentMessage) string {
	var out []string
	for _, m := range sent {
		out = append(out, m.Body())
	}
	return strings.Join(out, "\n---\n")
}

func mustSay(t *testing.T, sent []sentMessage, words ...string) {
	t.Helper()
	all := bodies(sent)
	for _, w := range words {
		if !strings.Contains(all, w) {
			t.Fatalf("no %q in what RAK sent:\n%s", w, all)
		}
	}
}

func buttonOf(t *testing.T, sent []sentMessage, prefix string) string {
	t.Helper()
	for _, m := range sent {
		for _, id := range m.ButtonIDs() {
			if strings.HasPrefix(id, prefix) {
				return id
			}
		}
	}
	t.Fatalf("no button %s… in what RAK sent:\n%s", prefix, bodies(sent))
	return ""
}

var harbour = store.Palette{Name: "Harbour", Mood: "Calm blues, like the sea front.",
	Colors: store.PaletteColors{Background: "#f4f7fb", Surface: "#ffffff", Text: "#13233a", Muted: "#5b6b80", Primary: "#1f5fbf", Accent: "#e0a526"},
	Fonts:  store.Fonts{Heading: "Fraunces", Body: "Inter"}}

var bakehouse = store.Palette{Name: "Bakehouse", Mood: "Warm flour and crust.",
	Colors: store.PaletteColors{Background: "#fbf6ee", Surface: "#fffdf9", Text: "#2b1d12", Muted: "#7a6552", Primary: "#8a3b12", Accent: "#d9a441"},
	Fonts:  store.Fonts{Heading: "Playfair Display", Body: "Source Sans 3"}}

func TestAnAppMadeOnWhatsAppFromHelloToBuildIt(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()

	// A number RAK does not know is a person on Free, welcomed.
	sent := r.say(rosie, "Hi")
	mustSay(t, sent, "Hi Rosie! I'm RAK", "Free plan")
	n, u, made, err := r.st.WhatsAppPerson(ctx, rosie, "")
	if err != nil || made || !u.IsWhatsAppOnly() || u.Name != "Rosie Baker" {
		t.Fatalf("the person: %+v %v %v", u, made, err)
	}
	if a, _ := r.st.Account(ctx, u.ID, time.Now()); a.Plan != "free" {
		t.Fatalf("the plan %s", a.Plan)
	}
	if r.pl.count() != 0 {
		t.Fatal("a hello sent to the planner")
	}

	// What they want goes to the planner, in a project made for it.
	questions := store.QuestionsCard{Intro: "A few things first.", Questions: []store.Question{
		{ID: "who", Text: "Who orders?", Options: []store.Option{{Label: "People in town"}, {Label: "Cafés"}, {Label: "Both"}}},
		{ID: "look", Text: "How should it feel?", Multiple: true, Other: true, Options: []store.Option{{Label: "Warm"}, {Label: "Calm"}}},
	}}
	var projectID string
	r.pl.then(func(conv, _ string, emit func(planner.Event)) error {
		projectID = r.projectOf(conv).ID
		emit(planner.Event{Kind: "text", Delta: "Lovely! **A few questions** first."})
		r.card(projectID, store.KindQuestions, "Asked 2 questions", questions)
		emit(planner.Event{Kind: "tool", Tool: "rak_ask_questions"})
		emit(planner.Event{Kind: "done", CostMicros: 1000})
		return nil
	})
	sent = r.say(rosie, "I want an app for my bakery in Pune, people order cakes")
	if r.pl.last() != "I want an app for my bakery in Pune, people order cakes" {
		t.Fatalf("the planner was sent %q", r.pl.last())
	}
	mustSay(t, sent, "Lovely! *A few questions* first.", "*1. Who orders?* (pick one)", "c) Both", "*1a 2b*")
	if n, _ = r.st.WhatsAppOf(ctx, u.ID); n.ProjectID != projectID {
		t.Fatalf("the project chosen %q, made %q", n.ProjectID, projectID)
	}

	// Letters are the card's answers.
	var spec store.Spec
	var palettes store.Message
	r.pl.then(func(_, _ string, emit func(planner.Event)) error {
		var err error
		spec, err = r.st.ProposeSpec(ctx, projectID, store.SpecWebApp, "Rosie's Cakes", "Order a cake, pick it up.", "# Rosie's Cakes",
			[]store.Step{{Title: "Browse cakes", Description: "The menu."}, {Title: "Order a cake", Description: "A form.", Backend: true}})
		if err != nil {
			return err
		}
		emit(planner.Event{Kind: "tool", Tool: "rak_propose_spec"})
		palettes = r.card(projectID, store.KindPalettes, "Proposed 2 palettes", store.PalettesCard{Palettes: []store.Palette{harbour, bakehouse}})
		emit(planner.Event{Kind: "tool", Tool: "rak_propose_palettes"})
		emit(planner.Event{Kind: "text", Delta: "Here's the plan. Pick the colours you like."})
		emit(planner.Event{Kind: "done"})
		return nil
	})
	sent = r.say(rosie, "1c 2ab")
	if got := r.pl.last(); got != "**Who orders?** Both\n**How should it feel?** Warm, Calm" {
		t.Fatalf("the planner was sent %q", got)
	}
	mustSay(t, sent, "Here's the plan.", "📋 *Rosie's Cakes*", "1. Browse cakes", "2. Order a cake", "The whole plan: "+publicURL+SignInPage+"?token=",
		"Pick the colours you like", "*Bakehouse*: Warm flour")
	pick := buttonOf(t, sent, fmt.Sprintf("pal:%s:%d:", projectID, palettes.ID))
	if pick != fmt.Sprintf("pal:%s:%d:0", projectID, palettes.ID) {
		t.Fatalf("the first palette's button %q", pick)
	}

	// A palette tapped is chosen, as on the web; the planner makes the design.
	var design store.Message
	r.pl.then(func(_, text string, emit func(planner.Event)) error {
		if !strings.Contains(text, "I choose the palette Bakehouse") {
			return fmt.Errorf("the planner was sent %q", text)
		}
		design = r.card(projectID, store.KindDesign, "Design: Cakes first", store.DesignCard{Name: "Cakes first", Idea: "The cakes, big.",
			Palette: bakehouse, HTML: "<!doctype html><html><body>Cakes</body></html>"})
		emit(planner.Event{Kind: "tool", Tool: "rak_propose_design"})
		emit(planner.Event{Kind: "text", Delta: "Here is your home screen."})
		emit(planner.Event{Kind: "done"})
		return nil
	})
	sent = r.tap(rosie, fmt.Sprintf("pal:%s:%d:1", projectID, palettes.ID), "Bakehouse")
	mustSay(t, sent, "Here is your home screen.", "*Cakes first*: The cakes, big.", "Tap *Build it*")
	build := buttonOf(t, sent, "b:")
	if build != fmt.Sprintf("b:%s:%s:%d", projectID, spec.ID, design.ID) {
		t.Fatalf("Build it is %q", build)
	}
	if s, _ := r.st.LatestSpec(ctx, projectID); s.Palette == nil || s.Palette.Name != "Bakehouse" {
		t.Fatalf("the palette chosen: %+v", s.Palette)
	}

	// "build" shows Build it again.
	if again := buttonOf(t, r.say(rosie, "build"), "b:"); again != build {
		t.Fatalf("again %q", again)
	}

	// Build it starts the build as the web's button does.
	sent = r.tap(rosie, build, "Build it")
	mustSay(t, sent, "Building has started 🚀")
	pr, _ := r.st.Project(ctx, projectID)
	if pr.Status != store.ProjectBuilding {
		t.Fatalf("the project %s", pr.Status)
	}
	if active, err := r.st.ActiveBuild(ctx, projectID); err != nil || active.SpecID != spec.ID {
		t.Fatalf("the build %+v %v", active, err)
	}
	// Twice is refused as the web refuses it.
	mustSay(t, r.tap(rosie, build, "Build it"), "A build of this project is running")

	// Where it is.
	mustSay(t, r.say(rosie, "status"), "*New app*", "RAK is building", "credits left this month")
	// Its apps, to switch between; Free holds one.
	apps := r.say(rosie, "my apps")
	if id := buttonOf(t, apps, "p:"); id != "p:"+projectID {
		t.Fatalf("the list %q", id)
	}
	mustSay(t, r.say(rosie, "new app"), "Your Free plan has room for 1 app", publicURL+"/pricing")
}

func TestASignInLinkOpensTheWebOnce(t *testing.T) {
	r := newRig(t)
	r.say(rosie, "hi")
	sent := r.say(rosie, "web")
	link := buttonOf(t, sent, publicURL+SignInPage+"?token=")
	token, _ := url.ParseQuery(strings.SplitN(link, "?", 2)[1])
	post := func() (int, map[string]any, []*http.Cookie) {
		req, _ := http.NewRequest(http.MethodPost, r.srv.URL+"/api/whatsapp/signin", strings.NewReader(`{"token":"`+token.Get("token")+`"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(auth.CSRFHeader, "1")
		resp, err := r.srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		raw, _ := io.ReadAll(resp.Body)
		_ = json.Unmarshal(raw, &out)
		return resp.StatusCode, out, resp.Cookies()
	}
	status, out, cookies := post()
	if status != 200 || out["next"] != "/projects" {
		t.Fatalf("%d %v", status, out)
	}
	var session string
	for _, c := range cookies {
		if c.Name == auth.SessionCookie {
			session = c.Value
		}
	}
	if session == "" {
		t.Fatal("no session")
	}
	// The session is the WhatsApp person's.
	if u, err := r.st.UserBySession(context.Background(), session); err != nil || !u.IsWhatsAppOnly() {
		t.Fatalf("%+v %v", u, err)
	}
	if status, out, _ := post(); status != http.StatusGone || out["code"] != "link_expired" {
		t.Fatalf("used twice: %d %v", status, out)
	}
	// Without X-RAK, another site's page cannot use one.
	req, _ := http.NewRequest(http.MethodPost, r.srv.URL+"/api/whatsapp/signin", strings.NewReader(`{"token":"x"}`))
	resp, _ := r.srv.Client().Do(req)
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("no X-RAK: %d", resp.StatusCode)
	}
}

// browser is a signed-in web account.
func (r *rig) browser(u store.User) func(method, path string, out any) int {
	secret, err := r.st.CreateSession(context.Background(), u.ID, time.Hour)
	if err != nil {
		r.t.Fatal(err)
	}
	return func(method, path string, out any) int {
		req, _ := http.NewRequest(method, r.srv.URL+path, nil)
		req.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: secret})
		req.Header.Set(auth.CSRFHeader, "1")
		resp, err := r.srv.Client().Do(req)
		if err != nil {
			r.t.Fatal(err)
		}
		defer resp.Body.Close()
		if out != nil {
			raw, _ := io.ReadAll(resp.Body)
			_ = json.Unmarshal(raw, out)
		}
		return resp.StatusCode
	}
}

func TestAWebAccountConnectsItsWhatsApp(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	web, err := r.st.UpsertGoogleUser(ctx, "rosie@example.com", "Rosie", "sub-rosie")
	if err != nil {
		t.Fatal(err)
	}
	do := r.browser(web)

	var status statusView
	if code := do(http.MethodGet, "/api/whatsapp", &status); code != 200 || !status.Available || status.Linked != nil || status.Number != "+"+testNumber {
		t.Fatalf("%d %+v", code, status)
	}
	var link struct {
		Code string `json:"code"`
		URL  string `json:"url"`
	}
	if code := do(http.MethodPost, "/api/whatsapp/link", &link); code != 201 || !strings.HasPrefix(link.URL, "https://wa.me/"+testNumber+"?text=") {
		t.Fatalf("%d %+v", code, link)
	}
	typed, _ := url.Parse(link.URL)
	if text := typed.Query().Get("text"); text != LinkText+link.Code {
		t.Fatalf("the words typed in: %q", text)
	}

	// Sent from WhatsApp, the code connects the number.
	mustSay(t, r.say(rosie, LinkText+link.Code), "connected to your RAK account")
	if code := do(http.MethodGet, "/api/whatsapp", &status); code != 200 || status.Linked == nil || status.Linked.Number != "+91 ••••• •3210" {
		t.Fatalf("%d %+v", code, status.Linked)
	}
	// The number is that account: no account of its own is made.
	_, u, made, _ := r.st.WhatsAppPerson(ctx, rosie, "")
	if made || u.ID != web.ID {
		t.Fatalf("%+v %v", u, made)
	}
	// A code used once is spent.
	mustSay(t, r.say(sam, LinkText+link.Code), "run out or was used")

	// Disconnected from the web.
	if code := do(http.MethodDelete, "/api/whatsapp/link", nil); code != 204 {
		t.Fatalf("unlink %d", code)
	}
	if _, err := r.st.WhatsAppOf(ctx, web.ID); err == nil {
		t.Fatal("still linked")
	}
	// An account made on WhatsApp keeps its number: its only way in.
	r.say(sam, "hi")
	_, samUser, _, _ := r.st.WhatsAppPerson(ctx, sam, "")
	if code := r.browser(samUser)(http.MethodDelete, "/api/whatsapp/link", nil); code != http.StatusConflict {
		t.Fatalf("a WhatsApp account's unlink %d", code)
	}
}

func TestEachMessageIsAnsweredOnceAndFloodsAreHeldBack(t *testing.T) {
	r := newRig(t, func(c *Config) { c.Limits = store.WhatsAppLimits{PerMinute: 3, PerHour: 50} })
	r.say(rosie, "hi")

	// Delivered twice, answered once.
	body := metaWebhook(testNumberID, textMessage("wamid.same", rosie, "a cake shop app"), "")
	r.webhook(body)
	r.webhook(body)
	r.drain()
	if r.pl.count() != 1 {
		t.Fatalf("the planner was sent %d", r.pl.count())
	}
	r.f.take()

	// Over the number's limits: dropped, and told once.
	for i := 0; i < 4; i++ {
		r.webhook(metaWebhook(testNumberID, textMessage(fmt.Sprintf("wamid.flood.%d", i), rosie, "more"), ""))
	}
	r.drain()
	deadline := time.Now().Add(5 * time.Second)
	var told string
	for time.Now().Before(deadline) {
		r.f.mu.Lock()
		for _, m := range r.f.sent {
			if strings.Contains(m.Body(), "a lot of messages") {
				told = m.Body()
			}
		}
		r.f.mu.Unlock()
		if told != "" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if told == "" {
		t.Fatal("a flood was not told to wait")
	}
	if r.pl.count() > 3 {
		t.Fatalf("the planner was sent %d", r.pl.count())
	}
}

func TestStopAndStartUpdates(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.say(rosie, "hi")
	mustSay(t, r.say(rosie, "stop"), "no more updates")
	_, u, _, _ := r.st.WhatsAppPerson(ctx, rosie, "")
	if n, _ := r.st.WhatsAppOf(ctx, u.ID); !n.OptedOut {
		t.Fatal("still on")
	}
	mustSay(t, r.say(rosie, "start"), "Updates are on")
	if n, _ := r.st.WhatsAppOf(ctx, u.ID); n.OptedOut {
		t.Fatal("still off")
	}
	mustSay(t, r.say(rosie, "help"), "*my apps*", "*stop*")
	sent := r.f.take()
	_ = sent
	// A photo is not read.
	r.n++
	r.webhook(metaWebhook(testNumberID, `{"from":"`+rosie+`","id":"wamid.photo","type":"image","image":{"id":"1"}}`, ""))
	r.drain()
	mustSay(t, r.f.take(), "not photos")
}

func TestAQuestionTappedAndAChangeMade(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.say(rosie, "hi")

	// One question of one answer is a list to tap.
	var projectID string
	var card store.Message
	r.pl.then(func(conv, _ string, emit func(planner.Event)) error {
		projectID = r.projectOf(conv).ID
		card = r.card(projectID, store.KindQuestions, "Asked 1 question", store.QuestionsCard{Questions: []store.Question{
			{ID: "kind", Text: "What should it do?", Other: true, Options: []store.Option{
				{Label: "One page that shows us, with a button to call or WhatsApp"}, {Label: "Let people book or order in it"}}},
		}})
		emit(planner.Event{Kind: "tool", Tool: "rak_ask_questions"})
		emit(planner.Event{Kind: "done"})
		return nil
	})
	sent := r.say(rosie, "a website for my salon")
	row := buttonOf(t, sent, "q:")
	if row != fmt.Sprintf("q:%s:%d:0:0", projectID, card.ID) || sent[len(sent)-1].Interactive.Type != "list" {
		t.Fatalf("%q %+v", row, sent[len(sent)-1].Interactive)
	}
	r.tap(rosie, fmt.Sprintf("q:%s:%d:0:1", projectID, card.ID), "Let people book…")
	if got := r.pl.last(); got != "**What should it do?** Let people book or order in it" {
		t.Fatalf("the planner was sent %q", got)
	}

	// A live app's change, made with its button.
	pr, _ := r.st.Project(ctx, projectID)
	pr.Status, pr.LiveURL = store.ProjectLive, "https://web-salon.prod.inframan.live"
	if err := r.st.UpdateProject(ctx, pr); err != nil {
		t.Fatal(err)
	}
	r.pl.then(func(_, _ string, emit func(planner.Event)) error {
		if _, err := r.st.ProposeChange(ctx, projectID, "Add a **price list** page."); err != nil {
			return err
		}
		emit(planner.Event{Kind: "tool", Tool: "rak_propose_change"})
		emit(planner.Event{Kind: "text", Delta: "Here's the change."})
		emit(planner.Event{Kind: "done"})
		return nil
	})
	sent = r.say(rosie, "add my prices")
	mustSay(t, sent, "Add a *price list* page.", "Make this change")
	change := buttonOf(t, sent, "c:")
	mustSay(t, r.tap(rosie, change, "Make this change"), "Your change has started")
	if pr, _ := r.st.Project(ctx, projectID); pr.Status != store.ProjectChanging {
		t.Fatalf("the project %s", pr.Status)
	}

	// A button of what is gone, and another's project, are refused.
	mustSay(t, r.tap(rosie, fmt.Sprintf("b:%s:%s:%d", projectID, "00000000-0000-4000-8000-000000000000", 1), "Build it"),
		"isn't here any more")
	r.say(sam, "hi")
	mustSay(t, r.tap(sam, "p:"+projectID, "Salon"), "isn't here any more")
	if n, _, _, _ := r.st.WhatsAppPerson(ctx, sam, ""); n.ProjectID == projectID {
		t.Fatal("another's project chosen")
	}
}

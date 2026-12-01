package web

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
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
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/previews"
	"github.com/og-inframan/rak/api/internal/reference"
	"github.com/og-inframan/rak/api/internal/store"
)

// testStore is the Postgres store on a database of the test's own, on the
// server RAK_TEST_DATABASE_URL names; without it the test is skipped.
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
	name := fmt.Sprintf("rak_webtest_%d", time.Now().UnixNano())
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

// plainStore is a store with nothing but store.Store's methods, so the web
// API takes the ways it has for a store without Postgres' own.
type plainStore struct{ store.Store }

// fakePlanner answers each message with what its answer function says, and
// keeps what it was sent. Its conversations are named prefix (CONV unless
// set) and a number.
type fakePlanner struct {
	prefix  string
	mu      sync.Mutex
	next    int
	sent    []sentMessage
	newErr  error
	answers []func(conv, text string, emit func(planner.Event)) error
}

type sentMessage struct{ conv, text string }

func (f *fakePlanner) NewConversation(context.Context) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.newErr != nil {
		return "", f.newErr
	}
	f.next++
	prefix := f.prefix
	if prefix == "" {
		prefix = "CONV"
	}
	return fmt.Sprintf("%s%d", prefix, f.next), nil
}

func (f *fakePlanner) Send(ctx context.Context, conv, text string, emit func(planner.Event)) error {
	f.mu.Lock()
	f.sent = append(f.sent, sentMessage{conv, text})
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

func (f *fakePlanner) then(answers ...func(conv, text string, emit func(planner.Event)) error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answers = append(f.answers, answers...)
}

func (f *fakePlanner) sentMessages() []sentMessage {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]sentMessage(nil), f.sent...)
}

func says(words ...string) func(string, string, func(planner.Event)) error {
	return func(_, _ string, emit func(planner.Event)) error {
		for _, w := range words {
			emit(planner.Event{Kind: "text", Delta: w})
		}
		emit(planner.Event{Kind: "done", CostMicros: 1200})
		return nil
	}
}

type rig struct {
	t       *testing.T
	store   store.Store
	pg      *store.Postgres
	planner *fakePlanner
	// lite is the light planner, where the rig has one (options.lite).
	lite *fakePlanner
	// designer is the planner of design turns, where the rig has one
	// (options.designer).
	designer *fakePlanner
	srv      *httptest.Server
	// plan is the plan each customer is put on as they sign in ("" leaves
	// them on Free).
	plan plans.ID
	// previews is the Pro previews' runner, and previewPlanner the Pro
	// planner it asks, where the rig has one (options.previews).
	previews       *previews.Runner
	previewPlanner *fakePlanner
	// server is the web API itself, for a test that reaches inside it.
	server *Server
}

type options struct {
	plain           bool
	maxProjects     int
	messagesPerHour int
	now             func() time.Time
	// plan is every customer's plan: Free unless set.
	plan plans.ID
	// lite gives the rig a light planner (Config.LitePlanner).
	lite bool
	// fullDesigns sends a light plan's design turn to the designer, or the
	// full planner where the rig has none (Config.FullDesignsForLite).
	fullDesigns bool
	// designer gives the rig a designer (Config.Designer).
	designer bool
	// freeDayCapPaise and freeMonthCapPaise are RAK's caps on Free work.
	freeDayCapPaise   int64
	freeMonthCapPaise int64
	// notify is what the web API offers of notifications.
	notify NotifyConfig
	// previews gives the rig a Pro previews' runner of this cap
	// (Config.ProPreviews); nil gives it none.
	previews *int
	// references reads the repositories customers attach, projectFiles a
	// project's own, and ownOrg is RAK's organization
	// (references_test.go).
	references   ReferenceReader
	projectFiles reference.FileReader
	ownOrg       string
	// logger is the web API's logger, where a test reads what it logs.
	logger *slog.Logger
	// android is how the web API makes Android apps (android_routes_test.go).
	android AndroidConfig
	// payments is how the web API connects an app's Razorpay account
	// (payments_test.go).
	payments AppPaymentsConfig
	// admins are the admin console's emails (Config.AdminEmails).
	admins []string
}

// capOf is a cap of Pro previews, for options.previews.
func capOf(n int) *int { return &n }

func newRig(t *testing.T, o options) *rig {
	t.Helper()
	pg := testStore(t)
	var st store.Store = newBilledStore(pg)
	if o.plain {
		st = plainStore{st}
	}
	pl := &fakePlanner{}
	cfg := Config{MaxApps: o.maxProjects, MessagesPerHour: o.messagesPerHour, Heartbeat: 20 * time.Millisecond,
		CardPoll: 10 * time.Millisecond, Now: o.now, FreeDayCapPaise: o.freeDayCapPaise, FreeMonthCapPaise: o.freeMonthCapPaise,
		Notify: o.notify, FullDesignsForLite: o.fullDesigns, References: o.references, ProjectFiles: o.projectFiles,
		OwnGitHubOrg: o.ownOrg, Logger: o.logger, Android: o.android, AdminEmails: o.admins, AppPayments: o.payments}
	var lite *fakePlanner
	if o.lite {
		lite = &fakePlanner{prefix: "LITE"}
		cfg.LitePlanner = lite
	}
	var designer *fakePlanner
	if o.designer {
		designer = &fakePlanner{prefix: "DESIGN"}
		cfg.Designer = designer
	}
	var pro *previews.Runner
	var proPlanner *fakePlanner
	if o.previews != nil {
		proPlanner = &fakePlanner{prefix: "PREVIEW"}
		pro = previews.New(previews.Config{Projects: *o.previews, Now: o.now}, st, proPlanner)
		cfg.ProPreviews = pro
		t.Cleanup(pro.Wait) // before the store's: its conversations write to it
	}
	au := auth.New(auth.Config{PublicURL: "https://rak.example", DevLogin: true}, st)
	h := New(cfg, st, pl, au)
	srv := httptest.NewTLSServer(h)
	t.Cleanup(srv.Close)
	return &rig{t: t, store: st, pg: pg, planner: pl, lite: lite, designer: designer, srv: srv, plan: o.plan,
		previews: pro, previewPlanner: proPlanner, server: h}
}

// customer is a signed-in browser.
type customer struct {
	rig    *rig
	client *http.Client
	user   store.User
}

func (r *rig) customer(email string) *customer {
	r.t.Helper()
	jar, _ := cookiejar.New(nil)
	cl := *r.srv.Client() // a browser of its own: srv.Client() is one client
	cl.Jar = jar
	c := &customer{rig: r, client: &cl}
	var out struct{ User store.User }
	if status := c.do("POST", "/api/auth/dev-login", map[string]string{"email": email, "name": "Someone"}, &out); status != 200 {
		r.t.Fatalf("dev login %d", status)
	}
	c.user = out.User
	if r.plan != "" && r.plan != plans.Free {
		c.onPlan(r.plan)
	}
	return c
}

// onPlan puts the customer on plan for a year.
func (c *customer) onPlan(plan plans.ID) {
	c.rig.t.Helper()
	now := time.Now()
	until := now.AddDate(1, 0, 0)
	var at *time.Time
	if plan != plans.Free {
		at = &until
	}
	if _, _, err := c.rig.store.SetPlan(context.Background(), c.user.ID, plan, at, now); err != nil {
		c.rig.t.Fatal(err)
	}
}

func (c *customer) request(method, path string, body any, csrf bool) *http.Response {
	c.rig.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = strings.NewReader(string(b))
	}
	req, _ := http.NewRequest(method, c.rig.srv.URL+path, rd)
	req.Header.Set("Content-Type", "application/json")
	if csrf {
		req.Header.Set(auth.CSRFHeader, "1")
	}
	resp, err := c.client.Do(req)
	if err != nil {
		c.rig.t.Fatal(err)
	}
	return resp
}

// do makes a request with X-RAK, decodes its JSON answer into out, and
// returns its status.
func (c *customer) do(method, path string, body, out any) int {
	c.rig.t.Helper()
	resp := c.request(method, path, body, true)
	defer resp.Body.Close()
	if out != nil {
		raw, _ := io.ReadAll(resp.Body)
		if err := json.Unmarshal(raw, out); err != nil {
			c.rig.t.Fatalf("%s %s answered %d: %s", method, path, resp.StatusCode, raw)
		}
	}
	return resp.StatusCode
}

type apiError struct {
	Error string `json:"error"`
	Code  string `json:"code"`
}

func (c *customer) refused(method, path string, body any) (int, string) {
	var e apiError
	status := c.do(method, path, body, &e)
	return status, e.Code
}

func (c *customer) project(name string) store.Project {
	c.rig.t.Helper()
	var out struct{ Project store.Project }
	if status := c.do("POST", "/api/projects", map[string]string{"name": name}, &out); status != 201 {
		c.rig.t.Fatalf("a project %d", status)
	}
	return out.Project
}

type event struct {
	name string
	data map[string]any
}

// chat sends a message and reads the answer's events to its end.
func (c *customer) chat(projectID, text string) []event {
	c.rig.t.Helper()
	resp := c.request("POST", "/api/projects/"+projectID+"/messages", map[string]string{"text": text}, true)
	defer resp.Body.Close()
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		raw, _ := io.ReadAll(resp.Body)
		c.rig.t.Fatalf("chat %d: %s", resp.StatusCode, raw)
	}
	return readEvents(c.rig.t, resp.Body)
}

func readEvents(t *testing.T, r io.Reader) []event {
	t.Helper()
	var out []event
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	var name string
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "event: "):
			name = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			var d map[string]any
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &d); err != nil {
				t.Fatalf("event %s's data %q", name, line)
			}
			out = append(out, event{name, d})
		}
	}
	return out
}

// names is the events' names, but credits: the tests of what the planner
// says read the answer's own events, and credits_test.go its charge.
func names(events []event) string {
	var n []string
	for _, e := range events {
		if e.name != "credits" {
			n = append(n, e.name)
		}
	}
	return strings.Join(n, ",")
}

func TestHealth(t *testing.T) {
	r := newRig(t, options{})
	for _, path := range []string{"/healthz", "/api/health"} {
		resp, err := r.srv.Client().Get(r.srv.URL + path)
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("%s: %v %v", path, resp, err)
		}
		resp.Body.Close()
	}
	resp, _ := r.srv.Client().Get(r.srv.URL + "/api/nowhere")
	var e apiError
	_ = json.NewDecoder(resp.Body).Decode(&e)
	resp.Body.Close()
	if resp.StatusCode != 404 || e.Code != "not_found" {
		t.Fatalf("an unknown route: %d %+v", resp.StatusCode, e)
	}
}

func TestProjectsAreTheirCustomersAlone(t *testing.T) {
	r := newRig(t, options{maxProjects: 2, plan: plans.Pro})
	rosa, eve := r.customer("rosa@example.com"), r.customer("eve@example.com")
	pr := rosa.project("  Rosa's   Bakery ")
	if pr.Name != "Rosa's Bakery" || pr.Status != store.ProjectChatting || !strings.HasPrefix(pr.Slug, "rosa-s-bakery-") {
		t.Fatalf("made %+v", pr)
	}
	var list struct{ Projects []store.Project }
	if rosa.do("GET", "/api/projects", nil, &list); len(list.Projects) != 1 || list.Projects[0].ID != pr.ID {
		t.Fatalf("list %+v", list)
	}
	if eve.do("GET", "/api/projects", nil, &list); len(list.Projects) != 0 {
		t.Fatal("another customer's projects listed")
	}
	var got map[string]any
	if status := rosa.do("GET", "/api/projects/"+pr.ID, nil, &got); status != 200 || got["project"] == nil {
		t.Fatalf("get %d %v", status, got)
	}
	if _, ok := got["spec"]; ok {
		t.Fatal("a spec before one was proposed")
	}
	if builds, _ := got["builds"].([]any); builds == nil {
		t.Fatal("builds is not a list")
	}

	// Every route of a project answers 404 to another customer, as for no
	// project.
	spec, _ := r.store.ProposeSpec(context.Background(), pr.ID, store.SpecWebApp, "t", "s", "m", nil)
	b, _ := r.store.CreateBuild(context.Background(), store.Build{ProjectID: pr.ID, Kind: store.BuildInitial})
	for _, route := range []struct {
		method, path string
		body         any
	}{
		{"GET", "/api/projects/" + pr.ID, nil},
		{"GET", "/api/projects/" + pr.ID + "/messages", nil},
		{"POST", "/api/projects/" + pr.ID + "/messages", map[string]string{"text": "hi"}},
		{"POST", "/api/projects/" + pr.ID + "/build", map[string]string{"spec_id": spec.ID}},
		{"POST", "/api/projects/" + pr.ID + "/changes/" + spec.ID + "/accept", nil},
		{"GET", "/api/projects/" + pr.ID + "/builds/" + b.ID + "/events", nil},
		{"GET", "/api/projects/not-an-id", nil},
	} {
		if status, code := eve.refused(route.method, route.path, route.body); status != 404 || code != "not_found" {
			t.Errorf("%s %s by another: %d %s", route.method, route.path, status, code)
		}
	}
	if len(r.planner.sentMessages()) != 0 {
		t.Fatal("another customer's message reached the planner")
	}

	// Signed out, and without X-RAK.
	anon := &customer{rig: r, client: r.srv.Client()}
	if status, code := anon.refused("GET", "/api/projects", nil); status != 401 || code != "unauthenticated" {
		t.Fatalf("signed out: %d %s", status, code)
	}
	resp := rosa.request("POST", "/api/projects", map[string]string{"name": "x"}, false)
	var e apiError
	_ = json.NewDecoder(resp.Body).Decode(&e)
	resp.Body.Close()
	if resp.StatusCode != 403 || e.Code != "csrf" {
		t.Fatalf("a mutation without X-RAK: %d %+v", resp.StatusCode, e)
	}

	// Names, and the limit.
	if status, code := rosa.refused("POST", "/api/projects", map[string]string{"name": "   "}); status != 400 || code != "invalid_name" {
		t.Fatalf("no name: %d %s", status, code)
	}
	if status, code := rosa.refused("POST", "/api/projects", map[string]string{"name": strings.Repeat("x", 81)}); status != 400 || code != "invalid_name" {
		t.Fatalf("a long name: %d %s", status, code)
	}
	rosa.project("second")
	if status, code := rosa.refused("POST", "/api/projects", map[string]string{"name": "third"}); status != 409 || code != "app_limit" {
		t.Fatalf("past the limit: %d %s", status, code)
	}
}

func TestTheLimitOfAStoreWithoutItsOwnCount(t *testing.T) {
	r := newRig(t, options{plain: true, maxProjects: 1})
	c := r.customer("p@example.com")
	c.project("one")
	if status, code := c.refused("POST", "/api/projects", map[string]string{"name": "two"}); status != 409 || code != "app_limit" {
		t.Fatalf("past the limit: %d %s", status, code)
	}
}

func TestAChatIsRelayedAndKept(t *testing.T) {
	r := newRig(t, options{})
	c := r.customer("chat@example.com")
	pr := c.project("bakery")
	ctx := context.Background()
	r.planner.then(func(conv, text string, emit func(planner.Event)) error {
		emit(planner.Event{Kind: "text", Delta: "Let me write "})
		emit(planner.Event{Kind: "tool", Tool: "rak_propose_spec", Summary: "Called rak_propose_spec"})
		// The MCP server keeps the planner's proposal while it answers.
		if _, err := r.store.ProposeSpec(ctx, pr.ID, store.SpecWebApp, "Bakery orders", "Take orders", "# Bakery", nil); err != nil {
			t.Error(err)
		}
		time.Sleep(50 * time.Millisecond) // a keep-alive or two
		emit(planner.Event{Kind: "text", Delta: "that up."})
		emit(planner.Event{Kind: "done", CostMicros: 31_000})
		return nil
	})
	events := c.chat(pr.ID, "  I sell bread  ")
	if got := strings.ReplaceAll(names(events), "text,", ""); got != "message,tool,spec,done" {
		t.Fatalf("events %s", names(events))
	}
	userMsg := events[0].data["message"].(map[string]any)
	if userMsg["text"] != "I sell bread" || userMsg["role"] != "user" {
		t.Fatalf("the customer's message %v", userMsg)
	}
	var spec map[string]any
	var answer map[string]any
	var text strings.Builder
	for _, e := range events {
		switch e.name {
		case "text":
			text.WriteString(e.data["delta"].(string))
		case "tool":
			if e.data["tool"] != "rak_propose_spec" || e.data["summary"] != "Called rak_propose_spec" {
				t.Fatalf("tool %v", e.data)
			}
		case "spec":
			spec = e.data["spec"].(map[string]any)
		case "done":
			answer = e.data["message"].(map[string]any)
		}
	}
	if text.String() != "Let me write that up." || answer["text"] != "Let me write that up." || answer["role"] != "assistant" {
		t.Fatalf("answer %q, kept %v", text.String(), answer)
	}
	if spec["title"] != "Bakery orders" || spec["status"] != "proposed" {
		t.Fatalf("spec %v", spec)
	}
	sent := r.planner.sentMessages()
	if len(sent) != 1 || sent[0].text != "I sell bread" || sent[0].conv != "CONV1" {
		t.Fatalf("sent %+v", sent)
	}
	var msgs struct{ Messages []store.Message }
	c.do("GET", "/api/projects/"+pr.ID+"/messages", nil, &msgs)
	var roles []string
	for _, m := range msgs.Messages {
		roles = append(roles, string(m.Role))
	}
	if strings.Join(roles, ",") != "user,tool,assistant" {
		t.Fatalf("kept %v", roles)
	}

	// The next message goes to the same conversation, and proposes nothing.
	events = c.chat(pr.ID, "Also cakes")
	if names(events) != "message,text,done" {
		t.Fatalf("events %s", names(events))
	}
	if sent := r.planner.sentMessages(); sent[1].conv != "CONV1" {
		t.Fatalf("a second conversation: %+v", sent)
	}
	conv, _ := r.store.CurrentConversation(ctx, pr.ID)
	if conv.ID != "CONV1" {
		t.Fatalf("current %s", conv.ID)
	}
}

func TestALostConversationIsStartedAgainWithWhatWasSaid(t *testing.T) {
	for name, lost := range map[string]error{
		"gone": fmt.Errorf("%w: This conversation is no longer here.", planner.ErrConversationNotFound),
		"full": &planner.APIError{Status: 409, Code: planner.CodeConversationFull, Message: "This conversation has had its 30 messages."},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t, options{})
			c := r.customer("lost@example.com")
			pr := c.project("p")
			r.planner.then(says("We will sell bread."))
			c.chat(pr.ID, "I sell bread")
			r.planner.then(func(string, string, func(planner.Event)) error { return lost }, says("And cakes, noted."))
			events := c.chat(pr.ID, "And cakes")
			if names(events) != "message,text,done" {
				t.Fatalf("events %s", names(events))
			}
			sent := r.planner.sentMessages()
			if len(sent) != 3 || sent[1].conv != "CONV1" || sent[2].conv != "CONV2" {
				t.Fatalf("sent %+v", sent)
			}
			want := SeedHeader + "\n\nCustomer: I sell bread\n\nPlanner: We will sell bread.\n\nAnd cakes"
			if sent[2].text != want {
				t.Fatalf("seeded\n%q\nwant\n%q", sent[2].text, want)
			}
			ctx := context.Background()
			if cur, _ := r.store.CurrentConversation(ctx, pr.ID); cur.ID != "CONV2" {
				t.Fatalf("current %s", cur.ID)
			}
			if owner, _ := r.store.ProjectOfConversation(ctx, "CONV1"); owner.ID != pr.ID {
				t.Fatal("the old conversation is not kept")
			}
		})
	}
}

// After the planner has been quiet for a while, the next message starts a
// fresh conversation told what was said, rather than have the old one cached
// again whole; within the pause it goes on in the same conversation.
func TestAPauseStartsAFreshConversationWithWhatWasSaid(t *testing.T) {
	var mu sync.Mutex
	later := time.Duration(0)
	now := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return time.Now().Add(later)
	}
	r := newRig(t, options{now: now})
	c := r.customer("pause@example.com")
	pr := c.project("p")
	r.planner.then(says("We will sell bread."))
	c.chat(pr.ID, "I sell bread")
	r.planner.then(says("Noted."))
	c.chat(pr.ID, "Fresh loaves daily")

	mu.Lock()
	later = 11 * time.Minute
	mu.Unlock()
	r.planner.then(says("And cakes, noted."))
	events := c.chat(pr.ID, "And cakes")
	if names(events) != "message,text,done" {
		t.Fatalf("events %s", names(events))
	}
	sent := r.planner.sentMessages()
	if len(sent) != 3 || sent[0].conv != "CONV1" || sent[1].conv != "CONV1" || sent[2].conv != "CONV2" {
		t.Fatalf("sent %+v", sent)
	}
	want := SeedHeader + "\n\nCustomer: I sell bread\n\nPlanner: We will sell bread.\n\nCustomer: Fresh loaves daily\n\nPlanner: Noted.\n\nAnd cakes"
	if sent[2].text != want {
		t.Fatalf("seeded\n%q\nwant\n%q", sent[2].text, want)
	}
	if cur, _ := r.store.CurrentConversation(context.Background(), pr.ID); cur.ID != "CONV2" {
		t.Fatalf("current %s", cur.ID)
	}
}

func TestASeedThePlannerFindsTooLongIsLeftOut(t *testing.T) {
	r := newRig(t, options{})
	c := r.customer("long@example.com")
	pr := c.project("p")
	c.chat(pr.ID, "first")
	tooLong := &planner.APIError{Status: 413, Code: "message_too_long", Message: "A message can be 4000 characters at most."}
	r.planner.then(
		func(string, string, func(planner.Event)) error { return planner.ErrConversationNotFound },
		func(string, string, func(planner.Event)) error { return tooLong },
		says("ok"))
	events := c.chat(pr.ID, "second")
	if names(events) != "message,text,done" {
		t.Fatalf("events %s", names(events))
	}
	sent := r.planner.sentMessages()
	if len(sent) != 4 || !strings.HasPrefix(sent[2].text, SeedHeader) || sent[3].text != "second" || sent[3].conv != "CONV2" {
		t.Fatalf("sent %+v", sent)
	}
}

func TestWhenThePlannerDoesNotAnswer(t *testing.T) {
	r := newRig(t, options{})
	c := r.customer("err@example.com")
	pr := c.project("p")

	r.planner.then(func(_, _ string, emit func(planner.Event)) error {
		emit(planner.Event{Kind: "text", Delta: "Half an"})
		emit(planner.Event{Kind: "error", Code: "budget_reached", Message: "This conversation's budget of $3.00 is spent."})
		return nil
	})
	events := c.chat(pr.ID, "hello")
	last := events[len(events)-1]
	if last.name != "error" || last.data["code"] != "budget_reached" || last.data["message"] != "This conversation's budget of $3.00 is spent." {
		t.Fatalf("events %s, last %v", names(events), last.data)
	}
	r.planner.then(func(string, string, func(planner.Event)) error {
		return &planner.APIError{Status: 409, Code: planner.CodeConversationBusy, Message: "The last message of this conversation is still being answered."}
	})
	events = c.chat(pr.ID, "again")
	if last := events[len(events)-1]; last.name != "error" || last.data["code"] != planner.CodeConversationBusy {
		t.Fatalf("busy: %v", last)
	}
	r.planner.then(func(string, string, func(planner.Event)) error { return errors.New("dial tcp: connection refused") })
	events = c.chat(pr.ID, "and again")
	if last := events[len(events)-1]; last.name != "error" || last.data["code"] != "planner_unavailable" ||
		strings.Contains(last.data["message"].(string), "dial") {
		t.Fatalf("unreachable: %v", last)
	}
	// What the customer was told is in the transcript; no half answer is.
	var msgs struct{ Messages []store.Message }
	c.do("GET", "/api/projects/"+pr.ID+"/messages", nil, &msgs)
	var roles []string
	for _, m := range msgs.Messages {
		roles = append(roles, string(m.Role))
	}
	if strings.Join(roles, ",") != "user,system,user,system,user,system" {
		t.Fatalf("kept %v", roles)
	}

	// A planner that cannot start a conversation.
	r2 := newRig(t, options{})
	c2 := r2.customer("err2@example.com")
	pr2 := c2.project("p")
	r2.planner.newErr = errors.New("connection refused")
	if events := c2.chat(pr2.ID, "hello"); names(events) != "message,error" || events[1].data["code"] != "planner_unavailable" {
		t.Fatalf("events %s", names(events))
	}
}

func TestAMessageMustBeOneTheWebAPITakes(t *testing.T) {
	r := newRig(t, options{messagesPerHour: 2, plan: plans.Pro})
	c := r.customer("limit@example.com")
	pr := c.project("p")
	if status, code := c.refused("POST", "/api/projects/"+pr.ID+"/messages", map[string]string{"text": "  "}); status != 400 || code != "empty_message" {
		t.Fatalf("empty: %d %s", status, code)
	}
	resp0 := c.request("POST", "/api/projects/"+pr.ID+"/messages", map[string]string{"text": strings.Repeat("é", MaxMessage+1)}, true)
	var long apiError
	_ = json.NewDecoder(resp0.Body).Decode(&long)
	resp0.Body.Close()
	if resp0.StatusCode != 400 || long.Code != "message_too_long" || !strings.Contains(long.Error, "20,000 characters at most") {
		t.Fatalf("long: %d %+v", resp0.StatusCode, long)
	}
	c.chat(pr.ID, strings.Repeat("é", MaxMessage)) // characters, not bytes
	c.chat(c.project("other").ID, "two")           // the limit is the customer's, across projects
	resp := c.request("POST", "/api/projects/"+pr.ID+"/messages", map[string]string{"text": "three"}, true)
	var e apiError
	_ = json.NewDecoder(resp.Body).Decode(&e)
	resp.Body.Close()
	if resp.StatusCode != 429 || e.Code != "rate_limited" || resp.Header.Get("Retry-After") == "" {
		t.Fatalf("past the limit: %d %+v %q", resp.StatusCode, e, resp.Header.Get("Retry-After"))
	}
	// Another customer is not held by this one's messages.
	other := r.customer("other@example.com")
	other.chat(other.project("p").ID, "one")
}

func TestTheLimitOfAStoreWithoutItsOwnMessageCount(t *testing.T) {
	r := newRig(t, options{plain: true, messagesPerHour: 1})
	c := r.customer("plainlimit@example.com")
	pr := c.project("p")
	c.chat(pr.ID, "one")
	if status, code := c.refused("POST", "/api/projects/"+pr.ID+"/messages", map[string]string{"text": "two"}); status != 429 || code != "rate_limited" {
		t.Fatalf("past the limit: %d %s", status, code)
	}
}

func TestACustomerWhoLeavesStillGetsTheAnswerKept(t *testing.T) {
	r := newRig(t, options{})
	c := r.customer("leave@example.com")
	pr := c.project("p")
	release := make(chan struct{})
	finished := make(chan struct{})
	r.planner.then(func(_, _ string, emit func(planner.Event)) error {
		defer close(finished)
		emit(planner.Event{Kind: "text", Delta: "Thinking"})
		<-release
		emit(planner.Event{Kind: "text", Delta: " done."})
		emit(planner.Event{Kind: "done"})
		return nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, "POST", r.srv.URL+"/api/projects/"+pr.ID+"/messages", strings.NewReader(`{"text":"hi"}`))
	req.Header.Set(auth.CSRFHeader, "1")
	resp, err := c.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 64)
	_, _ = resp.Body.Read(buf)
	cancel() // the customer closes the tab
	resp.Body.Close()
	close(release)
	<-finished
	deadline := time.Now().Add(5 * time.Second)
	for {
		msgs, _ := r.store.Messages(context.Background(), pr.ID, 0)
		if len(msgs) == 2 && msgs[1].Role == store.RoleAssistant && msgs[1].Text == "Thinking done." {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the answer was not kept: %+v", msgs)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func buildIt(c *customer, projectID, specID string, designID int64) (int, map[string]any) {
	var out map[string]any
	body := map[string]any{"spec_id": specID}
	if designID != 0 {
		body["design_id"] = designID
	}
	status := c.do("POST", "/api/projects/"+projectID+"/build", body, &out)
	return status, out
}

func TestBuildIt(t *testing.T) {
	for _, plain := range []bool{false, true} {
		t.Run(fmt.Sprintf("plain=%v", plain), func(t *testing.T) {
			r := newRig(t, options{plain: plain, plan: plans.Pro})
			ctx := context.Background()
			c := r.customer("build@example.com")
			pr := c.project("p")
			old, _ := r.store.ProposeSpec(ctx, pr.ID, store.SpecWebApp, "Old", "s", "m", nil)
			spec, _ := r.store.ProposeSpec(ctx, pr.ID, store.SpecWebApp, "Bakery", "s", "m", twoSteps)

			// The old body, a spec and no design, builds nothing.
			if status, out := buildIt(c, pr.ID, spec.ID, 0); status != 409 || out["code"] != "no_design" {
				t.Fatalf("no design: %d %v", status, out)
			}
			chosen(t, r, pr.ID, spec.ID, sunrise)
			design := designCard(t, r, pr.ID, "Search first", sunrise)
			if status, out := buildIt(c, pr.ID, old.ID, design.ID); status != 409 || out["code"] != "spec_not_current" {
				t.Fatalf("a superseded spec: %d %v", status, out)
			}
			status, out := buildIt(c, pr.ID, spec.ID, design.ID)
			if status != 202 {
				t.Fatalf("Build it: %d %v", status, out)
			}
			b := out["build"].(map[string]any)
			if b["kind"] != "initial" || b["status"] != "queued" || b["stage"] != "repo" || b["attempt"] != 1.0 ||
				b["spec_id"] != spec.ID || b["step"] != 1.0 {
				t.Fatalf("build %v", b)
			}
			if got, _ := r.store.Spec(ctx, spec.ID); got.Status != store.SpecAccepted || got.Design == nil ||
				got.Design.MessageID != design.ID || got.Design.HTML != pageOf("Search first") || got.Design.Palette != sunrise {
				t.Fatalf("spec %+v", got)
			}
			if got, _ := r.store.Project(ctx, pr.ID); got.Status != store.ProjectBuilding {
				t.Fatalf("project %s", got.Status)
			}
			if status, out := buildIt(c, pr.ID, spec.ID, design.ID); status != 409 || out["code"] != "build_running" {
				t.Fatalf("Build it again: %d %v", status, out)
			}
			newer, _ := r.store.ProposeSpec(ctx, pr.ID, store.SpecWebApp, "Newer", "s", "m", nil)
			if status, out := buildIt(c, pr.ID, newer.ID, design.ID); status != 409 || out["code"] != "build_running" {
				t.Fatalf("Build it while one runs: %d %v", status, out)
			}
			if got, _ := r.store.Spec(ctx, newer.ID); got.Status != store.SpecProposed {
				t.Fatalf("a refused Build it accepted the spec: %s", got.Status)
			}
			var detail map[string]any
			c.do("GET", "/api/projects/"+pr.ID, nil, &detail)
			if detail["build"].(map[string]any)["id"] != b["id"] || len(detail["builds"].([]any)) != 1 ||
				detail["spec"].(map[string]any)["id"] != newer.ID {
				t.Fatalf("detail %v", detail)
			}
			// Finished, the build is no longer the project's build, and is the
			// newest of its builds.
			bs, _ := r.store.BuildsOf(ctx, pr.ID)
			finished := bs[0]
			finished.Status = store.BuildFailed
			_ = r.store.UpdateBuild(ctx, finished)
			detail = nil
			c.do("GET", "/api/projects/"+pr.ID, nil, &detail)
			if _, ok := detail["build"]; ok || detail["builds"].([]any)[0].(map[string]any)["id"] != b["id"] {
				t.Fatalf("a finished build: %v", detail)
			}
			msgs, _ := r.store.Messages(ctx, pr.ID, 0)
			if last := msgs[len(msgs)-1]; last.Role != store.RoleSystem || last.Text != "Build started: Bakery, with the design Search first." {
				t.Fatalf("the transcript %+v", msgs)
			}

			// Another project's spec, and none.
			otherSpec, _ := r.store.ProposeSpec(ctx, c.project("other").ID, store.SpecWebApp, "x", "s", "m", nil)
			if status, out := buildIt(c, pr.ID, otherSpec.ID, design.ID); status != 404 || out["code"] != "spec_not_found" {
				t.Fatalf("another project's spec: %d %v", status, out)
			}
			if status, out := buildIt(c, pr.ID, "nope", design.ID); status != 404 {
				t.Fatalf("no spec: %d %v", status, out)
			}
			// A live project builds no spec.
			live, _ := r.store.Project(ctx, otherSpec.ProjectID)
			live.Status = store.ProjectLive
			_ = r.store.UpdateProject(ctx, live)
			if status, out := buildIt(c, live.ID, otherSpec.ID, design.ID); status != 409 || out["code"] != "project_live" {
				t.Fatalf("a live project: %d %v", status, out)
			}
		})
	}
}

func TestAcceptingAChange(t *testing.T) {
	for _, plain := range []bool{false, true} {
		t.Run(fmt.Sprintf("plain=%v", plain), func(t *testing.T) {
			r := newRig(t, options{plain: plain})
			ctx := context.Background()
			c := r.customer("change@example.com")
			pr := c.project("p")
			ch, _ := r.store.ProposeChange(ctx, pr.ID, "a red button")
			accept := func(id string) (int, map[string]any) {
				var out map[string]any
				status := c.do("POST", "/api/projects/"+pr.ID+"/changes/"+id+"/accept", nil, &out)
				return status, out
			}
			if status, out := accept(ch.ID); status != 409 || out["code"] != "project_not_live" {
				t.Fatalf("a change before the app is live: %d %v", status, out)
			}
			p, _ := r.store.Project(ctx, pr.ID)
			p.Status, p.LiveURL = store.ProjectLive, "https://web-p.example"
			_ = r.store.UpdateProject(ctx, p)
			stale := ch
			ch, _ = r.store.ProposeChange(ctx, pr.ID, "a blue button")
			if status, out := accept(stale.ID); status != 409 || out["code"] != "change_not_current" {
				t.Fatalf("a superseded change: %d %v", status, out)
			}
			status, out := accept(ch.ID)
			if status != 202 || out["build"].(map[string]any)["kind"] != "change" || out["build"].(map[string]any)["change_id"] != ch.ID ||
				out["change"].(map[string]any)["status"] != "accepted" || out["waits_for"] != nil {
				t.Fatalf("accept: %d %v", status, out)
			}
			if got, _ := r.store.Project(ctx, pr.ID); got.Status != store.ProjectChanging || got.LiveURL != "https://web-p.example" {
				t.Fatalf("project %+v", got)
			}
			if status, out := accept(ch.ID); status != 409 || out["code"] != "change_not_current" {
				t.Fatalf("accepted again: %d %v", status, out)
			}
			if status, out := accept("nope"); status != 404 || out["code"] != "change_not_found" {
				t.Fatalf("no change: %d %v", status, out)
			}

			// Accepted while a build runs, a change waits for it: no build is
			// made, and the change is the next to run.
			running, _ := r.store.ActiveBuild(ctx, pr.ID)
			next, _ := r.store.ProposeChange(ctx, pr.ID, "a bigger logo")
			status, out = accept(next.ID)
			if status != 202 || out["build"] != nil || out["waits_for"].(map[string]any)["id"] != running.ID ||
				out["change"].(map[string]any)["id"] != next.ID || out["change"].(map[string]any)["status"] != "accepted" {
				t.Fatalf("accepted while a build runs: %d %v", status, out)
			}
			if bs, _ := r.store.BuildsOf(ctx, pr.ID); len(bs) != 1 {
				t.Fatalf("%d builds", len(bs))
			}
			// The change build runs first; the one accepted after it waits
			// until it is done: one plan at a time.
			running.Status = store.BuildSucceeded
			_ = r.store.UpdateBuild(ctx, running)
			if _, err := r.store.NextAcceptedChange(ctx, pr.ID); !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("a change waiting while the one before is not done: %v", err)
			}
			_ = r.store.MarkChangeDone(ctx, ch.ID)
			if waiting, err := r.store.NextAcceptedChange(ctx, pr.ID); err != nil || waiting.ID != next.ID {
				t.Fatalf("the change waiting: %+v %v", waiting, err)
			}
			msgs, _ := r.store.Messages(ctx, pr.ID, 0)
			if last := msgs[len(msgs)-1]; last.Text != "Change accepted: it runs once the build under way is done." {
				t.Fatalf("the transcript %+v", msgs)
			}
		})
	}
}

func TestBuildEvents(t *testing.T) {
	r := newRig(t, options{plan: plans.Pro})
	ctx := context.Background()
	c := r.customer("events@example.com")
	pr := c.project("p")
	b, _ := r.store.CreateBuild(ctx, store.Build{ProjectID: pr.ID, Kind: store.BuildInitial})
	for _, m := range []string{"Repository made", "Application made", "Builder ready"} {
		_ = r.store.AddBuildEvent(ctx, b.ID, store.StageRepo, m)
	}
	var out struct {
		Build  store.Build
		Events []store.BuildEvent
	}
	if status := c.do("GET", "/api/projects/"+pr.ID+"/builds/"+b.ID+"/events", nil, &out); status != 200 || len(out.Events) != 3 || out.Build.ID != b.ID {
		t.Fatalf("%d %+v", status, out)
	}
	first := out.Events[0].ID
	c.do("GET", fmt.Sprintf("/api/projects/%s/builds/%s/events?after=%d", pr.ID, b.ID, first), nil, &out)
	if len(out.Events) != 2 || out.Events[0].Message != "Application made" {
		t.Fatalf("after the first: %+v", out.Events)
	}
	if status, code := c.refused("GET", "/api/projects/"+pr.ID+"/builds/"+b.ID+"/events?after=x", nil); status != 400 || code != "invalid_after" {
		t.Fatalf("after x: %d %s", status, code)
	}
	other := c.project("other")
	if status, code := c.refused("GET", "/api/projects/"+other.ID+"/builds/"+b.ID+"/events", nil); status != 404 || code != "build_not_found" {
		t.Fatalf("another project's build: %d %s", status, code)
	}
}

func TestSeed(t *testing.T) {
	var msgs []store.Message
	for i := 1; i <= 30; i++ {
		role := store.RoleUser
		if i%2 == 0 {
			role = store.RoleAssistant
		}
		msgs = append(msgs, store.Message{ID: int64(i), Role: role, Text: fmt.Sprint("m", i)})
	}
	msgs = append(msgs, store.Message{ID: 31, Role: store.RoleTool, Text: "Called rak_get_project"},
		store.Message{ID: 32, Role: store.RoleSystem, Text: "Build started."},
		store.Message{ID: 33, Role: store.RoleUser, Text: "the one being sent"})
	seed := Seed(msgs, 33)
	lines := strings.Split(strings.TrimPrefix(seed, SeedHeader+"\n\n"), "\n\n")
	if len(lines) != SeedMessages || lines[0] != "Customer: m11" || lines[19] != "Planner: m30" {
		t.Fatalf("seed lines %q", lines)
	}
	if strings.Contains(seed, "rak_get_project") || strings.Contains(seed, "Build started") || strings.Contains(seed, "being sent") {
		t.Fatal("the seed holds a step, a note, or the message itself")
	}
	// Long messages: the newest that fit, within SeedChars.
	var long []store.Message
	for i := 1; i <= 10; i++ {
		long = append(long, store.Message{ID: int64(i), Role: store.RoleUser, Text: strings.Repeat("x", 3000)})
	}
	seed = Seed(long, 0)
	if n := len([]rune(seed)); n > SeedChars || !strings.Contains(seed, "…") {
		t.Fatalf("a seed of %d characters", n)
	}
	if got := strings.Count(seed, "Customer: "); got != 3 {
		t.Fatalf("%d messages of 1500 characters in 6000", got)
	}
	if Seed(nil, 0) != "" || Seed([]store.Message{{ID: 1, Role: store.RoleUser, Text: "x"}}, 1) != "" {
		t.Fatal("a seed of nothing")
	}
}

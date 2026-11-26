package previews_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/mcpserver"
	"github.com/og-inframan/rak/api/internal/orchestrator/storefake"
	"github.com/og-inframan/rak/api/internal/planner"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/previews"
	"github.com/og-inframan/rak/api/internal/store"
)

const designPage = `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>Bakery</title>` +
	`<style>body{font-family:Inter;background:#fff8f0;color:#2b1d14}</style></head><body><h1>Ana's Bakery</h1></body></html>`

var sunrise = store.Palette{Name: "Sunrise", Mood: "Warm and bright.", Colors: store.PaletteColors{Background: "#fff8f0",
	Surface: "#ffffff", Text: "#2b1d14", Muted: "#7a6a5d", Primary: "#c2410c", Accent: "#0f766e"},
	Fonts: store.Fonts{Heading: "Fraunces", Body: "Inter"}}

// proPlanner is the Pro planner as a preview's conversation meets it: each
// message it is sent, it calls RAK's MCP server as the agent gateway does
// (the conversation in X-Inframan-Conversation): get_project, then
// propose_design as many times as the preview has designs left, or `makes`
// where set; then done, at cost.
type proPlanner struct {
	t   *testing.T
	mcp string

	mu    sync.Mutex
	convs int
	sent  []string
	// makes is how many designs each answer makes (-1: as many as asked); fail
	// is what an answer ends with, after them.
	makes int
	fail  error
	cost  int64
}

func (p *proPlanner) NewConversation(context.Context) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.convs++
	return fmt.Sprintf("PREVIEW%d", p.convs), nil
}

func (p *proPlanner) Send(ctx context.Context, conv, text string, emit func(planner.Event)) error {
	p.mu.Lock()
	p.sent = append(p.sent, text)
	makes, fail, cost := p.makes, p.fail, p.cost
	p.mu.Unlock()
	project := p.tool(conv, "get_project", nil)
	left := int(project["preview"].(map[string]any)["designs_left"].(float64))
	if makes >= 0 {
		left = makes
	}
	for i := 0; i < left; i++ {
		emit(planner.Event{Kind: "tool", Tool: "rak_propose_design"})
		p.tool(conv, "propose_design", map[string]any{"name": fmt.Sprintf("Idea %d", i+1), "idea": "Another way in.", "html": designPage})
	}
	if fail != nil {
		return fail
	}
	emit(planner.Event{Kind: "done", CostMicros: cost})
	return nil
}

func (p *proPlanner) tool(conv, name string, args any) map[string]any {
	p.t.Helper()
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": name, "arguments": args}})
	req, _ := http.NewRequest(http.MethodPost, p.mcp, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(mcpserver.ConversationHeader, conv)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		p.t.Error(err)
		return nil
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var out struct {
		Result struct {
			Content []struct{ Text string } `json:"content"`
			IsError bool                    `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || len(out.Result.Content) == 0 {
		p.t.Errorf("%s: %s", name, raw)
		return nil
	}
	if out.Result.IsError {
		p.t.Errorf("%s refused: %s", name, out.Result.Content[0].Text)
		return nil
	}
	var res map[string]any
	_ = json.Unmarshal([]byte(out.Result.Content[0].Text), &res)
	return res
}

func (p *proPlanner) messages() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.sent...)
}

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
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

type rig struct {
	t       *testing.T
	st      *storefake.Store
	clock   *clock
	planner *proPlanner
	log     *bytes.Buffer
	logMu   *sync.Mutex
}

func newRig(t *testing.T) *rig {
	t.Helper()
	c := &clock{t: time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC)}
	st := storefake.New(c.Now)
	srv := httptest.NewServer(mcpserver.New(st, ""))
	t.Cleanup(srv.Close)
	return &rig{t: t, st: st, clock: c, planner: &proPlanner{t: t, mcp: srv.URL, makes: -1, cost: 412_000},
		log: &bytes.Buffer{}, logMu: &sync.Mutex{}}
}

type lockedWriter struct {
	mu *sync.Mutex
	w  io.Writer
}

func (l lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

func (r *rig) runner(projects int) *previews.Runner {
	return previews.New(previews.Config{Projects: projects, Stale: time.Minute, Now: r.clock.Now,
		Log: slog.New(slog.NewTextHandler(lockedWriter{r.logMu, r.log}, nil))}, r.st, r.planner)
}

func (r *rig) logged() string {
	r.logMu.Lock()
	defer r.logMu.Unlock()
	return r.log.String()
}

// liveProject is a project of a customer on plan, built from a spec in
// Sunrise (palette false: with none): its first version is live.
func (r *rig) liveProject(email string, plan plans.ID, palette bool) (store.Project, store.Spec) {
	return r.project(email, plan, palette, store.SpecWebApp, true)
}

// project is a project of a customer on plan, of a spec of kind, accepted,
// in Sunrise where palette; live where live, else building.
func (r *rig) project(email string, plan plans.ID, palette bool, kind store.SpecKind, live bool) (store.Project, store.Spec) {
	r.t.Helper()
	ctx := context.Background()
	u, _ := r.st.UpsertGoogleUser(ctx, email, "Ana", "sub-"+email)
	if plan != plans.Free {
		until := r.clock.Now().AddDate(1, 0, 0)
		if _, _, err := r.st.SetPlan(ctx, u.ID, plan, &until, r.clock.Now()); err != nil {
			r.t.Fatal(err)
		}
	}
	p, err := r.st.CreateProject(ctx, u.ID, "Ana's Bakery")
	if err != nil {
		r.t.Fatal(err)
	}
	sp, _ := r.st.ProposeSpec(ctx, p.ID, kind, "Ana's Bakery", "Cakes, ordered online.", "# Ana's Bakery\n\nCakes.",
		[]store.Step{{Title: "See the cakes", Description: "The home page."}})
	if palette {
		if _, err := r.st.ChooseSpecPalette(ctx, sp.ID, sunrise); err != nil {
			r.t.Fatal(err)
		}
	}
	sp, _ = r.st.AcceptSpec(ctx, sp.ID)
	p.Status = store.ProjectBuilding
	if live {
		p.Status, p.LiveURL = store.ProjectLive, "https://web-"+p.Slug+".example"
	}
	if err := r.st.UpdateProject(ctx, p); err != nil {
		r.t.Fatal(err)
	}
	p, _ = r.st.Project(ctx, p.ID)
	return p, sp
}

func (r *rig) preview(projectID string) (store.ProPreview, bool) {
	r.t.Helper()
	pv, err := r.st.ProPreviewOf(context.Background(), projectID)
	if errors.Is(err, store.ErrNotFound) {
		return store.ProPreview{}, false
	}
	if err != nil {
		r.t.Fatal(err)
	}
	return pv, true
}

func (r *rig) count() int {
	r.t.Helper()
	n, err := r.st.ProPreviewCount(context.Background())
	if err != nil {
		r.t.Fatal(err)
	}
	return n
}

func canMake(t *testing.T, run *previews.Runner, p store.Project) bool {
	t.Helper()
	ok, err := run.CanMake(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

// A preview is made when its customer asks for it: CanMake claims nothing;
// Make claims it and answers it making, and in the background a conversation
// of RAK's own with the Pro planner makes two designs in the palette the app
// was built with, kept locked, what it cost kept and logged. Asked again, the
// project is answered the preview it has.
func TestAPreviewIsMadeWhenItsCustomerAsks(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	p, sp := r.liveProject("ana@bakery.example", plans.Free, true)
	run := r.runner(100)
	if !canMake(t, run, p) || r.count() != 0 || len(r.planner.messages()) != 0 {
		t.Fatalf("CanMake claimed or asked: %d previews, %d messages", r.count(), len(r.planner.messages()))
	}

	made, err := run.Make(ctx, p)
	if err != nil || made.Status != store.PreviewMaking || made.Wanted != 2 || made.SpecID != sp.ID || len(made.Designs) != 0 {
		t.Fatalf("made %+v, %v", made, err)
	}
	run.Wait()
	pv, ok := r.preview(p.ID)
	if !ok || pv.ID != made.ID || pv.Status != store.PreviewReady || len(pv.Designs) != 2 || pv.Palette != sunrise ||
		pv.CostMicros != 412_000 || pv.Attempts != 1 {
		t.Fatalf("the preview %v %+v", ok, pv)
	}
	for _, d := range pv.Designs {
		if d.Preview != store.PreviewPro || !d.HasHTML {
			t.Fatalf("a design %+v", d)
		}
	}
	sent := r.planner.messages()
	if len(sent) != 1 || !strings.HasPrefix(sent[0], previews.RequestPrefix) || !strings.Contains(sent[0], "Palette: Sunrise") ||
		!strings.Contains(sent[0], "rak_propose_design twice") {
		t.Fatalf("the planner was sent %q", sent)
	}
	// Its conversation is no customer's.
	if _, err := r.st.CurrentConversation(ctx, p.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("the preview's conversation is the project's: %v", err)
	}
	if log := r.logged(); !strings.Contains(log, "cost_micros=412000") || !strings.Contains(log, "a Pro preview's conversation ended") ||
		!strings.Contains(log, "making a Pro preview its customer asked for") {
		t.Fatalf("logged %s", log)
	}

	// Asked again (a second tap, a second tab): the preview it has, and
	// nothing more.
	again, err := run.Make(ctx, p)
	run.Wait()
	if err != nil || again.ID != pv.ID || again.Status != store.PreviewReady || len(r.planner.messages()) != 1 || r.count() != 1 {
		t.Fatalf("made again: %+v %v, sent %d", again, err, len(r.planner.messages()))
	}
	if canMake(t, run, p) {
		t.Fatal("a project with its preview can make another")
	}
}

// Only a live Free project built in a palette can ask: a paid one, one not
// live yet and one built with no palette are refused, and nothing is claimed
// or asked of the planner.
func TestOnlyALiveFreeProjectBuiltInAPaletteCanAsk(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	run := r.runner(100)
	pro, _ := r.liveProject("pro@salon.example", plans.Pro, true)
	goLive, _ := r.liveProject("live@clinic.example", plans.GoLive, true)
	none, _ := r.liveProject("none@shop.example", plans.Free, false)
	building, _ := r.project("building@cafe.example", plans.Free, true, store.SpecWebApp, false)
	for _, c := range []struct {
		name string
		p    store.Project
		want *previews.Refusal
	}{
		{"Pro", pro, previews.RefusedPlan},
		{"Go Live", goLive, previews.RefusedPlan},
		{"no palette", none, previews.RefusedNoPalette},
		{"not live", building, previews.RefusedNotLive},
	} {
		if canMake(t, run, c.p) {
			t.Errorf("%s: can make", c.name)
		}
		_, err := run.Make(ctx, c.p)
		var no *previews.Refusal
		if !errors.As(err, &no) || no != c.want {
			t.Errorf("%s: %v, not %v", c.name, err, c.want)
		}
	}
	run.Wait()
	if r.count() != 0 || len(r.planner.messages()) != 0 {
		t.Fatalf("%d previews claimed, the planner asked %d times", r.count(), len(r.planner.messages()))
	}
}

// At most Projects projects get previews, every customer's together: past
// it CanMake says no and Make refuses; 0 makes none and asks the planner
// nothing.
func TestTheCapOfProjectsHolds(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	run := r.runner(2)
	var ps []store.Project
	for i := 0; i < 3; i++ {
		p, _ := r.liveProject(fmt.Sprintf("owner%d@example.com", i), plans.Free, true)
		ps = append(ps, p)
		if !canMake(t, run, p) {
			t.Fatalf("project %d cannot make one with room", i)
		}
	}
	for _, p := range ps[:2] {
		if _, err := run.Make(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	run.Wait()
	if canMake(t, run, ps[2]) {
		t.Fatal("the third can make one past the cap")
	}
	if _, err := run.Make(ctx, ps[2]); !errors.Is(err, previews.RefusedFull) {
		t.Fatalf("past the cap: %v", err)
	}
	if _, ok := r.preview(ps[2].ID); ok || r.count() != 2 {
		t.Fatalf("the third, past the cap, has one (%d)", r.count())
	}

	off := newRig(t)
	p, _ := off.liveProject("ana@bakery.example", plans.Free, true)
	stopped := off.runner(0)
	if canMake(t, stopped, p) {
		t.Fatal("a cap of 0 can make one")
	}
	if _, err := stopped.Make(ctx, p); !errors.Is(err, previews.RefusedFull) {
		t.Fatalf("a cap of 0: %v", err)
	}
	stopped.RetryOnce(ctx)
	stopped.Wait()
	if _, ok := off.preview(p.ID); ok || len(off.planner.messages()) != 0 {
		t.Fatalf("a cap of 0 made one, or asked the planner %d times", len(off.planner.messages()))
	}
}

// Customers asking at once, two taps each, take no more places than the cap
// has, and each project gets one preview at most.
func TestCustomersAskingAtOnceHoldTheCap(t *testing.T) {
	r := newRig(t)
	run := r.runner(3)
	var ps []store.Project
	for i := 0; i < 8; i++ {
		p, _ := r.liveProject(fmt.Sprintf("owner%d@example.com", i), plans.Free, true)
		ps = append(ps, p)
	}
	var wg sync.WaitGroup
	for _, p := range ps {
		for tap := 0; tap < 2; tap++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, _ = run.Make(context.Background(), p)
			}()
		}
	}
	wg.Wait()
	run.Wait()
	if n := r.count(); n != 3 {
		t.Fatalf("%d previews under a cap of 3", n)
	}
	if n := len(r.planner.messages()); n != 3 {
		t.Fatalf("the planner was asked %d times", n)
	}
}

// RAK's request names the one design guide the planner reads, by the spec's
// kind, as a path of its knowledge, and forbids searching for anything; it
// holds each design to 15,000 characters of HTML. Each guide is a file of
// the planner's knowledge.
func TestTheRequestNamesTheOneGuideAndForbidsSearching(t *testing.T) {
	pv := store.ProPreview{Wanted: 2, Palette: sunrise}
	for kind, guide := range map[store.SpecKind]string{
		store.SpecWebApp:      "api/internal/template/files/.rak/skills/impeccable/reference/craft-floor.md",
		"":                    "api/internal/template/files/.rak/skills/impeccable/reference/craft-floor.md",
		store.SpecLandingPage: "api/internal/template/files/.rak/skills/landing-page-design/SKILL.md",
	} {
		if got := previews.Guide(kind); got != guide {
			t.Errorf("%q: the guide is %s", kind, got)
		}
		req := previews.Request(pv, store.Spec{Kind: kind, Title: "Ana's Bakery"})
		for _, want := range []string{"Call rak_get_project first", "read one design guide, once, and nothing else: " + guide,
			"Do not glob, grep or list your knowledge, and read no other file", "at most 15,000 characters of HTML",
			"rak_propose_design twice"} {
			if !strings.Contains(req, want) {
				t.Errorf("%q: the request lacks %q:\n%s", kind, want, req)
			}
		}
		other := "landing-page-design"
		if kind == store.SpecLandingPage {
			other = "impeccable"
		}
		if strings.Contains(req, other) || strings.Count(req, ".md") != 1 {
			t.Errorf("%q: the request names another guide:\n%s", kind, req)
		}
		if strings.Index(req, "rak_get_project") > strings.Index(req, guide) {
			t.Errorf("%q: the guide comes before rak_get_project", kind)
		}
		if _, err := os.Stat(filepath.Join("..", "..", "..", guide)); err != nil {
			t.Errorf("%q: the guide is not in the repository: %v", kind, err)
		}
	}
	// The guides are the Pro planner's knowledge.
	manifest, err := os.ReadFile(filepath.Join("..", "..", "..", "inframan.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(manifest), "- path: "+previews.Guides+"\n") {
		t.Fatalf("inframan.yaml's planner does not know %s", previews.Guides)
	}
}

// A conversation that ends short is asked once more, once it is stale, for
// the designs the preview lacks; never a third time.
func TestAPreviewThatEndsShortIsAskedAgainForWhatItLacks(t *testing.T) {
	r := newRig(t)
	p, _ := r.liveProject("ana@bakery.example", plans.Free, true)
	run := r.runner(100)
	r.planner.makes, r.planner.fail = 1, errors.New("planner: the answer ended before it was done")
	if _, err := run.Make(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	run.Wait()
	pv, _ := r.preview(p.ID)
	if pv.Status != store.PreviewReady || len(pv.Designs) != 1 || pv.CostMicros != 0 {
		t.Fatalf("ended short %+v", pv)
	}
	// Not stale yet: not asked again.
	run.RetryOnce(context.Background())
	run.Wait()
	if n := len(r.planner.messages()); n != 1 {
		t.Fatalf("asked again before it was stale: %d", n)
	}
	r.clock.add(2 * time.Minute)
	r.planner.makes, r.planner.fail = -1, nil
	run.RetryOnce(context.Background())
	run.Wait()
	sent := r.planner.messages()
	if len(sent) != 2 || !strings.Contains(sent[1], "It has one design already (Idea 1)") || !strings.Contains(sent[1], "rak_propose_design once") {
		t.Fatalf("asked again with %q", sent)
	}
	pv, _ = r.preview(p.ID)
	if pv.Status != store.PreviewReady || len(pv.Designs) != 2 || pv.Attempts != 2 || pv.CostMicros != 412_000 {
		t.Fatalf("whole %+v", pv)
	}
	r.clock.add(time.Hour)
	run.RetryOnce(context.Background())
	run.Wait()
	if n := len(r.planner.messages()); n != 2 {
		t.Fatalf("asked a third time: %d", n)
	}
}

// A preview whose project went Pro meanwhile is not asked again.
func TestAPreviewOfAProjectGonePaidIsNotAskedAgain(t *testing.T) {
	r := newRig(t)
	p, _ := r.liveProject("ana@bakery.example", plans.Free, true)
	run := r.runner(100)
	r.planner.makes, r.planner.fail = 0, errors.New("planner: the planner could not be reached")
	if _, err := run.Make(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	run.Wait()
	if pv, _ := r.preview(p.ID); pv.Status != store.PreviewFailed {
		t.Fatalf("failed %+v", pv)
	}
	until := r.clock.Now().AddDate(1, 0, 0)
	if _, _, err := r.st.SetPlan(context.Background(), p.UserID, plans.Pro, &until, r.clock.Now()); err != nil {
		t.Fatal(err)
	}
	r.clock.add(2 * time.Minute)
	run.RetryOnce(context.Background())
	run.Wait()
	if n := len(r.planner.messages()); n != 1 {
		t.Fatalf("a Pro project's preview was asked again: %d", n)
	}
}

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
	sp, _ := r.st.ProposeSpec(ctx, p.ID, store.SpecWebApp, "Ana's Bakery", "Cakes, ordered online.", "# Ana's Bakery\n\nCakes.",
		[]store.Step{{Title: "See the cakes", Description: "The home page."}})
	if palette {
		if _, err := r.st.ChooseSpecPalette(ctx, sp.ID, sunrise); err != nil {
			r.t.Fatal(err)
		}
	}
	sp, _ = r.st.AcceptSpec(ctx, sp.ID)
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

// A Free project going live is made its preview: a conversation of RAK's
// own with the Pro planner, two designs in the palette it was built with,
// kept locked, what it cost kept and logged; once, however often it is told.
func TestAFreeProjectGoingLiveIsMadeItsPreviewOnce(t *testing.T) {
	r := newRig(t)
	p, sp := r.liveProject("ana@bakery.example", plans.Free, true)
	run := r.runner(100)
	run.FirstLive(p.ID, sp.ID)
	run.Wait()

	pv, ok := r.preview(p.ID)
	if !ok || pv.Status != store.PreviewReady || len(pv.Designs) != 2 || pv.SpecID != sp.ID || pv.Palette != sunrise ||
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
	if _, err := r.st.CurrentConversation(context.Background(), p.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("the preview's conversation is the project's: %v", err)
	}
	if log := r.logged(); !strings.Contains(log, "cost_micros=412000") || !strings.Contains(log, "a Pro preview's conversation ended") {
		t.Fatalf("logged %s", log)
	}

	// Told again (a fix of step 1 going live, a second replica): nothing more.
	run.FirstLive(p.ID, sp.ID)
	run.Wait()
	if again, _ := r.preview(p.ID); again.ID != pv.ID || len(r.planner.messages()) != 1 {
		t.Fatalf("made again: %+v, sent %d", again, len(r.planner.messages()))
	}
}

// Only Free projects built with a palette get one.
func TestOnlyAFreeProjectBuiltInAPaletteGetsAPreview(t *testing.T) {
	r := newRig(t)
	run := r.runner(100)
	pro, proSpec := r.liveProject("pro@salon.example", plans.Pro, true)
	goLive, goLiveSpec := r.liveProject("live@clinic.example", plans.GoLive, true)
	none, noneSpec := r.liveProject("none@shop.example", plans.Free, false)
	run.FirstLive(pro.ID, proSpec.ID)
	run.FirstLive(goLive.ID, goLiveSpec.ID)
	run.FirstLive(none.ID, noneSpec.ID)
	run.Wait()
	for _, id := range []string{pro.ID, goLive.ID, none.ID} {
		if _, ok := r.preview(id); ok {
			t.Errorf("project %s got a preview", id)
		}
	}
	if n := len(r.planner.messages()); n != 0 {
		t.Fatalf("the planner was asked %d times", n)
	}
}

// At most Projects projects get previews, every customer's together; 0 makes
// none, and asks the planner nothing.
func TestTheCapOfProjectsHolds(t *testing.T) {
	r := newRig(t)
	run := r.runner(2)
	var ids []string
	for i := 0; i < 3; i++ {
		p, sp := r.liveProject(fmt.Sprintf("owner%d@example.com", i), plans.Free, true)
		ids = append(ids, p.ID)
		run.FirstLive(p.ID, sp.ID)
		run.Wait()
	}
	if _, ok := r.preview(ids[0]); !ok {
		t.Fatal("the first has none")
	}
	if _, ok := r.preview(ids[1]); !ok {
		t.Fatal("the second has none")
	}
	if _, ok := r.preview(ids[2]); ok {
		t.Fatal("the third, past the cap, has one")
	}
	if !strings.Contains(r.logged(), "claim=capped") {
		t.Fatalf("logged %s", r.logged())
	}

	off := newRig(t)
	p, sp := off.liveProject("ana@bakery.example", plans.Free, true)
	stopped := off.runner(0)
	stopped.FirstLive(p.ID, sp.ID)
	stopped.Wait()
	stopped.RetryOnce(context.Background())
	stopped.Wait()
	if _, ok := off.preview(p.ID); ok || len(off.planner.messages()) != 0 {
		t.Fatalf("a cap of 0 made one, or asked the planner %d times", len(off.planner.messages()))
	}
}

// A conversation that ends short is asked once more, once it is stale, for
// the designs the preview lacks; never a third time.
func TestAPreviewThatEndsShortIsAskedAgainForWhatItLacks(t *testing.T) {
	r := newRig(t)
	p, sp := r.liveProject("ana@bakery.example", plans.Free, true)
	run := r.runner(100)
	r.planner.makes, r.planner.fail = 1, errors.New("planner: the answer ended before it was done")
	run.FirstLive(p.ID, sp.ID)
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
	p, sp := r.liveProject("ana@bakery.example", plans.Free, true)
	run := r.runner(100)
	r.planner.makes, r.planner.fail = 0, errors.New("planner: the planner could not be reached")
	run.FirstLive(p.ID, sp.ID)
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

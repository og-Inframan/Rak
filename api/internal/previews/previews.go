// Package previews makes the Pro previews (docs/plans/design-flow.md, Pro
// previews): for a Free project whose first version is live, two designs of
// the app's home screen by the planner of Pro's designs (the designer, on
// Opus, where RAK has one; else the Pro planner), in the palette and spec it
// was built with, which "What Go Pro builds next" shows its customer locked.
// One is made only when the customer asks for it there (Make, from the web
// API's POST /api/projects/{id}/pro-preview); going live makes none.
//
// Each is made in a conversation of RAK's own with that planner, never the
// customer's: the store keeps it as the preview's (store.ProPreviews), and
// the MCP server knows its calls by it, keeping its designs as the preview's
// and refusing every tool but get_project and propose_design. What it costs
// is RAK's, never the customer's credits, and is logged and kept on the
// preview. A project gets one preview, and at most Config.Projects projects
// get one, every customer's together (RAK_PRO_PREVIEW_PROJECTS; 0 makes
// none).
package previews

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/og-inframan/rak/api/internal/planner"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// RequestPrefix begins every message RAK sends a preview's conversation: the
// planner's instructions say what it is, and get_project's preview is what
// proves it.
const RequestPrefix = "RAK preview request"

// Config is how previews are made.
type Config struct {
	// Projects is how many projects get previews at most, every customer's
	// together (RAK_PRO_PREVIEW_PROJECTS); 0 makes none.
	Projects int
	// Timeout is the longest a preview's conversation may take (15 minutes):
	// under store.PreviewStale, so a preview is never asked again while its
	// conversation runs.
	Timeout time.Duration
	// RetryEvery is how often previews whose conversation was lost are
	// looked for (5 minutes), and Stale how long one goes with nothing
	// written before it is (store.PreviewStale).
	RetryEvery time.Duration
	Stale      time.Duration
	Log        *slog.Logger
	Now        func() time.Time
}

// Runner makes previews in the background.
type Runner struct {
	cfg     Config
	store   store.Store
	planner planner.Client
	wg      sync.WaitGroup
}

// New is a runner that asks pl, the planner of Pro's designs (the designer,
// or the Pro planner where RAK has none), for previews.
func New(cfg Config, st store.Store, pl planner.Client) *Runner {
	if cfg.Timeout <= 0 {
		cfg.Timeout = 15 * time.Minute
	}
	if cfg.RetryEvery <= 0 {
		cfg.RetryEvery = 5 * time.Minute
	}
	if cfg.Stale <= 0 {
		cfg.Stale = store.PreviewStale
	}
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Runner{cfg: cfg, store: st, planner: pl}
}

// Refusal is why a project's preview is not made now: Code for the web app,
// Message a sentence for its customer.
type Refusal struct{ Code, Message string }

func (r *Refusal) Error() string { return r.Message }

// The refusals, by what holds the preview back.
var (
	// RefusedFull: RAK makes previews for no more projects (the cap is
	// reached, or is 0).
	RefusedFull = &Refusal{"pro_previews_full", "RAK isn’t making Pro designs for more apps right now."}
	// RefusedPlan: the project's owner is on a paid plan already.
	RefusedPlan = &Refusal{"not_on_free", "Pro designs are shown to apps on the Free plan."}
	// RefusedNotLive: the project's first version is not live yet.
	RefusedNotLive = &Refusal{"not_live", "Pro designs can be made once your app’s first version is live."}
	// RefusedNoPalette: the project was built with no palette, which Pro's
	// designs are drawn in.
	RefusedNoPalette = &Refusal{"no_palette", "Your app was built without a palette, so there are no Pro designs to make of it."}
)

// CanMake says the project's preview can be made now, by Make: it has none,
// its owner is on Free, its first version is live, built from an accepted
// spec with a palette, and RAK's cap has room. It claims nothing.
func (r *Runner) CanMake(ctx context.Context, p store.Project) (bool, error) {
	if !r.on() {
		return false, nil
	}
	if _, err := r.store.ProPreviewOf(ctx, p.ID); err == nil || !errors.Is(err, store.ErrNotFound) {
		return false, err
	}
	if _, err := r.eligible(ctx, p); err != nil {
		var no *Refusal
		if errors.As(err, &no) {
			return false, nil
		}
		return false, err
	}
	n, err := r.store.ProPreviewCount(ctx)
	if err != nil {
		return false, err
	}
	return n < r.cfg.Projects, nil
}

// Make is the project's preview, made when its customer asks for it: one it
// has already, as it is; else, where CanMake would say it can be, one
// claimed under RAK's cap and made in the background, answered while it is
// making. Anything else is a *Refusal. It never waits for the conversation.
func (r *Runner) Make(ctx context.Context, p store.Project) (store.ProPreview, error) {
	pv, err := r.store.ProPreviewOf(ctx, p.ID)
	if err == nil {
		return pv, nil
	}
	if !errors.Is(err, store.ErrNotFound) {
		return store.ProPreview{}, err
	}
	if !r.on() {
		return store.ProPreview{}, RefusedFull
	}
	spec, err := r.eligible(ctx, p)
	if err != nil {
		return store.ProPreview{}, err
	}
	pv, claim, err := r.store.ClaimProPreview(ctx, store.ProPreview{ProjectID: p.ID, SpecID: spec.ID,
		Palette: *spec.Palette, Wanted: store.PreviewDesigns}, r.cfg.Projects)
	if err != nil {
		return store.ProPreview{}, err
	}
	switch claim {
	case store.PreviewKept:
		return pv, nil
	case store.PreviewCapped:
		r.cfg.Log.Info("no Pro preview made: RAK's cap is reached", "project", p.ID, "projects", r.cfg.Projects)
		return store.ProPreview{}, RefusedFull
	}
	r.cfg.Log.Info("making a Pro preview its customer asked for", "project", p.ID, "preview", pv.ID,
		"palette", pv.Palette.Name)
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		cctx, cancel := context.WithTimeout(context.Background(), r.cfg.Timeout+time.Minute)
		defer cancel()
		r.converse(cctx, pv, spec)
	}()
	return pv, nil
}

// on says previews are made at all: a cap above 0, and a planner to ask.
func (r *Runner) on() bool { return r != nil && r.cfg.Projects > 0 && r.planner != nil }

// eligible is the spec a project's preview would be made of, or the
// *Refusal that holds it back: its owner on Free, its first version live,
// built from an accepted spec with a palette.
func (r *Runner) eligible(ctx context.Context, p store.Project) (store.Spec, error) {
	free, err := r.onFree(ctx, p)
	if err != nil {
		return store.Spec{}, err
	}
	if !free {
		return store.Spec{}, RefusedPlan
	}
	if p.LiveURL == "" || (p.Status != store.ProjectLive && p.Status != store.ProjectChanging) {
		return store.Spec{}, RefusedNotLive
	}
	spec, err := r.builtFrom(ctx, p.ID, "")
	if errors.Is(err, store.ErrNotFound) || errors.Is(err, errNotAccepted) {
		return store.Spec{}, RefusedNotLive
	}
	if err != nil {
		return store.Spec{}, err
	}
	if spec.Palette == nil {
		return store.Spec{}, RefusedNoPalette
	}
	return spec, nil
}

// onFree says the project's owner is on Free, the plan whose customers are
// shown previews.
func (r *Runner) onFree(ctx context.Context, p store.Project) (bool, error) {
	a, err := r.store.Account(ctx, p.UserID, r.cfg.Now())
	if err != nil {
		return false, err
	}
	return plans.Of(a.Plan).ID == plans.Free, nil
}

// errNotAccepted is a project whose newest spec is not accepted: not built.
var errNotAccepted = errors.New("not accepted")

// builtFrom is the spec a project's first version was built from: specID,
// else its newest accepted spec.
func (r *Runner) builtFrom(ctx context.Context, projectID, specID string) (store.Spec, error) {
	if specID != "" {
		sp, err := r.store.Spec(ctx, specID)
		if err == nil && sp.ProjectID == projectID {
			return sp, nil
		}
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return store.Spec{}, err
		}
	}
	sp, err := r.store.LatestSpec(ctx, projectID)
	if err != nil {
		return store.Spec{}, err
	}
	if sp.Status != store.SpecAccepted {
		return store.Spec{}, fmt.Errorf("%w: the project's newest spec is %s", errNotAccepted, sp.Status)
	}
	// Its design's HTML, which LatestSpec leaves out, is nothing a preview
	// needs: get_project reads the spec itself.
	return sp, nil
}

// converse makes the preview's designs in a conversation of its own with the
// Pro planner, recorded as the preview's before it is sent anything, and
// ends the preview with what it cost.
func (r *Runner) converse(ctx context.Context, pv store.ProPreview, spec store.Spec) {
	ctx, cancel := context.WithTimeout(ctx, r.cfg.Timeout)
	defer cancel()
	conv, err := r.planner.NewConversation(ctx)
	if err != nil {
		r.end(pv, "", 0, "the Pro planner could not be reached: "+err.Error())
		return
	}
	if err := r.store.SetProPreviewConversation(ctx, pv.ID, conv); err != nil {
		r.end(pv, "", 0, "the preview's conversation could not be recorded: "+err.Error())
		return
	}
	var cost int64
	var done bool
	var said string
	err = r.planner.Send(ctx, conv, Request(pv, spec), func(e planner.Event) {
		switch e.Kind {
		case "done":
			done, cost = true, e.CostMicros
		case "error":
			said = strings.TrimSpace(e.Code + ": " + e.Message)
		}
	})
	why := ""
	switch {
	case err != nil:
		why = err.Error()
	case said != "":
		why = said
	case !done:
		why = "the answer ended before it was done"
	}
	r.end(pv, conv, cost, why)
}

// end ends a preview's conversation: what it cost kept on the preview, and
// logged.
func (r *Runner) end(pv store.ProPreview, conv string, cost int64, why string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	ended, err := r.store.EndProPreview(ctx, pv.ID, conv, cost, why)
	if err != nil {
		r.cfg.Log.Error("a Pro preview's end could not be kept", "project", pv.ProjectID, "preview", pv.ID,
			"cost_micros", cost, "error", err.Error())
		return
	}
	attrs := []any{"project", pv.ProjectID, "preview", pv.ID, "conversation", conv, "attempt", ended.Attempts,
		"status", string(ended.Status), "designs", len(ended.Designs), "cost_micros", cost,
		"total_cost_micros", ended.CostMicros}
	if why != "" {
		r.cfg.Log.Warn("a Pro preview's conversation ended short", append(attrs, "why", why)...)
		return
	}
	r.cfg.Log.Info("a Pro preview's conversation ended", attrs...)
}

// Run asks again, every RetryEvery until ctx ends, the previews whose
// conversation ended short or was lost, while their project is on Free and
// they have an attempt left.
func (r *Runner) Run(ctx context.Context) {
	if r == nil || r.cfg.Projects <= 0 || r.planner == nil {
		return
	}
	t := time.NewTicker(r.cfg.RetryEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			r.RetryOnce(ctx)
		}
	}
}

// RetryOnce asks again the previews to ask again now, each in the
// background.
func (r *Runner) RetryOnce(ctx context.Context) {
	short, err := r.store.ProPreviewsToRetry(ctx, r.cfg.Stale, 5)
	if err != nil {
		r.cfg.Log.Warn("the Pro previews to make again could not be read", "error", err.Error())
		return
	}
	for _, pv := range short {
		p, err := r.store.Project(ctx, pv.ProjectID)
		if err != nil {
			continue
		}
		if free, err := r.onFree(ctx, p); err != nil || !free {
			continue
		}
		spec, err := r.builtFrom(ctx, pv.ProjectID, pv.SpecID)
		if err != nil {
			continue
		}
		again, ok, err := r.store.RetryProPreview(ctx, pv.ID, r.cfg.Stale)
		if err != nil || !ok {
			continue
		}
		r.cfg.Log.Info("making a Pro preview again", "project", pv.ProjectID, "preview", pv.ID,
			"attempt", again.Attempts, "designs", len(again.Designs))
		r.wg.Add(1)
		go func() {
			defer r.wg.Done()
			cctx, cancel := context.WithTimeout(context.Background(), r.cfg.Timeout+time.Minute)
			defer cancel()
			r.converse(cctx, again, spec)
		}()
	}
}

// Wait waits for every conversation started to end.
func (r *Runner) Wait() { r.wg.Wait() }

// Guides is where the design guides are in the Pro planner's knowledge: its
// knowledge entry in inframan.yaml, laid out by each file's path from the
// repository's root, under the planner's working directory.
const Guides = "api/internal/template/files/.rak/skills"

// Guide is the one design guide a preview's planner reads, by the spec's
// kind, as a path in its knowledge: for a landing page the
// landing-page-design skill, and for a web app Impeccable's craft floor.
func Guide(kind store.SpecKind) string {
	if kind.OrDefault() == store.SpecLandingPage {
		return Guides + "/landing-page-design/SKILL.md"
	}
	return Guides + "/impeccable/reference/craft-floor.md"
}

// Request is the message a preview's conversation is sent: what RAK wants of
// it, the palette in full, and the one design guide to read, by its path, so
// nothing is searched for. The spec, in full, is get_project's.
func Request(pv store.ProPreview, spec store.Spec) string {
	left := max(1, pv.Wanted-len(pv.Designs))
	c := pv.Palette.Colors
	var b strings.Builder
	fmt.Fprintf(&b, "%s, from RAK itself, not a customer. The customer of this project is on the Free plan, and its "+
		"first version, %q, is live. RAK shows them, locked, what Pro would make of it: %s of the app's home screen "+
		"in the palette it was built with, for the whole app the spec plans.\n\n", RequestPrefix, spec.Title, designsWords(left))
	fmt.Fprintf(&b, "Palette: %s (%s).\nColours: background %s, surface %s, text %s, muted %s, primary %s, accent %s.\n"+
		"Fonts: %s for headings, %s for body text.\n\n",
		pv.Palette.Name, strings.TrimSuffix(pv.Palette.Mood, "."), c.Background, c.Surface, c.Text, c.Muted, c.Primary,
		c.Accent, pv.Palette.Fonts.Heading, pv.Palette.Fonts.Body)
	if len(pv.Designs) > 0 {
		names := make([]string, 0, len(pv.Designs))
		for _, d := range pv.Designs {
			names = append(names, d.Name)
		}
		fmt.Fprintf(&b, "It has %s already (%s): make the rest, each a different idea.\n\n",
			designsWords(len(pv.Designs)), strings.Join(names, ", "))
	}
	fmt.Fprintf(&b, "Call rak_get_project first: its preview says what to make, and its spec is the plan in full. "+
		"Then read one design guide, once, and nothing else: %s, a path from your knowledge directory, your working "+
		"directory. Do not glob, grep or list your knowledge, and read no other file: this message, rak_get_project "+
		"and that guide are all you need.\n\n", Guide(spec.Kind))
	fmt.Fprintf(&b, "Then call rak_propose_design %s, each a different idea from the others and from the design the app "+
		"was built with, and each at most %s characters of HTML: the home screen and what is just below it, its CSS "+
		"short and in one <style>. Ask nothing, propose no spec, palettes or change, and end your turn once the "+
		"designs are kept.", timesWords(left), thousands(store.MaxPreviewDesignHTML))
	return b.String()
}

// thousands is n written with a comma between its thousands: 15,000.
func thousands(n int) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0 && s[i-1] != '-'; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func designsWords(n int) string {
	switch n {
	case 1:
		return "one design"
	case 2:
		return "two designs"
	case 3:
		return "three designs"
	}
	return fmt.Sprintf("%d designs", n)
}

func timesWords(n int) string {
	switch n {
	case 1:
		return "once"
	case 2:
		return "twice"
	case 3:
		return "three times"
	}
	return fmt.Sprintf("%d times", n)
}

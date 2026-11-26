// Package previews makes the Pro previews (docs/plans/design-flow.md, Pro
// previews): once a Free project's first version is live, two designs of the
// app's home screen by the Pro planner, in the palette and spec it was built
// with, which "What Go Pro builds next" shows its customer locked.
//
// Each is made in a conversation of RAK's own with the Pro planner, never the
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

// New is a runner that asks pl, the Pro planner, for previews.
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

// FirstLive is told that a project's first version is live, built from
// specID. For a project on Free, while RAK's cap has room, it claims the
// project's preview and makes it, in the background: it never waits for the
// conversation, and a project that has its preview already gets none again.
func (r *Runner) FirstLive(projectID, specID string) {
	if r == nil || r.cfg.Projects <= 0 || r.planner == nil {
		return
	}
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		ctx, cancel := context.WithTimeout(context.Background(), r.cfg.Timeout+time.Minute)
		defer cancel()
		if err := r.firstLive(ctx, projectID, specID); err != nil {
			r.cfg.Log.Warn("a Pro preview was not made", "project", projectID, "error", err.Error())
		}
	}()
}

func (r *Runner) firstLive(ctx context.Context, projectID, specID string) error {
	p, err := r.store.Project(ctx, projectID)
	if err != nil {
		return err
	}
	free, err := r.onFree(ctx, p)
	if err != nil || !free {
		return err
	}
	spec, err := r.builtFrom(ctx, projectID, specID)
	if err != nil {
		return err
	}
	if spec.Palette == nil {
		r.cfg.Log.Info("no Pro preview: the project was built with no palette", "project", projectID)
		return nil
	}
	pv, claim, err := r.store.ClaimProPreview(ctx, store.ProPreview{ProjectID: projectID, SpecID: spec.ID,
		Palette: *spec.Palette, Wanted: store.PreviewDesigns}, r.cfg.Projects)
	if err != nil {
		return err
	}
	if claim != store.PreviewMade {
		r.cfg.Log.Info("no Pro preview made", "project", projectID, "claim", string(claim), "projects", r.cfg.Projects)
		return nil
	}
	r.cfg.Log.Info("making a Pro preview", "project", projectID, "preview", pv.ID, "palette", pv.Palette.Name)
	r.converse(ctx, pv, spec)
	return nil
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
		return store.Spec{}, fmt.Errorf("the project's newest spec is %s, not accepted", sp.Status)
	}
	return r.store.Spec(ctx, sp.ID)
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

// Request is the message a preview's conversation is sent: what RAK wants of
// it, and the palette in full. The spec, in full, is get_project's.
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
	fmt.Fprintf(&b, "Call rak_get_project first: its preview says what to make, and its spec is the plan in full. Then "+
		"call rak_propose_design %s, each a different idea from the others and from the design the app was built with. "+
		"Ask nothing, propose no spec, palettes or change, and end your turn once the designs are kept.", timesWords(left))
	return b.String()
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

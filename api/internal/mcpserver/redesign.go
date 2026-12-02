package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// A redesign is a live app's new look (store/redesigns.go,
// docs/plans/design-flow.md): start_redesign starts one, and then
// propose_palettes and propose_design make their cards for it as they do for
// a spec; the customer chooses a palette and a design, and propose_change,
// with redesign_id, proposes the change that builds it.

var redesignTools = []tool{
	{
		Name: "start_redesign",
		Description: "Starts a redesign of the live app: a new look, chosen as its first one was. Call it when the customer " +
			"asks for a new look for the app or a part of it (more premium, more modern, less cheap-looking, a new style, " +
			"like an app or site they name). It answers the app's screens: look at the ones the request is about with " +
			"rak_view_screen. Then ask the customer once, in one short turn, whether they have references (images to " +
			"attach, apps or sites they like); then propose three palettes with propose_palettes, or, with keep_palette: " +
			"true where they want to keep their colours, go straight to propose_design in the palette they have. When they " +
			"choose a design, propose the change that builds it with propose_change and this redesign's redesign_id. " +
			"Starting another drops the one being chosen in.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{
"keep_palette":{"type":"boolean","description":"true to keep the app's palette (colours and fonts) and make the new designs in it, with no palettes to choose."}},
"additionalProperties":false}`),
	},
}

func init() { tools = append(tools, redesignTools...) }

// noRedesigns is the refusal of a store that keeps no redesigns.
const noRedesigns = "RAK cannot redesign this app just now: propose the new look as a change with propose_change."

// startRedesign is rak_start_redesign.
func (s *server) startRedesign(ctx context.Context, p store.Project, plan plans.Plan, args map[string]any) map[string]any {
	if why := unexpected(args, "keep_palette"); why != "" {
		return refusal(why)
	}
	keep := false
	if v, ok := args["keep_palette"]; ok && v != nil {
		b, ok := v.(bool)
		if !ok {
			return refusal("keep_palette must be true or false.")
		}
		keep = b
	}
	if p.Status != store.ProjectLive && p.Status != store.ProjectChanging {
		return refusal("A redesign is of a live app, and this one is " + string(p.Status) + ": its look is chosen with " +
			"propose_palettes and propose_design before it is built.")
	}
	rs, ok := s.store.(store.Redesigns)
	if !ok {
		return refusal(noRedesigns)
	}
	past, err := rs.RedesignsOf(ctx, p.ID)
	if err != nil {
		s.log.Error("mcp: start_redesign", "project", p.ID, "err", err)
		return refusal(unreadable)
	}
	for _, r := range past {
		if r.Status == store.RedesignBuilding {
			return refusal("A redesign of this app is being built now. Start another once it is live, and tell the customer so.")
		}
	}
	var kept *store.Palette
	if keep {
		var spec *store.Spec
		sp, err := s.store.LatestSpec(ctx, p.ID)
		switch {
		case err == nil:
			spec = &sp
		case !errors.Is(err, store.ErrNotFound):
			s.log.Error("mcp: start_redesign: the spec could not be read", "project", p.ID, "err", err)
			return refusal(unreadable)
		}
		if kept, _ = store.LookOf(spec, past); kept == nil {
			return refusal("The app was built with no palette of RAK's to keep: start the redesign without keep_palette, " +
				"and propose three palettes.")
		}
	}
	r, err := rs.StartRedesign(ctx, p.ID)
	if err != nil {
		s.log.Error("mcp: start_redesign", "project", p.ID, "err", err)
		return refusal("RAK could not start the redesign just now. Try again in a moment.")
	}
	if kept != nil {
		if r, err = rs.ChooseRedesignPalette(ctx, r.ID, *kept); err != nil {
			s.log.Error("mcp: start_redesign: the palette could not be kept", "project", p.ID, "err", err)
			return refusal("RAK could not keep the palette just now. Try again in a moment.")
		}
	}
	note := "The redesign is started. Look at the screens the customer's request is about with rak_view_screen (the home " +
		"screen, and any they name). Then, in one short turn, ask them once whether they have references: images to " +
		"attach, or apps and sites whose look they like. When they answer, or have none, propose three palettes with " +
		"propose_palettes, with ideas from the references; never another brand's logo, name or words."
	if kept != nil {
		note = fmt.Sprintf("The redesign is started, in the app's palette %s, kept. Look at the screens the customer's "+
			"request is about with rak_view_screen (the home screen, and any they name). Then, in one short turn, ask them "+
			"once whether they have references: images to attach, or apps and sites whose look they like. When they "+
			"answer, or have none, propose %s with propose_design, with ideas from the references; never another "+
			"brand's logo, name or words.", kept.Name, designWords(plan.Designs))
	}
	out := map[string]any{"redesign_id": r.ID, "note": note}
	if kept != nil {
		out["palette"] = kept
	}
	if screens := s.screensOf(ctx, p); screens != nil {
		out["screens"] = screens
	} else {
		out["screens"] = []screenView{}
		out["note"] = note + " RAK has no pictures of the app's screens yet: ask the customer what they want changed."
	}
	return result(out)
}

// look is what propose_palettes and propose_design make their cards for:
// the proposed spec of an app not built yet, or the open redesign of a live
// one.
type look struct {
	spec     store.Spec
	redesign *store.Redesign
}

// palette is the palette the customer chose for it, nil before.
func (l look) palette() *store.Palette {
	if l.redesign != nil {
		return l.redesign.Palette
	}
	return l.spec.Palette
}

// lookFor is what the project's palettes and designs are for now, or why a
// card is refused.
func (s *server) lookFor(ctx context.Context, p store.Project) (look, map[string]any) {
	if p.Status != store.ProjectLive && p.Status != store.ProjectChanging {
		spec, refused := s.proposedSpec(ctx, p)
		return look{spec: spec}, refused
	}
	rs, ok := s.store.(store.Redesigns)
	if !ok {
		return look{}, refusal(noRedesigns)
	}
	r, err := rs.OpenRedesign(ctx, p.ID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return look{}, refusal("The app is live, with the look the customer chose. To give it a new look, start a redesign " +
			"with start_redesign first; for a smaller change of its look, propose a change with propose_change.")
	case err != nil:
		s.log.Error("mcp: the open redesign could not be read", "project", p.ID, "err", err)
		return look{}, refusal(unreadable)
	}
	return look{redesign: &r}, nil
}

// designsShown is how many designs the planner has proposed in pal for l:
// since the customer last chose a palette, and, for a redesign, since it
// started (its palette may be the app's, kept, with no choice).
func (s *server) designsShown(ctx context.Context, p store.Project, l look, pal store.Palette) (int, error) {
	if l.redesign == nil {
		return s.designsSinceChoice(ctx, p.ID, pal)
	}
	msgs, err := s.store.Messages(ctx, p.ID, 0)
	if err != nil {
		return 0, err
	}
	var since int64
	for _, m := range msgs {
		if m.Kind == store.KindChoice && m.ID > since {
			since = m.ID
		}
	}
	n := 0
	for _, m := range msgs {
		if m.Kind != store.KindDesign || m.ID <= since || m.CreatedAt.Before(l.redesign.CreatedAt) {
			continue
		}
		var d store.DesignCard
		if json.Unmarshal(m.Data, &d) == nil && d.Palette == pal {
			n++
		}
	}
	return n, nil
}

// redesignDoneNote is propose_design's note when the redesign's last design
// is shown: most designs, on plan.
func redesignDoneNote(plan plans.Plan, most int) string {
	if most == 1 {
		return fmt.Sprintf("The design is shown to the customer, with a Build with this design button: their %s plan "+
			"shows one design a palette. End your turn now. When they choose it, their choice comes as their next "+
			"message: then propose the change that builds it with propose_change and the redesign's redesign_id.", plan.Name)
	}
	return fmt.Sprintf("All %s designs are shown to the customer, each with a Build with this design button. End your "+
		"turn now. When they choose one, their choice comes as their next message: then propose the change that builds "+
		"it with propose_change and the redesign's redesign_id.", numberWords(most))
}

// redesignToBuild is the open redesign propose_change's redesign_id names,
// or why the change is refused: it must be the project's open redesign,
// with its design chosen.
func (s *server) redesignToBuild(ctx context.Context, p store.Project, id string) (store.Redesign, string, error) {
	rs, ok := s.store.(store.Redesigns)
	if !ok {
		return store.Redesign{}, "RAK keeps no redesigns here: leave redesign_id out.", nil
	}
	r, err := rs.OpenRedesign(ctx, p.ID)
	switch {
	case errors.Is(err, store.ErrNotFound) || (err == nil && r.ID != id):
		return r, "redesign_id names no redesign of this app being chosen in: take it from start_redesign's answer, " +
			"or leave it out.", nil
	case err != nil:
		return r, "", err
	case r.Design == nil:
		return r, "The customer has not chosen a design for the redesign yet. Propose the designs with propose_design and " +
			"end your turn; propose the change once they choose one.", nil
	}
	return r, "", nil
}

// linkRedesign names change as the one that builds redesign r, and says how
// it went in a sentence for the planner's note.
func (s *server) linkRedesign(ctx context.Context, p store.Project, r store.Redesign, changeID string) string {
	rs, _ := s.store.(store.Redesigns)
	if _, err := rs.LinkRedesignChange(ctx, r.ID, changeID); err != nil {
		s.log.Error("mcp: propose_change: the redesign could not be linked", "project", p.ID, "redesign", r.ID, "err", err)
		return " RAK could not tie the redesign to this change: propose it again in a moment, with the same redesign_id."
	}
	return fmt.Sprintf(" The change builds the redesign: RAK commits the design the customer chose (%s) with it, as "+
		"DESIGN.md, frontend/src/theme.css and design/home.html, and the builder gives the app its look.", r.Design.Name)
}

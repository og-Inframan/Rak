package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/og-inframan/rak/api/internal/store"
)

// A live app's redesign in the web API (docs/plans/design-flow.md,
// Redesign): the app's look now and its redesigns, the customer's palette
// chosen for the open redesign, and the design they build it with. The
// planner starts a redesign and proposes the change that builds it
// (mcpserver/redesign.go).

// redesignRoutes are the routes of a project's look and its redesigns.
func (s *Server) redesignRoutes(m *http.ServeMux) {
	user := s.auth.RequireUser
	m.Handle("GET /api/projects/{id}/design", user(s.ownProject(s.handleLook)))
	m.Handle("POST /api/projects/{id}/redesign/design", user(s.ownProject(s.handlePickRedesignDesign)))
}

// isLive says the project is live: a redesign is of a live app.
func isLive(pr store.Project) bool {
	return pr.Status == store.ProjectLive || pr.Status == store.ProjectChanging
}

// lookView is the app's look as the Design section shows it: its palette
// and design (the design's HTML left out: its page is served at
// /designs/{message_id}), either null where there is none.
type lookView struct {
	Palette *store.Palette      `json:"palette"`
	Design  *store.ChosenDesign `json:"design"`
}

// handleLook is the app's look now, its redesigns newest first, and the
// one open, if any: what the Design section shows.
func (s *Server) handleLook(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	pr := projectOf(r)
	var spec *store.Spec
	sp, err := s.store.LatestSpec(ctx, pr.ID)
	switch {
	case err == nil:
		spec = &sp
		// A spec proposed is not built: the look is that of the one accepted.
		if sp.Status == store.SpecProposed {
			spec = nil
		}
	case !errors.Is(err, store.ErrNotFound):
		s.failed(w, "a spec could not be read", err)
		return
	}
	redesigns := []store.Redesign{}
	if rs, ok := s.store.(store.Redesigns); ok {
		if redesigns, err = rs.RedesignsOf(ctx, pr.ID); err != nil {
			s.failed(w, "the redesigns could not be read", err)
			return
		}
	}
	if redesigns == nil {
		redesigns = []store.Redesign{}
	}
	pal, design := store.LookOf(spec, redesigns)
	if design != nil {
		d := *design
		d.HTML = ""
		design = &d
	}
	out := map[string]any{
		"look":         lookView{Palette: pal, Design: design},
		"redesigns":    redesigns,
		"can_redesign": isLive(pr),
	}
	for _, r := range redesigns {
		if !r.Building() {
			out["open"] = r
			break
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// openRedesign is the live project's redesign open now, or why a palette or
// design chosen for one is refused.
func (s *Server) openRedesign(ctx context.Context, pr store.Project) (store.Redesigns, store.Redesign, *refusal, error) {
	none := refused(http.StatusConflict, "not_current",
		"No redesign of this app is open now: ask the planner for a new look, and choose from its newest cards.")
	rs, ok := s.store.(store.Redesigns)
	if !ok || !isLive(pr) {
		return nil, store.Redesign{}, none, nil
	}
	rd, err := rs.OpenRedesign(ctx, pr.ID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return nil, store.Redesign{}, none, nil
	case err != nil:
		return nil, store.Redesign{}, nil, err
	}
	return rs, rd, nil, nil
}

// redesignChoice checks a live app's palette choice: its palettes card is
// the open redesign's, proposed since it started.
func (s *Server) redesignChoice(ctx context.Context, pr store.Project, card store.Message) (*refusal, error) {
	_, rd, why, err := s.openRedesign(ctx, pr)
	if err != nil || why != nil {
		return why, err
	}
	if card.CreatedAt.Before(rd.CreatedAt) {
		return notCurrentPalettes(), nil
	}
	newest, err := s.newestPalettes(ctx, pr.ID)
	if err != nil {
		return nil, err
	}
	if newest != card.ID {
		return notCurrentPalettes(), nil
	}
	return nil, nil
}

// chooseRedesignPalette is a live app's palette choice kept as its open
// redesign's.
func (s *Server) chooseRedesignPalette(ctx context.Context, pr store.Project, pal store.Palette) (*refusal, error) {
	rs, rd, why, err := s.openRedesign(ctx, pr)
	if err != nil || why != nil {
		return why, err
	}
	if _, err := rs.ChooseRedesignPalette(ctx, rd.ID, pal); err != nil {
		if errors.Is(err, store.ErrConflict) || errors.Is(err, store.ErrNotFound) {
			return notCurrentPalettes(), nil
		}
		return nil, err
	}
	return nil, nil
}

// handlePickRedesignDesign is a live app's Build with this design: the
// design, one made in the open redesign's palette since it started, is
// the redesign's. The web app then asks the planner for the change that
// builds it.
func (s *Server) handlePickRedesignDesign(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	pr := projectOf(r)
	var body struct {
		DesignID int64 `json:"design_id"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	rs, rd, why, err := s.openRedesign(ctx, pr)
	if s.cardRefused(w, why, err) {
		return
	}
	notFound := refused(http.StatusNotFound, "design_not_found", "This project has no such design.")
	m, err := s.store.MessageByID(ctx, pr.ID, body.DesignID)
	switch {
	case body.DesignID <= 0 || errors.Is(err, store.ErrNotFound):
		notFound.write(w)
		return
	case err != nil:
		s.failed(w, "a design could not be read", err)
		return
	case m.Kind != store.KindDesign || m.Role != store.RoleAssistant:
		notFound.write(w)
		return
	}
	var card store.DesignCard
	if err := json.Unmarshal(m.Data, &card); err != nil {
		s.failed(w, "a design could not be read", err)
		return
	}
	switch {
	case card.Preview != "":
		refused(http.StatusForbidden, "pro_preview",
			"This design is one of Pro's, shown to you locked: build with your own design, or go Pro for designs like it.").write(w)
		return
	case rd.Palette == nil:
		refused(http.StatusConflict, "design_not_current",
			"No palette is chosen for the new look yet: choose a palette, then one of the designs made in it.").write(w)
		return
	case m.CreatedAt.Before(rd.CreatedAt) || card.Palette != *rd.Palette:
		refused(http.StatusConflict, "design_not_current",
			"This design is not one of the new look's: build with one of the designs made in %s.", rd.Palette.Name).write(w)
		return
	}
	rd, err = rs.PickRedesignDesign(ctx, rd.ID, m.ID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		notFound.write(w)
		return
	case errors.Is(err, store.ErrConflict):
		refused(http.StatusConflict, "not_current", "This redesign is no longer open: choose from the newest cards.").write(w)
		return
	case err != nil:
		s.failed(w, "a design could not be chosen", err)
		return
	}
	s.log.Info("redesign design chosen", "project", pr.ID, "redesign", rd.ID, "design", m.ID)
	writeJSON(w, http.StatusOK, map[string]any{"redesign": rd})
}

// choiceOf is the palette choice a choice message keeps.
func choiceOf(m store.Message) store.ChoiceCard {
	var c store.ChoiceCard
	_ = json.Unmarshal(m.Data, &c)
	return c
}

// openRedesignOf is the live project's open redesign, for the project's
// JSON: nil where there is none, or it could not be read.
func (s *Server) openRedesignOf(ctx context.Context, pr store.Project) *store.Redesign {
	_, rd, why, err := s.openRedesign(ctx, pr)
	if err != nil {
		s.log.Warn("the open redesign could not be read", "project", pr.ID, "error", err.Error())
	}
	if err != nil || why != nil {
		return nil
	}
	return &rd
}

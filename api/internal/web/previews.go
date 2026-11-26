package web

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/og-inframan/rak/api/internal/previews"
	"github.com/og-inframan/rak/api/internal/store"
)

// A project's Pro preview (store/previews.go, internal/previews): two designs
// by the Pro planner of a Free project whose first version is live, which
// "What Go Pro builds next" shows locked. It is made only when the customer
// asks for it there (POST), never by going live. It is read here, and each
// design's page is served as a design card's is; none is ever built with
// (designToBuild refuses one).

// ProPreviews makes Pro previews (internal/previews.Runner).
type ProPreviews interface {
	// CanMake says the project's preview can be made now: the web app
	// offers to make it only then.
	CanMake(ctx context.Context, p store.Project) (bool, error)
	// Make is the project's preview: one it has, or one claimed and made in
	// the background, answered while it is making. What holds it back is a
	// *previews.Refusal.
	Make(ctx context.Context, p store.Project) (store.ProPreview, error)
}

// previewDesignView is a design of a project's Pro preview, as the web app
// draws it: locked.
type previewDesignView struct {
	// Index is its place in the preview, from 0: its page is
	// /api/projects/{id}/pro-preview/designs/{index}.
	Index   int           `json:"index"`
	Name    string        `json:"name"`
	Idea    string        `json:"idea"`
	Palette store.Palette `json:"palette"`
	// Preview is store.PreviewPro, and Locked true: the design is shown, never
	// chosen or built with.
	Preview string `json:"preview"`
	Locked  bool   `json:"locked"`
	HasHTML bool   `json:"has_html"`
}

type previewView struct {
	// Status is making, ready or failed: one whose conversation was lost
	// reads as what it made (store.ProPreview.Shown).
	Status  store.PreviewStatus `json:"status"`
	Wanted  int                 `json:"wanted"`
	Palette store.Palette       `json:"palette"`
	Designs []previewDesignView `json:"designs"`
}

// handleProPreview is the project's Pro preview: {"preview": …, "can_make":
// …}, the preview null where it has none, and can_make whether the customer
// may ask for one now (POST). It makes nothing.
func (s *Server) handleProPreview(w http.ResponseWriter, r *http.Request) {
	p := projectOf(r)
	pv, err := s.store.ProPreviewOf(r.Context(), p.ID)
	if errors.Is(err, store.ErrNotFound) {
		can := false
		if s.cfg.ProPreviews != nil {
			if can, err = s.cfg.ProPreviews.CanMake(r.Context(), p); err != nil {
				s.failed(w, "whether a project's Pro preview can be made could not be read", err)
				return
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"preview": nil, "can_make": can})
		return
	}
	if err != nil {
		s.failed(w, "a project's Pro preview could not be read", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"preview": s.previewOf(pv), "can_make": false})
}

// handleMakeProPreview makes the project's Pro preview, which its customer
// asked for: {"preview": …} as GET answers it, making while its designs are
// drawn, the web app polling GET for them. A project that has one is
// answered it as it is; one that cannot have one now, 409 with the reason's
// code.
func (s *Server) handleMakeProPreview(w http.ResponseWriter, r *http.Request) {
	if s.cfg.ProPreviews == nil {
		writeError(w, http.StatusConflict, previews.RefusedFull.Code, previews.RefusedFull.Message)
		return
	}
	pv, err := s.cfg.ProPreviews.Make(r.Context(), projectOf(r))
	var no *previews.Refusal
	if errors.As(err, &no) {
		writeError(w, http.StatusConflict, no.Code, no.Message)
		return
	}
	if err != nil {
		s.failed(w, "a project's Pro preview could not be made", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"preview": s.previewOf(pv), "can_make": false})
}

// previewOf is a preview as the web app draws it: its designs locked.
func (s *Server) previewOf(pv store.ProPreview) previewView {
	view := previewView{Status: pv.Shown(s.cfg.Now(), store.PreviewStale), Wanted: pv.Wanted, Palette: pv.Palette,
		Designs: make([]previewDesignView, 0, len(pv.Designs))}
	for i, d := range pv.Designs {
		view.Designs = append(view.Designs, previewDesignView{Index: i, Name: d.Name, Idea: d.Idea, Palette: d.Palette,
			Preview: store.PreviewPro, Locked: true, HasHTML: d.HasHTML})
	}
	return view
}

// handleProPreviewDesign is a design of the project's Pro preview, for the
// web app's frame: served as a design card's page is (writeDesignPage).
func (s *Server) handleProPreviewDesign(w http.ResponseWriter, r *http.Request) {
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil || n < 0 {
		writeError(w, http.StatusNotFound, "design_not_found", "This project has no such design.")
		return
	}
	page, err := s.store.ProPreviewDesignHTML(r.Context(), projectOf(r).ID, n)
	if errors.Is(err, store.ErrNotFound) || (err == nil && page == "") {
		writeError(w, http.StatusNotFound, "design_not_found", "This project has no such design.")
		return
	}
	if err != nil {
		s.failed(w, "a Pro preview's design could not be read", err)
		return
	}
	writeDesignPage(w, r, page)
}

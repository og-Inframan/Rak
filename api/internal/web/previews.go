package web

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/og-inframan/rak/api/internal/store"
)

// A project's Pro preview (store/previews.go, internal/previews): two designs
// by the Pro planner, made once a Free project's first version is live, which
// "What Go Pro builds next" shows locked. They are read here, and each
// design's page is served as a design card's is; none is ever built with
// (designToBuild refuses one).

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

// handleProPreview is the project's Pro preview: {"preview": …}, null where
// it has none.
func (s *Server) handleProPreview(w http.ResponseWriter, r *http.Request) {
	pv, err := s.store.ProPreviewOf(r.Context(), projectOf(r).ID)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusOK, map[string]any{"preview": nil})
		return
	}
	if err != nil {
		s.failed(w, "a project's Pro preview could not be read", err)
		return
	}
	view := previewView{Status: pv.Shown(s.cfg.Now(), store.PreviewStale), Wanted: pv.Wanted, Palette: pv.Palette,
		Designs: make([]previewDesignView, 0, len(pv.Designs))}
	for i, d := range pv.Designs {
		view.Designs = append(view.Designs, previewDesignView{Index: i, Name: d.Name, Idea: d.Idea, Palette: d.Palette,
			Preview: store.PreviewPro, Locked: true, HasHTML: d.HasHTML})
	}
	writeJSON(w, http.StatusOK, map[string]any{"preview": view})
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

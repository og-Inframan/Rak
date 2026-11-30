package web

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/og-inframan/rak/api/internal/auth"
	"github.com/og-inframan/rak/api/internal/store"
)

// A project's versions and going back to one (store/versions.go): the
// project page's Versions card. Every plan has it: a going back runs no
// builder and costs no credits.

// versionView is a version as the project page shows it.
type versionView struct {
	ID     string            `json:"id"`
	Title  string            `json:"title"`
	Kind   store.VersionKind `json:"kind"`
	LiveAt time.Time         `json:"live_at"`
	// Live is the version the app is now; Undone one a going back undid,
	// UndoneAt when.
	Live     bool       `json:"live"`
	Undone   bool       `json:"undone"`
	UndoneAt *time.Time `json:"undone_at,omitempty"`
	// Restores is, for a going back, the title of the version it put back.
	Restores string `json:"restores,omitempty"`
	// CanGoBack says the customer may go back to it now; WhyNot why not,
	// where it is an earlier version that cannot.
	CanGoBack bool   `json:"can_go_back"`
	WhyNot    string `json:"why_not,omitempty"`
}

// restoreView is a going back as the page shows it.
type restoreView struct {
	ID         string              `json:"id"`
	Status     store.RestoreStatus `json:"status"`
	VersionID  string              `json:"version_id"`
	To         string              `json:"to"`
	BuildID    string              `json:"build_id"`
	Error      string              `json:"error,omitempty"`
	CreatedAt  time.Time           `json:"created_at"`
	FinishedAt *time.Time          `json:"finished_at,omitempty"`
}

// waitBuildWords is why no version can be gone back to while a build runs.
const waitBuildWords = "RAK is working on your app now. You can go back once it is done."

func (s *Server) versionsStore(w http.ResponseWriter) (store.Versions, bool) {
	vs, ok := s.store.(store.Versions)
	if !ok {
		writeError(w, http.StatusNotImplemented, "no_versions", "RAK keeps no versions of apps here.")
		return nil, false
	}
	return vs, true
}

// handleVersions is the project's versions, newest first, each saying
// whether it can be gone back to now, and its newest going back.
func (s *Server) handleVersions(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	pr := projectOf(r)
	st, ok := s.versionsStore(w)
	if !ok {
		return
	}
	vs, err := st.VersionsOf(ctx, pr.ID)
	if err != nil {
		s.failed(w, "the versions could not be read", err)
		return
	}
	busy := false
	active, err := s.store.ActiveBuild(ctx, pr.ID)
	switch {
	case err == nil:
		busy = !isBackgroundBuild(active)
	case !errors.Is(err, store.ErrNotFound):
		s.failed(w, "the active build could not be read", err)
		return
	}
	var restore *restoreView
	latest, err := st.LatestRestore(ctx, pr.ID)
	switch {
	case err == nil:
		restore = &restoreView{ID: latest.ID, Status: latest.Status, VersionID: latest.VersionID, BuildID: latest.BuildID,
			Error: latest.Error, CreatedAt: latest.CreatedAt, FinishedAt: latest.FinishedAt}
	case !errors.Is(err, store.ErrNotFound):
		s.failed(w, "the going back could not be read", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"versions": versionViews(pr, vs, busy, restore), "restore": restore, "busy": busy})
}

// versionViews is vs as the page shows them; restore's title is filled in.
func versionViews(pr store.Project, vs []store.Version, busy bool, restore *restoreView) []versionView {
	live, _ := store.LiveVersion(vs)
	out := make([]versionView, 0, len(vs))
	for _, v := range vs {
		view := versionView{ID: v.ID, Title: v.Title, Kind: v.Kind, LiveAt: v.LiveAt, Live: v.ID == live.ID,
			Undone: v.Undone(), UndoneAt: v.UndoneAt}
		if v.Kind == store.VersionRestore {
			view.Restores = store.ContentOf(vs, v).Title
		}
		if restore != nil && restore.VersionID == v.ID {
			restore.To = store.ContentOf(vs, v).Title
		}
		if !view.Live {
			why := store.RestoreProblem(pr, vs, v)
			switch {
			case why == "" && busy:
				view.WhyNot = waitBuildWords
			case why == "":
				view.CanGoBack = true
			default:
				view.WhyNot = why
			}
		}
		out = append(out, view)
	}
	return out
}

// handleRestore is the customer's Go back to this version: a going back
// queued, which RAK's orchestrator runs as a build of its own.
func (s *Server) handleRestore(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	pr := projectOf(r)
	u, _ := auth.UserFrom(ctx)
	st, ok := s.versionsStore(w)
	if !ok {
		return
	}
	restore, build, err := st.QueueRestore(ctx, pr.ID, r.PathValue("versionId"), u.ID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "version_not_found", "This project has no such version.")
		return
	case errors.Is(err, store.ErrNotRestorable):
		why := strings.TrimSpace(strings.TrimPrefix(err.Error(), store.ErrNotRestorable.Error()+":"))
		writeError(w, http.StatusConflict, "not_restorable", why)
		return
	case errors.Is(err, store.ErrConflict):
		writeError(w, http.StatusConflict, "build_running", waitBuildWords)
		return
	case err != nil:
		s.failed(w, "a going back could not be queued", err)
		return
	}
	vs, err := st.VersionsOf(ctx, pr.ID)
	if err != nil {
		s.failed(w, "the versions could not be read", err)
		return
	}
	var to store.Version
	for _, v := range vs {
		if v.ID == restore.VersionID {
			to = store.ContentOf(vs, v)
		}
	}
	s.note(ctx, pr.ID, "Going back to an earlier version: "+to.Title+".")
	s.log.Info("going back queued", "project", pr.ID, "build", build.ID, "version", restore.VersionID, "user", u.ID)
	view := restoreView{ID: restore.ID, Status: restore.Status, VersionID: restore.VersionID, To: to.Title, BuildID: build.ID,
		CreatedAt: restore.CreatedAt}
	writeJSON(w, http.StatusAccepted, map[string]any{"restore": view, "build": build})
}

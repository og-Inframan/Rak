package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/og-inframan/rak/api/internal/store"
)

// The app's walkthrough (store/walkthrough.go): every screen of the app,
// how to reach it and what it does, with a picture of it, as RAK read it from
// the app's repository at its last go-live. The customer opens it from their
// project's page (its Walkthrough), and RAK's admin reads it in the admin
// console, where they can also have it made whole, or made again: one run of
// the project's builder that shoots every screen (store.BuildWalkthrough),
// for a reason kept in the audit log, RAK's to pay for. Only the project's
// owner, and RAK's admins, read its pictures.

func (s *Server) walkthroughRoutes(m *http.ServeMux) {
	user := s.auth.RequireUser
	m.Handle("GET /api/projects/{id}/walkthrough", user(s.ownProject(s.handleWalkthrough)))
	m.Handle("GET /api/projects/{id}/walkthrough/images/{imageId}", user(s.ownProject(s.handleWalkthroughImage)))
}

// adminWalkthroughRoutes are the admin console's routes of a project's
// walkthrough.
func (s *Server) adminWalkthroughRoutes(m *http.ServeMux) {
	m.Handle("GET /api/admin/projects/{projectId}/walkthrough", s.admin(s.adminProject(s.handleAdminWalkthrough)))
	m.Handle("POST /api/admin/projects/{projectId}/walkthrough", s.admin(s.adminProject(s.handleAdminWalkthroughRun)))
	m.Handle("GET /api/admin/projects/{projectId}/walkthrough/images/{imageId}", s.admin(s.adminProject(s.handleWalkthroughImage)))
}

// walkthroughView is a walkthrough as the web app shows it: its sections,
// each with its screens in order.
type walkthroughView struct {
	Version   int                      `json:"version"`
	CommitSHA string                   `json:"commit_sha"`
	CreatedAt time.Time                `json:"created_at"`
	Screens   int                      `json:"screens"`
	Sections  []walkthroughSectionView `json:"sections"`
}

type walkthroughSectionView struct {
	ID      string                  `json:"id"`
	Title   string                  `json:"title"`
	App     string                  `json:"app,omitempty"`
	Start   string                  `json:"start,omitempty"`
	Screens []walkthroughScreenView `json:"screens"`
}

type walkthroughScreenView struct {
	ID      string   `json:"id"`
	Title   string   `json:"title"`
	Say     string   `json:"say"`
	How     []string `json:"how"`
	URLPath string   `json:"url_path,omitempty"`
	Role    string   `json:"role,omitempty"`
	// ImageURL and ThumbURL are its picture's, "" for a screen with none.
	ImageURL string `json:"image_url,omitempty"`
	ThumbURL string `json:"thumb_url,omitempty"`
}

// viewOfWalkthrough is w as the web app shows it, its pictures at base
// (the route that serves them: the customer's, or the admin console's).
func viewOfWalkthrough(w store.Walkthrough, base string) walkthroughView {
	v := walkthroughView{Version: w.Version, CommitSHA: w.CommitSHA, CreatedAt: w.CreatedAt, Screens: len(w.Manifest.Screens),
		Sections: make([]walkthroughSectionView, 0, len(w.Manifest.Sections))}
	at := map[string]int{}
	for _, sec := range w.Manifest.Sections {
		at[sec.ID] = len(v.Sections)
		v.Sections = append(v.Sections, walkthroughSectionView{ID: sec.ID, Title: sec.Title, App: sec.App, Start: sec.Start,
			Screens: []walkthroughScreenView{}})
	}
	for _, sc := range w.Manifest.Screens {
		i, ok := at[sc.Section]
		if !ok {
			continue
		}
		how := sc.How
		if how == nil {
			how = []string{}
		}
		sv := walkthroughScreenView{ID: sc.ID, Title: sc.Title, Say: sc.Say, How: how, URLPath: sc.URLPath, Role: sc.Role}
		if sc.ImageID > 0 {
			sv.ImageURL = base + "/walkthrough/images/" + strconv.FormatInt(sc.ImageID, 10)
			sv.ThumbURL = sv.ImageURL + "?size=thumb"
		}
		v.Sections[i].Screens = append(v.Sections[i].Screens, sv)
	}
	return v
}

// walkthroughStore is the store's walkthroughs, nil where it keeps none.
func (s *Server) walkthroughStore() store.Walkthroughs {
	ws, _ := s.store.(store.Walkthroughs)
	return ws
}

// latestWalkthrough is the project's walkthrough as the web app shows it,
// its pictures at base; nil for none.
func (s *Server) latestWalkthrough(ctx context.Context, projectID, base string) (*walkthroughView, error) {
	ws := s.walkthroughStore()
	if ws == nil {
		return nil, nil
	}
	w, err := ws.LatestWalkthrough(ctx, projectID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	v := viewOfWalkthrough(w, base)
	return &v, nil
}

// handleWalkthrough is the project's walkthrough: {walkthrough}, null where
// it has none yet (it comes with the app's next change).
func (s *Server) handleWalkthrough(w http.ResponseWriter, r *http.Request) {
	pr := projectOf(r)
	v, err := s.latestWalkthrough(r.Context(), pr.ID, "/api/projects/"+pr.ID)
	if err != nil {
		s.failed(w, "the project's walkthrough could not be read", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"walkthrough": v})
}

// handleWalkthroughImage is one of the walkthrough's pictures (?size=thumb
// for its thumbnail): the project's owner's, or RAK's admins'.
func (s *Server) handleWalkthroughImage(w http.ResponseWriter, r *http.Request) {
	ws := s.walkthroughStore()
	id, err := strconv.ParseInt(r.PathValue("imageId"), 10, 64)
	if ws == nil || err != nil || id <= 0 {
		writeError(w, http.StatusNotFound, "image_not_found", "This project has no such picture.")
		return
	}
	img, err := ws.WalkthroughImage(r.Context(), projectOf(r).ID, id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "image_not_found", "This project has no such picture.")
		return
	}
	if err != nil {
		s.failed(w, "a walkthrough picture could not be read", err)
		return
	}
	data, kind := img.Data, img.ContentType
	if r.URL.Query().Get("size") == "thumb" {
		data, kind = img.Thumb, img.ThumbType
	}
	h := w.Header()
	h.Set("Content-Type", kind)
	h.Set("Content-Length", strconv.Itoa(len(data)))
	// A picture's ID is its bytes for good: kept by the reader's browser
	// alone.
	h.Set("Cache-Control", "private, max-age=31536000, immutable")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}

// ---- The admin console's ----

// adminWalkthroughRun is an admin's run of the builder that makes the
// walkthrough, as the console shows it: running, done, or failed with why.
type adminWalkthroughRun struct {
	BuildID    string            `json:"build_id"`
	State      string            `json:"state"` // running, done or failed
	Status     store.BuildStatus `json:"status"`
	Stage      store.BuildStage  `json:"stage"`
	Error      string            `json:"error,omitempty"`
	PRURL      string            `json:"pr_url,omitempty"`
	CostMicros int64             `json:"cost_micros"`
	CostPaise  int64             `json:"cost_paise"`
	CreatedAt  time.Time         `json:"created_at"`
	FinishedAt *time.Time        `json:"finished_at,omitempty"`
}

// The codes of a walkthrough run refused; each a 409.
const (
	walkthroughNotLive  = "not_live"
	walkthroughRunning  = "walkthrough_running"
	walkthroughBuilding = "build_running"
	walkthroughWaiting  = "change_waiting"
)

// newestWalkthroughRun is the project's newest walkthrough build, nil for
// none.
func (s *Server) newestWalkthroughRun(ctx context.Context, projectID string) (*adminWalkthroughRun, error) {
	builds, err := s.store.BuildsOf(ctx, projectID)
	if err != nil {
		return nil, err
	}
	var newest *store.Build
	for i := range builds {
		if builds[i].Kind == store.BuildWalkthrough && (newest == nil || builds[i].CreatedAt.After(newest.CreatedAt)) {
			newest = &builds[i]
		}
	}
	if newest == nil {
		return nil, nil
	}
	return s.adminWalkthroughRunOf(*newest), nil
}

func (s *Server) adminWalkthroughRunOf(b store.Build) *adminWalkthroughRun {
	v := &adminWalkthroughRun{BuildID: b.ID, Status: b.Status, Stage: b.Stage, Error: b.Error, PRURL: b.PRURL,
		CostMicros: b.CostMicros, CostPaise: costPaise(s.cfg.Rates, b.CostMicros), CreatedAt: b.CreatedAt, FinishedAt: b.FinishedAt}
	switch b.Status {
	case store.BuildQueued, store.BuildRunning:
		v.State = "running"
	case store.BuildSucceeded:
		v.State = "done"
	default:
		v.State = "failed"
		if v.Error == "" {
			v.Error = "It stopped without saying why."
		}
	}
	return v
}

// walkthroughRefusal is why a walkthrough run of the project cannot start
// now, nil where it can: the app is not live, or a build or a change of it
// runs or waits.
func (s *Server) walkthroughRefusal(ctx context.Context, pr store.Project) (*refusal, error) {
	if pr.LiveURL == "" || pr.RepoFullName == "" {
		return refused(http.StatusConflict, walkthroughNotLive,
			"The project has no live app yet: its walkthrough is made once it is live."), nil
	}
	active, err := s.store.ActiveBuild(ctx, pr.ID)
	switch {
	case err == nil && active.Kind == store.BuildWalkthrough:
		return refused(http.StatusConflict, walkthroughRunning, "A walkthrough run of this project is already going."), nil
	case err == nil:
		return refused(http.StatusConflict, walkthroughBuilding,
			"A build of this project runs now: make its walkthrough once it is done."), nil
	case !errors.Is(err, store.ErrNotFound):
		return nil, err
	}
	if _, err := s.store.NextAcceptedChange(ctx, pr.ID); err == nil {
		return refused(http.StatusConflict, walkthroughWaiting,
			"A change of this project waits to be built: make its walkthrough once it is done."), nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	return nil, nil
}

// handleAdminWalkthrough is the project's walkthrough as the admin console
// reads it: {walkthrough} (null for none), {run}, the newest walkthrough
// run (null for none), and {refusal}, why a run cannot start now (null
// where it can).
func (s *Server) handleAdminWalkthrough(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	pr := projectOf(r)
	v, err := s.latestWalkthrough(ctx, pr.ID, "/api/admin/projects/"+pr.ID)
	if err != nil {
		s.failed(w, "the project's walkthrough could not be read", err)
		return
	}
	run, err := s.newestWalkthroughRun(ctx, pr.ID)
	if err != nil {
		s.failed(w, "the project's builds could not be read", err)
		return
	}
	why, err := s.walkthroughRefusal(ctx, pr)
	if err != nil {
		s.failed(w, "the project's builds could not be read", err)
		return
	}
	out := map[string]any{"walkthrough": v, "run": run, "refusal": nil}
	if why != nil {
		out["refusal"] = map[string]string{"code": why.code, "message": why.message}
	}
	writeJSON(w, http.StatusOK, out)
}

// handleAdminWalkthroughRun starts a run of the project's builder that
// makes its whole walkthrough, or makes it again, for a reason: kept in the
// audit log with who asked, RAK's to pay for. Refused (409) while the app is
// not live, while a build or a walkthrough of it runs, or while a change
// waits.
func (s *Server) handleAdminWalkthroughRun(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	pr := projectOf(r)
	var body struct {
		Reason string `json:"reason"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	reason, ok := reasonOf(body.Reason)
	if !ok || utf8.RuneCountInString(reason) < 3 {
		writeError(w, http.StatusBadRequest, "reason_required",
			fmt.Sprintf("Say why you are making this app's walkthrough, in 3 to %d characters.", store.MaxAuditReason))
		return
	}
	why, err := s.walkthroughRefusal(ctx, pr)
	if err != nil {
		s.failed(w, "the project's builds could not be read", err)
		return
	}
	if why != nil {
		writeError(w, why.status, why.code, why.message)
		return
	}
	refresh := false
	if ws := s.walkthroughStore(); ws != nil {
		if _, err := ws.LatestWalkthrough(ctx, pr.ID); err == nil {
			refresh = true
		}
	}
	b, err := s.store.CreateBuild(ctx, store.Build{ProjectID: pr.ID, Kind: store.BuildWalkthrough})
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, walkthroughBuilding, "A build of this project runs now: make its walkthrough once it is done.")
		return
	}
	if err != nil {
		s.failed(w, "a walkthrough run could not be started", err)
		return
	}
	details, _ := json.Marshal(map[string]any{"build_id": b.ID, "refresh": refresh})
	s.auditAfter(ctx, store.AuditEntry{Action: "walkthrough.run", UserID: pr.UserID, ProjectID: pr.ID, Reason: reason, Details: details})
	s.log.Info("an admin asked for an app's walkthrough", "project", pr.ID, "build", b.ID, "refresh", refresh)
	writeJSON(w, http.StatusAccepted, map[string]any{"run": s.adminWalkthroughRunOf(b)})
}

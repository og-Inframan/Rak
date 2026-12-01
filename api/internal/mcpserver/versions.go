package mcpserver

import (
	"context"
	"errors"

	"github.com/og-inframan/rak/api/internal/store"
)

// stepUndone is the state of a change plan's step that went live and was
// then taken out by a going back to an earlier version.
const stepUndone = "undone"

// maxListedVersions is how many of the app's versions get_project lists.
const maxListedVersions = 12

// versionView is a version of the app as the planner reads it
// (store/versions.go): what went live, when, whether it is live now, and
// whether a going back undid it.
type versionView struct {
	Title  string `json:"title"`
	Kind   string `json:"kind"`
	LiveAt string `json:"live_at"`
	// Live is the version the app is now; Undone one a going back to an
	// earlier version took out of it (what it built is not in the app, its
	// data kept out of sight).
	Live   bool `json:"live,omitempty"`
	Undone bool `json:"undone,omitempty"`
}

// goingBackView is a going back to an earlier version under way.
type goingBackView struct {
	To    string `json:"to"`
	Since string `json:"since"`
	Note  string `json:"note"`
}

const goingBackNote = "The customer asked, on their project's page, to take the app back to this earlier version, and RAK " +
	"is doing it now: the versions after it will be undone. No change can be proposed until it is done, in a few minutes."

// addVersions adds the app's versions, and a going back under way, to
// get_project's answer; false where they could not be read. A store that
// keeps none adds nothing.
func (s *server) addVersions(ctx context.Context, projectID string, out map[string]any) bool {
	st, ok := s.store.(store.Versions)
	if !ok {
		return true
	}
	vs, err := st.VersionsOf(ctx, projectID)
	if err != nil {
		s.log.Error("mcp: the project's versions could not be read", "err", err)
		return false
	}
	if len(vs) > 0 {
		live, _ := store.LiveVersion(vs)
		views := make([]versionView, 0, min(len(vs), maxListedVersions))
		for _, v := range vs {
			if len(views) == maxListedVersions {
				break
			}
			views = append(views, versionView{Title: v.Title, Kind: string(v.Kind), LiveAt: v.LiveAt.UTC().Format("2006-01-02T15:04:05Z"),
				Live: v.ID == live.ID, Undone: v.Undone()})
		}
		out["versions"] = views
	}
	r, err := st.LatestRestore(ctx, projectID)
	switch {
	case errors.Is(err, store.ErrNotFound):
	case err != nil:
		s.log.Error("mcp: the project's going back could not be read", "err", err)
		return false
	case r.Status == store.RestoreRunning:
		to := ""
		for _, v := range vs {
			if v.ID == r.VersionID {
				to = store.ContentOf(vs, v).Title
			}
		}
		out["going_back"] = goingBackView{To: to, Since: r.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"), Note: goingBackNote}
	}
	return true
}

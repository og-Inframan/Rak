package orchestrator

import (
	"context"
	"fmt"
	"strings"

	"github.com/og-inframan/rak/api/internal/store"
)

// Versions (store/versions.go): each time a build puts something of the app
// live (a step, a change's step, a fix of one, the move onto the engine),
// the orchestrator keeps it as a version, with the commit and the release
// that serve it, so its customer can go back to it (restore.go). A version
// is kept once by its commit, so a stage begun again keeps none twice.

// versions is the store's versions, or nil where it keeps none.
func (w *work) versions() store.Versions {
	v, _ := w.e.store.(store.Versions)
	return v
}

// recordVersion keeps what the build put live now, its merge released as
// w.b.Revision: kind and title worked out from the build (a step of the
// spec, or of a change). Nothing is kept for a store that keeps no
// versions, or a build that merged nothing.
func (w *work) recordVersion(ctx context.Context) error {
	vs := w.versions()
	if vs == nil || w.b.MergedSHA == "" {
		return nil
	}
	v := store.Version{ProjectID: w.p.ID, BuildID: w.b.ID, Commit: w.b.MergedSHA, Revision: w.b.Revision,
		Backend: w.p.Backend, LiveAt: w.now()}
	switch {
	case w.moving():
		v.Kind, v.Title, v.Backend = store.VersionMove, store.MoveTitle, store.BackendEngine
	default:
		c, k, err := w.noticeChange(ctx)
		if err != nil {
			return err
		}
		if c != nil {
			v.Kind, v.ChangeID, v.ChangeStep, v.Title = store.VersionChange, c.ID, max(k, 1), store.ChangeStepTitle(*c, max(k, 1))
			break
		}
		sp, err := w.spec(ctx)
		if err != nil {
			return err
		}
		n := max(stepOf(w.b), 1)
		v.Kind, v.SpecID, v.Step, v.Title = store.VersionStep, sp.ID, n, store.SpecStepTitle(sp, n)
	}
	if _, err := vs.AddVersion(ctx, v); err != nil {
		return fmt.Errorf("keep the version that went live: %w", err)
	}
	return nil
}

// goneBackMarkdown is what CHANGES.md says of the times the app was taken
// back to an earlier version, oldest first: each going back, and what it
// undid. pending is a going back being made now, not kept yet: its target
// and what it undoes.
func (w *work) goneBackMarkdown(ctx context.Context) (string, error) {
	st := w.versions()
	if st == nil {
		return "", nil
	}
	vs, err := st.VersionsOf(ctx, w.b.ProjectID)
	if err != nil {
		return "", err
	}
	var md strings.Builder
	// Oldest first.
	for i := len(vs) - 1; i >= 0; i-- {
		back := vs[i]
		if back.Kind != store.VersionRestore {
			continue
		}
		target := store.ContentOf(vs, back)
		var undid []string
		for _, u := range vs {
			if u.UndoneBy == back.ID {
				undid = append(undid, u.Title)
			}
		}
		writeGoneBack(&md, back.LiveAt.UTC().Format("2006-01-02"), target.Title, undid)
	}
	if p := w.pendingBack; p != nil {
		var undid []string
		for _, u := range p.undoes {
			undid = append(undid, u.Title)
		}
		writeGoneBack(&md, w.now().UTC().Format("2006-01-02"), p.target.Title, undid)
	}
	return md.String(), nil
}

func writeGoneBack(md *strings.Builder, date, target string, undid []string) {
	fmt.Fprintf(md, "\n## %s: Went back to an earlier version\n\nThe owner took the app back to %q. ", date, target)
	if len(undid) == 0 {
		md.WriteString("Nothing came after it.\n")
		return
	}
	md.WriteString("What came after it is no longer in the app (its data is kept, out of sight), so build on the app as it is now:\n\n")
	for _, t := range undid {
		fmt.Fprintf(md, "- %s\n", t)
	}
}

// undoneLine is what CHANGES.md says under a change a going back undid.
func undoneLine(c store.ChangeRequest) string {
	if c.UndoneFrom <= 0 {
		return ""
	}
	date := ""
	if c.UndoneAt != nil {
		date = " on " + c.UndoneAt.UTC().Format("2006-01-02")
	}
	if c.UndoneFrom <= 1 || c.StepCount() <= 1 {
		return fmt.Sprintf("\n_Undone%s: the owner went back to an earlier version, so none of this change is in the app now._\n", date)
	}
	return fmt.Sprintf("\n_Undone%s from step %d: the owner went back to an earlier version, so step %d and after are not in the app now._\n",
		date, c.UndoneFrom, c.UndoneFrom)
}

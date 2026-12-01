package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/og-inframan/rak/api/internal/inframan"
	"github.com/og-inframan/rak/api/internal/store"
	"github.com/og-inframan/rak/api/internal/template"
)

// Going back to an earlier version (store/versions.go): a build of its own
// (store.BuildRestore), which runs no agent and costs no credits, so nothing
// else of the project builds meanwhile. Its stages:
//
//   - repo: the version checked, and the app's visitors given the release
//     that served it, at once, where the platform can (inframan.Traffic):
//     the release stays fixed while the next one is made;
//   - merge: main made the version's code again in one commit on top of it
//     (Restorer), every file as the version's commit has it but those RAK
//     keeps current (restoreKeep), which stay as they are, CHANGES.md,
//     which says what was undone, and app.yaml's payments switch, as main
//     has it now (keepPaymentsSwitch); nothing of the history is rewritten;
//   - release: the push released as any merge is;
//   - smoke: the visitors given the newest release again (mode latest), so
//     the releases after it serve as they come, and the app asked as after
//     any build;
//   - done: the going back kept (store.CompleteRestore: its version, and the
//     versions and changes after the one gone back to marked undone), and
//     the customer told.
//
// One that fails puts everything back as it was: the visitors on the newest
// release again, and main's commit reverted where it was made. The app's
// data is never touched: rak-engine keeps a collection or a field that
// app.yaml no longer declares, its rows and all (engine/store/pg/migrate.go),
// so what a later version added is out of sight, not gone, and comes back
// with it if it is built again.

// Restorer is a GitHub that makes a branch a commit's files again, but for
// the paths it keeps (githubapp.App.RestoreFiles).
type Restorer interface {
	RestoreFiles(ctx context.Context, repo, branch, from string, keep []string, files map[string][]byte, message string) (sha string, changed bool, err error)
}

// restoring says the build takes the app back to an earlier version.
func (w *work) restoring() bool { return w.b.Kind == store.BuildRestore }

// pendingBack is the going back being committed: the version gone back to,
// and what it undoes, for CHANGES.md.
type pendingBack struct {
	target store.Version
	undoes []store.Version
}

// undoneChange is c as the going back being made leaves it: undone from the
// lowest step of it that it undoes, where that is lower than c says.
func (p *pendingBack) undoneChange(c store.ChangeRequest) store.ChangeRequest {
	if p == nil {
		return c
	}
	for _, u := range p.undoes {
		if u.ChangeID != c.ID {
			continue
		}
		if k := max(u.ChangeStep, 1); c.UndoneFrom == 0 || k < c.UndoneFrom {
			c.UndoneFrom = k
		}
	}
	return c
}

// restoreKeep is the files a going back leaves as they are: those RAK keeps
// current in the repository, which are no version's. inframan.yaml (the
// app's database, its plan's shape, RAK Kit's settings, its apps'
// addresses, the builders' instructions), .rak/ (the builders' tools,
// guides and skills, the engine's format, the list of the owner's images),
// RAK's record of the plan and the changes, the files of the project's
// apps and of their own domains (which inframan.yaml routes, and which the
// frontend reads to tell the apps apart), the Android app's link, the
// images the owner gave in the chat
// (assets.go: each is committed once, so one taken out would never come
// back while .rak/uploads.md still lists it), and an engine app's
// Dockerfile (the engine's image, pinned).
func restoreKeep(p store.Project) []string {
	keep := []string{
		shapeFile, ".rak/",
		"SPEC.md", "DESIGN.md", "design/", "CHANGES.md",
		template.AppsJSONFile, template.AppsJSFile, template.DomainsJSONFile,
		androidAssetLinks,
		store.AssetDir + "/",
	}
	if p.Backend == store.BackendEngine {
		keep = append(keep, template.DockerfilePath)
	}
	return keep
}

// androidAssetLinks is the file that says an Android app is the site's own
// (android.AssetLinksPath), which RAK writes as an Android app is made.
const androidAssetLinks = "frontend/public/.well-known/assetlinks.json"

// The events a going back's stages write, which a stage begun again reads.
const (
	restoreTrafficMoved = "Moved your app's visitors to the earlier version's release."
	restoreTrafficBack  = "Visitors are on the newest release again."
)

// restoreOf is the going back the build runs, and its versions: the one gone
// back to, and every one of the project's.
func (w *work) restoreOf(ctx context.Context) (store.Restore, store.Version, []store.Version, error) {
	st := w.versions()
	if st == nil {
		return store.Restore{}, store.Version{}, nil, fail("RAK's store keeps no versions, so it cannot go back to one.")
	}
	r, err := st.RestoreOfBuild(ctx, w.b.ID)
	if errors.Is(err, store.ErrNotFound) {
		return store.Restore{}, store.Version{}, nil, fail("This build is no going back the customer asked for.")
	}
	if err != nil {
		return store.Restore{}, store.Version{}, nil, err
	}
	vs, err := st.VersionsOf(ctx, w.b.ProjectID)
	if err != nil {
		return store.Restore{}, store.Version{}, nil, err
	}
	for _, v := range vs {
		if v.ID == r.VersionID {
			return r, v, vs, nil
		}
	}
	return store.Restore{}, store.Version{}, nil, fail("The version to go back to is gone.")
}

// restoreSource is the commit whose files the going back puts back, and the
// release that served it: the version's own, or for a version kept before
// versions were, the release that served the app as it went live.
func (w *work) restoreSource(ctx context.Context, target store.Version, vs []store.Version) (commit string, revision int, err error) {
	v := store.ContentOf(vs, target)
	if v.Commit == "" {
		v = target
	}
	if v.Commit != "" {
		return v.Commit, v.Revision, nil
	}
	rels, err := w.e.infra.Releases(ctx, w.p.AppID)
	if err != nil {
		if permanent(err) {
			return "", 0, fail("Inframan could not read the app's releases: %s.", cause(err))
		}
		return "", 0, err
	}
	var best inframan.Release
	for _, r := range rels {
		if r.Status == "succeeded" && r.Commit != "" && !r.CreatedAt.After(target.LiveAt) && r.Revision > best.Revision {
			best = r
		}
	}
	if best.Commit == "" {
		return "", 0, fail("RAK did not keep which commit this version was, and Inframan's releases do not go back that far.")
	}
	return best.Commit, best.Revision, nil
}

// restorePrepare checks the version can be gone back to, and gives the app's
// visitors the release that served it, at once.
func (w *work) restorePrepare(ctx context.Context) error {
	_, target, vs, err := w.restoreOf(ctx)
	if err != nil {
		return err
	}
	if why := store.RestoreProblem(w.p, vs, target); why != "" {
		return fail("%s", why)
	}
	if _, ok := w.e.github.(Restorer); !ok {
		return fail("RAK cannot go back to an earlier version here: it cannot write the repository so.")
	}
	commit, revision, err := w.restoreSource(ctx, target, vs)
	if err != nil {
		return err
	}
	if err := w.event(ctx, "Taking the app back to %s (%s).", inQuotes(target.Title), short(commit)); err != nil {
		return err
	}
	if err := w.serveEarlier(ctx, target, revision); err != nil {
		return err
	}
	return w.advance(ctx, store.StageMerge)
}

// serveEarlier gives the app's visitors the release that served the version,
// where the platform can: the newest release that deployed at or before
// revision (one Inframan found unchanged deployed nothing of its own). One
// it cannot is no failure: the release of the going back's commit serves it
// as any push does.
func (w *work) serveEarlier(ctx context.Context, target store.Version, revision int) error {
	tr, ok := w.e.infra.(inframan.Traffic)
	if !ok {
		return nil
	}
	var revs []inframan.Revision
	refused, err := w.try(ctx, func() error {
		var err error
		revs, err = tr.Revisions(ctx, w.p.AppID)
		return err
	})
	if err != nil {
		return err
	}
	if refused != nil {
		return w.event(ctx, "Inframan could not read the app's releases (%s): the app goes back with its next release.", cause(refused))
	}
	var pick *inframan.Revision
	for i := range revs {
		r := revs[i]
		if !r.Routable() {
			continue
		}
		at := revision > 0 && r.Number <= revision
		if revision == 0 {
			at = !r.CreatedAt.After(target.LiveAt)
		}
		if at && (pick == nil || r.Number > pick.Number) {
			pick = &revs[i]
		}
	}
	if pick == nil {
		return w.event(ctx, "Inframan no longer has the release that served it: the app goes back with its next release.")
	}
	if pick.TrafficWeight == 100 {
		return nil // it serves already
	}
	refused, err = w.try(ctx, func() error { return tr.ServeRevision(ctx, w.p.AppID, pick.ID) })
	if err != nil {
		return err
	}
	if refused != nil {
		return w.event(ctx, "Inframan could not move the app's visitors at once (%s): the app goes back with its next release.", cause(refused))
	}
	return w.eventOnce(ctx, restoreTrafficMoved)
}

// trafficMoved says the going back gave the visitors an earlier release
// (restoreTrafficMoved), and they have not been given the newest again.
func (w *work) trafficMoved(ctx context.Context) (moved, back bool, err error) {
	events, err := w.e.store.BuildEvents(ctx, w.b.ID, 0)
	if err != nil {
		return false, false, err
	}
	for _, ev := range events {
		switch ev.Message {
		case restoreTrafficMoved:
			moved = true
		case restoreTrafficBack:
			back = true
		}
	}
	return moved, back, nil
}

// restoreMessage is the going back's commit's message.
func restoreMessage(target store.Version) string {
	return "RAK: back to " + inQuotes(target.Title)
}

// inQuotes is a title in quotes, cut where it is long.
func inQuotes(title string) string {
	if r := []rune(title); len(r) > 120 {
		title = string(r[:119]) + "…"
	}
	return "“" + title + "”"
}

// restoreCommit makes main the version's code again, in one new commit.
func (w *work) restoreCommit(ctx context.Context) error {
	r, target, vs, err := w.restoreOf(ctx)
	if err != nil {
		return err
	}
	commit, _, err := w.restoreSource(ctx, target, vs)
	if err != nil {
		return err
	}
	w.pendingBack = &pendingBack{target: store.ContentOf(vs, target), undoes: store.UndoneBy(vs, target, "")}
	defer func() { w.pendingBack = nil }()
	files, _, err := w.changesFile(ctx)
	if err != nil {
		return err
	}
	if err := w.keepPaymentsSwitch(ctx, commit, files); err != nil {
		return err
	}
	gh := w.e.github.(Restorer)
	var sha string
	var changed bool
	refused, err := w.try(ctx, func() error {
		var err error
		sha, changed, err = gh.RestoreFiles(ctx, w.p.RepoFullName, w.e.cfg.Branch, commit, restoreKeep(w.p), files, restoreMessage(target))
		return err
	})
	if refused != nil {
		return fail("RAK could not write the earlier version to the app's repository: %s.", cause(refused))
	}
	if err != nil {
		return err
	}
	if !changed {
		// main holds the code already: a version's own commit is no going
		// back's, and nothing is released for it.
		for _, v := range vs {
			if v.Commit != "" && strings.HasPrefix(sha, v.Commit) {
				sha = ""
				break
			}
		}
	}
	if sha == "" {
		if err := w.event(ctx, "The repository holds that version's code already."); err != nil {
			return err
		}
		return w.advance(ctx, store.StageSmoke)
	}
	if err := w.versions().SetRestoreCommit(ctx, r.ID, sha); err != nil {
		return err
	}
	w.b.MergedSHA = sha
	if err := w.event(ctx, "Made %s the earlier version's code again (%s); the files RAK keeps up to date stayed as they are.",
		w.e.cfg.Branch, short(sha)); err != nil {
		return err
	}
	return w.advance(ctx, store.StageRelease)
}

// keepPaymentsSwitch gives the earlier version's backend/app.yaml the
// payments switch main's has now (files, the going back's own, holds it
// where it differs). The switch, `payments: { provider: razorpay }`, is
// RAK's own edit of app.yaml as the owner connects their Razorpay account
// on the project page, and takes out as they disconnect
// (web/app_payments.go), never a version's: its keys stay in inframan.yaml,
// which a going back keeps, so the app takes payments after it exactly
// when RAK says it is connected.
func (w *work) keepPaymentsSwitch(ctx context.Context, commit string, files map[string][]byte) error {
	read := func(ref string) ([]byte, bool, error) {
		var raw []byte
		refused, err := w.try(ctx, func() error {
			var err error
			raw, err = w.e.github.File(ctx, w.p.RepoFullName, ref, template.AppYAMLPath)
			return err
		})
		switch {
		case refused != nil && isNotFound(refused):
			return nil, false, nil
		case refused != nil:
			return nil, false, fail("RAK could not read %s to keep the app's online payments: %s.", template.AppYAMLPath, cause(refused))
		case err != nil:
			return nil, false, err
		}
		return raw, true, nil
	}
	now, ok, err := read(w.e.cfg.Branch)
	if err != nil || !ok {
		return err // no app.yaml: no engine, and no payments to keep
	}
	then, ok, err := read(commit)
	if err != nil || !ok {
		return err
	}
	// RemovePaymentsSwitch changes app.yaml only where it has payments; one
	// it cannot read has none of RAK's, which writes it into a file it can.
	_, on, err := template.RemovePaymentsSwitch(now)
	on = on && err == nil
	if !on {
		// Off now: an earlier version's switch is taken out, where it can be.
		if out, changed, err := template.RemovePaymentsSwitch(then); err == nil && changed {
			files[template.AppYAMLPath] = out
		}
		return nil
	}
	out, changed, err := template.ApplyPaymentsSwitch(then)
	if err != nil {
		return fail("RAK could not keep the app's online payments on in the earlier version: %v", err)
	}
	if changed {
		files[template.AppYAMLPath] = out
	}
	return nil
}

// restoreServeLatest gives the visitors the newest release again, once the
// going back's own is out: the app's later releases then serve as they
// come.
func (w *work) restoreServeLatest(ctx context.Context) error {
	tr, ok := w.e.infra.(inframan.Traffic)
	if !ok {
		return nil
	}
	moved, back, err := w.trafficMoved(ctx)
	if err != nil || !moved || back {
		return err
	}
	refused, err := w.try(ctx, func() error { return tr.ServeLatest(ctx, w.p.AppID) })
	if err != nil {
		return err
	}
	if refused != nil {
		return fail("Inframan could not give the app's visitors its newest release again: %s.", cause(refused))
	}
	return w.eventOnce(ctx, restoreTrafficBack)
}

// restoreDone keeps the going back, marks what it undid, and tells the
// customer.
func (w *work) restoreDone(ctx context.Context) error {
	r, target, vs, err := w.restoreOf(ctx)
	if err != nil {
		return err
	}
	content := store.ContentOf(vs, target)
	_, made, err := w.versions().CompleteRestore(ctx, r.ID, store.Version{Revision: w.b.Revision, Backend: w.p.Backend,
		Commit: w.b.MergedSHA, LiveAt: w.now()})
	if err != nil {
		return err
	}
	live := w.p.LiveURL
	if app, err := w.e.infra.Application(ctx, w.p.AppID); err == nil {
		if host := webHost(app); host != "" {
			live = "https://" + host
		}
	}
	said := fmt.Sprintf("Your app is back to %s: %s. Anything saved by the features that came after it is kept, out of sight.",
		inQuotes(content.Title), live)
	if err := w.event(ctx, "%s", said); err != nil {
		return err
	}
	if err := w.updateProject(ctx, func(p *store.Project) {
		p.Error = ""
		if p.Status == store.ProjectChanging && made.ID != "" {
			p.Status = store.ProjectLive
		}
	}); err != nil {
		return err
	}
	t := w.now()
	w.b.Status, w.b.Error, w.b.FinishedAt = store.BuildSucceeded, "", &t
	notice := &noticeDraft{said: said}
	notice.card = store.NoticeCard{Event: store.NoticeRestored, BuildID: w.b.ID, BuildKind: w.b.Kind, URL: live}
	if err := w.finish(ctx, nil, notice); err != nil {
		return err
	}
	return errDone
}

// restoreFailed ends a going back that did not go live and puts the app as
// it was: its visitors on the newest release again, main's commit reverted
// where it was made, nothing marked undone.
func (w *work) restoreFailed(ctx context.Context, sentence string) error {
	r, target, _, rerr := w.restoreOf(ctx)
	if moved, back, err := w.trafficMoved(ctx); err == nil && moved && !back {
		if tr, ok := w.e.infra.(inframan.Traffic); ok {
			if err := tr.ServeLatest(ctx, w.p.AppID); err != nil {
				w.e.cfg.Log.Error("orchestrator: a going back that failed could not give the visitors the newest release again",
					"build", w.b.ID, "err", err)
			} else {
				_ = w.event(ctx, "%s", restoreTrafficBack)
			}
		}
	}
	said := sentence
	if w.b.MergedSHA != "" {
		said = strings.TrimSpace(said + " " + w.putBackRestore(ctx))
	}
	if err := w.event(ctx, "%s", said); err != nil {
		return err
	}
	if rerr == nil {
		if err := w.versions().FailRestore(ctx, r.ID, said); err != nil {
			return err
		}
	}
	t := w.now()
	w.b.Status, w.b.Error, w.b.FinishedAt = store.BuildFailed, said, &t
	what := "an earlier version"
	if rerr == nil {
		what = inQuotes(target.Title)
	}
	notice := &noticeDraft{said: fmt.Sprintf("RAK could not take your app back to %s: %s Your app is as it was.", what, strings.TrimSuffix(strings.TrimSpace(sentence), ".")+".")}
	notice.card = store.NoticeCard{Event: store.NoticeRestoreFailed, BuildID: w.b.ID, BuildKind: w.b.Kind, URL: w.p.LiveURL}
	return w.finish(ctx, nil, notice)
}

// restoreRevertMessage is the commit that undoes a going back that did not go
// live.
const restoreRevertMessage = "RAK: going back did not go live, so the app's code is as it was"

// putBackRestore reverts the going back's commit on main, in a sentence of
// what came of it.
func (w *work) putBackRestore(ctx context.Context) string {
	rv, ok := w.e.github.(Reverter)
	if !ok {
		return fmt.Sprintf("Revert %s on %s by hand before the app's next change: RAK cannot.", short(w.b.MergedSHA), w.e.cfg.Branch)
	}
	refused, err := w.try(ctx, func() error {
		_, err := rv.RevertHead(ctx, w.p.RepoFullName, w.e.cfg.Branch, w.b.MergedSHA, restoreRevertMessage)
		return err
	})
	if refused == nil && err == nil {
		return fmt.Sprintf("RAK put %s back as it was.", w.e.cfg.Branch)
	}
	if refused == nil {
		refused = err
	}
	w.e.cfg.Log.Error("orchestrator: a going back that failed could not be reverted", "build", w.b.ID, "commit", w.b.MergedSHA, "err", refused)
	return fmt.Sprintf("RAK could not put %s back (%s): revert %s by hand before the app's next change.",
		w.e.cfg.Branch, cause(refused), short(w.b.MergedSHA))
}

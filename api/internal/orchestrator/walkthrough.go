package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/og-inframan/rak/api/internal/buildtask"
	"github.com/og-inframan/rak/api/internal/githubapp"
	"github.com/og-inframan/rak/api/internal/inframan"
	"github.com/og-inframan/rak/api/internal/kit"
	"github.com/og-inframan/rak/api/internal/store"
)

// The app's walkthrough (store/walkthrough.go): every screen of the app,
// how to reach it and what it does, with a picture of it, which the builder
// keeps in the app's repository and brings up to date in each task's pull
// request. At each go-live RAK reads it at the merged commit and keeps it,
// a version each time it changed (syncWalkthrough), and the live note shows
// the way to what went live, screen by screen, from what the builder said
// of its task (published.where and .screens): where to find it, and each
// screen's way, words and picture (guideOf). Reading it never holds or
// fails a build: a walkthrough that is missing, or does not read, leaves the
// last good one in place, and the note is told as before.
//
// An admin can also ask for the whole walkthrough at once
// (store.BuildWalkthrough): one run of the project's builder, told to shoot
// every screen of every app, whose pull request changes .rak/walkthrough
// alone. RAK merges it and reads the walkthrough at the merge, releasing
// nothing (a .rak change is no file web builds from), and RAK pays for it.

// DirLister is a GitHub that lists a repository's folder
// (githubapp.App.Dir), naming each file's blob: a walkthrough's picture RAK
// keeps already is not read again.
type DirLister interface {
	Dir(ctx context.Context, repo, ref, path string) ([]githubapp.Entry, error)
}

// The limits of a walkthrough's read.
const (
	// walkthroughReadFor is how long a go-live gives it.
	walkthroughReadFor = 2 * time.Minute
	// walkthroughReadBytes is the most of its pictures one read takes from
	// GitHub: a screen past it is kept without one this time.
	walkthroughReadBytes = 48 << 20
	// walkthroughSide is the longest side a picture is kept at, and
	// walkthroughThumbSide its thumbnail's.
	walkthroughSide      = 1600
	walkthroughThumbSide = 480
)

// walkthroughMemory is what the pictures' decodes take at once.
var walkthroughMemory = kit.NewMemoryBudget(64 << 20)

// shooting says the build is an admin's walkthrough of the app.
func (w *work) shooting() bool { return w.b.Kind == store.BuildWalkthrough }

// walkthroughs is the store's walkthroughs, nil where it keeps none.
func (w *work) walkthroughs() store.Walkthroughs {
	ws, _ := w.e.store.(store.Walkthroughs)
	return ws
}

// syncWalkthrough reads the project's walkthrough at ref (the merged
// commit) and keeps it where it changed: the newest the project has after
// it, nil for none; why is what kept it from being read ("" where it was).
func (w *work) syncWalkthrough(ctx context.Context, ref string) (wt *store.Walkthrough, why string) {
	ws := w.walkthroughs()
	if ws == nil {
		return nil, "RAK's store keeps no walkthroughs"
	}
	latest := func() *store.Walkthrough {
		got, err := ws.LatestWalkthrough(ctx, w.p.ID)
		if err != nil {
			if !errors.Is(err, store.ErrNotFound) {
				w.e.cfg.Log.Warn("orchestrator: the project's walkthrough could not be read", "build", w.b.ID, "err", err)
			}
			return nil
		}
		return &got
	}
	if w.p.RepoFullName == "" || ref == "" {
		return latest(), "the app has no repository to read it from"
	}
	rctx, cancel := context.WithTimeout(ctx, walkthroughReadFor)
	defer cancel()
	log := w.e.cfg.Log.With("build", w.b.ID, "repository", w.p.RepoFullName, "ref", ref)
	raw, err := w.e.github.File(rctx, w.p.RepoFullName, ref, store.WalkthroughFile)
	if err != nil {
		why = fmt.Sprintf("%s could not be read: %s", store.WalkthroughFile, cause(err))
		if githubapp.StatusOf(err) == 404 {
			why = fmt.Sprintf("the repository has no %s", store.WalkthroughFile)
		}
		log.Info("orchestrator: no walkthrough read; the last one stays", "why", why)
		return latest(), why
	}
	m, err := store.ParseWalkthrough(raw)
	if err != nil {
		log.Warn("orchestrator: the walkthrough does not read; the last one stays", "err", err)
		return latest(), err.Error()
	}
	shots := w.walkthroughShots(rctx, ws, m, ref, log)
	saved, changed, err := ws.SaveWalkthrough(ctx, store.WalkthroughSave{ProjectID: w.p.ID, BuildID: w.b.ID, CommitSHA: ref,
		Manifest: m, Shots: shots})
	if err != nil {
		log.Warn("orchestrator: the walkthrough could not be kept; the last one stays", "err", err)
		return latest(), "it could not be kept: " + cause(err)
	}
	if changed {
		pictured := 0
		for _, sc := range saved.Manifest.Screens {
			if sc.ImageID > 0 {
				pictured++
			}
		}
		if err := w.event(ctx, "Kept the app's walkthrough, version %d: %d screens, %d with a picture.", saved.Version,
			len(saved.Manifest.Screens), pictured); err != nil {
			log.Warn("orchestrator: the walkthrough's event could not be kept", "err", err)
		}
	}
	return &saved, ""
}

// walkthroughShots are m's screens' pictures at ref, by screen: each one the
// project keeps already by its blob, and the rest read from GitHub and
// written again. A screen whose picture is not there, or does not read, is
// kept without one.
func (w *work) walkthroughShots(ctx context.Context, ws store.Walkthroughs, m store.WalkthroughManifest, ref string, log interface {
	Warn(msg string, args ...any)
}) map[string]store.WalkthroughShot {
	shots := map[string]store.WalkthroughShot{}
	// The folder's blobs, where GitHub lists them: a picture RAK has is
	// never read again.
	var blobs map[string]githubapp.Entry
	if d, ok := w.e.github.(DirLister); ok {
		entries, err := d.Dir(ctx, w.p.RepoFullName, ref, store.WalkthroughDir)
		if err == nil {
			blobs = map[string]githubapp.Entry{}
			for _, e := range entries {
				if e.Type == "file" {
					blobs[e.Path] = e
				}
			}
		} else {
			log.Warn("orchestrator: the walkthrough's folder could not be listed; its pictures are read one by one", "err", cause(err))
		}
	}
	var have map[string]int64
	if blobs != nil {
		list := make([]string, 0, len(blobs))
		for _, e := range blobs {
			list = append(list, e.SHA)
		}
		var err error
		if have, err = ws.WalkthroughImageIDs(ctx, w.p.ID, list); err != nil {
			log.Warn("orchestrator: the walkthrough's pictures kept could not be read", "err", err)
			have = nil
		}
	}
	read := 0
	for _, sc := range m.Screens {
		if blobs != nil {
			e, ok := blobs[sc.Shot]
			switch {
			case !ok:
				log.Warn("orchestrator: a walkthrough screen has no picture", "screen", sc.ID, "shot", sc.Shot)
				continue
			case e.Size > store.MaxWalkthroughShot:
				log.Warn("orchestrator: a walkthrough screen's picture is too large", "screen", sc.ID, "bytes", e.Size)
				continue
			}
			if _, ok := have[e.SHA]; ok {
				shots[sc.ID] = store.WalkthroughShot{BlobSHA: e.SHA}
				continue
			}
		}
		if read >= walkthroughReadBytes {
			log.Warn("orchestrator: the walkthrough's pictures read reached their limit", "screen", sc.ID)
			continue
		}
		raw, err := w.e.github.File(ctx, w.p.RepoFullName, ref, sc.Shot)
		if err != nil {
			log.Warn("orchestrator: a walkthrough screen's picture could not be read", "screen", sc.ID, "err", cause(err))
			continue
		}
		read += len(raw)
		blob := githubapp.BlobSHA(raw)
		if blobs == nil {
			ids, err := ws.WalkthroughImageIDs(ctx, w.p.ID, []string{blob})
			if err == nil {
				if _, ok := ids[blob]; ok {
					shots[sc.ID] = store.WalkthroughShot{BlobSHA: blob}
					continue
				}
			}
		}
		img, err := walkthroughPicture(ctx, raw)
		if err != nil {
			log.Warn("orchestrator: a walkthrough screen's picture does not read", "screen", sc.ID, "err", err)
			continue
		}
		shots[sc.ID] = store.WalkthroughShot{BlobSHA: blob, Image: &img}
	}
	return shots
}

// walkthroughPicture is a screen's PNG written again, as the chat's images
// are: nothing of its file but its pixels, at walkthroughSide at most, with a
// thumbnail.
func walkthroughPicture(ctx context.Context, src []byte) (store.WalkthroughImage, error) {
	limits := kit.PictureLimits{MaxSide: walkthroughSide, Memory: walkthroughMemory}
	pic, err := kit.ReadPicture(ctx, src, limits)
	if err != nil {
		return store.WalkthroughImage{}, err
	}
	limits.MaxSide = walkthroughThumbSide
	thumb, err := kit.ReadPicture(ctx, pic.Data, limits)
	if err != nil {
		return store.WalkthroughImage{}, err
	}
	return store.WalkthroughImage{ContentType: pic.ContentType, Width: pic.Width, Height: pic.Height, Data: pic.Data,
		Thumb: thumb.Data, ThumbType: thumb.ContentType}, nil
}

// publishedWhere is where the builder said the build's task's change is
// found, and the screens on the way to it (rak_next_task's published.where
// and .screens), read again: RAK's MCP server writes them while the build
// runs. None where it said none, or of another task.
func (w *work) publishedWhere(ctx context.Context) (string, []string) {
	got, err := w.e.store.Build(ctx, w.b.ID)
	if err != nil {
		w.e.cfg.Log.Warn("orchestrator: where the change is could not be read", "build", w.b.ID, "err", err)
		return "", nil
	}
	if got.PublishedSeq <= 0 || got.PublishedSeq != w.b.ReportSeq() {
		return "", nil
	}
	return got.PublishedWhere, got.PublishedScreens
}

// guide is what a live note says of where to find what went live: its
// where ("Where to find it: …."), and the screens on the way to it, as the
// walkthrough has them.
type guide struct {
	where   string
	line    string
	screens []store.NoticeScreen
	words   string
	version int
}

// guideOf is the guide of where and the screens ids, of walkthrough wt
// (nil for none: where alone). A screen the walkthrough does not have is
// left out; where the builder said no where, the screens' titles say it.
func guideOf(where string, ids []string, wt *store.Walkthrough) guide {
	g := guide{where: strings.TrimRight(strings.TrimSpace(where), ".")}
	if wt != nil {
		var prev []string
		for _, id := range ids {
			sc, ok := wt.Manifest.Screen(id)
			if !ok {
				continue
			}
			section := ""
			if s, ok := wt.Manifest.Section(sc.Section); ok {
				section = s.Title
			}
			g.screens = append(g.screens, store.NoticeScreen{ID: sc.ID, Title: sc.Title, How: howFrom(prev, sc.How),
				Say: sc.Say, Section: section, ImageID: sc.ImageID})
			prev = sc.How
		}
		if len(g.screens) > 0 {
			g.version = wt.Version
		}
	}
	if g.where == "" && len(g.screens) > 0 {
		titles := make([]string, 0, len(g.screens))
		for _, sc := range g.screens {
			titles = append(titles, sc.Title)
		}
		g.where = strings.Join(titles, " → ")
	}
	if g.where != "" {
		g.line = fmt.Sprintf("Where to find it: %s.", g.where)
	}
	var b strings.Builder
	for i, sc := range g.screens {
		if i > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "%d. %s: %s. %s", i+1, sc.Title, strings.TrimRight(strings.Join(sc.How, " → "), "."), sentence(sc.Say))
	}
	g.words = b.String()
	return g
}

// howFrom is the way to a screen whose way from its section's start is how,
// from the screen before it (whose way was prev): the steps after prev's
// where how begins with them, else how whole.
func howFrom(prev, how []string) []string {
	if len(prev) == 0 || len(how) <= len(prev) {
		return how
	}
	for i := range prev {
		if !strings.EqualFold(prev[i], how[i]) {
			return how
		}
	}
	return how[len(prev):]
}

// withGuide is the draft with the guide of what went live: its line after
// the address's sentence, its screens on the card, and their words after
// everything the note says.
func (d *noticeDraft) withGuide(g guide) {
	if g.line == "" && len(g.screens) == 0 {
		return
	}
	if g.line != "" {
		d.said = strings.TrimSpace(d.said + " " + g.line)
	}
	d.card.Where, d.card.Screens, d.card.Guide, d.card.Walkthrough = g.where, g.screens, g.words, g.version
}

// liveGuide is the guide of the build's task gone live: the walkthrough
// read at the merge, and what the builder said of the task.
func (w *work) liveGuide(ctx context.Context) guide {
	where, ids := w.publishedWhere(ctx)
	wt, _ := w.syncWalkthrough(ctx, w.b.MergedSHA)
	if where == "" && len(ids) == 0 {
		return guide{}
	}
	return guideOf(where, ids, wt)
}

// The admin's walkthrough build.

// walkthroughNote is the line the customer reads in the chat once RAK's
// admin made their app's walkthrough.
const walkthroughNote = "RAK made a walkthrough of your app: see Walkthrough."

// walkthroughNoted is the build's event that the note was kept: a done
// stage begun again keeps it once.
const walkthroughNoted = "Told the owner in the chat that their walkthrough is there."

// walkthroughPullRequest checks the walkthrough's pull request changes
// .rak/walkthrough alone: it is merged without a release, so a change of
// anything that runs would wait for the app's next one.
func walkthroughPullRequest(files []string) error {
	var other []string
	for _, f := range files {
		if f == store.WalkthroughFile || strings.HasPrefix(f, store.WalkthroughDir+"/") {
			continue
		}
		other = append(other, f)
	}
	if len(other) == 0 {
		return nil
	}
	if len(other) > 5 {
		other = append(other[:5], fmt.Sprintf("%d more", len(other)-5))
	}
	return fail("The builder's walkthrough pull request changes files besides %s and %s/: %s.", store.WalkthroughFile,
		store.WalkthroughDir, strings.Join(other, ", "))
}

// walkthroughOverLimit is why a walkthrough build's run that has not ended
// is stopped: past its budget or its time (buildtask.WalkthroughBudgetMicros,
// WalkthroughMinutes); "" for one within them, and any other build's.
func (w *work) walkthroughOverLimit(run inframan.Run) string {
	if !w.shooting() {
		return ""
	}
	if run.CostMicros > buildtask.WalkthroughBudgetMicros {
		return fmt.Sprintf("The builder's walkthrough run passed its budget of $%d, and RAK stopped it.",
			buildtask.WalkthroughBudgetMicros/1_000_000)
	}
	if run.StartedAt != nil && w.now().Sub(*run.StartedAt) > buildtask.WalkthroughMinutes*time.Minute {
		return fmt.Sprintf("The builder's walkthrough run passed its %d minutes, and RAK stopped it.", buildtask.WalkthroughMinutes)
	}
	return ""
}

// walkthroughInput is a walkthrough build's run input.
func (w *work) walkthroughInput() string {
	return buildtask.WalkthroughOf(w.b, w.p).Input()
}

// walkthroughDone ends a walkthrough build: the walkthrough read at the
// merge (the branch's head, where the builder found it up to date) and kept,
// the customer told in a line of the chat, and the build succeeded; a
// walkthrough that cannot be read fails the build with why.
func (w *work) walkthroughDone(ctx context.Context) error {
	ref := w.b.MergedSHA
	if ref == "" {
		ref = w.e.cfg.Branch
	}
	wt, why := w.syncWalkthrough(ctx, ref)
	if why != "" || wt == nil {
		if why == "" {
			why = "nothing was kept"
		}
		return fail("RAK could not read the app's walkthrough at %s: %s.", short(ref), strings.TrimRight(why, "."))
	}
	if err := w.event(ctx, "The app's walkthrough is version %d: %d screens.", wt.Version, len(wt.Manifest.Screens)); err != nil {
		return err
	}
	if err := w.noteWalkthrough(ctx); err != nil {
		return err
	}
	t := w.now()
	w.b.Status, w.b.Error, w.b.FinishedAt = store.BuildSucceeded, "", &t
	if err := w.finish(ctx, nil, nil); err != nil {
		return err
	}
	return errDone
}

// noteWalkthrough keeps walkthroughNote in the chat, once a build.
func (w *work) noteWalkthrough(ctx context.Context) error {
	events, err := w.e.store.BuildEvents(ctx, w.b.ID, 0)
	if err != nil {
		return err
	}
	for _, ev := range events {
		if ev.Message == walkthroughNoted {
			return nil
		}
	}
	if _, err := w.e.store.AddMessage(ctx, store.Message{ProjectID: w.p.ID, Role: store.RoleSystem, Text: walkthroughNote}); err != nil {
		return err
	}
	return w.event(ctx, "%s", walkthroughNoted)
}

// walkthroughFailed ends a walkthrough build that did not make it, with
// sentence: the build failed, its run stopped, and nothing else. The
// customer is not told: their app is as it was.
func (w *work) walkthroughFailed(ctx context.Context, sentence string) error {
	if err := w.event(ctx, "%s", sentence); err != nil {
		return err
	}
	w.stopRun(ctx)
	t := w.now()
	w.b.Status, w.b.Error, w.b.FinishedAt = store.BuildFailed, sentence, &t
	return w.finish(ctx, nil, nil)
}

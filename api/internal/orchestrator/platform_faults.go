package orchestrator

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/og-inframan/rak/api/internal/inframan"
	"github.com/og-inframan/rak/api/internal/store"
)

// A release Inframan failed, not the app (docs/plans/fewer-fix-rounds.md).
// A fix build asks the builder to change the app, which mends nothing when
// the app made nothing fail: on Prod a step's release failed as the
// Postgres its inframan.yaml declares did not install, RAK asked the builder
// to fix it, and the builder, finding nothing, cut the app's sample classes
// to guess at it, for nothing: the next release failed the same way. Such a
// release (inframan.PlatformFault) is released again, the same commit, with
// no builder run; once more failing so, the build ends saying whose fault
// it was, and no fix is spent on it.

// ReleaseReplayer is a Platform that releases a failed release's commit
// again, with no new commit (Inframan's replay_release). The SDK's Platform
// is one; without it a release the platform failed is fixed as any other.
type ReleaseReplayer interface {
	ReplayRelease(ctx context.Context, appID, commit string) error
}

// maxReplays is how often a merge is released again for the platform's
// fault before its build ends.
const maxReplays = 1

// replayMark is what a replay's event says of the merge it releases again,
// so a merge's replays are told from another's in a build of several.
func replayMark(sha string) string { return "RAK releases commit " + short(sha) + " again" }

// replayWords is a replay's event: the release that failed, the platform's
// fault and the merge released again.
func replayWords(revision int, fault, sha string) string {
	return fmt.Sprintf("Release %d failed on Inframan's side, not in the app: %s %s, with no change to the app.",
		revision, sentence(fault), replayMark(sha))
}

// replays is how often the build's merge has been released again for the
// platform's fault, the release the newest replay was of (its replay is a
// release newer than it), and when that replay was asked.
func (w *work) replays(ctx context.Context) (n, from int, at time.Time, err error) {
	if w.b.MergedSHA == "" {
		return 0, 0, time.Time{}, nil
	}
	events, err := w.e.store.BuildEvents(ctx, w.b.ID, 0)
	if err != nil {
		return 0, 0, time.Time{}, err
	}
	mark := replayMark(w.b.MergedSHA)
	for _, ev := range events {
		if ev.Stage != store.StageRelease || !strings.Contains(ev.Message, mark) {
			continue
		}
		var revision int
		if _, err := fmt.Sscanf(ev.Message, "Release %d failed", &revision); err != nil {
			continue
		}
		n, from, at = n+1, revision, ev.At
	}
	return n, from, at, nil
}

// platformFailed is a release r of the build's merge that failed for the
// platform's fault: released again, once (the release stage then waits for
// the replay's release), or, failing so again, the build's end, with no fix.
// handled is false where it is fixed as any other failed release: a release
// that names no commit (the one that made the application), a platform that
// cannot release again, or a replay it refused.
func (w *work) platformFailed(ctx context.Context, r inframan.Release, fault string) (handled bool, err error) {
	replayer, ok := w.e.infra.(ReleaseReplayer)
	if !ok || r.Commit == "" || w.b.MergedSHA == "" {
		return false, nil
	}
	n, _, _, err := w.replays(ctx)
	if err != nil {
		return true, err
	}
	if n >= maxReplays {
		return true, fail("The app's release %d failed on Inframan's side, not in the app, and again when RAK released it once more: %s "+
			"Nothing in the app made it fail, so RAK did not ask the builder to change it.", r.Revision, sentence(fault))
	}
	refused, err := w.try(ctx, func() error { return replayer.ReplayRelease(ctx, w.p.AppID, w.b.MergedSHA) })
	if refused != nil {
		w.e.cfg.Log.Warn("orchestrator: Inframan would not release the merge again; the builder fixes it", "build", w.b.ID,
			"revision", r.Revision, "err", refused)
		return false, nil
	}
	if err != nil {
		return true, err
	}
	// Asked before it is told: a process that stops between the two finds
	// the replay's release, once Inframan lists it, as the merge's newest,
	// and follows it.
	w.b.Revision = r.Revision
	if err := w.event(ctx, "%s", replayWords(r.Revision, fault, w.b.MergedSHA)); err != nil {
		return true, err
	}
	return true, w.write(ctx)
}

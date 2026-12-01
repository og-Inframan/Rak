package inframan

import (
	"context"
	"regexp"
	"strings"
)

// A release the platform failed, not the app (docs/plans/fewer-fix-rounds.md).
// Some releases fail for nothing in the app's code: on Prod on 2026-11-29 a
// step's release failed twice as the Postgres its inframan.yaml declares
// (RAK's, never the builder's) did not install, and RAK asked the builder to
// fix it each time. The builder could find nothing to fix ("The failure
// message only said service web failed"), cut the app's sample classes to
// guess at it, and the next release failed the same way.

// installFailed is Inframan's line, on a release's run's log, of an item of
// the app store inframan.yaml declares that did not install: "[04:14:44]
// postgres bakery-db did not install: timed out waiting for … The next
// release tries it again."
var installFailed = regexp.MustCompile(`(?m)^\[[0-9:]+\]\s+((?:postgres|redis)\s+\S+)\s+did not install:\s*(.*)$`)

// maxFaultRunes is the most of the platform's words a fault keeps.
const maxFaultRunes = 200

// PlatformFault is the platform's fault a release's failure (ReleaseFailure's
// text) names, in a line a person reads: an item of the app store the app's
// inframan.yaml declares that did not install, which no change to the app's
// code mends and a release of the same commit tries again. ok is false for
// any other failure: the app's own, or one the text does not say.
func PlatformFault(failure string) (fault string, ok bool) {
	m := installFailed.FindStringSubmatch(failure)
	if m == nil {
		return "", false
	}
	why := strings.TrimSpace(m[2])
	// The words of the platform's own activity, which name no cause:
	// "activity error (type: WaitForConditionReadyActivity, …): timed out …".
	if strings.HasPrefix(why, "activity error (") {
		if i := strings.Index(why, "): "); i >= 0 {
			why = why[i+3:]
		}
	}
	for _, cut := range []string{" (last error", " (type:", "; ", " The next release"} {
		if i := strings.Index(why, cut); i > 0 {
			why = why[:i]
		}
	}
	why = strings.TrimSuffix(strings.TrimSpace(why), ".")
	if r := []rune(why); len(r) > maxFaultRunes {
		why = string(r[:maxFaultRunes]) + "…"
	}
	fault = m[1] + " did not install"
	if why != "" {
		fault += ": " + why
	}
	return fault, true
}

// ReplayRelease starts a new release of commit, the newest release of it
// that failed, through the path a push takes (replay_release): for a release
// the platform failed, with no new commit to the app.
func (p *sdkPlatform) ReplayRelease(ctx context.Context, appID, commit string) error {
	return p.c.Call(ctx, "replay_release", map[string]any{"application_id": appID, "commit": commit}, nil)
}

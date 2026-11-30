package orchestrator

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/og-inframan/rak/api/internal/store"
)

// A release is live only once its app's server is ready
// (docs/plans/haiku-checker.md, fix 2). Ghar ka Tiffin's backend, rak-engine,
// never booted after its step 2: its app.yaml declared a field and a flow
// both named status, and every boot's migration refused it. Its pages
// answered, and /api/health answered 200 {"database": "starting"}, which
// the smoke stage took for an answer: five releases were counted live while
// every data call answered 503 "starting". The smoke stage now waits for
// /api/health to say the server has booted (SmokeWait), and a server that
// says its boot failed (the engine's "failed"), or still says it is
// starting then, is a release to fix: the builder is given what the server
// said of its boot (the engine's error, from its health or, for an engine of
// before, its own log), through the release-fix loop.

// ServerLogger is a Platform that reads what an app's service printed: an
// engine from before its health said why its boot failed printed it on
// every start. The SDK's Platform is one; without it, the fix is given what
// the health said.
type ServerLogger interface {
	ServerLog(ctx context.Context, appID, service string, at time.Time) string
}

// serverNotReady is a release whose app answers, its server never ready:
// h is what its /api/health said last. It goes to the release-fix loop with
// the server's own words of why.
func (w *work) serverNotReady(ctx context.Context, host string, h serverHealth) error {
	shown := "https://" + host + healthPath
	var why, lead string
	if h.failed() {
		why = "the app's server could not start"
		lead = fmt.Sprintf("Release %d is out, but the app's server could not start: %s says its boot stopped, so every data "+
			"call answers 503 \"starting\".", w.b.Revision, shown)
	} else {
		why = "the app's server never became ready"
		lead = fmt.Sprintf("Release %d is out, but the app's server never became ready: after %s %s still said its database "+
			"was starting, so every data call answers 503 \"starting\".", w.b.Revision, minutes(w.e.cfg.SmokeWait), shown)
	}
	said := strings.TrimSpace(h.Error)
	var b strings.Builder
	b.WriteString(lead)
	switch {
	case said != "":
		fmt.Fprintf(&b, "\n\nThe server's boot error, as it said it:\n%s", said)
		if first := firstLine(said); first != "" {
			why += ": " + strings.TrimSuffix(first, ".")
		}
	default:
		if printed := w.serverLog(ctx); printed != "" {
			fmt.Fprintf(&b, "\n\nWhat the server printed as it started (its own log, oldest first):\n%s", printed)
		} else {
			b.WriteString("\n\nThe server said nothing more of why, and its log could not be read.")
		}
	}
	if w.p.Backend == store.BackendEngine {
		b.WriteString("\n\nBoot the engine on backend/app.yaml in your run to see it fail the same way (`sh .rak/engine.sh start`), " +
			"fix the file, check it with rak_check_app_yaml, and boot it again until it starts.")
	}
	text := b.String()
	if err := w.event(ctx, "%s", lead); err != nil {
		return err
	}
	return w.fixRelease(ctx, w.b.Revision, why, text, text)
}

// serverLog is what the app's web service printed as it started, read for
// a server that never said why it did not boot: "" where the platform
// cannot say.
func (w *work) serverLog(ctx context.Context) string {
	l, ok := w.e.infra.(ServerLogger)
	if !ok {
		return ""
	}
	return strings.TrimSpace(l.ServerLog(ctx, w.p.AppID, "web", w.now()))
}

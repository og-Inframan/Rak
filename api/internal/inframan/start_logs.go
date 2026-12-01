package inframan

import (
	"context"
	"encoding/json"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// What a failed release's text says of a server that did not start
// (docs/plans/fewer-fix-rounds.md). Inframan's step says the server
// crash-looped, or was never ready, and no more: on Prod on 2026-11-29 a
// release's step read "Knative service "web-v17" is crash-looping … in
// CrashLoopBackOff after 1 restart(s)", while the server's own log said why
// ("rak-engine: stopped … the import did not run … relation
// "public.categories" does not exist"). A builder handed the step alone
// fixes blind, so the release's text carries what the server printed.

// deploymentAnswer is one of list_application_deployments' runs, as the
// backend writes it.
type deploymentAnswer struct {
	ID         string  `json:"id"`
	Status     string  `json:"status"`
	RevisionID *string `json:"revision_id"`
	// VersionName is the version the run deployed (web-v17): its
	// container's name, by which get_logs reads that version alone.
	VersionName string `json:"version_name"`
	// Logs is the run's own log, Inframan's lines of it: where it says why
	// a run failed before any of its steps ran.
	Logs      *string   `json:"logs"`
	UpdatedAt time.Time `json:"updated_at"`
	Service   *struct {
		Name string `json:"name"`
	} `json:"service"`
}

// log is the run's own log, "" where it has none.
func (d deploymentAnswer) log() string {
	if d.Logs == nil {
		return ""
	}
	return strings.TrimSpace(*d.Logs)
}

// appOf is the application a failure is of, read once and only when it is
// needed: get_logs names an application by its name and infrastructure.
type appOf struct {
	p    *sdkPlatform
	id   string
	read bool
	app  appAnswer
	err  error
}

func (a *appOf) get(ctx context.Context) (appAnswer, error) {
	if !a.read {
		a.read = true
		a.err = a.p.c.Call(ctx, "get_application", map[string]any{"application_id": a.id}, &a.app)
	}
	return a.app, a.err
}

// startStepRoom is the most of a start failure's step log the text keeps:
// it says that the server did not start, and the server's own lines why.
const startStepRoom = 1200

// startFailed says a failed step is the server's start: Inframan's wait for
// it to be ready, which a server that crashes or never answers its check
// fails.
func startFailed(step, log string) bool {
	if strings.EqualFold(strings.TrimSpace(step), "Wait for ready") {
		return true
	}
	for _, said := range []string{"WORKLOAD_CRASHLOOP", "WORKLOAD_NOT_READY", "crash-looping", "did not become ready", "CrashLoopBackOff"} {
		if strings.Contains(log, said) {
			return true
		}
	}
	return false
}

// The most a server's start says in a failure: its newest lines, each cut
// short, read from a window either side of when the start failed.
const (
	startLinesKept   = 12
	startLineRunes   = 500
	startLinesRead   = 200
	startLogsMinutes = 20
)

// startLines is what a version of a service printed as it started and
// failed, oldest first: its errors and warnings where it printed any (a
// crash's cause, among lines repeated by each restart), else its newest
// lines; each line once, its time left out. "" where its log cannot be read
// or holds nothing: the failure is said without it.
func (p *sdkPlatform) startLines(ctx context.Context, app *appOf, service, version string, at time.Time) string {
	a, err := app.get(ctx)
	if err != nil || a.Name == "" {
		return ""
	}
	args := map[string]any{"application": a.Name, "service": service, "limit": startLinesRead}
	if version != "" {
		args["version"] = version
	}
	if infra := a.infra(); infra != "" {
		args["infrastructure_id"] = infra
	}
	if !at.IsZero() {
		args["around"] = at.UTC().Format(time.RFC3339)
		args["minutes"] = startLogsMinutes
	}
	var out struct {
		Lines []struct {
			TS   string `json:"ts"`
			Line string `json:"line"`
		} `json:"lines"`
	}
	if err := p.c.Call(ctx, "get_logs", args, &out); err != nil {
		return ""
	}
	type line struct {
		ts   int64
		text string
	}
	var lines []line
	for i, l := range out.Lines {
		ts, err := strconv.ParseInt(strings.TrimSpace(l.TS), 10, 64)
		if err != nil {
			// Newest first as Loki answers: one with no time keeps its place.
			ts = -int64(i)
		}
		if text := plainLine(l.Line); text != "" {
			lines = append(lines, line{ts, text})
		}
	}
	sort.SliceStable(lines, func(i, j int) bool { return lines[i].ts < lines[j].ts })
	var all, alarms []string
	seen := map[string]bool{}
	for _, l := range lines {
		if seen[l.text] {
			continue
		}
		seen[l.text] = true
		all = append(all, l.text)
		if alarming(l.text) {
			alarms = append(alarms, l.text)
		}
	}
	kept := all
	if len(alarms) > 0 {
		kept = alarms
	}
	if len(kept) > startLinesKept {
		kept = kept[len(kept)-startLinesKept:]
	}
	return strings.Join(kept, "\n")
}

// leadingTime is a line's own time, as Go's log and most servers begin one:
// 2026/11/29 07:55:17, 2026-11-29T07:55:17.36Z, with or without its zone.
var leadingTime = regexp.MustCompile(`^\d{4}[-/]\d{2}[-/]\d{2}[T ]\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:?\d{2})?\s+`)

// plainLine is a log line as a failure quotes it: on one line, cut short,
// its time left out, so a line each restart printed again is the same line.
// A JSON line (the engine's, slog's) is written again without its time, its
// keys in order.
func plainLine(raw string) string {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, "{") {
		var fields map[string]any
		if json.Unmarshal([]byte(s), &fields) == nil {
			for _, k := range []string{"time", "ts", "timestamp", "@timestamp"} {
				delete(fields, k)
			}
			// As the server wrote it: "<nil>" and "a -> b" are not escaped.
			var b strings.Builder
			enc := json.NewEncoder(&b)
			enc.SetEscapeHTML(false)
			if enc.Encode(fields) == nil {
				s = b.String()
			}
		}
	} else {
		s = leadingTime.ReplaceAllString(s, "")
	}
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > startLineRunes {
		s = string(r[:startLineRunes]) + "…"
	}
	return s
}

// alarmWords are what a line that says something went wrong says.
var alarmWords = regexp.MustCompile(`(?i)\b(error|errors|fatal|panic|panicked|warn|warning|refused|refuses|invalid|not valid|cannot|could not|failed|exit status [1-9])\b`)

// alarming says a log line says something went wrong: a JSON line by its
// level, any line by its words.
func alarming(line string) bool {
	if strings.HasPrefix(line, "{") {
		var fields map[string]any
		if json.Unmarshal([]byte(line), &fields) == nil {
			for _, k := range []string{"level", "severity", "lvl"} {
				if v, ok := fields[k].(string); ok {
					switch strings.ToUpper(v) {
					case "ERROR", "WARN", "WARNING", "FATAL", "PANIC", "CRITICAL", "ERR":
						return true
					case "INFO", "DEBUG", "TRACE":
						return false
					}
				}
			}
		}
	}
	return alarmWords.MatchString(line)
}

// ServerLog is what the app's service printed around at (its errors and
// warnings where it printed any, else its newest lines), oldest first, for
// a release whose server never became ready: Inframan says nothing of it,
// as the release itself succeeded, and why is in the server's log alone
// (Ghar ka Tiffin's engine printed its boot's error on every start). ""
// where its log cannot be read or holds nothing.
func (p *sdkPlatform) ServerLog(ctx context.Context, appID, service string, at time.Time) string {
	return p.startLines(ctx, &appOf{p: p, id: appID}, service, "", at)
}

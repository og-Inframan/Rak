package inframan

import (
	"context"
	"strings"
	"testing"
)

// A failed release says why (docs/plans/fewer-fix-rounds.md): the answers
// below are as Prod wrote them on 2026-11-29.

// failedRun is a run of list_application_deployments, as the backend writes
// it, its own log and the version it deployed with it.
func failedRun(id, rev, status, version, log string) map[string]any {
	return map[string]any{"id": id, "service_id": "s-web", "status": status, "revision_id": rev, "version_name": version,
		"logs": log, "trigger_reason": "Push (main, 670237b)", "updated_at": "2026-11-29T07:55:26Z",
		"service": map[string]any{"id": "s-web", "name": "web"}}
}

const crashLoop = `activity error (type: WaitForKnativeReadyActivity, scheduledEventID: 89, startedEventID: 90, identity: 1@9e3f4ef36267@): ` +
	`Knative service "web-v17" is crash-looping: pod web-v17-00001-deployment-78d9b6cd44-nhs5d: container "web-v17" is in ` +
	`CrashLoopBackOff after 1 restart(s) (type: WORKLOAD_CRASHLOOP, retryable: false)`

// startFailedRelease is an application whose release 17 failed as its
// server crash-looped at start: its run's steps, Wait for ready failed.
func startFailedRelease(f *fakeInstance) {
	f.answer("GET", "/v1/capabilities/applications/app-1/revisions", 200, []any{
		revision("r17", 17, "failed", "Push (main, 670237b)"), revision("r15", 15, "active", "Push (main, 1f289f0)")})
	f.answer("GET", "/v1/capabilities/applications/app-1/deployments", 200, map[string]any{
		"count": 2, "next_cursor": "",
		"deployments": []any{failedRun("d-17", "r17", "FAILED", "web-v17", "[07:55:13] Waiting for service to become ready\n"),
			failedRun("d-15", "r15", "DEPLOYED", "web-v15", "")},
	})
	f.answer("GET", "/v1/capabilities/deployments/d-17/pipeline", 200, map[string]any{
		"deployment_id": "d-17", "status": "FAILED", "service_name": "web",
		"steps": []any{
			map[string]any{"name": "Build image", "step_type": "build", "status": "completed", "logs": nil, "system_log": "Build skipped"},
			map[string]any{"name": "Deploy to cluster", "step_type": "deploy", "status": "completed", "system_log": "Manifests applied to cluster"},
			map[string]any{"name": "Wait for ready", "step_type": "system", "status": "failed", "logs": crashLoop,
				"system_log":  "Service did not become ready: Knative service \"web-v17\" is crash-looping",
				"finished_at": "2026-11-29T07:55:23.798Z"},
		},
	})
	f.answer("GET", "/v1/capabilities/applications/app-1", 200, fullApp("app-1"))
}

// engineLine is a line of rak-engine's log, as get_logs answers it.
func engineLine(ts, at, level, msg, extra string) map[string]any {
	line := `{"time":"` + at + `","level":"` + level + `","msg":"` + msg + `"` + extra + `}`
	return map[string]any{"time": at, "ts": ts, "namespace": "bakery", "container": "web-v17",
		"pod": "web-v17-00001-deployment-78d9b6cd44-nhs5d", "line": line}
}

const importRefused = `,"error":"the import did not run, so the engine did not boot: /app/import.sql, line 8: relation \"public.categories\" does not exist [SQLSTATE 42P01]"`

func TestAServerThatDidNotStartIsSaidByWhatItPrinted(t *testing.T) {
	f, p := newPlatform(t)
	startFailedRelease(f)
	// Newest first, as Loki answers: two starts, each listening then
	// stopping on the same refusal.
	f.answer("GET", "/v1/capabilities/logs", 200, map[string]any{"application": "bakery", "count": 4, "lines": []any{
		engineLine("1795938917363514199", "2026-11-29T07:55:17.363Z", "ERROR", "rak-engine: stopped", importRefused),
		engineLine("1795938917129451721", "2026-11-29T07:55:17.128Z", "INFO", "rak-engine: listening", `,"addr":"[::]:8080"`),
		engineLine("1795938907363514199", "2026-11-29T07:55:07.363Z", "ERROR", "rak-engine: stopped", importRefused),
		engineLine("1795938907129451721", "2026-11-29T07:55:07.128Z", "INFO", "rak-engine: listening", `,"addr":"[::]:8080"`),
	}})
	text, err := p.ReleaseFailure(context.Background(), "app-1", 17)
	if err != nil {
		t.Fatal(err)
	}
	for _, must := range []string{
		`Service web: step "Wait for ready" (system) failed.`,
		"WORKLOAD_CRASHLOOP",
		"What web-v17 printed as it started (its own log, oldest first):",
		`relation \"public.categories\" does not exist`,
		`"msg":"rak-engine: stopped"`,
	} {
		if !strings.Contains(text, must) {
			t.Errorf("the failure does not say %q:\n%s", must, text)
		}
	}
	// The cause once, though each restart printed it; its time left out, and
	// the start's ordinary lines with it.
	if n := strings.Count(text, "rak-engine: stopped"); n != 1 {
		t.Errorf("the refusal is said %d times:\n%s", n, text)
	}
	if strings.Contains(text, "rak-engine: listening") || strings.Contains(text, "07:55:17.363") {
		t.Errorf("the failure says what is no cause:\n%s", text)
	}
	if len(text) > maxFailure+200 {
		t.Errorf("the failure is %d bytes", len(text))
	}
	var logs request
	for _, r := range f.requests {
		if r.Path == "/api/v1/capabilities/logs" {
			logs = r
		}
	}
	for k, want := range map[string]string{"application": "bakery", "service": "web", "version": "web-v17", "infrastructure_id": "infra-prod",
		"around": "2026-11-29T07:55:23Z", "minutes": "20", "limit": "200"} {
		if got := logs.Query.Get(k); got != want {
			t.Errorf("get_logs's %s = %q, want %q", k, got, want)
		}
	}
}

func TestAServerWhoseLogCannotBeReadIsSaidByItsStepAlone(t *testing.T) {
	f, p := newPlatform(t)
	startFailedRelease(f)
	f.answer("GET", "/v1/capabilities/logs", 503, map[string]any{"error": "Loki did not answer"})
	text, err := p.ReleaseFailure(context.Background(), "app-1", 17)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, `step "Wait for ready" (system) failed.`) || !strings.Contains(text, "WORKLOAD_CRASHLOOP") ||
		strings.Contains(text, "printed as it started") {
		t.Fatalf("the failure:\n%s", text)
	}
}

func TestAStartThatPrintedNothingIsSaidByItsStepAlone(t *testing.T) {
	f, p := newPlatform(t)
	startFailedRelease(f)
	f.answer("GET", "/v1/capabilities/logs", 200, map[string]any{"application": "bakery", "count": 0, "lines": []any{}})
	text, err := p.ReleaseFailure(context.Background(), "app-1", 17)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(text, "printed as it started") || !strings.Contains(text, "WORKLOAD_CRASHLOOP") {
		t.Fatalf("the failure:\n%s", text)
	}
}

// installFailedLog is a release's run that failed before any of its steps
// ran, as Prod logged it: the Postgres its inframan.yaml declares did not
// install.
const installFailedLog = "[04:12:26] Installing postgres bakery-db, which inframan.yaml declares under appstore: — the release builds its services once it is ready\n" +
	"[04:14:57] postgres bakery-db did not install: activity error (type: WaitForConditionReadyActivity, scheduledEventID: 139, startedEventID: 140, " +
	"identity: 1@9e3f4ef36267@): timed out waiting for clusters/bakery-db to become Ready (last error: Get \"https://34.47.208.11/apis/postgresql.cnpg.io/v1/" +
	"namespaces/postgres-basic-f498af8b/clusters/bakery-db\": context deadline exceeded); ConsistentSystemID=False (NotFound): No instances are present " +
	"in the cluster to report a system ID.; Ready=False (ClusterIsNotReady): Cluster Is Not Ready (type: READINESS_TIMEOUT, retryable: false). " +
	"The next release tries it again.\n"

func TestARunThatFailedBeforeItsStepsIsSaidByItsOwnLog(t *testing.T) {
	f, p := newPlatform(t)
	f.answer("GET", "/v1/capabilities/applications/app-1/revisions", 200, []any{revision("r3", 3, "failed", "Push (main, 2a5d350)")})
	f.answer("GET", "/v1/capabilities/applications/app-1/deployments", 200, map[string]any{
		"count": 1, "next_cursor": "", "deployments": []any{failedRun("d-3", "r3", "FAILED", "web-v3", installFailedLog)},
	})
	f.answer("GET", "/v1/capabilities/deployments/d-3/pipeline", 200, map[string]any{
		"deployment_id": "d-3", "status": "FAILED", "service_name": "web", "steps": []any{}})
	text, err := p.ReleaseFailure(context.Background(), "app-1", 3)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "Service web failed before any of its steps ran. Inframan's log of it:") ||
		!strings.Contains(text, "postgres bakery-db did not install") || strings.Contains(text, "no step marked failed") {
		t.Fatalf("the failure:\n%s", text)
	}
	fault, ok := PlatformFault(text)
	if !ok || fault != "postgres bakery-db did not install: timed out waiting for clusters/bakery-db to become Ready" {
		t.Fatalf("PlatformFault = %q, %v", fault, ok)
	}
	// Nothing was asked of the application or its logs: the run's own log
	// said it.
	sameCalls(t, f.calls(), []string{
		"GET /v1/capabilities/applications/app-1/revisions?limit=100",
		"GET /v1/capabilities/applications/app-1/deployments?limit=100",
		"GET /v1/capabilities/deployments/d-3/pipeline",
	})
}

func TestARunWhoseStepsCannotBeReadIsSaidByItsOwnLog(t *testing.T) {
	f, p := newPlatform(t)
	f.answer("GET", "/v1/capabilities/applications/app-1/revisions", 200, []any{revision("r3", 3, "failed", "Push (main, 2a5d350)")})
	f.answer("GET", "/v1/capabilities/applications/app-1/deployments", 200, map[string]any{
		"count": 1, "next_cursor": "", "deployments": []any{failedRun("d-3", "r3", "FAILED", "web-v3", installFailedLog)},
	})
	f.answer("GET", "/v1/capabilities/deployments/d-3/pipeline", 404, map[string]any{"error": "no such run"})
	text, err := p.ReleaseFailure(context.Background(), "app-1", 3)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "its steps could not be read") || !strings.Contains(text, "postgres bakery-db did not install") {
		t.Fatalf("the failure:\n%s", text)
	}
}

func TestPlatformFault(t *testing.T) {
	for _, c := range []struct {
		name, text, want string
	}{
		{"an install that timed out", installFailedLog, "postgres bakery-db did not install: timed out waiting for clusters/bakery-db to become Ready"},
		{"its first words", "Release 2 failed.\n\nService web failed before any of its steps ran. Inframan's log of it:\n" +
			"[04:14:44] postgres bakery-db did not install: timed out waiting for clusters/bakery-db to become Ready (last error: Get …); Ready=False\n",
			"postgres bakery-db did not install: timed out waiting for clusters/bakery-db to become Ready"},
		{"a Redis", "[09:00:01] redis bakery-cache did not install: no node has room. The next release tries it again.\n",
			"redis bakery-cache did not install: no node has room"},
		{"no reason", "[09:00:01] redis bakery-cache did not install: \n", "redis bakery-cache did not install"},
	} {
		got, ok := PlatformFault(c.text)
		if !ok || got != c.want {
			t.Errorf("%s: PlatformFault = %q, %v, want %q", c.name, got, ok, c.want)
		}
	}
	long := "[09:00:01] postgres bakery-db did not install: " + strings.Repeat("slow ", 100) + "\n"
	if got, ok := PlatformFault(long); !ok || len([]rune(got)) > len("postgres bakery-db did not install: ")+maxFaultRunes+1 {
		t.Errorf("a long reason is %d runes: %q", len([]rune(got)), got)
	}
	// The app's own failures, and a line of the app's own log that says the
	// words, are the app's.
	for _, text := range []string{
		"Release 1 (Push (main, abc1234)) failed.\n\nService web: step \"Build image\" (build) failed.\nnpm ERR! build failed\n",
		"What web-v3 printed as it started (its own log, oldest first):\n{\"msg\":\"the plugin did not install: no network\"}\n",
		"Service web failed, with no step marked failed.\n",
	} {
		if got, ok := PlatformFault(text); ok {
			t.Errorf("PlatformFault(%q) = %q", text, got)
		}
	}
}

func TestPlainLine(t *testing.T) {
	for in, want := range map[string]string{
		`{"time":"2026-11-29T07:55:17.36Z","level":"ERROR","msg":"rak-engine: stopped"}`: `{"level":"ERROR","msg":"rak-engine: stopped"}`,
		`{"ts":1795938917.1,"level":"error","msg":"dial <nil> -> db"}`:                   `{"level":"error","msg":"dial <nil> -> db"}`,
		"2026/11/29 07:55:17 listen tcp :8080: bind: address already in use":             "listen tcp :8080: bind: address already in use",
		"2026-11-29T07:55:17.123+05:30   panic: runtime error":                           "panic: runtime error",
		"  migrations:\tcreate table orders  ":                                           "migrations: create table orders",
	} {
		if got := plainLine(in); got != want {
			t.Errorf("plainLine(%q) = %q, want %q", in, got, want)
		}
	}
	if got := plainLine(strings.Repeat("x", 2000)); len([]rune(got)) != startLineRunes+1 || !strings.HasSuffix(got, "…") {
		t.Errorf("a long line is %d runes", len([]rune(got)))
	}
}

func TestAlarming(t *testing.T) {
	for line, want := range map[string]bool{
		`{"level":"ERROR","msg":"rak-engine: stopped"}`:                      true,
		`{"level":"WARN","msg":"rak-engine: the engine has not booted yet"}`: true,
		`{"level":"INFO","msg":"rak-engine: listening","note":"no errors"}`:  false,
		"panic: runtime error: invalid memory address":                       true,
		"db: migrate: ERROR: column \"total\" does not exist":                true,
		"listening on :8080": false,
	} {
		if got := alarming(line); got != want {
			t.Errorf("alarming(%q) = %v", line, got)
		}
	}
}

func TestReplayReleaseNamesTheCommit(t *testing.T) {
	f, p := newPlatform(t)
	f.answer("POST", "/v1/capabilities/applications/app-1/replay-release", 202, map[string]any{"status": "release_started"})
	if err := p.ReplayRelease(context.Background(), "app-1", "2a5d3509e0136f1f85522ac900b839398c07a49a"); err != nil {
		t.Fatal(err)
	}
	if got := f.body("POST", "/v1/capabilities/applications/app-1/replay-release"); got["commit"] != "2a5d3509e0136f1f85522ac900b839398c07a49a" || len(got) != 1 {
		t.Fatalf("replay_release's body = %v", got)
	}
}

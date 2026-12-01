package orchestrator

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/og-inframan/rak/api/internal/buildtask"
	"github.com/og-inframan/rak/api/internal/inframan"
	"github.com/og-inframan/rak/api/internal/store"
	"github.com/og-inframan/rak/api/internal/template"
)

// Moving a live app's Go backend onto rak-engine (docs/plans/
// engine-switch.md, part M; store/engine_migrations.go). A move is a build of
// its own, store.BuildMoveToEngine, started by RunEngineMigrations as its
// turn comes (one at a time), through the stages every build goes through:
//
//   - repo: the move made ready. RAK reads the Go backend's tables from its
//     migrations, and commits the engine's format (.rak/engine.md) and the
//     app's engine Dockerfile (.rak/move/Dockerfile), with its import, to
//     the default branch, in a commit that releases nothing.
//   - builder, run: the builders' instructions brought up to date (their
//     engine tools among them, part T's), and one run of the project's
//     builder, told the brief (buildtask.Move). A builder that stops (the
//     engine cannot say something the Go code does) says so with
//     rak_next_task's published.none: the move ends stopped, its report
//     the builder's, and nothing of the app has changed.
//   - pull_request: RAK checks the pull request against the brief before
//     anything is merged: its Dockerfile RAK's, backend/app.yaml clean by
//     the engine's check, backend/import.sql counting every old table, the
//     Go module gone.
//   - merge, release: as a change's.
//   - smoke: in place of the smoke check, the move's: /healthz answers,
//     /api/_schema reads (the engine has started, its import done), and the
//     rows of the old tables are in the engine's collections.
//   - done: the move live, and only then the project's backend the
//     engine's (store.FinishEngineMigration); the owner is told their app
//     has moved.
//
// A move that fails after its merge puts the default branch back as it was
// (Reverter), so what serves and what the repository says agree; its
// release failed leaves the old version serving, and the old tables are
// never dropped. A move is RAK's: its runs are never charged to the owner,
// only kept as the build's cost and the move's. It never changes the
// project's status, and a change the owner accepts meanwhile waits for it.

// MoveEngine is what a move asks of rak-engine: part E's engine image and
// tools, through part T's api/internal/engine (engine.Image, and the tools'
// format and check) and template.ApplyEngineBackend's Dockerfile.
type MoveEngine interface {
	// Image is the engine image an app is built FROM, pinned by digest.
	Image(ctx context.Context) (string, error)
	// Format is the whole app.yaml format (engine/FORMAT.md, the tools'
	// GET /v1/format).
	Format(ctx context.Context) (string, error)
	// Check is what is wrong with an app.yaml (the tools' POST /v1/check):
	// none for a file the engine runs.
	Check(ctx context.Context, appYAML string) ([]EngineProblem, error)
	// Dockerfile is an app's root Dockerfile in the engine form, FROM
	// image, with the app's import (backend/import.sql at /app/import.sql)
	// where withImport is set.
	Dockerfile(image string, withImport bool) ([]byte, error)
}

// EngineProblem is one thing the engine's check finds wrong with an
// app.yaml: where, and what.
type EngineProblem struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

// RowCounter reads, once a moved app is live, how many rows its old tables
// (public.<table>) and its collections (app.<collection>) hold now, from the
// app's database.
type RowCounter interface {
	RowCounts(ctx context.Context, p store.Project, tables, collections []string) (old, moved map[string]int64, err error)
}

// Reverter is a GitHub that puts a branch back as it was before the commit
// at its head: a new commit of the commit's parent's tree
// (githubapp.App.RevertHead). It refuses where another commit came since.
type Reverter interface {
	RevertHead(ctx context.Context, repo, branch, sha, message string) (string, error)
}

// moveCommitMessage is the commit of the engine's format and the app's
// Dockerfile before the run: [skip ci], as nothing that runs reads them.
const moveCommitMessage = "RAK: rak-engine's format and the app's engine Dockerfile, to move it [skip ci]"

// revertMessage is the commit that puts the default branch back.
const revertMessage = "RAK: the move to rak-engine did not go live, so the Go backend is back"

// moving says the build moves the app onto the engine.
func (w *work) moving() bool { return w.b.Kind == store.BuildMoveToEngine }

// moves is the store's moves, or a failure where it keeps none.
func (w *work) moves() (store.EngineMigrations, error) {
	m, ok := w.e.store.(store.EngineMigrations)
	if !ok {
		return nil, fail("RAK's store keeps no moves onto the engine.")
	}
	return m, nil
}

// migration is the move this build is the build of.
func (w *work) migration(ctx context.Context) (store.EngineMigration, error) {
	moves, err := w.moves()
	if err != nil {
		return store.EngineMigration{}, err
	}
	m, err := moves.EngineMigrationOfBuild(ctx, w.b.ID)
	if errors.Is(err, store.ErrNotFound) {
		return store.EngineMigration{}, fail("This build is no move an admin asked for.")
	}
	return m, err
}

// moveRepo makes the move ready: the app checked (a repository, an
// application, a Go backend), its old tables read and kept on the move,
// and the engine's format and the app's Dockerfile committed for the run.
// A stage begun again commits the same files, which PutFiles leaves.
func (w *work) moveRepo(ctx context.Context) error {
	m, err := w.migration(ctx)
	if err != nil {
		return err
	}
	moves, _ := w.moves()
	if w.p.RepoFullName == "" || w.p.AppID == "" {
		return fail("The app has no repository or application to move.")
	}
	backend, err := moves.ProjectBackend(ctx, w.p.ID)
	if err != nil {
		return err
	}
	if backend != store.BackendGo {
		return fail("The app's backend is %s, not a Go backend to move.", backendName(backend))
	}
	eng := w.e.cfg.MoveEngine
	if eng == nil {
		return fail("RAK cannot move an app onto the engine yet: it has no engine image or tools to move it with.")
	}
	// Its inframan.yaml: web must be the app's one server, built by the
	// root Dockerfile the move replaces, and it is given the env the
	// engine's server is given (RAK's origin, the engine's pool), committed
	// with the move's files so the move's merge releases the app with it.
	var shape []byte
	refused, err := w.try(ctx, func() error {
		var err error
		shape, err = w.e.github.File(ctx, w.p.RepoFullName, w.e.cfg.Branch, shapeFile)
		return err
	})
	if refused != nil {
		return fail("RAK could not read the app's inframan.yaml: %s.", cause(refused))
	}
	if err != nil {
		return err
	}
	moved, shapeChanged, err := template.MoveEngineEnv(shape, w.p.Slug, w.e.cfg.RAKOrigin)
	if errors.Is(err, template.ErrNotMovable) {
		return fail("RAK moves an app whose web service is its one server; this app's server is a service of its own from before, which a move cannot take out.")
	}
	if err != nil {
		return fail("RAK could not give the app's inframan.yaml the engine's settings: %s", sentenceOf(err.Error()))
	}
	var src []byte
	refused, err = w.try(ctx, func() error {
		var err error
		src, err = w.e.github.File(ctx, w.p.RepoFullName, w.e.cfg.Branch, buildtask.GoMigrations)
		if isNotFound(err) {
			src, err = nil, nil
		}
		return err
	})
	if refused != nil {
		return fail("RAK could not read the app's migrations: %s.", cause(refused))
	}
	if err != nil {
		return err
	}
	tables := buildtask.GoTables(string(src))
	if err := moves.SetEngineMigrationTables(ctx, m.ID, tables); err != nil {
		return err
	}
	var format, image string
	var dockerfile []byte
	refused, err = w.try(ctx, func() error {
		var err error
		if format, err = eng.Format(ctx); err != nil {
			return err
		}
		if image, err = eng.Image(ctx); err != nil {
			return err
		}
		dockerfile, err = eng.Dockerfile(image, true)
		return err
	})
	if refused != nil {
		return fail("RAK could not ready the engine for the move: %s.", cause(refused))
	}
	if err != nil {
		return err
	}
	if strings.TrimSpace(format) == "" || len(bytes.TrimSpace(dockerfile)) == 0 {
		return fail("RAK could not ready the engine for the move: its format or its Dockerfile came back empty.")
	}
	files := map[string][]byte{buildtask.EngineFormat: []byte(format), buildtask.MoveDockerfile: dockerfile}
	if shapeChanged {
		files[shapeFile] = moved
	}
	refused, err = w.try(ctx, func() error {
		_, err := w.e.github.PutFiles(ctx, w.p.RepoFullName, w.e.cfg.Branch, files, moveCommitMessage)
		return err
	})
	if refused != nil {
		return fail("RAK could not write to the app's repository: %s.", cause(refused))
	}
	if err != nil {
		return err
	}
	what := "its tables are not in " + buildtask.GoMigrations
	if len(tables) > 0 {
		what = fmt.Sprintf("its tables are %s", strings.Join(tables, ", "))
	}
	wrote := buildtask.EngineFormat + " and " + buildtask.MoveDockerfile
	if shapeChanged {
		wrote = buildtask.EngineFormat + ", " + buildtask.MoveDockerfile + " and the engine's settings in " + shapeFile
	}
	if err := w.eventOnce(ctx, fmt.Sprintf("Readied the move to rak-engine: wrote %s to %s; %s.",
		wrote, w.p.RepoFullName, what)); err != nil {
		return err
	}
	return w.advance(ctx, store.StageApp)
}

// backendName is a backend as a sentence names it.
func backendName(backend store.Backend) string {
	switch backend {
	case store.BackendNone:
		return "none yet"
	case store.BackendEngine:
		return "rak-engine already"
	}
	return fmt.Sprintf("%q", backend)
}

// moveInput is the move's run input: the brief, its tables named.
func (w *work) moveInput(ctx context.Context) (string, error) {
	m, err := w.migration(ctx)
	if err != nil {
		return "", err
	}
	return buildtask.Move(buildtask.MoveFacts{Tables: m.OldTables}).Input(), nil
}

// moveStopped ends a move the builder stopped: the engine cannot say
// something the Go code does. Nothing of the app changed; the move's report
// is the builder's.
func (w *work) moveStopped(ctx context.Context, why string, run inframan.Run) error {
	m, err := w.migration(ctx)
	if err != nil {
		return err
	}
	moves, _ := w.moves()
	why = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(why), buildtask.StopPrefix))
	sentence := "The builder stopped the move: " + sentenceOf(why)
	var report strings.Builder
	report.WriteString(sentence + "\n\nNothing of the app changed: no pull request was opened, and the Go backend serves as it did.\n\n")
	report.WriteString(runReport(run))
	if err := w.event(ctx, "%s", sentence); err != nil {
		return err
	}
	if err := moves.FinishEngineMigration(ctx, m.ID, store.MigrationStopped, report.String(), sentence, w.b.CostMicros); err != nil {
		return err
	}
	t := w.now()
	w.b.Status, w.b.Error, w.b.FinishedAt = store.BuildCancelled, sentence, &t
	if err := w.finish(ctx, nil, nil); err != nil {
		return err
	}
	w.startNextMove(ctx)
	return errDone
}

// sentenceOf is s as a sentence, "it gave no reason" where it is empty.
func sentenceOf(s string) string {
	if s = strings.TrimSpace(s); s == "" {
		return "it gave no reason."
	}
	return sentence(s)
}

// runReport is the builder's own report, from its run's summary.
func runReport(run inframan.Run) string {
	if s := strings.TrimSpace(run.Summary); s != "" {
		return "The builder's report:\n\n" + s + "\n"
	}
	return "The builder left no report.\n"
}

// headFile is a file of the pull request's head; ok is false where it is
// not there.
func (w *work) headFile(ctx context.Context, head, path string) ([]byte, bool, error) {
	var content []byte
	found := true
	refused, err := w.try(ctx, func() error {
		var err error
		content, err = w.e.github.File(ctx, w.p.RepoFullName, head, path)
		if isNotFound(err) {
			found, err = false, nil
		}
		return err
	})
	if refused != nil {
		return nil, false, fail("RAK could not read %s of the move's pull request: %s.", path, cause(refused))
	}
	return content, found && err == nil, err
}

// appCollections are the collections an app.yaml declares, by name.
func appCollections(appYAML []byte) map[string]bool {
	var doc struct {
		Collections yaml.Node `yaml:"collections"`
	}
	out := map[string]bool{}
	if yaml.Unmarshal(appYAML, &doc) != nil {
		return out
	}
	n := doc.Collections
	switch n.Kind {
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			out[strings.ToLower(n.Content[i].Value)] = true
		}
	case yaml.SequenceNode:
		for _, item := range n.Content {
			for i := 0; i+1 < len(item.Content); i += 2 {
				if item.Content[i].Value == "name" {
					out[strings.ToLower(item.Content[i+1].Value)] = true
				}
			}
		}
	}
	return out
}

// maxProblems is how many of a pull request's problems a failure names.
const maxProblems = 8

// movePullRequest checks the move's pull request against the brief before
// anything is merged: its Dockerfile is RAK's, backend/app.yaml is one the
// engine runs, backend/import.sql copies and counts every old table and
// changes none of them, and the Go module is gone. A pull request that
// falls short fails the move, its problems named, and nothing is merged.
func (w *work) movePullRequest(ctx context.Context, head string) error {
	m, err := w.migration(ctx)
	if err != nil {
		return err
	}
	eng := w.e.cfg.MoveEngine
	if eng == nil {
		return fail("RAK cannot check the move: it has no engine tools to check it with.")
	}
	var problems []string
	want, ok, err := w.headFile(ctx, w.e.cfg.Branch, buildtask.MoveDockerfile)
	if err != nil {
		return err
	}
	if !ok {
		return fail("RAK's %s is not on %s any more, so the move's Dockerfile cannot be checked.", buildtask.MoveDockerfile, w.e.cfg.Branch)
	}
	if got, ok, err := w.headFile(ctx, head, "Dockerfile"); err != nil {
		return err
	} else if !ok || !bytes.Equal(bytes.TrimSpace(got), bytes.TrimSpace(want)) {
		problems = append(problems, fmt.Sprintf("its Dockerfile is not %s", buildtask.MoveDockerfile))
	}
	collections := map[string]bool{}
	appYAML, ok, err := w.headFile(ctx, head, buildtask.AppYAML)
	if err != nil {
		return err
	}
	if !ok {
		problems = append(problems, "it has no "+buildtask.AppYAML)
	} else {
		var found []EngineProblem
		refused, err := w.try(ctx, func() error {
			var err error
			found, err = eng.Check(ctx, string(appYAML))
			return err
		})
		if refused != nil {
			return fail("The engine's check of the move's app.yaml was refused: %s.", cause(refused))
		}
		if err != nil {
			return err
		}
		for _, p := range found {
			said := "app.yaml: " + strings.TrimSuffix(strings.TrimSpace(p.Message), ".")
			if path := strings.TrimSpace(p.Path); path != "" {
				said = "app.yaml at " + path + ": " + strings.TrimPrefix(said, "app.yaml: ")
			}
			problems = append(problems, said)
		}
		collections = appCollections(appYAML)
	}
	sql, ok, err := w.headFile(ctx, head, buildtask.ImportSQL)
	if err != nil {
		return err
	}
	var facts buildtask.ImportFacts
	if !ok {
		problems = append(problems, "it has no "+buildtask.ImportSQL)
	} else {
		facts = buildtask.ReadImport(string(sql))
		if len(facts.Checks) == 0 {
			problems = append(problems, "its import checks no collection's rows")
		}
		if missing := facts.Uncovered(m.OldTables); len(missing) > 0 {
			problems = append(problems, "its import neither copies nor counts "+strings.Join(missing, ", "))
		}
		for _, c := range facts.Checks {
			if len(collections) > 0 && !collections[c.Collection] {
				problems = append(problems, fmt.Sprintf("its import counts app.%s, which app.yaml does not declare", c.Collection))
			}
		}
		for _, wr := range facts.Writes {
			problems = append(problems, "its import changes an old table ("+wr+")")
		}
	}
	if _, ok, err := w.headFile(ctx, head, buildtask.GoModule); err != nil {
		return err
	} else if ok {
		problems = append(problems, buildtask.GoModule+" is still there")
	}
	if len(problems) > 0 {
		more := ""
		if len(problems) > maxProblems {
			more = fmt.Sprintf(", and %d more", len(problems)-maxProblems)
			problems = problems[:maxProblems]
		}
		return fail("The move's pull request #%d is not ready to merge: %s%s.", w.b.PRNumber, strings.Join(problems, "; "), more)
	}
	return w.event(ctx, "The move's pull request #%d holds backend/app.yaml (%d collections, as the engine checks it), "+
		"backend/import.sql (%d count checks) and the engine's Dockerfile.", w.b.PRNumber, len(collections), len(facts.Checks))
}

// refusedMovePR is the pull request of the project's move before this one
// where that move ended at RAK's checks of it (its stage pull_request,
// nothing merged) and the pull request is still open: its number and
// address. Anything else, or what cannot be read now, is none.
func (w *work) refusedMovePR(ctx context.Context) (int, string, bool) {
	bs, err := w.e.store.BuildsOf(ctx, w.b.ProjectID)
	if err != nil {
		return 0, "", false
	}
	for _, b := range bs {
		if b.ID == w.b.ID || b.Kind != store.BuildMoveToEngine {
			continue
		}
		// The newest move before this one alone.
		if b.Status != store.BuildFailed || b.Stage != store.StagePullRequest || b.PRNumber == 0 || b.MergedSHA != "" {
			return 0, "", false
		}
		pr, err := w.e.github.PullRequest(ctx, w.p.RepoFullName, b.PRNumber)
		if err != nil || pr.Merged || pr.State != "open" {
			return 0, "", false
		}
		return b.PRNumber, b.PRURL, true
	}
	return 0, "", false
}

// moveCounts is the move's check of its rows, as lines of its report; a
// failure where a collection holds fewer rows than its old tables did. With
// no RowCounter, the import's own checks stand for it: the engine ran them
// as it started, and /api/_schema reads only once it has.
func (w *work) moveCounts(ctx context.Context) ([]string, error) {
	m, err := w.migration(ctx)
	if err != nil {
		return nil, err
	}
	sql, ok, err := w.headFile(ctx, w.e.cfg.Branch, buildtask.ImportSQL)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fail("The app's %s is not on %s, so its rows cannot be checked.", buildtask.ImportSQL, w.e.cfg.Branch)
	}
	facts := buildtask.ReadImport(string(sql))
	if missing := facts.Uncovered(m.OldTables); len(missing) > 0 || len(facts.Checks) == 0 {
		return nil, fail("The app's import does not count every old table's rows: %s.", strings.Join(missing, ", "))
	}
	var lines []string
	for t, why := range facts.NotCopied {
		lines = append(lines, fmt.Sprintf("public.%s: not copied (%s)", t, why))
	}
	sort.Strings(lines)
	counter := w.e.cfg.RowCounts
	if counter == nil {
		for _, c := range facts.Checks {
			lines = append(lines, fmt.Sprintf("%s → app.%s: counted equal by the import as the engine started", publicTables(c.Tables), c.Collection))
		}
		return lines, nil
	}
	var tables, colls []string
	for _, c := range facts.Checks {
		tables = append(tables, c.Tables...)
		colls = append(colls, c.Collection)
	}
	var old, moved map[string]int64
	refused, err := w.try(ctx, func() error {
		var err error
		old, moved, err = counter.RowCounts(ctx, w.p, tables, colls)
		return err
	})
	if refused != nil {
		return nil, fail("RAK could not count the moved app's rows: %s.", cause(refused))
	}
	if err != nil {
		return nil, err
	}
	var short []string
	for _, c := range facts.Checks {
		want := c.Want(old)
		got := moved[c.Collection]
		lines = append(lines, fmt.Sprintf("%s: %d rows → app.%s: %d rows", publicTables(c.Tables), want, c.Collection, got))
		// People may have added rows since the engine started; none may be
		// missing.
		if got < want {
			short = append(short, fmt.Sprintf("app.%s has %d rows, and %s had %d", c.Collection, got, publicTables(c.Tables), want))
		}
	}
	if len(short) > 0 {
		return lines, fail("The app is live on the engine, but its rows do not add up: %s.", strings.Join(short, "; "))
	}
	return lines, nil
}

// publicTables is tables as "public.a + public.b".
func publicTables(tables []string) string {
	parts := make([]string, len(tables))
	for i, t := range tables {
		parts[i] = "public." + t
	}
	return strings.Join(parts, " + ")
}

// moveCheckPaths are what the move's checks ask the live app, in order.
var moveCheckPaths = []string{"/healthz", "/api/_schema"}

// moveChecks is the move's smoke stage: the app on the engine answers
// /healthz, reads /api/_schema (the engine has started, its import run),
// and holds its rows; the move is done once all three pass.
func (w *work) moveChecks(ctx context.Context) error {
	start, err := w.stageStart(ctx, "Checking the app on rak-engine: /healthz, /api/_schema and its rows.")
	if err != nil {
		return err
	}
	failed := 0
	why := "its web service still had no address"
	for {
		app, err := w.e.infra.Application(ctx, w.p.AppID)
		switch {
		case err != nil && permanent(err):
			return fail("Inframan could not read the app: %s.", cause(err))
		case err != nil:
			if lerr := readFailed(&failed, err); lerr != nil {
				return lerr
			}
		default:
			failed = 0
			if host := webHost(app); host != "" {
				ok := true
				for _, path := range moveCheckPaths {
					good, said := w.askMove(ctx, host, path)
					if !good {
						ok, why = false, said
						break
					}
				}
				if ok {
					lines, err := w.moveCounts(ctx)
					if err != nil {
						return err
					}
					if err := w.event(ctx, "The app answers on rak-engine: /healthz answers, /api/_schema reads, and its rows add up."); err != nil {
						return err
					}
					w.moveLines = lines
					return w.advance(ctx, store.StageDone)
				}
			}
			if w.now().Sub(start) >= w.e.cfg.SmokeWait {
				return fail("The app was released on rak-engine, but after %s %s.", minutes(w.e.cfg.SmokeWait), why)
			}
		}
		if err := w.wait(ctx); err != nil {
			return err
		}
	}
}

// askMove says whether the app answers path with 200 (a JSON object, for
// /api/_schema), and what it said where not.
func (w *work) askMove(ctx context.Context, host, path string) (bool, string) {
	if path != "/api/_schema" {
		ok, said, _ := w.ask(ctx, host, path)
		return ok, said
	}
	shown := "https://" + host + path
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, w.e.cfg.SmokeURL(host, path), nil)
	if err != nil {
		return false, shown + " still could not be asked"
	}
	req.Header.Set("User-Agent", "rak-smoke")
	resp, err := w.e.cfg.HTTP.Do(req)
	if err != nil {
		return false, shown + " still did not answer"
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Sprintf("%s still answered %d, not 200", shown, resp.StatusCode)
	}
	var doc map[string]any
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&doc); err != nil || doc == nil {
		return false, shown + " still did not read as the engine's schema"
	}
	return true, ""
}

// moveDone ends a move whose checks passed: the move live and the project's
// backend the engine's in one write, the project's address kept, the owner
// told their app has moved, and the next move started.
func (w *work) moveDone(ctx context.Context) error {
	m, err := w.migration(ctx)
	if err != nil {
		return err
	}
	moves, _ := w.moves()
	var app inframan.Application
	refused, err := w.try(ctx, func() error {
		var err error
		app, err = w.e.infra.Application(ctx, w.p.AppID)
		return err
	})
	if refused != nil {
		return fail("Inframan could not read the app: %s.", cause(refused))
	}
	if err != nil {
		return err
	}
	live := w.p.LiveURL
	if host := webHost(app); host != "" {
		live = "https://" + host
	}
	lines := w.moveLines
	if lines == nil {
		// Resumed past its checks by another process: they are read again.
		if lines, err = w.moveCounts(ctx); err != nil {
			return err
		}
	}
	report := w.moveReport(ctx, "The app is live on rak-engine at "+live+": its backend is backend/app.yaml now.", lines)
	if err := moves.FinishEngineMigration(ctx, m.ID, store.MigrationLive, report, "", w.b.CostMicros); err != nil {
		return err
	}
	// The app on the engine is a version of its own: one before it is no
	// version it can go back to (store.RestoreProblem).
	if err := w.recordVersion(ctx); err != nil {
		return err
	}
	if live != w.p.LiveURL {
		if err := w.updateProject(ctx, func(p *store.Project) { p.LiveURL = live }); err != nil {
			return err
		}
	}
	w.recordAppURLs(ctx, app)
	if err := w.event(ctx, "The app is live on rak-engine at %s.", live); err != nil {
		return err
	}
	t := w.now()
	w.b.Status, w.b.Error, w.b.FinishedAt = store.BuildSucceeded, "", &t
	if err := w.finish(ctx, nil, w.movedNotice(live)); err != nil {
		return err
	}
	w.startNextMove(ctx)
	return errDone
}

// moveReport is a move's report: what came of it, the builder's report,
// RAK's checks, and its pull request.
func (w *work) moveReport(ctx context.Context, said string, lines []string) string {
	var b strings.Builder
	b.WriteString(said + "\n\n")
	if w.b.RunID != "" {
		if run, err := w.e.infra.AgentRun(ctx, w.b.RunID); err == nil {
			b.WriteString(runReport(run) + "\n")
		} else {
			b.WriteString("The builder's report could not be read: " + cause(err) + ".\n\n")
		}
	}
	if len(lines) > 0 {
		b.WriteString("RAK's checks: /healthz answered, /api/_schema read, and the rows:\n")
		for _, l := range lines {
			b.WriteString("- " + l + "\n")
		}
		b.WriteString("\n")
	}
	if w.b.PRNumber > 0 {
		fmt.Fprintf(&b, "Pull request #%d: %s\n", w.b.PRNumber, w.b.PRURL)
	}
	return strings.TrimSpace(b.String())
}

// movedNotice is the owner's word that their app has moved.
func (w *work) movedNotice(live string) *noticeDraft {
	d := &noticeDraft{}
	d.card = store.NoticeCard{Event: store.NoticeMoved, BuildID: w.b.ID, BuildKind: w.b.Kind, URL: live}
	d.said = fmt.Sprintf("RAK moved your app onto its new engine: it works as before, with all its data, at %s. "+
		"Its admin is at %s/admin.", live, strings.TrimRight(live, "/"))
	return d
}

// moveFailed ends a move that did not make it, with sentence: the default
// branch put back as it was where the move was merged, the move failed with
// its report, the build failed, and the project as it was: the owner is not
// told, as their app serves as it did.
func (w *work) moveFailed(ctx context.Context, sentence string) error {
	m, err := w.migration(ctx)
	var f failure
	if errors.As(err, &f) {
		m, err = store.EngineMigration{}, nil // no move to end: the build alone
	}
	if err != nil {
		return err
	}
	back := w.putBack(ctx)
	said := strings.TrimSpace(sentence + " " + back)
	if err := w.event(ctx, "%s", said); err != nil {
		return err
	}
	if m.ID != "" {
		moves, _ := w.moves()
		if err := moves.FinishEngineMigration(ctx, m.ID, store.MigrationFailed, w.moveReport(ctx, said, nil), said, w.b.CostMicros); err != nil {
			return err
		}
	}
	w.stopRun(ctx)
	t := w.now()
	w.b.Status, w.b.Error, w.b.FinishedAt = store.BuildFailed, said, &t
	if err := w.finish(ctx, nil, nil); err != nil {
		return err
	}
	w.startNextMove(ctx)
	return nil
}

// putBack puts the default branch back as it was before the move's merge,
// so the repository says what serves; what came of it, in a sentence ("" for
// a move never merged).
func (w *work) putBack(ctx context.Context) string {
	if w.b.MergedSHA == "" {
		return "Nothing was merged: the Go backend serves as it did."
	}
	r, ok := w.e.github.(Reverter)
	if !ok {
		return fmt.Sprintf("Revert its merge (%s) on %s by hand before the app's next change: RAK cannot.", short(w.b.MergedSHA), w.e.cfg.Branch)
	}
	var sha string
	refused, err := w.try(ctx, func() error {
		var err error
		sha, err = r.RevertHead(ctx, w.p.RepoFullName, w.e.cfg.Branch, w.b.MergedSHA, revertMessage)
		return err
	})
	if refused == nil && err == nil {
		w.e.cfg.Log.Info("orchestrator: a move that did not go live was put back", "build", w.b.ID, "repository", w.p.RepoFullName, "commit", sha)
		return fmt.Sprintf("RAK put %s back as it was before the move (%s), so the Go backend is what it holds and what serves.", w.e.cfg.Branch, short(sha))
	}
	if refused == nil {
		refused = err
	}
	return fmt.Sprintf("RAK could not put %s back (%s): revert its merge (%s) by hand before the app's next change.",
		w.e.cfg.Branch, cause(refused), short(w.b.MergedSHA))
}

// short is a commit's short SHA.
func short(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

// startNextMove starts the next move, as this one has ended; one that cannot
// be started now is started at RunEngineMigrations' next look.
func (w *work) startNextMove(ctx context.Context) {
	if _, err := w.e.StepEngineMigrations(ctx); err != nil && ctx.Err() == nil {
		w.e.cfg.Log.Warn("orchestrator: the next move was not started; the next look starts it", "err", err)
	}
}

// RunEngineMigrations starts the next move onto the engine whenever none
// runs, every MoveEvery, until ctx ends; a look that fails is logged, and
// the next one tries again.
func (e *Engine) RunEngineMigrations(ctx context.Context) error {
	if _, ok := e.store.(store.EngineMigrations); !ok {
		return nil
	}
	for {
		if _, err := e.StepEngineMigrations(ctx); err != nil && ctx.Err() == nil {
			e.cfg.Log.Error("orchestrator: the moves onto the engine could not be looked at", "err", err)
		}
		if e.cfg.Sleep(ctx, e.cfg.MoveEvery) != nil {
			return nil
		}
	}
}

// StepEngineMigrations is one look at the moves: a running move whose build
// ended without ending it (its process stopped between the two) is ended
// as its build did, and the next is started where none runs. started says
// one was.
func (e *Engine) StepEngineMigrations(ctx context.Context) (started bool, err error) {
	moves, ok := e.store.(store.EngineMigrations)
	if !ok {
		return false, nil
	}
	running, _, err := moves.EngineMigrations(ctx, store.EngineMigrationQuery{State: store.MigrationRunning, Page: store.Page{Page: 1, Limit: 10}})
	if err != nil {
		return false, err
	}
	for _, m := range running {
		if err := e.settleMove(ctx, moves, m); err != nil {
			return false, err
		}
	}
	m, started, err := moves.StartNextEngineMigration(ctx)
	if err != nil {
		return false, err
	}
	if started {
		e.cfg.Log.Info("orchestrator: a move onto the engine started", "move", m.ID, "project", m.ProjectID, "build", m.BuildID)
	}
	return started, nil
}

// settleMove ends a running move whose build has ended as the build did.
func (e *Engine) settleMove(ctx context.Context, moves store.EngineMigrations, m store.EngineMigration) error {
	if m.BuildID == "" {
		return moves.FinishEngineMigration(ctx, m.ID, store.MigrationFailed, "", "Its build is gone.", m.CostMicros)
	}
	b, err := e.store.Build(ctx, m.BuildID)
	if errors.Is(err, store.ErrNotFound) {
		return moves.FinishEngineMigration(ctx, m.ID, store.MigrationFailed, "", "Its build is gone.", m.CostMicros)
	}
	if err != nil || !ended(b) {
		return err
	}
	state, why := store.MigrationFailed, b.Error
	switch b.Status {
	case store.BuildCancelled:
		state = store.MigrationStopped
	case store.BuildSucceeded:
		// A move build succeeds only once its move is live; one that did
		// otherwise is read by where the project is.
		if backend, err := moves.ProjectBackend(ctx, b.ProjectID); err == nil && backend == store.BackendEngine {
			state, why = store.MigrationLive, ""
		} else {
			why = "Its build ended without the app on the engine."
		}
	}
	if why == "" && state != store.MigrationLive {
		why = "Its build ended without saying why."
	}
	e.cfg.Log.Warn("orchestrator: a move's build ended without ending it", "move", m.ID, "build", b.ID, "state", state)
	return moves.FinishEngineMigration(ctx, m.ID, state, why, why, b.CostMicros)
}

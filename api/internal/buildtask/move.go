package buildtask

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// A move of a live app's Go backend onto rak-engine (docs/plans/
// engine-switch.md, part M; store.BuildMoveToEngine): one run of the
// project's builder, told in four steps what docs/plans/rak-engine.md's
// week 1 did by hand for Sidhpura's app, and when to stop. RAK commits the
// engine's format (EngineFormat) and the engine's Dockerfile for the app
// (MoveDockerfile) before the run, and checks the pull request against
// this brief before it merges it (ReadImport, GoTables).

// KindMove is a move of the app's backend onto rak-engine.
const KindMove Kind = "move_to_engine"

// The files a move reads and writes.
const (
	// EngineFormat is rak-engine's whole app.yaml format (engine/FORMAT.md),
	// which RAK commits before the run.
	EngineFormat = ".rak/engine.md"
	// MoveDockerfile is the engine's root Dockerfile for the app, with its
	// import, which RAK commits before the run: the pull request's
	// Dockerfile is it, byte for byte.
	MoveDockerfile = ".rak/move/Dockerfile"
	// MoveDir is where RAK leaves MoveDockerfile, which the pull request
	// deletes.
	MoveDir = ".rak/move/"
	// AppYAML is the app's backend once moved, and ImportSQL its rows'
	// copy, run once by the engine.
	AppYAML   = "backend/app.yaml"
	ImportSQL = "backend/import.sql"
	// ClientCommand writes EngineClient from AppYAML with rak_engine_client
	// (.rak/client.sh, which RAK keeps), so the builder never types it out.
	ClientCommand = "sh .rak/client.sh"
	// KeepGoing is the move's rule for a long run: the move is one run's
	// work, and a run that ends with a report of what is left loses it.
	KeepGoing = "The move is long, and your context is summarised several times as you go. After each summary, go on with " +
		"the next thing it says is left: never end the run with a report of what is still to do. End it only with the pull " +
		"request open (Step 4), or stopped by the stop rule (Step 1). Where something of the workspace, not the engine, stops " +
		"you (a command you need fails, a tool is missing), end as the stop rule does, naming it: " +
		`{"published": {"none": "` + StopPrefix + ` the workspace: <what stopped you>"}}` + ", then your report. Never open the " +
		"pull request with a frontend you could not build and test."
	// EngineClient is the typed client made from AppYAML
	// (rak_engine_client), which the pages call the server through.
	EngineClient = "frontend/src/rak/engine.ts"
	// GoMigrations is where the template's Go backend makes its tables.
	GoMigrations = "backend/internal/db/migrations.go"
	// GoModule is the Go backend's module, which the pull request deletes.
	GoModule = "backend/go.mod"
	// MoveTitle is the pull request's title.
	MoveTitle = "Move to rak-engine"
	// StopPrefix begins the builder's word that it stopped: rak_next_task's
	// published.none for a move.
	StopPrefix = "Stopped:"
)

// RAKKitTables are RAK Kit's, in every app's database beside its own: never
// copied, changed or named by an import.
var RAKKitTables = []string{"users", "sessions"}

// MoveFacts are what a move's brief names of the app.
type MoveFacts struct {
	// Tables are the Go backend's tables, as RAK read them from
	// GoMigrations; none where it could not.
	Tables []string
}

// The four steps' headings and the stop rule, which the brief holds and a
// test holds it to.
const (
	MoveStep1 = "Step 1. Write backend/app.yaml"
	MoveStep2 = "Step 2. Write backend/import.sql"
	MoveStep3 = "Step 3. Call the server through the engine's client"
	MoveStep4 = "Step 4. Swap the server, and open the pull request"
	// StopRule is when the builder stops, and what it does then.
	StopRule = "The stop rule: where the engine cannot say something backend/ does"
)

// CountCheck is the import's check of one collection, as the brief writes
// it: the rows of the old tables (summed, where several go into one) against
// the collection's. ReadImport reads it back.
const CountCheck = `DO $$ BEGIN
  IF (SELECT count(*) FROM public.orders) <> (SELECT count(*) FROM app.orders) THEN
    RAISE EXCEPTION 'rak-move: public.orders has % rows, app.orders has %', (SELECT count(*) FROM public.orders), (SELECT count(*) FROM app.orders);
  END IF;
END $$;`

// NotCopiedLine is how the import says a table is not copied, and why.
const NotCopiedLine = "-- rak-move: not copied: public.<table>: <why>"

// Move is the brief of a move, as the run's input and rak_next_task say it.
func Move(f MoveFacts) Answer {
	var b strings.Builder
	b.WriteString("Move this app's backend onto rak-engine, in one pull request, keeping what every page does and every row of " +
		"its data. The app is live: its Go backend (backend/) serves real people from its database. Once moved, the " +
		"backend is backend/app.yaml and nothing else, run by rak-engine: where this task and your prompt differ about " +
		"the backend, this task wins; everything else your prompt says still holds.\n\n")
	b.WriteString("First read " + EngineFormat + ": the whole app.yaml format, what each refusal looks like, and two whole " +
		"examples. Then run `" + MapCommand + "`, and read backend/ by the map's ranges.\n\n")
	if len(f.Tables) > 0 {
		fmt.Fprintf(&b, "Its tables, as %s makes them: %s; and any other table its Go code makes. ", GoMigrations, strings.Join(f.Tables, ", "))
	} else {
		fmt.Fprintf(&b, "Its tables are those %s, and any other Go code of backend/, makes. ", GoMigrations)
	}
	b.WriteString("RAK Kit's users and sessions are not the app's: never copy, change or name them.\n\n")
	b.WriteString(KeepGoing + "\n\n")

	b.WriteString(MoveStep1 + ", saying everything backend/ does.\n")
	b.WriteString("- Go through backend/ route by route (every mux.Handle and HandleFunc): what each reads, writes and answers, " +
		"who may call it (anyone, a signed-in person, staff behind a.Admin.Require, an owner) and every check it makes.\n")
	b.WriteString("- Each table is a collection: each column a field of its type (text, int, money for rupees, bool, time, a ref " +
		"to another collection), with its key, uniques, defaults and limits.\n")
	b.WriteString("- Each rule is the file's: who may do what as roles and access; a check as a rule whose message is the " +
		"refusal's sentence exactly as the Go code writes it, word for word; a status the handlers move as a flow; an order " +
		"placed as checkout; a read across tables as a view, totals as a report, a CSV as an export, a timed job as a flow's timer.\n")
	b.WriteString("- The admin is the engine's, at /admin: give the staff their role (from: staff, which reads ADMIN_STAFF, and " +
		"auth.admin_pin: ADMIN_PIN where the app has a PIN), and write no admin route.\n")
	b.WriteString("- Check the file with rak_check_app_yaml, and fix what it names until it names nothing.\n")
	b.WriteString("- " + StopRule + " (a route, a rule, a refusal's sentence, a job, a call to another service), do not stop " +
		"at the first: note it, and go on through every route and job of backend/ to the last, writing app.yaml as far as the " +
		"format says it, so your report names everything the engine cannot say, not only the first. Then stop. Change " +
		"nothing: commit nothing and open no pull request. Call rak_next_task with " +
		`{"published": {"none": "` + StopPrefix + ` <every thing the engine cannot say, each in a few words, separated by ; >"}}` +
		" (600 characters at most in all: name each thing briefly there, and in full in the report), then end the run with " +
		"your report: each thing, the file and line of backend/ that does it, and what the engine would need to say it; and " +
		"which routes and jobs you went through, so none is left unread.\n\n")

	b.WriteString(MoveStep2 + ". The engine runs it once, in one transaction, as the app first starts on it, after it has " +
		"made its tables (app.<collection>) and before its seeds; any error stops the start, and the old version goes on serving.\n")
	b.WriteString("- For every table, every row: `INSERT INTO app.<collection> (<columns>) SELECT <columns> FROM public.<table> " +
		"ORDER BY created_at, id;` oldest first, as the engine numbers rows in the order they are inserted.\n")
	b.WriteString("- Keep each row's id (as text), each ref as the target's key or id as app.yaml compares it, created_at and " +
		"updated_at, each flow's state and <flow>_since, and each order code's number in its sequence field: the engine moves " +
		"every sequence past the largest number it finds.\n")
	b.WriteString("- A profile's user is the RAK Kit user's id the old row names (its user_id), as text.\n")
	b.WriteString("- Write none of the columns the engine keeps but id, created_at, updated_at and <flow>_since: never _seq.\n")
	b.WriteString("- Read the old tables, never change them: no UPDATE, DELETE, DROP, ALTER or TRUNCATE of a table outside app. " +
		"They stay as they are, and the app can go back to them.\n")
	b.WriteString("- End it with one count check for each collection, in exactly this form, the old table first (tables merged " +
		"into one collection are summed, `(SELECT count(*) FROM public.a) + (SELECT count(*) FROM public.b)`; an old table " +
		"whose rows become one row, as key/value settings become a singleton, is counted `(SELECT least(count(*), 1) FROM " +
		"public.<table>)`):\n\n" + CountCheck + "\n\n")
	b.WriteString("- A table none of whose rows are the app's data any more is not copied: say so in a line of its own, `" +
		NotCopiedLine + "`, and in your report. Every other table is copied and checked.\n\n")

	b.WriteString(MoveStep3 + ", page by page, keeping what every page does and shows.\n")
	b.WriteString("- Make the client with `" + ClientCommand + "`: it calls rak_engine_client with backend/app.yaml and writes " +
		EngineClient + " as it comes, so never type the client out. Run it again whenever app.yaml changes. The pages call " +
		"the server only through it: no fetch of /api of their own, but RAK Kit's sign-in and uploads (src/rak/), which stay " +
		"as they are.\n")
	b.WriteString("- Each call goes to its engine route (a list, a record, a create, an update, a flow's step, an action, a view, " +
		"a report, an export); map the old fields onto the engine's in the page's code, so each page shows what it did.\n")
	b.WriteString("- Delete the hand-written admin pages and their routes: the admin is the engine's. Where the old admin was " +
		"linked (a menu, a footer, /admin in the router), link to /admin.\n")
	b.WriteString("- Run the frontend's tests and build (npm test, npm run build), and fix what fails.\n\n")

	b.WriteString(MoveStep4 + ".\n")
	b.WriteString("- Copy " + MoveDockerfile + " over the root Dockerfile, byte for byte (`cp " + MoveDockerfile + " Dockerfile`), " +
		"and delete " + MoveDir + ": it makes the app's image FROM rak-engine with backend/app.yaml, backend/import.sql and the " +
		"frontend's build.\n")
	b.WriteString("- Delete every Go file under backend/, backend/go.mod and backend/go.sum; keep backend/app.yaml and " +
		"backend/import.sql. Leave inframan.yaml, SPEC.md and the files RAK writes as they are.\n")
	b.WriteString(`- Open the pull request titled "` + MoveTitle + `", its body your report: each route of the old backend and ` +
		"what says it now, each table and its collection, and what a person should check. Then call rak_next_task with it.")
	return Answer{Task: KindMove, WhatToDo: b.String()}
}

// The words of a move's end, as rak_next_task answers it.
const (
	moveStoppedWords = "RAK has your report that the engine cannot say this: the move stops, and nothing of the app " +
		"changes. End the run with your report: every thing the engine cannot say, and the file and line of backend/ that does it"
)

// createTableRE is a table a Go migration makes.
var createTableRE = regexp.MustCompile(`(?i)\bCREATE\s+TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?(?:public\.)?"?([A-Za-z_][A-Za-z0-9_]*)"?`)

// GoTables are the tables a Go backend's migrations (GoMigrations) make,
// in the order they first appear, RAK Kit's left out.
func GoTables(src string) []string {
	seen := map[string]bool{}
	for _, t := range RAKKitTables {
		seen[t] = true
	}
	var out []string
	for _, m := range createTableRE.FindAllStringSubmatch(src, -1) {
		name := strings.ToLower(m[1])
		if !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	return out
}

// ImportCheck is one count check of an import: the old tables whose rows a
// collection holds.
type ImportCheck struct {
	Tables     []string
	Collection string
	// Single are the tables of Tables counted as one row at most
	// (`least(count(*), 1)`): an old table whose rows become one row of
	// the collection, as key/value settings become a singleton.
	Single []string
}

// Want is the rows the collection must hold, given each old table's.
func (c ImportCheck) Want(old map[string]int64) int64 {
	var want int64
	for _, t := range c.Tables {
		n := old[t]
		if slices.Contains(c.Single, t) && n > 1 {
			n = 1
		}
		want += n
	}
	return want
}

// ImportFacts are what RAK reads of an import.sql.
type ImportFacts struct {
	// Checks are its count checks, in order.
	Checks []ImportCheck
	// NotCopied are the tables it says it does not copy, and why.
	NotCopied map[string]string
	// Writes are its statements that would change a table outside app.,
	// which an import never has.
	Writes []string
}

var (
	// ifCompareRE is an IF comparing two counts, either side first; each
	// side is read by appSideRE and publicSideRE.
	ifCompareRE   = regexp.MustCompile(`(?is)\bIF\s+([^;]+?)\s*<>\s*([^;]+?)\s*THEN`)
	appSideRE     = regexp.MustCompile(`(?is)^\(\s*SELECT\s+count\s*\(\s*\*\s*\)\s+FROM\s+app\."?([A-Za-z_][A-Za-z0-9_]*)"?\s*\)$`)
	publicPart    = `\(\s*SELECT\s+(?:count\s*\(\s*\*\s*\)|least\s*\(\s*count\s*\(\s*\*\s*\)\s*,\s*1\s*\))\s+FROM\s+public\.[^)]*\)`
	publicSideRE  = regexp.MustCompile(`(?is)^` + publicPart + `(?:\s*\+\s*` + publicPart + `)*$`)
	publicPartRE  = regexp.MustCompile(`(?is)SELECT\s+(count\s*\(\s*\*\s*\)|least\s*\(\s*count\s*\(\s*\*\s*\)\s*,\s*1\s*\))\s+FROM\s+public\."?([A-Za-z_][A-Za-z0-9_]*)"?`)
	notCopiedRE   = regexp.MustCompile(`(?im)^\s*--\s*rak-move:\s*not\s+copied:\s*public\."?([A-Za-z_][A-Za-z0-9_]*)"?\s*:\s*(.+?)\s*$`)
	writeRE       = regexp.MustCompile(`(?i)\b(UPDATE|DELETE\s+FROM|DROP\s+TABLE|ALTER\s+TABLE|TRUNCATE(?:\s+TABLE)?)\s+(?:ONLY\s+)?(?:IF\s+EXISTS\s+)?("?[A-Za-z_][A-Za-z0-9_]*"?(?:\."?[A-Za-z_][A-Za-z0-9_]*"?)?)`)
	lineCommentRE = regexp.MustCompile(`--[^\n]*`)
)

// ReadImport reads an import.sql's count checks, the tables it says it does
// not copy, and any statement of it that would change a table outside app.
func ReadImport(sql string) ImportFacts {
	f := ImportFacts{NotCopied: map[string]string{}}
	for _, m := range notCopiedRE.FindAllStringSubmatch(sql, -1) {
		f.NotCopied[strings.ToLower(m[1])] = strings.TrimSpace(m[2])
	}
	code := lineCommentRE.ReplaceAllString(sql, "")
	for _, m := range ifCompareRE.FindAllStringSubmatch(code, -1) {
		if c, ok := countCheck(m[1], m[2]); ok {
			f.Checks = append(f.Checks, c)
		} else if c, ok := countCheck(m[2], m[1]); ok {
			f.Checks = append(f.Checks, c)
		}
	}
	for _, m := range writeRE.FindAllStringSubmatch(code, -1) {
		target := strings.ToLower(strings.ReplaceAll(m[2], `"`, ""))
		if strings.HasPrefix(target, "app.") {
			continue
		}
		f.Writes = append(f.Writes, strings.Join(strings.Fields(m[1]), " ")+" "+target)
	}
	return f
}

// countCheck reads an IF's comparison as a count check: the old tables'
// rows (public) against the collection's (app).
func countCheck(public, app string) (ImportCheck, bool) {
	public, app = strings.TrimSpace(public), strings.TrimSpace(app)
	a := appSideRE.FindStringSubmatch(app)
	if a == nil || !publicSideRE.MatchString(public) {
		return ImportCheck{}, false
	}
	c := ImportCheck{Collection: strings.ToLower(a[1])}
	for _, t := range publicPartRE.FindAllStringSubmatch(public, -1) {
		name := strings.ToLower(t[2])
		c.Tables = append(c.Tables, name)
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(t[1])), "least") {
			c.Single = append(c.Single, name)
		}
	}
	return c, true
}

// Counted is every old table the import's checks count.
func (f ImportFacts) Counted() map[string]bool {
	out := map[string]bool{}
	for _, c := range f.Checks {
		for _, t := range c.Tables {
			out[t] = true
		}
	}
	return out
}

// Uncovered is the tables of want the import neither counts nor says it
// does not copy, sorted.
func (f ImportFacts) Uncovered(want []string) []string {
	counted := f.Counted()
	var out []string
	for _, t := range want {
		t = strings.ToLower(t)
		if !counted[t] && f.NotCopied[t] == "" {
			out = append(out, t)
		}
	}
	sort.Strings(out)
	return out
}

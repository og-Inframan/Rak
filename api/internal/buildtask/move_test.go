package buildtask

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/og-inframan/rak/api/internal/store"
)

func TestTheMoveBriefNamesEachStepAndTheStopRule(t *testing.T) {
	a := Move(MoveFacts{Tables: []string{"products", "orders", "order_items"}})
	if a.Task != KindMove || a.Input() != a.WhatToDo {
		t.Fatalf("the answer %+v", a)
	}
	brief := a.WhatToDo
	// The four steps, in order, then nothing after the last but its own.
	at := -1
	for _, step := range []string{MoveStep1, MoveStep2, MoveStep3, MoveStep4} {
		i := strings.Index(brief, step)
		if i < 0 {
			t.Fatalf("the brief does not name %q", step)
		}
		if i <= at {
			t.Fatalf("%q is out of order", step)
		}
		at = i
	}
	// The stop rule is in step 1, before step 2: it says what stops the
	// move, that nothing changes, and how to say so.
	stop := strings.Index(brief, StopRule)
	if stop < 0 || stop > strings.Index(brief, MoveStep2) {
		t.Fatalf("the stop rule is not step 1's: %d", stop)
	}
	rule := brief[stop:strings.Index(brief, MoveStep2)]
	for _, want := range []string{"stop", "Change nothing", "commit nothing and open no pull request",
		`{"published": {"none": "` + StopPrefix, "end the run with your report", "the file and line of backend/",
		// Before it stops it reads every route and job, so one try names
		// every gap, not only the first.
		"do not stop at the first", "every route and job of backend/ to the last", "everything the engine cannot say, not only the first",
		"every thing the engine cannot say", "600 characters at most in all", "which routes and jobs you went through"} {
		if !strings.Contains(rule, want) {
			t.Fatalf("the stop rule does not say %q:\n%s", want, rule)
		}
	}
	for _, want := range []string{
		// What it reads first, and what it names of the app.
		EngineFormat, MapCommand, "products, orders, order_items", "RAK Kit's users and sessions are not the app's",
		// Step 1: every route, rule and refusal sentence, and the check.
		"route by route", "refusal's sentence exactly as the Go code writes it", "rak_check_app_yaml", "/admin",
		// Step 2: the import's rules and its count check.
		"INSERT INTO app.<collection>", "ORDER BY created_at, id", "never _seq", "sequence", "never change them",
		CountCheck, NotCopiedLine,
		// Step 3: the client, page by page, the admin's link.
		"rak_engine_client", EngineClient, "page by page", "link to /admin", "npm test",
		// Step 4: the Dockerfile, the Go code gone, the pull request.
		"cp " + MoveDockerfile + " Dockerfile", "backend/go.mod", `titled "` + MoveTitle + `"`, "rak_next_task",
	} {
		if !strings.Contains(brief, want) {
			t.Fatalf("the brief does not say %q", want)
		}
	}
	// It fits a run's input with room for the run's marker line (Inframan
	// refuses an input past 16,000 characters).
	if n := utf8.RuneCountInString(brief); n > 14000 {
		t.Fatalf("the brief is %d characters", n)
	}
	// With no tables read, it says where they are.
	if none := Move(MoveFacts{}).WhatToDo; !strings.Contains(none, "Its tables are those "+GoMigrations) {
		t.Fatalf("with no tables: %s", none[:300])
	}
}

func TestAMoveBuildsTaskIsTheBriefAndItsStopIsDone(t *testing.T) {
	b := store.Build{ID: "b1", Kind: store.BuildMoveToEngine, Status: store.BuildRunning, Attempt: 1}
	a, ready, err := Next(context.Background(), nil, b, 0)
	if err != nil || !ready || a.Task != KindMove || !strings.Contains(a.WhatToDo, MoveStep4) {
		t.Fatalf("the move's task %+v %v %v", a, ready, err)
	}
	b.PublishedSeq, b.PublishedNone = 1, StopPrefix+" a call to the courier's API"
	a, _, _ = Next(context.Background(), nil, b, 0)
	if a.Task != KindDone || !strings.Contains(a.WhatToDo, "the move stops, and nothing of the app changes") {
		t.Fatalf("its stop %+v", a)
	}
	b.PublishedNone, b.PublishedPR = "", 7
	if a, _, _ = Next(context.Background(), nil, b, 0); a.Task != KindDone || !strings.Contains(a.WhatToDo, "merges and releases") {
		t.Fatalf("its pull request %+v", a)
	}
}

func TestGoTablesAreReadFromTheMigrations(t *testing.T) {
	src := "var Migrations = []string{\n" +
		"\t`CREATE TABLE IF NOT EXISTS products (id uuid PRIMARY KEY)`,\n" +
		"\t`create table \"orders\" (id uuid)`,\n" +
		"\t`CREATE TABLE IF NOT EXISTS public.order_items (id uuid)`,\n" +
		"\t`CREATE TABLE IF NOT EXISTS users (id uuid)`,\n" +
		"\t`CREATE INDEX IF NOT EXISTS orders_at ON orders (created_at)`,\n" +
		"\t`CREATE TABLE IF NOT EXISTS products (id uuid)`,\n}\n"
	if got, want := GoTables(src), []string{"products", "orders", "order_items"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("GoTables %v, want %v", got, want)
	}
}

func TestAnImportsChecksAreRead(t *testing.T) {
	sql := `-- Copy the bakery.
INSERT INTO app.products (id, name, price, created_at) SELECT id::text, name, price, created_at FROM public.products ORDER BY created_at, id;
INSERT INTO app.orders (id, code, created_at) SELECT id::text, code, created_at FROM public.orders ORDER BY created_at, id;
INSERT INTO app.orders (id, code, created_at) SELECT id::text, code, created_at FROM public.old_orders ORDER BY created_at, id;
UPDATE app.orders SET status = 'placed' WHERE status = '';
-- rak-move: not copied: public.rate_limits: a minute's counters, not data.
-- UPDATE public.products SET name = '' (a comment is no statement)
` + CountCheck + `
DO $$ BEGIN
  IF (SELECT count(*) FROM public.orders) + (SELECT count(*) FROM public.old_orders) <> (SELECT count(*) FROM app.orders) THEN
    RAISE EXCEPTION 'rak-move: orders';
  END IF;
  IF (SELECT count(*) FROM public.products) <> (SELECT count(*) FROM app."products") THEN
    RAISE EXCEPTION 'rak-move: products';
  END IF;
END $$;`
	f := ReadImport(sql)
	want := []ImportCheck{
		{Tables: []string{"orders"}, Collection: "orders"},
		{Tables: []string{"orders", "old_orders"}, Collection: "orders"},
		{Tables: []string{"products"}, Collection: "products"},
	}
	if !reflect.DeepEqual(f.Checks, want) {
		t.Fatalf("the checks %+v", f.Checks)
	}
	if f.NotCopied["rate_limits"] != "a minute's counters, not data." || len(f.NotCopied) != 1 {
		t.Fatalf("not copied %v", f.NotCopied)
	}
	if len(f.Writes) != 0 {
		t.Fatalf("writes of app's tables, or a comment, read as an old table's: %v", f.Writes)
	}
	if got := f.Uncovered([]string{"products", "orders", "old_orders", "rate_limits", "customers"}); !reflect.DeepEqual(got, []string{"customers"}) {
		t.Fatalf("uncovered %v", got)
	}
	// What changes an old table is read, whichever way it is written.
	bad := ReadImport("DELETE FROM public.orders WHERE true;\nUPDATE products SET x = 1;\nDROP TABLE IF EXISTS old_orders;\n" +
		"ALTER TABLE public.orders ADD COLUMN x int;\nTRUNCATE TABLE orders;\nUPDATE app.orders SET x = 1;")
	if got := bad.Writes; !reflect.DeepEqual(got, []string{"DELETE FROM public.orders", "UPDATE products", "DROP TABLE old_orders",
		"ALTER TABLE public.orders", "TRUNCATE TABLE orders"}) {
		t.Fatalf("writes %v", got)
	}
}

// A check written with the collection first is read as one written with
// the old table first, and an old table whose rows become one row
// (`least(count(*), 1)`) is wanted as one row at most: how Sidhpura's move
// wrote its import, which RAK refused as counting nothing.
func TestAnImportsChecksAreReadEitherWayRound(t *testing.T) {
	sql := `INSERT INTO app.business (id, name) SELECT 'business', max(value) FROM public.business WHERE key = 'name';
DO $$ BEGIN
  IF (SELECT count(*) FROM app.categories) <> (SELECT count(*) FROM public.categories) THEN
    RAISE EXCEPTION 'import: app.categories has % rows, public.categories has %', (SELECT count(*) FROM app.categories), (SELECT count(*) FROM public.categories);
  END IF;
END $$;
DO $$ BEGIN
  IF (SELECT count(*) FROM app.business) <> (SELECT least(count(*), 1) FROM public.business) THEN
    RAISE EXCEPTION 'import: app.business has % rows, public.business has key/value rows', (SELECT count(*) FROM app.business);
  END IF;
END $$;
DO $$ BEGIN
  IF (SELECT count(*) FROM app.orders) <> (SELECT count(*) FROM public.orders) + (SELECT count(*) FROM public.old_orders) THEN
    RAISE EXCEPTION 'import: orders';
  END IF;
END $$;`
	f := ReadImport(sql)
	want := []ImportCheck{
		{Tables: []string{"categories"}, Collection: "categories"},
		{Tables: []string{"business"}, Collection: "business", Single: []string{"business"}},
		{Tables: []string{"orders", "old_orders"}, Collection: "orders"},
	}
	if !reflect.DeepEqual(f.Checks, want) {
		t.Fatalf("the checks %+v", f.Checks)
	}
	if got := f.Uncovered([]string{"categories", "business", "orders", "old_orders"}); len(got) != 0 {
		t.Fatalf("uncovered %v", got)
	}
	old := map[string]int64{"business": 7, "orders": 3, "old_orders": 2}
	if got := f.Checks[1].Want(old); got != 1 {
		t.Errorf("business's key/value rows are wanted as %d rows", got)
	}
	if got := f.Checks[2].Want(old); got != 5 {
		t.Errorf("orders are wanted as %d rows", got)
	}
	if got := f.Checks[1].Want(map[string]int64{}); got != 0 {
		t.Errorf("an empty key/value table is wanted as %d rows", got)
	}
	// Two counts of the old tables, or of the collection, are no check.
	if none := ReadImport(`DO $$ BEGIN IF (SELECT count(*) FROM app.a) <> (SELECT count(*) FROM app.b) THEN RAISE EXCEPTION 'x'; END IF; END $$;
DO $$ BEGIN IF (SELECT count(*) FROM public.a) <> (SELECT count(*) FROM public.b) THEN RAISE EXCEPTION 'x'; END IF; END $$;`); len(none.Checks) != 0 {
		t.Fatalf("%+v read as checks", none.Checks)
	}
}

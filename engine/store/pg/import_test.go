package pg_test

import (
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store"
	"github.com/og-inframan/rak/engine/store/pg/pgtest"
)

// shopApp is a small shop: a keyed collection, a ref by key, an order code.
const shopApp = `
app: shop
collections:
  categories:
    key: slug
    fields:
      slug: { type: slug }
      name: text
  products:
    fields:
      name: text
      category: { type: ref, to: categories }
      price: money
  orders:
    fields:
      order_code: { type: sequence, prefix: "AD-", start: 1001 }
      product: { type: ref, to: products }
      qty: int
    flows:
      status:
        initial: pending
        transitions:
          done: { from: pending, to: done, by: system }
`

// oldTables are the tables an app's Go backend kept, in public.
const oldTables = `
CREATE TABLE public.categories (slug text PRIMARY KEY, name text NOT NULL);
CREATE TABLE public.products (id uuid PRIMARY KEY, name text NOT NULL, category text REFERENCES public.categories (slug), price_paise bigint NOT NULL);
CREATE TABLE public.orders (id uuid PRIMARY KEY, code text NOT NULL, product_id uuid REFERENCES public.products (id), qty int NOT NULL,
  status text NOT NULL, created_at timestamptz NOT NULL);
INSERT INTO public.categories VALUES ('drinks', 'Drinks'), ('snacks', 'Snacks');
INSERT INTO public.products VALUES ('11111111-1111-1111-1111-111111111111', 'Thums Up', 'drinks', 4000),
  ('22222222-2222-2222-2222-222222222222', 'Kurkure', 'snacks', 2000);
INSERT INTO public.orders VALUES
  ('aaaaaaaa-0000-0000-0000-000000000001', 'AD-1001', '11111111-1111-1111-1111-111111111111', 2, 'done', '2026-11-01 10:00+05:30'),
  ('aaaaaaaa-0000-0000-0000-000000000002', 'AD-1041', '22222222-2222-2222-2222-222222222222', 1, 'pending', '2026-11-02 10:00+05:30'),
  ('aaaaaaaa-0000-0000-0000-000000000003', 'AD-1007', '11111111-1111-1111-1111-111111111111', 5, 'pending', '2026-11-03 10:00+05:30');
`

// importSQL copies the old rows into the engine's tables, keeping ids,
// refs, times and the codes' numbers.
const importSQL = `-- Moving shop's rows into the engine's tables.
INSERT INTO app.categories (id, slug, name, created_at)
  SELECT gen_random_uuid()::text, slug, name, now() FROM public.categories;

/* a product's category is its slug, as the engine keeps a ref
   to a keyed collection */
INSERT INTO app.products (id, name, category, price, created_at)
  SELECT id::text, name, category, price_paise / 100.0, now() FROM public.products;

INSERT INTO app.orders (id, order_code, product, qty, status, created_at)
  SELECT id::text, code, product_id::text, qty, status, created_at FROM public.orders ORDER BY created_at;
`

// execSQL runs statements on url (the simple protocol: several at once).
func execSQL(t *testing.T, url, statements string) {
	t.Helper()
	conn, err := pgx.Connect(bg, url)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(bg)
	if _, err := conn.Exec(bg, statements); err != nil {
		t.Fatalf("%s: %v", statements, err)
	}
}

func shop(t *testing.T) *spec.App {
	t.Helper()
	app, err := spec.Parse([]byte(shopApp))
	if err != nil {
		t.Fatal(err)
	}
	return app
}

func importer(t *testing.T, db store.DB) store.Importer {
	t.Helper()
	im, ok := db.(store.Importer)
	if !ok {
		t.Fatal("pg is no store.Importer")
	}
	return im
}

func TestAnImportCopiesTheOldTablesOnce(t *testing.T) {
	url := pgtest.URL(t)
	execSQL(t, url, oldTables)
	db := openURL(t, url)
	app := shop(t)
	if err := db.Migrate(bg, app); err != nil {
		t.Fatal(err)
	}
	imp := store.Import{Name: "/app/import.sql", SQL: []byte(importSQL)}
	res, err := importer(t, db).Import(bg, app, imp)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Ran || len(res.SHA256) != 64 || res.Sequences["orders.order_code"] != 1041 {
		t.Fatalf("the first import: %+v", res)
	}
	// The old tables stay where they are; the engine's hold their rows.
	if got := sql(t, url, `SELECT count(*) FROM public.orders`); got[0] != "3" {
		t.Fatalf("the old orders: %v", got)
	}
	if got := strings.Join(sql(t, url, `SELECT order_code || ' ' || product || ' ' || status FROM app.orders ORDER BY order_code`), "; "); got !=
		"AD-1001 11111111-1111-1111-1111-111111111111 done; AD-1007 11111111-1111-1111-1111-111111111111 pending; AD-1041 22222222-2222-2222-2222-222222222222 pending" {
		t.Fatalf("the orders: %s", got)
	}
	if got := strings.Join(sql(t, url, `SELECT name || ' ' || category || ' ' || price FROM app.products ORDER BY name`), "; "); got != "Kurkure snacks 20.00; Thums Up drinks 40.00" {
		t.Fatalf("the products: %s", got)
	}
	// It is read through the store as any row is: a ref by its key.
	err = db.Tx(bg, func(tx store.Tx) error {
		r, err := tx.GetBy(bg, "orders", "order_code", "AD-1041")
		if err != nil {
			return err
		}
		if r["qty"] != int64(1) || r["status"] != "pending" {
			t.Errorf("AD-1041 as the store reads it: %v", r)
		}
		// The next code follows the imported ones.
		n, err := tx.NextSequence(bg, "orders.order_code", 1001)
		if err != nil {
			return err
		}
		if n != 1042 {
			t.Errorf("the next order code is %d, want 1042", n)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// The same file again, from another replica: nothing.
	again, err := importer(t, openURL(t, url)).Import(bg, app, imp)
	if err != nil || again.Ran || again.SHA256 != res.SHA256 {
		t.Fatalf("the second import: %+v %v", again, err)
	}
	if got := sql(t, url, `SELECT count(*) FROM app.orders`); got[0] != "3" {
		t.Fatalf("the orders after a second import: %v", got)
	}
	if got := sql(t, url, `SELECT count(*) FROM "engine"."migrations" WHERE "import_sha256" = $1`, res.SHA256); got[0] != "1" {
		t.Fatalf("the import's records: %v", got)
	}
	// Migrate after an import reads its own record, not the import's: it
	// changes nothing.
	if err := db.Migrate(bg, app); err != nil {
		t.Fatal(err)
	}
	if got := sql(t, url, `SELECT count(*) FROM "engine"."migrations" WHERE "import_sha256" IS NULL`); got[0] != "1" {
		t.Fatalf("Migrate recorded again after the import: %v", got)
	}
}

func TestTwoReplicasImportOnce(t *testing.T) {
	url := pgtest.URL(t)
	execSQL(t, url, oldTables)
	app := shop(t)
	first := openURL(t, url)
	if err := first.Migrate(bg, app); err != nil {
		t.Fatal(err)
	}
	const n = 4
	var wg sync.WaitGroup
	ran := make([]bool, n)
	errs := make([]error, n)
	for i := range n {
		db := openURL(t, url)
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := importer(t, db).Import(bg, app, store.Import{Name: "import.sql", SQL: []byte(importSQL)})
			ran[i], errs[i] = res.Ran, err
		}()
	}
	wg.Wait()
	runs := 0
	for i := range n {
		if errs[i] != nil {
			t.Errorf("replica %d: %v", i, errs[i])
		}
		if ran[i] {
			runs++
		}
	}
	if runs != 1 {
		t.Fatalf("%d replicas ran the import, want 1", runs)
	}
	if got := sql(t, url, `SELECT count(*) FROM app.orders`); got[0] != "3" {
		t.Fatalf("orders: %v", got)
	}
}

func TestABrokenImportChangesNothing(t *testing.T) {
	url := pgtest.URL(t)
	execSQL(t, url, oldTables)
	db := openURL(t, url)
	app := shop(t)
	if err := db.Migrate(bg, app); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		sql  string
		line int
		says string
	}{
		"a table that is not there": {importSQL + "\n\nINSERT INTO app.orders (id, order_code, qty) SELECT id::text, code, qty FROM public.ordrs;\n", 14,
			`relation "public.ordrs" does not exist [SQLSTATE 42P01]`},
		"a syntax error": {"INSERT INTO app.categories (id, slug, name)\n  SELECT gen_random_uuid()::text, slug name\n  FRM public.categories;\n", 3,
			`syntax error at or near "FRM" [SQLSTATE 42601]`},
		"a ref to nothing": {"INSERT INTO app.products (id, name, category, price) VALUES ('p1', 'Tea', 'drinks', 10);\n", 1,
			`violates foreign key constraint`},
		"the same id twice": {importSQL + "INSERT INTO app.orders (id, order_code, qty, status) VALUES ('aaaaaaaa-0000-0000-0000-000000000001', 'AD-9', 1, 'pending');\n", 12,
			`duplicate key value violates unique constraint "orders_pkey": Key (id)=(aaaaaaaa-0000-0000-0000-000000000001) already exists`},
		"a transaction of its own": {"BEGIN;\n" + importSQL + "COMMIT;\n", 1, "BEGIN is a transaction's"},
		"a commit at the end":      {importSQL + "\n  commit ;\n", 13, "COMMIT is a transaction's"},
		"a string never closed":    {"SELECT 1;\nINSERT INTO app.categories (id, slug, name) VALUES ('c', 'x, 'y');\n", 2, "never closed"},
	} {
		_, err := importer(t, db).Import(bg, app, store.Import{Name: "/app/import.sql", SQL: []byte(c.sql)})
		var ie *store.ImportError
		if !errors.As(err, &ie) {
			t.Errorf("%s: %v, not an ImportError", name, err)
			continue
		}
		if ie.Line != c.line || ie.Name != "/app/import.sql" || !strings.Contains(ie.Error(), c.says) {
			t.Errorf("%s: line %d, %q", name, ie.Line, ie.Error())
		}
		if !strings.HasPrefix(ie.Error(), "/app/import.sql, line ") {
			t.Errorf("%s: %q does not name the file and its line", name, ie.Error())
		}
	}
	for _, tbl := range []string{"categories", "products", "orders"} {
		if got := sql(t, url, `SELECT count(*) FROM app.`+tbl); got[0] != "0" {
			t.Errorf("app.%s holds %s rows after imports that failed", tbl, got[0])
		}
	}
	if got := sql(t, url, `SELECT count(*) FROM "engine"."migrations" WHERE "import_sha256" IS NOT NULL`); got[0] != "0" {
		t.Errorf("a failed import was recorded: %v", got)
	}
	if got := sql(t, url, `SELECT count(*) FROM "engine"."sequences"`); got[0] != "0" {
		t.Errorf("a failed import moved a sequence: %v", got)
	}
	// Then the right file runs.
	if res, err := importer(t, db).Import(bg, app, store.Import{Name: "import.sql", SQL: []byte(importSQL)}); err != nil || !res.Ran {
		t.Fatalf("the right file after the broken ones: %+v %v", res, err)
	}
}

func TestAnImportOfNoStatementIsNothing(t *testing.T) {
	url := pgtest.URL(t)
	db := openURL(t, url)
	app := shop(t)
	if err := db.Migrate(bg, app); err != nil {
		t.Fatal(err)
	}
	res, err := importer(t, db).Import(bg, app, store.Import{Name: "import.sql", SQL: []byte("\xef\xbb\xbf-- nothing yet\n\n ; ;\n")})
	if err != nil || res.Ran {
		t.Fatalf("%+v %v", res, err)
	}
	if got := sql(t, url, `SELECT count(*) FROM "engine"."migrations" WHERE "import_sha256" IS NOT NULL`); got[0] != "0" {
		t.Errorf("an empty import was recorded: %v", got)
	}
}

func TestASequenceKeepsANumberAboveTheImportedOnes(t *testing.T) {
	url := pgtest.URL(t)
	execSQL(t, url, oldTables)
	db := openURL(t, url)
	app := shop(t)
	if err := db.Migrate(bg, app); err != nil {
		t.Fatal(err)
	}
	// Orders made before the import moved the sequence past the old codes.
	err := db.Tx(bg, func(tx store.Tx) error {
		for range 50 {
			if _, err := tx.NextSequence(bg, "orders.order_code", 1001); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := importer(t, db).Import(bg, app, store.Import{Name: "import.sql", SQL: []byte(importSQL)}); err != nil {
		t.Fatal(err)
	}
	if got := sql(t, url, `SELECT "value" FROM "engine"."sequences" WHERE "name" = 'orders.order_code'`); got[0] != "1050" {
		t.Fatalf("the sequence was moved back: %v", got)
	}
}

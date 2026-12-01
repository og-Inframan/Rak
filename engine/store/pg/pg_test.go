package pg_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/og-inframan/rak/engine/filter"
	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store"
	"github.com/og-inframan/rak/engine/store/pg"
	"github.com/og-inframan/rak/engine/store/pg/pgtest"
	"github.com/og-inframan/rak/engine/store/storetest"
)

func TestMain(m *testing.M) { pgtest.Main(m) }

var bg = context.Background()

func openURL(t *testing.T, url string) store.DB {
	t.Helper()
	ctx, cancel := context.WithTimeout(bg, 30*time.Second)
	defer cancel()
	db, err := pg.Open(ctx, url, 4)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	return db
}

// open is a store on a fresh database.
func open(t *testing.T) store.DB {
	t.Helper()
	return openURL(t, pgtest.URL(t))
}

func TestStore(t *testing.T) { storetest.Run(t, open) }

// sql runs a query on url and answers its first column, one string a row.
func sql(t *testing.T, url, q string, a ...any) []string {
	t.Helper()
	conn, err := pgx.Connect(bg, url)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(bg)
	rows, err := conn.Query(bg, q, a...)
	if err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		vals, err := rows.Values()
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, fmt.Sprint(vals[0]))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestTwoReplicasMigrateTogether(t *testing.T) {
	url := pgtest.URL(t)
	const n = 4
	dbs := make([]store.DB, n)
	for i := range dbs {
		dbs[i] = openURL(t, url)
	}
	var wg sync.WaitGroup
	errs := make([]error, n)
	for i, db := range dbs {
		wg.Add(1)
		go func() { defer wg.Done(); errs[i] = db.Migrate(bg, storetest.App()) }()
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Errorf("replica %d: %v", i, err)
		}
	}
	if got := sql(t, url, `SELECT count(*) FROM "engine"."migrations"`); got[0] != "1" {
		t.Errorf("%s migrations recorded, want 1: the replicas after the first changed nothing", got[0])
	}
	if err := dbs[1].Tx(bg, func(tx store.Tx) error {
		_, err := tx.Insert(bg, "things", store.Row{"title": "made by one, read by another"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestTheSchemas(t *testing.T) {
	url := pgtest.URL(t)
	sql(t, url, `CREATE TABLE public.users (id text PRIMARY KEY)`)
	db := openURL(t, url)
	if err := db.Migrate(bg, storetest.App()); err != nil {
		t.Fatal(err)
	}
	tables := strings.Join(sql(t, url, `SELECT table_schema || '.' || table_name FROM information_schema.tables
WHERE table_schema IN ('app', 'engine', 'public') ORDER BY 1`), " ")
	want := "app.cats app.children app.counters app.holds app.musts app.pairs app.parents app.people app.things " +
		"engine.imported_rows engine.migrations engine.sequences public.users"
	if tables != want {
		t.Errorf("tables:\n %s\nwant\n %s", tables, want)
	}
	types := strings.Join(sql(t, url, `SELECT column_name || ' ' || CASE WHEN data_type = 'numeric'
THEN 'numeric(' || numeric_precision || ',' || numeric_scale || ')' ELSE data_type END || ' ' || is_nullable
FROM information_schema.columns WHERE table_schema = 'app' AND table_name = 'things' ORDER BY ordinal_position`), ", ")
	for _, w := range []string{"id text NO", "price numeric(12,2) YES", "mrp numeric(12,2) YES", "count bigint YES",
		"on boolean YES", "at timestamp with time zone YES", "order bigint YES", "status text NO",
		"status_since timestamp with time zone YES", "total numeric(12,2) YES", "created_at timestamp with time zone NO",
		"updated_at timestamp with time zone YES"} {
		if !strings.Contains(types, w) {
			t.Errorf("things has no %q: %s", w, types)
		}
	}
	if n := sql(t, url, `SELECT count(*) FROM "engine"."migrations"`); n[0] != "1" {
		t.Errorf("migrations recorded: %s", n[0])
	}
	if err := db.Migrate(bg, storetest.App()); err != nil {
		t.Fatal(err)
	}
	if n := sql(t, url, `SELECT count(*) FROM "engine"."migrations"`); n[0] != "1" {
		t.Errorf("a migration that changed nothing was recorded: %s", n[0])
	}
	cons := strings.Join(sql(t, url, `SELECT conname FROM pg_constraint co JOIN pg_namespace n ON n.oid = co.connamespace
WHERE n.nspname = 'app' AND co.contype = 'f' ORDER BY 1`), " ")
	if cons != "children_parent_fk holds_parent_fk musts_cat_fk things_cat_fk things_parent_fk" {
		t.Errorf("foreign keys: %s", cons)
	}
}

func TestTryLockAcrossTransactions(t *testing.T) {
	db := open(t)
	if err := db.Migrate(bg, storetest.App()); err != nil {
		t.Fatal(err)
	}
	held := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- db.Tx(bg, func(tx store.Tx) error {
			ok, err := tx.TryLock(bg, 7)
			if err != nil || !ok {
				return fmt.Errorf("the first TryLock: %v, %v", ok, err)
			}
			close(held)
			<-release
			return nil
		})
	}()
	<-held
	err := db.Tx(bg, func(tx store.Tx) error {
		ok, err := tx.TryLock(bg, 7)
		if err != nil {
			return err
		}
		if ok {
			t.Errorf("TryLock while another transaction holds it: true")
		}
		ok, err = tx.TryLock(bg, 8)
		if err != nil {
			return err
		}
		if !ok {
			t.Errorf("TryLock of another key: false")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := db.Tx(bg, func(tx store.Tx) error {
		if ok, err := tx.TryLock(bg, 7); err != nil || !ok {
			t.Errorf("TryLock once released: %v, %v", ok, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// Transactions Postgres cannot serialize are run again, so none is lost.
func TestSerializationFailuresAreRunAgain(t *testing.T) {
	db := open(t)
	if err := db.Migrate(bg, storetest.App()); err != nil {
		t.Fatal(err)
	}
	var id string
	if err := db.Tx(bg, func(tx store.Tx) error {
		r, err := tx.Insert(bg, "counters", store.Row{"n": 0})
		id, _ = r["id"].(string)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	const n = 5
	var runs atomic.Int32
	var wg sync.WaitGroup
	errs := make([]error, n)
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs[i] = db.Tx(bg, func(tx store.Tx) error {
				runs.Add(1)
				r, err := tx.Get(bg, "counters", id)
				if err != nil {
					return err
				}
				time.Sleep(20 * time.Millisecond)
				_, err = tx.Update(bg, "counters", id, store.Row{"n": r["n"].(int64) + 1})
				// The engine may make anything of the error: the store still
				// knows the transaction must run again.
				if err != nil {
					return errors.New("the engine's own words")
				}
				_, err = tx.NextSequence(bg, "s", 1)
				return err
			})
		}()
	}
	close(start)
	wg.Wait()
	failed := 0
	for _, err := range errs {
		if err != nil {
			failed++
			t.Logf("gave up: %v", err)
		}
	}
	var got int64
	if err := db.Tx(bg, func(tx store.Tx) error {
		r, err := tx.Get(bg, "counters", id)
		got = r["n"].(int64)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if got != int64(n-failed) {
		t.Errorf("n is %d after %d transactions committed: an update was lost", got, n-failed)
	}
	if failed > 0 {
		t.Errorf("%d of %d transactions gave up after %d attempts", failed, n, pg.Attempts)
	}
	if runs.Load() <= n {
		t.Errorf("%d runs of %d transactions: none was run again, so none conflicted", runs.Load(), n)
	}
}

// Two transactions locking the same rows, given in opposite orders, never
// deadlock: each locks in id order.
func TestLockOrder(t *testing.T) {
	db := open(t)
	if err := db.Migrate(bg, storetest.App()); err != nil {
		t.Fatal(err)
	}
	var ids []string
	if err := db.Tx(bg, func(tx store.Tx) error {
		for i := 0; i < 6; i++ {
			r, err := tx.Insert(bg, "counters", store.Row{"n": i})
			if err != nil {
				return err
			}
			ids = append(ids, r["id"].(string))
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	reversed := make([]string, len(ids))
	for i, id := range ids {
		reversed[len(ids)-1-i] = id
	}
	var runs atomic.Int32
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, order := range [][]string{ids, reversed} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = db.Tx(bg, func(tx store.Tx) error {
				runs.Add(1)
				if err := tx.Lock(bg, "counters", order); err != nil {
					return err
				}
				time.Sleep(100 * time.Millisecond)
				return nil
			})
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if runs.Load() != 2 {
		t.Errorf("%d runs: a transaction was run again (a deadlock)", runs.Load())
	}
}

func TestOpenWaitsForTheDatabase(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close() // nothing listens there now
	ctx, cancel := context.WithTimeout(bg, 1500*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err = pg.Open(ctx, fmt.Sprintf("postgres://x@127.0.0.1:%d/x?sslmode=disable&connect_timeout=1", port), 2)
	if err == nil {
		t.Fatal("Open of a database that is not there: no error")
	}
	if took := time.Since(start); took < time.Second {
		t.Errorf("Open gave up after %s, before ctx was done: it should have waited", took)
	}
	if _, err := pg.Open(bg, "postgres://%zz", 2); err == nil {
		t.Errorf("a URL that cannot be read: no error")
	}
}

func TestOpenWaitsUntilItAnswers(t *testing.T) {
	url := pgtest.URL(t)
	// A proxy that refuses connections for a while, then passes them on.
	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	up := time.Now().Add(700 * time.Millisecond)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			if time.Now().Before(up) {
				c.Close()
				continue
			}
			go func() {
				s, err := net.Dial("tcp", net.JoinHostPort(cfg.Host, fmt.Sprint(cfg.Port)))
				if err != nil {
					c.Close()
					return
				}
				go func() { _, _ = ioCopy(s, c) }()
				_, _ = ioCopy(c, s)
			}()
		}
	}()
	proxied := strings.Replace(url, net.JoinHostPort(cfg.Host, fmt.Sprint(cfg.Port)), l.Addr().String(), 1)
	ctx, cancel := context.WithTimeout(bg, 20*time.Second)
	defer cancel()
	db, err := pg.Open(ctx, proxied, 2)
	if err != nil {
		t.Fatalf("Open once the database answers: %v", err)
	}
	db.Close()
	if time.Now().Before(up) {
		t.Errorf("Open answered before the database did")
	}
}

func ioCopy(dst, src net.Conn) (int64, error) {
	defer dst.Close()
	buf := make([]byte, 32<<10)
	var n int64
	for {
		k, err := src.Read(buf)
		if k > 0 {
			if _, werr := dst.Write(buf[:k]); werr != nil {
				return n, werr
			}
			n += int64(k)
		}
		if err != nil {
			return n, err
		}
	}
}

// Names past Postgres's 63 bytes: constraints and indexes are cut and
// hashed, and their errors still name the field.
func TestLongNames(t *testing.T) {
	db := open(t)
	coll := strings.Repeat("c", 50)
	field := strings.Repeat("f", 40)
	app := &spec.App{Name: "long", Collections: []*spec.Collection{
		{Name: coll, Key: []string{"slug_" + strings.Repeat("k", 50)}, Fields: []*spec.Field{
			{Name: "slug_" + strings.Repeat("k", 50), Type: spec.TypeSlug},
			{Name: field, Type: spec.TypeText, Unique: true},
			{Name: "kind_" + strings.Repeat("e", 50), Type: spec.TypeEnum, Values: []string{"a"}},
			{Name: "self_" + strings.Repeat("r", 50), Type: spec.TypeRef, To: coll},
		}},
	}}
	for i := 0; i < 2; i++ {
		if err := db.Migrate(bg, app); err != nil {
			t.Fatalf("Migrate %d: %v", i, err)
		}
	}
	err := db.Tx(bg, func(tx store.Tx) error {
		if _, err := tx.Insert(bg, coll, store.Row{field: "x", "slug_" + strings.Repeat("k", 50): "a"}); err != nil {
			return err
		}
		_, err := tx.Insert(bg, coll, store.Row{field: "x", "slug_" + strings.Repeat("k", 50): "b"})
		var ue *store.UniqueError
		if !errors.As(err, &ue) || ue.Field != field {
			t.Errorf("a long unique field: %v", err)
		}
		_, err = tx.Insert(bg, coll, store.Row{"self_" + strings.Repeat("r", 50): "nope"})
		var re *store.RefusedError
		if !errors.As(err, &re) || re.Field != "self_"+strings.Repeat("r", 50) {
			t.Errorf("a long ref: %v", err)
		}
		_, err = tx.Insert(bg, coll, store.Row{"self_" + strings.Repeat("r", 50): "a", "slug_" + strings.Repeat("k", 50): "c"})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// A filter is never pasted into SQL: its values are parameters.
func TestFilterValuesAreParameters(t *testing.T) {
	db := open(t)
	if err := db.Migrate(bg, storetest.App()); err != nil {
		t.Fatal(err)
	}
	evil := `x'; DROP TABLE "app"."things"; --`
	err := db.Tx(bg, func(tx store.Tx) error {
		if _, err := tx.Insert(bg, "things", store.Row{"title": evil}); err != nil {
			return err
		}
		rows, err := tx.Find(bg, "things", store.Query{Where: filter.OrOf(filter.EqOf("title", evil),
			&filter.Filter{Op: filter.In, Field: "title", Values: []any{evil, `\`}})})
		if err != nil {
			return err
		}
		if len(rows) != 1 {
			t.Errorf("%d rows", len(rows))
		}
		_, err = tx.Find(bg, "things", store.Query{Where: filter.EqOf(`title" = '' OR TRUE --`, "x")})
		if err == nil {
			t.Errorf("a field that is not a column: no error")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// The real file, once spec.Load is built: its tables migrate, and they are
// those of storetest.Sidhpura (the suite's hand-written copy).
func TestSidhpuraFromItsFile(t *testing.T) {
	app, err := spec.Load("../../testdata/sidhpura.app.yaml")
	if errors.Is(err, spec.ErrNotBuilt) {
		t.Skip("spec.Load is not built yet")
	}
	if err != nil {
		t.Fatal(err)
	}
	db := open(t)
	for i := 0; i < 2; i++ {
		if err := db.Migrate(bg, app); err != nil {
			t.Fatalf("Migrate %d: %v", i, err)
		}
	}
	fromFile, err := store.Tables(app)
	if err != nil {
		t.Fatal(err)
	}
	byHand, err := store.Tables(storetest.Sidhpura())
	if err != nil {
		t.Fatal(err)
	}
	describe := func(tables []*store.Table) map[string]string {
		out := map[string]string{}
		for _, tb := range tables {
			for _, c := range tb.Columns {
				d := fmt.Sprintf("%s default=%#v now=%v values=%v notnull=%v", c.Kind, c.Default, c.DefaultNow, c.Values, c.NotNull)
				if c.Ref != nil {
					d += fmt.Sprintf(" ref=%+v", *c.Ref)
				}
				out[tb.Name+"."+c.Name] = d
			}
			for _, u := range tb.Uniques {
				out[tb.Name+" unique "+u.Name] = fmt.Sprint(u.Columns, u.Key)
			}
		}
		return out
	}
	a, b := describe(fromFile), describe(byHand)
	for k, v := range a {
		if b[k] != v {
			t.Errorf("%s: from the file %s, by hand %q", k, v, b[k])
		}
	}
	for k, v := range b {
		if _, ok := a[k]; !ok {
			t.Errorf("%s: by hand %s, not from the file", k, v)
		}
	}
}

// A table made before the store kept insertion order gets the column, its
// rows numbered as they lie.
func TestInsertOrderIsAddedToTablesMadeBefore(t *testing.T) {
	url := pgtest.URL(t)
	db := openURL(t, url)
	if err := db.Migrate(bg, storetest.App()); err != nil {
		t.Fatal(err)
	}
	if err := db.Tx(bg, func(tx store.Tx) error {
		for _, c := range []string{"a", "b", "c"} {
			if _, err := tx.Insert(bg, "things", store.Row{"code": c}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	sql(t, url, `ALTER TABLE "app"."things" DROP COLUMN "_seq"`)
	fresh := openURL(t, url)
	if err := fresh.Migrate(bg, storetest.App()); err != nil {
		t.Fatal(err)
	}
	if got := sql(t, url, `SELECT "code" FROM "app"."things" ORDER BY "_seq"`); strings.Join(got, " ") != "a b c" {
		t.Errorf("rows numbered %v", got)
	}
	if err := fresh.Tx(bg, func(tx store.Tx) error {
		if _, err := tx.Insert(bg, "things", store.Row{"code": "d"}); err != nil {
			return err
		}
		rows, err := tx.Find(bg, "things", store.Query{})
		if err != nil {
			return err
		}
		var got []string
		for _, r := range rows {
			got = append(got, r["code"].(string))
		}
		if strings.Join(got, " ") != "a b c d" {
			t.Errorf("after the column was added: %v", got)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

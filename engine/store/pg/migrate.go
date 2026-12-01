package pg

import (
	"context"
	"fmt"
	"hash/fnv"
	"maps"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store"
)

// migrateLock is the advisory lock Migrate holds, so that two replicas
// starting together take turns: the second finds the tables made.
var migrateLock = func() int64 {
	h := fnv.New64a()
	h.Write([]byte("rak-engine: migrate"))
	return int64(h.Sum64() >> 1)
}()

// The engine's own tables. A row of migrations with an import_sha256 is
// an import's record (import.go), not a migration's; imported_rows are the
// rows an import of RAK's wrote (imported.go), so it can be undone.
const engineTables = `
CREATE TABLE IF NOT EXISTS "engine"."sequences" (
	"name"  text COLLATE "C" PRIMARY KEY,
	"value" bigint NOT NULL
);
CREATE TABLE IF NOT EXISTS "engine"."migrations" (
	"id"         bigserial PRIMARY KEY,
	"applied_at" timestamptz NOT NULL DEFAULT now(),
	"app"        text NOT NULL,
	"statements" text[] NOT NULL,
	"objects"    jsonb NOT NULL
);
ALTER TABLE "engine"."migrations" ADD COLUMN IF NOT EXISTS "import_sha256" text;
CREATE UNIQUE INDEX IF NOT EXISTS "migrations_import_sha256" ON "engine"."migrations" ("import_sha256")
	WHERE "import_sha256" IS NOT NULL;
CREATE TABLE IF NOT EXISTS "engine"."imported_rows" (
	"seq"        bigserial PRIMARY KEY,
	"import"     text COLLATE "C" NOT NULL,
	"collection" text COLLATE "C" NOT NULL,
	"row_id"     text COLLATE "C" NOT NULL,
	"source"     text COLLATE "C" NOT NULL DEFAULT '',
	"made"       boolean NOT NULL,
	"before"     jsonb,
	"at"         timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS "imported_rows_once" ON "engine"."imported_rows" ("import", "collection", "row_id", "source");
CREATE INDEX IF NOT EXISTS "imported_rows_source" ON "engine"."imported_rows" ("import", "collection", "source")`

// Migrate makes and changes the app schema's tables to match the app, in
// one transaction under an advisory lock. New collections and fields are
// added (rows already there take a field's default); a field or collection
// gone is left as it is, data and all, its uniqueness and its refs dropped;
// defaults, enum checks, unique indexes and foreign keys follow the app. It
// refuses, naming each, a change the rows already there would break: a
// field whose type changed, an enum whose rows hold a value it no longer
// lists, a value rows share that is now unique, a ref whose rows name rows
// that are not there. Nothing is changed then.
func (d *DB) Migrate(ctx context.Context, app *spec.App) error {
	tables, err := store.Tables(app)
	if err != nil {
		return err
	}
	err = pgx.BeginFunc(ctx, d.pool, func(ptx pgx.Tx) error {
		for _, s := range []string{
			"SELECT pg_advisory_xact_lock(" + fmt.Sprint(migrateLock) + ")",
			`CREATE SCHEMA IF NOT EXISTS "app"`,
			`CREATE SCHEMA IF NOT EXISTS "engine"`,
			engineTables,
		} {
			if _, err := ptx.Exec(ctx, s); err != nil {
				return fmt.Errorf("pg: migrate: %w", err)
			}
		}
		cat, err := readCatalog(ctx, ptx)
		if err != nil {
			return err
		}
		rec, err := readRecord(ctx, ptx)
		if err != nil {
			return err
		}
		p := &planner{ctx: ctx, tx: ptx, cat: cat, rec: rec, want: map[string]string{}, tables: tables}
		if err := p.plan(); err != nil {
			return err
		}
		if len(p.problems) > 0 {
			return &store.MigrateError{Problems: p.problems}
		}
		stmts := append(append(append([]string{}, p.cols...), p.drops...), p.adds...)
		for _, s := range stmts {
			if _, err := ptx.Exec(ctx, s); err != nil {
				return fmt.Errorf("pg: migrate: %s: %w", s, err)
			}
		}
		if len(stmts) > 0 || !maps.Equal(rec, p.want) {
			if _, err := ptx.Exec(ctx, `INSERT INTO "engine"."migrations" ("app", "statements", "objects") VALUES ($1, $2, $3)`,
				app.Name, stmts, p.want); err != nil {
				return fmt.Errorf("pg: migrate: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	d.setModel(tables)
	return nil
}

// setModel keeps the migrated tables, and what each constraint's name says.
func (d *DB) setModel(tables []*store.Table) {
	ts := map[string]*table{}
	names := map[string]constraint{}
	for _, t := range tables {
		cols := make([]string, len(t.Columns))
		for i, c := range t.Columns {
			cols[i] = quote(c.Name)
		}
		ts[t.Name] = &table{Table: t, q: qualified(appSchema, t.Name), sel: strings.Join(cols, ", ")}
		names[ident(t.Name, "pkey")] = constraint{t.Name, "id"}
		for _, u := range t.Uniques {
			names[uniqueName(t, u)] = constraint{t.Name, u.Name}
		}
		for _, c := range t.Columns {
			if c.Ref != nil {
				names[ident(t.Name, c.Name, "fk")] = constraint{t.Name, c.Name}
			}
		}
	}
	d.mu.Lock()
	d.tables, d.names = ts, names
	d.mu.Unlock()
}

func uniqueName(t *store.Table, u *store.Unique) string {
	if len(u.Columns) == 1 && u.Columns[0] == "id" {
		return ident(t.Name, "pkey")
	}
	suffix := "uq"
	if u.Key {
		suffix = "key"
	}
	return ident(append(append([]string{t.Name}, u.Columns...), suffix)...)
}

// catalog is what the app schema holds now.
type catalog struct {
	tables  map[string]map[string]string // table -> column -> its type (format_type)
	notNull map[string]map[string]bool   // table -> column -> NOT NULL
	cons    map[string]map[string]bool   // table -> constraint names
	indexes map[string]bool
}

func readCatalog(ctx context.Context, tx pgx.Tx) (*catalog, error) {
	cat := &catalog{tables: map[string]map[string]string{}, notNull: map[string]map[string]bool{},
		cons: map[string]map[string]bool{}, indexes: map[string]bool{}}
	rows, err := tx.Query(ctx, `SELECT c.relname, a.attname, format_type(a.atttypid, a.atttypmod), a.attnotnull
FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
LEFT JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped
WHERE n.nspname = $1 AND c.relkind IN ('r', 'p')`, appSchema)
	if err != nil {
		return nil, fmt.Errorf("pg: migrate: %w", err)
	}
	for rows.Next() {
		var tbl string
		var col, typ *string
		var notNull *bool
		if err := rows.Scan(&tbl, &col, &typ, &notNull); err != nil {
			rows.Close()
			return nil, fmt.Errorf("pg: migrate: %w", err)
		}
		if cat.tables[tbl] == nil {
			cat.tables[tbl] = map[string]string{}
			cat.notNull[tbl] = map[string]bool{}
		}
		if col != nil && typ != nil {
			cat.tables[tbl][*col] = *typ
			cat.notNull[tbl][*col] = notNull != nil && *notNull
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("pg: migrate: %w", err)
	}
	rows, err = tx.Query(ctx, `SELECT c.relname, co.conname FROM pg_constraint co
JOIN pg_class c ON c.oid = co.conrelid JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = $1`, appSchema)
	if err != nil {
		return nil, fmt.Errorf("pg: migrate: %w", err)
	}
	for rows.Next() {
		var tbl, name string
		if err := rows.Scan(&tbl, &name); err != nil {
			rows.Close()
			return nil, fmt.Errorf("pg: migrate: %w", err)
		}
		if cat.cons[tbl] == nil {
			cat.cons[tbl] = map[string]bool{}
		}
		cat.cons[tbl][name] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("pg: migrate: %w", err)
	}
	rows, err = tx.Query(ctx, `SELECT c.relname FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = $1 AND c.relkind = 'i'`, appSchema)
	if err != nil {
		return nil, fmt.Errorf("pg: migrate: %w", err)
	}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return nil, fmt.Errorf("pg: migrate: %w", err)
		}
		cat.indexes[name] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("pg: migrate: %w", err)
	}
	return cat, nil
}

// readRecord is the objects the last migration applied: a default, a check,
// an index or a foreign key, by name, each with what it was made from.
func readRecord(ctx context.Context, tx pgx.Tx) (map[string]string, error) {
	var objects map[string]string
	// An import's record (Import) is not a migration's.
	err := tx.QueryRow(ctx, `SELECT "objects" FROM "engine"."migrations" WHERE "import_sha256" IS NULL
ORDER BY "id" DESC LIMIT 1`).Scan(&objects)
	if err == pgx.ErrNoRows {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("pg: migrate: %w", err)
	}
	if objects == nil {
		objects = map[string]string{}
	}
	return objects, nil
}

type planner struct {
	ctx    context.Context
	tx     pgx.Tx
	cat    *catalog
	rec    map[string]string // what the last migration applied
	want   map[string]string // what this one makes
	tables []*store.Table

	cols, drops, adds []string // the statements, in three phases
	problems          []string
}

// hadColumn says the table and its column were there before this migration.
func (p *planner) hadColumn(table, col string) bool {
	_, ok := p.cat.tables[table][col]
	return ok
}

func (p *planner) one(sql string, a ...any) (bool, error) {
	var ok bool
	if err := p.tx.QueryRow(p.ctx, sql, a...).Scan(&ok); err != nil {
		return false, fmt.Errorf("pg: migrate: %s: %w", sql, err)
	}
	return ok, nil
}

func (p *planner) plan() error {
	bad := map[string]bool{} // table.column whose type would change
	for _, t := range p.tables {
		q := qualified(appSchema, t.Name)
		if _, had := p.cat.tables[t.Name]; !had {
			defs := make([]string, 0, len(t.Columns)+1)
			for _, c := range t.Columns {
				defs = append(defs, columnDef(c))
				p.want["default:"+t.Name+"."+c.Name] = defaultSQL(c)
			}
			defs = append(defs, quote(store.InsertOrder)+" bigint GENERATED ALWAYS AS IDENTITY",
				"CONSTRAINT "+quote(ident(t.Name, "pkey"))+` PRIMARY KEY ("id")`)
			p.cols = append(p.cols, "CREATE TABLE "+q+" (\n\t"+strings.Join(defs, ",\n\t")+"\n)")
			continue
		}
		// The order rows were inserted in, for a table made before it was
		// kept (rows already there take it in the order they lie).
		if _, ok := p.cat.tables[t.Name][store.InsertOrder]; !ok {
			p.cols = append(p.cols, "ALTER TABLE "+q+" ADD COLUMN "+quote(store.InsertOrder)+" bigint GENERATED ALWAYS AS IDENTITY")
		}
		// A column whose field is gone is kept, and no longer refuses a
		// row without it.
		for name, nn := range p.cat.notNull[t.Name] {
			if nn && t.Column(name) == nil && name != store.InsertOrder {
				p.cols = append(p.cols, "ALTER TABLE "+q+" ALTER COLUMN "+quote(name)+" DROP NOT NULL")
			}
		}
		for _, c := range t.Columns {
			key := "default:" + t.Name + "." + c.Name
			def := defaultSQL(c)
			p.want[key] = def
			typ, had := p.cat.tables[t.Name][c.Name]
			if !had {
				if c.Missing() {
					rows, err := p.one("SELECT EXISTS (SELECT 1 FROM " + q + ")")
					if err != nil {
						return err
					}
					if rows {
						p.problems = append(p.problems, t.ProblemEmpty(c))
						continue
					}
				}
				p.cols = append(p.cols, "ALTER TABLE "+q+" ADD COLUMN "+columnDef(c))
				continue
			}
			if typ != catalogType(c.Kind) {
				p.problems = append(p.problems, t.ProblemKind(c, kindOf(typ)))
				bad[t.Name+"."+c.Name] = true
				continue
			}
			col := quote(c.Name)
			switch dbNotNull := p.cat.notNull[t.Name][c.Name]; {
			case c.NotNull && !dbNotNull:
				empty, err := p.one("SELECT EXISTS (SELECT 1 FROM " + q + " WHERE " + col + " IS NULL)")
				if err != nil {
					return err
				}
				if empty {
					if c.Kind != store.KindText || c.Ref != nil {
						p.problems = append(p.problems, t.ProblemEmpty(c))
						continue
					}
					// A text never nil: its nils are "", as expr reads them.
					p.cols = append(p.cols, "UPDATE "+q+" SET "+col+" = '' WHERE "+col+" IS NULL")
				}
				p.cols = append(p.cols, "ALTER TABLE "+q+" ALTER COLUMN "+col+" SET NOT NULL")
			case !c.NotNull && dbNotNull:
				p.cols = append(p.cols, "ALTER TABLE "+q+" ALTER COLUMN "+col+" DROP NOT NULL")
			}
			if was, ok := p.rec[key]; !ok || was != def {
				if def == "" {
					p.cols = append(p.cols, "ALTER TABLE "+q+" ALTER COLUMN "+quote(c.Name)+" DROP DEFAULT")
				} else {
					p.cols = append(p.cols, "ALTER TABLE "+q+" ALTER COLUMN "+quote(c.Name)+" SET DEFAULT "+def)
				}
			}
		}
	}
	var dropFKs, dropChecks, dropIndexes []string
	var addChecks, addUniques, addIndexes, addFKs []string
	for _, t := range p.tables {
		q := qualified(appSchema, t.Name)
		_, hadTable := p.cat.tables[t.Name]
		// Enum checks.
		for _, c := range t.Columns {
			if len(c.Values) == 0 || bad[t.Name+"."+c.Name] {
				continue
			}
			name := ident(t.Name, c.Name, "enum")
			key := "check:" + t.Name + "." + name
			sig := strings.Join(c.Values, "\x1f")
			p.want[key] = sig
			exists := p.cat.cons[t.Name][name]
			if was, ok := p.rec[key]; exists && ok && was == sig {
				continue
			}
			if p.hadColumn(t.Name, c.Name) {
				held, err := p.enumHeld(q, c)
				if err != nil {
					return err
				}
				if len(held) > 0 {
					p.problems = append(p.problems, t.ProblemEnum(c, held))
					continue
				}
			}
			if exists {
				dropChecks = append(dropChecks, "ALTER TABLE "+q+" DROP CONSTRAINT "+quote(name))
			}
			vals := []string{literal(store.KindText, "")}
			for _, v := range c.Values {
				vals = append(vals, literal(store.KindText, v))
			}
			addChecks = append(addChecks, "ALTER TABLE "+q+" ADD CONSTRAINT "+quote(name)+" CHECK ("+quote(c.Name)+
				" IN ("+strings.Join(vals, ", ")+"))")
		}
		// Unique indexes.
		leading := map[string]bool{}
		for _, u := range t.Uniques {
			leading[u.Columns[0]] = true
			if len(u.Columns) == 1 && u.Columns[0] == "id" {
				continue
			}
			skip := false
			for _, col := range u.Columns {
				if bad[t.Name+"."+col] {
					skip = true
				}
			}
			if skip {
				continue
			}
			name := uniqueName(t, u)
			key := "index:" + name
			pred := uniquePredicate(t, u)
			sig := strings.Join(u.Columns, ",") + "|" + fmt.Sprint(u.Key) + "|" + pred
			p.want[key] = sig
			exists := p.cat.indexes[name]
			if was, ok := p.rec[key]; exists && (!ok || was == sig) {
				continue
			}
			if hadTable {
				clash, err := p.uniqueClash(q, t, u, pred)
				if err != nil {
					return err
				}
				if clash {
					p.problems = append(p.problems, t.ProblemUnique(u))
					continue
				}
			}
			if exists {
				dropIndexes = append(dropIndexes, "DROP INDEX "+qualified(appSchema, name))
			}
			cols := make([]string, len(u.Columns))
			for i, col := range u.Columns {
				cols[i] = quote(col)
			}
			s := "CREATE UNIQUE INDEX " + quote(name) + " ON " + q + " (" + strings.Join(cols, ", ") + ")"
			if pred != "" {
				s += " WHERE " + pred
			}
			addUniques = append(addUniques, s)
		}
		// Refs: an index each (unless a unique one leads with it), and a
		// foreign key.
		for _, c := range t.Columns {
			if c.Ref == nil || bad[t.Name+"."+c.Name] {
				continue
			}
			if !leading[c.Name] {
				name := ident(t.Name, c.Name, "ref")
				p.want["index:"+name] = c.Name
				if !p.cat.indexes[name] {
					addIndexes = append(addIndexes, "CREATE INDEX "+quote(name)+" ON "+q+" ("+quote(c.Name)+")")
				}
			}
			name := ident(t.Name, c.Name, "fk")
			key := "fk:" + t.Name + "." + name
			sig := c.Name + "|" + c.Ref.To + "|" + c.Ref.Column + "|" + c.Ref.OnDelete
			p.want[key] = sig
			exists := p.cat.cons[t.Name][name]
			if was, ok := p.rec[key]; exists && (!ok || was == sig) {
				continue
			}
			if p.hadColumn(t.Name, c.Name) {
				dangling, err := p.dangling(q, t, c)
				if err != nil {
					return err
				}
				if dangling {
					p.problems = append(p.problems, t.ProblemRef(c))
					continue
				}
			}
			if exists {
				dropFKs = append(dropFKs, "ALTER TABLE "+q+" DROP CONSTRAINT "+quote(name))
			}
			onDelete := map[string]string{store.OnDeleteCascade: "CASCADE", store.OnDeleteSetNull: "SET NULL"}[c.Ref.OnDelete]
			if onDelete == "" {
				onDelete = "NO ACTION"
			}
			addFKs = append(addFKs, "ALTER TABLE "+q+" ADD CONSTRAINT "+quote(name)+" FOREIGN KEY ("+quote(c.Name)+
				") REFERENCES "+qualified(appSchema, c.Ref.To)+" ("+quote(c.Ref.Column)+") ON DELETE "+onDelete+" ON UPDATE CASCADE")
		}
	}
	// What the last migration made and this one does not: a field gone, or
	// no longer unique, an enum or a ref. Its column is kept; what would
	// refuse a write it no longer governs goes.
	for key := range p.rec {
		if _, ok := p.want[key]; ok {
			continue
		}
		kind, rest, _ := strings.Cut(key, ":")
		switch kind {
		case "check", "fk":
			tbl, name, _ := strings.Cut(rest, ".")
			if !p.cat.cons[tbl][name] {
				continue
			}
			s := "ALTER TABLE " + qualified(appSchema, tbl) + " DROP CONSTRAINT " + quote(name)
			if kind == "fk" {
				dropFKs = append(dropFKs, s)
			} else {
				dropChecks = append(dropChecks, s)
			}
		case "index":
			if p.cat.indexes[rest] {
				dropIndexes = append(dropIndexes, "DROP INDEX "+qualified(appSchema, rest))
			}
		}
	}
	p.drops = append(append(append(p.drops, dropFKs...), dropChecks...), dropIndexes...)
	p.adds = append(append(append(append(p.adds, addChecks...), addUniques...), addIndexes...), addFKs...)
	return nil
}

func columnDef(c *store.Column) string {
	s := quote(c.Name) + " " + columnType(c.Kind)
	if c.NotNull {
		s += " NOT NULL"
	}
	if d := defaultSQL(c); d != "" {
		s += " DEFAULT " + d
	}
	return s
}

// uniquePredicate is the WHERE of a unique index that leaves out empty
// text: "" never clashes outside a key.
func uniquePredicate(t *store.Table, u *store.Unique) string {
	if u.Key {
		return ""
	}
	var parts []string
	for _, name := range u.Columns {
		if c := t.Column(name); c != nil && c.Kind == store.KindText {
			parts = append(parts, quote(name)+" <> ''")
		}
	}
	return strings.Join(parts, " AND ")
}

// enumHeld is the values rows of c hold that it no longer lists.
func (p *planner) enumHeld(q string, c *store.Column) ([]string, error) {
	vals := []string{literal(store.KindText, "")}
	for _, v := range c.Values {
		vals = append(vals, literal(store.KindText, v))
	}
	col := quote(c.Name)
	rows, err := p.tx.Query(p.ctx, "SELECT DISTINCT "+col+" FROM "+q+" WHERE "+col+" IS NOT NULL AND "+col+
		" NOT IN ("+strings.Join(vals, ", ")+") ORDER BY 1 LIMIT 10")
	if err != nil {
		return nil, fmt.Errorf("pg: migrate: %w", err)
	}
	defer rows.Close()
	var held []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, fmt.Errorf("pg: migrate: %w", err)
		}
		held = append(held, s)
	}
	return held, rows.Err()
}

// uniqueClash says rows already there share a value of u: a column added
// now holds its default in every row.
func (p *planner) uniqueClash(q string, t *store.Table, u *store.Unique, pred string) (bool, error) {
	var had []string
	var conds []string
	for _, name := range u.Columns {
		c := t.Column(name)
		if p.hadColumn(t.Name, name) {
			had = append(had, quote(name))
			conds = append(conds, quote(name)+" IS NOT NULL")
			if !u.Key && c.Kind == store.KindText {
				conds = append(conds, quote(name)+" <> ''")
			}
			continue
		}
		// A new column: every row holds its default.
		if c.DefaultNow {
			continue // the same time in every row
		}
		if c.Default == nil {
			return false, nil
		}
		if s, ok := c.Default.(string); ok && s == "" && !u.Key {
			return false, nil
		}
	}
	where := ""
	if len(conds) > 0 {
		where = " WHERE " + strings.Join(conds, " AND ")
	}
	if len(had) == 0 {
		return p.one("SELECT count(*) > 1 FROM " + q + where)
	}
	return p.one("SELECT EXISTS (SELECT 1 FROM " + q + where + " GROUP BY " + strings.Join(had, ", ") + " HAVING count(*) > 1)")
}

// dangling says rows of c name a row of its target that is not there.
func (p *planner) dangling(q string, t *store.Table, c *store.Column) (bool, error) {
	col := quote(c.Name)
	if !p.hadColumn(c.Ref.To, c.Ref.Column) || p.cat.tables[c.Ref.To][c.Ref.Column] != p.cat.tables[t.Name][c.Name] {
		return p.one("SELECT EXISTS (SELECT 1 FROM " + q + " WHERE " + col + " IS NOT NULL)")
	}
	return p.one("SELECT EXISTS (SELECT 1 FROM " + q + " s WHERE s." + col + " IS NOT NULL AND NOT EXISTS (SELECT 1 FROM " +
		qualified(appSchema, c.Ref.To) + " x WHERE x." + quote(c.Ref.Column) + " = s." + col + "))")
}

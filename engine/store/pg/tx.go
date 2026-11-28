package pg

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/og-inframan/rak/engine/filter"
	"github.com/og-inframan/rak/engine/store"
)

type tx struct {
	db  *DB
	ctx context.Context
	pt  pgx.Tx

	now     time.Time
	haveNow bool

	retry    bool  // a statement failed in a way only running it all again mends
	retryErr error // that failure
	open     bool  // the savepoint of the last write is open, to be released by the next
}

// fail records what err says of the transaction and answers it.
func (t *tx) fail(err error) error {
	if retryable(err) {
		t.retry = true
		if t.retryErr == nil {
			t.retryErr = err
		}
	}
	return err
}

func (t *tx) table(coll string) (*table, error) { return t.db.table(coll) }

// Now is the transaction's time (Postgres's now(): the same all through
// it), read once.
func (t *tx) Now() time.Time {
	if !t.haveNow {
		var now time.Time
		if err := t.pt.QueryRow(t.ctx, "SELECT now()").Scan(&now); err != nil {
			_ = t.fail(err)
			now = time.Now()
		}
		t.now, t.haveNow = store.Instant(now), true
	}
	return t.now
}

// row is a selected row as the store answers it.
func (tb *table) row(vals []any) (store.Row, error) {
	r := make(store.Row, len(tb.Columns))
	for i, col := range tb.Columns {
		v := vals[i]
		switch x := v.(type) {
		case nil:
		case pgtype.Numeric:
			f, err := x.Float64Value()
			if err != nil {
				return nil, fmt.Errorf("pg: %s.%s: %w", tb.Name, col.Name, err)
			}
			v = f.Float64
		case time.Time:
			v = store.Instant(x)
		case int32:
			v = int64(x)
		}
		r[col.Name] = v
	}
	return r, nil
}

func (t *tx) queryRows(ctx context.Context, tb *table, sql string, a []any) ([]store.Row, error) {
	rows, err := t.pt.Query(ctx, sql, a...)
	if err != nil {
		return nil, t.fail(fmt.Errorf("pg: %w", err))
	}
	defer rows.Close()
	var out []store.Row
	for rows.Next() {
		vals, err := rows.Values()
		if err != nil {
			return nil, t.fail(fmt.Errorf("pg: %w", err))
		}
		r, err := tb.row(vals)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, t.fail(fmt.Errorf("pg: %w", err))
	}
	return out, nil
}

func (t *tx) Get(ctx context.Context, coll, id string) (store.Row, error) {
	tb, err := t.table(coll)
	if err != nil {
		return nil, err
	}
	rows, err := t.queryRows(ctx, tb, "SELECT "+tb.sel+" FROM "+tb.q+` WHERE "id" = $1::text`, []any{id})
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, store.ErrNotFound
	}
	return rows[0], nil
}

func (t *tx) GetBy(ctx context.Context, coll, field string, value any) (store.Row, error) {
	rows, err := t.Find(ctx, coll, store.Query{Where: filter.EqOf(field, value), Limit: 1})
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, store.ErrNotFound
	}
	return rows[0], nil
}

func (t *tx) Find(ctx context.Context, coll string, q store.Query) ([]store.Row, error) {
	tb, err := t.table(coll)
	if err != nil {
		return nil, err
	}
	f, err := tb.CheckFilter(q.Where)
	if err != nil {
		return nil, err
	}
	if err := tb.CheckOrder(q.Order); err != nil {
		return nil, err
	}
	var a args
	w, err := where(tb.Table, f, false, &a)
	if err != nil {
		return nil, err
	}
	sql := "SELECT " + tb.sel + " FROM " + tb.q + " WHERE " + w + orderBy(q.Order)
	if q.Limit > 0 {
		sql += " LIMIT " + strconv.Itoa(q.Limit)
	}
	if q.Offset > 0 {
		sql += " OFFSET " + strconv.Itoa(q.Offset)
	}
	return t.queryRows(ctx, tb, sql, a.vals)
}

func (t *tx) Count(ctx context.Context, coll string, wf *filter.Filter) (int64, error) {
	tb, err := t.table(coll)
	if err != nil {
		return 0, err
	}
	f, err := tb.CheckFilter(wf)
	if err != nil {
		return 0, err
	}
	var a args
	w, err := where(tb.Table, f, false, &a)
	if err != nil {
		return 0, err
	}
	var n int64
	if err := t.pt.QueryRow(ctx, "SELECT count(*) FROM "+tb.q+" WHERE "+w, a.vals...).Scan(&n); err != nil {
		return 0, t.fail(fmt.Errorf("pg: %w", err))
	}
	return n, nil
}

// values is r's columns and their values as stored, in the table's order.
func (tb *table) values(r store.Row) ([]*store.Column, []any, error) {
	var cols []*store.Column
	var vals []any
	for k := range r {
		if tb.Column(k) == nil {
			return nil, nil, fmt.Errorf("store: %s has no column %q", tb.Name, k)
		}
	}
	for _, col := range tb.Columns {
		v, ok := r[col.Name]
		if !ok {
			continue
		}
		nv, err := tb.Value(col, v)
		if err != nil {
			return nil, nil, err
		}
		if nv == nil && col.NotNull && col.Name != "id" {
			return nil, nil, fmt.Errorf("store: %s.%s cannot be empty", tb.Name, col.Name)
		}
		cols = append(cols, col)
		vals = append(vals, nv)
	}
	return cols, vals, nil
}

func (t *tx) Insert(ctx context.Context, coll string, r store.Row) (store.Row, error) {
	tb, err := t.table(coll)
	if err != nil {
		return nil, err
	}
	cols, vals, err := tb.values(r)
	if err != nil {
		return nil, err
	}
	if len(cols) == 0 || cols[0].Name != "id" || vals[0] == nil || vals[0] == "" {
		if len(cols) > 0 && cols[0].Name == "id" {
			cols, vals = cols[1:], vals[1:]
		}
		cols = append([]*store.Column{tb.Column("id")}, cols...)
		vals = append([]any{newID()}, vals...)
	}
	var a args
	names := make([]string, len(cols))
	ps := make([]string, len(cols))
	for i, col := range cols {
		names[i] = quote(col.Name)
		ps[i] = a.add(col, vals[i])
	}
	sql := "INSERT INTO " + tb.q + " (" + strings.Join(names, ", ") + ") VALUES (" + strings.Join(ps, ", ") +
		") RETURNING " + tb.sel
	rows, err := t.write(ctx, tb, sql, a.vals)
	if err != nil {
		return nil, err
	}
	return rows[0], nil
}

func (t *tx) Update(ctx context.Context, coll, id string, set store.Row) (store.Row, error) {
	tb, err := t.table(coll)
	if err != nil {
		return nil, err
	}
	cols, vals, err := tb.values(set)
	if err != nil {
		return nil, err
	}
	var a args
	key := a.add(tb.Column("id"), id)
	var sets []string
	for i, col := range cols {
		switch col.Name {
		case "id":
			if vals[i] != id {
				return nil, fmt.Errorf("store: an update cannot change a row's id (%s)", coll)
			}
			continue
		case "updated_at":
			continue
		}
		sets = append(sets, quote(col.Name)+" = "+a.add(col, vals[i]))
	}
	if len(cols) > 0 && tb.HasUpdatedAt() {
		sets = append(sets, `"updated_at" = now()`)
	}
	if len(sets) == 0 {
		return t.Get(ctx, coll, id)
	}
	sql := "UPDATE " + tb.q + " SET " + strings.Join(sets, ", ") + ` WHERE "id" = ` + key + " RETURNING " + tb.sel
	rows, err := t.write(ctx, tb, sql, a.vals)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, store.ErrNotFound
	}
	return rows[0], nil
}

func (t *tx) Delete(ctx context.Context, coll, id string) error {
	tb, err := t.table(coll)
	if err != nil {
		return err
	}
	rows, err := t.write(ctx, tb, "DELETE FROM "+tb.q+` WHERE "id" = $1::text RETURNING `+tb.sel, []any{id})
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return store.ErrNotFound
	}
	return nil
}

// write runs a statement that may be refused (a unique value, a ref) in a
// savepoint, sent with it in one round trip, so that a refusal leaves the
// transaction as it was and it may go on.
func (t *tx) write(ctx context.Context, tb *table, sql string, a []any) ([]store.Row, error) {
	b := &pgx.Batch{}
	if t.open {
		b.Queue("RELEASE SAVEPOINT engine_write")
	}
	b.Queue("SAVEPOINT engine_write")
	b.Queue(sql, a...)
	br := t.pt.SendBatch(ctx, b)
	var err error
	if t.open {
		if _, err = br.Exec(); err == nil {
			t.open = false
		}
	}
	if err == nil {
		if _, err = br.Exec(); err == nil {
			t.open = true
		}
	}
	var out []store.Row
	if err == nil {
		var rows pgx.Rows
		rows, err = br.Query()
		if err == nil {
			for rows.Next() {
				vals, verr := rows.Values()
				if verr != nil {
					err = verr
					break
				}
				r, rerr := tb.row(vals)
				if rerr != nil {
					rows.Close()
					_ = br.Close()
					return nil, rerr
				}
				out = append(out, r)
			}
			rows.Close()
			if err == nil {
				err = rows.Err()
			}
		}
	}
	if cerr := br.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		return out, nil
	}
	if retryable(err) {
		return nil, t.fail(fmt.Errorf("pg: %w", err))
	}
	if t.open {
		if _, rerr := t.pt.Exec(ctx, "ROLLBACK TO SAVEPOINT engine_write"); rerr != nil {
			_ = t.fail(rerr)
			return nil, fmt.Errorf("pg: %w (and the savepoint could not be rolled back to: %v)", err, rerr)
		}
	}
	return nil, t.db.refusal(tb, err)
}

// refusal is a write's error as the store answers it: a unique value taken
// (*store.UniqueError), a ref refused (*store.RefusedError), else the
// database's error.
func (d *DB) refusal(tb *table, err error) error {
	var pe *pgconn.PgError
	if !errors.As(err, &pe) {
		return fmt.Errorf("pg: %w", err)
	}
	d.mu.RLock()
	c, known := d.names[pe.ConstraintName]
	d.mu.RUnlock()
	switch pe.Code {
	case "23505":
		if !known {
			c = constraint{coll: tb.Name, field: pe.ConstraintName}
		}
		return &store.UniqueError{Collection: c.coll, Field: c.field}
	case "23503":
		if !known {
			c = constraint{coll: pe.TableName, field: pe.ConstraintName}
		}
		return &store.RefusedError{Collection: c.coll, Field: c.field}
	}
	return fmt.Errorf("pg: %s: %w", tb.Name, err)
}

// Lock locks the rows of ids for the transaction (SELECT … FOR UPDATE), in
// id order whatever order they are given in, so two transactions locking
// the same rows never wait on each other. An id that is not there is passed
// over.
func (t *tx) Lock(ctx context.Context, coll string, ids []string) error {
	tb, err := t.table(coll)
	if err != nil {
		return err
	}
	if len(ids) == 0 {
		return nil
	}
	sorted := append([]string{}, ids...)
	sort.Strings(sorted)
	uniq := sorted[:0]
	for i, id := range sorted {
		if i == 0 || id != sorted[i-1] {
			uniq = append(uniq, id)
		}
	}
	rows, err := t.pt.Query(ctx, `SELECT "id" FROM `+tb.q+` WHERE "id" = ANY($1::text[]) ORDER BY "id" FOR UPDATE`, uniq)
	if err != nil {
		return t.fail(fmt.Errorf("pg: %w", err))
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return t.fail(fmt.Errorf("pg: %w", err))
	}
	return nil
}

// NextSequence is a row of engine.sequences, moved on in the transaction:
// a transaction that fails takes nothing, and the numbers have no gaps.
func (t *tx) NextSequence(ctx context.Context, name string, start int64) (int64, error) {
	var v int64
	err := t.pt.QueryRow(ctx, `INSERT INTO "engine"."sequences" ("name", "value") VALUES ($1::text, $2::bigint)
ON CONFLICT ("name") DO UPDATE SET "value" = "engine"."sequences"."value" + 1 RETURNING "value"`, name, start).Scan(&v)
	if err != nil {
		return 0, t.fail(fmt.Errorf("pg: %w", err))
	}
	return v, nil
}

// TryLock is pg_try_advisory_xact_lock.
func (t *tx) TryLock(ctx context.Context, key int64) (bool, error) {
	var ok bool
	if err := t.pt.QueryRow(ctx, "SELECT pg_try_advisory_xact_lock($1::bigint)", key).Scan(&ok); err != nil {
		return false, t.fail(fmt.Errorf("pg: %w", err))
	}
	return ok, nil
}

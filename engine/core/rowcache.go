package core

import (
	"context"

	"github.com/og-inframan/rak/engine/store"
)

// The rows a transaction's refs read, read once. New wraps the DB it is
// given (cachedDB), so every transaction opened through e.DB carries a
// cache of the rows refs point to, by collection and id or key: the
// catalog's products read each category once, not once a product. A write
// or a lock on a collection through the transaction forgets that
// collection's rows, so a ref read after it reads the row as it is.
// Nothing else is cached: tx.Get and tx.GetBy read the store as they did.

type cachedDB struct{ store.DB }

func (d cachedDB) Tx(ctx context.Context, fn func(store.Tx) error) error {
	return d.DB.Tx(ctx, func(tx store.Tx) error {
		return fn(&cachedTx{Tx: tx})
	})
}

// Unwrap is the DB New was given.
func (d cachedDB) Unwrap() store.DB { return d.DB }

type rowKey struct{ coll, field, value string }

type cachedTx struct {
	store.Tx
	rows map[rowKey]store.Row // a nil row: none there
}

func (t *cachedTx) forget(coll string) {
	for k := range t.rows {
		if k.coll == coll {
			delete(t.rows, k)
		}
	}
}

func (t *cachedTx) Insert(ctx context.Context, coll string, r store.Row) (store.Row, error) {
	t.forget(coll)
	return t.Tx.Insert(ctx, coll, r)
}

func (t *cachedTx) Update(ctx context.Context, coll, id string, set store.Row) (store.Row, error) {
	t.forget(coll)
	return t.Tx.Update(ctx, coll, id, set)
}

func (t *cachedTx) Delete(ctx context.Context, coll, id string) error {
	t.forget(coll)
	return t.Tx.Delete(ctx, coll, id)
}

func (t *cachedTx) Lock(ctx context.Context, coll string, ids []string) error {
	t.forget(coll)
	return t.Tx.Lock(ctx, coll, ids)
}

// refRow is the row of coll whose field holds value, read through the
// transaction's cache where it has one. nil where there is none.
func refRow(ctx context.Context, tx store.Tx, coll, field, value string, keyField string) (store.Row, error) {
	read := func() (store.Row, error) {
		var r store.Row
		var err error
		if field == "id" {
			r, err = tx.Get(ctx, coll, value)
		} else {
			r, err = tx.GetBy(ctx, coll, field, value)
		}
		if err == store.ErrNotFound {
			return nil, nil
		}
		return r, err
	}
	ct, ok := tx.(*cachedTx)
	if !ok {
		return read()
	}
	k := rowKey{coll, field, value}
	if r, ok := ct.rows[k]; ok {
		return r, nil
	}
	r, err := read()
	if err != nil {
		return nil, err
	}
	if ct.rows == nil {
		ct.rows = map[rowKey]store.Row{}
	}
	ct.rows[k] = r
	if r != nil {
		// The same row by its other name.
		if id, ok := r["id"].(string); ok && field != "id" {
			ct.rows[rowKey{coll, "id", id}] = r
		}
		if keyField != "" && keyField != field {
			if kv, ok := toString(r[keyField]); ok && kv != "" {
				ct.rows[rowKey{coll, keyField, kv}] = r
			}
		}
	}
	return r, nil
}

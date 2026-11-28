package pg

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/og-inframan/rak/engine/filter"
	"github.com/og-inframan/rak/engine/store"
)

// The schemas: the app's collections, and the engine's own tables.
const (
	appSchema    = "app"
	engineSchema = "engine"
)

// quote is an identifier, quoted ("order" is a word SQL keeps).
func quote(name string) string { return pgx.Identifier{name}.Sanitize() }

// qualified is a table of the app schema.
func qualified(schema, name string) string { return pgx.Identifier{schema, name}.Sanitize() }

// ident is a constraint's or an index's name: its parts joined, within
// Postgres's 63 bytes (a long one cut, with a hash of the whole).
func ident(parts ...string) string {
	s := strings.Join(parts, "_")
	if len(s) <= 63 {
		return s
	}
	sum := sha1.Sum([]byte(s))
	cut := s[:54]
	for !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	return cut + "_" + hex.EncodeToString(sum[:])[:8]
}

// columnType is a kind's type in a CREATE TABLE.
func columnType(kind string) string {
	switch kind {
	case store.KindText:
		return `text COLLATE "C"`
	case store.KindInt:
		return "bigint"
	case store.KindMoney:
		return "numeric(12,2)"
	case store.KindBool:
		return "boolean"
	case store.KindTime:
		return "timestamptz"
	}
	return "text"
}

// catalogType is a kind's type as format_type names it.
func catalogType(kind string) string {
	switch kind {
	case store.KindText:
		return "text"
	case store.KindInt:
		return "bigint"
	case store.KindMoney:
		return "numeric(12,2)"
	case store.KindBool:
		return "boolean"
	case store.KindTime:
		return "timestamp with time zone"
	}
	return kind
}

// kindOf is the kind a catalog type is, the type itself where it is none.
func kindOf(catalog string) string {
	for _, k := range []string{store.KindText, store.KindInt, store.KindMoney, store.KindBool, store.KindTime} {
		if catalogType(k) == catalog {
			return k
		}
	}
	return catalog
}

// castType is a kind's type for a parameter.
func castType(kind string) string {
	switch kind {
	case store.KindText:
		return "text"
	case store.KindInt:
		return "bigint"
	case store.KindMoney:
		return "numeric"
	case store.KindBool:
		return "boolean"
	case store.KindTime:
		return "timestamptz"
	}
	return "text"
}

// literal is v as an SQL constant of kind (in DDL, where there are no
// parameters).
func literal(kind string, v any) string {
	switch x := v.(type) {
	case nil:
		return "NULL"
	case string:
		return "E'" + strings.NewReplacer(`\`, `\\`, `'`, `''`).Replace(x) + "'"
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		if kind == store.KindMoney {
			return strconv.FormatFloat(x, 'f', 2, 64)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		if x {
			return "true"
		}
		return "false"
	case time.Time:
		return "'" + x.UTC().Format("2006-01-02 15:04:05.999999") + "+00'::timestamptz"
	}
	return "E'" + strings.NewReplacer(`\`, `\\`, `'`, `''`).Replace(fmt.Sprint(v)) + "'"
}

// defaultSQL is a column's DEFAULT, "" for none.
func defaultSQL(c *store.Column) string {
	if c.DefaultNow {
		return "now()"
	}
	if c.Default == nil {
		return ""
	}
	return literal(c.Kind, c.Default)
}

// args collects a statement's parameters.
type args struct{ vals []any }

// add is v as the next parameter, cast to col's type (an int column
// compared with a fraction as numeric).
func (a *args) add(col *store.Column, v any) string {
	a.vals = append(a.vals, v)
	cast := castType(col.Kind)
	if col.Kind == store.KindInt {
		if _, ok := v.(float64); ok {
			cast = "numeric"
		}
	}
	return "$" + strconv.Itoa(len(a.vals)) + "::" + cast
}

// where renders a checked filter (Table.CheckFilter) as a condition. Not is
// pushed down to the comparisons (negation normal form), and each is
// rendered so that a NULL is never SQL's unknown: a comparison of a NULL
// column (ne included) is false, and its negation true, as mem.Holds reads
// it. `not (status in (…))` holds for a NULL status.
func where(t *store.Table, f *filter.Filter, neg bool, a *args) (string, error) {
	if f == nil {
		return boolSQL(!neg), nil
	}
	switch f.Op {
	case filter.True:
		return boolSQL(!neg), nil
	case filter.False:
		return boolSQL(neg), nil
	case filter.And, filter.Or:
		and := (f.Op == filter.And) != neg
		if len(f.Args) == 0 {
			return boolSQL(and), nil
		}
		parts := make([]string, 0, len(f.Args))
		for _, x := range f.Args {
			s, err := where(t, x, neg, a)
			if err != nil {
				return "", err
			}
			parts = append(parts, s)
		}
		if len(parts) == 1 {
			return parts[0], nil
		}
		join := " OR "
		if and {
			join = " AND "
		}
		return "(" + strings.Join(parts, join) + ")", nil
	case filter.Not:
		if len(f.Args) != 1 {
			return "", fmt.Errorf("pg: a not of %d parts", len(f.Args))
		}
		return where(t, f.Args[0], !neg, a)
	}
	col := t.Column(f.Field)
	if col == nil {
		return "", fmt.Errorf("store: %s has no column %q to filter by", t.Name, f.Field)
	}
	c := quote(col.Name)
	switch f.Op {
	case filter.IsNull:
		if neg {
			return c + " IS NOT NULL", nil
		}
		return c + " IS NULL", nil
	case filter.Eq, filter.Ne:
		if f.Value == nil {
			if (f.Op == filter.Eq) != neg {
				return c + " IS NULL", nil
			}
			return c + " IS NOT NULL", nil
		}
		p := a.add(col, f.Value)
		switch {
		case f.Op == filter.Eq && !neg:
			return c + " = " + p, nil
		case f.Op == filter.Eq:
			return c + " IS DISTINCT FROM " + p, nil
		case !neg:
			return c + " <> " + p, nil
		}
		return "(" + c + " IS NULL OR " + c + " = " + p + ")", nil
	case filter.Lt, filter.Le, filter.Gt, filter.Ge:
		if f.Value == nil {
			return boolSQL(neg), nil
		}
		op := map[string]string{filter.Lt: "<", filter.Le: "<=", filter.Gt: ">", filter.Ge: ">="}[f.Op]
		p := a.add(col, f.Value)
		if neg {
			return "(" + c + " IS NULL OR NOT (" + c + " " + op + " " + p + "))", nil
		}
		return c + " " + op + " " + p, nil
	case filter.In:
		var ps []string
		hasNil := false
		for _, v := range f.Values {
			if v == nil {
				hasNil = true
				continue
			}
			ps = append(ps, a.add(col, v))
		}
		list := c + " IN (" + strings.Join(ps, ", ") + ")"
		notList := c + " NOT IN (" + strings.Join(ps, ", ") + ")"
		switch {
		case !neg && len(ps) > 0 && hasNil:
			return "(" + list + " OR " + c + " IS NULL)", nil
		case !neg && len(ps) > 0:
			return list, nil
		case !neg && hasNil:
			return c + " IS NULL", nil
		case !neg:
			return "FALSE", nil
		case len(ps) > 0 && hasNil:
			return "(" + c + " IS NOT NULL AND " + notList + ")", nil
		case len(ps) > 0:
			return "(" + c + " IS NULL OR " + notList + ")", nil
		case hasNil:
			return c + " IS NOT NULL", nil
		}
		return "TRUE", nil
	}
	return "", fmt.Errorf("pg: unknown filter op %q", f.Op)
}

func boolSQL(b bool) string {
	if b {
		return "TRUE"
	}
	return "FALSE"
}

// orderBy renders an order and the tie-breaks every read ends with
// (created_at, then the order rows were inserted in): nil first ascending,
// last descending, as mem orders.
func orderBy(order []store.Order) string {
	parts := make([]string, 0, len(order)+2)
	for _, o := range append(append([]store.Order{}, order...), store.Order{Field: "created_at"}, store.Order{Field: store.InsertOrder}) {
		if o.Desc {
			parts = append(parts, quote(o.Field)+" DESC NULLS LAST")
		} else {
			parts = append(parts, quote(o.Field)+" ASC NULLS FIRST")
		}
	}
	return " ORDER BY " + strings.Join(parts, ", ")
}

package store

import (
	"fmt"
	"strings"

	"github.com/og-inframan/rak/engine/filter"
)

// What both stores check of a read before they make it, and the sentences
// both give when Migrate refuses a change. Added beside the interfaces,
// additively.

// CheckFilter is f with each value as the column it is compared with holds
// it (FilterValue), or why f cannot be read: a field that is not a column,
// a value of another kind, an op the filter package does not have. A nil f
// is every row.
func (t *Table) CheckFilter(f *filter.Filter) (*filter.Filter, error) {
	if f == nil {
		return nil, nil
	}
	out := &filter.Filter{Op: f.Op, Field: f.Field}
	switch f.Op {
	case filter.True, filter.False:
		return out, nil
	case filter.And, filter.Or:
		for _, a := range f.Args {
			if a == nil {
				return nil, fmt.Errorf("store: a filter of %s has an empty part", t.Name)
			}
			na, err := t.CheckFilter(a)
			if err != nil {
				return nil, err
			}
			out.Args = append(out.Args, na)
		}
		return out, nil
	case filter.Not:
		if len(f.Args) != 1 || f.Args[0] == nil {
			return nil, fmt.Errorf("store: a filter of %s has a not of %d parts", t.Name, len(f.Args))
		}
		na, err := t.CheckFilter(f.Args[0])
		if err != nil {
			return nil, err
		}
		out.Args = []*filter.Filter{na}
		return out, nil
	case filter.IsNull, filter.Eq, filter.Ne, filter.Lt, filter.Le, filter.Gt, filter.Ge, filter.In:
	default:
		return nil, fmt.Errorf("store: a filter of %s has the op %q, which the filter package does not have", t.Name, f.Op)
	}
	col := t.Column(f.Field)
	if col == nil {
		return nil, fmt.Errorf("store: %s has no column %q to filter by", t.Name, f.Field)
	}
	switch f.Op {
	case filter.IsNull:
	case filter.In:
		out.Values = make([]any, 0, len(f.Values))
		for _, v := range f.Values {
			nv, err := t.FilterValue(col, v)
			if err != nil {
				return nil, err
			}
			out.Values = append(out.Values, nv)
		}
	default:
		nv, err := t.FilterValue(col, f.Value)
		if err != nil {
			return nil, err
		}
		out.Value = nv
	}
	return out, nil
}

// CheckOrder says why an order cannot be read: a field that is not a column.
func (t *Table) CheckOrder(order []Order) error {
	for _, o := range order {
		if t.Column(o.Field) == nil {
			return fmt.Errorf("store: %s has no column %q to order by", t.Name, o.Field)
		}
	}
	return nil
}

// ColumnPath is where col is in the app.yaml: "collections.orders.fields.fulfilment",
// "collections.orders.status" for a column the engine adds.
func (t *Table) ColumnPath(col *Column) string {
	if col.Field != nil {
		return "collections." + t.Name + ".fields." + col.Name
	}
	return "collections." + t.Name + "." + col.Name
}

// The sentences Migrate refuses a change with.

// ProblemKind is a column whose kind would change.
func (t *Table) ProblemKind(col *Column, was string) string {
	return fmt.Sprintf("%s: the column holds %s and the field is now %s; changing a field's type is a migration of its own",
		t.ColumnPath(col), kindWords(was), kindWords(col.Kind))
}

// ProblemEnum is an enum whose rows hold values it no longer lists.
func (t *Table) ProblemEnum(col *Column, held []string) string {
	q := make([]string, len(held))
	for i, h := range held {
		q[i] = fmt.Sprintf("%q", h)
	}
	return fmt.Sprintf("%s: rows hold %s, which its values (%s) no longer list", t.ColumnPath(col),
		strings.Join(q, ", "), strings.Join(col.Values, ", "))
}

// ProblemUnique is a unique value rows already share.
func (t *Table) ProblemUnique(u *Unique) string {
	path := "collections." + t.Name + ".key"
	if !u.Key || len(u.Columns) == 1 {
		if col := t.Column(u.Columns[0]); col != nil && len(u.Columns) == 1 {
			path = t.ColumnPath(col)
		}
	}
	return fmt.Sprintf("%s: rows already share a value of %s, so it cannot be unique", path, u.Name)
}

// ProblemEmpty is a column made never nil whose rows already there hold nil.
func (t *Table) ProblemEmpty(col *Column) string {
	return fmt.Sprintf("%s: rows already there have no value for it, so it cannot be required (give it a default, or fill them)",
		t.ColumnPath(col))
}

// ProblemRef is a ref whose rows name rows that are not there.
func (t *Table) ProblemRef(col *Column) string {
	return fmt.Sprintf("%s: rows name a %s that is not there, so it cannot refer to %s", t.ColumnPath(col),
		col.Ref.To, col.Ref.To)
}

func kindWords(k string) string {
	switch k {
	case KindText:
		return "text"
	case KindInt:
		return "a whole number"
	case KindMoney:
		return "money"
	case KindBool:
		return "true or false"
	case KindTime:
		return "a time"
	}
	return k
}

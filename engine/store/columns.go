package store

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/og-inframan/rak/engine/spec"
)

// The tables an app's collections are kept in: both stores read them from
// here (pg makes its tables from them, mem keeps its rows by them), so the
// two agree on every column, default, empty value, uniqueness and
// reference. Added beside the interfaces, additively.

// Kinds of column, and the Go value each holds.
const (
	KindText  = "text"  // string (text, slug, phone, email, upi_id, time_of_day, enum, photo, sequence, random_digits, user, a ref to an id or a text key)
	KindInt   = "int"   // int64
	KindMoney = "money" // float64 rupees, rounded to paise on write
	KindBool  = "bool"  // bool
	KindTime  = "time"  // time.Time, UTC, to the microsecond
)

// What deleting a row does to the rows that name it.
const (
	OnDeleteRefuse  = "refuse"   // the delete is refused (ErrRefused)
	OnDeleteCascade = "cascade"  // they are deleted too
	OnDeleteSetNull = "set_null" // their ref is emptied
)

// Table is a collection's table.
type Table struct {
	Name    string
	Columns []*Column // id first, then the profile's user, the fields, flows, totals, created_at, updated_at
	Uniques []*Unique
}

// Column is a column of a table.
type Column struct {
	Name  string
	Field *spec.Field // the field it is, nil for a column the engine adds
	Kind  string
	// Default is a new row's value where Insert is not given one: the
	// field's literal default, else its kind's empty value ("", 0, false),
	// nil (NULL) for a ref, a timestamp and an optional number.
	Default    any
	DefaultNow bool     // created_at, updated_at, <flow>_since: the transaction's time
	Values     []string // an enum's: it holds one of them, "" or nil
	Ref        *Ref
	// NotNull is a column never nil: id, created_at, a flow's state and a
	// required field (expr reads them so). A text one stores nil as "";
	// any other refuses it.
	NotNull bool
}

// Ref is a column naming another collection's row.
type Ref struct {
	To       string // the collection
	Column   string // its column a value names: its single-field key, or "id"
	OnDelete string
}

// Unique is columns no two rows hold the same values in.
type Unique struct {
	// Name is what a UniqueError's Field says: the field, or the key's
	// fields joined by commas ("customer,product").
	Name    string
	Columns []string
	// Key is the collection's key (or its id): "" is a value like any
	// other. Otherwise a row with any of the columns nil or "" is not
	// compared, so empty values never clash. A nil is never compared.
	Key bool
}

// Column is the column of that name, nil where there is none.
func (t *Table) Column(name string) *Column {
	for _, c := range t.Columns {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// HasUpdatedAt says the table has updated_at (the collection's Timestamps).
func (t *Table) HasUpdatedAt() bool { return t.Column("updated_at") != nil }

// MigrateError is everything Migrate refused, one sentence each.
type MigrateError struct{ Problems []string }

func (e *MigrateError) Error() string {
	return "store: the tables cannot be changed to match the app: " + strings.Join(e.Problems, "; ")
}

// RefusedError is ErrRefused, naming the ref: Collection's Field (the
// collection written, or the one whose rows name a row being deleted).
type RefusedError struct{ Collection, Field string }

func (e *RefusedError) Error() string {
	return "store: " + e.Collection + "." + e.Field + " refuses it: a row it names is not there, or rows name the row deleted"
}
func (e *RefusedError) Unwrap() error { return ErrRefused }

// InsertOrder is the store's own column of every table: the order rows
// were inserted in, the last tie-break of every Find (rows inserted in one
// transaction share created_at, and ids are random). It is never a column
// of Table, never answered, filtered or ordered by.
const InsertOrder = "_seq"

// The columns every table has, and those the engine adds.
var reserved = map[string]string{
	"id":         "every row's id",
	"created_at": "every row's creation time",
	"updated_at": "the time a row last changed",
	InsertOrder:  "the order rows were inserted in",
}

// Tables are the app's collections as tables, in the file's order, or a
// sentence for each collection that cannot be one.
func Tables(app *spec.App) ([]*Table, error) {
	var problems []string
	bad := func(path, format string, a ...any) {
		problems = append(problems, path+": "+fmt.Sprintf(format, a...))
	}
	var out []*Table
	seen := map[string]bool{}
	for _, c := range app.Collections {
		path := "collections." + c.Name
		if c.Name == "" {
			bad("collections", "a collection has no name")
			continue
		}
		if seen[c.Name] {
			bad(path, "is named twice")
			continue
		}
		seen[c.Name] = true
		if len(c.Name) > 63 {
			bad(path, "the name is longer than 63 bytes")
		}
		t := &Table{Name: c.Name}
		cols := map[string]bool{}
		add := func(col *Column, path string) {
			if col.Name == "" {
				bad(path, "has no name")
				return
			}
			if cols[col.Name] {
				bad(path, "%q is a column already", col.Name)
				return
			}
			if len(col.Name) > 63 {
				bad(path, "the column %s is longer than 63 bytes", col.Name)
			}
			cols[col.Name] = true
			t.Columns = append(t.Columns, col)
		}
		add(&Column{Name: "id", Kind: KindText, NotNull: true}, path)
		t.Uniques = append(t.Uniques, &Unique{Name: "id", Columns: []string{"id"}, Key: true})
		if c.ProfileOf != "" {
			add(&Column{Name: "user", Kind: KindText, Default: ""}, path+".profile_of")
			t.Uniques = append(t.Uniques, &Unique{Name: "user", Columns: []string{"user"}})
		}
		for _, f := range c.Fields {
			fpath := path + ".fields." + f.Name
			if why, ok := reserved[f.Name]; ok {
				bad(fpath, "%s is %s, which the engine keeps", f.Name, why)
				continue
			}
			if f.Name == "user" && c.ProfileOf != "" {
				bad(fpath, "user is the profile's person, which the engine keeps")
				continue
			}
			col, err := fieldColumn(app, c, f)
			if err != nil {
				bad(fpath, "%s", err)
				continue
			}
			add(col, fpath)
			if (f.Unique || f.Type == spec.TypeSequence) && !(len(c.Key) == 1 && c.Key[0] == f.Name) {
				t.Uniques = append(t.Uniques, &Unique{Name: f.Name, Columns: []string{f.Name}})
			}
		}
		for _, fl := range c.Flows {
			fpath := path + ".flows." + fl.Name
			if _, ok := reserved[fl.Name]; ok || c.Field(fl.Name) != nil {
				bad(fpath, "the flow's state is a column named %s, which is taken", fl.Name)
				continue
			}
			initial := ""
			if !fl.Initial.IsExpr() && fl.Initial.Literal != nil {
				s, ok := fl.Initial.Literal.(string)
				if !ok {
					bad(fpath+".initial", "a state is a word, not %v", fl.Initial.Literal)
				}
				initial = s
			}
			add(&Column{Name: fl.Name, Kind: KindText, Default: initial, NotNull: true}, fpath)
			add(&Column{Name: fl.Name + "_since", Kind: KindTime, DefaultNow: true}, fpath)
		}
		if c.Checkout != nil {
			for _, tot := range c.Checkout.Totals {
				tpath := path + ".checkout.totals." + tot.Name
				if f := c.Field(tot.Name); f != nil {
					if f.Type != spec.TypeMoney {
						bad(tpath, "a total is money, and the field %s is %s", f.Name, f.Type)
					}
					continue
				}
				add(&Column{Name: tot.Name, Kind: KindMoney, Default: 0.0}, tpath)
			}
		}
		add(&Column{Name: "created_at", Kind: KindTime, DefaultNow: true, NotNull: true}, path)
		if c.Timestamps {
			add(&Column{Name: "updated_at", Kind: KindTime, DefaultNow: true}, path)
		}
		switch len(c.Key) {
		case 0:
		case 1:
			if t.Column(c.Key[0]) == nil {
				bad(path+".key", "%s is not a field", c.Key[0])
			} else {
				t.Uniques = append(t.Uniques, &Unique{Name: c.Key[0], Columns: []string{c.Key[0]}, Key: true})
			}
		default:
			ok := true
			for _, k := range c.Key {
				if t.Column(k) == nil {
					bad(path+".key", "%s is not a field", k)
					ok = false
				}
			}
			if ok {
				t.Uniques = append(t.Uniques, &Unique{Name: strings.Join(c.Key, ","), Columns: append([]string{}, c.Key...), Key: true})
			}
		}
		out = append(out, t)
	}
	// A ref's kind is its target column's.
	byName := map[string]*Table{}
	for _, t := range out {
		byName[t.Name] = t
	}
	for _, t := range out {
		for _, col := range t.Columns {
			if col.Ref == nil {
				continue
			}
			to := byName[col.Ref.To]
			if to == nil {
				continue // reported by fieldColumn
			}
			if target := to.Column(col.Ref.Column); target != nil {
				col.Kind = target.Kind
				if target.Ref != nil && target.Ref.To != "" {
					// a key that is itself a ref: its kind, once resolved
					if tt := byName[target.Ref.To]; tt != nil {
						if c := tt.Column(target.Ref.Column); c != nil {
							col.Kind = c.Kind
						}
					}
				}
			}
		}
	}
	if len(problems) > 0 {
		return nil, &MigrateError{Problems: problems}
	}
	return out, nil
}

func fieldColumn(app *spec.App, c *spec.Collection, f *spec.Field) (*Column, error) {
	col := &Column{Name: f.Name, Field: f, NotNull: f.Required}
	switch f.Type {
	case spec.TypeText, spec.TypeSlug, spec.TypePhone, spec.TypeEmail, spec.TypeUPIID, spec.TypeTimeOfDay,
		spec.TypePhoto, spec.TypeSequence, spec.TypeRandomDigits, spec.TypeUser:
		col.Kind, col.Default = KindText, ""
	case spec.TypeEnum:
		col.Kind, col.Default = KindText, ""
		col.Values = append([]string{}, f.Values...)
	case spec.TypeInt:
		col.Kind = KindInt
		if !f.Optional || f.Required {
			col.Default = int64(0)
		}
	case spec.TypeMoney:
		col.Kind = KindMoney
		if !f.Optional || f.Required {
			col.Default = 0.0
		}
	case spec.TypeBool:
		col.Kind, col.Default = KindBool, false
	case spec.TypeTimestamp:
		col.Kind = KindTime
	case spec.TypeRef:
		col.Kind = KindText
		to := app.Collection(f.To)
		if to == nil {
			return nil, fmt.Errorf("it refers to %q, which is not a collection", f.To)
		}
		ref := &Ref{To: to.Name, Column: "id", OnDelete: OnDeleteRefuse}
		if len(to.Key) == 1 {
			ref.Column = to.Key[0]
		}
		switch f.OnDelete {
		case "", "refuse", "restrict":
		case OnDeleteCascade:
			ref.OnDelete = OnDeleteCascade
		case OnDeleteSetNull:
			if f.Required {
				return nil, errors.New("a required ref cannot be emptied when the row it names goes: on_delete is cascade or refuse")
			}
			ref.OnDelete = OnDeleteSetNull
		default:
			return nil, fmt.Errorf("on_delete is cascade, set_null or refuse, not %q", f.OnDelete)
		}
		col.Ref = ref
		return col, nil
	default:
		return nil, fmt.Errorf("the type %q is not one the engine has", f.Type)
	}
	if f.Default != nil && !f.Default.IsExpr() && f.Default.Literal != nil {
		lit := f.Default.Literal
		if col.Kind == KindText {
			switch x := lit.(type) {
			case string:
			case int, int64, float64, bool:
				lit = fmt.Sprint(x)
			}
		}
		v, err := writeValue(col, lit)
		if err != nil {
			return nil, fmt.Errorf("the default %v is not a value it holds: %s", f.Default.Literal, err)
		}
		col.Default = v
	}
	return col, nil
}

// Value is v as Insert and Update store it in col, or why it cannot be:
// an int64 for an int, a float64 rounded to paise for money, a time in UTC
// to the microsecond, an enum's value, nil for an empty ref; "" for nil in
// a text column never nil, and an error for nil in any other.
func (t *Table) Value(col *Column, v any) (any, error) {
	out, err := writeValue(col, v)
	if err != nil {
		return nil, fmt.Errorf("store: %s.%s: %w", t.Name, col.Name, err)
	}
	if out == nil && col.NotNull {
		if col.Kind == KindText && col.Ref == nil {
			return "", nil
		}
		return nil, t.Empty(col)
	}
	return out, nil
}

// Empty is the error of a column never nil left empty.
func (t *Table) Empty(col *Column) error {
	return fmt.Errorf("store: %s.%s cannot be empty", t.Name, col.Name)
}

// Missing is a column never nil that has no default: a row must be given it.
func (c *Column) Missing() bool {
	return c.NotNull && c.Default == nil && !c.DefaultNow && c.Name != "id"
}

// FilterValue is v as a filter or GetBy compares col with: of col's kind,
// numbers as they are (never rounded), "" for a ref is nil.
func (t *Table) FilterValue(col *Column, v any) (any, error) {
	if v == nil {
		return nil, nil
	}
	var out any
	var err error
	switch col.Kind {
	case KindInt, KindMoney:
		switch x := v.(type) {
		case float64:
			if math.IsNaN(x) || math.IsInf(x, 0) {
				err = errors.New("a number cannot be NaN or infinite")
			} else {
				out = x
			}
		case float32:
			out = float64(x)
		default:
			out, err = toInt(v)
		}
	default:
		out, err = writeValue(&Column{Kind: col.Kind, Ref: col.Ref}, v)
	}
	if err != nil {
		return nil, fmt.Errorf("store: %s.%s: %w", t.Name, col.Name, err)
	}
	return out, nil
}

func writeValue(col *Column, v any) (any, error) {
	if v == nil {
		return nil, nil
	}
	switch col.Kind {
	case KindText:
		s, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("a text holds a string, not %T", v)
		}
		if !utf8.ValidString(s) {
			return nil, errors.New("a text must be UTF-8")
		}
		if strings.IndexByte(s, 0) >= 0 {
			return nil, errors.New("a text cannot hold a NUL character")
		}
		if col.Ref != nil && s == "" {
			return nil, nil
		}
		if len(col.Values) > 0 && s != "" {
			for _, x := range col.Values {
				if s == x {
					return s, nil
				}
			}
			return nil, fmt.Errorf("%q is not one of its values (%s)", s, strings.Join(col.Values, ", "))
		}
		return s, nil
	case KindInt:
		if f, ok := v.(float64); ok {
			if f != math.Trunc(f) || f < -9.2e18 || f > 9.2e18 {
				return nil, fmt.Errorf("an int holds a whole number, not %v", f)
			}
			return int64(f), nil
		}
		return toInt(v)
	case KindMoney:
		var f float64
		switch x := v.(type) {
		case float64:
			f = x
		case float32:
			f = float64(x)
		default:
			n, err := toInt(v)
			if err != nil {
				return nil, fmt.Errorf("money holds a number, not %T", v)
			}
			f = float64(n.(int64))
		}
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, errors.New("money cannot be NaN or infinite")
		}
		r := RoundMoney(f)
		if math.Abs(r) >= 1e10 {
			return nil, fmt.Errorf("money is less than ₹10,000,000,000, not %v", f)
		}
		return r, nil
	case KindBool:
		b, ok := v.(bool)
		if !ok {
			return nil, fmt.Errorf("a bool holds true or false, not %T", v)
		}
		return b, nil
	case KindTime:
		tm, ok := v.(time.Time)
		if !ok {
			return nil, fmt.Errorf("a timestamp holds a time, not %T", v)
		}
		return Instant(tm), nil
	}
	return nil, fmt.Errorf("the column's kind %q is not one the store has", col.Kind)
}

func toInt(v any) (any, error) {
	switch x := v.(type) {
	case int64:
		return x, nil
	case int:
		return int64(x), nil
	case int32:
		return int64(x), nil
	case int16:
		return int64(x), nil
	case int8:
		return int64(x), nil
	case uint8:
		return int64(x), nil
	case uint16:
		return int64(x), nil
	case uint32:
		return int64(x), nil
	case uint:
		if uint64(x) > math.MaxInt64 {
			break
		}
		return int64(x), nil
	case uint64:
		if x > math.MaxInt64 {
			break
		}
		return int64(x), nil
	}
	return nil, fmt.Errorf("an int holds a whole number, not %T %v", v, v)
}

// Instant is t as a store keeps it: UTC, to the microsecond (Postgres's
// precision).
func Instant(t time.Time) time.Time { return t.UTC().Truncate(time.Microsecond) }

// RoundMoney is v rounded to paise as Postgres's numeric(12,2) rounds it:
// the decimal Go prints for v (1.005, not 1.00499…), half away from zero.
func RoundMoney(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return v
	}
	r, ok := new(big.Rat).SetString(strconv.FormatFloat(v, 'f', -1, 64))
	if !ok {
		return math.Round(v*100) / 100
	}
	r.Mul(r, big.NewRat(100, 1))
	num, den := r.Num(), r.Denom()
	q, m := new(big.Int).QuoRem(num, den, new(big.Int))
	// half away from zero: |2m| >= den
	m2 := new(big.Int).Abs(m)
	m2.Lsh(m2, 1)
	if m2.Cmp(den) >= 0 {
		if num.Sign() < 0 {
			q.Sub(q, big.NewInt(1))
		} else {
			q.Add(q, big.NewInt(1))
		}
	}
	cents, _ := new(big.Float).SetInt(q).Float64()
	return cents / 100
}

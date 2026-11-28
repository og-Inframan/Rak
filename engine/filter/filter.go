// Package filter is a row filter as data: what an access rule's `where`, a
// named filter or a list's query becomes before a store reads rows by it.
// The expr package compiles a CEL condition into a Filter (its constants,
// such as me.scope.shop, already evaluated); a store renders it as SQL
// (store/pg) or evaluates it in memory (store/mem).
package filter

// Ops.
const (
	And    = "and"    // Args all hold
	Or     = "or"     // any of Args holds
	Not    = "not"    // Args[0] does not hold
	Eq     = "eq"     // Field == Value
	Ne     = "ne"     // Field != Value
	Lt     = "lt"     // Field < Value
	Le     = "le"     // Field <= Value
	Gt     = "gt"     // Field > Value
	Ge     = "ge"     // Field >= Value
	In     = "in"     // Field is one of Values
	IsNull = "isnull" // Field is NULL
	True   = "true"   // always (an empty filter)
	False  = "false"  // never
)

// Filter is one node.
type Filter struct {
	Op     string
	Field  string // a column of the collection: a field's name, "id", "created_at", "updated_at", a flow, "<flow>_since"
	Value  any    // string, int64, float64, bool, time.Time, nil
	Values []any
	Args   []*Filter
}

// All is the filter that holds for every row.
func All() *Filter { return &Filter{Op: True} }

// None is the filter that holds for no row.
func None() *Filter { return &Filter{Op: False} }

// AndOf is every filter given; nil ones are left out.
func AndOf(fs ...*Filter) *Filter {
	var args []*Filter
	for _, f := range fs {
		if f != nil && f.Op != True {
			args = append(args, f)
		}
	}
	switch len(args) {
	case 0:
		return All()
	case 1:
		return args[0]
	}
	return &Filter{Op: And, Args: args}
}

// OrOf is any filter given.
func OrOf(fs ...*Filter) *Filter {
	var args []*Filter
	for _, f := range fs {
		if f == nil {
			continue
		}
		if f.Op == True {
			return All()
		}
		if f.Op != False {
			args = append(args, f)
		}
	}
	switch len(args) {
	case 0:
		return None()
	case 1:
		return args[0]
	}
	return &Filter{Op: Or, Args: args}
}

// EqOf is Field == Value.
func EqOf(field string, v any) *Filter { return &Filter{Op: Eq, Field: field, Value: v} }

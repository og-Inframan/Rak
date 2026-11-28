package core

import (
	"sync"

	"github.com/og-inframan/rak/engine/expr"
	"github.com/og-inframan/rak/engine/spec"
)

// The types of what an answer carries beside a collection's fields: its
// computed values, a view's projections, a report's values and lists'
// fields. Each is what the expression evaluates to over the schema's
// field types (expr.TypeOf), worked out once an app: a spec does not
// change.

type typeDocs struct {
	computed map[string][]ValueDoc            // collection -> its computed values
	views    map[string][][]ValueDoc          // view -> each include's fields
	values   map[string][]ValueDoc            // report -> its values
	lists    map[string]map[string][]ValueDoc // report -> list -> its fields
}

var typesCache sync.Map // *spec.App -> *typeDocs

// schemaTypes are e's app's types (an Engine made without expressions
// makes its own).
func (e *Engine) schemaTypes() *typeDocs {
	if v, ok := typesCache.Load(e.App); ok {
		return v.(*typeDocs)
	}
	env := e.Expr
	if env == nil {
		env, _ = expr.New(e.App)
	}
	t := buildTypes(e.App, env)
	v, _ := typesCache.LoadOrStore(e.App, t)
	return v.(*typeDocs)
}

func buildTypes(app *spec.App, env *expr.Env) *typeDocs {
	t := &typeDocs{
		computed: map[string][]ValueDoc{},
		views:    map[string][][]ValueDoc{},
		values:   map[string][]ValueDoc{},
		lists:    map[string]map[string][]ValueDoc{},
	}
	if env == nil {
		return t
	}
	of := func(c *spec.Collection, name, src string, names []string) ValueDoc {
		typ, to := env.TypeOf(c, src, names...)
		return ValueDoc{Name: name, Type: typ, To: to}
	}
	rowNamesOf := []string{"me", "now", "input", "lookups"}
	every := append([]string{}, rowNamesOf...)
	for _, c := range app.Collections {
		every = append(every, c.Name)
	}
	for _, c := range app.Collections {
		for _, x := range c.Computed {
			t.computed[c.Name] = append(t.computed[c.Name], of(c, x.Name, x.Expr, []string{"now", "lookups"}))
		}
	}
	for _, v := range app.Views {
		var incs [][]ValueDoc
		for _, inc := range v.Include {
			c := app.Collection(inc.Collection)
			var docs []ValueDoc
			switch {
			case c == nil:
			case len(inc.Fields) == 0:
				docs = rowValueDocs(c, t.computed[c.Name])
			default:
				for _, p := range inc.Fields {
					docs = append(docs, of(c, p.Name, p.Expr, rowNamesOf))
				}
			}
			incs = append(incs, docs)
		}
		t.views[v.Name] = incs
	}
	for _, r := range app.Reports {
		for _, v := range r.Values {
			t.values[r.Name] = append(t.values[r.Name], of(nil, v.Name, v.Expr, every))
		}
		lists := map[string][]ValueDoc{}
		for _, l := range r.Lists {
			c := app.Collection(l.From)
			docs := []ValueDoc{}
			switch {
			case c == nil:
			case len(l.Fields) == 0:
				docs = rowValueDocs(c, t.computed[c.Name])
			default:
				for _, p := range l.Fields {
					docs = append(docs, of(c, p.Name, p.Expr, every))
				}
			}
			lists[l.Name] = docs
		}
		t.lists[r.Name] = lists
	}
	return t
}

// rowValueDocs are the types of c's answered rows' keys (answerKeys).
func rowValueDocs(c *spec.Collection, computed []ValueDoc) []ValueDoc {
	out := []ValueDoc{{Name: "id", Type: expr.TypeRef, To: c.Name}}
	for _, f := range c.Fields {
		typ, to := expr.FieldType(f)
		out = append(out, ValueDoc{Name: f.Name, Type: typ, To: to})
	}
	for _, fl := range c.Flows {
		out = append(out, ValueDoc{Name: fl.Name, Type: expr.TypeText}, ValueDoc{Name: fl.Name + "_since", Type: expr.TypeTimestamp})
	}
	if c.Checkout != nil {
		for _, x := range c.Checkout.Totals {
			out = append(out, ValueDoc{Name: x.Name, Type: expr.TypeMoney})
		}
	}
	out = append(out, ValueDoc{Name: "created_at", Type: expr.TypeTimestamp})
	if c.Timestamps {
		out = append(out, ValueDoc{Name: "updated_at", Type: expr.TypeTimestamp})
	}
	return append(out, computed...)
}

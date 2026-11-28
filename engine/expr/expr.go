// Package expr is the app.yaml's expressions: CEL (cel.dev/cel-go), with the
// engine's few functions, evaluated against a record and the request.
// Owner: the expr agent.
//
// # Names an expression sees
//
// A record's fields by name (`status`, `shop`), its computed values, and,
// where the context gives them: `me` (roles, scope, profile, email, phone),
// `now`, `input` (what a transition, action, report or export was sent),
// `record` (the row a report list's projection is about), `lookups`, `items`
// and `lines` (a checkout's lines), and in a report every collection's name
// as a list of its rows the report's scope keeps.
//
// Compile and Value/Bool/Template resolve names when they run, against the
// Scope they are given: a name the scope does not have is an error then.
// `lookups` is the app's own where the scope gives none. CompileFor
// compiles for a context (a collection's row and the names given) and
// refuses, at compile time, a name the context does not have and a field a
// collection does not have (shop.open_nw, o.statuss): what validation
// calls, through Check. See names.go.
//
// # Values
//
//   - A ref field is a Ref: it equals (==, in) its Key as a string (the
//     target's key, or its id where the target has no single-field key),
//     either side of ==, and reads the row it points to on selection
//     (shop.open_now, address.area.kind), loaded on first use and at most
//     Depth deep. Its ID is read only for ref.id: comparing never reads it.
//   - Empty: nil (a field left empty, an empty ref, a key input was not
//     sent), null, the empty string and an empty Ref all equal one another,
//     and a field of an empty value is empty: address.area.name of an order
//     with no address is empty, never an error, and copies as nil.
//     `x == null` and `x == ""` are the same test.
//   - A row a list holds (orders in a report, order_items of an order) is
//     a map of its fields with its refs as Refs.
//   - Timestamps are CEL timestamps. `now` is a timestamp (`=now` copies the
//     moment) with fields: now.at (the timestamp), now.time ("HH:MM" in the
//     app's zone), now.date ("YYYY-MM-DD"), now.day and now.month (the
//     zone's start of today and of this month), now.hour, now.minute. A
//     scope gives `now` as Now(t) or as a time.Time.
//   - `input` is a map whose missing keys read as empty (input.shop == null
//     when no shop was sent).
//   - Numbers: an int is an int64, money a double. Arithmetic between an int
//     and a double is a double (price * qty, items_total + delivery_fee),
//     ints alone stay ints, and comparisons and equality work across them
//     (stock_count < 5.5, price == 40). Nothing rounds but sum(): money is
//     rounded to paise where it is written.
//
// # Functions, beside CEL's own and its strings, math and lists extensions
//
//   - list.sum(): the sum of a list of numbers (0 for none), as a double
//     rounded to paise when any is a double, else an int.
//   - keyword_match(text, table, fallback): the first key of table (a
//     lookups map of key -> list of words) one of whose words is a whole
//     word (or run of words) of text, lower-cased; fallback where none. The
//     app's lookups keep the file's order (spec's LookupKeys); any other
//     table is read in order where it is an Ordered, else sorted.
//   - date(ts), time(ts): "YYYY-MM-DD" and "HH:MM" in the app's zone.
//   - string(x) for numbers prints 40, 40.5, never 40.000000; a ref prints
//     its key, empty prints the empty string.
//   - list.join(sep) joins any values, each as string() prints it.
//
// Lists are written with CEL's own macros: orders.filter(o, o.status ==
// 'pending').size(), lines.map(l, l.price * l.qty).sum(),
// [a, b].filter(s, s != "").join(', ').
package expr

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"time"
	_ "time/tzdata" // the app's zone, wherever the engine runs

	"cel.dev/cel-go/cel"
	"cel.dev/cel-go/common/ast"
	"cel.dev/cel-go/common/types"
	"cel.dev/cel-go/common/types/ref"
	"cel.dev/cel-go/ext"
	"cel.dev/cel-go/interpreter"

	"github.com/og-inframan/rak/engine/filter"
	"github.com/og-inframan/rak/engine/spec"
)

// ErrNotBuilt is what the skeleton answers.
var ErrNotBuilt = errors.New("expr: not built yet")

// ErrNotSQL is a condition a store cannot read rows by: Filter refuses it,
// and the spec agent's Validate reports it where a list needs a filter
// (an access `where`, a named filter, a view's or report's `where` may be
// evaluated per row instead).
var ErrNotSQL = errors.New("expr: not a row filter")

// Env compiles and runs an app's expressions. It is safe for concurrent
// use; compiled programs are cached by their source (and context).
type Env struct {
	App  *spec.App
	Zone *time.Location

	cel     *cel.Env
	adapter *adapter
	progs   sync.Map // cache key -> *Program
	envs    sync.Map // context key -> *cel.Env
	lookups any      // the app's lookups, their maps in the file's order
}

// New is the environment for an app.
func New(app *spec.App) (*Env, error) {
	if app == nil {
		app = &spec.App{}
	}
	zone := time.UTC
	if app.Timezone != "" {
		z, err := time.LoadLocation(app.Timezone)
		if err != nil {
			return nil, fmt.Errorf("expr: the time zone %q: %w", app.Timezone, err)
		}
		zone = z
	}
	e := &Env{App: app, Zone: zone}
	e.lookups = orderLookups("", map[string]any(app.Lookups), app.LookupKeys)
	reg, err := types.NewRegistry()
	if err != nil {
		return nil, err
	}
	e.adapter = &adapter{base: reg, zone: zone}
	opts := []cel.EnvOption{
		cel.CustomTypeAdapter(e.adapter),
		cel.CustomTypeProvider(reg),
		cel.EnableMacroCallTracking(),
		cel.CrossTypeNumericComparisons(true),
		ext.Strings(),
		ext.Math(),
		ext.Lists(),
	}
	opts = append(opts, e.functions()...)
	opts = append(opts, truthFunction())
	ce, err := cel.NewEnv(opts...)
	if err != nil {
		return nil, fmt.Errorf("expr: %w", err)
	}
	e.cel = ce
	return e, nil
}

// Program is a compiled expression.
type Program struct {
	Source string

	prg cel.Program
}

// Scope is the names an expression sees (package doc).
type Scope interface {
	Lookup(name string) (any, bool)
}

// Ref is a ref field's value. An empty ref is nil, or a Ref whose Key and
// ID are both "": it reads as empty.
type Ref interface {
	// Key is what it is compared by: the target's key, or its id.
	Key() string
	// ID is the target row's id.
	ID() string
	// Field is a field of the row it points to, loading it on first use.
	// (nil, true) is a field left empty; ok is false for a name the row
	// does not have.
	Field(name string) (any, bool)
}

// Map is a Scope of a map.
type Map map[string]any

// Lookup is the map's value.
func (m Map) Lookup(name string) (any, bool) { v, ok := m[name]; return v, ok }

// Layered is scopes read in order: the first that has a name answers it.
type Layered []Scope

// Lookup is the first scope's value.
func (l Layered) Lookup(name string) (any, bool) {
	for _, s := range l {
		if s == nil {
			continue
		}
		if v, ok := s.Lookup(name); ok {
			return v, true
		}
	}
	return nil, false
}

// Compile checks src and keeps it (compiled once, run many times). Names
// are resolved when it runs, against the scope it is given; what Compile
// refuses is a syntax error and a function the engine does not have. For a
// compile that also knows the names, see CompileFor.
func (e *Env) Compile(src string) (*Program, error) {
	key := "\x00" + src
	if p, ok := e.progs.Load(key); ok {
		return p.(*Program), nil
	}
	parsed, iss := e.cel.Parse(src)
	if iss.Err() != nil {
		return nil, compileError(src, iss.Err())
	}
	if err := e.checkFunctions(parsed.NativeRep().Expr()); err != nil {
		return nil, compileError(src, err)
	}
	truthful(parsed.NativeRep().Expr())
	prg, err := e.cel.Program(parsed, cel.CustomDecoratorV2(e.decorate))
	if err != nil {
		return nil, compileError(src, err)
	}
	p := &Program{Source: src, prg: prg}
	actual, _ := e.progs.LoadOrStore(key, p)
	return actual.(*Program), nil
}

func compileError(src string, err error) error {
	msg := strings.TrimSpace(err.Error())
	msg = strings.TrimPrefix(msg, "ERROR: <input>:")
	return fmt.Errorf("the expression %q: %s", src, msg)
}

// checkFunctions refuses a call of a function the environment does not
// have (a parse alone does not).
func (e *Env) checkFunctions(root ast.Expr) error {
	var bad error
	ast.PreOrderVisit(root, ast.NewExprVisitor(func(x ast.Expr) {
		if bad != nil || x.Kind() != ast.CallKind {
			return
		}
		c := x.AsCall()
		name := c.FunctionName()
		if e.cel.HasFunction(name) {
			return
		}
		if c.IsMemberFunction() {
			if q, ok := qualifiedName(c.Target()); ok && e.cel.HasFunction(q+"."+name) {
				return
			}
		}
		bad = fmt.Errorf("there is no function %s()", name)
	}))
	return bad
}

// qualifiedName is a.b.c as a name, where x is idents and selections.
func qualifiedName(x ast.Expr) (string, bool) {
	switch x.Kind() {
	case ast.IdentKind:
		return x.AsIdent(), true
	case ast.SelectKind:
		s := x.AsSelect()
		if q, ok := qualifiedName(s.Operand()); ok {
			return q + "." + s.FieldName(), true
		}
	}
	return "", false
}

// Eval runs p against s. The answer is a Go value: string, int64, float64,
// bool, time.Time, nil, []any, map[string]any, or a Ref (a ref copied, as
// `=address`; an empty one is nil).
func (e *Env) Eval(p *Program, s Scope) (any, error) {
	v, err := e.eval(p, s)
	if err != nil {
		return nil, err
	}
	out, err := toGo(v)
	if err != nil {
		return nil, fmt.Errorf("the expression %q: %w", p.Source, err)
	}
	return out, nil
}

func (e *Env) eval(p *Program, s Scope) (ref.Val, error) {
	if p == nil || p.prg == nil {
		return nil, errors.New("expr: no program")
	}
	v, _, err := p.prg.Eval(&activation{s: s, e: e})
	if err != nil {
		return nil, fmt.Errorf("the expression %q: %w", p.Source, err)
	}
	return v, nil
}

// Bool compiles (or reuses) and runs a condition. An empty answer is
// false.
func (e *Env) Bool(src string, s Scope) (bool, error) {
	p, err := e.Compile(src)
	if err != nil {
		return false, err
	}
	return e.EvalBool(p, s)
}

// EvalBool runs a compiled condition: true, false, and empty as false.
func (e *Env) EvalBool(p *Program, s Scope) (bool, error) {
	v, err := e.eval(p, s)
	if err != nil {
		return false, err
	}
	switch b := v.(type) {
	case types.Bool:
		return bool(b), nil
	}
	if isEmpty(v) {
		return false, nil
	}
	return false, fmt.Errorf("the condition %q is a %s, not true or false", p.Source, v.Type().TypeName())
}

// Value compiles (or reuses) and runs an expression.
func (e *Env) Value(src string, s Scope) (any, error) {
	p, err := e.Compile(src)
	if err != nil {
		return nil, err
	}
	return e.Eval(p, s)
}

// Template fills a message's {expression} pieces: each piece's value as
// string() prints it (empty as nothing). The pieces are found as
// spec.SplitTemplate finds them.
func (e *Env) Template(msg string, s Scope) (string, error) {
	parts, err := splitTemplate(msg)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, p := range parts {
		if !p.expr {
			b.WriteString(p.text)
			continue
		}
		prg, err := e.Compile(p.text)
		if err != nil {
			return "", err
		}
		v, err := e.eval(prg, s)
		if err != nil {
			return "", err
		}
		str := stringOf(v, e.Zone)
		if types.IsError(str) {
			return "", fmt.Errorf("the expression %q: %v", p.text, str)
		}
		b.WriteString(string(str.(types.String)))
	}
	return b.String(), nil
}

// Filter compiles a condition on a collection's rows into a row filter.
// consts answers the names that are not the collection's columns (me,
// now, input, lookups): they are evaluated now and become values. A
// condition that is not a comparison of columns with values joined by &&,
// || and !, `col in [...]`, a bool column, or `col == null`, is ErrNotSQL.
// See tofilter.go.
func (e *Env) Filter(coll *spec.Collection, src string, consts Scope) (*filter.Filter, error) {
	return e.toFilter(coll, src, consts)
}

// Now is `now` at t in the app's zone, as a scope gives it: its at, time,
// date, day and month. A scope may give `now` as a time.Time instead; an
// expression reads both alike (package doc).
func (e *Env) Now(t time.Time) map[string]any {
	l := t.In(e.Zone)
	return map[string]any{
		"at":    t.UTC(),
		"time":  l.Format("15:04"),
		"date":  l.Format("2006-01-02"),
		"day":   time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, e.Zone).UTC(),
		"month": time.Date(l.Year(), l.Month(), 1, 0, 0, 0, 0, e.Zone).UTC(),
	}
}

// orderLookups is the app's lookups with each map whose keys the file's
// order gives (spec's LookupKeys, by path) an Ordered.
func orderLookups(path string, v any, keys map[string][]string) any {
	join := func(k string) string {
		if path == "" {
			return k
		}
		return path + "." + k
	}
	switch x := v.(type) {
	case map[string]any:
		m := make(map[string]any, len(x))
		for k, val := range x {
			m[k] = orderLookups(join(k), val, keys)
		}
		if order, ok := keys[path]; ok && path != "" && len(order) == len(m) {
			return &orderedLookup{keys: order, m: m}
		}
		return m
	case []any:
		l := make([]any, len(x))
		for i, val := range x {
			l[i] = orderLookups(fmt.Sprintf("%s[%d]", path, i), val, keys)
		}
		return l
	}
	return v
}

func sameMap(a, b map[string]any) bool {
	return a != nil && b != nil && reflect.ValueOf(a).UnsafePointer() == reflect.ValueOf(b).UnsafePointer()
}

// orderedLookup is a lookups map in the file's order.
type orderedLookup struct {
	keys []string
	m    map[string]any
}

func (o *orderedLookup) Keys() []string              { return o.keys }
func (o *orderedLookup) Lookup(k string) (any, bool) { v, ok := o.m[k]; return v, ok }

// activation is a Scope as CEL reads names.
type activation struct {
	s Scope
	e *Env
}

func (a *activation) ResolveName(name string) (any, bool) {
	if a.s != nil {
		if v, ok := a.s.Lookup(name); ok {
			switch name {
			case "now":
				return a.e.nowOf(v), true
			case "input":
				return loose(a.e.adapter.NativeToValue(v)), true
			case "lookups":
				// The app's own, as a scope may pass it: in the file's order.
				if m, ok := v.(map[string]any); ok && sameMap(m, a.e.App.Lookups) {
					return a.e.lookups, true
				}
			}
			return v, true
		}
	}
	switch name {
	case "lookups":
		return a.e.lookups, true
	}
	return nil, false
}

func (a *activation) Parent() interpreter.Activation { return nil }

// nowOf is a scope's `now` as the now value.
func (e *Env) nowOf(v any) any {
	switch x := v.(type) {
	case time.Time:
		return nowVal{at: x, zone: e.Zone}
	case map[string]any:
		if at, ok := x["at"].(time.Time); ok {
			return nowVal{at: at, zone: e.Zone}
		}
	case nowVal:
		return x
	}
	return v
}

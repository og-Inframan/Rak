package expr

import (
	"fmt"
	"sort"
	"strings"

	"cel.dev/cel-go/cel"
	"cel.dev/cel-go/common/ast"
	"cel.dev/cel-go/common/operators"

	"github.com/og-inframan/rak/engine/spec"
)

// Names, and what core calls.
//
// Compile knows no names: a program resolves them when it runs, so one
// compiled program serves every scope, and an unknown name is an error then
// (what Value, Bool and Template do).
//
// CompileFor compiles for a context: a row of a collection (nil: none) and
// the other names it may read. A name the context does not have is a
// compile error, and so is a field a row does not have, read through a ref
// (shop.open_nw), on `record`, or on a row of a list (o.statuss in
// orders.filter(o, …)). Its program runs as Compile's does. It is what
// validation needs, and what core may use at boot to compile each
// expression once in its context.
//
// The context's names are:
//
//   - the row's own (RowNames): its fields, id, created_at, updated_at,
//     each flow and <flow>_since, the checkout's totals, user, the computed
//     values, and each collection with a ref to it, by that collection's
//     name (order_items of an order, a list of its rows);
//   - `record`: the row itself, where there is a row;
//   - each of names: `now` (its fields: at, time, date, day, month, hour,
//     minute), a collection's name (a list of its rows: a report), and
//     anything else (me, input, lookups, items, lines, list, from, to) as a
//     value whose fields are not known.
//
// The names a context gives, by where an expression is (Check reads the
// path spec.Validate names and gives these):
//
//	computed                     row, now, lookups
//	rules, keep_when, default,   row, me, now, input, lookups
//	  access where, filters,
//	  actions, flows
//	a step's set, its creates    row, me, now, input, lookups, created
//	a role's where               its member row, me, now, lookups
//	checkout require, totals,    row (the order), me, now, input, lookups,
//	  set, snapshot                items, lines
//	stock.short / short_item     list / name, qty, qty_left
//	view include                 the included collection's row, me, now, input, lookups
//	report scope                 any collection's row (lenient), me, now, input, lookups
//	report values                me, now, input, lookups, every collection
//	report list where            the list's row, me, now, input, lookups
//	report list fields           the list's row (and record), me, now, input,
//	                               lookups, every collection
//	export scope, columns        the export's row, me, now, input, lookups
//	export file                  from, to
//	export range's sentences     from, to, max_days, input

// shape is what an expression knows of a value: a row of a collection, a
// list of them, now, or nothing (dyn).
type shape struct {
	kind string // "", row, list, now, created
	coll *spec.Collection
	// made is a step's `created`: each create's name to the collection it
	// makes a row in (kind created).
	made map[string]*spec.Collection
}

var dynShape = shape{}

// RowNames is the names a row of coll has (the CompileFor doc).
func (e *Env) RowNames(coll *spec.Collection) []string {
	var out []string
	for n := range e.rowShapes(coll) {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

func (e *Env) rowShapes(coll *spec.Collection) map[string]shape {
	m := map[string]shape{}
	if coll == nil {
		return m
	}
	for _, c := range columnsOf(coll) {
		m[c.name] = dynShape
	}
	m["updated_at"] = dynShape // read as empty where the collection keeps none
	for _, f := range coll.Fields {
		if f.Type == spec.TypeRef {
			if to := e.App.Collection(f.To); to != nil {
				m[f.Name] = shape{kind: "row", coll: to}
			}
		}
	}
	for _, c := range coll.Computed {
		m[c.Name] = dynShape
	}
	for _, other := range e.App.Collections {
		for _, f := range other.Fields {
			if f.Type == spec.TypeRef && f.To == coll.Name {
				if _, taken := m[other.Name]; !taken {
					m[other.Name] = shape{kind: "list", coll: other}
				}
			}
		}
	}
	return m
}

// context is what CompileFor compiles for.
type context struct {
	key    string
	shapes map[string]shape
}

func (e *Env) contextOf(coll *spec.Collection, names []string) *context {
	sorted := append([]string(nil), names...)
	sort.Strings(sorted)
	cname := ""
	if coll != nil {
		cname = coll.Name
	}
	c := &context{key: cname + "\x00" + strings.Join(sorted, ","), shapes: e.rowShapes(coll)}
	if coll != nil {
		if _, ok := c.shapes["record"]; !ok {
			c.shapes["record"] = shape{kind: "row", coll: coll}
		}
	}
	for _, n := range names {
		if _, ok := c.shapes[n]; ok {
			continue
		}
		switch {
		case n == "now":
			c.shapes[n] = shape{kind: "now"}
		case strings.HasPrefix(n, createdPrefix):
			sh := shape{kind: "created", made: map[string]*spec.Collection{}}
			for _, pair := range strings.Split(strings.TrimPrefix(n, createdPrefix), ",") {
				if name, into, ok := strings.Cut(pair, "="); ok {
					sh.made[name] = e.App.Collection(into)
				}
			}
			c.shapes[createdVar] = sh
		case e.App.Collection(n) != nil:
			c.shapes[n] = shape{kind: "list", coll: e.App.Collection(n)}
		default:
			c.shapes[n] = dynShape
		}
	}
	return c
}

// celFor is the CEL environment with a context's names declared.
func (e *Env) celFor(c *context) (*cel.Env, error) {
	if ce, ok := e.envs.Load(c.key); ok {
		return ce.(*cel.Env), nil
	}
	var vars []cel.EnvOption
	for n := range c.shapes {
		vars = append(vars, cel.Variable(n, cel.DynType))
	}
	if _, ok := c.shapes["lookups"]; !ok {
		vars = append(vars, cel.Variable("lookups", cel.DynType))
	}
	ce, err := e.cel.Extend(vars...)
	if err != nil {
		return nil, err
	}
	actual, _ := e.envs.LoadOrStore(c.key, ce)
	return actual.(*cel.Env), nil
}

// CompileFor compiles src for a row of coll (nil: no row) that may also
// read names (the doc above): an unknown name or field is a compile error.
func (e *Env) CompileFor(coll *spec.Collection, src string, names ...string) (*Program, error) {
	c := e.contextOf(coll, names)
	key := "for\x00" + c.key + "\x00" + src
	if p, ok := e.progs.Load(key); ok {
		return p.(*Program), nil
	}
	ce, err := e.celFor(c)
	if err != nil {
		return nil, err
	}
	parsed, iss := ce.Parse(src)
	if iss.Err() != nil {
		return nil, compileError(src, iss.Err())
	}
	truthful(parsed.NativeRep().Expr())
	checked, iss := ce.Check(parsed)
	if iss.Err() != nil {
		return nil, compileError(src, iss.Err())
	}
	w := &shapeWalk{e: e, src: src, info: parsed.NativeRep().SourceInfo()}
	w.walk(parsed.NativeRep().Expr(), c.shapes)
	if w.err != nil {
		return nil, w.err
	}
	prg, err := ce.Program(checked, cel.CustomDecoratorV2(e.decorate))
	if err != nil {
		return nil, compileError(src, err)
	}
	p := &Program{Source: src, prg: prg}
	actual, _ := e.progs.LoadOrStore(key, p)
	return actual.(*Program), nil
}

// CheckFor is CompileFor's error alone; a message's {pieces} are each
// compiled where msg is true.
func (e *Env) CheckFor(coll *spec.Collection, src string, msg bool, names ...string) error {
	if !msg {
		_, err := e.CompileFor(coll, src, names...)
		return err
	}
	pieces, err := TemplatePieces(src)
	if err != nil {
		return err
	}
	for _, p := range pieces {
		if _, err := e.CompileFor(coll, p, names...); err != nil {
			return err
		}
	}
	return nil
}

// shapeWalk finds a field a row does not have.
type shapeWalk struct {
	e    *Env
	src  string
	info *ast.SourceInfo
	err  error
}

func (w *shapeWalk) fail(format string, args ...any) {
	if w.err == nil {
		w.err = fmt.Errorf("the expression %q: %s", w.src, fmt.Sprintf(format, args...))
	}
}

// walk is x's shape, with names bound as given.
func (w *shapeWalk) walk(x ast.Expr, names map[string]shape) shape {
	if w.err != nil {
		return dynShape
	}
	switch x.Kind() {
	case ast.IdentKind:
		return names[x.AsIdent()]
	case ast.SelectKind:
		s := x.AsSelect()
		return w.field(w.walk(s.Operand(), names), s.FieldName(), s.IsTestOnly())
	case ast.CallKind:
		c := x.AsCall()
		var target shape
		if c.IsMemberFunction() {
			target = w.walk(c.Target(), names)
		}
		var args []shape
		for _, a := range c.Args() {
			args = append(args, w.walk(a, names))
		}
		if c.FunctionName() == operators.Index && len(args) == 2 && args[0].kind == "list" {
			return shape{kind: "row", coll: args[0].coll}
		}
		_ = target
		return dynShape
	case ast.ListKind:
		for _, a := range x.AsList().Elements() {
			w.walk(a, names)
		}
	case ast.MapKind:
		for _, en := range x.AsMap().Entries() {
			m := en.AsMapEntry()
			w.walk(m.Key(), names)
			w.walk(m.Value(), names)
		}
	case ast.StructKind:
		for _, f := range x.AsStruct().Fields() {
			w.walk(f.AsStructField().Value(), names)
		}
	case ast.ComprehensionKind:
		c := x.AsComprehension()
		rng := w.walk(c.IterRange(), names)
		w.walk(c.AccuInit(), names)
		inner := make(map[string]shape, len(names)+2)
		for k, v := range names {
			inner[k] = v
		}
		elem := dynShape
		if rng.kind == "list" {
			elem = shape{kind: "row", coll: rng.coll}
		}
		if c.HasIterVar2() {
			inner[c.IterVar()] = dynShape
			inner[c.IterVar2()] = elem
		} else {
			inner[c.IterVar()] = elem
		}
		inner[c.AccuVar()] = dynShape
		w.walk(c.LoopCondition(), inner)
		w.walk(c.LoopStep(), inner)
		w.walk(c.Result(), inner)
		if call, ok := w.info.GetMacroCall(x.ID()); ok && call.Kind() == ast.CallKind && call.AsCall().FunctionName() == "filter" {
			return rng
		}
	}
	return dynShape
}

// field is the shape of s.name, failing where s is a row without it.
func (w *shapeWalk) field(s shape, name string, test bool) shape {
	switch s.kind {
	case "row":
		fs := w.e.rowShapes(s.coll)
		f, ok := fs[name]
		if !ok {
			w.fail("%s has no field %s (it has %s)", s.coll.Name, name, strings.Join(sortedKeys(fs), ", "))
			return dynShape
		}
		return f
	case "list":
		if !test {
			w.fail("%s is a list of %s rows: read a row of it (%s.filter(x, …), .map(x, x.%s))", name, s.coll.Name, s.coll.Name, name)
		}
	case "now":
		switch name {
		case "at", "time", "date", "day", "month", "hour", "minute":
		default:
			w.fail("now has no field %s (it has at, time, date, day, month, hour, minute)", name)
		}
	case "created":
		into, ok := s.made[name]
		if !ok {
			var names []string
			for n := range s.made {
				names = append(names, n)
			}
			sort.Strings(names)
			w.fail("the step makes no row called %s (it makes %s)", name, strings.Join(names, ", "))
			return dynShape
		}
		if into != nil {
			return shape{kind: "row", coll: into}
		}
	}
	return dynShape
}

func sortedKeys(m map[string]shape) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Check is a check for spec.Validate (its compile func), and for core's
// compile at boot: where is the path of the expression in the file, as
// Validate names it ("collections.orders.flows.status.transitions.cancel.
// by.customer.when", "reports.dashboard.values.today_orders"), and src is
// compiled as one expression in the context the path names (the doc
// above). On a message's path src is one {piece}, already split by
// spec.SplitTemplate: Check never splits it again. A path it cannot read
// is checked as Compile checks.
func (e *Env) Check(where, src string) error {
	coll, names, ok := e.contextAt(where)
	if !ok {
		_, err := e.Compile(src)
		return err
	}
	_, err := e.CompileFor(coll, src, names...)
	return err
}

// Checker is Check as the func spec.Validate takes.
func (e *Env) Checker() func(where, expr string) error { return e.Check }

// pathSegments is a path's names: "rules[0].check" is rules, check.
func pathSegments(where string) []string {
	var out []string
	for _, s := range strings.Split(where, ".") {
		if i := strings.IndexByte(s, '['); i >= 0 {
			s = s[:i]
		}
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

var rowNames = []string{"me", "now", "input", "lookups"}

// contextAt is the context of a path (the doc above).
func (e *Env) contextAt(where string) (coll *spec.Collection, names []string, ok bool) {
	segs := pathSegments(where)
	if len(segs) < 2 {
		return nil, nil, false
	}
	has := func(s string) bool {
		for _, x := range segs {
			if x == s {
				return true
			}
		}
		return false
	}
	all := func(base ...string) []string {
		out := append([]string(nil), base...)
		for _, c := range e.App.Collections {
			out = append(out, c.Name)
		}
		return out
	}
	switch segs[0] {
	case "collections":
		coll = e.App.Collection(segs[1])
		if coll == nil {
			return nil, nil, false
		}
		switch {
		case has("computed"):
			return coll, []string{"now", "lookups"}, true
		case has("short"):
			return nil, []string{"list"}, true
		case has("short_item"):
			return nil, []string{"name", "qty", "qty_left"}, true
		case has("checkout") || has("snapshot"):
			return coll, append(append([]string(nil), rowNames...), "items", "lines"), true
		case (has("actions") || has("transitions")) && (has("create") || has("set")):
			// a step's set and its creates read the rows it makes
			return coll, append(append([]string(nil), rowNames...), e.createdName(coll, segs)), true
		}
		return coll, rowNames, true
	case "roles":
		// a role's where: its member row, me's sign-in, now, lookups
		if len(segs) >= 3 && segs[2] == "where" {
			if r := e.App.Role(segs[1]); r != nil {
				if coll = e.App.Collection(r.From); coll != nil {
					return coll, []string{"me", "now", "lookups"}, true
				}
			}
		}
	case "views":
		if len(segs) >= 4 && segs[2] == "include" {
			if coll = e.App.Collection(segs[3]); coll != nil {
				return coll, rowNames, true
			}
		}
	case "reports":
		if len(segs) < 3 {
			return nil, nil, false
		}
		r := e.report(segs[1])
		switch segs[2] {
		case "values":
			return nil, all(rowNames...), true
		case "lists":
			if r == nil || len(segs) < 4 {
				return nil, nil, false
			}
			for _, l := range r.Lists {
				if l.Name != segs[3] {
					continue
				}
				coll = e.App.Collection(l.From)
				if len(segs) >= 5 && segs[4] == "where" {
					return coll, rowNames, true
				}
				return coll, all(rowNames...), true
			}
		}
		return nil, nil, false // a scope: every collection it reads, so any
	case "exports":
		x := e.export(segs[1])
		if x == nil || len(segs) < 3 {
			return nil, nil, false
		}
		if segs[2] == "file" {
			return nil, []string{"from", "to"}, true
		}
		if segs[2] == "range" {
			return nil, []string{"from", "to", "max_days", "input"}, true
		}
		if coll = e.App.Collection(x.From); coll != nil {
			return coll, rowNames, true
		}
	}
	return nil, nil, false
}

// createdVar is what a step's set reads the rows it made by; createdPrefix
// names its shape as a context's name: "created:<name>=<into>,…".
const (
	createdVar    = "created"
	createdPrefix = "created:"
)

// createdName is the context name of the rows the step at segs makes
// (collections.<c>.actions.<a>…, or collections.<c>.flows.<f>.
// transitions.<t>[.by.<roles>]…): "created" alone where the step is not
// found.
func (e *Env) createdName(coll *spec.Collection, segs []string) string {
	var cs []*spec.Create
	switch {
	case len(segs) >= 4 && segs[2] == "actions":
		for _, a := range coll.Actions {
			if a.Name == segs[3] {
				cs = a.Creates
			}
		}
	case len(segs) >= 6 && segs[2] == "flows" && segs[4] == "transitions":
		fl := coll.Flow(segs[3])
		if fl == nil {
			return createdVar
		}
		for _, t := range fl.Transitions {
			if t.Name != segs[5] {
				continue
			}
			cs = t.Creates
			if len(segs) >= 8 && segs[6] == "by" {
				for _, tm := range t.Terms {
					if strings.Join(tm.Roles, ", ") == segs[7] && tm.Creates != nil {
						cs = tm.Creates
					}
				}
			}
		}
	default:
		return createdVar
	}
	var pairs []string
	for _, x := range cs {
		if x != nil {
			pairs = append(pairs, x.Name+"="+x.Into)
		}
	}
	if len(pairs) == 0 {
		// a step that makes no rows: `created` is what it was (a field of
		// that name, or nothing; spec names a created.<x> it reads)
		return createdVar
	}
	return createdPrefix + strings.Join(pairs, ",")
}

func (e *Env) report(name string) *spec.Report {
	for _, r := range e.App.Reports {
		if r.Name == name {
			return r
		}
	}
	return nil
}

func (e *Env) export(name string) *spec.Export {
	for _, x := range e.App.Exports {
		if x.Name == name {
			return x
		}
	}
	return nil
}

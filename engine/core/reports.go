package core

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"sync"

	"cel.dev/cel-go/cel"
	celast "cel.dev/cel-go/common/ast"
	"cel.dev/cel-go/common/types"

	"github.com/og-inframan/rak/engine/expr"
	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store"
)

// Report is a report's values and lists for me, in.
//
// The rows of every collection it reads are those of the scope the role me
// reads it through gives (the first of me's roles the report names): a
// shopkeeper's are their shop's, an owner's every shop's or the one
// ?shop= names, so an input narrows within the scope and never past it.
// A scope applies to a collection that has the columns it names; another
// (shops, under "shop == me.scope.shop") is read whole.
//
// Each collection a value reads is read once, filtered in the store by
// the scope, and every value and list reads that one copy.
func (e *Engine) Report(ctx context.Context, me Me, name string, in Record) (Record, error) {
	var rp *spec.Report
	for _, r := range e.App.Reports {
		if r.Name == name {
			rp = r
		}
	}
	if rp == nil {
		return nil, Refuse(404, CodeNotFound, "There is no report named "+name+".")
	}
	role, ok := actingRole(me, rp.By)
	if !ok {
		return nil, Refuse(403, CodeForbidden, "You may not see that.")
	}
	in = readInput(in, reportInputs(rp))
	scopeSrc := rp.Scope[role]

	// the lists me is given, and every expression they and the values hold
	var lists []*spec.ReportList
	srcs := []string{}
	for _, v := range rp.Values {
		srcs = append(srcs, v.Expr)
	}
	for _, l := range rp.Lists {
		if l.Only != "" && !holds(me, l.Only) {
			continue
		}
		lists = append(lists, l)
		if l.Where != "" {
			srcs = append(srcs, l.Where)
		}
		for _, p := range l.Fields {
			srcs = append(srcs, p.Expr)
		}
	}
	wants := wantedComputed(e.App, srcs)

	out := Record{}
	err := e.DB.Tx(ctx, func(tx store.Tx) error {
		// the collections the values and lists read, each once
		data := map[string][]any{}
		for _, cname := range collectionsRead(e.App, srcs) {
			c := e.App.Collection(cname)
			rows, err := e.readRows(ctx, tx, me, c, in, scopeFor(c, scopeSrc), nil, readOpts{})
			if err != nil {
				return err
			}
			items := make([]any, len(rows))
			for i, r := range rows {
				items[i] = e.rowValue(ctx, tx, me, c, r, wants[cname])
			}
			data[cname] = items
		}
		dataScope := expr.Map{}
		for k, v := range data {
			dataScope[k] = v
		}

		var first *spec.Collection
		if len(e.App.Collections) > 0 {
			first = e.App.Collections[0]
		}
		base := expr.Layered{dataScope, expr.Map{"input": in}, e.Scope(ctx, tx, me, first, nil, in)}
		for _, v := range rp.Values {
			val, err := e.Expr.Value(v.Expr, base)
			if err != nil {
				return fmt.Errorf("report %s, value %s: %w", rp.Name, v.Name, err)
			}
			out[v.Name] = plain(val)
		}

		for _, l := range rp.Lists {
			out[l.Name] = []Record{}
		}
		for _, l := range lists {
			c := e.App.Collection(l.From)
			if c == nil {
				return fmt.Errorf("report %s, list %s: no collection %q", rp.Name, l.Name, l.From)
			}
			rows, err := e.readRows(ctx, tx, me, c, in, scopeFor(c, scopeSrc), nil, readOpts{
				where: l.Where, order: l.Order, limit: l.Limit,
			})
			if err != nil {
				return err
			}
			items := make([]Record, 0, len(rows))
			for _, r := range rows {
				if len(l.Fields) == 0 {
					rec, err := e.Answer(ctx, tx, me, c, r)
					if err != nil {
						return err
					}
					items = append(items, rec)
					continue
				}
				sc := rowScope{
					coll:   c,
					fields: e.Scope(ctx, tx, me, c, r, in),
					first: expr.Map{
						"record": e.rowValue(ctx, tx, me, c, r, computedNames(c)),
						"input":  in,
					},
					names: dataScope,
				}
				rec, err := e.project(l.Fields, sc)
				if err != nil {
					return fmt.Errorf("report %s, list %s: %w", rp.Name, l.Name, err)
				}
				items = append(items, rec)
			}
			out[l.Name] = items
		}
		return nil
	})
	if err != nil {
		return nil, e.Refused(err)
	}
	return out, nil
}

// actingRole is the first of me's roles that by names: the role me reads
// a report or an export through.
func actingRole(me Me, by []string) (string, bool) {
	for _, r := range me.Roles {
		if contains(by, r) {
			return r, true
		}
	}
	if contains(by, "anyone") {
		return "anyone", true
	}
	return "", false
}

// scopeFor is the scope's condition where it applies to c (every name it
// reads, but me, now, input and lookups, is a column or computed value of
// c), "" where it does not.
func scopeFor(c *spec.Collection, src string) string {
	if src == "" || c == nil {
		return ""
	}
	info := exprInfo(src)
	if info == nil {
		return src // unreadable here: let the expression's own error say so
	}
	cols := columnsOf(c)
	for n := range info.idents {
		if constNames[n] {
			continue
		}
		if !cols[n] && !isComputed(c, n) {
			return ""
		}
	}
	return src
}

// names an expression sees that are not a row's columns
var constNames = map[string]bool{"me": true, "now": true, "input": true, "lookups": true, "record": true}

// readInput is in with every name names lists present (nil where it was
// not sent), and a value sent empty as nil: "?shop=" is no shop.
func readInput(in Record, names []string) Record {
	out := Record{}
	for k, v := range in {
		if s, ok := v.(string); ok && s == "" {
			v = nil
		}
		out[k] = v
	}
	for _, n := range names {
		if _, ok := out[n]; !ok {
			out[n] = nil
		}
	}
	return out
}

// reportInputs are the input names a report reads, sorted.
func reportInputs(r *spec.Report) []string {
	var srcs []string
	for _, s := range sortedValues(r.Scope) {
		srcs = append(srcs, s)
	}
	for _, v := range r.Values {
		srcs = append(srcs, v.Expr)
	}
	for _, l := range r.Lists {
		srcs = append(srcs, l.Where)
		for _, p := range l.Fields {
			srcs = append(srcs, p.Expr)
		}
	}
	return inputNames(srcs)
}

// exportInputs are the input names an export reads: from and to first
// where it has a range, then the others, sorted.
func exportInputs(x *spec.Export) []string {
	var srcs []string
	for _, s := range sortedValues(x.Scope) {
		srcs = append(srcs, s)
	}
	for _, p := range x.Columns {
		srcs = append(srcs, p.Expr)
	}
	var out []string
	if x.Range.Field != "" {
		out = []string{"from", "to"}
	}
	for _, n := range inputNames(srcs) {
		if !contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

func sortedValues(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]string, len(keys))
	for i, k := range keys {
		out[i] = m[k]
	}
	return out
}

func inputNames(srcs []string) []string {
	set := map[string]bool{}
	for _, s := range srcs {
		if info := exprInfo(s); info != nil {
			for n := range info.inputs {
				set[n] = true
			}
		}
	}
	out := make([]string, 0, len(set))
	for n := range set {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// collectionsRead are the collections srcs name as lists (orders in
// orders.filter(…)), in the file's order.
func collectionsRead(app *spec.App, srcs []string) []string {
	set := map[string]bool{}
	for _, s := range srcs {
		if info := exprInfo(s); info != nil {
			for n := range info.idents {
				set[n] = true
			}
		}
	}
	var out []string
	for _, c := range app.Collections {
		if set[c.Name] {
			out = append(out, c.Name)
		}
	}
	return out
}

// wantedComputed are, per collection, the computed values whose names srcs
// mention: those a list's rows carry (worked out per row, so only those
// read).
func wantedComputed(app *spec.App, srcs []string) map[string][]string {
	words := map[string]bool{}
	for _, s := range srcs {
		for _, w := range wordRe.FindAllString(s, -1) {
			words[w] = true
		}
	}
	out := map[string][]string{}
	for _, c := range app.Collections {
		for _, x := range c.Computed {
			if words[x.Name] {
				out[c.Name] = append(out[c.Name], x.Name)
			}
		}
	}
	return out
}

var wordRe = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*`)

func isComputed(c *spec.Collection, name string) bool {
	for _, x := range c.Computed {
		if x.Name == name {
			return true
		}
	}
	return false
}

func computedNames(c *spec.Collection) []string {
	out := make([]string, len(c.Computed))
	for i, x := range c.Computed {
		out[i] = x.Name
	}
	return out
}

// columnsOf are the columns of c's rows in a store.
func columnsOf(c *spec.Collection) map[string]bool {
	cols := map[string]bool{"id": true, "created_at": true, "updated_at": true}
	for _, f := range c.Fields {
		cols[f.Name] = true
	}
	for _, fl := range c.Flows {
		cols[fl.Name] = true
		cols[fl.Name+"_since"] = true
	}
	if c.Checkout != nil {
		for _, t := range c.Checkout.Totals {
			cols[t.Name] = true
		}
	}
	return cols
}

// ── what an expression reads, from its parse ────────────────────────────────

// names is what an expression reads: its free identifiers, and the fields
// it selects on input (input.shop).
type names struct {
	idents map[string]bool
	inputs map[string]bool
}

var (
	parseEnvOnce sync.Once
	parseEnv     *cel.Env
	infoMu       sync.Mutex
	infoCache    = map[string]*names{}
)

// exprInfo is what src reads; nil where it does not parse.
func exprInfo(src string) *names {
	if src == "" {
		return &names{idents: map[string]bool{}, inputs: map[string]bool{}}
	}
	infoMu.Lock()
	if n, ok := infoCache[src]; ok {
		infoMu.Unlock()
		return n
	}
	infoMu.Unlock()
	parseEnvOnce.Do(func() { parseEnv, _ = cel.NewEnv() })
	if parseEnv == nil {
		return nil
	}
	a, iss := parseEnv.Parse(src)
	var n *names
	if iss == nil || iss.Err() == nil {
		n = &names{idents: map[string]bool{}, inputs: map[string]bool{}}
		walkNames(a.NativeRep().Expr(), map[string]bool{}, n)
	}
	infoMu.Lock()
	infoCache[src] = n
	infoMu.Unlock()
	return n
}

func walkNames(x celast.Expr, bound map[string]bool, n *names) {
	if x == nil {
		return
	}
	switch x.Kind() {
	case celast.IdentKind:
		if id := x.AsIdent(); !bound[id] {
			n.idents[id] = true
		}
	case celast.SelectKind:
		s := x.AsSelect()
		if op := s.Operand(); op != nil && op.Kind() == celast.IdentKind && op.AsIdent() == "input" && !bound["input"] {
			n.inputs[s.FieldName()] = true
		}
		walkNames(s.Operand(), bound, n)
	case celast.CallKind:
		c := x.AsCall()
		if c.IsMemberFunction() {
			walkNames(c.Target(), bound, n)
		}
		for _, a := range c.Args() {
			walkNames(a, bound, n)
		}
	case celast.ListKind:
		for _, el := range x.AsList().Elements() {
			walkNames(el, bound, n)
		}
	case celast.MapKind:
		for _, en := range x.AsMap().Entries() {
			if en.Kind() == celast.MapEntryKind {
				walkNames(en.AsMapEntry().Key(), bound, n)
				walkNames(en.AsMapEntry().Value(), bound, n)
			}
		}
	case celast.StructKind:
		for _, f := range x.AsStruct().Fields() {
			if f.Kind() == celast.StructFieldKind {
				walkNames(f.AsStructField().Value(), bound, n)
			}
		}
	case celast.ComprehensionKind:
		c := x.AsComprehension()
		walkNames(c.IterRange(), bound, n)
		inner := map[string]bool{}
		for k := range bound {
			inner[k] = true
		}
		inner[c.IterVar()] = true
		if c.HasIterVar2() {
			inner[c.IterVar2()] = true
		}
		inner[c.AccuVar()] = true
		walkNames(c.AccuInit(), bound, n)
		walkNames(c.LoopCondition(), inner, n)
		walkNames(c.LoopStep(), inner, n)
		walkNames(c.Result(), inner, n)
	}
}

// resultLiterals are the string literals src can answer: the literal
// itself, or each branch of a ?: (an initial state written as an
// expression, "=payment_method == 'upi' ? 'upi_pending' : 'cod_due'").
func resultLiterals(src string) []string {
	parseEnvOnce.Do(func() { parseEnv, _ = cel.NewEnv() })
	if parseEnv == nil {
		return nil
	}
	a, iss := parseEnv.Parse(src)
	if iss != nil && iss.Err() != nil {
		return nil
	}
	var out []string
	var walk func(x celast.Expr)
	walk = func(x celast.Expr) {
		switch x.Kind() {
		case celast.LiteralKind:
			if s, ok := x.AsLiteral().(types.String); ok {
				out = append(out, string(s))
			}
		case celast.CallKind:
			if c := x.AsCall(); c.FunctionName() == "_?_:_" && len(c.Args()) == 3 {
				walk(c.Args()[1])
				walk(c.Args()[2])
			}
		}
	}
	walk(a.NativeRep().Expr())
	return out
}

// maxDays is an export's longest range in days (a year where it names none).
func maxDays(x *spec.Export) int {
	if x.Range.MaxDays > 0 {
		return x.Range.MaxDays
	}
	return 366
}

package client

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/og-inframan/rak/engine/spec"
)

var (
	pathRe    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)*$`)
	choiceRe  = regexp.MustCompile(`\?\s*'([^'\\]*)'\s*:\s*'([^'\\]*)'\s*$`)
	numberRe  = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)
	stringRe  = regexp.MustCompile(`^'[^'\\]*'$|^"[^"\\]*"$`)
	inputRe   = regexp.MustCompile(`\binput\.([A-Za-z_][A-Za-z0-9_]*)`)
	compareRe = regexp.MustCompile(`&&|\|\||==|!=|>=|<=|[^-=]>|<|\bin\b|^!`)
	wordRe    = regexp.MustCompile(`^'([^'\\]*)'$`)
	// indexRe is a row of a list, and a path on it: partner_accounts[0].status.
	indexRe = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)\[[0-9]+\]\.([A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)*)$`)
)

// exprType is the type an expression answers, where its shape says it:
// a field (through refs: shop.slug), a choice of two words, a count or a
// sum, a comparison; unknown otherwise.
func (g *gen) exprType(c *spec.Collection, src string, depth int) string {
	src = strings.TrimSpace(src)
	switch {
	case src == "":
		return "unknown"
	case c != nil && pathRe.MatchString(src):
		return g.pathType(c, strings.Split(src, "."), depth)
	case strings.Contains(src, "?") && isTernary(src):
		// a choice among words and typed values: their union (each branch is
		// shorter than the choice, so this ends)
		_, a, b, _ := ternary(src)
		return union(g.leafType(c, a, depth), g.leafType(c, b, depth))
	case choiceRe.MatchString(src):
		m := choiceRe.FindStringSubmatch(src)
		if m[1] == m[2] {
			return lit(m[1])
		}
		return lit(m[1]) + " | " + lit(m[2])
	case strings.HasSuffix(src, ".size()") || strings.HasSuffix(src, ".sum()") || numberRe.MatchString(src):
		return "number"
	case stringRe.MatchString(src) || strings.HasPrefix(src, "string(") || strings.HasSuffix(src, ".join(', ')") ||
		strings.HasPrefix(src, "date(") || strings.HasPrefix(src, "time("):
		return "string"
	case indexRe.MatchString(src):
		m := indexRe.FindStringSubmatch(src)
		if list := g.app.Collection(m[1]); list != nil && depth < 4 {
			return g.pathType(list, strings.Split(m[2], "."), depth+1)
		}
		return "unknown"
	case strings.Contains(src, "?"):
		return "unknown"
	case compareRe.MatchString(src):
		return "boolean"
	}
	return "unknown"
}

// leafType is a choice's branch's type: a word is itself ('new'), a value
// in brackets the value's.
func (g *gen) leafType(c *spec.Collection, src string, depth int) string {
	src = unparen(strings.TrimSpace(src))
	if m := wordRe.FindStringSubmatch(src); m != nil {
		return lit(m[1])
	}
	return g.exprType(c, src, depth)
}

// union is a and b as one type: unknown where either is.
func union(a, b string) string {
	if a == "unknown" || b == "unknown" {
		return "unknown"
	}
	var out []string
	for _, t := range append(strings.Split(a, " | "), strings.Split(b, " | ")...) {
		if !contains(out, t) {
			out = append(out, t)
		}
	}
	return strings.Join(out, " | ")
}

// unparen is src without brackets around all of it.
func unparen(src string) string {
	for len(src) > 1 && src[0] == '(' && closing(src, 0) == len(src)-1 {
		src = strings.TrimSpace(src[1 : len(src)-1])
	}
	return src
}

// closing is the index of the bracket that closes the one at open, -1
// for none, quotes read as quotes.
func closing(src string, open int) int {
	depth := 0
	var q byte
	for i := open; i < len(src); i++ {
		ch := src[i]
		if q != 0 {
			if ch == '\\' {
				i++
			} else if ch == q {
				q = 0
			}
			continue
		}
		switch ch {
		case '\'', '"':
			q = ch
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// isTernary is whether src is a choice, cond ? a : b, at its top level.
func isTernary(src string) bool {
	_, _, _, ok := ternary(src)
	return ok
}

// ternary is src's top-level cond ? a : b, ok false where it is not one.
func ternary(src string) (cond, a, b string, ok bool) {
	depth, q, nest, at := 0, byte(0), 0, -1
	for i := 0; i < len(src); i++ {
		ch := src[i]
		if q != 0 {
			if ch == '\\' {
				i++
			} else if ch == q {
				q = 0
			}
			continue
		}
		switch ch {
		case '\'', '"':
			q = ch
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		case '?':
			if depth != 0 {
				continue
			}
			if at < 0 {
				at = i
			} else {
				nest++
			}
		case ':':
			if depth != 0 || at < 0 {
				continue
			}
			if nest > 0 {
				nest--
				continue
			}
			return src[:at], src[at+1 : i], src[i+1:], true
		}
	}
	return "", "", "", false
}

// pathType is the type of a path of names on c's rows.
func (g *gen) pathType(c *spec.Collection, path []string, depth int) string {
	name := path[0]
	rest := path[1:]
	switch name {
	case "id":
		if len(rest) == 0 {
			return "string"
		}
		return "unknown"
	case "created_at", "updated_at":
		if len(rest) == 0 {
			return "Timestamp"
		}
		return "unknown"
	}
	if f := c.Field(name); f != nil {
		if len(rest) == 0 {
			return g.valueType(f)
		}
		if f.Type == spec.TypeRef {
			if to := g.app.Collection(f.To); to != nil && depth < 4 {
				return g.pathType(to, rest, depth+1)
			}
		}
		return "unknown"
	}
	for _, fl := range c.Flows {
		if fl.Name == name && len(rest) == 0 {
			return g.row(c.Name) + pascal(fl.Name)
		}
		if fl.Name+"_since" == name && len(rest) == 0 {
			return "Timestamp"
		}
	}
	for _, cv := range c.Computed {
		if cv.Name == name && len(rest) == 0 && depth < 4 {
			return g.exprType(c, cv.Expr, depth+1)
		}
	}
	if c.Checkout != nil && len(rest) == 0 {
		for _, t := range c.Checkout.Totals {
			if t.Name == name {
				return "number"
			}
		}
	}
	return "unknown"
}

// projection is a projected record's type.
func (g *gen) projection(c *spec.Collection, fields []*spec.Projection, indent string) string {
	var b strings.Builder
	b.WriteString("{\n")
	for _, p := range fields {
		fmt.Fprintf(&b, "%s  %s: %s;\n", indent, prop(p.Name), g.exprType(c, p.Expr, 0))
	}
	b.WriteString(indent + "}")
	return b.String()
}

// inputs are the names an expression reads as input.<name>, sorted.
func inputs(srcs ...string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range srcs {
		for _, m := range inputRe.FindAllStringSubmatch(s, -1) {
			if !seen[m[1]] {
				seen[m[1]] = true
				out = append(out, m[1])
			}
		}
	}
	sort.Strings(out)
	return out
}

func (g *gen) readTypes() {
	if len(g.app.Views)+len(g.app.Reports)+len(g.app.Exports) == 0 {
		return
	}
	g.line("// ── views, reports, exports ──\n")
	for _, v := range g.app.Views {
		g.p("/** The view %s: its collections' rows, each as the person may read them. */\nexport interface %sView {\n", v.Name, pascal(v.Name))
		for _, in := range v.Include {
			c := g.app.Collection(in.Collection)
			switch {
			case c == nil:
				g.p("  %s: Array<Record<string, unknown>>;\n", prop(in.Collection))
			case len(in.Fields) == 0:
				g.p("  %s: %s[];\n", prop(in.Collection), g.row(c.Name))
			default:
				g.p("  %s: Array<%s>;\n", prop(in.Collection), g.projection(c, in.Fields, "  "))
			}
		}
		g.line("}\n")
	}
	for _, r := range g.app.Reports {
		name := pascal(r.Name) + "Report"
		var srcs []string
		for _, s := range sortedValues(r.Scope) {
			srcs = append(srcs, s)
		}
		for _, v := range r.Values {
			srcs = append(srcs, v.Expr)
		}
		for _, l := range r.Lists {
			srcs = append(srcs, l.Where)
		}
		g.inputOf(name+"Input", fmt.Sprintf("What the report %s is asked with (its query).", r.Name), inputs(srcs...), false)
		g.p("/** The report %s. */\nexport interface %s {\n", r.Name, name)
		for _, v := range r.Values {
			g.p("  /** %s */\n", comment(v.Expr))
			g.p("  %s: %s;\n", prop(v.Name), g.exprType(nil, v.Expr, 0))
		}
		for _, l := range r.Lists {
			c := g.app.Collection(l.From)
			opt := ""
			if l.Only != "" {
				opt = "?" // its role's alone
			}
			switch {
			case c == nil:
				g.p("  %s%s: Array<Record<string, unknown>>;\n", prop(l.Name), opt)
			case len(l.Fields) == 0:
				g.p("  %s%s: %s[];\n", prop(l.Name), opt, g.row(c.Name))
			default:
				g.p("  %s%s: Array<%s>;\n", prop(l.Name), opt, g.projection(c, l.Fields, "  "))
			}
		}
		g.line("}\n")
	}
	for _, x := range g.app.Exports {
		var srcs []string
		srcs = append(srcs, sortedValues(x.Scope)...)
		for _, col := range x.Columns {
			srcs = append(srcs, col.Expr)
		}
		g.inputOf(pascal(x.Name)+"ExportInput", fmt.Sprintf("What the export %s is asked with: from and to are days (YYYY-MM-DD) in the app's zone.", x.Name),
			inputs(srcs...), x.Range.Field != "")
	}
}

func sortedValues(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]string, 0, len(m))
	for _, k := range keys {
		out = append(out, m[k])
	}
	return out
}

// inputOf is a read's input: its names as strings, from and to first where
// it has a range.
func (g *gen) inputOf(name, doc string, names []string, ranged bool) {
	g.p("/** %s */\nexport interface %s {\n", comment(doc), name)
	if ranged {
		g.line("  from: string;")
		g.line("  to: string;")
	}
	for _, n := range names {
		if ranged && (n == "from" || n == "to") {
			continue
		}
		g.p("  %s?: string;\n", prop(n))
	}
	g.line("  [name: string]: string | undefined;")
	g.line("}\n")
}

// --- the api object ----------------------------------------------------------

// clientKeys are the api object's own names: a collection of one of them
// is api.c.<name> alone.
var clientKeys = map[string]bool{"me": true, "schema": true, "views": true, "reports": true, "exports": true, "configure": true, "c": true}

func (g *gen) apiObject() {
	g.line("// ── the routes ──\n")
	for _, c := range g.app.Collections {
		g.collectionObject(c)
	}
	g.line("/** Every route of the app, by what it is about. */")
	g.line("export const api = {")
	g.line("  /** GET /api/me: who is asking, their roles and scope. */")
	g.line("  me: (): Promise<Me> => call<Me>('GET', '/api/me'),")
	g.line("  /** GET /api/_schema: the app as the person asking may use it. */")
	g.line("  schema: (): Promise<SchemaDoc> => call<SchemaDoc>('GET', '/api/_schema'),")
	g.line("  /** Every collection, by its name. */")
	g.line("  c: {")
	for _, c := range g.app.Collections {
		g.p("    %s: %s,\n", prop(c.Name), objName(c.Name))
	}
	g.line("  },")
	for _, c := range g.app.Collections {
		if !clientKeys[c.Name] {
			g.p("  %s: %s,\n", prop(c.Name), objName(c.Name))
		}
	}
	g.line("  views: {")
	for _, v := range g.app.Views {
		t := pascal(v.Name) + "View"
		g.p("    /** GET /api/views/%s */\n", v.Name)
		g.p("    %s: (): Promise<%s> => call<%s>('GET', '/api/views/%s'),\n", prop(v.Name), t, t, v.Name)
	}
	g.line("  },")
	g.line("  reports: {")
	for _, r := range g.app.Reports {
		t := pascal(r.Name) + "Report"
		g.p("    /** GET /api/reports/%s */\n", r.Name)
		g.p("    %s: (input?: %sInput): Promise<%s> => call<%s>('GET', '/api/reports/%s', undefined, input),\n", prop(r.Name), t, t, t, r.Name)
	}
	g.line("  },")
	g.line("  exports: {")
	for _, x := range g.app.Exports {
		t := pascal(x.Name) + "ExportInput"
		opt := "?"
		if x.Range.Field != "" {
			opt = ""
		}
		g.p("    /** GET /api/exports/%s: a %s download. */\n", x.Name, strings.ToUpper(orDefault(x.Format, "csv")))
		g.p("    %s: {\n", prop(x.Name))
		g.p("      /** The download's address, for a link. */\n")
		g.p("      url: (input%s: %s): string => downloadURL('/api/exports/%s', input),\n", opt, t, x.Name)
		g.p("      download: (input%s: %s): Promise<Download> => download('/api/exports/%s', input),\n", opt, t, x.Name)
		g.line("    },")
	}
	g.line("  },")
	g.paymentsRoute()
	g.line("  configure,")
	g.line("};\n")
	g.line("export default api;")
}

// objName is a collection's object's name in the file.
func objName(coll string) string { return camel(coll) + "Routes" }

func (g *gen) collectionObject(c *spec.Collection) {
	row := g.row(c.Name)
	base := "/api/c/" + c.Name
	a := c.Access
	via := a.Via != ""
	g.p("/** The routes of %s. */\nconst %s = {\n", c.Name, objName(c.Name))
	filter := "string"
	if len(c.Filters) > 0 {
		var fs []string
		for _, f := range c.Filters {
			fs = append(fs, lit(f.Name))
		}
		filter = strings.Join(fs, " | ")
	}
	where := g.whereKeys(c)
	if g.grants(a.List) || via {
		g.p("  /** GET %s */\n", base)
		g.p("  list: (query?: ListQuery<%s, %s>): Promise<Page<%s>> =>\n    call<Page<%s>>('GET', '%s', undefined, listParams(query)),\n", filter, where, row, row, base)
	}
	if g.grants(a.Get) || via {
		g.p("  /** GET %s/:id (an id%s) */\n", base, g.byWords(c))
		g.p("  get: (id: string): Promise<%s> => call<%s>('GET', `%s/${enc(id)}`),\n", row, row, base)
	}
	if g.grants(a.Create) {
		g.p("  /** POST %s */\n", base)
		g.p("  create: (input: %sCreate): Promise<%s> => call<%s>('POST', '%s', input),\n", row, row, row, base)
	}
	if g.grants(a.Update) {
		g.p("  /** PATCH %s/:id */\n", base)
		g.p("  update: (id: string, input: %sUpdate): Promise<%s> => call<%s>('PATCH', `%s/${enc(id)}`, input),\n", row, row, row, base)
	}
	if g.grants(a.Delete) {
		g.p("  /** DELETE %s/:id */\n", base)
		g.p("  delete: (id: string): Promise<void> => call<void>('DELETE', `%s/${enc(id)}`),\n", base)
	}
	if co := c.Checkout; co != nil {
		g.p("  /** POST %s/checkout: the cart placed as a row (201). */\n", base)
		g.p("  checkout: (input: %sCheckout): Promise<%sPlaced> => call<%sPlaced>('POST', '%s/checkout', input),\n", row, row, row, base)
	}
	g.payRoutes(c, row, base)
	var flows []string
	for _, fl := range c.Flows {
		var steps []string
		for _, t := range fl.Transitions {
			if !g.personal(t) {
				continue
			}
			path := fmt.Sprintf("`%s/${enc(id)}/flows/%s/%s`", base, fl.Name, t.Name)
			doc := fmt.Sprintf("      /** %s → %s%s */\n", fromWords(t), t.To, byWords(t))
			if in := inputsOf(t); len(in) > 0 {
				opt := "?"
				if inputRequired(in) {
					opt = ""
				}
				typ := row + pascal(fl.Name) + pascal(t.Name) + "Input"
				steps = append(steps, doc+fmt.Sprintf("      %s: (id: string, input%s: %s): Promise<%s> => call<%s>('POST', %s, input ?? {}),\n",
					prop(t.Name), opt, typ, row, row, path))
			} else {
				steps = append(steps, doc+fmt.Sprintf("      %s: (id: string): Promise<%s> => call<%s>('POST', %s, {}),\n",
					prop(t.Name), row, row, path))
			}
		}
		if len(steps) > 0 {
			flows = append(flows, fmt.Sprintf("    %s: {\n%s    },\n", prop(fl.Name), strings.Join(steps, "")))
		}
	}
	if len(flows) > 0 {
		g.line("  /** The flows' steps a person may take (the server decides each). */")
		g.line("  flows: {")
		for _, f := range flows {
			g.b.WriteString(f)
		}
		g.line("  },")
	}
	if len(c.Actions) > 0 {
		g.line("  actions: {")
		for _, ac := range c.Actions {
			path := fmt.Sprintf("`%s/${enc(id)}/actions/%s`", base, ac.Name)
			g.p("    /** POST %s/:id/actions/%s (%s) */\n", base, ac.Name, strings.Join(ac.By, ", "))
			if len(ac.Input) > 0 {
				opt := "?"
				if inputRequired([][]*spec.Field{ac.Input}) {
					opt = ""
				}
				g.p("    %s: (id: string, input%s: %s%sInput): Promise<%s> => call<%s>('POST', %s, input ?? {}),\n",
					prop(ac.Name), opt, row, pascal(ac.Name), row, row, path)
			} else {
				g.p("    %s: (id: string): Promise<%s> => call<%s>('POST', %s, {}),\n", prop(ac.Name), row, row, path)
			}
		}
		g.line("  },")
	}
	g.line("};\n")
}

// whereKeys is the union of what a list may be asked to match.
func (g *gen) whereKeys(c *spec.Collection) string {
	keys := []string{lit("id")}
	for _, f := range c.Fields {
		keys = append(keys, lit(f.Name))
	}
	for _, fl := range c.Flows {
		if c.Field(fl.Name) == nil {
			keys = append(keys, lit(fl.Name))
		}
	}
	return strings.Join(keys, " | ")
}

// byWords is how else a row may be named in its path.
func (g *gen) byWords(c *spec.Collection) string {
	var by []string
	if len(c.Key) == 1 {
		by = append(by, "its "+c.Key[0])
	}
	seen := map[string]bool{}
	for _, gr := range []spec.Grants{c.Access.Get} {
		roles := make([]string, 0, len(gr))
		for r := range gr {
			roles = append(roles, r)
		}
		sort.Strings(roles)
		for _, r := range roles {
			if b := gr[r]; b != nil && b.By != "" && !seen[b.By] {
				seen[b.By] = true
				by = append(by, "its "+b.By)
			}
		}
	}
	if len(by) == 0 {
		return ""
	}
	return ", or " + strings.Join(by, " or ")
}

func fromWords(t *spec.Transition) string {
	from := t.From
	if len(from) == 0 {
		for _, tm := range t.Terms {
			for _, f := range tm.From {
				if !contains(from, f) {
					from = append(from, f)
				}
			}
		}
	}
	if len(from) == 0 {
		return "any"
	}
	return strings.Join(from, ", ")
}

func byWords(t *spec.Transition) string {
	var roles []string
	roles = append(roles, t.By...)
	for _, tm := range t.Terms {
		for _, r := range tm.Roles {
			if r != "system" && !contains(roles, r) {
				roles = append(roles, r)
			}
		}
	}
	if len(roles) == 0 {
		return ""
	}
	return " (" + strings.Join(roles, ", ") + ")"
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

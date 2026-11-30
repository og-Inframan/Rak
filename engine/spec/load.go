package spec

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// ErrNotBuilt is what a part of the skeleton answers until its agent builds it.
var ErrNotBuilt = errors.New("spec: not built yet")

// Problem is one thing wrong with an app.yaml: where (a path such as
// "collections.orders.flows.status.transitions.cancel.by.customer.when")
// and what, in a sentence the planner can act on.
//
// A path names each step by its name in the file ("fields.slug"), a list's
// item by its index ("rules[0]"), and a transition's terms by the roles as
// the file wrote them ("by.owner, shopkeeper").
type Problem struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

func (p Problem) String() string {
	if p.Path == "" {
		return p.Message
	}
	return p.Path + ": " + p.Message
}

// ParseError is every problem of shape Parse found: a key the format does
// not have, a value of the wrong kind. Each message names its line.
type ParseError struct {
	Problems []Problem
}

func (e *ParseError) Error() string {
	lines := make([]string, len(e.Problems))
	for i, p := range e.Problems {
		lines[i] = p.String()
	}
	return "app.yaml: " + strings.Join(lines, "\n")
}

// Load reads an app.yaml from a file.
func Load(path string) (*App, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(data)
}

// Parse reads an app.yaml's bytes into the normalized model, refusing a key
// the format does not have (naming it) and a value of the wrong shape. The
// error, where there is one, is a *ParseError holding every such problem.
//
// What Parse normalizes:
//   - a role list (`by`, an access value, a report's `only`) may be one
//     word, a list, or "owner, shopkeeper";
//   - an access value is "nobody", a role, a list of roles, or a map of
//     role (or "a, b") to its terms, `all` or nothing being all of it;
//   - a transition's `by` is a list of roles (Transition.By) or a map of
//     roles to their terms (Transition.Terms, in file order), each terms
//     taking the transition's own from, when, refused, input, set and
//     after where it gives none of its own;
//   - `required` and `unique` are true or the sentence to show;
//   - a field may be written as its type alone (`position: int`);
//   - an input field may take a collection field's definition with
//     `field: <name>`, its own keys overriding (Field.Like);
//   - `set`, `computed`, `totals`, `filters`, report `values` and export
//     `columns` keep file order; `default`, `initial` and `set` values are
//     literals unless a string starts with "=" (Value.Expr is the rest);
//   - a seed is a list of rows, `{columns: [...], rows: [[...]]}`, or one
//     row; numbers that are whole are int64, others float64.
//
// Duplicate names Parse keeps where the model holds a list (two
// collections called shops), so Validate can name them; where the model
// holds a map (two grants for one role) Parse refuses them.
func Parse(data []byte) (*App, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, &ParseError{Problems: []Problem{{Message: "The file is not YAML: " + err.Error() + "."}}}
	}
	p := &parser{}
	app := p.app(&doc)
	if len(p.probs) > 0 {
		return app, &ParseError{Problems: p.probs}
	}
	return app, nil
}

// ── the parser ───────────────────────────────────────────────────────────────

type parser struct {
	probs []Problem
}

func (p *parser) fail(path string, n *yaml.Node, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if n != nil && n.Line > 0 {
		msg = fmt.Sprintf("Line %d: %s", n.Line, msg)
	}
	p.probs = append(p.probs, Problem{Path: path, Message: msg})
}

func join(path, step string) string {
	if path == "" {
		return step
	}
	return path + "." + step
}

func index(path string, i int) string { return fmt.Sprintf("%s[%d]", path, i) }

// resolve follows an alias to the node it names.
func resolve(n *yaml.Node) *yaml.Node {
	for n != nil && n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	if n != nil && n.Kind == yaml.DocumentNode && len(n.Content) == 1 {
		return resolve(n.Content[0])
	}
	return n
}

func isNull(n *yaml.Node) bool {
	n = resolve(n)
	return n == nil || (n.Kind == yaml.ScalarNode && n.Tag == "!!null")
}

func kindWord(n *yaml.Node) string {
	switch resolve(n).Kind {
	case yaml.MappingNode:
		return "a map"
	case yaml.SequenceNode:
		return "a list"
	default:
		return "a single value"
	}
}

type pair struct {
	key  string
	k, v *yaml.Node
}

// pairs are a mapping's keys and values in file order, merge keys (<<)
// spread where they stand. A null is an empty mapping; anything else that
// is not a mapping is a problem, and no pairs.
func (p *parser) pairs(path string, n *yaml.Node, what string) []pair {
	n = resolve(n)
	if isNull(n) {
		return nil
	}
	if n.Kind != yaml.MappingNode {
		p.fail(path, n, "%s is a map of names to their definitions, not %s.", what, kindWord(n))
		return nil
	}
	explicit := map[string]bool{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if k := resolve(n.Content[i]); k.Value != "<<" {
			explicit[k.Value] = true
		}
	}
	var out []pair
	seen := map[string]bool{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := resolve(n.Content[i]), n.Content[i+1]
		if k.Kind != yaml.ScalarNode {
			p.fail(path, k, "A key must be a name, not %s.", kindWord(k))
			continue
		}
		if k.Value == "<<" && k.Tag == "!!merge" {
			var merged []*yaml.Node
			if rv := resolve(v); rv.Kind == yaml.SequenceNode {
				merged = rv.Content
			} else {
				merged = []*yaml.Node{v}
			}
			for _, m := range merged {
				for _, mp := range p.pairs(path, m, what) {
					if explicit[mp.key] || seen[mp.key] {
						continue
					}
					seen[mp.key] = true
					out = append(out, mp)
				}
			}
			continue
		}
		out = append(out, pair{key: k.Value, k: k, v: v})
	}
	return out
}

// object is a mapping of the format's own keys: an unknown key is a
// problem naming it (and the key it may have meant), a key given twice too.
func (p *parser) object(path string, n *yaml.Node, what string, allowed ...string) map[string]*yaml.Node {
	n = resolve(n)
	out := map[string]*yaml.Node{}
	if isNull(n) {
		return out
	}
	if n.Kind != yaml.MappingNode {
		p.fail(path, n, "%s is a map of %s, not %s.", capital(what), listWords(allowed), kindWord(n))
		return out
	}
	ok := map[string]bool{}
	for _, a := range allowed {
		ok[a] = true
	}
	for _, kv := range p.pairs(path, n, capital(what)) {
		if !ok[kv.key] {
			msg := fmt.Sprintf("%s is not a key %s takes.", quote(kv.key), what)
			if s := suggest(kv.key, allowed); s != "" {
				msg += fmt.Sprintf(" Did you mean %s?", s)
			}
			msg += fmt.Sprintf(" It takes %s.", listWords(allowed))
			p.fail(join(path, kv.key), kv.k, "%s", msg)
			continue
		}
		if _, dup := out[kv.key]; dup {
			p.fail(join(path, kv.key), kv.k, "%s is given twice; give it once.", quote(kv.key))
			continue
		}
		out[kv.key] = kv.v
	}
	return out
}

// str is a scalar as text; null is "".
func (p *parser) str(path string, n *yaml.Node) string {
	n = resolve(n)
	if isNull(n) {
		return ""
	}
	if n.Kind != yaml.ScalarNode {
		p.fail(path, n, "This is one value (a word, a sentence or an expression), not %s.", kindWord(n))
		return ""
	}
	return n.Value
}

// words is one word or a list of words, as written.
func (p *parser) words(path string, n *yaml.Node) []string {
	n = resolve(n)
	if isNull(n) {
		return nil
	}
	switch n.Kind {
	case yaml.ScalarNode:
		return []string{n.Value}
	case yaml.SequenceNode:
		out := make([]string, 0, len(n.Content))
		for i, c := range n.Content {
			c = resolve(c)
			if c.Kind != yaml.ScalarNode {
				p.fail(index(path, i), c, "This list holds words, not %s.", kindWord(c))
				continue
			}
			out = append(out, c.Value)
		}
		return out
	}
	p.fail(path, n, "This is a word or a list of words, not %s.", kindWord(n))
	return nil
}

// splitRoles is "owner, shopkeeper" as its roles.
func splitRoles(s string) []string {
	var out []string
	for _, r := range strings.Split(s, ",") {
		if r = strings.TrimSpace(r); r != "" {
			out = append(out, r)
		}
	}
	return out
}

// roles is a role, "a, b", or a list of them.
func (p *parser) roles(path string, n *yaml.Node) []string {
	var out []string
	for _, w := range p.words(path, n) {
		out = append(out, splitRoles(w)...)
	}
	return out
}

func (p *parser) boolean(path string, n *yaml.Node) bool {
	n = resolve(n)
	if isNull(n) {
		return false
	}
	if n.Kind != yaml.ScalarNode || n.Tag != "!!bool" {
		p.fail(path, n, "This is true or false, not %s.", describe(n))
		return false
	}
	var b bool
	_ = n.Decode(&b)
	return b
}

func (p *parser) integer(path string, n *yaml.Node) int64 {
	n = resolve(n)
	if isNull(n) {
		return 0
	}
	if n.Kind != yaml.ScalarNode || n.Tag != "!!int" {
		p.fail(path, n, "This is a whole number, not %s.", describe(n))
		return 0
	}
	var i int64
	if err := n.Decode(&i); err != nil {
		p.fail(path, n, "%s is not a whole number this can hold.", quote(n.Value))
	}
	return i
}

func (p *parser) number(path string, n *yaml.Node) *float64 {
	n = resolve(n)
	if isNull(n) {
		return nil
	}
	if n.Kind != yaml.ScalarNode || (n.Tag != "!!int" && n.Tag != "!!float") {
		p.fail(path, n, "This is a number, not %s.", describe(n))
		return nil
	}
	var f float64
	if err := n.Decode(&f); err != nil {
		p.fail(path, n, "%s is not a number.", quote(n.Value))
		return nil
	}
	return &f
}

// value is a literal, or an expression where a string starts with "=".
func (p *parser) value(path string, n *yaml.Node) Value {
	n = resolve(n)
	if isNull(n) {
		return Value{}
	}
	if n.Kind != yaml.ScalarNode {
		p.fail(path, n, "A value is one word, number or true/false, or an expression starting with =, not %s.", kindWord(n))
		return Value{}
	}
	if n.Tag == "!!str" && strings.HasPrefix(n.Value, "=") {
		e := strings.TrimSpace(n.Value[1:])
		if e == "" {
			p.fail(path, n, "An = with no expression after it: write the expression after the =, or the value without it.")
		}
		return Value{Expr: e}
	}
	return Value{Literal: p.anyValue(path, n, nil)}
}

// anyValue is a node as plain Go values: string, int64, float64, bool,
// time.Time, nil, []any and map[string]any. keys, where given, records
// each mapping's keys in file order by its path.
func (p *parser) anyValue(path string, n *yaml.Node, keys map[string][]string) any {
	n = resolve(n)
	if isNull(n) {
		return nil
	}
	switch n.Kind {
	case yaml.ScalarNode:
		switch n.Tag {
		case "!!int":
			var i int64
			if err := n.Decode(&i); err == nil {
				return i
			}
			var f float64
			_ = n.Decode(&f)
			return f
		case "!!float":
			var f float64
			_ = n.Decode(&f)
			if f == float64(int64(f)) && !strings.ContainsAny(n.Value, ".eE") {
				return int64(f)
			}
			return f
		case "!!bool":
			var b bool
			_ = n.Decode(&b)
			return b
		case "!!str", "!!binary":
			return n.Value
		default:
			var v any
			if err := n.Decode(&v); err != nil {
				return n.Value
			}
			return v
		}
	case yaml.SequenceNode:
		out := make([]any, 0, len(n.Content))
		for i, c := range n.Content {
			out = append(out, p.anyValue(index(path, i), c, keys))
		}
		return out
	case yaml.MappingNode:
		out := map[string]any{}
		var order []string
		for _, kv := range p.pairs(path, n, "This") {
			if _, dup := out[kv.key]; dup {
				p.fail(join(path, kv.key), kv.k, "%s is given twice; give it once.", quote(kv.key))
				continue
			}
			order = append(order, kv.key)
			out[kv.key] = p.anyValue(join(path, kv.key), kv.v, keys)
		}
		if keys != nil {
			keys[path] = order
		}
		return out
	}
	return nil
}

// ── the app ──────────────────────────────────────────────────────────────────

func (p *parser) app(doc *yaml.Node) *App {
	a := &App{}
	root := resolve(doc)
	if root == nil || root.Kind == 0 || isNull(root) || (root.Kind == yaml.DocumentNode && len(root.Content) == 0) {
		p.fail("", nil, "The file is empty: it starts with app: and the app's name.")
		return a
	}
	if root.Kind != yaml.MappingNode {
		p.fail("", root, "An app.yaml is a map (app:, roles:, collections: …), not %s.", kindWord(root))
		return a
	}
	o := p.object("", root, "an app.yaml",
		"app", "timezone", "currency", "auth", "roles", "lookups", "collections",
		"views", "reports", "exports", "uploads", "hooks", "payments")
	a.Name = p.str("app", o["app"])
	a.Timezone = p.str("timezone", o["timezone"])
	a.Currency = p.str("currency", o["currency"])
	if n := o["auth"]; n != nil {
		ao := p.object("auth", n, "auth", "sign_in", "admin_pin")
		a.Auth.SignIn = p.words("auth.sign_in", ao["sign_in"])
		a.Auth.AdminPIN = p.str("auth.admin_pin", ao["admin_pin"])
	}
	for _, kv := range p.pairs("roles", o["roles"], "roles") {
		a.Roles = append(a.Roles, p.role(join("roles", kv.key), kv.key, kv.v))
	}
	if n := o["lookups"]; n != nil {
		a.Lookups = map[string]any{}
		keys := map[string][]string{}
		for _, kv := range p.pairs("lookups", n, "lookups") {
			if _, dup := a.Lookups[kv.key]; dup {
				p.fail(join("lookups", kv.key), kv.k, "The lookup %s is given twice; give it once.", kv.key)
				continue
			}
			a.Lookups[kv.key] = p.anyValue(kv.key, kv.v, keys)
		}
		if len(keys) > 0 {
			a.LookupKeys = keys
		}
	}
	for _, kv := range p.pairs("collections", o["collections"], "collections") {
		a.Collections = append(a.Collections, p.collection(join("collections", kv.key), kv.key, kv.v))
	}
	for _, kv := range p.pairs("views", o["views"], "views") {
		a.Views = append(a.Views, p.view(join("views", kv.key), kv.key, kv.v))
	}
	for _, kv := range p.pairs("reports", o["reports"], "reports") {
		a.Reports = append(a.Reports, p.report(join("reports", kv.key), kv.key, kv.v))
	}
	for _, kv := range p.pairs("exports", o["exports"], "exports") {
		a.Exports = append(a.Exports, p.export(join("exports", kv.key), kv.key, kv.v))
	}
	if n := o["uploads"]; n != nil {
		uo := p.object("uploads", n, "uploads", "by")
		a.Uploads.By = p.roles("uploads.by", uo["by"])
	}
	if n := o["payments"]; n != nil && !isNull(n) {
		po := p.object("payments", n, "payments", "provider")
		a.Payments = &Payments{Provider: p.str("payments.provider", po["provider"])}
	}
	if n := o["hooks"]; n != nil {
		a.Hooks = map[string]*Hook{}
		for _, kv := range p.pairs("hooks", n, "hooks") {
			path := join("hooks", kv.key)
			if _, dup := a.Hooks[kv.key]; dup {
				p.fail(path, kv.k, "The hook %s is given twice; give it once.", kv.key)
				continue
			}
			h := &Hook{Name: kv.key}
			if v := resolve(kv.v); v.Kind == yaml.ScalarNode {
				h.File = p.str(path, v)
			} else {
				ho := p.object(path, v, "a hook", "file")
				h.File = p.str(join(path, "file"), ho["file"])
			}
			a.Hooks[kv.key] = h
		}
	}
	return a
}

func (p *parser) role(path, name string, n *yaml.Node) *Role {
	r := &Role{Name: name}
	o := p.object(path, n, "a role", "from", "match", "where", "scope", "profile")
	r.From = p.str(join(path, "from"), o["from"])
	r.Match = p.words(join(path, "match"), o["match"])
	r.Where = p.str(join(path, "where"), o["where"])
	if sn := o["scope"]; sn != nil {
		r.Scope = p.stringMap(join(path, "scope"), sn, "A role's scope")
	}
	r.Profile = p.str(join(path, "profile"), o["profile"])
	return r
}

// stringMap is a map of names to one value each.
func (p *parser) stringMap(path string, n *yaml.Node, what string) map[string]string {
	out := map[string]string{}
	for _, kv := range p.pairs(path, n, what) {
		if _, dup := out[kv.key]; dup {
			p.fail(join(path, kv.key), kv.k, "%s is given twice; give it once.", quote(kv.key))
			continue
		}
		out[kv.key] = p.str(join(path, kv.key), kv.v)
	}
	return out
}

// roleMap is a map of roles (or "a, b") to one expression each.
func (p *parser) roleMap(path string, n *yaml.Node, what string) map[string]string {
	out := map[string]string{}
	for _, kv := range p.pairs(path, n, what) {
		v := p.str(join(path, kv.key), kv.v)
		for _, r := range splitRoles(kv.key) {
			if _, dup := out[r]; dup {
				p.fail(join(path, kv.key), kv.k, "The role %s is given twice; give it once.", r)
				continue
			}
			out[r] = v
		}
	}
	return out
}

// namedExprs is a map of names to expressions, in file order.
func (p *parser) namedExprs(path string, n *yaml.Node, what string) []*NamedExpr {
	var out []*NamedExpr
	for _, kv := range p.pairs(path, n, what) {
		out = append(out, &NamedExpr{Name: kv.key, Expr: p.str(join(path, kv.key), kv.v)})
	}
	return out
}

// assigns is a `set`: a map of fields to values, in file order.
func (p *parser) assigns(path string, n *yaml.Node) []*Assign {
	var out []*Assign
	for _, kv := range p.pairs(path, n, "A set") {
		out = append(out, &Assign{Field: kv.key, Value: p.value(join(path, kv.key), kv.v)})
	}
	return out
}

// rules is a list of {check, message}.
func (p *parser) rules(path string, n *yaml.Node) []*Rule {
	n = resolve(n)
	if isNull(n) {
		return nil
	}
	if n.Kind != yaml.SequenceNode {
		p.fail(path, n, "This is a list of checks, each {check: <expression>, message: <sentence>}, not %s.", kindWord(n))
		return nil
	}
	var out []*Rule
	for i, c := range n.Content {
		ip := index(path, i)
		o := p.object(ip, c, "a check", "check", "message")
		out = append(out, &Rule{Check: p.str(join(ip, "check"), o["check"]), Message: p.str(join(ip, "message"), o["message"])})
	}
	return out
}

var asProjection = regexp.MustCompile(`^(.*\S)\s+as\s+([A-Za-z_][A-Za-z0-9_]*)$`)
var dottedPath = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)*$`)

// projections is a list of "path" and "expression as name", or a map of
// names to expressions.
func (p *parser) projections(path string, n *yaml.Node) []*Projection {
	n = resolve(n)
	if isNull(n) {
		return nil
	}
	var out []*Projection
	switch n.Kind {
	case yaml.SequenceNode:
		for i, c := range n.Content {
			s := p.str(index(path, i), c)
			out = append(out, projectionOf(s))
		}
	case yaml.MappingNode:
		for _, kv := range p.pairs(path, n, "Fields") {
			out = append(out, &Projection{Name: kv.key, Expr: p.str(join(path, kv.key), kv.v)})
		}
	default:
		out = append(out, projectionOf(p.str(path, n)))
	}
	return out
}

func projectionOf(s string) *Projection {
	s = strings.TrimSpace(s)
	if m := asProjection.FindStringSubmatch(s); m != nil {
		return &Projection{Name: m[2], Expr: strings.TrimSpace(m[1])}
	}
	if dottedPath.MatchString(s) {
		return &Projection{Name: s[strings.LastIndex(s, ".")+1:], Expr: s}
	}
	return &Projection{Expr: s}
}

// ── collections ──────────────────────────────────────────────────────────────

func (p *parser) collection(path, name string, n *yaml.Node) *Collection {
	c := &Collection{Name: name}
	o := p.object(path, n, "a collection",
		"key", "singleton", "profile_of", "owner", "fields", "computed", "rules", "limits",
		"access", "actions", "flows", "checkout", "pay", "filters", "order", "timestamps", "seed", "empty_message")
	c.Key = p.words(join(path, "key"), o["key"])
	c.Singleton = p.boolean(join(path, "singleton"), o["singleton"])
	c.ProfileOf = p.str(join(path, "profile_of"), o["profile_of"])
	if on := o["owner"]; on != nil {
		oo := p.object(join(path, "owner"), on, "an owner", "field", "is")
		c.Owner = &Owner{Field: p.str(join(path, "owner.field"), oo["field"]), Is: p.str(join(path, "owner.is"), oo["is"])}
	}
	// Fields first: an input may take one's definition.
	for _, kv := range p.pairs(join(path, "fields"), o["fields"], "Fields") {
		c.Fields = append(c.Fields, p.field(join(path, "fields."+kv.key), kv.key, kv.v, nil))
	}
	c.Computed = p.namedExprs(join(path, "computed"), o["computed"], "Computed")
	c.Rules = p.rules(join(path, "rules"), o["rules"])
	if ln := o["limits"]; ln != nil {
		lp := join(path, "limits")
		lo := p.object(lp, ln, "limits", "per_owner")
		c.Limits = &Limits{}
		if pn := lo["per_owner"]; pn != nil {
			pp := join(lp, "per_owner")
			po := p.object(pp, pn, "per_owner", "max", "message")
			c.Limits.PerOwner = &PerOwner{Max: int(p.integer(join(pp, "max"), po["max"])), Message: p.str(join(pp, "message"), po["message"])}
		}
	}
	if an := o["access"]; an != nil {
		c.Access = p.access(join(path, "access"), an)
	}
	for _, kv := range p.pairs(join(path, "actions"), o["actions"], "Actions") {
		c.Actions = append(c.Actions, p.action(join(path, "actions."+kv.key), kv.key, kv.v, c))
	}
	for _, kv := range p.pairs(join(path, "flows"), o["flows"], "Flows") {
		c.Flows = append(c.Flows, p.flow(join(path, "flows."+kv.key), kv.key, kv.v, c))
	}
	if cn := o["checkout"]; cn != nil {
		c.Checkout = p.checkout(join(path, "checkout"), cn)
	}
	if pn := o["pay"]; pn != nil {
		c.Pay = p.pay(join(path, "pay"), pn)
	}
	c.Filters = p.namedExprs(join(path, "filters"), o["filters"], "Filters")
	c.Order = p.words(join(path, "order"), o["order"])
	c.Timestamps = p.boolean(join(path, "timestamps"), o["timestamps"])
	if v, ok := o["empty_message"]; ok {
		c.Empty, c.EmptyMessage = p.flagOrSentence(join(path, "empty_message"), v)
	}
	if sn := o["seed"]; sn != nil {
		c.Seed = p.seed(join(path, "seed"), sn, c)
	}
	return c
}

var fieldKeys = []string{
	"type", "required", "message", "min", "max", "min_exclusive", "pattern", "normalize", "lower",
	"values", "default", "from", "unique", "optional", "readonly", "keep_when", "snapshot",
	"country", "cut", "to", "by", "on_delete", "owned", "one_per_owner", "prefix", "start", "length",
	"max_tries", "taken_message",
}

// field is a collection's field, or (where coll is given) an input field,
// which may take one of coll's fields with `field:`.
func (p *parser) field(path, name string, n *yaml.Node, coll *Collection) *Field {
	f := &Field{Name: name}
	rn := resolve(n)
	if rn != nil && rn.Kind == yaml.ScalarNode && !isNull(rn) {
		f.Type = rn.Value // `position: int`
		return f
	}
	keys := fieldKeys
	what := "a field"
	if coll != nil {
		keys = append([]string{"field"}, fieldKeys...)
		what = "an input field"
	}
	o := p.object(path, n, what, keys...)
	if ln := o["field"]; ln != nil {
		like := p.str(join(path, "field"), ln)
		if base := coll.Field(like); base != nil {
			f = cloneField(base)
			f.Name = name
		}
		f.Like = like
	}
	if v, ok := o["type"]; ok {
		f.Type = p.str(join(path, "type"), v)
	}
	if v, ok := o["required"]; ok {
		f.Required, f.RequiredMessage = p.flagOrSentence(join(path, "required"), v)
	}
	if v, ok := o["message"]; ok {
		f.Message = p.str(join(path, "message"), v)
	}
	if v, ok := o["min"]; ok {
		f.Min = p.number(join(path, "min"), v)
	}
	if v, ok := o["max"]; ok {
		f.Max = p.number(join(path, "max"), v)
	}
	if v, ok := o["min_exclusive"]; ok {
		f.MinExclusive = p.number(join(path, "min_exclusive"), v)
	}
	if v, ok := o["pattern"]; ok {
		f.Pattern = p.str(join(path, "pattern"), v)
	}
	if v, ok := o["normalize"]; ok {
		f.Normalize = p.words(join(path, "normalize"), v)
	}
	if v, ok := o["lower"]; ok {
		f.Lower = p.boolean(join(path, "lower"), v)
	}
	if v, ok := o["values"]; ok {
		f.Values = p.words(join(path, "values"), v)
	}
	if v, ok := o["default"]; ok {
		if isNull(v) {
			f.Default = nil
		} else {
			val := p.value(join(path, "default"), v)
			f.Default = &val
		}
	}
	if v, ok := o["from"]; ok {
		f.From = p.str(join(path, "from"), v)
	}
	if v, ok := o["unique"]; ok {
		f.Unique, f.UniqueMessage = p.flagOrSentence(join(path, "unique"), v)
	}
	if v, ok := o["optional"]; ok {
		f.Optional = p.boolean(join(path, "optional"), v)
	}
	if v, ok := o["readonly"]; ok {
		f.Readonly = p.boolean(join(path, "readonly"), v)
	}
	if v, ok := o["keep_when"]; ok {
		f.KeepWhen = p.str(join(path, "keep_when"), v)
	}
	if v, ok := o["snapshot"]; ok {
		f.Snapshot = p.str(join(path, "snapshot"), v)
	}
	if v, ok := o["country"]; ok {
		f.Country = p.str(join(path, "country"), v)
	}
	if v, ok := o["cut"]; ok {
		f.Cut = int(p.integer(join(path, "cut"), v))
	}
	if v, ok := o["to"]; ok {
		f.To = p.str(join(path, "to"), v)
	}
	if v, ok := o["by"]; ok {
		f.By = p.str(join(path, "by"), v)
	}
	if v, ok := o["on_delete"]; ok {
		f.OnDelete = p.str(join(path, "on_delete"), v)
	}
	if v, ok := o["owned"]; ok {
		f.Owned = p.boolean(join(path, "owned"), v)
	}
	if v, ok := o["one_per_owner"]; ok {
		f.OnePerOwner = p.boolean(join(path, "one_per_owner"), v)
	}
	if v, ok := o["prefix"]; ok {
		f.Prefix = p.str(join(path, "prefix"), v)
	}
	if v, ok := o["start"]; ok {
		f.Start = p.integer(join(path, "start"), v)
	}
	if v, ok := o["length"]; ok {
		f.Length = int(p.integer(join(path, "length"), v))
	}
	if v, ok := o["max_tries"]; ok {
		f.MaxTries = int(p.integer(join(path, "max_tries"), v))
	}
	if v, ok := o["taken_message"]; ok {
		f.TakenMessage = p.str(join(path, "taken_message"), v)
	}
	return f
}

func cloneField(f *Field) *Field {
	c := *f
	c.Normalize = append([]string(nil), f.Normalize...)
	c.Values = append([]string(nil), f.Values...)
	clone := func(x *float64) *float64 {
		if x == nil {
			return nil
		}
		v := *x
		return &v
	}
	c.Min, c.Max, c.MinExclusive = clone(f.Min), clone(f.Max), clone(f.MinExclusive)
	if f.Default != nil {
		d := *f.Default
		c.Default = &d
	}
	return &c
}

// flagOrSentence is `required` and `unique`: true, false, or the sentence
// to show (which is true).
func (p *parser) flagOrSentence(path string, n *yaml.Node) (bool, string) {
	n = resolve(n)
	if isNull(n) {
		return false, ""
	}
	if n.Kind == yaml.ScalarNode && n.Tag == "!!bool" {
		return p.boolean(path, n), ""
	}
	if n.Kind == yaml.ScalarNode && n.Tag == "!!str" {
		if strings.TrimSpace(n.Value) == "" {
			p.fail(path, n, "This is true, false, or the sentence to show; it is empty.")
			return false, ""
		}
		return true, n.Value
	}
	p.fail(path, n, "This is true, false, or the sentence to show, not %s.", describe(n))
	return false, ""
}

// inputs is an action's or a transition's input: a map of fields.
func (p *parser) inputs(path string, n *yaml.Node, c *Collection) []*Field {
	var out []*Field
	for _, kv := range p.pairs(path, n, "An input") {
		out = append(out, p.field(join(path, kv.key), kv.key, kv.v, c))
	}
	return out
}

func (p *parser) access(path string, n *yaml.Node) Access {
	var a Access
	o := p.object(path, n, "access", "list", "get", "create", "update", "delete", "via", "expand")
	ops := []struct {
		name string
		to   *Grants
	}{{"list", &a.List}, {"get", &a.Get}, {"create", &a.Create}, {"update", &a.Update}, {"delete", &a.Delete}}
	for _, op := range ops {
		if v, ok := o[op.name]; ok {
			*op.to = p.grants(join(path, op.name), v)
		}
	}
	a.Via = p.str(join(path, "via"), o["via"])
	a.Expand = p.words(join(path, "expand"), o["expand"])
	return a
}

// grants is an access value: "nobody", a role, a list of roles, or a map of
// roles to their terms.
func (p *parser) grants(path string, n *yaml.Node) Grants {
	n = resolve(n)
	g := Grants{}
	if isNull(n) {
		return g
	}
	add := func(kpath string, kn *yaml.Node, role string, gr *Grant) {
		if _, dup := g[role]; dup {
			p.fail(kpath, kn, "The role %s is given twice; give it once.", role)
			return
		}
		g[role] = gr
	}
	switch n.Kind {
	case yaml.ScalarNode:
		if strings.TrimSpace(n.Value) == "nobody" {
			return g
		}
		for _, r := range splitRoles(n.Value) {
			add(path, n, r, &Grant{})
		}
	case yaml.SequenceNode:
		for i, r := range p.roles(path, n) {
			add(index(path, i), n, r, &Grant{})
		}
	case yaml.MappingNode:
		for _, kv := range p.pairs(path, n, "An access value") {
			kp := join(path, kv.key)
			gr := p.grant(kp, kv.v)
			for _, r := range splitRoles(kv.key) {
				c := *gr
				add(kp, kv.k, r, &c)
			}
		}
	}
	return g
}

func (p *parser) grant(path string, n *yaml.Node) *Grant {
	n = resolve(n)
	g := &Grant{}
	if isNull(n) {
		return g
	}
	if n.Kind == yaml.ScalarNode {
		if n.Value != "all" {
			p.fail(path, n, "A role's terms are all, or a map of where, fields, order, limit and by, not %s. For a row filter write where: %s.", quote(n.Value), n.Value)
		}
		return g
	}
	o := p.object(path, n, "a role's terms", "where", "fields", "order", "limit", "by")
	g.Where = p.str(join(path, "where"), o["where"])
	g.Fields = p.words(join(path, "fields"), o["fields"])
	g.Order = p.words(join(path, "order"), o["order"])
	g.Limit = int(p.integer(join(path, "limit"), o["limit"]))
	g.By = p.str(join(path, "by"), o["by"])
	return g
}

func (p *parser) action(path, name string, n *yaml.Node, c *Collection) *Action {
	a := &Action{Name: name}
	o := p.object(path, n, "an action", "by", "when", "refused", "input", "checks", "empty_message", "create", "set")
	a.By = p.roles(join(path, "by"), o["by"])
	a.When = p.str(join(path, "when"), o["when"])
	a.Refused = p.str(join(path, "refused"), o["refused"])
	a.Input = p.inputs(join(path, "input"), o["input"], c)
	a.Checks = p.rules(join(path, "checks"), o["checks"])
	if v, ok := o["empty_message"]; ok {
		a.Empty, a.EmptyMessage = p.flagOrSentence(join(path, "empty_message"), v)
	}
	a.Creates = p.creates(join(path, "create"), o["create"])
	a.Set = p.assigns(join(path, "set"), o["set"])
	return a
}

// creates is a step's `create`: a map of names to the rows it makes, each
// {into, when, set}, in file order.
func (p *parser) creates(path string, n *yaml.Node) []*Create {
	var out []*Create
	for _, kv := range p.pairs(path, n, "A create") {
		cp := join(path, kv.key)
		o := p.object(cp, kv.v, "a row a step makes", "into", "when", "set")
		out = append(out, &Create{
			Name: kv.key,
			Into: p.str(join(cp, "into"), o["into"]),
			When: p.str(join(cp, "when"), o["when"]),
			Set:  p.assigns(join(cp, "set"), o["set"]),
		})
	}
	return out
}

func (p *parser) flow(path, name string, n *yaml.Node, c *Collection) *Flow {
	f := &Flow{Name: name}
	o := p.object(path, n, "a flow", "initial", "history", "refused", "transitions", "on_enter")
	f.Initial = p.value(join(path, "initial"), o["initial"])
	f.History = p.str(join(path, "history"), o["history"])
	f.Refused = p.str(join(path, "refused"), o["refused"])
	for _, kv := range p.pairs(join(path, "transitions"), o["transitions"], "Transitions") {
		f.Transitions = append(f.Transitions, p.transition(join(path, "transitions."+kv.key), kv.key, kv.v, c))
	}
	if en := o["on_enter"]; en != nil {
		f.OnEnter = map[string][]*Effect{}
		ep := join(path, "on_enter")
		for _, kv := range p.pairs(ep, en, "on_enter") {
			if _, dup := f.OnEnter[kv.key]; dup {
				p.fail(join(ep, kv.key), kv.k, "The state %s is given twice; give it once.", kv.key)
				continue
			}
			f.OnEnter[kv.key] = p.effects(join(ep, kv.key), kv.v)
		}
	}
	f.States = flowStates(f, c)
	return f
}

var transitionKeys = []string{"to", "by", "from", "when", "refused", "input", "checks", "create", "set", "after"}
var termsKeys = []string{"from", "when", "refused", "input", "checks", "create", "set", "after"}

func (p *parser) transition(path, name string, n *yaml.Node, c *Collection) *Transition {
	t := &Transition{Name: name}
	o := p.object(path, n, "a transition", transitionKeys...)
	t.To = p.str(join(path, "to"), o["to"])
	t.From = p.words(join(path, "from"), o["from"])
	t.When = p.str(join(path, "when"), o["when"])
	t.Refused = p.str(join(path, "refused"), o["refused"])
	t.Input = p.inputs(join(path, "input"), o["input"], c)
	t.Checks = p.rules(join(path, "checks"), o["checks"])
	t.Creates = p.creates(join(path, "create"), o["create"])
	t.Set = p.assigns(join(path, "set"), o["set"])
	t.After = p.str(join(path, "after"), o["after"])
	if bn := resolve(o["by"]); bn != nil && bn.Kind == yaml.MappingNode {
		bp := join(path, "by")
		for _, kv := range p.pairs(bp, bn, "A transition's by") {
			tp := join(bp, kv.key)
			to := p.object(tp, kv.v, "a role's terms for a transition", termsKeys...)
			terms := &Terms{Roles: splitRoles(kv.key), From: t.From, When: t.When, Refused: t.Refused, Input: t.Input, Set: t.Set, After: t.After, Checks: t.Checks, Creates: t.Creates}
			if v, ok := to["from"]; ok {
				terms.From = p.words(join(tp, "from"), v)
			}
			if v, ok := to["when"]; ok {
				terms.When = p.str(join(tp, "when"), v)
			}
			if v, ok := to["refused"]; ok {
				terms.Refused = p.str(join(tp, "refused"), v)
			}
			if v, ok := to["input"]; ok {
				terms.Input = p.inputs(join(tp, "input"), v, c)
			}
			if v, ok := to["checks"]; ok {
				// checks: [] is none, never the transition's
				terms.Checks = append([]*Rule{}, p.rules(join(tp, "checks"), v)...)
			}
			if v, ok := to["create"]; ok {
				// create: {} is none, never the transition's
				terms.Creates = append([]*Create{}, p.creates(join(tp, "create"), v)...)
			}
			if v, ok := to["set"]; ok {
				terms.Set = p.assigns(join(tp, "set"), v)
			}
			if v, ok := to["after"]; ok {
				terms.After = p.str(join(tp, "after"), v)
			}
			t.Terms = append(t.Terms, terms)
		}
	} else {
		t.By = p.roles(join(path, "by"), o["by"])
	}
	return t
}

func (p *parser) effects(path string, n *yaml.Node) []*Effect {
	n = resolve(n)
	if isNull(n) {
		return nil
	}
	items := []*yaml.Node{n}
	if n.Kind == yaml.SequenceNode {
		items = n.Content
	}
	var out []*Effect
	for i, it := range items {
		ip := path
		if n.Kind == yaml.SequenceNode {
			ip = index(path, i)
		}
		it = resolve(it)
		e := &Effect{}
		if it.Kind == yaml.ScalarNode {
			if it.Value == "release_stock" {
				e.ReleaseStock = true
			} else {
				msg := fmt.Sprintf("%s is not an effect. An effect is release_stock, or transition: {flow, to, when}.", quote(it.Value))
				if s := suggest(it.Value, []string{"release_stock", "transition"}); s != "" {
					msg += " Did you mean " + s + "?"
				}
				p.fail(ip, it, "%s", msg)
				continue
			}
		} else {
			eo := p.object(ip, it, "an effect", "release_stock", "transition")
			if v, ok := eo["release_stock"]; ok {
				e.ReleaseStock = p.boolean(join(ip, "release_stock"), v)
			}
			if v, ok := eo["transition"]; ok {
				tp := join(ip, "transition")
				to := p.object(tp, v, "an effect's transition", "flow", "to", "when")
				e.Transition = &EffectTransition{
					Flow: p.str(join(tp, "flow"), to["flow"]),
					To:   p.str(join(tp, "to"), to["to"]),
					When: p.str(join(tp, "when"), to["when"]),
				}
			}
			if !e.ReleaseStock && e.Transition == nil {
				p.fail(ip, it, "An effect is release_stock, or transition: {flow, to, when}; this one does neither.")
				continue
			}
		}
		out = append(out, e)
	}
	return out
}

func (p *parser) checkout(path string, n *yaml.Node) *Checkout {
	co := &Checkout{}
	o := p.object(path, n, "a checkout", "by", "lines", "stock", "require", "totals", "set", "answer")
	co.By = p.roles(join(path, "by"), o["by"])
	if ln := o["lines"]; ln != nil {
		lp := join(path, "lines")
		lo := p.object(lp, ln, "a checkout's lines",
			"into", "product", "merge_same", "max_qty", "snapshot", "same_shop", "unavailable", "invalid")
		co.Lines = Lines{
			Into:        p.str(join(lp, "into"), lo["into"]),
			Product:     p.str(join(lp, "product"), lo["product"]),
			MergeSame:   p.boolean(join(lp, "merge_same"), lo["merge_same"]),
			MaxQty:      int(p.integer(join(lp, "max_qty"), lo["max_qty"])),
			Snapshot:    p.words(join(lp, "snapshot"), lo["snapshot"]),
			SameShop:    p.str(join(lp, "same_shop"), lo["same_shop"]),
			Unavailable: p.str(join(lp, "unavailable"), lo["unavailable"]),
			Invalid:     p.str(join(lp, "invalid"), lo["invalid"]),
		}
	}
	if sn := o["stock"]; sn != nil {
		sp := join(path, "stock")
		so := p.object(sp, sn, "a checkout's stock", "field", "short", "short_item")
		co.Stock = &Stock{
			Field:     p.str(join(sp, "field"), so["field"]),
			Short:     p.str(join(sp, "short"), so["short"]),
			ShortItem: p.str(join(sp, "short_item"), so["short_item"]),
		}
	}
	co.Require = p.rules(join(path, "require"), o["require"])
	co.Totals = p.namedExprs(join(path, "totals"), o["totals"], "Totals")
	co.Set = p.assigns(join(path, "set"), o["set"])
	co.Answer = p.words(join(path, "answer"), o["answer"])
	return co
}

// pay is a collection's pay: (Pay).
func (p *parser) pay(path string, n *yaml.Node) *Pay {
	o := p.object(path, n, "a collection's pay", "by", "amount", "when", "refused", "flow", "paid", "failed", "refund", "description")
	return &Pay{
		By:          p.roles(join(path, "by"), o["by"]),
		Amount:      p.str(join(path, "amount"), o["amount"]),
		When:        p.str(join(path, "when"), o["when"]),
		Refused:     p.str(join(path, "refused"), o["refused"]),
		Flow:        p.str(join(path, "flow"), o["flow"]),
		Paid:        p.str(join(path, "paid"), o["paid"]),
		Failed:      p.str(join(path, "failed"), o["failed"]),
		Refund:      p.str(join(path, "refund"), o["refund"]),
		Description: p.str(join(path, "description"), o["description"]),
	}
}

// seed is a list of rows, {columns, rows}, or one row.
func (p *parser) seed(path string, n *yaml.Node, c *Collection) []map[string]any {
	n = resolve(n)
	if isNull(n) {
		return nil
	}
	row := func(rp string, rn *yaml.Node) map[string]any {
		rn = resolve(rn)
		if rn.Kind != yaml.MappingNode {
			p.fail(rp, rn, "A seed row is a map of fields to values, not %s.", kindWord(rn))
			return nil
		}
		out := map[string]any{}
		for _, kv := range p.pairs(rp, rn, "A seed row") {
			if _, dup := out[kv.key]; dup {
				p.fail(join(rp, kv.key), kv.k, "%s is given twice in this row; give it once.", quote(kv.key))
				continue
			}
			out[kv.key] = p.anyValue(join(rp, kv.key), kv.v, nil)
		}
		return out
	}
	switch n.Kind {
	case yaml.SequenceNode:
		var out []map[string]any
		for i, rn := range n.Content {
			if r := row(index(path, i), rn); r != nil {
				out = append(out, r)
			}
		}
		return out
	case yaml.MappingNode:
		if isTable(n) && c.Field("columns") == nil && c.Field("rows") == nil {
			o := p.object(path, n, "a seed table", "columns", "rows")
			cols := p.words(join(path, "columns"), o["columns"])
			rows := resolve(o["rows"])
			if isNull(rows) {
				return nil
			}
			if rows.Kind != yaml.SequenceNode {
				p.fail(join(path, "rows"), rows, "A seed's rows are a list of rows, each a list of values, not %s.", kindWord(rows))
				return nil
			}
			var out []map[string]any
			for i, rn := range rows.Content {
				rp := join(path, index("rows", i))
				rn = resolve(rn)
				if rn.Kind != yaml.SequenceNode {
					p.fail(rp, rn, "A row of a seed table is a list of values, one per column, not %s.", kindWord(rn))
					continue
				}
				if len(rn.Content) != len(cols) {
					p.fail(rp, rn, "This row has %d values for %d columns (%s).", len(rn.Content), len(cols), strings.Join(cols, ", "))
					continue
				}
				r := map[string]any{}
				for j, cn := range rn.Content {
					r[cols[j]] = p.anyValue(fmt.Sprintf("%s[%d]", rp, j), cn, nil)
				}
				out = append(out, r)
			}
			return out
		}
		if r := row(path, n); r != nil {
			return []map[string]any{r}
		}
		return nil
	}
	p.fail(path, n, "A seed is a list of rows, {columns: [...], rows: [[...]]}, or one row, not %s.", kindWord(n))
	return nil
}

// isTable says a seed mapping is the {columns, rows} form.
func isTable(n *yaml.Node) bool {
	has := map[string]bool{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		has[resolve(n.Content[i]).Value] = true
	}
	return has["columns"] || has["rows"]
}

// ── views, reports, exports ──────────────────────────────────────────────────

func (p *parser) view(path, name string, n *yaml.Node) *View {
	v := &View{Name: name}
	o := p.object(path, n, "a view", "by", "include")
	v.By = p.roles(join(path, "by"), o["by"])
	for _, kv := range p.pairs(join(path, "include"), o["include"], "A view's include") {
		ip := join(path, "include."+kv.key)
		io := p.object(ip, kv.v, "a view's collection", "where", "order", "fields")
		v.Include = append(v.Include, &Include{
			Collection: kv.key,
			Where:      p.str(join(ip, "where"), io["where"]),
			Order:      p.words(join(ip, "order"), io["order"]),
			Fields:     p.projections(join(ip, "fields"), io["fields"]),
		})
	}
	return v
}

func (p *parser) report(path, name string, n *yaml.Node) *Report {
	r := &Report{Name: name}
	o := p.object(path, n, "a report", "by", "scope", "values", "lists")
	r.By = p.roles(join(path, "by"), o["by"])
	if sn := o["scope"]; sn != nil {
		r.Scope = p.roleMap(join(path, "scope"), sn, "A report's scope")
	}
	r.Values = p.namedExprs(join(path, "values"), o["values"], "A report's values")
	for _, kv := range p.pairs(join(path, "lists"), o["lists"], "A report's lists") {
		lp := join(path, "lists."+kv.key)
		lo := p.object(lp, kv.v, "a report's list", "from", "where", "only", "order", "limit", "fields")
		r.Lists = append(r.Lists, &ReportList{
			Name:   kv.key,
			From:   p.str(join(lp, "from"), lo["from"]),
			Where:  p.str(join(lp, "where"), lo["where"]),
			Only:   p.str(join(lp, "only"), lo["only"]),
			Order:  p.words(join(lp, "order"), lo["order"]),
			Limit:  int(p.integer(join(lp, "limit"), lo["limit"])),
			Fields: p.projections(join(lp, "fields"), lo["fields"]),
		})
	}
	return r
}

func (p *parser) export(path, name string, n *yaml.Node) *Export {
	x := &Export{Name: name}
	o := p.object(path, n, "an export", "from", "by", "scope", "range", "format", "file", "columns")
	x.From = p.str(join(path, "from"), o["from"])
	x.By = p.roles(join(path, "by"), o["by"])
	if sn := o["scope"]; sn != nil {
		x.Scope = p.roleMap(join(path, "scope"), sn, "An export's scope")
	}
	if rn := o["range"]; rn != nil {
		rp := join(path, "range")
		ro := p.object(rp, rn, "an export's range", "field", "max_days", "message", "too_long")
		x.Range = Range{
			Field:   p.str(join(rp, "field"), ro["field"]),
			MaxDays: int(p.integer(join(rp, "max_days"), ro["max_days"])),
			Message: p.str(join(rp, "message"), ro["message"]),
			TooLong: p.str(join(rp, "too_long"), ro["too_long"]),
		}
	}
	x.Format = p.str(join(path, "format"), o["format"])
	x.File = p.str(join(path, "file"), o["file"])
	for _, kv := range p.pairs(join(path, "columns"), o["columns"], "An export's columns") {
		x.Columns = append(x.Columns, &Projection{Name: kv.key, Expr: p.str(join(path, "columns."+kv.key), kv.v)})
	}
	return x
}

// ── flows' states ────────────────────────────────────────────────────────────

var quotedWord = regexp.MustCompile(`'([^'\\]*)'|"([^"\\]*)"`)

// flowStates are a flow's states in the order the file first names them.
// Where the collection declares the flow's field as an enum, they are its
// values. Otherwise: the initial state (a literal; for an expression, the
// quoted words it may answer, never one it compares with), then each
// transition's from and to, then the on_enter states.
func flowStates(f *Flow, c *Collection) []string {
	if ff := c.Field(f.Name); ff != nil && ff.Type == TypeEnum && len(ff.Values) > 0 {
		return append([]string(nil), ff.Values...)
	}
	var out []string
	seen := map[string]bool{}
	add := func(s string) {
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	for _, s := range initialStates(f.Initial) {
		add(s)
	}
	for _, t := range f.Transitions {
		for _, s := range t.From {
			add(s)
		}
		for _, terms := range t.Terms {
			for _, s := range terms.From {
				add(s)
			}
		}
		add(t.To)
	}
	var entered []string
	for s := range f.OnEnter {
		entered = append(entered, s)
	}
	sort.Strings(entered)
	for _, s := range entered {
		add(s)
	}
	return out
}

// initialStates are the states a flow's initial value may be: the literal,
// or an expression's quoted words that are not compared with (in
// `payment_method == 'upi' ? 'upi_pending' : 'cod_due'`, upi_pending and
// cod_due, never upi).
func initialStates(v Value) []string {
	if !v.IsExpr() {
		if s, ok := v.Literal.(string); ok && s != "" {
			return []string{s}
		}
		return nil
	}
	src := v.Expr
	var out []string
	for _, m := range quotedWord.FindAllStringSubmatchIndex(src, -1) {
		var word string
		if m[2] >= 0 {
			word = src[m[2]:m[3]]
		} else {
			word = src[m[4]:m[5]]
		}
		before := strings.TrimRight(src[:m[0]], " \t\n")
		after := strings.TrimLeft(src[m[1]:], " \t\n")
		if compared(before, after) {
			continue
		}
		out = append(out, word)
	}
	return out
}

func compared(before, after string) bool {
	for _, op := range []string{"==", "!=", "<=", ">=", "<", ">", "in", "[", ","} {
		if strings.HasSuffix(before, op) {
			return true
		}
	}
	for _, op := range []string{"==", "!=", "<=", ">=", "<", ">", "in ", "]", ","} {
		if strings.HasPrefix(after, op) {
			return true
		}
	}
	return false
}

// ── words ────────────────────────────────────────────────────────────────────

func quote(s string) string { return "'" + s + "'" }

func capital(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func listWords(ws []string) string {
	switch len(ws) {
	case 0:
		return "nothing"
	case 1:
		return ws[0]
	}
	return strings.Join(ws[:len(ws)-1], ", ") + " and " + ws[len(ws)-1]
}

func describe(n *yaml.Node) string {
	n = resolve(n)
	if n.Kind != yaml.ScalarNode {
		return kindWord(n)
	}
	return quote(n.Value)
}

// suggest is the word of ws closest to w, where one is close enough to be
// what was meant: a word w begins (the shortest), or one a typo or two away.
func suggest(w string, ws []string) string {
	if len(w) >= 3 {
		prefix := ""
		for _, c := range ws {
			if c != w && strings.HasPrefix(c, w) && (prefix == "" || len(c) < len(prefix)) {
				prefix = c
			}
		}
		if prefix != "" {
			return prefix
		}
	}
	best, bestD := "", 1<<30
	for _, c := range ws {
		if d := distance(w, c); d < bestD {
			best, bestD = c, d
		}
	}
	limit := 2
	switch n := len([]rune(w)); {
	case n <= 3:
		limit = 1
	case n >= 7:
		limit = 3 // category, categories
	}
	if bestD <= limit {
		return best
	}
	return ""
}

func distance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	cur := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(rb)]
}

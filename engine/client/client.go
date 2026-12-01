// Package client makes an app's typed TypeScript client from its spec: one
// function per route the app has (each collection's CRUD as its access
// grants it, its flows' transitions and its actions, a checkout, the
// views, reports and exports), the rows' and inputs' types from the
// fields, and a refusal thrown as an EngineError carrying the app's own
// sentence, its code and its field. The builder's UI imports it; the
// engine's HTTP contract (engine/README.md) is what it calls.
//
//	import { api, EngineError } from './rak/engine';
//	const page = await api.products.list({ filter: 'new', limit: 50 });
//	try { await api.orders.checkout({ shop, items }) } catch (e) {
//	  if (e instanceof EngineError) show(e.message, e.field);
//	}
//
// Every collection is api.c.<name>, and api.<name> too where the name is
// not one of the client's own (me, schema, views, reports, exports,
// configure, c).
package client

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/og-inframan/rak/engine/spec"
)

// Generate is app's client, TypeScript.
func Generate(app *spec.App) ([]byte, error) {
	if app == nil {
		return nil, fmt.Errorf("client: no app")
	}
	g := &gen{app: app, rows: map[string]string{}}
	if err := g.names(); err != nil {
		return nil, err
	}
	g.header()
	g.runtime()
	g.roles()
	for _, c := range app.Collections {
		g.collectionTypes(c)
	}
	g.readTypes()
	g.apiObject()
	return []byte(g.b.String()), nil
}

type gen struct {
	app  *spec.App
	b    strings.Builder
	rows map[string]string // collection -> its row type's name
}

func (g *gen) p(format string, args ...any) { fmt.Fprintf(&g.b, format, args...) }
func (g *gen) line(s string)                { g.b.WriteString(s); g.b.WriteByte('\n') }

// names gives every collection's types their names: the singular of the
// collection, in Pascal case (delivery_areas: DeliveryArea), or its
// plural where two would meet.
func (g *gen) names() error {
	used := map[string]string{}
	for _, c := range g.app.Collections {
		if !identRe.MatchString(c.Name) {
			return fmt.Errorf("client: the collection %q is not a name a client can hold", c.Name)
		}
		n := pascal(singular(c.Name))
		if _, ok := used[n]; ok || reservedTypes[n] {
			n = pascal(c.Name)
		}
		if _, ok := used[n]; ok {
			return fmt.Errorf("client: the collections %q and %q have one type name, %s", used[n], c.Name, n)
		}
		used[n] = c.Name
		g.rows[c.Name] = n
	}
	return nil
}

// reservedTypes are the client's own type names.
var reservedTypes = map[string]bool{
	"Me": true, "Role": true, "Page": true, "ListQuery": true, "EngineError": true, "Timestamp": true,
	"SchemaDoc": true, "Download": true, "Options": true, "Value": true,
}

var identRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func (g *gen) header() {
	g.p(`// The typed client of %s's backend: rak-engine's HTTP API, as its
// app.yaml says it. Made by `+"`rak-engine client`"+`; do not edit it: change
// the app.yaml and make it again.
//
//   import { api, EngineError } from './engine';
//   const products = await api.products.list();
//
// Calls are relative paths under /api, the session cookie sent by the
// browser (RAK Kit's sign-in). A refusal throws an EngineError: show its
// message, the app's own sentence; its field is the field it is about.

`, g.app.Name)
}

func (g *gen) runtime() {
	g.line(runtimeTS)
	lists, exports := false, len(g.app.Exports) > 0
	for _, c := range g.app.Collections {
		if g.grants(c.Access.List) || c.Access.Via != "" {
			lists = true
		}
	}
	if lists {
		g.line(listTS)
	}
	if exports {
		g.line(downloadTS)
	}
	if g.pays() {
		g.line(payTS)
	}
}

// listTS is the client's list query, where the app has a list.
const listTS = `function listParams(query: ListQuery | undefined): Record<string, unknown> | undefined {
  if (!query) return undefined;
  const { where, sort, ...rest } = query;
  const params: Record<string, unknown> = { ...rest };
  if (sort !== undefined) params.sort = Array.isArray(sort) ? sort.join(',') : sort;
  if (where) for (const [k, v] of Object.entries(where)) params[k] = v;
  return params;
}`

// downloadTS is the client's downloads, where the app has an export.
const downloadTS = `function downloadURL(path: string, params?: Record<string, unknown>): string {
  return settings.base + path + queryOf(params);
}

async function download(path: string, params?: Record<string, unknown>): Promise<Download> {
  const res = await send('GET', path, undefined, params);
  if (!res.ok) throw await refusal(res);
  const disposition = res.headers.get('Content-Disposition') ?? '';
  const m = /filename\*?=(?:UTF-8'')?"?([^";]+)"?/i.exec(disposition);
  const filename = m ? decodeURIComponent(m[1]) : path.split('/').pop() ?? 'download';
  return { blob: await res.blob(), filename };
}`

// runtimeTS is the part of every client that is not the app's.
const runtimeTS = `/** A time as the engine sends one: RFC 3339, in UTC. */
export type Timestamp = string;

/** What a field may be compared with in a list's query. */
export type Value = string | number | boolean | null;

/** A refusal: status 400 a value is wrong, 403 not allowed, 404 not there or not theirs, 409 not possible now, 503 starting. */
export class EngineError extends Error {
  readonly status: number;
  readonly code: string;
  readonly field?: string;
  constructor(status: number, code: string, message: string, field?: string) {
    super(message);
    this.name = 'EngineError';
    this.status = status;
    this.code = code;
    this.field = field;
  }
}

/** A page of a list: next, where there is one, asks for the page after. */
export interface Page<T> {
  items: T[];
  next?: string;
}

/** A list's query: a named filter, a search, a sort ("-created_at"), a page. */
export interface ListQuery<F extends string = string, W extends string = string> {
  filter?: F;
  q?: string;
  sort?: string | string[];
  limit?: number;
  after?: string;
  /** field == value, each. */
  where?: Partial<Record<W, Value>>;
}

/** What the person asking may do to a row now, as the engine decided each: a row's _can (none for anyone, nor where nothing may be done). */
export interface RowCan<T extends string = string, A extends string = string> {
  update: boolean;
  delete: boolean;
  /** "<flow>.<step>": the steps they would be let take now, given nothing (one that asks for input still asks). */
  transitions: T[];
  actions: A[];
}

/** A value of an answer and its type: money, int, count, text, timestamp, bool, or a ref to the collection To. */
export interface ValueDoc {
  name: string;
  type?: 'money' | 'int' | 'count' | 'text' | 'timestamp' | 'bool' | 'ref';
  to?: string;
}

/** A download: its body and the name the engine gave it. */
export interface Download {
  blob: Blob;
  filename: string;
}

/** The client's settings: another origin for the API, and headers every call sends (a test's X-Test-User, the admin's X-Admin-PIN). */
export interface Options {
  base?: string;
  headers?: Record<string, string>;
  fetch?: typeof fetch;
}

const OFFLINE = "Couldn't reach the app. Check your connection and try again.";

const settings: { base: string; headers: Record<string, string>; fetch?: typeof fetch } = { base: '', headers: {} };

/** Sets the client's settings (each call after it uses them). */
export function configure(options: Options): void {
  if (options.base !== undefined) settings.base = options.base.replace(/\/+$/, '');
  if (options.headers !== undefined) settings.headers = { ...options.headers };
  if (options.fetch !== undefined) settings.fetch = options.fetch;
}

function enc(segment: string): string {
  return encodeURIComponent(segment);
}

function queryOf(params: Record<string, unknown> | undefined): string {
  if (!params) return '';
  const q = new URLSearchParams();
  for (const [k, v] of Object.entries(params)) {
    if (v === undefined) continue;
    q.set(k, v === null ? '' : String(v));
  }
  const s = q.toString();
  return s ? '?' + s : '';
}

/** The sentence of a refusal: the engine's own, else one for its status. */
function sentenceOf(data: { error?: unknown }, status: number): string {
  if (typeof data.error === 'string' && data.error.trim()) return data.error;
  if (status === 401) return 'Sign in first.';
  if (status === 403) return "You can't do that here.";
  if (status === 404) return 'That is not there.';
  if (status === 413) return 'That is too big.';
  if (status === 429) return 'Too many tries. Wait a little and try again.';
  if (status === 503) return 'The app is starting. Try again in a moment.';
  return 'Something went wrong. Try again in a minute.';
}

async function send(method: string, path: string, body?: unknown, params?: Record<string, unknown>): Promise<Response> {
  const headers: Record<string, string> = { Accept: 'application/json', ...settings.headers };
  const init: RequestInit = { method, credentials: 'same-origin', headers };
  if (body !== undefined) {
    headers['Content-Type'] = 'application/json';
    init.body = JSON.stringify(body);
  }
  const doFetch = settings.fetch ?? fetch;
  try {
    return await doFetch(settings.base + path + queryOf(params), init);
  } catch {
    throw new EngineError(0, 'offline', OFFLINE);
  }
}

async function refusal(res: Response): Promise<EngineError> {
  let data: { error?: unknown; code?: unknown; field?: unknown } = {};
  try {
    const text = await res.text();
    data = text ? JSON.parse(text) : {};
  } catch {
    data = {};
  }
  const code = typeof data.code === 'string' ? data.code : 'error';
  const field = typeof data.field === 'string' ? data.field : undefined;
  return new EngineError(res.status, code, sentenceOf(data, res.status), field);
}

async function call<T>(method: string, path: string, body?: unknown, params?: Record<string, unknown>): Promise<T> {
  const res = await send(method, path, body, params);
  if (!res.ok) throw await refusal(res);
  if (res.status === 204) return undefined as T;
  const text = await res.text();
  return (text ? JSON.parse(text) : undefined) as T;
}

/** The app's shape as the person asking may use it: what the admin draws. */
export interface SchemaDoc {
  app: string;
  timezone: string;
  currency: string;
  /** staff: the person keeps the app (a staff role: from staff, or one that manages data not its own). */
  me: { signed_in: boolean; name: string; roles: string[]; scope: Record<string, string>; profile?: string; staff: boolean };
  collections: Array<{
    name: string;
    label: string;
    key?: string[];
    singleton?: boolean;
    fields: Array<Record<string, unknown> & { name: string; label: string; type: string }>;
    computed?: string[];
    /** The computed values, each with its type. */
    computed_types?: ValueDoc[];
    can: { list: boolean; get: boolean; create: boolean; update: boolean; delete: boolean; fields?: string[] };
    filters?: string[];
    /** sets: the row's fields the action sets. */
    actions?: Array<Record<string, unknown> & { name: string; label: string; sets?: string[] }>;
    flows?: Array<Record<string, unknown>>;
    checkout?: boolean;
    expand?: string[];
    order?: string[];
    /** The rows are the person's own: owned by them, or their profile. */
    own: boolean;
  }>;
  views: Array<{ name: string; include?: Array<{ collection: string; fields: string[]; types?: ValueDoc[] }> }>;
  reports: Array<{
    name: string;
    values: string[];
    lists: string[];
    value_types?: ValueDoc[];
    /** Each list: the collection its items are rows of, and the item field that names that row. */
    list_docs?: Array<{ name: string; from: string; key?: string; fields: ValueDoc[] }>;
  }>;
  exports: Array<{ name: string; format: string; range: boolean; columns: string[] }>;
  uploads: boolean;
  brand?: Record<string, string>;
  /** How a person signs in, and whether an admin PIN is set (never the PIN). */
  auth: { sign_in: Array<'phone_otp' | 'google'>; pin: boolean };
}
`

func (g *gen) roles() {
	var names []string
	for _, r := range g.app.Roles {
		names = append(names, lit(r.Name))
	}
	names = append(names, lit("anyone"))
	g.p("/** A role, in the app's order; anyone is everyone, signed in or not. */\nexport type Role = %s;\n\n", strings.Join(names, " | "))
	g.line(`/** The person asking, as the app sees them. */
export interface Me {
  signed_in: boolean;
  user: { id: string; name: string; email: string; phone: string } | null;
  name: string;
  roles: Role[];
  scope: Record<string, string>;
  profile?: string;
  /** The admin PIN opened the request. */
  pin?: boolean;
  /** The person keeps the app: one of their roles is a staff role. */
  staff: boolean;
}
`)
}

// --- a collection's types --------------------------------------------------

func (g *gen) row(c string) string { return g.rows[c] }

// engineMade is a field the engine fills itself: a request never sends it.
func (g *gen) engineMade(c *spec.Collection, f *spec.Field) bool {
	if f.Type == spec.TypeSequence || f.Type == spec.TypeRandomDigits || f.Type == spec.TypeUser || f.Snapshot != "" {
		return true
	}
	if c.Owner != nil && c.Owner.Field == f.Name {
		return true
	}
	if f.Type == spec.TypeRef {
		if t := g.app.Collection(f.To); t != nil && t.ProfileOf != "" {
			return true
		}
	}
	return false
}

// required is whether a create must send f.
func required(f *spec.Field) bool {
	return (f.Required || f.RequiredMessage != "") && f.Default == nil && f.From == ""
}

// valueType is f's TypeScript type as a value (an input's or a row's).
func (g *gen) valueType(f *spec.Field) string {
	switch f.Type {
	case spec.TypeEnum:
		if len(f.Values) == 0 {
			return "string"
		}
		var vs []string
		for _, v := range f.Values {
			vs = append(vs, lit(v))
		}
		return strings.Join(vs, " | ")
	case spec.TypeInt, spec.TypeMoney:
		if f.Optional {
			return "number | null"
		}
		return "number"
	case spec.TypeBool:
		return "boolean"
	case spec.TypeTimestamp:
		if f.Required || f.RequiredMessage != "" {
			return "Timestamp"
		}
		return "Timestamp | null"
	case spec.TypeRef:
		if f.Required || f.RequiredMessage != "" {
			return "string"
		}
		return "string | null"
	}
	return "string"
}

// rowFieldType is f's type in a row as the engine answers it: a ref the
// collection expands may be the row it points to.
func (g *gen) rowFieldType(c *spec.Collection, f *spec.Field) string {
	t := g.valueType(f)
	if f.Type == spec.TypeRef && contains(c.Access.Expand, f.Name) && g.app.Collection(f.To) != nil {
		t = strings.Replace(t, "string", "string | "+g.row(f.To), 1)
	}
	return t
}

func (g *gen) collectionTypes(c *spec.Collection) {
	row := g.row(c.Name)
	g.p("// ── %s ──\n\n", c.Name)
	for _, fl := range c.Flows {
		g.p("/** The states of the flow %s of %s. */\nexport type %s%s = %s;\n\n", fl.Name, c.Name, row, pascal(fl.Name), g.states(fl))
	}

	g.p("/** A row of %s, as the engine answers it. */\nexport interface %s {\n", c.Name, row)
	g.line("  id: string;")
	g.line("  created_at: Timestamp;")
	if c.Timestamps {
		g.line("  updated_at: Timestamp;")
	}
	for _, f := range c.Fields {
		opt := ""
		if f.Type == spec.TypeRandomDigits {
			opt = "?" // the row's owner's alone
		}
		g.field(f, opt, g.rowFieldType(c, f))
	}
	for _, fl := range c.Flows {
		if c.Field(fl.Name) == nil {
			g.p("  %s: %s%s;\n", prop(fl.Name), row, pascal(fl.Name))
		}
		g.p("  %s: Timestamp;\n", prop(fl.Name+"_since"))
	}
	if c.Checkout != nil {
		for _, t := range c.Checkout.Totals {
			if c.Field(t.Name) == nil {
				g.p("  %s: number;\n", prop(t.Name))
			}
		}
	}
	for _, cv := range c.Computed {
		g.p("  /** computed: %s */\n", comment(cv.Expr))
		g.p("  %s: %s;\n", prop(cv.Name), g.exprType(c, cv.Expr, 0))
	}
	for _, x := range c.Access.Expand {
		if c.Field(x) == nil && g.app.Collection(x) != nil {
			g.p("  %s?: %s[];\n", prop(x), g.row(x))
		}
	}
	if can := g.canType(c); can != "" {
		g.line("  /** What the person asking may do to this row now (none for anyone, nor where nothing may be done). */")
		g.p("  _can?: %s;\n", can)
	}
	g.line("}\n")

	if g.grants(c.Access.Create) {
		g.p("/** What a create of %s sends. */\nexport interface %sCreate {\n", c.Name, row)
		for _, f := range c.Fields {
			if g.engineMade(c, f) {
				continue
			}
			opt := "?"
			if required(f) {
				opt = ""
			}
			g.field(f, opt, g.valueType(f))
		}
		g.line("}\n")
	}
	if g.grants(c.Access.Update) {
		refused := ""
		if c.Empty {
			refused = " One that sends none of the fields the person may change is refused: " + comment(quoteSentence(firstOf(c.EmptyMessage, nothingToChange)))
		}
		g.p("/** What an update of %s may send (a role's grant may take fewer: the others keep their values).%s */\nexport interface %sUpdate {\n", c.Name, refused, row)
		for _, f := range c.Fields {
			if g.engineMade(c, f) || f.Readonly {
				continue
			}
			g.field(f, "?", g.valueType(f))
		}
		g.line("}\n")
	}
	if co := c.Checkout; co != nil {
		g.checkoutType(c, co)
	}
	for _, fl := range c.Flows {
		for _, t := range fl.Transitions {
			if !g.personal(t) {
				continue
			}
			if in := inputsOf(t); len(in) > 0 {
				g.inputType(row+pascal(fl.Name)+pascal(t.Name)+"Input", fmt.Sprintf("What the step %s of the flow %s of %s takes.", t.Name, fl.Name, c.Name), in)
			}
		}
	}
	for _, a := range c.Actions {
		if len(a.Input) > 0 {
			doc := fmt.Sprintf("What the action %s of %s takes.", a.Name, c.Name)
			if a.Empty {
				doc += " Send at least one: a request that sends none is refused: " + quoteSentence(firstOf(a.EmptyMessage, c.EmptyMessage, nothingToChange))
			}
			g.inputType(row+pascal(a.Name)+"Input", doc, [][]*spec.Field{a.Input})
		}
	}
}

// nothingToChange is the engine's sentence for a request that sends
// nothing to change (core's).
const nothingToChange = "Nothing to change."

// quoteSentence is an app's sentence as a doc comment quotes it.
func quoteSentence(s string) string { return "\"" + s + "\"" }

// firstOf is the first of ss that is not "".
func firstOf(ss ...string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}

// field is one property.
func (g *gen) field(f *spec.Field, opt, typ string) {
	if f.Message != "" {
		g.p("  /** %s */\n", comment(f.Message))
	}
	g.p("  %s%s: %s;\n", prop(f.Name), opt, typ)
}

// states is a flow's states as a union.
func (g *gen) states(fl *spec.Flow) string {
	states := fl.States
	if len(states) == 0 {
		seen := map[string]bool{}
		add := func(s string) {
			if s != "" && !seen[s] {
				seen[s] = true
				states = append(states, s)
			}
		}
		if s, ok := fl.Initial.Literal.(string); ok && !fl.Initial.IsExpr() {
			add(s)
		}
		for _, m := range quotedRe.FindAllStringSubmatch(fl.Initial.Expr, -1) {
			add(m[1])
		}
		for _, t := range fl.Transitions {
			for _, f := range t.From {
				add(f)
			}
			for _, tm := range t.Terms {
				for _, f := range tm.From {
					add(f)
				}
			}
			add(t.To)
		}
	}
	if len(states) == 0 {
		return "string"
	}
	var vs []string
	for _, s := range states {
		vs = append(vs, lit(s))
	}
	return strings.Join(vs, " | ")
}

var quotedRe = regexp.MustCompile(`'([^'\\]*)'`)

// canType is the RowCan type of c's rows: its steps a person may take and
// its actions; "" where no person may change a row of it.
func (g *gen) canType(c *spec.Collection) string {
	var steps, actions []string
	for _, fl := range c.Flows {
		for _, t := range fl.Transitions {
			if g.personal(t) {
				steps = append(steps, lit(fl.Name+"."+t.Name))
			}
		}
	}
	for _, a := range c.Actions {
		for _, r := range a.By {
			if r != "system" {
				actions = append(actions, lit(a.Name))
				break
			}
		}
	}
	writes := c.Access.Via == "" && (g.grants(c.Access.Update) || g.grants(c.Access.Delete))
	if !writes && len(steps) == 0 && len(actions) == 0 {
		return ""
	}
	union := func(xs []string) string {
		if len(xs) == 0 {
			return "never"
		}
		return strings.Join(xs, " | ")
	}
	return "RowCan<" + union(steps) + ", " + union(actions) + ">"
}

// grants is whether any role may do it.
func (g *gen) grants(gr spec.Grants) bool { return len(gr) > 0 }

// personal is whether a person (any role but the engine's own) may take t.
func (g *gen) personal(t *spec.Transition) bool {
	for _, r := range t.By {
		if r != "system" {
			return true
		}
	}
	for _, tm := range t.Terms {
		for _, r := range tm.Roles {
			if r != "system" {
				return true
			}
		}
	}
	return false
}

// inputsOf is each of t's terms' input (the transition's own where it has
// no terms), the system's left out.
func inputsOf(t *spec.Transition) [][]*spec.Field {
	if len(t.Terms) == 0 {
		if len(t.Input) == 0 {
			return nil
		}
		return [][]*spec.Field{t.Input}
	}
	var out [][]*spec.Field
	any := false
	for _, tm := range t.Terms {
		if len(tm.Roles) == 1 && tm.Roles[0] == "system" {
			continue
		}
		out = append(out, tm.Input)
		if len(tm.Input) > 0 {
			any = true
		}
	}
	if !any {
		return nil
	}
	return out
}

// inputType is an input's interface: every field any terms take, required
// only where every terms require it.
func (g *gen) inputType(name, doc string, terms [][]*spec.Field) {
	type entry struct {
		f   *spec.Field
		req int
	}
	var order []string
	byName := map[string]*entry{}
	for _, in := range terms {
		for _, f := range in {
			e := byName[f.Name]
			if e == nil {
				e = &entry{f: f}
				byName[f.Name] = e
				order = append(order, f.Name)
			}
			if required(f) {
				e.req++
			}
		}
	}
	g.p("/** %s */\nexport interface %s {\n", comment(doc), name)
	for _, n := range order {
		e := byName[n]
		opt := "?"
		if e.req == len(terms) {
			opt = ""
		}
		g.field(e.f, opt, g.valueType(e.f))
	}
	g.line("}\n")
}

// inputRequired is whether an input of terms must be sent.
func inputRequired(terms [][]*spec.Field) bool {
	for _, in := range terms {
		any := false
		for _, f := range in {
			if required(f) {
				any = true
			}
		}
		if !any {
			return false
		}
	}
	return len(terms) > 0
}

// checkoutSent is what a checkout's request may send of c's own fields:
// none a flow, an action or the checkout's set sets, none the engine makes,
// no profile or owner ref, nothing readonly (core's rule).
func (g *gen) checkoutSent(c *spec.Collection, co *spec.Checkout) []*spec.Field {
	set := map[string]bool{}
	for _, fl := range c.Flows {
		for _, t := range fl.Transitions {
			for _, a := range t.Set {
				set[a.Field] = true
			}
			for _, tm := range t.Terms {
				for _, a := range tm.Set {
					set[a.Field] = true
				}
			}
		}
	}
	for _, a := range c.Actions {
		for _, s := range a.Set {
			set[s.Field] = true
		}
	}
	for _, a := range co.Set {
		set[a.Field] = true
	}
	var out []*spec.Field
	for _, f := range c.Fields {
		if set[f.Name] || f.Readonly || g.engineMade(c, f) {
			continue
		}
		out = append(out, f)
	}
	return out
}

func (g *gen) checkoutType(c *spec.Collection, co *spec.Checkout) {
	row := g.row(c.Name)
	most := ""
	if co.Lines.MaxQty > 0 {
		most = fmt.Sprintf(" (at most %d)", co.Lines.MaxQty)
	}
	g.p("/** A line of the cart a checkout of %s sends: a product and how many%s. */\nexport interface %sLine {\n  product: string;\n  qty: number;\n}\n\n",
		c.Name, most, row)
	g.p("/** What a checkout of %s sends: the cart and the row's own fields. */\nexport interface %sCheckout {\n", c.Name, row)
	g.p("  items: %sLine[];\n", row)
	for _, f := range g.checkoutSent(c, co) {
		opt := "?"
		if required(f) {
			opt = ""
		}
		g.field(f, opt, g.valueType(f))
	}
	g.line("}\n")
	g.p("/** What a checkout of %s answers. */\nexport type %sPlaced = Pick<%s, %s>;\n\n", c.Name, row, row, g.answerKeys(c, co))
}

func (g *gen) answerKeys(c *spec.Collection, co *spec.Checkout) string {
	keys := []string{lit("id")}
	for _, k := range co.Answer {
		keys = append(keys, lit(k))
	}
	return strings.Join(keys, " | ")
}

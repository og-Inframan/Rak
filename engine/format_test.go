package engine_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	engine "github.com/og-inframan/rak/engine"
	"github.com/og-inframan/rak/engine/core"
	"github.com/og-inframan/rak/engine/expr"
	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store/mem"
)

// block is a fenced block of FORMAT.md: its language and text, and the
// heading it is under.
type block struct {
	lang, text, heading string
	line                int
}

func blocks(t *testing.T) []block {
	t.Helper()
	var out []block
	var cur *block
	heading := ""
	for i, line := range strings.SplitAfter(engine.Format, "\n") {
		trimmed := strings.TrimRight(line, "\n")
		switch {
		case cur == nil && strings.HasPrefix(trimmed, "```"):
			cur = &block{lang: strings.TrimSpace(strings.TrimPrefix(trimmed, "```")), heading: heading, line: i + 1}
		case cur != nil && trimmed == "```":
			out = append(out, *cur)
			cur = nil
		case cur != nil:
			cur.text += line
		case strings.HasPrefix(trimmed, "#"):
			heading = trimmed
		}
	}
	if cur != nil {
		t.Fatalf("FORMAT.md: the block at line %d is never closed", cur.line)
	}
	return out
}

// problems is everything the engine's check says of an app.yaml: the
// file's shape and structure, every expression where it stands, and the
// engine's own compile check (core.New), as `rak-engine check` says them.
func problems(t *testing.T, text string) []string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "app.yaml")
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	var out []string
	app, err := spec.Parse([]byte(text))
	var env *expr.Env
	if err == nil {
		if env, err = expr.New(app); err != nil {
			return []string{err.Error()}
		}
	}
	compile := func(where, src string) error {
		if env == nil {
			return nil
		}
		return env.Check(where, src)
	}
	for _, p := range spec.CheckFile(path, compile) {
		out = append(out, p.String())
	}
	if app != nil {
		if _, err := core.New(app, mem.New(), core.Options{}); err != nil {
			out = append(out, strings.Join(strings.Fields(err.Error()), " "))
		}
	}
	return out
}

// TestEveryYAMLBlockOfTheFormatIsAnAppTheEngineRuns: what the format shows
// is what the engine takes, whole.
func TestEveryYAMLBlockOfTheFormatIsAnAppTheEngineRuns(t *testing.T) {
	n := 0
	for _, b := range blocks(t) {
		if b.lang != "yaml" {
			continue
		}
		n++
		if ps := problems(t, b.text); len(ps) > 0 {
			t.Errorf("FORMAT.md line %d (%s):\n  %s", b.line, b.heading, strings.Join(ps, "\n  "))
		}
	}
	if n < 12 {
		t.Fatalf("FORMAT.md has %d yaml blocks", n)
	}
}

// TestTheFormatsExamplesAreTheTestdataApps: its two whole examples are the
// apps the engine's tests run.
func TestTheFormatsExamplesAreTheTestdataApps(t *testing.T) {
	want := map[string]string{
		"## Example: a shop":        "testdata/sidhpura.app.yaml",
		"## Example: a booking app": "testdata/booking.app.yaml",
	}
	for _, b := range blocks(t) {
		file, ok := want[b.heading]
		if !ok || b.lang != "yaml" {
			continue
		}
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if b.text != string(data) {
			t.Errorf("FORMAT.md's %q is not %s: copy the file in", b.heading, file)
		}
		delete(want, b.heading)
	}
	for h := range want {
		t.Errorf("FORMAT.md has no yaml block under %q", h)
	}
}

// TestTheFormatNamesEveryKey: every key the file takes (spec's parser's
// own lists) is in the format, written as `key` or key:.
func TestTheFormatNamesEveryKey(t *testing.T) {
	src, err := os.ReadFile("spec/load.go")
	if err != nil {
		t.Fatal(err)
	}
	keys := map[string]bool{}
	text := string(src)
	for _, m := range regexp.MustCompile(`(?s)var (?:fieldKeys|transitionKeys|termsKeys) = \[\]string\{(.*?)\}`).FindAllStringSubmatch(text, -1) {
		for _, k := range regexp.MustCompile(`"([a-z_]+)"`).FindAllStringSubmatch(m[1], -1) {
			keys[k[1]] = true
		}
	}
	for _, call := range objectCalls(text) {
		args := splitArgs(call)
		if len(args) < 4 || strings.Contains(args[2], "hook") {
			continue // a hook's keys: hooks are not built
		}
		for _, a := range args[3:] {
			if k := strings.Trim(strings.TrimSpace(a), `"`); regexp.MustCompile(`^[a-z_]+$`).MatchString(k) {
				keys[k] = true
			}
		}
	}
	keys["field"] = true // an input's `field:`, the field it takes
	if len(keys) < 80 {
		t.Fatalf("read %d keys from spec/load.go", len(keys))
	}
	for k := range keys {
		if !strings.Contains(engine.Format, "`"+k+"`") && !regexp.MustCompile(`(^|[^a-z_])`+k+`:`).MatchString(engine.Format) {
			t.Errorf("FORMAT.md never names the key %s", k)
		}
	}
}

// objectCalls are the argument lists of p.object(...) in src.
func objectCalls(src string) []string {
	var out []string
	for i := 0; ; {
		j := strings.Index(src[i:], "p.object(")
		if j < 0 {
			return out
		}
		start := i + j + len("p.object(")
		depth, k := 1, start
		for ; k < len(src) && depth > 0; k++ {
			switch src[k] {
			case '(':
				depth++
			case ')':
				depth--
			}
		}
		out = append(out, src[start:k-1])
		i = k
	}
}

// splitArgs splits a call's arguments at its top-level commas.
func splitArgs(s string) []string {
	var out []string
	depth, from := 0, 0
	for i, c := range s {
		switch c {
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, s[from:i])
				from = i + 1
			}
		}
	}
	return append(out, s[from:])
}

// mistakeApp is a small app with one mistake in it.
const mistakeApp = `app: shop
timezone: Asia/Kolkata
roles:
  owner: { from: staff }
  customer: { from: signed_in, profile: customers }
collections:
  customers:
    profile_of: users
    fields: { name: text }
`

// TestTheFormatsMistakesAreWhatTheCheckSays: each sentence the format's
// common mistakes quote is the check's, word for word, for that mistake.
func TestTheFormatsMistakesAreWhatTheCheckSays(t *testing.T) {
	format := strings.Join(strings.Fields(engine.Format), " ")
	for _, c := range []struct {
		app  string
		says []string
	}{
		{mistakeApp + "  items:\n    fields:\n      at: { type: timestamp, default: now }\n",
			[]string{`'now' is not a time: for the moment the row is made write "=now"`}},
		{mistakeApp + "  items:\n    fields: { name: text, price: money }\n    rules:\n      - check: \"prise > 0\"\n        message: m\n",
			[]string{`undeclared reference to 'prise' (did you mean 'price'?)`}},
		{mistakeApp + "  items:\n    fields: { at: timestamp }\n    rules:\n      - check: \"at < now()\"\n        message: m\n",
			[]string{`undeclared reference to 'now'`}},
		{mistakeApp + "reports:\n  r:\n    by: owner\n    values:\n      n: \"sum(customers, 1)\"\n",
			[]string{`found no matching overload for 'sum'`}},
		{mistakeApp + "  items:\n    fields: { name: text }\nviews:\n  v:\n    by: anyone\n    include:\n      items: { fields: [\"name.upper()\"] }\n",
			[]string{`'name.upper()' needs a name in the answer`, `undeclared reference to 'upper' (did you mean 'upperAscii'?)`}},
		{mistakeApp + "  items:\n    fields: { name: text }\n    rules:\n      - check: \"name != ''\"\n        message: \"Enter {name\"\n",
			[]string{`is never closed with }`}},
		{mistakeApp + "  items:\n    fields:\n      kind: { type: enum, values: [a, b], default: c }\n      on: { type: bool, default: \"yes\" }\n      at: { type: time_of_day, default: 7 }\n",
			[]string{`'c' is not one of the values of kind: 'a' and 'b'.`, `yes is not true or false, and on is a bool.`,
				`7 is not a time of day: write hours and minutes in quotes, like "07:00".`}},
		{mistakeApp + "  items:\n    fields: { price: { type: decimal } }\n",
			[]string{`'decimal' is not a type. Did you mean money?`}},
		{mistakeApp + "  items:\n    fields: { id: text, name: text }\n",
			[]string{`id is the engine's own (every row has an id); call the field something else.`}},
		{mistakeApp + "  items:\n    fields: { who: { type: ref, to: users } }\n",
			[]string{`users is RAK Kit's sign-ins, not a collection: point the ref to the profile collection instead.`}},
		{mistakeApp + "  items:\n    fields: { n: { type: int, required: true, optional: true } }\n",
			[]string{`The field is both required and optional; it is one or the other.`}},
		{mistakeApp + "  items:\n    fields: { name: text }\n    order: [-createdAt]\n",
			[]string{`items has no 'createdAt'. Did you mean created_at?`}},
		{mistakeApp + "  items:\n    fields: { name: text }\n    access: { list: admin }\n",
			[]string{`'admin' is no role.`}},
		{mistakeApp + "  items:\n    fields: { name: text }\n    access: { list: all }\n",
			[]string{`all is a role's terms (owner: all), not a role.`}},
		{mistakeApp + "  items:\n    fields: { name: text, shop: text }\n    access:\n      list:\n        owner: \"shop == me.scope.shop\"\n",
			[]string{`A role's terms are all, or a map of where, fields, order, limit and by, not 'shop == me.scope.shop'. For a row filter write where: shop == me.scope.shop.`}},
		{mistakeApp + "  items:\n    fields: { name: text, code: text }\n    access:\n      list: { owner: { fields: [name] }, customer: { by: code } }\n",
			[]string{`fields limits what an update may change; list takes none.`, `by names a row in a path, for get, update and delete; list takes none.`}},
		{"app: shop\nroles:\n  member: { from: members, match: [phone], scope: { me: nme } }\ncollections:\n  members:\n    fields: { phone: phone }\n",
			[]string{`members has no field 'nme'.`}},
		{"app: shop\nroles:\n  member: { from: members, match: [phone], scope: { me: id } }\ncollections:\n  members:\n    key: slug\n    fields: { slug: slug, phone: phone }\n",
			[]string{`A ref to members holds its key slug, not its id: scope to the key (scope: { me: slug }), so me.scope.me compares with a ref to it.`}},
		{"app: shop\nroles:\n  member: { from: members, match: [name] }\n  person: { from: signed_in, where: \"x\" }\ncollections:\n  members:\n    fields: { name: text, phone: phone }\n",
			[]string{`members.name is a text; a person is matched by a phone or an email field. A user field (type: user) matches the RAK Kit user who made the row, whatever their phone.`,
				`where is for a role from a collection (a condition on its member row); a signed_in role takes none.`}},
		{mistakeApp + "  items:\n    owner: { field: user, is: me.profile }\n    fields:\n      user: { type: user }\n      who: { type: user, default: \"=me.id\" }\n      name: text\n    actions:\n      a: { by: owner, set: { user: \"=me.id\" } }\n",
			[]string{`owner.is is me.profile for a ref to the person's profile; user is a user field (the RAK Kit user who made the row), so write is: me.id.`,
				`A user field is the person who made the row, filled by the engine; it takes no default.`,
				`user is the person who made the row, filled by the engine; nothing sets it`}},
		{mistakeApp + "  items:\n    fields: { name: text }\n    actions:\n      a: { by: owner, refused: \"No.\", set: { name: x } }\n",
			[]string{`refused is the sentence when the action's when does not hold, but it has no when`}},
		{mistakeApp + "  shops:\n    fields: { name: { type: text, required: true }, kind: { type: enum, values: [kirana, chemist], default: kirana } }\n" +
			"  items:\n    fields: { shop: { type: ref, to: shops, optional: true } }\n    actions:\n" +
			"      a:\n        by: owner\n        create: { shop: { into: shops, set: { kind: chemist } } }\n        set: { shop: \"=created.shp\" }\n" +
			"      b:\n        by: owner\n        create: { shop: { into: shops, set: { name: \"=created.shop.nme\" } } }\n        set: { shop: \"=created.shop\" }\n" +
			"      c: { by: owner, set: { shop: \"=created.shop\" } }\n" +
			"      d: { by: owner, create: { me: { into: customers, set: { name: x } } } }\n",
			[]string{`shops.name is required, and this create gives it no value: set it (set: { name: … }).`,
				`created.shp is no row this step makes before this set. Did you mean shop? It makes shop.`,
				`created.shop is a row this step makes, but it makes none before this set`,
				`shops has no field nme`,
				`customers is a profile, made at a person's first sign-in; a step makes none.`}},
		{"app: shop\nroles:\n  customer: { from: signed_in }\ncollections:\n  customers:\n    profile_of: users\n    fields: { name: text }\n",
			[]string{`customers is a profile, but no role makes it: give a signed_in role profile: customers.`}},
		{mistakeApp + "  items:\n    fields: { name: text }\n    limits: { per_owner: { max: 3, message: m } }\n",
			[]string{`per_owner limits the rows a person owns, but items has no owner.`}},
		{mistakeApp + "  orders:\n    fields: { note: text }\n    access: { list: anyone }\n  items:\n    fields: { order: { type: ref, to: orders } }\n    access: { via: order, list: anyone }\n",
			[]string{`Rows read via order take its access, and only the engine writes them; give list no access of its own.`}},
		{mistakeApp + "  orders:\n    fields: { note: text }\n    flows:\n      status:\n        initial: new\n        transitions:\n          close: { from: new, to: closed, by: owner, set: { status: closed } }\n",
			[]string{`status is a flow's state: a transition moves it, never a set.`}},
		{mistakeApp + "  orders:\n    fields: { note: text }\n    flows:\n      status:\n        initial: new\n        transitions:\n          close: { from: open, to: closed, by: owner }\n",
			[]string{`'open' is not a state of status: no transition goes there and the flow does not start there.`}},
		{mistakeApp + "  orders:\n    fields: { note: text }\n    flows:\n      status:\n        initial: new\n        transitions:\n          lapse: { from: new, to: closed, by: owner, after: 30m }\n          close:\n            to: closed\n            by:\n              system: { after: 1h }\n",
			[]string{`after is a timer: the engine takes the step, so it is by system alone`, `A timer waits in a state: say which with from.`}},
		{mistakeApp + "  orders:\n    fields: { note: text }\n    flows:\n      status:\n        initial: new\n        history: order_log\n        transitions:\n          close: { from: new, to: closed, by: owner }\n  order_log:\n    fields:\n      order: { type: ref, to: orders }\n",
			[]string{`order_log keeps the steps of status, so it has a status field (type: text).`}},
		{mistakeApp + "  orders:\n    fields: { note: text }\n    flows:\n      status:\n        initial: new\n        transitions:\n          cancel: { from: new, to: cancelled, by: owner }\n        on_enter:\n          cancelled:\n            - transition: { flow: payment, to: refund_due }\n      payment:\n        initial: due\n        transitions:\n          pay: { from: due, to: paid, by: owner }\n          refund_due: { from: paid, to: refund_due, by: owner }\n",
			[]string{`payment has no transition to 'refund_due' that system may take; give it one (by: system).`}},
		{mistakeApp + "  products:\n    fields: { name: text }\n  orders:\n    fields: { note: text }\n    checkout:\n      by: customer\n      lines: { into: lines, product: products }\n  lines:\n    fields:\n      order: { type: ref, to: orders }\n      product: { type: ref, to: products }\n",
			[]string{`lines holds lines, so it has a quantity field (type: int, min: 1).`}},
		{mistakeApp + "  orders:\n    fields: { note: text }\nreports:\n  r:\n    by: owner\n    scope: { orders: \"note != ''\" }\n    values:\n      n: \"order.filter(o, o.note != '').size()\"\n",
			[]string{`'order' is no collection. Did you mean orders?`, `orders is a collection, not a role.`}},
		{mistakeApp + "models: {}\n",
			[]string{`'models' is not a key an app.yaml takes.`}},
		{mistakeApp + "hooks:\n  place_order: hooks/place_order.ts\n",
			[]string{`Hooks are not built yet: say what place_order does in the app.yaml itself, and leave hooks empty.`}},
	} {
		got := strings.Join(problems(t, c.app), "\n")
		for _, says := range c.says {
			if !strings.Contains(got, says) {
				t.Errorf("the check does not say %q of\n%s\nit says:\n%s", says, c.app, got)
			}
			if !strings.Contains(format, says) {
				t.Errorf("FORMAT.md does not quote the check's %q", says)
			}
		}
	}
}

package core

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"sort"
	"strconv"
	"strings"

	"github.com/og-inframan/rak/engine/expr"
	"github.com/og-inframan/rak/engine/filter"
	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store"
)

// Checkout: a row (an order) made from a cart of products. Owner: the flows
// agent.
//
// In one transaction, as Sidhpura's Go code places an order:
//
//  1. the order's own fields, those a person may send (none a flow, an
//     action, the checkout's `set`, a sequence, a snapshot or the profile
//     sets), checked as a create's;
//  2. the lines, in the cart's order: the same product twice merged (where
//     it first appears), each capped at max_qty, the products locked in id
//     order (two checkouts never wait on each other), each one there, seen
//     by the person and of the order's shop, else the `unavailable`
//     sentence;
//  3. `require`, in order, each refusal the app's sentence: a 400 where
//     the rule reads only what was sent, a 409 where it reads what is
//     stored (checkout_status.go);
//  4. the stock: every short line named in the cart's order (`short_item`
//     into `short`), else taken;
//  5. `totals` in order, each reading the ones before; `set`; the
//     snapshots (an empty ref's copy is empty); the sequence code and the
//     random digits; each flow's initial state;
//  6. the order, its lines and each flow's first history row written, and
//     `answer`'s fields answered.

// checkoutLines are a checkout's lines collection and the fields it is read
// by.
type checkoutLines struct {
	into    *spec.Collection // the lines' collection (order_items)
	product *spec.Collection // the products' collection
	parent  string           // the line's ref to the order
	ref     string           // the line's ref to the product
	qty     string           // the line's quantity
	stock   string           // the product field the stock is kept in, "" for none
}

// checkoutLinesOf reads c's checkout's lines collection: a ref to c, one to
// the product and an int `quantity` (or `qty`).
func (e *Engine) checkoutLinesOf(c *spec.Collection, co *spec.Checkout) (*checkoutLines, error) {
	lf := &checkoutLines{into: e.App.Collection(co.Lines.Into), product: e.App.Collection(co.Lines.Product)}
	if lf.into == nil {
		return nil, fmt.Errorf("core: the checkout of %s puts its lines into %q, which is not a collection", c.Name, co.Lines.Into)
	}
	if lf.product == nil {
		return nil, fmt.Errorf("core: the checkout of %s reads products from %q, which is not a collection", c.Name, co.Lines.Product)
	}
	for _, f := range lf.into.Fields {
		switch {
		case f.Type == spec.TypeRef && f.To == c.Name && lf.parent == "":
			lf.parent = f.Name
		case f.Type == spec.TypeRef && f.To == lf.product.Name && lf.ref == "":
			lf.ref = f.Name
		case (f.Name == "quantity" || f.Name == "qty") && lf.qty == "":
			lf.qty = f.Name
		}
	}
	if lf.parent == "" || lf.ref == "" || lf.qty == "" {
		return nil, fmt.Errorf("core: %s needs a ref to %s, a ref to %s and a quantity, for the checkout", lf.into.Name, c.Name, lf.product.Name)
	}
	if co.Stock != nil && co.Stock.Field != "" {
		coll, field, ok := strings.Cut(co.Stock.Field, ".")
		if !ok {
			coll, field = lf.product.Name, co.Stock.Field
		}
		if coll != lf.product.Name || lf.product.Field(field) == nil {
			return nil, fmt.Errorf("core: the checkout's stock, %q, is not a field of %s", co.Stock.Field, lf.product.Name)
		}
		lf.stock = field
	}
	return lf, nil
}

// cartItem is one line of the cart as sent: the product as named and how
// many.
type cartItem struct {
	product string
	qty     int64
}

// parseCart is the cart's lines (in["items"]), each with a product and a
// whole quantity above 0, else the `invalid` sentence.
func parseCart(in Record, lf *checkoutLines, lines spec.Lines) ([]cartItem, error) {
	bad := flInvalid("items", flFirst(lines.Invalid, flMsgBadLine))
	var raw []any
	switch x := in["items"].(type) {
	case nil:
	case []any:
		raw = x
	case []map[string]any:
		for _, m := range x {
			raw = append(raw, m)
		}
	default:
		return nil, bad
	}
	out := make([]cartItem, 0, len(raw))
	for _, it := range raw {
		m, ok := it.(map[string]any)
		if !ok {
			return nil, bad
		}
		p := flPresent(m, lf.ref, "product")
		q, ok := flInt(flPresent(m, "qty", "quantity", lf.qty))
		if s := strings.TrimSpace(flString(p)); s == "" || !ok || q <= 0 {
			return nil, bad
		} else {
			out = append(out, cartItem{product: s, qty: q})
		}
	}
	return out, nil
}

func flPresent(m map[string]any, keys ...string) any {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			return v
		}
	}
	return nil
}

// cartLine is a line as the checkout reads it.
type cartLine struct {
	id   string    // the product's id
	ref  any       // what a ref to the product holds
	qty  int64     // how many, merged and capped
	p    store.Row // the product, locked
	left int64     // its stock before this order
}

// scope is the line as an expression reads it (`lines`, `items`, and a
// short line's sentence): the product as the line refers to it, the
// quantity, the snapshot fields and the stock left.
func (l *cartLine) scope(lf *checkoutLines, snapshot []string) map[string]any {
	m := map[string]any{"product": l.ref, "qty": l.qty, "quantity": l.qty, "qty_left": l.left}
	m[lf.qty] = l.qty
	for _, f := range snapshot {
		m[f] = l.p[f]
	}
	return m
}

// Checkout makes a row of coll from the cart and the fields in sends, as
// me, and answers its id and the checkout's `answer` fields.
func (e *Engine) Checkout(ctx context.Context, me Me, coll string, in Record) (Record, error) {
	c, err := e.flColl(coll)
	if err != nil {
		return nil, err
	}
	co := c.Checkout
	if co == nil {
		return nil, flNoSuch("checkout of " + coll)
	}
	role := ""
	for _, r := range co.By {
		if r != "system" && me.Has(r) {
			role = r
			break
		}
	}
	if role == "" {
		if me.User.ID == "" {
			return nil, flForbidden(flMsgSignIn)
		}
		return nil, flForbidden(flMsgNotAllowed)
	}
	if in == nil {
		in = Record{}
	}
	lf, err := e.checkoutLinesOf(c, co)
	if err != nil {
		return nil, e.Refused(err)
	}
	cart, err := parseCart(in, lf, co.Lines)
	if err != nil {
		// Before the order is read: its {pieces} read what was sent.
		if r, ok := err.(*Refusal); ok && co.Lines.Invalid != "" {
			r.Message = e.message(co.Lines.Invalid, e.newScope(ctx, nil, me, c, nil, in, 0), r.Message)
		}
		return nil, err
	}
	var out Record
	err = e.DB.Tx(ctx, func(tx store.Tx) error {
		var err error
		out, err = e.checkoutIn(ctx, tx, me, role, c, co, lf, cart, in)
		return err
	})
	if err != nil {
		return nil, e.Refused(err)
	}
	return out, nil
}

// checkoutIn is Checkout inside its transaction.
func (e *Engine) checkoutIn(ctx context.Context, tx store.Tx, me Me, role string, c *spec.Collection, co *spec.Checkout, lf *checkoutLines, cart []cartItem, in Record) (Record, error) {
	at := e.flNow()
	order, err := e.orderValues(ctx, tx, me, c, co, in)
	if err != nil {
		return nil, err
	}
	lines, err := e.readLines(ctx, tx, me, c, co, lf, order, cart)
	if err != nil {
		return nil, err
	}
	lineScopes := make([]any, len(lines))
	for i, l := range lines {
		lineScopes[i] = l.scope(lf, co.Lines.Snapshot)
	}
	over := map[string]any{"lines": lineScopes, "items": lineScopes}
	scope := func() expr.Scope { return flLayer(over, e.Scope(ctx, tx, me, c, order, in)) }

	for _, r := range co.Require {
		ok, err := e.Expr.Bool(r.Check, scope())
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, e.refusedBy(flRuleStatus(c, r.Check), r.Message, scope())
		}
	}
	if lf.stock != "" {
		if msg, err := e.shortStock(co.Stock, lines, lineScopes, scope()); err != nil {
			return nil, err
		} else if msg != "" {
			return nil, flConflict(msg)
		}
	}
	for _, t := range co.Totals {
		v, err := e.Expr.Value(t.Expr, scope())
		if err != nil {
			return nil, fmt.Errorf("core: the total %s: %w", t.Name, err)
		}
		f, ok := flFloat(v)
		if !ok {
			return nil, fmt.Errorf("core: the total %s is %v, not a number", t.Name, v)
		}
		over[t.Name] = flMoney(f) // the totals after it read it
		order[t.Name] = flMoney(f)
	}
	if len(co.Set) > 0 {
		vals, err := e.Assign(ctx, tx, me, c, co.Set, scope())
		if err != nil {
			return nil, err
		}
		for k, v := range flStoredRow(c, vals) {
			order[k] = v
		}
	}
	for _, f := range c.Fields {
		switch {
		case f.Snapshot != "":
			v, err := e.Expr.Value(f.Snapshot, scope())
			if err != nil {
				if !flEmptyRefIn(c, order, f.Snapshot) {
					return nil, fmt.Errorf("core: the copy into %s: %w", f.Name, err)
				}
				v = nil // a copy of an empty ref is empty
			}
			if v == nil {
				v = flEmptyOf(f)
			}
			order[f.Name] = flStored(f, v)
		case f.Type == spec.TypeSequence:
			start := f.Start
			if start == 0 {
				start = 1
			}
			n, err := tx.NextSequence(ctx, c.Name+"."+f.Name, start)
			if err != nil {
				return nil, err
			}
			order[f.Name] = f.Prefix + strconv.FormatInt(n, 10)
		case f.Type == spec.TypeRandomDigits:
			order[f.Name] = flDigits(f.Length)
		case f.Type == spec.TypeUser:
			order[f.Name] = me.User.ID // the person who placed it
		}
	}
	for _, fl := range c.Flows {
		v := fl.Initial.Literal
		if fl.Initial.IsExpr() {
			if v, err = e.Expr.Value(strings.TrimPrefix(fl.Initial.Expr, "="), scope()); err != nil {
				return nil, fmt.Errorf("core: the first state of %s: %w", fl.Name, err)
			}
		}
		order[fl.Name] = flString(v)
		order[fl.Name+"_since"] = at
	}

	saved, err := tx.Insert(ctx, c.Name, order)
	if err != nil {
		return nil, err
	}
	parent := flRefValue(c, saved)
	left := map[string]int64{} // a product's stock as each line takes from it
	for _, l := range lines {
		left[l.id] = l.left
	}
	for i, l := range lines {
		r := store.Row{lf.parent: parent, lf.ref: l.ref, lf.qty: l.qty, "created_at": flStamp(tx, i+1)}
		for _, f := range co.Lines.Snapshot {
			r[f] = l.p[f]
		}
		if _, err := tx.Insert(ctx, lf.into.Name, flFill(r, lf.into.Fields)); err != nil {
			return nil, err
		}
		if lf.stock != "" {
			left[l.id] -= l.qty
			if _, err := tx.Update(ctx, lf.product.Name, l.id, store.Row{lf.stock: left[l.id]}); err != nil {
				return nil, err
			}
		}
	}
	for _, fl := range c.Flows {
		if fl.History == "" {
			continue
		}
		if err := e.writeHistory(ctx, tx, c, saved, fl, flString(saved[fl.Name]), me, role, at, 0); err != nil {
			return nil, err
		}
	}
	out := Record{"id": saved["id"]}
	for _, k := range co.Answer {
		out[k] = saved[k]
	}
	return out, nil
}

// refusedBy is the refusal of a checkout's `require` rule (a 400 or a 409,
// checkout_status.go): its message, its {…} pieces filled.
func (e *Engine) refusedBy(status int, msg string, scope expr.Scope) error {
	if msg != "" {
		var err error
		if msg, err = e.Expr.Template(msg, scope); err != nil {
			return err
		}
	}
	if status == 400 {
		return Refuse(400, CodeInvalid, flFirst(msg, flMsgNotPossible))
	}
	return flConflict(flFirst(msg, flMsgNotPossible))
}

// checkoutSent says which of c's fields a person may send at checkout:
// none that a flow, an action or the checkout's `set` sets, none the
// engine makes (a sequence, random digits, a snapshot), no profile or
// owner ref, nothing readonly.
func checkoutSent(app *spec.App, c *spec.Collection, co *spec.Checkout) map[string]bool {
	engine := map[string]bool{}
	for _, fl := range c.Flows {
		for _, t := range fl.Transitions {
			for _, tm := range stepTermsOf(t) {
				for _, a := range tm.Set {
					engine[a.Field] = true
				}
			}
		}
	}
	for _, a := range c.Actions {
		for _, s := range a.Set {
			engine[s.Field] = true
		}
	}
	for _, a := range co.Set {
		engine[a.Field] = true
	}
	sent := map[string]bool{}
	for _, f := range c.Fields {
		if engine[f.Name] || f.Readonly || flEngineMade(f) || flProfileRef(app, c, f) {
			continue
		}
		sent[f.Name] = true
	}
	return sent
}

// flEngineMade is a field the engine fills at checkout itself.
func flEngineMade(f *spec.Field) bool {
	return f.Type == spec.TypeSequence || f.Type == spec.TypeRandomDigits || f.Type == spec.TypeUser || f.Snapshot != ""
}

// flProfileRef is a ref to the person's profile, or c's owner field: the
// engine fills it with me.profile. An owner field of type user is the
// person who placed it, made with the sequence (flEngineMade).
func flProfileRef(app *spec.App, c *spec.Collection, f *spec.Field) bool {
	if f.Type == spec.TypeUser {
		return false
	}
	if c.Owner != nil && c.Owner.Field == f.Name {
		return true
	}
	if f.Type != spec.TypeRef {
		return false
	}
	t := app.Collection(f.To)
	return t != nil && t.ProfileOf != ""
}

// orderValues are the new row's own fields: those a person may send,
// checked as a create's; the others' defaults; and the profile ref.
func (e *Engine) orderValues(ctx context.Context, tx store.Tx, me Me, c *spec.Collection, co *spec.Checkout, in Record) (store.Row, error) {
	sentOK := checkoutSent(e.App, c, co)
	var fields []*spec.Field // checked: those sent, and the others with a default
	for _, f := range c.Fields {
		if sentOK[f.Name] || (f.Default != nil && !flEngineMade(f) && !flProfileRef(e.App, c, f)) {
			fields = append(fields, f)
		}
	}
	sent := Record{}
	for k, v := range in {
		if sentOK[k] {
			sent[k] = v
		}
	}
	order, err := e.CheckInput(ctx, tx, me, c, fields, sent, true)
	if err != nil {
		return nil, flRefRefusal(c, sent, e.fieldSentence(err, fields, e.Scope(ctx, tx, me, c, rowOver(c, nil, sent), in)))
	}
	if order == nil {
		order = store.Row{}
	}
	for _, f := range c.Fields {
		if !flProfileRef(e.App, c, f) {
			continue
		}
		t := e.App.Collection(f.To)
		if me.Profile == "" || t == nil {
			order[f.Name] = nil
			continue
		}
		if len(t.Key) == 1 {
			p, err := tx.Get(ctx, t.Name, me.Profile)
			if err != nil {
				return nil, err
			}
			order[f.Name] = flRefValue(t, p)
		} else {
			order[f.Name] = me.Profile
		}
	}
	var rest []*spec.Field
	for _, f := range c.Fields {
		if !flEngineMade(f) {
			rest = append(rest, f)
		}
	}
	order = flFill(order, rest)
	if same := co.Lines.SameShop; same != "" && flEmpty(order[same]) {
		f := c.Field(same)
		msg := fmt.Sprintf(flMsgChooseFirst, same)
		if f != nil {
			msg = flFirst(f.RequiredMessage, f.Message, msg)
		}
		return nil, flInvalid(same, msg)
	}
	if err := e.orderRules(ctx, tx, me, c, order, in); err != nil {
		return nil, err
	}
	return order, nil
}

// orderRules are c's own rules on the new row, each refusal its message
// (400), as a create's are (crud's rules run on a stored row's updates).
func (e *Engine) orderRules(ctx context.Context, tx store.Tx, me Me, c *spec.Collection, order store.Row, in Record) error {
	if len(c.Rules) == 0 {
		return nil
	}
	scope := e.Scope(ctx, tx, me, c, order, in)
	for _, r := range c.Rules {
		ok, err := e.Expr.Bool(r.Check, scope)
		if err != nil {
			// A check that cannot be shown to hold does not hold, as a
			// create's rules.
			if e.Log != nil {
				e.Log.Warn("rule failed to run", "collection", c.Name, "check", r.Check, "error", err.Error())
			}
			ok = false
		}
		if !ok {
			msg, err := e.Expr.Template(flFirst(r.Message, flMsgNotPossible), scope)
			if err != nil {
				return err
			}
			return Refuse(400, CodeInvalid, msg)
		}
	}
	return nil
}

// readLines are the cart's lines, merged (a product's line where it first
// appears) and capped, in the cart's order; each product locked, in id
// order (two checkouts never wait on each other), and read: there, seen
// by me and of the order's shop, else the `unavailable` sentence.
func (e *Engine) readLines(ctx context.Context, tx store.Tx, me Me, c *spec.Collection, co *spec.Checkout, lf *checkoutLines, order store.Row, cart []cartItem) ([]*cartLine, error) {
	gone := flConflict(e.message(co.Lines.Unavailable, e.Scope(ctx, tx, me, c, order, nil), flMsgUnavailable))
	byID := map[string]*cartLine{}
	var lines []*cartLine
	for _, it := range cart {
		p, err := flTarget(ctx, tx, lf.product, it.product)
		if errors.Is(err, store.ErrNotFound) {
			return nil, gone
		}
		if err != nil {
			return nil, err
		}
		id := flString(p["id"])
		if l, ok := byID[id]; ok && co.Lines.MergeSame {
			l.qty += it.qty
			continue
		}
		l := &cartLine{id: id, ref: flRefValue(lf.product, p), qty: it.qty}
		byID[id] = l
		lines = append(lines, l)
	}
	for _, l := range lines {
		if co.Lines.MaxQty > 0 && l.qty > int64(co.Lines.MaxQty) {
			l.qty = int64(co.Lines.MaxQty)
		}
	}
	ids := make([]string, 0, len(byID))
	for id := range byID {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	if len(ids) > 0 {
		if err := tx.Lock(ctx, lf.product.Name, ids); err != nil {
			return nil, err
		}
	}
	read := map[string]store.Row{}
	for _, id := range ids {
		p, err := tx.Get(ctx, lf.product.Name, id)
		if errors.Is(err, store.ErrNotFound) {
			return nil, gone
		}
		if err != nil {
			return nil, err
		}
		_, ok, err := e.SeeAs(ctx, tx, me, lf.product, p, nil)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, gone
		}
		if same := co.Lines.SameShop; same != "" && flString(p[same]) != flString(order[same]) {
			return nil, gone
		}
		read[id] = p
	}
	for _, l := range lines {
		l.p = read[l.id]
		if lf.stock != "" {
			l.left, _ = flInt(l.p[lf.stock])
		}
	}
	return lines, nil
}

// shortStock is the sentence naming every line whose product has less in
// stock than it asks ("" where none is short): each line's `short_item`
// joined with "; " into `short`'s {list}. The total each product is asked
// for counts, where a cart keeps the same product apart.
func (e *Engine) shortStock(st *spec.Stock, lines []*cartLine, lineScopes []any, order expr.Scope) (string, error) {
	asked := map[string]int64{}
	for _, l := range lines {
		asked[l.id] += l.qty
	}
	var short []string
	named := map[string]bool{}
	for i, l := range lines {
		if l.left >= asked[l.id] || named[l.id] {
			continue
		}
		named[l.id] = true
		s, err := e.shortItem(st, l, lineScopes[i].(map[string]any), order)
		if err != nil {
			return "", err
		}
		short = append(short, s)
	}
	if len(short) == 0 {
		return "", nil
	}
	list := strings.Join(short, "; ")
	if st.Short == "" {
		return "Sorry, " + list + ". Please update your cart.", nil
	}
	return e.Expr.Template(st.Short, flLayer(map[string]any{"list": list}, order))
}

// shortItem is one short line's part of the list.
func (e *Engine) shortItem(st *spec.Stock, l *cartLine, line map[string]any, order expr.Scope) (string, error) {
	if st.ShortItem != "" {
		return e.Expr.Template(st.ShortItem, flLayer(line, order))
	}
	name := flString(line["name"])
	if l.left <= 0 {
		return name + " is out of stock", nil
	}
	return "only " + strconv.FormatInt(l.left, 10) + " of " + name + " left", nil
}

// releaseStock gives back to their products the stock the checkout took for
// row's lines, the products locked in id order.
func (e *Engine) releaseStock(ctx context.Context, tx store.Tx, c *spec.Collection, row store.Row) error {
	co := c.Checkout
	if co == nil || co.Stock == nil {
		return nil
	}
	lf, err := e.checkoutLinesOf(c, co)
	if err != nil {
		return err
	}
	if lf.stock == "" {
		return nil
	}
	lines, err := tx.Find(ctx, lf.into.Name, store.Query{Where: filter.EqOf(lf.parent, flRefValue(c, row))})
	if err != nil {
		return err
	}
	give := map[string]int64{}
	for _, l := range lines {
		q, ok := flInt(l[lf.qty])
		if flEmpty(l[lf.ref]) || !ok || q <= 0 {
			continue // its product was deleted
		}
		p, err := flTarget(ctx, tx, lf.product, l[lf.ref])
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		give[flString(p["id"])] += q
	}
	if len(give) == 0 {
		return nil
	}
	ids := make([]string, 0, len(give))
	for id := range give {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	if err := tx.Lock(ctx, lf.product.Name, ids); err != nil {
		return err
	}
	for _, id := range ids {
		p, err := tx.Get(ctx, lf.product.Name, id)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		left, _ := flInt(p[lf.stock])
		if _, err := tx.Update(ctx, lf.product.Name, id, store.Row{lf.stock: left + give[id]}); err != nil {
			return err
		}
	}
	return nil
}

// flDigits is n random digits (4 where n is 0), from crypto/rand.
func flDigits(n int) string {
	if n <= 0 {
		n = 4
	}
	var b strings.Builder
	ten := big.NewInt(10)
	for i := 0; i < n; i++ {
		d, err := rand.Int(rand.Reader, ten)
		if err != nil {
			panic(err) // crypto/rand does not fail
		}
		b.WriteByte(byte('0' + d.Int64()))
	}
	return b.String()
}

package core

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"

	"github.com/og-inframan/rak/engine/expr"
	"github.com/og-inframan/rak/engine/filter"
	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store"
)

// The operations a grant is for.
const (
	opList   = "list"
	opGet    = "get"
	opCreate = "create"
	opUpdate = "update"
	opDelete = "delete"
)

const (
	defaultLimit = 100
	maxLimit     = 200
)

var (
	errNotSignedIn = func() *Refusal { return Refuse(403, CodeForbidden, "Sign in first.") }
	errForbidden   = func() *Refusal { return Refuse(403, CodeForbidden, "You may not do that.") }
	errNotFound    = func() *Refusal { return Refuse(404, CodeNotFound, "That was not found.") }
)

// forbidden is the refusal of something me may not do at all.
func forbidden(me Me) *Refusal {
	if me.User.ID == "" && !me.Has("system") {
		return errNotSignedIn()
	}
	return errForbidden()
}

func (e *Engine) collection(name string) (*spec.Collection, error) {
	c := e.App.Collection(name)
	if c == nil {
		return nil, Refuse(404, CodeNotFound, "There is no "+lower(name)+".")
	}
	return c, nil
}

// grantsFor are the grants of op on c.
func grantsFor(c *spec.Collection, op string) spec.Grants {
	a := c.Access
	switch op {
	case opList:
		if len(a.List) == 0 && c.Singleton {
			return a.Get // a singleton is listed by whoever may get it
		}
		return a.List
	case opGet:
		return a.Get
	case opCreate:
		return a.Create
	case opUpdate:
		return a.Update
	case opDelete:
		return a.Delete
	}
	return nil
}

// roleHasProfile says whether role is a signed-in role with a profile:
// an owned collection's rows are its holders' own alone.
func (e *Engine) roleHasProfile(role string) bool {
	r := e.App.Role(role)
	return r != nil && r.From == "signed_in" && r.Profile != ""
}

// ownedThrough says whether c's rows are, through role, the person's own
// alone: c is owned, and role is a signed-in role with a profile (owner
// is: me.profile) or any signed-in role (owner is: me.id, the RAK Kit
// user who made the row).
func (e *Engine) ownedThrough(role string, c *spec.Collection) bool {
	if c.Owner == nil {
		return false
	}
	if c.Owner.Is == ownerIsUser {
		r := e.App.Role(role)
		return r != nil && r.From == "signed_in"
	}
	return e.roleHasProfile(role)
}

// ownerIsUser is an owner's `is` that names the RAK Kit user.
const ownerIsUser = "me.id"

// ownerOf is what c's owner field holds for me's own rows: me.profile, or
// me's RAK Kit user where the owner is me.id; "" for no one.
func ownerOf(me Me, c *spec.Collection) string {
	if c != nil && c.Owner != nil && c.Owner.Is == ownerIsUser {
		return me.User.ID
	}
	return me.Profile
}

// term is one role's grant, as a row filter.
type term struct {
	role   string
	grant  *spec.Grant
	owner  bool           // the row must be me's own
	filter *filter.Filter // nil where Where is not a row filter (read in memory)
}

// plan is who may see which rows of a collection for an operation.
type plan struct {
	none  bool           // no grant of me's holds: nobody
	where *filter.Filter // the rows, as a filter (all of them where post)
	post  bool           // terms are read row by row in memory
	terms []term
	coll  *spec.Collection
	via   *spec.Field // a via collection: rows whose parent is in parents
	keys  map[string]bool
}

// accessPlan is me's access to c for op. A via collection's rows are read
// with their parent, under the parent's get access.
func (e *Engine) accessPlan(ctx context.Context, tx store.Tx, me Me, c *spec.Collection, op string) (*plan, error) {
	p := &plan{coll: c}
	if me.Has("system") {
		p.where = filter.All()
		return p, nil
	}
	if c.Access.Via != "" {
		if op != opList && op != opGet {
			p.none = true
			return p, nil
		}
		f := c.Field(c.Access.Via)
		parent := e.App.Collection(f.To)
		pp, err := e.accessPlan(ctx, tx, me, parent, opGet)
		if err != nil || pp.none {
			return pp, err
		}
		if !pp.post && pp.where.Op == filter.True {
			p.where = filter.All()
			return p, nil
		}
		rows, err := e.findPlanned(ctx, tx, me, parent, pp, nil, nil, 0, 0)
		if err != nil {
			return nil, err
		}
		vals := make([]any, 0, len(rows))
		for _, r := range rows {
			vals = append(vals, storedKey(parent, r))
		}
		p.where = inOf(f.Name, vals)
		return p, nil
	}
	grants := grantsFor(c, op)
	consts := e.constScope(me, nil)
	for _, role := range me.Roles {
		g := grants[role]
		if g == nil {
			continue
		}
		t := term{role: role, grant: g, owner: e.ownedThrough(role, c)}
		var parts []*filter.Filter
		if g.Where != "" {
			f, err := e.Expr.Filter(c, g.Where, consts)
			switch {
			case errors.Is(err, expr.ErrNotSQL):
				p.post = true
			case err != nil:
				return nil, err
			default:
				parts = append(parts, f)
			}
		}
		if t.owner {
			parts = append(parts, filter.EqOf(c.Owner.Field, ownerOf(me, c)))
		}
		if !p.post || g.Where == "" {
			t.filter = filter.AndOf(parts...)
		}
		p.terms = append(p.terms, t)
	}
	if len(p.terms) == 0 {
		p.none = true
		return p, nil
	}
	if p.post {
		p.where = filter.All()
		return p, nil
	}
	var fs []*filter.Filter
	for _, t := range p.terms {
		fs = append(fs, t.filter)
	}
	p.where = filter.OrOf(fs...)
	return p, nil
}

func inOf(field string, vals []any) *filter.Filter {
	if len(vals) == 0 {
		return filter.None()
	}
	return &filter.Filter{Op: filter.In, Field: field, Values: vals}
}

// viaOne is the plan of a via collection's list asked for one parent
// (?order=<id>): that parent's get access alone, not every parent the
// person may see. nil where the list is not that.
func (e *Engine) viaOne(ctx context.Context, tx store.Tx, me Me, c *spec.Collection, q ListQuery) (*plan, error) {
	if c.Access.Via == "" || me.Has("system") {
		return nil, nil
	}
	v, ok := q.Eq[c.Access.Via]
	if !ok {
		return nil, nil
	}
	f := c.Field(c.Access.Via)
	parent := e.App.Collection(f.To)
	key, _ := toString(v)
	p := &plan{coll: c, where: filter.All()}
	prow, err := e.rowByStored(ctx, tx, parent, strings.TrimSpace(key))
	if err != nil {
		return nil, err
	}
	if prow == nil {
		p.where = filter.None()
		return p, nil
	}
	if _, ok, err := e.seeAs(ctx, tx, me, parent, prow, nil); err != nil {
		return nil, err
	} else if !ok {
		p.where = filter.None() // a parent they may not see has no rows for them
	}
	return p, nil
}

// holds says, for a plan read in memory, whether row is one of its rows.
func (e *Engine) holds(ctx context.Context, tx store.Tx, me Me, p *plan, row store.Row) (bool, error) {
	if !p.post {
		return true, nil // the store read it by p.where
	}
	for _, t := range p.terms {
		ok, err := e.termHolds(ctx, tx, me, p.coll, t.grant, t.owner, row)
		if err != nil || ok {
			return ok, err
		}
	}
	return false, nil
}

// termHolds says whether a grant holds for row (read in memory).
func (e *Engine) termHolds(ctx context.Context, tx store.Tx, me Me, c *spec.Collection, g *spec.Grant, owner bool, row store.Row) (bool, error) {
	if owner && (ownerOf(me, c) == "" || fmt.Sprint(row[c.Owner.Field]) != ownerOf(me, c)) {
		return false, nil
	}
	if g.Where == "" {
		return true, nil
	}
	ok, err := e.Expr.Bool(g.Where, e.newScope(ctx, tx, me, c, row, nil, refDepth))
	if err != nil {
		e.logf(slog.LevelWarn, "a grant's where failed to run", "collection", c.Name, "where", g.Where, "error", err)
		return false, nil
	}
	return ok, nil
}

// roleHolds says whether role's grant of op holds for row.
func (e *Engine) roleHolds(ctx context.Context, tx store.Tx, me Me, c *spec.Collection, op, role string, row store.Row) (*spec.Grant, bool, error) {
	if role == "system" && me.Has("system") {
		return &spec.Grant{}, true, nil
	}
	if !me.Has(role) {
		return nil, false, nil
	}
	g := grantsFor(c, op)[role]
	if g == nil {
		return nil, false, nil
	}
	ok, err := e.termHolds(ctx, tx, me, c, g, e.ownedThrough(role, c), row)
	return g, ok, err
}

// seeAs is SeeAs: see helpers.go.
func (e *Engine) seeAs(ctx context.Context, tx store.Tx, me Me, c *spec.Collection, row store.Row, roles []string) (string, bool, error) {
	if roles == nil {
		roles = me.Roles
	}
	if c.Access.Via != "" {
		f := c.Field(c.Access.Via)
		if f == nil {
			return "", false, nil
		}
		parent := e.App.Collection(f.To)
		key, _ := toString(row[f.Name])
		if parent == nil || key == "" {
			return "", false, nil
		}
		prow, err := e.rowByStored(ctx, tx, parent, key)
		if err != nil || prow == nil {
			return "", false, err
		}
		return e.seeAs(ctx, tx, me, parent, prow, roles)
	}
	for _, role := range roles {
		_, ok, err := e.roleHolds(ctx, tx, me, c, opGet, role, row)
		if err != nil {
			return "", false, err
		}
		if ok {
			return role, true, nil
		}
	}
	return "", false, nil
}

// locate is the row of c that idOrKey names, whoever may see it: its id,
// its single-field key, a By of a get grant me holds, the person's own row
// of a collection keyed by its owner and one field more, by that field,
// or a singleton's one row. nil where there is none.
func (e *Engine) locate(ctx context.Context, tx store.Tx, me Me, c *spec.Collection, idOrKey string) (store.Row, error) {
	idOrKey = strings.TrimSpace(idOrKey)
	get := func(field string, v any) (store.Row, error) {
		var r store.Row
		var err error
		if field == "id" {
			r, err = tx.Get(ctx, c.Name, v.(string))
		} else {
			r, err = tx.GetBy(ctx, c.Name, field, v)
		}
		if err == store.ErrNotFound {
			return nil, nil
		}
		return r, err
	}
	if idOrKey != "" {
		if r, err := get("id", idOrKey); r != nil || err != nil {
			return r, err
		}
		if len(c.Key) == 1 && c.Key[0] != "id" {
			if r, err := get(c.Key[0], keyValue(c, c.Key[0], idOrKey)); r != nil || err != nil {
				return r, err
			}
		}
		seen := map[string]bool{}
		for _, role := range me.Roles {
			g := c.Access.Get[role]
			if g == nil || g.By == "" || seen[g.By] {
				continue
			}
			seen[g.By] = true
			for _, v := range []string{idOrKey, strings.ToUpper(idOrKey), strings.ToLower(idOrKey)} {
				if r, err := get(g.By, keyValue(c, g.By, v)); r != nil || err != nil {
					return r, err
				}
			}
		}
	}
	if r, err := e.ownKeyed(ctx, tx, me, c, idOrKey); r != nil || err != nil {
		return r, err
	}
	if c.Singleton {
		rows, err := tx.Find(ctx, c.Name, store.Query{Limit: 1})
		if err != nil || len(rows) == 0 {
			return nil, err
		}
		return rows[0], nil
	}
	return nil, nil
}

// ownKeyed is a person's own row of a collection keyed by its owner and one
// field more (a wishlist's customer and product), named by that field:
// the wishlist row of a product is named by the product.
func (e *Engine) ownKeyed(ctx context.Context, tx store.Tx, me Me, c *spec.Collection, v string) (store.Row, error) {
	own := ownerOf(me, c)
	if len(c.Key) != 2 || c.Owner == nil || own == "" || v == "" {
		return nil, nil
	}
	other := c.Key[0]
	if other == c.Owner.Field {
		other = c.Key[1]
	} else if c.Key[1] != c.Owner.Field {
		return nil, nil
	}
	f := c.Field(other)
	if f == nil {
		return nil, nil
	}
	var val any = keyValue(c, other, v)
	if f.Type == spec.TypeRef {
		to := e.App.Collection(f.To)
		if to == nil {
			return nil, nil
		}
		row, err := e.rowByStored(ctx, tx, to, v)
		if err != nil || row == nil {
			return nil, err
		}
		val = storedKey(to, row)
	}
	rows, err := tx.Find(ctx, c.Name, store.Query{Where: filter.AndOf(filter.EqOf(c.Owner.Field, own), filter.EqOf(other, val)), Limit: 1})
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return rows[0], nil
}

// find is Find: see helpers.go.
func (e *Engine) find(ctx context.Context, tx store.Tx, me Me, c *spec.Collection, idOrKey string) (store.Row, error) {
	row, err := e.locate(ctx, tx, me, c, idOrKey)
	if err != nil {
		return nil, e.Refused(err)
	}
	if row == nil {
		return nil, errNotFound()
	}
	if _, ok, err := e.seeAs(ctx, tx, me, c, row, nil); err != nil {
		return nil, e.Refused(err)
	} else if !ok {
		return nil, errNotFound()
	}
	return row, nil
}

// --- List -------------------------------------------------------------------

// List is the rows of a collection the person may list: their grants'
// rows, by a named filter, field values and a search, in order, a page at
// a time.
func (e *Engine) List(ctx context.Context, me Me, coll string, q ListQuery) (Page, error) {
	c, err := e.collection(coll)
	if err != nil {
		return Page{}, err
	}
	var page Page
	err = e.DB.Tx(ctx, func(tx store.Tx) error {
		var err error
		page, err = e.list(ctx, tx, me, c, q)
		return err
	})
	if err != nil {
		return Page{}, e.Refused(err)
	}
	return page, nil
}

func (e *Engine) list(ctx context.Context, tx store.Tx, me Me, c *spec.Collection, q ListQuery) (Page, error) {
	p, err := e.viaOne(ctx, tx, me, c, q)
	if err == nil && p == nil {
		p, err = e.accessPlan(ctx, tx, me, c, opList)
	}
	if err != nil {
		return Page{}, err
	}
	if p.none {
		return Page{}, forbidden(me)
	}
	var where []*filter.Filter
	var post []func(store.Row) (bool, error)

	if q.Filter != "" {
		nf := namedFilter(c, q.Filter)
		if nf == nil {
			return Page{}, Refuse(400, CodeInvalid, "There is no filter "+q.Filter+".")
		}
		f, err := e.Expr.Filter(c, nf.Expr, e.constScope(me, nil))
		switch {
		case errors.Is(err, expr.ErrNotSQL):
			post = append(post, func(r store.Row) (bool, error) {
				return e.Expr.Bool(nf.Expr, e.newScope(ctx, tx, me, c, r, nil, refDepth))
			})
		case err != nil:
			return Page{}, err
		default:
			where = append(where, f)
		}
	}
	for _, name := range sortedKeys(q.Eq) {
		f, err := e.eqFilter(ctx, tx, me, c, name, q.Eq[name])
		if err != nil {
			return Page{}, err
		}
		where = append(where, f)
	}
	if s := strings.TrimSpace(q.Search); s != "" {
		words := strings.Fields(strings.ToLower(s))
		post = append(post, func(r store.Row) (bool, error) { return searchHolds(c, r, words), nil })
	}

	grant := firstGrant(me, grantsFor(c, opList))
	keys := q.Order
	if len(keys) == 0 && grant != nil && len(grant.Order) > 0 {
		keys = grant.Order
	}
	if len(keys) == 0 {
		keys = c.Order
	}
	order, err := e.orderOf(c, keys)
	if err != nil {
		return Page{}, Refuse(400, CodeInvalid, err.Error())
	}
	limit := q.Limit
	most := maxLimit
	if g := grantLimit(me, grantsFor(c, opList)); g > 0 && g < most {
		most = g
	}
	if limit <= 0 {
		limit = defaultLimit
		if grant != nil && grant.Limit > 0 {
			limit = grant.Limit
		}
	}
	if limit > most {
		limit = most
	}
	offset, err := decodeCursor(q.After)
	if err != nil {
		return Page{}, err
	}

	all := filter.AndOf(append([]*filter.Filter{p.where}, where...)...)
	var rows []store.Row
	if !p.post && len(post) == 0 {
		rows, err = tx.Find(ctx, c.Name, store.Query{Where: all, Order: order, Limit: limit + 1, Offset: offset})
		if err != nil {
			return Page{}, err
		}
	} else {
		read, err := tx.Find(ctx, c.Name, store.Query{Where: all, Order: order})
		if err != nil {
			return Page{}, err
		}
		kept := 0
	rows:
		for _, r := range read {
			ok, err := e.holds(ctx, tx, me, p, r)
			if err != nil {
				return Page{}, err
			}
			if !ok {
				continue
			}
			for _, fn := range post {
				ok, err := fn(r)
				if err != nil {
					return Page{}, err
				}
				if !ok {
					continue rows
				}
			}
			kept++
			if kept > offset {
				rows = append(rows, r)
				if len(rows) > limit {
					break
				}
			}
		}
	}
	page := Page{Items: []Record{}}
	if len(rows) > limit {
		rows = rows[:limit]
		page.Next = encodeCursor(offset + limit)
	}
	items, err := e.answerRows(ctx, tx, me, c, rows, true)
	if err != nil {
		return Page{}, err
	}
	page.Items = items
	return page, nil
}

func namedFilter(c *spec.Collection, name string) *spec.NamedExpr {
	for _, f := range c.Filters {
		if f.Name == name {
			return f
		}
	}
	return nil
}

// firstGrant is the grant of me's first role that has one.
func firstGrant(me Me, gs spec.Grants) *spec.Grant {
	for _, r := range me.Roles {
		if g := gs[r]; g != nil {
			return g
		}
	}
	return nil
}

// grantLimit is the most rows a list of me's grants may answer: the
// largest of their limits, 0 where one of them has none.
func grantLimit(me Me, gs spec.Grants) int {
	most := -1
	for _, r := range me.Roles {
		g := gs[r]
		if g == nil {
			continue
		}
		if g.Limit == 0 {
			return 0
		}
		if g.Limit > most {
			most = g.Limit
		}
	}
	if most < 0 {
		return 0
	}
	return most
}

// eqFilter is ?field=value: value read as the field stores it.
func (e *Engine) eqFilter(ctx context.Context, tx store.Tx, me Me, c *spec.Collection, name string, v any) (*filter.Filter, error) {
	f := c.Field(name)
	if f == nil {
		if !isColumn(c, name) || name == "user" {
			return nil, Refuse(400, CodeInvalid, "There is no "+lower(name)+" to choose by.")
		}
		if s, ok := v.(string); ok && (name == "created_at" || name == "updated_at" || strings.HasSuffix(name, "_since")) {
			if t, ok := toTime(s); ok {
				return filter.EqOf(name, t), nil
			}
		}
		return filter.EqOf(name, v), nil
	}
	if f.Type == spec.TypeRandomDigits {
		return nil, Refuse(400, CodeInvalid, "There is no "+lower(name)+" to choose by.")
	}
	if v == nil {
		return &filter.Filter{Op: filter.IsNull, Field: name}, nil
	}
	if s, ok := v.(string); ok && (s == "" || s == "null") && (f.Type == spec.TypeRef || f.Optional || f.Type == spec.TypeTimestamp) {
		return &filter.Filter{Op: filter.IsNull, Field: name}, nil
	}
	if f.Type == spec.TypeRef {
		s, _ := toString(v)
		got, err := e.resolveRef(ctx, tx, me, &spec.Field{Name: f.Name, Type: f.Type, To: f.To, By: f.By}, s)
		if err != nil {
			var r *Refusal
			if errors.As(err, &r) {
				return filter.EqOf(name, s), nil // names nothing: no row has it
			}
			return nil, err
		}
		return filter.EqOf(name, got), nil
	}
	switch f.Type {
	case spec.TypeInt:
		n, ok := toInt(v)
		if !ok {
			return nil, Refuse(400, CodeInvalid, label(name)+" must be a whole number.")
		}
		return filter.EqOf(name, n), nil
	case spec.TypeMoney:
		x, ok := toFloat(v)
		if !ok {
			return nil, Refuse(400, CodeInvalid, label(name)+" must be an amount.")
		}
		return filter.EqOf(name, round2(x)), nil
	case spec.TypeBool:
		b, ok := toBool(v)
		if !ok {
			return nil, Refuse(400, CodeInvalid, label(name)+" must be true or false.")
		}
		return filter.EqOf(name, b), nil
	case spec.TypeTimestamp:
		t, ok := toTime(v)
		if !ok {
			return nil, Refuse(400, CodeInvalid, label(name)+" must be a date and time.")
		}
		return filter.EqOf(name, t), nil
	}
	s, _ := toString(v)
	return filter.EqOf(name, keyValue(c, name, s)), nil
}

// searchHolds says whether every word is in one of the row's text fields.
func searchHolds(c *spec.Collection, r store.Row, words []string) bool {
	var text []string
	for _, f := range c.Fields {
		if !textual(f.Type) || f.Type == spec.TypeRandomDigits || f.Type == spec.TypePhoto || f.Type == spec.TypeUser {
			continue
		}
		if s, ok := r[f.Name].(string); ok && s != "" {
			text = append(text, strings.ToLower(s))
		}
	}
	all := strings.Join(text, " \x00 ")
	for _, w := range words {
		if !strings.Contains(all, w) {
			return false
		}
	}
	return true
}

func encodeCursor(offset int) string {
	return base64.RawURLEncoding.EncodeToString([]byte("o:" + strconv.Itoa(offset)))
}

func decodeCursor(s string) (int, error) {
	if s == "" {
		return 0, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err == nil && strings.HasPrefix(string(b), "o:") {
		if n, err := strconv.Atoi(string(b[2:])); err == nil && n >= 0 {
			return n, nil
		}
	}
	return 0, Refuse(400, CodeInvalid, "That page is not one of this list's.")
}

// orderOf is an order's keys as the store reads them ("-created_at"). Ids
// are uuids, so an order by id is creation order: id is read as
// created_at, then id. No keys is creation order.
func (e *Engine) orderOf(c *spec.Collection, keys []string) ([]store.Order, error) {
	var out []store.Order
	for _, k := range keys {
		k = strings.TrimSpace(k)
		desc := strings.HasPrefix(k, "-")
		name := strings.TrimPrefix(strings.TrimPrefix(k, "-"), "+")
		if name == "" {
			continue
		}
		if c.Field(name) == nil && !isColumn(c, name) {
			return nil, fmt.Errorf("A list of %s cannot be sorted by %s.", lower(c.Name), lower(name))
		}
		if name == "id" {
			// Ids are random: an order by id is creation order, whose
			// ties (rows written in one transaction) the store breaks by
			// the order they were inserted in.
			out = append(out, store.Order{Field: "created_at", Desc: desc})
			continue
		}
		out = append(out, store.Order{Field: name, Desc: desc})
	}
	if len(out) == 0 {
		out = []store.Order{{Field: "created_at"}}
	}
	return out, nil
}

// findPlanned is the rows of c a plan holds, with more filters.
func (e *Engine) findPlanned(ctx context.Context, tx store.Tx, me Me, c *spec.Collection, p *plan, more *filter.Filter, order []store.Order, limit, offset int) ([]store.Row, error) {
	where := filter.AndOf(p.where, more)
	if !p.post {
		return tx.Find(ctx, c.Name, store.Query{Where: where, Order: order, Limit: limit, Offset: offset})
	}
	rows, err := tx.Find(ctx, c.Name, store.Query{Where: where, Order: order})
	if err != nil {
		return nil, err
	}
	var out []store.Row
	for _, r := range rows {
		ok, err := e.holds(ctx, tx, me, p, r)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, r)
		}
	}
	if offset > 0 {
		if offset >= len(out) {
			return nil, nil
		}
		out = out[offset:]
	}
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// --- Get --------------------------------------------------------------------

// Get is the row named, as the person may see it.
func (e *Engine) Get(ctx context.Context, me Me, coll, idOrKey string) (Record, error) {
	c, err := e.collection(coll)
	if err != nil {
		return nil, err
	}
	var rec Record
	err = e.DB.Tx(ctx, func(tx store.Tx) error {
		row, err := e.find(ctx, tx, me, c, idOrKey)
		if err != nil {
			return err
		}
		rec, err = e.answer(ctx, tx, me, c, row)
		return err
	})
	if err != nil {
		return nil, e.Refused(err)
	}
	return rec, nil
}

// --- Create -----------------------------------------------------------------

// Create makes a row from what was sent, under a create grant.
func (e *Engine) Create(ctx context.Context, me Me, coll string, in Record) (Record, error) {
	c, err := e.collection(coll)
	if err != nil {
		return nil, err
	}
	var rec Record
	err = e.DB.Tx(ctx, func(tx store.Tx) error {
		row, err := e.create(ctx, tx, me, c, in, false)
		if err != nil {
			return err
		}
		rec, err = e.answer(ctx, tx, me, c, row)
		return err
	})
	if err != nil {
		return nil, e.Refused(err)
	}
	return rec, nil
}

// create makes a row of c in tx: access (unless seeding), the field
// checks, the owner, flows' first states, keep_when, rules, unique values,
// limits and the flagged row.
func (e *Engine) create(ctx context.Context, tx store.Tx, me Me, c *spec.Collection, in Record, seeding bool) (store.Row, error) {
	var grants []*spec.Grant
	var terms []term
	if !seeding && !me.Has("system") {
		if c.Access.Via != "" {
			return nil, errForbidden()
		}
		gs := grantsFor(c, opCreate)
		for _, role := range me.Roles {
			if g := gs[role]; g != nil {
				grants = append(grants, g)
				terms = append(terms, term{role: role, grant: g, owner: e.ownedThrough(role, c)})
			}
		}
		if len(grants) == 0 {
			return nil, forbidden(me)
		}
	}
	if c.Singleton {
		n, err := tx.Count(ctx, c.Name, nil)
		if err != nil {
			return nil, err
		}
		if n > 0 {
			return nil, Refuse(409, CodeConflict, "There is one "+lower(c.Name)+" already: change it instead.")
		}
	}
	if c.Owner != nil && c.Owner.Is != ownerIsUser && me.Profile != "" {
		// One request at a time per person: limits and the flag count rows.
		if to := e.App.Collection(c.Field(c.Owner.Field).To); to != nil {
			if err := tx.Lock(ctx, to.Name, []string{me.Profile}); err != nil {
				return nil, err
			}
		}
	}
	if c.Owner != nil && c.Owner.Is == ownerIsUser && me.User.ID != "" &&
		(c.Limits != nil && c.Limits.PerOwner != nil || len(flagFields(c)) > 0) {
		// The same, for rows owned by the RAK Kit user: no row to lock, so
		// a lock of the person's own for the transaction.
		if err := waitLock(ctx, tx, userLockKey(c.Name, me.User.ID)); err != nil {
			return nil, err
		}
	}
	row, err := e.checkInput(ctx, tx, me, c, c.Fields, in, true)
	if err != nil {
		return nil, e.fieldSentence(err, c.Fields, e.sentenceScope(ctx, tx, me, c, rowOver(c, nil, in), in))
	}
	if seeding {
		for _, fl := range c.Flows {
			if v, ok := in[fl.Name]; ok {
				row[fl.Name] = v
			}
		}
	}
	if err := e.initialStates(ctx, tx, me, c, row); err != nil {
		return nil, err
	}
	if c.ProfileOf != "" && me.User.ID != "" && !seeding {
		row["user"] = me.User.ID
	}
	if _, err := e.keepWhen(ctx, tx, me, c, row); err != nil {
		return nil, err
	}
	role := "system" // the role the row is made through, for its history
	if len(terms) > 0 {
		ok := false
		for _, t := range terms {
			held, err := e.termHolds(ctx, tx, me, c, t.grant, t.owner, row)
			if err != nil {
				return nil, err
			}
			if held {
				ok = true
				role = t.role
				break
			}
		}
		if !ok {
			return nil, errForbidden()
		}
	}
	if err := e.rules(ctx, tx, me, c, row); err != nil {
		return nil, err
	}
	if len(c.Key) > 1 {
		var fs []*filter.Filter
		for _, k := range c.Key {
			fs = append(fs, filter.EqOf(k, row[k]))
		}
		same, err := tx.Find(ctx, c.Name, store.Query{Where: filter.AndOf(fs...), Limit: 1})
		if err != nil {
			return nil, err
		}
		if len(same) > 0 {
			// The row with that key is the row asked for (a wishlist's row of
			// a product), where it is the person's own or they may see it;
			// anyone else's is a key taken, never answered (a stylist's slot
			// another booked).
			if seeding || me.Has("system") {
				return same[0], nil
			}
			if own := ownerOf(me, c); c.Owner != nil && own != "" && same[0][c.Owner.Field] == own {
				return same[0], nil // their own
			}
			if _, ok, err := e.seeAs(ctx, tx, me, c, same[0], nil); err != nil {
				return nil, err
			} else if ok {
				return same[0], nil
			}
			return nil, uniqueRefusal(c, strings.Join(c.Key, ","))
		}
	}
	if err := e.checkUnique(ctx, tx, c, row, "", nil); err != nil {
		return nil, e.fieldSentence(err, c.Fields, e.sentenceScope(ctx, tx, me, c, row, in))
	}
	if err := e.checkLimits(ctx, tx, me, c, row); err != nil {
		return nil, err
	}
	if err := e.flagBefore(ctx, tx, c, row); err != nil {
		return nil, err
	}
	stored, err := tx.Insert(ctx, c.Name, row)
	if err != nil {
		return nil, e.fieldSentence(e.Refused(err), c.Fields, e.sentenceScope(ctx, tx, me, c, row, in))
	}
	if err := e.flagAfter(ctx, tx, c, stored, nil); err != nil {
		return nil, err
	}
	if err := e.historyRows(ctx, tx, me, role, c, stored); err != nil {
		return nil, err
	}
	return stored, nil
}

// initialStates puts each flow of a new row in its first state.
func (e *Engine) initialStates(ctx context.Context, tx store.Tx, me Me, c *spec.Collection, row store.Row) error {
	for _, fl := range c.Flows {
		if _, ok := row[fl.Name]; !ok {
			var v any = fl.Initial.Literal
			if fl.Initial.IsExpr() {
				var err error
				v, err = e.Expr.Value(exprSource(fl.Initial.Expr), e.newScope(ctx, tx, me, c, row, nil, refDepth))
				if err != nil {
					return err
				}
			}
			s, _ := toString(v)
			row[fl.Name] = s
		}
		row[fl.Name+"_since"] = e.Clock().UTC()
	}
	return nil
}

// historyRows writes each flow's first history row for a new row, as a
// step does (flows' writeHistory): who made it, through which role.
func (e *Engine) historyRows(ctx context.Context, tx store.Tx, me Me, role string, c *spec.Collection, row store.Row) error {
	at := e.Clock().UTC()
	for _, fl := range c.Flows {
		if fl.History == "" || e.App.Collection(fl.History) == nil {
			continue
		}
		state, _ := row[fl.Name].(string)
		if err := e.writeHistory(ctx, tx, c, row, fl, state, me, role, at, 0); err != nil {
			return err
		}
	}
	return nil
}

// --- Update -----------------------------------------------------------------

// Update changes the row named, under an update grant: the fields the
// grant allows, the others keeping their values.
func (e *Engine) Update(ctx context.Context, me Me, coll, id string, in Record) (Record, error) {
	c, err := e.collection(coll)
	if err != nil {
		return nil, err
	}
	var rec Record
	err = e.DB.Tx(ctx, func(tx store.Tx) error {
		row, err := e.update(ctx, tx, me, c, id, in)
		if err != nil {
			return err
		}
		rec, err = e.answer(ctx, tx, me, c, row)
		return err
	})
	if err != nil {
		return nil, e.Refused(err)
	}
	return rec, nil
}

// writable is the update or delete grants of me's roles that hold for row,
// in me's order; a 404 where me may not see the row, a 403 where me may.
func (e *Engine) writable(ctx context.Context, tx store.Tx, me Me, c *spec.Collection, op string, row store.Row) ([]*spec.Grant, []string, error) {
	if me.Has("system") {
		return []*spec.Grant{{}}, []string{"system"}, nil
	}
	gs, roles, err := e.writeGrants(ctx, tx, me, c, op, row)
	if err != nil {
		return nil, nil, err
	}
	if len(gs) > 0 {
		return gs, roles, nil
	}
	if _, ok, err := e.seeAs(ctx, tx, me, c, row, nil); err != nil {
		return nil, nil, err
	} else if ok {
		return nil, nil, errForbidden()
	}
	return nil, nil, errNotFound()
}

// writeGrants are the update or delete grants of me's roles that hold for
// row, in me's order, and their roles: none for a via collection's row,
// which only the engine writes. writable refuses where there are none; a
// row's _can says whether there are any.
func (e *Engine) writeGrants(ctx context.Context, tx store.Tx, me Me, c *spec.Collection, op string, row store.Row) ([]*spec.Grant, []string, error) {
	if c.Access.Via != "" {
		return nil, nil, nil
	}
	var gs []*spec.Grant
	var roles []string
	for _, role := range me.Roles {
		g, ok, err := e.roleHolds(ctx, tx, me, c, op, role, row)
		if err != nil {
			return nil, nil, err
		}
		if ok {
			gs = append(gs, g)
			roles = append(roles, role)
		}
	}
	return gs, roles, nil
}

func (e *Engine) update(ctx context.Context, tx store.Tx, me Me, c *spec.Collection, id string, in Record) (store.Row, error) {
	row, err := e.locate(ctx, tx, me, c, id)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, errNotFound()
	}
	rid := row["id"].(string)
	if err := tx.Lock(ctx, c.Name, []string{rid}); err != nil {
		return nil, err
	}
	if row, err = tx.Get(ctx, c.Name, rid); err != nil {
		return nil, err
	}
	grants, roles, err := e.writable(ctx, tx, me, c, opUpdate, row)
	if err != nil {
		return nil, err
	}
	// The fields the grants allow: the others keep their values.
	var allowed map[string]bool
	for _, g := range grants {
		if len(g.Fields) == 0 {
			allowed = nil
			break
		}
		if allowed == nil {
			allowed = map[string]bool{}
		}
		for _, f := range g.Fields {
			allowed[f] = true
		}
	}
	sent := Record{}
	for k, v := range in {
		f := c.Field(k)
		if f == nil || f.Readonly || engineSet(c, f) {
			continue
		}
		if allowed != nil && !allowed[k] {
			continue
		}
		sent[k] = v
	}
	if len(sent) == 0 && c.Empty {
		// Nothing it may change, where the collection refuses that.
		return nil, e.emptyRefusal(c, "", e.newScope(ctx, tx, me, c, row, in, refDepth))
	}
	set, err := e.checkInput(ctx, tx, me, c, c.Fields, sent, false)
	if err != nil {
		return nil, e.fieldSentence(err, c.Fields, e.sentenceScope(ctx, tx, me, c, rowOver(c, row, sent), in))
	}
	// The row must stay one the grants hold for (a shopkeeper's product
	// does not move to another shop).
	if !me.Has("system") {
		merged := cloneRow(row)
		for k, v := range set {
			merged[k] = v
		}
		ok := false
		for _, role := range roles {
			if _, held, err := e.roleHolds(ctx, tx, me, c, opUpdate, role, merged); err != nil {
				return nil, err
			} else if held {
				ok = true
				break
			}
		}
		if !ok {
			return nil, errForbidden()
		}
	}
	return e.save(ctx, tx, me, c, row, set)
}

// --- Delete -----------------------------------------------------------------

// Delete deletes the row named, under a delete grant: rows that refer to
// it are deleted with it, emptied or keep it from going, as their refs say.
func (e *Engine) Delete(ctx context.Context, me Me, coll, id string) error {
	c, err := e.collection(coll)
	if err != nil {
		return err
	}
	err = e.DB.Tx(ctx, func(tx store.Tx) error {
		row, err := e.locate(ctx, tx, me, c, id)
		if err != nil {
			return err
		}
		if row == nil {
			return errNotFound()
		}
		if _, _, err := e.writable(ctx, tx, me, c, opDelete, row); err != nil {
			return err
		}
		return e.deleteRow(ctx, tx, c, row, 0)
	})
	return e.Refused(err)
}

// deleteRow deletes row and what its referrers' on_delete says.
func (e *Engine) deleteRow(ctx context.Context, tx store.Tx, c *spec.Collection, row store.Row, depth int) error {
	if depth > 16 {
		return fmt.Errorf("core: deleting %s goes deeper than 16 collections", c.Name)
	}
	id := row["id"].(string)
	key := storedKey(c, row)
	for _, other := range e.App.Collections {
		for _, f := range other.Fields {
			if f.Type != spec.TypeRef || f.To != c.Name {
				continue
			}
			rows, err := tx.Find(ctx, other.Name, store.Query{Where: filter.EqOf(f.Name, key)})
			if err != nil {
				return err
			}
			if len(rows) == 0 {
				continue
			}
			switch f.OnDelete {
			case "cascade":
				for _, r := range rows {
					if r["id"] == id && other.Name == c.Name {
						continue
					}
					if err := e.deleteRow(ctx, tx, other, r, depth+1); err != nil {
						return err
					}
				}
			case "set_null":
				for _, r := range rows {
					if _, err := tx.Update(ctx, other.Name, r["id"].(string), store.Row{f.Name: nil}); err != nil {
						return err
					}
				}
			default:
				return Refuse(409, CodeConflict, "This cannot be deleted: "+lower(other.Name)+" still refer to it.")
			}
		}
	}
	if err := tx.Delete(ctx, c.Name, id); err != nil {
		if err == store.ErrNotFound {
			return nil // a cascade reached it first
		}
		return err
	}
	return e.flagGone(ctx, tx, c, row)
}

// --- Answers ----------------------------------------------------------------

// answer is one row as the person is answered it.
func (e *Engine) answer(ctx context.Context, tx store.Tx, me Me, c *spec.Collection, row store.Row) (Record, error) {
	recs, err := e.answerRows(ctx, tx, me, c, []store.Row{row}, true)
	if err != nil {
		return nil, err
	}
	return recs[0], nil
}

// answerRows is rows as the person is answered them: hidden fields left
// out, computed values added, each row's _can (can.go), and (with expand)
// what the collection expands, read for all the rows at once, each under
// its own access.
func (e *Engine) answerRows(ctx context.Context, tx store.Tx, me Me, c *spec.Collection, rows []store.Row, expand bool) ([]Record, error) {
	out := make([]Record, len(rows))
	for i, r := range rows {
		rec := Record{}
		for k, v := range r {
			if k == "user" && c.ProfileOf != "" {
				continue
			}
			rec[k] = v
		}
		if !e.ownersOwn(me, c, r) {
			for _, f := range c.Fields {
				if f.Type == spec.TypeRandomDigits {
					delete(rec, f.Name)
				}
			}
		}
		if len(c.Computed) > 0 {
			s := e.newScope(ctx, tx, me, c, r, nil, refDepth)
			for _, cv := range c.Computed {
				v, _ := s.computedValue(cv)
				if ref, ok := v.(expr.Ref); ok {
					v = ref.Key()
				}
				rec[cv.Name] = v
			}
		}
		out[i] = rec
	}
	if err := e.putCan(ctx, tx, me, c, rows, out); err != nil {
		return nil, err
	}
	if !expand || len(rows) == 0 {
		return out, nil
	}
	for _, x := range c.Access.Expand {
		if f := c.Field(x); f != nil && f.Type == spec.TypeRef {
			if err := e.expandRef(ctx, tx, me, c, f, rows, out); err != nil {
				return nil, err
			}
			continue
		}
		if other := e.App.Collection(x); other != nil {
			if err := e.expandReferring(ctx, tx, me, c, other, rows, out); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

// ownersOwn says whether row is the person's own: a code the engine made
// for it (a delivery code) is theirs alone. A row with no ref to a profile
// is everyone's who may see it.
func (e *Engine) ownersOwn(me Me, c *spec.Collection, row store.Row) bool {
	if me.Has("system") {
		return true
	}
	profiled := false
	for _, f := range c.Fields {
		if f.Type != spec.TypeRef {
			continue
		}
		to := e.App.Collection(f.To)
		if to == nil || to.ProfileOf == "" {
			continue
		}
		profiled = true
		if me.Profile != "" && fmt.Sprint(row[f.Name]) == me.Profile {
			return true
		}
	}
	for _, f := range c.Fields {
		if f.Type != spec.TypeUser {
			continue
		}
		profiled = true // the person who made it
		if me.User.ID != "" && fmt.Sprint(row[f.Name]) == me.User.ID {
			return true
		}
	}
	return !profiled
}

// expandRef puts, for each row, the row its ref points to in place of the
// ref, where the person may get it.
func (e *Engine) expandRef(ctx context.Context, tx store.Tx, me Me, c *spec.Collection, f *spec.Field, rows []store.Row, out []Record) error {
	to := e.App.Collection(f.To)
	if to == nil {
		return nil
	}
	keyField := "id"
	if len(to.Key) == 1 {
		keyField = to.Key[0]
	}
	seen := map[any]bool{}
	var vals []any
	for _, r := range rows {
		if v := r[f.Name]; !empty(v) && !seen[v] {
			seen[v] = true
			vals = append(vals, v)
		}
	}
	if len(vals) == 0 {
		return nil
	}
	p, err := e.accessPlan(ctx, tx, me, to, opGet)
	if err != nil || p.none {
		return err
	}
	got, err := e.findPlanned(ctx, tx, me, to, p, inOf(keyField, vals), nil, 0, 0)
	if err != nil {
		return err
	}
	recs, err := e.answerRows(ctx, tx, me, to, got, false)
	if err != nil {
		return err
	}
	by := map[string]Record{}
	for i, r := range got {
		by[fmt.Sprint(r[keyField])] = recs[i]
	}
	for i, r := range rows {
		if rec, ok := by[fmt.Sprint(r[f.Name])]; ok {
			out[i][f.Name] = rec
		}
	}
	return nil
}

// expandReferring puts, for each row, the rows of other that refer to it,
// under other's name.
func (e *Engine) expandReferring(ctx context.Context, tx store.Tx, me Me, c, other *spec.Collection, rows []store.Row, out []Record) error {
	ref := refFieldTo(other, c.Name)
	if ref == nil {
		return nil
	}
	var vals []any
	for _, r := range rows {
		if k := storedKey(c, r); k != nil {
			vals = append(vals, k)
		}
	}
	for i := range out {
		out[i][other.Name] = []Record{}
	}
	if len(vals) == 0 {
		return nil
	}
	order, err := e.orderOf(other, other.Order)
	if err != nil {
		return err
	}
	var got []store.Row
	if other.Access.Via == ref.Name {
		got, err = tx.Find(ctx, other.Name, store.Query{Where: inOf(ref.Name, vals), Order: order})
	} else {
		var p *plan
		p, err = e.accessPlan(ctx, tx, me, other, opGet)
		if err == nil && p.none {
			return nil
		}
		if err == nil {
			got, err = e.findPlanned(ctx, tx, me, other, p, inOf(ref.Name, vals), order, 0, 0)
		}
	}
	if err != nil {
		return err
	}
	recs, err := e.answerRows(ctx, tx, me, other, got, false)
	if err != nil {
		return err
	}
	at := map[string]int{}
	for i, r := range rows {
		at[fmt.Sprint(storedKey(c, r))] = i
	}
	for j, r := range got {
		if i, ok := at[fmt.Sprint(r[ref.Name])]; ok {
			out[i][other.Name] = append(out[i][other.Name].([]Record), recs[j])
		}
	}
	return nil
}

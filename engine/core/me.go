package core

import (
	"context"
	"errors"
	"hash/fnv"
	"log/slog"
	"strings"
	"time"

	"github.com/og-inframan/rak/engine/expr"
	"github.com/og-inframan/rak/engine/filter"
	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store"
)

// Me is the person asking: their roles in the spec's order, a collection
// role's scope, and their profile (made at first sign-in, once however
// many requests ask at the same moment).
func (e *Engine) Me(ctx context.Context, u User) (Me, error) {
	if u.ID == "" {
		return Me{Roles: []string{"anyone"}, Scope: map[string]string{}}, nil
	}
	u.Email = strings.ToLower(strings.TrimSpace(u.Email))
	if p, ok := normPhone(u.Phone); ok {
		u.Phone = p
	} else {
		u.Phone = strings.TrimSpace(u.Phone)
	}
	for attempt := 0; ; attempt++ {
		var m Me
		var busy bool
		err := e.DB.Tx(ctx, func(tx store.Tx) error {
			var err error
			m, busy, err = e.meIn(ctx, tx, u)
			return err
		})
		if err != nil {
			return Me{}, e.Refused(err)
		}
		if !busy {
			return m, nil
		}
		if attempt >= 100 {
			return Me{}, Refuse(503, CodeStarting, "Please try again in a moment.")
		}
		select {
		case <-ctx.Done():
			return Me{}, ctx.Err()
		case <-time.After(time.Duration(5+attempt*5) * time.Millisecond):
		}
	}
}

// meIn works out Me in tx. busy is true where another request is making
// the person's profile: the caller tries again once it has.
func (e *Engine) meIn(ctx context.Context, tx store.Tx, u User) (m Me, busy bool, err error) {
	m = Me{User: u, Scope: map[string]string{}}
	for _, r := range e.App.Roles {
		switch r.From {
		case "staff":
			if e.isStaff(u) {
				m.Roles = append(m.Roles, r.Name)
			}
		case "signed_in":
			m.Roles = append(m.Roles, r.Name)
			if r.Profile != "" && m.Profile == "" {
				id, busy, err := e.profileOf(ctx, tx, u, r.Profile)
				if err != nil || busy {
					return m, busy, err
				}
				m.Profile = id
			}
		default:
			row, err := e.memberRow(ctx, tx, u, r)
			if err != nil {
				return m, false, err
			}
			if row == nil {
				continue
			}
			m.Roles = append(m.Roles, r.Name)
			for k, field := range r.Scope {
				if v, ok := toString(row[field]); ok {
					m.Scope[k] = v
				}
			}
		}
	}
	m.Roles = append(m.Roles, "anyone")
	return m, false, nil
}

func (e *Engine) isStaff(u User) bool {
	for _, s := range e.Staff {
		if (u.Email != "" && s == u.Email) || (u.Phone != "" && s == u.Phone) {
			return true
		}
	}
	return false
}

// memberRow is the first row of a collection role's collection whose Match
// fields hold the person's phone, email or (a user field) RAK Kit user,
// and for which the role's Where holds.
func (e *Engine) memberRow(ctx context.Context, tx store.Tx, u User, r *spec.Role) (store.Row, error) {
	c := e.App.Collection(r.From)
	if c == nil {
		return nil, nil
	}
	var any []*filter.Filter
	for _, name := range r.Match {
		f := c.Field(name)
		var v string
		switch {
		case f != nil && f.Type == spec.TypeUser:
			v = u.ID
		case f != nil && f.Type == spec.TypePhone, name == "phone":
			v = u.Phone
		case f != nil && f.Type == spec.TypeEmail, name == "email":
			v = u.Email
		}
		if v != "" {
			any = append(any, filter.EqOf(name, v))
		}
	}
	if len(any) == 0 {
		return nil, nil
	}
	order := []store.Order{{Field: "created_at"}, {Field: "id"}}
	if r.Where == "" {
		rows, err := tx.Find(ctx, c.Name, store.Query{Where: filter.OrOf(any...), Order: order, Limit: 1})
		if err != nil || len(rows) == 0 {
			return nil, err
		}
		return rows[0], nil
	}
	// The where reads the row, now, lookups and the person's sign-in (their
	// roles are what is being worked out).
	who := Me{User: u, Scope: map[string]string{}}
	where, err := e.Expr.Filter(c, r.Where, e.constScope(who, nil))
	switch {
	case err == nil:
		rows, err := tx.Find(ctx, c.Name, store.Query{Where: filter.AndOf(filter.OrOf(any...), where), Order: order, Limit: 1})
		if err != nil || len(rows) == 0 {
			return nil, err
		}
		return rows[0], nil
	case !errors.Is(err, expr.ErrNotSQL):
		return nil, err
	}
	// A where the store cannot read (a ref's field): the person's own rows
	// are few, so each is read here.
	rows, err := tx.Find(ctx, c.Name, store.Query{Where: filter.OrOf(any...), Order: order, Limit: maxLimit})
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		ok, err := e.Expr.Bool(r.Where, e.newScope(ctx, tx, who, c, row, nil, refDepth))
		if err != nil {
			e.logf(slog.LevelWarn, "a role's where failed to run", "role", r.Name, "where", r.Where, "error", err)
			continue
		}
		if ok {
			return row, nil
		}
	}
	return nil, nil
}

// profileOf is the person's profile row in coll, made where there is none.
func (e *Engine) profileOf(ctx context.Context, tx store.Tx, u User, coll string) (id string, busy bool, err error) {
	c := e.App.Collection(coll)
	if c == nil {
		return "", false, nil
	}
	row, err := tx.GetBy(ctx, c.Name, "user", u.ID)
	if err == nil {
		id, _ := row["id"].(string)
		return id, false, nil
	}
	if err != store.ErrNotFound {
		return "", false, err
	}
	// One request makes it: the others wait for it (across replicas, by an
	// advisory lock taken for the transaction).
	ok, err := tx.TryLock(ctx, profileLockKey(c.Name, u.ID))
	if err != nil {
		return "", false, err
	}
	if !ok {
		return "", true, nil
	}
	row, err = tx.GetBy(ctx, c.Name, "user", u.ID)
	if err == nil {
		id, _ := row["id"].(string)
		return id, false, nil
	}
	if err != store.ErrNotFound {
		return "", false, err
	}
	stored, err := tx.Insert(ctx, c.Name, e.profileRow(ctx, tx, u, c))
	if err != nil {
		return "", false, err
	}
	id, _ = stored["id"].(string)
	return id, false, nil
}

// profileRow is a new profile from the sign-in's name, phone and email: a
// value the profile's checks would refuse is left empty, never refused.
func (e *Engine) profileRow(ctx context.Context, tx store.Tx, u User, c *spec.Collection) store.Row {
	given := map[string]string{"name": strings.TrimSpace(u.Name), "phone": u.Phone, "email": u.Email}
	row := store.Row{"user": u.ID}
	for _, f := range c.Fields {
		raw, ok := given[f.Name]
		if !ok || raw == "" {
			continue
		}
		if f.Max != nil && f.Type == spec.TypeText {
			if rs := []rune(raw); len(rs) > int(*f.Max) {
				raw = string(rs[:int(*f.Max)])
			}
		}
		if v, err := e.normalize(ctx, tx, System, c, f, raw); err == nil && !empty(v) {
			row[f.Name] = v
		}
	}
	for _, f := range c.Fields {
		if _, ok := row[f.Name]; ok {
			continue
		}
		if f.Default != nil {
			var dv any = f.Default.Literal
			if f.Default.IsExpr() {
				v, err := e.Expr.Value(exprSource(f.Default.Expr), e.newScope(ctx, tx, System, c, row, nil, refDepth))
				if err != nil {
					dv = nil
				} else {
					dv = v
				}
			}
			if v, err := e.normalize(ctx, tx, System, c, f, dv); err == nil && !empty(v) {
				row[f.Name] = v
				continue
			}
		}
		row[f.Name] = zero(f)
	}
	return row
}

func profileLockKey(coll, user string) int64 {
	h := fnv.New64a()
	h.Write([]byte("rak-engine profile " + coll + " " + user))
	return int64(h.Sum64() &^ (1 << 63))
}

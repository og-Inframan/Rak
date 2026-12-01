package core

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/og-inframan/rak/engine/expr"
	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store"
)

// New is an engine for app on db. It compiles every expression once
// (refusing an app whose expressions do not compile, each named) and
// refuses an app spec.Validate finds wrong.
//
// e.DB is db wrapped: each of its transactions caches the rows refs read
// (rowcache.go). Unwrap() store.DB gives db back.
func New(app *spec.App, db store.DB, opt Options) (*Engine, error) {
	if app == nil {
		return nil, errors.New("core: no app")
	}
	env, err := expr.New(app)
	if err != nil {
		return nil, fmt.Errorf("core: %w", err)
	}
	e := &Engine{App: app, DB: cachedDB{db}, Expr: env, Clock: opt.Clock, Log: opt.Log, imp: opt.Import, pay: opt.Payments}
	if e.Clock == nil {
		e.Clock = func() time.Time { return time.Now().UTC() }
	}
	if e.Log == nil {
		e.Log = slog.Default()
	}
	for _, s := range opt.Staff {
		s = strings.ToLower(strings.TrimSpace(s))
		if s == "" {
			continue
		}
		if !strings.Contains(s, "@") {
			if p, ok := normPhone(s); ok {
				s = p
			}
		}
		e.Staff = append(e.Staff, s)
	}

	var problems []string
	compile := func(where, src string) error {
		if _, err := env.Compile(src); err != nil {
			return err
		}
		return nil
	}
	for _, x := range expressions(app) {
		srcs := []string{x.src}
		if x.template {
			srcs = templatePieces(x.src)
		}
		for _, src := range srcs {
			if err := compile(x.where, src); err != nil {
				problems = append(problems, x.where+": "+err.Error())
			}
		}
	}
	// Validate hands every expression to expr's contextual check: a name
	// its context does not have, or a field a row does not (shop.open_nw),
	// is refused here, not when a request runs it.
	for _, p := range spec.Validate(app, env.Checker()) {
		problems = append(problems, p.Path+": "+p.Message)
	}
	for _, c := range app.Collections {
		for _, f := range c.Fields {
			if f.Pattern != "" {
				if _, err := pattern(f.Pattern); err != nil {
					problems = append(problems, "collections."+c.Name+".fields."+f.Name+".pattern: "+err.Error())
				}
			}
		}
	}
	if len(problems) > 0 {
		return nil, fmt.Errorf("core: the app is not valid:\n  %s", strings.Join(dedupe(problems), "\n  "))
	}
	return e, nil
}

func dedupe(xs []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, x := range xs {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}

func (e *Engine) logf(level slog.Level, msg string, args ...any) {
	if e.Log != nil {
		e.Log.Log(context.Background(), level, msg, args...)
	}
}

// exprAt is one of the app's expressions, and where it is.
type exprAt struct {
	where    string
	src      string
	template bool // a message: its {…} pieces are expressions
}

var piece = regexp.MustCompile(`\{([^{}]+)\}`)

// templatePieces are a message's {expression} pieces.
func templatePieces(msg string) []string {
	var out []string
	for _, m := range piece.FindAllStringSubmatch(msg, -1) {
		out = append(out, strings.TrimSpace(m[1]))
	}
	return out
}

// expressions are every expression and message of the app.
func expressions(app *spec.App) []exprAt {
	var out []exprAt
	add := func(where, src string) {
		if strings.TrimSpace(src) != "" {
			out = append(out, exprAt{where: where, src: exprSource(src)})
		}
	}
	msg := func(where, m string) {
		if strings.Contains(m, "{") {
			out = append(out, exprAt{where: where, src: m, template: true})
		}
	}
	value := func(where string, v *spec.Value) {
		if v != nil && v.IsExpr() {
			add(where, v.Expr)
		}
	}
	var fields func(where string, fs []*spec.Field)
	fields = func(where string, fs []*spec.Field) {
		for _, f := range fs {
			w := where + "." + f.Name
			value(w+".default", f.Default)
			add(w+".keep_when", f.KeepWhen)
			add(w+".snapshot", f.Snapshot)
			msg(w+".message", f.Message)
			msg(w+".required", f.RequiredMessage)
			msg(w+".unique", f.UniqueMessage)
			msg(w+".taken_message", f.TakenMessage)
		}
	}
	checks := func(where string, rs []*spec.Rule) {
		for i, r := range rs {
			add(where+"."+strconv.Itoa(i)+".check", r.Check)
			msg(where+"."+strconv.Itoa(i)+".message", r.Message)
		}
	}
	assigns := func(where string, as []*spec.Assign) {
		for _, a := range as {
			v := a.Value
			value(where+"."+a.Field, &v)
		}
	}
	grants := func(where string, gs spec.Grants) {
		for _, role := range sortedKeys(gs) {
			add(where+"."+role+".where", gs[role].Where)
		}
	}
	projections := func(where string, ps []*Projection) {
		for _, p := range ps {
			add(where+"."+p.Name, p.Expr)
		}
	}
	creates := func(where string, cs []*spec.Create) {
		for _, x := range cs {
			add(where+"."+x.Name+".when", x.When)
			assigns(where+"."+x.Name+".set", x.Set)
		}
	}
	for _, r := range app.Roles {
		add("roles."+r.Name+".where", r.Where)
	}
	for _, c := range app.Collections {
		w := "collections." + c.Name
		fields(w+".fields", c.Fields)
		for _, cv := range c.Computed {
			add(w+".computed."+cv.Name, cv.Expr)
		}
		for i, r := range c.Rules {
			add(w+".rules."+strconv.Itoa(i)+".check", r.Check)
			msg(w+".rules."+strconv.Itoa(i)+".message", r.Message)
		}
		if c.Limits != nil && c.Limits.PerOwner != nil {
			msg(w+".limits.per_owner.message", c.Limits.PerOwner.Message)
		}
		msg(w+".empty_message", c.EmptyMessage)
		grants(w+".access.list", c.Access.List)
		grants(w+".access.get", c.Access.Get)
		grants(w+".access.create", c.Access.Create)
		grants(w+".access.update", c.Access.Update)
		grants(w+".access.delete", c.Access.Delete)
		for _, a := range c.Actions {
			fields(w+".actions."+a.Name+".input", a.Input)
			checks(w+".actions."+a.Name+".checks", a.Checks)
			msg(w+".actions."+a.Name+".empty_message", a.EmptyMessage)
			add(w+".actions."+a.Name+".when", a.When)
			msg(w+".actions."+a.Name+".refused", a.Refused)
			creates(w+".actions."+a.Name+".create", a.Creates)
			assigns(w+".actions."+a.Name+".set", a.Set)
		}
		for _, fl := range c.Flows {
			fw := w + ".flows." + fl.Name
			value(fw+".initial", &fl.Initial)
			msg(fw+".refused", fl.Refused)
			for _, t := range fl.Transitions {
				tw := fw + ".transitions." + t.Name
				add(tw+".when", t.When)
				msg(tw+".refused", t.Refused)
				fields(tw+".input", t.Input)
				checks(tw+".checks", t.Checks)
				creates(tw+".create", t.Creates)
				assigns(tw+".set", t.Set)
				for _, tm := range t.Terms {
					rw := tw + ".by." + strings.Join(tm.Roles, ",")
					add(rw+".when", tm.When)
					msg(rw+".refused", tm.Refused)
					fields(rw+".input", tm.Input)
					checks(rw+".checks", tm.Checks)
					creates(rw+".create", tm.Creates)
					assigns(rw+".set", tm.Set)
				}
			}
			for _, state := range sortedKeys(fl.OnEnter) {
				for i, ef := range fl.OnEnter[state] {
					if ef.Transition != nil {
						add(fw+".on_enter."+state+"."+strconv.Itoa(i)+".when", ef.Transition.When)
					}
				}
			}
		}
		if co := c.Checkout; co != nil {
			cw := w + ".checkout"
			for i, r := range co.Require {
				add(cw+".require."+strconv.Itoa(i)+".check", r.Check)
				msg(cw+".require."+strconv.Itoa(i)+".message", r.Message)
			}
			for _, t := range co.Totals {
				add(cw+".totals."+t.Name, t.Expr)
			}
			assigns(cw+".set", co.Set)
			if co.Stock != nil {
				msg(cw+".stock.short", co.Stock.Short)
				msg(cw+".stock.short_item", co.Stock.ShortItem)
			}
			msg(cw+".lines.unavailable", co.Lines.Unavailable)
			msg(cw+".lines.invalid", co.Lines.Invalid)
		}
		for _, f := range c.Filters {
			add(w+".filters."+f.Name, f.Expr)
		}
	}
	for _, v := range app.Views {
		for _, inc := range v.Include {
			iw := "views." + v.Name + ".include." + inc.Collection
			add(iw+".where", inc.Where)
			projections(iw+".fields", inc.Fields)
		}
	}
	for _, r := range app.Reports {
		rw := "reports." + r.Name
		for _, role := range sortedKeys(r.Scope) {
			add(rw+".scope."+role, r.Scope[role])
		}
		for _, v := range r.Values {
			add(rw+".values."+v.Name, v.Expr)
		}
		for _, l := range r.Lists {
			lw := rw + ".lists." + l.Name
			add(lw+".where", l.Where)
			projections(lw+".fields", l.Fields)
		}
	}
	for _, x := range app.Exports {
		xw := "exports." + x.Name
		for _, role := range sortedKeys(x.Scope) {
			add(xw+".scope."+role, x.Scope[role])
		}
		projections(xw+".columns", x.Columns)
		msg(xw+".range.message", x.Range.Message)
		msg(xw+".range.too_long", x.Range.TooLong)
	}
	return out
}

// Projection is spec.Projection, named here for expressions' walk.
type Projection = spec.Projection

// Boot migrates the database and seeds each empty collection, in the
// file's order, through the same checks a create makes.
func (e *Engine) Boot(ctx context.Context) error {
	if err := e.DB.Migrate(ctx, e.storedApp()); err != nil {
		return fmt.Errorf("core: migrating: %w", err)
	}
	if err := e.importOnce(ctx); err != nil {
		return err
	}
	for _, c := range e.App.Collections {
		if len(c.Seed) == 0 {
			continue
		}
		err := e.DB.Tx(ctx, func(tx store.Tx) error {
			n, err := tx.Count(ctx, c.Name, nil)
			if err != nil || n > 0 {
				return err
			}
			for i, row := range c.Seed {
				if _, err := e.create(ctx, tx, System, c, Record(row), true); err != nil {
					var r *Refusal
					if errors.As(err, &r) {
						// The file's own row the engine refuses: every boot
						// refuses it again.
						return &SeedError{Row: i + 1, Message: refusalText(err)}
					}
					return fmt.Errorf("row %d: %s", i+1, refusalText(err))
				}
			}
			return nil
		})
		if err != nil {
			return fmt.Errorf("core: seeding %s: %w", c.Name, err)
		}
	}
	return nil
}

// SeedError is a seed row of the file the engine refuses as it boots (a rule,
// a required field, a ref to no row): the file's to fix, so a boot that
// meets it again meets it on every try.
type SeedError struct {
	Row     int // from 1
	Message string
}

func (e *SeedError) Error() string { return fmt.Sprintf("row %d: %s", e.Row, e.Message) }

func refusalText(err error) string {
	var r *Refusal
	if errors.As(err, &r) {
		if r.Field != "" {
			return r.Field + ": " + r.Message
		}
		return r.Message
	}
	return err.Error()
}

// importOnce runs Options.Import (store.Importer): once, between Migrate
// and the seeds, so a collection the import fills is not seeded. A store
// that runs no SQL, and a file the database refuses, are a
// *store.ImportError: the boot stops, saying the file's error.
func (e *Engine) importOnce(ctx context.Context) error {
	if e.imp == nil {
		return nil
	}
	db := e.DB
	if u, ok := db.(interface{ Unwrap() store.DB }); ok {
		db = u.Unwrap()
	}
	im, ok := db.(store.Importer)
	if !ok {
		return fmt.Errorf("core: importing: %w", &store.ImportError{Name: e.imp.Name,
			Err: errors.New("an import runs SQL on the app's Postgres, and this engine keeps its data in memory: give it DATABASE_URL")})
	}
	res, err := im.Import(ctx, e.App, *e.imp)
	if err != nil {
		return fmt.Errorf("core: importing: %w", err)
	}
	if res.Ran {
		e.logf(slog.LevelInfo, "rak-engine: imported", "file", e.imp.Name, "sha256", res.SHA256, "sequences", res.Sequences)
	} else {
		e.logf(slog.LevelInfo, "rak-engine: the import has run before (or holds no statement): nothing to do", "file", e.imp.Name, "sha256", res.SHA256)
	}
	return nil
}

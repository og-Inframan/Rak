package core

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/og-inframan/rak/engine/expr"
	"github.com/og-inframan/rak/engine/filter"
	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store"
)

// Export is an export's download for me, in: the rows of its collection in
// the role's scope (as a report's) whose range field falls from the start
// of in.from to the end of in.to, days in the app's zone, one row a line.
//
// Each collection a column reads as a list of the row's own rows (an
// order's order_items) is read once for every row of the export, never
// once a row.
func (e *Engine) Export(ctx context.Context, me Me, name string, in Record) (Export, error) {
	var x *spec.Export
	for _, ex := range e.App.Exports {
		if ex.Name == name {
			x = ex
		}
	}
	if x == nil {
		return Export{}, Refuse(404, CodeNotFound, "There is no export named "+name+".")
	}
	role, ok := actingRole(me, x.By)
	if !ok {
		return Export{}, Refuse(403, CodeForbidden, "You may not see that.")
	}
	c := e.App.Collection(x.From)
	if c == nil {
		return Export{}, e.Refused(fmt.Errorf("export %s: no collection %q", x.Name, x.From))
	}
	in = reportInput(in, exportInputs(x))

	var extra *filter.Filter
	fromS, toS := "", ""
	order := []string{"created_at"}
	if x.Range.Field != "" {
		zone := e.appZone()
		from, to, bad := e.exportRange(x, in, zone)
		if bad != nil {
			return Export{}, bad
		}
		fromS, toS = from.Format("2006-01-02"), to.Format("2006-01-02")
		end := time.Date(to.Year(), to.Month(), to.Day()+1, 0, 0, 0, 0, zone)
		extra = filter.AndOf(
			&filter.Filter{Op: filter.Ge, Field: x.Range.Field, Value: from.UTC()},
			&filter.Filter{Op: filter.Lt, Field: x.Range.Field, Value: end.UTC()},
		)
		order = []string{x.Range.Field}
	}

	var srcs []string
	for _, p := range x.Columns {
		srcs = append(srcs, p.Expr)
	}
	wants := wantedComputed(e.App, srcs)

	var buf bytes.Buffer
	buf.WriteString("\xef\xbb\xbf") // a spreadsheet reads it as UTF-8
	w := csv.NewWriter(&buf)
	w.UseCRLF = true
	header := make([]string, len(x.Columns))
	for i, p := range x.Columns {
		header[i] = csvText(p.Name)
	}
	if err := w.Write(header); err != nil {
		return Export{}, e.Refused(err)
	}

	err := e.DB.Tx(ctx, func(tx store.Tx) error {
		rows, err := e.findRows(ctx, tx, me, c, in, scopeFor(c, x.Scope[role]), extra, readOpts{order: order})
		if err != nil {
			return err
		}
		kids, err := e.childLists(ctx, tx, me, c, rows, srcs, wants)
		if err != nil {
			return err
		}
		refs, err := e.readRefsAhead(ctx, tx, c, rows, srcs)
		if err != nil {
			return err
		}
		line := make([]string, len(x.Columns))
		for _, r := range rows {
			sc := projScope{
				coll:   c,
				row:    r,
				refs:   refs,
				first:  expr.Map{"input": in},
				fields: e.Scope(ctx, tx, me, c, r, in),
				names:  kids.of(r),
			}
			for i, p := range x.Columns {
				v, err := e.Expr.Value(p.Expr, sc)
				if err != nil {
					return fmt.Errorf("export %s, column %s: %w", x.Name, p.Name, err)
				}
				line[i] = e.csvCell(v)
			}
			if err := w.Write(line); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return Export{}, e.Refused(err)
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return Export{}, e.Refused(err)
	}

	file := x.File
	if file == "" {
		file = x.Name + ".csv"
	}
	if f, err := e.Expr.Template(file, expr.Layered{expr.Map{"from": fromS, "to": toS, "input": in}}); err == nil {
		file = f
	} else {
		file = strings.NewReplacer("{from}", fromS, "{to}", toS).Replace(file)
	}
	return Export{File: safeFileName(file, x.Name), ContentType: "text/csv; charset=utf-8", Body: buf.Bytes()}, nil
}

func (e *Engine) appZone() *time.Location {
	if e.Expr != nil && e.Expr.Zone != nil {
		return e.Expr.Zone
	}
	if z, err := time.LoadLocation(e.App.Timezone); err == nil && e.App.Timezone != "" {
		return z
	}
	return time.UTC
}

// exportRange reads in.from and in.to as days in zone, refusing a day
// missing, unreadable or after to, with the range's message, and a range
// longer than its max_days with its too_long. Each sentence's {pieces}
// read from, to (as sent), max_days and input.
func (e *Engine) exportRange(x *spec.Export, in Record, zone *time.Location) (from, to time.Time, bad *Refusal) {
	names := expr.Map{"from": flString(in["from"]), "to": flString(in["to"]), "max_days": int64(rangeMaxDays(x)), "input": map[string]any(in)}
	msg := e.message(x.Range.Message, names, "Choose a from and a to date, the first not after the second.")
	day := func(v any) (time.Time, bool) {
		s, ok := v.(string)
		if !ok {
			return time.Time{}, false
		}
		t, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(s), zone)
		return t, err == nil
	}
	from, ok1 := day(in["from"])
	to, ok2 := day(in["to"])
	if !ok1 || !ok2 || to.Before(from) {
		r := Refuse(400, CodeInvalid, msg)
		r.Field = "to"
		if !ok1 {
			r.Field = "from"
		}
		return from, to, r
	}
	// calendar days between them, whatever the zone's clocks did
	days := int(time.Date(to.Year(), to.Month(), to.Day(), 0, 0, 0, 0, time.UTC).
		Sub(time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, time.UTC)).Hours() / 24)
	if max := rangeMaxDays(x); days > max {
		long := "Choose a range of " + strconv.Itoa(max) + " days or less."
		if max == 365 || max == 366 {
			long = "Choose a range of one year or less."
		}
		r := Refuse(400, CodeInvalid, e.message(x.Range.TooLong, names, long))
		r.Field = "to"
		return from, to, r
	}
	return from, to, nil
}

// childRows are, per collection, the rows referring to each row of an
// export: an order's order_items, read once for every order.
type childRows struct {
	lists map[string]map[string][]any // collection -> the parent's ref value -> its rows
	keyOf func(store.Row) string
}

func (ch childRows) of(r store.Row) expr.Scope {
	m := expr.Map{}
	k := ch.keyOf(r)
	for coll, by := range ch.lists {
		rows := by[k]
		if rows == nil {
			rows = []any{}
		}
		m[coll] = rows
	}
	return m
}

// childLists reads, for each collection srcs names that has a ref to c,
// its rows referring to rows, in one read (a few, for many rows).
func (e *Engine) childLists(ctx context.Context, tx store.Tx, me Me, c *spec.Collection, rows []store.Row, srcs []string, wants map[string][]string) (childRows, error) {
	keyField := "id"
	if len(c.Key) == 1 {
		keyField = c.Key[0]
	}
	ch := childRows{lists: map[string]map[string][]any{}, keyOf: func(r store.Row) string { return fmt.Sprint(r[keyField]) }}
	for _, cname := range collectionsRead(e.App, srcs) {
		cc := e.App.Collection(cname)
		var ref *spec.Field
		for _, f := range cc.Fields {
			if f.Type == spec.TypeRef && f.To == c.Name {
				ref = f
				break
			}
		}
		if ref == nil || cname == c.Name {
			continue
		}
		by := map[string][]any{}
		ch.lists[cname] = by
		if len(rows) == 0 {
			continue
		}
		keys := make([]any, 0, len(rows))
		seen := map[string]bool{}
		for _, r := range rows {
			k := ch.keyOf(r)
			if !seen[k] {
				seen[k] = true
				keys = append(keys, r[keyField])
			}
		}
		order, err := e.Order(cc, cc.Order)
		if err != nil {
			return ch, err
		}
		const chunk = 1000
		for i := 0; i < len(keys); i += chunk {
			j := min(i+chunk, len(keys))
			got, err := tx.Find(ctx, cname, store.Query{
				Where: &filter.Filter{Op: filter.In, Field: ref.Name, Values: keys[i:j]},
				Order: order,
			})
			if err != nil {
				return ch, err
			}
			for _, r := range got {
				k := fmt.Sprint(r[ref.Name])
				by[k] = append(by[k], e.listRow(ctx, tx, me, cc, r, wants[cname]))
			}
		}
	}
	return ch, nil
}

// csvCell is a value as a spreadsheet's cell: money with paise, a time in
// the app's zone, a ref by its key, a list joined with "; ".
func (e *Engine) csvCell(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return csvText(x)
	case bool:
		if x {
			return "true"
		}
		return "false"
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'f', 2, 64)
	case time.Time:
		return x.In(e.appZone()).Format("2006-01-02 15:04:05")
	case expr.Ref:
		return csvText(x.Key())
	case []any:
		parts := make([]string, 0, len(x))
		for _, el := range x {
			parts = append(parts, strings.TrimPrefix(e.csvCell(el), "'"))
		}
		return csvText(strings.Join(parts, "; "))
	}
	b, err := json.Marshal(answerValue(v))
	if err != nil {
		return csvText(fmt.Sprint(v))
	}
	return csvText(string(b))
}

// a cell a spreadsheet would read as a number, never as a formula
var plainNumber = regexp.MustCompile(`^[+-]?[0-9]+(\.[0-9]+)?$`)

// csvText is text as a cell: one a spreadsheet would run as a formula
// (=, +, -, @, a tab or a carriage return first) starts with a ' instead,
// unless it is a plain number (a phone, +918171516616; a fee, -20.00).
// encoding/csv quotes what needs quoting.
func csvText(s string) string {
	if s == "" {
		return s
	}
	switch s[0] {
	case '=', '+', '-', '@', '\t', '\r':
		if !plainNumber.MatchString(s) {
			return "'" + s
		}
	}
	return s
}

// safeFileName is a download's name with nothing a header could carry
// past it: letters, digits, dots, dashes and underscores.
func safeFileName(name, fallback string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	s := strings.Trim(b.String(), ".-")
	if s == "" {
		s = safeFileName(fallback, "export") + ".csv"
	}
	return s
}

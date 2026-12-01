package core

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"math/big"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/og-inframan/rak/engine/expr"
	"github.com/og-inframan/rak/engine/filter"
	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store"
)

var (
	emailRe = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)
	upiRe   = regexp.MustCompile(`^[a-zA-Z0-9._-]{2,}@[a-zA-Z]{2,}$`)
	timeRe  = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)
	slugRe  = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	mobile  = regexp.MustCompile(`^[6-9]\d{9}$`)

	patterns sync.Map // pattern -> *regexp.Regexp
)

func pattern(p string) (*regexp.Regexp, error) {
	if re, ok := patterns.Load(p); ok {
		return re.(*regexp.Regexp), nil
	}
	re, err := regexp.Compile(p)
	if err != nil {
		return nil, err
	}
	patterns.Store(p, re)
	return re, nil
}

// normPhone is a phone number as +91XXXXXXXXXX (an Indian mobile), or
// false: the Go code's normalizePhone.
func normPhone(in string) (string, bool) {
	d := strings.NewReplacer(" ", "", "-", "", "(", "", ")", "", ".", "").Replace(strings.TrimSpace(in))
	switch {
	case strings.HasPrefix(d, "+91"):
		d = d[3:]
	case len(d) == 12 && strings.HasPrefix(d, "91"):
		d = d[2:]
	case len(d) == 11 && strings.HasPrefix(d, "0"):
		d = d[1:]
	}
	if !mobile.MatchString(d) {
		return "", false
	}
	return "+91" + d, true
}

// slugify is s as a slug: lower-case letters and digits, joined by hyphens.
func slugify(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			b.WriteRune(r)
			dash = false
			continue
		}
		dash = true
	}
	if b.Len() == 0 {
		return "item"
	}
	return b.String()
}

// label is a field's name as a person reads it: "house_street" is "House street".
func label(name string) string {
	s := strings.ReplaceAll(name, "_", " ")
	r, n := utf8.DecodeRuneInString(s)
	if r == utf8.RuneError {
		return s
	}
	return string(unicode.ToUpper(r)) + s[n:]
}

func lower(name string) string { return strings.ReplaceAll(name, "_", " ") }

// textual says whether a field holds text.
func textual(t string) bool {
	switch t {
	case spec.TypeText, spec.TypeSlug, spec.TypePhone, spec.TypeEmail, spec.TypeUPIID,
		spec.TypeTimeOfDay, spec.TypeEnum, spec.TypePhoto, spec.TypeSequence, spec.TypeRandomDigits, spec.TypeUser:
		return true
	}
	return false
}

func number(t string) bool { return t == spec.TypeInt || t == spec.TypeMoney }

// engineSet says whether the engine, not a request, sets the field.
func engineSet(c *spec.Collection, f *spec.Field) bool {
	if f.Type == spec.TypeSequence || f.Type == spec.TypeRandomDigits || f.Type == spec.TypeUser || f.Snapshot != "" {
		return true
	}
	return c != nil && c.Owner != nil && c.Owner.Field == f.Name
}

// zero is what a field holds when nothing was given.
func zero(f *spec.Field) any {
	switch {
	case f.Type == spec.TypeRef || f.Type == spec.TypeTimestamp:
		return nil
	case number(f.Type) && f.Optional:
		return nil
	case f.Type == spec.TypeInt:
		return int64(0)
	case f.Type == spec.TypeMoney:
		return float64(0)
	case f.Type == spec.TypeBool:
		return false
	}
	return ""
}

func empty(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == ""
	}
	return false
}

// fieldRefusal is a 400 about f.
func fieldRefusal(f *spec.Field, msg string) *Refusal {
	if f.Message != "" {
		msg = f.Message
	}
	return &Refusal{Status: 400, Code: CodeInvalid, Message: msg, Field: f.Name}
}

func requiredRefusal(f *spec.Field) *Refusal {
	msg := f.RequiredMessage
	if msg == "" {
		msg = f.Message
	}
	if msg == "" {
		switch f.Type {
		case spec.TypeEnum, spec.TypeRef:
			msg = "Choose the " + lower(f.Name) + "."
		default:
			msg = "Enter the " + lower(f.Name) + "."
		}
	}
	return &Refusal{Status: 400, Code: CodeInvalid, Message: msg, Field: f.Name}
}

func fmtNum(x float64) string { return strconv.FormatFloat(x, 'f', -1, 64) }

// toString is a sent value as text.
func toString(v any) (string, bool) {
	switch x := v.(type) {
	case string:
		return x, true
	case json.Number:
		return x.String(), true
	case int:
		return strconv.Itoa(x), true
	case int64:
		return strconv.FormatInt(x, 10), true
	case float64:
		return fmtNum(x), true
	case bool:
		return strconv.FormatBool(x), true
	case expr.Ref:
		return x.Key(), true
	case fmt.Stringer:
		return x.String(), true
	}
	return "", false
}

func toFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case int:
		return float64(x), true
	case int32:
		return float64(x), true
	case int64:
		return float64(x), true
	case uint64:
		return float64(x), true
	case float32:
		return float64(x), true
	case float64:
		return x, !math.IsNaN(x) && !math.IsInf(x, 0)
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f, err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
	}
	return 0, false
}

func toInt(v any) (int64, bool) {
	switch x := v.(type) {
	case int:
		return int64(x), true
	case int32:
		return int64(x), true
	case int64:
		return x, true
	case json.Number:
		if n, err := x.Int64(); err == nil {
			return n, true
		}
	case string:
		if n, err := strconv.ParseInt(strings.TrimSpace(x), 10, 64); err == nil {
			return n, true
		}
	}
	f, ok := toFloat(v)
	if !ok || f != math.Trunc(f) || math.Abs(f) > 1<<53 {
		return 0, false
	}
	return int64(f), true
}

func toBool(v any) (bool, bool) {
	switch x := v.(type) {
	case bool:
		return x, true
	case string:
		switch strings.ToLower(strings.TrimSpace(x)) {
		case "true", "1", "yes", "on":
			return true, true
		case "false", "0", "no", "off":
			return false, true
		}
	}
	if n, ok := toInt(v); ok && (n == 0 || n == 1) {
		return n == 1, true
	}
	return false, false
}

func toTime(v any) (time.Time, bool) {
	switch x := v.(type) {
	case time.Time:
		return x.UTC(), true
	case map[string]any: // now
		if at, ok := x["at"].(time.Time); ok {
			return at.UTC(), true
		}
	case string:
		for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999Z07:00", "2006-01-02T15:04:05", "2006-01-02 15:04:05"} {
			if t, err := time.Parse(layout, strings.TrimSpace(x)); err == nil {
				return t.UTC(), true
			}
		}
	}
	return time.Time{}, false
}

func round2(x float64) float64 { return math.Round(x*100) / 100 }

// coerce is a value worked out by the engine (an assignment, a default) as
// its field stores it: no checks, only its type.
func coerce(f *spec.Field, v any) any {
	if v == nil {
		return nil
	}
	if r, ok := v.(expr.Ref); ok {
		v = r.Key()
	}
	if f == nil {
		return v
	}
	switch f.Type {
	case spec.TypeInt:
		if n, ok := toInt(v); ok {
			return n
		}
		if x, ok := toFloat(v); ok {
			return int64(math.Round(x))
		}
	case spec.TypeMoney:
		if x, ok := toFloat(v); ok {
			return round2(x)
		}
	case spec.TypeBool:
		if b, ok := toBool(v); ok {
			return b
		}
	case spec.TypeTimestamp:
		if t, ok := toTime(v); ok {
			return t
		}
	case spec.TypeRef:
		if s, ok := toString(v); ok {
			if s == "" {
				return nil
			}
			return s
		}
	default:
		if textual(f.Type) {
			if s, ok := toString(v); ok {
				return s
			}
		}
	}
	return v
}

// checkInput is CheckInput: see helpers.go.
func (e *Engine) checkInput(ctx context.Context, tx store.Tx, me Me, coll *spec.Collection, fields []*spec.Field, in Record, create bool) (store.Row, error) {
	out := store.Row{}
	var first error
	firstAt := -1
	fail := func(i int, err error) {
		if firstAt < 0 || i < firstAt {
			first, firstAt = err, i
		}
	}
	ofColl := func(f *spec.Field) bool { return coll != nil && coll.Field(f.Name) == f }

	// What was sent.
	for i, f := range fields {
		if ofColl(f) && engineSet(coll, f) {
			continue
		}
		raw, sent := in[f.Name]
		if !sent || (!create && f.Readonly) {
			continue
		}
		v, err := e.normalize(ctx, tx, me, coll, f, raw)
		if err != nil {
			fail(i, err)
			continue
		}
		if empty(v) {
			if create {
				continue // a default, or what is required, below
			}
			if f.Required {
				fail(i, requiredRefusal(f))
				continue
			}
			if f.Type == spec.TypeEnum && !hasValue(f.Values, "") {
				fail(i, enumRefusal(f))
				continue
			}
			z := zero(f)
			if n, ok := toFloat(z); ok && number(f.Type) {
				if err := bounds(f, n); err != nil {
					fail(i, err) // emptied to a number its bounds refuse (a price of 0), as a create's
					continue
				}
			}
			out[f.Name] = z
			continue
		}
		out[f.Name] = v
	}
	if !create {
		if first != nil {
			return nil, first
		}
		return out, nil
	}

	// What was not: what the engine sets, defaults, what is required.
	for i, f := range fields {
		if _, ok := out[f.Name]; ok {
			continue
		}
		if ofColl(f) && engineSet(coll, f) {
			v, err := e.engineValue(ctx, tx, me, coll, f)
			if err != nil {
				fail(i, err)
				continue
			}
			out[f.Name] = v
			continue
		}
		if f.Type == spec.TypeSlug && f.From != "" && ofColl(f) {
			from, _ := toString(out[f.From])
			if from != "" {
				s, err := e.uniqueSlug(ctx, tx, coll, f, from)
				if err != nil {
					if r, ok := err.(*Refusal); ok && f.TakenMessage != "" {
						// The app's sentence, about the row as it is being made.
						r.Message = e.message(f.TakenMessage, e.newScope(ctx, tx, me, coll, out, in, refDepth), r.Message)
					}
					fail(i, err)
					continue
				}
				out[f.Name] = s
				continue
			}
		}
		if f.Default != nil {
			var dv any = f.Default.Literal
			if f.Default.IsExpr() {
				var err error
				dv, err = e.Expr.Value(exprSource(f.Default.Expr), e.newScope(ctx, tx, me, coll, out, nil, refDepth))
				if err != nil {
					fail(i, e.Refused(err))
					continue
				}
			}
			v, err := e.normalize(ctx, tx, me, coll, f, dv)
			if err != nil {
				fail(i, err)
				continue
			}
			if !empty(v) {
				out[f.Name] = v
				continue
			}
		}
		if f.Required {
			fail(i, requiredRefusal(f))
			continue
		}
		if ofColl(f) && f.Type == spec.TypeEnum && !hasValue(f.Values, "") {
			fail(i, enumRefusal(f))
			continue
		}
		z := zero(f)
		if n, ok := toFloat(z); ok && number(f.Type) {
			if err := bounds(f, n); err != nil {
				fail(i, err) // a number nothing gave that its bounds refuse (a price of 0) is required
				continue
			}
		}
		out[f.Name] = z
	}
	if first != nil {
		return nil, first
	}
	return out, nil
}

func hasValue(vs []string, v string) bool {
	for _, x := range vs {
		if x == v {
			return true
		}
	}
	return false
}

func enumRefusal(f *spec.Field) *Refusal {
	return fieldRefusal(f, "Choose one of: "+strings.Join(nonEmpty(f.Values), ", ")+".")
}

func nonEmpty(vs []string) []string {
	var out []string
	for _, v := range vs {
		if v != "" {
			out = append(out, v)
		}
	}
	return out
}

// exprSource is an expression without the "=" the file may have kept.
func exprSource(s string) string { return strings.TrimPrefix(s, "=") }

func bounds(f *spec.Field, n float64) error {
	if f.MinExclusive != nil && n <= *f.MinExclusive {
		return fieldRefusal(f, label(f.Name)+" must be more than "+fmtNum(*f.MinExclusive)+".")
	}
	if f.Min != nil && n < *f.Min {
		return fieldRefusal(f, label(f.Name)+" must be at least "+fmtNum(*f.Min)+".")
	}
	if f.Max != nil && n > *f.Max {
		return fieldRefusal(f, label(f.Name)+" must be at most "+fmtNum(*f.Max)+".")
	}
	return nil
}

// normalize checks one value against its field and answers it as stored
// ("" or nil where it is empty).
func (e *Engine) normalize(ctx context.Context, tx store.Tx, me Me, coll *spec.Collection, f *spec.Field, raw any) (any, error) {
	if raw == nil {
		return nil, nil
	}
	switch f.Type {
	case spec.TypeInt:
		if s, ok := raw.(string); ok && strings.TrimSpace(s) == "" {
			return nil, nil
		}
		n, ok := toInt(raw)
		if !ok {
			return nil, fieldRefusal(f, label(f.Name)+" must be a whole number.")
		}
		if err := bounds(f, float64(n)); err != nil {
			return nil, err
		}
		return n, nil
	case spec.TypeMoney:
		if s, ok := raw.(string); ok && strings.TrimSpace(s) == "" {
			return nil, nil
		}
		x, ok := toFloat(raw)
		if !ok {
			return nil, fieldRefusal(f, label(f.Name)+" must be an amount in rupees.")
		}
		x = round2(x)
		if err := bounds(f, x); err != nil {
			return nil, err
		}
		return x, nil
	case spec.TypeBool:
		if s, ok := raw.(string); ok && strings.TrimSpace(s) == "" {
			return nil, nil
		}
		b, ok := toBool(raw)
		if !ok {
			return nil, fieldRefusal(f, label(f.Name)+" must be yes or no.")
		}
		return b, nil
	case spec.TypeTimestamp:
		if s, ok := raw.(string); ok && strings.TrimSpace(s) == "" {
			return nil, nil
		}
		t, ok := toTime(raw)
		if !ok {
			return nil, fieldRefusal(f, label(f.Name)+" must be a date and time.")
		}
		return t, nil
	case spec.TypeRef:
		s, ok := toString(raw)
		if !ok {
			return nil, fieldRefusal(f, "That "+lower(f.Name)+" was not found.")
		}
		s = strings.TrimSpace(s)
		if s == "" {
			return nil, nil
		}
		return e.resolveRef(ctx, tx, me, f, s)
	}

	s, ok := toString(raw)
	if !ok {
		return nil, fieldRefusal(f, label(f.Name)+" must be text.")
	}
	s = strings.TrimSpace(s)
	if f.Lower || f.Type == spec.TypeEmail || f.Type == spec.TypeSlug {
		s = strings.ToLower(s)
	}
	for _, n := range f.Normalize {
		switch n {
		case "upper":
			s = strings.ToUpper(s)
		case "lower":
			s = strings.ToLower(s)
		case "no_spaces":
			s = strings.Join(strings.Fields(s), "")
		}
	}
	if f.Cut > 0 && utf8.RuneCountInString(s) > f.Cut {
		s = string([]rune(s)[:f.Cut])
	}
	if s == "" {
		return "", nil
	}
	switch f.Type {
	case spec.TypePhone:
		p, ok := normPhone(s)
		if !ok {
			return nil, fieldRefusal(f, "Enter a 10-digit mobile number.")
		}
		s = p
	case spec.TypeEmail:
		if !emailRe.MatchString(s) {
			return nil, fieldRefusal(f, "That email does not look right.")
		}
	case spec.TypeUPIID:
		if !upiRe.MatchString(s) {
			return nil, fieldRefusal(f, "That UPI ID does not look right. It is like name@bank.")
		}
	case spec.TypeTimeOfDay:
		if len(s) == 4 && s[1] == ':' {
			s = "0" + s
		}
		if !timeRe.MatchString(s) {
			return nil, fieldRefusal(f, "Enter the time as hours and minutes, like 07:00.")
		}
	case spec.TypeSlug:
		if !slugRe.MatchString(s) {
			return nil, fieldRefusal(f, label(f.Name)+" may have only small letters, digits and hyphens.")
		}
	case spec.TypeEnum:
		if !hasValue(f.Values, s) {
			return nil, enumRefusal(f)
		}
	}
	if f.Pattern != "" {
		re, err := pattern(f.Pattern)
		if err != nil {
			return nil, err
		}
		if !re.MatchString(s) {
			return nil, fieldRefusal(f, label(f.Name)+" is not valid.")
		}
	}
	if f.Max != nil && f.Cut == 0 && textual(f.Type) && float64(utf8.RuneCountInString(s)) > *f.Max {
		return nil, fieldRefusal(f, label(f.Name)+" is too long ("+fmtNum(*f.Max)+" letters at most).")
	}
	return s, nil
}

// resolveRef is a ref's stored value from what a request named: the
// target's id, its single-field key, or the field's By.
func (e *Engine) resolveRef(ctx context.Context, tx store.Tx, me Me, f *spec.Field, v string) (any, error) {
	to := e.App.Collection(f.To)
	if to == nil {
		return nil, fmt.Errorf("core: %s refers to %s, which is no collection", f.Name, f.To)
	}
	var row store.Row
	try := func(field string, val any) error {
		if row != nil {
			return nil
		}
		var r store.Row
		var err error
		if field == "id" {
			r, err = tx.Get(ctx, to.Name, val.(string))
		} else {
			r, err = tx.GetBy(ctx, to.Name, field, val)
		}
		if err == store.ErrNotFound {
			return nil
		}
		if err != nil {
			return err
		}
		row = r
		return nil
	}
	if len(to.Key) == 1 && to.Key[0] != "id" {
		if err := try(to.Key[0], keyValue(to, to.Key[0], v)); err != nil {
			return nil, err
		}
	}
	if err := try("id", v); err != nil {
		return nil, err
	}
	if f.By != "" {
		if err := try(f.By, keyValue(to, f.By, v)); err != nil {
			return nil, err
		}
	}
	if row == nil {
		return nil, fieldRefusal(f, "That "+lower(f.Name)+" was not found.")
	}
	if f.Owned {
		if own := ownerOf(me, to); to.Owner == nil || own == "" || fmt.Sprint(row[to.Owner.Field]) != own {
			return nil, fieldRefusal(f, "That "+lower(f.Name)+" is not yours.")
		}
	}
	return storedKey(to, row), nil
}

// keyValue is v as field of c stores it, for a lookup by it.
func keyValue(c *spec.Collection, field, v string) any {
	f := c.Field(field)
	if f == nil {
		return v
	}
	switch f.Type {
	case spec.TypeInt:
		if n, ok := toInt(v); ok {
			return n
		}
	case spec.TypeSlug, spec.TypeEmail:
		return strings.ToLower(v)
	case spec.TypePhone:
		if p, ok := normPhone(v); ok {
			return p
		}
	}
	return v
}

// engineValue is what the engine fills a field with on create.
func (e *Engine) engineValue(ctx context.Context, tx store.Tx, me Me, coll *spec.Collection, f *spec.Field) (any, error) {
	switch {
	case coll.Owner != nil && coll.Owner.Field == f.Name:
		own := ownerOf(me, coll)
		if me.Has("system") && own == "" {
			if f.Type == spec.TypeUser {
				return "", nil
			}
			return nil, nil
		}
		if own == "" {
			return nil, Refuse(403, CodeForbidden, "Sign in first.")
		}
		return own, nil
	case f.Type == spec.TypeUser:
		// The person who made the row: no one for the engine or the PIN.
		return me.User.ID, nil
	case f.Type == spec.TypeSequence:
		start := f.Start
		if start == 0 {
			start = 1
		}
		n, err := tx.NextSequence(ctx, coll.Name+"."+f.Name, start)
		if err != nil {
			return nil, err
		}
		return f.Prefix + strconv.FormatInt(n, 10), nil
	case f.Type == spec.TypeRandomDigits:
		n := f.Length
		if n <= 0 {
			n = 4
		}
		return randomDigits(n), nil
	}
	return zero(f), nil // a snapshot: the checkout fills it
}

func randomDigits(n int) string {
	b := make([]byte, n)
	ten := big.NewInt(10)
	for i := range b {
		d, err := rand.Int(rand.Reader, ten)
		if err != nil {
			b[i] = '0'
			continue
		}
		b[i] = byte('0' + d.Int64())
	}
	return string(b)
}

// slugTries is how many slugs uniqueSlug tries where a field gives no
// max_tries.
const slugTries = 1000

// uniqueSlug is from as a slug no row of coll has in f: "gupta-kirana",
// then "gupta-kirana-2", up to f's max_tries slugs; past them a 409 about
// the field it is made from ("Choose a different name.", where the field
// gives no taken_message; checkInput puts that in).
func (e *Engine) uniqueSlug(ctx context.Context, tx store.Tx, coll *spec.Collection, f *spec.Field, from string) (string, error) {
	tries := f.MaxTries
	if tries <= 0 {
		tries = slugTries
	}
	base := slugify(from)
	for n := 1; n <= tries; n++ {
		s := base
		if n > 1 {
			s = base + "-" + strconv.Itoa(n)
		}
		_, err := tx.GetBy(ctx, coll.Name, f.Name, s)
		if err == store.ErrNotFound {
			return s, nil
		}
		if err != nil {
			return "", err
		}
	}
	return "", &Refusal{Status: 409, Code: CodeConflict, Message: "Choose a different " + lower(f.From) + ".", Field: f.From}
}

// keepWhen empties, in row, each field whose keep_when does not hold, and
// answers the fields it emptied.
func (e *Engine) keepWhen(ctx context.Context, tx store.Tx, me Me, coll *spec.Collection, row store.Row) ([]string, error) {
	var out []string
	for _, f := range coll.Fields {
		if f.KeepWhen == "" || empty(row[f.Name]) {
			continue
		}
		ok, err := e.Expr.Bool(f.KeepWhen, e.newScope(ctx, tx, me, coll, row, nil, refDepth))
		if err != nil {
			e.logf(slog.LevelWarn, "keep_when failed", "collection", coll.Name, "field", f.Name, "error", err)
			ok = false
		}
		if !ok {
			row[f.Name] = zero(f)
			out = append(out, f.Name)
		}
	}
	return out, nil
}

// rules checks the collection's rules on row, in order.
func (e *Engine) rules(ctx context.Context, tx store.Tx, me Me, coll *spec.Collection, row store.Row) error {
	for _, r := range coll.Rules {
		s := e.newScope(ctx, tx, me, coll, row, nil, refDepth)
		ok, err := e.Expr.Bool(r.Check, s)
		if err != nil {
			// A check that cannot be shown to hold does not hold.
			e.logf(slog.LevelWarn, "rule failed to run", "collection", coll.Name, "check", r.Check, "error", err)
			ok = false
		}
		if !ok {
			return Refuse(400, CodeInvalid, e.message(r.Message, s, "That is not allowed."))
		}
	}
	return nil
}

// message fills a message's {expression} pieces, falling back to fallback
// where there is none.
func (e *Engine) message(msg string, s expr.Scope, fallback string) string {
	if msg == "" {
		return fallback
	}
	if !strings.Contains(msg, "{") {
		return msg
	}
	out, err := e.Expr.Template(msg, s)
	if err != nil {
		e.logf(slog.LevelWarn, "message failed", "message", msg, "error", err)
		return msg
	}
	return out
}

// uniqueFields are the fields of coll no two rows may share: those marked
// unique, a single-field key, and sequences.
func uniqueFields(coll *spec.Collection) []*spec.Field {
	var out []*spec.Field
	for _, f := range coll.Fields {
		if f.Unique || f.Type == spec.TypeSequence || (len(coll.Key) == 1 && coll.Key[0] == f.Name) {
			out = append(out, f)
		}
	}
	return out
}

func uniqueRefusal(coll *spec.Collection, field string) *Refusal {
	msg := "That " + lower(field) + " is taken."
	if f := coll.Field(field); f != nil && f.UniqueMessage != "" {
		msg = f.UniqueMessage
	}
	if names := strings.Split(field, ","); len(names) > 1 {
		// A key of several fields: "customer,product".
		for i, n := range names {
			names[i] = lower(n)
		}
		msg = "That " + strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1] + " are taken."
	}
	return &Refusal{Status: 409, Code: CodeConflict, Message: msg, Field: field}
}

// checkUnique refuses a value of row another row of coll holds, for the
// fields named (every unique field where names is nil).
func (e *Engine) checkUnique(ctx context.Context, tx store.Tx, coll *spec.Collection, row store.Row, self string, names map[string]bool) error {
	for _, f := range uniqueFields(coll) {
		if names != nil && !names[f.Name] {
			continue
		}
		v := row[f.Name]
		if empty(v) {
			continue
		}
		other, err := tx.GetBy(ctx, coll.Name, f.Name, v)
		if err == store.ErrNotFound {
			continue
		}
		if err != nil {
			return err
		}
		if other["id"] != self {
			return uniqueRefusal(coll, f.Name)
		}
	}
	return nil
}

// ownerFilter is the rows of coll with row's owner (every row where coll
// has no owner).
func ownerFilter(coll *spec.Collection, row store.Row) *filter.Filter {
	if coll.Owner == nil {
		return filter.All()
	}
	v := row[coll.Owner.Field]
	if empty(v) {
		return &filter.Filter{Op: filter.IsNull, Field: coll.Owner.Field}
	}
	return filter.EqOf(coll.Owner.Field, v)
}

// checkLimits refuses a person's row past the collection's per_owner limit.
func (e *Engine) checkLimits(ctx context.Context, tx store.Tx, me Me, coll *spec.Collection, row store.Row) error {
	if coll.Limits == nil || coll.Limits.PerOwner == nil || coll.Owner == nil || empty(row[coll.Owner.Field]) {
		return nil
	}
	n, err := tx.Count(ctx, coll.Name, ownerFilter(coll, row))
	if err != nil {
		return err
	}
	lim := coll.Limits.PerOwner
	if n >= int64(lim.Max) {
		msg := e.message(lim.Message, e.newScope(ctx, tx, me, coll, row, nil, refDepth),
			"You can have up to "+strconv.Itoa(lim.Max)+" of these. Delete one first.")
		return Refuse(409, CodeConflict, msg)
	}
	return nil
}

// flagFields are a collection's one_per_owner fields.
func flagFields(coll *spec.Collection) []*spec.Field {
	var out []*spec.Field
	for _, f := range coll.Fields {
		if f.OnePerOwner {
			out = append(out, f)
		}
	}
	return out
}

func truthy(v any) bool { b, _ := v.(bool); return b }

// flagBefore makes a new row the flagged one where none of its owner's is.
func (e *Engine) flagBefore(ctx context.Context, tx store.Tx, coll *spec.Collection, row store.Row) error {
	for _, f := range flagFields(coll) {
		if truthy(row[f.Name]) {
			continue
		}
		n, err := tx.Count(ctx, coll.Name, filter.AndOf(ownerFilter(coll, row), filter.EqOf(f.Name, true)))
		if err != nil {
			return err
		}
		if n == 0 {
			row[f.Name] = true
		}
	}
	return nil
}

// flagAfter unsets the flag on the owner's other rows where row has it.
func (e *Engine) flagAfter(ctx context.Context, tx store.Tx, coll *spec.Collection, row store.Row, set store.Row) error {
	for _, f := range flagFields(coll) {
		if set != nil {
			if _, ok := set[f.Name]; !ok {
				continue
			}
		}
		if !truthy(row[f.Name]) {
			continue
		}
		others, err := tx.Find(ctx, coll.Name, store.Query{Where: filter.AndOf(ownerFilter(coll, row), filter.EqOf(f.Name, true))})
		if err != nil {
			return err
		}
		for _, o := range others {
			if o["id"] == row["id"] {
				continue
			}
			if _, err := tx.Update(ctx, coll.Name, o["id"].(string), store.Row{f.Name: false}); err != nil {
				return err
			}
		}
	}
	return nil
}

// flagGone gives the flag to the owner's oldest row when the flagged row goes.
func (e *Engine) flagGone(ctx context.Context, tx store.Tx, coll *spec.Collection, row store.Row) error {
	for _, f := range flagFields(coll) {
		if !truthy(row[f.Name]) {
			continue
		}
		rest, err := tx.Find(ctx, coll.Name, store.Query{Where: ownerFilter(coll, row),
			Order: []store.Order{{Field: "created_at"}, {Field: "id"}}, Limit: 1})
		if err != nil {
			return err
		}
		if len(rest) == 0 {
			continue
		}
		if _, err := tx.Update(ctx, coll.Name, rest[0]["id"].(string), store.Row{f.Name: true}); err != nil {
			return err
		}
	}
	return nil
}

// save is Save: see helpers.go.
func (e *Engine) save(ctx context.Context, tx store.Tx, me Me, coll *spec.Collection, row store.Row, set store.Row) (store.Row, error) {
	id, _ := row["id"].(string)
	if id == "" {
		return nil, fmt.Errorf("core: save of a %s row with no id", coll.Name)
	}
	set = cloneRow(set)
	merged := cloneRow(row)
	for k, v := range set {
		merged[k] = v
	}
	emptied, err := e.keepWhen(ctx, tx, me, coll, merged)
	if err != nil {
		return nil, err
	}
	for _, k := range emptied {
		set[k] = merged[k]
	}
	// A flagged row stays flagged until another takes the flag.
	for _, f := range flagFields(coll) {
		if v, ok := set[f.Name]; ok && !truthy(v) && truthy(row[f.Name]) {
			delete(set, f.Name)
			merged[f.Name] = true
		}
	}
	if err := e.rules(ctx, tx, me, coll, merged); err != nil {
		return nil, err
	}
	names := map[string]bool{}
	for k := range set {
		names[k] = true
	}
	if err := e.checkUnique(ctx, tx, coll, merged, id, names); err != nil {
		return nil, e.fieldSentence(err, coll.Fields, e.newScope(ctx, tx, me, coll, merged, nil, refDepth))
	}
	if len(set) == 0 {
		return merged, nil
	}
	stored, err := tx.Update(ctx, coll.Name, id, set)
	if err != nil {
		return nil, e.fieldSentence(e.Refused(err), coll.Fields, e.newScope(ctx, tx, me, coll, merged, nil, refDepth))
	}
	if err := e.flagAfter(ctx, tx, coll, stored, set); err != nil {
		return nil, err
	}
	return stored, nil
}

func cloneRow(r store.Row) store.Row {
	out := make(store.Row, len(r))
	for k, v := range r {
		out[k] = v
	}
	return out
}

// sortedKeys is m's keys in order.
func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

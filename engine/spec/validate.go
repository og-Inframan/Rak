package spec

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // a zone is checked wherever the engine runs
)

// Validate is everything wrong with an app beyond its shape: refs to
// collections, roles and fields that exist, flows whose states are reached,
// a checkout whose lines collection has its refs, every expression
// compiling (through the check it is given, so spec does not import expr),
// and the rest of the format's rules. None is a valid app.
//
// compile is called with each expression, and each {piece} of a message
// one by one (SplitTemplate), with where it stands: a Problem's path,
// "collections.orders.computed.x", or for a piece its message's path,
// "collections.orders.checkout.require[1].message". What it is handed is
// always one expression, never a message to split again. Its error becomes
// a problem there. RowFilter says which paths are row filters a store
// reads rows by. A nil compile checks no expression.
func Validate(a *App, compile func(where, expr string) error) []Problem {
	if a == nil {
		return []Problem{{Message: "There is no app."}}
	}
	v := &validator{a: a, compile: compile, colls: map[string]*Collection{}, roles: map[string]bool{"anyone": true, "system": true}}
	for _, c := range a.Collections {
		if c != nil && v.colls[c.Name] == nil {
			v.colls[c.Name] = c
		}
	}
	for _, r := range a.Roles {
		if r != nil {
			v.roles[r.Name] = true
		}
	}
	v.app()
	return v.probs
}

// CheckFile is everything wrong with the app.yaml at path, as the
// planner's check tool answers it: the file's shape (Parse's problems,
// each with its line) and, where it has the right shape, Validate's. An
// empty answer is a valid app.
func CheckFile(path string, compile func(where, expr string) error) []Problem {
	data, err := os.ReadFile(path)
	if err != nil {
		return []Problem{{Message: "The app.yaml cannot be read: " + sentence(err) + "."}}
	}
	return Check(data, compile)
}

// Check is CheckFile of an app.yaml's bytes (the tools' check, which is
// sent the file): Parse's problems, and where it has the right shape,
// Validate's. Added beside CheckFile, additively.
func Check(data []byte, compile func(where, expr string) error) []Problem {
	a, err := Parse(data)
	var pe *ParseError
	switch {
	case errors.As(err, &pe):
		return pe.Problems
	case err != nil:
		return []Problem{{Message: "The app.yaml cannot be read: " + sentence(err) + "."}}
	}
	return Validate(a, compile)
}

// RowFilter says whether the expression at a path Validate checks is a row
// filter a store must read rows by (an access `where` of list, get, update
// or delete, a named filter), and of which collection: such an expression
// is also to be compiled into a filter (expr.Filter), where ErrNotSQL is a
// problem.
func RowFilter(where string) (collection string, ok bool) {
	parts := strings.Split(where, ".")
	if len(parts) < 3 || parts[0] != "collections" {
		return "", false
	}
	switch {
	case len(parts) == 6 && parts[2] == "access" && parts[5] == "where":
		switch parts[3] {
		case "list", "get", "update", "delete":
			return parts[1], true
		}
	case len(parts) == 4 && parts[2] == "filters":
		return parts[1], true
	}
	return "", false
}

// ParseDuration is a timer's `after`: a Go duration ("30m", "1h30m") that
// may start with days ("2d", "1.5d", "1d12h"), above zero.
func ParseDuration(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	orig := s
	var total time.Duration
	if i := strings.IndexByte(s, 'd'); i >= 0 {
		days, err := strconv.ParseFloat(s[:i], 64)
		if err != nil || days < 0 {
			return 0, fmt.Errorf("%q is not a duration such as 30m, 2h or 1d", orig)
		}
		total = time.Duration(days * float64(24*time.Hour))
		s = s[i+1:]
	}
	if s != "" {
		d, err := time.ParseDuration(s)
		if err != nil {
			return 0, fmt.Errorf("%q is not a duration such as 30m, 2h or 1d", orig)
		}
		total += d
	}
	if total <= 0 {
		return 0, errors.New("a duration is above zero, such as 30m, 2h or 1d")
	}
	return total, nil
}

// TemplatePart is a piece of a message: its text, or an {expression}.
type TemplatePart struct {
	Text string
	Expr string // the expression between the braces, where this is one
}

// SplitTemplate is a message as its text and its {expression} pieces, as
// expr's Template reads it: a piece ends at the brace that closes it, a
// brace in its quotes or a nested {…} (a map) staying in it; {{ and }}
// outside a piece are a brace; a lone } is text; a { never closed, and an
// empty {}, are errors.
func SplitTemplate(msg string) ([]TemplatePart, error) {
	var parts []TemplatePart
	var text strings.Builder
	for i := 0; i < len(msg); i++ {
		c := msg[i]
		switch {
		case c == '{' && i+1 < len(msg) && msg[i+1] == '{':
			text.WriteByte('{')
			i++
		case c == '}' && i+1 < len(msg) && msg[i+1] == '}':
			text.WriteByte('}')
			i++
		case c == '{':
			end := closingBrace(msg, i)
			if end < 0 {
				return nil, fmt.Errorf("the { at %q is never closed with }", clip(msg[i:]))
			}
			e := strings.TrimSpace(msg[i+1 : end])
			if e == "" {
				return nil, errors.New("it has an empty {}: put an expression in it, or take it out")
			}
			if text.Len() > 0 {
				parts = append(parts, TemplatePart{Text: text.String()})
				text.Reset()
			}
			parts = append(parts, TemplatePart{Expr: e})
			i = end
		default:
			text.WriteByte(c)
		}
	}
	if text.Len() > 0 {
		parts = append(parts, TemplatePart{Text: text.String()})
	}
	return parts, nil
}

func closingBrace(s string, open int) int {
	depth := 0
	var q byte
	for i := open; i < len(s); i++ {
		ch := s[i]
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
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func clip(s string) string {
	if r := []rune(s); len(r) > 24 {
		return string(r[:24]) + "…"
	}
	return s
}

// ── the validator ────────────────────────────────────────────────────────────

type validator struct {
	a       *App
	compile func(where, expr string) error
	colls   map[string]*Collection
	roles   map[string]bool
	probs   []Problem
}

func (v *validator) add(path, format string, args ...any) {
	v.probs = append(v.probs, Problem{Path: path, Message: fmt.Sprintf(format, args...)})
}

func sentence(err error) string {
	s := strings.TrimSpace(err.Error())
	s = strings.TrimRight(s, ".")
	return s
}

// expr checks one expression where it stands.
func (v *validator) expr(path, src string) {
	if v.compile == nil || strings.TrimSpace(src) == "" {
		return
	}
	if err := v.compile(path, src); err != nil {
		v.add(path, "The expression %s does not compile: %s.", quote(clip(src)), sentence(err))
	}
}

// required checks an expression that must be given.
func (v *validator) required(path, src, what string) {
	if strings.TrimSpace(src) == "" {
		v.add(path, "Give %s.", what)
		return
	}
	v.expr(path, src)
}

// message checks a sentence's {pieces}.
func (v *validator) message(path, msg string) {
	if msg == "" {
		return
	}
	parts, err := SplitTemplate(msg)
	if err != nil {
		v.add(path, "The message %s is not right: %s.", quote(clip(msg)), sentence(err))
		return
	}
	if v.compile == nil {
		return
	}
	for _, p := range parts {
		if p.Expr == "" {
			continue
		}
		if err := v.compile(path, p.Expr); err != nil {
			v.add(path, "The {%s} in this message does not compile: %s.", clip(p.Expr), sentence(err))
		}
	}
}

var identRE = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

func (v *validator) ident(path, name, what string) {
	switch {
	case name == "":
		v.add(path, "%s has no name.", capital(what))
	case !identRE.MatchString(name):
		v.add(path, "%s is not a name a %s may have: use lower-case letters, digits and _, starting with a letter (%s).", quote(name), what, suggestIdent(name))
	case len(name) > 63:
		v.add(path, "%s is too long a name: 63 characters at most.", quote(name))
	}
}

func suggestIdent(s string) string {
	t := strings.ToLower(s)
	t = regexp.MustCompile(`[^a-z0-9_]+`).ReplaceAllString(t, "_")
	t = strings.Trim(t, "_")
	if t == "" || !identRE.MatchString(t) {
		return "like order_items"
	}
	return "like " + t
}

// dups reports names given twice.
func (v *validator) dups(path string, names []string, what string) {
	seen := map[string]bool{}
	for _, n := range names {
		if n == "" {
			continue
		}
		if seen[n] {
			v.add(join(path, n), "There are two %s called %s; give each its own name.", what, n)
			continue
		}
		seen[n] = true
	}
}

func (v *validator) roleNames() []string {
	out := []string{"anyone"}
	for _, r := range v.a.Roles {
		if r != nil && r.Name != "" {
			out = append(out, r.Name)
		}
	}
	return out
}

func (v *validator) collNames() []string {
	var out []string
	for _, c := range v.a.Collections {
		if c != nil {
			out = append(out, c.Name)
		}
	}
	return out
}

// role checks a role a step names.
func (v *validator) role(path, r string) {
	if v.roles[r] {
		return
	}
	switch r {
	case "nobody":
		v.add(path, "nobody is said alone (delete: nobody), never among other roles; to let no one, leave the roles out.")
		return
	case "all":
		v.add(path, "all is a role's terms (owner: all), not a role. The roles are %s.", listWords(v.roleNames()))
		return
	}
	msg := fmt.Sprintf("%s is no role.", quote(r))
	if s := suggest(r, v.roleNames()); s != "" {
		msg += fmt.Sprintf(" Did you mean %s?", s)
	}
	msg += fmt.Sprintf(" The roles are %s (and system, the engine itself); declare a new one under roles.", listWords(v.roleNames()))
	v.add(path, "%s", msg)
}

// by checks the roles a step is for; none is a problem where need says so.
func (v *validator) by(path string, roles []string, need bool, what string) {
	if len(roles) == 0 {
		if need {
			v.add(path, "Say who may %s: by: <role> or by: [<role>, …].", what)
		}
		return
	}
	seen := map[string]bool{}
	for _, r := range roles {
		if seen[r] {
			v.add(path, "The role %s is given twice; give it once.", r)
			continue
		}
		seen[r] = true
		v.role(path, r)
	}
}

// coll is a collection a step names, nil (and a problem) where there is none.
func (v *validator) coll(path, name, what string) *Collection {
	if name == "" {
		v.add(path, "Name %s.", what)
		return nil
	}
	if c := v.colls[name]; c != nil {
		return c
	}
	msg := fmt.Sprintf("%s is no collection.", quote(name))
	if s := suggest(name, v.collNames()); s != "" {
		msg += fmt.Sprintf(" Did you mean %s?", s)
	}
	msg += fmt.Sprintf(" The collections are %s.", listWords(v.collNames()))
	v.add(path, "%s", msg)
	return nil
}

// ── what a collection's rows have ────────────────────────────────────────────

// columns are the names a collection's rows store: id, created_at,
// updated_at, the profile's user, its fields, its flows (and when each was
// entered) and its checkout's totals.
func columns(c *Collection) map[string]bool {
	m := map[string]bool{"id": true, "created_at": true}
	if c.Timestamps {
		m["updated_at"] = true
	}
	if c.ProfileOf != "" {
		m["user"] = true
	}
	for _, f := range c.Fields {
		if f != nil {
			m[f.Name] = true
		}
	}
	for _, f := range c.Flows {
		if f != nil {
			m[f.Name] = true
			m[f.Name+"_since"] = true
		}
	}
	if c.Checkout != nil {
		for _, t := range c.Checkout.Totals {
			if t != nil {
				m[t.Name] = true
			}
		}
	}
	return m
}

// readable are columns and computed values.
func readable(c *Collection) map[string]bool {
	m := columns(c)
	for _, x := range c.Computed {
		if x != nil {
			m[x.Name] = true
		}
	}
	return m
}

func keys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func fieldNames(c *Collection) []string {
	var out []string
	for _, f := range c.Fields {
		if f != nil {
			out = append(out, f.Name)
		}
	}
	return out
}

// fieldOf checks a declared field a step names, and answers it.
func (v *validator) fieldOf(path string, c *Collection, name, what string) *Field {
	if name == "" {
		v.add(path, "Name %s.", what)
		return nil
	}
	if f := c.Field(name); f != nil {
		return f
	}
	msg := fmt.Sprintf("%s has no field %s.", c.Name, quote(name))
	if s := suggest(name, fieldNames(c)); s != "" {
		msg += fmt.Sprintf(" Did you mean %s?", s)
	}
	msg += fmt.Sprintf(" Its fields are %s.", listWords(fieldNames(c)))
	v.add(path, "%s", msg)
	return nil
}

// column checks a name of a collection's rows (an order, a key).
func (v *validator) column(path string, c *Collection, name string, in map[string]bool) {
	if in[name] {
		return
	}
	names := keys(in)
	msg := fmt.Sprintf("%s has no %s.", c.Name, quote(name))
	if s := suggest(name, names); s != "" {
		msg += fmt.Sprintf(" Did you mean %s?", s)
	}
	msg += fmt.Sprintf(" It has %s.", listWords(names))
	v.add(path, "%s", msg)
}

// order checks a sort order: columns, "-" first for the other way.
func (v *validator) order(path string, c *Collection, order []string) {
	cols := columns(c)
	for _, o := range order {
		name := strings.TrimPrefix(strings.TrimSpace(o), "-")
		if name == "" {
			v.add(path, "An order is a field, with - before it for the other way (-id).")
			continue
		}
		v.column(path, c, name, cols)
	}
}

// ── the app ──────────────────────────────────────────────────────────────────

var appNameRE = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
var envNameRE = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)
var currencyRE = regexp.MustCompile(`^[A-Z]{3}$`)

func (v *validator) app() {
	a := v.a
	switch {
	case a.Name == "":
		v.add("app", "Give the app its name: app: <name>, in lower-case letters, digits and hyphens.")
	case !appNameRE.MatchString(a.Name):
		v.add("app", "%s is not an app name: use lower-case letters, digits and hyphens, starting with a letter.", quote(a.Name))
	}
	if a.Timezone != "" {
		if _, err := time.LoadLocation(a.Timezone); err != nil || a.Timezone == "Local" {
			v.add("timezone", "%s is not a time zone. Name one as the IANA database does, like Asia/Kolkata.", quote(a.Timezone))
		}
	}
	if a.Currency != "" && !currencyRE.MatchString(a.Currency) {
		v.add("currency", "%s is not a currency: write its three-letter code, like INR.", quote(a.Currency))
	}
	seen := map[string]bool{}
	for _, s := range a.Auth.SignIn {
		switch {
		case seen[s]:
			v.add("auth.sign_in", "%s is given twice; give it once.", s)
		case s != "phone_otp" && s != "google":
			v.add("auth.sign_in", "%s is not a way to sign in: they are phone_otp and google.", quote(s))
		}
		seen[s] = true
	}
	if a.Auth.AdminPIN != "" && !envNameRE.MatchString(a.Auth.AdminPIN) {
		v.add("auth.admin_pin", "admin_pin names the environment variable that holds the PIN, like ADMIN_PIN; %s is not one.", quote(a.Auth.AdminPIN))
	}

	var names []string
	for _, r := range a.Roles {
		if r == nil {
			continue
		}
		names = append(names, r.Name)
		v.roleDef(r)
	}
	v.dups("roles", names, "roles")

	for name := range a.Lookups {
		v.ident(join("lookups", name), name, "lookup")
	}

	names = nil
	for _, c := range a.Collections {
		if c == nil {
			continue
		}
		names = append(names, c.Name)
		v.collection(c)
	}
	v.dups("collections", names, "collections")
	v.profiles()

	names = nil
	for _, x := range a.Views {
		if x != nil {
			names = append(names, x.Name)
			v.view(x)
		}
	}
	v.dups("views", names, "views")
	names = nil
	for _, x := range a.Reports {
		if x != nil {
			names = append(names, x.Name)
			v.report(x)
		}
	}
	v.dups("reports", names, "reports")
	names = nil
	for _, x := range a.Exports {
		if x != nil {
			names = append(names, x.Name)
			v.export(x)
		}
	}
	v.dups("exports", names, "exports")
	v.by("uploads.by", a.Uploads.By, false, "upload photos")

	v.payments()

	var hooks []string
	for name := range a.Hooks {
		hooks = append(hooks, name)
	}
	sort.Strings(hooks)
	for _, h := range hooks {
		v.add(join("hooks", h), "Hooks are not built yet: say what %s does in the app.yaml itself, and leave hooks empty.", h)
	}
}

func (v *validator) roleDef(r *Role) {
	path := join("roles", r.Name)
	switch r.Name {
	case "anyone", "system":
		v.add(path, "%s is always there (anyone is no sign-in, system the engine itself); do not declare it.", r.Name)
		return
	case "nobody", "all":
		v.add(path, "%s is a word of access, not a role; call the role something else.", r.Name)
		return
	}
	v.ident(path, r.Name, "role")
	fp := join(path, "from")
	switch r.From {
	case "":
		v.add(fp, "Say where the role comes from: staff (ADMIN_STAFF), signed_in (anyone signed in), or a collection whose rows are its members.")
	case "staff", "signed_in":
		if len(r.Match) > 0 {
			v.add(join(path, "match"), "match is for a role from a collection; a %s role takes none.", r.From)
		}
		if r.Where != "" {
			v.add(join(path, "where"), "where is for a role from a collection (a condition on its member row); a %s role takes none.", r.From)
		}
		if len(r.Scope) > 0 {
			v.add(join(path, "scope"), "scope is for a role from a collection; a %s role takes none.", r.From)
		}
		if r.Profile != "" {
			if r.From != "signed_in" {
				v.add(join(path, "profile"), "profile is for a signed_in role; a staff role takes none.")
			} else if pc := v.coll(join(path, "profile"), r.Profile, "the profile collection"); pc != nil && pc.ProfileOf == "" {
				v.add(join(path, "profile"), "%s is a role's profile, so it says profile_of: users.", pc.Name)
			}
		}
	default:
		c := v.colls[r.From]
		if c == nil {
			msg := fmt.Sprintf("%s is not where a role comes from: that is staff, signed_in, or a collection.", quote(r.From))
			if s := suggest(r.From, append([]string{"staff", "signed_in"}, v.collNames()...)); s != "" {
				msg += fmt.Sprintf(" Did you mean %s?", s)
			}
			v.add(fp, "%s", msg)
			return
		}
		if r.Profile != "" {
			v.add(join(path, "profile"), "profile is for a signed_in role; a role from %s takes none.", c.Name)
		}
		mp := join(path, "match")
		if len(r.Match) == 0 {
			v.add(mp, "Say which fields of %s hold a member's phone or email: match: [phone, email] (or the RAK Kit user who made the row: match: [user], a field of type: user).", c.Name)
		}
		for _, m := range r.Match {
			if f := v.fieldOf(mp, c, m, "a field to match"); f != nil && f.Type != TypePhone && f.Type != TypeEmail && f.Type != TypeUser {
				v.add(mp, "%s.%s is %s; a person is matched by a phone or an email field. A user field (type: user) matches the RAK Kit user who made the row, whatever their phone.", c.Name, m, article(f.Type))
			}
		}
		v.dups(mp, r.Match, "fields to match called")
		v.expr(join(path, "where"), r.Where)
		for _, k := range sortedKeys(r.Scope) {
			sp := join(path, "scope."+k)
			v.ident(sp, k, "scope")
			if r.Scope[k] == "id" {
				// The member row's id: what a ref to it holds, unless it is
				// named by a key of its own.
				if len(c.Key) == 1 && c.Key[0] != "id" {
					v.add(sp, "A ref to %s holds its key %s, not its id: scope to the key (scope: { %s: %s }), so me.scope.%s compares with a ref to it.", c.Name, c.Key[0], k, c.Key[0], k)
				}
				continue
			}
			v.fieldOf(sp, c, r.Scope[k], "a field for me.scope."+k)
		}
	}
}

func sortedKeys[T any](m map[string]T) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// profiles checks every profile collection is a role's profile.
func (v *validator) profiles() {
	made := map[string]bool{}
	for _, r := range v.a.Roles {
		if r != nil && r.From == "signed_in" && r.Profile != "" {
			made[r.Profile] = true
		}
	}
	for _, c := range v.a.Collections {
		if c != nil && c.ProfileOf != "" && !made[c.Name] {
			v.add(join("collections."+c.Name, "profile_of"), "%s is a profile, but no role makes it: give a signed_in role profile: %s.", c.Name, c.Name)
		}
	}
}

// ── collections ──────────────────────────────────────────────────────────────

var fieldTypes = []string{
	TypeText, TypeSlug, TypePhone, TypeEmail, TypeUPIID, TypeTimeOfDay, TypeEnum, TypeInt,
	TypeMoney, TypeBool, TypeTimestamp, TypePhoto, TypeRef, TypeSequence, TypeRandomDigits, TypeUser,
}

// typeSynonyms are the words for a type other formats use.
var typeSynonyms = map[string]string{
	"string": TypeText, "str": TypeText, "varchar": TypeText, "textarea": TypeText,
	"integer": TypeInt, "number": TypeInt, "count": TypeInt,
	"boolean": TypeBool, "flag": TypeBool, "checkbox": TypeBool,
	"datetime": TypeTimestamp, "date": TypeTimestamp, "time": TypeTimestamp,
	"decimal": TypeMoney, "float": TypeMoney, "price": TypeMoney, "currency": TypeMoney, "amount": TypeMoney,
	"image": TypePhoto, "picture": TypePhoto, "file": TypePhoto, "upload": TypePhoto,
	"reference": TypeRef, "relation": TypeRef, "foreign_key": TypeRef, "link": TypeRef,
	"choice": TypeEnum, "select": TypeEnum, "options": TypeEnum,
	"mobile": TypePhone, "phone_number": TypePhone, "upi": TypeUPIID,
	"user_id": TypeUser, "uid": TypeUser, "account": TypeUser,
}

func isType(t string) bool {
	for _, x := range fieldTypes {
		if x == t {
			return true
		}
	}
	return false
}

func lengthy(t string) bool {
	switch t {
	case TypeText, TypeSlug, TypePhone, TypeEmail, TypeUPIID:
		return true
	}
	return false
}

func numeric(t string) bool { return t == TypeInt || t == TypeMoney }

// article is a type with "a" or "an" before it.
func article(t string) string {
	if t != "" && strings.ContainsRune("aeio", rune(t[0])) {
		return "an " + t
	}
	return "a " + t
}

var reservedFields = map[string]string{
	"id":         "every row has an id",
	"created_at": "every row has created_at",
	"updated_at": "timestamps: true gives updated_at",
}

func (v *validator) collection(c *Collection) {
	path := "collections." + c.Name
	v.ident(path, c.Name, "collection")
	if c.Name == "users" {
		v.add(path, "users is RAK Kit's sign-ins; call the collection something else, and make it profile_of: users where it is people.")
	}

	var names []string
	for _, f := range c.Fields {
		if f == nil {
			continue
		}
		fp := join(path, "fields."+f.Name)
		names = append(names, f.Name)
		if why, ok := reservedFields[f.Name]; ok {
			v.add(fp, "%s is the engine's own (%s); call the field something else.", f.Name, why)
		}
		if f.Name == "user" && c.ProfileOf != "" {
			v.add(fp, "A profile has a hidden user field of its own; call this field something else.")
		}
		if strings.HasSuffix(f.Name, "_since") && c.Flow(strings.TrimSuffix(f.Name, "_since")) != nil {
			v.add(fp, "%s is when the flow %s was entered, kept by the engine; call the field something else.", f.Name, strings.TrimSuffix(f.Name, "_since"))
		}
		v.field(fp, c, f, false)
	}
	v.dups(join(path, "fields"), names, "fields")
	if len(c.Fields) == 0 {
		v.add(join(path, "fields"), "%s has no fields; give it at least one.", c.Name)
	}

	for _, k := range c.Key {
		v.fieldOf(join(path, "key"), c, k, "a key field")
	}
	v.dups(join(path, "key"), c.Key, "key fields")

	if c.ProfileOf != "" && c.ProfileOf != "users" {
		v.add(join(path, "profile_of"), "profile_of is users (a person's profile), not %s.", quote(c.ProfileOf))
	}
	if c.Owner != nil {
		op := join(path, "owner")
		f := v.fieldOf(join(op, "field"), c, c.Owner.Field, "the owner's field")
		switch c.Owner.Is {
		case "me.profile":
			if f == nil {
				break
			}
			if f.Type == TypeUser {
				v.add(join(op, "is"), "owner.is is me.profile for a ref to the person's profile; %s is a user field (the RAK Kit user who made the row), so write is: me.id.", f.Name)
			} else if f.Type != TypeRef {
				v.add(join(op, "field"), "The owner's field %s is %s; it is a ref to the person's profile (type: ref, to: <profile collection>), or a user field (type: user) with is: me.id.", f.Name, article(f.Type))
			} else if t := v.colls[f.To]; t != nil && t.ProfileOf == "" {
				v.add(join(op, "field"), "The owner's field %s points to %s, which is no profile; point it to the profile collection (the one with profile_of: users).", f.Name, t.Name)
			}
		case "me.id":
			if f != nil && f.Type != TypeUser {
				v.add(join(op, "is"), "owner.is is me.profile for a ref to the person's profile, as %s is %s; me.id is for a user field (type: user), the RAK Kit user who made the row.", f.Name, article(f.Type))
			}
		default:
			v.add(join(op, "is"), "owner.is is me.profile (the person's profile row) or me.id (the RAK Kit user, for a field of type: user), not %s.", quote(c.Owner.Is))
		}
	}
	if c.Singleton {
		if len(c.Seed) > 1 {
			v.add(join(path, "seed"), "%s is a singleton, one row only, but its seed has %d rows.", c.Name, len(c.Seed))
		}
		if c.Owner != nil {
			v.add(join(path, "singleton"), "A singleton is one row for the app; it has no owner.")
		}
	}

	cols := columns(c)
	names = nil
	for _, x := range c.Computed {
		if x == nil {
			continue
		}
		xp := join(path, "computed."+x.Name)
		names = append(names, x.Name)
		v.ident(xp, x.Name, "computed value")
		if cols[x.Name] {
			v.add(xp, "%s is already a field of %s; call the computed value something else.", x.Name, c.Name)
		}
		v.required(xp, x.Expr, "the expression it is worked out by")
	}
	v.dups(join(path, "computed"), names, "computed values")

	for i, r := range c.Rules {
		if r != nil {
			v.rule(index(join(path, "rules"), i), r)
		}
	}
	if c.Limits != nil && c.Limits.PerOwner != nil {
		lp := join(path, "limits.per_owner")
		if c.Owner == nil {
			v.add(lp, "per_owner limits the rows a person owns, but %s has no owner.", c.Name)
		}
		if c.Limits.PerOwner.Max <= 0 {
			v.add(join(lp, "max"), "Give the most rows a person may have, above 0.")
		}
		if c.Limits.PerOwner.Message == "" {
			v.add(join(lp, "message"), "Give the sentence a person reads at the limit.")
		}
		v.message(join(lp, "message"), c.Limits.PerOwner.Message)
	}

	v.access(path, c)
	if c.Empty {
		ep := join(path, "empty_message")
		takes := len(c.Access.Update) > 0 && c.Access.Via == ""
		for _, a := range c.Actions {
			if a != nil && a.Empty && a.EmptyMessage == "" && c.EmptyMessage != "" {
				takes = true
			}
		}
		if !takes {
			v.add(ep, "empty_message refuses an update that sends nothing to change (and is the sentence of an action with empty_message: true), but no one updates %s and none of its actions takes it; leave it out.", c.Name)
		}
		v.message(ep, c.EmptyMessage)
	}

	names = nil
	for _, x := range c.Actions {
		if x != nil {
			names = append(names, x.Name)
			v.action(join(path, "actions."+x.Name), c, x)
		}
	}
	v.dups(join(path, "actions"), names, "actions")

	names = nil
	for _, f := range c.Flows {
		if f != nil {
			names = append(names, f.Name)
			v.flow(join(path, "flows."+f.Name), c, f)
		}
	}
	v.dups(join(path, "flows"), names, "flows")

	if c.Checkout != nil {
		v.checkout(join(path, "checkout"), c, c.Checkout)
	}
	if c.Pay != nil {
		v.pay(join(path, "pay"), c, c.Pay)
	}

	names = nil
	for _, x := range c.Filters {
		if x == nil {
			continue
		}
		xp := join(path, "filters."+x.Name)
		names = append(names, x.Name)
		v.ident(xp, x.Name, "filter")
		v.required(xp, x.Expr, "the condition the filter keeps rows by")
	}
	v.dups(join(path, "filters"), names, "filters")

	v.order(join(path, "order"), c, c.Order)

	for i, row := range c.Seed {
		rp := index(join(path, "seed"), i)
		for _, k := range sortedKeys(row) {
			f := c.Field(k)
			if f == nil {
				if c.Flow(k) != nil {
					continue
				}
				msg := fmt.Sprintf("This seed row gives %s, which is no field of %s.", quote(k), c.Name)
				if s := suggest(k, fieldNames(c)); s != "" {
					msg += fmt.Sprintf(" Did you mean %s?", s)
				}
				msg += fmt.Sprintf(" Its fields are %s.", listWords(fieldNames(c)))
				v.add(rp, "%s", msg)
				continue
			}
			if f.Type == TypeRef || f.Type == TypeSequence || f.Type == TypeRandomDigits {
				continue
			}
			if f.Type == TypeUser {
				v.add(join(rp, k), "%s is the person who made the row, filled by the engine (empty for a seed); leave it out of the seed, and move a live app's users in with its import.sql.", k)
				continue
			}
			if msg := literalProblem(f, row[k]); msg != "" {
				v.add(join(rp, k), "%s", msg)
			}
		}
	}
}

// checks are an action's or a transition's checks, each a rule.
func (v *validator) checks(path string, cs []*Rule) {
	for i, r := range cs {
		if r != nil {
			v.rule(index(path, i), r)
		}
	}
}

func (v *validator) rule(path string, r *Rule) {
	v.required(join(path, "check"), r.Check, "the condition to check")
	if r.Message == "" {
		v.add(join(path, "message"), "Give the sentence a person reads when the check fails.")
	}
	v.message(join(path, "message"), r.Message)
}

// field checks a collection's field, or an input field (input).
func (v *validator) field(path string, c *Collection, f *Field, input bool) {
	v.ident(path, f.Name, "field")
	if f.Like != "" {
		if !input {
			v.add(join(path, "field"), "field: takes a field's definition, and only an input does that.")
		} else if c.Field(f.Like) == nil {
			v.fieldOf(join(path, "field"), c, f.Like, "the field it takes")
			return
		}
	}
	tp := join(path, "type")
	switch {
	case f.Type == "":
		v.add(tp, "Give the field its type: one of %s.", listWords(fieldTypes))
		return
	case !isType(f.Type):
		msg := fmt.Sprintf("%s is not a type.", quote(f.Type))
		if s := typeSynonyms[strings.ToLower(f.Type)]; s != "" {
			msg += fmt.Sprintf(" Did you mean %s?", s)
		} else if s := suggest(f.Type, fieldTypes); s != "" {
			msg += fmt.Sprintf(" Did you mean %s?", s)
		}
		msg += fmt.Sprintf(" The types are %s.", listWords(fieldTypes))
		v.add(tp, "%s", msg)
		return
	}
	t := f.Type
	not := func(key, forWhat string) {
		v.add(join(path, key), "%s is for %s; %s field takes none.", key, forWhat, article(t))
	}
	if f.Min != nil && !numeric(t) {
		not("min", "a number (int or money)")
	}
	if f.MinExclusive != nil && !numeric(t) {
		not("min_exclusive", "a number (int or money)")
	}
	if f.Max != nil && !numeric(t) && !lengthy(t) {
		not("max", "a number's most, or a text's length")
	}
	if f.Max != nil && *f.Max < 0 && lengthy(t) {
		v.add(join(path, "max"), "A text's max is its length in characters, 0 or more.")
	}
	lo := f.Min
	if lo == nil {
		lo = f.MinExclusive
	}
	if lo != nil && f.Max != nil && numeric(t) && *lo > *f.Max {
		v.add(path, "Its least (%v) is above its most (%v).", *lo, *f.Max)
	}
	if f.Min != nil && f.MinExclusive != nil {
		v.add(path, "Give min or min_exclusive, not both.")
	}
	if f.Pattern != "" {
		if !lengthy(t) {
			not("pattern", "text")
		} else if _, err := regexp.Compile(f.Pattern); err != nil {
			v.add(join(path, "pattern"), "The pattern %s is not a regular expression: %s.", quote(f.Pattern), sentence(err))
		}
	}
	for _, n := range f.Normalize {
		if !lengthy(t) {
			not("normalize", "text")
			break
		}
		if n != "upper" && n != "no_spaces" {
			v.add(join(path, "normalize"), "%s is not a way to normalize: they are upper and no_spaces (lower: true lower-cases).", quote(n))
		}
	}
	if f.Lower && !lengthy(t) {
		not("lower", "text")
	}
	if f.Cut != 0 {
		if !lengthy(t) {
			not("cut", "text")
		} else if f.Cut < 0 {
			v.add(join(path, "cut"), "cut is how many characters a text is cut to, above 0.")
		}
	}
	if t == TypeEnum {
		if len(f.Values) == 0 {
			v.add(join(path, "values"), "An enum lists its values: values: [a, b].")
		}
		seen := map[string]bool{}
		for _, x := range f.Values {
			if seen[x] {
				v.add(join(path, "values"), "The value %s is given twice; give it once.", quote(x))
			}
			seen[x] = true
		}
	} else if len(f.Values) > 0 {
		not("values", "an enum")
	}
	if f.From != "" {
		if t != TypeSlug {
			not("from", "a slug (made from another field)")
		} else if input {
			v.add(join(path, "from"), "An input's slug is sent; from is for a collection's field.")
		} else if src := v.fieldOf(join(path, "from"), c, f.From, "the field the slug is made from"); src != nil && src.Name == f.Name {
			v.add(join(path, "from"), "A slug is made from another field, not itself.")
		}
	}
	if f.MaxTries != 0 || f.TakenMessage != "" {
		key := "max_tries"
		if f.MaxTries == 0 {
			key = "taken_message"
		}
		switch {
		case t != TypeSlug || f.From == "" || input:
			v.add(join(path, key), "%s is for a slug made from another field (type: slug, from: <field>): how many slugs are tried, and the sentence when they are all taken.", key)
		case f.MaxTries < 0 || f.MaxTries > 1000:
			v.add(join(path, "max_tries"), "max_tries is how many slugs are tried, 1 to 1000 (1000 where unset).")
		}
	}
	if f.Country != "" {
		if t != TypePhone {
			not("country", "a phone")
		} else if f.Country != "IN" {
			v.add(join(path, "country"), "%s is not a country the engine knows phones of yet: it knows IN.", quote(f.Country))
		}
	}
	if t == TypeRef {
		if f.To == "" {
			v.add(join(path, "to"), "A ref names the collection it points to: to: <collection>.")
		} else if f.To == "users" {
			v.add(join(path, "to"), "users is RAK Kit's sign-ins, not a collection: point the ref to the profile collection instead.")
		} else if to := v.coll(join(path, "to"), f.To, "the collection it points to"); to != nil {
			if f.By != "" {
				v.column(join(path, "by"), to, f.By, columns(to))
			}
			if f.Owned && to.Owner == nil {
				v.add(join(path, "owned"), "owned means the row pointed to is the person's own, but %s has no owner.", to.Name)
			}
		}
		switch f.OnDelete {
		case "", "cascade", "set_null", "refuse":
		default:
			v.add(join(path, "on_delete"), "%s is not what happens on delete: it is cascade, set_null, or refuse (the default).", quote(f.OnDelete))
		}
		if f.OnDelete == "set_null" && f.Required {
			v.add(join(path, "on_delete"), "set_null empties the ref, but the field is required: make it optional, or cascade.")
		}
	} else {
		if f.To != "" {
			not("to", "a ref")
		}
		if f.By != "" {
			not("by", "a ref")
		}
		if f.OnDelete != "" {
			not("on_delete", "a ref")
		}
		if f.Owned {
			not("owned", "a ref")
		}
	}
	if f.OnePerOwner {
		if t != TypeBool {
			not("one_per_owner", "a bool")
		} else if c.Owner == nil {
			v.add(join(path, "one_per_owner"), "one_per_owner keeps one of a person's rows flagged, but %s has no owner.", c.Name)
		}
	}
	if (f.Prefix != "" || f.Start != 0) && t != TypeSequence {
		if f.Prefix != "" {
			not("prefix", "a sequence")
		}
		if f.Start != 0 {
			not("start", "a sequence")
		}
	}
	if f.Start < 0 {
		v.add(join(path, "start"), "A sequence starts at 0 or more.")
	}
	if f.Length != 0 && t != TypeRandomDigits {
		not("length", "random_digits")
	}
	if t == TypeRandomDigits && (f.Length < 0 || f.Length > 18) {
		v.add(join(path, "length"), "random_digits makes 1 to 18 digits; give length: 4, say.")
	}
	if t == TypeUser {
		switch {
		case input:
			v.add(tp, "A user field is the person who made the row, filled by the engine; an input takes none (a ref, or me.id in an expression, says who).")
		case c.ProfileOf != "":
			v.add(tp, "A profile is a person's own row, and its hidden user is them; it needs no user field.")
		}
	}
	if f.Required && f.Optional {
		v.add(path, "The field is both required and optional; it is one or the other.")
	}
	if f.Snapshot != "" {
		if input {
			v.add(join(path, "snapshot"), "snapshot is for a field of the collection, copied at checkout.")
		} else if c.Checkout == nil {
			v.add(join(path, "snapshot"), "A snapshot is copied at checkout, but %s has no checkout.", c.Name)
		}
		v.expr(join(path, "snapshot"), f.Snapshot)
	}
	v.expr(join(path, "keep_when"), f.KeepWhen)
	if f.Default != nil {
		dp := join(path, "default")
		switch {
		case t == TypeSequence || t == TypeRandomDigits:
			v.add(dp, "%s is made by the engine; it takes no default.", capital(article(t)))
		case t == TypeUser:
			v.add(dp, "A user field is the person who made the row, filled by the engine; it takes no default.")
		case f.Default.IsExpr():
			v.expr(dp, f.Default.Expr)
		default:
			if msg := literalProblem(f, f.Default.Literal); msg != "" {
				v.add(dp, "%s", msg)
			}
		}
	}
	if f.UniqueMessage != "" && input {
		v.add(join(path, "unique"), "unique is for a field of the collection, not an input.")
	}
	v.message(join(path, "message"), f.Message)
	v.message(join(path, "required"), f.RequiredMessage)
	v.message(join(path, "unique"), f.UniqueMessage)
	v.message(join(path, "taken_message"), f.TakenMessage)
}

var timeOfDayRE = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)

// literalProblem is what is wrong with a literal value for a field, "" for
// nothing.
func literalProblem(f *Field, val any) string {
	if val == nil {
		return ""
	}
	if b, ok := val.(bool); ok && f.Type != TypeBool {
		return fmt.Sprintf("This is %v, not a word; for the word %s, write it in quotes.", b, quote(fmt.Sprint(b)))
	}
	switch f.Type {
	case TypeEnum:
		s := fmt.Sprint(val)
		for _, x := range f.Values {
			if x == s {
				return ""
			}
		}
		return fmt.Sprintf("%s is not one of the values of %s: %s.", quote(s), f.Name, listWords(quoted(f.Values)))
	case TypeInt:
		switch x := val.(type) {
		case int64, int:
			return ""
		case float64:
			if x == float64(int64(x)) {
				return ""
			}
		}
		return fmt.Sprintf("%v is not a whole number, and %s is an int.", val, f.Name)
	case TypeMoney:
		switch val.(type) {
		case int64, int, float64:
			return ""
		}
		return fmt.Sprintf("%v is not an amount of money, and %s is money: write a number.", val, f.Name)
	case TypeBool:
		if _, ok := val.(bool); !ok {
			return fmt.Sprintf("%v is not true or false, and %s is a bool.", val, f.Name)
		}
	case TypeTimeOfDay:
		if s, ok := val.(string); !ok || !timeOfDayRE.MatchString(s) {
			return fmt.Sprintf("%v is not a time of day: write hours and minutes in quotes, like \"07:00\".", val)
		}
	case TypeTimestamp:
		if s, ok := val.(string); ok && !isTimestamp(s) {
			return fmt.Sprintf("%s is not a time: for the moment the row is made write \"=now\" (an expression), or a time like \"2026-01-31T10:00:00+05:30\".", quote(s))
		}
	}
	return ""
}

// isTimestamp says s is a time as a request may send one (core reads
// these layouts).
func isTimestamp(s string) bool {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999Z07:00", "2006-01-02T15:04:05", "2006-01-02 15:04:05"} {
		if _, err := time.Parse(layout, strings.TrimSpace(s)); err == nil {
			return true
		}
	}
	return false
}

func quoted(ws []string) []string {
	out := make([]string, len(ws))
	for i, w := range ws {
		out[i] = quote(w)
	}
	return out
}

// assigns checks a `set`.
func (v *validator) assigns(path string, c *Collection, set []*Assign) {
	var names []string
	for _, as := range set {
		if as == nil {
			continue
		}
		ap := join(path, as.Field)
		names = append(names, as.Field)
		if c.Flow(as.Field) != nil && c.Field(as.Field) == nil {
			v.add(ap, "%s is a flow's state: a transition moves it, never a set.", as.Field)
			continue
		}
		f := v.fieldOf(ap, c, as.Field, "the field to set")
		if f == nil {
			continue
		}
		if f.Type == TypeSequence || f.Type == TypeRandomDigits {
			v.add(ap, "%s is made by the engine; nothing sets it.", f.Name)
			continue
		}
		if f.Type == TypeUser {
			v.add(ap, "%s is the person who made the row, filled by the engine; nothing sets it (a ref, or a text set to \"=me.id\", keeps who did a step).", f.Name)
			continue
		}
		if as.Value.IsExpr() {
			v.expr(ap, as.Value.Expr)
		} else if msg := literalProblem(f, as.Value.Literal); msg != "" {
			v.add(ap, "%s", msg)
		}
	}
	v.dups(path, names, "values set for")
}

func (v *validator) inputs(path string, c *Collection, in []*Field) {
	var names []string
	for _, f := range in {
		if f != nil {
			names = append(names, f.Name)
			v.field(join(path, f.Name), c, f, true)
		}
	}
	v.dups(path, names, "inputs")
}

// ── access ───────────────────────────────────────────────────────────────────

func (v *validator) access(path string, c *Collection) {
	a := c.Access
	ap := join(path, "access")
	if a.Via != "" {
		vp := join(ap, "via")
		if f := v.fieldOf(vp, c, a.Via, "the ref its rows are read with"); f != nil {
			if f.Type != TypeRef {
				v.add(vp, "via names a ref to the row these are read with; %s is %s.", f.Name, article(f.Type))
			}
		}
		for _, op := range []struct {
			name string
			g    Grants
		}{{"list", a.List}, {"get", a.Get}, {"create", a.Create}, {"update", a.Update}, {"delete", a.Delete}} {
			if len(op.g) > 0 {
				v.add(join(ap, op.name), "Rows read via %s take its access, and only the engine writes them; give %s no access of its own.", a.Via, op.name)
			}
		}
	}
	for _, x := range a.Expand {
		ep := join(ap, "expand")
		if f := c.Field(x); f != nil {
			if f.Type != TypeRef {
				v.add(ep, "expand reads in a ref or a collection that refers to %s; %s is %s.", c.Name, x, article(f.Type))
			}
			continue
		}
		if o := v.colls[x]; o != nil {
			refers := false
			for _, of := range o.Fields {
				if of != nil && of.Type == TypeRef && of.To == c.Name {
					refers = true
				}
			}
			if !refers {
				v.add(ep, "%s has no ref to %s, so it cannot be read in with it.", x, c.Name)
			}
			continue
		}
		v.add(ep, "%s is neither a ref of %s nor a collection that refers to it.", quote(x), c.Name)
	}
	v.dups(join(ap, "expand"), a.Expand, "expands of")

	for _, op := range []struct {
		name string
		g    Grants
	}{{"list", a.List}, {"get", a.Get}, {"create", a.Create}, {"update", a.Update}, {"delete", a.Delete}} {
		for _, role := range sortedKeys(op.g) {
			g := op.g[role]
			gp := join(ap, op.name+"."+role)
			v.role(gp, role)
			if g == nil {
				continue
			}
			v.expr(join(gp, "where"), g.Where)
			if len(g.Fields) > 0 && op.name != "update" {
				v.add(join(gp, "fields"), "fields limits what an update may change; %s takes none.", op.name)
			}
			for _, f := range g.Fields {
				v.fieldOf(join(gp, "fields"), c, f, "a field the role may change")
			}
			v.dups(join(gp, "fields"), g.Fields, "fields called")
			if op.name != "list" {
				if len(g.Order) > 0 {
					v.add(join(gp, "order"), "order shapes a list; %s takes none.", op.name)
				}
				if g.Limit != 0 {
					v.add(join(gp, "limit"), "limit shapes a list; %s takes none.", op.name)
				}
			}
			v.order(join(gp, "order"), c, g.Order)
			if g.Limit < 0 || g.Limit > 200 {
				v.add(join(gp, "limit"), "A list's limit is 1 to 200.")
			}
			if g.By != "" {
				if op.name == "list" || op.name == "create" {
					v.add(join(gp, "by"), "by names a row in a path, for get, update and delete; %s takes none.", op.name)
				} else {
					v.column(join(gp, "by"), c, g.By, columns(c))
				}
			}
		}
	}
}

// ── actions and flows ────────────────────────────────────────────────────────

func (v *validator) action(path string, c *Collection, a *Action) {
	v.ident(path, a.Name, "action")
	v.by(join(path, "by"), a.By, true, "take the action")
	v.expr(join(path, "when"), a.When)
	if a.Refused != "" && a.When == "" {
		v.add(join(path, "refused"), "refused is the sentence when the action's when does not hold, but it has no when; give it one (when: <a condition on the row>), or leave refused out.")
	}
	v.message(join(path, "refused"), a.Refused)
	v.inputs(join(path, "input"), c, a.Input)
	v.checks(join(path, "checks"), a.Checks)
	if a.Empty && len(a.Input) == 0 {
		v.add(join(path, "empty_message"), "empty_message refuses a request that sends none of the action's input, but the action takes no input; leave it out (or give it an input).")
	}
	v.message(join(path, "empty_message"), a.EmptyMessage)
	if len(a.Set) == 0 && len(a.Creates) == 0 {
		v.add(join(path, "set"), "The action sets nothing: say what it changes with set: {field: value}.")
	}
	v.creates(join(path, "create"), c, a.Creates)
	v.assigns(join(path, "set"), c, a.Set)
	v.createdRefs(path, c, a.Creates, a.Set)
}

// creates checks a step's `create`: each row it makes in another
// collection.
func (v *validator) creates(path string, c *Collection, cs []*Create) {
	if len(cs) > 0 && readable(c)["created"] {
		v.add(path, "created names the rows this step makes, in its set, and %s has a field created too; call the field something else.", c.Name)
	}
	var names []string
	for i, x := range cs {
		if x == nil {
			continue
		}
		cp := join(path, x.Name)
		names = append(names, x.Name)
		v.ident(cp, x.Name, "create")
		v.expr(join(cp, "when"), x.When)
		v.createdRefsOf(cp, cs[:i], "when", x.When)
		for _, as := range x.Set {
			if as != nil && as.Value.IsExpr() {
				v.createdRefsOf(join(cp, "set."+as.Field), cs[:i], "set", as.Value.Expr)
			}
		}
		ip := join(cp, "into")
		if x.Into == "" {
			v.add(ip, "Name the collection the row is made in: into: <collection>.")
			continue
		}
		into := v.coll(ip, x.Into, "the collection the row is made in")
		if into == nil {
			continue
		}
		if into.ProfileOf != "" {
			v.add(ip, "%s is a profile, made at a person's first sign-in; a step makes none.", into.Name)
			continue
		}
		sp := join(cp, "set")
		given := map[string]bool{}
		for _, as := range x.Set {
			if as == nil {
				continue
			}
			given[as.Field] = true
			f := into.Field(as.Field)
			switch {
			case f == nil:
			case into.Owner != nil && into.Owner.Field == f.Name:
				v.add(join(sp, f.Name), "%s is %s's owner, filled by the engine with the person taking the step; leave it out of set.", f.Name, into.Name)
			case f.Snapshot != "":
				v.add(join(sp, f.Name), "%s is copied at %s's checkout; a create sets it not.", f.Name, into.Name)
			}
		}
		v.assigns(sp, into, x.Set)
		for _, f := range into.Fields {
			if f == nil || given[f.Name] || f.Default != nil || (f.Type == TypeSlug && f.From != "") ||
				f.Type == TypeSequence || f.Type == TypeRandomDigits || f.Type == TypeUser || f.Snapshot != "" ||
				(into.Owner != nil && into.Owner.Field == f.Name) || into.Flow(f.Name) != nil {
				continue
			}
			switch {
			case f.Required:
				v.add(sp, "%s.%s is required, and this create gives it no value: set it (set: { %s: … }).", into.Name, f.Name, f.Name)
			case f.Type == TypeEnum && len(f.Values) > 0 && !hasValue(f.Values, ""):
				v.add(sp, "%s.%s is an enum with no empty value and no default, and this create gives it none: set it (set: { %s: %s }).", into.Name, f.Name, f.Name, f.Values[0])
			}
		}
	}
	v.dups(path, names, "creates called")
}

var createdRE = regexp.MustCompile(`\bcreated\s*\.\s*([A-Za-z_][A-Za-z0-9_]*)`)

// createdRefs checks a step's set reads only rows the step makes
// (created.<name>): where the step makes none and the row has a field
// created, created.<x> is that field's, as it always was.
func (v *validator) createdRefs(path string, c *Collection, cs []*Create, set []*Assign) {
	if len(cs) == 0 && readable(c)["created"] {
		return
	}
	for _, as := range set {
		if as != nil && as.Value.IsExpr() {
			v.createdRefsOf(join(path, "set."+as.Field), cs, "set", as.Value.Expr)
		}
	}
}

// createdRefsOf checks each created.<name> src reads is one of before.
func (v *validator) createdRefsOf(path string, before []*Create, where, src string) {
	for _, m := range createdRE.FindAllStringSubmatch(src, -1) {
		found := false
		var names []string
		for _, x := range before {
			if x != nil {
				names = append(names, x.Name)
				if x.Name == m[1] {
					found = true
				}
			}
		}
		if found {
			continue
		}
		if len(names) == 0 {
			v.add(path, "created.%s is a row this step makes, but it makes none before this %s: say it in create: (create: { %s: { into: <collection>, set: {…} } }).", m[1], where, m[1])
			continue
		}
		msg := fmt.Sprintf("created.%s is no row this step makes before this %s.", m[1], where)
		if sg := suggest(m[1], names); sg != "" {
			msg += fmt.Sprintf(" Did you mean %s?", sg)
		}
		msg += fmt.Sprintf(" It makes %s.", listWords(names))
		v.add(path, "%s", msg)
	}
}

// systemOnly says roles are the system alone.
func systemOnly(roles []string) bool { return len(roles) == 1 && roles[0] == "system" }

func hasRole(roles []string, r string) bool {
	for _, x := range roles {
		if x == r {
			return true
		}
	}
	return false
}

func sameFields(a, b []*Field) bool { return len(a) > 0 && len(a) == len(b) && &a[0] == &b[0] }

func sameAssigns(a, b []*Assign) bool { return len(a) > 0 && len(a) == len(b) && &a[0] == &b[0] }

func sameWords(a, b []string) bool { return len(a) > 0 && len(a) == len(b) && &a[0] == &b[0] }

func sameRules(a, b []*Rule) bool { return len(a) > 0 && len(a) == len(b) && &a[0] == &b[0] }

func sameCreates(a, b []*Create) bool { return len(a) > 0 && len(a) == len(b) && &a[0] == &b[0] }

// reached are the states a flow's rows can be in: where it starts, where
// its transitions go, and where another flow's on_enter moves it.
func reached(c *Collection, f *Flow) map[string]bool {
	m := map[string]bool{}
	for _, s := range initialStates(f.Initial) {
		m[s] = true
	}
	for _, t := range f.Transitions {
		if t != nil {
			m[t.To] = true
		}
	}
	return m
}

func (v *validator) flow(path string, c *Collection, f *Flow) {
	v.ident(path, f.Name, "flow")
	for _, x := range c.Computed {
		if x != nil && x.Name == f.Name {
			v.add(path, "%s is also a computed value of %s; call one of them something else.", f.Name, c.Name)
		}
	}
	if c.Checkout != nil {
		for _, t := range c.Checkout.Totals {
			if t != nil && t.Name == f.Name {
				v.add(path, "%s is also a checkout total of %s; call one of them something else.", f.Name, c.Name)
			}
		}
	}
	// A declared field of the flow's name is its state, an enum of its states.
	var states map[string]bool
	if ff := c.Field(f.Name); ff != nil {
		if ff.Type != TypeEnum {
			v.add(path, "%s has a field %s that is %s; a flow's field is its state: make it an enum of the flow's states, or leave it out.", c.Name, f.Name, article(ff.Type))
		} else {
			states = map[string]bool{}
			for _, s := range ff.Values {
				states[s] = true
			}
		}
	}
	reach := reached(c, f)
	for _, o := range c.Flows {
		if o == nil {
			continue
		}
		for _, effects := range o.OnEnter {
			for _, e := range effects {
				if e != nil && e.Transition != nil && e.Transition.Flow == f.Name {
					reach[e.Transition.To] = true
				}
			}
		}
	}
	// Where the flow starts by an expression that names no state, where it
	// may start is not known, and a state is not judged unreached.
	reachKnown := !f.Initial.IsExpr() || len(initialStates(f.Initial)) > 0
	// state checks a state the flow names.
	state := func(p, s, what string) {
		if s == "" {
			v.add(p, "Name %s.", what)
			return
		}
		if states != nil {
			if !states[s] {
				v.add(p, "%s is not a state of %s: its field %s.%s is an enum of %s.", quote(s), f.Name, c.Name, f.Name, listWords(quoted(c.Field(f.Name).Values)))
			}
			return
		}
		if !reach[s] && reachKnown {
			var known []string
			for _, x := range f.States {
				if reach[x] {
					known = append(known, x)
				}
			}
			v.add(p, "%s is not a state of %s: no transition goes there and the flow does not start there. Its states are %s.", quote(s), f.Name, listWords(quoted(known)))
		}
	}

	ip := join(path, "initial")
	switch {
	case !f.Initial.IsExpr() && f.Initial.Literal == nil:
		v.add(ip, "Say the state a row starts in: initial: <state>.")
	case f.Initial.IsExpr():
		v.expr(ip, f.Initial.Expr)
		if states != nil {
			for _, s := range initialStates(f.Initial) {
				state(ip, s, "the state it starts in")
			}
		}
	default:
		if s, ok := f.Initial.Literal.(string); !ok {
			v.add(ip, "A state is a word, not %v.", f.Initial.Literal)
		} else {
			state(ip, s, "the state it starts in")
		}
	}
	if f.History != "" {
		hp := join(path, "history")
		if h := v.coll(hp, f.History, "the collection a step is kept in"); h != nil {
			ref := false
			for _, hf := range h.Fields {
				if hf != nil && hf.Type == TypeRef && hf.To == c.Name {
					ref = true
				}
			}
			if !ref {
				v.add(hp, "%s keeps the steps of %s, so it has a ref to %s (type: ref, to: %s).", h.Name, f.Name, c.Name, c.Name)
			}
			if sf := h.Field("status"); sf == nil {
				v.add(hp, "%s keeps the steps of %s, so it has a status field (type: text).", h.Name, f.Name)
			} else if sf.Type != TypeText && sf.Type != TypeEnum {
				v.add(hp, "%s.status holds a state, so it is text, not %s.", h.Name, sf.Type)
			}
			if af := h.Field("at"); af == nil {
				v.add(hp, "%s keeps the steps of %s, so it has an at field (type: timestamp, default: \"=now\").", h.Name, f.Name)
			} else if af.Type != TypeTimestamp {
				v.add(hp, "%s.at is when a step was taken, so it is a timestamp, not %s.", h.Name, af.Type)
			}
		}
	}
	v.message(join(path, "refused"), f.Refused)

	if len(f.Transitions) == 0 {
		v.add(join(path, "transitions"), "The flow has no transitions; give it at least one.")
	}
	var names []string
	for _, t := range f.Transitions {
		if t == nil {
			continue
		}
		names = append(names, t.Name)
		tp := join(path, "transitions."+t.Name)
		v.ident(tp, t.Name, "transition")
		state(join(tp, "to"), t.To, "the state it goes to")
		if len(t.Terms) == 0 {
			v.by(join(tp, "by"), t.By, true, "take the step")
		}
		// The transition's own terms: all of them where by is a list, and
		// what each role's terms take from it where by is a map.
		v.terms(tp, c, f, t, &Terms{From: t.From, When: t.When, Refused: t.Refused, Input: t.Input, Set: t.Set, Checks: t.Checks, Creates: t.Creates}, state)
		if len(t.Terms) == 0 && hasRole(t.By, "system") && len(t.Checks) > 0 {
			v.add(join(tp, "checks"), "The system takes this step sending nothing, and checks check what a person sends; give the system terms of its own with no checks (a condition on the row is when).")
		}
		if t.After != "" {
			v.duration(join(tp, "after"), t.After)
			if len(t.Terms) == 0 {
				v.afterRoles(join(tp, "after"), t.By, t.From)
			}
		}
		seen := map[string]bool{}
		for _, terms := range t.Terms {
			if terms == nil {
				continue
			}
			bp := join(tp, "by."+strings.Join(terms.Roles, ", "))
			if len(terms.Roles) == 0 {
				v.add(bp, "These terms name no role.")
			}
			for _, r := range terms.Roles {
				if seen[r] {
					v.add(bp, "The role %s has terms twice in this transition; give it one set of terms.", r)
				}
				seen[r] = true
				v.role(bp, r)
			}
			// What the terms took from the transition is checked there.
			own := *terms
			if terms.When == t.When {
				own.When = ""
			}
			if terms.Refused == t.Refused {
				own.Refused = ""
			}
			if sameFields(terms.Input, t.Input) {
				own.Input = nil
			}
			if sameAssigns(terms.Set, t.Set) {
				own.Set = nil
			}
			if sameWords(terms.From, t.From) {
				own.From = nil
			}
			if sameRules(terms.Checks, t.Checks) {
				own.Checks = nil
			}
			if sameCreates(terms.Creates, t.Creates) {
				own.Creates = nil
			}
			if hasRole(terms.Roles, "system") && len(terms.Checks) > 0 {
				v.add(join(bp, "checks"), "The system takes this step sending nothing, and checks check what a person sends; give the system's terms no checks (checks: [], or a when for a condition on the row).")
			}
			v.terms(bp, c, f, t, &own, state)
			if terms.After != "" {
				if terms.After != t.After {
					v.duration(join(bp, "after"), terms.After)
				}
				v.afterRoles(join(bp, "after"), terms.Roles, terms.From)
			}
		}
	}
	v.dups(join(path, "transitions"), names, "transitions")

	for _, s := range sortedKeys(f.OnEnter) {
		ep := join(path, "on_enter."+s)
		state(ep, s, "the state entered")
		for i, e := range f.OnEnter[s] {
			if e == nil {
				continue
			}
			xp := index(ep, i)
			if e.ReleaseStock && (c.Checkout == nil || c.Checkout.Stock == nil) {
				v.add(xp, "release_stock gives back what a checkout took, but the checkout of %s takes no stock.", c.Name)
			}
			if et := e.Transition; et != nil {
				tp := join(xp, "transition")
				of := c.Flow(et.Flow)
				switch {
				case et.Flow == "":
					v.add(join(tp, "flow"), "Name the flow it moves: flow: <flow>.")
				case of == nil:
					var fl []string
					for _, x := range c.Flows {
						if x != nil {
							fl = append(fl, x.Name)
						}
					}
					v.add(join(tp, "flow"), "%s has no flow %s; its flows are %s.", c.Name, quote(et.Flow), listWords(fl))
				case of == f:
					v.add(join(tp, "flow"), "An effect moves another flow of the row; %s is this one.", f.Name)
				default:
					if et.To == "" {
						v.add(join(tp, "to"), "Name the state it moves %s to.", of.Name)
						break
					}
					ok := false
					for _, ot := range of.Transitions {
						if ot == nil || ot.To != et.To {
							continue
						}
						if hasRole(ot.By, "system") {
							ok = true
						}
						for _, terms := range ot.Terms {
							if terms != nil && hasRole(terms.Roles, "system") {
								ok = true
							}
						}
					}
					if !ok {
						v.add(join(tp, "to"), "%s has no transition to %s that system may take; give it one (by: system).", of.Name, quote(et.To))
					}
				}
				v.expr(join(tp, "when"), et.When)
			}
		}
	}
}

// terms checks a transition's terms: its from, when, refused, input and
// set (after is checked apart, as it says who takes the step).
func (v *validator) terms(path string, c *Collection, f *Flow, t *Transition, terms *Terms, state func(p, s, what string)) {
	for _, s := range terms.From {
		state(join(path, "from"), s, "a state it starts from")
	}
	v.dups(join(path, "from"), terms.From, "from states called")
	v.expr(join(path, "when"), terms.When)
	v.message(join(path, "refused"), terms.Refused)
	v.inputs(join(path, "input"), c, terms.Input)
	v.checks(join(path, "checks"), terms.Checks)
	for _, as := range terms.Set {
		if as != nil && as.Field == f.Name {
			v.add(join(path, "set."+as.Field), "The transition moves %s to %s itself; leave it out of set.", f.Name, t.To)
		}
	}
	v.creates(join(path, "create"), c, terms.Creates)
	v.assigns(join(path, "set"), c, terms.Set)
	creates := terms.Creates
	if creates == nil {
		creates = t.Creates // what the terms take from the transition
	}
	v.createdRefs(path, c, creates, terms.Set)
}

func hasValue(vs []string, v string) bool {
	for _, x := range vs {
		if x == v {
			return true
		}
	}
	return false
}

func (v *validator) duration(path, s string) {
	if _, err := ParseDuration(s); err != nil {
		v.add(path, "after is how long a row waits in its state before the engine takes the step: %s.", sentence(err))
	}
}

func (v *validator) afterRoles(path string, roles, from []string) {
	if !systemOnly(roles) {
		v.add(path, "after is a timer: the engine takes the step, so it is by system alone; give the timer terms of its own (by: {system: {from: …, after: %s}}).", "30m")
	}
	if len(from) == 0 {
		v.add(path, "A timer waits in a state: say which with from.")
	}
}

// ── checkout ─────────────────────────────────────────────────────────────────

func (v *validator) checkout(path string, c *Collection, co *Checkout) {
	v.by(join(path, "by"), co.By, true, "check out")
	lp := join(path, "lines")
	lines := v.coll(join(lp, "into"), co.Lines.Into, "the collection a cart's line is a row of (lines.into)")
	product := v.coll(join(lp, "product"), co.Lines.Product, "the collection of products (lines.product)")
	if lines != nil {
		refTo := func(to string) bool {
			for _, lf := range lines.Fields {
				if lf != nil && lf.Type == TypeRef && lf.To == to {
					return true
				}
			}
			return false
		}
		if !refTo(c.Name) {
			v.add(join(lp, "into"), "%s holds the lines of %s, so it has a ref to %s (type: ref, to: %s).", lines.Name, c.Name, c.Name, c.Name)
		}
		if product != nil && !refTo(product.Name) {
			v.add(join(lp, "into"), "%s holds lines of %s, so it has a ref to %s (type: ref, to: %s).", lines.Name, product.Name, product.Name, product.Name)
		}
		if q := lines.Field("quantity"); q == nil {
			v.add(join(lp, "into"), "%s holds lines, so it has a quantity field (type: int, min: 1).", lines.Name)
		} else if q.Type != TypeInt {
			v.add(join(lp, "into"), "%s.quantity is a line's count, so it is an int, not %s.", lines.Name, q.Type)
		}
	}
	if co.Lines.MaxQty < 0 {
		v.add(join(lp, "max_qty"), "max_qty is the most of one product a line holds, 0 (no limit) or more.")
	}
	for _, s := range co.Lines.Snapshot {
		sp := join(lp, "snapshot")
		if product != nil && !readable(product)[s] {
			v.add(sp, "%s has no %s to copy onto a line.", product.Name, quote(s))
		}
		if lines != nil && lines.Field(s) == nil {
			v.add(sp, "A line copies %s, so %s has a field %s.", s, lines.Name, s)
		}
	}
	if ss := co.Lines.SameShop; ss != "" {
		sp := join(lp, "same_shop")
		of := v.fieldOf(sp, c, ss, "the ref the order and its products share")
		if product != nil {
			pf := product.Field(ss)
			switch {
			case pf == nil:
				v.add(sp, "same_shop is a ref the order and every product share, but %s has no %s.", product.Name, ss)
			case of != nil && (of.Type != TypeRef || pf.Type != TypeRef || of.To != pf.To):
				v.add(sp, "%s.%s and %s.%s are to be refs to one collection.", c.Name, ss, product.Name, ss)
			}
		}
	}
	v.message(join(lp, "unavailable"), co.Lines.Unavailable)
	v.message(join(lp, "invalid"), co.Lines.Invalid)
	if st := co.Stock; st != nil {
		sp := join(path, "stock")
		coll, field, ok := strings.Cut(st.Field, ".")
		switch {
		case !ok || coll == "" || field == "":
			v.add(join(sp, "field"), "stock.field is <products>.<field>, like products.stock_count.")
		case product != nil && coll != product.Name:
			v.add(join(sp, "field"), "Stock is taken from the products (%s), not %s.", product.Name, coll)
		case product != nil:
			if pf := v.fieldOf(join(sp, "field"), product, field, "the stock field"); pf != nil && pf.Type != TypeInt {
				v.add(join(sp, "field"), "%s.%s is a count of stock, so it is an int, not %s.", product.Name, field, pf.Type)
			}
		}
		v.message(join(sp, "short"), st.Short)
		v.message(join(sp, "short_item"), st.ShortItem)
	}
	for i, r := range co.Require {
		if r != nil {
			v.rule(index(join(path, "require"), i), r)
		}
	}
	var names []string
	for _, t := range co.Totals {
		if t == nil {
			continue
		}
		tp := join(path, "totals."+t.Name)
		names = append(names, t.Name)
		v.ident(tp, t.Name, "total")
		if c.Field(t.Name) != nil {
			v.add(tp, "%s is already a field of %s; a total is a column of its own, so call it something else.", t.Name, c.Name)
		}
		v.required(tp, t.Expr, "the expression the total is worked out by")
	}
	v.dups(join(path, "totals"), names, "totals")
	v.assigns(join(path, "set"), c, co.Set)
	read := readable(c)
	for _, a := range co.Answer {
		v.column(join(path, "answer"), c, a, read)
	}
}

// ── views, reports, exports ──────────────────────────────────────────────────

func (v *validator) projections(path string, ps []*Projection) {
	var names []string
	for i, p := range ps {
		if p == nil {
			continue
		}
		if p.Name == "" {
			v.add(index(path, i), "%s needs a name in the answer: write %s as <name>.", quote(clip(p.Expr)), p.Expr)
			v.expr(index(path, i), p.Expr)
			continue
		}
		names = append(names, p.Name)
		pp := join(path, p.Name)
		v.required(pp, p.Expr, "what "+p.Name+" is")
	}
	v.dups(path, names, "fields called")
}

func (v *validator) view(x *View) {
	path := "views." + x.Name
	v.ident(path, x.Name, "view")
	v.by(join(path, "by"), x.By, true, "read the view")
	if len(x.Include) == 0 {
		v.add(join(path, "include"), "The view includes nothing: name the collections it reads under include.")
	}
	var names []string
	for _, in := range x.Include {
		if in == nil {
			continue
		}
		ip := join(path, "include."+in.Collection)
		names = append(names, in.Collection)
		c := v.coll(ip, in.Collection, "the collection to include")
		v.expr(join(ip, "where"), in.Where)
		if c != nil {
			v.order(join(ip, "order"), c, in.Order)
		}
		v.projections(join(ip, "fields"), in.Fields)
	}
	v.dups(join(path, "include"), names, "includes of")
}

// scope checks a report's or an export's scope.
func (v *validator) scope(path string, scope map[string]string, by []string) {
	for _, role := range sortedKeys(scope) {
		sp := join(path, role)
		if !v.roles[role] {
			if v.colls[role] != nil {
				v.add(sp, "A scope is per role (shopkeeper: \"shop == me.scope.shop\") and keeps the rows of every collection read; %s is a collection, not a role.", role)
				continue
			}
			v.role(sp, role)
			continue
		}
		if len(by) > 0 && !hasRole(by, role) && role != "system" {
			v.add(sp, "The scope is for %s, who may not read this (by: %s).", role, strings.Join(by, ", "))
		}
		v.required(sp, scope[role], "the condition the role's rows are kept by")
	}
}

var listMacro = regexp.MustCompile(`(^|[^.\w])([A-Za-z_]\w*)\s*\.\s*(filter|map|exists|exists_one|all|size|sum|join)\s*\(`)
var macroVar = regexp.MustCompile(`\b(filter|map|exists|exists_one|all)\s*\(\s*([A-Za-z_]\w*)\s*,`)
var stringLit = regexp.MustCompile(`'(?:[^'\\]|\\.)*'|"(?:[^"\\]|\\.)*"`)

// lists checks the collections a report expression reads by name (in
// orders.filter(…), orders), where also are names it may read.
func (v *validator) lists(path, src string, also map[string]bool) {
	s := stringLit.ReplaceAllString(src, "''")
	bound := map[string]bool{}
	for _, m := range macroVar.FindAllStringSubmatch(s, -1) {
		bound[m[2]] = true
	}
	for _, m := range listMacro.FindAllStringSubmatch(s, -1) {
		name := m[2]
		switch {
		case v.colls[name] != nil, bound[name], also[name]:
			continue
		case name == "me" || name == "now" || name == "input" || name == "lookups" || name == "record":
			continue
		}
		msg := fmt.Sprintf("%s is no collection.", quote(name))
		if sg := suggest(name, v.collNames()); sg != "" {
			msg += fmt.Sprintf(" Did you mean %s?", sg)
		}
		msg += fmt.Sprintf(" A report reads every collection by its name: %s.", listWords(v.collNames()))
		v.add(path, "%s", msg)
	}
}

func (v *validator) report(x *Report) {
	path := "reports." + x.Name
	v.ident(path, x.Name, "report")
	v.by(join(path, "by"), x.By, true, "read the report")
	v.scope(join(path, "scope"), x.Scope, x.By)
	var names []string
	for _, val := range x.Values {
		if val == nil {
			continue
		}
		vp := join(path, "values."+val.Name)
		names = append(names, val.Name)
		v.ident(vp, val.Name, "value")
		v.required(vp, val.Expr, "the expression "+val.Name+" is")
		v.lists(vp, val.Expr, nil)
	}
	for _, l := range x.Lists {
		if l == nil {
			continue
		}
		lp := join(path, "lists."+l.Name)
		names = append(names, l.Name)
		v.ident(lp, l.Name, "list")
		from := v.coll(join(lp, "from"), l.From, "the collection the list is of (from)")
		if l.Only != "" {
			v.role(join(lp, "only"), l.Only)
			if v.roles[l.Only] && len(x.By) > 0 && !hasRole(x.By, l.Only) {
				v.add(join(lp, "only"), "The list is only for %s, who may not read the report (by: %s).", l.Only, strings.Join(x.By, ", "))
			}
		}
		v.expr(join(lp, "where"), l.Where)
		var also map[string]bool
		if from != nil {
			v.order(join(lp, "order"), from, l.Order)
			also = readable(from)
			v.lists(join(lp, "where"), l.Where, also)
		}
		if l.Limit < 0 {
			v.add(join(lp, "limit"), "A list's limit is 0 (no limit) or more.")
		}
		v.projections(join(lp, "fields"), l.Fields)
		for _, p := range l.Fields {
			if p != nil && p.Name != "" {
				v.lists(join(lp, "fields."+p.Name), p.Expr, also)
			}
		}
	}
	v.dups(path, names, "values and lists")
}

func (v *validator) export(x *Export) {
	path := "exports." + x.Name
	v.ident(path, x.Name, "export")
	from := v.coll(join(path, "from"), x.From, "the collection it exports (from)")
	v.by(join(path, "by"), x.By, true, "download it")
	v.scope(join(path, "scope"), x.Scope, x.By)
	rp := join(path, "range")
	if x.Range.Field != "" && from != nil {
		fp := join(rp, "field")
		switch x.Range.Field {
		case "created_at":
		case "updated_at":
			if !from.Timestamps {
				v.add(fp, "%s has no updated_at: give it timestamps: true, or range over created_at.", from.Name)
			}
		default:
			if f := v.fieldOf(fp, from, x.Range.Field, "the timestamp the range is of"); f != nil && f.Type != TypeTimestamp {
				v.add(fp, "A range is of days, so its field is a timestamp; %s is %s.", f.Name, article(f.Type))
			}
		}
	}
	if x.Range.MaxDays < 0 {
		v.add(join(rp, "max_days"), "max_days is the longest range in days, above 0.")
	}
	v.message(join(rp, "message"), x.Range.Message)
	v.message(join(rp, "too_long"), x.Range.TooLong)
	if x.Format != "" && x.Format != "csv" {
		v.add(join(path, "format"), "%s is not a format the engine exports yet: it exports csv.", quote(x.Format))
	}
	v.message(join(path, "file"), x.File)
	if len(x.Columns) == 0 {
		v.add(join(path, "columns"), "The export has no columns: give each a header and what it holds.")
	}
	var names []string
	for _, col := range x.Columns {
		if col == nil {
			continue
		}
		names = append(names, col.Name)
		v.required(join(path, "columns."+col.Name), col.Expr, "what the column holds")
	}
	v.dups(join(path, "columns"), names, "columns")
}

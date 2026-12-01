package core

import (
	"sort"
	"strings"
	"sync"

	"github.com/og-inframan/rak/engine/spec"
)

// Schema is the app as me may use it: what /api/_schema answers, and what
// the auto-admin and the typed client are made from. It reads only the
// spec and me's roles, so it never fails and never touches the store. Its
// order is the file's, so two calls answer the same bytes.
func (e *Engine) Schema(me Me) SchemaDoc {
	app := e.App
	doc := SchemaDoc{
		App:         app.Name,
		Timezone:    app.Timezone,
		Currency:    app.Currency,
		Me:          meDoc(me),
		Collections: []CollectionDoc{},
		Views:       []NamedDoc{},
		Reports:     []ReportDoc{},
		Exports:     []ExportDoc{},
		Uploads:     meHoldsAny(me, app.Uploads.By),
		Auth:        AuthDoc{SignIn: signInOf(app)},
	}
	doc.Me.Staff = StaffOf(app, me)
	doc.Payments = e.Payments()
	ty := e.schemaTypes()
	for _, c := range app.Collections {
		if cd, ok := e.collectionDoc(me, c); ok {
			doc.Collections = append(doc.Collections, cd)
		}
	}
	for _, v := range app.Views {
		if !meHoldsAny(me, v.By) {
			continue
		}
		nd := NamedDoc{Name: v.Name}
		for i, inc := range v.Include {
			id := IncludeDoc{Collection: inc.Collection, Fields: []string{}, Types: ty.views[v.Name][i]}
			if len(inc.Fields) > 0 {
				for _, p := range inc.Fields {
					id.Fields = append(id.Fields, p.Name)
				}
			} else if c := app.Collection(inc.Collection); c != nil {
				id.Fields = answerKeys(c)
			}
			nd.Include = append(nd.Include, id)
		}
		doc.Views = append(doc.Views, nd)
	}
	for _, r := range app.Reports {
		if !meHoldsAny(me, r.By) {
			continue
		}
		rd := ReportDoc{Name: r.Name, Values: []string{}, Lists: []string{}, Input: reportInputs(r), ValueTypes: ty.values[r.Name]}
		for _, v := range r.Values {
			rd.Values = append(rd.Values, v.Name)
		}
		for _, l := range r.Lists {
			if l.Only != "" && !meHolds(me, l.Only) {
				continue
			}
			rd.Lists = append(rd.Lists, l.Name)
			keys := []string{}
			if len(l.Fields) > 0 {
				for _, p := range l.Fields {
					keys = append(keys, p.Name)
				}
			} else if c := app.Collection(l.From); c != nil {
				keys = answerKeys(c)
			}
			if rd.ListFields == nil {
				rd.ListFields = map[string][]string{}
			}
			rd.ListFields[l.Name] = keys
			rd.ListDocs = append(rd.ListDocs, ReportListDoc{Name: l.Name, From: l.From, Key: listKey(app, l), Fields: ty.lists[r.Name][l.Name]})
		}
		doc.Reports = append(doc.Reports, rd)
	}
	for _, x := range app.Exports {
		if !meHoldsAny(me, x.By) {
			continue
		}
		xd := ExportDoc{Name: x.Name, Format: x.Format, Range: x.Range.Field != "", Columns: []string{}, Input: exportInputs(x)}
		if xd.Format == "" {
			xd.Format = "csv"
		}
		if xd.Range {
			xd.MaxDays = rangeMaxDays(x)
		}
		for _, p := range x.Columns {
			xd.Columns = append(xd.Columns, p.Name)
		}
		doc.Exports = append(doc.Exports, xd)
	}
	return doc
}

// signInOf is how a person signs in to app: auth.sign_in, or both of RAK
// Kit's ways where it names none.
func signInOf(app *spec.App) []string {
	if len(app.Auth.SignIn) == 0 {
		return []string{"phone_otp", "google"}
	}
	return append([]string{}, app.Auth.SignIn...)
}

// StaffOf says whether me keeps app: one of me's roles is a staff role.
//
// A staff role is one whose `from` is staff (ADMIN_STAFF: the owner), and
// any other role of the file with a create, update or delete grant on a
// collection that is not a profile (profile_of) and whose rows are not
// owned (owner): a role that manages data that is not its own (a
// shopkeeper's shop and products). A role whose writes are all of its own
// rows (a customer's profile, addresses and wishlist) is not, nor are the
// steps and actions a role takes on rows it sees (a customer cancelling
// their order). anyone and the engine are never staff.
func StaffOf(app *spec.App, me Me) bool {
	staff := staffRoles(app)
	for _, r := range me.Roles {
		if staff[r] {
			return true
		}
	}
	return false
}

// staffRoles are app's staff roles (StaffOf), by name.
func staffRoles(app *spec.App) map[string]bool {
	if v, ok := staffCache.Load(app); ok {
		return v.(map[string]bool)
	}
	out := map[string]bool{}
	for _, r := range app.Roles {
		if r.From == "staff" {
			out[r.Name] = true
		}
	}
	for _, c := range app.Collections {
		if c.ProfileOf != "" || c.Owner != nil || c.Access.Via != "" {
			continue
		}
		for _, gs := range []spec.Grants{c.Access.Create, c.Access.Update, c.Access.Delete} {
			for role, g := range gs {
				if g != nil && app.Role(role) != nil {
					out[role] = true
				}
			}
		}
	}
	v, _ := staffCache.LoadOrStore(app, out)
	return v.(map[string]bool)
}

var staffCache sync.Map // *spec.App -> map[string]bool

// ownedBy says whether c's rows are me's own: c is owned (each row the
// person's who made it, through their profile), or the profile collection
// of a role of me's.
func ownedBy(app *spec.App, me Me, c *spec.Collection) bool {
	for _, role := range me.Roles {
		r := app.Role(role)
		if r == nil || r.Profile == "" {
			continue
		}
		if c.ProfileOf != "" && r.Profile == c.Name {
			return true
		}
		if c.Owner != nil {
			if f := c.Field(c.Owner.Field); f != nil && f.To == r.Profile {
				return true
			}
		}
	}
	if c.Owner != nil && c.Owner.Is == ownerIsUser {
		// rows owned by the RAK Kit user: every signed-in role's own
		for _, role := range me.Roles {
			if r := app.Role(role); r != nil && r.From == "signed_in" {
				return true
			}
		}
	}
	return false
}

// createsOf is out with the collections cs make a row in, once each.
func createsOf(out []string, cs []*spec.Create) []string {
	for _, x := range cs {
		if x != nil && !strIn(out, x.Into) {
			out = append(out, x.Into)
		}
	}
	return out
}

// listKey is the item field of a report's list that names its row of
// From: the whole row's id, or the projection of the row's id (or of
// From's single-field key); "" where none is projected.
func listKey(app *spec.App, l *spec.ReportList) string {
	if len(l.Fields) == 0 {
		return "id"
	}
	for _, p := range l.Fields {
		if src := strings.TrimSpace(p.Expr); src == "id" || src == "record.id" {
			return p.Name
		}
	}
	if c := app.Collection(l.From); c != nil && len(c.Key) == 1 && c.Key[0] != "id" {
		for _, p := range l.Fields {
			if src := strings.TrimSpace(p.Expr); src == c.Key[0] || src == "record."+c.Key[0] {
				return p.Name
			}
		}
	}
	return ""
}

func meDoc(me Me) MeDoc {
	d := MeDoc{
		SignedIn: me.User != (User{}),
		Name:     me.User.Name,
		Roles:    append([]string{}, me.Roles...),
		Scope:    map[string]string{},
		Profile:  me.Profile,
	}
	for k, v := range me.Scope {
		d.Scope[k] = v
	}
	return d
}

// meHolds says whether me has role: "anyone" is everyone.
func meHolds(me Me, role string) bool {
	return role == "anyone" || me.Has(role)
}

// meHoldsAny says whether me has one of roles.
func meHoldsAny(me Me, roles []string) bool {
	for _, r := range roles {
		if meHolds(me, r) {
			return true
		}
	}
	return false
}

// meGranted says whether one of me's roles has a grant in g.
func meGranted(me Me, g spec.Grants) bool {
	for role := range g {
		if meHolds(me, role) {
			return true
		}
	}
	return false
}

func (e *Engine) collectionDoc(me Me, c *spec.Collection) (CollectionDoc, bool) {
	app := e.App
	can := CanDoc{
		List:   meGranted(me, c.Access.List),
		Get:    meGranted(me, c.Access.Get),
		Create: meGranted(me, c.Access.Create),
		Update: meGranted(me, c.Access.Update),
		Delete: meGranted(me, c.Access.Delete),
	}
	if c.Access.Via != "" {
		// read with the row it points to, under that row's Get access;
		// written only by the engine
		if f := c.Field(c.Access.Via); f != nil {
			if parent := app.Collection(f.To); parent != nil && meGranted(me, parent.Access.Get) {
				can.List, can.Get = true, true
			}
		}
		can.Create, can.Update, can.Delete = false, false, false
	}
	if can.Update {
		can.Fields = updateFields(me, c)
	}

	cd := CollectionDoc{
		Name:      c.Name,
		Label:     Humanize(c.Name),
		Key:       c.Key,
		Singleton: c.Singleton,
		Can:       can,
		Expand:    c.Access.Expand,
		Order:     c.Order,
		Via:       c.Access.Via,
	}
	for _, x := range c.Computed {
		cd.Computed = append(cd.Computed, x.Name)
	}
	for _, f := range c.Filters {
		cd.Filters = append(cd.Filters, f.Name)
	}
	for _, a := range c.Actions {
		if meHoldsAny(me, a.By) {
			ad := ActionDoc{Name: a.Name, Label: Humanize(a.Name), Input: e.fieldDocsOf(c, a.Input, nil)}
			for _, as := range a.Set {
				if !strIn(ad.Sets, as.Field) {
					ad.Sets = append(ad.Sets, as.Field)
				}
			}
			ad.Creates = createsOf(nil, a.Creates)
			cd.Actions = append(cd.Actions, ad)
		}
	}
	for _, fl := range c.Flows {
		fd := FlowDoc{Name: fl.Name, States: flowStatesOf(fl), Transitions: []TransitionDoc{}}
		for _, t := range fl.Transitions {
			if td, ok := e.transitionDoc(me, c, fl, t); ok {
				fd.Transitions = append(fd.Transitions, td)
			}
		}
		if len(fd.Transitions) > 0 || can.List || can.Get {
			cd.Flows = append(cd.Flows, fd)
		}
	}
	if c.Checkout != nil && meHoldsAny(me, c.Checkout.By) {
		cd.Checkout = true
		cd.CheckoutInput = e.checkoutDoc(c)
	}

	readable := can.List || can.Get
	writable := can.Create || can.Update || can.Delete || len(cd.Actions) > 0 || cd.Checkout
	for _, fd := range cd.Flows {
		if len(fd.Transitions) > 0 {
			writable = true
		}
	}
	if !readable && !writable {
		return CollectionDoc{}, false
	}
	cd.Fields = e.rowFieldDocs(c)
	cd.Own = ownedBy(app, me, c)
	cd.ComputedTypes = e.schemaTypes().computed[c.Name]
	return cd, true
}

// updateFields is what an update by me is limited to: nil where one of
// me's update grants is unlimited, else every field a grant of theirs
// names, in the collection's order.
func updateFields(me Me, c *spec.Collection) []string {
	allowed := map[string]bool{}
	for role, g := range c.Access.Update {
		if !meHolds(me, role) {
			continue
		}
		if g == nil || len(g.Fields) == 0 {
			return nil
		}
		for _, f := range g.Fields {
			allowed[f] = true
		}
	}
	var out []string
	for _, f := range c.Fields {
		if allowed[f.Name] {
			out = append(out, f.Name)
		}
	}
	return out
}

// rowFieldDocs are every key of c's answered rows (CollectionDoc says the
// order).
func (e *Engine) rowFieldDocs(c *spec.Collection) []FieldDoc {
	out := []FieldDoc{{Name: "id", Label: "ID", Type: "id", Readonly: true}}
	out = append(out, e.fieldDocsOf(c, c.Fields, engineSetFields(e.App, c))...)
	for _, fl := range c.Flows {
		out = append(out, FieldDoc{Name: fl.Name, Label: Humanize(fl.Name), Type: spec.TypeEnum, Values: flowStatesOf(fl), Readonly: true})
		out = append(out, FieldDoc{Name: fl.Name + "_since", Label: Humanize(fl.Name) + " since", Type: spec.TypeTimestamp, Readonly: true})
	}
	if c.Checkout != nil {
		for _, t := range c.Checkout.Totals {
			out = append(out, FieldDoc{Name: t.Name, Label: Humanize(t.Name), Type: spec.TypeMoney, Readonly: true})
		}
	}
	out = append(out, FieldDoc{Name: "created_at", Label: "Created at", Type: spec.TypeTimestamp, Readonly: true})
	if c.Timestamps {
		out = append(out, FieldDoc{Name: "updated_at", Label: "Updated at", Type: spec.TypeTimestamp, Readonly: true})
	}
	return out
}

// answerKeys are the keys of c's answered rows: rowFieldDocs' names and
// the computed values.
func answerKeys(c *spec.Collection) []string {
	out := []string{"id"}
	for _, f := range c.Fields {
		out = append(out, f.Name)
	}
	for _, fl := range c.Flows {
		out = append(out, fl.Name, fl.Name+"_since")
	}
	if c.Checkout != nil {
		for _, t := range c.Checkout.Totals {
			out = append(out, t.Name)
		}
	}
	out = append(out, "created_at")
	if c.Timestamps {
		out = append(out, "updated_at")
	}
	for _, x := range c.Computed {
		out = append(out, x.Name)
	}
	return out
}

// engineSetFields are the fields of c the engine sets and a request never does:
// those a flow's step or the checkout assigns, the owner field, and a
// checkout's ref to the person's profile.
func engineSetFields(app *spec.App, c *spec.Collection) map[string]bool {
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
	if c.Owner != nil {
		set[c.Owner.Field] = true
	}
	if c.Checkout != nil {
		for _, a := range c.Checkout.Set {
			set[a.Field] = true
		}
		for _, f := range c.Fields {
			if f.Type == spec.TypeRef {
				if to := app.Collection(f.To); to != nil && to.ProfileOf != "" {
					set[f.Name] = true
				}
			}
		}
	}
	return set
}

// checkoutFields are the fields of c a checkout is sent: those nothing
// else sets (no flow, action or checkout Set, sequence, random digits,
// snapshot, readonly, profile ref).
func checkoutFields(app *spec.App, c *spec.Collection) []*spec.Field {
	set := engineSetFields(app, c)
	for _, a := range c.Actions {
		for _, as := range a.Set {
			set[as.Field] = true
		}
	}
	var out []*spec.Field
	for _, f := range c.Fields {
		if set[f.Name] || f.Type == spec.TypeSequence || f.Type == spec.TypeRandomDigits || f.Type == spec.TypeUser || f.Snapshot != "" || f.Readonly {
			continue
		}
		out = append(out, f)
	}
	return out
}

func (e *Engine) checkoutDoc(c *spec.Collection) *CheckoutDoc {
	co := c.Checkout
	d := &CheckoutDoc{
		Fields:  e.fieldDocsOf(c, checkoutFields(e.App, c), nil),
		Lines:   co.Lines.Into,
		Product: co.Lines.Product,
		MaxQty:  co.Lines.MaxQty,
		Answer:  co.Answer,
	}
	for _, t := range co.Totals {
		d.Totals = append(d.Totals, t.Name)
	}
	// a cart's line: the lines collection's ref to the product, and its count
	productKey := "product"
	if lines := e.App.Collection(co.Lines.Into); lines != nil {
		for _, f := range lines.Fields {
			if f.Type == spec.TypeRef && f.To == co.Lines.Product {
				productKey = f.Name
				break
			}
		}
	}
	one := 1.0
	qty := FieldDoc{Name: "quantity", Label: "Quantity", Type: spec.TypeInt, Required: true, Min: &one}
	if co.Lines.MaxQty > 0 {
		max := float64(co.Lines.MaxQty)
		qty.Max = &max
	}
	d.Item = []FieldDoc{
		{Name: productKey, Label: Humanize(productKey), Type: spec.TypeRef, Required: true, To: co.Lines.Product, Hint: co.Lines.Unavailable},
		qty,
	}
	return d
}

// fieldDocsOf are fields as a form and a table read them; engine names the
// fields the engine sets (readonly), nil for an input's fields.
func (e *Engine) fieldDocsOf(c *spec.Collection, fields []*spec.Field, engine map[string]bool) []FieldDoc {
	if len(fields) == 0 {
		return nil
	}
	out := make([]FieldDoc, 0, len(fields))
	for _, f := range fields {
		out = append(out, fieldDocOf(f, engine[f.Name]))
	}
	return out
}

func fieldDocOf(f *spec.Field, engineSets bool) FieldDoc {
	d := FieldDoc{
		Name:         f.Name,
		Label:        Humanize(f.Name),
		Type:         f.Type,
		Required:     f.Required,
		Min:          f.Min,
		Max:          f.Max,
		MinExclusive: f.MinExclusive,
		Optional:     f.Optional,
		Pattern:      f.Pattern,
		Hint:         f.Message,
	}
	if d.Hint == "" {
		d.Hint = f.RequiredMessage
	}
	if f.Type == spec.TypeEnum {
		d.Values = append([]string{}, f.Values...)
	}
	if f.Type == spec.TypeRef {
		d.To, d.By = f.To, f.By
	}
	if f.Default != nil && !f.Default.IsExpr() && f.Default.Literal != nil {
		d.Default = f.Default.Literal
	}
	d.Readonly = engineSets || f.Readonly || f.Type == spec.TypeSequence || f.Type == spec.TypeRandomDigits ||
		f.Type == spec.TypeUser || f.Snapshot != "" || f.From != ""
	return d
}

func (e *Engine) transitionDoc(me Me, c *spec.Collection, fl *spec.Flow, t *spec.Transition) (TransitionDoc, bool) {
	td := TransitionDoc{Name: t.Name, Label: Humanize(t.Name), To: t.To}
	if len(t.Terms) == 0 {
		if t.After != "" {
			return td, false // a timer: the engine's alone
		}
		for _, r := range me.Roles {
			if r != "system" && strIn(t.By, r) {
				td.As = append(td.As, r)
			}
		}
		if strIn(t.By, "anyone") && len(td.As) == 0 {
			td.As = []string{"anyone"}
		}
		if len(td.As) == 0 {
			return td, false
		}
		td.From = append([]string{}, t.From...)
		td.Input = e.fieldDocsOf(c, t.Input, nil)
		td.Creates = createsOf(nil, t.Creates)
		return td, true
	}
	// per-role terms: the union of the terms of each role me has
	anyFrom := false
	from := []string{}
	seenInput := map[string]bool{}
	for _, tm := range t.Terms {
		if tm.After != "" {
			continue
		}
		var as []string
		for _, r := range tm.Roles {
			if r != "system" && meHolds(me, r) {
				as = append(as, r)
			}
		}
		if len(as) == 0 {
			continue
		}
		for _, r := range as {
			if !strIn(td.As, r) {
				td.As = append(td.As, r)
			}
		}
		if len(tm.From) == 0 {
			anyFrom = true
		}
		for _, s := range tm.From {
			if !strIn(from, s) {
				from = append(from, s)
			}
		}
		for _, f := range tm.Input {
			if !seenInput[f.Name] {
				seenInput[f.Name] = true
				td.Input = append(td.Input, fieldDocOf(f, false))
			}
		}
		td.Creates = createsOf(td.Creates, tm.Creates)
	}
	if len(td.As) == 0 {
		return td, false
	}
	if !anyFrom {
		// in the flow's state order, as a person reads them
		states := flowStatesOf(fl)
		ordered := []string{}
		for _, s := range states {
			if strIn(from, s) {
				ordered = append(ordered, s)
			}
		}
		for _, s := range from {
			if !strIn(ordered, s) {
				ordered = append(ordered, s)
			}
		}
		td.From = ordered
	}
	return td, true
}

// flowStatesOf are a flow's states in the order the file first names them:
// its initial state (each a literal answer of an initial expression), then
// each transition's from and to, then on_enter's states and the states its
// effects move to.
func flowStatesOf(fl *spec.Flow) []string {
	var out []string
	add := func(s string) {
		if s != "" && !strIn(out, s) {
			out = append(out, s)
		}
	}
	if fl.Initial.IsExpr() {
		for _, s := range resultLiterals(fl.Initial.Expr) {
			add(s)
		}
	} else if s, ok := fl.Initial.Literal.(string); ok {
		add(s)
	}
	for _, t := range fl.Transitions {
		for _, s := range t.From {
			add(s)
		}
		for _, tm := range t.Terms {
			for _, s := range tm.From {
				add(s)
			}
		}
		add(t.To)
	}
	// on_enter is a map: its states are named by a transition already in
	// a valid app; add any that are not, sorted, so the order is stable
	var extra []string
	for s := range fl.OnEnter {
		if !strIn(out, s) {
			extra = append(extra, s)
		}
	}
	sort.Strings(extra)
	for _, s := range extra {
		add(s)
	}
	return out
}

func strIn(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

// words a label writes in its own way
var labelWords = map[string]string{
	"id": "ID", "ids": "IDs", "upi": "UPI", "otp": "OTP", "mrp": "MRP", "url": "URL", "urls": "URLs",
	"utr": "UTR", "cod": "COD", "gst": "GST", "gstin": "GSTIN", "sku": "SKU", "pin": "PIN", "api": "API",
	"csv": "CSV", "pdf": "PDF", "sms": "SMS", "qr": "QR", "ifsc": "IFSC", "faq": "FAQ", "faqs": "FAQs",
	"ui": "UI", "ip": "IP", "kyc": "KYC", "emi": "EMI", "hsn": "HSN", "whatsapp": "WhatsApp",
	"hindi": "Hindi", "english": "English", "hinglish": "Hinglish", "marathi": "Marathi", "gujarati": "Gujarati",
	"tamil": "Tamil", "telugu": "Telugu", "bengali": "Bengali", "punjabi": "Punjabi", "kannada": "Kannada",
	"malayalam": "Malayalam", "urdu": "Urdu", "odia": "Odia",
}

// Humanize is a name as a person reads it: "stock_count" is "Stock count",
// "upi_id" is "UPI ID", "is_open" is "Open".
func Humanize(name string) string {
	parts := strings.FieldsFunc(name, func(r rune) bool { return r == '_' || r == '-' || r == ' ' })
	if len(parts) > 1 && strings.EqualFold(parts[0], "is") {
		parts = parts[1:]
	}
	for i, p := range parts {
		lp := strings.ToLower(p)
		if w, ok := labelWords[lp]; ok {
			parts[i] = w
			continue
		}
		if i == 0 {
			r := []rune(lp)
			parts[i] = strings.ToUpper(string(r[:1])) + string(r[1:])
		} else {
			parts[i] = lp
		}
	}
	return strings.Join(parts, " ")
}

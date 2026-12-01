// Package spec is an app's app.yaml: the normalized model every other
// package of the engine reads. Load (load.go) turns the file into these
// types, and Validate (validate.go) answers what is wrong, in sentences.
//
// The file's own shapes are looser than these types: an access value may be
// a role, a list of roles or a map of roles to terms; a `by` may be a role,
// a list or a map; `required` may be true or the message to show. Load
// normalizes each into the one shape here, so nothing past Load reads YAML.
//
// Expressions are CEL (expr package). In `set`, `default` and `initial` a
// value is a literal unless it starts with "=", which makes it an
// expression (Value). Conditions (Check, When, Where, Computed, totals,
// report values, projections) are always expressions. A message may hold
// `{expression}` pieces.
package spec

// App is one app.yaml.
type App struct {
	Name     string
	Timezone string // an IANA zone, "Asia/Kolkata"
	Currency string // "INR"

	Auth    Auth
	Roles   []*Role        // in file order: a person's roles are listed in this order
	Lookups map[string]any // constant tables an expression reads as lookups.<name>
	// LookupKeys are the keys of every map in Lookups in file order, by its
	// path ("category_keywords", "a.b", "a[0]"): a Go map has none, and
	// keyword_match's first match wins. Added by the spec agent.
	LookupKeys  map[string][]string
	Collections []*Collection // in file order
	Views       []*View
	Reports     []*Report
	Exports     []*Export
	Uploads     Uploads
	Hooks       map[string]*Hook // none yet: the escape hatch, later
	// Payments is how the app takes payment online (payments:), nil where
	// it takes none: the provider its owner connected. RAK writes it as
	// the owner connects their own account; a collection's Pay says what is
	// paid for. Added additively.
	Payments *Payments
}

// Payments is the app's online payments: Provider is the gateway
// (PaymentsRazorpay), its keys in the server's environment.
type Payments struct {
	Provider string
}

// PaymentsRazorpay is Razorpay, the one provider there is.
const PaymentsRazorpay = "razorpay"

// Pay says a collection's rows are paid for online (a collection's pay:):
// a person of By pays a row's Amount while When holds, through the app's
// Payments; the engine takes Flow to Paid when the provider says the money
// came, to Failed when a payment failed, and the step Refund, a person's,
// refunds it. Added additively.
type Pay struct {
	By     []string // who may pay a row they can see; the checkout's by where unset
	Amount string   // an expression over the row: rupees with paise, above zero
	When   string   // a condition on the row: it may be paid now
	// Refused is the sentence where When does not hold ("This cannot be
	// paid online now." where unset).
	Refused string
	Flow    string // the flow a payment moves
	Paid    string // the state of Flow a payment that came takes the row to, by a system step
	Failed  string // the state a failed payment takes it to, by a system step; "" for none
	Refund  string // a transition of Flow, a person's, whose step refunds the payment; "" for none
	// Description is what the payment page says it is for: a template over
	// the row ("Order {order_code}").
	Description string
}

// Auth is how people sign in, through RAK Kit.
type Auth struct {
	SignIn   []string // phone_otp, google
	AdminPIN string   // the environment variable holding an optional PIN that opens the admin as owner
}

// Role is who a person is. "anyone" (no sign-in) and "system" (the engine
// itself: timers, effects) are not declared and always exist.
type Role struct {
	Name string
	// From is where the role comes from: "staff" (ADMIN_STAFF, the phones
	// and emails the owner set, the format RAK apps use), "signed_in"
	// (anyone signed in), or a collection's name (a row of it whose Match
	// field is the person's).
	From    string
	Match   []string          // a collection role: fields compared with the person's phone and email
	Scope   map[string]string // a collection role: me.scope.<key> is the member row's <field>
	Profile string            // a signed_in role: the collection that is the person's profile, made at first sign-in
	// Where is, for a collection role, a condition on the member row: a
	// person is the role only through a row their Match fields hold that it
	// holds for (role == 'delivery' && status == 'approved'). It reads the
	// row, now, lookups and me's sign-in (me.id, me.phone, me.email).
	// Added additively.
	Where string
}

// Collection is a table of the app's data.
type Collection struct {
	Name string
	// Key is the field (or fields) that identify a row in the app's words
	// (categories by slug, a wishlist row by customer and product). A
	// collection always has an `id` too. A ref to a collection with a
	// single-field Key holds that key's value; any other ref holds the id.
	Key       []string
	Singleton bool   // one row only (business details)
	ProfileOf string // "users": each row is a person's profile, with a hidden `user` field
	Owner     *Owner // rows belong to the person who made them
	Fields    []*Field
	Computed  []*NamedExpr // values worked out on read, never stored
	Rules     []*Rule      // checked on every create and update, in order
	Limits    *Limits
	Access    Access
	Actions   []*Action
	Flows     []*Flow
	Checkout  *Checkout
	// Pay is how a row is paid for online (pay:), nil where it is not.
	// Added additively.
	Pay        *Pay
	Filters    []*NamedExpr // named filters a list may be asked for (?filter=new)
	Order      []string     // default list order, "position", "-id"
	Timestamps bool         // created_at and updated_at; every collection has created_at
	Seed       []map[string]any
	// Empty (empty_message: true, or the sentence): an update that sends
	// none of the fields the person may change is refused with
	// EmptyMessage, "Nothing to change." where it gives none; without it
	// such an update changes nothing and answers the row. EmptyMessage is
	// also the sentence of an action of the collection that refuses a
	// request sending none of its input (Action.Empty) where the action
	// gives none of its own. Added additively.
	Empty        bool
	EmptyMessage string
}

// Owner says a row belongs to a person: Field is what the engine fills
// with Is, and the row is theirs alone. Is is "me.profile" (Field a ref to
// the person's profile; the rows are theirs through a role with a
// profile) or, added additively, "me.id" (Field a user field: the RAK Kit
// user who made the row; the rows are theirs through every signed_in
// role).
type Owner struct {
	Field string
	Is    string
}

// Field types.
const (
	TypeText         = "text"
	TypeSlug         = "slug"
	TypePhone        = "phone"
	TypeEmail        = "email"
	TypeUPIID        = "upi_id"
	TypeTimeOfDay    = "time_of_day" // "HH:MM" in the app's time zone
	TypeEnum         = "enum"
	TypeInt          = "int"
	TypeMoney        = "money" // rupees with paise, two decimals
	TypeBool         = "bool"
	TypeTimestamp    = "timestamp"
	TypePhoto        = "photo" // a RAK Kit upload's URL
	TypeRef          = "ref"
	TypeSequence     = "sequence"      // Prefix and a running number from Start: "AD-1001"
	TypeRandomDigits = "random_digits" // Length digits, made at create: a delivery code
	// TypeUser is a RAK Kit user's id: the person who made the row, filled
	// by the engine at create (me.id), never sent by a request and never
	// changed. A role from the collection may match it (match: [user]).
	// Added additively.
	TypeUser = "user"
)

// Field is a column, and how it is checked.
type Field struct {
	Name string
	Type string

	Required bool
	Message  string // the sentence shown when the value is wrong (or missing, where Required gives none)
	// RequiredMessage is the sentence when it is missing, where `required`
	// was written as a message.
	RequiredMessage string

	Min, Max, MinExclusive *float64 // a number's bounds; Max is also a text's length in characters
	Pattern                string   // a regular expression the value must match
	Normalize              []string // upper, no_spaces
	Lower                  bool
	Values                 []string // an enum's values
	Default                *Value   // on create, where the request did not send the field
	From                   string   // a slug made from this field on create
	Unique                 bool
	UniqueMessage          string
	Optional               bool   // a number that may be empty (NULL), not 0
	Readonly               bool   // set at create, never changed by a request
	KeepWhen               string // an expression: the value is kept only while it holds, else emptied
	Snapshot               string // an expression copied into the field at checkout
	Country                string // a phone's country: "IN" (+91 and ten digits from 6-9)
	Cut                    int    // an input's text cut to this many characters (never refused for length)

	// A ref.
	To       string // the collection it points to
	By       string // the field of To a request may name it by (an area by its name), beside its id
	OnDelete string // cascade, set_null; refuse by default
	Owned    bool   // the row pointed to must be the person's own (To has an Owner)

	OnePerOwner bool // a bool only one of a person's rows has: the first is it, the oldest takes over

	// A sequence.
	Prefix string
	Start  int64
	// Random digits.
	Length int

	// A slug made From another field: MaxTries is how many slugs the
	// engine tries ("tanya-agency", then "tanya-agency-2", …, 1000 where
	// unset) before the create is refused with TakenMessage (409). Added
	// additively.
	MaxTries     int
	TakenMessage string

	// Like is, on an input, the collection's field whose definition it
	// takes (`utr: { field: upi_reference, optional: true }`): Load copies
	// that field's terms into this one and the input's own keys override
	// them. Added by the spec agent.
	Like string
}

// Value is a literal, or an expression where the file wrote "=…".
type Value struct {
	Literal any
	Expr    string
}

// IsExpr says the value is an expression.
func (v *Value) IsExpr() bool { return v != nil && v.Expr != "" }

// Rule is a check with its message.
type Rule struct {
	Check   string
	Message string
}

// NamedExpr is a name and its expression: a computed value, a total, a
// filter, a report's value.
type NamedExpr struct {
	Name string
	Expr string
}

// Limits are how many rows a person may have.
type Limits struct {
	PerOwner *PerOwner
}

// PerOwner is the most rows of an owned collection a person may have.
type PerOwner struct {
	Max     int
	Message string
}

// Access is who may do what to a collection's rows.
type Access struct {
	List, Get, Create, Update, Delete Grants
	// Via is a ref field: the rows are read with the row it points to,
	// under that row's Get access, and written only by the engine
	// (order_items, order_events).
	Via    string
	Expand []string // refs and collections that refer to this one, included in a read's answer
}

// Grants maps a role to its terms. "anyone" is no sign-in needed. An empty
// map is nobody but the engine.
type Grants map[string]*Grant

// Grant is what a role may do: all of it (no Where), or the rows Where
// holds for. Fields limits an update to those fields (the others keep
// their values). Order and Limit shape a list; By is a field a row may be
// named by in a path, beside its id (an order by its order_code).
type Grant struct {
	Where  string
	Fields []string
	Order  []string
	Limit  int
	By     string
}

// Action is a change to a row that is not a flow's step: "bill sent",
// stock moved by a step.
type Action struct {
	Name  string
	By    []string
	Input []*Field // what the action is sent, checked as fields are
	Set   []*Assign
	// Checks are checked in order after the input, before Set, reading the
	// row as it is and `input`: a failed one is a 400 with its message,
	// before the collection's rules. Added additively.
	Checks []*Rule
	// Empty: a request that sends none of the action's input is refused
	// (400) with EmptyMessage, else the collection's EmptyMessage, else
	// "Nothing to change.". Added additively.
	Empty        bool
	EmptyMessage string
	// When is a condition on the row as it is (and me, now): where it does
	// not hold the action is not possible now, a 409 with Refused ("That is
	// not possible now." where unset), before its input is read; a row's
	// _can offers it only where it holds. Added additively.
	When    string
	Refused string
	// Creates are rows of other collections the action makes, in order,
	// before its Set, in its transaction (Create). Added additively.
	Creates []*Create
}

// Create is a row an action or a step makes in another collection: Into
// is the collection, Set its fields (by the "=" rule, over the row the
// step is on, input, me, now and the creates before it), When a condition
// that must hold for it to be made. The new row is made as any create
// makes it (defaults, slugs, sequences, the user and owner fields, flows'
// first states, keep_when, rules, uniques), whatever the person's own
// access to Into, and `created.<Name>` names it (a ref to it, empty where
// When did not hold) in the step's Set and the creates after it. Added
// additively.
type Create struct {
	Name string
	Into string
	When string
	Set  []*Assign
}

// Assign sets a field to a value.
type Assign struct {
	Field string
	Value Value
}

// Flow is a state machine on one field of a row, named as the flow.
type Flow struct {
	Name        string
	Initial     Value  // the state a row starts in
	History     string // a collection that gets a row each step: a ref to this collection, a `status` and `at`
	Refused     string // the default sentence when a step is not possible now
	Transitions []*Transition
	OnEnter     map[string][]*Effect // what entering a state does
	// States are every state the flow names, in the order the file first
	// names them: the values of its field where the collection declares it
	// as an enum; otherwise its initial state (a literal, or the quoted
	// words its expression may answer), each transition's from and to, then
	// the on_enter states. Worked out by Load. Added by the spec agent.
	States []string
}

// Transition is one step of a flow. Its terms are per role where the file
// gave `by` as a map: Terms then lists them in file order, and the first
// whose role the person has, and through which they see the row, applies.
type Transition struct {
	Name string
	To   string
	// The terms when `by` is a list of roles (Terms is empty then).
	By      []string
	From    []string // states it may start from; none is any
	When    string
	Refused string
	Input   []*Field
	Set     []*Assign
	After   string // system only: a duration ("30m") in From before the engine takes the step
	Terms   []*Terms
	// Checks are checked in order once From and When hold and the input is
	// checked, reading the row and `input`: a failed one is a 400 with its
	// message (From and When are the 409 of Refused). Added additively.
	Checks []*Rule
	// Creates are rows of other collections the step makes, before its
	// Set (Create). Added additively.
	Creates []*Create
}

// Terms are a role's terms for a transition.
type Terms struct {
	Roles   []string
	From    []string
	When    string
	Refused string
	Input   []*Field
	Set     []*Assign
	After   string
	Checks  []*Rule   // the transition's where the terms give none (added additively)
	Creates []*Create // the transition's where the terms give none (added additively)
}

// Effect is what entering a state does.
type Effect struct {
	ReleaseStock bool              // give back the stock the checkout took
	Transition   *EffectTransition // move another flow of the row, as the system
}

// EffectTransition moves another flow to To, where When holds and a
// transition of it by system goes there from where it is.
type EffectTransition struct {
	Flow string
	To   string
	When string
}

// Checkout makes a row from a cart: lines copied from products, stock
// checked and taken, totals, required checks. The order collection's
// fields a person may send are those nothing else sets (no flow, action,
// checkout Set, sequence, snapshot, profile ref).
type Checkout struct {
	By      []string
	Lines   Lines
	Stock   *Stock
	Require []*Rule      // checked in order, after the lines are read
	Totals  []*NamedExpr // in order; each may read the ones before
	Set     []*Assign
	Answer  []string // fields of the new row the answer carries
}

// Lines are a cart's lines.
type Lines struct {
	Into        string // the collection a line is a row of; it has a ref to the order and one to Product, and an int `quantity`
	Product     string // the collection of products
	MergeSame   bool
	MaxQty      int
	Snapshot    []string // product fields copied onto the line
	SameShop    string   // a ref field the order and every product share (shop)
	Unavailable string   // the sentence for a product gone, hidden or of another shop
	Invalid     string   // the sentence for a line that is not valid
}

// Stock is the product field the checkout takes from: "products.stock_count".
type Stock struct {
	Field     string
	Short     string // the sentence, with {list}
	ShortItem string // one product's part of {list}: a template over the line (name, qty, qty_left)
}

// View is a read across collections for one request (the catalog).
type View struct {
	Name    string
	By      []string
	Include []*Include
}

// Include is one collection of a view.
type Include struct {
	Collection string
	Where      string
	Order      []string
	Fields     []*Projection // none: every field and computed value
}

// Projection is a named expression in an answer: "shop.slug as shop".
type Projection struct {
	Name string
	Expr string
}

// Report is counts, sums and lists for a role (a dashboard).
type Report struct {
	Name   string
	By     []string
	Scope  map[string]string // per role: the rows of every collection it reads
	Values []*NamedExpr
	Lists  []*ReportList
}

// ReportList is a list in a report.
type ReportList struct {
	Name   string
	From   string
	Where  string
	Only   string // a role: the list is given only to it
	Order  []string
	Limit  int
	Fields []*Projection
}

// Export is a download (a CSV).
type Export struct {
	Name    string
	From    string
	By      []string
	Scope   map[string]string
	Range   Range
	Format  string // csv
	File    string // a template: "orders-{from}-to-{to}.csv"
	Columns []*Projection
}

// Range is an export's date range: from and to, days in the app's zone.
type Range struct {
	Field   string
	MaxDays int
	Message string
	// TooLong is the sentence for a range longer than MaxDays ("Choose a
	// range of 92 days or less." where unset). Added additively.
	TooLong string
}

// Uploads is who may upload photos through RAK Kit.
type Uploads struct {
	By []string
}

// Hook is custom code an app names (not built yet).
type Hook struct {
	Name string
	File string
}

// Collection is the collection of that name, nil where there is none.
func (a *App) Collection(name string) *Collection {
	for _, c := range a.Collections {
		if c != nil && c.Name == name {
			return c
		}
	}
	return nil
}

// Role is the role of that name, nil where there is none.
func (a *App) Role(name string) *Role {
	for _, r := range a.Roles {
		if r != nil && r.Name == name {
			return r
		}
	}
	return nil
}

// Field is the field of that name, nil where there is none.
func (c *Collection) Field(name string) *Field {
	for _, f := range c.Fields {
		if f != nil && f.Name == name {
			return f
		}
	}
	return nil
}

// Flow is the flow of that name, nil where there is none.
func (c *Collection) Flow(name string) *Flow {
	for _, f := range c.Flows {
		if f != nil && f.Name == name {
			return f
		}
	}
	return nil
}

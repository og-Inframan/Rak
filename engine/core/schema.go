package core

// SchemaDoc is what /api/_schema answers: the app as the person asking may
// use it. The auto-admin draws every screen from it, and the typed client
// is made from it. Owner of filling it: the reads agent (schemadoc.go);
// readers: the admin and client agents. Change only additively.
type SchemaDoc struct {
	App         string            `json:"app"`
	Timezone    string            `json:"timezone"`
	Currency    string            `json:"currency"`
	Me          MeDoc             `json:"me"`
	Collections []CollectionDoc   `json:"collections"` // only those the person may read or write
	Views       []NamedDoc        `json:"views"`
	Reports     []ReportDoc       `json:"reports"`
	Exports     []ExportDoc       `json:"exports"`
	Uploads     bool              `json:"uploads"`         // may upload photos
	Brand       map[string]string `json:"brand,omitempty"` // colour and font tokens from the app's DESIGN (later)

	// Auth is how a person signs in to the app (added, additive).
	Auth AuthDoc `json:"auth"`

	// Payments is how the app takes payment online, where it declares
	// payments or a collection is paid for (added, additive; payments.go).
	Payments *PaymentsDoc `json:"payments,omitempty"`
}

// AuthDoc is how a person signs in (added, additive).
type AuthDoc struct {
	// SignIn is the ways the app's auth.sign_in turns on, in its order:
	// phone_otp, google (both where the app names none, as RAK Kit serves
	// both).
	SignIn []string `json:"sign_in"`
	// PIN says the app has an admin PIN set (the variable auth.admin_pin
	// names holds one): the admin may be opened with it. Never the PIN.
	// The api fills it (core does not hold the PIN).
	PIN bool `json:"pin"`
}

// MeDoc is the person asking.
type MeDoc struct {
	SignedIn bool              `json:"signed_in"`
	Name     string            `json:"name"`
	Roles    []string          `json:"roles"`
	Scope    map[string]string `json:"scope"`
	Profile  string            `json:"profile,omitempty"`

	// Staff says the person keeps the app (added, additive): one of their
	// roles is a staff role (StaffOf).
	Staff bool `json:"staff"`
}

// CollectionDoc is a collection as the person may use it.
//
// Its Fields are every key a row is answered with, in this order: id, the
// file's fields, each flow's state (an enum of its states) and its
// `<flow>_since`, a checkout's totals (money), created_at and, with
// timestamps, updated_at. Those the engine sets are Readonly. (Said by the
// reads agent, additive.)
type CollectionDoc struct {
	Name      string      `json:"name"`
	Label     string      `json:"label"` // "Delivery areas"
	Key       []string    `json:"key,omitempty"`
	Singleton bool        `json:"singleton,omitempty"`
	Fields    []FieldDoc  `json:"fields"`
	Computed  []string    `json:"computed,omitempty"`
	Can       CanDoc      `json:"can"`
	Filters   []string    `json:"filters,omitempty"` // named filters, in file order
	Actions   []ActionDoc `json:"actions,omitempty"`
	Flows     []FlowDoc   `json:"flows,omitempty"`
	Checkout  bool        `json:"checkout,omitempty"`
	Expand    []string    `json:"expand,omitempty"`
	Order     []string    `json:"order,omitempty"`

	// Added by the reads agent (additive).

	// Via is the ref field a collection's rows are read with (order_items
	// with their order): they are read only through it, written only by
	// the engine.
	Via string `json:"via,omitempty"`
	// CheckoutInput is what a checkout is sent, where Checkout is true.
	CheckoutInput *CheckoutDoc `json:"checkout_input,omitempty"`

	// Own says the rows are the person's own (added, additive): the
	// collection is owned (`owner`: each row the person's who made it), or
	// it is the profile collection of one of their roles.
	Own bool `json:"own"`
	// ComputedTypes are the computed values, in Computed's order, each
	// with the type it evaluates to (added, additive).
	ComputedTypes []ValueDoc `json:"computed_types,omitempty"`
}

// ValueDoc is a named value of an answer and its type (added, additive):
// money, int, count (how many), text, timestamp, bool or ref (with To,
// the collection whose row it names); "" where it cannot be told. It is
// what the expression evaluates to over the schema's field types
// (expr.TypeOf).
type ValueDoc struct {
	Name string `json:"name"`
	Type string `json:"type,omitempty"`
	To   string `json:"to,omitempty"`
}

// CheckoutDoc is what a collection's checkout takes and answers (added by
// the reads agent, additive).
type CheckoutDoc struct {
	Fields  []FieldDoc `json:"fields"`            // the row's fields a person may send
	Lines   string     `json:"lines"`             // the collection a cart line becomes a row of
	Product string     `json:"product"`           // the collection of products a line names
	MaxQty  int        `json:"max_qty,omitempty"` // a line's quantity is cut to this
	Totals  []string   `json:"totals,omitempty"`  // money columns worked out from the lines
	Answer  []string   `json:"answer,omitempty"`  // the new row's fields the answer carries
	// Item is one line of the body's `items` list: the product (by id, or
	// its key) and how many (added, additive).
	Item []FieldDoc `json:"item,omitempty"`
}

// CanDoc is what the person may do to a collection's rows (some rows, by
// its filters: the server decides each).
type CanDoc struct {
	List   bool     `json:"list"`
	Get    bool     `json:"get"`
	Create bool     `json:"create"`
	Update bool     `json:"update"`
	Delete bool     `json:"delete"`
	Fields []string `json:"fields,omitempty"` // an update limited to these
}

// FieldDoc is a field, for a form and a table.
type FieldDoc struct {
	Name     string   `json:"name"`
	Label    string   `json:"label"`
	Type     string   `json:"type"`
	Required bool     `json:"required,omitempty"`
	Values   []string `json:"values,omitempty"` // enum
	To       string   `json:"to,omitempty"`     // ref
	By       string   `json:"by,omitempty"`
	Min      *float64 `json:"min,omitempty"`
	Max      *float64 `json:"max,omitempty"`
	Readonly bool     `json:"readonly,omitempty"` // set by the engine (sequence, snapshot, owner, flow) or readonly
	Default  any      `json:"default,omitempty"`  // a literal default
	Hint     string   `json:"hint,omitempty"`     // the field's message

	// Added by the reads agent (additive).
	MinExclusive *float64 `json:"min_exclusive,omitempty"` // a number above this, not at it
	Optional     bool     `json:"optional,omitempty"`      // a number or ref that may be empty (null)
	Pattern      string   `json:"pattern,omitempty"`       // a regular expression the value must match
}

// ActionDoc is an action.
type ActionDoc struct {
	Name  string     `json:"name"`
	Label string     `json:"label"`
	Input []FieldDoc `json:"input,omitempty"`
	// Sets are the row's fields the action sets, in its order (added,
	// additive): adjust_stock sets stock_count.
	Sets []string `json:"sets,omitempty"`
	// Creates are the collections the action makes a row in, in its order
	// (added, additive): approving a partner makes a shop.
	Creates []string `json:"creates,omitempty"`
}

// FlowDoc is a flow and the transitions the person may take, by state:
// the server still decides each (its `when` reads the row).
type FlowDoc struct {
	Name        string          `json:"name"`
	States      []string        `json:"states"`
	Transitions []TransitionDoc `json:"transitions"`
}

// TransitionDoc is one transition the person has a role for.
type TransitionDoc struct {
	Name  string     `json:"name"`
	Label string     `json:"label"` // "Out for delivery"
	From  []string   `json:"from,omitempty"`
	To    string     `json:"to"`
	Input []FieldDoc `json:"input,omitempty"`
	As    []string   `json:"as,omitempty"` // the person's roles it is theirs through (added, additive)
	// Creates are the collections the step makes a row in, under the
	// terms of the person's roles (added, additive).
	Creates []string `json:"creates,omitempty"`
}

// NamedDoc is a view.
type NamedDoc struct {
	Name string `json:"name"`
	// Include is each collection the view answers, with its rows' keys
	// (added by the reads agent, additive).
	Include []IncludeDoc `json:"include,omitempty"`
}

// IncludeDoc is one collection of a view and the keys of its rows (added,
// additive).
type IncludeDoc struct {
	Collection string   `json:"collection"`
	Fields     []string `json:"fields"`
	// Types are Fields, in their order, each with its type (added,
	// additive).
	Types []ValueDoc `json:"types,omitempty"`
}

// ReportDoc is a report: its values' and lists' names.
type ReportDoc struct {
	Name   string   `json:"name"`
	Values []string `json:"values"`
	Lists  []string `json:"lists"` // the lists this person is given (an Only list for its role alone)

	// Added by the reads agent (additive).
	Input      []string            `json:"input,omitempty"`       // the query values it reads (?shop=)
	ListFields map[string][]string `json:"list_fields,omitempty"` // each list's item keys

	// ValueTypes are Values, in their order, each with its type (added,
	// additive).
	ValueTypes []ValueDoc `json:"value_types,omitempty"`
	// ListDocs are Lists, in their order: where each one's items come from
	// and their fields' types (added, additive).
	ListDocs []ReportListDoc `json:"list_docs,omitempty"`
}

// ReportListDoc is a report's list (added, additive).
type ReportListDoc struct {
	Name string `json:"name"`
	// From is the collection each item is a row of.
	From string `json:"from"`
	// Key is the item's field that names its row of From (its id, or
	// From's single-field key: GET /api/c/<from>/<value>); "" where the
	// items carry none.
	Key string `json:"key,omitempty"`
	// Fields are the item's keys, in ListFields' order, each with its type.
	Fields []ValueDoc `json:"fields"`
}

// ExportDoc is an export.
type ExportDoc struct {
	Name    string   `json:"name"`
	Format  string   `json:"format"`
	Range   bool     `json:"range"`
	Columns []string `json:"columns"`

	// Added by the reads agent (additive).
	Input   []string `json:"input,omitempty"`    // the query values it reads, from and to first where Range
	MaxDays int      `json:"max_days,omitempty"` // the longest range
}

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
}

// MeDoc is the person asking.
type MeDoc struct {
	SignedIn bool              `json:"signed_in"`
	Name     string            `json:"name"`
	Roles    []string          `json:"roles"`
	Scope    map[string]string `json:"scope"`
	Profile  string            `json:"profile,omitempty"`
}

// CollectionDoc is a collection as the person may use it.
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
}

// ActionDoc is an action.
type ActionDoc struct {
	Name  string     `json:"name"`
	Label string     `json:"label"`
	Input []FieldDoc `json:"input,omitempty"`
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
}

// NamedDoc is a view.
type NamedDoc struct {
	Name string `json:"name"`
}

// ReportDoc is a report: its values' and lists' names.
type ReportDoc struct {
	Name   string   `json:"name"`
	Values []string `json:"values"`
	Lists  []string `json:"lists"`
}

// ExportDoc is an export.
type ExportDoc struct {
	Name    string   `json:"name"`
	Format  string   `json:"format"`
	Range   bool     `json:"range"`
	Columns []string `json:"columns"`
}

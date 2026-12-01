// Package core is the engine's logic: everything an app's backend does,
// read from its spec. It knows nothing of HTTP (api is Fiber over it) and
// nothing of SQL (store is). Every method takes the person asking (Me) and
// answers rows as Records, or a *Refusal: the status and the sentence to
// show, in the app.yaml's own words.
//
// Files and their owners (agents), so two never edit one file:
//
//	core.go, schema.go          contracts (shared; change only additively, and say so)
//	engine.go                   New, Seed, Boot              — crud agent
//	me.go                       Me                           — crud agent
//	crud.go, prepare.go         List/Get/Create/Update/Delete, checks — crud agent
//	scope.go                    records as expression scopes — crud agent
//	flows.go, actions.go,
//	timers.go, checkout.go      Transition/Action/RunTimers/Checkout — flows agent
//	creates.go                  the rows an action or a step makes (create)
//	users.go                    rows of the RAK Kit user (a user field, owner is: me.id)
//	checks.go                   an action's and a step's checks, a request
//	                            that changes nothing, a field's sentences'
//	                            {pieces}
//	views.go, reports.go,
//	exports.go                  View/Report/Export           — reads agent
//	schemadoc.go                Schema (the admin's and the client's read) — reads agent
package core

import (
	"fmt"
	"log/slog"
	"time"

	"github.com/og-inframan/rak/engine/expr"
	"github.com/og-inframan/rak/engine/payments"
	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store"
)

// Record is a row as the engine answers it: its fields, computed values,
// and what was expanded.
type Record = map[string]any

// User is the signed-in person, from RAK Kit's session (the zero User is
// nobody signed in).
type User struct {
	ID    string // RAK Kit's users.id (uuid)
	Name  string
	Email string // lower-cased
	Phone string // +91XXXXXXXXXX, or ""
}

// Me is the person asking, as the app sees them.
type Me struct {
	User    User
	Roles   []string          // in the spec's order, then "anyone"; "system" for the engine itself
	Scope   map[string]string // me.scope: a collection role's scope (shop -> its id)
	Profile string            // me.profile: the profile row's id, "" for none
}

// Has says whether Me has role.
func (m Me) Has(role string) bool {
	for _, r := range m.Roles {
		if r == role {
			return true
		}
	}
	return false
}

// System is the engine acting by itself (timers, effects, seeds).
var System = Me{Roles: []string{"system"}, Scope: map[string]string{}}

// Refusal is an answer that is not a success: Status is the HTTP status
// (400 a value is wrong, 403 not allowed, 404 not there or not theirs, 409
// not possible now), Message the sentence to show, Field the field it is
// about where there is one.
type Refusal struct {
	Status  int    `json:"-"`
	Code    string `json:"code"`
	Message string `json:"error"`
	Field   string `json:"field,omitempty"`
}

func (r *Refusal) Error() string { return fmt.Sprintf("%d %s: %s", r.Status, r.Code, r.Message) }

// Refuse is a Refusal.
func Refuse(status int, code, msg string) *Refusal {
	return &Refusal{Status: status, Code: code, Message: msg}
}

// Codes.
const (
	CodeInvalid   = "invalid"   // 400
	CodeForbidden = "forbidden" // 403
	CodeNotFound  = "not_found" // 404
	CodeConflict  = "conflict"  // 409
	CodeStarting  = "starting"  // 503: the database is not ready
)

// ListQuery is a list's request.
type ListQuery struct {
	Filter string         // a named filter of the collection (?filter=new)
	Eq     map[string]any // field == value, each (?shop=<id>)
	Search string         // a text search over the collection's text fields (?q=)
	Order  []string       // "-created_at"; the grant's or the collection's otherwise
	Limit  int            // at most 200; the grant's otherwise
	After  string         // an opaque cursor from the page before
}

// Page is a list's answer.
type Page struct {
	Items []Record `json:"items"`
	Next  string   `json:"next,omitempty"`
}

// Export is a download.
type Export struct {
	File        string
	ContentType string
	Body        []byte
}

// Options are what New is given beside the app and its store.
type Options struct {
	Staff []string // ADMIN_STAFF parsed: phones (+91…) and emails, lower-cased
	Clock func() time.Time
	Log   *slog.Logger

	// Import is SQL Boot runs once, after Migrate and before the seeds
	// (ENGINE_IMPORT_SQL, while an app moves over): store.Importer says how.
	// Its store must be one that runs SQL (pg). Added additively.
	Import *store.Import

	// Payments is the provider the app takes payment online through
	// (payments.FromEnv: Razorpay under the owner's keys), nil where its
	// keys were not given: then no row is paid online. Added additively.
	Payments payments.Gateway
}

// Engine runs one app.
type Engine struct {
	App   *spec.App
	DB    store.DB
	Expr  *expr.Env
	Staff []string
	Clock func() time.Time
	Log   *slog.Logger

	imp *store.Import    // Options.Import (added additively)
	pay payments.Gateway // Options.Payments (added additively)
}

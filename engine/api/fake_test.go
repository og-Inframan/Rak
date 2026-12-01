package api

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/og-inframan/rak/engine/core"
	"github.com/og-inframan/rak/engine/spec"
)

// testApp is a slice of Sidhpura's app, enough for the routes.
func testApp() *spec.App {
	return &spec.App{
		Name:     "apni-dukaan",
		Timezone: "Asia/Kolkata",
		Currency: "INR",
		Auth:     spec.Auth{SignIn: []string{"phone_otp", "google"}, AdminPIN: "ADMIN_PIN"},
		Roles: []*spec.Role{
			{Name: "owner", From: "staff"},
			{Name: "shopkeeper", From: "shopkeepers", Match: []string{"phone", "email"}, Scope: map[string]string{"shop": "shop"}},
			{Name: "customer", From: "signed_in", Profile: "customers"},
		},
		Collections: []*spec.Collection{
			{Name: "products", Fields: []*spec.Field{
				{Name: "shop", Type: spec.TypeRef, To: "shops"},
				{Name: "name", Type: spec.TypeText},
				{Name: "price", Type: spec.TypeMoney},
				{Name: "stock_count", Type: spec.TypeInt},
				{Name: "is_active", Type: spec.TypeBool},
			}},
			{Name: "delivery_areas", Fields: []*spec.Field{{Name: "name", Type: spec.TypeText}}},
		},
		Uploads: spec.Uploads{By: []string{"owner", "shopkeeper"}},
	}
}

// call is one request the fake was asked.
type call struct {
	Op, Coll, ID, Name, Flow, Transition string
	Me                                   core.Me
	In                                   core.Record
	Query                                core.ListQuery
	At                                   time.Time
}

// fake is a backend that records what it is asked and answers what the
// test sets.
type fake struct {
	app *spec.App
	now time.Time

	mu    sync.Mutex
	calls []call
	// err is every method's answer where set.
	err error
	// roles is who a signed-in person is (customer where nil).
	roles func(u core.User) []string
}

func newFake() *fake {
	return &fake{app: testApp(), now: time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)}
}

func (f *fake) record(c call) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, c)
	return f.err
}

func (f *fake) last() call {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) == 0 {
		return call{}
	}
	return f.calls[len(f.calls)-1]
}

func (f *fake) Spec() *spec.App { return f.app }
func (f *fake) Now() time.Time  { return f.now }

func (f *fake) Me(_ context.Context, u core.User) (core.Me, error) {
	me := core.Me{User: u, Scope: map[string]string{}}
	if u.ID != "" {
		if f.roles != nil {
			me.Roles = f.roles(u)
		} else {
			me.Roles = []string{"customer"}
		}
		me.Profile = "profile-of-" + u.ID
	}
	me.Roles = append(me.Roles, "anyone")
	return me, nil
}

func (f *fake) Schema(me core.Me) core.SchemaDoc {
	return core.SchemaDoc{App: f.app.Name, Timezone: f.app.Timezone, Currency: f.app.Currency,
		Me: core.MeDoc{SignedIn: me.User.ID != "", Name: me.User.Name, Roles: me.Roles, Scope: me.Scope}}
}

func (f *fake) List(_ context.Context, me core.Me, coll string, q core.ListQuery) (core.Page, error) {
	err := f.record(call{Op: "list", Coll: coll, Me: me, Query: q})
	if err != nil {
		return core.Page{}, err
	}
	return core.Page{Items: []core.Record{{"id": "p1", "name": "Thums Up", "price": 40.0}}, Next: "c2"}, nil
}

func (f *fake) Get(_ context.Context, me core.Me, coll, id string) (core.Record, error) {
	if err := f.record(call{Op: "get", Coll: coll, ID: id, Me: me}); err != nil {
		return nil, err
	}
	return core.Record{"id": id}, nil
}

func (f *fake) Create(_ context.Context, me core.Me, coll string, in core.Record) (core.Record, error) {
	if err := f.record(call{Op: "create", Coll: coll, Me: me, In: in}); err != nil {
		return nil, err
	}
	out := core.Record{"id": "new"}
	for k, v := range in {
		out[k] = v
	}
	return out, nil
}

func (f *fake) Update(_ context.Context, me core.Me, coll, id string, in core.Record) (core.Record, error) {
	if err := f.record(call{Op: "update", Coll: coll, ID: id, Me: me, In: in}); err != nil {
		return nil, err
	}
	return core.Record{"id": id}, nil
}

func (f *fake) Delete(_ context.Context, me core.Me, coll, id string) error {
	return f.record(call{Op: "delete", Coll: coll, ID: id, Me: me})
}

func (f *fake) Checkout(_ context.Context, me core.Me, coll string, in core.Record) (core.Record, error) {
	if err := f.record(call{Op: "checkout", Coll: coll, Me: me, In: in}); err != nil {
		return nil, err
	}
	return core.Record{"order_code": "AD-1001"}, nil
}

func (f *fake) Transition(_ context.Context, me core.Me, coll, id, flow, t string, in core.Record) (core.Record, error) {
	if err := f.record(call{Op: "transition", Coll: coll, ID: id, Flow: flow, Transition: t, Me: me, In: in}); err != nil {
		return nil, err
	}
	return core.Record{"id": id, flow: t}, nil
}

func (f *fake) Action(_ context.Context, me core.Me, coll, id, action string, in core.Record) (core.Record, error) {
	if err := f.record(call{Op: "action", Coll: coll, ID: id, Name: action, Me: me, In: in}); err != nil {
		return nil, err
	}
	return core.Record{"id": id}, nil
}

func (f *fake) View(_ context.Context, me core.Me, name string) (map[string][]core.Record, error) {
	if err := f.record(call{Op: "view", Name: name, Me: me}); err != nil {
		return nil, err
	}
	return map[string][]core.Record{"shops": {{"id": "s1"}}}, nil
}

func (f *fake) Report(_ context.Context, me core.Me, name string, in core.Record) (core.Record, error) {
	if err := f.record(call{Op: "report", Name: name, Me: me, In: in}); err != nil {
		return nil, err
	}
	return core.Record{"today_orders": int64(3)}, nil
}

func (f *fake) Export(_ context.Context, me core.Me, name string, in core.Record) (core.Export, error) {
	if err := f.record(call{Op: "export", Name: name, Me: me, In: in}); err != nil {
		return core.Export{}, err
	}
	return core.Export{File: "../orders-2026-11-01-to-2026-11-28.csv", ContentType: "text/csv; charset=utf-8",
		Body: []byte("Order ID,Total\nAD-1001,100\n")}, nil
}

func (f *fake) RunTimers(_ context.Context, at time.Time) (int, error) {
	if err := f.record(call{Op: "timers", At: at}); err != nil {
		return 0, err
	}
	return 2, nil
}

var errDatabase = errors.New("pg: connection refused at 10.0.0.5:5432")

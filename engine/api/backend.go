package api

import (
	"context"
	"time"

	"github.com/og-inframan/rak/engine/core"
	"github.com/og-inframan/rak/engine/spec"
)

// backend is what the server asks of the engine: *core.Engine's methods,
// as an interface so the routes are tested against a fake as well.
type backend interface {
	Spec() *spec.App
	Now() time.Time

	Me(ctx context.Context, u core.User) (core.Me, error)
	Schema(me core.Me) core.SchemaDoc
	List(ctx context.Context, me core.Me, coll string, q core.ListQuery) (core.Page, error)
	Get(ctx context.Context, me core.Me, coll, idOrKey string) (core.Record, error)
	Create(ctx context.Context, me core.Me, coll string, in core.Record) (core.Record, error)
	Update(ctx context.Context, me core.Me, coll, id string, in core.Record) (core.Record, error)
	Delete(ctx context.Context, me core.Me, coll, id string) error
	Checkout(ctx context.Context, me core.Me, coll string, in core.Record) (core.Record, error)
	Transition(ctx context.Context, me core.Me, coll, idOrKey, flow, transition string, in core.Record) (core.Record, error)
	Action(ctx context.Context, me core.Me, coll, idOrKey, action string, in core.Record) (core.Record, error)
	View(ctx context.Context, me core.Me, name string) (map[string][]core.Record, error)
	Report(ctx context.Context, me core.Me, name string, in core.Record) (core.Record, error)
	Export(ctx context.Context, me core.Me, name string, in core.Record) (core.Export, error)
	RunTimers(ctx context.Context, at time.Time) (int, error)
}

// engineBackend is the engine as a backend.
type engineBackend struct{ e *core.Engine }

func (b engineBackend) Spec() *spec.App { return b.e.App }

func (b engineBackend) Now() time.Time {
	if b.e.Clock != nil {
		return b.e.Clock()
	}
	return time.Now()
}

func (b engineBackend) Me(ctx context.Context, u core.User) (core.Me, error) { return b.e.Me(ctx, u) }
func (b engineBackend) Schema(me core.Me) core.SchemaDoc                     { return b.e.Schema(me) }
func (b engineBackend) List(ctx context.Context, me core.Me, coll string, q core.ListQuery) (core.Page, error) {
	return b.e.List(ctx, me, coll, q)
}
func (b engineBackend) Get(ctx context.Context, me core.Me, coll, idOrKey string) (core.Record, error) {
	return b.e.Get(ctx, me, coll, idOrKey)
}
func (b engineBackend) Create(ctx context.Context, me core.Me, coll string, in core.Record) (core.Record, error) {
	return b.e.Create(ctx, me, coll, in)
}
func (b engineBackend) Update(ctx context.Context, me core.Me, coll, id string, in core.Record) (core.Record, error) {
	return b.e.Update(ctx, me, coll, id, in)
}
func (b engineBackend) Delete(ctx context.Context, me core.Me, coll, id string) error {
	return b.e.Delete(ctx, me, coll, id)
}
func (b engineBackend) Checkout(ctx context.Context, me core.Me, coll string, in core.Record) (core.Record, error) {
	return b.e.Checkout(ctx, me, coll, in)
}
func (b engineBackend) Transition(ctx context.Context, me core.Me, coll, idOrKey, flow, transition string, in core.Record) (core.Record, error) {
	return b.e.Transition(ctx, me, coll, idOrKey, flow, transition, in)
}
func (b engineBackend) Action(ctx context.Context, me core.Me, coll, idOrKey, action string, in core.Record) (core.Record, error) {
	return b.e.Action(ctx, me, coll, idOrKey, action, in)
}
func (b engineBackend) View(ctx context.Context, me core.Me, name string) (map[string][]core.Record, error) {
	return b.e.View(ctx, me, name)
}
func (b engineBackend) Report(ctx context.Context, me core.Me, name string, in core.Record) (core.Record, error) {
	return b.e.Report(ctx, me, name, in)
}
func (b engineBackend) Export(ctx context.Context, me core.Me, name string, in core.Record) (core.Export, error) {
	return b.e.Export(ctx, me, name, in)
}
func (b engineBackend) RunTimers(ctx context.Context, at time.Time) (int, error) {
	return b.e.RunTimers(ctx, at)
}

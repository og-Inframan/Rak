package core

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/og-inframan/rak/engine/filter"
	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store"
)

// Timers: a flow's system transition with `after` is taken by the engine
// itself once a row has been in one of its `from` states longer than that
// (an unpaid UPI order cancelled after 30 minutes). Owner: the flows agent.
//
// RunTimers is called every minute (and by the test route, as at a later
// time). It runs once across replicas: the replica that takes the advisory
// lock reads the due rows, and each is then taken in a transaction of its
// own (the row locked and read again, so a row is never taken twice), so
// one row that fails does not keep the others waiting.

// flowTimer is one system transition with `after`.
type flowTimer struct {
	c     *spec.Collection
	fl    *spec.Flow
	t     *spec.Transition
	tm    *stepTerms
	after time.Duration
}

// flowTimers is every timer of the app, in file order.
func (e *Engine) flowTimers() ([]flowTimer, error) {
	var out []flowTimer
	for _, c := range e.App.Collections {
		for _, fl := range c.Flows {
			for _, t := range fl.Transitions {
				for _, tm := range stepTermsOf(t) {
					if tm.After == "" || !flHas(tm.Roles, "system") {
						continue
					}
					d, err := flParseAfter(tm.After)
					if err != nil {
						return nil, fmt.Errorf("core: %s.%s.%s: %w", c.Name, fl.Name, t.Name, err)
					}
					out = append(out, flowTimer{c: c, fl: fl, t: t, tm: tm, after: d})
				}
			}
		}
	}
	return out, nil
}

// flParseAfter is a timer's duration: "30m", "2h", "1d", "1d12h", "90s".
func flParseAfter(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	var d time.Duration
	if i := strings.IndexByte(s, 'd'); i >= 0 {
		n, err := strconv.ParseFloat(s[:i], 64)
		if err != nil || n < 0 {
			return 0, fmt.Errorf("%q is not a duration like 30m, 2h or 1d", s)
		}
		d = time.Duration(n * float64(24*time.Hour))
		s = s[i+1:]
	}
	if s != "" {
		x, err := time.ParseDuration(s)
		if err != nil {
			return 0, fmt.Errorf("%q is not a duration like 30m, 2h or 1d", s)
		}
		d += x
	}
	if d <= 0 {
		return 0, fmt.Errorf("a timer's `after` must be more than nothing")
	}
	return d, nil
}

// cutoff is the moment a row must have entered its state before, to be due
// at at.
func (t flowTimer) cutoff(at time.Time) time.Time { return at.UTC().Add(-t.after) }

// due is the filter of the rows due at at: in one of the timer's states
// (any, where it names none) since before its cutoff, and not already
// where it goes (`<flow>_since` moves only when the state does, so such a
// row would be due again at every run).
func (t flowTimer) due(at time.Time) *filter.Filter {
	since := &filter.Filter{Op: filter.Lt, Field: t.fl.Name + "_since", Value: t.cutoff(at)}
	there := &filter.Filter{Op: filter.Ne, Field: t.fl.Name, Value: t.t.To}
	if len(t.tm.From) == 0 {
		return filter.AndOf(since, there)
	}
	in := &filter.Filter{Op: filter.In, Field: t.fl.Name}
	for _, s := range t.tm.From {
		if s != t.t.To {
			in.Values = append(in.Values, s)
		}
	}
	return filter.AndOf(in, since)
}

// isDue says whether row, as it is now, is due at at.
func (t flowTimer) isDue(row store.Row, at time.Time) bool {
	state := flString(row[t.fl.Name])
	if state == t.t.To || (len(t.tm.From) > 0 && !flHas(t.tm.From, state)) {
		return false
	}
	since, ok := row[t.fl.Name+"_since"].(time.Time)
	return ok && since.Before(t.cutoff(at))
}

// timerLock is the advisory lock key of the app's timers: one app's
// replicas share it, two apps on one database do not.
func (e *Engine) timerLock() int64 {
	h := fnv.New64a()
	h.Write([]byte("rak-engine timers " + e.App.Name))
	return int64(h.Sum64() & math.MaxInt64)
}

// RunTimers takes every system transition whose `after` has passed at at,
// once across replicas, and answers how many it took. A row whose step
// fails is left for the next run, and the failures are answered joined.
func (e *Engine) RunTimers(ctx context.Context, at time.Time) (int, error) {
	ts, err := e.flowTimers()
	if err != nil || len(ts) == 0 {
		return 0, err
	}
	at = at.UTC()
	type dueRow struct {
		t  flowTimer
		id string
	}
	var dues []dueRow
	held := false
	err = e.DB.Tx(ctx, func(tx store.Tx) error {
		ok, err := tx.TryLock(ctx, e.timerLock())
		if err != nil {
			return err
		}
		if !ok {
			held = true // another replica is running them
			return nil
		}
		for _, t := range ts {
			rows, err := tx.Find(ctx, t.c.Name, store.Query{Where: t.due(at)})
			if err != nil {
				return err
			}
			for _, r := range rows {
				dues = append(dues, dueRow{t: t, id: flString(r["id"])})
			}
		}
		return nil
	})
	if err != nil || held {
		return 0, err
	}
	done := 0
	var errs []error
	for _, d := range dues {
		took := false
		err := e.DB.Tx(ctx, func(tx store.Tx) error {
			ok, err := tx.TryLock(ctx, e.timerLock())
			if err != nil || !ok {
				return err
			}
			if err := tx.Lock(ctx, d.t.c.Name, []string{d.id}); err != nil {
				return err
			}
			row, err := tx.Get(ctx, d.t.c.Name, d.id)
			if errors.Is(err, store.ErrNotFound) {
				return nil
			}
			if err != nil {
				return err
			}
			if !d.t.isDue(row, at) {
				return nil // taken meanwhile, or moved on
			}
			s := stepOf{me: System, role: "system", c: d.t.c, fl: d.t.fl, t: d.t.t, tm: d.t.tm, at: at}
			if now := e.Expr.Now(at); now != nil {
				s.over = map[string]any{"now": now}
			}
			_, err = e.takeStep(ctx, tx, s, row, Record{})
			var r *Refusal
			if errors.As(err, &r) && r.Status == 409 {
				return nil // its `when` does not hold: not due
			}
			if err != nil {
				return err
			}
			took = true
			return nil
		})
		if err != nil {
			errs = append(errs, fmt.Errorf("core: the timer %s.%s.%s on %s: %w", d.t.c.Name, d.t.fl.Name, d.t.t.Name, d.id, err))
			if e.Log != nil {
				e.Log.Error("a timer's step failed", "collection", d.t.c.Name, "flow", d.t.fl.Name,
					"transition", d.t.t.Name, "id", d.id, "error", err.Error())
			}
			continue
		}
		if took {
			done++
		}
	}
	return done, errors.Join(errs...)
}

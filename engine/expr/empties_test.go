package expr

import (
	"testing"
	"time"

	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store"
	"github.com/og-inframan/rak/engine/store/mem"
)

// Conditions on empty values evaluate without error, and as Filter (read
// by mem.Holds, as Postgres reads it) holds them: an ordering with an
// empty side is false, !empty is true, && || and ?: read empty as false.
func TestEmptiesEvaluateAsTheFilterHolds(t *testing.T) {
	coll := &spec.Collection{Name: "things", Fields: []*spec.Field{
		{Name: "title", Type: spec.TypeText}, {Name: "count", Type: spec.TypeInt},
		{Name: "maybe", Type: spec.TypeInt, Optional: true}, {Name: "price", Type: spec.TypeMoney},
		{Name: "on", Type: spec.TypeBool}, {Name: "at", Type: spec.TypeTimestamp},
		{Name: "kind", Type: spec.TypeText},
	}}
	e := newEnv(t, &spec.App{Timezone: "Asia/Kolkata", Collections: []*spec.Collection{coll}})
	t0 := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)
	rows := []store.Row{
		{"title": "apple", "count": int64(1), "maybe": int64(10), "price": 10.5, "on": true, "at": t0, "kind": "a"},
		{"title": "", "count": int64(2), "maybe": nil, "price": 5.25, "on": false, "at": t0.Add(time.Hour), "kind": ""},
		{"title": nil, "count": int64(0), "maybe": nil, "price": 0.0, "on": nil, "at": nil, "kind": nil},
	}
	consts := Map{"input": map[string]any{"t": t0.Add(30 * time.Minute)}}
	for _, src := range []string{
		"maybe > 5", "maybe <= 5", "!(maybe > 5)", "!(maybe <= 5)", "maybe >= 10 || count > 1",
		"at < input.t", "!(at < input.t)", "at >= input.t", "input.t > at",
		"title < 'b'", "!(title < 'b')", "title >= ''", "title > ''",
		"on", "!on", "on && count > 0", "on || count > 1", "!(on && count > 0)", "!(on || count > 1)",
		"on ? count > 0 : price > 1", "!on ? price > 1 : count > 0",
		"kind == ''", "!(kind == 'a')", "!(kind in ['a'])",
	} {
		f, err := e.Filter(coll, src, consts)
		if err != nil {
			t.Errorf("Filter(%q): %v", src, err)
			continue
		}
		for i, r := range rows {
			want, err := mem.Holds(f, r)
			if err != nil {
				t.Fatal(err)
			}
			got, err := e.Bool(src, Layered{Map(r), consts})
			if err != nil {
				t.Errorf("%s on row %d: %v", src, i, err)
				continue
			}
			if got != want {
				t.Errorf("%s on row %d = %v, the filter holds %v (%s)", src, i, got, want, show(f))
			}
		}
	}
	// What the rules are, directly.
	s := Map{"none": nil, "n": int64(3), "empty_ref": &row{}}
	for src, want := range map[string]bool{
		"none < 3": false, "none >= 3": false, "3 > none": false, "none < none": false,
		"empty_ref < 'a'": false, "!none": true, "!empty_ref": true,
		"none && true": false, "none || true": true, "none || false": false, "true && none": false,
		"none ? false : true": true, "'' < 'a'": true,
		"[1, 2].filter(x, none).size() == 0": true,
	} {
		if got := cond(t, e, src, s); got != want {
			t.Errorf("%s = %v, want %v", src, got, want)
		}
	}
	// Still errors: a number and a string, ! of a number.
	for _, src := range []string{"n < 'a'", "!n", "n && true"} {
		if _, err := e.Bool(src, s); err == nil {
			t.Errorf("%s is not an error", src)
		}
	}
	// The checked path rewrites as Compile does.
	p, err := e.CompileFor(coll, "maybe > 5 || !on", "input")
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := e.EvalBool(p, Map(rows[2])); err != nil || !ok {
		t.Errorf("CompileFor(maybe > 5 || !on) on empties = %v, %v", ok, err)
	}
}

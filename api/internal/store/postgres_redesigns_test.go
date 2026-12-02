package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// Redesigns of a live app (docs/plans/design-flow.md, Redesign) as Postgres
// keeps them.

func TestARedesignGoesFromStartToItsChange(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	pr := newProject(t, st, newUser(t, st, "redesign@example.com"), "redesign")
	other := newProject(t, st, newUser(t, st, "redesign-other@example.com"), "other")
	const page = "<!doctype html><html><body>Premium</body></html>"

	if _, err := st.OpenRedesign(ctx, pr.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no redesign yet: %v", err)
	}
	r := must(st.StartRedesign(ctx, pr.ID))
	if r.Status != RedesignOpen || r.Palette != nil || r.Design != nil || r.ChangeID != "" || r.ProjectID != pr.ID {
		t.Fatalf("started %+v", r)
	}
	if got := must(st.OpenRedesign(ctx, pr.ID)); got.ID != r.ID {
		t.Fatalf("open %+v, started %+v", got, r)
	}
	// A design needs no palette first, but a design of the project.
	if _, err := st.PickRedesignDesign(ctx, r.ID, 1<<40); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a design that is not there: %v", err)
	}
	theirs := designOf(t, st, other.ID, "Theirs", page)
	if _, err := st.PickRedesignDesign(ctx, r.ID, theirs.MessageID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another project's design: %v", err)
	}
	r = must(st.ChooseRedesignPalette(ctx, r.ID, testPalette))
	if r.Palette == nil || r.Palette.Name != testPalette.Name || r.Status != RedesignOpen {
		t.Fatalf("a palette chosen %+v", r)
	}
	// A change before a design is refused.
	early := must(st.ProposeChange(ctx, pr.ID, "Too early."))
	if _, err := st.LinkRedesignChange(ctx, r.ID, early.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("a change before a design: %v", err)
	}
	d := designOf(t, st, pr.ID, "Premium", page)
	r = must(st.PickRedesignDesign(ctx, r.ID, d.MessageID))
	if r.Status != RedesignPicked || r.Design == nil || r.Design.MessageID != d.MessageID || r.Design.Name != "Premium" ||
		r.Design.HTML != "" || !r.Design.HasHTML {
		t.Fatalf("a design picked %+v", r)
	}
	// A palette chosen again lets go of the design chosen in the one before.
	again := must(st.ChooseRedesignPalette(ctx, r.ID, testPalette))
	if again.Design != nil || again.Status != RedesignOpen {
		t.Fatalf("a palette chosen again %+v", again)
	}
	r = must(st.PickRedesignDesign(ctx, r.ID, d.MessageID))

	// Another project's change is not the redesign's.
	theirChange := must(st.ProposeChange(ctx, other.ID, "Theirs."))
	if _, err := st.LinkRedesignChange(ctx, r.ID, theirChange.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another project's change: %v", err)
	}
	c := must(st.ProposeChange(ctx, pr.ID, "The Premium design."))
	r = must(st.LinkRedesignChange(ctx, r.ID, c.ID))
	if r.Status != RedesignProposed || r.ChangeID != c.ID {
		t.Fatalf("linked %+v", r)
	}
	// A proposal that replaces it may be linked in its place.
	c2 := must(st.ProposeChange(ctx, pr.ID, "The Premium design, with its menu."))
	r = must(st.LinkRedesignChange(ctx, r.ID, c2.ID))
	if r.Status != RedesignProposed || r.ChangeID != c2.ID {
		t.Fatalf("linked again %+v", r)
	}
	built := must(st.RedesignOfChange(ctx, c2.ID))
	if built.ID != r.ID || built.Design == nil || built.Design.HTML != page || built.Palette == nil {
		t.Fatalf("the redesign a change builds %+v", built)
	}
	if _, err := st.RedesignOfChange(ctx, c.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a change no redesign is built by: %v", err)
	}

	// Accepted, it is built: no longer open, and kept when another starts.
	must(st.AcceptChange(ctx, c2.ID))
	if _, err := st.OpenRedesign(ctx, pr.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a redesign being built is not open: %v", err)
	}
	if _, err := st.ChooseRedesignPalette(ctx, r.ID, testPalette); !errors.Is(err, ErrConflict) {
		t.Fatalf("a palette for a redesign being built: %v", err)
	}
	next := must(st.StartRedesign(ctx, pr.ID))
	dropped := must(st.StartRedesign(ctx, pr.ID))
	list := must(st.RedesignsOf(ctx, pr.ID))
	if len(list) != 3 || list[0].ID != dropped.ID || list[1].ID != next.ID || list[2].ID != r.ID {
		t.Fatalf("redesigns %+v", list)
	}
	if list[0].Status != RedesignOpen || list[1].Status != RedesignDropped || list[2].Status != RedesignBuilding {
		t.Fatalf("redesigns' statuses %s %s %s", list[0].Status, list[1].Status, list[2].Status)
	}
	if raw := string(must(json.Marshal(list))); strings.Contains(raw, "Premium</body>") {
		t.Fatalf("the list holds a design's HTML: %s", raw)
	}
	if _, err := st.PickRedesignDesign(ctx, next.ID, d.MessageID); !errors.Is(err, ErrConflict) {
		t.Fatalf("a design for a dropped redesign: %v", err)
	}
	if list := must(st.RedesignsOf(ctx, other.ID)); len(list) != 0 {
		t.Fatalf("another project's redesigns %+v", list)
	}
	if list := must(st.RedesignsOf(ctx, "not-an-id")); len(list) != 0 {
		t.Fatalf("a malformed id's redesigns %+v", list)
	}
}

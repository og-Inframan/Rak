package web

import (
	"context"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// redesigns is the rig's store as the redesigns' store.
func redesigns(t *testing.T, r *rig) store.Redesigns {
	t.Helper()
	rs, ok := r.store.(store.Redesigns)
	if !ok {
		t.Fatal("the rig's store has no redesigns")
	}
	return rs
}

func TestALiveAppsRedesignIsChosenInTheChat(t *testing.T) {
	r := newRig(t, options{plan: plans.Pro})
	ctx := context.Background()
	c := r.customer("redesign@example.com")
	pr := r.liveProject(c, "bakery")
	rs := redesigns(t, r)
	choose := func(id int64, index any) map[string]any {
		return map[string]any{"choose": map[string]any{"message_id": id, "index": index}}
	}

	// Palettes before any redesign: a live app chooses none.
	early := palettesCard(t, r, pr.ID)
	if status, code := c.refused("POST", "/api/projects/"+pr.ID+"/messages", choose(early.ID, 0)); status != 409 || code != "not_current" {
		t.Fatalf("palettes with no redesign: %d %s", status, code)
	}
	var detail map[string]any
	c.do("GET", "/api/projects/"+pr.ID, nil, &detail)
	if _, ok := detail["redesign"]; ok {
		t.Fatalf("a redesign with none started: %v", detail["redesign"])
	}

	time.Sleep(5 * time.Millisecond)
	rd, err := rs.StartRedesign(ctx, pr.ID)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	pc := palettesCard(t, r, pr.ID)
	if status, code := c.refused("POST", "/api/projects/"+pr.ID+"/messages", choose(early.ID, 0)); status != 409 || code != "not_current" {
		t.Fatalf("palettes from before the redesign: %d %s", status, code)
	}

	// The redesign's palettes: the choice is the redesign's, no spec's, and
	// no build starts.
	events := c.send(pr.ID, choose(pc.ID, 1))
	if names(events) != "message,text,done" {
		t.Fatalf("events %s", names(events))
	}
	open, err := rs.OpenRedesign(ctx, pr.ID)
	if err != nil || open.ID != rd.ID || open.Palette == nil || *open.Palette != harbour {
		t.Fatalf("the open redesign %+v %v", open, err)
	}
	if _, err := r.store.ActiveBuild(ctx, pr.ID); err == nil {
		t.Fatal("a palette chosen for a redesign started a build")
	}
	c.do("GET", "/api/projects/"+pr.ID, nil, &detail)
	got, ok := detail["redesign"].(map[string]any)
	if !ok || got["id"] != rd.ID || got["status"] != string(store.RedesignOpen) {
		t.Fatalf("the project's redesign %v", detail["redesign"])
	}

	// Its designs: one in another palette, one in Harbour.
	time.Sleep(5 * time.Millisecond)
	other := designCard(t, r, pr.ID, "Market", sunrise)
	d := designCard(t, r, pr.ID, "Harbourside", harbour)
	path := "/api/projects/" + pr.ID + "/redesign/design"
	for name, tc := range map[string]struct {
		id     int64
		status int
		code   string
	}{
		"no design":         {0, 404, "design_not_found"},
		"a palettes card":   {pc.ID, 404, "design_not_found"},
		"another palette's": {other.ID, 409, "design_not_current"},
	} {
		if status, code := c.refused("POST", path, map[string]any{"design_id": tc.id}); status != tc.status || code != tc.code {
			t.Errorf("%s: %d %s", name, status, code)
		}
	}
	var picked struct{ Redesign store.Redesign }
	if status := c.do("POST", path, map[string]any{"design_id": d.ID}, &picked); status != 200 {
		t.Fatalf("pick %d", status)
	}
	if picked.Redesign.Status != store.RedesignPicked || picked.Redesign.Design == nil || picked.Redesign.Design.MessageID != d.ID {
		t.Fatalf("the picked redesign %+v", picked.Redesign)
	}

	// The Design section: the look is the spec's still, the redesign open.
	var look struct {
		Look        lookView
		Redesigns   []store.Redesign
		Open        *store.Redesign
		CanRedesign bool `json:"can_redesign"`
	}
	if status := c.do("GET", "/api/projects/"+pr.ID+"/design", nil, &look); status != 200 {
		t.Fatalf("design %d", status)
	}
	if !look.CanRedesign || len(look.Redesigns) != 1 || look.Open == nil || look.Open.ID != rd.ID || look.Look.Design != nil {
		t.Fatalf("the look %+v", look)
	}

	// Another customer sees none of it.
	other2 := r.customer("other@example.com")
	if status, _ := other2.refused("GET", "/api/projects/"+pr.ID+"/design", nil); status != 404 {
		t.Fatalf("another customer's look: %d", status)
	}
}

func TestAProjectNotLiveHasNoRedesign(t *testing.T) {
	r := newRig(t, options{})
	c := r.customer("notlive@example.com")
	pr := c.project("bakery")
	if status, code := c.refused("POST", "/api/projects/"+pr.ID+"/redesign/design", map[string]any{"design_id": 1}); status != 409 || code != "not_current" {
		t.Fatalf("pick before live: %d %s", status, code)
	}
	var look map[string]any
	if status := c.do("GET", "/api/projects/"+pr.ID+"/design", nil, &look); status != 200 {
		t.Fatalf("design %d", status)
	}
	if look["can_redesign"] != false || len(look["redesigns"].([]any)) != 0 || look["open"] != nil {
		t.Fatalf("the look %v", look)
	}
}

func TestAPlainStoreHasNoRedesign(t *testing.T) {
	r := newRig(t, options{plain: true})
	c := r.customer("plainlook@example.com")
	pr := r.liveProject(c, "bakery")
	if status, code := c.refused("POST", "/api/projects/"+pr.ID+"/redesign/design", map[string]any{"design_id": 1}); status != 409 || code != "not_current" {
		t.Fatalf("pick on a plain store: %d %s", status, code)
	}
	var look map[string]any
	if status := c.do("GET", "/api/projects/"+pr.ID+"/design", nil, &look); status != 200 || len(look["redesigns"].([]any)) != 0 {
		t.Fatalf("design %d %v", status, look)
	}
}

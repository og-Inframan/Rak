package store

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

var previewPalette = Palette{Name: "Saffron Market", Mood: "Warm and bright.",
	Colors: PaletteColors{Background: "#fff8ee", Surface: "#ffffff", Text: "#2b1b0e", Muted: "#6b5440", Primary: "#b4461a", Accent: "#e3a72f"},
	Fonts:  Fonts{Heading: "Fraunces", Body: "Inter"}}

func previewDesign(name string) DesignCard {
	return DesignCard{Name: name, Idea: name + " first.", Palette: previewPalette,
		HTML: "<!doctype html><html><body>" + name + "</body></html>"}
}

// A project gets one preview, and RAK's cap counts the projects that got
// one: a project that has its preview is not counted again, and 0 makes
// none.
func TestAProjectsProPreviewIsClaimedOnceWithinTheCap(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "ana@bakery.example")
	a, b, c := newProject(t, st, u, "Bakery"), newProject(t, st, u, "Salon"), newProject(t, st, u, "Clinic")
	sp := must(st.ProposeSpec(ctx, a.ID, SpecWebApp, "Bakery", "Cakes.", "# Bakery", nil))

	if _, claim, err := st.ClaimProPreview(ctx, ProPreview{ProjectID: a.ID, Palette: previewPalette}, 0); err != nil || claim != PreviewCapped {
		t.Fatalf("a cap of 0: %s, %v", claim, err)
	}
	pv, claim, err := st.ClaimProPreview(ctx, ProPreview{ProjectID: a.ID, SpecID: sp.ID, Palette: previewPalette}, 2)
	if err != nil || claim != PreviewMade || pv.Status != PreviewMaking || pv.Wanted != PreviewDesigns || pv.SpecID != sp.ID ||
		pv.Palette != previewPalette || len(pv.Designs) != 0 || pv.Attempts != 1 {
		t.Fatalf("made %s %+v, %v", claim, pv, err)
	}
	// Claimed again, at any cap, it is the one there is.
	for _, limit := range []int{0, 1, 2} {
		again, claim, err := st.ClaimProPreview(ctx, ProPreview{ProjectID: a.ID, Palette: previewPalette}, limit)
		if err != nil || claim != PreviewKept || again.ID != pv.ID {
			t.Fatalf("claimed again under %d: %s %+v, %v", limit, claim, again, err)
		}
	}
	if _, claim, _ := st.ClaimProPreview(ctx, ProPreview{ProjectID: b.ID, Palette: previewPalette}, 2); claim != PreviewMade {
		t.Fatalf("the second project: %s", claim)
	}
	if _, claim, _ := st.ClaimProPreview(ctx, ProPreview{ProjectID: c.ID, Palette: previewPalette}, 2); claim != PreviewCapped {
		t.Fatalf("the third under a cap of two: %s", claim)
	}
	if _, err := st.ProPreviewOf(ctx, c.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a capped project has a preview: %v", err)
	}
	if n, err := st.ProPreviewCount(ctx); err != nil || n != 2 {
		t.Fatalf("%d previews counted, %v", n, err)
	}
	if _, _, err := st.ClaimProPreview(ctx, ProPreview{ProjectID: newID(), Palette: previewPalette}, 5); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a project that is not there: %v", err)
	}
}

// Customers asking at once: the cap's count and the claim are one, so
// exactly as many get a preview as the cap has places.
func TestProPreviewClaimsAtOnceNeverPassTheCap(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	const projects, limit = 12, 5
	var ids []string
	for i := 0; i < projects; i++ {
		u := newUser(t, st, fmt.Sprintf("owner%d@example.com", i))
		ids = append(ids, newProject(t, st, u, fmt.Sprintf("App %d", i)).ID)
	}
	claims := make(chan PreviewClaim, projects*2)
	var wg sync.WaitGroup
	for _, id := range ids {
		// Each project twice at once, too.
		for range 2 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, claim, err := st.ClaimProPreview(ctx, ProPreview{ProjectID: id, Palette: previewPalette}, limit)
				if err != nil {
					t.Error(err)
				}
				claims <- claim
			}()
		}
	}
	wg.Wait()
	close(claims)
	count := map[PreviewClaim]int{}
	for c := range claims {
		count[c]++
	}
	var rows int
	if err := st.pool.QueryRow(ctx, "SELECT count(*) FROM pro_previews").Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if n, err := st.ProPreviewCount(ctx); err != nil || n != limit {
		t.Fatalf("%d counted, %v", n, err)
	}
	if count[PreviewMade] != limit || rows != limit {
		t.Fatalf("%d made, %d rows, under a cap of %d: %v", count[PreviewMade], rows, limit, count)
	}
}

func TestAProPreviewsDesignsAndItsEnd(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "ana@bakery.example")
	pr := newProject(t, st, u, "Bakery")
	pv, _, err := st.ClaimProPreview(ctx, ProPreview{ProjectID: pr.ID, Palette: previewPalette}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetProPreviewConversation(ctx, pv.ID, "PREVIEW1"); err != nil {
		t.Fatal(err)
	}
	of, ofProject, err := st.ProPreviewOfConversation(ctx, "PREVIEW1")
	if err != nil || of.ID != pv.ID || ofProject.ID != pr.ID {
		t.Fatalf("by its conversation %+v %+v, %v", of, ofProject, err)
	}
	// A preview's conversation is no customer's.
	if _, err := st.ProjectOfConversation(ctx, "PREVIEW1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a preview's conversation read as the project's: %v", err)
	}
	if _, _, err := st.ProPreviewOfConversation(ctx, "OTHER"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another conversation: %v", err)
	}

	if n := must(st.AddProPreviewDesign(ctx, pv.ID, previewDesign("Search"))); n != 1 {
		t.Fatalf("the first design is %d", n)
	}
	if got := must(st.ProPreviewOf(ctx, pr.ID)); got.Status != PreviewMaking || len(got.Designs) != 1 {
		t.Fatalf("with one of two %+v", got)
	}
	if n := must(st.AddProPreviewDesign(ctx, pv.ID, previewDesign("Browse"))); n != 2 {
		t.Fatalf("the second design is %d", n)
	}
	if _, err := st.AddProPreviewDesign(ctx, pv.ID, previewDesign("List")); !errors.Is(err, ErrConflict) {
		t.Fatalf("a third design: %v", err)
	}
	got := must(st.ProPreviewOf(ctx, pr.ID))
	if got.Status != PreviewReady || len(got.Designs) != 2 {
		t.Fatalf("whole %+v", got)
	}
	for i, d := range got.Designs {
		if d.HTML != "" || !d.HasHTML || d.Preview != PreviewPro || d.Palette != previewPalette {
			t.Fatalf("design %d as read: %+v", i, d)
		}
	}
	if page := must(st.ProPreviewDesignHTML(ctx, pr.ID, 1)); page != previewDesign("Browse").HTML {
		t.Fatalf("design 1's page %q", page)
	}
	for _, n := range []int{-1, 2} {
		if _, err := st.ProPreviewDesignHTML(ctx, pr.ID, n); !errors.Is(err, ErrNotFound) {
			t.Fatalf("design %d: %v", n, err)
		}
	}
	other := newProject(t, st, u, "Salon")
	if _, err := st.ProPreviewDesignHTML(ctx, other.ID, 0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another project's: %v", err)
	}

	// Its end keeps what it cost.
	ended := must(st.EndProPreview(ctx, pv.ID, "PREVIEW1", 412_000, ""))
	if ended.Status != PreviewReady || ended.CostMicros != 412_000 || ended.EndedAt == nil {
		t.Fatalf("ended %+v", ended)
	}
	// It has every design: it is asked for none again.
	if _, ok := must2(st.RetryProPreview(ctx, pv.ID, 0)); ok {
		t.Fatal("a whole preview was asked again")
	}
}

// A preview that ends with none is failed; one whose process stopped is
// asked again for what it lacks, once.
func TestAProPreviewThatEndsShortIsAskedAgainOnce(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "ana@bakery.example")
	pr := newProject(t, st, u, "Bakery")
	pv, _, _ := st.ClaimProPreview(ctx, ProPreview{ProjectID: pr.ID, Palette: previewPalette}, 1)

	// Its conversation never began: its end names none.
	failed := must(st.EndProPreview(ctx, pv.ID, "", 0, "the Pro planner could not be reached"))
	if failed.Status != PreviewFailed || failed.Error != "the Pro planner could not be reached" {
		t.Fatalf("failed %+v", failed)
	}
	if list := must(st.ProPreviewsToRetry(ctx, time.Hour, 5)); len(list) != 0 {
		t.Fatalf("asked again before it is stale: %+v", list)
	}
	time.Sleep(20 * time.Millisecond)
	list := must(st.ProPreviewsToRetry(ctx, 10*time.Millisecond, 5))
	if len(list) != 1 || list[0].ID != pv.ID {
		t.Fatalf("to ask again %+v", list)
	}
	again, ok := must2(st.RetryProPreview(ctx, pv.ID, 10*time.Millisecond))
	if !ok || again.Status != PreviewMaking || again.Attempts != 2 || again.ConversationID != "" || again.Error != "" {
		t.Fatalf("asked again %v %+v", ok, again)
	}
	// Taken: nobody takes it again at once, and with its attempts spent, never.
	if _, ok := must2(st.RetryProPreview(ctx, pv.ID, 10*time.Millisecond)); ok {
		t.Fatal("taken twice")
	}
	must(st.AddProPreviewDesign(ctx, pv.ID, previewDesign("Search")))
	if err := st.SetProPreviewConversation(ctx, pv.ID, "PREVIEW2"); err != nil {
		t.Fatal(err)
	}
	// A conversation of before ending changes nothing but what it cost.
	if old := must(st.EndProPreview(ctx, pv.ID, "PREVIEW1", 5, "")); old.Status != PreviewMaking || old.CostMicros != 5 {
		t.Fatalf("an older conversation's end %+v", old)
	}
	time.Sleep(20 * time.Millisecond)
	if _, ok := must2(st.RetryProPreview(ctx, pv.ID, 10*time.Millisecond)); ok {
		t.Fatal("asked a third time")
	}
	// Ended with one of two: ready, with what it has.
	if done := must(st.EndProPreview(ctx, pv.ID, "PREVIEW2", 10, "the answer ended before it was done")); done.Status != PreviewReady ||
		len(done.Designs) != 1 || done.CostMicros != 15 {
		t.Fatalf("ended with one %+v", done)
	}
}

func TestAProPreviewIsShownWithWhatItHasOnceStale(t *testing.T) {
	now := time.Now()
	making := ProPreview{Status: PreviewMaking, UpdatedAt: now.Add(-time.Hour)}
	if making.Shown(now, PreviewStale) != PreviewFailed {
		t.Fatal("a stale preview with none")
	}
	making.Designs = []DesignCard{{Name: "Search"}}
	if making.Shown(now, PreviewStale) != PreviewReady {
		t.Fatal("a stale preview with one")
	}
	making.UpdatedAt = now
	if making.Shown(now, PreviewStale) != PreviewMaking {
		t.Fatal("a fresh one")
	}
}

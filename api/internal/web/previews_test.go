package web

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// A project's Pro preview (docs/plans/design-flow.md, Pro previews), as the
// web app reads it for "What Go Pro builds next": its designs, locked, and
// each design's page.

func TestAProjectsProPreview(t *testing.T) {
	// Pro, so the customer may make the second project the test reads across.
	r := newRig(t, options{plan: plans.Pro})
	ctx := context.Background()
	c := r.customer("ana@bakery.example")
	pr := c.project("bakery")

	var out map[string]any
	if status := c.do("GET", "/api/projects/"+pr.ID+"/pro-preview", nil, &out); status != 200 || out["preview"] != nil {
		t.Fatalf("a project with none: %d %v", status, out)
	}

	spec, _ := r.store.ProposeSpec(ctx, pr.ID, store.SpecWebApp, "Bakery", "s", "m", twoSteps)
	pv, claim, err := r.store.ClaimProPreview(ctx, store.ProPreview{ProjectID: pr.ID, SpecID: spec.ID, Palette: sunrise,
		Wanted: store.PreviewDesigns}, 100)
	if err != nil || claim != store.PreviewMade {
		t.Fatalf("claim %s, %v", claim, err)
	}
	// Making, with none yet: two places the web app fills as they come.
	c.do("GET", "/api/projects/"+pr.ID+"/pro-preview", nil, &out)
	if view := out["preview"].(map[string]any); view["status"] != "making" || view["wanted"] != 2.0 || len(view["designs"].([]any)) != 0 {
		t.Fatalf("making %v", view)
	}
	for _, name := range []string{"Gallery first", "Order first"} {
		if _, err := r.store.AddProPreviewDesign(ctx, pv.ID, store.DesignCard{Name: name, Idea: "The idea of " + name,
			Palette: sunrise, HTML: pageOf(name)}); err != nil {
			t.Fatal(err)
		}
	}
	resp := c.request("GET", "/api/projects/"+pr.ID+"/pro-preview", nil, false)
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if strings.Contains(string(raw), "Café") {
		t.Fatalf("the preview carries its pages: %s", raw)
	}
	c.do("GET", "/api/projects/"+pr.ID+"/pro-preview", nil, &out)
	view := out["preview"].(map[string]any)
	designs := view["designs"].([]any)
	if view["status"] != "ready" || len(designs) != 2 || view["palette"].(map[string]any)["name"] != "Sunrise" {
		t.Fatalf("ready %v", view)
	}
	for i, raw := range designs {
		d := raw.(map[string]any)
		if d["index"] != float64(i) || d["preview"] != "pro" || d["locked"] != true || d["has_html"] != true || d["name"] == "" {
			t.Fatalf("design %d %v", i, d)
		}
	}

	page := c.request("GET", "/api/projects/"+pr.ID+"/pro-preview/designs/1", nil, false)
	body, _ := io.ReadAll(page.Body)
	page.Body.Close()
	if page.StatusCode != 200 || string(body) != pageOf("Order first") || page.Header.Get("Content-Security-Policy") != DesignCSP ||
		page.Header.Get("X-Frame-Options") != "SAMEORIGIN" || page.Header.Get("Content-Type") != "text/html; charset=utf-8" {
		t.Fatalf("design 1's page %d %q %v", page.StatusCode, body, page.Header)
	}
	other := c.project("other")
	eve := r.customer("eve@example.com")
	for _, p := range []struct {
		who  *customer
		path string
	}{
		{c, "/api/projects/" + pr.ID + "/pro-preview/designs/2"},
		{c, "/api/projects/" + pr.ID + "/pro-preview/designs/-1"},
		{c, "/api/projects/" + pr.ID + "/pro-preview/designs/nope"},
		{c, "/api/projects/" + other.ID + "/pro-preview/designs/0"},
		{eve, "/api/projects/" + pr.ID + "/pro-preview/designs/0"},
		{eve, "/api/projects/" + pr.ID + "/pro-preview"},
	} {
		resp := p.who.request("GET", p.path, nil, false)
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound || strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") {
			t.Errorf("%s: %d", p.path, resp.StatusCode)
		}
	}
}

// A design marked as one of Pro's is never built with, on any plan: the
// build refuses it on the server, whatever the page offers.
func TestALockedDesignIsRefusedAsABuildsDesign(t *testing.T) {
	for _, plan := range []plans.ID{plans.Free, plans.Pro} {
		t.Run(string(plan), func(t *testing.T) {
			r := newRig(t, options{plan: plan})
			ctx := context.Background()
			c := r.customer("ana@bakery.example")
			pr := c.project("bakery")
			spec, _ := r.store.ProposeSpec(ctx, pr.ID, store.SpecWebApp, "Bakery", "s", "m", twoSteps)
			chosen(t, r, pr.ID, spec.ID, sunrise)
			locked := card(t, r, pr.ID, store.KindDesign, "Design: Gallery first", store.DesignCard{Name: "Gallery first",
				Idea: "Pro's.", Palette: sunrise, HTML: pageOf("Gallery first"), Preview: store.PreviewPro})
			status, out := buildIt(c, pr.ID, spec.ID, locked.ID)
			if status != http.StatusForbidden || out["code"] != "pro_preview" {
				t.Fatalf("a locked design: %d %v", status, out)
			}
			if got, _ := r.store.Spec(ctx, spec.ID); got.Status != store.SpecProposed {
				t.Fatalf("a refused build accepted the spec: %s", got.Status)
			}
			// The customer's own design builds.
			own := designCard(t, r, pr.ID, "Search first", sunrise)
			if status, out := buildIt(c, pr.ID, spec.ID, own.ID); status != http.StatusAccepted {
				t.Fatalf("their own design: %d %v", status, out)
			}
		})
	}
}

// What a preview's design's index names is the project's preview's alone:
// a preview's design is no message, so a build naming its place names none.
func TestAPreviewsDesignIsNoMessageToBuildWith(t *testing.T) {
	r := newRig(t, options{})
	ctx := context.Background()
	c := r.customer("ana@bakery.example")
	pr := c.project("bakery")
	spec, _ := r.store.ProposeSpec(ctx, pr.ID, store.SpecWebApp, "Bakery", "s", "m", twoSteps)
	chosen(t, r, pr.ID, spec.ID, sunrise)
	pv, _, _ := r.store.ClaimProPreview(ctx, store.ProPreview{ProjectID: pr.ID, SpecID: spec.ID, Palette: sunrise, Wanted: 2}, 100)
	if _, err := r.store.AddProPreviewDesign(ctx, pv.ID, store.DesignCard{Name: "Gallery first", Idea: "Pro's.",
		Palette: sunrise, HTML: pageOf("Gallery first")}); err != nil {
		t.Fatal(err)
	}
	msgs, _ := r.store.Messages(ctx, pr.ID, 0)
	for _, m := range msgs {
		if m.Kind == store.KindDesign {
			t.Fatalf("a preview's design is a message: %+v", m)
		}
	}
	for _, id := range []int64{pv.ID, pv.ID + 1, 1} {
		if status, out := buildIt(c, pr.ID, spec.ID, id); status == http.StatusAccepted {
			t.Fatalf("design %d built: %v", id, out)
		}
	}
	if got, _ := r.store.Spec(ctx, spec.ID); got.Status != store.SpecProposed {
		t.Fatalf("the spec %s", fmt.Sprint(got.Status))
	}
}

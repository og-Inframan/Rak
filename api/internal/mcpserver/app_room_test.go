package mcpserver

import (
	"context"
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// A plan's limit counts apps across the customer's projects, each project's
// main app among them (docs/plans/apps-table.md): get_project says the room,
// and the planner is refused apps the customer could not accept.
func TestAPlansLimitCountsApps(t *testing.T) {
	f := newFixture(t) // Pro: three apps
	ctx := context.Background()
	f.status(t, store.ProjectLive)
	sp, _ := f.st.ProposeSpec(ctx, f.project.ID, store.SpecWebApp, "Shops", "s", "# Shops", []store.Step{{Title: "Home"}})
	if _, err := f.st.SetSpecApps(ctx, sp.ID, []store.App{{Name: "partner", Title: "Partner app", For: "Shopkeepers."}}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.AcceptSpec(ctx, sp.ID); err != nil {
		t.Fatal(err)
	}
	_, _, res := toolResult(t, f.post(t, call("get_project", nil), nil))
	plan, _ := res["plan"].(map[string]any)
	if plan["max_apps"] != float64(3) || plan["apps"] != float64(2) {
		t.Fatalf("get_project's plan: %v", plan)
	}

	change := func(apps ...map[string]any) map[string]any {
		list := make([]any, len(apps))
		for i, a := range apps {
			list[i] = a
		}
		return map[string]any{"description": "An admin app for the owner, and a rider app for riders.", "apps": list}
	}
	admin := map[string]any{"name": "admin", "title": "Admin app", "for": "The owner runs every shop."}
	rider := map[string]any{"name": "rider", "title": "Rider app", "for": "Riders take the deliveries."}
	text, isErr, _ := toolResult(t, f.post(t, call("propose_change", change(admin, rider)), nil))
	if !isErr || !strings.Contains(text, "Pro plan has room for 3 apps") || !strings.Contains(text, "they have 2, and these would add 2") ||
		!strings.Contains(text, "at most 1 new app") || !strings.Contains(text, "upgrade") {
		t.Fatalf("two apps past the Pro plan's room: %v %q", isErr, text)
	}
	// Renaming the project's own app takes no room, and the third app fits.
	partner := map[string]any{"name": "partner", "title": "Dukaan Partner", "for": "Shopkeepers and riders."}
	if text, isErr, _ := toolResult(t, f.post(t, call("propose_change", change(partner, admin)), nil)); isErr {
		t.Fatalf("a rename and one app within the room: %q", text)
	}
}

// On Free, one app is all: a spec proposing another is refused before the
// customer could be shown it, with what to do.
func TestFreeHasRoomForOneApp(t *testing.T) {
	f := newFixtureOn(t, plans.Free)
	args := specArgs("Shops", "s", "# Shops\n\nThe partner app lets shopkeepers list stock.")
	args["steps"] = []any{map[string]any{"title": "Partner app", "description": "The Partner app's pages for shopkeepers."}}
	args["apps"] = []any{map[string]any{"name": "partner", "title": "Partner app", "for": "Shopkeepers list stock."}}
	text, isErr, _ := toolResult(t, f.post(t, call("propose_spec", args), nil))
	if !isErr || !strings.Contains(text, "Free plan has room for 1 app") || !strings.Contains(text, "Propose no new app") {
		t.Fatalf("a second app on Free: %v %q", isErr, text)
	}
}

package web

import (
	"context"
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// A plan's limit counts apps across the account's projects, each project's
// main app among them (docs/plans/apps-table.md): a change that would give
// the account more than its plan has room for is refused as it is accepted,
// with what the plan has room for, and one that renames an app is not.
func TestAcceptingAChangeCountsItsApps(t *testing.T) {
	r := newRig(t, options{})
	ctx := context.Background()
	c := r.customer("apps@example.com")
	c.onPlan(plans.Pro)
	pr := r.liveProject(c, "dukaan")
	two := store.ChangePlan{Title: "Partner and rider apps", Description: "Shopkeepers and riders each get an app.",
		Apps:  []store.App{{Name: "partner", Title: "Partner app", For: "Shopkeepers."}, {Name: "rider", Title: "Rider app", For: "Riders."}},
		Steps: []store.ChangeStep{{Title: "Partner app and Rider app", Description: "Both apps' pages."}}}
	ch, err := r.store.ProposeChangePlan(ctx, pr.ID, two)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if status := c.do("POST", "/api/projects/"+pr.ID+"/changes/"+ch.ID+"/accept", nil, &out); status != 202 {
		t.Fatalf("two more apps on room for three: %d %v", status, out)
	}
	r.finish(pr.ID, store.BuildSucceeded, "", store.Build{})

	// Three apps now: an admin app is a fourth.
	admin := store.ChangePlan{Title: "Admin app", Description: "The owner's Admin app runs every shop.",
		Apps: []store.App{{Name: "admin", Title: "Admin app", For: "The owner."}}}
	ch, err = r.store.ProposeChangePlan(ctx, pr.ID, admin)
	if err != nil {
		t.Fatal(err)
	}
	status := c.do("POST", "/api/projects/"+pr.ID+"/changes/"+ch.ID+"/accept", nil, &out)
	words, _ := out["error"].(string)
	if status != 403 || out["code"] != "plan_limit" || !strings.Contains(words, "This adds 1 app, and your account has 3 apps of the 3") ||
		!strings.Contains(words, "Your Pro plan has room for 3 apps") {
		t.Fatalf("a fourth app on Pro: %d %v", status, out)
	}

	// Renaming one takes no room.
	rename := store.ChangePlan{Title: "Seller app", Description: "The Partner app is the Seller app.",
		Apps: []store.App{{Name: "partner", Title: "Seller app", For: "Sellers."}}}
	ch, err = r.store.ProposeChangePlan(ctx, pr.ID, rename)
	if err != nil {
		t.Fatal(err)
	}
	if status := c.do("POST", "/api/projects/"+pr.ID+"/changes/"+ch.ID+"/accept", nil, &out); status != 202 {
		t.Fatalf("renaming an app: %d %v", status, out)
	}
}

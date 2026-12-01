package store

import (
	"context"
	"errors"
	"strings"
	"testing"
)

var partner = App{Name: "partner", Title: "Partner app", For: "Shopkeepers list their stock and riders take orders."}

// giveApps gives the project apps, as accepting a spec that proposes them
// does (mergeProjectApps).
func giveApps(t *testing.T, st *Postgres, projectID string, apps ...App) {
	t.Helper()
	ctx := context.Background()
	tx, err := st.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if err := mergeProjectApps(ctx, tx, projectID, apps); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
}

// A project's apps (docs/plans/several-apps.md): a spec proposes them, Build
// with this design merges them into the project's, a change adds more or
// renames one, and a release sets their addresses; none is ever taken away.
func TestAProjectsAppsComeFromItsSpecAndItsChanges(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := must(st.UpsertGoogleUser(ctx, "apps@example.com", "Apps", "sub-apps"))
	pr := must(st.CreateProject(ctx, u.ID, "Apni Dukaan"))
	if len(pr.Apps) != 0 || pr.Apps == nil {
		t.Fatalf("a new project's apps are %#v, not an empty list", pr.Apps)
	}

	sp := must(st.ProposeSpec(ctx, pr.ID, SpecWebApp, "Apni Dukaan", "s", "m", []Step{{Title: "a", Description: "b"}}))
	if sp.Apps == nil || len(sp.Apps) != 0 {
		t.Fatalf("a spec proposed with none has apps %#v", sp.Apps)
	}
	sp = must(st.SetSpecApps(ctx, sp.ID, []App{partner}))
	if len(sp.Apps) != 1 || sp.Apps[0] != partner {
		t.Fatalf("set, the spec's apps are %+v", sp.Apps)
	}
	if got := must(st.LatestSpec(ctx, pr.ID)); len(got.Apps) != 1 || got.Apps[0].Name != "partner" {
		t.Fatalf("read back, the spec's apps are %+v", got.Apps)
	}
	// The project has none until the spec is accepted.
	if got := must(st.Project(ctx, pr.ID)); len(got.Apps) != 0 {
		t.Fatalf("before Build the project's apps are %+v", got.Apps)
	}
	if _, _, err := st.QueueDesignBuild(ctx, sp.ID, ChosenDesign{DesignCard: DesignCard{Name: "Bazaar", HTML: "<p>hi</p>"}}); err != nil {
		t.Fatal(err)
	}
	got := must(st.Project(ctx, pr.ID))
	if len(got.Apps) != 1 || got.Apps[0] != partner {
		t.Fatalf("after Build the project's apps are %+v", got.Apps)
	}
	// A spec accepted can no longer be given apps.
	if _, err := st.SetSpecApps(ctx, sp.ID, nil); !errors.Is(err, ErrConflict) {
		t.Fatalf("setting an accepted spec's apps: %v", err)
	}

	// A release sets the addresses; a name the project has no app of is
	// passed over.
	got = must(st.SetProjectAppURLs(ctx, pr.ID, map[string]string{"partner": "https://partner-apni.example", "ghost": "https://x"}))
	if len(got.Apps) != 1 || got.Apps[0].URL != "https://partner-apni.example" {
		t.Fatalf("with its address the project's apps are %+v", got.Apps)
	}

	// A change adds an app and renames one; the address stays.
	admin := App{Name: "staff", Title: "Staff app", For: "The shop's staff run orders and refunds."}
	renamed := App{Name: "partner", Title: "Seller app", For: "Sellers list their stock."}
	c := must(st.ProposeChangePlan(ctx, pr.ID, ChangePlan{Description: "Add a staff app", Apps: []App{renamed, admin}}))
	if len(c.Apps) != 2 {
		t.Fatalf("the change's apps are %+v", c.Apps)
	}
	if _, err := st.AcceptChange(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	got = must(st.Project(ctx, pr.ID))
	if len(got.Apps) != 2 || got.Apps[0].Name != "partner" || got.Apps[0].Title != "Seller app" ||
		got.Apps[0].URL != "https://partner-apni.example" || got.Apps[1].Name != "staff" || got.Apps[1].URL != "" {
		t.Fatalf("after the change the project's apps are %+v", got.Apps)
	}
	// UpdateProject leaves them as they are.
	got.Apps = nil
	if err := st.UpdateProject(ctx, got); err != nil {
		t.Fatal(err)
	}
	if again := must(st.Project(ctx, pr.ID)); len(again.Apps) != 2 {
		t.Fatalf("UpdateProject wrote the apps: %+v", again.Apps)
	}
}

func TestAppsProblem(t *testing.T) {
	ok := []App{partner, {Name: "rider2", Title: "Rider", For: "Delivery riders."}}
	if why := AppsProblem(ok); why != "" {
		t.Fatalf("good apps refused: %s", why)
	}
	for name, c := range map[string]struct {
		apps []App
		want string
	}{
		"a hyphen":   {[]App{{Name: "my-shop", Title: "t", For: "f"}}, "lower-case letters and digits"},
		"one letter": {[]App{{Name: "p", Title: "t", For: "f"}}, "2 to 12"},
		"web":        {[]App{{Name: "web", Title: "t", For: "f"}}, "keeps for itself"},
		"twice":      {[]App{partner, partner}, "another app's name"},
		"no title":   {[]App{{Name: "seller", For: "f"}}, "title"},
		"no for":     {[]App{{Name: "seller", Title: "t"}}, ".for"},
		"too many":   {[]App{{Name: "aa", Title: "t", For: "f"}, {Name: "bb", Title: "t", For: "f"}, {Name: "cc", Title: "t", For: "f"}, {Name: "dd", Title: "t", For: "f"}, {Name: "ee", Title: "t", For: "f"}}, "at most"},
	} {
		if why := AppsProblem(c.apps); !strings.Contains(why, c.want) {
			t.Errorf("%s: %q, wanted it to say %q", name, why, c.want)
		}
	}
}

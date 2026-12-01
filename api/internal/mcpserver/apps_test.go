package mcpserver

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// partnerSteps are a spec's steps that build a partner app's pages beside
// the main app's.
var partnerSteps = []any{
	map[string]any{"title": "Browse the shops", "description": "The home page (/) lists the shops, with sample shops."},
	map[string]any{"title": "Partner app: list your shop", "description": "In the partner app, a shopkeeper lists their stock and prices (/)."},
	map[string]any{"title": "Riders take deliveries", "description": "In the Rider app, a rider sees the orders to deliver (/orders).", "backend": true},
}

// anEdit is one of propose_spec's edits.
func anEdit(find, replace string) map[string]any {
	return map[string]any{"find": find, "replace": replace}
}

func partner() map[string]any {
	return map[string]any{"name": "partner", "title": "Partner app", "for": "Shopkeepers list their stock and prices."}
}

func rider() map[string]any {
	return map[string]any{"name": "rider", "title": "Rider app", "for": "Delivery riders take the orders to deliver."}
}

// shopSpecArgs are propose_spec's arguments of a spec with a partner app and
// a rider app.
func shopSpecArgs() map[string]any {
	return map[string]any{"kind": "web_app", "title": "Apni Dukaan", "summary": "The town's shops, in one app.",
		"markdown": "# Apni Dukaan\n\n## Pages\n### Home (`/`)\n- **Shows:** the shops", "steps": partnerSteps,
		"apps": []any{partner(), rider()}}
}

func TestProposeSpecGivesTheProjectApps(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	text, isErr, res := toolResult(t, f.post(t, call("propose_spec", shopSpecArgs()), nil))
	if isErr {
		t.Fatal(text)
	}
	note := res["note"].(string)
	if !strings.Contains(note, "propose_palettes") || !strings.Contains(note, "Partner app (partner) and Rider app (rider)") ||
		!strings.Contains(note, "at its own address once released") {
		t.Fatalf("note = %q", note)
	}
	if apps := res["apps"].([]any); len(apps) != 2 || apps[0].(map[string]any)["name"] != "partner" {
		t.Fatalf("apps = %v", res["apps"])
	}
	sp, _ := f.st.LatestSpec(ctx, f.project.ID)
	want := []store.App{
		{Name: "partner", Title: "Partner app", For: "Shopkeepers list their stock and prices."},
		{Name: "rider", Title: "Rider app", For: "Delivery riders take the orders to deliver."},
	}
	if len(sp.Apps) != 2 || sp.Apps[0] != want[0] || sp.Apps[1] != want[1] {
		t.Fatalf("the spec's apps = %+v", sp.Apps)
	}
	// get_project shows them on the spec; the project has none until the
	// spec is accepted.
	_, _, proj := toolResult(t, f.post(t, call("get_project", nil), nil))
	apps := proj["spec"].(map[string]any)["apps"].([]any)
	if len(apps) != 2 || apps[1].(map[string]any)["title"] != "Rider app" || apps[1].(map[string]any)["url"] != nil {
		t.Fatalf("the spec's apps = %v", apps)
	}
	if proj["project"].(map[string]any)["apps"] != nil {
		t.Fatalf("a project with its spec proposed has apps: %v", proj["project"])
	}

	// An edit that leaves the apps out keeps them.
	_, _, res = toolResult(t, f.post(t, call("propose_spec", map[string]any{"edits": []any{anEdit("the shops", "the town's shops")}}), nil))
	if sp, _ = f.st.LatestSpec(ctx, f.project.ID); sp.Version != 2 || len(sp.Apps) != 2 {
		t.Fatalf("an edit left %+v", sp.Apps)
	}
	if !strings.Contains(res["note"].(string), "Rider app (rider)") {
		t.Fatalf("note = %q", res["note"])
	}
	// One that sends them replaces them, and [] takes them away.
	_, _, _ = toolResult(t, f.post(t, call("propose_spec", map[string]any{"edits": []any{anEdit("town's", "town")},
		"apps": []any{partner()}}), nil))
	if sp, _ = f.st.LatestSpec(ctx, f.project.ID); len(sp.Apps) != 1 || sp.Apps[0].Name != "partner" {
		t.Fatalf("apps sent with an edit = %+v", sp.Apps)
	}
	_, _, res = toolResult(t, f.post(t, call("propose_spec", map[string]any{"edits": []any{anEdit("town", "town's")},
		"apps": []any{}}), nil))
	if sp, _ = f.st.LatestSpec(ctx, f.project.ID); len(sp.Apps) != 0 || res["apps"] != nil ||
		strings.Contains(res["note"].(string), "its own address") {
		t.Fatalf("apps: [] left %+v, %v", sp.Apps, res)
	}
	// The whole spec again, with no apps, is an app of one.
	_, _, _ = toolResult(t, f.post(t, call("propose_spec", shopSpecArgs()), nil))
	_, _, _ = toolResult(t, f.post(t, call("propose_spec", specArgs("t", "s", "m")), nil))
	if sp, _ = f.st.LatestSpec(ctx, f.project.ID); len(sp.Apps) != 0 {
		t.Fatalf("the whole spec with no apps kept %+v", sp.Apps)
	}

	// Accepted, the project has them, with their addresses once released.
	_, _, _ = toolResult(t, f.post(t, call("propose_spec", shopSpecArgs()), nil))
	sp, _ = f.st.LatestSpec(ctx, f.project.ID)
	if _, err := f.st.AcceptSpec(ctx, sp.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.SetProjectAppURLs(ctx, f.project.ID, map[string]string{"partner": "https://partner-apni-dukaan.example"}); err != nil {
		t.Fatal(err)
	}
	_, _, proj = toolResult(t, f.post(t, call("get_project", nil), nil))
	apps = proj["project"].(map[string]any)["apps"].([]any)
	if len(apps) != 2 || apps[0].(map[string]any)["url"] != "https://partner-apni-dukaan.example" ||
		apps[0].(map[string]any)["for"] != "Shopkeepers list their stock and prices." || apps[1].(map[string]any)["url"] != nil {
		t.Fatalf("the project's apps = %v", apps)
	}
	_, _, status := toolResult(t, f.post(t, call("get_build_status", nil), nil))
	if apps := status["apps"].([]any); len(apps) != 2 || apps[0].(map[string]any)["url"] != "https://partner-apni-dukaan.example" {
		t.Fatalf("get_build_status's apps = %v", status["apps"])
	}
}

func TestProposeSpecsAppsRefusals(t *testing.T) {
	f := newFixture(t)
	app := func(name, title, forWhom any) map[string]any {
		return map[string]any{"name": name, "title": title, "for": forWhom}
	}
	with := func(apps any, over map[string]any) map[string]any {
		args := shopSpecArgs()
		args["apps"] = apps
		for k, v := range over {
			args[k] = v
		}
		return args
	}
	five := []any{partner(), rider(), app("seller", "Seller", "s"), app("staff", "Staff", "s"), app("admin", "Owner", "o")}
	for _, c := range []struct {
		name string
		args map[string]any
		want string
	}{
		{"not a list", with("partner", nil), "apps must be a list."},
		{"not an object", with([]any{"partner"}, nil), "apps[0] must be an object."},
		{"an unknown field", with([]any{map[string]any{"name": "partner", "title": "P", "for": "f", "url": "x"}}, nil), "apps[0] takes no field url."},
		{"no name", with([]any{app(nil, "P", "f")}, nil), "apps[0].name is required."},
		{"no title", with([]any{app("partner", " ", "f")}, nil), "apps[0].title is required."},
		{"no sentence", with([]any{app("partner", "P", nil)}, nil), "apps[0].for is required. Say who the app is for"},
		{"a long title", with([]any{app("partner", strings.Repeat("a", 31), "f")}, nil), "apps[0].title is at most 30 characters"},
		{"a long sentence", with([]any{app("partner", "P", strings.Repeat("a", 201))}, nil), "apps[0].for is at most 200 characters"},
		{"capitals", with([]any{app("Partner", "P", "f")}, nil), `"Partner" is not.`},
		{"a hyphen", with([]any{app("shop-owner", "P", "f")}, nil), "lower-case letters and digits, a letter first"},
		{"too long a name", with([]any{app("deliverypartner", "P", "f")}, nil), "an app's name is 2 to 12 characters"},
		{"a name RAK keeps", with([]any{app("web", "P", "f")}, nil), `"web" is a name RAK keeps for itself`},
		{"one name twice", with([]any{partner(), app("partner", "Again", "f")}, nil), `"partner" is another app's name too`},
		{"five", with(five, nil), "A project has at most 4 apps besides its main one; these are 5. An app is an entry point"},
		{"a landing page", with([]any{partner()}, map[string]any{"kind": "landing_page"}), "A landing page is one page"},
		{"a step names none", with([]any{partner(), app("staff", "Kitchen", "The cooks see the orders.")}, nil),
			"No step names the app staff (Kitchen)."},
	} {
		text, isErr, _ := toolResult(t, f.post(t, call("propose_spec", c.args), nil))
		if !isErr || !strings.Contains(text, c.want) {
			t.Errorf("%s: %v %q", c.name, isErr, text)
		}
	}
	if sp, err := f.st.LatestSpec(context.Background(), f.project.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("a refused spec was kept: %+v", sp)
	}
	// An edit that makes a spec with apps a landing page is refused too,
	// unless it takes the apps away.
	if text, isErr, _ := toolResult(t, f.post(t, call("propose_spec", shopSpecArgs()), nil)); isErr {
		t.Fatal(text)
	}
	text, isErr, _ := toolResult(t, f.post(t, call("propose_spec", map[string]any{"kind": "landing_page", "edits": []any{anEdit("the shops", "us")}}), nil))
	if !isErr || !strings.Contains(text, "send apps: []") {
		t.Fatalf("%v %q", isErr, text)
	}
	if text, isErr, _ := toolResult(t, f.post(t, call("propose_spec", map[string]any{"kind": "landing_page", "apps": []any{},
		"edits": []any{anEdit("the shops", "us")}}), nil)); isErr {
		t.Fatal(text)
	}
}

// A project whose first build failed keeps the apps of the spec it was built
// from, and a new spec's are held to four with them.
func TestASpecsAppsCountTheProjectsOwn(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	_, _, _ = toolResult(t, f.post(t, call("propose_spec", shopSpecArgs()), nil))
	sp, _ := f.st.LatestSpec(ctx, f.project.ID)
	if _, err := f.st.AcceptSpec(ctx, sp.ID); err != nil {
		t.Fatal(err)
	}
	f.status(t, store.ProjectFailed)
	args := shopSpecArgs()
	args["apps"] = []any{
		map[string]any{"name": "seller", "title": "Seller", "for": "Sellers."},
		map[string]any{"name": "staff", "title": "Staff", "for": "The staff."},
		map[string]any{"name": "admin", "title": "Owner", "for": "The owner."},
	}
	args["steps"] = []any{
		map[string]any{"title": "Home", "description": "The home page (/)."},
		map[string]any{"title": "Seller, Staff and Owner apps", "description": "The seller, staff and owner apps' pages."},
	}
	text, isErr, _ := toolResult(t, f.post(t, call("propose_spec", args), nil))
	if !isErr || !strings.Contains(text, "The project has 2 apps besides its main one already (partner, rider)") ||
		!strings.Contains(text, "would have 5") {
		t.Fatalf("%v %q", isErr, text)
	}
	// Its own apps again are a rename, and need no step.
	args["apps"] = []any{map[string]any{"name": "rider", "title": "Delivery", "for": "Riders deliver."}}
	if text, isErr, _ := toolResult(t, f.post(t, call("propose_spec", args), nil)); isErr {
		t.Fatal(text)
	}
}

func TestAStoreThatCannotKeepTheAppsIsASentence(t *testing.T) {
	f := newFixture(t)
	f.st.Fail = func(method string) error {
		if method == "SetSpecApps" {
			return errors.New("the database is down")
		}
		return nil
	}
	text, isErr, _ := toolResult(t, f.post(t, call("propose_spec", shopSpecArgs()), nil))
	if !isErr || strings.Contains(text, "database") || !strings.Contains(text, "with its apps") {
		t.Fatalf("%v %q", isErr, text)
	}
}

// sellerPortal is a change that adds a seller app, its steps naming it.
func sellerPortal() map[string]any {
	return map[string]any{"title": "Seller portal", "description": "Sellers run their own shop in an app of their own.",
		"steps": []any{
			map[string]any{"title": "Seller app: sign in", "description": "In the seller app, sellers sign in with their phone (/)."},
			map[string]any{"title": "List your products", "description": "In the seller app, a seller adds products (/products)."},
		},
		"apps": []any{map[string]any{"name": "seller", "title": "Seller app", "for": "Sellers list their products and see their orders."}},
	}
}

func TestProposeChangeAddsApps(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.status(t, store.ProjectLive)
	text, isErr, res := toolResult(t, f.post(t, call("propose_change", sellerPortal()), nil))
	if isErr {
		t.Fatal(text)
	}
	if note := res["note"].(string); !strings.Contains(note, "gives the project the app Seller app (seller) besides the main app") ||
		!strings.Contains(note, "at its own address once the step that builds it is live") {
		t.Fatalf("note = %q", note)
	}
	if apps := res["apps"].([]any); len(apps) != 1 || apps[0].(map[string]any)["name"] != "seller" {
		t.Fatalf("apps = %v", res["apps"])
	}
	c, _ := f.st.Change(ctx, res["change_id"].(string))
	if len(c.Apps) != 1 || c.Apps[0] != (store.App{Name: "seller", Title: "Seller app", For: "Sellers list their products and see their orders."}) {
		t.Fatalf("the change's apps = %+v", c.Apps)
	}
	_, _, proj := toolResult(t, f.post(t, call("get_project", nil), nil))
	if apps := proj["change"].(map[string]any)["apps"].([]any); len(apps) != 1 || apps[0].(map[string]any)["title"] != "Seller app" {
		t.Fatalf("get_project's change = %v", proj["change"])
	}
	// Accepted, the project has it; its build's change carries it.
	if _, _, err := f.st.QueueChangeBuild(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	p, _ := f.st.Project(ctx, f.project.ID)
	if len(p.Apps) != 1 || p.Apps[0].Name != "seller" {
		t.Fatalf("the project's apps = %+v", p.Apps)
	}
	_, _, status := toolResult(t, f.post(t, call("get_build_status", nil), nil))
	if status["change"].(map[string]any)["apps"] == nil || status["apps"] == nil {
		t.Fatalf("get_build_status = %v", status)
	}
	_, _, proj = toolResult(t, f.post(t, call("get_project", nil), nil))
	if changes := proj["changes"].([]any); changes[0].(map[string]any)["apps"] == nil {
		t.Fatalf("get_project's changes = %v", changes)
	}
}

// A change that gives one of the project's apps a new title or sentence
// renames it, and needs no step that names it.
func TestProposeChangeRenamesAnApp(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	sp, _ := f.st.ProposeSpec(ctx, f.project.ID, store.SpecWebApp, "Shops", "s", "# Shops", []store.Step{{Title: "Home"}})
	if _, err := f.st.SetSpecApps(ctx, sp.ID, []store.App{{Name: "seller", Title: "Seller app", For: "Sellers."}}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.AcceptSpec(ctx, sp.ID); err != nil {
		t.Fatal(err)
	}
	f.status(t, store.ProjectLive)
	rename := map[string]any{"description": "Call it Shop owners on its home page.",
		"apps": []any{map[string]any{"name": "seller", "title": "Shop owners", "for": "Shop owners run their shop."}}}
	text, isErr, res := toolResult(t, f.post(t, call("propose_change", rename), nil))
	if isErr {
		t.Fatal(text)
	}
	if note := res["note"].(string); !strings.Contains(note, "It gives the app Shop owners (seller) the title and sentence it shows") ||
		strings.Contains(note, "besides the main app") {
		t.Fatalf("a rename's note = %q", note)
	}
}

func TestProposeChangesAppsRefusals(t *testing.T) {
	// On Showcase, whose thirty apps leave room: these are a project's own
	// limit of four apps besides its main one.
	f := newFixtureOn(t, plans.Showcase)
	ctx := context.Background()
	f.status(t, store.ProjectLive)
	// The project has three apps from its spec.
	sp, _ := f.st.ProposeSpec(ctx, f.project.ID, store.SpecWebApp, "Shops", "s", "# Shops", []store.Step{{Title: "Home"}})
	apps := []store.App{{Name: "partner", Title: "Partner", For: "p"}, {Name: "rider", Title: "Rider", For: "r"}, {Name: "staff", Title: "Staff", For: "s"}}
	if _, err := f.st.SetSpecApps(ctx, sp.ID, apps); err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.AcceptSpec(ctx, sp.ID); err != nil {
		t.Fatal(err)
	}
	f.status(t, store.ProjectLive)
	with := func(change func(map[string]any)) map[string]any {
		args := sellerPortal()
		change(args)
		return args
	}
	two := []any{
		map[string]any{"name": "seller", "title": "Seller app", "for": "Sellers."},
		map[string]any{"name": "admin", "title": "Owner app", "for": "The owner."},
	}
	for _, c := range []struct {
		name string
		args map[string]any
		want string
	}{
		{"past four with the project's", with(func(a map[string]any) {
			a["apps"] = two
			a["steps"] = []any{map[string]any{"title": "Seller and Owner apps", "description": "Both apps' pages."}}
		}), "The project has 3 apps besides its main one already (partner, rider, staff), and a project has at most 4: with these it would have 5."},
		{"a step names none", with(func(a map[string]any) {
			a["steps"] = []any{map[string]any{"title": "Sign in", "description": "Shopkeepers sign in with their phone (/)."}}
		}), "No step names the app seller (Seller app)."},
		{"a change of one step whose words name none", with(func(a map[string]any) {
			delete(a, "steps")
			a["description"] = "Shopkeepers sign in with their phone."
		}), "No step names the app seller"},
		{"a bad name", with(func(a map[string]any) {
			a["apps"] = []any{map[string]any{"name": "rak", "title": "R", "for": "f"}}
		}), `"rak" is a name RAK keeps for itself`},
		{"an unknown field", with(func(a map[string]any) {
			a["apps"] = []any{map[string]any{"name": "seller", "title": "S", "for": "f", "android": true}}
		}), "apps[0] takes no field android."},
	} {
		text, isErr, _ := toolResult(t, f.post(t, call("propose_change", c.args), nil))
		if !isErr || !strings.Contains(text, c.want) {
			t.Errorf("%s: %v %q", c.name, isErr, text)
		}
	}
	if _, err := f.st.LatestChange(ctx, f.project.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("a refused change was kept")
	}
	// The fourth app, named in a change of one step, is taken.
	one := map[string]any{"description": "A seller app where sellers list their products.",
		"apps": []any{map[string]any{"name": "seller", "title": "Seller app", "for": "Sellers."}}}
	if text, isErr, _ := toolResult(t, f.post(t, call("propose_change", one), nil)); isErr {
		t.Fatal(text)
	}
}

// project_now shows the project's apps, the spec's and each change's.
func TestProjectNowShowsTheApps(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	sp, _ := f.st.ProposeSpec(ctx, f.project.ID, store.SpecWebApp, "Shops", "s", "# Shops\n\n## Pages\n### Home (`/`)\n",
		[]store.Step{{Title: "Home"}, {Title: "Partner app"}})
	if _, err := f.st.SetSpecApps(ctx, sp.ID, []store.App{{Name: "partner", Title: "Partner app", For: "Shopkeepers."}}); err != nil {
		t.Fatal(err)
	}
	_, _ = f.st.AcceptSpec(ctx, sp.ID)
	f.status(t, store.ProjectLive)
	ch, err := f.st.ProposeChangePlan(ctx, f.project.ID, store.ChangePlan{Description: "A rider app for riders.",
		Apps: []store.App{{Name: "rider", Title: "Rider app", For: "Riders."}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.AcceptChange(ctx, ch.ID); err != nil {
		t.Fatal(err)
	}
	read := time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)
	f.attach(t, store.ReferenceMidProject, &read, []string{"/"}, "")
	_, _, res := toolResult(t, f.post(t, call("get_reference", nil), nil))
	now := res["project_now"].(map[string]any)
	if apps := now["apps"].([]any); len(apps) != 2 || apps[0].(map[string]any)["name"] != "partner" || apps[1].(map[string]any)["name"] != "rider" {
		t.Fatalf("project_now's apps = %v", now["apps"])
	}
	if apps := now["spec"].(map[string]any)["apps"].([]any); len(apps) != 1 {
		t.Fatalf("project_now's spec = %v", now["spec"])
	}
	changes := now["changes"].([]any)
	if apps := changes[len(changes)-1].(map[string]any)["apps"].([]any); len(apps) != 1 || apps[0].(map[string]any)["title"] != "Rider app" {
		t.Fatalf("project_now's changes = %v", changes)
	}
}

// The tools' schemas say the apps as store holds them.
func TestTheAppsSchemaIsTheStores(t *testing.T) {
	f := newFixture(t)
	res := f.post(t, rpc("tools/list", nil), nil).body["result"].(map[string]any)
	for _, raw := range res["tools"].([]any) {
		tl := raw.(map[string]any)
		name := tl["name"].(string)
		if name != "propose_spec" && name != "propose_change" {
			continue
		}
		apps, ok := tl["inputSchema"].(map[string]any)["properties"].(map[string]any)["apps"].(map[string]any)
		if !ok {
			t.Fatalf("%s takes no apps", name)
		}
		if apps["maxItems"] != float64(store.MaxApps) || apps["type"] != "array" {
			t.Errorf("%s.apps = %v", name, apps)
		}
		item := apps["items"].(map[string]any)
		props := item["properties"].(map[string]any)
		nameField, title, forWhom := props["name"].(map[string]any), props["title"].(map[string]any), props["for"].(map[string]any)
		if nameField["pattern"] != store.AppNameRe.String() || nameField["minLength"] != float64(store.MinAppName) ||
			nameField["maxLength"] != float64(store.MaxAppName) || title["maxLength"] != float64(store.MaxAppTitle) ||
			forWhom["maxLength"] != float64(store.MaxAppFor) || item["additionalProperties"] != false {
			t.Errorf("%s.apps.items = %v", name, item)
		}
		if req := item["required"].([]any); len(req) != 3 {
			t.Errorf("%s.apps.items.required = %v", name, req)
		}
		if desc := tl["description"].(string); !strings.Contains(desc, "plan with Android apps") || !strings.Contains(desc, "never an app") {
			t.Errorf("%s's description says nothing of apps: %s", name, desc)
		}
	}
}

// A Pro preview's spec shows its apps, and its note says the home screen it
// designs is the main app's.
func TestAPreviewsSpecShowsItsApps(t *testing.T) {
	f, sp, _ := previewFixture(t)
	_, _, res := toolResult(t, f.post(t, call("get_project", nil), asPreview()))
	if note := res["preview"].(map[string]any)["note"].(string); strings.Contains(note, "main app") {
		t.Fatalf("a spec of one app's note: %q", note)
	}
	if _, err := f.st.SetSpecApps(context.Background(), sp.ID, []store.App{{Name: "partner", Title: "Partner app", For: "Shopkeepers."}}); err != nil {
		t.Fatal(err)
	}
	_, _, res = toolResult(t, f.post(t, call("get_project", nil), asPreview()))
	if apps := res["spec"].(map[string]any)["apps"].([]any); len(apps) != 1 || apps[0].(map[string]any)["name"] != "partner" {
		t.Fatalf("the preview's spec = %v", res["spec"])
	}
	if note := res["preview"].(map[string]any)["note"].(string); !strings.Contains(note,
		"The home screen is the main app's, the one most people use: the app Partner app (partner) is an entry point of its own") {
		t.Fatalf("note = %q", note)
	}
}

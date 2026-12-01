package buildtask

import (
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/store"
)

var sidhpura = store.Project{LiveURL: "https://web-sidhpura.prod-1234abcd.inframan.live", Apps: []store.App{
	{Name: "partner", Title: "Partner app", For: "Shopkeepers list their stock and prices; delivery riders take orders",
		URL: "https://partner-sidhpura.prod-1234abcd.inframan.live"},
	{Name: "admin", Title: "Owner", For: "The owner runs everything."},
}}

// A project of several apps is told them in its own paragraph: its main
// app at its address, each other with its title, who it is for and its
// address (or that it has none yet), and the frontend's contract.
func TestAProjectsAppsAreSaid(t *testing.T) {
	got := AppsOf(sidhpura).Section()
	want := "This project is more than one app, each at an address of its own and all served from this repository: the same " +
		"pages, one backend at /api/ on every address, one database and one sign-in. Its main app, the one most people use, is " +
		"the app as it is, at https://web-sidhpura.prod-1234abcd.inframan.live. Its other apps:\n" +
		"- partner (Partner app): Shopkeepers list their stock and prices; delivery riders take orders. At " +
		"https://partner-sidhpura.prod-1234abcd.inframan.live.\n" +
		"- admin (Owner): The owner runs everything. No address yet: its first release gives it one.\n" +
		"frontend/src/rak/apps.js's currentApp() is the app a page is in, from its address, or null for the main app " +
		"(?app=<name> picks one on any address, the main app's too). Build each app's pages behind a component of its own, " +
		"picked in App.jsx from currentApp(), and keep the main app's as they are: an app not built yet shows the main app. " +
		"A page is a route of the app it belongs to, never an app. Each address is its own origin, so a person signs in to " +
		"each app on its own; what an app may see and do is the backend's to check. Never edit frontend/src/rak/apps.js, " +
		"apps.json or domains.json, nor web's auto_domain_names or domains in inframan.yaml: RAK writes them. Where the task " +
		"names an app, build its pages in that app. Each app has a logo, icons and a splash of its own, never another app's: " +
		"an app that has no frontend/logos/<name>.svg yet is given one as .rak/guide.md's Icons says."
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	// Before the first release, the main app has no address either.
	first := sidhpura
	first.LiveURL = ""
	if s := AppsOf(first).Section(); !strings.Contains(s, "Its main app, the one most people use, is the app as it is. Its other apps:") {
		t.Fatalf("before the first release: %s", s)
	}
	if s := AppsOf(store.Project{LiveURL: sidhpura.LiveURL}).Section(); s != "" {
		t.Fatalf("a project of one app: %q", s)
	}
}

// A step, a change and a fix of a project with apps say them after what to
// do, a fix before its failure; any other answer, and every answer of a
// project of one app, is as it was.
func TestATaskOfAProjectWithAppsSaysThem(t *testing.T) {
	apps, one := AppsOf(sidhpura), AppsOf(store.Project{LiveURL: sidhpura.LiveURL})
	section := apps.Section()
	change := store.ChangeRequest{ID: "c1", Description: "Let partners mark an order sent."}
	for name, a := range map[string]Answer{
		"step":   Step(spec, 2),
		"change": Change(change),
		"plan":   ChangeStep(store.ChangeRequest{Title: "Partners", Steps: []store.ChangeStep{{Title: "A"}, {Title: "B"}}}, 1),
		"fix":    Fix(&spec, 2, "", "npm ERR! build failed"),
	} {
		if got := a.ForApps(one); got != a {
			t.Errorf("%s of a project of one app: %+v", name, got)
		}
		got := a.ForApps(apps)
		if got.WhatToDo != a.WhatToDo+"\n\n"+section {
			t.Errorf("%s: %q", name, got.WhatToDo)
		}
		if name == "fix" && !strings.HasSuffix(got.Input(), section+"\n\nnpm ERR! build failed") {
			t.Errorf("a fix's input: %q", got.Input())
		}
	}
	for _, a := range []Answer{Wait("RAK is busy", 0), Done("Nothing is left"), Move(MoveFacts{})} {
		if got := a.ForApps(apps); got != a {
			t.Errorf("%s: %+v", a.Task, got)
		}
	}
	// A step of an engine app is told both.
	sp := store.Spec{ID: "s1", Steps: []store.Step{{Title: "A"}, {Title: "Orders", Backend: true}}}
	both := Step(sp, 2).ForBackend(store.BackendEngine).ForApps(apps)
	if !strings.Contains(both.WhatToDo, EngineServerLine) || !strings.HasSuffix(both.WhatToDo, section) {
		t.Fatalf("an engine app's step: %q", both.WhatToDo)
	}
}

package buildtask

import (
	"fmt"
	"strings"

	"github.com/og-inframan/rak/api/internal/store"
)

// A project of several apps (docs/plans/several-apps.md): a task of one
// names them, so the builder knows which app it builds, where each is
// served, and the frontend's contract that tells them apart. A project of
// one app is told nothing of them: its tasks read as they always have.

// Apps are what a task says of a project's apps: its main app's address
// ("" before its first release) and its other apps.
type Apps struct {
	Main string
	Apps []store.App
}

// AppsOf is the project's apps.
func AppsOf(p store.Project) Apps { return Apps{Main: p.LiveURL, Apps: p.Apps} }

// AppsJS is the frontend's file that says which app a page is in.
const AppsJS = "frontend/src/rak/apps.js"

// Section is what a task of a project with apps says of them, a paragraph of
// its own; "" for a project of one app.
func (a Apps) Section() string {
	if len(a.Apps) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("This project is more than one app, each at an address of its own and all served from this repository: the " +
		"same pages, one backend at /api/ on every address, one database and one sign-in. ")
	if a.Main != "" {
		fmt.Fprintf(&b, "Its main app, the one most people use, is the app as it is, at %s. ", a.Main)
	} else {
		b.WriteString("Its main app, the one most people use, is the app as it is. ")
	}
	b.WriteString("Its other apps:")
	for _, app := range a.Apps {
		fmt.Fprintf(&b, "\n- %s (%s): %s", app.Name, clean(app.Title), sentence(clean(app.For)))
		if app.URL != "" {
			fmt.Fprintf(&b, " At %s.", app.URL)
		} else {
			b.WriteString(" No address yet: its first release gives it one.")
		}
	}
	b.WriteString("\n" + AppsJS + "'s currentApp() is the app a page is in, from its address, or null for the main app " +
		"(?app=<name> picks one on any address, the main app's too). Build each app's pages behind a component of its own, " +
		"picked in App.jsx from currentApp(), and keep the main app's as they are: an app not built yet shows the main app. " +
		"A page is a route of the app it belongs to, never an app. Each address is its own origin, so a person signs in to " +
		"each app on its own; what an app may see and do is the backend's to check. Never edit " + AppsJS + ", apps.json or " +
		"domains.json, nor web's auto_domain_names or domains in inframan.yaml: RAK writes them. Where the task names an app, " +
		"build its pages in that app. Each app has a logo, icons and a splash of its own, never another app's: an app that has " +
		"no frontend/logos/<name>.svg yet is given one as .rak/guide.md's Icons says.")
	return b.String()
}

// ForApps is the answer as it is told to the builder of a project with
// apps: a step, a change or a fix with Section after what to do. Any other
// answer, and any of a project of one app, is as it is.
func (a Answer) ForApps(apps Apps) Answer {
	switch a.Task {
	case KindStep, KindChange, KindFix:
	default:
		return a
	}
	if s := apps.Section(); s != "" {
		a.WhatToDo += "\n\n" + s
	}
	return a
}

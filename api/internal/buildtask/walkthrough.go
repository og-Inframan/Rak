package buildtask

import (
	"fmt"
	"strings"

	"github.com/og-inframan/rak/api/internal/store"
)

// The app's walkthrough (store/walkthrough.go): every screen of every app of
// the project, how to reach it and what it does, with a picture of it,
// which the builder keeps in the app's repository and brings up to date in
// each task's pull request (.rak/walkthrough.md). Its task here
// is the whole of it at once, asked for by RAK's admin for an app that has
// none yet or one to refresh (store.BuildWalkthrough): one run, one pull
// request of .rak/walkthrough alone, merged and read without a release.

// KindWalkthrough is the whole app's walkthrough, shot at once.
const KindWalkthrough Kind = "walkthrough"

// WalkthroughTitle is a walkthrough task's pull request's title.
const WalkthroughTitle = "Walkthrough: every screen"

// A walkthrough run's limits: a screenshot pass is a shot or two a screen
// and a manifest, well within a step's. The agent's own (inframan.yaml's
// max_turns and budget) are a steps run's, so RAK holds a walkthrough's run
// to these itself: the task asks for its turns, and the orchestrator stops a
// run past its budget or its time.
const (
	WalkthroughTurns        = 150
	WalkthroughBudgetMicros = 6_000_000 // $6
	WalkthroughMinutes      = 40
)

// AdminPathsLine is where an app's admin is, as a walkthrough says it: the
// engine's admin answers /admin and the lists under it, and no other page.
const AdminPathsLine = "An app whose server is rak-engine has its admin at /admin: its home with a tile a list, and each " +
	"list at /admin/c/<collection> (a report at /admin/r/<report>, an export at /admin/x/<export>). There is no " +
	"/admin/<page>: say an admin path as /admin and the tile to press, or /admin/c/<collection>."

// Walkthrough is the task of a walkthrough build: shoot every screen of
// every app of the project, as .rak/walkthrough.md says, and
// open one pull request of .rak/walkthrough alone.
func Walkthrough(apps Apps, backend store.Backend) Answer {
	var b strings.Builder
	b.WriteString("Make the app's whole walkthrough: every screen of every app of this project, as .rak/walkthrough.md says. ")
	fmt.Fprintf(&b, "It is a screenshot pass: shoot, do not explore or change the app, and finish within %d turns and %d "+
		"minutes (RAK stops the run past $%d). ", WalkthroughTurns, WalkthroughMinutes, WalkthroughBudgetMicros/1_000_000)
	b.WriteString("Read it first, then start the app in your run on test data (never a real customer's): ")
	if backend == store.BackendEngine {
		b.WriteString("`sh .rak/engine.sh start --frontend`, signed in as its test people (`sh .rak/engine.sh header owner`). ")
	} else {
		b.WriteString("build the frontend and serve it (`sh .rak/tc.sh sh -c 'cd frontend && npm run build && npx vite preview " +
			"--port 4173'`); shoot what needs no sign-in, and say in the pull request what you could not reach. ")
	}
	b.WriteString("Shoot, at a phone's size: each section's home, every page a person reaches from it, and ")
	if backend == store.BackendEngine {
		b.WriteString("the admin: its home at /admin, and each tile's list (/admin/c/<collection>). " + AdminPathsLine + " ")
	} else {
		b.WriteString("the admin, where the app has one. ")
	}
	if len(apps.Apps) > 0 {
		names := make([]string, 0, len(apps.Apps))
		for _, a := range apps.Apps {
			names = append(names, fmt.Sprintf("%s (%s, ?app=%s)", clean(a.Title), a.Name, a.Name))
		}
		fmt.Fprintf(&b, "The project's apps are each a section of its own: the main app, %s, and the admin. ", strings.Join(names, ", "))
	} else {
		b.WriteString("Its sections are the app, and the admin where it has one. ")
	}
	b.WriteString("On every screen, box with -highlight exactly what a person presses to go on from it, and write its " +
		"picture with -o " + store.WalkthroughDir + "/<id>.png. Write " +
		store.WalkthroughFile + " whole, and a PNG a screen under " + store.WalkthroughDir + "/ (a screen there no longer is in " +
		"the app goes, with its PNG), in the app's language, as SPEC.md writes it. Change nothing else: no code, no test, " +
		"no other file. ")
	fmt.Fprintf(&b, `Open ONE pull request of %s and %s/ alone, titled %q, then call rak_next_task with it.`,
		store.WalkthroughFile, store.WalkthroughDir, WalkthroughTitle)
	return Answer{Task: KindWalkthrough, Title: WalkthroughTitle, WhatToDo: b.String()}
}

// WalkthroughOf is build b's walkthrough task, of project p, with its id:
// what a walkthrough build's run is told in its input and by rak_next_task.
func WalkthroughOf(b store.Build, p store.Project) Answer {
	return Walkthrough(AppsOf(p), p.Backend).WithID(TaskID(b))
}

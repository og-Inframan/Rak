package buildtask

import (
	"fmt"
	"strings"

	"github.com/og-inframan/rak/api/internal/store"
)

// RAK's checker (docs/plans/haiku-checker.md): after a step's release is
// live, an agent on a stronger model tries the live app and reports the
// issues it finds, which go back to the builder as a fix. A fix of the
// checker's issues is a fix task as any (store.TaskFix), its failure the
// issues: they begin with CheckIssuesLead, which says the fix is of them.

// CheckFixNoneLine is how a fix of the checker's issues ends with no change:
// an issue that is not the app's (the checker's acceptance tests are wrong,
// which a builder never edits), or one already fixed.
const CheckFixNoneLine = "Where an issue is not the app's (RAK's acceptance tests are themselves wrong: never edit them) " +
	"or is fixed already, and nothing else needs changing, call rak_next_task with {\"published\": {\"none\": \"<why, " +
	"with what you ran and saw>\"}}: RAK checks the step again, and its checker corrects its own tests where they are wrong."

// CheckIssuesLead begins the failure a fix of the checker's issues mends.
const CheckIssuesLead = "RAK's checker tried what was just released, live, and found these issues"

// IsCheckIssues says a fix task's failure is the checker's issues.
func IsCheckIssues(failure string) bool {
	return strings.HasPrefix(strings.TrimSpace(failure), CheckIssuesLead) ||
		strings.Contains(failure, "\n\n"+CheckIssuesLead)
}

// MaxCheckIssues is how many issues one check hands the builder.
const MaxCheckIssues = 8

// CheckIssuesText is the checker's issues of what (step 2 of 4, Menu; the
// change), live at live, as the fix's builder is given them.
func CheckIssuesText(what, live string, issues []store.CheckIssue) string {
	var b strings.Builder
	b.WriteString(CheckIssuesLead)
	if what != "" {
		b.WriteString(" in " + what)
	}
	if live != "" {
		b.WriteString(" (" + live + ")")
	}
	b.WriteString(":\n")
	for i, is := range issues {
		if i == MaxCheckIssues {
			break
		}
		fmt.Fprintf(&b, "\n%d. %s\n", i+1, clean(is.What))
		if w := clean(is.Where); w != "" {
			fmt.Fprintf(&b, "   Where: %s\n", w)
		}
		if r := strings.TrimSpace(is.Reproduce); r != "" {
			fmt.Fprintf(&b, "   How to reproduce: %s\n", strings.Join(strings.Fields(r), " "))
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// CheckFix is a fix of the checker's issues in step n of sp (sp nil, or n 0,
// for a change's), failure the issues (CheckIssuesText).
func CheckFix(sp *store.Spec, n int, failure string) Answer {
	failure = strings.TrimSpace(failure)
	if r := []rune(failure); len(r) > MaxError {
		failure = string(r[:MaxError]) + "…"
	}
	a := Answer{Task: KindFix, Error: failure}
	what := "what you just built"
	if sp != nil && n >= 1 && n <= len(sp.Steps) {
		a.Step, a.Of, a.Title = n, len(sp.Steps), clean(sp.Steps[n-1].Title)
		what = fmt.Sprintf("step %d of %d, %s,", n, len(sp.Steps), a.Title)
	}
	a.WhatToDo = fmt.Sprintf("RAK's checker tried %s live, and found the issues quoted below. For each, reproduce it first "+
		"(against the engine in your run where it is the server's: `sh .rak/engine.sh start`), make the smallest fix, and show "+
		"the reproduction now passes. Fix only these; change nothing else. %s", what, FixStart)
	if a.Step > 0 {
		a.WhatToDo += fmt.Sprintf(` Open its pull request titled "Fix step %d: …", then call rak_next_task with it.`, a.Step)
	} else {
		a.WhatToDo += ` Open its pull request titled "Fix: …", then call rak_next_task with it.`
	}
	a.WhatToDo += " " + CheckFixNoneLine
	return a
}

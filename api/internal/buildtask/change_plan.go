package buildtask

import (
	"fmt"
	"strings"

	"github.com/og-inframan/rak/api/internal/store"
)

// A change plan's step (docs/plans/change-plans.md): each step of a change
// is a build of its own, and its builder is told the whole plan, which of
// its steps are built, and to build only its own.

// ChangeTitle is a change's title as a sentence names it: its own, or "the
// change" for one with none.
func ChangeTitle(c store.ChangeRequest) string {
	if t := clean(c.Title); t != "" {
		return t
	}
	return "the change"
}

// ChangeStep is step k of change plan c as a task: the plan's title and
// overview, its steps each marked built and live, this step, or later, and
// this step's description, with what to build of it: only this step, on the
// steps before it, live already. A change of one step with no title
// (c.Unplanned) is the change itself (Change).
func ChangeStep(c store.ChangeRequest, k int) Answer {
	if c.Unplanned() {
		return Change(c)
	}
	n := c.StepCount()
	if k < 1 {
		k = 1
	}
	if k > n {
		k = n
	}
	st := c.Steps[k-1]
	a := Answer{Task: KindChange, Step: k, Of: n, Title: clean(st.Title), Description: strings.TrimSpace(st.Description),
		Change: strings.TrimSpace(c.Description)}
	var b strings.Builder
	if n == 1 {
		fmt.Fprintf(&b, "Make this change the owner asked for, %q: %s", ChangeTitle(c), sentence(a.Title))
	} else {
		fmt.Fprintf(&b, "Make step %d of %d of a change the owner asked for, %q: %s", k, n, ChangeTitle(c), sentence(a.Title))
	}
	if d := clean(c.Description); d != "" {
		b.WriteString("\n\nThe change: " + sentence(d))
	}
	if n > 1 {
		b.WriteString("\n\nIts steps, each built and released on its own, in order:")
		for i, s := range c.Steps {
			mark := "later"
			switch {
			case i+1 < k:
				mark = "built and live"
			case i+1 == k:
				mark = "this step"
			}
			fmt.Fprintf(&b, "\n%d. %s (%s)", i+1, strings.TrimRight(clean(s.Title), "."), mark)
		}
	}
	if d := clean(a.Description); d != "" {
		b.WriteString("\n\nThis step: " + sentence(d))
	}
	b.WriteString("\n\n")
	switch {
	case n == 1:
		b.WriteString("Build this and nothing else.")
	case k == 1:
		b.WriteString("Build only this step: the later steps are for later runs, so build nothing of them, and nothing that gets in their way.")
	case k < n:
		b.WriteString("Build only this step: the steps before it are built and live, so extend what is there; the later steps are " +
			"for later runs, so build nothing of them, and nothing that gets in their way.")
	default:
		b.WriteString("Build only this step, the last: the steps before it are built and live, so extend what is there.")
	}
	b.WriteString(" Where it and SPEC.md disagree, it wins. Add tests for what you change. " + ChangeStart)
	// Never "Step k: …", which names a step of SPEC.md.
	if n == 1 {
		b.WriteString(` Open its pull request titled "Change: …".`)
	} else {
		fmt.Fprintf(&b, ` Open its pull request titled "Change step %d: …".`, k)
	}
	b.WriteString(" " + NoneLine)
	a.WhatToDo = b.String()
	return a
}

// ChangeInput is what a change build's run is asked for step k of change c:
// a change of one step with no title, in the owner's words, as every change
// was asked before plans; a step of a plan, as ChangeStep says it.
func ChangeInput(c store.ChangeRequest, k int) string {
	if c.Unplanned() {
		return strings.TrimSpace(c.Description) + "\n\n" + ChangeStart
	}
	return ChangeStep(c, k).WhatToDo
}

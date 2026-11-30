package buildtask

import (
	"fmt"
	"strings"

	"github.com/og-inframan/rak/api/internal/store"
)

// A task's id (docs/plans/haiku-checker.md, fix 3). A run whose pod was
// replaced starts over from its input, which names the run's first task:
// Ghar ka Tiffin's steps run started over at step 3, its builder read its
// input's step 2 again, found it on main and said it needed no change, and
// RAK counted that as step 3's answer, so step 3 was never built. Every task
// now has an id, the builder names it in what it publishes, and RAK takes a
// publish only of the task it is at; a builder whose run starts over asks
// first for the task it is at.

// TaskID is build b's current task's id: "t" and its number in the build (a
// steps build's TaskSeq, each task its own; any other build's attempt, each
// a run of its own).
func TaskID(b store.Build) string { return fmt.Sprintf("t%d", b.ReportSeq()) }

// RestartLine is what every run's input says, before its marker: the run
// may have started over after a restart, and its current task may then be a
// later one than its input names.
const RestartLine = "Before you start, call rak_next_task with {}: it answers your current task, this one unless your run " +
	"started over after a restart (Inframan begins a run again from its input when its pod is replaced) and RAK has moved " +
	"past it. Do the task it answers, never one RAK has done."

// IDLine is how a task with id says what to publish for it.
func IDLine(id string) string {
	return fmt.Sprintf(`This task's id is %q: name it as published.task_id when you call rak_next_task with what you published `+
		`({"published": {"task_id": %q, "pr": <its number>}}, or {"published": {"task_id": %q, "none": "<why>"}}). RAK refuses a `+
		`publish of any other task.`, id, id, id)
}

// WithID is the answer of the task with id: its id, and what it publishes
// with. A wait or a done names none.
func (a Answer) WithID(id string) Answer {
	if id == "" || a.Task == KindWait || a.Task == KindDone {
		return a
	}
	a.ID = id
	if !strings.Contains(a.WhatToDo, IDLine(id)) {
		a.WhatToDo = strings.TrimSpace(a.WhatToDo) + " " + IDLine(id)
	}
	return a
}

// PublishRefusal is why a publish naming task id is not taken of build b, or
// "" where it is: a steps build's names its task (each of its run's tasks is
// one), and any build's that names one names the task it is at.
func PublishRefusal(b store.Build, id string) string {
	id = strings.TrimSpace(id)
	current := TaskID(b)
	switch {
	case id == "" && b.Kind == store.BuildSteps:
		return fmt.Sprintf("Name the task you published: RAK takes what you publish only of the task it is at, %q. Call "+
			`rak_next_task with {} if you are not sure which task that is (your run may have started over after a restart), `+
			`then call it again with {"published": {"task_id": %q, …}} for that task.`, current, current)
	case id != "" && id != current:
		return fmt.Sprintf("Task %q is not your current task: RAK has moved on to task %q, and kept nothing of this. Your run "+
			"may have started over after a restart and read its first task again. Call rak_next_task with {} for your current "+
			"task, do it, and publish it with its task_id.", id, current)
	}
	return ""
}

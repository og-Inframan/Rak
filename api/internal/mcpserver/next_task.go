package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/og-inframan/rak/api/internal/buildtask"
	"github.com/og-inframan/rak/api/internal/store"
)

// next_task (docs/plans/builder-loop.md): a builder's run says what it has
// just published and is answered its next task. The answer is the store's
// (buildtask.Next): the orchestrator moves a steps build's task on as the
// pull request before goes live, or fails to, and this waits for that,
// TaskWait at most, then answers wait. The builder calls again.

// restartWait is how long a builder waits before it calls again when RAK's
// server stops under its call (seconds): a release of RAK replaces the server,
// stopping the old before the new starts, which takes about a minute, and a
// call made at once would find nothing and fail.
const restartWait = 30

// nextTask is the answer of a builder of slug's call of next_task.
func (s *server) nextTask(ctx context.Context, c caller, slug string, args map[string]any) map[string]any {
	if why := unexpected(args, "published"); why != "" {
		return refusal(why)
	}
	// Where the change is found first: publishedOf takes the fields it
	// reads out of published.
	where, screens, why := whereOf(args)
	if why != "" {
		return refusal(why)
	}
	published, none, taskID, why := publishedOf(args)
	if why != "" {
		return refusal(why)
	}
	if c.run == "" {
		return refusal("RAK knows a builder's task by its run, and this call names none.")
	}
	b, err := s.buildOfRun(ctx, c.run)
	if errors.Is(err, errStopping) {
		return result(buildtask.Wait("RAK's server is restarting", restartWait))
	}
	if errors.Is(err, store.ErrNotFound) {
		return refusal("RAK has no build of this run: end the run with your summary.")
	}
	if err != nil {
		s.log.Error("mcp: next_task: the run's build could not be read", "run", c.run, "err", err)
		return refusal(unreadable)
	}
	p, err := s.store.Project(ctx, b.ProjectID)
	if err != nil {
		s.log.Error("mcp: next_task: the build's project could not be read", "build", b.ID, "err", err)
		return refusal(unreadable)
	}
	if p.Slug != slug {
		return refusal("This run is not one of this app's builds.")
	}
	if published > 0 || none != "" {
		// What is published is taken only of the task RAK is at: a run that
		// started over may be reading a task RAK has done.
		if why := buildtask.PublishRefusal(b, taskID); why != "" {
			return refusal(why)
		}
	}
	if published > 0 && (b.Kind != store.BuildSteps || published > b.LastPR) && !keptAlready(b, published) {
		// Kept only once it is found one of the run's, open and whole:
		// nothing is written of one that is not.
		if a, ok := s.checkReported(ctx, c.run, b, published, taskID); !ok {
			return a
		}
	}
	note := ""
	switch {
	case b.Kind == store.BuildSteps && published > 0:
		if published <= b.LastPR {
			// An earlier task's: the current task is still to do.
			note = fmt.Sprintf("Pull request #%d was an earlier task's, and RAK has it already. ", published)
			published = 0
		} else if err := s.store.PublishTask(ctx, b.ID, b.TaskSeq, published); err != nil {
			s.log.Warn("mcp: next_task: what the builder published could not be kept", "build", b.ID, "err", err)
		} else {
			s.publishWhere(ctx, b, b.TaskSeq, where, screens)
		}
	case published > 0:
		// A build of one task: kept for its run, so the run is never handed
		// the task again.
		if err := s.store.PublishTask(ctx, b.ID, b.ReportSeq(), published); err != nil {
			s.log.Warn("mcp: next_task: what the builder published could not be kept", "build", b.ID, "err", err)
		} else {
			s.publishWhere(ctx, b, b.ReportSeq(), where, screens)
		}
	case none != "":
		if why := s.publishNone(ctx, &b, none); why != "" {
			return refusal(why)
		}
	}
	deadline := s.opts.Now().Add(s.opts.TaskWait)
	for {
		a, ready, err := buildtask.Next(ctx, s.store, b, published)
		if err != nil {
			s.log.Error("mcp: next_task", "build", b.ID, "err", err)
			return refusal(unreadable)
		}
		if ready && a.Task == buildtask.KindChange {
			// A change that fixes a reported bug is given with what RAK's
			// investigator found of it, once it has ended.
			a, ready = s.withInvestigation(ctx, b, a)
		}
		if ready && a.Task == buildtask.KindWalkthrough {
			// The whole walkthrough, of the project's apps and its server.
			a = buildtask.WalkthroughOf(b, p)
		}
		if ready {
			// An engine app's builder is told its server's form, and the
			// builder of a project of several apps its apps, as its run's
			// input was (steps_run.go).
			a = a.ForBackend(p.Backend).ForApps(buildtask.AppsOf(p))
			a.WhatToDo = note + a.WhatToDo
			// And the owner's images in the app (images.go).
			a = s.withAssets(ctx, p, a)
			return result(a)
		}
		if !s.opts.Now().Before(deadline) {
			if pr := notStarted(b); pr > 0 {
				// The pull request it reported is kept, and RAK has not
				// started on it all this call: the builder checks it and
				// reports it again, rather than waiting on it for ever.
				return result(buildtask.Recheck(fmt.Sprintf("RAK has not started on pull request #%d yet", pr),
					recheckWait, pr, buildtask.TaskID(b)))
			}
			return result(buildtask.Wait(waitWords(b, published), 0))
		}
		if err := s.opts.Sleep(ctx, s.opts.TaskPoll); err != nil {
			if errors.Is(err, errStopping) {
				return result(buildtask.Wait("RAK's server is restarting", restartWait))
			}
			return refusal("The call ended before RAK had your next task: call rak_next_task again, with {}.")
		}
		if b, err = s.store.Build(ctx, b.ID); err != nil {
			s.log.Error("mcp: next_task: the build could not be read again", "build", b.ID, "err", err)
			return refusal(unreadable)
		}
	}
}

// recheckWait is how long a builder waits before it checks a pull request
// RAK has not taken and reports it again (seconds): the orchestrator reads a
// run's pull requests from Inframan every few seconds.
const recheckWait = 60

// keptAlready says pr is what RAK has of the build's task already: the pull
// request it is putting live, or the report it kept. A report made again is
// answered as the first was, and checked no more.
func keptAlready(b store.Build, pr int) bool {
	return b.PRNumber == pr || (b.PublishedSeq == b.ReportSeq() && b.PublishedPR == pr)
}

// notStarted is the pull request a steps build's builder reported for its
// task, and RAK kept, but has not started putting live; 0 for none.
func notStarted(b store.Build) int {
	ongoing := b.Status == store.BuildQueued || b.Status == store.BuildRunning
	if b.Kind != store.BuildSteps || !ongoing || b.PRNumber != 0 || b.Task == "" {
		return 0
	}
	if b.PublishedSeq == b.TaskSeq && b.PublishedPR > b.LastPR {
		return b.PublishedPR
	}
	return 0
}

// checkReported checks pull request pr, which the builder reported, against
// its run's as the orchestrator last read them from Inframan
// (store.RunPRStore): it is one of the run's, open, and holds no unfinished
// work. One the orchestrator has not seen yet is waited for, TaskWait at
// most. ok false is a report not to keep, and its answer: refused where it
// is not one RAK takes, or told to check it and report it again where RAK
// cannot tell (not among the run's, or the run's not read).
func (s *server) checkReported(ctx context.Context, run string, b store.Build, pr int, taskID string) (map[string]any, bool) {
	if taskID == "" {
		taskID = buildtask.TaskID(b)
	}
	again := buildtask.Recheck(fmt.Sprintf("RAK cannot see pull request #%d among this run's pull requests", pr), recheckWait, pr, taskID)
	prs, ok := s.store.(store.RunPRStore)
	if !ok {
		return result(again), false
	}
	deadline := s.opts.Now().Add(s.opts.TaskWait)
	for {
		list, _, err := prs.RunPRs(ctx, run)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			s.log.Warn("mcp: next_task: the run's pull requests could not be read", "run", run, "err", err)
		}
		for _, p := range list {
			if p.Number != pr {
				continue
			}
			switch {
			case p.State != "" && p.State != "open":
				return refusal(fmt.Sprintf("Pull request #%d is %s: RAK takes only an open pull request of this run's. "+
					"Open the task's pull request, then report that one.", pr, p.State)), false
			case p.Unfinished:
				return refusal(fmt.Sprintf("Pull request #%d is a draft, or holds unfinished work, which RAK never merges. "+
					"Publish the whole task, then report it again.", pr)), false
			}
			return nil, true
		}
		if !s.opts.Now().Before(deadline) {
			return result(again), false
		}
		if err := s.opts.Sleep(ctx, s.opts.TaskPoll); err != nil {
			if errors.Is(err, errStopping) {
				return result(buildtask.Wait("RAK's server is restarting", restartWait)), false
			}
			return result(again), false
		}
	}
}

// investigationWait is how long a change's task waits for the investigation
// of the bug it fixes: as long as a change's build waits for it.
const investigationWait = 30 * time.Minute

// withInvestigation is a change's task with RAK's investigator's report of
// the bug it fixes, and the earlier finding it started from; ready false
// while the investigation runs (the builder is answered wait). A change that fixes nothing reported, or a store that
// keeps no investigations, is answered as it is.
func (s *server) withInvestigation(ctx context.Context, b store.Build, a buildtask.Answer) (buildtask.Answer, bool) {
	invs, ok := s.store.(store.InvestigationStore)
	if !ok {
		return a, true
	}
	changeID := b.ChangeID
	if b.Kind == store.BuildSteps {
		changeID = b.TaskChangeID
	}
	if changeID == "" {
		return a, true
	}
	inv, err := invs.InvestigationOfChange(ctx, changeID)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			s.log.Warn("mcp: next_task: the change's investigation could not be read", "change", changeID, "err", err)
		}
		return a, true
	}
	if !inv.Status.Ended() && s.opts.Now().Sub(inv.CreatedAt) < investigationWait {
		return a, false
	}
	// Its own report, and the earlier finding it started from.
	return a.WithInvestigation(buildtask.ReportOf(ctx, invs, inv)), true
}

// publishNone keeps the builder's word that the build's task needed no
// change (published.none), and b as it is kept; or why it is refused. A
// fix is never none: a release failed, and its fix is a pull request. A
// task the run has published a pull request for keeps it.
func (s *server) publishNone(ctx context.Context, b *store.Build, none string) string {
	if b.Kind == store.BuildFix || (b.Kind == store.BuildSteps && b.Task == store.TaskFix) {
		return "A fix is a pull request: a release failed, and RAK needs the fix to release it again. " +
			"Open its pull request, then call rak_next_task with {\"published\": {\"pr\": <its number>}}."
	}
	if b.Status != store.BuildQueued && b.Status != store.BuildRunning {
		return "" // ended: Next says so
	}
	if b.Kind == store.BuildSteps && (b.Task == "" || b.PRNumber > 0 || (b.PublishedSeq == b.TaskSeq && b.PublishedPR > b.LastPR)) {
		return "" // nothing to do, or its pull request is RAK's already
	}
	if b.Kind != store.BuildSteps && b.Reported() && b.PublishedPR > 0 {
		return ""
	}
	seq := b.ReportSeq()
	if err := s.store.PublishNone(ctx, b.ID, seq, none); err != nil {
		s.log.Warn("mcp: next_task: the builder's word that nothing changed could not be kept", "build", b.ID, "err", err)
		return unreadable
	}
	b.PublishedPR, b.PublishedSeq, b.PublishedNone = 0, seq, none
	return ""
}

// errStopping is a wait ended as the server stops.
var errStopping = errors.New("mcp: the server is stopping")

// buildOfRun is the build of the run, waiting RunWait for the orchestrator
// to record it: a run's first call can come before RunAgent's answer is
// kept on its build.
func (s *server) buildOfRun(ctx context.Context, run string) (store.Build, error) {
	deadline := s.opts.Now().Add(s.opts.RunWait)
	for {
		b, err := s.store.BuildOfRun(ctx, run)
		if !errors.Is(err, store.ErrNotFound) || !s.opts.Now().Before(deadline) {
			return b, err
		}
		if err := s.opts.Sleep(ctx, s.opts.TaskPoll); err != nil {
			if errors.Is(err, errStopping) {
				return store.Build{}, err
			}
			return store.Build{}, store.ErrNotFound
		}
	}
}

// publishedOf is next_task's published: published.pr, 0 for none, or
// published.none, the builder's word that the task needed no change and
// why, "" for none; published.task_id, the task it is of ("" where it names
// none); or why it is refused.
func publishedOf(args map[string]any) (pr int, none, taskID string, why string) {
	v, ok := args["published"]
	if !ok || v == nil {
		return 0, "", "", ""
	}
	m, ok := v.(map[string]any)
	if !ok {
		return 0, "", "", "published is an object: {\"task_id\": \"…\", \"pr\": <the pull request's number>, \"summary\": \"…\"}, or {\"task_id\": \"…\", \"none\": \"<why>\"}."
	}
	if why := unexpected(m, "task_id", "pr", "summary", "none", "where", "screens"); why != "" {
		return 0, "", "", strings.Replace(why, "The tool takes", "published takes", 1)
	}
	if raw, ok := m["task_id"]; ok {
		id, ok := raw.(string)
		if !ok || len(id) > 40 {
			return 0, "", "", "published.task_id is the task's id as rak_next_task answered it (task_id), such as \"t3\"."
		}
		taskID = strings.TrimSpace(id)
		delete(m, "task_id")
	}
	if len(m) == 0 {
		// Nothing published ({} or a task id alone): a call that asks how
		// things stand, as {} is.
		return 0, "", taskID, ""
	}
	delete(m, "where")
	delete(m, "screens")
	if raw, ok := m["none"]; ok {
		text, ok := raw.(string)
		text = strings.TrimSpace(text)
		switch {
		case len(m) > 1:
			return 0, "", "", "published is a pull request, {\"pr\": …}, or no change, {\"none\": \"<why>\"}, not both."
		case !ok || text == "" || len([]rune(text)) > 600:
			return 0, "", "", "published.none is why the task needed no change, a line of text, 600 characters at most."
		}
		if why := markupProblem("published.none", text, publishedArgs...); why != "" {
			return 0, "", "", why
		}
		return 0, text, taskID, ""
	}
	n, ok := m["pr"].(float64)
	if !ok || n < 1 || n != math.Trunc(n) || n > math.MaxInt32 {
		return 0, "", "", "published.pr is the pull request's number, a whole number from 1."
	}
	if sum, ok := m["summary"]; ok && sum != nil {
		text, ok := sum.(string)
		if !ok || len([]rune(text)) > 600 {
			return 0, "", "", "published.summary is a line of text, 600 characters at most."
		}
		if why := markupProblem("published.summary", text, publishedArgs...); why != "" {
			return 0, "", "", why
		}
	}
	return int(n), "", taskID, ""
}

// publishedArgs are next_task's published's fields' names, whose closing tags
// in a text mark a call whose arguments ran into one another.
var publishedArgs = []string{"published", "task_id", "pr", "none", "where", "screens"}

// waitWords is why a call answers wait.
func waitWords(b store.Build, published int) string {
	pr := b.PRNumber
	if pr == 0 {
		pr = published
	}
	switch {
	case pr == 0 && b.ReportedNone() != "":
		return "RAK is moving on from the task you said needed no change"
	case pr == 0:
		return "RAK is still putting your last pull request live"
	case b.Stage == store.StageRelease:
		return fmt.Sprintf("Pull request #%d is merged and its release is running", pr)
	case b.Stage == store.StageSmoke:
		return fmt.Sprintf("Pull request #%d is released, and RAK is checking the app answers", pr)
	}
	return fmt.Sprintf("RAK is still checking and merging pull request #%d", pr)
}

// whereOf is next_task's published.where, where the owner finds the task's
// change, in a line ("" for none), and published.screens, the
// walkthrough's screens on the way to it, in order; or why they are
// refused.
func whereOf(args map[string]any) (where string, screens []string, why string) {
	m, ok := args["published"].(map[string]any)
	if !ok {
		return "", nil, ""
	}
	if raw, ok := m["where"]; ok && raw != nil {
		text, ok := raw.(string)
		if !ok {
			return "", nil, fmt.Sprintf("published.where is a line of text, %d characters at most: where the owner finds the change.", store.MaxWhere)
		}
		if why := markupProblem("published.where", text, publishedArgs...); why != "" {
			return "", nil, why
		}
		where = text
	}
	if raw, ok := m["screens"]; ok && raw != nil {
		list, ok := raw.([]any)
		if !ok {
			return "", nil, "published.screens is a list of the walkthrough's screen ids, in order: [\"admin-home\", \"partners\"]."
		}
		for _, v := range list {
			id, ok := v.(string)
			if !ok {
				return "", nil, "published.screens is a list of the walkthrough's screen ids, in order: [\"admin-home\", \"partners\"]."
			}
			screens = append(screens, id)
		}
	}
	where, screens, err := store.WhereOf(where, screens)
	if err != nil {
		return "", nil, "published." + err.Error() + "."
	}
	return where, screens, ""
}

// publishWhere keeps where the builder said task seq's change is found, and
// the screens on the way to it, after its pull request: best effort, as the
// note of it is the customer's alone.
func (s *server) publishWhere(ctx context.Context, b store.Build, seq int, where string, screens []string) {
	if where == "" && len(screens) == 0 {
		return
	}
	if err := s.store.PublishWhere(ctx, b.ID, seq, where, screens); err != nil {
		s.log.Warn("mcp: next_task: where the builder said the change is could not be kept", "build", b.ID, "err", err)
	}
}

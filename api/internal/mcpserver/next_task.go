package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/og-inframan/rak/api/internal/buildtask"
	"github.com/og-inframan/rak/api/internal/store"
)

// next_task (docs/plans/builder-loop.md): a builder's run says what it has
// just published and is answered its next task. The answer is the store's
// (buildtask.Next): the orchestrator moves a steps build's task on as the
// pull request before goes live, or fails to, and this waits for that,
// TaskWait at most, then answers wait. The builder calls again.

// nextTask is the answer of a builder of slug's call of next_task.
func (s *server) nextTask(ctx context.Context, c caller, slug string, args map[string]any) map[string]any {
	if why := unexpected(args, "published"); why != "" {
		return refusal(why)
	}
	published, why := publishedOf(args)
	if why != "" {
		return refusal(why)
	}
	if c.run == "" {
		return refusal("RAK knows a builder's task by its run, and this call names none.")
	}
	b, err := s.buildOfRun(ctx, c.run)
	if errors.Is(err, errStopping) {
		return result(buildtask.Wait("RAK's server is restarting", 0))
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
	note := ""
	if b.Kind == store.BuildSteps && published > 0 {
		if published <= b.LastPR {
			// An earlier task's: the current task is still to do.
			note = fmt.Sprintf("Pull request #%d was an earlier task's, and RAK has it already. ", published)
			published = 0
		} else if err := s.store.PublishTask(ctx, b.ID, b.TaskSeq, published); err != nil {
			s.log.Warn("mcp: next_task: what the builder published could not be kept", "build", b.ID, "err", err)
		}
	}
	deadline := s.opts.Now().Add(s.opts.TaskWait)
	for {
		a, ready, err := buildtask.Next(ctx, s.store, b, published)
		if err != nil {
			s.log.Error("mcp: next_task", "build", b.ID, "err", err)
			return refusal(unreadable)
		}
		if ready {
			a.WhatToDo = note + a.WhatToDo
			return result(a)
		}
		if !s.opts.Now().Before(deadline) {
			return result(buildtask.Wait(waitWords(b, published), 0))
		}
		if err := s.opts.Sleep(ctx, s.opts.TaskPoll); err != nil {
			if errors.Is(err, errStopping) {
				return result(buildtask.Wait("RAK's server is restarting", 0))
			}
			return refusal("The call ended before RAK had your next task: call rak_next_task again, with {}.")
		}
		if b, err = s.store.Build(ctx, b.ID); err != nil {
			s.log.Error("mcp: next_task: the build could not be read again", "build", b.ID, "err", err)
			return refusal(unreadable)
		}
	}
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

// publishedOf is next_task's published.pr, 0 for none, or why it is
// refused.
func publishedOf(args map[string]any) (int, string) {
	v, ok := args["published"]
	if !ok || v == nil {
		return 0, ""
	}
	m, ok := v.(map[string]any)
	if !ok {
		return 0, "published is an object: {\"pr\": <the pull request's number>, \"summary\": \"…\"}."
	}
	if why := unexpected(m, "pr", "summary"); why != "" {
		return 0, strings.Replace(why, "The tool takes", "published takes", 1)
	}
	n, ok := m["pr"].(float64)
	if !ok || n < 1 || n != math.Trunc(n) || n > math.MaxInt32 {
		return 0, "published.pr is the pull request's number, a whole number from 1."
	}
	if sum, ok := m["summary"]; ok && sum != nil {
		text, ok := sum.(string)
		if !ok || len([]rune(text)) > 600 {
			return 0, "published.summary is a line of text, 600 characters at most."
		}
	}
	return int(n), ""
}

// waitWords is why a call answers wait.
func waitWords(b store.Build, published int) string {
	pr := b.PRNumber
	if pr == 0 {
		pr = published
	}
	switch {
	case pr == 0:
		return "RAK is still putting your last pull request live"
	case b.Stage == store.StageRelease:
		return fmt.Sprintf("Pull request #%d is merged and its release is running", pr)
	case b.Stage == store.StageSmoke:
		return fmt.Sprintf("Pull request #%d is released, and RAK is checking the app answers", pr)
	}
	return fmt.Sprintf("RAK is still checking and merging pull request #%d", pr)
}

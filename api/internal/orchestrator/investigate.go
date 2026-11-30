package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/og-inframan/rak/api/internal/buildtask"
	"github.com/og-inframan/rak/api/internal/store"
)

// An investigation of a reported bug (docs/plans/haiku-checker.md, mode 2):
// RAK's checker, given what is reported broken, boots the app's engine in
// its run with test people signed in, reproduces the bug, finds its cause
// and reports it (rak_report_investigation): the cause, the evidence and
// the exact task that fixes it. It changes no code.
//
// Investigations are kept in the store and run by RunInvestigations, beside
// the builds. A customer's bug report a change fixes is investigated before
// the change's builder runs (investigateReport): the change's build queues
// it and waits for it, its builder given what it found, or the report
// marked not reproduced; its run is charged to the customer, as the build
// is. An operator's (RAK's admin console, or its API: web's
// admin_investigations.go) only reports, and is RAK's to pay: its cost is
// counted in credits on the investigation and charged to no one.

// investigationMarker is the line an investigation's run input ends with.
func investigationMarker(id string) string { return fmt.Sprintf("(RAK investigation %s.)", id) }

// investigationWait is how long a change's build waits for its bug report's
// investigation before its builder goes on without it.
const investigationWait = 30 * time.Minute

// RunInvestigations claims and runs the investigations queued, two at once,
// until ctx ends. A store that keeps none runs none.
func (e *Engine) RunInvestigations(ctx context.Context) error {
	invs, ok := e.store.(store.InvestigationStore)
	if !ok {
		<-ctx.Done()
		return nil
	}
	slots := make(chan struct{}, 2)
	for {
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			return nil
		}
		inv, ok, err := invs.ClaimInvestigation(ctx, e.cfg.Worker, e.cfg.Lease)
		if err != nil || !ok {
			<-slots
			if err != nil && ctx.Err() == nil {
				e.cfg.Log.Error("orchestrator: claim an investigation", "err", err)
			}
			if e.cfg.Sleep(ctx, e.cfg.Poll) != nil {
				return nil
			}
			continue
		}
		go func(inv store.Investigation) {
			defer func() { <-slots }()
			if err := e.Investigate(ctx, inv); err != nil && ctx.Err() == nil {
				e.cfg.Log.Error("orchestrator: an investigation stopped short; another claim resumes it", "investigation", inv.ID, "err", err)
			}
		}(inv)
	}
}

// Investigate runs an investigation this process has claimed to its end. An
// error is a step that could not be taken now: the investigation is left as
// it was last saved, for the next claim to resume once its lease lapses.
func (e *Engine) Investigate(ctx context.Context, inv store.Investigation) error {
	invs, ok := e.store.(store.InvestigationStore)
	if !ok {
		return nil
	}
	saved := e.cfg.Now()
	save := func(ctx context.Context) error {
		if err := invs.SaveInvestigation(ctx, inv, e.cfg.Lease); err != nil {
			return err
		}
		saved = e.cfg.Now()
		return nil
	}
	wait := func(ctx context.Context) error {
		if e.cfg.Now().Sub(saved) >= e.cfg.Lease/4 {
			if err := save(ctx); err != nil {
				return err
			}
		}
		return e.cfg.Sleep(ctx, e.cfg.Poll)
	}
	finish := func(status store.InvestigationStatus, why string) error {
		t := e.cfg.Now()
		inv.Status, inv.Error, inv.FinishedAt = status, why, &t
		if err := invs.SaveInvestigation(ctx, inv, 0); err != nil {
			return err
		}
		e.tellBuild(ctx, inv)
		return nil
	}
	p, err := e.store.Project(ctx, inv.ProjectID)
	if errors.Is(err, store.ErrNotFound) {
		return finish(store.InvestigationFailed, "The project is gone.")
	}
	if err != nil {
		return err
	}
	service, why, err := e.checkerReady(ctx, p, wait, func(string) error { return nil })
	if err != nil {
		return err
	}
	if inv.RunID == "" {
		if service == "" {
			return finish(store.InvestigationFailed, "RAK's investigator could not be run: "+why+".")
		}
		input, err := e.investigationInput(ctx, p, inv)
		if err != nil {
			return err
		}
		run, err := e.startAgentRun(ctx, service, input, investigationMarker(inv.ID))
		if err != nil {
			if permanent(err) {
				return finish(store.InvestigationFailed, "Inframan would not start the investigator: "+cause(err)+".")
			}
			return err
		}
		inv.RunID = run.ID
		if err := save(ctx); err != nil {
			return err
		}
	}
	run, err := e.followAgentRun(ctx, inv.RunID, service, wait)
	if err != nil {
		return err
	}
	inv.CostMicros = run.CostMicros
	inv.CreditsMilli = e.cfg.Rates.MilliOfMicros(run.CostMicros)
	if inv.Trigger == store.InvestigateReport && inv.CreditsMilli > 0 {
		// The customer's report, part of the change they build: charged as
		// its build's runs are. An operator's is RAK's: counted, not charged.
		if _, _, err := e.store.Charge(ctx, store.CreditEntry{
			UserID: p.UserID, ProjectID: p.ID, Milli: inv.CreditsMilli, Ref: store.RefBuildRun, RefID: run.ID,
			Note: "Investigating a reported bug",
		}, e.cfg.Now()); err != nil {
			return err
		}
	}
	reported, err := invs.Investigation(ctx, inv.ID)
	if err != nil {
		return err
	}
	if reported.ReportedAt != nil {
		return finish(store.InvestigationReported, "")
	}
	return finish(store.InvestigationNoReport, "The investigator ended without a report: "+runEnding(run)+".")
}

// tellBuild writes how a customer's report's investigation ended on the
// project's build under way, its feed: the change's build waits for it.
func (e *Engine) tellBuild(ctx context.Context, inv store.Investigation) {
	if inv.Trigger != store.InvestigateReport {
		return
	}
	got, err := e.store.(store.InvestigationStore).Investigation(ctx, inv.ID)
	if err == nil {
		inv = got
	}
	b, err := e.store.ActiveBuild(ctx, inv.ProjectID)
	if err != nil {
		return
	}
	if err := e.store.AddBuildEvent(ctx, b.ID, b.Stage, investigationEnded(inv)); err != nil {
		e.cfg.Log.Warn("orchestrator: an investigation's end could not be told on its build", "investigation", inv.ID, "err", err)
	}
}

// investigationEnded is how an investigation ended, in the feed's words.
func investigationEnded(inv store.Investigation) string {
	switch {
	case inv.Reproduced != nil && *inv.Reproduced:
		return "RAK's investigator reproduced the reported bug and found its cause: " + sentence(firstLine(inv.Cause)) +
			" The builder is given its fix."
	case inv.Reproduced != nil:
		return "RAK's investigator could not reproduce the reported bug: the builder is given its report, marked not reproduced."
	case inv.Error != "":
		return inv.Error + " The builder goes on from the report as it was made."
	}
	return "RAK's investigator ended without a report: the builder goes on from the report as it was made."
}

// investigationInput is the investigator's run's input.
func (e *Engine) investigationInput(ctx context.Context, p store.Project, inv store.Investigation) (string, error) {
	app, err := e.infra.Application(ctx, p.AppID)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("An investigation of a reported bug: reproduce it, find its cause, and report it with " +
		"rak_report_investigation. Change nothing: no file is committed and no pull request opened.\n\n")
	who := "the app's owner, to RAK's planner, which proposed a change to fix it"
	if inv.Trigger == store.InvestigateOperator {
		who = "RAK's operator, from what the app's owner or its users said"
	}
	fmt.Fprintf(&b, "## What was reported\n\nReported by %s:\n\n%s\n\n", who, quoted(inv.Complaint))
	if inv.ChangeID != "" {
		if c, err := e.store.Change(ctx, inv.ChangeID); err == nil {
			fmt.Fprintf(&b, "The change proposed for it: %s\n\n", strings.TrimSpace(c.Description))
		}
	}
	fmt.Fprintf(&b, "## The app\n\nIts addresses:\n%s\n\nIts server: %s.\n", addressesWords(appHosts(app)), appBackendWords(p))
	if sp, err := e.store.LatestSpec(ctx, p.ID); err == nil {
		fmt.Fprintf(&b, "\nWhat it is: %s. %s (SPEC.md in the repository holds it whole.)\n", strings.TrimSpace(sp.Title),
			strings.TrimSpace(sp.Summary))
	}
	if l, ok := e.infra.(ServerLogger); ok {
		if printed := strings.TrimSpace(l.ServerLog(ctx, p.AppID, "web", e.cfg.Now())); printed != "" {
			fmt.Fprintf(&b, "\n## What its server printed lately (its errors and warnings, else its newest lines)\n\n%s\n", printed)
		}
	}
	return b.String(), nil
}

// quoted is text as a Markdown quote.
func quoted(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	for i, l := range lines {
		lines[i] = "> " + l
	}
	return strings.Join(lines, "\n")
}

// reportChange is the change a build's task fixes a customer's bug report
// with, at its first step, nil for any other: its builder is given the
// report's investigation.
func (w *work) reportChange(ctx context.Context) (*store.ChangeRequest, error) {
	var id string
	switch {
	case w.b.Kind == store.BuildChange && store.StepOfChange(w.b) <= 1:
		id = w.b.ChangeID
	case w.b.Kind == store.BuildSteps && w.b.Task == store.TaskChange && store.StepOfChange(w.b) <= 1:
		id = w.b.TaskChangeID
	}
	if id == "" {
		return nil, nil
	}
	c, err := w.e.store.Change(ctx, id)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(c.BugReport) == "" {
		return nil, nil
	}
	return &c, nil
}

// queueInvestigation queues the investigation of change c's bug report,
// where there is none yet, and says so on the build's feed; it is the one
// there is.
func (w *work) queueInvestigation(ctx context.Context, c store.ChangeRequest) (store.Investigation, bool, error) {
	invs, ok := w.e.store.(store.InvestigationStore)
	if !ok {
		return store.Investigation{}, false, nil
	}
	inv, err := invs.InvestigationOfChange(ctx, c.ID)
	if err == nil {
		return inv, true, nil
	}
	if !errors.Is(err, store.ErrNotFound) {
		return store.Investigation{}, false, err
	}
	inv, err = invs.CreateInvestigation(ctx, store.Investigation{ProjectID: w.p.ID, ChangeID: c.ID,
		Trigger: store.InvestigateReport, Complaint: c.BugReport})
	if errors.Is(err, store.ErrConflict) {
		inv, err = invs.InvestigationOfChange(ctx, c.ID)
	}
	if err != nil {
		return store.Investigation{}, false, err
	}
	return inv, true, w.event(ctx, "RAK's investigator reproduces the reported bug before the builder fixes it: %s",
		sentence(firstLine(c.BugReport)))
}

// investigateReport waits, before the build's run starts, for the
// investigation of the bug its change fixes, queued where it is not; the
// run's input carries what it found (reportOf). A store that keeps none, or
// an investigation that takes too long, never holds the build.
func (w *work) investigateReport(ctx context.Context) error {
	c, err := w.reportChange(ctx)
	if err != nil || c == nil {
		return err
	}
	inv, ok, err := w.queueInvestigation(ctx, *c)
	if err != nil || !ok {
		return err
	}
	invs := w.e.store.(store.InvestigationStore)
	for !inv.Status.Ended() {
		if w.now().Sub(inv.CreatedAt) >= investigationWait {
			return w.eventOnce(ctx, "RAK's investigator did not finish in time: the builder goes on from the report as it was made.")
		}
		if err := w.wait(ctx); err != nil {
			return err
		}
		if inv, err = invs.Investigation(ctx, inv.ID); err != nil {
			return err
		}
	}
	return nil
}

// reportOf is the investigation's report of the bug change c fixes, as its
// builder is given it; "" for none.
func (w *work) reportOf(ctx context.Context, changeID string) string {
	invs, ok := w.e.store.(store.InvestigationStore)
	if !ok || changeID == "" {
		return ""
	}
	inv, err := invs.InvestigationOfChange(ctx, changeID)
	if err != nil || !inv.Status.Ended() {
		return ""
	}
	return buildtask.InvestigationText(inv)
}

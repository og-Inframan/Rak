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
// admin_investigations.go) reports, and is RAK's to pay: its cost is
// counted in credits on the investigation and charged to no one.
//
// Every investigation is part of the project's history. The planner reads
// the recent ones and names the one of the same problem a change fixes
// (ChangeRequest.InvestigationID). The change's investigation starts from
// that one, or else from the newest the project had in the last three days
// that no change has used, as its lead (investigationLead); and where the
// one the planner named reproduced the bug and the app's code is what it was
// then (appAtStill), its finding is reused, nothing investigated again.
// Either way the builder is given the earlier finding (reportOf).

// investigationMarker is the line an investigation's run input ends with.
func investigationMarker(id string) string { return fmt.Sprintf("(RAK investigation %s.)", id) }

// investigationWait is how long a change's build waits for its bug report's
// investigation before its builder goes on without it.
const investigationWait = 30 * time.Minute

// leadWindow is how far back the newest investigation no one named is taken
// as a lead for a change's bug report, where no change has used it yet.
const leadWindow = 72 * time.Hour

// CommitReader reads the commit a repository's branch is at, and the files
// that differ between two of its commits: RAK's GitHub App is one. A GitHub
// that is not one says nothing of the app's commits, and no investigation's
// finding is reused.
type CommitReader interface {
	BranchHead(ctx context.Context, repo, branch string) (string, error)
	ChangedFiles(ctx context.Context, repo, base, head string) ([]string, error)
}

// mainHead is the commit the app's branch is at, "" where it cannot be read.
func (e *Engine) mainHead(ctx context.Context, p store.Project) string {
	commits, ok := e.github.(CommitReader)
	if !ok || p.RepoFullName == "" {
		return ""
	}
	sha, err := commits.BranchHead(ctx, p.RepoFullName, e.cfg.Branch)
	if err != nil {
		e.cfg.Log.Warn("orchestrator: the app's commit could not be read", "project", p.ID, "err", err)
		return ""
	}
	return sha
}

// appAtStill says the app's code is what it was at commit sha: main is at
// it still, or what changed since is RAK's own records alone (rakRecord),
// such as the CHANGES.md a change's build commits before its run. head is
// the commit main is at.
func (e *Engine) appAtStill(ctx context.Context, p store.Project, sha, head string) bool {
	if sha == "" || head == "" {
		return false
	}
	if sha == head {
		return true
	}
	files, err := e.github.(CommitReader).ChangedFiles(ctx, p.RepoFullName, sha, head)
	if err != nil {
		e.cfg.Log.Warn("orchestrator: what changed in the app could not be read", "project", p.ID, "err", err)
		return false
	}
	for _, f := range files {
		if !rakRecord(f) {
			return false
		}
	}
	return true
}

// rakRecord says a file is one of RAK's records of the app, which changes
// nothing it does: SPEC.md, CHANGES.md, the design documents, and .rak/, the
// builders' tools.
func rakRecord(path string) bool {
	switch path {
	case "SPEC.md", "CHANGES.md", "DESIGN.md", "PRODUCT.md":
		return true
	}
	return strings.HasPrefix(path, ".rak/") || strings.HasPrefix(path, "design/")
}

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
		// The commit it investigates: a later change reuses its finding while
		// the app is still at it.
		inv.CommitSHA = e.mainHead(ctx, p)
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
	if inv.LeadID != "" {
		if lead, err := e.store.(store.InvestigationStore).Investigation(ctx, inv.LeadID); err == nil && lead.Reported() {
			b.WriteString(leadInput(lead) + "\n\n")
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

// leadInput is an earlier investigation as the investigator's run is given
// it: a lead to check against the app as it is now.
func leadInput(lead store.Investigation) string {
	var b strings.Builder
	found := "could not reproduce it"
	if *lead.Reproduced {
		found = "reproduced it"
	}
	fmt.Fprintf(&b, "## An earlier investigation: a lead\n\nRAK's investigator looked into what may be the same problem on %s (%s), "+
		"and %s. What was reported then:\n\n%s\n", lead.CreatedAt.UTC().Format("2006-01-02"), buildtask.InvestigationAskedBy(lead),
		found, quoted(lead.Complaint))
	if c := strings.TrimSpace(lead.Cause); c != "" {
		fmt.Fprintf(&b, "\nIts cause: %s\n", c)
	}
	if f := strings.TrimSpace(lead.FixTask); f != "" {
		fmt.Fprintf(&b, "\nIts fix: %s\n", f)
	}
	b.WriteString("\nThe app may have changed since. Check whether this is the same problem and whether that cause still " +
		"holds in the app as it is now, and report what you find now.")
	return b.String()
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
// where there is none yet, from its lead, and says so on the build's feed;
// or, where the lead is the one the planner named and it reproduced the bug
// on the app's code as it is still, keeps the change's investigation as that
// finding reused, investigating nothing again. It is the one there is.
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
	lead, named, err := w.investigationLead(ctx, invs, c)
	if err != nil {
		return store.Investigation{}, false, err
	}
	next := store.Investigation{ProjectID: w.p.ID, ChangeID: c.ID, Trigger: store.InvestigateReport, Complaint: c.BugReport}
	if lead != nil {
		next.LeadID = lead.ID
		if head := w.e.mainHead(ctx, w.p); named && *lead.Reproduced && w.e.appAtStill(ctx, w.p, lead.CommitSHA, head) {
			next.Status, next.CommitSHA = store.InvestigationReused, head
			next.Reproduced, next.Cause, next.Evidence, next.FixTask, next.Summary = lead.Reproduced, lead.Cause, lead.Evidence,
				lead.FixTask, lead.Summary
		}
	}
	inv, err = invs.CreateInvestigation(ctx, next)
	if errors.Is(err, store.ErrConflict) {
		inv, err = invs.InvestigationOfChange(ctx, c.ID)
	}
	if err != nil {
		return store.Investigation{}, false, err
	}
	switch {
	case inv.Status == store.InvestigationReused:
		return inv, true, w.event(ctx, "RAK's investigator reproduced this bug on %s, and the app has not changed since: the builder "+
			"is given what it found, with no new investigation: %s", lead.CreatedAt.UTC().Format("2006-01-02"),
			sentence(firstLine(lead.Cause)))
	case inv.LeadID != "":
		return inv, true, w.event(ctx, "RAK's investigator reproduces the reported bug before the builder fixes it, from an earlier "+
			"investigation's finding: %s", sentence(firstLine(c.BugReport)))
	}
	return inv, true, w.event(ctx, "RAK's investigator reproduces the reported bug before the builder fixes it: %s",
		sentence(firstLine(c.BugReport)))
}

// investigationLead is the earlier investigation change c's bug report is
// investigated from: the one the planner named (named true), where it
// reported; else the newest of the project's in the last leadWindow that
// reported and no change has used yet, a lead alone; nil for none.
func (w *work) investigationLead(ctx context.Context, invs store.InvestigationStore, c store.ChangeRequest) (*store.Investigation, bool, error) {
	if c.InvestigationID != "" {
		inv, err := invs.Investigation(ctx, c.InvestigationID)
		switch {
		case err == nil && inv.ProjectID == c.ProjectID && inv.Reported():
			return &inv, true, nil
		case err != nil && !errors.Is(err, store.ErrNotFound):
			return nil, false, err
		}
	}
	list, err := invs.InvestigationsOf(ctx, c.ProjectID, 20)
	if err != nil {
		return nil, false, err
	}
	uses := store.InvestigationUses(list)
	for _, inv := range list {
		if w.now().Sub(inv.CreatedAt) > leadWindow {
			break
		}
		if inv.ChangeID != c.ID && inv.Status.Ended() && inv.Reported() && len(uses[inv.ID]) == 0 {
			return &inv, false, nil
		}
	}
	return nil, false, nil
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

// reportOf is the investigation's report of the bug change c fixes, and
// the earlier finding it started from, as its builder is given them; "" for
// none.
func (w *work) reportOf(ctx context.Context, changeID string) string {
	invs, ok := w.e.store.(store.InvestigationStore)
	if !ok || changeID == "" {
		return ""
	}
	inv, err := invs.InvestigationOfChange(ctx, changeID)
	if err != nil {
		return ""
	}
	return buildtask.ReportOf(ctx, invs, inv)
}

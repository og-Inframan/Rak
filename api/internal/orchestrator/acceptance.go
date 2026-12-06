package orchestrator

import (
	"bytes"
	"context"
	"fmt"
	"strings"

	"github.com/og-inframan/rak/api/internal/buildtask"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

func (w *work) acceptanceFirst(plan plans.Plan) bool {
	return w.e.cfg.AcceptanceFirst && w.p.BuilderAppID != "" && plan.Agents == plans.AgentsHaiku && planChecks(plan)
}

// acceptanceBeforeNext records whether the next task needs its own checker run.
func (w *work) acceptanceBeforeNext(ctx context.Context) (bool, error) {
	if !w.e.cfg.AcceptanceFirst {
		return false, nil
	}
	plan, err := w.plan(ctx)
	return err == nil && w.acceptanceFirst(plan), err
}

// acceptanceSubject is the original step shared by its builder and any fixes.
func (w *work) acceptanceSubject(ctx context.Context) (subject, path string, err error) {
	switch w.b.Kind {
	case store.BuildInitial, store.BuildStep, store.BuildSteps, store.BuildChange, store.BuildFix:
	default:
		return "", "", nil
	}
	if w.b.Kind == store.BuildSteps && w.b.Task == "" {
		return "", "", nil
	}
	changeID := w.b.ChangeID
	if w.b.Kind == store.BuildSteps {
		changeID = w.b.TaskChangeID
	}
	if changeID != "" {
		change, err := w.e.store.Change(ctx, changeID)
		if err != nil {
			return "", "", err
		}
		if change.StepCount() < 2 {
			design, err := w.designForCheck(ctx)
			if err != nil || design == nil {
				return "", "", err
			}
		}
		n := store.StepOfChange(w.b)
		return store.AcceptanceSubject(store.CheckSubjectOfChange(change.ID, n)),
			fmt.Sprintf(".rak/acceptance/change-%s-step-%d.sh", change.ID, n), nil
	}
	n := stepOf(w.b)
	if w.b.SpecID == "" || n < 1 {
		return "", "", nil
	}
	sp, err := w.spec(ctx)
	if err != nil || n > sp.StepCount() || (sp.StepCount() == 1 && len(chosenHomeHTML(sp.Design)) == 0) {
		return "", "", err
	}
	return store.AcceptanceSubject(store.CheckSubjectOfStep(sp.ID, n)),
		fmt.Sprintf(".rak/acceptance/%s-step-%d.sh", sp.ID, n), nil
}

// acceptanceSuite is the step's acceptance tests: where they are kept in the
// repository, and the newest version of them (a checker corrects a script
// that was itself wrong by keeping a newer one); "" for none.
func (w *work) acceptanceSuite(ctx context.Context) (path, script string, err error) {
	path, versions, err := w.acceptanceVersions(ctx)
	if err != nil || len(versions) == 0 {
		return "", "", err
	}
	return path, versions[len(versions)-1], nil
}

// acceptanceVersions is every version of the step's acceptance tests RAK has
// kept, oldest first, and their path.
func (w *work) acceptanceVersions(ctx context.Context) (path string, versions []string, err error) {
	checks, ok := w.e.store.(store.CheckStore)
	if !ok {
		return "", nil, nil
	}
	subject, path, err := w.acceptanceSubject(ctx)
	if err != nil || subject == "" {
		return "", nil, err
	}
	prior, err := checks.ChecksOf(ctx, w.p.ID, subject)
	if err != nil {
		return "", nil, err
	}
	for _, c := range prior {
		if c.Status == store.CheckPassed {
			versions = append(versions, c.Summary)
		}
	}
	if len(versions) == 0 {
		return "", nil, nil
	}
	return path, versions, nil
}

// putAcceptance makes the main branch's copy of the step's acceptance tests
// script: RAK's own file, written as kept (a checker may have corrected it).
func (w *work) putAcceptance(ctx context.Context, path, script string) error {
	current, err := w.e.github.File(ctx, w.p.RepoFullName, w.e.cfg.Branch, path)
	if err != nil && !isNotFound(err) {
		return err
	}
	if bytes.Equal(current, []byte(script)) {
		return nil
	}
	_, err = w.e.github.PutFiles(ctx, w.p.RepoFullName, w.e.cfg.Branch,
		map[string][]byte{path: []byte(script)}, "RAK: save the step's acceptance tests"+skipCI)
	return err
}

// syncAcceptance puts the newest version of the step's acceptance tests on
// the main branch, where there are any.
func (w *work) syncAcceptance(ctx context.Context) error {
	path, script, err := w.acceptanceSuite(ctx)
	if err != nil || path == "" {
		return err
	}
	return w.putAcceptance(ctx, path, script)
}

// prepareAcceptance persists one suite per spec step and puts it in the checkout
// before the builder starts. A retry or a fix gets the same tests.
func (w *work) prepareAcceptance(ctx context.Context) (string, error) {
	plan, err := w.plan(ctx)
	if err != nil {
		return "", err
	}
	path, script, err := w.acceptanceSuite(ctx)
	if err != nil {
		return "", err
	}
	if path == "" && w.acceptanceFirst(plan) && w.b.Kind != store.BuildFix && w.b.Task != store.TaskFix {
		subject, p, err := w.acceptanceSubject(ctx)
		if err != nil || subject == "" {
			return "", err
		}
		path = p
		script, err = w.writeAcceptance(ctx, subject)
		if err != nil {
			return "", err
		}
	}
	if path == "" {
		return "", nil
	}
	if err := w.putAcceptance(ctx, path, script); err != nil {
		return "", err
	}
	return path, nil
}

func (w *work) writeAcceptance(ctx context.Context, subject string) (string, error) {
	checks, ok := w.e.store.(store.CheckStore)
	if !ok {
		return "", fail("RAK could not prepare this step's acceptance tests: its check store is unavailable.")
	}
	prior, err := checks.ChecksOf(ctx, w.p.ID, subject)
	if err != nil {
		return "", err
	}
	var c store.Check
	for _, old := range prior {
		if old.BuildID == w.b.ID && old.Seq == w.b.ReportSeq() {
			c = old
			break
		}
	}
	if c.Status == store.CheckNoVerdict {
		return "", fail("RAK's checker could not prepare the acceptance tests. Try this step again.")
	}
	if c.ID == "" {
		c, err = checks.CreateCheck(ctx, store.Check{ProjectID: w.p.ID, BuildID: w.b.ID,
			Seq: w.b.ReportSeq(), Subject: subject, Round: len(prior) + 1})
		if err != nil {
			return "", err
		}
	}
	service, why, err := w.e.prepareChecker(ctx, w.p, false, w.wait, func(line string) error {
		return w.event(ctx, "%s", line)
	})
	if err != nil {
		return "", err
	}
	if service == "" {
		return "", fail("RAK could not prepare this step's acceptance tests: %s.", sentence(why))
	}
	if c.RunID == "" {
		part, err := w.checkPart(ctx)
		if err != nil {
			return "", err
		}
		input := "Write executable acceptance tests for this step before its builder starts. " +
			"Use the acceptance preparation instructions and report the script with rak_report_check.\n\n" +
			part + "\n\nThe app's current server: " + appBackendWords(w.p) + "."
		design, err := w.designForCheck(ctx)
		if err != nil {
			return "", err
		}
		if design != nil {
			input += "\n\n" + designReviewReference(design) +
				" Read the mockup before writing the suite. Turn its step-relevant sections, order and key visible actions into executable assertions on the rendered home. " +
				"Check narrow and wide layouts where observable, without pixel equality, fixed sample records, or assumptions about CSS class names. " +
				"Use meaningful rendered text, roles or links, and make a deferred action's appearance and its behavior separate assertions where applicable."
		}
		if err := w.eventOnce(ctx, "RAK's checker is writing acceptance tests before the builder starts."); err != nil {
			return "", err
		}
		run, err := w.e.startAgentRun(ctx, service, input, checkMarker(c.ID))
		if err != nil {
			if permanent(err) {
				return "", fail("Inframan would not start the acceptance checker: %s.", cause(err))
			}
			return "", err
		}
		if err := checks.SetCheckRun(ctx, c.ID, run.ID); err != nil {
			return "", err
		}
		c.RunID = run.ID
	}
	run, err := w.e.followAgentRun(ctx, c.RunID, service, w.wait)
	if err != nil {
		return "", err
	}
	if err := w.chargeCheck(ctx, run, "acceptance tests before the build"); err != nil {
		return "", err
	}
	reported, err := checks.CheckOfRun(ctx, c.RunID)
	if err != nil {
		return "", err
	}
	status := store.CheckNoVerdict
	if reported.Verdict == store.VerdictPass && strings.TrimSpace(reported.Summary) != "" {
		status = store.CheckPassed
	}
	if err := checks.FinishCheck(ctx, c.ID, status, run.CostMicros); err != nil {
		return "", err
	}
	w.b.CostMicros += run.CostMicros
	if status != store.CheckPassed {
		return "", fail("RAK's checker ended without acceptance tests. Try this step again.")
	}
	return reported.Summary, w.eventOnce(ctx, "RAK's checker prepared acceptance tests for the builder.")
}

func acceptanceInstructions(path string) string {
	return fmt.Sprintf("RAK's checker wrote the acceptance tests before this step. "+
		"From the repository root run `sh %s`, fix failures, and run it again until it passes. "+
		"Run it on the final code before opening the pull request or reporting no change. "+
		"Do not edit or remove the checker-written test file. The checker independently runs it after the build.", path)
}

// verifyAcceptanceFile checks that ref holds RAK's acceptance tests as RAK
// kept them: any version of them, as a pull request cut before the checker
// corrected them holds the version before.
func (w *work) verifyAcceptanceFile(ctx context.Context, ref string) error {
	path, versions, err := w.acceptanceVersions(ctx)
	if err != nil || path == "" {
		return err
	}
	got, err := w.e.github.File(ctx, w.p.RepoFullName, ref, path)
	if err != nil && !isNotFound(err) {
		return err
	}
	for _, v := range versions {
		if bytes.Equal(got, []byte(v)) {
			return nil
		}
	}
	return fail("The builder's pull request is missing or changed RAK's acceptance tests at %s.", path)
}

func (w *work) checkUnchangedAcceptance(ctx context.Context) (bool, error) {
	path, _, err := w.acceptanceSuite(ctx)
	if err != nil || path == "" {
		return false, err
	}
	if w.p.AppID == "" {
		return false, fail("RAK cannot verify this step without a release. The builder reported no changes.")
	}
	// The builder changed nothing: the main branch's copy is RAK's to keep
	// as its newest version.
	if err := w.syncAcceptance(ctx); err != nil {
		return false, err
	}
	return w.checkStep(ctx)
}

// checkFixNone checks again a step whose fix of the checker's issues the
// builder found needs no change (the issues were not the app's, or are
// already fixed): a round as any fix is, so a fix said none forever ends.
// handled is true where the check's issues went back to the builder, as
// checkStep says.
func (w *work) checkFixNone(ctx context.Context) (bool, error) {
	if w.p.AppID == "" {
		return false, fail("RAK cannot check this step again without a release. The builder reported no changes.")
	}
	if err := w.syncAcceptance(ctx); err != nil {
		return false, err
	}
	return w.checkStep(ctx)
}

// fixOfCheck says the build's task is a fix of the checker's issues, which
// may need no change, as a release's fix may not.
func fixOfCheck(b store.Build) bool {
	fix := b.Kind == store.BuildFix || (b.Kind == store.BuildSteps && b.Task == store.TaskFix)
	return fix && buildtask.IsCheckIssues(b.TaskError)
}

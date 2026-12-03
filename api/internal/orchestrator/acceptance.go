package orchestrator

import (
	"bytes"
	"context"
	"fmt"
	"strings"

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

func (w *work) acceptanceSuite(ctx context.Context) (path, script string, err error) {
	checks, ok := w.e.store.(store.CheckStore)
	if !ok {
		return "", "", nil
	}
	subject, path, err := w.acceptanceSubject(ctx)
	if err != nil || subject == "" {
		return "", "", err
	}
	prior, err := checks.ChecksOf(ctx, w.p.ID, subject)
	if err != nil {
		return "", "", err
	}
	for _, c := range prior {
		if c.Status == store.CheckPassed {
			return path, c.Summary, nil
		}
	}
	return "", "", nil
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
	current, err := w.e.github.File(ctx, w.p.RepoFullName, w.e.cfg.Branch, path)
	if err != nil && !isNotFound(err) {
		return "", err
	}
	if !bytes.Equal(current, []byte(script)) {
		if _, err := w.e.github.PutFiles(ctx, w.p.RepoFullName, w.e.cfg.Branch,
			map[string][]byte{path: []byte(script)}, "RAK: save the step's acceptance tests"+skipCI); err != nil {
			return "", err
		}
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

func (w *work) verifyAcceptanceFile(ctx context.Context, ref string) error {
	path, script, err := w.acceptanceSuite(ctx)
	if err != nil || path == "" {
		return err
	}
	got, err := w.e.github.File(ctx, w.p.RepoFullName, ref, path)
	if err != nil && !isNotFound(err) {
		return err
	}
	if !bytes.Equal(got, []byte(script)) {
		return fail("The builder's pull request is missing or changed RAK's acceptance tests at %s.", path)
	}
	return nil
}

func (w *work) checkUnchangedAcceptance(ctx context.Context) (bool, error) {
	path, _, err := w.acceptanceSuite(ctx)
	if err != nil || path == "" {
		return false, err
	}
	if w.p.AppID == "" {
		return false, fail("RAK cannot verify this step without a release. The builder reported no changes.")
	}
	if err := w.verifyAcceptanceFile(ctx, w.e.cfg.Branch); err != nil {
		return false, err
	}
	return w.checkStep(ctx)
}

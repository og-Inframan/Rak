package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/og-inframan/rak/api/internal/buildtask"
	"github.com/og-inframan/rak/api/internal/inframan"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// A check of what a build just released (docs/plans/haiku-checker.md): on a
// plan with a checker (plans.Plan.Checker), once the smoke stage finds the
// app answering and its server ready, the build runs its checker, on a
// stronger model, on the live app before it counts the task live. It tries
// the step's pages and API and reports (rak_report_check) that it passes,
// or the issues it found; issues go back to the builder as a fix (in a steps
// build, the run's next task; else a fix build), and the fix's release is
// checked again: two rounds of fixes at most, then the build moves on. A
// check that cannot be run, or ends without a verdict, never holds the
// build: the task goes live unchecked, and the feed says so. Its run is
// charged as the builders' are.

// planChecks says whether a plan's steps are checked: its Checker. The
// tests that are not about checking leave Pro's steps unchecked through it,
// so their runs are the builders' alone.
var planChecks = func(p plans.Plan) bool { return p.Checker }

// checkSubject is what the build's task now is a check of: a step of the
// spec, or a step of a change's plan; and it in words ("step 2 of 4,
// Menu"; "the change"). "" for a task not checked (a move, a background
// build).
func (w *work) checkSubject(ctx context.Context) (subject, words string, err error) {
	switch {
	case w.moving() || w.shooting() || w.restoring() || w.background():
		return "", "", nil
	case w.b.Kind == store.BuildSteps && w.b.TaskChangeID != "":
		c, err := w.e.store.Change(ctx, w.b.TaskChangeID)
		if err != nil {
			return "", "", err
		}
		k := store.StepOfChange(w.b)
		return store.CheckSubjectOfChange(c.ID, k), planStepWords(c, k), nil
	case w.b.Kind == store.BuildSteps:
		sp, err := w.spec(ctx)
		if err != nil {
			return "", "", err
		}
		return store.CheckSubjectOfStep(sp.ID, w.b.Step), nameOr(stepName(sp, w.b.Step), fmt.Sprintf("step %d", w.b.Step)), nil
	case w.b.ChangeID != "":
		c, err := w.changeOf(ctx)
		if err != nil || c == nil {
			return "", "", err
		}
		k := store.StepOfChange(w.b)
		return store.CheckSubjectOfChange(c.ID, k), planStepWords(*c, k), nil
	case w.b.SpecID != "":
		sp, err := w.spec(ctx)
		if err != nil {
			return "", "", err
		}
		n := max(stepOf(w.b), 1)
		return store.CheckSubjectOfStep(sp.ID, n), nameOr(stepName(sp, n), fmt.Sprintf("step %d", n)), nil
	}
	return "", "", nil
}

func nameOr(name, or string) string {
	if name == "" {
		return or
	}
	return name
}

// checkStep checks the task the build just released, where its plan has a
// checker: handled says the build has been moved on (a fix of the checker's
// issues asked for), and false that it goes live as it would have.
func (w *work) checkStep(ctx context.Context) (handled bool, err error) {
	checks, ok := w.e.store.(store.CheckStore)
	if !ok {
		return false, nil
	}
	subject, words, err := w.checkSubject(ctx)
	if err != nil || subject == "" {
		return false, err
	}
	plan, err := w.plan(ctx)
	if err != nil {
		return false, err
	}
	if !planChecks(plan) {
		return false, nil
	}
	path, _, err := w.acceptanceSuite(ctx)
	if err != nil {
		return false, err
	}
	prior, err := checks.ChecksOf(ctx, w.p.ID, subject)
	if err != nil {
		return false, err
	}
	var cur *store.Check
	rounds := 0
	for i := range prior {
		if prior[i].BuildID == w.b.ID && prior[i].Seq == w.b.ReportSeq() {
			cur = &prior[i]
			continue
		}
		if prior[i].Status == store.CheckIssues {
			rounds++
		}
	}
	if cur == nil {
		last := len(prior) - 1
		switch {
		case rounds > store.MaxCheckRounds && path == "":
			return false, nil // fixed as often as it is: moved on
		case path == "" && last >= 0 && prior[last].Status != store.CheckIssues:
			// Checked already and passed (or could not be): a later
			// release of the same task, a release's fix, is not.
			return false, nil
		}
		designRequired := false
		if path != "" {
			design, err := w.designForCheck(ctx)
			if err != nil {
				return false, err
			}
			designRequired = design != nil
		}
		c, err := checks.CreateCheck(ctx, store.Check{ProjectID: w.p.ID, BuildID: w.b.ID, Seq: w.b.ReportSeq(),
			Subject: subject, Round: len(prior) + 1, DesignRequired: designRequired})
		if errors.Is(err, store.ErrConflict) {
			return false, nil // another worker's: the next claim reads it
		}
		if err != nil {
			return false, err
		}
		cur = &c
		again := ""
		if rounds > 0 {
			again = " again, after its fix"
		}
		if err := w.event(ctx, "Checking %s%s: RAK's checker tries it live.", words, again); err != nil {
			return false, err
		}
	}
	if !cur.Status.Ended() {
		before := 0
		if path != "" {
			if _, vs, err := w.acceptanceVersions(ctx); err == nil {
				before = len(vs)
			}
		}
		if err := w.runCheck(ctx, checks, cur, words, path != ""); err != nil {
			return false, err
		}
		if path != "" {
			if _, vs, err := w.acceptanceVersions(ctx); err == nil && len(vs) > before {
				// The checker found the tests, not the app, wrong, and kept
				// them corrected: the main branch gets them as corrected.
				if err := w.syncAcceptance(ctx); err != nil {
					return false, err
				}
				if err := w.event(ctx, "RAK's checker found a mistake in the acceptance tests of %s, not in the app, and corrected them.", words); err != nil {
					return false, err
				}
			}
		}
	}
	if cur.Status == store.CheckNoVerdict {
		if cur.DesignRequired {
			return false, fail("RAK's checker could not verify the selected design for %s.", words)
		}
		if path != "" {
			return false, fail("RAK's checker could not verify the acceptance tests for %s.", words)
		}
	}
	if (path != "" || cur.DesignRequired) && cur.Status == store.CheckIssues && rounds >= store.MaxCheckRounds {
		return false, fail("The checker still found issues in %s after %d fixes: %s", words, rounds, sentence(cur.Issues[0].What))
	}
	return w.checked(ctx, *cur, words, rounds)
}

// runCheck runs the check's run to its end, and ends the check as it
// reported (or without a verdict).
func (w *work) runCheck(ctx context.Context, checks store.CheckStore, c *store.Check, words string, acceptanceRequired bool) error {
	outcome := "it goes live unchecked"
	if acceptanceRequired {
		outcome = "its acceptance tests remain unverified"
	}
	if c.DesignRequired {
		outcome = "its selected design remains unverified"
	}
	unchecked := func(why string) error {
		if err := checks.FinishCheck(ctx, c.ID, store.CheckNoVerdict, 0); err != nil {
			return err
		}
		c.Status = store.CheckNoVerdict
		return w.event(ctx, "RAK could not check %s (%s): %s.", words, why, outcome)
	}
	if c.RunID == "" {
		if short, err := w.creditsToCheck(ctx); err != nil || short != "" {
			if err != nil {
				return err
			}
			return unchecked(short)
		}
	}
	service, why, err := w.e.checkerReady(ctx, w.p, w.wait, func(line string) error { return w.event(ctx, "%s", line) })
	if err != nil {
		return err
	}
	if service == "" {
		return unchecked(why)
	}
	if c.RunID == "" {
		input, err := w.checkInput(ctx, words, c.DesignRequired)
		if err != nil {
			return err
		}
		run, err := w.e.startAgentRun(ctx, service, input, checkMarker(c.ID))
		if err != nil {
			if permanent(err) {
				return unchecked("Inframan would not start the checker: " + cause(err))
			}
			return err
		}
		if err := checks.SetCheckRun(ctx, c.ID, run.ID); err != nil {
			return err
		}
		c.RunID = run.ID
	}
	run, err := w.e.followAgentRun(ctx, c.RunID, service, w.wait)
	if err != nil {
		return err
	}
	if err := w.chargeCheck(ctx, run, words); err != nil {
		return err
	}
	w.b.CostMicros += run.CostMicros
	reported, err := checks.CheckOfRun(ctx, c.RunID)
	if err != nil {
		return err
	}
	status := store.CheckNoVerdict
	switch reported.Verdict {
	case store.VerdictPass:
		status = store.CheckPassed
	case store.VerdictIssues:
		status = store.CheckIssues
	}
	if err := checks.FinishCheck(ctx, c.ID, status, run.CostMicros); err != nil {
		return err
	}
	reported.Status, reported.CostMicros = status, run.CostMicros
	*c = reported
	if status == store.CheckNoVerdict {
		return w.event(ctx, "RAK's checker ended without a verdict on %s (%s): %s.", words, runEnding(run), outcome)
	}
	return nil
}

// checkMarker is the line a check's run input ends with.
func checkMarker(id string) string { return fmt.Sprintf("(RAK check %s.)", id) }

// checked moves the build on from an ended check: live where it passed, or
// had no verdict, or was fixed as often as RAK fixes; else its issues to the
// builder (rounds is how many checks of the task found issues before it).
func (w *work) checked(ctx context.Context, c store.Check, words string, rounds int) (bool, error) {
	switch c.Status {
	case store.CheckPassed:
		return false, w.eventOnce(ctx, fmt.Sprintf("%s checked: %s", upperFirst(words), sentence(c.Summary)))
	case store.CheckIssues:
	default:
		return false, nil
	}
	n := len(c.Issues)
	issues := "1 issue"
	if n != 1 {
		issues = fmt.Sprintf("%d issues", n)
	}
	if rounds >= store.MaxCheckRounds {
		return false, w.eventOnce(ctx, fmt.Sprintf("RAK's checker still found %s in %s after %d fixes: RAK moves on. The first: %s",
			issues, words, rounds, sentence(c.Issues[0].What)))
	}
	live := w.p.LiveURL
	text := buildtask.CheckIssuesText(words, live, c.Issues)
	msg := fmt.Sprintf("RAK's checker found %s in %s, fixing (round %d of %d). The first: %s", issues, words, rounds+1,
		store.MaxCheckRounds, sentence(c.Issues[0].What))
	return true, w.checkFix(ctx, msg, text)
}

// checkFix hands the checker's issues, text, to the builder: a steps
// build's run, while it goes on and the owner's credits cover a task, as its
// next task; else a fix build of its own. msg is the feed's line.
func (w *work) checkFix(ctx context.Context, msg, text string) error {
	if w.b.Kind == store.BuildSteps && w.b.RunID != "" {
		run, err := w.e.infra.AgentRun(ctx, w.b.RunID)
		if err != nil && !permanent(err) {
			return err
		}
		short, cerr := w.creditsForNextTask(ctx)
		if cerr != nil {
			return cerr
		}
		if err == nil && !run.Status.Finished() && short == "" {
			// Its fix reproduces the issues against the engine in the run
			// (.rak/engine.sh), which needs the builders' tools.
			if err := w.toolsBeforeTask(ctx, store.TaskFix); err != nil {
				return err
			}
			if err := w.event(ctx, "%s", msg); err != nil {
				return err
			}
			w.b.Task, w.b.TaskError = store.TaskFix, text
			w.b.TaskSeq++
			w.b.LastPR, w.b.PRNumber, w.b.PRURL, w.b.MergedSHA = w.b.PRNumber, 0, "", ""
			// Its run is given the fix as its next task, which
			// rak_next_task answers.
			return w.advance(ctx, store.StageRun)
		}
	}
	return w.endForFix(ctx, w.b.Revision, msg+" RAK asked the builder to fix them.", text)
}

// creditsToCheck is why a check is not run for the owner's credits ("" where
// they have what a run needs): a check never waits for credits, the task
// goes live unchecked.
func (w *work) creditsToCheck(ctx context.Context) (string, error) {
	err := w.creditsToRun(ctx)
	var short outOfCredits
	if errors.As(err, &short) {
		return "too few credits for its run", nil
	}
	return "", err
}

// chargeCheck charges the check's run to the project's owner, once a run,
// as a builder's run is.
func (w *work) chargeCheck(ctx context.Context, run inframan.Run, words string) error {
	milli := w.e.cfg.Rates.MilliOfMicros(run.CostMicros)
	if run.ID == "" || milli <= 0 {
		return nil
	}
	_, _, err := w.e.store.Charge(ctx, store.CreditEntry{
		UserID: w.p.UserID, ProjectID: w.p.ID, Milli: milli, Ref: store.RefBuildRun, RefID: run.ID,
		Note: "Checking " + words,
	}, w.now())
	return err
}

// checkInput is the checker's run's input for the task just released.
func (w *work) checkInput(ctx context.Context, words string, designRequired bool) (string, error) {
	app, err := w.e.infra.Application(ctx, w.p.AppID)
	if err != nil {
		return "", err
	}
	part, err := w.checkPart(ctx)
	if err != nil {
		return "", err
	}
	commit := "the newest commit on main (`git show --stat HEAD`)"
	if w.b.MergedSHA != "" {
		commit = fmt.Sprintf("%s (`git show --stat %s`)", w.b.MergedSHA, w.b.MergedSHA)
	}
	path, _, err := w.acceptanceSuite(ctx)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "A check of a step just released: %s, live now. Check it, and report it with rak_report_check.\n\n", words)
	fmt.Fprintf(&b, "## Its part of the spec\n\n%s\n\n", strings.TrimSpace(part))
	fmt.Fprintf(&b, "## What built it\n\nThe commit: %s.\n\n", commit)
	if path != "" {
		if w.b.MergedSHA != "" {
			if err := w.verifyAcceptanceFile(ctx, w.b.MergedSHA); err != nil {
				return "", err
			}
		}
		// The checkout holds RAK's newest version of them, which a pull
		// request cut before a correction does not.
		if err := w.syncAcceptance(ctx); err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "## Acceptance tests\n\nFrom the repository root, run `sh %s` (the main branch's newest copy) yourself. "+
			"Report pass with acceptance_passed: true only after the suite exits zero and your checks pass. "+
			"Report any failure of the app, including a test that could not run, as an issue with its output.\n\n%s\n\n",
			path, acceptanceFixWords)
	}
	if designRequired {
		design, err := w.designForCheck(ctx)
		if err != nil {
			return "", err
		}
		if design == nil {
			return "", fail("RAK could not find the selected design for %s.", words)
		}
		ref := w.b.MergedSHA
		if ref == "" {
			ref = w.e.cfg.Branch
		}
		if err := w.verifyChosenHome(ctx, ref, design); err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "## Required design review\n\n%s\n\n", designReviewReference(design))
		fmt.Fprintf(&b, "Write `git show %s:%s` to a temporary HTML file and render its file:// URL with inframan-browser. "+
			"If needed, serve it on loopback with `sh .rak/tc.sh node` and Node's built-in HTTP server. "+
			"Read full-page screenshots of both the mockup and the implemented home at 390 and 1280 CSS pixels wide. "+
			"Use the live app or its released code with a local test persona for a signed-in home. "+
			"Record the widths and any material difference in the summary. Report each mismatch with its route, viewport and expected and actual result. "+
			"If a browser or test-environment problem blocks the comparison, end with that blocker in your summary. "+
			"A pass requires design_reviewed: true after both comparisons.\n\n", ref, chosenHomePath)
	}
	fmt.Fprintf(&b, "## The app\n\nIts addresses:\n%s\n\nIts server: %s.", addressesWords(appHosts(app)), appBackendWords(w.p))
	return b.String(), nil
}

// checkPart is the part of the spec (or of the change's plan) the task
// built.
func (w *work) checkPart(ctx context.Context) (string, error) {
	changeID := w.b.ChangeID
	if w.b.Kind == store.BuildSteps {
		changeID = w.b.TaskChangeID
	}
	if changeID != "" {
		c, err := w.e.store.Change(ctx, changeID)
		if err != nil {
			return "", err
		}
		k := store.StepOfChange(w.b)
		part := "The change: " + strings.TrimSpace(c.Description)
		if k >= 1 && k <= len(c.Steps) && c.Steps[k-1].Title != "" {
			part += fmt.Sprintf("\n\nIts step %d: %s\n%s", k, c.Steps[k-1].Title, strings.TrimSpace(c.Steps[k-1].Description))
		}
		return part, nil
	}
	sp, err := w.spec(ctx)
	if err != nil {
		return "", err
	}
	n := max(stepOf(w.b), 1)
	if w.b.Kind == store.BuildSteps {
		n = w.b.Step
	}
	if n >= 1 && n <= len(sp.Steps) {
		st := sp.Steps[n-1]
		return fmt.Sprintf("Step %d of %d, %s:\n%s\n\n(SPEC.md in the repository holds the whole spec.)", n, len(sp.Steps),
			st.Title, strings.TrimSpace(st.Description)), nil
	}
	return "The whole app, as SPEC.md in the repository says it.", nil
}

// acceptanceFixWords tells a check's checker it corrects acceptance tests
// that are themselves wrong, rather than report them as the app's issues,
// which no builder can fix: a builder never edits them.
const acceptanceFixWords = "Where the script fails because the script itself is wrong, and not the app, correct it " +
	"instead of reporting it as an issue: a command that errors on output a correct app gives (a jq expression that " +
	"cannot read a value's shape, a grep for a word that also appears in a clean report, such as inframan-browser " +
	"console's \"no uncaught exceptions\": use its exit status instead), a missing tool it could find another way " +
	"(Node through `sh .rak/tc.sh node`), or a requirement that this step's part above no longer asks, as it was " +
	"written for an earlier wording of the step. Write the whole corrected script, the script as it is with only its " +
	"wrong lines changed (never a placeholder for it, or a new script), run it from the repository root, and send " +
	"it as acceptance_fix with your verdict; RAK keeps your last one. Say in the summary what was wrong with it. Correct only the " +
	"script's own mistakes: never drop or loosen an assertion of what this step's part asks, and report what the " +
	"app gets wrong as issues, as always. A pass with a correction needs acceptance_passed: true from the corrected " +
	"script."

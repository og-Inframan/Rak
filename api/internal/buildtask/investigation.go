package buildtask

import (
	"context"
	"fmt"
	"strings"

	"github.com/og-inframan/rak/api/internal/store"
)

// A change that fixes what the customer reported broken
// (store.ChangeRequest.BugReport) is investigated first by RAK's
// investigator (docs/plans/haiku-checker.md, mode 2), which reproduces the
// bug in its run and reports its cause and the exact fix: the change's
// builder is given that report with the task, marked not reproduced where
// it could not be. Its investigation starts from an earlier one of the
// project's, its lead (store.Investigation.LeadID), or reuses the finding
// of the one the planner named where the app has not changed since: the
// builder is given that earlier finding too.

// maxLeadComplaint is the most of an earlier investigation's complaint a
// builder is given.
const maxLeadComplaint = 600

// InvestigationAskedBy is who asked for an investigation, in words.
func InvestigationAskedBy(inv store.Investigation) string {
	if inv.Trigger == store.InvestigateOperator {
		return "RAK's operator asked, from what the app's owner or its users said"
	}
	return "the app's owner reported it to RAK's planner"
}

// InvestigationText is the report of a change's investigation, and the
// earlier finding it started from (lead, nil for none), as the change's
// builder is given them; "" for neither.
func InvestigationText(inv store.Investigation, lead *store.Investigation) string {
	if lead != nil && !lead.Reported() {
		lead = nil
	}
	own := ownReport(inv, lead)
	switch {
	case inv.Status == store.InvestigationReused || lead == nil:
		return own
	case own == "":
		return "RAK's investigator did not report on this bug in time. An earlier investigation of what may be the same " +
			"problem is your lead, not the answer: reproduce it yourself first, as the person who reported it, before you " +
			"change anything.\n\n" + LeadText(*lead)
	}
	return own + "\n\n" + LeadText(*lead)
}

// ownReport is the change's investigation's own report, or the earlier one's
// it reused; "" for one with no report.
func ownReport(inv store.Investigation, lead *store.Investigation) string {
	if !inv.Reported() {
		return ""
	}
	var b strings.Builder
	switch {
	case inv.Status == store.InvestigationReused:
		when := "in an earlier investigation"
		if lead != nil {
			when = "in an earlier investigation, on " + lead.CreatedAt.UTC().Format("2006-01-02")
		}
		fmt.Fprintf(&b, "RAK's investigator reproduced the reported bug %s, and the app's code has not changed since, so it "+
			"was not investigated again. Make the fix it gives (the smallest change), check that its reproduction now "+
			"passes, and say so in the pull request.", when)
	case *inv.Reproduced:
		b.WriteString("RAK's investigator reproduced the reported bug before you, and found its cause. Make the fix it gives " +
			"(the smallest change), check that its reproduction now passes, and say so in the pull request.")
	default:
		b.WriteString("RAK's investigator could not reproduce the reported bug (NOT REPRODUCED). Its report is your lead, not " +
			"the answer: reproduce it yourself first, as the person who reported it, before you change anything.")
	}
	if c := strings.TrimSpace(inv.Cause); c != "" {
		fmt.Fprintf(&b, "\n\nThe cause: %s", c)
	}
	if len(inv.Evidence) > 0 {
		b.WriteString("\n\nThe evidence:")
		for _, e := range inv.Evidence {
			fmt.Fprintf(&b, "\n- %s", strings.Join(strings.Fields(e), " "))
		}
	}
	if f := strings.TrimSpace(inv.FixTask); f != "" {
		label := "The fix"
		if !*inv.Reproduced {
			label = "Its best lead"
		}
		fmt.Fprintf(&b, "\n\n%s: %s", label, f)
	}
	if s := strings.TrimSpace(inv.Summary); s != "" {
		fmt.Fprintf(&b, "\n\nWhat it tried: %s", s)
	}
	return b.String()
}

// LeadText is an earlier investigation's finding as a builder is given it:
// what was reported then, whether it was reproduced, its cause and its fix.
func LeadText(lead store.Investigation) string {
	var b strings.Builder
	found := "could not reproduce it"
	if lead.Reproduced != nil && *lead.Reproduced {
		found = "reproduced it"
	}
	complaint := strings.Join(strings.Fields(lead.Complaint), " ")
	if r := []rune(complaint); len(r) > maxLeadComplaint {
		complaint = string(r[:maxLeadComplaint]) + "…"
	}
	fmt.Fprintf(&b, "An earlier investigation of what may be the same problem (%s, %s) %s. What was reported then: %s",
		lead.CreatedAt.UTC().Format("2006-01-02"), InvestigationAskedBy(lead), found, complaint)
	if c := strings.TrimSpace(lead.Cause); c != "" {
		fmt.Fprintf(&b, "\n\nIts cause: %s", c)
	}
	if f := strings.TrimSpace(lead.FixTask); f != "" {
		fmt.Fprintf(&b, "\n\nIts fix: %s", f)
	}
	b.WriteString("\n\nThe app may have changed since: where it and what was found now differ, what was found now is of the " +
		"app as it is.")
	return b.String()
}

// ReportOf is change investigation inv's report as its builder is given it,
// with the earlier finding it started from (read from invs): its own report
// once it has ended, else its lead's alone.
func ReportOf(ctx context.Context, invs store.InvestigationStore, inv store.Investigation) string {
	var lead *store.Investigation
	if inv.LeadID != "" {
		if l, err := invs.Investigation(ctx, inv.LeadID); err == nil {
			lead = &l
		}
	}
	if !inv.Status.Ended() {
		inv = store.Investigation{ID: inv.ID, Status: inv.Status, LeadID: inv.LeadID}
	}
	return InvestigationText(inv, lead)
}

// WithInvestigation is the answer with RAK's investigator's report of its
// change's bug report (ReportOf), where there is one.
func (a Answer) WithInvestigation(text string) Answer {
	if text == "" {
		return a
	}
	a.Investigation = text
	a.WhatToDo = strings.TrimSpace(a.WhatToDo) + "\n\n" + text
	return a
}

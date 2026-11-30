package buildtask

import (
	"fmt"
	"strings"

	"github.com/og-inframan/rak/api/internal/store"
)

// A change that fixes what the customer reported broken
// (store.ChangeRequest.BugReport) is investigated first by RAK's
// investigator (docs/plans/haiku-checker.md, mode 2), which reproduces the
// bug in its run and reports its cause and the exact fix: the change's
// builder is given that report with the task, marked not reproduced where
// it could not be.

// InvestigationText is an ended investigation's report, as the change's
// builder is given it; "" for one with no report.
func InvestigationText(inv store.Investigation) string {
	if inv.Reproduced == nil {
		return ""
	}
	var b strings.Builder
	if *inv.Reproduced {
		b.WriteString("RAK's investigator reproduced the reported bug before you, and found its cause. Make the fix it gives " +
			"(the smallest change), check that its reproduction now passes, and say so in the pull request.")
	} else {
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

// WithInvestigation is the answer with the investigation of its change's
// bug report, where it reported.
func (a Answer) WithInvestigation(inv store.Investigation) Answer {
	text := InvestigationText(inv)
	if text == "" {
		return a
	}
	a.Investigation = text
	a.WhatToDo = strings.TrimSpace(a.WhatToDo) + "\n\n" + text
	return a
}

package mcpserver

import (
	"context"

	"github.com/og-inframan/rak/api/internal/store"
)

// RAK's investigations of the project's reported bugs, the customer's and
// RAK's operator's alike, are part of its history (docs/plans/haiku-checker.md,
// Earlier findings): get_project lists the newest, and propose_change names
// the one of the same problem a change fixes (investigation_id), whose
// finding the change's builder is given, and which RAK reuses where the
// app's code has not changed since.

// The investigations get_project lists: the newest maxListedInvestigations,
// each its words clipped.
const (
	maxListedInvestigations = 5
	maxInvestigationWords   = 300
	maxInvestigationFinding = 500
)

// investigationView is an investigation as the planner reads it.
type investigationView struct {
	ID string `json:"id"`
	// When it was asked for, and by whom: the customer, through a change's
	// bug_report, or RAK's operator.
	When string `json:"when"`
	By   string `json:"by"`
	// Complaint is what was reported broken.
	Complaint string `json:"complaint"`
	// Status is queued, running, reproduced, not_reproduced, reused (an
	// earlier finding taken as it was), no_report or failed.
	Status string `json:"status"`
	// Cause and FixTask are what it found, once it reported.
	Cause   string `json:"cause,omitempty"`
	FixTask string `json:"fix_task,omitempty"`
	// Lead is the earlier investigation it started from, or reused.
	Lead string `json:"lead,omitempty"`
	// UsedBy are the changes whose builder was given its finding: none yet
	// is an empty list.
	UsedBy []investigationUseView `json:"used_by"`
}

// investigationUseView is a change that used an investigation's finding:
// how is its own (its bug report's), reused, or as a lead.
type investigationUseView struct {
	ChangeID string `json:"change_id"`
	Change   string `json:"change"`
	How      string `json:"how"`
}

// changeName is a change as a list names it: its title, else its
// description clipped.
func changeName(c store.ChangeRequest) string {
	if c.Title != "" {
		return c.Title
	}
	return clipText(c.Description, 80)
}

// investigationStatus is an investigation's status as the planner reads it.
func investigationStatus(inv store.Investigation) string {
	switch {
	case inv.Status == store.InvestigationReported && inv.Reproduced != nil && *inv.Reproduced:
		return "reproduced"
	case inv.Status == store.InvestigationReported:
		return "not_reproduced"
	}
	return string(inv.Status)
}

// investigationStatusWords is an investigation without a report, in words.
func investigationStatusWords(inv store.Investigation) string {
	switch inv.Status {
	case store.InvestigationQueued:
		return "waiting to start"
	case store.InvestigationRunning:
		return "being investigated now"
	case store.InvestigationNoReport:
		return "ended without a report"
	case store.InvestigationFailed:
		return "failed"
	}
	return string(inv.Status)
}

// investigationHow is how a change used an investigation, in the planner's
// words.
func investigationHow(how string) string {
	switch how {
	case store.UsedReused:
		return "reused"
	case store.UsedLead:
		return "as a lead"
	}
	return "its own"
}

// investigationsOf are the project's newest investigations, each with the
// changes that used it (named from changes, the project's); none for a
// store that keeps none.
func (s *server) investigationsOf(ctx context.Context, p store.Project, changes []store.ChangeRequest) ([]investigationView, error) {
	invs, ok := s.store.(store.InvestigationStore)
	if !ok {
		return nil, nil
	}
	list, err := invs.InvestigationsOf(ctx, p.ID, 20)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	uses := store.InvestigationUses(list)
	names := map[string]string{}
	for _, c := range changes {
		names[c.ID] = changeName(c)
	}
	if len(list) > maxListedInvestigations {
		list = list[:maxListedInvestigations]
	}
	for _, inv := range list {
		for _, u := range uses[inv.ID] {
			if _, ok := names[u.ChangeID]; ok {
				continue
			}
			// A change not accepted (yet): read by its id, or named by none.
			names[u.ChangeID] = ""
			if c, err := s.store.Change(ctx, u.ChangeID); err == nil {
				names[c.ID] = changeName(c)
			}
		}
	}
	out := make([]investigationView, 0, len(list))
	for _, inv := range list {
		v := investigationView{ID: inv.ID, When: inv.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"), By: "RAK's operator",
			Complaint: clipText(inv.Complaint, maxInvestigationWords), Status: investigationStatus(inv), Lead: inv.LeadID,
			UsedBy: []investigationUseView{}}
		if inv.Trigger == store.InvestigateReport {
			v.By = "the customer"
		}
		if inv.Reported() {
			v.Cause, v.FixTask = clipText(inv.Cause, maxInvestigationFinding), clipText(inv.FixTask, maxInvestigationFinding)
		}
		for _, u := range uses[inv.ID] {
			v.UsedBy = append(v.UsedBy, investigationUseView{ChangeID: u.ChangeID, Change: names[u.ChangeID], How: investigationHow(u.How)})
		}
		out = append(out, v)
	}
	return out, nil
}

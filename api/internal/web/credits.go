package web

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// Plans and credits, as every handler reads them
// (docs/plans/plans-and-credits.md, Web API).

// account is a customer's plan, what it gives, and their credits now.
type account struct {
	Account store.Account
	Plan    plans.Plan
	Period  store.CreditPeriod
}

// accountOf reads the user's plan and current credit period.
func (s *Server) accountOf(ctx context.Context, userID string) (account, error) {
	now := s.cfg.Now()
	a, err := s.store.Account(ctx, userID, now)
	if err != nil {
		return account{}, err
	}
	p, err := s.store.CurrentPeriod(ctx, userID, now)
	if err != nil {
		return account{}, err
	}
	return account{Account: a, Plan: plans.Of(a.Plan), Period: p}, nil
}

// shape is the plan's shape as RAK can give it now.
func (s *Server) shape(p plans.Plan) plans.Shape { return p.ShapeOn(s.cfg.KnativeReady) }

// isAdmin says whether the email may use /api/admin.
func (s *Server) isAdmin(email string) bool {
	for _, a := range s.cfg.AdminEmails {
		if a != "" && strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(email)) {
			return true
		}
	}
	return false
}

// refusals a plan or its credits answer with. Each is one sentence the
// customer reads, and a code the web app knows.

// writeOutOfCredits is 402 out_of_credits: the work needs more than is left.
func writeOutOfCredits(w http.ResponseWriter, a account) {
	when := a.Period.EndsAt.In(ist).Format("2 January")
	msg := fmt.Sprintf("You have used this month's credits. %s gives %d more on %s, or upgrade for more now.",
		a.Plan.Name, a.Plan.MonthlyCredits, when)
	if a.Plan.ID != plans.Free {
		msg = fmt.Sprintf("You have used this month's credits. Your next %d come on %s.", a.Plan.MonthlyCredits, when)
	}
	writeJSON(w, http.StatusPaymentRequired, map[string]any{
		"error": msg, "code": "out_of_credits",
		"balance": plans.CreditsFloat(a.Period.BalanceMilli()), "plan": a.Plan.ID,
	})
}

// writePlanLimit is 403 plan_limit: the plan does not give this. upgrade
// says a plan above it does.
func writePlanLimit(w http.ResponseWriter, sentence string, upgrade bool) {
	writeJSON(w, http.StatusForbidden, map[string]any{"error": sentence, "code": "plan_limit", "upgrade": upgrade})
}

// writeRAKBusy is 503 rak_busy: RAK's own cap on what it spends on Free
// accounts is reached.
func writeRAKBusy(w http.ResponseWriter, until time.Time) {
	writeJSON(w, http.StatusServiceUnavailable, map[string]any{
		"error": fmt.Sprintf("RAK has done all the free building it can for now. Try again after %s, or upgrade to go on now.",
			until.In(ist).Format("3:04 PM on 2 January")),
		"code": "rak_busy",
	})
}

// ist is India's time, which RAK's caps and dates are in.
var ist = time.FixedZone("IST", 5*3600+30*60)

// freeCapReached says whether RAK has spent its cap on Free accounts today or
// this month, and until when Free work waits.
func (s *Server) freeCapReached(ctx context.Context) (bool, time.Time, error) {
	now := s.cfg.Now().In(ist)
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, ist)
	if s.cfg.FreeDayCapPaise > 0 {
		spent, err := s.store.SpentSince(ctx, day, plans.Free)
		if err != nil {
			return false, time.Time{}, err
		}
		if s.cfg.Rates.PaiseOfMilli(spent) >= s.cfg.FreeDayCapPaise {
			return true, day.AddDate(0, 0, 1), nil
		}
	}
	if s.cfg.FreeMonthCapPaise > 0 {
		first := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, ist)
		spent, err := s.store.SpentSince(ctx, first, plans.Free)
		if err != nil {
			return false, time.Time{}, err
		}
		if s.cfg.Rates.PaiseOfMilli(spent) >= s.cfg.FreeMonthCapPaise {
			return true, first.AddDate(0, 1, 0), nil
		}
	}
	return false, time.Time{}, nil
}

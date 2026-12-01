package web

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// refuseWork refuses work the account cannot have now, before it starts
// (docs/plans/plans-and-credits.md, Credits): on Free, while RAK has spent
// its cap on Free work (503 rak_busy, writeRAKBusy), and on any plan while
// the account has less than need milli-credits left (402 out_of_credits).
// It says whether it refused.
func (s *Server) refuseWork(ctx context.Context, w http.ResponseWriter, a account, need int64) bool {
	if a.Plan.ID == plans.Free {
		busy, until, err := s.freeCapReached(ctx)
		if err != nil {
			s.failed(w, "what RAK has spent on Free accounts could not be read", err)
			return true
		}
		if busy {
			writeRAKBusy(w, until)
			return true
		}
	}
	if a.Period.BalanceMilli() < need {
		writeOutOfCredits(w, a)
		return true
	}
	return false
}

// appLimit is the most apps the account may have across its projects (a
// project's main app among them): its plan's, or RAK's own (Config.MaxApps)
// where that is fewer and the plan is not internal. byPlan says the plan's is
// the one that binds, so a plan of more apps would make room.
func (s *Server) appLimit(p plans.Plan) (max int, byPlan bool) {
	if p.MaxApps < s.cfg.MaxApps || p.Internal {
		return p.MaxApps, true
	}
	return s.cfg.MaxApps, false
}

// planLimitWords is the plan_limit sentence of a plan whose apps are all
// made: how many it has room for, and the plan that has room for more.
// upgrade says there is such a plan; for the plan with the most room there
// is none, and the sentence says to delete a project instead.
func (s *Server) planLimitWords(p plans.Plan) (words string, upgrade bool) {
	words = fmt.Sprintf("Your %s plan has room for %s, across your projects.", p.Name, countWords(p.MaxApps, "app", "apps"))
	for _, other := range plans.All() {
		if more := min(other.MaxApps, s.cfg.MaxApps); more > p.MaxApps {
			return words + fmt.Sprintf(" %s has room for %d: upgrade to make another.", other.Name, more), true
		}
	}
	return words + " Delete a project to make room.", false
}

// appsOf is how many apps the customer's projects have, each project's main
// app among them.
func appsOf(projects []store.Project) int {
	n := 0
	for _, p := range projects {
		n += 1 + len(p.Apps)
	}
	return n
}

// newApps are those of more that the project does not have yet: an app of a
// name it has renames it, and takes no more room.
func newApps(pr store.Project, more []store.App) int {
	n := 0
	for _, a := range more {
		if _, ok := store.AppNamed(pr.Apps, a.Name); !ok {
			n++
		}
	}
	return n
}

// refuseApps refuses a spec or a change that gives the project more apps
// than the owner's plan has room for (plan_limit, 403), before it is
// accepted, and says whether it refused.
func (s *Server) refuseApps(ctx context.Context, w http.ResponseWriter, pr store.Project, more []store.App) bool {
	add := newApps(pr, more)
	if add == 0 {
		return false
	}
	a, err := s.store.Account(ctx, pr.UserID, s.cfg.Now())
	if err != nil {
		s.failed(w, "the customer's plan could not be read", err)
		return true
	}
	plan := plans.Of(a.Plan)
	mine, err := s.store.ProjectsOf(ctx, pr.UserID)
	if err != nil {
		s.failed(w, "the customer's projects could not be read", err)
		return true
	}
	max, byPlan := s.appLimit(plan)
	have := appsOf(mine)
	if have+add <= max {
		return false
	}
	room := fmt.Sprintf("This adds %s, and your account has %s of the %d it has room for.",
		countWords(add, "app", "apps"), countWords(have, "app", "apps"), max)
	if !byPlan {
		writeError(w, http.StatusConflict, "app_limit", room+fmt.Sprintf(" You can have %d apps at most.", max))
		return true
	}
	words, upgrade := s.planLimitWords(plan)
	writePlanLimit(w, room+" "+words, upgrade)
	return true
}

// countWords is n of a thing: "1 project", "5 projects".
func countWords(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// customerMessages counts what a customer has sent across replicas: the
// Postgres store's count of their messages.
type customerMessages interface {
	CustomerMessagesSince(ctx context.Context, userID string, since time.Time) (int, time.Time, error)
}

// messageLimit is a customer's messages an hour, counted from the store where
// it can, else in this process alone.
type messageLimit struct {
	store customerMessages
	max   int
	now   func() time.Time

	mu   sync.Mutex
	sent map[string][]time.Time
}

func newMessageLimit(st store.Store, max int, now func() time.Time) *messageLimit {
	l := &messageLimit{max: max, now: now, sent: map[string][]time.Time{}}
	if c, ok := st.(customerMessages); ok {
		l.store = c
	}
	return l
}

// allow says whether the customer may send a message now and, if not, how
// long until they may. An allowed message is counted when the store keeps it.
func (l *messageLimit) allow(ctx context.Context, userID string) (bool, time.Duration, error) {
	now := l.now()
	since := now.Add(-time.Hour)
	if l.store != nil {
		n, oldest, err := l.store.CustomerMessagesSince(ctx, userID, since)
		if err != nil {
			return false, 0, err
		}
		if n < l.max {
			return true, 0, nil
		}
		return false, waitFor(oldest.Add(time.Hour).Sub(now)), nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	kept := l.sent[userID][:0]
	for _, t := range l.sent[userID] {
		if t.After(since) {
			kept = append(kept, t)
		}
	}
	l.sent[userID] = kept
	if len(kept) >= l.max {
		return false, waitFor(kept[0].Add(time.Hour).Sub(now)), nil
	}
	l.sent[userID] = append(kept, now)
	return true, 0, nil
}

func waitFor(d time.Duration) time.Duration {
	if d < time.Second {
		return time.Second
	}
	return d
}

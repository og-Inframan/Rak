package storefake

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/og-inframan/rak/api/internal/store"
)

// Change plans in memory, as the Postgres store keeps them
// (store/change_plans.go): each read with its progress, from its builds.

// read is c as every read gives it: with its progress. Under the lock.
func (s *Store) read(c *store.ChangeRequest) store.ChangeRequest {
	out := *c
	out.Steps = append([]store.ChangeStep(nil), c.Steps...)
	var bs []store.Build
	for _, l := range s.builds {
		if l.b.ChangeID == c.ID || l.b.TaskChangeID == c.ID {
			bs = append(bs, l.b)
		}
	}
	out.Progress, out.StepNow = store.ChangeProgress(out, bs)
	return out
}

func (s *Store) ProposeChange(ctx context.Context, projectID, description string) (store.ChangeRequest, error) {
	return s.ProposeChangePlan(ctx, projectID, store.ChangePlan{Description: description})
}

func (s *Store) ProposeChangePlan(_ context.Context, projectID string, plan store.ChangePlan) (store.ChangeRequest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("ProposeChange"); err != nil {
		return store.ChangeRequest{}, err
	}
	if _, ok := s.projects[projectID]; !ok {
		return store.ChangeRequest{}, store.ErrNotFound
	}
	plan = plan.Clean()
	if why := plan.Problem(); why != "" {
		return store.ChangeRequest{}, fmt.Errorf("storefake: %s", why)
	}
	if plan.Amends != "" {
		if a, ok := s.changes[plan.Amends]; !ok || a.ProjectID != projectID {
			return store.ChangeRequest{}, store.ErrNotFound
		}
	}
	if plan.InvestigationID != "" {
		found := false
		for _, v := range s.investigations {
			found = found || (v.ID == plan.InvestigationID && v.ProjectID == projectID)
		}
		if !found {
			return store.ChangeRequest{}, store.ErrNotFound
		}
	}
	for _, c := range s.changes {
		if c.ProjectID == projectID && c.Status == store.ChangeProposed {
			c.Status = store.ChangeSuperseded
		}
	}
	steps := plan.Steps
	if len(steps) == 0 {
		steps = []store.ChangeStep{{Description: plan.Description}}
	}
	s.order++
	c := &store.ChangeRequest{ID: newID(), ProjectID: projectID, Title: plan.Title, Description: plan.Description,
		Steps: append([]store.ChangeStep(nil), steps...), Amends: plan.Amends, Status: store.ChangeProposed,
		Apps: append([]store.App{}, plan.Apps...), BugReport: plan.BugReport, InvestigationID: plan.InvestigationID,
		CreatedAt: s.now().Add(time.Duration(s.order))}
	s.changes[c.ID] = c
	return s.read(c), nil
}

func (s *Store) Change(_ context.Context, id string) (store.ChangeRequest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.changes[id]
	if !ok {
		return store.ChangeRequest{}, store.ErrNotFound
	}
	return s.read(c), nil
}

func (s *Store) LatestChange(_ context.Context, projectID string) (store.ChangeRequest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	latest := s.latestChange(projectID)
	if latest == nil {
		return store.ChangeRequest{}, store.ErrNotFound
	}
	return s.read(latest), nil
}

// latestChange is the project's newest change, under the lock.
func (s *Store) latestChange(projectID string) *store.ChangeRequest {
	var latest *store.ChangeRequest
	for _, c := range s.changes {
		if c.ProjectID == projectID && (latest == nil || c.CreatedAt.After(latest.CreatedAt)) {
			latest = c
		}
	}
	return latest
}

func (s *Store) ChangesOf(_ context.Context, projectID string) ([]store.ChangeRequest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []store.ChangeRequest{}
	for _, c := range s.changes {
		if c.ProjectID != projectID || c.Amends != "" {
			continue
		}
		switch c.Status {
		case store.ChangeAccepted, store.ChangeDone, store.ChangeFailed:
			out = append(out, s.read(c))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
}

func (s *Store) AcceptChange(_ context.Context, id string) (store.ChangeRequest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("AcceptChange"); err != nil {
		return store.ChangeRequest{}, err
	}
	c, _, err := s.acceptChange(id)
	return c, err
}

// acceptChange accepts the project's newest change proposed, applying an
// amendment of a plan being built to it; under the lock.
func (s *Store) acceptChange(id string) (store.ChangeRequest, bool, error) {
	x, ok := s.changes[id]
	if !ok {
		return store.ChangeRequest{}, false, store.ErrNotFound
	}
	if x.Status != store.ChangeProposed || s.latestChange(x.ProjectID) != x {
		return store.ChangeRequest{}, false, store.ErrConflict
	}
	if x.Amends != "" {
		if plan, ok := s.changes[x.Amends]; ok && (plan.Status == store.ChangeAccepted || plan.Status == store.ChangeFailed) {
			read := s.read(plan)
			steps, from, why := store.AmendedSteps(read, read.Progress, *x)
			if why != "" {
				return store.ChangeRequest{}, false, fmt.Errorf("%w: %s", store.ErrPlanTooLong, why)
			}
			at := s.now()
			plan.Steps, plan.Status, plan.Replaced = steps, store.ChangeAccepted, store.Replaced{From: from, At: &at}
			if plan.Title == "" {
				plan.Title = x.Title
			}
			x.Status, x.AcceptedAt = store.ChangeDone, &at
			s.mergeApps(x.ProjectID, x.Apps)
			return s.read(plan), true, nil
		}
		x.Amends = ""
	}
	at := s.now()
	x.Status, x.AcceptedAt = store.ChangeAccepted, &at
	s.mergeApps(x.ProjectID, x.Apps)
	return s.read(x), false, nil
}

func (s *Store) MarkChangeDone(_ context.Context, id string) error {
	return s.markChange(id, store.ChangeDone, "MarkChangeDone")
}

func (s *Store) MarkChangeFailed(_ context.Context, id string) error {
	return s.markChange(id, store.ChangeFailed, "MarkChangeFailed")
}

func (s *Store) markChange(id string, to store.ChangeStatus, method string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail(method); err != nil {
		return err
	}
	c, ok := s.changes[id]
	if !ok {
		return store.ErrNotFound
	}
	switch c.Status {
	case store.ChangeAccepted:
		c.Status = to
	case to:
	default:
		return fmt.Errorf("%w: the change request is %s, not accepted", store.ErrConflict, c.Status)
	}
	return nil
}

func (s *Store) NextAcceptedChange(_ context.Context, projectID string) (store.ChangeRequest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if next := s.nextAcceptedChange(projectID); next != nil {
		return s.read(next), nil
	}
	return store.ChangeRequest{}, store.ErrNotFound
}

// built says change c has been built: a build made for it, or a steps build
// that holds it as its task while it runs and once it failed at it (one
// that ended short of it, its run ending with work left, or cancelled, lets
// it go). Under the lock.
func (s *Store) built(c *store.ChangeRequest) bool {
	for _, l := range s.builds {
		if l.b.ChangeID == c.ID || (l.b.TaskChangeID == c.ID && (active(l.b) || l.b.Status == store.BuildFailed)) {
			return true
		}
	}
	return false
}

// nextAcceptedChange is the project's oldest change accepted and not built,
// while no other plan of it is being built; under the lock.
func (s *Store) nextAcceptedChange(projectID string) *store.ChangeRequest {
	var next *store.ChangeRequest
	for _, c := range s.changes {
		if c.ProjectID != projectID || c.Status != store.ChangeAccepted {
			continue
		}
		if s.built(c) {
			// A plan being built: none other starts before it is done.
			return nil
		}
		if next == nil || c.CreatedAt.Before(next.CreatedAt) {
			next = c
		}
	}
	return next
}

// QueueChangeBuild is the Postgres store's: the change accepted, and the
// build it waits for, made where none is active (its plan's next step, or
// the step of another plan being built that its last build left with none).
func (s *Store) QueueChangeBuild(_ context.Context, changeID string) (store.ChangeRequest, store.Build, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("QueueChangeBuild"); err != nil {
		return store.ChangeRequest{}, store.Build{}, err
	}
	c, amended, err := s.acceptChange(changeID)
	if err != nil {
		return store.ChangeRequest{}, store.Build{}, err
	}
	if l := s.activeBuild(c.ProjectID, ""); l != nil {
		return c, l.b, nil
	}
	plan, step := c, c.NextStep()
	if !amended {
		for _, o := range s.changes {
			if o.ProjectID == c.ProjectID && o.ID != c.ID && o.Status == store.ChangeAccepted && s.built(o) {
				if r := s.read(o); r.StepNow == 0 && r.NextStep() > 0 {
					plan, step = r, r.NextStep()
				}
			}
		}
	}
	b, err := s.insertBuild(store.Build{ProjectID: c.ProjectID, Kind: store.BuildChange, ChangeID: plan.ID, ChangeStep: max(step, 1)})
	if err != nil {
		return store.ChangeRequest{}, store.Build{}, err
	}
	p := s.projects[c.ProjectID]
	p.Status, p.Error = store.ProjectChanging, ""
	return s.read(s.changes[c.ID]), b, nil
}

// ResumeChange is the Postgres store's: a failed plan's failed step built
// again.
func (s *Store) ResumeChange(_ context.Context, id string) (store.ChangeRequest, store.Build, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("ResumeChange"); err != nil {
		return store.ChangeRequest{}, store.Build{}, err
	}
	c, ok := s.changes[id]
	if !ok {
		return store.ChangeRequest{}, store.Build{}, store.ErrNotFound
	}
	r := s.read(c)
	if !store.Resumable(r) {
		return store.ChangeRequest{}, store.Build{}, store.ErrNotResumable
	}
	if s.activeBuild(c.ProjectID, "") != nil {
		return store.ChangeRequest{}, store.Build{}, fmt.Errorf("%w: builds_one_active", store.ErrConflict)
	}
	b, err := s.insertBuild(store.Build{ProjectID: c.ProjectID, Kind: store.BuildChange, ChangeID: c.ID, ChangeStep: r.NextStep()})
	if err != nil {
		return store.ChangeRequest{}, store.Build{}, err
	}
	c.Status = store.ChangeAccepted
	p := s.projects[c.ProjectID]
	p.Status, p.Error = store.ProjectChanging, ""
	return s.read(c), b, nil
}

// ResumeFirstBuild is the Postgres store's: a first build that stopped
// part-way tried again from the step not live (store.FirstBuildResume).
func (s *Store) ResumeFirstBuild(_ context.Context, projectID string) (store.Build, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("ResumeFirstBuild"); err != nil {
		return store.Build{}, err
	}
	p, ok := s.projects[projectID]
	if !ok {
		return store.Build{}, store.ErrNotFound
	}
	if s.activeBuild(projectID, "") != nil {
		return store.Build{}, store.ErrBuildActive
	}
	var bs []store.Build
	for _, l := range s.builds {
		if l.b.ProjectID == projectID {
			bs = append(bs, l.b)
		}
	}
	last, ok := store.LastSpecBuild(bs)
	if !ok || s.specs[last.SpecID] == nil {
		return store.Build{}, store.ErrNothingToResume
	}
	want, ok := store.FirstBuildResume(bs, *s.specs[last.SpecID])
	if !ok {
		return store.Build{}, store.ErrNothingToResume
	}
	b, err := s.insertBuild(want)
	if err != nil {
		return store.Build{}, err
	}
	p.Status, p.Error = store.ProjectChanging, ""
	if p.LiveURL == "" {
		p.Status = store.ProjectBuilding
	}
	return b, nil
}

// SetSpecBuiltStepsCap sets how many of a spec's steps are built, as the
// migration of change plans set it on the specs accepted before them.
func (s *Store) SetSpecBuiltStepsCap(id string, n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sp, ok := s.specs[id]; ok {
		sp.BuiltStepsCap = n
	}
}

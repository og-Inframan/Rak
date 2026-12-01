package storefake

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/og-inframan/rak/api/internal/store"
)

// versionFake is the projects' versions and goings back (store.Versions),
// under the store's lock.
type versionFake struct {
	versions []*store.Version
	restores []*store.Restore
}

var _ store.Versions = (*Store)(nil)

func (s *Store) vf() *versionFake {
	if s.versions == nil {
		s.versions = &versionFake{}
	}
	return s.versions
}

func (s *Store) AddVersion(_ context.Context, v store.Version) (store.Version, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("AddVersion"); err != nil {
		return store.Version{}, err
	}
	return s.addVersionLocked(v)
}

func (s *Store) addVersionLocked(v store.Version) (store.Version, error) {
	v.Commit = strings.ToLower(strings.TrimSpace(v.Commit))
	switch {
	case v.Kind != store.VersionStep && v.Kind != store.VersionChange && v.Kind != store.VersionMove && v.Kind != store.VersionRestore:
		return store.Version{}, fmt.Errorf("storefake: %q is no version kind", v.Kind)
	case (v.Kind == store.VersionRestore) != (v.Restores != ""):
		return store.Version{}, errors.New("storefake: a going back, and only one, restores a version")
	case !v.Backend.Valid():
		return store.Version{}, fmt.Errorf("storefake: %q is no backend", v.Backend)
	}
	if _, ok := s.projects[v.ProjectID]; !ok {
		return store.Version{}, store.ErrNotFound
	}
	for _, had := range s.vf().versions {
		if v.Commit != "" && had.ProjectID == v.ProjectID && had.Commit == v.Commit {
			return *had, nil
		}
	}
	v.ID = newID()
	if v.LiveAt.IsZero() {
		s.order++
		v.LiveAt = s.now().Add(time.Duration(s.order))
	}
	kept := v
	s.vf().versions = append(s.vf().versions, &kept)
	return kept, nil
}

func (s *Store) VersionsOf(_ context.Context, projectID string) ([]store.Version, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.versionsOfLocked(projectID), nil
}

func (s *Store) versionsOfLocked(projectID string) []store.Version {
	out := []store.Version{}
	for _, v := range s.vf().versions {
		if v.ProjectID == projectID {
			out = append(out, *v)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].LiveAt.After(out[j].LiveAt) })
	return out
}

func (s *Store) Version(_ context.Context, id string) (store.Version, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, v := range s.vf().versions {
		if v.ID == id {
			return *v, nil
		}
	}
	return store.Version{}, store.ErrNotFound
}

func (s *Store) QueueRestore(_ context.Context, projectID, versionID, userID string) (store.Restore, store.Build, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("QueueRestore"); err != nil {
		return store.Restore{}, store.Build{}, err
	}
	p, ok := s.projects[projectID]
	if !ok {
		return store.Restore{}, store.Build{}, store.ErrNotFound
	}
	vs := s.versionsOfLocked(projectID)
	var target *store.Version
	for i := range vs {
		if vs[i].ID == versionID {
			target = &vs[i]
		}
	}
	if target == nil {
		return store.Restore{}, store.Build{}, store.ErrNotFound
	}
	if why := store.RestoreProblem(*p, vs, *target); why != "" {
		return store.Restore{}, store.Build{}, fmt.Errorf("%w: %s", store.ErrNotRestorable, why)
	}
	if s.activeBuild(projectID, "") != nil {
		return store.Restore{}, store.Build{}, fmt.Errorf("%w: builds_one_active", store.ErrConflict)
	}
	b, err := s.insertBuild(store.Build{ProjectID: projectID, Kind: store.BuildRestore})
	if err != nil {
		return store.Restore{}, store.Build{}, err
	}
	live, _ := store.LiveVersion(vs)
	r := &store.Restore{ID: newID(), ProjectID: projectID, BuildID: b.ID, VersionID: versionID, FromVersionID: live.ID,
		UserID: userID, Status: store.RestoreRunning, CreatedAt: s.now()}
	s.vf().restores = append(s.vf().restores, r)
	return *r, b, nil
}

func (s *Store) restoreLocked(id string) *store.Restore {
	for _, r := range s.vf().restores {
		if r.ID == id {
			return r
		}
	}
	return nil
}

func (s *Store) RestoreOfBuild(_ context.Context, buildID string) (store.Restore, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.vf().restores {
		if r.BuildID == buildID {
			return *r, nil
		}
	}
	return store.Restore{}, store.ErrNotFound
}

func (s *Store) LatestRestore(_ context.Context, projectID string) (store.Restore, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rs := s.vf().restores
	for i := len(rs) - 1; i >= 0; i-- {
		if rs[i].ProjectID == projectID {
			return *rs[i], nil
		}
	}
	return store.Restore{}, store.ErrNotFound
}

func (s *Store) SetRestoreCommit(_ context.Context, restoreID, commit string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("SetRestoreCommit"); err != nil {
		return err
	}
	r := s.restoreLocked(restoreID)
	if r == nil {
		return store.ErrNotFound
	}
	r.Commit = strings.ToLower(strings.TrimSpace(commit))
	return nil
}

func (s *Store) CompleteRestore(_ context.Context, restoreID string, v store.Version) (store.Restore, store.Version, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("CompleteRestore"); err != nil {
		return store.Restore{}, store.Version{}, err
	}
	r := s.restoreLocked(restoreID)
	if r == nil {
		return store.Restore{}, store.Version{}, store.ErrNotFound
	}
	if r.Status == store.RestoreDone {
		for _, x := range s.vf().versions {
			if x.Kind == store.VersionRestore && x.Restores == r.VersionID && x.BuildID == r.BuildID {
				return *r, *x, nil
			}
		}
		return *r, store.Version{}, store.ErrNotFound
	}
	if r.Status != store.RestoreRunning {
		return store.Restore{}, store.Version{}, fmt.Errorf("%w: the going back has %s", store.ErrConflict, r.Status)
	}
	var target store.Version
	for _, x := range s.vf().versions {
		if x.ID == r.VersionID {
			target = *x
		}
	}
	v.ProjectID, v.BuildID, v.Kind, v.Restores = r.ProjectID, r.BuildID, store.VersionRestore, r.VersionID
	if v.Title == "" {
		v.Title = store.RestoreTitle(target)
	}
	if v.Commit == "" {
		v.Commit = r.Commit
	}
	for _, x := range s.vf().versions {
		if v.Commit != "" && x.ProjectID == r.ProjectID && x.Commit == strings.ToLower(v.Commit) && x.Kind != store.VersionRestore {
			v.Commit = ""
		}
	}
	made, err := s.addVersionLocked(v)
	if err != nil {
		return store.Restore{}, store.Version{}, err
	}
	now := s.now()
	for _, u := range store.UndoneBy(s.versionsOfLocked(r.ProjectID), target, made.ID) {
		for _, x := range s.vf().versions {
			if x.ID == u.ID {
				x.UndoneAt, x.UndoneBy = &now, made.ID
			}
		}
		if c, ok := s.changes[u.ChangeID]; ok {
			k := max(u.ChangeStep, 1)
			if c.UndoneFrom == 0 || k < c.UndoneFrom {
				c.UndoneFrom = k
			}
			if c.UndoneAt == nil {
				c.UndoneAt = &now
			}
		}
	}
	r.Status, r.Error, r.FinishedAt = store.RestoreDone, "", &now
	if r.Commit == "" {
		r.Commit = made.Commit
	}
	return *r, made, nil
}

func (s *Store) FailRestore(_ context.Context, restoreID, why string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("FailRestore"); err != nil {
		return err
	}
	r := s.restoreLocked(restoreID)
	if r == nil {
		return store.ErrNotFound
	}
	if r.Status == store.RestoreRunning {
		now := s.now()
		r.Status, r.Error, r.FinishedAt = store.RestoreFailed, strings.TrimSpace(why), &now
	}
	return nil
}

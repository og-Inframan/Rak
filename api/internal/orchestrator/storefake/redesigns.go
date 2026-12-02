package storefake

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/og-inframan/rak/api/internal/store"
)

// Redesigns (store.Redesigns) in memory, as Postgres keeps them: a
// redesign's status is read from its change and its design card, each time
// it is read.

var _ store.Redesigns = (*Store)(nil)

type redesignFake struct {
	id, projectID string
	palette       *store.Palette
	designID      int64
	changeID      string
	dropped       bool
	created       time.Time
	updated       time.Time
}

// redesign is r as the store reads it, its design's HTML with it where
// html.
func (s *Store) redesign(r *redesignFake, html bool) store.Redesign {
	out := store.Redesign{ID: r.id, ProjectID: r.projectID, ChangeID: r.changeID, CreatedAt: r.created, UpdatedAt: r.updated}
	if r.palette != nil {
		pal := *r.palette
		out.Palette = &pal
	}
	if m, ok := s.message(r.projectID, r.designID); ok && m.Kind == store.KindDesign && m.ReplacedAt == nil {
		d := store.ChosenDesign{MessageID: m.ID}
		if json.Unmarshal(m.Data, &d.DesignCard) == nil {
			d.HasHTML = d.HTML != ""
			if !html {
				d.HTML = ""
			}
			out.Design = &d
		}
	}
	var c *store.ChangeRequest
	if r.changeID != "" {
		c = s.changes[r.changeID]
	}
	switch {
	case r.dropped:
		out.Status = store.RedesignDropped
	case c != nil && c.Status == store.ChangeProposed:
		out.Status = store.RedesignProposed
	case c != nil && c.Status == store.ChangeAccepted:
		out.Status = store.RedesignBuilding
	case c != nil && c.Status == store.ChangeDone:
		out.Status = store.RedesignDone
	case c != nil && c.Status == store.ChangeFailed:
		out.Status = store.RedesignFailed
	case out.Design != nil:
		out.Status = store.RedesignPicked
	default:
		out.Status = store.RedesignOpen
	}
	return out
}

// openRedesign is the project's redesign still being chosen in, nil for
// none.
func (s *Store) openRedesign(projectID string) *redesignFake {
	for i := len(s.redesigns) - 1; i >= 0; i-- {
		r := s.redesigns[i]
		if r.projectID != projectID || r.dropped {
			continue
		}
		c := s.changes[r.changeID]
		if r.changeID == "" || c == nil || c.Status == store.ChangeProposed || c.Status == store.ChangeSuperseded {
			return r
		}
	}
	return nil
}

func (s *Store) StartRedesign(_ context.Context, projectID string) (store.Redesign, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("StartRedesign"); err != nil {
		return store.Redesign{}, err
	}
	if _, ok := s.projects[projectID]; !ok {
		return store.Redesign{}, store.ErrNotFound
	}
	now := s.now()
	for r := s.openRedesign(projectID); r != nil; r = s.openRedesign(projectID) {
		r.dropped, r.updated = true, now
	}
	r := &redesignFake{id: newID(), projectID: projectID, created: now, updated: now}
	s.redesigns = append(s.redesigns, r)
	return s.redesign(r, false), nil
}

func (s *Store) OpenRedesign(_ context.Context, projectID string) (store.Redesign, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.openRedesign(projectID)
	if r == nil {
		return store.Redesign{}, store.ErrNotFound
	}
	return s.redesign(r, false), nil
}

// updateRedesign runs set on redesign id where it is its project's open
// one.
func (s *Store) updateRedesign(method, id string, set func(r *redesignFake) error) (store.Redesign, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail(method); err != nil {
		return store.Redesign{}, err
	}
	var r *redesignFake
	for _, x := range s.redesigns {
		if x.id == id {
			r = x
		}
	}
	if r == nil {
		return store.Redesign{}, store.ErrNotFound
	}
	if open := s.openRedesign(r.projectID); open != r {
		return store.Redesign{}, fmt.Errorf("%w: redesign %s is not the project's open one", store.ErrConflict, id)
	}
	if err := set(r); err != nil {
		return store.Redesign{}, err
	}
	r.updated = s.now()
	return s.redesign(r, false), nil
}

func (s *Store) ChooseRedesignPalette(_ context.Context, id string, pal store.Palette) (store.Redesign, error) {
	return s.updateRedesign("ChooseRedesignPalette", id, func(r *redesignFake) error {
		r.palette, r.designID = &pal, 0
		return nil
	})
}

func (s *Store) PickRedesignDesign(_ context.Context, id string, messageID int64) (store.Redesign, error) {
	return s.updateRedesign("PickRedesignDesign", id, func(r *redesignFake) error {
		m, ok := s.message(r.projectID, messageID)
		if !ok || m.Kind != store.KindDesign || m.ReplacedAt != nil {
			return store.ErrNotFound
		}
		r.designID = messageID
		return nil
	})
}

func (s *Store) LinkRedesignChange(_ context.Context, id, changeID string) (store.Redesign, error) {
	return s.updateRedesign("LinkRedesignChange", id, func(r *redesignFake) error {
		if s.redesign(r, false).Design == nil {
			return fmt.Errorf("%w: the redesign has no design chosen yet", store.ErrConflict)
		}
		c, ok := s.changes[changeID]
		if !ok || c.ProjectID != r.projectID {
			return store.ErrNotFound
		}
		if c.Status != store.ChangeProposed {
			return fmt.Errorf("%w: the change is %s, not proposed", store.ErrConflict, c.Status)
		}
		r.changeID = changeID
		return nil
	})
}

func (s *Store) RedesignsOf(_ context.Context, projectID string) ([]store.Redesign, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []store.Redesign{}
	for i := len(s.redesigns) - 1; i >= 0 && len(out) < store.MaxRedesigns; i-- {
		if s.redesigns[i].projectID == projectID {
			out = append(out, s.redesign(s.redesigns[i], false))
		}
	}
	return out, nil
}

func (s *Store) RedesignOfChange(_ context.Context, changeID string) (store.Redesign, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.redesigns {
		if changeID != "" && r.changeID == changeID {
			return s.redesign(r, true), nil
		}
	}
	return store.Redesign{}, store.ErrNotFound
}

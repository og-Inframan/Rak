package storefake

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/og-inframan/rak/api/internal/store"
)

// The Pro previews (store/previews.go) in memory: one a project, under the
// store's lock, which is every claim's.

type previewFake struct {
	byID  map[int64]*store.ProPreview
	order []int64
	seq   int64
}

func (s *Store) previewsLocked() *previewFake {
	if s.previews == nil {
		s.previews = &previewFake{byID: map[int64]*store.ProPreview{}}
	}
	return s.previews
}

// previewOut is a preview as every read gives it: its designs' HTML left
// out.
func previewOut(pv store.ProPreview) store.ProPreview {
	out := pv
	out.Designs = make([]store.DesignCard, len(pv.Designs))
	for i, d := range pv.Designs {
		d.HasHTML = d.HTML != ""
		d.HTML = ""
		out.Designs[i] = d
	}
	return out
}

func (s *Store) ClaimProPreview(_ context.Context, want store.ProPreview, limit int) (store.ProPreview, store.PreviewClaim, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("ClaimProPreview"); err != nil {
		return store.ProPreview{}, "", err
	}
	if _, ok := s.projects[want.ProjectID]; !ok {
		return store.ProPreview{}, "", store.ErrNotFound
	}
	pf := s.previewsLocked()
	for _, id := range pf.order {
		if pv := pf.byID[id]; pv.ProjectID == want.ProjectID {
			return previewOut(*pv), store.PreviewKept, nil
		}
	}
	if limit <= 0 || len(pf.order) >= limit {
		return store.ProPreview{}, store.PreviewCapped, nil
	}
	if want.Wanted <= 0 {
		want.Wanted = store.PreviewDesigns
	}
	pf.seq++
	now := s.now()
	pv := &store.ProPreview{ID: pf.seq, ProjectID: want.ProjectID, SpecID: want.SpecID, Palette: want.Palette,
		Status: store.PreviewMaking, Wanted: want.Wanted, Designs: []store.DesignCard{}, Attempts: 1,
		CreatedAt: now, UpdatedAt: now}
	pf.byID[pv.ID] = pv
	pf.order = append(pf.order, pv.ID)
	return previewOut(*pv), store.PreviewMade, nil
}

func (s *Store) SetProPreviewConversation(_ context.Context, previewID int64, conversationID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("SetProPreviewConversation"); err != nil {
		return err
	}
	if conversationID == "" {
		return errors.New("storefake: a preview's conversation needs its ID")
	}
	pf := s.previewsLocked()
	pv, ok := pf.byID[previewID]
	if !ok {
		return store.ErrNotFound
	}
	for _, other := range pf.byID {
		if other.ID != previewID && other.ConversationID == conversationID {
			return fmt.Errorf("%w: the conversation is another preview's", store.ErrConflict)
		}
	}
	pv.ConversationID, pv.UpdatedAt = conversationID, s.now()
	return nil
}

func (s *Store) ProPreviewOfConversation(_ context.Context, conversationID string) (store.ProPreview, store.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if conversationID == "" {
		return store.ProPreview{}, store.Project{}, store.ErrNotFound
	}
	for _, pv := range s.previewsLocked().byID {
		if pv.ConversationID == conversationID {
			p, ok := s.projects[pv.ProjectID]
			if !ok {
				return store.ProPreview{}, store.Project{}, store.ErrNotFound
			}
			return previewOut(*pv), *p, nil
		}
	}
	return store.ProPreview{}, store.Project{}, store.ErrNotFound
}

func (s *Store) AddProPreviewDesign(_ context.Context, previewID int64, d store.DesignCard) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("AddProPreviewDesign"); err != nil {
		return 0, err
	}
	pv, ok := s.previewsLocked().byID[previewID]
	if !ok {
		return 0, store.ErrNotFound
	}
	if len(pv.Designs) >= pv.Wanted {
		return 0, fmt.Errorf("%w: the preview has every design it wants", store.ErrConflict)
	}
	d.Preview, d.HasHTML = store.PreviewPro, false
	if len(pv.Designs)+1 >= pv.Wanted || pv.Status == store.PreviewFailed {
		pv.Status = store.PreviewReady
	}
	pv.Designs = append(pv.Designs, d)
	pv.UpdatedAt = s.now()
	return len(pv.Designs), nil
}

func (s *Store) EndProPreview(_ context.Context, previewID int64, conversationID string, costMicros int64, why string) (store.ProPreview, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("EndProPreview"); err != nil {
		return store.ProPreview{}, err
	}
	pv, ok := s.previewsLocked().byID[previewID]
	if !ok {
		return store.ProPreview{}, store.ErrNotFound
	}
	if costMicros > 0 {
		pv.CostMicros += costMicros
	}
	now := s.now()
	if pv.ConversationID == conversationID {
		if pv.Status == store.PreviewMaking {
			pv.Status = store.PreviewReady
			if len(pv.Designs) == 0 {
				pv.Status, pv.Error = store.PreviewFailed, why
			}
		}
		pv.EndedAt = &now
	}
	pv.UpdatedAt = now
	return previewOut(*pv), nil
}

// retryable is RetryProPreview's condition.
func (s *Store) retryable(pv *store.ProPreview, stale time.Duration) bool {
	return pv.Attempts < store.PreviewAttempts && len(pv.Designs) < pv.Wanted && s.now().Sub(pv.UpdatedAt) > stale
}

func (s *Store) RetryProPreview(_ context.Context, previewID int64, stale time.Duration) (store.ProPreview, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("RetryProPreview"); err != nil {
		return store.ProPreview{}, false, err
	}
	pv, ok := s.previewsLocked().byID[previewID]
	if !ok || !s.retryable(pv, stale) {
		return store.ProPreview{}, false, nil
	}
	pv.Status, pv.ConversationID, pv.Error, pv.EndedAt = store.PreviewMaking, "", "", nil
	pv.Attempts++
	pv.UpdatedAt = s.now()
	return previewOut(*pv), true, nil
}

func (s *Store) ProPreviewsToRetry(_ context.Context, stale time.Duration, limit int) ([]store.ProPreview, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []store.ProPreview
	pf := s.previewsLocked()
	for _, id := range pf.order {
		if len(out) >= limit {
			break
		}
		if pv := pf.byID[id]; s.retryable(pv, stale) {
			out = append(out, previewOut(*pv))
		}
	}
	return out, nil
}

func (s *Store) ProPreviewOf(_ context.Context, projectID string) (store.ProPreview, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, pv := range s.previewsLocked().byID {
		if pv.ProjectID == projectID {
			return previewOut(*pv), nil
		}
	}
	return store.ProPreview{}, store.ErrNotFound
}

func (s *Store) ProPreviewCount(context.Context) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.previewsLocked().byID), nil
}

func (s *Store) ProPreviewDesignHTML(_ context.Context, projectID string, index int) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, pv := range s.previewsLocked().byID {
		if pv.ProjectID == projectID {
			if index < 0 || index >= len(pv.Designs) || pv.Designs[index].HTML == "" {
				return "", store.ErrNotFound
			}
			return pv.Designs[index].HTML, nil
		}
	}
	return "", store.ErrNotFound
}

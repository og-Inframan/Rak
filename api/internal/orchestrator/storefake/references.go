package storefake

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/og-inframan/rak/api/internal/store"
)

// The references (store/references.go) in memory: the repositories attached,
// each with its message, kept together under the store's lock.

// AttachReference keeps the reference and its message as one.
func (s *Store) AttachReference(_ context.Context, r store.Reference, m store.Message) (store.Reference, store.Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("AttachReference"); err != nil {
		return store.Reference{}, store.Message{}, err
	}
	if _, ok := s.projects[r.ProjectID]; !ok || m.ProjectID != r.ProjectID {
		return store.Reference{}, store.Message{}, store.ErrNotFound
	}
	if strings.TrimSpace(r.Repo) == "" || r.Digest == "" {
		return store.Reference{}, store.Message{}, fmt.Errorf("storefake: a reference needs its repository and its digest")
	}
	if r.Stage != store.ReferenceAtStart && r.Stage != store.ReferenceMidProject {
		return store.Reference{}, store.Message{}, fmt.Errorf("storefake: %q is no reference stage", r.Stage)
	}
	if m.Kind != store.KindReference || m.Role != store.RoleUser {
		return store.Reference{}, store.Message{}, fmt.Errorf("storefake: a reference is attached by the customer's %s message", store.KindReference)
	}
	var card store.ReferenceCard
	if len(m.Data) > 0 {
		if err := json.Unmarshal(m.Data, &card); err != nil {
			return store.Reference{}, store.Message{}, fmt.Errorf("storefake: a reference message's data: %w", err)
		}
	}
	switch r.Source {
	case "":
		r.Source = store.ReferenceGitHub
	case store.ReferenceGitHub, store.ReferenceUpload:
	default:
		return store.Reference{}, store.Message{}, fmt.Errorf("storefake: %q is no reference source", r.Source)
	}
	if r.AppRoutes == nil {
		r.AppRoutes = []string{}
	}
	r.ID, r.CreatedAt = int64(len(s.references)+1), s.now()
	s.references = append(s.references, r)
	card.ReferenceID = r.ID
	m.Data, _ = json.Marshal(card)
	s.seq++
	m.ID, m.CreatedAt = s.seq, s.now()
	s.messages = append(s.messages, m)
	return r, m, nil
}

// CurrentReference is the project's newest reference.
func (s *Store) CurrentReference(_ context.Context, projectID string) (store.Reference, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.references) - 1; i >= 0; i-- {
		if s.references[i].ProjectID == projectID {
			return s.references[i], nil
		}
	}
	return store.Reference{}, store.ErrNotFound
}

package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/og-inframan/rak/api/internal/store"
)

// memStore is store.Store in memory: the evals' own, so a run needs no
// database and touches none of RAK's customers. It keeps the interface's
// rules (one build of a project at a time, a claim's lease, a spec accepted
// once), since the orchestrator relies on them.
type memStore struct {
	mu    sync.Mutex
	now   func() time.Time
	seq   int64
	users map[string]store.User
	// sessions by the hash of their secret.
	sessions      map[string]session
	projects      map[string]store.Project
	conversations map[string]store.Conversation
	messages      []store.Message
	specs         map[string]store.Spec
	changes       map[string]store.ChangeRequest
	builds        map[string]store.Build
	leases        map[string]lease
	events        []store.BuildEvent
}

type session struct {
	userID  string
	expires time.Time
}

type lease struct {
	worker string
	until  time.Time
	length time.Duration
}

var _ store.Store = (*memStore)(nil)

func newMemStore() *memStore {
	return &memStore{
		now:           time.Now,
		users:         map[string]store.User{},
		sessions:      map[string]session{},
		projects:      map[string]store.Project{},
		conversations: map[string]store.Conversation{},
		specs:         map[string]store.Spec{},
		changes:       map[string]store.ChangeRequest{},
		builds:        map[string]store.Build{},
		leases:        map[string]lease{},
	}
}

func (s *memStore) id(prefix string) string {
	s.seq++
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return fmt.Sprintf("%s-%04d-%s", prefix, s.seq, hex.EncodeToString(b))
}

func hashOf(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// Users and sessions.

func (s *memStore) UpsertGoogleUser(_ context.Context, email, name, googleSub string) (store.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, u := range s.users {
		if u.GoogleSub == googleSub {
			u.Email, u.Name = strings.ToLower(email), name
			s.users[id] = u
			return u, nil
		}
	}
	u := store.User{ID: s.id("user"), Email: strings.ToLower(email), Name: name, GoogleSub: googleSub, CreatedAt: s.now()}
	s.users[u.ID] = u
	return u, nil
}

func (s *memStore) User(_ context.Context, id string) (store.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.users[id]
	if !ok {
		return store.User{}, store.ErrNotFound
	}
	return u, nil
}

func (s *memStore) CreateSession(_ context.Context, userID string, ttl time.Duration) (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	secret := hex.EncodeToString(b)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessions[hashOf(secret)] = session{userID: userID, expires: s.now().Add(ttl)}
	return secret, nil
}

func (s *memStore) UserBySession(_ context.Context, secret string) (store.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.sessions[hashOf(secret)]
	if !ok || !s.now().Before(sess.expires) {
		return store.User{}, store.ErrNotFound
	}
	u, ok := s.users[sess.userID]
	if !ok {
		return store.User{}, store.ErrNotFound
	}
	return u, nil
}

func (s *memStore) DeleteSession(_ context.Context, secret string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sessions, hashOf(secret))
	return nil
}

// Projects.

var notSlug = regexp.MustCompile(`[^a-z0-9]+`)

// slugOf is a name as an application's name: lower-case letters, digits and
// hyphens, at most 40 characters.
func slugOf(name string) string {
	slug := strings.Trim(notSlug.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if len(slug) > 40 {
		slug = strings.TrimRight(slug[:40], "-")
	}
	if slug == "" || slug[0] < 'a' || slug[0] > 'z' {
		slug = "app-" + slug
	}
	return strings.TrimRight(slug, "-")
}

func (s *memStore) CreateProject(_ context.Context, userID, name string) (store.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	taken := map[string]bool{}
	for _, p := range s.projects {
		taken[p.Slug] = true
	}
	base := slugOf(name)
	slug := base
	for n := 2; taken[slug]; n++ {
		slug = fmt.Sprintf("%s-%d", base, n)
	}
	now := s.now()
	p := store.Project{ID: s.id("project"), UserID: userID, Name: name, Slug: slug, Status: store.ProjectChatting, CreatedAt: now, UpdatedAt: now}
	s.projects[p.ID] = p
	return p, nil
}

func (s *memStore) Project(_ context.Context, id string) (store.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.projects[id]
	if !ok {
		return store.Project{}, store.ErrNotFound
	}
	return p, nil
}

func (s *memStore) ProjectsOf(_ context.Context, userID string) ([]store.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []store.Project
	for _, p := range s.projects {
		if p.UserID == userID {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
}

func (s *memStore) UpdateProject(_ context.Context, p store.Project) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, ok := s.projects[p.ID]
	if !ok {
		return store.ErrNotFound
	}
	old.Status, old.RepoFullName, old.AppID, old.BuilderServiceID = p.Status, p.RepoFullName, p.AppID, p.BuilderServiceID
	old.LiveURL, old.Error, old.UpdatedAt = p.LiveURL, p.Error, s.now()
	s.projects[p.ID] = old
	return nil
}

// Conversations and messages.

func (s *memStore) AddConversation(_ context.Context, projectID, conversationID string) (store.Conversation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.projects[projectID]; !ok {
		return store.Conversation{}, store.ErrNotFound
	}
	if _, ok := s.conversations[conversationID]; ok {
		return store.Conversation{}, store.ErrConflict
	}
	c := store.Conversation{ID: conversationID, ProjectID: projectID, CreatedAt: s.now()}
	s.conversations[c.ID] = c
	return c, nil
}

func (s *memStore) CurrentConversation(_ context.Context, projectID string) (store.Conversation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var best *store.Conversation
	for _, c := range s.conversations {
		if c.ProjectID == projectID && c.EndedAt == nil && (best == nil || c.CreatedAt.After(best.CreatedAt)) {
			c := c
			best = &c
		}
	}
	if best == nil {
		return store.Conversation{}, store.ErrNotFound
	}
	return *best, nil
}

func (s *memStore) EndConversation(_ context.Context, conversationID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.conversations[conversationID]
	if !ok {
		return store.ErrNotFound
	}
	if c.EndedAt == nil {
		t := s.now()
		c.EndedAt = &t
		s.conversations[c.ID] = c
	}
	return nil
}

func (s *memStore) ProjectOfConversation(_ context.Context, conversationID string) (store.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.conversations[conversationID]
	if !ok {
		return store.Project{}, store.ErrNotFound
	}
	p, ok := s.projects[c.ProjectID]
	if !ok {
		return store.Project{}, store.ErrNotFound
	}
	return p, nil
}

func (s *memStore) AddMessage(_ context.Context, m store.Message) (store.Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	m.ID = s.seq
	m.CreatedAt = s.now()
	s.messages = append(s.messages, m)
	return m, nil
}

// Messages are the project's, oldest first; limit n is its newest n.
func (s *memStore) Messages(_ context.Context, projectID string, limit int) ([]store.Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []store.Message
	for _, m := range s.messages {
		if m.ProjectID == projectID {
			out = append(out, m)
		}
	}
	if limit > 0 && len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out, nil
}

// Specs.

func (s *memStore) ProposeSpec(_ context.Context, projectID, title, summary, markdown string) (store.Spec, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.projects[projectID]
	if !ok {
		return store.Spec{}, store.ErrNotFound
	}
	version := 1
	for id, sp := range s.specs {
		if sp.ProjectID != projectID {
			continue
		}
		if sp.Version >= version {
			version = sp.Version + 1
		}
		if sp.Status == store.SpecProposed {
			sp.Status = store.SpecSuperseded
			s.specs[id] = sp
		}
	}
	sp := store.Spec{ID: s.id("spec"), ProjectID: projectID, Version: version, Title: title, Summary: summary,
		Markdown: markdown, Status: store.SpecProposed, CreatedAt: s.now()}
	s.specs[sp.ID] = sp
	if p.Status == store.ProjectChatting {
		p.Status, p.UpdatedAt = store.ProjectSpecProposed, s.now()
		s.projects[p.ID] = p
	}
	return sp, nil
}

func (s *memStore) Spec(_ context.Context, id string) (store.Spec, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sp, ok := s.specs[id]
	if !ok {
		return store.Spec{}, store.ErrNotFound
	}
	return sp, nil
}

func (s *memStore) LatestSpec(_ context.Context, projectID string) (store.Spec, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.latestSpec(projectID)
}

func (s *memStore) latestSpec(projectID string) (store.Spec, error) {
	var best *store.Spec
	for _, sp := range s.specs {
		if sp.ProjectID == projectID && (best == nil || sp.Version > best.Version) {
			sp := sp
			best = &sp
		}
	}
	if best == nil {
		return store.Spec{}, store.ErrNotFound
	}
	return *best, nil
}

func (s *memStore) AcceptSpec(_ context.Context, id string) (store.Spec, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sp, ok := s.specs[id]
	if !ok {
		return store.Spec{}, store.ErrNotFound
	}
	latest, err := s.latestSpec(sp.ProjectID)
	if err != nil || latest.ID != sp.ID || sp.Status != store.SpecProposed {
		return store.Spec{}, store.ErrConflict
	}
	sp.Status = store.SpecAccepted
	s.specs[id] = sp
	return sp, nil
}

// Change requests.

func (s *memStore) ProposeChange(_ context.Context, projectID, description string) (store.ChangeRequest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.projects[projectID]; !ok {
		return store.ChangeRequest{}, store.ErrNotFound
	}
	for id, c := range s.changes {
		if c.ProjectID == projectID && c.Status == store.ChangeProposed {
			c.Status = store.ChangeSuperseded
			s.changes[id] = c
		}
	}
	c := store.ChangeRequest{ID: s.id("change"), ProjectID: projectID, Description: description, Status: store.ChangeProposed, CreatedAt: s.now()}
	s.changes[c.ID] = c
	return c, nil
}

func (s *memStore) Change(_ context.Context, id string) (store.ChangeRequest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.changes[id]
	if !ok {
		return store.ChangeRequest{}, store.ErrNotFound
	}
	return c, nil
}

func (s *memStore) LatestChange(_ context.Context, projectID string) (store.ChangeRequest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.latestChange(projectID)
}

func (s *memStore) latestChange(projectID string) (store.ChangeRequest, error) {
	var best *store.ChangeRequest
	for _, c := range s.changes {
		if c.ProjectID == projectID && (best == nil || c.CreatedAt.After(best.CreatedAt) ||
			(c.CreatedAt.Equal(best.CreatedAt) && c.ID > best.ID)) {
			c := c
			best = &c
		}
	}
	if best == nil {
		return store.ChangeRequest{}, store.ErrNotFound
	}
	return *best, nil
}

func (s *memStore) AcceptChange(_ context.Context, id string) (store.ChangeRequest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.changes[id]
	if !ok {
		return store.ChangeRequest{}, store.ErrNotFound
	}
	latest, err := s.latestChange(c.ProjectID)
	if err != nil || latest.ID != c.ID || c.Status != store.ChangeProposed {
		return store.ChangeRequest{}, store.ErrConflict
	}
	c.Status = store.ChangeAccepted
	s.changes[id] = c
	return c, nil
}

func (s *memStore) MarkChangeDone(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.changes[id]
	if !ok {
		return store.ErrNotFound
	}
	c.Status = store.ChangeDone
	s.changes[id] = c
	return nil
}

// Builds.

func active(b store.Build) bool {
	return b.Status == store.BuildQueued || b.Status == store.BuildRunning
}

func (s *memStore) CreateBuild(_ context.Context, b store.Build) (store.Build, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.projects[b.ProjectID]; !ok {
		return store.Build{}, store.ErrNotFound
	}
	for _, other := range s.builds {
		if other.ProjectID == b.ProjectID && active(other) {
			return store.Build{}, store.ErrConflict
		}
	}
	now := s.now()
	b.ID, b.CreatedAt, b.UpdatedAt = s.id("build"), now, now
	if b.Status == "" {
		b.Status = store.BuildQueued
	}
	if b.Stage == "" {
		b.Stage = store.StageRepo
	}
	if b.Attempt == 0 {
		b.Attempt = 1
	}
	s.builds[b.ID] = b
	return b, nil
}

func (s *memStore) Build(_ context.Context, id string) (store.Build, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.builds[id]
	if !ok {
		return store.Build{}, store.ErrNotFound
	}
	return b, nil
}

// BuildsOf are the project's builds, newest first.
func (s *memStore) BuildsOf(_ context.Context, projectID string) ([]store.Build, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []store.Build
	for _, b := range s.builds {
		if b.ProjectID == projectID {
			out = append(out, b)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].ID > out[j].ID
	})
	return out, nil
}

func (s *memStore) ActiveBuild(_ context.Context, projectID string) (store.Build, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, b := range s.builds {
		if b.ProjectID == projectID && active(b) {
			return b, nil
		}
	}
	return store.Build{}, store.ErrNotFound
}

func (s *memStore) ClaimBuild(_ context.Context, worker string, length time.Duration) (store.Build, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	var best *store.Build
	for _, b := range s.builds {
		claimable := b.Status == store.BuildQueued || (b.Status == store.BuildRunning && !now.Before(s.leases[b.ID].until))
		if claimable && (best == nil || b.CreatedAt.Before(best.CreatedAt) || (b.CreatedAt.Equal(best.CreatedAt) && b.ID < best.ID)) {
			b := b
			best = &b
		}
	}
	if best == nil {
		return store.Build{}, false, nil
	}
	b := *best
	b.Status, b.UpdatedAt = store.BuildRunning, now
	if b.StartedAt == nil {
		b.StartedAt = &now
	}
	s.builds[b.ID] = b
	s.leases[b.ID] = lease{worker: worker, until: now.Add(length), length: length}
	return b, true, nil
}

func (s *memStore) UpdateBuild(_ context.Context, b store.Build) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, ok := s.builds[b.ID]
	if !ok {
		return store.ErrNotFound
	}
	b.ProjectID, b.Kind, b.CreatedAt = old.ProjectID, old.Kind, old.CreatedAt
	b.UpdatedAt = s.now()
	s.builds[b.ID] = b
	if l, ok := s.leases[b.ID]; ok {
		l.until = b.UpdatedAt.Add(l.length)
		s.leases[b.ID] = l
	}
	return nil
}

func (s *memStore) AddBuildEvent(_ context.Context, buildID string, stage store.BuildStage, message string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.builds[buildID]; !ok {
		return store.ErrNotFound
	}
	s.seq++
	s.events = append(s.events, store.BuildEvent{ID: s.seq, BuildID: buildID, At: s.now(), Stage: stage, Message: message})
	return nil
}

func (s *memStore) BuildEvents(_ context.Context, buildID string, afterID int64) ([]store.BuildEvent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []store.BuildEvent
	for _, e := range s.events {
		if e.BuildID == buildID && e.ID > afterID {
			out = append(out, e)
		}
	}
	return out, nil
}

// FinishBuildAndQueue ends finished and queues next in one step, as the
// Postgres store's transaction does.
func (s *memStore) FinishBuildAndQueue(_ context.Context, finished store.Build, next store.Build) (store.Build, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if finished.Status != store.BuildSucceeded && finished.Status != store.BuildFailed {
		return store.Build{}, fmt.Errorf("memstore: build %s has not ended (%s)", finished.ID, finished.Status)
	}
	old, ok := s.builds[finished.ID]
	if !ok {
		return store.Build{}, store.ErrNotFound
	}
	if next.ProjectID == "" {
		next.ProjectID = old.ProjectID
	}
	if next.ProjectID != old.ProjectID {
		return store.Build{}, fmt.Errorf("memstore: the next build names another project")
	}
	for id, other := range s.builds {
		if id != finished.ID && other.ProjectID == next.ProjectID && active(other) {
			return store.Build{}, store.ErrConflict
		}
	}
	now := s.now()
	finished.ProjectID, finished.Kind, finished.CreatedAt, finished.UpdatedAt = old.ProjectID, old.Kind, old.CreatedAt, now
	s.builds[finished.ID] = finished
	delete(s.leases, finished.ID)
	next.ID, next.CreatedAt, next.UpdatedAt = s.id("build"), now, now
	if next.Status == "" {
		next.Status = store.BuildQueued
	}
	if next.Stage == "" {
		next.Stage = store.StageRepo
	}
	if next.Attempt == 0 {
		next.Attempt = 1
	}
	s.builds[next.ID] = next
	return next, nil
}

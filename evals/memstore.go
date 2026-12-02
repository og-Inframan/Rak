package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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

	// noticeKeys is the message each notice's key was kept as, by project
	// and key (memstore_notices.go).
	noticeKeys map[[2]string]int64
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

// RenameProjectSlug is Postgres's: the name written and the slug made from
// it while the project has no repository, as Postgres makes one (a random
// suffix: an eval's repository and applications are named so, and must not
// meet an earlier run's, which CreateProject's run stamp kept apart); the
// slug kept where it is of the name already; ErrConflict once it has one.
func (s *memStore) RenameProjectSlug(_ context.Context, projectID, name string) (store.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	name = strings.Join(strings.Fields(name), " ")
	if name == "" {
		return store.Project{}, fmt.Errorf("memstore: a project needs a name")
	}
	p, ok := s.projects[projectID]
	if !ok {
		return store.Project{}, store.ErrNotFound
	}
	if p.RepoFullName != "" {
		return store.Project{}, fmt.Errorf("%w: the project has its repository, %s, and keeps its slug", store.ErrConflict, p.RepoFullName)
	}
	if base := store.SlugBase(name); !store.SlugHasBase(p.Slug, base) {
		taken := map[string]bool{}
		for _, o := range s.projects {
			if o.ID != p.ID {
				taken[o.Slug] = true
			}
		}
		slug := store.NewSlug(base)
		for taken[slug] {
			slug = store.NewSlug(base)
		}
		p.Slug = slug
	}
	p.Name, p.UpdatedAt = name, s.now()
	s.projects[p.ID] = p
	return p, nil
}

func (s *memStore) UpdateProject(_ context.Context, p store.Project) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, ok := s.projects[p.ID]
	if !ok {
		return store.ErrNotFound
	}
	old.Status, old.RepoFullName, old.AppID, old.BuilderAppID, old.BuilderServiceID = p.Status, p.RepoFullName, p.AppID, p.BuilderAppID, p.BuilderServiceID
	old.StepsServiceID = p.StepsServiceID
	old.LiveURL, old.Error, old.UpdatedAt = p.LiveURL, p.Error, s.now()
	s.projects[p.ID] = old
	return nil
}

// SetProjectBackend writes the project's backend alone.
func (s *memStore) SetProjectBackend(_ context.Context, projectID string, b store.Backend) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !b.Valid() {
		return fmt.Errorf("memstore: %q is no backend", b)
	}
	p, ok := s.projects[projectID]
	if !ok {
		return store.ErrNotFound
	}
	p.Backend, p.UpdatedAt = b, s.now()
	s.projects[projectID] = p
	return nil
}

// SetSpecApps sets the apps of the project's newest spec, proposed; they
// are merged into the project's as the spec is accepted (mergeApps).
func (s *memStore) SetSpecApps(_ context.Context, specID string, apps []store.App) (store.Spec, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sp, err := s.newestProposed(specID)
	if err != nil {
		return store.Spec{}, err
	}
	sp.Apps = append([]store.App{}, apps...)
	s.specs[specID] = sp
	return sp, nil
}

// SetProjectAppURLs sets the addresses of the project's apps named in urls.
func (s *memStore) SetProjectAppURLs(_ context.Context, projectID string, urls map[string]string) (store.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.projects[projectID]
	if !ok {
		return store.Project{}, store.ErrNotFound
	}
	apps := append([]store.App{}, p.Apps...)
	for i := range apps {
		if u, ok := urls[apps[i].Name]; ok {
			apps[i].URL = u
		}
	}
	p.Apps, p.UpdatedAt = apps, s.now()
	s.projects[projectID] = p
	return p, nil
}

// ProjectBySlug is the project of a slug.
func (s *memStore) ProjectBySlug(_ context.Context, slug string) (store.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.projects {
		if p.Slug == slug && slug != "" {
			return p, nil
		}
	}
	return store.Project{}, store.ErrNotFound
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
	if m.Kind == "" {
		m.Kind = store.KindText
	}
	if m.Kind == store.KindDesign {
		var d store.DesignCard
		if err := json.Unmarshal(m.Data, &d); err != nil {
			return store.Message{}, fmt.Errorf("memstore: a design card's data: %w", err)
		}
		d.HasHTML = d.HTML != ""
		m.Data, _ = json.Marshal(d)
	}
	s.seq++
	m.ID = s.seq
	m.CreatedAt = s.now()
	s.messages = append(s.messages, m)
	return withoutHTML(m), nil
}

// withoutHTML is the message as every read but DesignHTML gives it: a
// design's HTML left out.
func withoutHTML(m store.Message) store.Message {
	if m.Kind != store.KindDesign {
		return m
	}
	var d store.DesignCard
	if json.Unmarshal(m.Data, &d) != nil {
		return m
	}
	d.HTML = ""
	m.Data, _ = json.Marshal(d)
	return m
}

// Messages are the project's, oldest first; limit n is its newest n.
func (s *memStore) Messages(_ context.Context, projectID string, limit int) ([]store.Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []store.Message
	for _, m := range s.messages {
		if m.ProjectID == projectID {
			out = append(out, withoutHTML(m))
		}
	}
	if limit > 0 && len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out, nil
}

func (s *memStore) message(projectID string, id int64) (store.Message, bool) {
	for _, m := range s.messages {
		if m.ID == id && m.ProjectID == projectID {
			return m, true
		}
	}
	return store.Message{}, false
}

func (s *memStore) MessageByID(_ context.Context, projectID string, id int64) (store.Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.message(projectID, id)
	if !ok {
		return store.Message{}, store.ErrNotFound
	}
	return withoutHTML(m), nil
}

func (s *memStore) DesignHTML(_ context.Context, projectID string, messageID int64) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.message(projectID, messageID)
	if !ok || m.Kind != store.KindDesign {
		return "", store.ErrNotFound
	}
	var d store.DesignCard
	if err := json.Unmarshal(m.Data, &d); err != nil {
		return "", err
	}
	return d.HTML, nil
}

// Specs.

func (s *memStore) ProposeSpec(_ context.Context, projectID string, kind store.SpecKind, title, summary, markdown string, steps []store.Step) (store.Spec, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.projects[projectID]
	if !ok {
		return store.Spec{}, store.ErrNotFound
	}
	if kind = kind.OrDefault(); !kind.Valid() {
		return store.Spec{}, fmt.Errorf("%q is no kind of spec", kind)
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
	sp := store.Spec{ID: s.id("spec"), ProjectID: projectID, Version: version, Kind: kind, Title: title, Summary: summary,
		Markdown: markdown, Steps: append([]store.Step(nil), steps...), Status: store.SpecProposed, CreatedAt: s.now()}
	s.specs[sp.ID] = sp
	if p.Status == store.ProjectChatting || p.Status == store.ProjectFailed {
		if p.Status == store.ProjectFailed {
			p.Error = ""
		}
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
	sp, err := s.latestSpec(projectID)
	return withoutDesignHTML(sp), err
}

// withoutDesignHTML is the spec as every read but Spec gives it.
func withoutDesignHTML(sp store.Spec) store.Spec {
	if sp.Design != nil {
		d := *sp.Design
		d.HTML = ""
		sp.Design = &d
	}
	return sp
}

// newestProposed is the spec, where it is its project's newest and
// proposed; ErrConflict otherwise.
func (s *memStore) newestProposed(specID string) (store.Spec, error) {
	sp, ok := s.specs[specID]
	if !ok {
		return store.Spec{}, store.ErrNotFound
	}
	latest, err := s.latestSpec(sp.ProjectID)
	if err != nil || latest.ID != sp.ID || sp.Status != store.SpecProposed {
		return store.Spec{}, store.ErrConflict
	}
	return sp, nil
}

func (s *memStore) ChooseSpecPalette(_ context.Context, specID string, p store.Palette) (store.Spec, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sp, err := s.newestProposed(specID)
	if err != nil {
		return store.Spec{}, err
	}
	chosen := p
	sp.Palette = &chosen
	s.specs[sp.ID] = sp
	return sp, nil
}

func (s *memStore) SetSpecLogos(_ context.Context, specID string, logos []store.AppLogo) (store.Spec, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sp, err := s.newestProposed(specID)
	if err != nil {
		return store.Spec{}, err
	}
	sp.Logos = append([]store.AppLogo{}, logos...)
	s.specs[sp.ID] = sp
	return sp, nil
}

// QueueDesignBuild accepts the spec with the design, puts the project
// building, and gives the project's background build the spec, or queues a
// first build where there is none; ErrConflict where another build is
// active.
func (s *memStore) QueueDesignBuild(_ context.Context, specID string, d store.ChosenDesign) (store.Spec, store.Build, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sp, err := s.newestProposed(specID)
	if err != nil {
		return store.Spec{}, store.Build{}, err
	}
	if d.MessageID != 0 {
		m, ok := s.message(sp.ProjectID, d.MessageID)
		if !ok || m.Kind != store.KindDesign {
			return store.Spec{}, store.Build{}, store.ErrNotFound
		}
		var card store.DesignCard
		if err := json.Unmarshal(m.Data, &card); err != nil {
			return store.Spec{}, store.Build{}, err
		}
		if d.Name == "" {
			d.Name = card.Name
		}
		if d.Idea == "" {
			d.Idea = card.Idea
		}
		if d.Palette == (store.Palette{}) {
			d.Palette = card.Palette
		}
		if d.HTML == "" {
			d.HTML = card.HTML
		}
	}
	d.HasHTML = d.HTML != ""
	var bg *store.Build
	for _, b := range s.builds {
		if b.ProjectID != sp.ProjectID || !active(b) {
			continue
		}
		if b.Kind != store.BuildInitial || b.SpecID != "" {
			return store.Spec{}, store.Build{}, store.ErrConflict
		}
		b := b
		bg = &b
	}
	var out store.Build
	if bg != nil {
		bg.SpecID, bg.NotBefore, bg.UpdatedAt = sp.ID, nil, s.now()
		s.builds[bg.ID] = *bg
		out = *bg
	} else {
		if out, err = s.insertBuild(store.Build{ProjectID: sp.ProjectID, Kind: store.BuildInitial, SpecID: sp.ID, Step: 1}); err != nil {
			return store.Spec{}, store.Build{}, err
		}
	}
	chosen := d
	sp.Design, sp.Status = &chosen, store.SpecAccepted
	s.specs[sp.ID] = sp
	s.mergeApps(sp.ProjectID, sp.Apps)
	if p, ok := s.projects[sp.ProjectID]; ok {
		p.Status, p.Error, p.UpdatedAt = store.ProjectBuilding, "", s.now()
		s.projects[p.ID] = p
	}
	return withoutDesignHTML(sp), out, nil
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
	s.mergeApps(sp.ProjectID, sp.Apps)
	return sp, nil
}

// mergeApps merges more into the project's apps, as accepting a spec or a
// change does (store.MergeApps); under the lock.
func (s *memStore) mergeApps(projectID string, more []store.App) {
	if len(more) == 0 {
		return
	}
	if p, ok := s.projects[projectID]; ok {
		p.Apps = store.MergeApps(p.Apps, more)
		s.projects[projectID] = p
	}
}

// Change requests: each a plan of steps, read with its progress
// (store/change_plans.go).

// read is c with its progress, from its builds; under the lock.
func (s *memStore) read(c store.ChangeRequest) store.ChangeRequest {
	var bs []store.Build
	for _, b := range s.builds {
		if b.ChangeID == c.ID || b.TaskChangeID == c.ID {
			bs = append(bs, b)
		}
	}
	c.Steps = append([]store.ChangeStep(nil), c.Steps...)
	c.Progress, c.StepNow = store.ChangeProgress(c, bs)
	return c
}

func (s *memStore) ProposeChange(ctx context.Context, projectID, description string) (store.ChangeRequest, error) {
	return s.ProposeChangePlan(ctx, projectID, store.ChangePlan{Description: description})
}

func (s *memStore) ProposeChangePlan(_ context.Context, projectID string, plan store.ChangePlan) (store.ChangeRequest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.projects[projectID]; !ok {
		return store.ChangeRequest{}, store.ErrNotFound
	}
	plan = plan.Clean()
	if why := plan.Problem(); why != "" {
		return store.ChangeRequest{}, fmt.Errorf("memstore: %s", why)
	}
	for id, c := range s.changes {
		if c.ProjectID == projectID && c.Status == store.ChangeProposed {
			c.Status = store.ChangeSuperseded
			s.changes[id] = c
		}
	}
	steps := plan.Steps
	if len(steps) == 0 {
		steps = []store.ChangeStep{{Description: plan.Description}}
	}
	c := store.ChangeRequest{ID: s.id("change"), ProjectID: projectID, Title: plan.Title, Description: plan.Description,
		Steps: steps, Amends: plan.Amends, Status: store.ChangeProposed, CreatedAt: s.now()}
	s.changes[c.ID] = c
	return s.read(c), nil
}

func (s *memStore) Change(_ context.Context, id string) (store.ChangeRequest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.changes[id]
	if !ok {
		return store.ChangeRequest{}, store.ErrNotFound
	}
	return s.read(c), nil
}

func (s *memStore) LatestChange(_ context.Context, projectID string) (store.ChangeRequest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.latestChange(projectID)
	if err != nil {
		return c, err
	}
	return s.read(c), nil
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

func (s *memStore) ChangesOf(_ context.Context, projectID string) ([]store.ChangeRequest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []store.ChangeRequest{}
	for _, c := range s.changes {
		if c.ProjectID == projectID && c.Amends == "" &&
			(c.Status == store.ChangeAccepted || c.Status == store.ChangeDone || c.Status == store.ChangeFailed) {
			out = append(out, s.read(c))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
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
	if c.Amends != "" {
		if plan, ok := s.changes[c.Amends]; ok && (plan.Status == store.ChangeAccepted || plan.Status == store.ChangeFailed) {
			read := s.read(plan)
			steps, from, why := store.AmendedSteps(read, read.Progress, c)
			if why != "" {
				return store.ChangeRequest{}, fmt.Errorf("%w: %s", store.ErrPlanTooLong, why)
			}
			at := s.now()
			plan.Steps, plan.Status, plan.Replaced = steps, store.ChangeAccepted, store.Replaced{From: from, At: &at}
			s.changes[plan.ID] = plan
			c.Status, c.AcceptedAt = store.ChangeDone, &at
			s.changes[id] = c
			s.mergeApps(c.ProjectID, c.Apps)
			return s.read(plan), nil
		}
		c.Amends = ""
	}
	at := s.now()
	c.Status, c.AcceptedAt = store.ChangeAccepted, &at
	s.changes[id] = c
	s.mergeApps(c.ProjectID, c.Apps)
	return s.read(c), nil
}

func (s *memStore) MarkChangeDone(_ context.Context, id string) error {
	return s.markChange(id, store.ChangeDone)
}

func (s *memStore) MarkChangeFailed(_ context.Context, id string) error {
	return s.markChange(id, store.ChangeFailed)
}

func (s *memStore) markChange(id string, to store.ChangeStatus) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.changes[id]
	if !ok {
		return store.ErrNotFound
	}
	switch c.Status {
	case store.ChangeAccepted:
		c.Status = to
		s.changes[id] = c
	case to:
	default:
		return fmt.Errorf("%w: the change request is %s, not accepted", store.ErrConflict, c.Status)
	}
	return nil
}

func (s *memStore) NextAcceptedChange(_ context.Context, projectID string) (store.ChangeRequest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c, ok := s.nextAcceptedChange(projectID); ok {
		return s.read(c), nil
	}
	return store.ChangeRequest{}, store.ErrNotFound
}

// nextAcceptedChange is the project's oldest change accepted and not done
// that no build has been made for, and no steps build holds as its task
// (one queued or running, or one that failed at it), while no other plan of
// the project is being built.
func (s *memStore) nextAcceptedChange(projectID string) (store.ChangeRequest, bool) {
	var best *store.ChangeRequest
	for _, c := range s.changes {
		if c.ProjectID != projectID || c.Status != store.ChangeAccepted {
			continue
		}
		built := false
		for _, b := range s.builds {
			built = built || b.ChangeID == c.ID || (b.TaskChangeID == c.ID && (active(b) || b.Status == store.BuildFailed))
		}
		if built {
			return store.ChangeRequest{}, false
		}
		if best == nil || c.CreatedAt.Before(best.CreatedAt) || (c.CreatedAt.Equal(best.CreatedAt) && c.ID < best.ID) {
			c := c
			best = &c
		}
	}
	if best == nil {
		return store.ChangeRequest{}, false
	}
	return *best, true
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
	if s.otherActive(b.ProjectID, "") {
		return store.Build{}, store.ErrConflict
	}
	return s.insertBuild(b)
}

// otherActive says the project has a build queued or running but except.
func (s *memStore) otherActive(projectID, except string) bool {
	for id, b := range s.builds {
		if id != except && b.ProjectID == projectID && active(b) {
			return true
		}
	}
	return false
}

// checkBuild is the store's rules of a new build, and its defaults: an
// initial build builds step 1, a step build step 2 or later, a change no
// step; queued at the repo stage on attempt 1 unless it says otherwise.
func checkBuild(b *store.Build) error {
	switch b.Kind {
	case store.BuildInitial, store.BuildStep, store.BuildChange, store.BuildFix, store.BuildSteps:
	default:
		return fmt.Errorf("memstore: %q is no build kind", b.Kind)
	}
	if b.Kind == store.BuildInitial && b.Step == 0 {
		b.Step = 1
	}
	switch {
	case b.Step < 0,
		b.Kind == store.BuildInitial && b.Step != 1,
		b.Kind == store.BuildStep && b.Step < 2,
		b.Kind == store.BuildSteps && b.Step < 2,
		b.Kind == store.BuildChange && b.Step != 0:
		return fmt.Errorf("memstore: a %s build does not build step %d", b.Kind, b.Step)
	}
	if b.Kind == store.BuildChange && b.ChangeStep == 0 && b.ChangeID != "" {
		b.ChangeStep = 1
	}
	if b.Kind == store.BuildSteps {
		// A steps build begins at its first step, its run's first task.
		if b.FirstStep == 0 {
			b.FirstStep = b.Step
		}
		if b.Task == "" {
			b.Task = store.TaskStep
		}
		if b.TaskSeq == 0 {
			b.TaskSeq = 1
		}
	} else if b.Task != "" {
		return fmt.Errorf("memstore: a %s build has no task", b.Kind)
	}
	if b.Status == "" {
		b.Status = store.BuildQueued
	}
	if b.Stage == "" {
		b.Stage = store.StageRepo
	}
	if b.Attempt <= 0 {
		b.Attempt = 1
	}
	return nil
}

func (s *memStore) insertBuild(b store.Build) (store.Build, error) {
	if err := checkBuild(&b); err != nil {
		return store.Build{}, err
	}
	now := s.now()
	b.ID, b.CreatedAt, b.UpdatedAt = s.id("build"), now, now
	s.builds[b.ID] = b
	return b, nil
}

// PrewarmBuild queues the project's background build (initial, step 1, no
// spec) where it has no build active and no repository yet.
func (s *memStore) PrewarmBuild(_ context.Context, projectID string) (store.Build, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.projects[projectID]
	if !ok {
		return store.Build{}, false, store.ErrNotFound
	}
	for _, b := range s.builds {
		if b.ProjectID == projectID && active(b) {
			return b, false, nil
		}
	}
	if p.RepoFullName != "" {
		return store.Build{}, false, nil
	}
	b, err := s.insertBuild(store.Build{ProjectID: projectID, Kind: store.BuildInitial, Step: 1})
	return b, err == nil, err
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

// BuildOfRun is the newest build whose run is runID.
func (s *memStore) BuildOfRun(_ context.Context, runID string) (store.Build, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var pick *store.Build
	for _, b := range s.builds {
		if runID != "" && b.RunID == runID && (pick == nil || b.CreatedAt.After(pick.CreatedAt)) {
			b := b
			pick = &b
		}
	}
	if pick == nil {
		return store.Build{}, store.ErrNotFound
	}
	return *pick, nil
}

// PublishTask keeps what the builder said it published for task seq, while
// that is the build's task.
func (s *memStore) PublishTask(_ context.Context, buildID string, seq, pr int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.builds[buildID]
	if !ok {
		return store.ErrNotFound
	}
	if seq <= 0 || pr <= 0 {
		return fmt.Errorf("memstore: a published task is a task's number and a pull request's")
	}
	if b.ReportSeq() == seq {
		b.PublishedPR, b.PublishedSeq, b.PublishedNone = pr, seq, ""
		s.builds[buildID] = b
	}
	return nil
}

// PublishNone keeps the builder's word that it changed nothing for task seq,
// and why, while that is the build's task.
func (s *memStore) PublishNone(_ context.Context, buildID string, seq int, why string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.builds[buildID]
	if !ok {
		return store.ErrNotFound
	}
	why = strings.TrimSpace(why)
	if seq <= 0 || why == "" {
		return fmt.Errorf("memstore: a report of nothing changed is a task's number and why")
	}
	if b.ReportSeq() == seq {
		b.PublishedPR, b.PublishedSeq, b.PublishedNone = 0, seq, why
		s.builds[buildID] = b
	}
	return nil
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
		waits := b.Status == store.BuildQueued && b.NotBefore != nil && now.Before(*b.NotBefore)
		claimable := (b.Status == store.BuildQueued && !waits) || (b.Status == store.BuildRunning && !now.Before(s.leases[b.ID].until))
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

// errGivenASpec is a background build cancelled by a holder that read it
// before QueueDesignBuild gave it a spec: it is not cancelled.
var errGivenASpec = fmt.Errorf("%w: the build was given a spec while it waited; read it again", store.ErrConflict)

// written is b as the store writes it over old: its identity kept, and a
// spec or change it has never taken away.
func (s *memStore) written(old, b store.Build) (store.Build, error) {
	if b.Status == store.BuildCancelled && b.SpecID == "" && old.SpecID != "" {
		return store.Build{}, errGivenASpec
	}
	b.ProjectID, b.Kind, b.CreatedAt, b.ChangeStep = old.ProjectID, old.Kind, old.CreatedAt, old.ChangeStep
	if b.Task != "" && b.Kind != store.BuildSteps {
		return store.Build{}, fmt.Errorf("memstore: a %s build has no task", b.Kind)
	}
	// What the builder said it published is the MCP server's to write.
	b.PublishedPR, b.PublishedSeq = old.PublishedPR, old.PublishedSeq
	if b.SpecID == "" {
		b.SpecID = old.SpecID
	}
	if b.ChangeID == "" {
		b.ChangeID = old.ChangeID
	}
	b.UpdatedAt = s.now()
	return b, nil
}

// UpdateBuild writes the build and renews its lease while it runs; one
// written queued (a wait handed back) or ended is let go of.
func (s *memStore) UpdateBuild(_ context.Context, b store.Build) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, ok := s.builds[b.ID]
	if !ok {
		return store.ErrNotFound
	}
	b, err := s.written(old, b)
	if err != nil {
		return err
	}
	s.builds[b.ID] = b
	if b.Status != store.BuildRunning {
		delete(s.leases, b.ID)
	} else if l, ok := s.leases[b.ID]; ok {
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
// Postgres store's transaction does: a next with no kind is nothing to
// queue, and a step or nothing gives way to a change accepted meanwhile that
// waits with no build. Another build of the project active is ErrConflict,
// and nothing is written.
func (s *memStore) FinishBuildAndQueue(_ context.Context, finished store.Build, next store.Build) (store.Build, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.finishBuild(finished, next, nil)
}

// finishBuild is FinishBuildAndQueue, and FinishBuildAndNotify with a notice
// (memstore_notices.go), under the lock.
func (s *memStore) finishBuild(finished store.Build, next store.Build, notice store.NoticeFunc) (store.Build, error) {
	switch finished.Status {
	case store.BuildSucceeded, store.BuildFailed, store.BuildCancelled:
	default:
		return store.Build{}, fmt.Errorf("memstore: build %s has not ended (%s)", finished.ID, finished.Status)
	}
	switch next.Kind {
	case "", store.BuildFix, store.BuildChange, store.BuildStep, store.BuildSteps:
	default:
		return store.Build{}, fmt.Errorf("memstore: the build queued after another is a fix, a change or a step, not %q", next.Kind)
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
	finished, err := s.written(old, finished)
	if err != nil {
		return store.Build{}, err
	}
	// The build is written first, as Postgres writes it in its transaction:
	// a change its end lets go of is free for the next build.
	s.builds[finished.ID] = finished
	if next.Kind == store.BuildStep || next.Kind == store.BuildSteps || next.Kind == "" {
		if c, ok := s.nextAcceptedChange(next.ProjectID); ok {
			next = store.Build{ProjectID: next.ProjectID, Kind: store.BuildChange, ChangeID: c.ID, ChangeStep: 1}
		}
	}
	if next.Kind != "" {
		if err := checkBuild(&next); err != nil {
			s.builds[finished.ID] = old
			return store.Build{}, err
		}
		if s.otherActive(next.ProjectID, finished.ID) {
			s.builds[finished.ID] = old
			return store.Build{}, store.ErrConflict
		}
	}
	was, held := s.leases[finished.ID]
	delete(s.leases, finished.ID)
	var made store.Build
	if next.Kind != "" {
		if made, err = s.insertBuild(next); err != nil {
			s.builds[finished.ID] = old
			if held {
				s.leases[finished.ID] = was
			}
			return store.Build{}, err
		}
	}
	if err := s.keepNoticeOf(finished.ProjectID, made, notice); err != nil {
		// One step: nothing of it is kept.
		s.builds[finished.ID] = old
		if held {
			s.leases[finished.ID] = was
		}
		delete(s.builds, made.ID)
		return store.Build{}, err
	}
	return made, nil
}

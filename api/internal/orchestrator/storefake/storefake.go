// Package storefake is store.Store in memory, for the tests of the packages
// that use it: every method under one lock, the rules of the Store's contract
// kept (a second build of a project refused while one runs, ClaimBuild's
// lease), and a hook that fails a write, which is how a test makes a process
// crash between two steps.
package storefake

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/og-inframan/rak/api/internal/store"
)

// ErrInjected is the error a write fails with when Fail says so.
var ErrInjected = errors.New("storefake: injected failure")

// Store is store.Store in memory.
type Store struct {
	mu  sync.Mutex
	now func() time.Time

	// Fail is asked before every write (UpdateBuild, UpdateProject,
	// AddBuildEvent, CreateBuild, MarkChangeDone and the rest) with the
	// method's name; an error it answers is the write's, and nothing is
	// written.
	Fail func(method string) error

	users    map[string]store.User
	sessions map[string]string
	projects map[string]*store.Project
	convs    map[string]*store.Conversation
	messages []store.Message
	specs    map[string]*store.Spec
	changes  map[string]*store.ChangeRequest
	builds   map[string]*leased
	events   []store.BuildEvent
	activity []store.Activity
	seq      int64
	order    int64

	// noticeKeys is the message each notice's key was kept as, by project
	// and key (notices.go).
	noticeKeys map[[2]string]int64

	// billing is plans, credits, payments and test numbers (billing.go).
	billing *billing

	// notify is push subscriptions, presence and moments (notify.go).
	notify *notifyFake

	// previews is the Pro previews (previews.go).
	previews *previewFake

	// references are the repositories attached, oldest first
	// (references.go).
	references []store.Reference
	// images are the chat's images, oldest first (images.go).
	images []store.ChatImage

	// moves are the moves onto the engine and the projects' backends
	// (engine_migrations.go).
	moves *moveFake

	// versions are the projects' versions and their goings back
	// (versions.go).
	versions *versionFake

	// checks are the checks of what builds released, oldest first
	// (checks.go).
	checks []store.Check
	// investigations are the investigations of reported bugs, oldest first
	// (investigations.go).
	investigations []store.Investigation

	// walkthroughs are the projects' walkthroughs and their pictures
	// (walkthroughs.go).
	walkthroughs *walkthroughFake

	// runPRs are the builder runs' pull requests as last kept (run_prs.go).
	runPRs map[string]runPRs
}

type leased struct {
	b      store.Build
	worker string
	until  time.Time
	lease  time.Duration
	order  int64
}

// New is an empty store on the clock now (time.Now where nil).
func New(now func() time.Time) *Store {
	if now == nil {
		now = time.Now
	}
	return &Store{
		now: now, users: map[string]store.User{}, sessions: map[string]string{},
		projects: map[string]*store.Project{}, convs: map[string]*store.Conversation{},
		specs: map[string]*store.Spec{}, changes: map[string]*store.ChangeRequest{}, builds: map[string]*leased{},
	}
}

var _ store.Store = (*Store)(nil)

func newID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func (s *Store) fail(method string) error {
	if s.Fail != nil {
		return s.Fail(method)
	}
	return nil
}

func (s *Store) UpsertGoogleUser(_ context.Context, email, name, googleSub string) (store.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, u := range s.users {
		if u.GoogleSub == googleSub {
			u.Email, u.Name = email, name
			s.users[id] = u
			return u, nil
		}
	}
	u := store.User{ID: newID(), Email: email, Name: name, GoogleSub: googleSub, CreatedAt: s.now()}
	s.users[u.ID] = u
	return u, nil
}

func (s *Store) User(_ context.Context, id string) (store.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.users[id]
	if !ok {
		return store.User{}, store.ErrNotFound
	}
	return u, nil
}

func (s *Store) CreateSession(_ context.Context, userID string, _ time.Duration) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	secret := newID()
	s.sessions[secret] = userID
	return secret, nil
}

func (s *Store) UserBySession(ctx context.Context, secret string) (store.User, error) {
	s.mu.Lock()
	id, ok := s.sessions[secret]
	s.mu.Unlock()
	if !ok {
		return store.User{}, store.ErrNotFound
	}
	return s.User(ctx, id)
}

func (s *Store) DeleteSession(_ context.Context, secret string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sessions, secret)
	return nil
}

func slugOf(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		out = "app"
	}
	return out
}

func (s *Store) CreateProject(_ context.Context, userID, name string) (store.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	base := slugOf(name)
	slug := base
	for n := 2; ; n++ {
		taken := false
		for _, p := range s.projects {
			taken = taken || p.Slug == slug
		}
		if !taken {
			break
		}
		slug = base + "-" + itoa(n)
	}
	p := &store.Project{ID: newID(), UserID: userID, Name: name, Slug: slug, Status: store.ProjectChatting,
		Apps: []store.App{}, CreatedAt: s.now(), UpdatedAt: s.now()}
	s.projects[p.ID] = p
	return *p, nil
}

// slugHasBase says whether slug is one the fake makes of base: base, or
// base-N.
func slugHasBase(slug, base string) bool {
	if slug == base {
		return true
	}
	rest, ok := strings.CutPrefix(slug, base+"-")
	if !ok || rest == "" {
		return false
	}
	for _, r := range rest {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// RenameProjectSlug is Postgres's: the name written and the slug made from
// it while the project has no repository, the slug kept where it is of the
// name already, ErrConflict once it has one.
func (s *Store) RenameProjectSlug(_ context.Context, projectID, name string) (store.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("RenameProjectSlug"); err != nil {
		return store.Project{}, err
	}
	name = strings.Join(strings.Fields(name), " ")
	if name == "" {
		return store.Project{}, errors.New("storefake: a project needs a name")
	}
	p, ok := s.projects[projectID]
	if !ok {
		return store.Project{}, store.ErrNotFound
	}
	if p.RepoFullName != "" {
		return store.Project{}, fmt.Errorf("%w: the project has its repository, %s, and keeps its slug", store.ErrConflict, p.RepoFullName)
	}
	base := slugOf(name)
	if !slugHasBase(p.Slug, base) {
		slug := base
		for n := 2; ; n++ {
			taken := false
			for _, o := range s.projects {
				taken = taken || (o.ID != p.ID && o.Slug == slug)
			}
			if !taken {
				break
			}
			slug = base + "-" + itoa(n)
		}
		p.Slug = slug
	}
	p.Name, p.UpdatedAt = name, s.now()
	return *p, nil
}

func itoa(n int) string {
	if n < 10 {
		return string(rune('0' + n))
	}
	return itoa(n/10) + string(rune('0'+n%10))
}

func (s *Store) Project(_ context.Context, id string) (store.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.projects[id]
	if !ok {
		return store.Project{}, store.ErrNotFound
	}
	return *p, nil
}

func (s *Store) ProjectsOf(_ context.Context, userID string) ([]store.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []store.Project
	for _, p := range s.projects {
		if p.UserID == userID {
			out = append(out, *p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, nil
}

func (s *Store) UpdateProject(_ context.Context, p store.Project) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("UpdateProject"); err != nil {
		return err
	}
	have, ok := s.projects[p.ID]
	if !ok {
		return store.ErrNotFound
	}
	have.Status, have.RepoFullName, have.AppID, have.BuilderAppID, have.BuilderServiceID = p.Status, p.RepoFullName, p.AppID, p.BuilderAppID, p.BuilderServiceID
	have.StepsServiceID, have.AppliedShape = p.StepsServiceID, p.AppliedShape
	have.LiveURL, have.Error, have.UpdatedAt = p.LiveURL, p.Error, s.now()
	return nil
}

// SetProjectBackend writes the project's backend alone.
func (s *Store) SetProjectBackend(_ context.Context, projectID string, b store.Backend) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("SetProjectBackend"); err != nil {
		return err
	}
	if !b.Valid() {
		return fmt.Errorf("storefake: %q is no backend", b)
	}
	p, ok := s.projects[projectID]
	if !ok {
		return store.ErrNotFound
	}
	if p.Backend != b {
		p.Backend, p.UpdatedAt = b, s.now()
	}
	return nil
}

// ProjectBySlug is the project of a slug.
func (s *Store) ProjectBySlug(_ context.Context, slug string) (store.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.projects {
		if p.Slug == slug && slug != "" {
			return *p, nil
		}
	}
	return store.Project{}, store.ErrNotFound
}

func (s *Store) AddConversation(_ context.Context, projectID, conversationID string) (store.Conversation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.projects[projectID]; !ok {
		return store.Conversation{}, store.ErrNotFound
	}
	c := &store.Conversation{ID: conversationID, ProjectID: projectID, CreatedAt: s.now(), Planner: store.PlannerFull}
	s.convs[c.ID] = c
	return *c, nil
}

func (s *Store) CurrentConversation(_ context.Context, projectID string) (store.Conversation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var cur *store.Conversation
	for _, c := range s.convs {
		if c.ProjectID == projectID && c.EndedAt == nil && (cur == nil || c.CreatedAt.After(cur.CreatedAt)) {
			cur = c
		}
	}
	if cur == nil {
		return store.Conversation{}, store.ErrNotFound
	}
	return *cur, nil
}

func (s *Store) EndConversation(_ context.Context, conversationID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.convs[conversationID]
	if !ok {
		return store.ErrNotFound
	}
	t := s.now()
	c.EndedAt = &t
	return nil
}

func (s *Store) ProjectOfConversation(_ context.Context, conversationID string) (store.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.convs[conversationID]
	if !ok {
		return store.Project{}, store.ErrNotFound
	}
	p, ok := s.projects[c.ProjectID]
	if !ok {
		return store.Project{}, store.ErrNotFound
	}
	return *p, nil
}

func (s *Store) AddMessage(_ context.Context, m store.Message) (store.Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("AddMessage"); err != nil {
		return store.Message{}, err
	}
	if m.Kind == "" {
		m.Kind = store.KindText
	}
	if m.Kind == store.KindDesign {
		var d store.DesignCard
		if err := json.Unmarshal(m.Data, &d); err != nil {
			return store.Message{}, fmt.Errorf("storefake: a design card's data: %w", err)
		}
		d.HasHTML = d.HTML != ""
		m.Data, _ = json.Marshal(d)
	}
	s.seq++
	m.ID, m.CreatedAt = s.seq, s.now()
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

func (s *Store) Messages(_ context.Context, projectID string, limit int) ([]store.Message, error) {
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

func (s *Store) message(projectID string, id int64) (store.Message, bool) {
	for _, m := range s.messages {
		if m.ID == id && m.ProjectID == projectID {
			return m, true
		}
	}
	return store.Message{}, false
}

func (s *Store) MessageByID(_ context.Context, projectID string, id int64) (store.Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.message(projectID, id)
	if !ok {
		return store.Message{}, store.ErrNotFound
	}
	return withoutHTML(m), nil
}

func (s *Store) DesignHTML(_ context.Context, projectID string, messageID int64) (string, error) {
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

func (s *Store) ProposeSpec(_ context.Context, projectID string, kind store.SpecKind, title, summary, markdown string, steps []store.Step) (store.Spec, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("ProposeSpec"); err != nil {
		return store.Spec{}, err
	}
	p, ok := s.projects[projectID]
	if !ok {
		return store.Spec{}, store.ErrNotFound
	}
	if kind = kind.OrDefault(); !kind.Valid() {
		return store.Spec{}, fmt.Errorf("%q is no kind of spec", kind)
	}
	version := 1
	for _, sp := range s.specs {
		if sp.ProjectID != projectID {
			continue
		}
		if sp.Version >= version {
			version = sp.Version + 1
		}
		if sp.Status == store.SpecProposed {
			sp.Status = store.SpecSuperseded
		}
	}
	sp := &store.Spec{ID: newID(), Apps: []store.App{}, Logos: []store.AppLogo{}, ProjectID: projectID, Version: version, Kind: kind, Title: title, Summary: summary,
		Markdown: markdown, Steps: append([]store.Step(nil), steps...), Status: store.SpecProposed, CreatedAt: s.now()}
	s.specs[sp.ID] = sp
	if p.Status == store.ProjectChatting || p.Status == store.ProjectFailed {
		p.Status = store.ProjectSpecProposed
	}
	return *sp, nil
}

func (s *Store) Spec(_ context.Context, id string) (store.Spec, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sp, ok := s.specs[id]
	if !ok {
		return store.Spec{}, store.ErrNotFound
	}
	return *sp, nil
}

func (s *Store) LatestSpec(_ context.Context, projectID string) (store.Spec, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var latest *store.Spec
	for _, sp := range s.specs {
		if sp.ProjectID == projectID && (latest == nil || sp.Version > latest.Version) {
			latest = sp
		}
	}
	if latest == nil {
		return store.Spec{}, store.ErrNotFound
	}
	return withoutDesignHTML(*latest), nil
}

// latestSpec is the project's newest spec, under the lock.
func (s *Store) latestSpec(projectID string) *store.Spec {
	var latest *store.Spec
	for _, sp := range s.specs {
		if sp.ProjectID == projectID && (latest == nil || sp.Version > latest.Version) {
			latest = sp
		}
	}
	return latest
}

func (s *Store) ChooseSpecPalette(_ context.Context, specID string, p store.Palette) (store.Spec, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("ChooseSpecPalette"); err != nil {
		return store.Spec{}, err
	}
	sp, ok := s.specs[specID]
	if !ok {
		return store.Spec{}, store.ErrNotFound
	}
	if sp.Status != store.SpecProposed || s.latestSpec(sp.ProjectID) != sp {
		return store.Spec{}, store.ErrConflict
	}
	chosen := p
	sp.Palette = &chosen
	return *sp, nil
}

func (s *Store) QueueDesignBuild(_ context.Context, specID string, d store.ChosenDesign) (store.Spec, store.Build, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("QueueDesignBuild"); err != nil {
		return store.Spec{}, store.Build{}, err
	}
	sp, ok := s.specs[specID]
	if !ok {
		return store.Spec{}, store.Build{}, store.ErrNotFound
	}
	if sp.Status != store.SpecProposed || s.latestSpec(sp.ProjectID) != sp {
		return store.Spec{}, store.Build{}, store.ErrConflict
	}
	var bg *leased
	for _, l := range s.builds {
		if l.b.ProjectID != sp.ProjectID || !active(l.b) {
			continue
		}
		if l.b.Kind != store.BuildInitial || l.b.SpecID != "" {
			return store.Spec{}, store.Build{}, store.ErrConflict
		}
		bg = l
	}
	if d.MessageID != 0 {
		// What d leaves out is the card's, as the Postgres store fills it.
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
	chosen := d
	sp.Design, sp.Status = &chosen, store.SpecAccepted
	if p, ok := s.projects[sp.ProjectID]; ok {
		p.Status, p.Error = store.ProjectBuilding, ""
	}
	s.mergeApps(sp.ProjectID, sp.Apps)
	out := withoutDesignHTML(*sp)
	if bg != nil {
		// Given its spec, a background build waiting at go is claimable at
		// once.
		bg.b.SpecID, bg.b.NotBefore, bg.b.UpdatedAt = sp.ID, nil, s.now()
		return out, bg.b, nil
	}
	b, err := s.insertBuild(store.Build{ProjectID: sp.ProjectID, Kind: store.BuildInitial, SpecID: sp.ID, Step: 1})
	if err != nil {
		return store.Spec{}, store.Build{}, err
	}
	return out, b, nil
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

func (s *Store) AcceptSpec(_ context.Context, id string) (store.Spec, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sp, ok := s.specs[id]
	if !ok {
		return store.Spec{}, store.ErrNotFound
	}
	if sp.Status != store.SpecProposed {
		return store.Spec{}, store.ErrConflict
	}
	sp.Status = store.SpecAccepted
	s.mergeApps(sp.ProjectID, sp.Apps)
	return *sp, nil
}

// mergeApps adds apps accepted to the project's, as the Postgres store
// does; under the lock.
func (s *Store) mergeApps(projectID string, more []store.App) {
	if p, ok := s.projects[projectID]; ok && len(more) > 0 {
		p.Apps = store.MergeApps(p.Apps, more)
	}
}

// SetSpecApps sets the apps of the project's newest spec, proposed.
func (s *Store) SetSpecApps(_ context.Context, specID string, apps []store.App) (store.Spec, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("SetSpecApps"); err != nil {
		return store.Spec{}, err
	}
	sp, ok := s.specs[specID]
	if !ok {
		return store.Spec{}, store.ErrNotFound
	}
	if sp.Status != store.SpecProposed || s.latestSpec(sp.ProjectID) != sp {
		return store.Spec{}, store.ErrConflict
	}
	sp.Apps = append([]store.App{}, apps...)
	return withoutDesignHTML(*sp), nil
}

// SetSpecLogos sets the logos of the project's newest spec, proposed.
func (s *Store) SetSpecLogos(_ context.Context, specID string, logos []store.AppLogo) (store.Spec, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("SetSpecLogos"); err != nil {
		return store.Spec{}, err
	}
	sp, ok := s.specs[specID]
	if !ok {
		return store.Spec{}, store.ErrNotFound
	}
	if sp.Status != store.SpecProposed || s.latestSpec(sp.ProjectID) != sp {
		return store.Spec{}, store.ErrConflict
	}
	sp.Logos = append([]store.AppLogo{}, logos...)
	return withoutDesignHTML(*sp), nil
}

// SetProjectAppURLs sets the addresses of the project's apps named in urls.
func (s *Store) SetProjectAppURLs(_ context.Context, projectID string, urls map[string]string) (store.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("SetProjectAppURLs"); err != nil {
		return store.Project{}, err
	}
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
	return *p, nil
}

// PrewarmBuild queues the project's background build, where it has no
// build active and no repository yet.
func (s *Store) PrewarmBuild(_ context.Context, projectID string) (store.Build, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("PrewarmBuild"); err != nil {
		return store.Build{}, false, err
	}
	p, ok := s.projects[projectID]
	if !ok {
		return store.Build{}, false, store.ErrNotFound
	}
	for _, l := range s.builds {
		if l.b.ProjectID == projectID && active(l.b) {
			return l.b, false, nil
		}
	}
	if p.RepoFullName != "" {
		return store.Build{}, false, nil
	}
	b, err := s.insertBuild(store.Build{ProjectID: projectID, Kind: store.BuildInitial, Step: 1})
	if err != nil {
		return store.Build{}, false, err
	}
	return b, true, nil
}

func active(b store.Build) bool {
	return b.Status == store.BuildQueued || b.Status == store.BuildRunning
}

func (s *Store) CreateBuild(_ context.Context, b store.Build) (store.Build, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("CreateBuild"); err != nil {
		return store.Build{}, err
	}
	if _, ok := s.projects[b.ProjectID]; !ok {
		return store.Build{}, store.ErrNotFound
	}
	if s.activeBuild(b.ProjectID, "") != nil {
		return store.Build{}, store.ErrConflict
	}
	return s.insertBuild(b)
}

// activeBuild is the project's build queued or running but except, under the
// lock.
func (s *Store) activeBuild(projectID, except string) *leased {
	for id, l := range s.builds {
		if id != except && l.b.ProjectID == projectID && active(l.b) {
			return l
		}
	}
	return nil
}

// checkBuild is the Postgres store's rules of a new build, and its defaults:
// an initial build builds step 1, a step build step 2 or later, a change no
// step; queued at the repo stage on attempt 1 unless it says otherwise.
func checkBuild(b *store.Build) error {
	switch b.Kind {
	case store.BuildInitial, store.BuildStep, store.BuildChange, store.BuildFix, store.BuildSteps, store.BuildMoveToEngine,
		store.BuildWalkthrough, store.BuildRestore:
	default:
		return fmt.Errorf("storefake: %q is no build kind", b.Kind)
	}
	if b.Kind == store.BuildInitial && b.Step == 0 {
		b.Step = 1
	}
	switch {
	case b.Step < 0:
		return fmt.Errorf("storefake: a build's step is 1 or later, or 0 for a change; not %d", b.Step)
	case b.Kind == store.BuildInitial && b.Step != 1:
		return fmt.Errorf("storefake: an initial build builds step 1, not step %d", b.Step)
	case b.Kind == store.BuildStep && b.Step < 2:
		return fmt.Errorf("storefake: a step build builds step 2 or later, not step %d", b.Step)
	case b.Kind == store.BuildChange && b.Step != 0:
		return fmt.Errorf("storefake: a change build builds no step, not step %d", b.Step)
	case b.Kind == store.BuildMoveToEngine && (b.Step != 0 || b.SpecID != "" || b.ChangeID != ""):
		return errors.New("storefake: a move to the engine builds no step, spec or change")
	case b.Kind == store.BuildWalkthrough && (b.Step != 0 || b.SpecID != "" || b.ChangeID != ""):
		return errors.New("storefake: a walkthrough builds no step, spec or change")
	case b.Kind == store.BuildRestore && (b.Step != 0 || b.SpecID != "" || b.ChangeID != ""):
		return errors.New("storefake: a going back builds no step, spec or change")
	case b.Kind == store.BuildSteps && b.ChangeID == "" && b.Step < 2:
		return fmt.Errorf("storefake: a steps build begins at step 2 or later, not step %d", b.Step)
	case b.ChangeRun() && (b.Step != 0 || b.SpecID != "" || b.FirstStep != 0 || b.LiveThrough != 0):
		return errors.New("storefake: a change's steps run builds steps of its change, none of the spec")
	case b.ChangeStep < 0 || b.ChangeStep > store.MaxChangeSteps:
		return fmt.Errorf("storefake: a change's step is 1 to %d, not %d", store.MaxChangeSteps, b.ChangeStep)
	case b.ChangeStep > 0 && (b.ChangeID == "" || (b.Kind != store.BuildChange && b.Kind != store.BuildFix && b.Kind != store.BuildSteps)):
		return errors.New("storefake: only a change build, its fix, or a change's steps run builds a step of a change")
	}
	if (b.Kind == store.BuildChange || b.Kind == store.BuildSteps) && b.ChangeStep == 0 && b.ChangeID != "" {
		b.ChangeStep = 1
	}
	switch {
	case b.ChangeRun():
		if b.Task == "" {
			b.Task = store.TaskChange
		}
		if b.TaskChangeID == "" {
			b.TaskChangeID = b.ChangeID
		}
		if b.TaskSeq == 0 {
			b.TaskSeq = 1
		}
	case b.Kind == store.BuildSteps:
		if b.FirstStep == 0 {
			b.FirstStep = b.Step
		}
		if b.Task == "" {
			b.Task = store.TaskStep
		}
		if b.TaskSeq == 0 {
			b.TaskSeq = 1
		}
	}
	if err := checkTask(b.Kind, *b); err != nil {
		return err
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

// insertBuild keeps a new build, under the lock.
func (s *Store) insertBuild(b store.Build) (store.Build, error) {
	if err := checkBuild(&b); err != nil {
		return store.Build{}, err
	}
	b.ID = newID()
	s.order++
	// The order a build was made in breaks a tie on the clock.
	b.CreatedAt, b.UpdatedAt = s.now().Add(time.Duration(s.order)), s.now()
	s.builds[b.ID] = &leased{b: b, order: s.order}
	return b, nil
}

// errGivenASpec is the Postgres store's ErrGivenASpec: a background build
// cancelled by a holder that read it before QueueDesignBuild gave it a spec
// is not cancelled.
var errGivenASpec = fmt.Errorf("%w: the build was given a spec while it waited; read it again", store.ErrConflict)

// fence is the Postgres store's lease check: a write made under
// store.WithLeaseHolder is the lease holder's alone.
func fence(ctx context.Context, l *leased) error {
	if holder := store.LeaseHolder(ctx); holder != "" && l.worker != holder {
		return store.ErrLeaseLost
	}
	return nil
}

// written is b as UpdateBuild and FinishBuildAndQueue write it over l: its
// identity kept, and a spec or change it has never taken away. A cancel
// written with no spec, of a build given one meanwhile, is errGivenASpec.
func (s *Store) written(l *leased, b store.Build) (store.Build, error) {
	keep := l.b
	if b.Status == store.BuildCancelled && b.SpecID == "" && keep.SpecID != "" {
		return store.Build{}, errGivenASpec
	}
	if err := checkTask(keep.Kind, b); err != nil {
		return store.Build{}, err
	}
	if b.ChangeStep < 0 || b.ChangeStep > store.MaxChangeSteps {
		return store.Build{}, fmt.Errorf("storefake: a change's step is 1 to %d, not %d", store.MaxChangeSteps, b.ChangeStep)
	}
	changeStep := keep.ChangeStep
	if keep.ChangeRun() {
		// A change's steps run moves through its plan's steps; every other
		// build keeps the step it was made with.
		changeStep = b.ChangeStep
	}
	b.ProjectID, b.Kind, b.CreatedAt, b.ChangeStep = keep.ProjectID, keep.Kind, keep.CreatedAt, changeStep
	// What the builder said it published is the MCP server's to write
	// (PublishTask), never a write of the build's.
	b.PublishedPR, b.PublishedSeq, b.PublishedNone = keep.PublishedPR, keep.PublishedSeq, keep.PublishedNone
	b.PublishedWhere, b.PublishedScreens = keep.PublishedWhere, keep.PublishedScreens
	if b.SpecID == "" {
		b.SpecID = keep.SpecID
	}
	if b.ChangeID == "" {
		b.ChangeID = keep.ChangeID
	}
	if b.Attempt <= 0 {
		b.Attempt = 1
	}
	b.UpdatedAt = s.now()
	return b, nil
}

// FinishBuildAndQueue ends finished and queues next in one step, as the
// Postgres store's transaction does: a next with no kind is nothing to
// queue, and a step or nothing gives way to a change accepted meanwhile that
// waits with no build. Another build of the project active is ErrConflict,
// and nothing is written.
func (s *Store) FinishBuildAndQueue(ctx context.Context, finished store.Build, next store.Build) (store.Build, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("FinishBuildAndQueue"); err != nil {
		return store.Build{}, err
	}
	return s.finishBuild(ctx, finished, next, nil)
}

// finishBuild is FinishBuildAndQueue, and FinishBuildAndNotify with a notice
// (notices.go), under the lock.
func (s *Store) finishBuild(ctx context.Context, finished store.Build, next store.Build, notice store.NoticeFunc) (store.Build, error) {
	if finished.Status != store.BuildSucceeded && finished.Status != store.BuildFailed && finished.Status != store.BuildCancelled {
		return store.Build{}, fmt.Errorf("storefake: build %s has not ended (%s)", finished.ID, finished.Status)
	}
	switch next.Kind {
	case "", store.BuildFix, store.BuildChange, store.BuildStep, store.BuildSteps:
	default:
		return store.Build{}, fmt.Errorf("storefake: the build queued after another is a fix, a change or a step, not %q", next.Kind)
	}
	l, ok := s.builds[finished.ID]
	if !ok {
		return store.Build{}, store.ErrNotFound
	}
	if err := fence(ctx, l); err != nil {
		return store.Build{}, err
	}
	if next.ProjectID == "" {
		next.ProjectID = l.b.ProjectID
	}
	if next.ProjectID != l.b.ProjectID {
		return store.Build{}, fmt.Errorf("storefake: the next build names another project")
	}
	w, err := s.written(l, finished)
	if err != nil {
		return store.Build{}, err
	}
	was := *l
	// The build is written first, as Postgres writes it in its transaction:
	// a change its end lets go of is free for the next build.
	l.b = w
	if (next.Kind == store.BuildStep || next.Kind == store.BuildSteps || next.Kind == "") && !next.ChangeRun() {
		if c := s.nextAcceptedChange(next.ProjectID); c != nil {
			next = store.Build{ProjectID: next.ProjectID, Kind: store.BuildChange, ChangeID: c.ID, ChangeStep: 1}
		}
	}
	if next.Kind != "" {
		if err := checkBuild(&next); err != nil {
			*l = was
			return store.Build{}, err
		}
		if s.activeBuild(next.ProjectID, finished.ID) != nil {
			*l = was
			return store.Build{}, store.ErrConflict
		}
	}
	l.worker, l.until = "", time.Time{}
	var made store.Build
	if next.Kind != "" {
		if made, err = s.insertBuild(next); err != nil {
			*l = was
			return store.Build{}, err
		}
	}
	if err := s.keepNoticeOf(l.b.ProjectID, made, notice); err != nil {
		// One step: nothing of it is kept.
		*l = was
		delete(s.builds, made.ID)
		return store.Build{}, err
	}
	return made, nil
}

func (s *Store) Build(_ context.Context, id string) (store.Build, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.builds[id]
	if !ok {
		return store.Build{}, store.ErrNotFound
	}
	return l.b, nil
}

// BuildsOf is the project's builds, newest first.
func (s *Store) BuildsOf(_ context.Context, projectID string) ([]store.Build, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var ls []*leased
	for _, l := range s.builds {
		if l.b.ProjectID == projectID {
			ls = append(ls, l)
		}
	}
	sort.Slice(ls, func(i, j int) bool { return ls[i].order > ls[j].order })
	out := make([]store.Build, 0, len(ls))
	for _, l := range ls {
		out = append(out, l.b)
	}
	return out, nil
}

// checkTask is the Postgres store's: a task is a steps build's alone, a
// change task names its change, and its counts are 0 or more.
func checkTask(kind store.BuildKind, b store.Build) error {
	switch b.Task {
	case "", store.TaskStep, store.TaskChange, store.TaskFix:
	default:
		return fmt.Errorf("storefake: %q is no build task", b.Task)
	}
	switch {
	case b.Task != "" && kind != store.BuildSteps:
		return fmt.Errorf("storefake: a %s build has no task", kind)
	case b.Task == store.TaskChange && b.TaskChangeID == "":
		return errors.New("storefake: a change task names its change")
	case b.FirstStep < 0 || b.LiveThrough < 0 || b.TaskSeq < 0 || b.TasksLive < 0 || b.LastPR < 0 || b.RunFixes < 0:
		return errors.New("storefake: a build's step and task counts are 0 or more")
	}
	return nil
}

// BuildOfRun is the newest build whose run is runID.
func (s *Store) BuildOfRun(_ context.Context, runID string) (store.Build, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var pick *leased
	for _, l := range s.builds {
		if runID != "" && l.b.RunID == runID && (pick == nil || l.order > pick.order) {
			pick = l
		}
	}
	if pick == nil {
		return store.Build{}, store.ErrNotFound
	}
	return pick.b, nil
}

// PublishTask keeps what the builder said it published for task seq, while
// that is the build's task.
func (s *Store) PublishTask(_ context.Context, buildID string, seq, pr int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("PublishTask"); err != nil {
		return err
	}
	l, ok := s.builds[buildID]
	if !ok {
		return store.ErrNotFound
	}
	if seq <= 0 || pr <= 0 {
		return errors.New("storefake: a published task is a task's number and a pull request's")
	}
	if l.b.ReportSeq() == seq {
		l.b.PublishedPR, l.b.PublishedSeq, l.b.PublishedNone = pr, seq, ""
		l.b.PublishedWhere, l.b.PublishedScreens = "", nil
	}
	return nil
}

// PublishNone keeps the builder's word that it changed nothing for task
// seq, and why, while that is the build's task.
func (s *Store) PublishNone(_ context.Context, buildID string, seq int, why string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("PublishNone"); err != nil {
		return err
	}
	l, ok := s.builds[buildID]
	if !ok {
		return store.ErrNotFound
	}
	why = strings.TrimSpace(why)
	if seq <= 0 || why == "" {
		return errors.New("storefake: a report of nothing changed is a task's number and why")
	}
	if l.b.ReportSeq() == seq {
		l.b.PublishedPR, l.b.PublishedSeq, l.b.PublishedNone = 0, seq, why
		l.b.PublishedWhere, l.b.PublishedScreens = "", nil
	}
	return nil
}

// PublishWhere keeps where the builder said task seq's change is found, and
// the walkthrough's screens on the way to it, while that is the build's
// task.
func (s *Store) PublishWhere(_ context.Context, buildID string, seq int, where string, screens []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("PublishWhere"); err != nil {
		return err
	}
	l, ok := s.builds[buildID]
	if !ok {
		return store.ErrNotFound
	}
	if seq <= 0 {
		return errors.New("storefake: where a task's change is found is a task's")
	}
	where, screens, err := store.WhereOf(where, screens)
	if err != nil {
		return err
	}
	if l.b.ReportSeq() == seq {
		l.b.PublishedWhere = where
		l.b.PublishedScreens = nil
		if len(screens) > 0 {
			l.b.PublishedScreens = append([]string(nil), screens...)
		}
	}
	return nil
}

func (s *Store) ActiveBuild(_ context.Context, projectID string) (store.Build, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, l := range s.builds {
		if l.b.ProjectID == projectID && active(l.b) {
			return l.b, nil
		}
	}
	return store.Build{}, store.ErrNotFound
}

// ClaimBuild takes the oldest build queued and not leased, or running with
// its lease run out, and marks it running.
func (s *Store) ClaimBuild(_ context.Context, worker string, lease time.Duration) (store.Build, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	var pick *leased
	for _, l := range s.builds {
		if !active(l.b) || now.Before(l.until) {
			continue
		}
		if l.b.Status == store.BuildQueued && l.b.NotBefore != nil && now.Before(*l.b.NotBefore) {
			continue
		}
		if pick == nil || l.order < pick.order {
			pick = l
		}
	}
	if pick == nil {
		return store.Build{}, false, nil
	}
	pick.worker, pick.lease, pick.until = worker, lease, now.Add(lease)
	if pick.b.Status == store.BuildQueued {
		pick.b.Status = store.BuildRunning
		if pick.b.StartedAt == nil {
			t := now
			pick.b.StartedAt = &t
		}
	}
	return pick.b, true, nil
}

// Worker is who holds the build's lease, and until when.
func (s *Store) Worker(id string) (string, time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if l, ok := s.builds[id]; ok {
		return l.worker, l.until
	}
	return "", time.Time{}
}

// UpdateBuild writes the build as the Postgres store does: fenced by the
// lease holder ctx names, a spec or change it has kept (QueueDesignBuild's
// spec is not undone by a write of a copy read before it), and a cancel of
// a build given a spec meanwhile refused.
func (s *Store) UpdateBuild(ctx context.Context, b store.Build) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("UpdateBuild"); err != nil {
		return err
	}
	l, ok := s.builds[b.ID]
	if !ok {
		return store.ErrNotFound
	}
	if err := fence(ctx, l); err != nil {
		return err
	}
	b, err := s.written(l, b)
	if err != nil {
		return err
	}
	l.b = b
	switch {
	case b.Status == store.BuildQueued || !active(b):
		// Handed back (a wait), or ended: no one holds it.
		l.worker, l.until = "", time.Time{}
	case l.lease > 0:
		l.until = s.now().Add(l.lease)
	}
	return nil
}

func (s *Store) AddBuildEvent(_ context.Context, buildID string, stage store.BuildStage, message string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("AddBuildEvent"); err != nil {
		return err
	}
	if _, ok := s.builds[buildID]; !ok {
		return store.ErrNotFound
	}
	s.seq++
	s.events = append(s.events, store.BuildEvent{ID: s.seq, BuildID: buildID, At: s.now(), Stage: stage, Message: message})
	return nil
}

func (s *Store) BuildEvents(_ context.Context, buildID string, afterID int64) ([]store.BuildEvent, error) {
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

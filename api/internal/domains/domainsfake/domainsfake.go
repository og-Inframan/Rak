// Package domainsfake is Inframan's domains and a project's repository in
// memory, for the tests of RAK's own domains (internal/domains, and the web
// API's card of them): nothing is asked of Inframan or GitHub.
package domainsfake

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/og-inframan/rak/api/internal/inframan"
)

// Inframan is inframan.DomainPlatform: an infrastructure's domains, which
// it adds only once a test has pointed their DNS at it (Point), and an
// application's releases.
type Inframan struct {
	mu sync.Mutex
	// Addresses are the ingress's (an A record each); Host its host name
	// where it has no address.
	Addresses []string
	Host      string
	// HumanOnly refuses delete_domain as Inframan refuses RAK's service
	// account; Down fails every call as an Inframan that does not answer.
	HumanOnly bool
	Down      bool

	pointed  map[string]bool
	domains  map[string]*inframan.Domain
	releases map[string][]inframan.Release
	next     int
	calls    []string
	now      func() time.Time
}

// NewInframan is an infrastructure whose ingress is at addresses, on the
// clock now (time.Now where nil).
func NewInframan(now func() time.Time, addresses ...string) *Inframan {
	if now == nil {
		now = time.Now
	}
	return &Inframan{Addresses: addresses, pointed: map[string]bool{}, domains: map[string]*inframan.Domain{},
		releases: map[string][]inframan.Release{}, now: now}
}

var _ inframan.DomainPlatform = (*Inframan)(nil)

func (f *Inframan) call(format string, args ...any) error {
	f.calls = append(f.calls, fmt.Sprintf(format, args...))
	if f.Down {
		return fmt.Errorf("inframan: %s: 503: Inframan is not answering", strings.Fields(fmt.Sprintf(format, args...))[0])
	}
	return nil
}

// Calls are the calls made, in order: "add shop.example.com", "status dom-1"…
func (f *Inframan) Calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

// Point says the domain's DNS points at the ingress now.
func (f *Inframan) Point(domain string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pointed[domain] = true
}

// Issue makes the domain's certificate issued: active.
func (f *Inframan) Issue(domain string) { f.set(domain, inframan.DomainActive, "") }

// Fail makes issuing the domain's certificate fail, saying why.
func (f *Inframan) Fail(domain, why string) { f.set(domain, inframan.DomainFailed, why) }

func (f *Inframan) set(domain, status, why string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, d := range f.domains {
		if d.Name == domain {
			d.Status, d.Error = status, why
			return
		}
	}
	panic("domainsfake: no domain " + domain)
}

// Has says Inframan has the domain.
func (f *Inframan) Has(domain string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, d := range f.domains {
		if d.Name == domain {
			return true
		}
	}
	return false
}

// Register is a domain someone else added to Inframan, at at.
func (f *Inframan) Register(domain string, at time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.next++
	id := fmt.Sprintf("dom-%d", f.next)
	f.domains[id] = &inframan.Domain{ID: id, Name: domain, Status: inframan.DomainActive, CreatedAt: at}
}

// Release is a release of the application, of commit, in status (pending,
// running, succeeded or failed), with why where it failed.
func (f *Inframan) Release(appID, commit, status, why string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	rels := f.releases[appID]
	r := inframan.Release{Revision: len(rels) + 1, Commit: commit, Status: status, Error: why, CreatedAt: f.now()}
	f.releases[appID] = append([]inframan.Release{r}, rels...)
}

func (f *Inframan) DomainTarget(_ context.Context, infraID string) (inframan.DomainTarget, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("target %s", infraID); err != nil {
		return inframan.DomainTarget{}, err
	}
	return inframan.DomainTarget{Addresses: append([]string(nil), f.Addresses...), Host: f.Host}, nil
}

func (f *Inframan) FindDomain(_ context.Context, infraID, name string) (inframan.Domain, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("find %s", name); err != nil {
		return inframan.Domain{}, false, err
	}
	for _, d := range f.domains {
		if d.Name == name {
			return *d, true, nil
		}
	}
	return inframan.Domain{}, false, nil
}

func (f *Inframan) AddDomain(_ context.Context, infraID, name string) (inframan.Domain, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("add %s", name); err != nil {
		return inframan.Domain{}, err
	}
	for _, d := range f.domains {
		if d.Name == name {
			return inframan.Domain{}, &inframan.DomainRefusal{Kind: inframan.ErrDomainRegistered, Message: "domain is already registered"}
		}
	}
	if !f.pointed[name] {
		return inframan.Domain{}, &inframan.DomainRefusal{Kind: inframan.ErrDomainDNS, Message: fmt.Sprintf(
			"DNS verification failed: could not resolve domain %q — ensure your DNS record is set and propagated", name)}
	}
	f.next++
	id := fmt.Sprintf("dom-%d", f.next)
	d := &inframan.Domain{ID: id, Name: name, Status: inframan.DomainPending, CreatedAt: f.now()}
	f.domains[id] = d
	return *d, nil
}

func (f *Inframan) DomainStatus(_ context.Context, infraID, id string) (inframan.Domain, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("status %s", id); err != nil {
		return inframan.Domain{}, err
	}
	d, ok := f.domains[id]
	if !ok {
		return inframan.Domain{}, &inframan.DomainRefusal{Kind: inframan.ErrDomainNotFound, Message: "domain not found"}
	}
	return *d, nil
}

func (f *Inframan) RetryDomain(_ context.Context, infraID, id string) (inframan.Domain, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("retry %s", id); err != nil {
		return inframan.Domain{}, err
	}
	d, ok := f.domains[id]
	switch {
	case !ok:
		return inframan.Domain{}, &inframan.DomainRefusal{Kind: inframan.ErrDomainNotFound, Message: "domain not found"}
	case d.Status != inframan.DomainFailed:
		return inframan.Domain{}, &inframan.DomainRefusal{Kind: inframan.ErrDomainNotFailed, Message: "only failed domains can be retried"}
	case !f.pointed[d.Name]:
		return inframan.Domain{}, &inframan.DomainRefusal{Kind: inframan.ErrDomainDNS, Message: fmt.Sprintf(
			"DNS verification failed: domain %q resolves to 1.2.3.4, but expected %s — update your DNS A record", d.Name, strings.Join(f.Addresses, ","))}
	}
	d.Status, d.Error = inframan.DomainPending, ""
	return *d, nil
}

func (f *Inframan) DeleteDomain(_ context.Context, infraID, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("delete %s", id); err != nil {
		return err
	}
	if f.HumanOnly {
		return &inframan.DomainRefusal{Kind: inframan.ErrDomainHumanOnly, Message: "service accounts may call agent capabilities alone"}
	}
	if _, ok := f.domains[id]; !ok {
		return &inframan.DomainRefusal{Kind: inframan.ErrDomainNotFound, Message: "domain not found"}
	}
	delete(f.domains, id)
	return nil
}

// Forget takes the domain off Inframan, as RAK's staff do in its console.
func (f *Inframan) Forget(domain string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for id, d := range f.domains {
		if d.Name == domain {
			delete(f.domains, id)
		}
	}
}

func (f *Inframan) Releases(_ context.Context, appID string) ([]inframan.Release, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("releases %s", appID); err != nil {
		return nil, err
	}
	return append([]inframan.Release(nil), f.releases[appID]...), nil
}

// Repo is a project's repositories, each a branch's files, and the commits
// made to them.
type Repo struct {
	mu      sync.Mutex
	files   map[string]map[string][]byte // repo/branch → path → content
	commits []Commit
}

// Commit is a commit Repo made.
type Commit struct {
	Repo, Branch, Message, SHA string
	Files                      map[string][]byte
}

// NewRepo is no repository yet.
func NewRepo() *Repo { return &Repo{files: map[string]map[string][]byte{}} }

// NotFound is GitHub's 404.
type NotFound struct{ Path string }

func (e *NotFound) Error() string   { return "github: GET " + e.Path + ": 404 Not Found" }
func (e *NotFound) HTTPStatus() int { return 404 }

// Put is the branch's file, as a commit before the test made it.
func (r *Repo) Put(repo, branch, path string, content []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := repo + "@" + branch
	if r.files[key] == nil {
		r.files[key] = map[string][]byte{}
	}
	r.files[key][path] = append([]byte(nil), content...)
}

// Read is the branch's file, nil where it has none.
func (r *Repo) Read(repo, branch, path string) []byte {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.files[repo+"@"+branch][path]
}

// Commits are the commits made, in order.
func (r *Repo) Commits() []Commit {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Commit(nil), r.commits...)
}

func (r *Repo) File(_ context.Context, repo, branch, path string) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	raw, ok := r.files[repo+"@"+branch][path]
	if !ok {
		return nil, &NotFound{Path: path}
	}
	return append([]byte(nil), raw...), nil
}

// PutFiles commits the files that differ, and returns the commit's SHA (40
// hex digits); with none that differ, the branch's last.
func (r *Repo) PutFiles(_ context.Context, repo, branch string, files map[string][]byte, message string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := repo + "@" + branch
	if r.files[key] == nil {
		r.files[key] = map[string][]byte{}
	}
	changed := map[string][]byte{}
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		if string(r.files[key][p]) != string(files[p]) {
			changed[p] = append([]byte(nil), files[p]...)
		}
	}
	if len(changed) == 0 {
		for i := len(r.commits) - 1; i >= 0; i-- {
			if r.commits[i].Repo == repo && r.commits[i].Branch == branch {
				return r.commits[i].SHA, nil
			}
		}
		return fmt.Sprintf("%040x", 0), nil
	}
	for p, raw := range changed {
		r.files[key][p] = raw
	}
	sha := fmt.Sprintf("%040x", len(r.commits)+0xabc0001)
	r.commits = append(r.commits, Commit{Repo: repo, Branch: branch, Message: message, SHA: sha, Files: changed})
	return sha, nil
}

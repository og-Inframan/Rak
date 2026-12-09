package orchestrator

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/og-inframan/rak/api/internal/githubapp"
	"github.com/og-inframan/rak/api/internal/inframan"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// proposingGitHub is the fake GitHub with pull requests RAK opens from a
// branch of its own: open until merge puts its files on main.
type proposingGitHub struct {
	*fakeGitHub
	mu  sync.Mutex
	prs map[string]*proposal // repo + " " + branch
}

type proposal struct {
	pr    githubapp.ProposedPullRequest
	files map[string][]byte
	title string
	body  string
}

func (g *proposingGitHub) PullRequestOf(_ context.Context, repo, head string) (githubapp.ProposedPullRequest, bool, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	p, ok := g.prs[repo+" "+head]
	if !ok {
		return githubapp.ProposedPullRequest{}, false, nil
	}
	return p.pr, true, nil
}

func (g *proposingGitHub) ProposeFiles(_ context.Context, repo, base, head string, files map[string][]byte, message, title, body string) (githubapp.ProposedPullRequest, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if p, ok := g.prs[repo+" "+head]; ok {
		return p.pr, nil
	}
	if base != "main" {
		return githubapp.ProposedPullRequest{}, fmt.Errorf("into %s", base)
	}
	n := len(g.prs) + 1
	pr := githubapp.ProposedPullRequest{Number: n, URL: fmt.Sprintf("https://github.com/%s/pull/%d", repo, n), State: "open"}
	g.prs[repo+" "+head] = &proposal{pr: pr, files: files, title: title, body: body}
	return pr, nil
}

// merge merges the pull request of head: its files onto main.
func (g *proposingGitHub) merge(t *testing.T, repo, head string) string {
	t.Helper()
	g.mu.Lock()
	p := g.prs[repo+" "+head]
	p.pr.State, p.pr.Merged = "closed", true
	g.mu.Unlock()
	sha, err := g.fakeGitHub.PutFiles(context.Background(), repo, "main", p.files, "Merge "+head)
	if err != nil {
		t.Fatal(err)
	}
	return sha
}

// releasingPlatform is Inframan as the move reads it: an application's
// status, and its newest release.
type releasingPlatform struct {
	inframan.Platform
	mu       sync.Mutex
	status   map[string]string
	releases map[string][]inframan.Release
}

func (p *releasingPlatform) Application(_ context.Context, appID string) (inframan.Application, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	st := p.status[appID]
	if st == "" {
		st = "active"
	}
	return inframan.Application{ID: appID, Status: st}, nil
}

func (p *releasingPlatform) Releases(_ context.Context, appID string) ([]inframan.Release, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]inframan.Release{}, p.releases[appID]...), nil
}

func (p *releasingPlatform) release(appID, commit, status string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.releases[appID] = append([]inframan.Release{{Commit: commit, Status: status}}, p.releases[appID]...)
}

func onFreeFile(slug string) string {
	return "version: v1\napplications:\n  " + slug + ":\n    application: " + slug + "\n    namespace: " + slug +
		"\n    services:\n      web:\n        type: web\n        connections:\n          DATABASE_URL: postgres/rak-free-apps\n"
}

func TestAnAppIsMovedOffTheFreeDatabaseByTwoPullRequests(t *testing.T) {
	e := newBareEnv(t)
	ctx := context.Background()
	gh := &proposingGitHub{fakeGitHub: e.gh, prs: map[string]*proposal{}}
	pf := &releasingPlatform{status: map[string]string{}, releases: map[string][]inframan.Release{}}

	shop := e.repoProject("Shop", plans.Free, "", "")
	idle := e.repoProject("Idle", plans.Free, "", "")
	own := e.repoProject("Own", plans.Free, "", "")
	for _, p := range []*store.Project{&shop, &idle, &own} {
		p.AppID = "app-" + p.Slug
		if err := e.st.UpdateProject(ctx, *p); err != nil {
			t.Fatal(err)
		}
		file := onFreeFile(p.Slug)
		if p.ID == own.ID {
			file = strings.Replace(file, "postgres/rak-free-apps", "postgres/"+p.Slug+"-db", 1)
		}
		if _, err := e.gh.PutFiles(ctx, p.RepoFullName, "main", map[string][]byte{"inframan.yaml": []byte(file)}, "RAK: the template"); err != nil {
			t.Fatal(err)
		}
	}
	pf.status[idle.AppID] = "inactive"

	c := e.config("w1")
	eng := New(c, e.st, pf, gh)
	said := map[string]string{}
	if n, err := eng.MoveOffFreeDatabase(ctx, said); err != nil || n != 0 {
		t.Fatalf("before apps are given their own: %d %v", n, err)
	}

	c.OwnAppDatabases = true
	eng = New(c, e.st, pf, gh)
	if n, err := eng.MoveOffFreeDatabase(ctx, said); err != nil || n != 1 {
		t.Fatalf("opened %d, %v (said %v)", n, err, said)
	}
	move := gh.prs[shop.RepoFullName+" "+ownDatabaseBranch]
	if move == nil || !strings.Contains(string(move.files["inframan.yaml"]), "DATABASE_URL: postgres/"+shop.Slug+"-db") ||
		!strings.Contains(string(move.files["inframan.yaml"]), "RAK_OLD_DATABASE_URL: postgres/rak-free-apps") ||
		!strings.Contains(move.body, "makes the old database read-only") {
		t.Fatalf("the move: %+v", move)
	}
	if !strings.HasPrefix(said[idle.ID], "not moved: its application is inactive") || said[own.ID] != "" {
		t.Fatalf("said %v", said)
	}
	if gh.prs[idle.RepoFullName+" "+ownDatabaseBranch] != nil || gh.prs[own.RepoFullName+" "+ownDatabaseBranch] != nil {
		t.Fatal("a move was opened for an inactive app or one with its own database")
	}
	// Looked at again before the merge: nothing more.
	if n, err := eng.MoveOffFreeDatabase(ctx, said); err != nil || n != 0 || !strings.HasPrefix(said[shop.ID], "move waiting to be merged") {
		t.Fatalf("again: %d %v %q", n, err, said[shop.ID])
	}

	// Merged; its release is still to come.
	merged := gh.merge(t, shop.RepoFullName, ownDatabaseBranch)
	before := "0123456789abcdef0123456789abcdef01234567"
	pf.release(shop.AppID, before, "succeeded")
	e.gh.repos[shop.RepoFullName].log = append([]ghCommit{{sha: before}}, e.gh.repos[shop.RepoFullName].log...)
	if n, err := eng.MoveOffFreeDatabase(ctx, said); err != nil || n != 0 || said[shop.ID] != "moved: waiting for its release" {
		t.Fatalf("before its release: %d %v %q", n, err, said[shop.ID])
	}
	pf.release(shop.AppID, merged, "running")
	if n, _ := eng.MoveOffFreeDatabase(ctx, said); n != 0 || said[shop.ID] != "moved: waiting for its release" {
		t.Fatalf("while it releases: %q", said[shop.ID])
	}
	pf.releases[shop.AppID][0].Status = "failed"
	if n, _ := eng.MoveOffFreeDatabase(ctx, said); n != 0 || !strings.Contains(said[shop.ID], "failed") {
		t.Fatalf("its release failed: %q", said[shop.ID])
	}

	// Served: the follow-up takes the old connection out.
	pf.releases[shop.AppID][0].Status = "succeeded"
	if n, err := eng.MoveOffFreeDatabase(ctx, said); err != nil || n != 1 {
		t.Fatalf("the follow-up: %d %v %q", n, err, said[shop.ID])
	}
	done := gh.prs[shop.RepoFullName+" "+ownDatabaseDoneBranch]
	if done == nil || strings.Contains(string(done.files["inframan.yaml"]), "RAK_OLD_DATABASE_URL") ||
		!strings.Contains(string(done.files["inframan.yaml"]), "DATABASE_URL: postgres/"+shop.Slug+"-db") {
		t.Fatalf("the follow-up: %+v", done)
	}
	gh.merge(t, shop.RepoFullName, ownDatabaseDoneBranch)
	if n, err := eng.MoveOffFreeDatabase(ctx, said); err != nil || n != 0 || said[shop.ID] != "" {
		t.Fatalf("done: %d %v %q", n, err, said[shop.ID])
	}
}

func TestAMoveAPersonClosedIsNotOpenedAgain(t *testing.T) {
	e := newBareEnv(t)
	ctx := context.Background()
	gh := &proposingGitHub{fakeGitHub: e.gh, prs: map[string]*proposal{}}
	pf := &releasingPlatform{status: map[string]string{}, releases: map[string][]inframan.Release{}}
	p := e.repoProject("Shop", plans.Free, "", onFreeFile("shop"))
	p.AppID = "app-shop"
	if err := e.st.UpdateProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	c := e.config("w1")
	c.OwnAppDatabases = true
	eng := New(c, e.st, pf, gh)
	said := map[string]string{}
	if n, _ := eng.MoveOffFreeDatabase(ctx, said); n != 1 {
		t.Fatalf("opened %d", n)
	}
	gh.prs[p.RepoFullName+" "+ownDatabaseBranch].pr.State = "closed"
	if n, _ := eng.MoveOffFreeDatabase(ctx, said); n != 0 || !strings.Contains(said[p.ID], "closed without merging") {
		t.Fatalf("after a close: %d %q", n, said[p.ID])
	}
}

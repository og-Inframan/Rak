package web

import (
	"bytes"
	"context"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/githubapp"
	"github.com/og-inframan/rak/api/internal/store"
	"github.com/og-inframan/rak/api/internal/template"
)

// memGitHub is RAK's GitHub App over repositories in memory: main alone.
type memGitHub struct {
	mu       sync.Mutex
	repos    map[string]map[string][]byte
	messages []string
	failPut  bool
}

func (g *memGitHub) notFound(repo, path string) error {
	return &githubapp.Error{Method: "GET", Path: "/repos/" + repo + "/contents/" + path, Status: 404, Message: "Not Found"}
}

func (g *memGitHub) File(_ context.Context, repo, branch, path string) ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	files, ok := g.repos[repo]
	if !ok || branch != "main" {
		return nil, g.notFound(repo, path)
	}
	c, ok := files[path]
	if !ok {
		return nil, g.notFound(repo, path)
	}
	return append([]byte(nil), c...), nil
}

func (g *memGitHub) PutFiles(ctx context.Context, repo, branch string, files map[string][]byte, message string) (string, error) {
	return g.CommitFiles(ctx, repo, branch, files, nil, message)
}

func (g *memGitHub) CommitFiles(_ context.Context, repo, branch string, files map[string][]byte, _ []string, message string) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.failPut {
		return "", &githubapp.Error{Method: "PATCH", Path: "/repos/" + repo + "/git/refs/heads/main", Status: 500, Message: "oops"}
	}
	r, ok := g.repos[repo]
	if !ok || branch != "main" {
		return "", g.notFound(repo, "")
	}
	for p, c := range files {
		r[p] = append([]byte(nil), c...)
	}
	g.messages = append(g.messages, message)
	return "sha" + strings.Repeat("0", 37) + string(rune('0'+len(g.messages))), nil
}

func (g *memGitHub) CreateRepo(context.Context, string, string) (githubapp.Repo, error) {
	return githubapp.Repo{}, nil
}
func (g *memGitHub) PullRequest(context.Context, string, int) (githubapp.PullRequest, error) {
	return githubapp.PullRequest{}, nil
}
func (g *memGitHub) MergePullRequest(context.Context, string, int, string) (string, error) {
	return "", nil
}

type refreshAnswer struct {
	Refreshes []adminBuilderRefresh `json:"refreshes"`
}

// builtProject is one of the customer's projects with its repository and a
// builder application of its own, its files as the template renders them,
// but for the builders' cache turned on and a tool left out: built before
// both changed.
func (r *rig) builtProject(c *customer, gh *memGitHub, name string) store.Project {
	r.t.Helper()
	ctx := context.Background()
	pr := must(r.pg.CreateProject(ctx, c.user.ID, name))
	pr.Status, pr.RepoFullName, pr.AppID, pr.BuilderAppID = store.ProjectLive, "rak-apps/"+pr.Slug, "app-"+pr.Slug, "app-"+pr.Slug+"-builder"
	must0(r.t, r.pg.UpdateProject(ctx, pr))
	files, err := template.Render(pr.Slug, template.Vars{template.VarKitURL: "https://kit.example", template.VarKitKey: "rkp_x",
		template.VarRAKOrigin: "https://rak.example"})
	if err != nil {
		r.t.Fatal(err)
	}
	files["inframan.yaml"] = bytes.ReplaceAll(files["inframan.yaml"], []byte("          cache: false\n"), nil)
	delete(files, ".rak/map.sh")
	gh.mu.Lock()
	gh.repos[pr.RepoFullName] = files
	gh.mu.Unlock()
	return pr
}

func builderRig(t *testing.T) (*rig, *customer, *memGitHub) {
	t.Helper()
	gh := &memGitHub{repos: map[string]map[string][]byte{}}
	r := newAccountRig(t, Config{
		AdminEmails: []string{"boss@rak.example"}, Now: time.Now, Logger: slog.New(slog.NewTextHandler(&syncBuffer{}, nil)),
		BuilderGitHub: gh,
	})
	return r, r.customer("boss@rak.example"), gh
}

// A project's builders are refreshed by an admin alone, with why.
func TestBuildersAreRefreshedByAnAdminAlone(t *testing.T) {
	r, boss, gh := builderRig(t)
	rosa := r.customer("rosa@example.com")
	bakery := r.builtProject(rosa, gh, "Bakery")
	body := map[string]any{"project_ids": []string{bakery.ID}, "reason": "Turn the cache off"}
	if status, code := rosa.refused("POST", "/api/admin/builders/refresh", body); status != 404 || code != "not_found" {
		t.Fatalf("a customer: %d %s", status, code)
	}
	for _, c := range []struct {
		body map[string]any
		code string
	}{
		{map[string]any{"project_ids": []string{bakery.ID}, "reason": "ok"}, "invalid_reason"},
		{map[string]any{"reason": "Turn the cache off"}, "no_projects"},
	} {
		if status, code := boss.refused("POST", "/api/admin/builders/refresh", c.body); status != 400 || code != c.code {
			t.Fatalf("%v: %d %s", c.body, status, code)
		}
	}
	if len(gh.messages) != 0 {
		t.Fatalf("a refused ask committed %q", gh.messages)
	}
	if rows := auditRows(t, boss, ""); len(rows) != 0 {
		t.Fatalf("a refused ask was kept: %+v", rows)
	}
}

// Each project named is brought to the template's builders: committed once,
// up to date after; one with a build under way or no builder application
// of its own is passed over and said; each taken is kept in the audit log.
func TestBuildersAreRefreshedWithoutABuild(t *testing.T) {
	r, boss, gh := builderRig(t)
	ctx := context.Background()
	rosa := r.customer("rosa@example.com")
	bakery := r.builtProject(rosa, gh, "Bakery")
	salon := r.builtProject(rosa, gh, "Salon")
	must(r.pg.CreateBuild(ctx, store.Build{ProjectID: salon.ID, Kind: store.BuildInitial, Step: 1}))
	site := must(r.pg.CreateProject(ctx, rosa.user.ID, "Site"))

	var got refreshAnswer
	if status := boss.do("POST", "/api/admin/builders/refresh",
		map[string]any{"project_ids": []string{bakery.ID, salon.ID, site.ID, bakery.ID}, "reason": " Turn   the cache off "}, &got); status != 200 {
		t.Fatalf("the ask %d", status)
	}
	if len(got.Refreshes) != 3 {
		t.Fatalf("refreshes %+v", got.Refreshes)
	}
	b, s, x := got.Refreshes[0], got.Refreshes[1], got.Refreshes[2]
	if b.State != refreshCommitted || b.Commit == "" || !slices.Equal(b.Files, []string{".rak/map.sh", "inframan.yaml"}) ||
		b.Project == nil || b.Project.Name != "Bakery" {
		t.Fatalf("the bakery %+v", b)
	}
	if s.State != refreshSkipped || !strings.Contains(s.Why, "build is under way") {
		t.Fatalf("the salon %+v", s)
	}
	if x.State != refreshSkipped || !strings.Contains(x.Why, "not an application of their own") {
		t.Fatalf("the site %+v", x)
	}
	yaml, _ := gh.File(ctx, bakery.RepoFullName, "main", "inframan.yaml")
	if n := bytes.Count(yaml, []byte("          cache: false\n")); n != 2 {
		t.Fatalf("the builders' cache is off in %d places", n)
	}
	if _, changed, err := template.ApplyInstructions(yaml, bakery.Slug); err != nil || changed {
		t.Fatalf("the bakery's builders are not the template's: changed %v, %v", changed, err)
	}
	if !slices.Equal(gh.messages, []string{"RAK: the builders' instructions and tools"}) {
		t.Fatalf("commits %q", gh.messages)
	}
	rows := auditRows(t, boss, "")
	if len(rows) != 1 || rows[0]["action"] != "builders.refresh" || rows[0]["reason"] != "Turn the cache off" {
		t.Fatalf("the audit log %+v", rows)
	}

	// Again: up to date, nothing committed.
	if status := boss.do("POST", "/api/admin/builders/refresh",
		map[string]any{"project_ids": []string{bakery.ID}, "reason": "Turn the cache off"}, &got); status != 200 ||
		got.Refreshes[0].State != refreshUpToDate || len(gh.messages) != 1 {
		t.Fatalf("a second ask %d %+v, commits %q", status, got.Refreshes, gh.messages)
	}

	// A commit that fails is said, and the ask answers.
	gh.mu.Lock()
	gh.repos[bakery.RepoFullName][".rak/map.sh"] = []byte("old\n")
	gh.failPut = true
	gh.mu.Unlock()
	if status := boss.do("POST", "/api/admin/builders/refresh",
		map[string]any{"project_ids": []string{bakery.ID}, "reason": "Turn the cache off"}, &got); status != 200 ||
		got.Refreshes[0].State != refreshFailed || !strings.Contains(got.Refreshes[0].Why, "could not be made") {
		t.Fatalf("a failed commit %d %+v", status, got.Refreshes)
	}
}

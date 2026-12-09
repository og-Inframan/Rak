package orchestrator

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/inframan-tech/inframan-go"
	"gopkg.in/yaml.v3"

	"github.com/og-inframan/rak/api/internal/buildtask"
	"github.com/og-inframan/rak/api/internal/githubapp"
	"github.com/og-inframan/rak/api/internal/inframan"
	"github.com/og-inframan/rak/api/internal/orchestrator/storefake"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
	"github.com/og-inframan/rak/api/internal/template"
)

// clock is a clock whose sleeps move it on at once.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func newClock() *clock { return &clock{t: time.Date(2026, 11, 25, 9, 0, 0, 0, time.UTC)} }

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) Add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func (c *clock) Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.Add(d)
	return nil
}

// fakeGitHub is RAK's GitHub App over repositories in memory.
type fakeGitHub struct {
	mu      sync.Mutex
	repos   map[string]*ghRepo
	created int
	commits int
	puts    int
	merges  int
	nextPR  int
	sha     int
	// theirs are names someone else's repositories have.
	theirs map[string]bool
	// mergeFails is how many merges fail before one goes.
	mergeFails int
	// messages is each commit's message, in order.
	messages []string
	// committed is each commit's paths, in order.
	committed [][]string
	// fileReads is every file read, in order.
	fileReads []string
	// snaps is each commit's files, and parents each commit's parent
	// (restore_test.go reads them).
	snaps   map[string]map[string][]byte
	parents map[string]string
	// bySHA has File read a commit's own files at its SHA, as GitHub does;
	// unset, a SHA reads main's files now.
	bySHA bool
}

type ghRepo struct {
	files map[string][]byte
	head  string
	prs   map[int]*ghPR
	// log is every commit of main, in order, with the paths it changed.
	log []ghCommit
	// instructions are the commits of RAK's builder instructions that
	// change inframan.yaml, which release the builder's application.
	instructions []string
}

type ghPR struct {
	pr githubapp.PullRequest
	// put is what its merge puts on main, path → content.
	put map[string][]byte
}

type ghCommit struct {
	sha   string
	paths []string
}

func newFakeGitHub() *fakeGitHub {
	return &fakeGitHub{repos: map[string]*ghRepo{}, theirs: map[string]bool{}, nextPR: 1}
}

// moveHead makes sha the repository's head, its files as they are now.
func (g *fakeGitHub) moveHead(r *ghRepo, sha string) {
	if g.snaps == nil {
		g.snaps, g.parents = map[string]map[string][]byte{}, map[string]string{}
	}
	files := map[string][]byte{}
	for p, c := range r.files {
		files[p] = append([]byte(nil), c...)
	}
	g.snaps[sha], g.parents[sha] = files, r.head
	r.head = sha
}

func (g *fakeGitHub) newSHA() string {
	g.sha++
	h := sha1.Sum([]byte(strconv.Itoa(g.sha)))
	return hex.EncodeToString(h[:])
}

func (g *fakeGitHub) CreateRepo(_ context.Context, name, description string) (githubapp.Repo, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	full := "rak-apps/" + name
	if g.theirs[name] {
		return githubapp.Repo{}, errors.New("githubapp: rak-apps/" + name + " already exists and RAK did not make it")
	}
	if !strings.Contains(description, githubapp.MadeByRAK) {
		return githubapp.Repo{}, errors.New("a description without the mark")
	}
	if _, ok := g.repos[full]; !ok {
		g.created++
		head := g.newSHA()
		g.repos[full] = &ghRepo{files: map[string][]byte{"README.md": []byte("# init\n")}, head: head, prs: map[int]*ghPR{},
			log: []ghCommit{{sha: head, paths: []string{"README.md"}}}}
	}
	return githubapp.Repo{FullName: full, DefaultBranch: "main", HTMLURL: "https://github.com/" + full}, nil
}

func (g *fakeGitHub) PutFiles(ctx context.Context, repo, branch string, files map[string][]byte, message string) (string, error) {
	return g.CommitFiles(ctx, repo, branch, files, nil, message)
}

func (g *fakeGitHub) CommitFiles(_ context.Context, repo, branch string, files map[string][]byte, remove []string, message string) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	r, ok := g.repos[repo]
	if !ok || branch != "main" {
		return "", &githubapp.Error{Method: "GET", Path: "/repos/" + repo, Status: 404, Message: "Not Found"}
	}
	g.puts++
	changed := false
	for p, c := range files {
		if !bytes.Equal(r.files[p], c) {
			changed = true
		}
	}
	var gone []string
	for _, p := range remove {
		if _, put := files[p]; put {
			continue
		}
		if _, there := r.files[p]; there {
			gone = append(gone, p)
			changed = true
		}
	}
	if !changed {
		return r.head, nil
	}
	var paths []string
	for p, c := range files {
		r.files[p] = c
		paths = append(paths, p)
	}
	for _, p := range gone {
		delete(r.files, p)
		paths = append(paths, "-"+p)
	}
	sort.Strings(paths)
	g.messages = append(g.messages, message)
	g.committed = append(g.committed, paths)
	g.commits++
	g.moveHead(r, g.newSHA())
	var touched []string
	for _, p := range paths {
		touched = append(touched, strings.TrimPrefix(p, "-"))
	}
	r.log = append(r.log, ghCommit{sha: r.head, paths: touched})
	if message == instructionsMessage || message == checkerMessage || message == builderToolsMessage {
		r.instructions = append(r.instructions, r.head)
	}
	return r.head, nil
}

// openPR is the builder's pull request: files it changes.
func (g *fakeGitHub) openPR(repo string, files int) inframan.PullRequest {
	g.mu.Lock()
	defer g.mu.Unlock()
	n := g.nextPR
	g.nextPR++
	var names []string
	for i := 0; i < files; i++ {
		names = append(names, fmt.Sprintf("web/src/f%d.jsx", i))
	}
	yes := true
	g.repos[repo].prs[n] = &ghPR{pr: githubapp.PullRequest{Number: n, State: "open", Mergeable: &yes, HeadSHA: fmt.Sprintf("pull-%d-head", n), Title: "Build the app", Files: names}}
	return inframan.PullRequest{Number: n, URL: fmt.Sprintf("https://github.com/%s/pull/%d", repo, n), Branch: "inframan/agent-builder", State: "open"}
}

// prLocked is a pull request, the GitHub fake's lock taken.
func (g *fakeGitHub) prLocked(repo string, number int) (githubapp.PullRequest, error) {
	return g.PullRequest(context.Background(), repo, number)
}

func (g *fakeGitHub) PullRequest(_ context.Context, repo string, number int) (githubapp.PullRequest, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	r, ok := g.repos[repo]
	if !ok || r.prs[number] == nil {
		return githubapp.PullRequest{}, &githubapp.Error{Status: 404, Message: "Not Found"}
	}
	return r.prs[number].pr, nil
}

func (g *fakeGitHub) MergePullRequest(_ context.Context, repo string, number int, title string) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	pr := g.repos[repo].prs[number]
	if pr == nil || pr.pr.State != "open" {
		return "", &githubapp.Error{Status: 405, Message: "Pull Request is not mergeable"}
	}
	if g.mergeFails > 0 {
		g.mergeFails--
		return "", &githubapp.Error{Status: 405, Message: "Base branch was modified. Review and try the merge again."}
	}
	g.merges++
	sha := g.newSHA()
	pr.pr.State, pr.pr.Merged, pr.pr.MergeSHA = "closed", true, sha
	pr.pr.Title = title
	for path, content := range pr.put {
		g.repos[repo].files[path] = content
	}
	g.moveHead(g.repos[repo], sha)
	g.repos[repo].log = append(g.repos[repo].log, ghCommit{sha: sha, paths: append([]string(nil), pr.pr.Files...)})
	return sha, nil
}

// BranchHead is the commit main is at.
func (g *fakeGitHub) BranchHead(_ context.Context, repo, branch string) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	r, ok := g.repos[repo]
	if !ok || branch != "main" {
		return "", &githubapp.Error{Method: "GET", Path: "/repos/" + repo + "/git/ref/heads/" + branch, Status: 404, Message: "Not Found"}
	}
	return r.head, nil
}

// ChangedFiles are the paths main's commits after base, to head, changed.
func (g *fakeGitHub) ChangedFiles(_ context.Context, repo, base, head string) ([]string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	r, ok := g.repos[repo]
	if !ok {
		return nil, &githubapp.Error{Status: 404, Message: "Not Found"}
	}
	from, to := -1, -1
	for i, c := range r.log {
		if c.sha == base {
			from = i
		}
		if c.sha == head {
			to = i
		}
	}
	if from < 0 || to < from {
		return nil, fmt.Errorf("fake GitHub: %s is not after %s", head, base)
	}
	out := []string{}
	for _, c := range r.log[from+1 : to+1] {
		out = append(out, c.paths...)
	}
	return out, nil
}

// File is a file's content on main, in a PR, or at a commit.
func (g *fakeGitHub) File(_ context.Context, repo, branch, path string) ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.fileReads = append(g.fileReads, path)
	r, ok := g.repos[repo]
	notFound := &githubapp.Error{Method: "GET", Path: "/repos/" + repo + "/contents/" + path, Status: 404, Message: "Not Found"}
	if !ok {
		return nil, notFound
	}
	if branch != "main" && len(branch) != 40 {
		for _, pr := range r.prs {
			if pr.pr.HeadSHA == branch {
				content, changed := pr.put[path]
				if !changed {
					content, ok = r.files[path]
					if !ok {
						return nil, notFound
					}
				}
				return append([]byte(nil), content...), nil
			}
		}
		return nil, notFound
	}
	files := r.files
	if snap, at := g.snaps[branch]; g.bySHA && at {
		files = snap
	}
	content, ok := files[path]
	if !ok {
		return nil, notFound
	}
	return append([]byte(nil), content...), nil
}

// mergedSHAs is the repository's merges, in order.
// instructionSHAs are the commits of the builders' instructions that release
// the builder's application.
func (g *fakeGitHub) instructionSHAs(repo string) []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	if r, ok := g.repos[repo]; ok {
		return append([]string(nil), r.instructions...)
	}
	return nil
}

func (g *fakeGitHub) mergedSHAs(repo string) []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	r, ok := g.repos[repo]
	if !ok {
		return nil
	}
	var out []string
	for n := 1; n < g.nextPR; n++ {
		if pr := r.prs[n]; pr != nil && pr.pr.Merged {
			out = append(out, pr.pr.MergeSHA)
		}
	}
	return out
}

func (g *fakeGitHub) file(repo, path string) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	if r, ok := g.repos[repo]; ok {
		return string(r.files[path])
	}
	return ""
}

// runScript is how a run goes: it ends after polls looks, as status, with a
// pull request or none.
type runScript struct {
	status inframan.RunStatus
	err    string
	cost   int64
	pr     bool
	files  int
	polls  int
	events []inframan.RunEvent
	// title is its pull request's title, where not the fake's own.
	title string
	// none is the builder's word, as the run ends, that its task needed
	// no change (rak_next_task's published.none).
	none string
	// summary is the run's own report, as it ends.
	summary string
	// paths are its pull request's files, where set (else files of the
	// fake's own), and put what its merge puts on main.
	paths []string
	put   map[string][]byte
	// where and screens are what the builder says of its pull request's
	// change (rak_next_task's published.where and .screens).
	where   string
	screens []string
}

var success = runScript{status: inframan.RunSucceeded, cost: 2_920_000, pr: true, files: 12, polls: 3,
	events: []inframan.RunEvent{
		{N: 1, Kind: "text", Text: "I will start with the API."},
		{N: 2, Kind: "tool", Text: "write api/main.go"},
		{N: 3, Kind: "tool", Text: "bash cd web && npm test"},
		{N: 4, Kind: "tool", Text: "platform_open_pull_request Build the bakery app"},
	}}

type fakeRun struct {
	id, service, input string
	script             runScript
	// checker is a run of the checker: as it ends, the platform's
	// checkerEnd reports for it, as rak_report_check or
	// rak_report_investigation would.
	checker, reported bool
	looks             int
	pr                *inframan.PullRequest
	stopped           bool
	// steps is a steps build's run, which works through its tasks as the
	// builder does: asks rak_next_task's answer (buildtask.Next), builds,
	// opens a pull request a task, asks again.
	steps *stepsRun
	// yaml is the repository's inframan.yaml as the run began: what its
	// checkout holds.
	yaml string
}

// stepsRun is how a steps build's run goes: each task takes work looks to
// build; after stopAfter pull requests (0 for never) the run ends as end
// (a time-out, a budget) whatever is left; cost is what it costs.
type stepsRun struct {
	work      int
	stopAfter int
	// endAtTask ends the run as end when it is given its endAtTask-th task
	// (from 1), before it builds it: a run that runs out of time or budget
	// as it waits for RAK. 0 for never.
	endAtTask int
	end       inframan.RunStatus
	cost      int64
	files     int
	// strayAt opens a pull request as the run takes its strayAt-th task
	// (from 1), before it builds it, and says nothing of it: a commit after
	// its last pull request was merged. The task's work then goes into it,
	// as Inframan adds a commit to the run's pull request while it is open.
	strayAt int
	open    *inframan.PullRequest
	// partialAt is the run nearing a limit (its time, its budget) as it
	// builds its partialAt-th task (from 1): Inframan's runtime has it
	// publish what it has as unfinished work (a draft, partial), and the run
	// ends as end. saysPartial has the builder also tell RAK it published it
	// (rak_next_task's published), as one following its loop may, and
	// finishPartial has it go on instead, its next publish finishing the
	// same pull request (no longer partial).
	partialAt     int
	saysPartial   bool
	finishPartial bool
	partialDone   bool
	// noneAt has the builder say its noneAt-th task (from 1) needs no change
	// (rak_next_task's published.none), opening no pull request, and ask
	// for the next.
	noneAt int

	// What the run has done: the tasks it was given, in order, and the
	// pull requests it opened.
	tasks     []buildtask.Answer
	prs       []inframan.PullRequest
	working   int
	seq       int
	published int
	ended     bool
	status    inframan.RunStatus
}

// fakePlatform is Inframan as RAK uses it, in memory, driven by how often
// it is asked.
type fakePlatform struct {
	mu sync.Mutex
	gh *fakeGitHub

	apps    map[string]*fakeApp
	creates int
	created int
	// createErr is what CreateApplication answers; createFails, by
	// application name, how many asks of it answer 503 before one goes.
	createErr   error
	createFails map[string]int
	lastCreate  inframan.CreateApplicationInput
	// made is every application CreateApplication made, in order.
	made []inframan.CreateApplicationInput
	// oneApp is a repository whose inframan.yaml is from before the builder
	// had an application of its own: one application, the project's slug,
	// holding the builder beside api and web. A builder's application is
	// refused, as Inframan refuses a name the file has no section of.
	oneApp bool
	// firstRelease is the status of the app's first release, revision 1
	// (succeeded unless set), where the app's application was made before
	// any merge (a project made before): the starter app's, which nothing
	// waits for. An application made after a merge is first released with
	// that merge, as the merge's release goes (releases).
	firstRelease string
	// calls is what was asked of the platform, in order: "Releases <app>",
	// "RunAgent <service>", "CreateApplication <name>".
	calls []string

	// readyAfter is how many looks at an agent find it not released yet;
	// status, when set, is what an agent always reads.
	readyAfter  int
	agentLooks  map[string]int
	status      string
	statusWhy   string
	scripts     []runScript
	runs        []*fakeRun
	runAgentErr []error
	// loseOne makes the first run started answer an error, as a reply lost.
	loseOne    bool
	remembered map[string]string

	// releases is each merge's release's outcome, in order: succeeded,
	// failed or never; releaseAfter is how many looks a release is pending.
	releases     []string
	releaseAfter int
	// skipReleases is Inframan skipping every merge's release after the
	// application was made, as one that changes nothing the app runs.
	skipReleases bool
	releaseLooks map[string]int
	webHost      string
	// onAgent is called (unlocked) as an agent is looked at, with how many
	// times it has been.
	onAgent func(looks int)
	// allAgentLooks is how many times any agent has been looked at.
	allAgentLooks int

	// st is the store, which a steps run reads its tasks from as RAK's MCP
	// server answers them.
	st *storefake.Store
	// oldBuilder is a repository whose builder's application holds the
	// builder alone, as builder (the template before a steps agent).
	oldBuilder bool
	// severalPRs is a platform that lists a run's pull requests, and lets
	// one run open several.
	severalPRs bool
	// stepsRun is how a steps build's run goes (one task's work two looks
	// unless set); stepsScripts, while it has any, how the next ones go,
	// each taken in turn.
	stepsRun     stepsRun
	stepsScripts []stepsRun
	// onTask is called (with the platform's lock held: it may use the store,
	// not the platform) as a steps run takes a task, with how many it has
	// taken.
	onTask func(n int, a buildtask.Answer)
	// stopped is every run stopped, in order.
	stopped []string
	// builderRelease is how a release of the builder's instructions goes:
	// succeeded unless set, failed, or pending.
	builderRelease string
	// checkerEnd is called (with the platform's lock held: it may use the
	// store) as a checker's run ends, with its ID and input: what it
	// reported. checkerScript is how its runs go (a success of 220,000
	// micros, a look long, unless set).
	checkerEnd    func(runID, input string)
	checkerScript *runScript
}

// checkerServiceOf is the checker's service ID in the fake.
func checkerServiceOf(slug string) string { return "svc-" + slug + "-checker" }

type fakeApp struct {
	app  inframan.Application
	repo string
	// builderOnly is the builder's own application: the builder alone, which
	// no merge releases.
	builderOnly bool
	// mergesAtCreate is how many merges its repository had when it was made:
	// with any, its first release is of the newest of them, and names no
	// commit (Inframan's "Initial deploy"); the merges after it release it
	// each, as pushes.
	mergesAtCreate int
}

// builderServiceOf is the builder's service ID in the fake, whichever
// application holds it: svc-<slug>-builder.
func builderServiceOf(appName string) string {
	return "svc-" + strings.TrimSuffix(appName, "-builder") + "-builder"
}

// stepsServiceOf is the steps agent's service ID in the fake: svc-<slug>-steps.
func stepsServiceOf(appName string) string {
	return "svc-" + strings.TrimSuffix(appName, "-builder") + "-steps"
}

func newFakePlatform(gh *fakeGitHub) *fakePlatform {
	return &fakePlatform{gh: gh, apps: map[string]*fakeApp{}, agentLooks: map[string]int{}, readyAfter: 2,
		remembered: map[string]string{}, releaseAfter: 2, releaseLooks: map[string]int{}}
}

func (f *fakePlatform) CreateApplication(_ context.Context, in inframan.CreateApplicationInput) (inframan.Application, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.creates++
	f.lastCreate = in
	f.calls = append(f.calls, "CreateApplication "+in.Name)
	if f.createErr != nil {
		return inframan.Application{}, f.createErr
	}
	if f.createFails[in.Name] > 0 {
		f.createFails[in.Name]--
		return inframan.Application{}, &sdk.Error{Status: 503, Message: "Service Unavailable"}
	}
	for _, a := range f.apps {
		if a.app.Name == in.Name && a.repo == in.Repository {
			return a.app, nil
		}
	}
	builderOnly := strings.HasSuffix(in.Name, "-builder")
	if builderOnly && f.oneApp {
		return inframan.Application{}, &sdk.Error{Status: 400, Message: fmt.Sprintf("inframan.yaml does not declare an application %q", in.Name)}
	}
	f.created++
	f.made = append(f.made, in)
	id := "app-" + in.Name
	var services []inframan.Service
	slug := strings.TrimSuffix(in.Name, "-builder")
	switch {
	case builderOnly && !f.oldBuilder:
		services = []inframan.Service{
			{ID: builderServiceOf(in.Name), Name: "builder-" + slug, Type: "agent"},
			{ID: stepsServiceOf(in.Name), Name: "steps-" + slug, Type: "agent"},
		}
	case builderOnly || f.oneApp:
		services = []inframan.Service{{ID: builderServiceOf(in.Name), Name: "builder", Type: "agent"}}
	}
	f.apps[id] = &fakeApp{repo: in.Repository, builderOnly: builderOnly, mergesAtCreate: len(f.gh.mergedSHAs(in.Repository)),
		app: inframan.Application{ID: id, Name: in.Name, Namespace: in.Name, Status: "active", Services: services}}
	return f.appViewLocked(f.apps[id]), nil
}

func (f *fakePlatform) Application(_ context.Context, appID string) (inframan.Application, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	a, ok := f.apps[appID]
	if !ok {
		return inframan.Application{}, &sdk.Error{Status: 404, Message: "application not found"}
	}
	return f.appViewLocked(a), nil
}

// appViewLocked is the application as Inframan reads it: the app's web
// beside what it was made with (the builder of a builder's application, or
// of one from before), web with its address once a release of a merge
// served, and an api where its repository declares one: a project made
// before (one of whose repository the tests write no inframan.yaml).
func (f *fakePlatform) appViewLocked(a *fakeApp) inframan.Application {
	app := a.app
	app.Services = append([]inframan.Service{}, a.app.Services...)
	if a.builderOnly {
		// The checker, once RAK's commit declares it and Inframan has
		// released it.
		slug := strings.TrimSuffix(app.Name, "-builder")
		if strings.Contains(f.gh.file(a.repo, "inframan.yaml"), "\n      "+template.CheckerAgent(slug)+":\n") {
			app.Services = append(app.Services, inframan.Service{ID: checkerServiceOf(slug), Name: template.CheckerAgent(slug), Type: "agent"})
		}
	}
	if !a.builderOnly {
		web := inframan.Service{ID: "svc-" + app.Name + "-web", Name: "web", Type: "web"}
		if f.servedLocked(a) {
			web.AutoDomainHost = f.hostOf(app.Name)
			web.AutoDomainHosts = f.moreHostsOf(a.repo, app.Name)
		}
		if file := f.gh.file(a.repo, "inframan.yaml"); file == "" || strings.Contains(file, "\n      api:\n") {
			app.Services = append(app.Services, inframan.Service{ID: "svc-" + app.Name + "-api", Name: "api", Type: "web"})
		}
		app.Services = append(app.Services, web)
	}
	return app
}

// moreHostsOf are the more addresses Inframan gives the app's web service,
// by name, as its repository's inframan.yaml names them (auto_domain_names):
// <name>-<app>.prod-1234abcd.inframan.live each; nil for none.
func (f *fakePlatform) moreHostsOf(repo, app string) map[string]string {
	var doc map[string]any
	if yaml.Unmarshal([]byte(f.gh.file(repo, "inframan.yaml")), &doc) != nil {
		return nil
	}
	web, _ := dig(doc, "applications", app, "services", "web").(map[string]any)
	if web == nil {
		web, _ = dig(doc, "services", "web").(map[string]any)
	}
	names, _ := web["auto_domain_names"].([]any)
	var out map[string]string
	for _, n := range names {
		if s, ok := n.(string); ok {
			if out == nil {
				out = map[string]string{}
			}
			out[s] = s + "-" + app + ".prod-1234abcd.inframan.live"
		}
	}
	return out
}

// dig is the value at path of a decoded document.
func dig(doc any, path ...string) any {
	for _, p := range path {
		m, ok := doc.(map[string]any)
		if !ok {
			return nil
		}
		doc = m[p]
	}
	return doc
}

func (f *fakePlatform) hostOf(name string) string {
	if f.webHost != "" {
		return f.webHost
	}
	return "web-" + name + ".prod-1234abcd.inframan.live"
}

func (f *fakePlatform) servedLocked(a *fakeApp) bool {
	if a.builderOnly {
		return false
	}
	for i, sha := range f.gh.mergedSHAs(a.repo) {
		// The merges before the newest one at its making released nothing.
		if i >= a.mergesAtCreate-1 && f.releaseStatusLocked(i, sha, false) == "succeeded" {
			return true
		}
	}
	return false
}

func (f *fakePlatform) Agent(_ context.Context, serviceID string) (inframan.Agent, error) {
	f.mu.Lock()
	if hook := f.onAgent; hook != nil {
		// Every look at any of the builder's agents counts, as when one
		// builder built every step.
		looks := f.allAgentLooks + 1
		f.mu.Unlock()
		hook(looks)
		f.mu.Lock()
	}
	defer f.mu.Unlock()
	f.agentLooks[serviceID]++
	f.allAgentLooks++
	if f.status != "" {
		return inframan.Agent{ServiceID: serviceID, Status: f.status, StatusDetail: f.statusWhy}, nil
	}
	if f.agentLooks[serviceID] <= f.readyAfter {
		return inframan.Agent{ServiceID: serviceID, Status: "not_released", StatusDetail: "No release of it has served yet."}, nil
	}
	// An agent is released with its application: one in the app's own
	// application waits for the app's first release (its database, its
	// images); the builder's own application's first release builds
	// nothing, and is out once it is looked at.
	for _, a := range f.apps {
		if a.builderOnly {
			continue
		}
		for _, svc := range a.app.Services {
			if svc.ID == serviceID && f.firstRelease != "" && f.firstRelease != "succeeded" {
				return inframan.Agent{ServiceID: serviceID, Status: "not_released", StatusDetail: "No release of it has served yet."}, nil
			}
		}
	}
	return inframan.Agent{ServiceID: serviceID, Status: "ready"}, nil
}

func (f *fakePlatform) RunAgent(_ context.Context, serviceID, input string) (inframan.Run, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.runAgentErr) > 0 {
		err := f.runAgentErr[0]
		f.runAgentErr = f.runAgentErr[1:]
		return inframan.Run{}, err
	}
	f.calls = append(f.calls, "RunAgent "+serviceID)
	if strings.HasSuffix(serviceID, "-checker") {
		script := runScript{status: inframan.RunSucceeded, cost: 220_000, polls: 1}
		if f.checkerScript != nil {
			script = *f.checkerScript
		}
		r := &fakeRun{id: fmt.Sprintf("run-%d", len(f.runs)+1), service: serviceID, input: input, script: script, checker: true}
		f.runs = append(f.runs, r)
		return f.viewLocked(r), nil
	}
	script := success
	if len(f.scripts) > 0 {
		script = f.scripts[0]
		f.scripts = f.scripts[1:]
	}
	r := &fakeRun{id: fmt.Sprintf("run-%d", len(f.runs)+1), service: serviceID, input: input, script: script,
		yaml: f.gh.file(f.repoOfLocked(serviceID), "inframan.yaml")}
	if strings.HasPrefix(input, "This run builds ") {
		sr := f.stepsRun
		if len(f.stepsScripts) > 0 {
			sr, f.stepsScripts = f.stepsScripts[0], f.stepsScripts[1:]
		}
		if sr.work == 0 {
			sr.work = 2
		}
		if sr.end == "" {
			sr.end = inframan.RunTimedOut
		}
		if sr.files == 0 {
			sr.files = 6
		}
		r.steps = &sr
	}
	f.runs = append(f.runs, r)
	if f.loseOne {
		f.loseOne = false
		return inframan.Run{}, &sdk.Error{Status: 502, Message: "Bad Gateway"}
	}
	return inframan.Run{ID: r.id, Status: inframan.RunQueued}, nil
}

func (f *fakePlatform) runLocked(id string) (*fakeRun, error) {
	for _, r := range f.runs {
		if r.id == id {
			return r, nil
		}
	}
	return nil, &sdk.Error{Status: 404, Message: "This agent has no run of that ID"}
}

func (f *fakePlatform) viewLocked(r *fakeRun) inframan.Run {
	if r.steps != nil {
		return f.stepsViewLocked(r)
	}
	out := inframan.Run{ID: r.id, Status: inframan.RunRunning, SeveralPRs: f.severalPRs}
	if r.looks <= r.script.polls && !r.stopped {
		return out
	}
	out.Status, out.Error, out.CostMicros, out.Summary = r.script.status, r.script.err, r.script.cost, r.script.summary
	if r.stopped {
		out.Status = inframan.RunCancelled
	}
	if r.checker {
		if !r.reported && f.checkerEnd != nil {
			r.reported = true
			f.checkerEnd(r.id, r.input)
		}
		return out
	}
	if r.script.none != "" {
		ctx := context.Background()
		if b, err := f.st.BuildOfRun(ctx, r.id); err == nil && b.ReportedNone() == "" {
			_ = f.st.PublishNone(ctx, b.ID, b.ReportSeq(), r.script.none)
		}
	}
	if r.script.pr && out.Status == inframan.RunSucceeded {
		if r.pr == nil {
			repo := ""
			for _, a := range f.apps {
				for _, s := range a.app.Services {
					if s.ID == r.service {
						repo = a.repo
					}
				}
			}
			pr := f.gh.openPR(repo, r.script.files)
			f.gh.mu.Lock()
			if r.script.title != "" {
				f.gh.repos[repo].prs[pr.Number].pr.Title = r.script.title
			}
			if len(r.script.paths) > 0 {
				f.gh.repos[repo].prs[pr.Number].pr.Files = append([]string(nil), r.script.paths...)
			}
			f.gh.repos[repo].prs[pr.Number].put = r.script.put
			f.gh.mu.Unlock()
			if r.script.where != "" || len(r.script.screens) > 0 {
				// The builder tells RAK's MCP server of its pull request.
				ctx := context.Background()
				if b, err := f.st.BuildOfRun(ctx, r.id); err == nil {
					_ = f.st.PublishTask(ctx, b.ID, b.ReportSeq(), pr.Number)
					_ = f.st.PublishWhere(ctx, b.ID, b.ReportSeq(), r.script.where, r.script.screens)
				}
			}
			r.pr = &pr
		}
		out.PullRequest = r.pr
	}
	return out
}

func (f *fakePlatform) AgentRun(_ context.Context, runID string) (inframan.Run, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, err := f.runLocked(runID)
	if err != nil {
		return inframan.Run{}, err
	}
	r.looks++
	if r.steps != nil {
		f.stepLocked(r)
	}
	return f.viewLocked(r), nil
}

// repoOfLocked is the repository of an agent's service.
func (f *fakePlatform) repoOfLocked(service string) string {
	for _, a := range f.apps {
		for _, s := range a.app.Services {
			if s.ID == service {
				return a.repo
			}
		}
	}
	return ""
}

// stepLocked moves a steps run on by a look, as the builder would: asking
// for its next task until the answer is ready, then building it, then
// opening its pull request and telling RAK.
func (f *fakePlatform) stepLocked(r *fakeRun) {
	sr := r.steps
	if sr.ended || r.stopped {
		return
	}
	ctx := context.Background()
	b, err := f.st.BuildOfRun(ctx, r.id)
	if err != nil {
		return // not recorded yet
	}
	if sr.working > 0 {
		sr.working--
		if sr.working > 0 {
			return
		}
		if sr.partialAt > 0 && sr.partialAt == len(sr.tasks) && !sr.partialDone {
			// Near a limit: what the task has so far, published unfinished.
			sr.partialDone = true
			pr := f.gh.openPR(f.repoOfLocked(r.service), sr.files)
			pr.Seq, pr.Partial, pr.Draft = len(sr.prs)+1, true, true
			sr.prs = append(sr.prs, pr)
			if sr.saysPartial {
				_ = f.st.PublishTask(ctx, b.ID, sr.seq, pr.Number)
				sr.published = pr.Number
			}
			if sr.finishPartial {
				sr.open, sr.working = &pr, sr.work
				return
			}
			sr.ended, sr.status = true, sr.end
			return
		}
		var pr inframan.PullRequest
		if open := sr.open; open != nil {
			// The run's pull request is still open: the work goes into it,
			// finished (a publish that is not partial).
			sr.open = nil
			if got, err := f.gh.prLocked(f.repoOfLocked(r.service), open.Number); err == nil && got.State == "open" {
				pr = *open
				pr.Partial, pr.Draft = false, false
				for i := range sr.prs {
					if sr.prs[i].Number == pr.Number {
						sr.prs[i].Partial, sr.prs[i].Draft = false, false
					}
				}
			}
		}
		if pr.Number == 0 {
			pr = f.gh.openPR(f.repoOfLocked(r.service), sr.files)
			pr.Seq = len(sr.prs) + 1
			sr.prs = append(sr.prs, pr)
		}
		sr.published = pr.Number
		// RAK's MCP server keeps the builder's word; a write of it that
		// fails loses nothing the run's pull requests do not say.
		_ = f.st.PublishTask(ctx, b.ID, sr.seq, pr.Number)
		if sr.stopAfter > 0 && len(sr.prs) >= sr.stopAfter {
			sr.ended, sr.status = true, sr.end
		}
		return
	}
	// The first task is the run's input; it is asked for all the same, as
	// the builder may.
	a, ready, err := buildtask.Next(ctx, f.st, b, sr.published)
	if err != nil || !ready {
		return
	}
	sr.published = 0
	if a.Task == buildtask.KindDone {
		sr.ended, sr.status = true, inframan.RunSucceeded
		return
	}
	if sr.endAtTask > 0 && len(sr.tasks)+1 >= sr.endAtTask {
		sr.ended, sr.status = true, sr.end
		return
	}
	sr.tasks = append(sr.tasks, a)
	if f.onTask != nil {
		f.onTask(len(sr.tasks), a)
	}
	if sr.strayAt == len(sr.tasks) {
		pr := f.gh.openPR(f.repoOfLocked(r.service), sr.files)
		pr.Seq = len(sr.prs) + 1
		sr.prs = append(sr.prs, pr)
		sr.open = &pr
	}
	sr.seq = b.TaskSeq
	if sr.noneAt == len(sr.tasks) {
		_ = f.st.PublishNone(ctx, b.ID, b.TaskSeq, "The app does it already.")
		return
	}
	sr.working = sr.work
}

// stepsViewLocked is a steps run as get_agent_run reads it.
func (f *fakePlatform) stepsViewLocked(r *fakeRun) inframan.Run {
	sr := r.steps
	out := inframan.Run{ID: r.id, Status: inframan.RunRunning, SeveralPRs: true}
	switch {
	case r.stopped:
		// A run stopped says what it spent as it ends, as any run does.
		out.Status, out.CostMicros = inframan.RunCancelled, sr.cost
	case sr.ended:
		out.Status, out.CostMicros = sr.status, sr.cost
	}
	for i := len(sr.prs) - 1; i >= 0; i-- {
		pr := sr.prs[i]
		if got, err := f.gh.prLocked(f.repoOfLocked(r.service), pr.Number); err == nil {
			switch {
			case got.Merged:
				pr.State = "merged"
			case got.State != "open":
				pr.State = "closed"
			}
		}
		out.PullRequests = append(out.PullRequests, pr)
	}
	if len(out.PullRequests) > 0 {
		newest := out.PullRequests[0]
		out.PullRequest = &newest
	}
	return out
}

func (f *fakePlatform) RunEvents(_ context.Context, runID string, offset int) ([]inframan.RunEvent, int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, err := f.runLocked(runID)
	if err != nil {
		return nil, offset, err
	}
	// The transcript grows as the run is looked at.
	n := len(r.script.events)
	if r.looks < r.script.polls && r.script.polls > 0 {
		n = n * r.looks / r.script.polls
	}
	if offset >= n {
		return nil, offset, nil
	}
	return append([]inframan.RunEvent{}, r.script.events[offset:n]...), n, nil
}

func (f *fakePlatform) StopRun(_ context.Context, runID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, err := f.runLocked(runID)
	if err == nil {
		r.stopped = true
		f.stopped = append(f.stopped, runID)
	}
	return err
}

func (f *fakePlatform) FindRun(_ context.Context, serviceID, marker string) (inframan.Run, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.runs) - 1; i >= 0; i-- {
		if r := f.runs[i]; r.service == serviceID && strings.Contains(r.input, marker) {
			return f.viewLocked(r), true, nil
		}
	}
	return inframan.Run{}, false, nil
}

func (f *fakePlatform) RememberRun(runID, serviceID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.remembered[runID] = serviceID
}

// releaseStatusLocked is the release of the i-th merge's status, the look
// counted when look is set.
func (f *fakePlatform) releaseStatusLocked(i int, sha string, look bool) string {
	if look {
		f.releaseLooks[sha]++
	}
	want := "succeeded"
	if i < len(f.releases) {
		want = f.releases[i]
	}
	if want == "never" || f.releaseLooks[sha] <= f.releaseAfter {
		return "pending"
	}
	return want
}

func (f *fakePlatform) Releases(_ context.Context, appID string) ([]inframan.Release, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "Releases "+appID)
	a, ok := f.apps[appID]
	if !ok {
		return nil, &sdk.Error{Status: 404, Message: "application not found"}
	}
	if a.builderOnly {
		// Its first release; no merge changes its section, so none releases
		// it. RAK's commits of the builders' instructions do, each as
		// builderRelease says (succeeded unless set).
		out := []inframan.Release{{Revision: 1, Status: "succeeded"}}
		for i, sha := range f.gh.instructionSHAs(a.repo) {
			status := "succeeded"
			if f.builderRelease != "" {
				status = f.builderRelease
			}
			out = append([]inframan.Release{{Revision: i + 2, Commit: sha[:7], Status: status}}, out...)
		}
		return out, nil
	}
	out := []inframan.Release{}
	shas := f.gh.mergedSHAs(a.repo)
	// The merges after it was made, each a push that releases it.
	from := a.mergesAtCreate
	for i := len(shas) - 1; i >= from && !f.skipReleases; i-- {
		out = append(out, inframan.Release{Revision: i - from + 2, Commit: shas[i][:7], Status: f.releaseStatusLocked(i, shas[i], true)})
	}
	// Its first release, as it was made, names no commit: the starter's,
	// or, where it was made after a merge, the newest merge's.
	first := f.firstRelease
	if k := a.mergesAtCreate; k > 0 {
		first = f.releaseStatusLocked(k-1, shas[k-1], true)
	} else if first == "" {
		first = "succeeded"
	}
	out = append(out, inframan.Release{Revision: 1, Status: first})
	return out, nil
}

func (f *fakePlatform) SkippedRelease(_ context.Context, appID, commit string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "SkippedRelease "+appID)
	a, ok := f.apps[appID]
	if !ok || !f.skipReleases {
		return false, nil
	}
	shas := f.gh.mergedSHAs(a.repo)
	for i := a.mergesAtCreate; i < len(shas); i++ {
		if shas[i] == commit {
			return true, nil
		}
	}
	return false, nil
}

// callsWith is what was asked of the platform that begins with prefix.
func (f *fakePlatform) callsWith(prefix string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			out = append(out, c)
		}
	}
	return out
}

// callsBefore is what was asked of the platform before the first call that
// begins with prefix (all of it, where none does).
func (f *fakePlatform) callsBefore(prefix string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			return append([]string{}, f.calls[:i]...)
		}
	}
	return append([]string{}, f.calls...)
}

func (f *fakePlatform) ReleaseFailure(_ context.Context, appID string, revision int) (string, error) {
	f.mu.Lock()
	f.calls = append(f.calls, "ReleaseFailure "+appID)
	f.mu.Unlock()
	return fmt.Sprintf("Release %d (Push (main, abc1234)) failed.\n\nService web: step \"Build image\" (build) failed.\nsrc/App.jsx: Unexpected token (12:4)\nnpm ERR! build failed\n", revision), nil
}

func (f *fakePlatform) Deactivate(context.Context, string) error { return nil }

func (f *fakePlatform) inputs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, r := range f.runs {
		out = append(out, r.input)
	}
	return out
}

// env is a project with an accepted spec and its first build queued, and
// everything a build reaches.
type env struct {
	t      *testing.T
	clock  *clock
	st     *storefake.Store
	gh     *fakeGitHub
	pf     *fakePlatform
	smoke  *httptest.Server
	health atomic.Int32 // what /api/health answers
	// healthBodies are what /api/health says, one an ask, the last kept:
	// none, it says nothing.
	healthMu     sync.Mutex
	healthBodies []string
	page         atomic.Int32 // what / answers
	schema       atomic.Int32 // what /api/_schema answers (200 where unset)
	// pathsMu guards paths, every path the smoke stage asked, in order.
	pathsMu sync.Mutex
	paths   []string
	asked   atomic.Value // the host the smoke stage asked
	project store.Project
	spec    store.Spec
	build   store.Build
	real    bool
	// stepsInOneRun is Config.StepsInOneRun.
	stepsInOneRun   bool
	acceptanceFirst bool
	// freeDB is Config.FreeDBInstall: the shared Postgres every app's
	// server uses, testSharedDB as on Prod; "" for a RAK with none.
	freeDB string
	// ownDB is Config.OwnAppDatabases: each app's server given a database
	// of its own, declared in its inframan.yaml.
	ownDB bool
	// engineImage is what Config.EngineImage answers (testEngineImage
	// where ""), and engineErr its error where set.
	engineImage string
	engineErr   error
	engineReads atomic.Int32
}

// testSharedDB is the shared Postgres install every app's server uses, as
// RAK_FREE_DB_INSTALL names it on Prod.
const testSharedDB = "rak-free-apps"

// testEngineImage is RAK's engine's image as its engine service serves it.
const testEngineImage = "asia-south1-docker.pkg.dev/og-inframan/prod-f498af8b-registry/engine:019c91af658d45cc@sha256:" +
	"b4f7fb808552e88f4ab04a421f3858fdb8a0fa43657966d3343900511caa242d"

const specMarkdown = "# Ana's Bakery\n\nCustomers order cakes online; Ana sees the orders.\n"

// newEnv is a project, "Bakery", with an accepted spec of the same title
// (so it keeps its slug, bakery: nameFromPlan) and its first build queued.
func newEnv(t *testing.T) *env {
	t.Helper()
	e := newBareEnv(t)
	ctx := context.Background()
	e.spec, _ = e.st.ProposeSpec(ctx, e.project.ID, store.SpecWebApp, "Bakery", "Cakes, ordered online.", specMarkdown, nil)
	e.spec, _ = e.st.AcceptSpec(ctx, e.spec.ID)
	var err error
	e.build, err = e.st.CreateBuild(ctx, store.Build{ProjectID: e.project.ID, Kind: store.BuildInitial, SpecID: e.spec.ID})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// newBareEnv is a project, chatting, and everything a build reaches.
func newBareEnv(t *testing.T) *env {
	t.Helper()
	// A Pro project's steps are checked (plans.Plan.Checker), which these
	// tests are not about: they leave them unchecked, and the tests of the
	// checker put a project on a plan they check (Showcase), or check Pro's
	// (TestAProProjectsStepIsChecked).
	checks := planChecks
	planChecks = func(p plans.Plan) bool { return p.Checker && p.ID != plans.Pro }
	t.Cleanup(func() { planChecks = checks })
	e := &env{t: t, clock: newClock(), freeDB: testSharedDB}
	e.health.Store(200)
	e.page.Store(200)
	e.st = storefake.New(e.clock.Now)
	e.gh = newFakeGitHub()
	e.pf = newFakePlatform(e.gh)
	e.pf.st = e.st
	e.smoke = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e.pathsMu.Lock()
		e.paths = append(e.paths, r.URL.Path)
		e.pathsMu.Unlock()
		switch r.URL.Path {
		case "/":
			w.WriteHeader(int(e.page.Load()))
		case "/api/health":
			e.healthMu.Lock()
			body := ""
			if len(e.healthBodies) > 0 {
				body = e.healthBodies[0]
				if len(e.healthBodies) > 1 {
					e.healthBodies = e.healthBodies[1:]
				}
			}
			e.healthMu.Unlock()
			w.WriteHeader(int(e.health.Load()))
			_, _ = w.Write([]byte(body))
		case "/healthz":
			w.WriteHeader(200)
		case "/api/_schema":
			if code := e.schema.Load(); code != 0 && code != 200 {
				w.WriteHeader(int(code))
				_, _ = w.Write([]byte(`{"error":"starting"}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"collections":{"products":{},"orders":{}}}`))
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(e.smoke.Close)
	ctx := context.Background()
	u, _ := e.st.UpsertGoogleUser(ctx, "ana@bakery.example", "Ana", "sub-ana")
	e.wellOff(u.ID)
	e.project, _ = e.st.CreateProject(ctx, u.ID, "Bakery")
	return e
}

// wellOff puts a customer on Pro, with credits for every run a test makes:
// the agents and hosting every repository had before plans, and a build
// never held for credits (credits_test.go holds them).
func (e *env) wellOff(userID string) {
	e.t.Helper()
	ctx := context.Background()
	until := e.clock.Now().AddDate(100, 0, 0)
	if _, _, err := e.st.SetPlan(ctx, userID, plans.Pro, &until, e.clock.Now()); err != nil {
		e.t.Fatal(err)
	}
	// A test of the real clock reads its credits now, past the test clock's
	// period, maybe: credits are given at both.
	for i, at := range []time.Time{e.clock.Now(), time.Now()} {
		if _, _, err := e.st.Charge(ctx, store.CreditEntry{UserID: userID, Milli: -1000 * plans.MilliPerCredit,
			Ref: store.RefAdmin, RefID: fmt.Sprintf("well-off-%s-%d", userID, i), Note: "Given by a test"}, at); err != nil {
			e.t.Fatal(err)
		}
	}
}

// RAK Kit, as the tests' orchestrator knows it.
const (
	testKitURL    = "https://kit.rak.example"
	testKitSecret = "a-secret-the-kit-is-given-too-of-forty"
)

func (e *env) config(worker string) Config {
	cfg := Config{
		StepsInOneRun:    e.stepsInOneRun,
		AcceptanceFirst:  e.acceptanceFirst,
		FreeDBInstall:    e.freeDB,
		OwnAppDatabases:  e.ownDB,
		InfrastructureID: "infra-prod", Branch: "main", Worker: worker, Poll: 10 * time.Second,
		PipelineID: "pl-rak", GitHubAppID: "3",
		KitURL: testKitURL, KitKeySecret: []byte(testKitSecret),
		EngineImage: func(context.Context) (string, error) {
			e.engineReads.Add(1)
			if e.engineErr != nil {
				return "", e.engineErr
			}
			if e.engineImage != "" {
				return e.engineImage, nil
			}
			return testEngineImage, nil
		},
		Now: e.clock.Now, Sleep: e.clock.Sleep,
		HTTP: e.smoke.Client(),
		SmokeURL: func(host, path string) string {
			e.asked.Store(host)
			return e.smoke.URL + path
		},
	}
	if e.real {
		cfg.Now, cfg.Sleep, cfg.Poll = nil, nil, time.Millisecond
	}
	return cfg
}

// appsPerProject is how many applications a project has: the app's and the
// builder's, or one holding both for a repository from before.
func (e *env) appsPerProject() int {
	if e.pf.oneApp {
		return 1
	}
	return 2
}

// builderAppID is the project's builder application, once made: "" for a
// repository from before, whose one application holds the builder.
func (e *env) builderAppID() string {
	if e.pf.oneApp {
		return ""
	}
	return "app-bakery-builder"
}

// stepsServiceID is the project's steps agent, once made: "" for a
// repository from before, whose one builder builds every step.
func (e *env) stepsServiceID() string {
	if e.pf.oneApp || e.pf.oldBuilder {
		return ""
	}
	return "svc-bakery-steps"
}

func (e *env) engine(worker string) *Engine {
	return New(e.config(worker), e.st, e.pf, e.gh)
}

// runAll advances every build there is until none is left to claim, as
// replicas would; it fails the test when a build stops short.
func (e *env) runAll(eng *Engine) {
	e.t.Helper()
	for i := 0; i < 20; i++ {
		ok, err := eng.RunOnce(context.Background())
		if err != nil {
			e.t.Fatalf("a build stopped short: %v", err)
		}
		if !ok {
			return
		}
	}
	e.t.Fatal("builds did not end")
}

func (e *env) reload() (store.Project, store.Build) {
	e.t.Helper()
	ctx := context.Background()
	p, err := e.st.Project(ctx, e.project.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	b, err := e.st.Build(ctx, e.build.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	return p, b
}

func (e *env) events(buildID string) []store.BuildEvent {
	evs, err := e.st.BuildEvents(context.Background(), buildID, 0)
	if err != nil {
		e.t.Fatal(err)
	}
	return evs
}

func (e *env) messages(buildID string) []string {
	var out []string
	for _, ev := range e.events(buildID) {
		out = append(out, string(ev.Stage)+": "+ev.Message)
	}
	return out
}

func (e *env) builds() []store.Build {
	bs, err := e.st.BuildsOf(context.Background(), e.project.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	// Oldest first.
	for i, j := 0, len(bs)-1; i < j; i, j = i+1, j-1 {
		bs[i], bs[j] = bs[j], bs[i]
	}
	return bs
}

func hasLine(lines []string, want string) bool {
	for _, l := range lines {
		if strings.Contains(l, want) {
			return true
		}
	}
	return false
}

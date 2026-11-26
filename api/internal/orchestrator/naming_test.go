package orchestrator

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/githubapp"
	"github.com/og-inframan/rak/api/internal/kit"
	"github.com/og-inframan/rak/api/internal/store"
)

// A project is made with the customer's first words as its name; it is named
// from its plan's title before anything is made under its slug.

const firstWords = "a website for a jewellery store"

// newNamedEnv is a project named firstWords with its first build queued: of
// an accepted spec titled title, or, with no title, the background build of
// a project with no spec.
func newNamedEnv(t *testing.T, title string) *env {
	t.Helper()
	e := newBareEnv(t)
	ctx := context.Background()
	u, _ := e.st.UpsertGoogleUser(ctx, "sam@salon.example", "Sam", "sub-sam")
	e.wellOff(u.ID)
	var err error
	if e.project, err = e.st.CreateProject(ctx, u.ID, firstWords); err != nil {
		t.Fatal(err)
	}
	if title == "" {
		if e.build, _, err = e.st.PrewarmBuild(ctx, e.project.ID); err != nil {
			t.Fatal(err)
		}
		return e
	}
	e.spec, _ = e.st.ProposeSpec(ctx, e.project.ID, title, "Haircuts, booked online.", "# "+title+"\n", nil)
	e.spec, _ = e.st.AcceptSpec(ctx, e.spec.ID)
	if e.build, err = e.st.CreateBuild(ctx, store.Build{ProjectID: e.project.ID, Kind: store.BuildInitial, SpecID: e.spec.ID}); err != nil {
		t.Fatal(err)
	}
	return e
}

// repos is the names of the repositories made.
func (e *env) repos() []string {
	e.gh.mu.Lock()
	defer e.gh.mu.Unlock()
	var out []string
	for name := range e.gh.repos {
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

func TestAProjectIsNamedFromItsPlanBeforeItsRepositoryIsMade(t *testing.T) {
	e := newNamedEnv(t, "Snip & Shine")
	if e.project.Slug != "a-website-for-a-jewellery-store" {
		t.Fatalf("the project is made as %q", e.project.Slug)
	}
	e.runAll(e.engine("w1"))
	p, b := e.reload()
	if p.Name != "Snip & Shine" || p.Slug != "snip-shine" || p.RepoFullName != "rak-apps/snip-shine" || p.Status != store.ProjectLive {
		t.Fatalf("project %+v", p)
	}
	// Nothing was made under the first words: the repository, the template's
	// RAK Kit key, the applications and the address are the plan's.
	if got := e.repos(); !slices.Equal(got, []string{"rak-apps/snip-shine"}) {
		t.Fatalf("repositories %v", got)
	}
	yaml := e.gh.file("rak-apps/snip-shine", "inframan.yaml")
	for _, want := range []string{"  snip-shine:\n", "  snip-shine-builder:\n", "API_URL: service/snip-shine/api",
		`RAK_KIT_KEY: "` + kit.AppKey([]byte(testKitSecret), "snip-shine") + `"`} {
		if !strings.Contains(yaml, want) {
			t.Errorf("the repository's inframan.yaml does not say %q", want)
		}
	}
	if strings.Contains(yaml, "jewellery") || !strings.HasPrefix(e.gh.file("rak-apps/snip-shine", "README.md"), "# snip-shine\n") {
		t.Errorf("the template was made under the first words")
	}
	if len(e.pf.made) != 2 || e.pf.made[0].Name != "snip-shine-builder" || e.pf.made[1].Name != "snip-shine" ||
		e.pf.made[1].Repository != "rak-apps/snip-shine" {
		t.Fatalf("applications made %+v", e.pf.made)
	}
	if p.LiveURL != "https://web-snip-shine.prod-1234abcd.inframan.live" {
		t.Fatalf("live at %q", p.LiveURL)
	}
	lines := e.messages(b.ID)
	if i, j := slices.Index(lines, "repo: Named the app snip-shine, after its plan."), slices.Index(lines, "repo: Making the app's repository."); i < 0 || j < i {
		t.Fatalf("events %v", lines)
	}
}

func TestAPlansNameTakenGetsAFreeSlug(t *testing.T) {
	e := newNamedEnv(t, "Snip & Shine")
	ctx := context.Background()
	other, _ := e.st.UpsertGoogleUser(ctx, "ana@other.example", "Ana", "sub-other")
	if taken, _ := e.st.CreateProject(ctx, other.ID, "Snip & Shine"); taken.Slug != "snip-shine" {
		t.Fatalf("the other project is %q", taken.Slug)
	}
	e.runAll(e.engine("w1"))
	p, _ := e.reload()
	if p.Name != "Snip & Shine" || p.Slug != "snip-shine-2" || p.RepoFullName != "rak-apps/snip-shine-2" {
		t.Fatalf("project %+v", p)
	}
}

// A build begun again once the repository is made (a retry, a first build
// after one that failed, a project from before) keeps the name it has.
func TestAProjectWithItsRepositoryKeepsItsName(t *testing.T) {
	e := newNamedEnv(t, "Snip & Shine")
	ctx := context.Background()
	repo, _ := e.gh.CreateRepo(ctx, e.project.Slug, githubapp.MadeByRAK+" for "+firstWords+".")
	p := e.project1()
	p.RepoFullName = repo.FullName
	if err := e.st.UpdateProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.RenameProjectSlug(ctx, p.ID, "Snip & Shine"); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("a project with its repository was renamed: %v", err)
	}
	e.runAll(e.engine("w1"))
	p, b := e.reload()
	if p.Name != firstWords || p.Slug != "a-website-for-a-jewellery-store" || p.RepoFullName != "rak-apps/a-website-for-a-jewellery-store" ||
		p.Status != store.ProjectLive {
		t.Fatalf("project %+v", p)
	}
	if len(e.pf.made) != 2 || e.pf.made[1].Name != "a-website-for-a-jewellery-store" || hasLine(e.messages(b.ID), "Named the app") {
		t.Fatalf("made %+v, events %v", e.pf.made, e.messages(b.ID))
	}
}

// The background build, begun as a palette is chosen, is named from the
// plan proposed; with none, it keeps the first words.
func TestTheBackgroundBuildIsNamedFromThePlanProposed(t *testing.T) {
	e := newNamedEnv(t, "")
	ctx := context.Background()
	if _, err := e.st.ProposeSpec(ctx, e.project.ID, "Snip & Shine", "Haircuts.", "# Snip & Shine\n", nil); err != nil {
		t.Fatal(err)
	}
	e.runAll(e.engine("w1"))
	p := e.project1()
	if b := e.build1(e.build.ID); b.Stage != store.StageGo || b.Status != store.BuildQueued {
		t.Fatalf("the background build is %+v", b)
	}
	if p.Name != "Snip & Shine" || p.Slug != "snip-shine" || p.RepoFullName != "rak-apps/snip-shine" || p.Status != store.ProjectSpecProposed {
		t.Fatalf("project %+v", p)
	}
}

func TestAProjectWithNoPlanKeepsItsName(t *testing.T) {
	e := newNamedEnv(t, "")
	e.runAll(e.engine("w1"))
	p := e.project1()
	if p.Name != firstWords || p.Slug != "a-website-for-a-jewellery-store" || p.RepoFullName != "rak-apps/a-website-for-a-jewellery-store" {
		t.Fatalf("project %+v", p)
	}
}

// A plan of the name the project has renames nothing.
func TestAPlanOfTheProjectsNameRenamesNothing(t *testing.T) {
	e := newEnv(t)
	writes := 0
	e.st.Fail = func(method string) error {
		if method == "RenameProjectSlug" {
			writes++
		}
		return nil
	}
	e.runAll(e.engine("w1"))
	_, b := e.reload()
	e.checkLive(b, 1, 1)
	if writes != 0 {
		t.Fatalf("the project was renamed %d times", writes)
	}
}

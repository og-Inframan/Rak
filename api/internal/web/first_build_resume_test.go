package web

import (
	"context"
	"testing"

	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// A first build that stopped part-way, tried again from the step not live by
// its owner or by RAK's support (first_build_resume.go).

// stoppedFirstBuild is a project of a spec of three steps whose step 1 went
// live and whose step 2 failed, as a cluster that could not be reached
// leaves it.
func stoppedFirstBuild(t *testing.T, r *rig, c *customer, name string) store.Project {
	t.Helper()
	ctx := context.Background()
	pr := c.project(name)
	sp := must(r.pg.ProposeSpec(ctx, pr.ID, store.SpecWebApp, name, "s", "m",
		[]store.Step{{Title: "Classes"}, {Title: "Fees"}, {Title: "Reports"}}))
	if _, _, err := r.pg.QueueSpecBuild(ctx, sp.ID); err != nil {
		t.Fatal(err)
	}
	r.finish(pr.ID, store.BuildSucceeded, "", store.Build{Kind: store.BuildStep, SpecID: sp.ID, Step: 2})
	r.finish(pr.ID, store.BuildFailed, "The run could not be started: connect to the cluster: i/o timeout", store.Build{})
	p := must(r.store.Project(ctx, pr.ID))
	p.Status, p.LiveURL, p.Error = store.ProjectLive, "https://web-"+name+".example", "Step 2 did not go live."
	if err := r.store.UpdateProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	return p
}

// resumeOf is the project's first_build_resume as path reads it.
func resumeOf(t *testing.T, c *customer, path string) map[string]any {
	t.Helper()
	var out map[string]any
	if status := c.do("GET", path, nil, &out); status != 200 {
		t.Fatalf("GET %s %d", path, status)
	}
	got, _ := out["first_build_resume"].(map[string]any)
	return got
}

// The owner tries the stopped build again from step 2: the read says it can,
// the build is queued and the project changing, the chat says so, and a
// second press while it is queued is refused, as is one with nothing
// stopped.
func TestTheOwnerTriesAStoppedFirstBuildAgain(t *testing.T) {
	r := newRig(t, options{})
	ctx := context.Background()
	c := r.customer("saathi@example.com")
	pr := stoppedFirstBuild(t, r, c, "saathi")
	path := "/api/projects/" + pr.ID + "/build/resume"

	if got := resumeOf(t, c, "/api/projects/"+pr.ID); got["step"] != float64(2) || got["steps"] != float64(3) {
		t.Fatalf("the project's read %v", got)
	}
	var out map[string]any
	status := c.do("POST", path, nil, &out)
	build, _ := out["build"].(map[string]any)
	if status != 202 || build["kind"] != "step" || build["step"] != float64(2) || build["status"] != "queued" {
		t.Fatalf("tried again: %d %v", status, out)
	}
	if p := must(r.store.Project(ctx, pr.ID)); p.Status != store.ProjectChanging || p.Error != "" {
		t.Fatalf("project %s %q", p.Status, p.Error)
	}
	if note := lastNote(t, r, pr.ID); note.Role != store.RoleSystem || note.Text != "Build tried again: RAK builds step 2 again." {
		t.Fatalf("the chat's note %+v", note)
	}
	if got := resumeOf(t, c, "/api/projects/"+pr.ID); got != nil {
		t.Fatalf("a queued build read as stopped: %v", got)
	}
	if status, code := c.refused("POST", path, nil); status != 409 || code != "build_running" {
		t.Fatalf("pressed twice: %d %s", status, code)
	}
	r.finish(pr.ID, store.BuildSucceeded, "", store.Build{Kind: store.BuildStep, SpecID: build["spec_id"].(string), Step: 3})
	r.finish(pr.ID, store.BuildSucceeded, "", store.Build{})
	if status, code := c.refused("POST", path, nil); status != 409 || code != "nothing_to_resume" {
		t.Fatalf("every step live: %d %s", status, code)
	}

	// Another's project is not there to them; a project that never built has
	// nothing to try again.
	other := r.customer("other@example.com")
	if status, code := other.refused("POST", path, nil); status != 404 {
		t.Fatalf("another's project: %d %s", status, code)
	}
	fresh := other.project("fresh")
	if status, code := other.refused("POST", "/api/projects/"+fresh.ID+"/build/resume", nil); status != 409 || code != "nothing_to_resume" {
		t.Fatalf("no build: %d %s", status, code)
	}
	if got := resumeOf(t, other, "/api/projects/"+fresh.ID); got != nil {
		t.Fatalf("a project of no build %v", got)
	}
}

// Trying a stopped build again needs the plan's credits to build, as any
// build does.
func TestTryingAStoppedFirstBuildAgainNeedsCredits(t *testing.T) {
	r := newRig(t, options{})
	ctx := context.Background()
	c := r.customer("short@example.com")
	pr := stoppedFirstBuild(t, r, c, "short")
	c.spend(c.balance() - plans.MinToBuildLite + 1)
	status, out := c.refusedWith("POST", "/api/projects/"+pr.ID+"/build/resume", nil)
	if status != 402 || out["code"] != "out_of_credits" {
		t.Fatalf("short of credits: %d %v", status, out)
	}
	if _, err := r.store.ActiveBuild(ctx, pr.ID); err == nil {
		t.Fatal("a refused build was queued")
	}
	c.spend(-1)
	if status, out := c.refusedWith("POST", "/api/projects/"+pr.ID+"/build/resume", nil); status != 202 {
		t.Fatalf("with the credits: %d %v", status, out)
	}
}

// RAK's support tries the stopped build again for the owner: the admin's
// project read says it can, the customer cannot use the admin's route, and
// the build is queued, said in the chat as support's and kept in the audit
// log.
func TestAnAdminTriesAStoppedFirstBuildAgain(t *testing.T) {
	r, boss, _ := adminRig(t)
	ctx := context.Background()
	owner := r.customer("owner@example.com")
	pr := stoppedFirstBuild(t, r, owner, "school")
	path := "/api/admin/projects/" + pr.ID + "/build/resume"

	if got := resumeOf(t, boss, "/api/admin/projects/"+pr.ID); got["step"] != float64(2) || got["steps"] != float64(3) {
		t.Fatalf("the admin's read %v", got)
	}
	if status, code := owner.refused("POST", path, nil); status != 404 || code != "not_found" {
		t.Fatalf("the customer used the admin's route: %d %s", status, code)
	}
	if _, err := r.store.ActiveBuild(ctx, pr.ID); err == nil {
		t.Fatal("a refused request queued a build")
	}
	var out map[string]any
	status := boss.do("POST", path, nil, &out)
	build, _ := out["build"].(map[string]any)
	if status != 202 || build["step"] != float64(2) || build["project_id"] != pr.ID {
		t.Fatalf("tried again: %d %v", status, out)
	}
	if note := lastNote(t, r, pr.ID); note.Text != "Build tried again by RAK support, on your behalf: RAK builds step 2 again." {
		t.Fatalf("the chat's note %+v", note)
	}
	rows := auditRows(t, boss, "?action=build.resume")
	if len(rows) != 1 || rows[0]["project_id"] != pr.ID || rows[0]["user_id"] != owner.user.ID {
		t.Fatalf("the audit log %+v", rows)
	}
	if d := detailsOf(t, rows[0]); d["build_id"] != build["id"] || d["step"] != float64(2) {
		t.Fatalf("the audit row's details %v", d)
	}
	if got := resumeOf(t, boss, "/api/admin/projects/"+pr.ID); got != nil {
		t.Fatalf("a queued build read as stopped: %v", got)
	}
	if status, code := boss.refused("POST", path, nil); status != 409 || code != "build_running" {
		t.Fatalf("pressed twice: %d %s", status, code)
	}
	if status, code := boss.refused("POST", "/api/admin/projects/a0000000-0000-0000-0000-000000000000/build/resume", nil); status != 404 {
		t.Fatalf("no project: %d %s", status, code)
	}
}

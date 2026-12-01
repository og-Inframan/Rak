package web

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/store"
)

// A project's versions and going back to one (versions.go).

func TestVersionsAndGoingBack(t *testing.T) {
	r := newRig(t, options{})
	ctx := context.Background()
	c := r.customer("ana@bakery.example")
	pr := r.liveProject(c, "bakery")
	pr.RepoFullName, pr.AppID = "rak-apps/bakery", "app-bakery"
	if err := r.store.UpdateProject(ctx, pr); err != nil {
		t.Fatal(err)
	}
	if err := r.pg.SetProjectBackend(ctx, pr.ID, store.BackendEngine); err != nil {
		t.Fatal(err)
	}
	t0 := time.Now().Add(-time.Hour)
	add := func(title string, sha string, backend store.Backend, at time.Duration) store.Version {
		v, err := r.pg.AddVersion(ctx, store.Version{ProjectID: pr.ID, Kind: store.VersionStep, Title: title,
			Commit: strings.Repeat(sha, 40), Backend: backend, LiveAt: t0.Add(at)})
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	first := add("Step 1 of 3: Home", "a", store.BackendNone, 0)
	second := add("Step 2 of 3: Orders", "b", store.BackendEngine, time.Minute)
	third := add("Step 3 of 3: Admin", "c", store.BackendEngine, 2*time.Minute)

	var got struct {
		Versions []versionView
		Restore  *restoreView
		Busy     bool
	}
	if status := c.do("GET", "/api/projects/"+pr.ID+"/versions", nil, &got); status != 200 {
		t.Fatalf("versions %d", status)
	}
	if len(got.Versions) != 3 || got.Restore != nil || got.Busy {
		t.Fatalf("versions %+v", got)
	}
	v3, v2, v1 := got.Versions[0], got.Versions[1], got.Versions[2]
	if v3.ID != third.ID || !v3.Live || v3.CanGoBack || v2.ID != second.ID || !v2.CanGoBack || v2.Live ||
		v1.CanGoBack || !strings.Contains(v1.WhyNot, "server and database") {
		t.Fatalf("versions %+v", got.Versions)
	}

	// Another customer's project is no one's to see or change.
	other := r.customer("bob@salon.example")
	if status, _ := other.refused("GET", "/api/projects/"+pr.ID+"/versions", nil); status != 404 {
		t.Fatalf("another's versions %d", status)
	}
	if status, _ := other.refused("POST", "/api/projects/"+pr.ID+"/versions/"+second.ID+"/restore", nil); status != 404 {
		t.Fatalf("another's going back %d", status)
	}
	// What cannot be gone back to says why.
	if status, code := c.refused("POST", "/api/projects/"+pr.ID+"/versions/"+third.ID+"/restore", nil); status != 409 || code != "not_restorable" {
		t.Fatalf("the live version %d %s", status, code)
	}
	if status, code := c.refused("POST", "/api/projects/"+pr.ID+"/versions/"+first.ID+"/restore", nil); status != 409 || code != "not_restorable" {
		t.Fatalf("before the server %d %s", status, code)
	}
	if status, code := c.refused("POST", "/api/projects/"+pr.ID+"/versions/"+store.Version{}.ID+"nope/restore", nil); status != 404 || code != "version_not_found" {
		t.Fatalf("no version %d %s", status, code)
	}

	var made struct {
		Restore restoreView
		Build   store.Build
	}
	if status := c.do("POST", "/api/projects/"+pr.ID+"/versions/"+second.ID+"/restore", nil, &made); status != 202 {
		t.Fatalf("go back %d", status)
	}
	if made.Build.Kind != store.BuildRestore || made.Restore.To != "Step 2 of 3: Orders" || made.Restore.Status != store.RestoreRunning {
		t.Fatalf("went back %+v", made)
	}
	// While it runs: nothing else can be gone back to.
	if status, code := c.refused("POST", "/api/projects/"+pr.ID+"/versions/"+second.ID+"/restore", nil); status != 409 || code != "build_running" {
		t.Fatalf("a second going back %d %s", status, code)
	}
	c.do("GET", "/api/projects/"+pr.ID+"/versions", nil, &got)
	if !got.Busy || got.Restore == nil || got.Restore.Status != store.RestoreRunning || got.Restore.To != "Step 2 of 3: Orders" ||
		got.Versions[1].CanGoBack || got.Versions[1].WhyNot != waitBuildWords {
		t.Fatalf("while it runs %+v", got)
	}
}

package web

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// An Android app's builds (docs/plans/android-app.md, Builds): packaged on
// the server apart from the page that asked, so a page refreshed or closed
// meanwhile loses nothing, and its file kept a day to download.

type androidStartJSON struct {
	Android androidView      `json:"android"`
	Build   androidBuildView `json:"build"`
	Started bool             `json:"started"`
}

// startBuild asks for a build, as the card's Build does.
func (c *customer) startBuild(projectID, kind string) (int, androidStartJSON) {
	c.rig.t.Helper()
	var out androidStartJSON
	status := c.do("POST", "/api/projects/"+projectID+"/android/builds", map[string]string{"kind": kind}, &out)
	return status, out
}

// waitJobs waits for every build under way to end.
func (r *androidRig) waitJobs() {
	r.t.Helper()
	done := make(chan struct{})
	go func() { r.server.android.jobs.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		r.t.Fatal("an Android build did not end")
	}
}

func buildOf(v androidView, kind string) (androidBuildView, bool) {
	for _, b := range v.Builds {
		if b.Kind == kind {
			return b, true
		}
	}
	return androidBuildView{}, false
}

func TestABuildIsMadeApartFromThePageAndItsFileKept(t *testing.T) {
	r := newAndroidRig(t, plans.GoLive)
	c := r.customer("rosa@example.com")
	pr := r.liveProject(c, "Apni Dukaan")
	pkg := "live.inframan." + strings.ReplaceAll(pr.Slug, "-", "")
	release := r.svc.hold()

	status, out := c.startBuild(pr.ID, "apk")
	if status != 202 || !out.Started || out.Build.Status != "building" || out.Build.Kind != "apk" || out.Build.VersionName != "1.0.0" {
		t.Fatalf("started: %d %+v", status, out)
	}
	// The page goes away (refreshed): the card read again shows the build
	// under way, and a second ask, of either kind, is the same build.
	if b, ok := buildOf(c.androidCard(pr.ID), "apk"); !ok || b.ID != out.Build.ID || b.Status != "building" || b.DownloadURL != "" {
		t.Fatalf("the card while it builds: %+v", c.androidCard(pr.ID).Builds)
	}
	if status, again := c.startBuild(pr.ID, "aab"); status != 200 || again.Started || again.Build.ID != out.Build.ID {
		t.Fatalf("a second ask: %d %+v", status, again)
	}
	release()
	r.waitJobs()

	// Ready: the card offers the file, which is the service's, signed with
	// the key made for the app; the package is fixed and the site's
	// assetlinks.json written, as a download always did.
	b, ok := buildOf(c.androidCard(pr.ID), "apk")
	if !ok || b.Status != "ready" || b.DownloadURL == "" || b.Filename != pr.Slug+"-1.0.0.apk" || b.ExpiresAt == nil ||
		b.Size != int64(len("APK of "+pkg+" signed with P12-1")) {
		t.Fatalf("ready: %+v", b)
	}
	if want := r.clock.now().Add(androidFileKept); b.ExpiresAt.Sub(want).Abs() > time.Minute {
		t.Fatalf("kept until %v, not about %v", b.ExpiresAt, want)
	}
	resp := c.request("GET", b.DownloadURL, nil, false)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || string(body) != "APK of "+pkg+" signed with P12-1" {
		t.Fatalf("the file: %d %q", resp.StatusCode, body)
	}
	if ct, cd, cc := resp.Header.Get("Content-Type"), resp.Header.Get("Content-Disposition"), resp.Header.Get("Cache-Control"); ct != "application/vnd.android.package-archive" ||
		cd != `attachment; filename="`+pr.Slug+`-1.0.0.apk"` || cc != "no-store" {
		t.Fatalf("its headers: %q %q %q", ct, cd, cc)
	}
	v := c.androidCard(pr.ID)
	if !v.Locked || v.UploadSHA256 != fingerprintOf(1) || v.AssetLinks.State != "committed" {
		t.Fatalf("the card after: %+v", v)
	}
	if n := r.gh.committed(); n != 1 {
		t.Fatalf("%d commits", n)
	}

	// Another customer cannot read it.
	eve := r.customer("eve@example.com")
	if resp := eve.request("GET", b.DownloadURL, nil, false); resp.StatusCode != 404 {
		resp.Body.Close()
		t.Fatalf("another customer read the file: %d", resp.StatusCode)
	}
	// Past a day it is gone, and the card offers it no more.
	r.clock.add(androidFileKept + time.Minute)
	if resp := c.request("GET", b.DownloadURL, nil, false); resp.StatusCode != 404 {
		resp.Body.Close()
		t.Fatalf("an expired file: %d", resp.StatusCode)
	}
	if b, _ := buildOf(c.androidCard(pr.ID), "apk"); b.DownloadURL != "" || b.Status != "ready" {
		t.Fatalf("the card after a day: %+v", b)
	}
}

func TestABuildWaitsWhileTheServiceIsBusyAndSaysWhyOneFailed(t *testing.T) {
	r := newAndroidRig(t, plans.GoLive)
	r.server.android.busyWait = 10 * time.Millisecond
	c := r.customer("rosa@example.com")
	pr := r.liveProject(c, "Apni Dukaan")

	// Busy twice, then built.
	r.svc.mu.Lock()
	r.svc.refuse = []androidRefusal{{429, "busy", "building another app", ""}, {429, "busy", "building another app", ""}}
	r.svc.mu.Unlock()
	if status, _ := c.startBuild(pr.ID, "aab"); status != 202 {
		t.Fatalf("started: %d", status)
	}
	r.waitJobs()
	if b, _ := buildOf(c.androidCard(pr.ID), "aab"); b.Status != "ready" || b.DownloadURL == "" {
		t.Fatalf("after the service was busy: %+v", b)
	}
	if _, builds := r.svc.counts(); builds != 3 {
		t.Fatalf("%d builds asked for", builds)
	}

	// Refused: the card says why, its log RAK's alone.
	r.svc.mu.Lock()
	r.svc.refuse = []androidRefusal{{422, "invalid_icon", "The app's icon is not an SVG the service reads", "gradle: secret detail"}}
	r.svc.mu.Unlock()
	if status, _ := c.startBuild(pr.ID, "apk"); status != 202 {
		t.Fatalf("started: %d", status)
	}
	r.waitJobs()
	b, _ := buildOf(c.androidCard(pr.ID), "apk")
	if b.Status != "failed" || b.Error != "The Android app could not be built: The app's icon is not an SVG the service reads." || b.DownloadURL != "" {
		t.Fatalf("failed: %+v", b)
	}
	if strings.Contains(b.Error, "gradle") || !strings.Contains(r.logs.String(), "gradle: secret detail") {
		t.Fatal("the build's log went to the customer, or not to RAK's logs")
	}
	// The bundle built before is still there to download.
	if aab, _ := buildOf(c.androidCard(pr.ID), "aab"); aab.DownloadURL == "" {
		t.Fatalf("the bundle went with the failed APK: %+v", aab)
	}
}

func TestABuildWhoseProcessWentFailsAsStale(t *testing.T) {
	r := newAndroidRig(t, plans.GoLive)
	c := r.customer("rosa@example.com")
	pr := r.liveProject(c, "Apni Dukaan")
	// A build an api that stopped had under way: no job beats for it.
	if _, err := r.server.androidAppMade(context.Background(), pr, androidTarget{Title: pr.Name, URL: pr.LiveURL}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.pg.StartAndroidBuild(context.Background(), store.AndroidBuild{ProjectID: pr.ID, Kind: "apk", VersionCode: 1, VersionName: "1.0.0"},
		time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if b, _ := buildOf(c.androidCard(pr.ID), "apk"); b.Status != "building" {
		t.Fatalf("before it is stale: %+v", b)
	}
	r.clock.add(androidStaleAfter + time.Minute)
	if b, _ := buildOf(c.androidCard(pr.ID), "apk"); b.Status != "failed" || b.Error != store.StaleAndroidBuild {
		t.Fatalf("stale: %+v", b)
	}
	// It can be built again.
	if status, out := c.startBuild(pr.ID, "apk"); status != 202 || !out.Started {
		t.Fatalf("again: %d %+v", status, out)
	}
	r.waitJobs()
}

func TestABuildIsRefusedWhereTheCardIs(t *testing.T) {
	r := newAndroidRig(t, plans.Free)
	c := r.customer("rosa@example.com")
	pr := r.liveProject(c, "Apni Dukaan")
	if status, code := c.refused("POST", "/api/projects/"+pr.ID+"/android/builds", map[string]string{"kind": "apk"}); status != 402 || code != "plan" {
		t.Fatalf("on Free: %d %s", status, code)
	}
	r2 := newAndroidRig(t, plans.GoLive)
	c2 := r2.customer("rosa@example.com")
	pr2 := r2.liveProject(c2, "Apni Dukaan")
	if status, code := c2.refused("POST", "/api/projects/"+pr2.ID+"/android/builds", map[string]string{"kind": "zip"}); status != 400 || code != "invalid_kind" {
		t.Fatalf("a kind that is none: %d %s", status, code)
	}
	if status, code := c2.refused("GET", "/api/projects/"+pr2.ID+"/android/builds/00000000-0000-0000-0000-000000000000/file", nil); status != 404 || code != "not_found" {
		t.Fatalf("a build that is none: %d %s", status, code)
	}
}

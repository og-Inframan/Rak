package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

// A project's Android builds (docs/plans/android-app.md, Builds): one at a
// time, a stopped one failed, a ready one's file kept until it expires or a
// newer one of its kind is ready, and each read by its own project alone.
func TestAProjectsAndroidBuilds(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "rosa@example.com")
	pr := newProject(t, st, u, "Rosa's Bakery")
	other := newProject(t, st, u, "Eve's Shop")
	long := time.Now().Add(-time.Hour)

	apk, started, err := st.StartAndroidBuild(ctx, AndroidBuild{ProjectID: pr.ID, Kind: "apk", VersionCode: 2, VersionName: "1.0.1"}, long)
	if err != nil || !started || apk.Status != AndroidBuilding || apk.VersionCode != 2 || apk.HasFile || apk.FinishedAt != nil {
		t.Fatalf("started %+v %v %v", apk, started, err)
	}
	// One at a time: the second ask is the first build, whatever its kind.
	again, started, err := st.StartAndroidBuild(ctx, AndroidBuild{ProjectID: pr.ID, Kind: "aab", VersionCode: 2, VersionName: "1.0.1"}, long)
	if err != nil || started || again.ID != apk.ID {
		t.Fatalf("a second ask: %+v %v %v", again, started, err)
	}
	// Another project builds apart.
	if _, started, err := st.StartAndroidBuild(ctx, AndroidBuild{ProjectID: other.ID, Kind: "apk", VersionCode: 1, VersionName: "1.0.0"}, long); err != nil || !started {
		t.Fatalf("another project: %v %v", started, err)
	}
	if _, _, err := st.StartAndroidBuild(ctx, AndroidBuild{ProjectID: pr.ID, Kind: "zip", VersionCode: 1, VersionName: "1.0.0"}, long); err == nil {
		t.Fatal("a kind that is none")
	}
	if err := st.BeatAndroidBuild(ctx, apk.ID); err != nil {
		t.Fatal(err)
	}

	// Ready: its file is kept, to its project alone, until it expires.
	now := time.Now()
	expires := now.Add(24 * time.Hour)
	ready, err := st.FinishAndroidBuild(ctx, apk.ID, AndroidFile{Name: "rosa-1.0.1.apk", ContentType: "application/vnd.android.package-archive", Data: []byte("APK one")}, expires)
	if err != nil || ready.Status != AndroidReady || !ready.HasFile || ready.Size != 7 || ready.Filename != "rosa-1.0.1.apk" || ready.FinishedAt == nil {
		t.Fatalf("ready %+v %v", ready, err)
	}
	if _, err := st.FinishAndroidBuild(ctx, apk.ID, AndroidFile{Name: "x.apk", Data: []byte("x")}, expires); !errors.Is(err, ErrNotFound) {
		t.Fatalf("finished twice: %v", err)
	}
	b, data, err := st.AndroidBuildFile(ctx, pr.ID, "", apk.ID, now)
	if err != nil || string(data) != "APK one" || b.ContentType != "application/vnd.android.package-archive" {
		t.Fatalf("the file %+v %q %v", b, data, err)
	}
	if _, _, err := st.AndroidBuildFile(ctx, other.ID, "", apk.ID, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another project's file: %v", err)
	}
	if _, _, err := st.AndroidBuildFile(ctx, pr.ID, "", apk.ID, expires.Add(time.Second)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an expired file: %v", err)
	}

	// A failed build says why, and keeps nothing.
	aab, started, err := st.StartAndroidBuild(ctx, AndroidBuild{ProjectID: pr.ID, Kind: "aab", VersionCode: 2, VersionName: "1.0.1"}, long)
	if err != nil || !started {
		t.Fatalf("the bundle: %v %v", started, err)
	}
	failed, err := st.FailAndroidBuild(ctx, aab.ID, "The Android app could not be built: no icon.")
	if err != nil || failed.Status != AndroidFailed || failed.Error == "" || failed.FinishedAt == nil {
		t.Fatalf("failed %+v %v", failed, err)
	}

	// The newest of each kind; a newer ready APK lets the older file go.
	second, _, err := st.StartAndroidBuild(ctx, AndroidBuild{ProjectID: pr.ID, Kind: "apk", VersionCode: 3, VersionName: "1.0.2"}, long)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.FinishAndroidBuild(ctx, second.ID, AndroidFile{Name: "rosa-1.0.2.apk", Data: []byte("APK two")}, expires); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.AndroidBuildFile(ctx, pr.ID, "", apk.ID, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("the older file is kept: %v", err)
	}
	latest, err := st.LatestAndroidBuilds(ctx, pr.ID, "", long, now)
	if err != nil || len(latest) != 2 {
		t.Fatalf("latest %+v %v", latest, err)
	}
	byKind := map[string]AndroidBuild{}
	for _, b := range latest {
		byKind[b.Kind] = b
	}
	if byKind["apk"].ID != second.ID || !byKind["apk"].HasFile || byKind["aab"].ID != aab.ID || byKind["aab"].Status != AndroidFailed {
		t.Fatalf("latest by kind %+v", byKind)
	}
	// Read once it expired, its file is let go of.
	if latest, err = st.LatestAndroidBuilds(ctx, pr.ID, "", long, expires.Add(time.Minute)); err != nil || latest[1].HasFile && latest[0].HasFile {
		t.Fatalf("after expiry %+v %v", latest, err)
	}
	for _, b := range latest {
		if b.HasFile {
			t.Fatalf("a file kept past its expiry: %+v", b)
		}
	}

	// A build whose process stopped beating fails as stale, and the project
	// may build again.
	stuck, _, err := st.StartAndroidBuild(ctx, AndroidBuild{ProjectID: pr.ID, Kind: "apk", VersionCode: 3, VersionName: "1.0.2"}, long)
	if err != nil {
		t.Fatal(err)
	}
	latest, err = st.LatestAndroidBuilds(ctx, pr.ID, "", time.Now().Add(time.Minute), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range latest {
		if b.ID == stuck.ID && (b.Status != AndroidFailed || b.Error != StaleAndroidBuild) {
			t.Fatalf("a stale build: %+v", b)
		}
	}
	if _, started, err := st.StartAndroidBuild(ctx, AndroidBuild{ProjectID: pr.ID, Kind: "apk", VersionCode: 3, VersionName: "1.0.2"}, long); err != nil || !started {
		t.Fatalf("after a stale one: %v %v", started, err)
	}
	if _, err := st.FinishAndroidBuild(ctx, stuck.ID, AndroidFile{Name: "late.apk", Data: []byte("late")}, expires); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a stale build finished late: %v", err)
	}

	// Deleted with the project.
	if _, err := st.pool.Exec(ctx, "DELETE FROM projects WHERE id = $1", pr.ID); err != nil {
		t.Fatal(err)
	}
	if latest, err := st.LatestAndroidBuilds(ctx, pr.ID, "", long, now); err != nil || len(latest) != 0 {
		t.Fatalf("after the project: %+v %v", latest, err)
	}
}

// Each of a project's apps has builds of its own (docs/plans/several-apps.md):
// its newest of each kind and its files, apart from the main app's; but the
// project builds one at a time, whichever app's.
func TestEachAppsAndroidBuilds(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	pr := newProject(t, st, newUser(t, st, "rosa@example.com"), "Apni Dukaan")
	long := time.Now().Add(-time.Hour)
	now := time.Now()
	expires := now.Add(24 * time.Hour)

	if _, err := st.AndroidBuildUnderWay(ctx, pr.ID, long); !errors.Is(err, ErrNotFound) {
		t.Fatalf("none under way: %v", err)
	}
	mainAPK, started, err := st.StartAndroidBuild(ctx, AndroidBuild{ProjectID: pr.ID, Kind: "apk", VersionCode: 1, VersionName: "1.0.0"}, long)
	if err != nil || !started || mainAPK.App != "" {
		t.Fatalf("the main app's: %+v %v %v", mainAPK, started, err)
	}
	// One at a time in the project: the partner app's ask is the main app's
	// build, said as the main app's.
	again, started, err := st.StartAndroidBuild(ctx, AndroidBuild{ProjectID: pr.ID, App: "partner", Kind: "apk", VersionCode: 1, VersionName: "1.0.0"}, long)
	if err != nil || started || again.ID != mainAPK.ID || again.App != "" {
		t.Fatalf("the partner app's while the main app's builds: %+v %v %v", again, started, err)
	}
	if b, err := st.AndroidBuildUnderWay(ctx, pr.ID, long); err != nil || b.ID != mainAPK.ID {
		t.Fatalf("under way: %+v %v", b, err)
	}
	if _, err := st.FinishAndroidBuild(ctx, mainAPK.ID, AndroidFile{Name: "apni-1.0.0.apk", Data: []byte("main APK")}, expires); err != nil {
		t.Fatal(err)
	}

	partnerAPK, started, err := st.StartAndroidBuild(ctx, AndroidBuild{ProjectID: pr.ID, App: "partner", Kind: "apk", VersionCode: 1, VersionName: "1.0.0"}, long)
	if err != nil || !started || partnerAPK.App != "partner" {
		t.Fatalf("the partner app's: %+v %v %v", partnerAPK, started, err)
	}
	if b, err := st.AndroidBuildUnderWay(ctx, pr.ID, long); err != nil || b.ID != partnerAPK.ID || b.App != "partner" {
		t.Fatalf("the partner app's under way: %+v %v", b, err)
	}
	// Its file leaves the main app's APK as it is.
	if _, err := st.FinishAndroidBuild(ctx, partnerAPK.ID, AndroidFile{Name: "apni-partner-1.0.0.apk", Data: []byte("partner APK")}, expires); err != nil {
		t.Fatal(err)
	}
	if _, data, err := st.AndroidBuildFile(ctx, pr.ID, "", mainAPK.ID, now); err != nil || string(data) != "main APK" {
		t.Fatalf("the main app's file after the partner app's: %q %v", data, err)
	}
	if b, data, err := st.AndroidBuildFile(ctx, pr.ID, "partner", partnerAPK.ID, now); err != nil || string(data) != "partner APK" || b.App != "partner" {
		t.Fatalf("the partner app's file: %+v %q %v", b, data, err)
	}
	// A file is its own app's alone.
	if _, _, err := st.AndroidBuildFile(ctx, pr.ID, "", partnerAPK.ID, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("the partner app's file as the main app's: %v", err)
	}
	if _, _, err := st.AndroidBuildFile(ctx, pr.ID, "partner", mainAPK.ID, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("the main app's file as the partner app's: %v", err)
	}
	if _, _, err := st.AndroidBuildFile(ctx, pr.ID, "Bad-Name", mainAPK.ID, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an app of no name: %v", err)
	}

	// Each app's newest of each kind.
	if latest, err := st.LatestAndroidBuilds(ctx, pr.ID, "", long, now); err != nil || len(latest) != 1 || latest[0].ID != mainAPK.ID {
		t.Fatalf("the main app's: %+v %v", latest, err)
	}
	if latest, err := st.LatestAndroidBuilds(ctx, pr.ID, "partner", long, now); err != nil || len(latest) != 1 || latest[0].ID != partnerAPK.ID || latest[0].App != "partner" {
		t.Fatalf("the partner app's: %+v %v", latest, err)
	}
	if latest, err := st.LatestAndroidBuilds(ctx, pr.ID, "staff", long, now); err != nil || len(latest) != 0 {
		t.Fatalf("an app with none: %+v %v", latest, err)
	}
	// A newer partner APK lets the older partner file go, not the main app's.
	newer, _, err := st.StartAndroidBuild(ctx, AndroidBuild{ProjectID: pr.ID, App: "partner", Kind: "apk", VersionCode: 2, VersionName: "1.0.1"}, long)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.FinishAndroidBuild(ctx, newer.ID, AndroidFile{Name: "apni-partner-1.0.1.apk", Data: []byte("partner APK 2")}, expires); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.AndroidBuildFile(ctx, pr.ID, "partner", partnerAPK.ID, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("the older partner file is kept: %v", err)
	}
	if _, _, err := st.AndroidBuildFile(ctx, pr.ID, "", mainAPK.ID, now); err != nil {
		t.Fatalf("the main app's file went with the partner app's: %v", err)
	}
	if _, err := st.AndroidBuildUnderWay(ctx, pr.ID, long); !errors.Is(err, ErrNotFound) {
		t.Fatalf("none under way once they end: %v", err)
	}

	// A build that stopped beating is no build under way: it fails.
	stuck, _, err := st.StartAndroidBuild(ctx, AndroidBuild{ProjectID: pr.ID, App: "partner", Kind: "aab", VersionCode: 2, VersionName: "1.0.1"}, long)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AndroidBuildUnderWay(ctx, pr.ID, time.Now().Add(time.Minute)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a stale build under way: %v", err)
	}
	if latest, _ := st.LatestAndroidBuilds(ctx, pr.ID, "partner", long, now); len(latest) != 2 {
		t.Fatalf("the partner app's after: %+v", latest)
	} else {
		for _, b := range latest {
			if b.ID == stuck.ID && (b.Status != AndroidFailed || b.Error != StaleAndroidBuild) {
				t.Fatalf("a stale build: %+v", b)
			}
		}
	}
	if _, _, err := st.StartAndroidBuild(ctx, AndroidBuild{ProjectID: pr.ID, App: "Partner", Kind: "apk", VersionCode: 1, VersionName: "1.0.0"}, long); err == nil {
		t.Fatal("a build of an app of no name")
	}
}

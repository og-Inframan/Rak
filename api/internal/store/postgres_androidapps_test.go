package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

var (
	upSHA   = strings.TrimSuffix(strings.Repeat("AB:", 32), ":")
	playSHA = strings.TrimSuffix(strings.Repeat("CD:", 32), ":")
)

// A project's Android app (docs/plans/android-app.md): made once, its
// package one app's alone and fixed once a file is downloaded, its upload
// key kept once, and deleted with its project.
func TestAProjectsAndroidApp(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "rosa@example.com")
	pr := newProject(t, st, u, "Rosa's Bakery")
	other := newProject(t, st, u, "Eve's Shop")

	if _, err := st.AndroidApp(ctx, pr.ID, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("before one is kept: %v", err)
	}
	if _, err := st.AndroidApp(ctx, "nope", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no ID: %v", err)
	}
	a, made, err := st.CreateAndroidApp(ctx, AndroidApp{ProjectID: pr.ID, PackageID: "live.inframan.rosa", AppName: "Rosa's Bakery", LauncherName: "Rosa's"})
	if err != nil || !made || a.VersionCode != 1 || a.VersionName != "1.0.0" || a.Locked() || a.Keystore != nil || a.UploadSHA256 != "" {
		t.Fatalf("made %+v %v %v", a, made, err)
	}
	if again, made, err := st.CreateAndroidApp(ctx, AndroidApp{ProjectID: pr.ID, PackageID: "live.inframan.other", AppName: "x", LauncherName: "x"}); err != nil || made || again.PackageID != "live.inframan.rosa" {
		t.Fatalf("a second create: %+v %v %v", again, made, err)
	}
	if _, _, err := st.CreateAndroidApp(ctx, AndroidApp{ProjectID: other.ID, PackageID: "live.inframan.rosa", AppName: "Eve", LauncherName: "Eve"}); !errors.Is(err, ErrPackageTaken) {
		t.Fatalf("a package another app has: %v", err)
	}
	if _, _, err := st.CreateAndroidApp(ctx, AndroidApp{ProjectID: other.ID, PackageID: "live.inframan.eve", AppName: "Eve", LauncherName: "Eve"}); err != nil {
		t.Fatal(err)
	}

	// Edits; a package another app has is refused.
	pkg, name := "live.inframan.rosasbakery", "Rosa's Bakery · Pune"
	a, err = st.UpdateAndroidApp(ctx, pr.ID, "", AndroidEdit{PackageID: &pkg, AppName: &name})
	if err != nil || a.PackageID != pkg || a.AppName != name || a.LauncherName != "Rosa's" {
		t.Fatalf("edited %+v %v", a, err)
	}
	taken := "live.inframan.eve"
	if _, err := st.UpdateAndroidApp(ctx, pr.ID, "", AndroidEdit{PackageID: &taken}); !errors.Is(err, ErrPackageTaken) {
		t.Fatalf("a package taken: %v", err)
	}

	// The upload key is kept once.
	a, set, err := st.SetAndroidKeystore(ctx, pr.ID, "", []byte("sealed key"), []byte("sealed pw"), upSHA)
	if err != nil || !set || string(a.Keystore) != "sealed key" || string(a.KeystorePassword) != "sealed pw" || a.UploadSHA256 != upSHA {
		t.Fatalf("key %+v %v %v", a, set, err)
	}
	if a, set, err := st.SetAndroidKeystore(ctx, pr.ID, "", []byte("another"), []byte("pw2"), playSHA); err != nil || set || string(a.Keystore) != "sealed key" {
		t.Fatalf("a second key: %+v %v %v", a, set, err)
	}

	// The commit of the site's file is kept for the fingerprints it was
	// written for alone.
	key := a.AssetLinksKey()
	if ok, err := st.SetAndroidAssetLinks(ctx, pr.ID, "", "sha1", key); err != nil || !ok {
		t.Fatalf("kept %v %v", ok, err)
	}
	if ok, err := st.SetAndroidAssetLinks(ctx, pr.ID, "", "sha2", "live.inframan.rosasbakery "+playSHA); err != nil || ok {
		t.Fatalf("a commit of other fingerprints was kept: %v %v", ok, err)
	}
	if a, _ = st.AndroidApp(ctx, pr.ID, ""); a.AssetLinksSHA != "sha1" {
		t.Fatalf("assetlinks %q", a.AssetLinksSHA)
	}
	// A Play fingerprint changes what the file must say.
	play := playSHA
	if a, err = st.UpdateAndroidApp(ctx, pr.ID, "", AndroidEdit{PlaySHA256: &play}); err != nil || a.PlaySHA256 != playSHA || a.AssetLinksSHA != "" {
		t.Fatalf("play %+v %v", a, err)
	}
	if fps := a.Fingerprints(); len(fps) != 2 || fps[0] != upSHA || fps[1] != playSHA {
		t.Fatalf("fingerprints %v", fps)
	}
	if a, err = st.UpdateAndroidApp(ctx, pr.ID, "", AndroidEdit{PlaySHA256: &play}); err != nil || a.AssetLinksSHA != "" {
		t.Fatalf("the same play: %+v %v", a, err)
	}

	// Locked, the package is fixed; the same one is no change.
	at := time.Now().Add(-time.Minute).Truncate(time.Microsecond)
	if a, err = st.LockAndroidPackage(ctx, pr.ID, "", at); err != nil || !a.Locked() || !a.LockedAt.Equal(at) {
		t.Fatalf("locked %+v %v", a, err)
	}
	if a, err = st.LockAndroidPackage(ctx, pr.ID, "", time.Now()); err != nil || !a.LockedAt.Equal(at) {
		t.Fatalf("locked again: %+v %v", a, err)
	}
	another := "live.inframan.another"
	if _, err := st.UpdateAndroidApp(ctx, pr.ID, "", AndroidEdit{PackageID: &another}); !errors.Is(err, ErrPackageLocked) {
		t.Fatalf("a locked package changed: %v", err)
	}
	if _, err := st.UpdateAndroidApp(ctx, pr.ID, "", AndroidEdit{PackageID: &pkg, AppName: &name}); err != nil {
		t.Fatalf("the same package: %v", err)
	}

	// The version, raised in one transaction.
	a, err = st.BumpAndroidVersion(ctx, pr.ID, "", func(code int, name string) (int, string, error) {
		if code != 1 || name != "1.0.0" {
			t.Errorf("given %d %q", code, name)
		}
		return 2, "1.0.1", nil
	})
	if err != nil || a.VersionCode != 2 || a.VersionName != "1.0.1" {
		t.Fatalf("bumped %+v %v", a, err)
	}
	refused := errors.New("no")
	if _, err := st.BumpAndroidVersion(ctx, pr.ID, "", func(int, string) (int, string, error) { return 0, "", refused }); !errors.Is(err, refused) {
		t.Fatalf("a refused bump: %v", err)
	}
	if _, err := st.BumpAndroidVersion(ctx, pr.ID, "", func(int, string) (int, string, error) { return 0, "x", nil }); err == nil {
		t.Fatal("a version code of 0 was kept")
	}

	// The database holds what it keeps to its rules.
	if _, err := st.pool.Exec(ctx, "UPDATE android_apps SET play_sha256 = 'ab:cd' WHERE project_id = $1", pr.ID); err == nil {
		t.Fatal("a fingerprint not upper-case with colons was kept")
	}
	if _, _, err := st.CreateAndroidApp(ctx, AndroidApp{ProjectID: newProject(t, st, u, "Third").ID, PackageID: "nodots", AppName: "x", LauncherName: "x"}); err == nil {
		t.Fatal("a package of one segment was kept")
	}

	// Deleted with its project.
	if _, err := st.pool.Exec(ctx, "DELETE FROM projects WHERE id = $1", pr.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AndroidApp(ctx, pr.ID, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after its project: %v", err)
	}
}

// Two first downloads at once keep one upload key: the second is given the
// first's.
func TestTwoFirstDownloadsKeepOneKey(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	pr := newProject(t, st, newUser(t, st, "rosa@example.com"), "Rosa's Bakery")
	if _, _, err := st.CreateAndroidApp(ctx, AndroidApp{ProjectID: pr.ID, PackageID: "live.inframan.rosa", AppName: "R", LauncherName: "R"}); err != nil {
		t.Fatal(err)
	}
	type kept struct {
		key string
		set bool
	}
	out := make(chan kept, 8)
	for i := 0; i < 8; i++ {
		go func(i int) {
			a, set, err := st.SetAndroidKeystore(ctx, pr.ID, "", []byte{byte('a' + i)}, []byte("pw"), upSHA)
			if err != nil {
				t.Error(err)
			}
			out <- kept{string(a.Keystore), set}
		}(i)
	}
	sets, keys := 0, map[string]bool{}
	for i := 0; i < 8; i++ {
		k := <-out
		keys[k.key] = true
		if k.set {
			sets++
		}
	}
	if sets != 1 || len(keys) != 1 {
		t.Fatalf("%d keys set, %d seen", sets, len(keys))
	}
}

// Each of a project's apps has an Android app of its own
// (docs/plans/several-apps.md): kept by the app's name beside the main
// app's, each with its own package, upload key, version, lock and site
// file's commit, and read back all together for the site's assetlinks.json.
func TestEachOfAProjectsAppsHasAnAndroidAppOfItsOwn(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "rosa@example.com")
	pr := newProject(t, st, u, "Apni Dukaan")
	other := newProject(t, st, u, "Eve's Shop")
	giveApps(t, st, pr.ID, partner, App{Name: "staff", Title: "Staff app", For: "Staff."}, App{Name: "admin", Title: "Admin app", For: "The owner."})

	main, made, err := st.CreateAndroidApp(ctx, AndroidApp{ProjectID: pr.ID, PackageID: "live.inframan.apni", AppName: "Apni Dukaan", LauncherName: "Apni"})
	if err != nil || !made || main.App != "" {
		t.Fatalf("the main app's: %+v %v %v", main, made, err)
	}
	if _, err := st.AndroidApp(ctx, pr.ID, "partner"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an app's before one is kept: %v", err)
	}
	partner, made, err := st.CreateAndroidApp(ctx, AndroidApp{ProjectID: pr.ID, App: "partner", PackageID: "live.inframan.apni.partner",
		AppName: "Apni Dukaan Partner app", LauncherName: "Partner app"})
	if err != nil || !made || partner.App != "partner" || partner.VersionCode != 1 || partner.PackageID != "live.inframan.apni.partner" {
		t.Fatalf("the partner app's: %+v %v %v", partner, made, err)
	}
	if again, made, err := st.CreateAndroidApp(ctx, AndroidApp{ProjectID: pr.ID, App: "partner", PackageID: "live.inframan.x", AppName: "x", LauncherName: "x"}); err != nil ||
		made || again.PackageID != "live.inframan.apni.partner" {
		t.Fatalf("a second create of the app's: %+v %v %v", again, made, err)
	}
	if got, err := st.AndroidApp(ctx, pr.ID, "partner"); err != nil || got.App != "partner" || got.LauncherName != "Partner app" {
		t.Fatalf("read back: %+v %v", got, err)
	}
	// A package another of the project's apps has is taken too.
	if _, _, err := st.CreateAndroidApp(ctx, AndroidApp{ProjectID: pr.ID, App: "staff", PackageID: "live.inframan.apni", AppName: "S", LauncherName: "S"}); !errors.Is(err, ErrPackageTaken) {
		t.Fatalf("the main app's package for another app: %v", err)
	}
	// A name that is no app's is none.
	for _, bad := range []string{"Partner", "web", "a", "partner-app"} {
		if _, err := st.AndroidApp(ctx, pr.ID, bad); !errors.Is(err, ErrNotFound) {
			t.Errorf("read %q: %v", bad, err)
		}
		if _, _, err := st.CreateAndroidApp(ctx, AndroidApp{ProjectID: pr.ID, App: bad, PackageID: "live.inframan.bad", AppName: "B", LauncherName: "B"}); err == nil {
			t.Errorf("an Android app of %q was kept", bad)
		}
	}

	// Each its own: the partner app's key, version and lock leave the main
	// app's as they are.
	if a, set, err := st.SetAndroidKeystore(ctx, pr.ID, "partner", []byte("partner key"), []byte("pw"), upSHA); err != nil || !set || string(a.Keystore) != "partner key" {
		t.Fatalf("the partner app's key: %+v %v %v", a, set, err)
	}
	if a, err := st.BumpAndroidVersion(ctx, pr.ID, "partner", func(code int, name string) (int, string, error) { return code + 1, "1.0.1", nil }); err != nil ||
		a.VersionCode != 2 || a.App != "partner" {
		t.Fatalf("the partner app's version: %+v %v", a, err)
	}
	if a, err := st.LockAndroidPackage(ctx, pr.ID, "partner", time.Now()); err != nil || !a.Locked() {
		t.Fatalf("the partner app's lock: %+v %v", a, err)
	}
	partner, _ = st.AndroidApp(ctx, pr.ID, "partner")
	if ok, err := st.SetAndroidAssetLinks(ctx, pr.ID, "partner", "sha-p", partner.AssetLinksKey()); err != nil || !ok {
		t.Fatalf("the partner app's commit: %v %v", ok, err)
	}
	main, _ = st.AndroidApp(ctx, pr.ID, "")
	if main.Keystore != nil || main.VersionCode != 1 || main.Locked() || main.AssetLinksSHA != "" {
		t.Fatalf("the main app's changed with the partner app's: %+v", main)
	}
	// The main app's package changes while the partner app's is fixed.
	pkg := "live.inframan.apnidukaan"
	if a, err := st.UpdateAndroidApp(ctx, pr.ID, "", AndroidEdit{PackageID: &pkg}); err != nil || a.PackageID != pkg {
		t.Fatalf("the main app's package: %+v %v", a, err)
	}
	another := "live.inframan.apni.sellers"
	if _, err := st.UpdateAndroidApp(ctx, pr.ID, "partner", AndroidEdit{PackageID: &another}); !errors.Is(err, ErrPackageLocked) {
		t.Fatalf("the partner app's fixed package changed: %v", err)
	}
	if _, err := st.UpdateAndroidApp(ctx, pr.ID, "staff", AndroidEdit{PackageID: &another}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an app with no Android app: %v", err)
	}

	// Every one, the main app's first, then by name; another project's none.
	if _, _, err := st.CreateAndroidApp(ctx, AndroidApp{ProjectID: pr.ID, App: "admin", PackageID: "live.inframan.apni.admin", AppName: "A", LauncherName: "A"}); err != nil {
		t.Fatal(err)
	}
	all, err := st.AndroidAppsOf(ctx, pr.ID)
	if err != nil || len(all) != 3 || all[0].App != "" || all[1].App != "admin" || all[2].App != "partner" || all[2].AssetLinksSHA != "sha-p" {
		t.Fatalf("every one: %+v %v", all, err)
	}
	if none, err := st.AndroidAppsOf(ctx, other.ID); err != nil || len(none) != 0 {
		t.Fatalf("another project's: %+v %v", none, err)
	}

	// The database keeps an app's name to an app's, and one of each.
	if _, err := st.pool.Exec(ctx, "UPDATE android_apps SET app = 'Partner' WHERE project_id = $1 AND app = 'admin'", pr.ID); err == nil {
		t.Fatal("an app's name not lower-case was kept")
	}
	if _, err := st.pool.Exec(ctx, "UPDATE android_apps SET app = 'partner' WHERE project_id = $1 AND app = 'admin'", pr.ID); err == nil {
		t.Fatal("two Android apps of one app were kept")
	}

	// Deleted with the project, every one.
	if _, err := st.pool.Exec(ctx, "DELETE FROM projects WHERE id = $1", pr.ID); err != nil {
		t.Fatal(err)
	}
	if all, err := st.AndroidAppsOf(ctx, pr.ID); err != nil || len(all) != 0 {
		t.Fatalf("after its project: %+v %v", all, err)
	}
}

// The icon an Android app was built with is kept for that app alone, and
// written over by its next build.
func TestAnAndroidAppKeepsTheIconItWasBuiltWith(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "rosa@example.com")
	pr := newProject(t, st, u, "Rosa's Bakery")
	a, _, err := st.CreateAndroidApp(ctx, AndroidApp{ProjectID: pr.ID, PackageID: "live.inframan.rosa", AppName: "Rosa", LauncherName: "Rosa"})
	if err != nil || a.Icon != "" {
		t.Fatalf("made %+v %v", a, err)
	}
	if a, err = st.SetAndroidIcon(ctx, pr.ID, "", "letter"); err != nil || a.Icon != "letter" {
		t.Fatalf("a letter icon: %+v %v", a, err)
	}
	if a, err = st.SetAndroidIcon(ctx, pr.ID, "", "0123456789abcdef"); err != nil || a.Icon != "0123456789abcdef" {
		t.Fatalf("a logo's: %+v %v", a, err)
	}
	if got, _ := st.AndroidApp(ctx, pr.ID, ""); got.Icon != "0123456789abcdef" {
		t.Fatalf("read back: %q", got.Icon)
	}
	if _, err := st.SetAndroidIcon(ctx, pr.ID, "", ""); err == nil {
		t.Fatal("no icon was kept")
	}
	if _, err := st.SetAndroidIcon(ctx, pr.ID, "partner", "letter"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an app with no Android app: %v", err)
	}
}

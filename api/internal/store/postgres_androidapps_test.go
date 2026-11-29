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

	if _, err := st.AndroidApp(ctx, pr.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("before one is kept: %v", err)
	}
	if _, err := st.AndroidApp(ctx, "nope"); !errors.Is(err, ErrNotFound) {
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
	a, err = st.UpdateAndroidApp(ctx, pr.ID, AndroidEdit{PackageID: &pkg, AppName: &name})
	if err != nil || a.PackageID != pkg || a.AppName != name || a.LauncherName != "Rosa's" {
		t.Fatalf("edited %+v %v", a, err)
	}
	taken := "live.inframan.eve"
	if _, err := st.UpdateAndroidApp(ctx, pr.ID, AndroidEdit{PackageID: &taken}); !errors.Is(err, ErrPackageTaken) {
		t.Fatalf("a package taken: %v", err)
	}

	// The upload key is kept once.
	a, set, err := st.SetAndroidKeystore(ctx, pr.ID, []byte("sealed key"), []byte("sealed pw"), upSHA)
	if err != nil || !set || string(a.Keystore) != "sealed key" || string(a.KeystorePassword) != "sealed pw" || a.UploadSHA256 != upSHA {
		t.Fatalf("key %+v %v %v", a, set, err)
	}
	if a, set, err := st.SetAndroidKeystore(ctx, pr.ID, []byte("another"), []byte("pw2"), playSHA); err != nil || set || string(a.Keystore) != "sealed key" {
		t.Fatalf("a second key: %+v %v %v", a, set, err)
	}

	// The commit of the site's file is kept for the fingerprints it was
	// written for alone.
	key := a.AssetLinksKey()
	if ok, err := st.SetAndroidAssetLinks(ctx, pr.ID, "sha1", key); err != nil || !ok {
		t.Fatalf("kept %v %v", ok, err)
	}
	if ok, err := st.SetAndroidAssetLinks(ctx, pr.ID, "sha2", "live.inframan.rosasbakery "+playSHA); err != nil || ok {
		t.Fatalf("a commit of other fingerprints was kept: %v %v", ok, err)
	}
	if a, _ = st.AndroidApp(ctx, pr.ID); a.AssetLinksSHA != "sha1" {
		t.Fatalf("assetlinks %q", a.AssetLinksSHA)
	}
	// A Play fingerprint changes what the file must say.
	play := playSHA
	if a, err = st.UpdateAndroidApp(ctx, pr.ID, AndroidEdit{PlaySHA256: &play}); err != nil || a.PlaySHA256 != playSHA || a.AssetLinksSHA != "" {
		t.Fatalf("play %+v %v", a, err)
	}
	if fps := a.Fingerprints(); len(fps) != 2 || fps[0] != upSHA || fps[1] != playSHA {
		t.Fatalf("fingerprints %v", fps)
	}
	if a, err = st.UpdateAndroidApp(ctx, pr.ID, AndroidEdit{PlaySHA256: &play}); err != nil || a.AssetLinksSHA != "" {
		t.Fatalf("the same play: %+v %v", a, err)
	}

	// Locked, the package is fixed; the same one is no change.
	at := time.Now().Add(-time.Minute).Truncate(time.Microsecond)
	if a, err = st.LockAndroidPackage(ctx, pr.ID, at); err != nil || !a.Locked() || !a.LockedAt.Equal(at) {
		t.Fatalf("locked %+v %v", a, err)
	}
	if a, err = st.LockAndroidPackage(ctx, pr.ID, time.Now()); err != nil || !a.LockedAt.Equal(at) {
		t.Fatalf("locked again: %+v %v", a, err)
	}
	another := "live.inframan.another"
	if _, err := st.UpdateAndroidApp(ctx, pr.ID, AndroidEdit{PackageID: &another}); !errors.Is(err, ErrPackageLocked) {
		t.Fatalf("a locked package changed: %v", err)
	}
	if _, err := st.UpdateAndroidApp(ctx, pr.ID, AndroidEdit{PackageID: &pkg, AppName: &name}); err != nil {
		t.Fatalf("the same package: %v", err)
	}

	// The version, raised in one transaction.
	a, err = st.BumpAndroidVersion(ctx, pr.ID, func(code int, name string) (int, string, error) {
		if code != 1 || name != "1.0.0" {
			t.Errorf("given %d %q", code, name)
		}
		return 2, "1.0.1", nil
	})
	if err != nil || a.VersionCode != 2 || a.VersionName != "1.0.1" {
		t.Fatalf("bumped %+v %v", a, err)
	}
	refused := errors.New("no")
	if _, err := st.BumpAndroidVersion(ctx, pr.ID, func(int, string) (int, string, error) { return 0, "", refused }); !errors.Is(err, refused) {
		t.Fatalf("a refused bump: %v", err)
	}
	if _, err := st.BumpAndroidVersion(ctx, pr.ID, func(int, string) (int, string, error) { return 0, "x", nil }); err == nil {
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
	if _, err := st.AndroidApp(ctx, pr.ID); !errors.Is(err, ErrNotFound) {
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
			a, set, err := st.SetAndroidKeystore(ctx, pr.ID, []byte{byte('a' + i)}, []byte("pw"), upSHA)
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

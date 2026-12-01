package orchestrator

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/store"
)

// asset is an image the project's customer sent, which the planner marked as
// part of the app for use.
func (e *env) asset(name, kind, use string) store.ChatImage {
	e.t.Helper()
	ctx := context.Background()
	img, err := e.st.AddChatImage(ctx, store.ChatImage{ProjectID: e.project.ID, UserID: e.project.UserID, Name: name, ContentType: kind,
		Width: 512, Height: 512, Data: []byte("\x89PNG the bytes of " + name), Thumb: []byte("thumb"), ThumbType: kind})
	if err != nil {
		e.t.Fatal(err)
	}
	if _, err := e.st.AddMessageWithImages(ctx, store.Message{ProjectID: e.project.ID, Role: store.RoleUser, Text: "this"}, []string{img.ID}); err != nil {
		e.t.Fatal(err)
	}
	marked, err := e.st.MarkImageAsset(ctx, e.project.ID, img.ID, use)
	if err != nil {
		e.t.Fatal(err)
	}
	return marked
}

// An image the planner made part of the app is in the repository before the
// builder's run starts, with the manifest that lists it, in a commit that
// releases nothing; the run's input names it. A later build puts it there
// no more.
func TestTheOwnersImagesAreInTheRepositoryBeforeTheRun(t *testing.T) {
	e := newEnv(t)
	e.liveProject("Put my logo in the header.")
	logo := e.asset("logo.png", "image/png", "the app's logo")
	cake := e.asset("cake.jpg", "image/jpeg", "photo of the chocolate cake")
	// One no longer an asset is not put there.
	gone := e.asset("old.jpg", "image/jpeg", "an old photo")
	if _, err := e.st.UnmarkImageAsset(context.Background(), e.project.ID, gone.ID); err != nil {
		t.Fatal(err)
	}
	e.runAll(e.engine("w1"))
	_, b := e.reload()
	if b.Status != store.BuildSucceeded {
		t.Fatalf("build %+v", b)
	}
	repo := "rak-apps/bakery"
	if got := e.gh.file(repo, logo.AssetPath); got != "\x89PNG the bytes of logo.png" || logo.AssetPath != "frontend/public/uploads/the-app-s-logo.png" {
		t.Fatalf("%s holds %q", logo.AssetPath, got)
	}
	if e.gh.file(repo, cake.AssetPath) == "" || e.gh.file(repo, "frontend/public/uploads/an-old-photo.jpg") != "" {
		t.Fatal("the assets put in the repository are not the marked ones")
	}
	manifest := e.gh.file(repo, store.AssetsManifest)
	if !strings.Contains(manifest, "`/uploads/the-app-s-logo.png` (frontend/public/uploads/the-app-s-logo.png, 512×512): the app's logo") ||
		!strings.Contains(manifest, "photo of the chocolate cake") || strings.Contains(manifest, "old photo") {
		t.Fatalf("the manifest is %q", manifest)
	}
	at := slices.IndexFunc(e.gh.committed, func(paths []string) bool { return slices.Contains(paths, logo.AssetPath) })
	if at < 0 || e.gh.messages[at] != "RAK: the owner's images [skip ci]" ||
		!slices.Equal(e.gh.committed[at], []string{store.AssetsManifest, cake.AssetPath, logo.AssetPath}) {
		t.Fatalf("the commits are %q %v", e.gh.messages, e.gh.committed)
	}
	in := e.pf.inputs()[1]
	for _, want := range []string{"The owner's own images, in the repository (.rak/uploads.md lists them)",
		"- /uploads/the-app-s-logo.png (frontend/public/uploads/the-app-s-logo.png): the app's logo",
		"- /uploads/photo-of-the-chocolate-cake.jpg"} {
		if !strings.Contains(in, want) {
			t.Errorf("the run's input has no %q:\n%s", want, in)
		}
	}
	if !hasLine(e.messages(b.ID), "run: Put your images in the app: the-app-s-logo.png, photo-of-the-chocolate-cake.jpg.") {
		t.Errorf("events = %v", e.messages(b.ID))
	}
	for _, a := range must(e.st.ProjectAssets(context.Background(), e.project.ID)) {
		if a.CommittedAt == nil || a.Data != nil {
			t.Errorf("%s is not recorded in the repository: %+v", a.ID, a)
		}
	}

	// The next build puts nothing there again, and still names them.
	commits := len(e.gh.committed)
	ctx := context.Background()
	ch, _ := e.st.ProposeChange(ctx, e.project.ID, "Show prices in rupees.")
	ch, _ = e.st.AcceptChange(ctx, ch.ID)
	e.build, _ = e.st.CreateBuild(ctx, store.Build{ProjectID: e.project.ID, Kind: store.BuildChange, ChangeID: ch.ID})
	e.runAll(e.engine("w1"))
	for _, paths := range e.gh.committed[commits:] {
		if slices.Contains(paths, logo.AssetPath) {
			t.Fatalf("the logo was committed again: %v", paths)
		}
	}
	if in := e.pf.inputs()[2]; !strings.Contains(in, "/uploads/the-app-s-logo.png") {
		t.Errorf("the next run's input does not name the images:\n%s", in)
	}
}

// A project with no asset makes no commit of them, and its run's input says
// nothing of images.
func TestNoImagesNoCommit(t *testing.T) {
	e := newEnv(t)
	e.liveProject("Show prices in rupees.")
	e.runAll(e.engine("w1"))
	for i, m := range e.gh.messages {
		if strings.Contains(m, "owner's images") {
			t.Fatalf("commit %d is %q", i, m)
		}
	}
	if in := e.pf.inputs()[1]; strings.Contains(in, "images") {
		t.Fatalf("the input is %q", in)
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

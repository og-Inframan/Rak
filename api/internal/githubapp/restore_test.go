package githubapp

import (
	"context"
	"strings"
	"testing"
)

func TestRestoreFilesMakesTheBranchAnEarlierCommitKeepingWhatItKeeps(t *testing.T) {
	a, f, _ := newTestApp(t, pkcs1PEM())
	ctx := context.Background()
	repo := f.newRepo("acme/app", "Made by RAK")
	v1, err := a.PutFiles(ctx, "acme/app", "main", map[string][]byte{
		"frontend/src/App.jsx": []byte("v1\n"),
		"inframan.yaml":        []byte("y1\n"),
		".rak/guide.md":        []byte("g1\n"),
		".rak/old.md":          []byte("gone later\n"),
		"backend/app.yaml":     []byte("collections: {orders: {}}\n"),
	}, "Step 1 (#1)")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.CommitFiles(ctx, "acme/app", "main", map[string][]byte{
		"frontend/src/App.jsx":  []byte("v2\n"),
		"frontend/src/Page.jsx": []byte("a page step 2 added\n"),
		"inframan.yaml":         []byte("y2\n"),
		".rak/guide.md":         []byte("g2\n"),
		".rak/new.sh":           []byte("echo new\n"),
		"backend/app.yaml":      []byte("collections: {orders: {}, reviews: {}}\n"),
	}, []string{".rak/old.md"}, "Step 2 (#2)"); err != nil {
		t.Fatal(err)
	}
	head := repo.refs["main"]
	keep := []string{"inframan.yaml", ".rak/", "CHANGES.md"}
	// An Inframan release names a short SHA: one of v1's tree.
	short := "abcdef1" + strings.Repeat("0", 33)
	repo.commits[short] = repo.commits[v1]
	sha, changed, err := a.RestoreFiles(ctx, "acme/app", "main", short[:7], keep,
		map[string][]byte{"CHANGES.md": []byte("# Changes\n\nWent back to step 1.\n")}, "RAK: back to step 1")
	if err != nil || !changed {
		t.Fatalf("restore: %s %v %v", sha, changed, err)
	}
	c := repo.commits[sha]
	if repo.refs["main"] != sha || c.parent != head || c.message != "RAK: back to step 1" {
		t.Fatalf("the commit %+v, head %s", c, repo.refs["main"])
	}
	got := map[string]string{}
	for p, b := range repo.trees[c.tree] {
		got[p] = string(repo.blobs[b])
	}
	want := map[string]string{
		"README.md":            "# hello\n",
		"frontend/src/App.jsx": "v1\n",
		"backend/app.yaml":     "collections: {orders: {}}\n",
		"inframan.yaml":        "y2\n",
		".rak/guide.md":        "g2\n",
		".rak/new.sh":          "echo new\n",
		"CHANGES.md":           "# Changes\n\nWent back to step 1.\n",
	}
	if len(got) != len(want) {
		t.Fatalf("the files %v", got)
	}
	for p, w := range want {
		if got[p] != w {
			t.Fatalf("%s is %q, not %q (all %v)", p, got[p], w, got)
		}
	}
	// Asked again: nothing differs, and no commit is made.
	again, changed, err := a.RestoreFiles(ctx, "acme/app", "main", v1, keep,
		map[string][]byte{"CHANGES.md": []byte("# Changes\n\nWent back to step 1.\n")}, "RAK: back to step 1")
	if err != nil || changed || again != sha {
		t.Fatalf("again: %s %v %v", again, changed, err)
	}
	if _, _, err := a.RestoreFiles(ctx, "acme/app", "main", "not a sha", keep, nil, "x"); err == nil {
		t.Fatal("a commit that is no SHA was restored")
	}
	if _, _, err := a.RestoreFiles(ctx, "acme/app", "main", "0123456", keep, nil, "x"); err == nil {
		t.Fatal("a commit the repository has not was restored")
	}
}

func TestKept(t *testing.T) {
	keep := []string{"inframan.yaml", ".rak/"}
	for p, want := range map[string]bool{"inframan.yaml": true, ".rak/a/b.md": true, ".rak": false, "x/inframan.yaml": false, ".rakx/a": false} {
		if kept(p, keep) != want {
			t.Fatalf("kept(%q) = %v", p, !want)
		}
	}
}

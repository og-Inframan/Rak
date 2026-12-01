package githubapp

import (
	"context"
	"slices"
	"strings"
	"testing"
)

// A file is read from a branch, as the plan sync reads inframan.yaml
// (docs/plans/plans-and-credits.md, Plan sync).
func TestFileReadsAFileOnABranch(t *testing.T) {
	a, f, _ := newTestApp(t, pkcs1PEM())
	ctx := context.Background()
	f.newRepo("acme/app", "Made by RAK")
	yaml := "version: v1\n# a comment the builder wrote\n" + strings.Repeat("services: {}\n", 20)
	if _, err := a.PutFiles(ctx, "acme/app", "main", map[string][]byte{"inframan.yaml": []byte(yaml)}, "RAK: the template"); err != nil {
		t.Fatal(err)
	}
	got, err := a.File(ctx, "acme/app", "main", "inframan.yaml")
	if err != nil || string(got) != yaml {
		t.Fatalf("read %q, %v", got, err)
	}
	if n := f.count("GET /repos/acme/app/contents/inframan.yaml?ref=main"); n != 1 {
		t.Fatalf("asked %d times: %v", n, f.calls)
	}
	for name, read := range map[string]func() error{
		"a file not there":   func() error { _, err := a.File(ctx, "acme/app", "main", "nope.yaml"); return err },
		"a branch not there": func() error { _, err := a.File(ctx, "acme/app", "dev", "inframan.yaml"); return err },
	} {
		if err := read(); StatusOf(err) != 404 {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := a.File(ctx, "acme/app", "main", "../secrets"); err == nil {
		t.Fatal("a path out of the repository was asked for")
	}
}

// A branch's head is the commit its last commit made: what RAK's
// investigator ran on.
func TestBranchHeadIsTheBranchsLastCommit(t *testing.T) {
	a, f, _ := newTestApp(t, pkcs1PEM())
	ctx := context.Background()
	f.newRepo("acme/app", "Made by RAK")
	sha, err := a.PutFiles(ctx, "acme/app", "main", map[string][]byte{"README.md": []byte("# App\n")}, "RAK: the template")
	if err != nil {
		t.Fatal(err)
	}
	got, err := a.BranchHead(ctx, "acme/app", "main")
	if err != nil || got != sha {
		t.Fatalf("main's head is %q (%v), not %q", got, err, sha)
	}
	if _, err := a.BranchHead(ctx, "acme/app", "dev"); StatusOf(err) != 404 {
		t.Fatalf("a branch not there: %v", err)
	}
	if _, err := a.BranchHead(ctx, "not-a-repo", "main"); err == nil {
		t.Fatal("a repository that is no owner/name was asked for")
	}
}

// What changed between two commits is the files that differ, head after
// base; a head that is not after it is an error, and a commit to itself
// changes nothing.
func TestChangedFilesAreWhatDiffersSinceACommit(t *testing.T) {
	a, f, _ := newTestApp(t, pkcs1PEM())
	ctx := context.Background()
	f.newRepo("acme/app", "Made by RAK")
	base, err := a.PutFiles(ctx, "acme/app", "main", map[string][]byte{"SPEC.md": []byte("# Spec\n")}, "RAK: the spec")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := a.ChangedFiles(ctx, "acme/app", base, base); err != nil || len(got) != 0 {
		t.Fatalf("a commit to itself: %v %v", got, err)
	}
	head, err := a.CommitFiles(ctx, "acme/app", "main", map[string][]byte{"CHANGES.md": []byte("# Changes\n"),
		"frontend/src/App.jsx": []byte("export default 1;\n")}, []string{"SPEC.md"}, "RAK: a change request")
	if err != nil {
		t.Fatal(err)
	}
	got, err := a.ChangedFiles(ctx, "acme/app", base, head)
	slices.Sort(got)
	if err != nil || !slices.Equal(got, []string{"CHANGES.md", "SPEC.md", "frontend/src/App.jsx"}) {
		t.Fatalf("since the spec: %v %v", got, err)
	}
	if n := f.count("GET /repos/acme/app/compare/" + base + "..." + head); n != 1 {
		t.Fatalf("compared %d times: %v", n, f.calls)
	}
	if _, err := a.ChangedFiles(ctx, "acme/app", head, base); err == nil {
		t.Fatal("a commit before its base was compared as after it")
	}
	if _, err := a.ChangedFiles(ctx, "acme/app", "../x", head); err == nil {
		t.Fatal("a path that is no commit was asked for")
	}
}

package githubapp

import (
	"context"
	"testing"
)

func TestProposeFilesOpensOnePullRequestFromItsBranch(t *testing.T) {
	a, f, _ := newTestApp(t, pkcs1PEM())
	ctx := context.Background()
	repo := f.newRepo("acme/app", "Made by RAK")
	main := repo.refs["main"]

	if _, found, err := a.PullRequestOf(ctx, "acme/app", "rak/own-database"); err != nil || found {
		t.Fatalf("before: found %v, %v", found, err)
	}
	pr, err := a.ProposeFiles(ctx, "acme/app", "main", "rak/own-database",
		map[string][]byte{"inframan.yaml": []byte("moved\n")}, "RAK: move", "Move the database", "Why.")
	if err != nil {
		t.Fatal(err)
	}
	if pr.Number != 1 || pr.State != "open" || pr.URL != "https://github.com/acme/app/pull/1" {
		t.Fatalf("the pull request %+v", pr)
	}
	got := f.prs[1]
	if got.head != "rak/own-database" || got.base != "main" || got.title != "Move the database" || got.body != "Why." {
		t.Fatalf("opened %+v", got)
	}
	// The default branch is untouched; the branch is one commit on it.
	if repo.refs["main"] != main {
		t.Fatal("the default branch moved")
	}
	head := repo.commits[repo.refs["rak/own-database"]]
	if head.parent != main || head.message != "RAK: move" {
		t.Fatalf("the branch's commit %+v", head)
	}
	if b := repo.trees[head.tree]["inframan.yaml"]; string(repo.blobs[b]) != "moved\n" {
		t.Fatalf("the file %q", repo.blobs[b])
	}

	// Asked again: the one there is returned, and nothing is committed.
	commits := len(repo.commits)
	again, err := a.ProposeFiles(ctx, "acme/app", "main", "rak/own-database",
		map[string][]byte{"inframan.yaml": []byte("other\n")}, "RAK: move", "Move the database", "Why.")
	if err != nil || again.Number != 1 || len(repo.commits) != commits {
		t.Fatalf("again: %+v %v (%d commits, %d before)", again, err, len(repo.commits), commits)
	}

	// Closed by a person, it stays closed: found, and not opened again.
	f.prs[1] = fakePR{state: "closed", head: "rak/own-database", base: "main"}
	closed, found, err := a.PullRequestOf(ctx, "acme/app", "rak/own-database")
	if err != nil || !found || closed.State != "closed" || closed.Merged {
		t.Fatalf("closed: %+v %v %v", closed, found, err)
	}
	if again, err := a.ProposeFiles(ctx, "acme/app", "main", "rak/own-database",
		map[string][]byte{"inframan.yaml": []byte("x\n")}, "m", "t", "b"); err != nil || again.State != "closed" {
		t.Fatalf("after a close: %+v %v", again, err)
	}
	f.prs[1] = fakePR{state: "closed", merged: true, head: "rak/own-database", base: "main"}
	if merged, _, _ := a.PullRequestOf(ctx, "acme/app", "rak/own-database"); !merged.Merged {
		t.Fatalf("merged reads %+v", merged)
	}
}

func TestProposeFilesMovesABranchLeftWithoutAPullRequest(t *testing.T) {
	a, f, _ := newTestApp(t, pkcs1PEM())
	ctx := context.Background()
	repo := f.newRepo("acme/app", "Made by RAK")
	// A try that made the branch and a commit on it, and opened nothing.
	if _, err := a.PutFiles(ctx, "acme/app", "main", map[string][]byte{"a.txt": []byte("a\n")}, "on main"); err != nil {
		t.Fatal(err)
	}
	old := repo.refs["main"]
	repo.refs["rak/own-database"] = repo.commits[old].parent
	if _, err := a.ProposeFiles(ctx, "acme/app", "main", "rak/own-database",
		map[string][]byte{"inframan.yaml": []byte("moved\n")}, "RAK: move", "t", "b"); err != nil {
		t.Fatal(err)
	}
	if head := repo.commits[repo.refs["rak/own-database"]]; head.parent != repo.refs["main"] {
		t.Fatalf("the branch's commit is on %s, not main's head %s", head.parent, repo.refs["main"])
	}
}

func TestProposeFilesRefusesWhatIsNoProposal(t *testing.T) {
	a, f, _ := newTestApp(t, pkcs1PEM())
	ctx := context.Background()
	f.newRepo("acme/app", "Made by RAK")
	for _, head := range []string{"main", "feature", "rak/", "rak/Upper", "rak/a b", "rak//x"} {
		if _, err := a.ProposeFiles(ctx, "acme/app", "main", head, map[string][]byte{"a": []byte("b")}, "m", "t", "b"); err == nil {
			t.Fatalf("%q was proposed from", head)
		}
	}
	if _, err := a.ProposeFiles(ctx, "acme/app", "main", "rak/x", nil, "m", "t", "b"); err == nil {
		t.Fatal("a pull request of no files was opened")
	}
	// Files the default branch has already: no pull request.
	if _, err := a.ProposeFiles(ctx, "acme/app", "main", "rak/x",
		map[string][]byte{"README.md": []byte("# hello\n")}, "m", "t", "b"); err == nil {
		t.Fatal("a pull request of nothing was opened")
	}
}

package githubapp

import (
	"context"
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

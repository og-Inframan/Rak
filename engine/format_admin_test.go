package engine_test

import (
	"context"
	"strings"
	"testing"

	"github.com/og-inframan/rak/engine/core"
	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store/mem"
)

// adminExample is the app FORMAT.md's The admin shows.
func adminExample(t *testing.T) string {
	t.Helper()
	for _, b := range blocks(t) {
		if b.heading == "## The admin" && b.lang == "yaml" {
			return b.text
		}
	}
	t.Fatal("FORMAT.md's The admin shows no app")
	return ""
}

// ownerSees is how the admin files collection coll for the app's owner,
// signed in with Google (a staff role and a from: signed_in one): whether
// it is their own (Your own account), and whether it is work (a flow whose
// steps they may take, its rows listed).
func ownerSees(t *testing.T, src, coll string) (own, work bool) {
	t.Helper()
	app, err := spec.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	e, err := core.New(app, mem.New(), core.Options{Staff: []string{"owner@example.com"}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := e.Boot(ctx); err != nil {
		t.Fatal(err)
	}
	me, err := e.Me(ctx, core.User{ID: "u-owner", Name: "Owner", Email: "owner@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if !me.Has("owner") || !me.Has("member") {
		t.Fatalf("the owner's roles are %v", me.Roles)
	}
	for _, c := range e.Schema(me).Collections {
		if c.Name != coll {
			continue
		}
		for _, f := range c.Flows {
			work = work || (len(f.Transitions) > 0 && c.Can.List)
		}
		return c.Own, work
	}
	t.Fatalf("the owner's schema has no %s", coll)
	return false, false
}

// What the admin section says of sign-ups the owner works through holds:
// kept to their member by access, they are the owner's work; kept by an
// owner key on the user who made them, they are every signed-in person's
// own, the owner's too, and filed under Your own account.
func TestTheAdminExampleIsTheOwnersWork(t *testing.T) {
	src := adminExample(t)
	if own, work := ownerSees(t, src, "rider_signups"); own || !work {
		t.Fatalf("the example's sign-ups, for the owner: own %v, work %v", own, work)
	}
	owned := strings.Replace(src, "  rider_signups:                           # first: the first the owner sees under Work\n",
		"  rider_signups:\n    owner: { field: user, is: me.id }\n", 1)
	if owned == src {
		t.Fatal("the example's sign-ups are not where the test looks for them")
	}
	if own, _ := ownerSees(t, owned, "rider_signups"); !own {
		t.Fatal("sign-ups owned by the user who made them are not the owner's own: FORMAT.md's The admin says they are")
	}
}

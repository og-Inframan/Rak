package core

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/og-inframan/rak/engine/expr"
	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store/mem"
)

// teamsApp is a small app with what Sidhpura does not have: keyed refs and
// a scope by key, a via collection with expand, set_null, a limit whose
// message reads me, an update limited to fields, a sequence, a list
// filter that is not SQL.
const teamsApp = `
app: teams
timezone: Asia/Kolkata
currency: INR
roles:
  admin: { from: staff }
  member: { from: members, match: [email], scope: { team: team } }
  person: { from: signed_in, profile: people }
collections:
  teams:
    key: code
    fields:
      code: { type: slug }
      name: { type: text, required: true }
    order: code
    access: { list: anyone, get: anyone, create: admin, delete: admin }
    seed:
      - { code: red, name: Red }
      - { code: blue, name: Blue }
  members:
    fields:
      team: { type: ref, to: teams, on_delete: cascade }
      email: { type: email }
    access: { list: admin, create: admin }
  people:
    profile_of: users
    fields:
      name: { type: text }
      email: { type: email, readonly: true }
    access: { get: { person: { where: "id == me.profile" } } }
  notes:
    owner: { field: person, is: me.profile }
    fields:
      person: { type: ref, to: people, on_delete: cascade }
      team: { type: ref, to: teams, optional: true, on_delete: set_null }
      title: { type: text, required: "Give the note a title.", max: 20 }
      body: { type: text }
      score: { type: int, optional: true, min: 1, max: 5 }
      tag: { type: text, lower: true, normalize: [no_spaces] }
      pinned: { type: bool, one_per_owner: true }
    computed:
      long: "size(body) > 10"
    filters:
      scored: "score != null"
      starred: "title.startsWith('*')"
    order: [title]
    limits: { per_owner: { max: 4, message: "Four notes at most, {me.name}." } }
    access:
      list: person
      get: person
      create: person
      update: { person: { fields: [title, body, score, pinned] } }
      delete: person
  tasks:
    fields:
      team: { type: ref, to: teams }
      code: { type: sequence, prefix: "T-", start: 7 }
      pin: { type: random_digits, length: 6 }
      title: { type: text }
      done: { type: bool, default: false }
      due: { type: timestamp, optional: true }
    access:
      list:
        admin: all
        member: { where: "team == me.scope.team" }
      get:
        member: { where: "team == me.scope.team" }
        admin: { by: code }
      create: { admin: all, member: { where: "team == me.scope.team" } }
      update: { admin: all, member: { where: "team == me.scope.team" } }
      delete: admin
      expand: [team, subtasks]
  subtasks:
    fields:
      task: { type: ref, to: tasks, on_delete: cascade }
      title: { type: text }
    access: { via: task }
  memos:
    fields:
      title: { type: text }
    access: { list: { anyone: { where: "title.startsWith('pub')" } }, create: anyone }
`

func teams(t *testing.T) *harness { return newHarness(t, teamsApp, "boss@test.in") }

func TestNewRefusesExpressionsThatDoNotCompile(t *testing.T) {
	app, err := spec.Parse([]byte(strings.Replace(teamsApp, `long: "size(body) > 10"`, `long: "size(body) >"`, 1)))
	if errors.Is(err, spec.ErrNotBuilt) {
		t.Skip("spec is not built yet")
	}
	if err != nil {
		t.Fatal(err)
	}
	_, err = New(app, mem.New(), Options{})
	if errors.Is(err, expr.ErrNotBuilt) {
		t.Skip("expr is not built yet")
	}
	if err == nil || !strings.Contains(err.Error(), "collections.notes.computed.long") {
		t.Fatalf("New names the expression that does not compile: %v", err)
	}
	app, err = spec.Parse([]byte(strings.Replace(teamsApp, `starred: "title.startsWith('*')"`, `starred: "titel.startsWith('*')"`, 1)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := New(app, mem.New(), Options{}); err == nil || !strings.Contains(err.Error(), "collections.notes.filters.starred") {
		t.Fatalf("New refuses a name the row does not have: %v", err)
	}
}

func TestKeyedRefsAndScope(t *testing.T) {
	h := teams(t)
	ctx := h.ctx
	boss := h.user("boss@test.in", "Boss", "")
	h.create(boss, "members", Record{"team": "red", "email": "Ann@Test.in"})
	ann := h.user("ann@test.in", "Ann", "")
	if fmt3(ann.Roles) != "member person anyone" || ann.Scope["team"] != "red" {
		t.Fatalf("Ann is a member of red, by her email: %+v", ann)
	}
	t1 := h.create(ann, "tasks", Record{"team": "red", "title": "one"})
	t2 := h.create(boss, "tasks", Record{"team": "blue", "title": "two"})
	if h.rowBy("tasks", "id", t1["id"])["team"] != "red" || t1["team"].(Record)["code"] != "red" || t1["code"] != "T-7" || t2["code"] != "T-8" {
		t.Fatalf("a ref to a keyed collection holds its key; codes run from T-7: %v %v", t1, t2)
	}
	if !regexp.MustCompile(`^\d{6}$`).MatchString(t1["pin"].(string)) {
		t.Fatalf("six random digits: %v", t1["pin"])
	}
	if t1["done"] != false || t1["due"] != nil {
		t.Fatalf("a default and an empty optional timestamp: %v", t1)
	}
	_, err := h.e.Create(ctx, ann, "tasks", Record{"team": "blue", "title": "theirs"})
	refused(t, err, 403, "")
	if got := h.list(ann, "tasks", ListQuery{}); joined(got, "title") != "one" {
		t.Fatalf("a member lists her team's tasks: %v", names(got, "title"))
	}
	if got := h.list(boss, "tasks", ListQuery{Order: []string{"-code"}}); joined(got, "title") != "two,one" {
		t.Fatalf("the admin lists all, by ?order=: %v", names(got, "title"))
	}
	if got := h.get(boss, "tasks", "t-8"); got["id"] != t2["id"] {
		t.Fatalf("the admin names a task by its code, any case: %v", got)
	}
	_, err = h.e.Get(ctx, ann, "tasks", t2["id"].(string))
	refused(t, err, 404, "")
	_, err = h.e.Get(ctx, ann, "tasks", "T-7")
	refused(t, err, 404, "") // by is the admin's grant's, not hers
	_, err = h.e.Update(ctx, ann, "tasks", t1["id"].(string), Record{"team": "blue"})
	refused(t, err, 403, "")
	got := h.update(ann, "tasks", t1["id"].(string), Record{"title": "One", "code": "T-1", "pin": "000000", "due": "2026-12-01T10:00:00Z"})
	if got["title"] != "One" || got["code"] != "T-7" || got["pin"] != t1["pin"] || got["due"] == nil {
		t.Fatalf("a request never sets what the engine sets: %v", got)
	}

	// via: subtasks are read with their task, written by the engine alone
	h.create(System, "subtasks", Record{"task": t1["id"], "title": "a"})
	h.create(System, "subtasks", Record{"task": t1["id"], "title": "b"})
	h.create(System, "subtasks", Record{"task": t2["id"], "title": "c"})
	_, err = h.e.Create(ctx, boss, "subtasks", Record{"task": t1["id"], "title": "x"})
	refused(t, err, 403, "")
	if got := h.list(ann, "subtasks", ListQuery{}); joined(got, "title") != "a,b" {
		t.Fatalf("a member reads the subtasks of her team's tasks: %v", names(got, "title"))
	}
	if got := h.list(ann, "subtasks", ListQuery{Eq: map[string]any{"task": t2["id"]}}); len(got) != 0 {
		t.Fatalf("and no other's: %v", got)
	}
	if got := h.list(ann, "subtasks", ListQuery{Eq: map[string]any{"task": t1["id"]}}); joined(got, "title") != "a,b" {
		t.Fatalf("?task= of her own: %v", names(got, "title"))
	}
	if got := h.list(ann, "subtasks", ListQuery{Eq: map[string]any{"task": "nope"}}); len(got) != 0 {
		t.Fatalf("?task= of none: %v", got)
	}
	if got := h.list(boss, "subtasks", ListQuery{}); len(got) != 3 {
		t.Fatalf("the admin lists all: %v", got)
	}

	// expand
	full := h.get(ann, "tasks", t1["id"].(string))
	if team, ok := full["team"].(Record); !ok || team["name"] != "Red" {
		t.Fatalf("a task expands its team: %v", full["team"])
	}
	if subs, ok := full["subtasks"].([]Record); !ok || joined(subs, "title") != "a,b" {
		t.Fatalf("a task expands its subtasks: %v", full["subtasks"])
	}
	page := h.list(boss, "tasks", ListQuery{})
	if subs, ok := page[1]["subtasks"].([]Record); !ok || len(subs) != 1 || subs[0]["title"] != "c" {
		t.Fatalf("a list expands each row's: %v", page[1])
	}
	if subs, ok := page[0]["subtasks"].([]Record); !ok || len(subs) != 2 {
		t.Fatalf("a list expands each row's: %v", page[0])
	}

	// delete: cascade, set_null, refuse
	err = h.e.Delete(ctx, boss, "teams", "blue")
	refused(t, err, 409, "This cannot be deleted: tasks still refer to it.")
	if err := h.e.Delete(ctx, boss, "tasks", t2["id"].(string)); err != nil {
		t.Fatal(err)
	}
	if n := len(h.rows("subtasks")); n != 2 {
		t.Fatalf("a task's subtasks go with it: %d", n)
	}
	pat := h.user("pat@test.in", "Pat", "")
	n := h.create(pat, "notes", Record{"title": "blue note", "team": "blue"})
	if err := h.e.Delete(ctx, boss, "teams", "blue"); err != nil {
		t.Fatal(err)
	}
	if got := h.get(pat, "notes", n["id"].(string)); got["team"] != nil {
		t.Fatalf("a note's team is emptied when the team goes: %v", got)
	}
	h.create(boss, "members", Record{"team": "red", "email": "bob@test.in"})
	if err := h.e.Delete(ctx, boss, "tasks", t1["id"].(string)); err != nil {
		t.Fatal(err)
	}
	if err := h.e.Delete(ctx, boss, "teams", "red"); err != nil {
		t.Fatal(err)
	}
	if n := len(h.rows("members")); n != 0 {
		t.Fatalf("members go with their team: %d", n)
	}
}

func TestOwnedRowsFieldsAndFlags(t *testing.T) {
	h := teams(t)
	ctx := h.ctx
	pat := h.user("pat@test.in", "Pat", "")
	sam := h.user("sam@test.in", "Sam", "")

	_, err := h.e.Create(ctx, pat, "notes", Record{"body": "x"})
	refused(t, err, 400, "Give the note a title.")
	_, err = h.e.Create(ctx, pat, "notes", Record{"title": strings.Repeat("x", 21)})
	refused(t, err, 400, "Title is too long (20 letters at most).")
	_, err = h.e.Create(ctx, pat, "notes", Record{"title": "x", "score": 0})
	refused(t, err, 400, "Score must be at least 1.")
	_, err = h.e.Create(ctx, pat, "notes", Record{"title": "x", "score": 2.5})
	refused(t, err, 400, "Score must be a whole number.")
	_, err = h.e.Create(ctx, pat, "notes", Record{"title": "x", "team": "green"})
	refused(t, err, 400, "That team was not found.")

	a := h.create(pat, "notes", Record{"title": "Beta", "body": "a long body here", "tag": " Big Idea ", "score": "3"})
	if a["person"] != pat.Profile || a["pinned"] != true || a["score"] != int64(3) || a["tag"] != "bigidea" || a["long"] != true || a["score"] == nil {
		t.Fatalf("owner, the first flagged, a number from text, a tag lowered without spaces, computed: %v", a)
	}
	b := h.create(pat, "notes", Record{"title": "*Alpha", "pinned": true})
	if b["score"] != nil || b["long"] != false {
		t.Fatalf("an optional number left out is empty, not 0: %v", b)
	}
	if got := h.get(pat, "notes", a["id"].(string)); got["pinned"] != false {
		t.Fatalf("a new flagged row takes the flag: %v", got)
	}
	h.create(pat, "notes", Record{"title": "Gamma"})
	h.create(pat, "notes", Record{"title": "Delta"})
	_, err = h.e.Create(ctx, pat, "notes", Record{"title": "Epsilon"})
	refused(t, err, 409, "Four notes at most, Pat.")
	h.create(sam, "notes", Record{"title": "Sam's"})

	// an update limited to the grant's fields: the others keep their values
	got := h.update(pat, "notes", a["id"].(string), Record{"title": "Beta 2", "tag": "changed", "person": sam.Profile, "score": nil})
	if got["title"] != "Beta 2" || got["tag"] != "bigidea" || got["person"] != pat.Profile || got["score"] != nil {
		t.Fatalf("title and score change, tag and owner do not: %v", got)
	}
	_, err = h.e.Update(ctx, sam, "notes", a["id"].(string), Record{"title": "mine"})
	refused(t, err, 404, "")

	// lists: order, filters, pages, a search, field values
	if got := h.list(pat, "notes", ListQuery{}); joined(got, "title") != "*Alpha,Beta 2,Delta,Gamma" {
		t.Fatalf("the collection's order: %v", names(got, "title"))
	}
	if got := h.list(pat, "notes", ListQuery{Filter: "starred"}); joined(got, "title") != "*Alpha" {
		t.Fatalf("a named filter read in memory: %v", names(got, "title"))
	}
	if got := h.list(pat, "notes", ListQuery{Filter: "scored"}); len(got) != 0 {
		t.Fatalf("?filter=scored: %v", names(got, "title"))
	}
	p1, err := h.e.List(ctx, pat, "notes", ListQuery{Limit: 3})
	if err != nil || len(p1.Items) != 3 || p1.Next == "" {
		t.Fatalf("a page of 3 and a cursor: %v %v", p1, err)
	}
	p2, err := h.e.List(ctx, pat, "notes", ListQuery{Limit: 3, After: p1.Next})
	if err != nil || joined(p2.Items, "title") != "Gamma" || p2.Next != "" {
		t.Fatalf("the next page: %v %v", p2, err)
	}
	p3, err := h.e.List(ctx, pat, "notes", ListQuery{Limit: 1, After: p1.Next, Filter: "starred"})
	if err != nil || len(p3.Items) != 0 {
		t.Fatalf("a page past the end of a filter read in memory: %v %v", p3, err)
	}
	_, err = h.e.List(ctx, pat, "notes", ListQuery{After: "garbage!"})
	refused(t, err, 400, "")
	if got := h.list(pat, "notes", ListQuery{Search: "LONG body"}); joined(got, "title") != "Beta 2" {
		t.Fatalf("?q= is every word, any case: %v", names(got, "title"))
	}
	if got := h.list(pat, "notes", ListQuery{Eq: map[string]any{"pinned": "true"}}); joined(got, "title") != "*Alpha" {
		t.Fatalf("?pinned=true: %v", names(got, "title"))
	}
	_, err = h.e.List(ctx, pat, "notes", ListQuery{Eq: map[string]any{"nope": "1"}})
	refused(t, err, 400, "")
	_, err = h.e.List(ctx, pat, "notes", ListQuery{Order: []string{"nope"}})
	refused(t, err, 400, "")

	// the flag goes to the oldest when the flagged row goes
	if err := h.e.Delete(ctx, pat, "notes", b["id"].(string)); err != nil {
		t.Fatal(err)
	}
	if got := h.get(pat, "notes", a["id"].(string)); got["pinned"] != true {
		t.Fatalf("the oldest takes the flag: %v", got)
	}
	if err := h.e.Delete(ctx, sam, "notes", a["id"].(string)); err == nil {
		t.Fatal("another's note is not deleted")
	}

	// a person's profile cascades their notes
	if err := h.e.Delete(ctx, System, "people", pat.Profile); err != nil {
		t.Fatal(err)
	}
	if n := len(h.rows("notes")); n != 1 {
		t.Fatalf("Pat's notes go with Pat: %d", n)
	}
}

func TestAccessReadInMemory(t *testing.T) {
	h := teams(t)
	for coll, src := range map[string]string{"memos": "title.startsWith('pub')", "notes": "title.startsWith('*')"} {
		if _, err := h.e.Expr.Filter(h.e.App.Collection(coll), src, h.e.constScope(anyone(), nil)); !errors.Is(err, expr.ErrNotSQL) {
			t.Fatalf("%s is read in memory only where it is not SQL: %v", src, err)
		}
	}
	for _, title := range []string{"pub one", "private", "pub two"} {
		h.create(anyone(), "memos", Record{"title": title})
	}
	if got := h.list(anyone(), "memos", ListQuery{}); joined(got, "title") != "pub one,pub two" {
		t.Fatalf("a where that is not SQL is read row by row: %v", names(got, "title"))
	}
	p, err := h.e.List(h.ctx, anyone(), "memos", ListQuery{Limit: 1})
	if err != nil || joined(p.Items, "title") != "pub one" || p.Next == "" {
		t.Fatalf("and paged: %v %v", p, err)
	}
	p, err = h.e.List(h.ctx, anyone(), "memos", ListQuery{Limit: 1, After: p.Next})
	if err != nil || joined(p.Items, "title") != "pub two" || p.Next != "" {
		t.Fatalf("the last page: %v %v", p, err)
	}
}

func TestRefusedHidesTheDatabase(t *testing.T) {
	e := &Engine{App: &spec.App{}}
	err := e.Refused(errors.New("pq: relation app.x does not exist"))
	refused(t, err, 500, "Something went wrong. Please try again.")
	refused(t, e.Refused(Refuse(409, CodeConflict, "no")), 409, "no")
	if e.Refused(nil) != nil {
		t.Fatal("nil is nil")
	}
}

func fmt3(xs []string) string { return strings.Join(xs, " ") }

func TestBootRefusesASeedItsChecksRefuse(t *testing.T) {
	app, err := spec.Parse([]byte(strings.Replace(teamsApp, "- { code: blue, name: Blue }", "- { code: blue }", 1)))
	if err != nil {
		t.Fatal(err)
	}
	e, err := New(app, mem.New(), Options{})
	if errors.Is(err, expr.ErrNotBuilt) {
		t.Skip("expr is not built yet")
	}
	if err != nil {
		t.Fatal(err)
	}
	err = e.Boot(context.Background())
	if err == nil || !strings.Contains(err.Error(), "seeding teams") || !strings.Contains(err.Error(), "row 2: name: Enter the name.") {
		t.Fatalf("Boot names the seed row and its refusal: %v", err)
	}
}

func TestStaffByPhoneAndRefusalsNameTheirField(t *testing.T) {
	h := newHarness(t, teamsApp, " 98111 11111 ", "BOSS@test.in")
	ctx := h.ctx
	byPhone := h.user("", "Phoned", "+919811111111")
	byEmail := h.user("boss@test.in", "Boss", "")
	if byPhone.Roles[0] != "admin" || byEmail.Roles[0] != "admin" {
		t.Fatalf("ADMIN_STAFF names people by phone in any form, and by email in any case: %v %v", byPhone.Roles, byEmail.Roles)
	}
	nobody := h.user("x@test.in", "X", "")
	if nobody.Has("admin") {
		t.Fatal(nobody.Roles)
	}
	pat := h.user("pat@test.in", "Pat", "")
	_, err := h.e.Create(ctx, pat, "notes", Record{"title": "x", "score": 9})
	var r *Refusal
	if !errors.As(err, &r) || r.Field != "score" || r.Code != CodeInvalid || r.Status != 400 {
		t.Fatalf("a field's refusal names it: %#v", err)
	}
	_, err = h.e.Create(ctx, byEmail, "teams", Record{"code": "red", "name": "Again"})
	if !errors.As(err, &r) || r.Field != "code" || r.Status != 409 || r.Message != "That code is taken." {
		t.Fatalf("a key taken: %#v", err)
	}
	_, err = h.e.Create(ctx, byEmail, "teams", Record{"code": "Not A Slug!", "name": "x"})
	refused(t, err, 400, "Code may have only small letters, digits and hyphens.")
	_, err = h.e.Get(ctx, anyone(), "nope", "x")
	refused(t, err, 404, "There is no nope.")
}

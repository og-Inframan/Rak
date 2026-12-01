package web

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/store"
)

// The app's walkthrough on RAK's web app (walkthrough.go): the owner reads
// it and its pictures, no one else does; RAK's admin reads it in the admin
// console and has it made, or made again, for a reason kept in the audit
// log, refused while the app is not live or a build or a change of it runs
// or waits.

// walkthroughAnswer is the project's walkthrough as the web app reads it.
type walkthroughAnswer struct {
	Walkthrough *walkthroughView `json:"walkthrough"`
}

// adminWalkthroughAnswer is the project's walkthrough as the admin console
// reads it.
type adminWalkthroughAnswer struct {
	Walkthrough *walkthroughView     `json:"walkthrough"`
	Run         *adminWalkthroughRun `json:"run"`
	Refusal     *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"refusal"`
}

// saveWalkthrough keeps a walkthrough of two screens of projectID, the first
// with a picture: its picture's bytes.
func saveWalkthrough(t *testing.T, r *rig, projectID string) []byte {
	t.Helper()
	m, err := store.ParseWalkthrough([]byte(`{"sections": [{"id": "app", "title": "Shop", "start": "/"}, "Admin"], "screens": [
{"id": "admin-home", "section": "admin", "title": "Admin", "say": "Your admin.", "how": ["Open /admin"], "shot": ".rak/walkthrough/admin-home.png", "url_path": "/admin", "role": "owner"},
{"id": "home", "section": "app", "title": "Home", "say": "What a customer sees first.", "how": ["Open the app"], "shot": ".rak/walkthrough/home.png", "url_path": "/"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	pic := []byte("\x89PNG a picture")
	if _, _, err := r.pg.SaveWalkthrough(context.Background(), store.WalkthroughSave{ProjectID: projectID, CommitSHA: "abc123", Manifest: m,
		Shots: map[string]store.WalkthroughShot{"admin-home": {BlobSHA: strings.Repeat("2", 40), Image: &store.WalkthroughImage{
			ContentType: "image/png", Width: 390, Height: 844, Data: pic, Thumb: []byte("a thumb"), ThumbType: "image/jpeg"}}}}); err != nil {
		t.Fatal(err)
	}
	return pic
}

// get is a GET's status and body, as c.
func get(t *testing.T, c *customer, path string) (int, []byte) {
	t.Helper()
	resp := c.request("GET", path, nil, true)
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, body
}

func TestTheOwnerReadsTheWalkthroughAndNoOneElse(t *testing.T) {
	r := newRig(t, options{})
	owner := r.customer("owner@example.com")
	pr := r.liveProject(owner, "shop")
	var got walkthroughAnswer
	if status := owner.do("GET", "/api/projects/"+pr.ID+"/walkthrough", nil, &got); status != 200 || got.Walkthrough != nil {
		t.Fatalf("before there is one: %d %+v", status, got)
	}
	pic := saveWalkthrough(t, r, pr.ID)
	if status := owner.do("GET", "/api/projects/"+pr.ID+"/walkthrough", nil, &got); status != 200 || got.Walkthrough == nil {
		t.Fatalf("the walkthrough: %d %+v", status, got)
	}
	wt := got.Walkthrough
	if wt.Version != 1 || wt.Screens != 2 || len(wt.Sections) != 2 || wt.Sections[0].Title != "Shop" ||
		wt.Sections[1].Title != "Admin" || len(wt.Sections[1].Screens) != 1 || wt.Sections[0].Screens[0].ImageURL != "" {
		t.Fatalf("the walkthrough %+v", wt)
	}
	sc := wt.Sections[1].Screens[0]
	if sc.Title != "Admin" || sc.URLPath != "/admin" || !strings.HasPrefix(sc.ImageURL, "/api/projects/"+pr.ID+"/walkthrough/images/") ||
		sc.ThumbURL != sc.ImageURL+"?size=thumb" {
		t.Fatalf("its screen %+v", sc)
	}
	if status, body := get(t, owner, sc.ImageURL); status != 200 || string(body) != string(pic) {
		t.Fatalf("its picture %d %q", status, body)
	}
	if status, body := get(t, owner, sc.ThumbURL); status != 200 || string(body) != "a thumb" {
		t.Fatalf("its thumbnail %d %q", status, body)
	}
	// Another customer reads neither.
	other := r.customer("other@example.com")
	if status, _ := other.refused("GET", "/api/projects/"+pr.ID+"/walkthrough", nil); status != 404 {
		t.Fatalf("another's walkthrough: %d", status)
	}
	if status, _ := get(t, other, sc.ImageURL); status != 404 {
		t.Fatalf("another's picture: %d", status)
	}
	// Another project's picture is not this one's.
	mine := r.liveProject(other, "salon")
	if status, _ := get(t, other, strings.Replace(sc.ImageURL, pr.ID, mine.ID, 1)); status != 404 {
		t.Fatalf("a picture read through another project: %d", status)
	}
}

func TestAnAdminMakesTheWalkthroughForAReason(t *testing.T) {
	r, boss, _ := adminRig(t)
	ctx := context.Background()
	owner := r.customer("owner@example.com")
	pr := owner.project("shop")
	path := "/api/admin/projects/" + pr.ID + "/walkthrough"
	read := func() adminWalkthroughAnswer {
		t.Helper()
		var out adminWalkthroughAnswer
		if status := boss.do("GET", path, nil, &out); status != 200 {
			t.Fatalf("the admin's walkthrough %d", status)
		}
		return out
	}

	// Not live: refused, and said so before the button is pressed.
	if got := read(); got.Walkthrough != nil || got.Run != nil || got.Refusal == nil || got.Refusal.Code != "not_live" {
		t.Fatalf("not live: %+v", got)
	}
	if status, code := boss.refused("POST", path, map[string]string{"reason": "The owner asked"}); status != 409 || code != "not_live" {
		t.Fatalf("not live: %d %s", status, code)
	}
	p, _ := r.store.Project(ctx, pr.ID)
	p.Status, p.LiveURL, p.RepoFullName = store.ProjectLive, "https://web-shop.example", "og-rak/shop"
	if err := r.store.UpdateProject(ctx, p); err != nil {
		t.Fatal(err)
	}

	// A reason is asked for.
	for _, reason := range []string{"", "  ", "ok"} {
		if status, code := boss.refused("POST", path, map[string]string{"reason": reason}); status != 400 || code != "reason_required" {
			t.Fatalf("the reason %q: %d %s", reason, status, code)
		}
	}
	// A build of the app runs: refused.
	r.store.CreateBuild(ctx, store.Build{ProjectID: pr.ID, Kind: store.BuildFix, Attempt: 1})
	if status, code := boss.refused("POST", path, map[string]string{"reason": "The owner asked"}); status != 409 || code != "build_running" {
		t.Fatalf("a build runs: %d %s", status, code)
	}
	r.finish(pr.ID, store.BuildSucceeded, "", store.Build{})
	if got := read(); got.Refusal != nil {
		t.Fatalf("nothing runs, and it is refused: %+v", got.Refusal)
	}
	var started struct {
		Run adminWalkthroughRun `json:"run"`
	}
	if status := boss.do("POST", path, map[string]string{"reason": "  The owner asked for it  "}, &started); status != 202 ||
		started.Run.State != "running" || started.Run.BuildID == "" {
		t.Fatalf("started: %d %+v", status, started)
	}
	wb, err := r.store.Build(ctx, started.Run.BuildID)
	if err != nil || wb.Kind != store.BuildWalkthrough || wb.Status != store.BuildQueued || wb.ProjectID != pr.ID {
		t.Fatalf("the build %v %+v", err, wb)
	}
	// Kept in the audit log, with who asked and why.
	rows := auditRows(t, boss, "?action=walkthrough.run")
	if len(rows) != 1 || rows[0]["admin_email"] != "boss@rak.example" || rows[0]["project_id"] != pr.ID ||
		rows[0]["user_id"] != owner.user.ID || rows[0]["reason"] != "The owner asked for it" {
		t.Fatalf("the audit log %+v", rows)
	}
	if d := detailsOf(t, rows[0]); d["build_id"] != wb.ID || d["refresh"] != false {
		t.Fatalf("its details %v", d)
	}
	// While it runs: a second is refused, and the console shows it running.
	if status, code := boss.refused("POST", path, map[string]string{"reason": "Again please"}); status != 409 || code != "walkthrough_running" {
		t.Fatalf("a second run: %d %s", status, code)
	}
	if got := read(); got.Run == nil || got.Run.State != "running" || got.Refusal == nil || got.Refusal.Code != "walkthrough_running" {
		t.Fatalf("while it runs: %+v", got)
	}
	// The customer sees no build of theirs.
	var project struct {
		Build  *store.Build  `json:"build"`
		Builds []store.Build `json:"builds"`
	}
	if status := owner.do("GET", "/api/projects/"+pr.ID, nil, &project); status != 200 || project.Build != nil {
		t.Fatalf("the customer's project %d %+v", status, project.Build)
	}
	for _, x := range project.Builds {
		if x.Kind == store.BuildWalkthrough {
			t.Fatalf("the customer is shown the walkthrough's run: %+v", project.Builds)
		}
	}
	// It fails, saying why; then it is done, the walkthrough read with its
	// pictures at the admin console's address.
	r.finish(pr.ID, store.BuildFailed, "The builder stopped.", store.Build{})
	if got := read(); got.Run == nil || got.Run.State != "failed" || got.Run.Error != "The builder stopped." || got.Refusal != nil {
		t.Fatalf("failed: %+v", got)
	}
	saveWalkthrough(t, r, pr.ID)
	got := read()
	if got.Walkthrough == nil || got.Walkthrough.Screens != 2 ||
		!strings.HasPrefix(got.Walkthrough.Sections[1].Screens[0].ImageURL, "/api/admin/projects/"+pr.ID+"/walkthrough/images/") {
		t.Fatalf("the walkthrough %+v", got.Walkthrough)
	}
	if status, _ := get(t, boss, got.Walkthrough.Sections[1].Screens[0].ImageURL); status != 200 {
		t.Fatalf("the admin's picture: %d", status)
	}
	// Made again: its audit row says so.
	if status := boss.do("POST", path, map[string]string{"reason": "Refresh it"}, &started); status != 202 {
		t.Fatalf("again: %d", status)
	}
	rows = auditRows(t, boss, "?action=walkthrough.run")
	if len(rows) != 2 || detailsOf(t, rows[0])["refresh"] != true {
		t.Fatalf("the audit log %+v", rows)
	}
	// A customer reaches none of it.
	if status, code := owner.refused("POST", path, map[string]string{"reason": "Mine"}); status != 404 || code != "not_found" {
		t.Fatalf("a customer's run: %d %s", status, code)
	}
}

// A change accepted while a build ran waits to be built once it ends: no
// walkthrough run starts before it.
func TestAWalkthroughWaitsForAChangeAccepted(t *testing.T) {
	r, boss, _ := adminRig(t)
	ctx := context.Background()
	owner := r.customer("owner@example.com")
	pr := owner.project("shop")
	p, _ := r.store.Project(ctx, pr.ID)
	p.Status, p.LiveURL, p.RepoFullName = store.ProjectLive, "https://web-shop.example", "og-rak/shop"
	if err := r.store.UpdateProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	b := must(r.store.CreateBuild(ctx, store.Build{ProjectID: pr.ID, Kind: store.BuildFix, Attempt: 1}))
	ch, err := r.store.ProposeChangePlan(ctx, pr.ID, portalPlan)
	if err != nil {
		t.Fatal(err)
	}
	if status := owner.do("POST", customerAccept(pr.ID, ch.ID), nil, nil); status != 200 && status != 202 {
		t.Fatalf("the change accepted: %d", status)
	}
	// The build has ended, and the change is not built yet.
	b.Status, b.Stage = store.BuildSucceeded, store.StageDone
	if err := r.store.UpdateBuild(ctx, b); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.NextAcceptedChange(ctx, pr.ID); err != nil {
		t.Fatalf("no change waits: %v", err)
	}
	path := "/api/admin/projects/" + pr.ID + "/walkthrough"
	if status, code := boss.refused("POST", path, map[string]string{"reason": "The owner asked"}); status != 409 || code != "change_waiting" {
		t.Fatalf("a change waits: %d %s", status, code)
	}
	if rows := auditRows(t, boss, "?action=walkthrough.run"); len(rows) != 0 {
		t.Fatalf("a refused run was kept: %+v", rows)
	}
}

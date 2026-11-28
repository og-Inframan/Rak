package web

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/store"
)

// goApp is one of the customer's apps, live on a Go backend.
func (r *rig) goApp(c *customer, name string) store.Project {
	r.t.Helper()
	ctx := context.Background()
	pr := must(r.pg.CreateProject(ctx, c.user.ID, name))
	pr.Status, pr.LiveURL, pr.RepoFullName = store.ProjectLive, "https://web-"+pr.Slug+".prod.inframan.live", "rak-apps/"+pr.Slug
	pr.AppID = "app-" + pr.Slug
	must0(r.t, r.pg.UpdateProject(ctx, pr))
	must0(r.t, r.pg.SetProjectBackend(ctx, pr.ID, store.BackendGo))
	return pr
}

type movesAnswer struct {
	Moves   []adminMove                  `json:"moves"`
	Total   int                          `json:"total"`
	HasMore bool                         `json:"has_more"`
	Counts  map[store.MigrationState]int `json:"counts"`
	OnGo    int                          `json:"on_go"`
}

func TestMovesOntoTheEngineAreAnAdminsAlone(t *testing.T) {
	r, boss, _ := adminRig(t)
	rosa := r.customer("rosa@example.com")
	bakery := r.goApp(rosa, "Bakery")
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{"POST", "/api/admin/migrations/engine", map[string]any{"project_ids": []string{bakery.ID}, "reason": "Move it"}},
		{"POST", "/api/admin/migrations/engine", map[string]any{"reason": "Move them all"}},
		{"GET", "/api/admin/migrations/engine", nil},
		{"GET", "/api/admin/migrations/engine/00000000-0000-4000-8000-000000000000", nil},
	} {
		if status, code := rosa.refused(c.method, c.path, c.body); status != 404 || code != "not_found" {
			t.Fatalf("a customer %s %s: %d %s", c.method, c.path, status, code)
		}
		if c.method == "GET" {
			var e apiError
			if status := r.getWithoutSession(c.path, &e); status != 404 || e.Code != "not_found" {
				t.Fatalf("signed out %s: %d %+v", c.path, status, e)
			}
		}
	}
	n := must(r.pg.EngineMigrationCounts(context.Background()))
	if n[store.MigrationQueued]+n[store.MigrationRunning] != 0 {
		t.Fatalf("a customer's ask queued a move: %v", n)
	}
	if rows := auditRows(t, boss, ""); len(rows) != 0 {
		t.Fatalf("a customer's requests were kept: %+v", rows)
	}
	if b := must(r.pg.ProjectBackend(context.Background(), bakery.ID)); b != store.BackendGo {
		t.Fatalf("the backend %q", b)
	}
}

func TestAMoveIsAskedForWithWhyAndKeptInTheAuditLog(t *testing.T) {
	r, boss, logs := adminRig(t)
	ctx := context.Background()
	rosa := r.customer("rosa@example.com")
	bakery := r.goApp(rosa, "Bakery")
	salon := r.goApp(rosa, "Salon")
	site := must(r.pg.CreateProject(ctx, rosa.user.ID, "Site")) // no server

	// No reason, or one too short: refused, nothing asked.
	for _, reason := range []string{"", "  ", "ok"} {
		if status, code := boss.refused("POST", "/api/admin/migrations/engine",
			map[string]any{"project_ids": []string{bakery.ID}, "reason": reason}); status != 400 || code != "invalid_reason" {
			t.Fatalf("reason %q: %d %s", reason, status, code)
		}
	}
	// An app that is not on Go refuses the whole ask.
	status, body := boss.refusedWith("POST", "/api/admin/migrations/engine",
		map[string]any{"project_ids": []string{bakery.ID, site.ID}, "reason": "The first two"})
	if status != 409 || body["code"] != "not_go" || !strings.Contains(body["error"].(string), "Site has no server to move") {
		t.Fatalf("a site with no server %d %v", status, body)
	}
	if n := must(r.pg.EngineMigrationCounts(ctx)); n[store.MigrationQueued]+n[store.MigrationRunning] != 0 {
		t.Fatalf("a refused ask queued %v", n)
	}
	if rows := auditRows(t, boss, ""); len(rows) != 0 {
		t.Fatalf("a refused ask was kept: %+v", rows)
	}

	// The bakery's move: queued, and started at once, as none runs.
	var asked struct{ Moves []adminMove }
	if status := boss.do("POST", "/api/admin/migrations/engine",
		map[string]any{"project_ids": []string{bakery.ID, bakery.ID}, "reason": " Its   server is one route "}, &asked); status != 202 {
		t.Fatalf("the ask %d", status)
	}
	if len(asked.Moves) != 1 || asked.Moves[0].State != store.MigrationRunning || asked.Moves[0].BuildID == "" ||
		asked.Moves[0].Project == nil || asked.Moves[0].Project.Name != "Bakery" || asked.Moves[0].Reason != "Its server is one route" ||
		asked.Moves[0].AskedByEmail != "boss@rak.example" {
		t.Fatalf("the move %+v", asked.Moves)
	}
	b := must(r.pg.Build(ctx, asked.Moves[0].BuildID))
	if b.Kind != store.BuildMoveToEngine || b.Status != store.BuildQueued {
		t.Fatalf("its build %+v", b)
	}
	// Every Go app, with none named: the salon queues behind it, and the
	// bakery keeps the move it has.
	var all struct{ Moves []adminMove }
	if status := boss.do("POST", "/api/admin/migrations/engine", map[string]any{"reason": "Every Go app"}, &all); status != 202 {
		t.Fatalf("every Go app %d", status)
	}
	if len(all.Moves) != 2 || all.Moves[0].ID != asked.Moves[0].ID || all.Moves[1].ProjectID != salon.ID ||
		all.Moves[1].State != store.MigrationQueued {
		t.Fatalf("every Go app %+v", all.Moves)
	}

	// The audit log: a row an app asked for, with why.
	rows := auditRows(t, boss, "")
	if len(rows) != 3 {
		t.Fatalf("the audit %+v", rows)
	}
	for _, row := range rows {
		if row["action"] != "engine.move" || row["admin_email"] != "boss@rak.example" || row["user_id"] != rosa.user.ID {
			t.Fatalf("an audit row %+v", row)
		}
	}
	first := rows[len(rows)-1]
	var details map[string]any
	raw, _ := json.Marshal(first["details"])
	_ = json.Unmarshal(raw, &details)
	if first["reason"] != "Its server is one route" || first["project_id"] != bakery.ID || details["move_id"] != asked.Moves[0].ID {
		t.Fatalf("the first row %+v", first)
	}

	// The list: newest first, counted by state, and the apps on Go.
	var list movesAnswer
	if status := boss.do("GET", "/api/admin/migrations/engine", nil, &list); status != 200 {
		t.Fatalf("the list %d", status)
	}
	if list.Total != 2 || list.Counts[store.MigrationRunning] != 1 || list.Counts[store.MigrationQueued] != 1 ||
		list.Counts[store.MigrationLive] != 0 || list.OnGo != 2 || list.Moves[0].ProjectID != salon.ID {
		t.Fatalf("the list %+v", list)
	}
	if status := boss.do("GET", "/api/admin/migrations/engine?state=queued", nil, &list); status != 200 || list.Total != 1 {
		t.Fatalf("the queued %d %+v", status, list)
	}
	if status, code := boss.refused("GET", "/api/admin/migrations/engine?state=gone", nil); status != 400 || code != "invalid_state" {
		t.Fatalf("a state that is none %d %s", status, code)
	}

	// Once live, the report is read on the move and the project, and the
	// backend is the engine's.
	must0(t, r.pg.FinishEngineMigration(ctx, asked.Moves[0].ID, store.MigrationLive, "Moved: 6 routes.\n\nRAK's checks: …", "", 3_000_000))
	var one struct{ Move adminMove }
	if status := boss.do("GET", "/api/admin/migrations/engine/"+asked.Moves[0].ID, nil, &one); status != 200 ||
		one.Move.State != store.MigrationLive || !strings.HasPrefix(one.Move.Report, "Moved: 6 routes.") || one.Move.CostMicros != 3_000_000 {
		t.Fatalf("the move %d %+v", status, one)
	}
	var page struct{ Project adminProjectRow }
	if status := boss.do("GET", "/api/admin/projects/"+bakery.ID, nil, &page); status != 200 ||
		page.Project.Backend != string(store.BackendEngine) || page.Project.Move == nil || page.Project.Move.Report == "" {
		t.Fatalf("the project's page %d %+v", status, page.Project)
	}
	var projects struct{ Projects []adminProjectRow }
	if status := boss.do("GET", "/api/admin/projects", nil, &projects); status != 200 {
		t.Fatalf("the projects %d", status)
	}
	backends := map[string]string{}
	for _, p := range projects.Projects {
		backends[p.Name] = p.Backend
		if p.Move != nil && p.Move.Report != "" {
			t.Fatal("a list of projects carries a move's report")
		}
	}
	if backends["Bakery"] != "engine" || backends["Salon"] != "go" || backends["Site"] != "" {
		t.Fatalf("the backends %v", backends)
	}
	// A moved app is not moved again.
	if status, code := boss.refused("POST", "/api/admin/migrations/engine",
		map[string]any{"project_ids": []string{bakery.ID}, "reason": "Once more"}); status != 409 || code != "not_go" {
		t.Fatalf("a moved app asked again %d %s", status, code)
	}
	if strings.Contains(logs.String(), "rosa@example.com") {
		t.Fatalf("the log names a customer: %s", logs.String())
	}
}

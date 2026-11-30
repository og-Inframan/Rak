package inframan

import (
	"context"
	"reflect"
	"testing"
)

func TestTrafficMovesBetweenReleases(t *testing.T) {
	f, p := newPlatform(t)
	served := revision("r5", 5, "active", "Push (main, 1234567)")
	served["traffic_weight"] = 100
	f.answer("GET", "/v1/capabilities/applications/app-1/revisions", 200, []any{
		revision("r6", 6, "unchanged", "Push (main, abc1234)"),
		served,
		revision("r4", 4, "retired", "Push (main, 7654321)"),
		revision("r3", 3, "failed", "Push (main, deadbee)"),
	})
	var bodies []map[string]any
	f.on("PATCH", "/v1/capabilities/applications/app-1/revision-setting", func(r request) (int, any) {
		bodies = append(bodies, r.Body)
		return 200, map[string]any{"status": "queued", "reconciling": true}
	})
	ctx := context.Background()
	revs, err := p.Revisions(ctx, "app-1")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range revs {
		got = append(got, r.ID+":"+r.Status+":"+r.Commit)
	}
	if want := []string{"r6:unchanged:abc1234", "r5:active:1234567", "r4:retired:7654321", "r3:failed:deadbee"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("revisions %v", got)
	}
	if revs[1].Number != 5 || revs[1].TrafficWeight != 100 || !revs[1].Routable() || !revs[2].Routable() || revs[0].Routable() || revs[3].Routable() {
		t.Fatalf("revisions %+v", revs)
	}
	if err := p.ServeRevision(ctx, "app-1", "r4"); err != nil {
		t.Fatal(err)
	}
	if err := p.ServeLatest(ctx, "app-1"); err != nil {
		t.Fatal(err)
	}
	if err := p.ServeRevision(ctx, "app-1", ""); err == nil {
		t.Fatal("no revision was served")
	}
	want := []map[string]any{{"mode": "fixed", "revision_id": "r4"}, {"mode": "latest"}}
	if !reflect.DeepEqual(bodies, want) {
		t.Fatalf("settings sent %v", bodies)
	}
	sameCalls(t, f.calls(), []string{
		"GET /v1/capabilities/applications/app-1/revisions?limit=100",
		"PATCH /v1/capabilities/applications/app-1/revision-setting",
		"PATCH /v1/capabilities/applications/app-1/revision-setting",
	})
}

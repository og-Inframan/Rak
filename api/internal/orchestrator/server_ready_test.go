package orchestrator

import (
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// tiffinBoot is the error Ghar ka Tiffin's engine boot refused its step 2's
// app.yaml with, on every start.
const tiffinBoot = "core: migrating: store: the tables cannot be changed to match the app: " +
	"collections.kitchens.flows.status: the flow's state is a column named status, which is taken"

// A release whose app answers while its server says its boot failed is not
// live: it is a release to fix, its builder given the server's own error.
func TestAReleaseWhoseServerCannotBootIsFixed(t *testing.T) {
	e := stepsEnv(t, mustSave, false, true)
	e.onPlan(plans.GoLive, 500*plans.MilliPerCredit)
	e.healthBodies = []string{`{"status":"ok","database":"failed","error":"` + tiffinBoot + `"}`, `{"status":"ok","database":"ready"}`}
	e.runAll(e.engine("w1"))
	if got := e.kinds(); got != "initial:1:failed fix:1:succeeded step:2:succeeded" {
		t.Fatalf("the builds ran as %s", got)
	}
	bs := e.builds()
	if !hasLine(e.messages(bs[0].ID), "smoke: Release 1 is out, but the app's server could not start: "+
		"https://web-bakery.prod-1234abcd.inframan.live/api/health says its boot stopped, so every data call answers 503 \"starting\".") {
		t.Fatalf("the first build's feed: %q", e.messages(bs[0].ID))
	}
	fix := ""
	for _, in := range e.pf.inputs() {
		if strings.Contains(in, "The server's boot error, as it said it:\n"+tiffinBoot) {
			fix = in
		}
	}
	if fix == "" {
		t.Fatalf("the fix's builder was not given the boot's error: %q", e.pf.inputs())
	}
}

// A server that still says its database is starting once the smoke stage
// has waited its time is not live either: after RAK's fixes, the build
// fails saying so.
func TestAServerThatNeverBecomesReadyIsNotLive(t *testing.T) {
	e := stepsEnv(t, mustSave, false, true)
	e.onPlan(plans.GoLive, 500*plans.MilliPerCredit)
	e.healthBodies = []string{`{"status":"ok","database":"starting"}`}
	e.runAll(e.engine("w1"))
	if got := e.kinds(); got != "initial:1:failed fix:1:failed fix:1:failed" {
		t.Fatalf("the builds ran as %s", got)
	}
	if _, b := e.reload(); !strings.Contains(e.builds()[2].Error, "the app's server never became ready") || b.Status != store.BuildFailed {
		t.Fatalf("the last build: %+v", e.builds()[2])
	}
	for _, in := range e.pf.inputs()[1:] {
		if !strings.Contains(in, "still said its database was starting") {
			t.Fatalf("a fix's builder was given %q", in)
		}
	}
}

package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store"
)

// tiffin is Ghar ka Tiffin's app.yaml as its step 2 wrote it, cut to what
// broke it: kitchens and riders each declare a field status beside a flow
// status. rak-engine check passed it, and the engine's boot refused it on
// every start ("core: migrating: store: the tables cannot be changed to
// match the app: collections.kitchens.flows.status: the flow's state is a
// column named status, which is taken; …"), so its API answered 503
// starting for good.
const tiffin = `app: ghar-ka-tiffin
timezone: Asia/Kolkata
collections:
  kitchens:
    fields:
      name: { type: text, required: true }
      status: { type: enum, values: [open, closed] }
    flows:
      status:
        initial: open
        transitions:
          close: { from: open, to: closed, by: [anyone] }
          reopen: { from: closed, to: open, by: [anyone] }
  riders:
    fields:
      name: { type: text, required: true }
      status: { type: enum, values: [idle, busy] }
    flows:
      status:
        initial: idle
        transitions:
          take: { from: idle, to: busy, by: [anyone] }
          free: { from: busy, to: idle, by: [anyone] }
`

// tablePaths are the paths the store's tables refuse of data, as the boot's
// migration names them.
func tablePaths(t *testing.T, data string) []string {
	t.Helper()
	app, err := spec.Parse([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.Tables(app)
	var me *store.MigrateError
	if !errors.As(err, &me) {
		t.Fatalf("the tables were not refused: %v", err)
	}
	var out []string
	for _, p := range me.Problems {
		path, _, _ := strings.Cut(p, ": ")
		out = append(out, path)
	}
	return out
}

// checked is what checkData says, path by path.
func checked(data string) map[string]string {
	out := map[string]string{}
	for _, p := range checkData([]byte(data)) {
		out[normPath(p.Path)] = p.Message
	}
	return out
}

// TestCheckSaysWhatTheTablesRefuse: every problem the store's tables refuse
// (what the boot's migration refuses of any database) is a problem of
// rak-engine check, of /v1/check and of serve's own check, at the same
// path. Tiffin's file is refused for both its collections, where the check
// passed it before.
func TestCheckSaysWhatTheTablesRefuse(t *testing.T) {
	paths := tablePaths(t, tiffin)
	if strings.Join(paths, " ") != "collections.kitchens.flows.status collections.riders.flows.status" {
		t.Fatalf("the tables refuse %v", paths)
	}
	got := checked(tiffin)
	for _, p := range paths {
		if got[p] == "" {
			t.Fatalf("check says nothing at %s, which the boot refuses: %v", p, got)
		}
		if !strings.Contains(got[p], "leave the field out") {
			t.Fatalf("%s: %s", p, got[p])
		}
	}
	code, out, _ := runCmd("check", write(t, tiffin))
	if code != 1 || !strings.Contains(out, "collections.kitchens.flows.status: ") || !strings.Contains(out, "collections.riders.flows.status: ") {
		t.Fatalf("rak-engine check of Tiffin's file: %d\n%s", code, out)
	}

	// One only the tables refuse, which spec.Check passes: a flow named as a
	// column every row has. The check says it in the store's own words.
	created := strings.Replace(tiffin, "    flows:\n      status:\n        initial: idle", "    flows:\n      created_at:\n        initial: idle", 1)
	if paths := tablePaths(t, created); !contains(paths, "collections.riders.flows.created_at") {
		t.Fatalf("the tables refuse %v", paths)
	}
	if got := checked(created)["collections.riders.flows.created_at"]; got != "the flow's state is a column named created_at, which is taken" {
		t.Fatalf("a flow named created_at: %q", got)
	}

	// A file the tables take has nothing more said of it.
	fixed := strings.ReplaceAll(tiffin, "      status: { type: enum, values: [open, closed] }\n", "")
	fixed = strings.ReplaceAll(fixed, "      status: { type: enum, values: [idle, busy] }\n", "")
	if ps := checkData([]byte(fixed)); len(ps) != 0 {
		t.Fatalf("Tiffin's file without its status fields: %v", ps)
	}
	if code, _, stderr := runCmd("check", write(t, fixed)); code != 0 || !strings.Contains(stderr, "no problems") {
		t.Fatalf("Tiffin's file without its status fields: %d %s", code, stderr)
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

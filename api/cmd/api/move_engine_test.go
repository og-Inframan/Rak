package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/engine"
)

const testEngineImage = "asia-south1-docker.pkg.dev/og-inframan/prod-f498af8b-registry/engine:019c91af658d45cc@sha256:" +
	"b4f7fb808552e88f4ab04a421f3858fdb8a0fa43657966d3343900511caa242d"

// A move is made with the engine's tools (the check and the format) and
// the engine form's Dockerfile, with the import where it is asked for; with
// no tools, a move's check and format fail, saying so.
func TestAMoveIsMadeWithTheEnginesToolsAndForm(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/check":
			_ = json.NewEncoder(w).Encode(map[string]any{"problems": []map[string]string{{"path": "collections.orders", "message": "no fields."}}})
		case "/v1/format":
			_ = json.NewEncoder(w).Encode(map[string]string{"markdown": "# app.yaml\n"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	tools, err := engine.NewTools(srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	m := moveEngine{tools: tools}
	ctx := context.Background()
	problems, err := m.Check(ctx, "app: bakery\n")
	if err != nil || len(problems) != 1 || problems[0].Path != "collections.orders" || problems[0].Message != "no fields." {
		t.Fatalf("the check %+v %v", problems, err)
	}
	if format, err := m.Format(ctx); err != nil || format != "# app.yaml\n" {
		t.Fatalf("the format %q %v", format, err)
	}
	with, err := m.Dockerfile(testEngineImage, true)
	if err != nil || !strings.Contains(string(with), "COPY backend/import.sql /app/import.sql") {
		t.Fatalf("the importing Dockerfile: %v\n%s", err, with)
	}
	without, err := m.Dockerfile(testEngineImage, false)
	if err != nil || strings.Contains(string(without), "import.sql") || !strings.Contains(string(without), testEngineImage) {
		t.Fatalf("the Dockerfile: %v\n%s", err, without)
	}

	none := moveEngine{}
	if _, err := none.Check(ctx, "app: bakery\n"); err == nil || !strings.Contains(err.Error(), "ENGINE_TOOLS_URL") {
		t.Errorf("a check with no tools: %v", err)
	}
	if _, err := none.Format(ctx); err == nil {
		t.Error("a format with no tools was given")
	}
}

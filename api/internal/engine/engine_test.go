package engine

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// fakeTools is rak-engine tools as part E's contract says it answers
// (docs/plans/engine-switch.md): what it was asked, and its answers.
type fakeTools struct {
	t      *testing.T
	asked  []string
	bodies []string
}

func (f *fakeTools) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.asked = append(f.asked, r.Method+" "+r.URL.Path)
	raw, _ := io.ReadAll(r.Body)
	f.bodies = append(f.bodies, string(raw))
	var in struct {
		AppYAML string `json:"app_yaml"`
	}
	if r.Method == http.MethodPost {
		if r.Header.Get("Content-Type") != "application/json" {
			http.Error(w, "json only", http.StatusUnsupportedMediaType)
			return
		}
		if err := json.Unmarshal(raw, &in); err != nil {
			http.Error(w, "bad body", http.StatusBadRequest)
			return
		}
	}
	good := strings.Contains(in.AppYAML, "app: shop")
	w.Header().Set("Content-Type", "application/json")
	switch r.Method + " " + r.URL.Path {
	case "POST /tools/v1/check":
		if good {
			_, _ = io.WriteString(w, `{"problems": []}`)
			return
		}
		_, _ = io.WriteString(w, `{"problems": [{"path": "app", "message": "An app needs its name."}]}`)
	case "POST /tools/v1/client":
		if good {
			_, _ = io.WriteString(w, `{"client": "export const api = {};\n"}`)
			return
		}
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = io.WriteString(w, `{"problems": [{"path": "app", "message": "An app needs its name."}]}`)
	case "GET /tools/v1/format":
		_, _ = io.WriteString(w, `{"markdown": "# app.yaml\n"}`)
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"error": "not found"}`)
	}
}

func newTools(t *testing.T) (*Tools, *fakeTools) {
	t.Helper()
	f := &fakeTools{t: t}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	tools, err := NewTools(srv.URL+"/tools/", srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	return tools, f
}

func TestTheToolsCheckAFile(t *testing.T) {
	tools, f := newTools(t)
	ctx := context.Background()
	problems, err := tools.Check(ctx, "app: shop\n")
	if err != nil || len(problems) != 0 || problems == nil {
		t.Fatalf("a good file: %v, %v", problems, err)
	}
	problems, err = tools.Check(ctx, "collections: {}\n")
	if err != nil || len(problems) != 1 || problems[0].String() != "app: An app needs its name." {
		t.Fatalf("a file with a problem: %v, %v", problems, err)
	}
	if f.asked[0] != "POST /tools/v1/check" || f.bodies[0] != `{"app_yaml":"app: shop\n"}` {
		t.Fatalf("asked %v with %v", f.asked, f.bodies)
	}
}

func TestTheToolsMakeAClient(t *testing.T) {
	tools, _ := newTools(t)
	ctx := context.Background()
	client, problems, err := tools.Client(ctx, "app: shop\n")
	if err != nil || len(problems) != 0 || client != "export const api = {};\n" {
		t.Fatalf("a good file: %q, %v, %v", client, problems, err)
	}
	client, problems, err = tools.Client(ctx, "nothing")
	if err != nil || client != "" || len(problems) != 1 || problems[0].Path != "app" {
		t.Fatalf("a file with a problem: %q, %v, %v", client, problems, err)
	}
	md, err := tools.Format(ctx)
	if err != nil || md != "# app.yaml\n" {
		t.Fatalf("the format: %q, %v", md, err)
	}
}

func TestTheToolsRefuse(t *testing.T) {
	tools, f := newTools(t)
	ctx := context.Background()
	if _, err := tools.Check(ctx, strings.Repeat("x", MaxAppYAML+1)); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("a file too large: %v", err)
	}
	if len(f.asked) != 0 {
		t.Fatalf("a file too large was sent: %v", f.asked)
	}
	// An answer the tools do not give: a 500, or not JSON.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/check" {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		_, _ = io.WriteString(w, "<html>")
	}))
	defer srv.Close()
	bad, err := NewTools(srv.URL, srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	var se *StatusError
	if _, err := bad.Check(ctx, "app: shop"); !errors.As(err, &se) || se.Status != 500 || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("a 500: %v", err)
	}
	if _, _, err := bad.Client(ctx, "app: shop"); !errors.As(err, &se) || !strings.Contains(err.Error(), "not JSON") {
		t.Fatalf("not JSON: %v", err)
	}
	for _, base := range []string{"", "engine", "ftp://engine", "http://", "http://engine?x=1"} {
		if _, err := NewTools(base, nil); err == nil {
			t.Errorf("%q was taken as the tools' address", base)
		}
	}
}

// fakeInframan is Inframan's API as the SDK's client calls it.
type fakeInframan struct {
	calls  []string
	apps   string
	active string
	image  string
	err    error
}

func (f *fakeInframan) Call(_ context.Context, name string, args map[string]any, out any) error {
	f.calls = append(f.calls, name)
	if f.err != nil {
		return f.err
	}
	var answer string
	switch name {
	case "list_applications":
		if args["infrastructure_id"] != "infra-prod" || args["status"] != "active" {
			answer = `[]`
		} else {
			answer = f.apps
		}
	case "get_service":
		if args["service_id"] != "svc-engine" {
			return errors.New("no such service")
		}
		answer = `{"id": "svc-engine", "active_deployment_id": "` + f.active + `"}`
	case "get_deployment":
		if args["deployment_id"] != f.active {
			return errors.New("no such deployment")
		}
		answer = `{"id": "` + f.active + `", "status": "DEPLOYED", "image_url": "` + f.image + `"}`
	default:
		return errors.New("no capability " + name)
	}
	return json.Unmarshal([]byte(answer), out)
}

const (
	rakApps = `[{"id": "app-other", "name": "other", "status": "active", "services": [{"id": "svc-x", "name": "engine"}]},
		{"id": "app-rak", "name": "rak", "status": "active", "services": [{"id": "svc-api", "name": "api"}, {"id": "svc-engine", "name": "engine"}]}]`
	engineImage = "asia-south1-docker.pkg.dev/og-inframan/prod-f498af8b-registry/engine:019c91af658d45cc@sha256:" +
		"b4f7fb808552e88f4ab04a421f3858fdb8a0fa43657966d3343900511caa242d"
)

func TestTheImageIsTheEngineServicesServingOne(t *testing.T) {
	f := &fakeInframan{apps: rakApps, active: "dep-7", image: engineImage}
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	images := NewImages(f, ImageOptions{InfrastructureID: "infra-prod", Now: func() time.Time { return now }})
	ctx := context.Background()
	got, err := images.Image(ctx)
	if err != nil || got != engineImage {
		t.Fatalf("the image is %q: %v", got, err)
	}
	// Kept a few minutes: asked again, nothing is read.
	if got, err := images.Image(ctx); err != nil || got != engineImage || len(f.calls) != 3 {
		t.Fatalf("asked again: %q, %v, after %v", got, err, f.calls)
	}
	// Past its time, the serving deployment is read again (its service is
	// known): a new release reaches the next app.
	now = now.Add(6 * time.Minute)
	f.active, f.image = "dep-8", strings.Replace(engineImage, "b4f7", "c5a8", 1)
	if got, err := images.Image(ctx); err != nil || got != f.image {
		t.Fatalf("after a release: %q, %v", got, err)
	}
	if strings.Join(f.calls, " ") != "list_applications get_service get_deployment get_service get_deployment" {
		t.Fatalf("the calls %v", f.calls)
	}
}

func TestAnImageNotReleasedIsSaid(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name string
		f    *fakeInframan
		why  string
	}{
		{"no application", &fakeInframan{apps: `[]`}, "no active application rak"},
		{"no service", &fakeInframan{apps: `[{"id": "app-rak", "name": "rak", "status": "active", "services": [{"id": "svc-api", "name": "api"}]}]`},
			"has no service engine"},
		{"no release", &fakeInframan{apps: rakApps}, "has no release serving"},
	} {
		_, err := NewImages(c.f, ImageOptions{InfrastructureID: "infra-prod"}).Image(ctx)
		if !errors.Is(err, ErrNotReleased) || !strings.Contains(err.Error(), c.why) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	// An image not pinned by its digest is never given: a tag can be pushed
	// again.
	f := &fakeInframan{apps: rakApps, active: "dep-7", image: "asia-south1-docker.pkg.dev/og/reg/engine:latest"}
	if _, err := NewImages(f, ImageOptions{InfrastructureID: "infra-prod"}).Image(ctx); err == nil ||
		errors.Is(err, ErrNotReleased) || !strings.Contains(err.Error(), "not pinned by its digest") {
		t.Fatalf("an image by its tag: %v", err)
	}
	// Inframan not answering is an error of its own, not "not released".
	f = &fakeInframan{err: errors.New("connection refused")}
	if _, err := NewImages(f, ImageOptions{}).Image(ctx); err == nil || errors.Is(err, ErrNotReleased) {
		t.Fatalf("Inframan down: %v", err)
	}
}

func TestPinned(t *testing.T) {
	for image, want := range map[string]bool{
		engineImage: true,
		"ghcr.io/og-inframan/rak-engine@sha256:" + strings.Repeat("a", 64): true,
		"localhost:5000/engine:v1@sha256:" + strings.Repeat("0", 64):       true,
		"engine:v1":         false,
		"engine@sha256:abc": false,
		"engine:v1@sha256:" + strings.Repeat("A", 64):                    false,
		"engine:v1@sha256:" + strings.Repeat("a", 64) + "\nRUN rm -rf /": false,
		"": false,
	} {
		if got := Pinned(image); got != want {
			t.Errorf("Pinned(%q) is %v", image, got)
		}
	}
}

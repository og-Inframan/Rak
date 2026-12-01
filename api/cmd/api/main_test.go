package main

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/config"
	"github.com/og-inframan/rak/api/internal/orchestrator/storefake"
	"github.com/og-inframan/rak/api/internal/planner"
	"github.com/og-inframan/rak/api/internal/previews"
	"github.com/og-inframan/rak/api/internal/store"
	"github.com/og-inframan/rak/api/internal/web"
)

// The designer is the web API's where DESIGNER_URL is set, and none
// otherwise: an interface holding a nil client is not nil, and every design
// turn would be sent to it. The Pro previews, which are designs, are the
// designer's where RAK has one, and the full planner's otherwise.
func TestTheDesignerIsSetOnlyWhereItHasAnAddress(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	full := planner.NewClient("http://planner-v1-00001.rak.svc.cluster.local")

	wc := webConfig(config.Config{}, log)
	if wc.Designer != nil {
		t.Fatalf("a designer with no DESIGNER_URL: %#v", wc.Designer)
	}
	if got := previewPlanner(wc, full); got != planner.Client(full) {
		t.Fatalf("with no designer the previews are %#v's, not the full planner's", got)
	}

	wc = webConfig(config.Config{DesignerURL: "http://designer-v1-00001.rak.svc.cluster.local"}, log)
	if wc.Designer == nil {
		t.Fatal("no designer, with DESIGNER_URL set")
	}
	if got := previewPlanner(wc, full); got != wc.Designer {
		t.Fatalf("with a designer the previews are %#v's, not the designer's", got)
	}
	if wc.LitePlanner != nil {
		t.Fatal("the designer's address made a light planner")
	}
}

// recorder is a planner that keeps what it was sent and answers done.
type recorder struct {
	mu   sync.Mutex
	sent []string
}

func (r *recorder) NewConversation(context.Context) (string, error) { return "CONV1", nil }

func (r *recorder) Send(_ context.Context, _, text string, emit func(planner.Event)) error {
	r.mu.Lock()
	r.sent = append(r.sent, text)
	r.mu.Unlock()
	emit(planner.Event{Kind: "done"})
	return nil
}

func (r *recorder) messages() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.sent...)
}

// A Pro preview asked for is made by the planner previewPlanner names: the
// designer where RAK has one, never the full planner then; and the full
// planner where it has none.
func TestThePreviewsAreTheDesigners(t *testing.T) {
	for _, withDesigner := range []bool{true, false} {
		name := "with no designer"
		if withDesigner {
			name = "with a designer"
		}
		t.Run(name, func(t *testing.T) {
			now := func() time.Time { return time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC) }
			st := storefake.New(now)
			p := liveFreeProject(t, st)
			full, designer := &recorder{}, &recorder{}
			wc := webConfig(config.Config{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
			if withDesigner {
				wc.Designer = designer
			}
			run := previews.New(previews.Config{Projects: 10, Now: now}, st, previewPlanner(wc, full))
			if _, err := run.Make(context.Background(), p); err != nil {
				t.Fatal(err)
			}
			run.Wait()
			asked, other := designer, full
			if !withDesigner {
				asked, other = full, designer
			}
			got := asked.messages()
			if len(got) == 0 || !strings.HasPrefix(got[0], previews.RequestPrefix) {
				t.Fatalf("the preview's planner was sent %q", got)
			}
			if n := len(other.messages()); n != 0 {
				t.Fatalf("the other planner was sent %d messages", n)
			}
		})
	}
}

// liveFreeProject is a Free customer's project whose first version is live,
// built from an accepted spec with a palette: one a preview is made for.
func liveFreeProject(t *testing.T, st *storefake.Store) store.Project {
	t.Helper()
	ctx := context.Background()
	u, err := st.UpsertGoogleUser(ctx, "ana@bakery.example", "Ana", "sub-ana")
	if err != nil {
		t.Fatal(err)
	}
	p, err := st.CreateProject(ctx, u.ID, "Ana's Bakery")
	if err != nil {
		t.Fatal(err)
	}
	sp, err := st.ProposeSpec(ctx, p.ID, store.SpecWebApp, "Ana's Bakery", "Cakes, ordered online.", "# Ana's Bakery",
		[]store.Step{{Title: "See the cakes", Description: "The home page."}})
	if err != nil {
		t.Fatal(err)
	}
	palette := store.Palette{Name: "Sunrise", Mood: "Warm.", Colors: store.PaletteColors{Background: "#fff8f0",
		Surface: "#ffffff", Text: "#2b1d14", Muted: "#7a6a5d", Primary: "#c2410c", Accent: "#0f766e"},
		Fonts: store.Fonts{Heading: "Fraunces", Body: "Inter"}}
	if _, err := st.ChooseSpecPalette(ctx, sp.ID, palette); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AcceptSpec(ctx, sp.ID); err != nil {
		t.Fatal(err)
	}
	p.Status, p.LiveURL = store.ProjectLive, "https://web-"+p.Slug+".example"
	if err := st.UpdateProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	p, err = st.Project(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// Android apps are made only where the service's address and the session
// secret (which seals their keys) are set; their assetlinks.json is written
// where RAK's GitHub App is, and an interface holding no App is nil.
func TestAndroidAppsAreSetUpOnlyWhereTheyCanBeMade(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	secret := []byte(strings.Repeat("s", 40))
	for _, cfg := range []config.Config{
		{SessionSecret: secret},
		{AndroidURL: "http://android-v1-00001.rak.svc.cluster.local"},
	} {
		var wc web.Config
		androidApps(&wc, cfg, nil, log)
		if wc.Android.Service != nil || wc.Android.Secret != nil {
			t.Fatalf("%+v set Android up: %+v", cfg, wc.Android)
		}
	}
	var wc web.Config
	androidApps(&wc, config.Config{AndroidURL: "http://android-v1-00001.rak.svc.cluster.local", SessionSecret: secret}, nil, log)
	if wc.Android.Service == nil || string(wc.Android.Secret) != string(secret) || wc.Android.GitHub != nil || wc.Android.Branch != "main" {
		t.Fatalf("set up: %+v", wc.Android)
	}
}

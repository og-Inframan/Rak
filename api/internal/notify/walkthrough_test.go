package notify

import (
	"slices"
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/store"
)

// A live note that says where to find what went live and the way to it
// is pushed with where, and emailed with both, as text steps: an email and
// a push carry no pictures.
func TestALiveMomentSaysWhereToFindIt(t *testing.T) {
	card := &store.NoticeCard{Event: store.NoticeChangeLive, URL: "https://web-bakery.prod.inframan.live",
		Where: "/admin → Partner accounts → Pending.",
		Screens: []store.NoticeScreen{
			{ID: "admin-home", Title: "Admin", How: []string{"Open /admin"}, Say: "Your admin.", ImageID: 4},
			{ID: "partners", Title: "Partner accounts", How: []string{"Tap Partner accounts"}, Say: "Every partner who signed up."},
		}}
	src := store.MomentSource{ProjectID: "p1"}
	w := WordsFor(store.MomentChangeLive, src, card, "Rosie's Bakery", "https://rak.example")
	if w.Where != "/admin → Partner accounts → Pending" || !strings.HasSuffix(w.Body, " Find it: /admin → Partner accounts → Pending.") {
		t.Fatalf("where %q, the push %q", w.Where, w.Body)
	}
	want := []string{"1. Admin: Open /admin. Your admin.", "2. Partner accounts: Tap Partner accounts. Every partner who signed up."}
	if !slices.Equal(w.Steps, want) {
		t.Fatalf("the steps %q", w.Steps)
	}
	e, err := Email(w, "Rosie", "rosie@example.com", "https://rak.example", "https://rak.example/u", "moment-1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(e.Text, "Where to find it: /admin → Partner accounts → Pending.\n1. Admin: Open /admin. Your admin.\n2. Partner accounts:") {
		t.Fatalf("the email's text:\n%s", e.Text)
	}
	if !strings.Contains(e.HTML, "Where to find it: /admin → Partner accounts → Pending.") ||
		!strings.Contains(e.HTML, `<li style="margin:0 0 6px;">Admin: Open /admin. Your admin.</li>`) || strings.Contains(e.HTML, "<img") {
		t.Fatalf("the email's HTML:\n%s", e.HTML)
	}

	// Every live moment says it; no other.
	for _, kind := range []store.MomentKind{store.MomentLive, store.MomentAllLive} {
		if w := WordsFor(kind, src, card, "Rosie's Bakery", "https://rak.example"); len(w.Steps) != 2 || w.Where == "" {
			t.Fatalf("%s: %+v", kind, w)
		}
	}
	if w := WordsFor(store.MomentFailed, src, card, "Rosie's Bakery", "https://rak.example"); w.Where != "" || len(w.Steps) != 0 {
		t.Fatalf("a failure says where: %+v", w)
	}
}

// With no where and no screens, a live moment's words are what they were.
func TestALiveMomentWithNoWhereIsAsBefore(t *testing.T) {
	src := store.MomentSource{ProjectID: "p1"}
	plain := &store.NoticeCard{Event: store.NoticeChangeLive, URL: "https://web-bakery.prod.inframan.live"}
	w := WordsFor(store.MomentChangeLive, src, plain, "Rosie's Bakery", "https://rak.example")
	if w.Where != "" || w.Steps != nil || strings.Contains(w.Body, "Find it") {
		t.Fatalf("%+v", w)
	}
	e, err := Email(w, "Rosie", "rosie@example.com", "https://rak.example", "https://rak.example/u", "moment-1")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(e.Text, "Where to find it") || strings.Contains(e.HTML, "<ol") {
		t.Fatalf("the email says where:\n%s", e.Text)
	}
}

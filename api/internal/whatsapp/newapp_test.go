package whatsapp

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/notify"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

func TestWhatLooksLikeAnotherApp(t *testing.T) {
	for text, want := range map[string]bool{
		"Build a web app for Chalo Parcel, a same-day courier inside Pune.": true,
		"Build a one-page website for Filter & Fold, a café":                true,
		"I need a website for my gym in Indore":                             true,
		"Hi! Please build me an app for my tuition classes":                 true,
		"can you make a booking app for my salon":                           true,
		"mujhe ek app chahiye meri dukaan ke liye":                          true,
		"Make a change to my app: bigger buttons":                           false,
		"make a new page for the menu":                                      false,
		"Build a booking page into the app":                                 false,
		"Add a gallery of cakes":                                            false,
		"Yes, build it":                                                     false,
		"the app should have a dark mode":                                   false,
		"1a 2b":                                                             false,
	} {
		if got := looksLikeAnotherApp(text); got != want {
			t.Errorf("looksLikeAnotherApp(%q) = %v", text, got)
		}
	}
	for _, c := range []struct {
		text, name string
		want       bool
	}{
		{"Build a website for Shuddh Dairy's customers", "Shuddh Dairy", true},
		{"Build a web app for Chalo Parcel", "Shuddh Dairy", false},
		{"Build a web app for my dance studio", "Tāla Dance Studio", true},
		{"Build an app for Tāla's members", "Tāla Dance Studio", true},
		{"Build an app for my yoga studio", "Tāla Dance Studio", false},
		{"Build an app for the members of Tālam", "New app", false},
	} {
		if got := namesProject(c.text, c.name); got != c.want {
			t.Errorf("namesProject(%q, %q) = %v", c.text, c.name, got)
		}
	}
}

// A description of another app, sent to a chat on an app that knows what it
// is, is not its planner's: RAK asks, and the tap sends it to a new app or
// to this one.
func TestAnotherAppIsStartedAsANewAppOrAddedAsAsked(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.say(rosie, "hi")
	r.say(rosie, "I want an app for my bakery in Pune, people order cakes")
	_, u, _, _ := r.st.WhatsAppPerson(ctx, rosie, "")
	until := r.clock.now().Add(30 * 24 * time.Hour)
	if _, _, err := r.st.SetPlan(ctx, u.ID, plans.Pro, &until, r.clock.now()); err != nil {
		t.Fatal(err)
	}
	n, _ := r.st.WhatsAppOf(ctx, u.ID)
	bakery := n.ProjectID
	if bakery == "" || r.pl.count() != 1 {
		t.Fatalf("the bakery: %q, the planner sent %d", bakery, r.pl.count())
	}

	parcel := "Build a web app for Chalo Parcel, a same-day courier inside Pune."
	sent := r.say(rosie, parcel)
	if r.pl.count() != 1 {
		t.Fatalf("the planner was sent %q", r.pl.last())
	}
	mustSay(t, sent, "This sounds like a new app, not a change to *New app*", "stays as it is")
	if id := buttonOf(t, sent, "n:keep:"); id != "n:keep:"+bakery {
		t.Fatalf("the keep button %q", id)
	}

	// Start a new app: the message held is its first, in a project of its own.
	r.tap(rosie, buttonOf(t, sent, replyNewApp), "Start a new app")
	if r.pl.last() != parcel || r.pl.count() != 2 {
		t.Fatalf("the planner was sent %q", r.pl.last())
	}
	n, _ = r.st.WhatsAppOf(ctx, u.ID)
	if n.ProjectID == "" || n.ProjectID == bakery {
		t.Fatalf("the chat is on %q", n.ProjectID)
	}
	courier := n.ProjectID
	// A second tap: nothing is held any more.
	sent = r.tap(rosie, replyNewApp, "Start a new app")
	mustSay(t, sent, "I no longer have that message")
	if r.pl.count() != 2 {
		t.Fatal("the planner was sent it twice")
	}

	// Add it to this app: the message held goes to the courier's planner.
	gym := "I need a website for my gym in Indore"
	sent = r.say(rosie, gym)
	r.tap(rosie, buttonOf(t, sent, "n:keep:"), "Add it to this app")
	if r.pl.last() != gym || r.pl.count() != 3 {
		t.Fatalf("the planner was sent %q", r.pl.last())
	}
	if n, _ = r.st.WhatsAppOf(ctx, u.ID); n.ProjectID != courier {
		t.Fatalf("the chat moved to %q", n.ProjectID)
	}

	// A message that names the app is its own; so is any other.
	if _, err := r.st.RenameProjectSlug(ctx, courier, "Chalo Parcel"); err != nil {
		t.Fatal(err)
	}
	r.say(rosie, "Build a website for Chalo Parcel's riders too")
	r.say(rosie, "Make the price bigger")
	if r.pl.count() != 5 || r.pl.last() != "Make the price bigger" {
		t.Fatalf("the planner was sent %d, last %q", r.pl.count(), r.pl.last())
	}
}

// On Free, one app: starting another says the plan's limit, and the planner
// is sent nothing.
func TestANewAppOverThePlansLimitSaysSo(t *testing.T) {
	r := newRig(t)
	r.say(rosie, "hi")
	r.say(rosie, "I want an app for my bakery in Pune, people order cakes")
	sent := r.say(rosie, "Build a web app for Chalo Parcel, a same-day courier inside Pune.")
	sent = r.tap(rosie, buttonOf(t, sent, replyNewApp), "Start a new app")
	mustSay(t, sent, "Your Free plan has room for 1 app, across your projects.", "/pricing")
	if r.pl.count() != 1 {
		t.Fatalf("the planner was sent %q", r.pl.last())
	}
}

// A moment's words say "reply here": the chat moves to its app, saying so,
// unless the person is in the middle of talking about another.
func TestAMomentMovesTheChatToItsApp(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.say(rosie, "hi")
	_, u, _, _ := r.st.WhatsAppPerson(ctx, rosie, "")
	dairy, _ := r.st.CreateProject(ctx, u.ID, "Shuddh Dairy")
	studio, _ := r.st.CreateProject(ctx, u.ID, "Tāla")
	if err := r.st.SetWhatsAppProject(ctx, rosie, dairy.ID); err != nil {
		t.Fatal(err)
	}
	waits := func(id int64) notify.WhatsAppMoment {
		w := notify.WordsFor(store.MomentWaits, store.MomentSource{ProjectID: studio.ID}, nil, studio.Name, publicURL)
		return notify.WhatsAppMoment{MessageID: id, ProjectID: studio.ID, UserID: u.ID, Kind: store.MomentWaits, Words: w, ProjectName: studio.Name}
	}

	// She wrote just now about the dairy: the chat stays, and she is told how.
	if !r.bot.Tell(ctx, waits(1)) {
		t.Fatal("not told")
	}
	sent := r.f.take()
	mustSay(t, sent, "To carry on with *Tāla* here, send *apps* and pick it.")
	if strings.Contains(bodies(sent), "Or reply here") {
		t.Fatalf("it says to reply here:\n%s", bodies(sent))
	}
	if n, _ := r.st.WhatsAppOf(ctx, u.ID); n.ProjectID != dairy.ID {
		t.Fatalf("the chat moved to %q", n.ProjectID)
	}

	// Later, the chat moves to the studio, and says so.
	r.clock.add(busyWithin + 1)
	if !r.bot.Tell(ctx, waits(2)) {
		t.Fatal("not told")
	}
	mustSay(t, r.f.take(), "Or reply here to carry on on WhatsApp.", "Your messages here now go to *Tāla*.")
	if n, _ := r.st.WhatsAppOf(ctx, u.ID); n.ProjectID != studio.ID {
		t.Fatalf("the chat is on %q", n.ProjectID)
	}

	// Outside the 24 hours, a template; the chat moves all the same.
	if err := r.st.SetWhatsAppProject(ctx, rosie, dairy.ID); err != nil {
		t.Fatal(err)
	}
	r.clock.add(25 * time.Hour)
	if !r.bot.Tell(ctx, waits(3)) {
		t.Fatal("not told")
	}
	if got := bodies(r.f.take()); !strings.HasPrefix(got, "rak_planner_waiting(") {
		t.Fatal(got)
	}
	if n, _ := r.st.WhatsAppOf(ctx, u.ID); n.ProjectID != studio.ID {
		t.Fatalf("the chat is on %q", n.ProjectID)
	}
}

package whatsapp

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/og-inframan/rak/api/internal/store"
	"github.com/og-inframan/rak/api/internal/web"
)

// A message sent on WhatsApp reaches the planner as one typed on the web
// does: as long as the web takes, kept whole by the inbox and while held.
func TestAWhatsAppMessageIsAsLongAsTheWebsTakes(t *testing.T) {
	if maxMessage != web.MaxMessage {
		t.Errorf("the bot sends the planner %d characters a message, the web %d", maxMessage, web.MaxMessage)
	}
	if store.MaxWhatsAppText < web.MaxMessage {
		t.Errorf("the inbox keeps %d characters of a message, the web takes %d", store.MaxWhatsAppText, web.MaxMessage)
	}
}

// A whole spec pasted into WhatsApp reaches the planner whole.
func TestALongSpecSentOnWhatsAppReachesThePlannerWhole(t *testing.T) {
	r := newRig(t)
	r.say(rosie, "Hi")
	spec := "An app for my bakery." + strings.Repeat(" Customers order cakes for pickup or delivery.", 420)
	if n := utf8.RuneCountInString(spec); n <= 8000 || n > web.MaxMessage {
		t.Fatalf("the spec is %d characters", n)
	}
	r.say(rosie, spec)
	if got := r.pl.last(); got != spec {
		t.Fatalf("the planner was sent %d characters of %d", utf8.RuneCountInString(got), utf8.RuneCountInString(spec))
	}
}

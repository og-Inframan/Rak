package whatsapp

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/og-inframan/rak/api/internal/store"
)

// A message that describes another app than the one the person's messages go
// to ("Build a web app for Chalo Parcel, a courier…", sent to a chat on their
// live dairy app) is not the current app's planner's to answer: it would turn
// the dairy app into a courier, or say it cannot start one, as it did. RAK
// holds the message and asks, with two buttons, whether to start it as a new
// app or add it to the current one; the tap sends the message held where it
// says. A message RAK is not sure of costs a tap; one it is sure of none.

// heldFor is how long a message held while RAK asks stays to be taken.
const heldFor = 24 * time.Hour

// Reply IDs of the two buttons: "n:new", and "n:keep:<project id>".
const (
	replyNewApp  = "n:new"
	replyKeepApp = "n:keep:"
)

// askWhichApp sends a message describing another app to whatever the person
// chooses, and says whether it asked: false where the message is the current
// project's to answer (it does not describe another app, it names this one,
// or this project has not heard what it is yet).
func (b *Bot) askWhichApp(ctx context.Context, p person, pr store.Project, text string) bool {
	if !looksLikeAnotherApp(text) || namesProject(text, pr.Name) || !b.knowsItsApp(ctx, p, pr) {
		return false
	}
	if err := b.st.HoldWhatsAppText(ctx, p.phone, text, b.cfg.Now()); err != nil {
		b.log.Warn("whatsapp: a message could not be held to ask which app it is for", "user", p.u.ID, "error", err.Error())
		return false
	}
	name := oneLine(pr.Name, 60)
	body := fmt.Sprintf("This sounds like a new app, not a change to *%s*.\n\n"+
		"Shall I start it as a new app? *%s* stays as it is.", name, name)
	if !b.sendButtons(ctx, p.phone, body, "", []Button{
		{ID: replyNewApp, Title: "Start a new app"},
		{ID: replyKeepApp + pr.ID, Title: "Add it to this app"},
	}, "which app") {
		// The question did not go: the message goes where it always did.
		_, _ = b.st.TakeWhatsAppHeld(ctx, p.phone, time.Time{})
		return false
	}
	return true
}

// whichAppTapped answers a tap of one of askWhichApp's buttons: the message
// held, to a new app or to the project the button names.
func (b *Bot) whichAppTapped(ctx context.Context, p person, replyID string) string {
	held, err := b.st.TakeWhatsAppHeld(ctx, p.phone, b.cfg.Now().Add(-heldFor))
	if err != nil {
		b.failed(ctx, p, "a held message could not be read", err)
		return "held not read"
	}
	if strings.TrimSpace(held) == "" {
		b.sendText(ctx, p.phone, "I no longer have that message. Send it again, or send *new app* and then describe the app.", "held gone")
		return "held gone"
	}
	if replyID == replyNewApp {
		return b.newApp(ctx, p, held)
	}
	pr, ok := b.ownProject(ctx, &p, strings.TrimPrefix(replyID, replyKeepApp))
	if !ok {
		return "a project not found"
	}
	note, _ := b.chat(ctx, p, pr, map[string]any{"text": cutRunes(held, maxMessage)}, false)
	return note
}

// knowsItsApp says the project has an app in mind already: it is past
// planning, or the person has told its planner something.
func (b *Bot) knowsItsApp(ctx context.Context, p person, pr store.Project) bool {
	if pr.Status != store.ProjectChatting {
		return true
	}
	msgs, err := b.messages(ctx, p, pr.ID)
	if err != nil {
		// Not sure: ask, as a tap costs less than a wrong app.
		return true
	}
	for _, m := range msgs {
		if m.Role == store.RoleUser {
			return true
		}
	}
	return false
}

// appAsks are how a message asking for an app begins, after a greeting or a
// "please"; appNouns are what it asks for, one of which must follow within a
// few words, and never after "the", "this" or "my" (a change to the current
// app: "make a change to my app").
var (
	appOpeners = []string{
		"build a ", "build an ", "build me ", "make a ", "make an ", "make me ", "create a ", "create an ",
		"create me ", "design a ", "design an ", "i want a ", "i want an ", "i need a ", "i need an ",
		"i'd like a ", "i'd like an ", "i would like a ", "i would like an ", "help me build ", "help me make ",
		"can you build ", "can you make ", "could you build ", "could you make ", "please build ", "please make ",
		"ek ", "mujhe ek ", "mere liye ek ", "मुझे एक ", "एक ",
	}
	appLeads = []string{"hi", "hello", "hey", "hii", "namaste", "please", "pls", "plz", "rak", "ok", "okay", "now", "also"}
	appNouns = map[string]bool{
		"app": true, "apps": true, "webapp": true, "web-app": true, "website": true, "site": true,
		"portal": true, "platform": true, "marketplace": true, "application": true,
		"ऐप": true, "वेबसाइट": true, "एप": true,
	}
	ownWords = map[string]bool{"the": true, "this": true, "that": true, "my": true, "our": true, "current": true,
		"same": true, "existing": true, "mera": true, "meri": true, "is": true}
)

// looksLikeAnotherApp says a message asks for an app or a website from the
// start ("Build a web app for…", "I need a website for my gym", "mujhe ek app
// chahiye…").
func looksLikeAnotherApp(text string) bool {
	t := strings.ToLower(strings.Join(strings.Fields(text), " "))
	t = strings.TrimLeftFunc(t, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
	for again := true; again; {
		again = false
		for _, lead := range appLeads {
			rest, ok := strings.CutPrefix(t, lead)
			if !ok || rest == "" || unicode.IsLetter([]rune(rest)[0]) {
				continue
			}
			t, again = strings.TrimLeftFunc(rest, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) }), true
		}
	}
	opened := false
	for _, o := range appOpeners {
		if rest, ok := strings.CutPrefix(t, o); ok {
			t, opened = rest, true
			break
		}
	}
	if !opened {
		return false
	}
	words := strings.FieldsFunc(t, func(r rune) bool { return unicode.IsSpace(r) || r == ',' || r == '.' || r == ':' })
	for i, w := range words {
		if i >= 6 {
			break
		}
		if appNouns[w] {
			return i == 0 || !ownWords[words[i-1]]
		}
	}
	return false
}

// namesProject says the message names the project: a word of its name of
// four letters or more, so "Build a website for Shuddh Dairy's customers"
// sent to Shuddh Dairy is its own. "New app", a name nobody gave, names
// nothing.
func namesProject(text, name string) bool {
	if strings.EqualFold(strings.TrimSpace(name), newProjectName) {
		return false
	}
	t := strings.ToLower(text)
	for _, w := range strings.FieldsFunc(strings.ToLower(name), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) }) {
		if len([]rune(w)) >= 4 && !genericNameWords[w] && strings.Contains(t, w) {
			return true
		}
	}
	return false
}

// genericNameWords are words of an app's name that say nothing of which app
// it is: "app", "website", "studio" and the like are in every description.
var genericNameWords = map[string]bool{
	"apps": true, "website": true, "site": true, "shop": true, "store": true, "studio": true, "online": true,
	"services": true, "service": true, "india": true, "with": true, "your": true, "booking": true, "bookings": true,
}

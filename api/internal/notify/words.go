// Package notify tells a customer of their build's moments where they are not
// looking (docs/plans/live-build/R4.md): a step live, the app live, a build
// that failed for good or waits for credits, and the planner waiting on them
// (a question, palettes or designs to choose from). It tells them by a push
// to their phone or browser (Web Push), by email, and on WhatsApp where they
// linked a number (internal/whatsapp, docs/plans/whatsapp.md), best effort:
// it reads
// the moments from the conversation the orchestrator and the planner write,
// so a build is never slowed or failed by it.
package notify

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/og-inframan/rak/api/internal/store"
)

// Words are what a moment says: its push, and its email.
type Words struct {
	// Title and Body are the push's.
	Title string `json:"title"`
	Body  string `json:"body"`
	// Subject, Heading and Text are the email's; Button is the words on its
	// one button, which opens the project.
	Subject string `json:"subject"`
	Heading string `json:"heading"`
	Text    string `json:"text"`
	Button  string `json:"button"`
	// URL is the project's page on RAK; LiveURL the live app, where there
	// is one.
	URL     string `json:"url"`
	LiveURL string `json:"live_url,omitempty"`
	// Where is where to find what went live, in a line, and Steps the way
	// to it, screen by screen, in words (a live moment whose note says
	// them): the email says them after its Text, and the push its Where.
	Where string   `json:"where,omitempty"`
	Steps []string `json:"steps,omitempty"`
}

// Classify is what a message tells, and the notice's card where it is one:
// MomentNone for a message that tells nothing.
func Classify(src store.MomentSource) (store.MomentKind, *store.NoticeCard) {
	switch src.Kind {
	case store.KindNotice:
		var card store.NoticeCard
		if json.Unmarshal(src.Data, &card) != nil {
			return store.MomentNone, nil
		}
		switch card.Event {
		case store.NoticeLive:
			return store.MomentLive, &card
		case store.NoticeAllLive:
			return store.MomentAllLive, &card
		case store.NoticeChangeLive, store.NoticeChangeStepLive:
			// A change live, or a step of a change plan.
			return store.MomentChangeLive, &card
		case store.NoticeMoved:
			// RAK moved the app onto its engine (orchestrator.movedNotice).
			return store.MomentMoved, &card
		case store.NoticeFailed:
			// A build that could not start for credits is told as a
			// failed one, in its own words (orchestrator.creditsNotice).
			if strings.Contains(card.Sentence, "waits for credits") || strings.Contains(src.Text, "waits for credits") {
				return store.MomentCredits, &card
			}
			return store.MomentFailed, &card
		}
	case store.KindText:
		if len(src.Cards) > 0 {
			return store.MomentWaits, nil
		}
	}
	return store.MomentNone, nil
}

// ProjectURL is the project's page on RAK.
func ProjectURL(publicURL, projectID string) string {
	return strings.TrimSuffix(publicURL, "/") + "/projects/" + url.PathEscape(projectID)
}

// WordsFor is what the moment says of the project named name. The words are
// short and warm, in the customer's words: no build, run or release.
func WordsFor(kind store.MomentKind, src store.MomentSource, card *store.NoticeCard, name, publicURL string) Words {
	name = oneLine(name, 60)
	if name == "" {
		name = "Your app"
	}
	w := Words{URL: ProjectURL(publicURL, src.ProjectID), Button: "Open " + name}
	if card != nil && strings.HasPrefix(card.URL, "https://") {
		w.LiveURL = card.URL
	}
	next := ""
	if card != nil && card.Next != nil {
		switch {
		case card.Next.Step > 0:
			next = fmt.Sprintf(" Now RAK is on step %d.", card.Next.Step)
		case card.Next.ChangeSteps > 1 && card.Next.ChangeStep > 1:
			next = fmt.Sprintf(" Now RAK is on step %d of your change.", card.Next.ChangeStep)
		case card.Next.Change != "":
			next = " Now RAK is making your change."
		}
	}
	switch kind {
	case store.MomentLive:
		step, steps, title := 0, 0, ""
		if card != nil {
			step, steps, title = card.Step, card.Steps, oneLine(card.Title, 80)
		}
		switch {
		case step > 0 && steps > 0:
			w.Title = fmt.Sprintf("Step %d of %d is live ✨", step, steps)
		default:
			w.Title = "A new part is live ✨"
		}
		if title != "" {
			w.Body = fmt.Sprintf("%s works now in %s.%s", sentenceCase(title), name, next)
		} else {
			w.Body = fmt.Sprintf("%s just got better.%s", name, next)
		}
		w.Subject = name + ": " + w.Title
		w.Heading = w.Title
		w.Text = w.Body + " Have a look and try it."
		w.Button = "See it"
	case store.MomentAllLive:
		w.Title = fmt.Sprintf("%s is live 🎉", name)
		if card != nil && card.Steps > 1 {
			w.Body = fmt.Sprintf("All %d steps are done. Have a look, and share it!", card.Steps)
		} else {
			w.Body = "Your app is ready. Have a look, and share it!"
		}
		w.Subject = w.Title
		w.Heading = "It's live 🎉"
		w.Text = fmt.Sprintf("%s is ready for your customers. Open it, try it on your phone, and send the link to someone who'll love it.", name)
		w.Button = "See your app"
	case store.MomentChangeLive:
		w.Title = "Your change is live ✅"
		w.Body = fmt.Sprintf("%s has it now. Take a look.%s", name, next)
		w.Subject = fmt.Sprintf("%s: your change is live ✅", name)
		w.Heading = w.Title
		w.Text = fmt.Sprintf("%s has your change now. Have a look and see how it feels.%s", name, next)
		w.Button = "See it"
		if card != nil && card.Event == store.NoticeChangeStepLive && card.ChangeSteps > 1 {
			// A step of the change, with more of it to come.
			w.Title = fmt.Sprintf("Step %d of %d of your change is live ✅", card.ChangeStep, card.ChangeSteps)
			w.Body = fmt.Sprintf("%s has it now. Take a look.%s", name, next)
			w.Subject = fmt.Sprintf("%s: step %d of %d of your change is live ✅", name, card.ChangeStep, card.ChangeSteps)
			w.Heading = w.Title
			w.Text = fmt.Sprintf("%s has the next part of your change now. Have a look.%s", name, next)
		}
	case store.MomentFailed:
		w.Title = fmt.Sprintf("%s hit a snag 🛠️", name)
		if w.LiveURL != "" {
			w.Body = "This update didn't go live. Your app stays as it was. Open it to see why."
		} else {
			w.Body = "It didn't go live this time. Open it to see why, and the planner can help you try again."
		}
		w.Subject = fmt.Sprintf("%s didn't go live this time", name)
		w.Heading = "This one didn't go live"
		w.Text = oneLine(sentenceOf(src, card), 600)
		if w.Text == "" {
			w.Text = w.Body
		}
		w.Button = "See what happened"
	case store.MomentMoved:
		w.Title = fmt.Sprintf("%s has moved to RAK's new engine 🚀", name)
		w.Body = "It works as before, with all its data. Have a look."
		w.Subject = w.Title
		w.Heading = "Your app has moved 🚀"
		w.Text = oneLine(sentenceOf(src, card), 600)
		if w.Text == "" {
			w.Text = fmt.Sprintf("RAK moved %s onto its new engine. It works as before, with all its data.", name)
		}
		w.Button = "See it"
	case store.MomentCredits:
		w.Title = fmt.Sprintf("%s is waiting for credits ⏳", name)
		w.Body = "The builder needs a few more credits to go on. Open it to see your options."
		w.Subject = w.Title
		w.Heading = "Waiting for credits ⏳"
		w.Text = oneLine(sentenceOf(src, card), 600)
		if w.Text == "" {
			w.Text = w.Body
		}
		w.Button = "See your options"
	case store.MomentWaits:
		var last store.MessageKind
		if len(src.Cards) > 0 {
			last = src.Cards[len(src.Cards)-1]
		}
		switch last {
		case store.KindDesign:
			w.Title = "Your designs are ready 👀"
			w.Body = fmt.Sprintf("Pick the one you like for %s, and RAK builds it.", name)
			w.Button = "Pick a design"
		case store.KindPalettes:
			w.Title = "Pick a look 🎨"
			w.Body = fmt.Sprintf("A few palettes for %s are ready. Choose the one you like.", name)
			w.Button = "Pick a palette"
		default:
			w.Title = "The planner has a question 💬"
			w.Body = fmt.Sprintf("A quick answer about %s, and RAK goes on.", name)
			w.Button = "Answer it"
		}
		w.Subject = fmt.Sprintf("%s: %s", name, lowerFirst(w.Title))
		w.Heading = w.Title
		w.Text = w.Body
	}
	if card != nil && (kind == store.MomentLive || kind == store.MomentAllLive || kind == store.MomentChangeLive) {
		w.withWhere(*card)
	}
	return w
}

// withWhere is the words of a live moment with where to find what went
// live and the way to it, as its note says them: the push's body ends with
// where, and the email says both after its words.
func (w *Words) withWhere(card store.NoticeCard) {
	if where := oneLine(strings.TrimRight(card.Where, "."), 200); where != "" {
		w.Where = where
		w.Body = strings.TrimSpace(w.Body + " Find it: " + oneLine(where, 120) + ".")
	}
	for i, sc := range card.Screens {
		how := strings.TrimRight(strings.Join(sc.How, " → "), ".")
		line := fmt.Sprintf("%d. %s: %s.", i+1, oneLine(sc.Title, 80), oneLine(how, 300))
		if say := oneLine(sc.Say, 300); say != "" {
			line += " " + say
		}
		w.Steps = append(w.Steps, line)
	}
}

// sentenceOf is what the notice told the customer in the chat.
func sentenceOf(src store.MomentSource, card *store.NoticeCard) string {
	if card != nil && card.Sentence != "" {
		return card.Sentence
	}
	return src.Text
}

// oneLine is s on one line, cut at a word near max runes.
func oneLine(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	cut := string(r[:max])
	if i := strings.LastIndex(cut, " "); i > max/2 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " ,;:.") + "…"
}

// sentenceCase is s with its first letter a capital.
func sentenceCase(s string) string {
	r := []rune(s)
	if len(r) == 0 {
		return s
	}
	return strings.ToUpper(string(r[:1])) + string(r[1:])
}

// lowerFirst is s with its first letter lower-case, for a title after a
// colon ("Rosie's Bakery: your designs are ready").
func lowerFirst(s string) string {
	r := []rune(s)
	if len(r) == 0 || (len(r) > 1 && strings.ToUpper(string(r[1:2])) == string(r[1:2]) && strings.ToLower(string(r[1:2])) != string(r[1:2])) {
		return s
	}
	return strings.ToLower(string(r[:1])) + string(r[1:])
}

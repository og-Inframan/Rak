package whatsapp

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/og-inframan/rak/api/internal/notify"
	"github.com/og-inframan/rak/api/internal/store"
)

// The moments of a build that RAK tells by push and email (internal/notify)
// are told on WhatsApp too, to a number linked whose updates are on: inside
// the 24 hours after the person's last message as RAK's own words with a
// button, outside them by an approved template (Templates), which is all
// WhatsApp lets a business send then. Inside them, the planner waiting
// (designs ready, a look to pick, its questions) is told with the thing
// itself, so it is done here: the designs' pictures with their Build
// buttons, the palettes' buttons, the questions to answer (waits.go).

var _ notify.WhatsApp = (*Bot)(nil)

// TemplateSpec is one of RAK's templates: what to submit for Meta's approval
// in Fast2SMS's dashboard, its name, category, language (Config's), and its
// body's words, {{1}} and on its variables.
type TemplateSpec struct {
	Name     string
	Category string
	Body     string
	// Example is a value for each variable, which Meta asks for.
	Example []string
	// Moment is the moment it tells.
	Moment store.MomentKind
}

// Templates are RAK's templates. Their words are a part of RAK's contract
// with Meta: changed here, they must be submitted again, under a new name.
var Templates = []TemplateSpec{
	{Name: "rak_step_live", Category: "UTILITY", Moment: store.MomentLive,
		Body:    "Step {{1}} of your app {{2}} is live ✨ Have a look: {{3}}\n\nReply here to keep building it with RAK.",
		Example: []string{"2 of 4", "Rosie's Bakery", "https://web-rosies-bakery.prod-f498af8b.alpha.inframan.live"}},
	{Name: "rak_app_live", Category: "UTILITY", Moment: store.MomentAllLive,
		Body:    "Your app {{1}} is live 🎉 Open it here: {{2}}\n\nTry it on your phone and share it. Reply here to keep building it with RAK.",
		Example: []string{"Rosie's Bakery", "https://web-rosies-bakery.prod-f498af8b.alpha.inframan.live"}},
	{Name: "rak_change_live", Category: "UTILITY", Moment: store.MomentChangeLive,
		Body:    "Your change to {{1}} is live ✅ Have a look: {{2}}\n\nReply here to keep building it with RAK.",
		Example: []string{"Rosie's Bakery", "https://web-rosies-bakery.prod-f498af8b.alpha.inframan.live"}},
	{Name: "rak_build_failed", Category: "UTILITY", Moment: store.MomentFailed,
		Body:    "Your app {{1}} did not go live this time. {{2}}\n\nReply here, and RAK's planner will help you try again.",
		Example: []string{"Rosie's Bakery", "The builder could not finish step 2."}},
	{Name: "rak_credits_waiting", Category: "UTILITY", Moment: store.MomentCredits,
		Body:    "Your app {{1}} is waiting for credits to go on building. See your options: {{2}}\n\nReply here to keep building it with RAK.",
		Example: []string{"Rosie's Bakery", "https://rak.inframan.live/pricing"}},
	{Name: "rak_planner_waiting", Category: "UTILITY", Moment: store.MomentWaits,
		Body:    "RAK's planner needs your answer to go on with {{1}}. See it here: {{2}}\n\nOr reply here to carry on on WhatsApp.",
		Example: []string{"Rosie's Bakery", "https://rak.inframan.live/projects/0b6f3c3e-8f5a-4d7e-9c1b-2f4e6a8b0c1d"}},
}

// Submission is the body that submits the template to Meta through
// Fast2SMS ("Create Text Template": POST
// /dev/whatsapp/{version}/{waba_id}/message_templates, read 2026-11-28), in
// language.
func (t TemplateSpec) Submission(language string) map[string]any {
	if language == "" {
		language = "en"
	}
	return map[string]any{
		"name":     t.Name,
		"language": language,
		"category": t.Category,
		"components": []map[string]any{{
			"type":    "BODY",
			"text":    t.Body,
			"example": map[string]any{"body_text": [][]string{t.Example}},
		}},
	}
}

func templateFor(k store.MomentKind) (TemplateSpec, bool) {
	for _, t := range Templates {
		if t.Moment == k {
			return t, true
		}
	}
	return TemplateSpec{}, false
}

// alwaysTold are the moments told whatever the hour's count: the app live,
// and a build stopped for good, as notify pushes them.
func alwaysTold(k store.MomentKind) bool {
	return k == store.MomentAllLive || k == store.MomentFailed || k == store.MomentCredits
}

// MomentRef is what a moment's message is kept as sent for.
func MomentRef(messageID int64) string { return fmt.Sprintf("moment:%d", messageID) }

// Chatting says the person wrote to RAK on WhatsApp about the project within
// ChattingWithin.
func (b *Bot) Chatting(ctx context.Context, userID, projectID string, now time.Time) bool {
	if !b.On() || !b.Ready() {
		return false
	}
	n, err := b.st.WhatsAppOf(ctx, userID)
	if err != nil || n.LastInboundAt == nil {
		return false
	}
	return n.ProjectID == projectID && now.Sub(*n.LastInboundAt) < b.cfg.ChattingWithin
}

// Tell tells a moment on WhatsApp, keeping what came of it.
func (b *Bot) Tell(ctx context.Context, m notify.WhatsAppMoment) bool {
	sent, note := b.tell(ctx, m)
	if err := b.st.SetMomentWhatsApp(ctx, m.MessageID, sent, note); err != nil {
		b.log.Warn("whatsapp: what came of a moment could not be kept", "message", m.MessageID, "error", err.Error())
	}
	return sent
}

func (b *Bot) tell(ctx context.Context, m notify.WhatsAppMoment) (bool, string) {
	if !b.On() || !b.Ready() {
		return false, "whatsapp is off"
	}
	n, err := b.st.WhatsAppOf(ctx, m.UserID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return false, "no number"
	case err != nil:
		b.log.Warn("whatsapp: a moment's number could not be read", "message", m.MessageID, "error", err.Error())
		return false, "number not read"
	case n.OptedOut:
		return false, "stopped"
	}
	now := b.cfg.Now()
	if !alwaysTold(m.Kind) {
		sent, err := b.st.WhatsAppSentSince(ctx, n.Phone, "moment:", now.Add(-time.Hour))
		if err != nil {
			return false, "not counted"
		}
		if sent >= b.cfg.MomentsPerHour {
			return false, "throttled"
		}
	}
	name := oneLine(m.ProjectName, 60)
	if name == "" {
		name = "Your app"
	}
	open := n.LastInboundAt != nil && now.Sub(*n.LastInboundAt) < Window
	// Its words say "reply here", so a reply should reach its project: the
	// chat moves there, unless the person is in the middle of talking about
	// another app, who is told how to move it instead.
	elsewhere := m.ProjectID != "" && n.ProjectID != "" && n.ProjectID != m.ProjectID
	busy := elsewhere && n.LastInboundAt != nil && now.Sub(*n.LastInboundAt) < busyWithin
	moves := m.ProjectID != "" && n.ProjectID != m.ProjectID && !busy
	var msg Message
	how := "session"
	move := chatMove{moved: moves && elsewhere, stays: busy}
	if open && m.Kind == store.MomentWaits {
		if sent, note, handled := b.tellWaits(ctx, m, n, name, move, moves); handled {
			if sent {
				b.log.Info("whatsapp: a moment told", "message", m.MessageID, "kind", m.Kind, "how", note, "number", maskNumber(n.Phone))
			}
			return sent, note
		}
	}
	if open {
		msg = b.momentMessage(ctx, m, name, move)
	} else {
		t, ok := templateFor(m.Kind)
		if !ok {
			return false, "no template"
		}
		msg, how = TemplateMessage(t.Name, b.cfg.TemplateLanguage, b.templateParams(m, name)), "template "+t.Name
	}
	if _, err := b.send(ctx, n.Phone, msg, MomentRef(m.MessageID)); err != nil {
		if open && OutsideWindow(err) {
			// The window closed sooner than RAK counted: the template.
			if t, ok := templateFor(m.Kind); ok {
				if _, err := b.send(ctx, n.Phone, TemplateMessage(t.Name, b.cfg.TemplateLanguage, b.templateParams(m, name)),
					MomentRef(m.MessageID)); err == nil {
					b.moveChat(ctx, n.Phone, m, moves)
					return true, "template " + t.Name
				}
			}
		}
		return false, "not sent: " + oneLine(err.Error(), 150)
	}
	b.moveChat(ctx, n.Phone, m, moves)
	if how == "session" {
		// The way to what went live, screen by screen, after it.
		b.tellWalkthrough(ctx, n.Phone, m)
	}
	b.log.Info("whatsapp: a moment told", "message", m.MessageID, "kind", m.Kind, "how", how, "number", maskNumber(n.Phone))
	return true, how
}

// busyWithin is how recent the person's last message must be for a moment of
// another app not to move their chat: they are talking about the app it is
// on now.
const busyWithin = 10 * time.Minute

// chatMove is what a moment does to the project the person's messages go
// to: moved there from another, or left on another they are talking about.
type chatMove struct{ moved, stays bool }

// moveChat makes the moment's project the one the number's messages go to,
// where moves says so.
func (b *Bot) moveChat(ctx context.Context, phone string, m notify.WhatsAppMoment, moves bool) {
	if !moves {
		return
	}
	if err := b.st.SetWhatsAppProject(ctx, phone, m.ProjectID); err != nil {
		b.log.Warn("whatsapp: a moment's project could not be made the chat's", "message", m.MessageID, "error", err.Error())
	}
}

// momentMessage is a moment inside the 24 hours: its words, and a button
// that opens the app or its page.
func (b *Bot) momentMessage(ctx context.Context, m notify.WhatsAppMoment, name string, move chatMove) Message {
	w := m.Words
	body := strings.TrimSpace(w.Title)
	detail := w.Body
	if (m.Kind == store.MomentFailed || m.Kind == store.MomentCredits) && strings.TrimSpace(w.Text) != "" {
		detail = w.Text
	}
	if detail = strings.TrimSpace(detail); detail != "" {
		body += "\n\n" + detail
	}
	switch {
	case move.stays:
		body += fmt.Sprintf("\n\nTo carry on with *%s* here, send *apps* and pick it.", name)
	case m.Kind == store.MomentWaits:
		body += "\n\nOr reply here to carry on on WhatsApp."
	case m.Kind == store.MomentFailed:
		body += "\n\nTell me here what you'd like, and the planner can help you try again."
	}
	if move.moved {
		body += fmt.Sprintf("\n\nYour messages here now go to *%s*. Send *apps* to switch.", name)
	}
	link, display := w.LiveURL, w.Button
	if link == "" || m.Kind == store.MomentFailed || m.Kind == store.MomentCredits || m.Kind == store.MomentWaits {
		link = b.signInLink(ctx, m.UserID, "/projects/"+url.PathEscape(m.ProjectID))
	}
	if m.Kind == store.MomentCredits {
		link = b.cfg.PublicURL + "/pricing"
	}
	if display == "" {
		display = "Open " + name
	}
	return CTAMessage(body, "", display, link)
}

// templateParams are a moment's template's variables, in order.
func (b *Bot) templateParams(m notify.WhatsAppMoment, name string) []string {
	live := m.Words.LiveURL
	page := b.projectPage(m.ProjectID)
	if live == "" {
		live = page
	}
	switch m.Kind {
	case store.MomentLive:
		step := "1"
		if m.Card != nil && m.Card.Step > 0 {
			step = itoa(m.Card.Step)
			if m.Card.Steps > 0 {
				step += " of " + itoa(m.Card.Steps)
			}
		}
		return []string{step, name, live}
	case store.MomentAllLive, store.MomentChangeLive:
		return []string{name, live}
	case store.MomentFailed:
		why := strings.TrimSpace(m.Words.Text)
		if why == "" {
			why = "Open RAK to see why."
		}
		return []string{name, oneLine(why, 250)}
	case store.MomentCredits:
		return []string{name, b.cfg.PublicURL + "/pricing"}
	case store.MomentWaits:
		return []string{name, page}
	}
	return []string{name}
}

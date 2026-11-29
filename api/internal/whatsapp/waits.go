package whatsapp

import (
	"context"
	"fmt"

	"github.com/og-inframan/rak/api/internal/notify"
	"github.com/og-inframan/rak/api/internal/store"
)

// The planner waiting for the person (store.MomentWaits) on an app they are
// not chatting about now (one started on the web, most often) is told,
// inside the 24 hours, with what waits rather than a link to it: its
// designs as pictures with their Build buttons, its palettes with theirs,
// or its questions to answer. A button names its project, so a tap reaches
// it whatever app the chat is on. Questions are answered by typing letters,
// which go to the chat's app: they are sent where the chat is on their app
// or moves there, and otherwise the moment is told in words, with how to
// move the chat.

// tellWaits tells a MomentWaits with what waits: whether it was sent and
// how (the moment's note). handled is false where what waits is not sent
// itself (nothing found that waits, questions for an app the chat stays
// off, the window closed under it): the moment is then told as before.
func (b *Bot) tellWaits(ctx context.Context, m notify.WhatsAppMoment, n store.WhatsAppNumber, name string, move chatMove,
	moves bool) (sent bool, note string, handled bool) {
	if b.web == nil || m.ProjectID == "" {
		return false, "", false
	}
	u, err := b.st.User(ctx, m.UserID)
	if err != nil {
		b.log.Warn("whatsapp: a moment's account could not be read", "message", m.MessageID, "error", err.Error())
		return false, "", false
	}
	p := person{phone: n.Phone, n: n, u: u, web: caller{web: b.web, u: u}}
	var last store.MessageKind
	if len(m.Cards) > 0 {
		last = m.Cards[len(m.Cards)-1]
	}

	var lead string
	var send func()
	what := ""
	switch last {
	case store.KindDesign:
		spec, designs, ok := b.currentDesigns(ctx, p, m.ProjectID)
		if !ok {
			return false, "", false
		}
		lead = fmt.Sprintf("Your designs for *%s* are ready 👀", name)
		if len(designs) == 1 {
			lead = fmt.Sprintf("Your design for *%s* is ready 👀", name)
		}
		what, send = "designs", func() { b.sendDesigns(ctx, p, m.ProjectID, spec.ID, designs) }
	case store.KindPalettes:
		card, ok := b.newestPalettes(ctx, p, m.ProjectID)
		if !ok {
			return false, "", false
		}
		lead = fmt.Sprintf("Pick a look for *%s* 🎨", name)
		what, send = "palettes", func() { b.sendPalettes(ctx, p, m.ProjectID, card) }
	default:
		if move.stays {
			// Letters typed now would reach the app the chat is on.
			return false, "", false
		}
		card, q, ok := b.openQuestions(ctx, p, m.ProjectID)
		if !ok {
			return false, "", false
		}
		lead = fmt.Sprintf("The planner has a question about *%s* 💬", name)
		if len(q.Questions) > 1 {
			lead = fmt.Sprintf("The planner has a few questions about *%s* 💬", name)
		}
		what, send = "questions", func() { b.sendQuestions(ctx, p, m.ProjectID, card) }
	}
	switch {
	case move.stays:
		lead += fmt.Sprintf("\n\nTap a button below to choose. To talk about *%s* here, send *apps* and pick it.", name)
	case move.moved:
		lead += fmt.Sprintf("\n\nYour messages here now go to *%s*. Send *apps* to switch.", name)
	}
	// The lead is the moment's message, counted as one; what follows it is
	// sent as the chat sends it.
	if _, err := b.send(ctx, n.Phone, TextMessage(lead), MomentRef(m.MessageID)); err != nil {
		if OutsideWindow(err) {
			return false, "", false
		}
		return false, "not sent: " + oneLine(err.Error(), 150), true
	}
	// The chat moves before the questions arrive, so letters typed in answer
	// reach their app.
	b.moveChat(ctx, n.Phone, m, moves)
	send()
	return true, "session " + what, true
}

// newestPalettes is the project's newest palettes card, where no choice of
// a palette follows it: the look that waits to be picked.
func (b *Bot) newestPalettes(ctx context.Context, p person, projectID string) (store.Message, bool) {
	msgs, err := b.messages(ctx, p, projectID)
	if err != nil {
		return store.Message{}, false
	}
	for i := len(msgs) - 1; i >= 0; i-- {
		switch msgs[i].Kind {
		case store.KindChoice:
			return store.Message{}, false
		case store.KindPalettes:
			if pc, ok := decodeData[store.PalettesCard](msgs[i].Data); ok && len(pc.Palettes) > 0 {
				return msgs[i], true
			}
			return store.Message{}, false
		}
	}
	return store.Message{}, false
}

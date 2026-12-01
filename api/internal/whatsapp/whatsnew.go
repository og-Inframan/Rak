package whatsapp

import (
	"context"
	"errors"
)

// Announce sends RAK's own words to the number, inside its 24 hours (the
// caller counts them; a message outside them is refused, OutsideWindow), in
// as many messages as they need, its links previewed: what's new
// (internal/whatsnew), kept as sent for ref. Its error is the first message's
// that did not go.
func (b *Bot) Announce(ctx context.Context, phone, text, ref string) error {
	if !b.On() {
		return errors.New("whatsapp: RAK is not on WhatsApp")
	}
	parts := Split(text, MaxText-96)
	if len(parts) == 0 {
		return errors.New("whatsapp: nothing to say")
	}
	for _, part := range parts {
		m := TextMessage(part)
		m.Text.PreviewURL = true
		if _, err := b.send(ctx, phone, m, ref); err != nil {
			return err
		}
	}
	return nil
}

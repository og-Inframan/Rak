package whatsapp

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestWhatsNewIsSentAsWordsWithItsLinkPreviewed(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	const phone = "919000000777"
	text := "*New in RAK* ✨\n\n• Use your own domain for your app.\n\nOpen RAK: " + publicURL
	if err := r.bot.Announce(ctx, phone, text, "whatsnew:1"); err != nil {
		t.Fatal(err)
	}
	sent := r.f.take()
	if len(sent) != 1 || sent[0].To != phone || sent[0].Type != "text" || sent[0].Text == nil ||
		sent[0].Text.Body != text || !sent[0].Text.PreviewURL {
		t.Fatalf("sent: %+v", sent)
	}
	if n, err := r.st.WhatsAppSentSince(ctx, phone, "whatsnew:", time.Now().Add(-time.Hour)); err != nil || n != 1 {
		t.Errorf("kept as sent: %d, %v", n, err)
	}

	// Meta's refusal outside the 24 hours is said as one.
	r.f.set(func(f *fakeF2S) {
		f.refuse = `{"error":{"message":"Re-engagement message","code":131047,"error_data":{"details":"More than 24 hours have passed"}}}`
	})
	err := r.bot.Announce(ctx, phone, text, "whatsnew:1")
	if !OutsideWindow(err) {
		t.Fatalf("outside the 24 hours: %v", err)
	}
	if strings.Contains(err.Error(), testKey) {
		t.Error("the error says the key")
	}
	if err := (&Bot{}).Announce(ctx, phone, text, "whatsnew:1"); err == nil {
		t.Error("a bot that is off sent")
	}
}

package whatsnew

import (
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/store"
)

var testBatch = store.WhatsNewBatch{
	ID:      3,
	Entries: []string{"own-domain", "payments"},
	Lines:   []string{"Use your own domain for your app.", "Take online payments in your app with Razorpay & more."},
}

func TestTheWhatsAppMessageListsTheLinesAndLinksRAK(t *testing.T) {
	got := WhatsAppText(testBatch, "https://rak.inframan.live/")
	want := "*New in RAK* ✨\n\n" +
		"• Use your own domain for your app.\n" +
		"• Take online payments in your app with Razorpay & more.\n\n" +
		"Open RAK: https://rak.inframan.live\n\n" +
		"Send *stop* to turn off updates here."
	if got != want {
		t.Errorf("the message:\n%s\nwant:\n%s", got, want)
	}
}

func TestTheEmailListsTheLinesWithAWayToStopThem(t *testing.T) {
	m, err := Email(testBatch, "asha@example.com", "https://rak.inframan.live", "https://rak.inframan.live/api/email/unsubscribe?t=x", emailID(3, "u-1"))
	if err != nil {
		t.Fatal(err)
	}
	if m.To != "asha@example.com" || m.Subject != "New in RAK ✨" || m.ID != "whatsnew-3-u-1" ||
		m.Unsubscribe != "https://rak.inframan.live/api/email/unsubscribe?t=x" {
		t.Errorf("the email: %+v", m)
	}
	for _, want := range []string{"- Use your own domain for your app.\n", "- Take online payments in your app with Razorpay & more.\n",
		"Open RAK: https://rak.inframan.live\n", "Stop these emails: https://rak.inframan.live/api/email/unsubscribe?t=x"} {
		if !strings.Contains(m.Text, want) {
			t.Errorf("the text has no %q:\n%s", want, m.Text)
		}
	}
	for _, want := range []string{"<li style=\"margin:0 0 8px;\">Use your own domain for your app.</li>",
		"Razorpay &amp; more.", `href="https://rak.inframan.live"`, "Stop these emails", "https://rak.inframan.live/account"} {
		if !strings.Contains(m.HTML, want) {
			t.Errorf("the HTML has no %q", want)
		}
	}
}

package whatsnew

import (
	"bytes"
	"fmt"
	"html/template"
	"strings"

	"github.com/og-inframan/rak/api/internal/mail"
	"github.com/og-inframan/rak/api/internal/store"
)

// Title is what a batch's message is headed: its email's subject and heading,
// and its WhatsApp message's first line.
const Title = "New in RAK"

// WhatsAppText is the batch's WhatsApp message: its lines, a link to RAK, and
// how to stop such messages (the bot's own "stop").
func WhatsAppText(b store.WhatsNewBatch, publicURL string) string {
	var t strings.Builder
	t.WriteString("*" + Title + "* ✨\n\n")
	for _, l := range b.Lines {
		t.WriteString("• " + l + "\n")
	}
	t.WriteString("\nOpen RAK: " + strings.TrimSuffix(publicURL, "/") + "\n\n")
	t.WriteString("Send *stop* to turn off updates here.")
	return t.String()
}

// emailData is what the email's template is given.
type emailData struct {
	Title       string
	Lines       []string
	URL         string
	Unsubscribe string
	Account     string
}

// emailHTML is RAK's look in an email (notify's): the night, a lit stall of a
// card, the lamp's amber on its one button. Inline styles and a table, as
// every mail client reads them.
var emailHTML = template.Must(template.New("whatsnew").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><meta name="color-scheme" content="dark light"><title>{{.Title}}</title></head>
<body style="margin:0;padding:0;background:#0b0b0d;">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background:#0b0b0d;padding:32px 12px;">
<tr><td align="center">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="max-width:520px;">
<tr><td style="padding:0 4px 18px;font-family:Georgia,'Times New Roman',serif;font-size:22px;font-style:italic;color:#ffb547;letter-spacing:0.5px;">RAK</td></tr>
<tr><td style="background:#141416;border:1px solid #26252a;border-radius:18px;padding:28px 26px;">
<h1 style="margin:0 0 16px;font-family:Georgia,'Times New Roman',serif;font-weight:600;font-size:28px;line-height:1.2;color:#f4ede1;">{{.Title}} ✨</h1>
<ul style="margin:0 0 24px;padding:0 0 0 20px;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;font-size:16px;line-height:1.55;color:#b8b0a3;">
{{range .Lines}}<li style="margin:0 0 8px;">{{.}}</li>
{{end}}</ul>
<table role="presentation" cellpadding="0" cellspacing="0"><tr><td style="border-radius:999px;background:#ffb547;">
<a href="{{.URL}}" style="display:inline-block;padding:13px 24px;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;font-size:16px;font-weight:700;color:#1a1206;text-decoration:none;border-radius:999px;">Open RAK</a>
</td></tr></table>
<p style="margin:18px 0 0;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;font-size:14px;color:#988f83;"><a href="{{.URL}}" style="color:#ffcf85;">{{.URL}}</a></p>
</td></tr>
<tr><td style="padding:18px 6px 0;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;font-size:12px;line-height:1.6;color:#988f83;">
You get this because you have a RAK account. <a href="{{.Unsubscribe}}" style="color:#ffcf85;">Stop these emails</a> · <a href="{{.Account}}" style="color:#ffcf85;">Your notifications</a>
</td></tr>
</table>
</td></tr></table>
</body></html>
`))

// Email is the batch's email to the account at to; unsubscribe is the
// address that stops RAK's emails to it (notify.UnsubscribeURL), and id the
// Message-ID's left part.
func Email(b store.WhatsNewBatch, to, publicURL, unsubscribe, id string) (mail.Message, error) {
	home := strings.TrimSuffix(publicURL, "/")
	account := home + "/account"
	var html bytes.Buffer
	if err := emailHTML.Execute(&html, emailData{Title: Title, Lines: b.Lines, URL: home,
		Unsubscribe: unsubscribe, Account: account}); err != nil {
		return mail.Message{}, err
	}
	var text strings.Builder
	text.WriteString(Title + "\n\n")
	for _, l := range b.Lines {
		text.WriteString("- " + l + "\n")
	}
	text.WriteString("\nOpen RAK: " + home + "\n\n")
	text.WriteString("-- \nRAK. You get this because you have a RAK account.\n")
	text.WriteString("Stop these emails: " + unsubscribe + "\n")
	text.WriteString("Your notifications: " + account + "\n")
	return mail.Message{
		To:          to,
		Subject:     Title + " ✨",
		Text:        text.String(),
		HTML:        html.String(),
		Unsubscribe: unsubscribe,
		ID:          id,
	}, nil
}

// emailID is the Message-ID's left part of the batch's email to the account.
func emailID(batchID int64, userID string) string {
	return fmt.Sprintf("whatsnew-%d-%s", batchID, userID)
}

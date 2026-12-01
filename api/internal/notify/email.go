package notify

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"html/template"
	"strings"

	"github.com/og-inframan/rak/api/internal/mail"
)

// Unsubscribe tokens: an email's one-click way to stop these emails, with no
// sign-in. A token is the customer's ID and an HMAC of it under a key made
// from RAK's session secret for this alone; it names one customer and does
// one thing, so it never expires.

// unsubscribeKey is the key a token is signed with.
func unsubscribeKey(secret []byte) []byte {
	m := hmac.New(sha256.New, secret)
	m.Write([]byte("rak email unsubscribe v1"))
	return m.Sum(nil)
}

// UnsubscribeToken is the token that turns off the customer's emails.
func UnsubscribeToken(secret []byte, userID string) string {
	m := hmac.New(sha256.New, unsubscribeKey(secret))
	m.Write([]byte(userID))
	return base64.RawURLEncoding.EncodeToString([]byte(userID)) + "." + base64.RawURLEncoding.EncodeToString(m.Sum(nil)[:18])
}

// ReadUnsubscribeToken is the customer a token names, or false for one RAK
// did not sign.
func ReadUnsubscribeToken(secret []byte, token string) (string, bool) {
	if len(secret) == 0 || len(token) > 200 {
		return "", false
	}
	idPart, sigPart, ok := strings.Cut(token, ".")
	if !ok {
		return "", false
	}
	id, err := base64.RawURLEncoding.DecodeString(idPart)
	if err != nil || len(id) == 0 || len(id) > 64 {
		return "", false
	}
	sig, err := base64.RawURLEncoding.DecodeString(sigPart)
	if err != nil {
		return "", false
	}
	m := hmac.New(sha256.New, unsubscribeKey(secret))
	m.Write(id)
	if !hmac.Equal(sig, m.Sum(nil)[:18]) {
		return "", false
	}
	return string(id), true
}

// UnsubscribePath is where an unsubscribe token is redeemed.
const UnsubscribePath = "/api/email/unsubscribe"

// UnsubscribeURL is the address that stops the customer's emails.
func UnsubscribeURL(publicURL string, secret []byte, userID string) string {
	return strings.TrimSuffix(publicURL, "/") + UnsubscribePath + "?t=" + UnsubscribeToken(secret, userID)
}

// emailData is what an email's template is given.
type emailData struct {
	Words
	Name        string
	Unsubscribe string
	Account     string
}

// StepLines are the way's steps without their numbers: the email's list
// numbers them.
func (d emailData) StepLines() []string {
	out := make([]string, 0, len(d.Steps))
	for _, s := range d.Steps {
		if i := strings.Index(s, ". "); i > 0 && i < 4 {
			s = s[i+2:]
		}
		out = append(out, s)
	}
	return out
}

// emailHTML is RAK's look in an email: the night, a lit stall of a card, the
// lamp's amber on its one button. Inline styles and a table, as every mail
// client reads them.
var emailHTML = template.Must(template.New("email").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><meta name="color-scheme" content="dark light"><title>{{.Subject}}</title></head>
<body style="margin:0;padding:0;background:#0b0b0d;">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background:#0b0b0d;padding:32px 12px;">
<tr><td align="center">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="max-width:520px;">
<tr><td style="padding:0 4px 18px;font-family:Georgia,'Times New Roman',serif;font-size:22px;font-style:italic;color:#ffb547;letter-spacing:0.5px;">RAK</td></tr>
<tr><td style="background:#141416;border:1px solid #26252a;border-radius:18px;padding:28px 26px;">
<p style="margin:0 0 6px;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;font-size:13px;color:#988f83;">{{.Name}}</p>
<h1 style="margin:0 0 14px;font-family:Georgia,'Times New Roman',serif;font-weight:600;font-size:28px;line-height:1.2;color:#f4ede1;">{{.Heading}}</h1>
<p style="margin:0 0 24px;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;font-size:16px;line-height:1.55;color:#b8b0a3;">{{.Text}}</p>
{{- if .Where}}
<p style="margin:0 0 10px;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;font-size:16px;line-height:1.55;color:#f4ede1;">Where to find it: {{.Where}}.</p>
{{- end}}
{{- if .Steps}}
<ol style="margin:0 0 24px;padding-left:22px;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;font-size:15px;line-height:1.55;color:#b8b0a3;">
{{- range .StepLines}}<li style="margin:0 0 6px;">{{.}}</li>{{end}}
</ol>
{{- end}}
<table role="presentation" cellpadding="0" cellspacing="0"><tr><td style="border-radius:999px;background:#ffb547;">
<a href="{{.URL}}" style="display:inline-block;padding:13px 24px;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;font-size:16px;font-weight:700;color:#1a1206;text-decoration:none;border-radius:999px;">{{.Button}}</a>
</td></tr></table>
</td></tr>
<tr><td style="padding:18px 6px 0;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;font-size:12px;line-height:1.6;color:#988f83;">
You get this because RAK is building your app. <a href="{{.Unsubscribe}}" style="color:#ffcf85;">Stop these emails</a> · <a href="{{.Account}}" style="color:#ffcf85;">Your notifications</a>
</td></tr>
</table>
</td></tr></table>
</body></html>
`))

// Email is the moment's email to the customer at to.
func Email(w Words, name, to, publicURL, unsubscribe string, id string) (mail.Message, error) {
	account := strings.TrimSuffix(publicURL, "/") + "/account"
	var html bytes.Buffer
	if err := emailHTML.Execute(&html, emailData{Words: w, Name: name, Unsubscribe: unsubscribe, Account: account}); err != nil {
		return mail.Message{}, err
	}
	var text strings.Builder
	text.WriteString(w.Heading + "\n\n")
	text.WriteString(w.Text + "\n\n")
	if w.Where != "" {
		text.WriteString("Where to find it: " + w.Where + ".\n")
	}
	for _, s := range w.Steps {
		text.WriteString(s + "\n")
	}
	if w.Where != "" || len(w.Steps) > 0 {
		text.WriteString("\n")
	}
	text.WriteString(w.Button + ": " + w.URL + "\n\n")
	text.WriteString("-- \nRAK. You get this because RAK is building your app.\n")
	text.WriteString("Stop these emails: " + unsubscribe + "\n")
	text.WriteString("Your notifications: " + account + "\n")
	return mail.Message{
		To:          to,
		Subject:     oneLine(w.Subject, 120),
		Text:        text.String(),
		HTML:        html.String(),
		Unsubscribe: unsubscribe,
		ID:          id,
	}, nil
}

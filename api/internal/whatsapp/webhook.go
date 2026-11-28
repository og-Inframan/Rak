package whatsapp

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/og-inframan/rak/api/internal/store"
)

// Fast2SMS's WhatsApp webhook, as its documentation says it ("WhatsApp
// Webhook Overview" and "Create WhatsApp Webhook", read 2026-11-28): a POST
// of JSON to the URL set on the account, for the messages people send and
// the statuses of those RAK sent. RAK takes the format "META DIRECT"
// (template meta_direct), which is Meta's own webhook as Meta writes it:
// {"object": "whatsapp_business_account", "entry": [{"changes": [{"field":
// "messages", "value": {"metadata": {"phone_number_id"}, "contacts":
// [{"profile": {"name"}, "wa_id"}], "messages": [{"from", "id", "timestamp",
// "type", "text": {"body"}, "interactive": {"type", "button_reply" |
// "list_reply": {"id", "title"}}, "button": {"payload", "text"}}],
// "statuses": [{"id", "status", "recipient_id", "errors"}]}}]}]}. Fast2SMS's
// own "Standard Webhook" format names no message's ID, so it cannot be told
// apart when sent twice, and is not read.
//
// How a request is proven Fast2SMS's: the docs give no signature. A webhook
// may be given "Key-value pairs of custom headers to forward with the
// payload" (its headers, in the API; UNCONFIRMED whether the dashboard's
// form offers them), so RAK takes its secret in the header SecretHeader, or,
// where no header can be set, as the last part of the webhook's path. Either
// is compared in constant time with RAK_WHATSAPP_WEBHOOK_SECRET.
//
// UNCONFIRMED: whether Fast2SMS sends a webhook again when it is not answered
// 200 (its payload counts post_attempt, so it may); RAK answers 200 at once
// and keeps each message once by its ID either way.

// SecretHeader carries the webhook's secret, as the webhook's custom header.
const SecretHeader = "X-RAK-Webhook-Secret"

// WebhookPath is where Fast2SMS posts; WebhookPath/<secret> where the
// secret is in the path.
const WebhookPath = "/api/whatsapp/webhook"

// maxWebhookBody is the most of a webhook's body read: Meta's are a few
// kilobytes.
const maxWebhookBody = 1 << 20

type webhookBody struct {
	Object string `json:"object"`
	Entry  []struct {
		Changes []struct {
			Field string `json:"field"`
			Value struct {
				Metadata struct {
					PhoneNumberID flexString `json:"phone_number_id"`
				} `json:"metadata"`
				Contacts []struct {
					Profile struct {
						Name string `json:"name"`
					} `json:"profile"`
					WaID flexString `json:"wa_id"`
				} `json:"contacts"`
				Messages []webhookMessage `json:"messages"`
				Statuses []webhookStatus  `json:"statuses"`
			} `json:"value"`
		} `json:"changes"`
	} `json:"entry"`
}

type webhookMessage struct {
	From      flexString `json:"from"`
	ID        string     `json:"id"`
	Timestamp flexString `json:"timestamp"`
	Type      string     `json:"type"`
	Text      *struct {
		Body string `json:"body"`
	} `json:"text"`
	Interactive *struct {
		Type        string `json:"type"`
		ButtonReply *Reply `json:"button_reply"`
		ListReply   *Reply `json:"list_reply"`
	} `json:"interactive"`
	Button *struct {
		Payload string `json:"payload"`
		Text    string `json:"text"`
	} `json:"button"`
}

type webhookStatus struct {
	ID          string     `json:"id"`
	Status      string     `json:"status"`
	RecipientID flexString `json:"recipient_id"`
	Errors      []struct {
		Code    int    `json:"code"`
		Title   string `json:"title"`
		Message string `json:"message"`
	} `json:"errors"`
}

// Inbound is what a webhook carried: the messages people sent, and the
// statuses of RAK's.
type Inbound struct {
	Messages []store.WhatsAppInbound
	Statuses []Status
	// Others counts what was not for RAK's number, or not a message RAK
	// reads.
	Others int
}

// Status is what became of a message RAK sent.
type Status struct {
	ID     string
	Phone  string
	Status string
	Error  string
	Code   int
}

// ParseWebhook reads a META DIRECT webhook. Only what is for phoneNumberID
// is kept ("" keeps every number's). An error is a body that is not one.
func ParseWebhook(raw []byte, phoneNumberID string, now time.Time) (Inbound, error) {
	var body webhookBody
	if err := json.Unmarshal(raw, &body); err != nil {
		return Inbound{}, errors.New("the body is not JSON")
	}
	if body.Object == "" && len(body.Entry) == 0 {
		return Inbound{}, errors.New("the body is not Meta's webhook (META DIRECT)")
	}
	var in Inbound
	for _, e := range body.Entry {
		for _, ch := range e.Changes {
			v := ch.Value
			if ch.Field != "" && ch.Field != "messages" {
				in.Others++
				continue
			}
			if phoneNumberID != "" && v.Metadata.PhoneNumberID != "" && string(v.Metadata.PhoneNumberID) != phoneNumberID {
				in.Others += len(v.Messages) + len(v.Statuses)
				continue
			}
			names := map[string]string{}
			for _, c := range v.Contacts {
				names[digitsOf(string(c.WaID))] = c.Profile.Name
			}
			for _, m := range v.Messages {
				msg, ok := inboundOf(m, names, now)
				if !ok {
					in.Others++
					continue
				}
				in.Messages = append(in.Messages, msg)
			}
			for _, s := range v.Statuses {
				st := Status{ID: s.ID, Phone: digitsOf(string(s.RecipientID)), Status: s.Status}
				if len(s.Errors) > 0 {
					st.Code = s.Errors[0].Code
					st.Error = cut(strings.TrimSpace(s.Errors[0].Title + ": " + s.Errors[0].Message))
				}
				if st.ID != "" {
					in.Statuses = append(in.Statuses, st)
				}
			}
		}
	}
	return in, nil
}

// inboundOf is a message received as RAK keeps it; false for one RAK does
// not keep (a reaction, a system notice, one with no sender or ID).
func inboundOf(m webhookMessage, names map[string]string, now time.Time) (store.WhatsAppInbound, bool) {
	phone := digitsOf(string(m.From))
	if m.ID == "" || !store.ValidWhatsAppPhone(phone) {
		return store.WhatsAppInbound{}, false
	}
	in := store.WhatsAppInbound{ID: m.ID, Phone: phone, Name: names[phone], ReceivedAt: now}
	if secs, err := strconv.ParseInt(string(m.Timestamp), 10, 64); err == nil && secs > 0 {
		at := time.Unix(secs, 0).UTC()
		in.SentAt = &at
	}
	switch m.Type {
	case "text":
		if m.Text == nil {
			return in, false
		}
		in.Kind, in.Text = store.InboundText, m.Text.Body
	case "interactive":
		if m.Interactive == nil {
			return in, false
		}
		r := m.Interactive.ButtonReply
		if r == nil {
			r = m.Interactive.ListReply
		}
		if r == nil {
			in.Kind = store.InboundOther
			break
		}
		in.Kind, in.ReplyID, in.Text = store.InboundReply, r.ID, r.Title
	case "button":
		// A template's quick-reply button: its payload is what RAK gave it.
		if m.Button == nil {
			return in, false
		}
		in.Kind, in.ReplyID, in.Text = store.InboundReply, m.Button.Payload, m.Button.Text
	case "reaction", "system", "unsupported", "":
		return in, false
	default:
		// A photo, a voice note, a location, a sticker, a contact.
		in.Kind = store.InboundOther
	}
	return in, true
}

// handleWebhook takes Fast2SMS's webhook: its secret checked, what it
// carries kept, and 200 answered at once, the work done in the background.
func (b *Bot) handleWebhook(w http.ResponseWriter, r *http.Request) {
	if !b.authentic(r) {
		writeError(w, http.StatusUnauthorized, "bad_secret", "This webhook's secret is not RAK's.")
		return
	}
	if !b.On() {
		writeError(w, http.StatusServiceUnavailable, "whatsapp_off", "RAK's WhatsApp is not set up.")
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxWebhookBody+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "The body could not be read.")
		return
	}
	if len(raw) > maxWebhookBody {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", "The body is larger than RAK reads.")
		return
	}
	in, err := ParseWebhook(raw, b.phoneNumberID(), b.cfg.Now())
	if err != nil {
		// Answered 200: a body RAK cannot read will not be read better the
		// next time it is sent.
		b.log.Warn("whatsapp: a webhook RAK cannot read", "error", err.Error(), "bytes", len(raw))
		writeJSON(w, http.StatusOK, map[string]string{"status": "ignored"})
		return
	}
	if err := b.receive(r.Context(), in); err != nil {
		// Not kept: 503, so Fast2SMS may send it again.
		b.log.Error("whatsapp: a webhook could not be kept", "error", err.Error())
		writeError(w, http.StatusServiceUnavailable, "unavailable", "RAK could not keep this just now.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// handleVerify answers a GET of the webhook: Meta's way of checking a
// webhook (hub.challenge, its hub.verify_token the secret) where it is
// used, else ok. UNCONFIRMED whether Fast2SMS checks its URL at all.
func (b *Bot) handleVerify(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if challenge := q.Get("hub.challenge"); challenge != "" {
		if !b.secretIs(q.Get("hub.verify_token")) && !b.authentic(r) {
			writeError(w, http.StatusUnauthorized, "bad_secret", "This webhook's secret is not RAK's.")
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, cutRunes(challenge, 200))
		return
	}
	if !b.authentic(r) {
		writeError(w, http.StatusUnauthorized, "bad_secret", "This webhook's secret is not RAK's.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// authentic says the request carries the webhook's secret: in SecretHeader,
// or as the path's last part.
func (b *Bot) authentic(r *http.Request) bool {
	if len(b.cfg.WebhookSecret) == 0 {
		return false
	}
	if h := r.Header.Get(SecretHeader); h != "" {
		return b.secretIs(h)
	}
	return b.secretIs(r.PathValue("secret"))
}

func (b *Bot) secretIs(s string) bool {
	return s != "" && len(b.cfg.WebhookSecret) > 0 && subtle.ConstantTimeCompare([]byte(s), b.cfg.WebhookSecret) == 1
}

package whatsapp

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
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
// "statuses": [{"id", "status", "recipient_id", "errors"}]}}]}]}. The body
// RAK got from Fast2SMS on 2026-11-28 was not that at its top, so Meta's body
// is also found within what carries it, and Fast2SMS's own "Standard
// Webhook" format, flat (from, message_type, body, webhook_type), is read
// too: it names no message's ID, so a message is known by a hash of what it
// says. A body that is none of them is logged by its keys' names alone.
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

// ParseWebhook reads a webhook: Meta's own body (META DIRECT), found where
// it is, at the top or within what carries it (a field, a list, a string of
// JSON); Meta's value alone (messages and metadata, with no entry around
// them); or Fast2SMS's Standard body, flat. Only what is for phoneNumberID
// is kept ("" keeps every number's). An error is a body that is none of
// them, and says the names of its keys (never a value), so the next one
// can be read.
func ParseWebhook(raw []byte, phoneNumberID string, now time.Time) (Inbound, error) {
	var v any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return Inbound{}, errors.New("the body is not JSON")
	}
	if body, ok := findMeta(v, 0); ok {
		return parseMeta(body, phoneNumberID, now), nil
	}
	if m, ok := v.(map[string]any); ok {
		if in, ok := parseStandard(m, phoneNumberID, now); ok {
			return in, nil
		}
	}
	return Inbound{}, fmt.Errorf("the body is neither Meta's webhook (META DIRECT) nor Fast2SMS's Standard one: %s", shapeOf(v))
}

// maxMetaDepth is how deep within what carries it Meta's body is looked for.
const maxMetaDepth = 3

// findMeta is Meta's webhook body within v: v itself where it has object or
// entry, a value of Meta's (messages or statuses, with metadata or
// messaging_product) wrapped in an entry, else the first found in v's
// fields (in their names' order), elements, or a string of JSON.
func findMeta(v any, depth int) (webhookBody, bool) {
	switch x := v.(type) {
	case map[string]any:
		_, object := x["object"]
		_, entry := x["entry"]
		if object || entry {
			var body webhookBody
			if decodeAs(x, &body) && (body.Object != "" || len(body.Entry) > 0) {
				return body, true
			}
		}
		_, messages := x["messages"]
		_, statuses := x["statuses"]
		_, metadata := x["metadata"]
		_, product := x["messaging_product"]
		if (messages || statuses) && (metadata || product) {
			var body webhookBody
			wrapped := map[string]any{"entry": []any{map[string]any{"changes": []any{map[string]any{"field": "messages", "value": x}}}}}
			if decodeAs(wrapped, &body) {
				return body, true
			}
		}
		if depth >= maxMetaDepth {
			return webhookBody{}, false
		}
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if body, ok := findMeta(x[k], depth+1); ok {
				return body, true
			}
		}
	case []any:
		if depth >= maxMetaDepth {
			return webhookBody{}, false
		}
		for _, e := range x {
			if body, ok := findMeta(e, depth+1); ok {
				return body, true
			}
		}
	case string:
		t := strings.TrimSpace(x)
		if depth >= maxMetaDepth || t == "" || (t[0] != '{' && t[0] != '[') {
			return webhookBody{}, false
		}
		var inner any
		dec := json.NewDecoder(strings.NewReader(t))
		dec.UseNumber()
		if dec.Decode(&inner) == nil {
			return findMeta(inner, depth+1)
		}
	}
	return webhookBody{}, false
}

// decodeAs reads v (as decoded JSON) into out.
func decodeAs(v any, out any) bool {
	b, err := json.Marshal(v)
	return err == nil && json.Unmarshal(b, out) == nil
}

// parseMeta is what Meta's webhook body carries for phoneNumberID.
func parseMeta(body webhookBody, phoneNumberID string, now time.Time) Inbound {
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
	return in
}

// parseStandard reads Fast2SMS's Standard body, a flat object: an incoming
// message (webhook_type incoming_message, or a from with a body or a
// message_type: from, message_type, body, phone_number_id and, where the
// account's payload has them, the message's ID, its timestamp and the
// sender's name) or a status (webhook_type status_update: status,
// recipient_id or mobile, and the message's ID where it has one). Its docs
// name no message ID, so one without it is kept by a hash of what it says,
// which a second sending of the same message gives again. A button tapped
// is read as its words where no payload of RAK's comes with it. False for a
// body that is neither.
func parseStandard(m map[string]any, phoneNumberID string, now time.Time) (Inbound, bool) {
	kind := strings.ToLower(strField(m, "webhook_type"))
	from := digitsOf(strField(m, "from"))
	_, hasBody := m["body"]
	_, hasType := m["message_type"]
	var in Inbound
	if pn := strField(m, "phone_number_id"); phoneNumberID != "" && pn != "" && pn != phoneNumberID {
		if kind == "" && from == "" {
			return in, false
		}
		in.Others++
		return in, true
	}
	switch {
	case kind == "status_update" || (kind == "" && from == "" && strField(m, "status") != "" && (strField(m, "recipient_id") != "" || strField(m, "mobile") != "")):
		phone := strField(m, "recipient_id")
		if phone == "" {
			phone = strField(m, "mobile")
		}
		st := Status{ID: firstField(m, "message_id", "wamid", "id", "request_id"), Phone: digitsOf(phone), Status: strings.ToLower(strField(m, "status"))}
		if st.Status == "failed" {
			st.Error = cut(strField(m, "status_description"))
		}
		if st.ID != "" {
			in.Statuses = append(in.Statuses, st)
		} else {
			in.Others++
		}
		return in, true
	case kind == "incoming_message" || (kind == "" && from != "" && (hasBody || hasType)):
		if !store.ValidWhatsAppPhone(from) {
			in.Others++
			return in, true
		}
		text := strField(m, "body")
		stamp := strField(m, "timestamp")
		id := firstField(m, "message_id", "wamid", "id", "message_wamid")
		if id == "" {
			sum := sha256.Sum256([]byte(from + "\x00" + stamp + "\x00" + strField(m, "message_type") + "\x00" + text + "\x00" + strField(m, "context_message_id")))
			id = "f2s:" + hex.EncodeToString(sum[:16])
		}
		msg := store.WhatsAppInbound{ID: id, Phone: from, Name: firstField(m, "name", "profile_name", "contact_name"), ReceivedAt: now}
		if secs, err := strconv.ParseInt(stamp, 10, 64); err == nil && secs > 0 {
			at := time.Unix(secs, 0).UTC()
			msg.SentAt = &at
		}
		switch t := strings.ToLower(strField(m, "message_type")); t {
		case "", "text":
			if text == "" {
				in.Others++
				return in, true
			}
			msg.Kind, msg.Text = store.InboundText, text
		case "button", "interactive", "button_reply", "list_reply":
			if reply := firstField(m, "button_payload", "payload", "reply_id", "button_id", "list_reply_id"); reply != "" {
				msg.Kind, msg.ReplyID, msg.Text = store.InboundReply, reply, text
			} else if text != "" {
				msg.Kind, msg.Text = store.InboundText, text
			} else {
				in.Others++
				return in, true
			}
		case "reaction", "system", "unsupported":
			in.Others++
			return in, true
		default:
			msg.Kind = store.InboundOther
		}
		in.Messages = append(in.Messages, msg)
		return in, true
	}
	return in, false
}

// strField is m's field k as text: a string, or a number as written.
func strField(m map[string]any, k string) string {
	switch x := m[k].(type) {
	case string:
		return strings.TrimSpace(x)
	case json.Number:
		return x.String()
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	}
	return ""
}

// firstField is the first of m's fields ks that holds text.
func firstField(m map[string]any, ks ...string) string {
	for _, k := range ks {
		if s := strField(m, k); s != "" {
			return s
		}
	}
	return ""
}

// shapeOf says what v is by the names of its keys alone (never a value): a
// map's keys, and those of each map within it, one level down; a list's
// length and its first element's shape.
func shapeOf(v any) string {
	return shapeAt(v, 0)
}

func shapeAt(v any, depth int) string {
	switch x := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		if len(keys) > 30 {
			keys = keys[:30]
		}
		parts := make([]string, 0, len(keys))
		for _, k := range keys {
			name := cutRunes(k, 40)
			if depth < 1 {
				switch inner := x[k].(type) {
				case map[string]any, []any:
					name += " " + shapeAt(inner, depth+1)
				case string:
					if t := strings.TrimSpace(inner); t != "" && (t[0] == '{' || t[0] == '[') {
						name += " (a string of JSON)"
					}
				}
			}
			parts = append(parts, name)
		}
		return "{" + strings.Join(parts, ", ") + "}"
	case []any:
		if len(x) == 0 {
			return "[]"
		}
		return fmt.Sprintf("[%d × %s]", len(x), shapeAt(x[0], depth+1))
	case string:
		return "a string"
	case nil:
		return "null"
	default:
		return "a value"
	}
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

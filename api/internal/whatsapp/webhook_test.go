package whatsapp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/store"
)

// A webhook as Fast2SMS sends it in the META DIRECT format: Meta's own
// (docs.fast2sms.com, "WhatsApp Webhook Overview").
func metaWebhook(phoneNumberID, messages, statuses string) string {
	return `{"object":"whatsapp_business_account","entry":[{"id":"109283746561","changes":[{"value":{
		"messaging_product":"whatsapp","metadata":{"display_phone_number":"919000000001","phone_number_id":"` + phoneNumberID + `"},
		"contacts":[{"profile":{"name":"Rosie Baker"},"wa_id":"919876543210"}],
		"messages":[` + messages + `],"statuses":[` + statuses + `]},"field":"messages"}]}]}`
}

func textMessage(id, from, body string) string {
	return `{"from":"` + from + `","id":"` + id + `","timestamp":"1764320000","type":"text","text":{"body":` + quote(body) + `}}`
}

func tapMessage(id, from, replyID, title string) string {
	return `{"from":"` + from + `","id":"` + id + `","timestamp":"1764320000","type":"interactive",
		"interactive":{"type":"button_reply","button_reply":{"id":` + quote(replyID) + `,"title":` + quote(title) + `}}}`
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func quote(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)
	return `"` + r.Replace(s) + `"`
}

func TestAWebhookIsReadAsMetaWritesIt(t *testing.T) {
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	msgs := strings.Join([]string{
		textMessage("wamid.1", "919876543210", "I want an app for my bakery"),
		tapMessage("wamid.2", "919876543210", "b:p:s:3", "Build it"),
		`{"from":"919876543210","id":"wamid.3","type":"interactive","interactive":{"type":"list_reply","list_reply":{"id":"p:abc","title":"Bakery","description":"Live"}}}`,
		`{"from":"919876543210","id":"wamid.4","type":"button","button":{"payload":"cmd:status","text":"Status"}}`,
		`{"from":"919876543210","id":"wamid.5","type":"image","image":{"id":"1","mime_type":"image/jpeg"}}`,
		`{"from":"919876543210","id":"wamid.6","type":"reaction","reaction":{"message_id":"wamid.x","emoji":"👍"}}`,
		`{"from":"not-a-number","id":"wamid.7","type":"text","text":{"body":"x"}}`,
	}, ",")
	statuses := `{"id":"wamid.out.1","status":"delivered","timestamp":"1764320001","recipient_id":"919876543210"},
		{"id":"wamid.out.2","status":"failed","recipient_id":"919876543210","errors":[{"code":131047,"title":"Re-engagement message","message":"More than 24 hours"}]}`
	in, err := ParseWebhook([]byte(metaWebhook(testNumberID, msgs, statuses)), testNumberID, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(in.Messages) != 5 || in.Others != 2 {
		t.Fatalf("%d messages, %d others: %+v", len(in.Messages), in.Others, in.Messages)
	}
	m := in.Messages[0]
	if m.ID != "wamid.1" || m.Phone != "919876543210" || m.Name != "Rosie Baker" || m.Kind != store.InboundText ||
		m.Text != "I want an app for my bakery" || m.SentAt == nil || !m.ReceivedAt.Equal(now) {
		t.Fatalf("%+v", m)
	}
	if r := in.Messages[1]; r.Kind != store.InboundReply || r.ReplyID != "b:p:s:3" || r.Text != "Build it" {
		t.Fatalf("a button: %+v", r)
	}
	if r := in.Messages[2]; r.Kind != store.InboundReply || r.ReplyID != "p:abc" {
		t.Fatalf("a list row: %+v", r)
	}
	if r := in.Messages[3]; r.Kind != store.InboundReply || r.ReplyID != "cmd:status" {
		t.Fatalf("a template's button: %+v", r)
	}
	if r := in.Messages[4]; r.Kind != store.InboundOther {
		t.Fatalf("a photo: %+v", r)
	}
	if len(in.Statuses) != 2 || in.Statuses[1].Status != "failed" || in.Statuses[1].Code != 131047 {
		t.Fatalf("%+v", in.Statuses)
	}

	// Another number's is not RAK's.
	in, _ = ParseWebhook([]byte(metaWebhook("111", textMessage("wamid.9", "919876543210", "x"), "")), testNumberID, now)
	if len(in.Messages) != 0 || in.Others != 1 {
		t.Fatalf("%+v", in)
	}
	// What is not JSON is not read.
	if _, err := ParseWebhook([]byte("nope"), testNumberID, now); err == nil {
		t.Fatal("not JSON")
	}
}

// A webhook is read wherever Meta's body is in it, and in Fast2SMS's
// Standard format; one that is neither says its keys, never its values.
func TestAWebhookIsReadInEachShapeFast2SMSSends(t *testing.T) {
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	meta := metaWebhook(testNumberID, textMessage("wamid.1", "919876543210", "Namaste"), "")
	value := `{"messaging_product":"whatsapp","metadata":{"phone_number_id":"` + testNumberID + `"},
		"contacts":[{"profile":{"name":"Rosie Baker"},"wa_id":"919876543210"}],"messages":[` + textMessage("wamid.1", "919876543210", "Namaste") + `]}`
	for name, body := range map[string]string{
		"at the top":         meta,
		"under a field":      `{"post_attempt":1,"data":` + meta + `}`,
		"in a list":          `[` + meta + `]`,
		"as a string":        `{"payload":` + jsonString(meta) + `}`,
		"Meta's value alone": value,
		"its value wrapped":  `{"webhook_type":"incoming_message","value":` + value + `}`,
	} {
		in, err := ParseWebhook([]byte(body), testNumberID, now)
		if err != nil || len(in.Messages) != 1 {
			t.Fatalf("%s: %+v %v", name, in, err)
		}
		if m := in.Messages[0]; m.ID != "wamid.1" || m.Phone != "919876543210" || m.Text != "Namaste" || m.Kind != store.InboundText {
			t.Fatalf("%s: %+v", name, m)
		}
	}

	// Standard: a text, a tap (its words, with no payload of RAK's; its
	// payload where there is one), a status, and another number's.
	std := func(fields string) Inbound {
		t.Helper()
		in, err := ParseWebhook([]byte(`{"phone_number_id":"`+testNumberID+`","display_phone_number":"919000000001","waba_id":"1",`+fields+`}`), testNumberID, now)
		if err != nil {
			t.Fatal(err)
		}
		return in
	}
	in := std(`"from":"919876543210","message_type":"text","body":"Mera app","context_message_id":"","webhook_type":"incoming_message"`)
	if len(in.Messages) != 1 || in.Messages[0].Kind != store.InboundText || in.Messages[0].Text != "Mera app" || in.Messages[0].Phone != "919876543210" {
		t.Fatalf("%+v", in)
	}
	again := std(`"from":"919876543210","message_type":"text","body":"Mera app","context_message_id":"","webhook_type":"incoming_message"`)
	if in.Messages[0].ID == "" || again.Messages[0].ID != in.Messages[0].ID {
		t.Fatalf("a message sent twice is not one: %q %q", in.Messages[0].ID, again.Messages[0].ID)
	}
	if other := std(`"from":"919876543210","message_type":"text","body":"Doosra","webhook_type":"incoming_message"`); other.Messages[0].ID == in.Messages[0].ID {
		t.Fatal("two messages read as one")
	}
	if in := std(`"from":"919876543210","message_type":"text","body":"x","message_id":"wamid.7","webhook_type":"incoming_message"`); in.Messages[0].ID != "wamid.7" {
		t.Fatalf("its own ID: %+v", in)
	}
	in = std(`"from":"919876543210","message_type":"button","body":"Approve","webhook_type":"incoming_message"`)
	if len(in.Messages) != 1 || in.Messages[0].Kind != store.InboundText || in.Messages[0].Text != "Approve" {
		t.Fatalf("a tap with no payload: %+v", in)
	}
	in = std(`"from":"919876543210","message_type":"button","body":"Status","button_payload":"cmd:status","webhook_type":"incoming_message"`)
	if len(in.Messages) != 1 || in.Messages[0].Kind != store.InboundReply || in.Messages[0].ReplyID != "cmd:status" {
		t.Fatalf("a tap with its payload: %+v", in)
	}
	in = std(`"request_id":"r1","message_id":"wamid.3","status":"delivered","status_description":"Delivered successfully","recipient_id":"919876543210","webhook_type":"status_update","post_attempt":1`)
	if len(in.Statuses) != 1 || in.Statuses[0].ID != "wamid.3" || in.Statuses[0].Status != "delivered" {
		t.Fatalf("a status: %+v", in)
	}
	in, err := ParseWebhook([]byte(`{"phone_number_id":"111","from":"919876543210","message_type":"text","body":"x","webhook_type":"incoming_message"}`), testNumberID, now)
	if err != nil || len(in.Messages) != 0 || in.Others != 1 {
		t.Fatalf("another number's: %+v %v", in, err)
	}

	// Neither: its keys are said, not what it holds.
	_, err = ParseWebhook([]byte(`{"event":"message","payload":{"sender":"919876543210","text":"secret words"}}`), testNumberID, now)
	if err == nil {
		t.Fatal("an unknown shape read")
	}
	if !strings.Contains(err.Error(), "{event, payload {sender, text}}") || strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "9876") {
		t.Fatalf("%v", err)
	}
}

// inboxStore keeps what the webhook hands it, and nothing else of the bot's
// store is asked.
type inboxStore struct {
	Store
	mu       sync.Mutex
	queued   []store.WhatsAppInbound
	statuses []string
}

func (s *inboxStore) EnqueueWhatsApp(_ context.Context, m store.WhatsAppInbound, _ store.WhatsAppLimits) (store.EnqueueOutcome, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, q := range s.queued {
		if q.ID == m.ID {
			return store.Duplicate, nil
		}
	}
	s.queued = append(s.queued, m)
	return store.Enqueued, nil
}

func (s *inboxStore) SetWhatsAppStatus(_ context.Context, id, status, _ string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.statuses = append(s.statuses, id+" "+status)
	return true, nil
}

func TestTheWebhooksSecret(t *testing.T) {
	secret := strings.Repeat("s3cr3t", 8)
	st := &inboxStore{}
	b := New(Config{Sender: newFakeF2S(t).client(), PhoneNumberID: testNumberID, WebhookSecret: []byte(secret)}, st)
	b.ready = true
	mux := http.NewServeMux()
	b.Routes(mux)
	body := metaWebhook(testNumberID, textMessage("wamid.1", "919876543210", "hello"), "")
	post := func(path, header string) int {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		if header != "" {
			req.Header.Set(SecretHeader, header)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec.Code
	}
	for name, status := range map[string]int{
		"no secret":         post(WebhookPath, ""),
		"a wrong header":    post(WebhookPath, "wrong"),
		"a wrong path":      post(WebhookPath+"/wrong", ""),
		"right path, wrong": post(WebhookPath+"/"+secret, "wrong"),
	} {
		if status != http.StatusUnauthorized {
			t.Fatalf("%s: %d", name, status)
		}
	}
	if len(st.queued) != 0 {
		t.Fatal("a message kept from a webhook not Fast2SMS's")
	}
	if status := post(WebhookPath, secret); status != 200 {
		t.Fatalf("the header: %d", status)
	}
	if status := post(WebhookPath+"/"+secret, ""); status != 200 {
		t.Fatalf("the path: %d", status)
	}
	// Sent twice, kept once.
	if len(st.queued) != 1 {
		t.Fatalf("%d kept", len(st.queued))
	}
	// Meta's check of a webhook.
	req := httptest.NewRequest(http.MethodGet, WebhookPath+"?hub.mode=subscribe&hub.challenge=12345&hub.verify_token="+secret, nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != 200 || rec.Body.String() != "12345" {
		t.Fatalf("%d %q", rec.Code, rec.Body.String())
	}
	// A body RAK cannot read is answered, and read no more.
	req = httptest.NewRequest(http.MethodPost, WebhookPath, strings.NewReader("{not json"))
	req.Header.Set(SecretHeader, secret)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("%d", rec.Code)
	}

	// Off, with no secret: refused.
	off := New(Config{Sender: newFakeF2S(t).client()}, st)
	mux = http.NewServeMux()
	off.Routes(mux)
	req = httptest.NewRequest(http.MethodPost, WebhookPath, strings.NewReader(body))
	req.Header.Set(SecretHeader, "anything")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("off: %d", rec.Code)
	}
}

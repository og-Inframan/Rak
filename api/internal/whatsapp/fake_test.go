package whatsapp

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// testKey is the fake account's API key; nothing it is sent may say it.
const testKey = "f2s-test-key-0123456789"

// testNumberID and testNumber are the fake account's WhatsApp number.
const (
	testNumberID = "579519398574288"
	testNumber   = "919000000001"
)

// fakeF2S is Fast2SMS's WhatsApp API, as its docs describe it: messages
// sent at /dev/whatsapp/v26.0/{phone_number_id}/messages, the account's
// numbers at /dev/dlt_manager/whatsapp.
type fakeF2S struct {
	t   *testing.T
	srv *httptest.Server

	mu   sync.Mutex
	sent []sentMessage
	read []string
	n    int
	// refuse answers every send with this body and status, where set.
	refuse       string
	refuseStatus int
	// refuseTemplates refuses templates alone.
	refuseTemplates bool
	// templates are the account's templates approved.
	templates []string
	// numbers is the account's numbers' answer, where set.
	numbers string
}

// sentMessage is one message the fake was asked to send, as Meta's body.
type sentMessage struct {
	To          string
	Type        string
	Text        *TextBody
	Interactive *Interactive
	Template    *Template
	Image       *ImageBody
}

// Body is the message's words, whatever its kind: a picture's caption.
func (m sentMessage) Body() string {
	switch {
	case m.Text != nil:
		return m.Text.Body
	case m.Image != nil:
		return m.Image.Caption
	case m.Interactive != nil:
		return m.Interactive.Body.Text
	case m.Template != nil:
		var params []string
		for _, c := range m.Template.Components {
			for _, p := range c.Parameters {
				params = append(params, p.Text)
			}
		}
		return m.Template.Name + "(" + strings.Join(params, " | ") + ")"
	}
	return ""
}

// ButtonIDs are a buttons message's buttons' IDs, a list's rows', or a CTA's
// address.
func (m sentMessage) ButtonIDs() []string {
	var ids []string
	if m.Interactive == nil {
		return nil
	}
	for _, b := range m.Interactive.Action.Buttons {
		ids = append(ids, b.Reply.ID)
	}
	for _, s := range m.Interactive.Action.Sections {
		for _, r := range s.Rows {
			ids = append(ids, r.ID)
		}
	}
	if p := m.Interactive.Action.Parameters; p != nil {
		ids = append(ids, p.URL)
	}
	return ids
}

func newFakeF2S(t *testing.T) *fakeF2S {
	f := &fakeF2S{t: t}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeF2S) client() *Client {
	c := NewClient(testKey)
	c.BaseURL = f.srv.URL
	return c
}

func (f *fakeF2S) serve(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != testKey {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"return":false,"status_code":412,"message":"Invalid Authentication, Check Authorization Key"}`)
		return
	}
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/dev/dlt_manager/whatsapp":
		f.mu.Lock()
		numbers := f.numbers
		templates := f.templates
		f.mu.Unlock()
		if numbers != "" {
			_, _ = io.WriteString(w, numbers)
			return
		}
		var ts []map[string]any
		for _, name := range templates {
			ts = append(ts, map[string]any{"message_id": 1, "template_name": name, "status": "Approved", "language": "en", "category": "UTILITY"})
		}
		number := map[string]any{"waba_id": 999000000000001, "phone_number_id": 579519398574288, "number": testNumber,
			"verified_name": "RAK", "connection_status": "CONNECTED"}
		if r.URL.Query().Get("type") == "template" {
			number["templates"] = ts
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": []any{number}})
	case r.Method == http.MethodPost && r.URL.Path == "/dev/whatsapp/v26.0/"+testNumberID+"/messages":
		var body struct {
			sentMessage
			Status    string `json:"status"`
			MessageID string `json:"message_id"`
		}
		raw, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(raw, &body); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		if body.Status == "read" {
			f.read = append(f.read, body.MessageID)
			_, _ = io.WriteString(w, `{"success":true}`)
			return
		}
		if f.refuse != "" || (f.refuseTemplates && body.Type == "template") {
			status := f.refuseStatus
			if status == 0 {
				status = http.StatusBadRequest
			}
			w.WriteHeader(status)
			answer := f.refuse
			if answer == "" {
				answer = `{"error":{"message":"Template name does not exist in the translation","code":132001}}`
			}
			_, _ = io.WriteString(w, answer)
			return
		}
		f.n++
		f.sent = append(f.sent, body.sentMessage)
		_ = json.NewEncoder(w).Encode(map[string]any{"messaging_product": "whatsapp",
			"contacts": []any{map[string]string{"input": body.To, "wa_id": body.To}},
			"messages": []any{map[string]string{"id": "wamid.out." + itoa(f.n), "message_status": "accepted"}}})
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"return":false,"status_code":404,"message":"no such route"}`)
	}
}

// take is every message sent since the last take.
func (f *fakeF2S) take() []sentMessage {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.sent
	f.sent = nil
	return out
}

func (f *fakeF2S) set(fn func(f *fakeF2S)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f)
}

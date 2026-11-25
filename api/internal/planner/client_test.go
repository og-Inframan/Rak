package planner

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// send writes an event as the agent runtime's eventStream does.
func send(w http.ResponseWriter, event string, data any) {
	encoded, _ := json.Marshal(data)
	_, _ = io.WriteString(w, "event: "+event+"\ndata: "+string(encoded)+"\n\n")
	w.(http.Flusher).Flush()
}

func stream(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, ": keep-alive\n\n")
	w.(http.Flusher).Flush()
}

func refuse(w http.ResponseWriter, status int, code, message string, retryAfter string) {
	w.Header().Set("Content-Type", "application/json")
	if retryAfter != "" {
		w.Header().Set("Retry-After", retryAfter)
	}
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": code, "message": message}})
}

func collect(t *testing.T, c *HTTPClient, id, text string) ([]Event, error) {
	t.Helper()
	var got []Event
	err := c.Send(context.Background(), id, text, func(e Event) { got = append(got, e) })
	return got, err
}

func TestAConversationIsStartedAndAnswered(t *testing.T) {
	var sawText, sawHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/conversations":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]string{"id": "AAAAAQBCDEFGHJKMNPQRSTVWXY"})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/conversations/AAAAAQBCDEFGHJKMNPQRSTVWXY/messages":
			var body struct{ Text string }
			_ = json.NewDecoder(r.Body).Decode(&body)
			sawText, sawHeader = body.Text, r.Header.Get(ConversationHeader)
			stream(w)
			send(w, "text", map[string]string{"delta": "Hello"})
			send(w, "tool", map[string]string{"name": "rak_get_project", "summary": "called rak_get_project"})
			send(w, "text", map[string]string{"delta": "\n\nthere, «friend»"})
			send(w, "mystery", map[string]string{"x": "y"}) // passed over
			send(w, "done", map[string]any{"usage": map[string]int{"input_tokens": 3}, "cost_micros": 4210, "cost_cents": 1})
			send(w, "text", map[string]string{"delta": "never read"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := NewClient(srv.URL + "/")
	id, err := c.NewConversation(context.Background())
	if err != nil || id != "AAAAAQBCDEFGHJKMNPQRSTVWXY" {
		t.Fatalf("%q %v", id, err)
	}
	got, err := collect(t, c, id, "make me a bakery app")
	if err != nil {
		t.Fatal(err)
	}
	if sawText != "make me a bakery app" || sawHeader != id {
		t.Fatalf("sent %q with header %q", sawText, sawHeader)
	}
	want := []Event{
		{Kind: "text", Delta: "Hello"},
		{Kind: "tool", Tool: "rak_get_project", Summary: "called rak_get_project"},
		{Kind: "text", Delta: "\n\nthere, «friend»"},
		{Kind: "done", CostMicros: 4210},
	}
	if len(got) != len(want) {
		t.Fatalf("events %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("event %d: %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestTheStreamIsReadHoweverItArrives(t *testing.T) {
	// CRLF line endings, a data field in two lines, an event split across
	// writes, a tool named by "tool", and a long delta.
	long := strings.Repeat("x", 200_000)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		stream(w)
		for _, piece := range []string{"event: te", "xt\r\ndata: {\"delta\":", "\"a\"}\r\n\r\n", ": comment\n\n",
			"event: text\ndata: {\"delta\":\n", "data: \"b\"}\n\n",
			"event: tool\ndata: {\"tool\":\"rak_propose_spec\",\"summary\":\"s\"}\n\n",
			"event: text\ndata: " + mustJSON(map[string]string{"delta": long}) + "\n\n",
			"event: error\ndata: {\"code\":\"budget_reached\",\"message\":\"This conversation's budget of $3.00 is spent.\"}\n\n"} {
			_, _ = io.WriteString(w, piece)
			w.(http.Flusher).Flush()
			time.Sleep(time.Millisecond)
		}
	}))
	defer srv.Close()
	got, err := collect(t, NewClient(srv.URL), "C1", "hi")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 5 || got[0].Delta != "a" || got[1].Delta != "b" || got[2].Tool != "rak_propose_spec" || got[3].Delta != long ||
		got[4] != (Event{Kind: "error", Code: "budget_reached", Message: "This conversation's budget of $3.00 is spent."}) {
		t.Fatalf("events %+v", got)
	}
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestRefusals(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Header.Get(ConversationHeader) {
		case "gone":
			refuse(w, http.StatusNotFound, CodeConversationNotFound, "This conversation is no longer here. Start a new one.", "")
		case "busy":
			refuse(w, http.StatusConflict, CodeConversationBusy, "This conversation is answering a message already.", "")
		case "full":
			refuse(w, http.StatusTooManyRequests, "too_many_conversations", "The agent is answering as many visitors as it can at once.", "5")
		case "plain":
			w.WriteHeader(http.StatusBadGateway)
			_, _ = io.WriteString(w, "upstream connect error")
		case "json":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, "{}")
		}
	}))
	defer srv.Close()
	c := NewClient(srv.URL)

	_, err := collect(t, c, "gone", "x")
	if !errors.Is(err, ErrConversationNotFound) {
		t.Fatalf("a 404: %v", err)
	}
	_, err = collect(t, c, "busy", "x")
	var api *APIError
	if !errors.As(err, &api) || api.Status != 409 || api.Code != CodeConversationBusy || !strings.Contains(api.Message, "answering") {
		t.Fatalf("a 409: %v", err)
	}
	_, err = collect(t, c, "full", "x")
	if !errors.As(err, &api) || api.RetryAfter != 5*time.Second || api.Code != "too_many_conversations" {
		t.Fatalf("a 429: %v", err)
	}
	_, err = collect(t, c, "plain", "x")
	if !errors.As(err, &api) || api.Status != 502 || api.Message != "upstream connect error" {
		t.Fatalf("a 502 of text: %v", err)
	}
	if _, err = collect(t, c, "json", "x"); err == nil {
		t.Fatal("an answer that is not a stream")
	}
	if _, err := collect(t, c, "../../etc", "x"); !errors.Is(err, ErrConversationNotFound) {
		t.Fatalf("an ID that is none: %v", err)
	}
	// A 404 for a conversation to start (no planner there) is an error, not a lost conversation.
	srv404 := httptest.NewServer(http.NotFoundHandler())
	defer srv404.Close()
	if _, err := NewClient(srv404.URL).NewConversation(context.Background()); err == nil || errors.Is(err, ErrConversationNotFound) {
		t.Fatalf("a planner not there: %v", err)
	}
}

func TestAnAnswerThatStopsIsAnError(t *testing.T) {
	ended := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		stream(w)
		send(w, "text", map[string]string{"delta": "half"})
	}))
	defer ended.Close()
	got, err := collect(t, NewClient(ended.URL), "C", "x")
	if err == nil || !strings.Contains(err.Error(), "ended before it was done") || len(got) != 1 {
		t.Fatalf("a stream cut off: %+v %v", got, err)
	}

	release := make(chan struct{})
	stalled := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		stream(w)
		send(w, "text", map[string]string{"delta": "thinking"})
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer stalled.Close()
	defer close(release)
	start := time.Now()
	_, err = collect(t, NewClient(stalled.URL, WithStallTimeout(150*time.Millisecond)), "C", "x")
	if err == nil || !strings.Contains(err.Error(), "sent nothing") || time.Since(start) > 3*time.Second {
		t.Fatalf("a stalled answer: %v after %s", err, time.Since(start))
	}

	// The caller's context ends the answer.
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	err = NewClient(stalled.URL).Send(ctx, "C", "x", func(Event) {})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("the caller's deadline: %v", err)
	}
}

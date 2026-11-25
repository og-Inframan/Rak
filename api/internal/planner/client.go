package planner

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ConversationHeader is the header the agent runtime routes a conversation's
// messages by (agentops.HeaderConversation): with two pods, each message of
// a conversation reaches the pod its ID hashes to.
const ConversationHeader = "X-Inframan-Conversation"

// Codes the agent runtime answers with (agentops' error codes) that RAK acts
// on.
const (
	CodeConversationNotFound = "conversation_not_found"
	// CodeConversationFull is a conversation that has had all the messages it
	// may: RAK starts another, seeded with what was said, as for one lost.
	CodeConversationFull = "conversation_full"
	CodeConversationBusy = "conversation_busy"
	CodeBudgetReached    = "budget_reached"
)

// APIError is a request the planner refused: its HTTP status, the runtime's
// code, its sentence, and how long it asked to be left (Retry-After).
type APIError struct {
	Status     int
	Code       string
	Message    string
	RetryAfter time.Duration
}

func (e *APIError) Error() string {
	if e.Code == "" {
		return fmt.Sprintf("planner: HTTP %d: %s", e.Status, e.Message)
	}
	return fmt.Sprintf("planner: %s (HTTP %d): %s", e.Code, e.Status, e.Message)
}

// HTTPClient is the planner's conversation API over HTTP.
type HTTPClient struct {
	base  string
	http  *http.Client
	stall time.Duration
}

var _ Client = (*HTTPClient)(nil)

// ClientOption configures an HTTPClient.
type ClientOption func(*HTTPClient)

// WithHTTPClient replaces the HTTP client. Its Timeout should be none: an
// answer streams for minutes.
func WithHTTPClient(h *http.Client) ClientOption { return func(c *HTTPClient) { c.http = h } }

// WithStallTimeout is how long an answer may send nothing, not even the
// runtime's keep-alive comment (every 15 s), before it is given up (2
// minutes).
func WithStallTimeout(d time.Duration) ClientOption { return func(c *HTTPClient) { c.stall = d } }

// NewClient is the planner at base (PLANNER_URL), whose API is under
// /v1/conversations.
func NewClient(base string, opts ...ClientOption) *HTTPClient {
	t := http.DefaultTransport.(*http.Transport).Clone()
	// The runtime sends its headers before it begins to answer.
	t.ResponseHeaderTimeout = time.Minute
	c := &HTTPClient{base: strings.TrimSuffix(base, "/"), http: &http.Client{Transport: t}, stall: 2 * time.Minute}
	for _, o := range opts {
		o(c)
	}
	return c
}

// MaxEventBytes is the longest line of an answer's stream the client reads.
const MaxEventBytes = 4 << 20

// NewConversation starts a conversation and returns its ID.
func (c *HTTPClient) NewConversation(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/v1/conversations", strings.NewReader("{}"))
	if err != nil {
		return "", fmt.Errorf("planner: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("planner: a conversation could not be started: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		return "", refusal(resp)
	}
	var body struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&body); err != nil {
		return "", fmt.Errorf("planner: a new conversation's answer could not be read: %w", err)
	}
	if !validID(body.ID) {
		return "", fmt.Errorf("planner: a new conversation's ID %q is not one", body.ID)
	}
	return body.ID, nil
}

// validID is a conversation ID the runtime would make: letters, digits and a
// few marks, short.
func validID(id string) bool {
	if id == "" || len(id) > 128 {
		return false
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

// Send sends a message of the conversation and calls emit for each event of
// its answer, until done or error. A 404 is ErrConversationNotFound; any other
// refusal is an *APIError.
func (c *HTTPClient) Send(ctx context.Context, conversationID, text string, emit func(Event)) error {
	if !validID(conversationID) {
		return ErrConversationNotFound
	}
	body, err := json.Marshal(map[string]string{"text": text})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		c.base+"/v1/conversations/"+url.PathEscape(conversationID)+"/messages", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("planner: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set(ConversationHeader, conversationID)
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("planner: the message could not be sent: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		e := refusal(resp)
		return fmt.Errorf("%w: %s", ErrConversationNotFound, e.(*APIError).Message)
	}
	if resp.StatusCode != http.StatusOK {
		return refusal(resp)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		return fmt.Errorf("planner: the answer is %q, not an event stream", ct)
	}

	// An answer that sends nothing for the stall time is given up: the read
	// below ends as its context does.
	errStalled := fmt.Errorf("planner: the answer sent nothing for %s", c.stall)
	watchdog := time.AfterFunc(c.stall, func() { cancel(errStalled) })
	defer watchdog.Stop()

	r := bufio.NewReaderSize(resp.Body, 64<<10)
	var event string
	var data strings.Builder
	for {
		line, err := readLine(r)
		if err != nil {
			if cause := context.Cause(ctx); cause != nil && !errors.Is(cause, context.Canceled) {
				return cause
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if errors.Is(err, io.EOF) {
				return errors.New("planner: the answer ended before it was done")
			}
			return fmt.Errorf("planner: the answer could not be read: %w", err)
		}
		watchdog.Reset(c.stall)
		switch {
		case line == "":
			// A blank line ends an event.
			if event != "" || data.Len() > 0 {
				finished, err := dispatch(event, data.String(), emit)
				if err != nil || finished {
					return err
				}
			}
			event = ""
			data.Reset()
		case strings.HasPrefix(line, ":"):
			// A comment: the runtime's keep-alive.
		default:
			field, value, _ := strings.Cut(line, ":")
			value = strings.TrimPrefix(value, " ")
			switch field {
			case "event":
				event = value
			case "data":
				if data.Len() > 0 {
					data.WriteByte('\n')
				}
				data.WriteString(value)
			}
		}
	}
}

// readLine reads a line of the stream, without its line ending (LF, CRLF or
// CR before LF), at most MaxEventBytes long.
func readLine(r *bufio.Reader) (string, error) {
	var buf []byte
	for {
		chunk, err := r.ReadSlice('\n')
		buf = append(buf, chunk...)
		if len(buf) > MaxEventBytes {
			return "", fmt.Errorf("a line of the stream is longer than %d bytes", MaxEventBytes)
		}
		if err == nil {
			break
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return "", err
	}
	buf = bytes.TrimSuffix(buf, []byte("\n"))
	buf = bytes.TrimSuffix(buf, []byte("\r"))
	return string(buf), nil
}

// dispatch hands one event to emit, and says whether it ended the answer.
func dispatch(event, data string, emit func(Event)) (bool, error) {
	bad := func(err error) error {
		return fmt.Errorf("planner: a %s event could not be read: %w", event, err)
	}
	switch event {
	case "text":
		var d struct {
			Delta string `json:"delta"`
		}
		if err := json.Unmarshal([]byte(data), &d); err != nil {
			return true, bad(err)
		}
		emit(Event{Kind: "text", Delta: d.Delta})
	case "tool":
		var d struct {
			Name    string `json:"name"`
			Tool    string `json:"tool"`
			Summary string `json:"summary"`
		}
		if err := json.Unmarshal([]byte(data), &d); err != nil {
			return true, bad(err)
		}
		tool := d.Tool
		if tool == "" {
			tool = d.Name
		}
		emit(Event{Kind: "tool", Tool: tool, Summary: d.Summary})
	case "done":
		var d struct {
			CostMicros int64 `json:"cost_micros"`
		}
		if err := json.Unmarshal([]byte(data), &d); err != nil {
			return true, bad(err)
		}
		emit(Event{Kind: "done", CostMicros: d.CostMicros})
		return true, nil
	case "error":
		var d struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		}
		if err := json.Unmarshal([]byte(data), &d); err != nil {
			return true, bad(err)
		}
		emit(Event{Kind: "error", Code: d.Code, Message: d.Message})
		return true, nil
	}
	// An event this client does not know is passed over.
	return false, nil
}

// refusal reads a refused request's answer: the runtime's
// {"error": {"code", "message"}}, or anything else as its text.
func refusal(resp *http.Response) error {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	e := &APIError{Status: resp.StatusCode}
	if s := resp.Header.Get("Retry-After"); s != "" {
		if n, err := strconv.Atoi(strings.TrimSpace(s)); err == nil && n >= 0 {
			e.RetryAfter = time.Duration(n) * time.Second
		}
	}
	var nested struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	var flat struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	switch {
	case json.Unmarshal(raw, &nested) == nil && (nested.Error.Code != "" || nested.Error.Message != ""):
		e.Code, e.Message = nested.Error.Code, nested.Error.Message
	case json.Unmarshal(raw, &flat) == nil && (flat.Code != "" || flat.Error != ""):
		e.Code, e.Message = flat.Code, flat.Error
	default:
		e.Message = strings.TrimSpace(string(raw))
		if len(e.Message) > 300 {
			e.Message = e.Message[:300]
		}
		if e.Message == "" {
			e.Message = http.StatusText(resp.StatusCode)
		}
	}
	return e
}

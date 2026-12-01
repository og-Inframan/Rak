package whatsapp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/og-inframan/rak/api/internal/store"
)

// The bot does what a person does on the web through the web API itself, in
// this process, as them (web.Server.ServeAs): the same routes, checks,
// limits, credits and relay to the planner. Nothing of the web is done twice.

// Web is RAK's web API, as the bot asks it (web.Server).
type Web interface {
	ServeAs(w http.ResponseWriter, r *http.Request, u store.User)
}

// refusal is the web API's {error, code} answer.
type refusal struct {
	Status  int
	Code    string `json:"code"`
	Message string `json:"error"`
}

func (r *refusal) Error() string {
	return fmt.Sprintf("web API %d %s: %s", r.Status, r.Code, r.Message)
}

// event is one of a server-sent stream's events.
type event struct {
	Name string
	Data json.RawMessage
}

// caller asks the web API as one person.
type caller struct {
	web Web
	u   store.User
}

// json asks method path with body (nil for none) and reads the answer into
// out; a refusal is a *refusal.
func (c caller) json(ctx context.Context, method, path string, body, out any) error {
	rec, err := c.do(ctx, method, path, body, nil)
	if err != nil {
		return err
	}
	if rec.status/100 != 2 {
		return rec.refusal()
	}
	if out == nil || rec.body.Len() == 0 {
		return nil
	}
	if err := json.Unmarshal(rec.body.Bytes(), out); err != nil {
		return fmt.Errorf("web API %s %s: its answer could not be read: %w", method, path, err)
	}
	return nil
}

// stream asks method path with body, an answer of server-sent events each
// given to on as it comes; a refusal before the stream is a *refusal.
func (c caller) stream(ctx context.Context, method, path string, body any, on func(event)) error {
	rec, err := c.do(ctx, method, path, body, on)
	if err != nil {
		return err
	}
	if rec.status/100 != 2 {
		return rec.refusal()
	}
	return nil
}

func (c caller) do(ctx context.Context, method, path string, body any, on func(event)) (*recorder, error) {
	var reader *bytes.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(raw)
	} else {
		reader = bytes.NewReader(nil)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://rak.internal"+path, reader)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json, text/event-stream")
	rec := &recorder{header: http.Header{}, on: on}
	c.web.ServeAs(rec, req, c.u)
	rec.finish()
	return rec, nil
}

// recorder is the http.ResponseWriter the web API answers the bot through:
// a JSON answer kept, a stream of events read as it is written (the relay
// flushes each, and sets a write deadline on each).
type recorder struct {
	mu     sync.Mutex
	header http.Header
	status int
	sse    bool
	body   bytes.Buffer
	frame  []byte
	on     func(event)
}

func (r *recorder) Header() http.Header { return r.header }

func (r *recorder) WriteHeader(code int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.writeHeader(code)
}

func (r *recorder) writeHeader(code int) {
	if r.status != 0 {
		return
	}
	r.status = code
	r.sse = strings.HasPrefix(r.header.Get("Content-Type"), "text/event-stream")
}

func (r *recorder) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.writeHeader(http.StatusOK)
	if !r.sse {
		if r.body.Len() < 8<<20 {
			r.body.Write(p)
		}
		return len(p), nil
	}
	r.frame = append(r.frame, p...)
	for {
		i := bytes.Index(r.frame, []byte("\n\n"))
		if i < 0 {
			break
		}
		r.event(r.frame[:i])
		r.frame = r.frame[i+2:]
	}
	return len(p), nil
}

// event reads one frame: its event: and data: lines, comments passed over.
func (r *recorder) event(frame []byte) {
	var e event
	var data []byte
	for _, line := range bytes.Split(frame, []byte("\n")) {
		switch {
		case bytes.HasPrefix(line, []byte("event:")):
			e.Name = strings.TrimSpace(string(line[len("event:"):]))
		case bytes.HasPrefix(line, []byte("data:")):
			if len(data) > 0 {
				data = append(data, '\n')
			}
			data = append(data, bytes.TrimPrefix(line[len("data:"):], []byte(" "))...)
		}
	}
	if e.Name == "" || r.on == nil {
		return
	}
	e.Data = json.RawMessage(data)
	r.on(e)
}

// Flush and SetWriteDeadline are what the relay's stream asks of its writer
// (http.ResponseController): there is nothing to flush or wait for.
func (r *recorder) Flush()                           {}
func (r *recorder) SetWriteDeadline(time.Time) error { return nil }
func (r *recorder) finish()                          { r.mu.Lock(); r.writeHeader(http.StatusOK); r.mu.Unlock() }
func (r *recorder) refusal() *refusal {
	out := &refusal{Status: r.status}
	_ = json.Unmarshal(r.body.Bytes(), out)
	if out.Message == "" {
		out.Message = "RAK could not do that just now. Try again in a moment."
	}
	return out
}

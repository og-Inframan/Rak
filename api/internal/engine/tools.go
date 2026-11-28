// Package engine is RAK's side of rak-engine (docs/plans/engine-switch.md):
// the tools RAK's engine service serves (an app.yaml's check, the typed
// client made from it, the file's format), which the builders call through
// RAK's MCP server; and the engine's image, which every engine app's image
// is made FROM, as RAK's engine service serves it (Images).
package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// MaxAppYAML is the most of an app.yaml the tools take: their bodies are 1
// MiB at most, the file's JSON escaping and its key included.
const MaxAppYAML = 900 << 10

// maxBody is the most of a request's body the tools read.
const maxBody = 1 << 20

// maxAnswer is the most of a tools' answer read: a client of a large app is
// tens of kilobytes.
const maxAnswer = 8 << 20

// ErrTooLarge is an app.yaml past MaxAppYAML, or one whose request would be
// over the tools' 1 MiB.
var ErrTooLarge = errors.New("engine: the app.yaml is more than the engine's tools take (900 KiB, and a request of 1 MiB)")

// Problem is a thing wrong with an app.yaml: where (a path such as
// collections.orders.fields.total) and what, in a sentence.
type Problem struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

// String is the problem as rak-engine check prints it: "path: sentence".
func (p Problem) String() string {
	if p.Path == "" {
		return p.Message
	}
	return p.Path + ": " + p.Message
}

// Tools is the engine service's tools (rak-engine tools), at its address.
type Tools struct {
	base *url.URL
	hc   *http.Client
}

// NewTools is the tools at base, the engine service's address
// (ENGINE_TOOLS_URL: http://engine-v3-00001.rak.svc.cluster.local). hc is
// the client they are asked with (a 60-second time-out where nil).
func NewTools(base string, hc *http.Client) (*Tools, error) {
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(base), "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("engine: %q is not the tools' address (http or https, a host, no query)", base)
	}
	if hc == nil {
		hc = &http.Client{Timeout: 60 * time.Second}
	}
	return &Tools{base: u, hc: hc}, nil
}

// StatusError is an answer of the tools that is not theirs to give: a status
// they do not answer with, or a body that is not their JSON.
type StatusError struct {
	Route  string
	Status int
	Body   string
}

func (e *StatusError) Error() string {
	body := strings.TrimSpace(e.Body)
	if len(body) > 300 {
		body = body[:300] + "…"
	}
	if body == "" {
		return fmt.Sprintf("engine: the tools answered %s with %d", e.Route, e.Status)
	}
	return fmt.Sprintf("engine: the tools answered %s with %d: %s", e.Route, e.Status, body)
}

// Check is what is wrong with appYAML, as rak-engine check says it: none
// for a file the engine runs.
func (t *Tools) Check(ctx context.Context, appYAML string) ([]Problem, error) {
	var out struct {
		Problems []Problem `json:"problems"`
	}
	status, err := t.post(ctx, "/v1/check", appYAML, &out, http.StatusOK)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, &StatusError{Route: "/v1/check", Status: status}
	}
	if out.Problems == nil {
		out.Problems = []Problem{}
	}
	return out.Problems, nil
}

// Client is the typed TypeScript client made from appYAML, which the
// frontend calls the server through (frontend/src/rak/engine.ts); or, for a
// file the engine cannot make one of, what is wrong with it.
func (t *Tools) Client(ctx context.Context, appYAML string) (client string, problems []Problem, err error) {
	var out struct {
		Client   string    `json:"client"`
		Problems []Problem `json:"problems"`
	}
	status, err := t.post(ctx, "/v1/client", appYAML, &out, http.StatusOK, http.StatusUnprocessableEntity)
	if err != nil {
		return "", nil, err
	}
	if status == http.StatusUnprocessableEntity {
		if len(out.Problems) == 0 {
			out.Problems = []Problem{{Message: "The engine could not make a client of the file, and said nothing of why."}}
		}
		return "", out.Problems, nil
	}
	if out.Client == "" {
		return "", nil, &StatusError{Route: "/v1/client", Status: status, Body: "an answer with no client"}
	}
	return out.Client, nil, nil
}

// Format is the whole app.yaml format, in Markdown (engine/FORMAT.md).
func (t *Tools) Format(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, t.at("/v1/format"), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/json")
	var out struct {
		Markdown string `json:"markdown"`
	}
	status, err := t.do(req, "/v1/format", &out, http.StatusOK)
	if err != nil {
		return "", err
	}
	if out.Markdown == "" {
		return "", &StatusError{Route: "/v1/format", Status: status, Body: "an answer with no markdown"}
	}
	return out.Markdown, nil
}

func (t *Tools) at(route string) string {
	u := *t.base
	u.Path = strings.TrimRight(u.Path, "/") + route
	return u.String()
}

// post sends {"app_yaml": appYAML} to route and reads the answer of one of
// the statuses ok into out.
func (t *Tools) post(ctx context.Context, route, appYAML string, out any, ok ...int) (int, error) {
	if len(appYAML) > MaxAppYAML {
		return 0, ErrTooLarge
	}
	body, err := json.Marshal(map[string]string{"app_yaml": appYAML})
	if err != nil {
		return 0, err
	}
	// The tools take a body of 1 MiB at most, and a file's newlines and
	// quotes are written twice in it.
	if len(body) > maxBody {
		return 0, ErrTooLarge
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.at(route), bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	return t.do(req, route, out, ok...)
}

func (t *Tools) do(req *http.Request, route string, out any, ok ...int) (int, error) {
	resp, err := t.hc.Do(req)
	if err != nil {
		return 0, fmt.Errorf("engine: the tools could not be asked %s: %w", route, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer+1))
	if err != nil {
		return 0, fmt.Errorf("engine: the tools' answer to %s could not be read: %w", route, err)
	}
	if len(raw) > maxAnswer {
		return 0, &StatusError{Route: route, Status: resp.StatusCode, Body: "an answer over 8 MiB"}
	}
	if resp.StatusCode == http.StatusRequestEntityTooLarge {
		return 0, ErrTooLarge
	}
	expected := false
	for _, s := range ok {
		expected = expected || resp.StatusCode == s
	}
	if !expected {
		return 0, &StatusError{Route: route, Status: resp.StatusCode, Body: string(raw)}
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return 0, &StatusError{Route: route, Status: resp.StatusCode, Body: "not JSON: " + string(raw)}
	}
	return resp.StatusCode, nil
}

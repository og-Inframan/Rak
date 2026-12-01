package dataimport

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/og-inframan/rak/api/internal/kit"
	"github.com/og-inframan/rak/api/internal/store"
)

// App is a live app's engine, as an import asks it: GET /api/_import/schema,
// POST /api/_import/rows and /api/_import/undo, each with a ticket RAK Kit
// vouches for to the app (kit.ImportTicket of the project's slug).
type App struct {
	base   string
	slug   string
	secret []byte
	hc     *http.Client
	now    func() time.Time
}

// TicketHeader carries the import's ticket (rak-engine's
// kit.ImportTicketHeader).
const TicketHeader = "X-RAK-Import-Ticket"

// AppError is the app's refusal, or no answer: its status (0 for none), its
// code and its sentence.
type AppError struct {
	Status  int
	Code    string
	Message string
}

func (e *AppError) Error() string {
	if e.Status == 0 {
		return e.Message
	}
	return fmt.Sprintf("the app answered %d %s: %s", e.Status, e.Code, e.Message)
}

// Transient says asking again may go better: no answer, the app starting
// or busy.
func (e *AppError) Transient() bool {
	return e.Status == 0 || e.Status == http.StatusTooManyRequests || e.Status == http.StatusBadGateway ||
		e.Status == http.StatusServiceUnavailable || e.Status == http.StatusGatewayTimeout || e.Code == "starting"
}

// Sentence is the refusal as the customer reads it.
func (e *AppError) Sentence() string {
	switch {
	case e.Status == http.StatusNotFound && strings.Contains(e.Message, "/api/_import"):
		return "Your app runs a version of RAK's engine from before imports. It gets imports with its next change: ask the planner for any small change, then import again."
	case e.Status == 0:
		return "Your app did not answer. Make sure it is live, then try again."
	case e.Transient():
		return "Your app is busy or starting. Try again in a few minutes."
	case e.Status == http.StatusForbidden || e.Status == http.StatusUnauthorized:
		return "Your app did not take RAK's import. Write to RAK's support."
	}
	if e.Message != "" {
		return e.Message
	}
	return "Your app refused the import."
}

// NewApp is the engine of the app served at base (https://host), whose
// slug is the project's.
func NewApp(base, slug string, secret []byte, hc *http.Client, now func() time.Time) *App {
	if hc == nil {
		hc = &http.Client{Timeout: 2 * time.Minute}
	}
	if now == nil {
		now = time.Now
	}
	return &App{base: strings.TrimRight(base, "/"), slug: slug, secret: secret, hc: hc, now: now}
}

// Schema is the app's collections as an import fills them.
func (a *App) Schema(ctx context.Context) (Schema, error) {
	var s Schema
	err := a.do(ctx, http.MethodGet, "/api/_import/schema", nil, &s)
	return s, err
}

// engineResult is a batch's answer.
type engineResult struct {
	Made      int `json:"made"`
	Changed   int `json:"changed"`
	UsersMade int `json:"users_made"`
	Errors    []struct {
		N      int    `json:"n"`
		Source string `json:"source"`
		Field  string `json:"field"`
		Error  string `json:"error"`
	} `json:"errors"`
}

// rows sends a batch.
func (a *App) rows(ctx context.Context, b engineBatch) (engineResult, error) {
	var r engineResult
	err := a.do(ctx, http.MethodPost, "/api/_import/rows", b, &r)
	return r, err
}

// UndoOutcome is what the app's undo did.
type UndoOutcome struct {
	Deleted  int `json:"deleted"`
	Restored int `json:"restored"`
}

// Undo takes an import back.
func (a *App) Undo(ctx context.Context, importID string) (UndoOutcome, error) {
	var u UndoOutcome
	err := a.do(ctx, http.MethodPost, "/api/_import/undo", map[string]string{"import": importID}, &u)
	return u, err
}

func (a *App) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.base+path, body)
	if err != nil {
		return &AppError{Message: "The app's address could not be read."}
	}
	req.Header.Set(TicketHeader, kit.ImportTicket(a.secret, a.slug, a.now().Add(kit.ImportTicketLife)))
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "rak-import")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := a.hc.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &AppError{Message: "The app did not answer."}
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return &AppError{Message: "The app's answer could not be read."}
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		var e struct {
			Error string `json:"error"`
			Code  string `json:"code"`
		}
		_ = json.Unmarshal(data, &e)
		return &AppError{Status: resp.StatusCode, Code: e.Code, Message: e.Error}
	}
	if err := json.Unmarshal(data, out); err != nil {
		return &AppError{Status: resp.StatusCode, Code: "unreadable", Message: "The app's answer was not what RAK expects."}
	}
	return nil
}

// appOf is a project's app, or why there is none to import into.
func appOf(p store.Project, secret []byte, hc *http.Client, url func(string) string, now func() time.Time) (*App, error) {
	if why := CannotImport(p); why != "" {
		return nil, errors.New(why)
	}
	base := p.LiveURL
	if url != nil {
		base = url(base)
	}
	return NewApp(base, p.Slug, secret, hc, now), nil
}

// CannotImport is why records cannot be brought into the project's app, ""
// where they can: its app must be live on rak-engine.
func CannotImport(p store.Project) string {
	switch {
	case p.LiveURL == "":
		return "Your app is not live yet: records can be brought into it once it is."
	case p.Backend != store.BackendEngine:
		return "Your app keeps its data in a way RAK cannot import into yet. Write to RAK's support, and we will bring your records across."
	}
	return ""
}

// EncodeTable is a table as it is kept (gzipped JSON).
func EncodeTable(t Table) ([]byte, error) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if err := json.NewEncoder(zw).Encode(t); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// DecodeTable is a table kept by EncodeTable.
func DecodeTable(b []byte) (Table, error) {
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return Table{}, err
	}
	defer zr.Close()
	var t Table
	if err := json.NewDecoder(io.LimitReader(zr, 1<<30)).Decode(&t); err != nil {
		return Table{}, err
	}
	return t, nil
}

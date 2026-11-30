package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/og-inframan/rak/engine/core"
	"github.com/og-inframan/rak/engine/kit"
)

// RAK's data import: a customer's records from the app this one replaces,
// sent by RAK's api, never by a person using the app. Every route takes
// only a request carrying an import ticket RAK made for this app, which RAK
// Kit vouches for (kit.VerifyImport): 401 without one, 403 for one refused.
//
//	GET  /api/_import/schema   the collections as an import fills them
//	POST /api/_import/rows     a batch of one collection's rows
//	POST /api/_import/undo     {"import"}: the import taken back
//
// A batch is {"import", "collection", "key", "refs", "rows": [{"n",
// "source", "values", "person"}]} (core.ImportBatch), answered
// {"made", "changed", "users_made", "errors": [{"n", "source", "field",
// "error"}]}.

// importBackend is what the import routes ask of the engine.
type importBackend interface {
	ImportSchema() core.ImportSchema
	ImportRows(ctx context.Context, b core.ImportBatch, people core.People) (core.ImportResult, error)
	UndoImport(ctx context.Context, importID string) (core.UndoResult, error)
}

func (b engineBackend) ImportSchema() core.ImportSchema { return b.e.ImportSchema() }
func (b engineBackend) ImportRows(ctx context.Context, batch core.ImportBatch, people core.People) (core.ImportResult, error) {
	return b.e.ImportRows(ctx, batch, people)
}
func (b engineBackend) UndoImport(ctx context.Context, importID string) (core.UndoResult, error) {
	return b.e.UndoImport(ctx, importID)
}

// undoTimeout is the most an undo may take: it deletes every row an import
// made, in one transaction.
const undoTimeout = 5 * time.Minute

func (s *server) importRoutes(app *fiber.App) {
	app.Get("/api/_import/schema", s.importing(requestTimeout, func(c fiber.Ctx, _ context.Context, ib importBackend) error {
		return s.json(c, fiber.StatusOK, ib.ImportSchema())
	}))
	app.Post("/api/_import/rows", s.importing(requestTimeout, s.importRows))
	app.Post("/api/_import/undo", s.importing(undoTimeout, s.undoImport))
}

// importing serves h to RAK's import alone, once the engine has booted.
func (s *server) importing(timeout time.Duration, h func(c fiber.Ctx, ctx context.Context, ib importBackend) error) fiber.Handler {
	return func(c fiber.Ctx) error {
		e := s.engine()
		if e == nil {
			return starting()
		}
		ib, ok := e.(importBackend)
		if !ok {
			return core.Refuse(fiber.StatusNotImplemented, "not_built", "This engine takes no imports.")
		}
		ticket := c.Get(kit.ImportTicketHeader)
		if ticket == "" {
			return core.Refuse(fiber.StatusUnauthorized, core.CodeForbidden, "Only RAK brings records into an app.")
		}
		ctx, cancel := context.WithTimeout(c.Context(), timeout)
		defer cancel()
		switch err := s.kit.VerifyImport(ctx, ticket); {
		case errors.Is(err, kit.ErrNoImports):
			return core.Refuse(fiber.StatusNotImplemented, "not_built", "This app is not set up with RAK Kit, so it takes no imports.")
		case errors.Is(err, kit.ErrImportRefused):
			return core.Refuse(fiber.StatusForbidden, core.CodeForbidden, "That import is not RAK's for this app, or it has expired.")
		case err != nil:
			s.log.Warn("api: RAK Kit could not vouch for an import", "error", err)
			return core.Refuse(fiber.StatusServiceUnavailable, "unavailable", "RAK Kit did not answer. Try again in a minute.")
		}
		return h(c, ctx, ib)
	}
}

// importRequest is a batch as it is sent.
type importRequest struct {
	Import     string            `json:"import"`
	Collection string            `json:"collection"`
	Key        string            `json:"key"`
	Refs       map[string]string `json:"refs"`
	Rows       []struct {
		N      int                `json:"n"`
		Source string             `json:"source"`
		Values map[string]any     `json:"values"`
		Person *core.ImportPerson `json:"person"`
	} `json:"rows"`
}

// POST /api/_import/rows
func (s *server) importRows(c fiber.Ctx, ctx context.Context, ib importBackend) error {
	var in importRequest
	d := json.NewDecoder(bytes.NewReader(c.Body()))
	d.UseNumber()
	if err := d.Decode(&in); err != nil {
		return core.Refuse(fiber.StatusBadRequest, core.CodeInvalid, "The batch could not be read as JSON.")
	}
	b := core.ImportBatch{Import: in.Import, Collection: in.Collection, Key: in.Key, Refs: in.Refs}
	for _, r := range in.Rows {
		b.Rows = append(b.Rows, core.ImportRow{N: r.N, Source: r.Source, Values: core.Record(r.Values), Person: r.Person})
	}
	res, err := ib.ImportRows(ctx, b, kitPeople{s.kit})
	if err != nil {
		return err
	}
	return s.json(c, fiber.StatusOK, res)
}

// POST /api/_import/undo
func (s *server) undoImport(c fiber.Ctx, ctx context.Context, ib importBackend) error {
	var in struct {
		Import string `json:"import"`
	}
	if err := json.Unmarshal(c.Body(), &in); err != nil {
		return core.Refuse(fiber.StatusBadRequest, core.CodeInvalid, "The request could not be read as JSON.")
	}
	res, err := ib.UndoImport(ctx, in.Import)
	if err != nil {
		return err
	}
	return s.json(c, fiber.StatusOK, res)
}

// kitPeople is RAK Kit's users, as an import finds and makes them.
type kitPeople struct{ k *kit.Kit }

func (p kitPeople) ImportUser(ctx context.Context, name, email, phone string) (string, bool, error) {
	u, made, err := p.k.ImportUser(ctx, name, email, phone)
	return u.ID, made, err
}

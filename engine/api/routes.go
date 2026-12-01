package api

import (
	"context"
	"mime"
	"net/url"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/og-inframan/rak/engine/core"
)

// param is a path segment, unescaped.
func param(c fiber.Ctx, name string) string {
	v := c.Params(name)
	if un, err := url.PathUnescape(v); err == nil {
		return un
	}
	return v
}

// GET /api/_schema: the app as this person may use it, and whether the
// app has an admin PIN set (never the PIN).
func (s *server) schema(c fiber.Ctx, _ context.Context, e backend, me core.Me) error {
	doc := e.Schema(me)
	doc.Auth.PIN = s.opt.PIN.Set()
	if doc.Auth.SignIn == nil {
		doc.Auth.SignIn = []string{}
	}
	return s.json(c, fiber.StatusOK, doc)
}

// meAnswer is GET /api/me: the person as the app sees them.
type meAnswer struct {
	SignedIn bool              `json:"signed_in"`
	User     *userAnswer       `json:"user"`
	Name     string            `json:"name"`
	Roles    []string          `json:"roles"`
	Scope    map[string]string `json:"scope"`
	Profile  string            `json:"profile,omitempty"`
	// PIN says the admin PIN opened the request (it is the staff's).
	PIN bool `json:"pin,omitempty"`
	// Staff says the person keeps the app: one of their roles is a staff
	// role (core.StaffOf).
	Staff bool `json:"staff"`
}

type userAnswer struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
	Phone string `json:"phone"`
}

// GET /api/me: roles, scope, profile.
func (s *server) me(c fiber.Ctx, _ context.Context, e backend, me core.Me) error {
	a := meAnswer{
		SignedIn: me.User.ID != "",
		Name:     me.User.Name,
		Roles:    me.Roles,
		Scope:    me.Scope,
		Profile:  me.Profile,
		PIN:      c.Get("X-Admin-PIN") != "",
		Staff:    e.Spec() != nil && core.StaffOf(e.Spec(), me),
	}
	if a.Roles == nil {
		a.Roles = []string{}
	}
	if a.Scope == nil {
		a.Scope = map[string]string{}
	}
	if a.SignedIn {
		a.User = &userAnswer{ID: me.User.ID, Name: me.User.Name, Email: me.User.Email, Phone: me.User.Phone}
	}
	return s.json(c, fiber.StatusOK, a)
}

// GET /api/c/:coll
func (s *server) list(c fiber.Ctx, ctx context.Context, e backend, me core.Me) error {
	coll := param(c, "coll")
	q, err := listQuery(e, coll, c.Queries())
	if err != nil {
		return err
	}
	page, err := e.List(ctx, me, coll, q)
	if err != nil {
		return err
	}
	if page.Items == nil {
		page.Items = []core.Record{}
	}
	return s.json(c, fiber.StatusOK, page)
}

// POST /api/c/:coll: 201.
func (s *server) create(c fiber.Ctx, ctx context.Context, e backend, me core.Me) error {
	in, err := readBody(c)
	if err != nil {
		return err
	}
	rec, err := e.Create(ctx, me, param(c, "coll"), in)
	if err != nil {
		return err
	}
	return s.json(c, fiber.StatusCreated, rec)
}

// GET /api/c/:coll/:id (an id, a key, or a grant's by)
func (s *server) get(c fiber.Ctx, ctx context.Context, e backend, me core.Me) error {
	rec, err := e.Get(ctx, me, param(c, "coll"), param(c, "id"))
	if err != nil {
		return err
	}
	return s.json(c, fiber.StatusOK, rec)
}

// PATCH /api/c/:coll/:id
func (s *server) update(c fiber.Ctx, ctx context.Context, e backend, me core.Me) error {
	in, err := readBody(c)
	if err != nil {
		return err
	}
	rec, err := e.Update(ctx, me, param(c, "coll"), param(c, "id"), in)
	if err != nil {
		return err
	}
	return s.json(c, fiber.StatusOK, rec)
}

// DELETE /api/c/:coll/:id: 204.
func (s *server) delete(c fiber.Ctx, ctx context.Context, e backend, me core.Me) error {
	if err := e.Delete(ctx, me, param(c, "coll"), param(c, "id")); err != nil {
		return err
	}
	c.Set(fiber.HeaderCacheControl, "no-store")
	return c.SendStatus(fiber.StatusNoContent)
}

// POST /api/c/:coll/checkout: 201.
func (s *server) checkout(c fiber.Ctx, ctx context.Context, e backend, me core.Me) error {
	in, err := readBody(c)
	if err != nil {
		return err
	}
	rec, err := e.Checkout(ctx, me, param(c, "coll"), in)
	if err != nil {
		return err
	}
	return s.json(c, fiber.StatusCreated, rec)
}

// POST /api/c/:coll/:id/flows/:flow/:transition
func (s *server) transition(c fiber.Ctx, ctx context.Context, e backend, me core.Me) error {
	in, err := readBody(c)
	if err != nil {
		return err
	}
	rec, err := e.Transition(ctx, me, param(c, "coll"), param(c, "id"), param(c, "flow"), param(c, "transition"), in)
	if err != nil {
		return err
	}
	return s.json(c, fiber.StatusOK, rec)
}

// POST /api/c/:coll/:id/actions/:action
func (s *server) action(c fiber.Ctx, ctx context.Context, e backend, me core.Me) error {
	in, err := readBody(c)
	if err != nil {
		return err
	}
	rec, err := e.Action(ctx, me, param(c, "coll"), param(c, "id"), param(c, "action"), in)
	if err != nil {
		return err
	}
	return s.json(c, fiber.StatusOK, rec)
}

// GET /api/views/:name
func (s *server) view(c fiber.Ctx, ctx context.Context, e backend, me core.Me) error {
	v, err := e.View(ctx, me, param(c, "name"))
	if err != nil {
		return err
	}
	if v == nil {
		v = map[string][]core.Record{}
	}
	return s.json(c, fiber.StatusOK, v)
}

// GET /api/reports/:name: the query's values as its input.
func (s *server) report(c fiber.Ctx, ctx context.Context, e backend, me core.Me) error {
	r, err := e.Report(ctx, me, param(c, "name"), queryInput(c.Queries()))
	if err != nil {
		return err
	}
	if r == nil {
		r = core.Record{}
	}
	return s.json(c, fiber.StatusOK, r)
}

// GET /api/exports/:name: ?from=&to= and the rest as its input; a download.
func (s *server) export(c fiber.Ctx, ctx context.Context, e backend, me core.Me) error {
	x, err := e.Export(ctx, me, param(c, "name"), queryInput(c.Queries()))
	if err != nil {
		return err
	}
	ctype := x.ContentType
	if ctype == "" {
		ctype = "text/csv; charset=utf-8"
	}
	c.Set(fiber.HeaderContentType, ctype)
	c.Set(fiber.HeaderCacheControl, "no-store")
	if name := fileName(x.File); name != "" {
		c.Set(fiber.HeaderContentDisposition, mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	}
	return c.Status(fiber.StatusOK).Send(x.Body)
}

// fileName is a download's name with no path and nothing a header cannot
// hold.
func fileName(s string) string {
	if i := strings.LastIndexAny(s, `/\`); i >= 0 {
		s = s[i+1:]
	}
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == '"' {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
}

// timersIn is POST /api/_timers's body.
type timersIn struct {
	AdvanceMinutes float64 `json:"advance_minutes"`
	At             string  `json:"at"`
}

// POST /api/_timers (ENGINE_TEST_TIMERS=1 only): the timers run as at now
// plus advance_minutes (or at "at", RFC 3339); {"ran", "at"}.
func (s *server) timers(c fiber.Ctx, ctx context.Context, e backend, me core.Me) error {
	var in timersIn
	if err := readInto(c, &in); err != nil {
		return err
	}
	now := e.Now
	if s.opt.Clock != nil {
		now = s.opt.Clock
	}
	at := now().Add(time.Duration(in.AdvanceMinutes * float64(time.Minute)))
	if in.At != "" {
		t, err := time.Parse(time.RFC3339, in.At)
		if err != nil {
			return core.Refuse(fiber.StatusBadRequest, core.CodeInvalid, "at is not a time as RFC 3339 writes one (2026-11-28T10:00:00Z).")
		}
		at = t
	}
	n, err := e.RunTimers(ctx, at)
	if err != nil {
		return err
	}
	return s.json(c, fiber.StatusOK, fiber.Map{"ran": n, "at": at.UTC().Format(time.RFC3339)})
}

// uploadTicket is POST /api/uploads/ticket: RAK Kit's ticket for one
// photo, for a person the app.yaml's uploads.by names (the PIN's staff
// included).
func (s *server) uploadTicket(c fiber.Ctx) error {
	e := s.engine()
	if e == nil {
		return starting()
	}
	if err := s.checkSite(c); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(c.Context(), requestTimeout)
	defer cancel()
	me, pinned, err := s.person(c, ctx, e)
	if err != nil {
		return err
	}
	if !mayUpload(e, me) {
		if me.User.ID == "" && !pinned {
			return core.Refuse(fiber.StatusUnauthorized, "signed_out", "Sign in to upload images.")
		}
		return core.Refuse(fiber.StatusForbidden, core.CodeForbidden, "You can't upload images here.")
	}
	return s.ticket(c)
}

// mayUpload is whether me has a role uploads.by names.
func mayUpload(e backend, me core.Me) bool {
	app := e.Spec()
	if app == nil {
		return false
	}
	for _, r := range app.Uploads.By {
		if me.Has(r) {
			return true
		}
	}
	return false
}

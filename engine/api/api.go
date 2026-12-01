// Package api is the engine over HTTP: Fiber v3 routes over core, RAK
// Kit's sign-in and uploads, the auto-admin and the app's own frontend.
// Owner: the api agent. The routes are the contract in engine/README.md;
// the admin, the typed client and the conformance suite are written to it.
//
// # Answers
//
// Every /api answer is JSON and never cached. A refusal is
// {"error": the sentence, "code", "field"} with core's status (a
// *core.Refusal as it is); anything else that goes wrong is a 500 whose
// sentence says nothing of what went wrong inside, logged in full. Before
// the engine has booted (Options.Engine answering nil) every route that
// needs it is 503 {"code": "starting"}; /api/health, /healthz, RAK Kit's
// sign-in routes and the pages answer at once.
//
// # Requests
//
// A JSON body is at most Options.BodyLimit (1 MiB) and one JSON object;
// its numbers reach core as int64 where they are whole and float64
// otherwise. Path segments are unescaped. A list's query is
// ?filter=&q=&sort=a,-b&limit=&after= and ?<field>=<value>, the value
// read as its field's type (an int, money, a bool; "" an empty number).
// A report's and an export's query values are its input, as strings ("" is
// left out, so input.shop is null).
//
// A POST, PATCH, PUT or DELETE a browser says came from another site is
// refused (403) before anything else, as RAK Kit's routes refuse it: the
// session cookie goes with it.
//
// # Who is asking
//
// RAK Kit's session cookie names the person; with Options.TestAuth the
// header X-Test-User ({"email", "phone", "name"}) does instead. The header
// X-Admin-PIN with the app's admin PIN (auth.admin_pin) makes the request
// the staff's: it has every role whose `from` is staff, as the template's
// admin PIN opens the admin as owner. A wrong PIN is 401 (wrong_pin), ten
// from one visitor in 15 minutes 429 (too_many).
package api

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/adaptor"
	"github.com/gofiber/fiber/v3/middleware/recover"

	"github.com/og-inframan/rak/engine/core"
	"github.com/og-inframan/rak/engine/kit"
)

// ErrNotBuilt is what the skeleton answered.
var ErrNotBuilt = errors.New("api: not built yet")

// Options are the server's settings.
type Options struct {
	FrontendDir string // the app's built frontend, served at /
	TestAuth    bool   // ENGINE_TEST_AUTH=1: X-Test-User signs a request in (conformance only)
	TestTimers  bool   // ENGINE_TEST_TIMERS=1: POST /api/_timers runs the timers as at a later time
	// LocalSignIn is ENGINE_LOCAL_SIGNIN=1: /api/_local/signin signs in the
	// named test people (local.go), on loopback alone.
	LocalSignIn bool

	// The rest are the api agent's, added to the contract.

	// Engine is the engine once it has booted, where New is given none: nil
	// while it starts, which /api answers 503 "starting". The binary listens
	// first and boots the engine behind it.
	Engine func() *core.Engine
	// Boot is how the boot stands while Engine answers nil: /api/health
	// says "failed" and why once it has stopped for good. Nil, a boot not
	// done is "starting".
	Boot func() BootState
	// Kit is RAK Kit: sign-in, sessions and upload tickets. Nil, the routes
	// answer that they are not set up and no one is signed in.
	Kit *kit.Kit
	// PIN is the admin PIN (the variable auth.admin_pin names); nil or unset
	// is none.
	PIN *kit.PIN
	// AdminFS is the auto-admin's build, served at /admin; nil serves
	// PlaceholderAdmin.
	AdminFS fs.FS
	// BodyLimit is the largest request body; 1 MiB where 0.
	BodyLimit int
	// RAKOrigin may frame the pages (RAK's live view shows the app as it is
	// built); none where "".
	RAKOrigin string
	// Payments says the app takes payment online (its Razorpay keys were
	// given): the pages may load Razorpay's Checkout. Added additively.
	Payments bool
	// Clock is /api/_timers' now (the engine's clock where nil).
	Clock func() time.Time
	// Log is where the server logs (slog.Default where nil).
	Log *slog.Logger
}

// BootState is how the engine's boot stands before it has booted.
type BootState struct {
	// Failed says the boot has stopped and will not try again: the app.yaml,
	// or the rows already there, refuse it (the tables cannot be made to
	// match the app, a seed row is refused). Only a new release mends it.
	Failed bool
	// Error is why, in the engine's words, for a boot that failed: it names
	// the app's own collections and fields, never the database's address
	// or its user. "" while the boot is still trying.
	Error string
}

// maxBootError is the most of a failed boot's error /api/health says.
const maxBootError = 4000

// DefaultBodyLimit is a JSON body's most.
const DefaultBodyLimit = 1 << 20

// requestTimeout is the most a request's work in core may take.
const requestTimeout = 30 * time.Second

// server is what the handlers share.
type server struct {
	opt     Options
	backend func() backend // the engine, nil while it starts
	log     *slog.Logger
	kit     *kit.Kit
	cop     *http.CrossOriginProtection
	front   *site
	admin   *site
	auth    fiber.Handler // the kit's sign-in routes
	ticket  fiber.Handler // the kit's upload ticket
	csp     string
}

// New is the app's server.
func New(e *core.Engine, opt Options) (*fiber.App, error) {
	switch {
	case e != nil:
		b := engineBackend{e}
		return newServer(func() backend { return b }, opt)
	case opt.Engine != nil:
		get := opt.Engine
		return newServer(func() backend {
			if e := get(); e != nil {
				return engineBackend{e}
			}
			return nil
		}, opt)
	}
	return nil, errors.New("api: no engine: give New one, or Options.Engine")
}

// newServer is the server over get's backend.
func newServer(get func() backend, opt Options) (*fiber.App, error) {
	if opt.Log == nil {
		opt.Log = slog.Default()
	}
	if opt.BodyLimit <= 0 {
		opt.BodyLimit = DefaultBodyLimit
	}
	if opt.Kit == nil {
		opt.Kit = kit.New(kit.NewMemStore(), kit.Config{Logger: opt.Log})
	}
	s := &server{
		opt:     opt,
		backend: get,
		log:     opt.Log,
		kit:     opt.Kit,
		cop:     kit.NewCrossOrigin(opt.Kit.PublicURL()),
		csp:     policyWith(opt.Kit.URL(), opt.RAKOrigin, opt.Payments),
	}
	front, err := frontendFS(opt.FrontendDir)
	if err != nil {
		return nil, err
	}
	none := "This app has no frontend: the engine serves its API alone."
	if opt.FrontendDir != "" {
		none = "This server was given no built frontend at " + opt.FrontendDir + " (no index.html there)."
	}
	s.front = newSite(front, none)
	adminFS := opt.AdminFS
	if adminFS == nil {
		adminFS = PlaceholderAdmin()
	}
	s.admin = newSite(adminFS, "This engine was built without its admin.")
	s.auth = adaptor.HTTPHandler(opt.Kit.Handler())
	s.ticket = adaptor.HTTPHandler(opt.Kit.TicketHandler())

	app := fiber.New(fiber.Config{
		AppName:      "rak-engine",
		BodyLimit:    opt.BodyLimit,
		ErrorHandler: s.errorHandler,
		Immutable:    true,
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 60 * time.Second,
		IdleTimeout:  2 * time.Minute,
	})
	app.Use(recover.New())
	app.Use(s.headers)
	s.routes(app)
	return app, nil
}

// engine is the engine, nil while it starts.
func (s *server) engine() backend { return s.backend() }

func (s *server) routes(app *fiber.App) {
	app.Get("/healthz", s.healthz)
	app.Get("/api/health", s.health)

	// RAK Kit's sign-in, its own routes and checks, as every RAK app has them.
	app.All("/api/auth/*", s.auth)
	app.Post("/api/uploads/ticket", s.uploadTicket)
	// The template's admin pages ask here (with the PIN in its header).
	app.Post("/api/admin/uploads/ticket", s.uploadTicket)

	app.Get("/api/_schema", s.with(s.schema))
	app.Get("/api/me", s.with(s.me))

	app.Get("/api/c/:coll", s.with(s.list))
	app.Post("/api/c/:coll/checkout", s.with(s.checkout))
	app.Post("/api/c/:coll", s.with(s.create))
	app.Get("/api/c/:coll/:id", s.with(s.get))
	app.Patch("/api/c/:coll/:id", s.with(s.update))
	app.Delete("/api/c/:coll/:id", s.with(s.delete))
	app.Post("/api/c/:coll/:id/flows/:flow/:transition", s.with(s.transition))
	app.Post("/api/c/:coll/:id/actions/:action", s.with(s.action))

	app.Get("/api/views/:name", s.with(s.view))
	app.Get("/api/reports/:name", s.with(s.report))
	app.Get("/api/exports/:name", s.with(s.export))

	s.paymentsRoutes(app)

	if s.opt.TestTimers {
		app.Post("/api/_timers", s.with(s.timers))
	}
	if s.opt.LocalSignIn {
		app.Get("/api/_local/signin", s.localSignIn)
		app.Post("/api/_local/signin", s.localSignIn)
	}
	// RAK's data import: RAK's api alone, with a ticket RAK Kit vouches for.
	s.importRoutes(app)

	// Every other /api path is the API's own 404, never the frontend's page.
	app.All("/api", s.nothing)
	app.All("/api/*", s.nothing)

	app.All("/admin", func(c fiber.Ctx) error { return s.admin.serve(c, "") })
	app.All("/admin/*", func(c fiber.Ctx) error { return s.admin.serve(c, c.Params("*")) })
	app.All("/*", func(c fiber.Ctx) error { return s.front.serve(c, c.Params("*")) })
}

// headers puts the pages' security headers on every answer, as RAK apps do.
func (s *server) headers(c fiber.Ctx) error {
	c.Set("X-Content-Type-Options", "nosniff")
	c.Set("Referrer-Policy", "strict-origin-when-cross-origin")
	c.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
	c.Set("Content-Security-Policy", s.csp)
	return c.Next()
}

// healthz is the platform's check: the server is up. It never asks the
// database.
func (s *server) healthz(c fiber.Ctx) error {
	c.Set(fiber.HeaderContentType, "text/plain; charset=utf-8")
	c.Set(fiber.HeaderCacheControl, "no-store")
	return c.SendString("ok")
}

// health answers 200 whether or not the engine has booted (a release waits
// for it, and the database may still be starting), saying how it stands:
// "ready", "starting" while the boot tries, or "failed" with its "error"
// once the boot has stopped for good (RAK fails the release then, and gives
// its builder the error).
func (s *server) health(c fiber.Ctx) error {
	state := "starting"
	app, why := "", ""
	if e := s.engine(); e != nil {
		state = "ready"
		if a := e.Spec(); a != nil {
			app = a.Name
		}
	} else if s.opt.Boot != nil {
		if b := s.opt.Boot(); b.Failed {
			state, why = "failed", b.Error
		}
	}
	body := fiber.Map{"status": "ok", "database": state}
	if app != "" {
		body["app"] = app
	}
	if why != "" {
		if r := []rune(why); len(r) > maxBootError {
			why = string(r[:maxBootError]) + "…"
		}
		body["error"] = why
	}
	return s.json(c, fiber.StatusOK, body)
}

// nothing is the API's 404.
func (s *server) nothing(c fiber.Ctx) error {
	return core.Refuse(fiber.StatusNotFound, core.CodeNotFound, "There is nothing at "+c.Path()+".")
}

// handler is a route of the engine's: the engine, and the person asking.
type handler func(c fiber.Ctx, ctx context.Context, e backend, me core.Me) error

// with serves h once the engine has booted, the site checked and the
// person known.
func (s *server) with(h handler) fiber.Handler {
	return func(c fiber.Ctx) error {
		e := s.engine()
		if e == nil {
			return starting()
		}
		if err := s.checkSite(c); err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(c.Context(), requestTimeout)
		defer cancel()
		me, _, err := s.person(c, ctx, e)
		if err != nil {
			return err
		}
		return h(c, ctx, e, me)
	}
}

func starting() error {
	return core.Refuse(fiber.StatusServiceUnavailable, core.CodeStarting, "The app is starting. Try again in a moment.")
}

// checkSite refuses a write a browser says came from another site (net/http's
// CrossOriginProtection, APP_PUBLIC_URL trusted).
func (s *server) checkSite(c fiber.Ctx) error {
	switch c.Method() {
	case fiber.MethodGet, fiber.MethodHead, fiber.MethodOptions:
		return nil
	}
	r := &http.Request{Method: c.Method(), Host: string(c.Request().Header.Host()), Header: http.Header{}}
	if v := c.Get("Sec-Fetch-Site"); v != "" {
		r.Header.Set("Sec-Fetch-Site", v)
	}
	if v := c.Get(fiber.HeaderOrigin); v != "" {
		r.Header.Set("Origin", v)
	}
	if s.cop.Check(r) != nil {
		return core.Refuse(fiber.StatusForbidden, core.CodeForbidden, "This request came from another site, so it was refused.")
	}
	return nil
}

// json answers v with status, never cached.
func (s *server) json(c fiber.Ctx, status int, v any) error {
	c.Set(fiber.HeaderCacheControl, "no-store")
	return c.Status(status).JSON(v)
}

// errorHandler answers what a route returned that is not a success.
func (s *server) errorHandler(c fiber.Ctx, err error) error {
	var r *core.Refusal
	if errors.As(err, &r) {
		status := r.Status
		if status < 400 || status > 599 {
			status = fiber.StatusBadRequest
		}
		code := r.Code
		if code == "" {
			code = codeOf(status)
		}
		return s.json(c, status, refusalBody{Error: r.Message, Code: code, Field: r.Field})
	}
	var fe *fiber.Error
	if errors.As(err, &fe) {
		msg := fe.Message
		switch fe.Code {
		case fiber.StatusNotFound:
			msg = "There is nothing at " + c.Path() + "."
		case fiber.StatusMethodNotAllowed:
			msg = "This address does not take a " + c.Method() + "."
		case fiber.StatusRequestEntityTooLarge:
			msg = "The request is too large."
		case fiber.StatusRequestTimeout:
			msg = "The request took too long."
		}
		if fe.Code >= 500 {
			s.log.Error("api: a request failed", "method", c.Method(), "path", c.Path(), "error", err)
			msg = internalSentence
		}
		return s.json(c, fe.Code, refusalBody{Error: msg, Code: codeOf(fe.Code)})
	}
	if errors.Is(err, context.DeadlineExceeded) {
		s.log.Error("api: a request took too long", "method", c.Method(), "path", c.Path(), "error", err)
		return s.json(c, fiber.StatusServiceUnavailable, refusalBody{Error: "This took too long. Try again in a minute.", Code: "unavailable"})
	}
	s.log.Error("api: a request failed", "method", c.Method(), "path", c.Path(), "error", err)
	return s.json(c, fiber.StatusInternalServerError, refusalBody{Error: internalSentence, Code: "internal"})
}

// internalSentence is a 500's: nothing of what went wrong inside.
const internalSentence = "Something went wrong on our side. Try again in a minute."

// refusalBody is a refusal's JSON.
type refusalBody struct {
	Error string `json:"error"`
	Code  string `json:"code"`
	Field string `json:"field,omitempty"`
}

// codeOf is the code of a status where a refusal gave none.
func codeOf(status int) string {
	switch status {
	case fiber.StatusBadRequest, fiber.StatusRequestEntityTooLarge, fiber.StatusUnprocessableEntity:
		return core.CodeInvalid
	case fiber.StatusUnauthorized, fiber.StatusForbidden, fiber.StatusMethodNotAllowed:
		return core.CodeForbidden
	case fiber.StatusNotFound:
		return core.CodeNotFound
	case fiber.StatusConflict:
		return core.CodeConflict
	case fiber.StatusServiceUnavailable:
		return core.CodeStarting
	case fiber.StatusNotImplemented:
		return "not_built"
	case fiber.StatusTooManyRequests:
		return "too_many"
	}
	if status >= 500 {
		return "internal"
	}
	return core.CodeInvalid
}

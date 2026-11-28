// Package api is the engine over HTTP: Fiber v3 routes over core, RAK
// Kit's sign-in and uploads, the auto-admin and the app's own frontend.
// Owner: the api agent. The routes are the contract in engine/README.md;
// the admin, the typed client and the conformance suite are written to it.
package api

import (
	"errors"

	"github.com/gofiber/fiber/v3"

	"github.com/og-inframan/rak/engine/core"
)

// ErrNotBuilt is what the skeleton answers.
var ErrNotBuilt = errors.New("api: not built yet")

// Options are the server's settings.
type Options struct {
	FrontendDir string // the app's built frontend, served at /
	TestAuth    bool   // ENGINE_TEST_AUTH=1: X-Test-User signs a request in (conformance only)
	TestTimers  bool   // ENGINE_TEST_TIMERS=1: POST /api/_timers runs the timers as at a later time
}

// New is the app's server.
func New(e *core.Engine, opt Options) (*fiber.App, error) { return nil, ErrNotBuilt }

package api

import (
	"net"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/og-inframan/rak/engine/core"
	"github.com/og-inframan/rak/engine/kit"
)

// Test sign-in, for an engine run locally (Options.LocalSignIn,
// ENGINE_LOCAL_SIGNIN=1): real sign-in is a phone's code or Google's,
// through RAK Kit, which a builder's or a checker's run cannot do, so an
// engine the template's .rak/engine.sh runs on the run's own loopback signs
// in named test people instead:
//
//	GET|POST /api/_local/signin?persona=customer   → 200 {"persona", "name", "phone", "token", "cookie", "staff"}
//	GET /api/_local/signin?persona=owner&next=/admin → 303 to next, signed in (for a browser)
//
// Each is a session of RAK Kit's, as a phone's sign-in makes, set as its
// cookie: the app's pages and its API take it as a real one. The owner is
// the app's staff (serve gives ADMIN_STAFF its phone where it names no one).
//
// It is never an app people use: serve refuses ENGINE_LOCAL_SIGNIN unless
// it listens on loopback alone, and an app given RAK Kit's key (a released
// one) is refused it; and each request is refused that did not come from
// this machine's own loopback, or came through a proxy.

// Persona is a named test person of the local sign-in.
type Persona struct {
	Key   string `json:"persona"`
	Name  string `json:"name"`
	Phone string `json:"phone"`
	// Owner is the app's owner, the staff.
	Owner bool `json:"owner,omitempty"`
}

// Personas are the test people a local engine signs in. Their numbers are
// never sent a code: no sign-in of theirs reaches RAK Kit.
var Personas = []Persona{
	{Key: "customer", Name: "Test Customer", Phone: "+919000000001"},
	{Key: "customer2", Name: "Second Test Customer", Phone: "+919000000005"},
	{Key: "delivery", Name: "Test Delivery Partner", Phone: "+919000000002"},
	{Key: "shopkeeper", Name: "Test Shopkeeper", Phone: "+919000000003"},
	{Key: "owner", Name: "Test Owner", Phone: "+919000000004", Owner: true},
}

// OwnerStaff is ADMIN_STAFF naming the owner persona, as its owner.
func OwnerStaff() string {
	for _, p := range Personas {
		if p.Owner {
			return p.Phone + " (owner)"
		}
	}
	return ""
}

// personaOf is the persona key names.
func personaOf(key string) (Persona, bool) {
	key = strings.ToLower(strings.TrimSpace(key))
	for _, p := range Personas {
		if p.Key == key {
			return p, true
		}
	}
	return Persona{}, false
}

// personaKeys are the personas' keys, for a refusal.
func personaKeys() string {
	keys := make([]string, len(Personas))
	for i, p := range Personas {
		keys[i] = p.Key
	}
	return strings.Join(keys, ", ")
}

// fromLoopback says a request came from this machine's own loopback, with
// no proxy in front of it.
func fromLoopback(c fiber.Ctx) bool {
	if len(c.Request().Header.PeekAll(fiber.HeaderXForwardedFor)) > 0 || c.Get("Forwarded") != "" {
		return false
	}
	ip := c.RequestCtx().RemoteIP()
	return ip != nil && ip.IsLoopback()
}

// LoopbackHost says host is a loopback address or localhost: what an engine
// with its test sign-in on may listen on.
func LoopbackHost(host string) bool {
	host = strings.Trim(strings.TrimSpace(host), "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// localSignIn answers /api/_local/signin.
func (s *server) localSignIn(c fiber.Ctx) error {
	if !fromLoopback(c) {
		// As if there were no such route: nothing to probe from outside.
		return s.nothing(c)
	}
	if s.kit == nil {
		return core.Refuse(fiber.StatusServiceUnavailable, core.CodeStarting, "Sign-in is not set up in this engine.")
	}
	key := c.Query("persona")
	if key == "" && c.Method() == fiber.MethodPost {
		var in struct {
			Persona string `json:"persona"`
		}
		_ = c.Bind().Body(&in)
		key = in.Persona
	}
	p, ok := personaOf(key)
	if !ok {
		return core.Refuse(fiber.StatusBadRequest, core.CodeInvalid,
			"Name a test person as persona: one of "+personaKeys()+".")
	}
	u, token, expires, err := s.kit.LocalSession(c.Context(), p.Name, p.Phone)
	if err != nil {
		s.log.Warn("api: a local test sign-in could not be made", "error", err)
		return core.Refuse(fiber.StatusServiceUnavailable, core.CodeStarting,
			"The test sign-in could not be made just now. Try again in a moment.")
	}
	c.Cookie(&fiber.Cookie{
		Name: kit.SessionCookie, Value: token, Path: "/", Expires: expires,
		MaxAge: int(time.Until(expires) / time.Second), HTTPOnly: true, Secure: true, SameSite: fiber.CookieSameSiteLaxMode,
	})
	c.Set(fiber.HeaderCacheControl, "no-store")
	if next := c.Query("next"); c.Method() == fiber.MethodGet && next != "" {
		if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.ContainsAny(next, "\\\r\n") {
			return core.Refuse(fiber.StatusBadRequest, core.CodeInvalid, "next is a path of this app, such as /admin.")
		}
		return c.Redirect().Status(fiber.StatusSeeOther).To(next)
	}
	return c.JSON(map[string]any{
		"persona": p.Key, "name": p.Name, "phone": p.Phone, "user_id": u.ID,
		"token": token, "cookie": kit.SessionCookie + "=" + token, "staff": p.Owner,
	})
}

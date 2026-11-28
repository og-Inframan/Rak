package api

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/og-inframan/rak/engine/core"
	"github.com/og-inframan/rak/engine/kit"
	"github.com/og-inframan/rak/engine/spec"
)

// TestUserHeader names a test's person (Options.TestAuth only).
const TestUserHeader = "X-Test-User"

// How a request came to be someone's.
const (
	viaNobody  = "none"
	viaSession = "session"
	viaTest    = "test"
)

// person is who is asking, as the app sees them: RAK Kit's session (or a
// test's header), then the engine's Me, with the staff's roles where the
// request carries the admin PIN. pinned says the PIN opened it.
func (s *server) person(c fiber.Ctx, ctx context.Context, e backend) (core.Me, bool, error) {
	u, _, err := s.user(c, ctx)
	if err != nil {
		return core.Me{}, false, err
	}
	me, err := e.Me(ctx, u)
	if err != nil {
		return core.Me{}, false, err
	}
	pinned := false
	if got := c.Get(kit.PINHeader); got != "" {
		if r := s.checkPIN(c, got); r != nil {
			return core.Me{}, false, r
		}
		pinned = true
		me = withStaff(e.Spec(), me)
	}
	return me, pinned, nil
}

// user is the signed-in person: a test's header (with TestAuth), else RAK
// Kit's session cookie; the zero User for nobody.
func (s *server) user(c fiber.Ctx, ctx context.Context) (core.User, string, error) {
	if s.opt.TestAuth {
		if h := c.Get(TestUserHeader); h != "" {
			u, err := s.testUser(ctx, h)
			return u, viaTest, err
		}
	}
	token := c.Cookies(kit.SessionCookie)
	if token == "" {
		return core.User{}, viaNobody, nil
	}
	ku, ok, err := s.kit.UserOfToken(ctx, token)
	if err != nil {
		s.log.Warn("api: could not read the session", "error", err)
		return core.User{}, viaNobody, core.Refuse(fiber.StatusServiceUnavailable, core.CodeStarting,
			"Sign-in is not available right now. Try again in a minute.")
	}
	if !ok {
		return core.User{}, viaNobody, nil
	}
	return userOf(ku), viaSession, nil
}

// userOf is RAK Kit's user as the engine takes one.
func userOf(u kit.User) core.User {
	return core.User{ID: u.ID, Name: u.Name, Email: strings.ToLower(strings.TrimSpace(u.Email)), Phone: u.Phone}
}

// testUser is the person X-Test-User names: {"email", "phone", "name"}
// (and an "id" to use as it is). The person is a real row of RAK Kit's
// users where the kit can make one (so the app's rows may refer to it),
// else an id made from their email and phone.
func (s *server) testUser(ctx context.Context, header string) (core.User, error) {
	var in struct {
		ID    string `json:"id"`
		Email string `json:"email"`
		Phone string `json:"phone"`
		Name  string `json:"name"`
	}
	if err := json.Unmarshal([]byte(header), &in); err != nil {
		return core.User{}, core.Refuse(fiber.StatusBadRequest, core.CodeInvalid,
			`X-Test-User is not {"email", "phone", "name"} as JSON.`)
	}
	u := core.User{
		ID:    strings.TrimSpace(in.ID),
		Name:  strings.TrimSpace(in.Name),
		Email: strings.ToLower(strings.TrimSpace(in.Email)),
		Phone: strings.TrimSpace(in.Phone),
	}
	if p, ok := kit.NormalizePhone(u.Phone); ok {
		u.Phone = p
	}
	if u.ID == "" && u.Email == "" && u.Phone == "" {
		return core.User{}, core.Refuse(fiber.StatusBadRequest, core.CodeInvalid, "X-Test-User names no one: give an email or a phone.")
	}
	if u.ID == "" {
		ku, err := s.kit.TestUser(ctx, u.Name, u.Email, u.Phone)
		if err == nil {
			u.ID = ku.ID
		} else {
			s.log.Debug("api: a test's person is not a users row", "error", err)
			u.ID = testID(u.Email, u.Phone)
		}
	}
	return u, nil
}

// testID is a uuid made from a test person's email and phone.
func testID(email, phone string) string {
	h := sha256.Sum256([]byte("rak-engine test person\x00" + email + "\x00" + phone))
	h[6] = h[6]&0x0f | 0x50
	h[8] = h[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", h[0:4], h[4:6], h[6:8], h[8:10], h[10:16])
}

// checkPIN is the refusal of an admin PIN that does not open, nil for one
// that does.
func (s *server) checkPIN(c fiber.Ctx, got string) *core.Refusal {
	p := s.opt.PIN
	if p == nil {
		p = kit.NewPIN("", nil)
	}
	r := p.Check(s.visitor(c), got)
	if r == nil {
		return nil
	}
	if r.Wait > 0 {
		c.Set(fiber.HeaderRetryAfter, strconv.Itoa(int((r.Wait.Seconds())+0.999)))
	}
	return core.Refuse(r.Status, r.Code, r.Message)
}

// visitor is who a request comes from: the last address of
// X-Forwarded-For, which the platform's ingress wrote, else the
// connection's.
func (s *server) visitor(c fiber.Ctx) string {
	var xff []string
	for _, v := range c.Request().Header.PeekAll(fiber.HeaderXForwardedFor) {
		xff = append(xff, string(v))
	}
	return kit.Visitor(xff, c.RequestCtx().RemoteIP().String())
}

// withStaff is me with every role whose `from` is staff, in the spec's
// order: the admin PIN opens the app as its staff.
func withStaff(app *spec.App, me core.Me) core.Me {
	if app == nil {
		return me
	}
	has := map[string]bool{}
	for _, r := range me.Roles {
		has[r] = true
	}
	var roles []string
	for _, r := range app.Roles {
		if has[r.Name] || r.From == "staff" {
			roles = append(roles, r.Name)
		}
	}
	for _, r := range me.Roles {
		if app.Role(r) == nil {
			roles = append(roles, r)
		}
	}
	me.Roles = roles
	return me
}

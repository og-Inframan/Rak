package api

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/og-inframan/rak/engine/core"
	"github.com/og-inframan/rak/engine/kit"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

// server is a test server over f.
func newTest(t *testing.T, f *fake, opt Options) *fiber.App {
	t.Helper()
	if opt.Log == nil {
		opt.Log = quiet
	}
	app, err := newServer(func() backend {
		if f == nil {
			return nil
		}
		return f
	}, opt)
	if err != nil {
		t.Fatal(err)
	}
	return app
}

// answer is a response, its body read.
type answer struct {
	*http.Response
	body []byte
}

func (a answer) json(t *testing.T) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(a.body, &m); err != nil {
		t.Fatalf("%s: not a JSON object: %v: %s", a.Request.URL, err, a.body)
	}
	return m
}

// do sends method path with body (JSON where not a string or nil) and
// headers in pairs.
func do(t *testing.T, app *fiber.App, method, path string, body any, headers ...string) answer {
	t.Helper()
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		rd = strings.NewReader(b)
	case []byte:
		rd = bytes.NewReader(b)
	default:
		raw, _ := json.Marshal(b)
		rd = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, path, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	resp.Request = req
	return answer{resp, b}
}

// listen serves app on a port of its own, until the test ends.
func listen(t *testing.T, app *fiber.App) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = app.Listener(ln, fiber.ListenConfig{DisableStartupMessage: true}) }()
	t.Cleanup(func() { _ = app.ShutdownWithTimeout(time.Second) })
	return "http://" + ln.Addr().String()
}

func want(t *testing.T, a answer, status int) {
	t.Helper()
	if a.StatusCode != status {
		t.Fatalf("%s %s: %d, want %d: %s", a.Request.Method, a.Request.URL, a.StatusCode, status, a.body)
	}
}

func TestHealthAndStarting(t *testing.T) {
	var mu sync.Mutex
	var ready *fake
	app, err := newServer(func() backend {
		mu.Lock()
		defer mu.Unlock()
		if ready == nil {
			return nil
		}
		return ready
	}, Options{Log: quiet})
	if err != nil {
		t.Fatal(err)
	}
	a := do(t, app, "GET", "/api/health", nil)
	want(t, a, 200)
	if got := a.json(t); got["status"] != "ok" || got["database"] != "starting" {
		t.Fatalf("health while starting: %v", got)
	}
	a = do(t, app, "GET", "/api/c/products", nil)
	want(t, a, 503)
	if got := a.json(t); got["code"] != "starting" || got["error"] == "" {
		t.Fatalf("a list while starting: %v", got)
	}
	want(t, do(t, app, "GET", "/healthz", nil), 200)
	// Sign-in answers at once (here: not set up).
	want(t, do(t, app, "GET", "/api/auth/me", nil), 401)

	mu.Lock()
	ready = newFake()
	mu.Unlock()
	a = do(t, app, "GET", "/api/health", nil)
	if got := a.json(t); got["database"] != "ready" || got["app"] != "apni-dukaan" {
		t.Fatalf("health once booted: %v", got)
	}
	want(t, do(t, app, "GET", "/api/c/products", nil), 200)
}

func TestNewNeedsAnEngine(t *testing.T) {
	if _, err := New(nil, Options{}); err == nil {
		t.Fatal("New with no engine")
	}
}

func TestARefusalIsCoresSentence(t *testing.T) {
	f := newFake()
	app := newTest(t, f, Options{})
	r := core.Refuse(400, core.CodeInvalid, "The MRP cannot be less than the price.")
	r.Field = "mrp"
	f.err = r
	a := do(t, app, "POST", "/api/c/products", map[string]any{"mrp": 1})
	want(t, a, 400)
	got := a.json(t)
	if got["error"] != "The MRP cannot be less than the price." || got["code"] != "invalid" || got["field"] != "mrp" {
		t.Fatalf("refusal %v", got)
	}
	if a.Header.Get("Cache-Control") != "no-store" || !strings.HasPrefix(a.Header.Get("Content-Type"), "application/json") {
		t.Fatalf("headers %v", a.Header)
	}
	for _, c := range []struct {
		r      *core.Refusal
		status int
	}{
		{core.Refuse(403, core.CodeForbidden, "no"), 403},
		{core.Refuse(404, core.CodeNotFound, "gone"), 404},
		{core.Refuse(409, core.CodeConflict, "This order can no longer be cancelled. Please call the shop."), 409},
		{core.Refuse(501, "not_built", "later"), 501},
	} {
		f.err = c.r
		a := do(t, app, "GET", "/api/c/products/p1", nil)
		want(t, a, c.status)
		if got := a.json(t); got["error"] != c.r.Message || got["code"] != c.r.Code {
			t.Fatalf("%d: %v", c.status, got)
		}
	}
}

func TestAnythingElseIsA500ThatSaysNothingInside(t *testing.T) {
	f := newFake()
	var logs bytes.Buffer
	app := newTest(t, f, Options{Log: slog.New(slog.NewTextHandler(&logs, nil))})
	f.err = errDatabase
	a := do(t, app, "GET", "/api/c/products", nil)
	want(t, a, 500)
	got := a.json(t)
	if got["code"] != "internal" || strings.Contains(string(a.body), "10.0.0.5") || got["error"] != internalSentence {
		t.Fatalf("answer %s", a.body)
	}
	if !strings.Contains(logs.String(), "connection refused") {
		t.Fatalf("not logged: %s", logs.String())
	}
}

func TestCRUD(t *testing.T) {
	f := newFake()
	app := newTest(t, f, Options{TestAuth: true})
	asha := `{"email": "Asha@Example.com", "phone": "98765 43210", "name": "Asha"}`

	a := do(t, app, "POST", "/api/c/products", `{"name": "Thums Up", "price": 40, "mrp": 40.5, "stock_count": 48, "tags": [1, 2.5], "is_active": true}`,
		"Content-Type", "application/json", TestUserHeader, asha)
	want(t, a, 201)
	c := f.last()
	if c.Op != "create" || c.Coll != "products" {
		t.Fatalf("asked %+v", c)
	}
	if v, ok := c.In["price"].(int64); !ok || v != 40 {
		t.Fatalf("a whole number is %T %v", c.In["price"], c.In["price"])
	}
	if v, ok := c.In["mrp"].(float64); !ok || v != 40.5 {
		t.Fatalf("a fraction is %T %v", c.In["mrp"], c.In["mrp"])
	}
	if tags := c.In["tags"].([]any); tags[0] != int64(1) || tags[1] != 2.5 {
		t.Fatalf("a list's numbers %v", tags)
	}
	if c.Me.User.Email != "asha@example.com" || c.Me.User.Phone != "+919876543210" || c.Me.User.ID == "" {
		t.Fatalf("the person %+v", c.Me.User)
	}
	if got := a.json(t); got["id"] != "new" || got["price"] != float64(40) {
		t.Fatalf("answer %v", got)
	}

	want(t, do(t, app, "GET", "/api/c/delivery_areas/Sidhpura%20(town)", nil), 200)
	if c := f.last(); c.Op != "get" || c.ID != "Sidhpura (town)" {
		t.Fatalf("a key with a space: %+v", c)
	}
	want(t, do(t, app, "PATCH", "/api/c/products/p1", map[string]any{"price": 45}), 200)
	if c := f.last(); c.Op != "update" || c.ID != "p1" || c.In["price"] != int64(45) {
		t.Fatalf("update %+v", c)
	}
	a = do(t, app, "DELETE", "/api/c/products/p1", nil)
	want(t, a, 204)
	if len(a.body) != 0 {
		t.Fatalf("a 204 with a body: %s", a.body)
	}
	if c := f.last(); c.Op != "delete" || c.ID != "p1" {
		t.Fatalf("delete %+v", c)
	}
	// An empty body is an empty record.
	want(t, do(t, app, "POST", "/api/c/products", nil), 201)
	if c := f.last(); c.In == nil || len(c.In) != 0 {
		t.Fatalf("an empty body: %+v", c.In)
	}
}

func TestBodiesAreJSONObjectsAndSmall(t *testing.T) {
	f := newFake()
	app := newTest(t, f, Options{BodyLimit: 4096})
	for body, says := range map[string]string{
		`{"a": 1`:        "not valid JSON",
		`[1, 2]`:         "JSON object",
		`"x"`:            "JSON object",
		`{"a": 1} {}`:    "one JSON value",
		`{"a": 1} trash`: "one JSON value",
	} {
		a := do(t, app, "POST", "/api/c/products", body)
		want(t, a, 400)
		if got := a.json(t); got["code"] != "invalid" || !strings.Contains(got["error"].(string), says) {
			t.Fatalf("%s: %v", body, got)
		}
	}
	a := do(t, app, "POST", "/api/c/products", `name=x`, "Content-Type", "application/x-www-form-urlencoded")
	want(t, a, 400)
	// Too large a body is refused as the server reads it, before any route.
	base := listen(t, app)
	resp, err := http.Post(base+"/api/c/products", "application/json", strings.NewReader(`{"name": "`+strings.Repeat("a", 5000)+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 413 || !strings.Contains(string(body), `"error":"The request is too large."`) {
		t.Fatalf("too large: %d %s", resp.StatusCode, body)
	}
	if len(f.calls) != 0 {
		t.Fatalf("core was asked %+v", f.calls)
	}
}

func TestAListsQuery(t *testing.T) {
	f := newFake()
	app := newTest(t, f, Options{})
	a := do(t, app, "GET", "/api/c/products?filter=new&q=thums&sort=-created_at,%20name&limit=20&after=c1&stock_count=5&price=40.5&is_active=true&shop=tanya-agency&name=", nil)
	want(t, a, 200)
	if got := a.json(t); got["next"] != "c2" || len(got["items"].([]any)) != 1 {
		t.Fatalf("page %v", got)
	}
	q := f.last().Query
	if q.Filter != "new" || q.Search != "thums" || strings.Join(q.Order, "|") != "-created_at|name" || q.Limit != 20 || q.After != "c1" {
		t.Fatalf("query %+v", q)
	}
	if q.Eq["stock_count"] != int64(5) || q.Eq["price"] != 40.5 || q.Eq["is_active"] != true || q.Eq["shop"] != "tanya-agency" || q.Eq["name"] != "" {
		t.Fatalf("eq %#v", q.Eq)
	}
	// order is a field like any (order_items?order=<id>), never the sort.
	want(t, do(t, app, "GET", "/api/c/order_items?order=o1&sort=-id", nil), 200)
	if q := f.last().Query; q.Eq["order"] != "o1" || strings.Join(q.Order, ",") != "-id" {
		t.Fatalf("order_items?order=: %+v", q)
	}
	want(t, do(t, app, "GET", "/api/c/products?shop=", nil), 200)
	if v, ok := f.last().Query.Eq["shop"]; !ok || v != nil {
		t.Fatalf("an empty ref %#v", f.last().Query.Eq)
	}
	for path, field := range map[string]string{
		"/api/c/products?limit=0":          "limit",
		"/api/c/products?limit=ten":        "limit",
		"/api/c/products?stock_count=five": "stock_count",
		"/api/c/products?price=abc":        "price",
		"/api/c/products?is_active=maybe":  "is_active",
	} {
		a := do(t, app, "GET", path, nil)
		want(t, a, 400)
		if got := a.json(t); got["field"] != field || got["code"] != "invalid" {
			t.Fatalf("%s: %v", path, got)
		}
	}
}

func TestFlowsActionsCheckoutAndReads(t *testing.T) {
	f := newFake()
	app := newTest(t, f, Options{})
	a := do(t, app, "POST", "/api/c/orders/checkout", map[string]any{"items": []any{map[string]any{"product": "p1", "qty": 2}}})
	want(t, a, 201)
	if c := f.last(); c.Op != "checkout" || c.Coll != "orders" || c.In["items"].([]any)[0].(map[string]any)["qty"] != int64(2) {
		t.Fatalf("checkout %+v", c)
	}
	want(t, do(t, app, "POST", "/api/c/orders/AD-1001/flows/status/cancel", map[string]any{"reason": "out of stock"}), 200)
	if c := f.last(); c.Op != "transition" || c.ID != "AD-1001" || c.Flow != "status" || c.Transition != "cancel" || c.In["reason"] != "out of stock" {
		t.Fatalf("transition %+v", c)
	}
	want(t, do(t, app, "POST", "/api/c/products/p1/actions/adjust_stock", map[string]any{"delta": -2}), 200)
	if c := f.last(); c.Op != "action" || c.Name != "adjust_stock" || c.In["delta"] != int64(-2) {
		t.Fatalf("action %+v", c)
	}
	a = do(t, app, "GET", "/api/views/catalog", nil)
	want(t, a, 200)
	if got := a.json(t); len(got["shops"].([]any)) != 1 {
		t.Fatalf("view %v", got)
	}
	want(t, do(t, app, "GET", "/api/reports/dashboard?shop=s1&empty=", nil), 200)
	if c := f.last(); c.Op != "report" || c.Name != "dashboard" || c.In["shop"] != "s1" {
		t.Fatalf("report %+v", c)
	} else if _, ok := c.In["empty"]; ok {
		t.Fatal("an empty value is input")
	}
	a = do(t, app, "GET", "/api/exports/orders?from=2026-11-01&to=2026-11-28", nil)
	want(t, a, 200)
	if c := f.last(); c.In["from"] != "2026-11-01" || c.In["to"] != "2026-11-28" {
		t.Fatalf("export %+v", c)
	}
	if a.Header.Get("Content-Type") != "text/csv; charset=utf-8" ||
		a.Header.Get("Content-Disposition") != `attachment; filename=orders-2026-11-01-to-2026-11-28.csv` ||
		string(a.body) != "Order ID,Total\nAD-1001,100\n" {
		t.Fatalf("download %v %s", a.Header, a.body)
	}
	a = do(t, app, "GET", "/api/_schema", nil)
	want(t, a, 200)
	if got := a.json(t); got["app"] != "apni-dukaan" {
		t.Fatalf("schema %v", got)
	}
}

func TestTheAPIsOwn404(t *testing.T) {
	app := newTest(t, newFake(), Options{FrontendDir: frontend(t)})
	for _, path := range []string{"/api/nothing", "/api", "/api/c", "/api/c/products/p1/flows", "/api/uploads/other", "/api/_timers"} {
		a := do(t, app, "GET", path, nil)
		want(t, a, 404)
		if got := a.json(t); got["code"] != "not_found" || got["error"] != "There is nothing at "+path+"." {
			t.Fatalf("%s: %v", path, got)
		}
	}
	a := do(t, app, "PUT", "/api/c/products/p1", map[string]any{})
	if a.StatusCode != 404 && a.StatusCode != 405 {
		t.Fatalf("PUT: %d %s", a.StatusCode, a.body)
	}
	a.json(t)
}

func TestTimersOnlyForTests(t *testing.T) {
	f := newFake()
	want(t, do(t, newTest(t, f, Options{}), "POST", "/api/_timers", map[string]any{"advance_minutes": 31}), 404)
	app := newTest(t, f, Options{TestTimers: true})
	a := do(t, app, "POST", "/api/_timers", map[string]any{"advance_minutes": 31})
	want(t, a, 200)
	if c := f.last(); c.Op != "timers" || !c.At.Equal(f.now.Add(31*time.Minute)) {
		t.Fatalf("timers at %v", c.At)
	}
	if got := a.json(t); got["ran"] != float64(2) || got["at"] != "2026-11-28T10:31:00Z" {
		t.Fatalf("answer %v", got)
	}
	want(t, do(t, app, "POST", "/api/_timers", map[string]any{"at": "2026-12-01T00:00:00Z"}), 200)
	if c := f.last(); !c.At.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("at %v", c.At)
	}
	want(t, do(t, app, "POST", "/api/_timers", map[string]any{"minutes": 3}), 400)
	want(t, do(t, app, "POST", "/api/_timers", map[string]any{"at": "tomorrow"}), 400)
}

func TestTestAuthOnlyWithTestAuth(t *testing.T) {
	f := newFake()
	header := `{"email": "keeper@test.in", "name": "Tanya"}`
	a := do(t, newTest(t, f, Options{}), "GET", "/api/me", nil, TestUserHeader, header)
	want(t, a, 200)
	if got := a.json(t); got["signed_in"] != false || got["user"] != nil {
		t.Fatalf("X-Test-User signed in without TestAuth: %v", got)
	}
	app := newTest(t, f, Options{TestAuth: true})
	a = do(t, app, "GET", "/api/me", nil, TestUserHeader, header)
	want(t, a, 200)
	got := a.json(t)
	user := got["user"].(map[string]any)
	if got["signed_in"] != true || user["email"] != "keeper@test.in" || user["name"] != "Tanya" || user["id"] == "" || got["profile"] == "" {
		t.Fatalf("me %v", got)
	}
	// The same person twice is one person.
	again := do(t, app, "GET", "/api/me", nil, TestUserHeader, header).json(t)
	if again["user"].(map[string]any)["id"] != user["id"] {
		t.Fatalf("the person changed: %v %v", user, again["user"])
	}
	if got := do(t, app, "GET", "/api/me", nil, TestUserHeader, `{"email": "other@test.in"}`).json(t); got["user"].(map[string]any)["id"] == user["id"] {
		t.Fatal("two people are one")
	}
	want(t, do(t, app, "GET", "/api/me", nil, TestUserHeader, `not json`), 400)
	want(t, do(t, app, "GET", "/api/me", nil, TestUserHeader, `{}`), 400)
	if got := do(t, app, "GET", "/api/me", nil).json(t); got["signed_in"] != false || len(got["roles"].([]any)) != 1 {
		t.Fatalf("nobody: %v", got)
	}
}

func TestTheAdminPINOpensAsTheStaff(t *testing.T) {
	f := newFake()
	now := time.Now()
	app := newTest(t, f, Options{PIN: kit.NewPIN("4321", func() time.Time { return now })})
	a := do(t, app, "GET", "/api/me", nil, kit.PINHeader, "4321")
	want(t, a, 200)
	got := a.json(t)
	if roles, _ := json.Marshal(got["roles"]); string(roles) != `["owner","anyone"]` || got["pin"] != true {
		t.Fatalf("me with the PIN: %v", got)
	}
	// The schema says a PIN is set, never which, to anyone.
	raw := do(t, app, "GET", "/api/_schema", nil)
	sch := raw.json(t)
	if auth, _ := json.Marshal(sch["auth"]); !strings.Contains(string(auth), `"pin":true`) || strings.Contains(string(raw.body), "4321") {
		t.Fatalf("the schema's auth with a PIN set: %s", auth)
	}
	sch = do(t, newTest(t, f, Options{}), "GET", "/api/_schema", nil).json(t)
	if auth, _ := json.Marshal(sch["auth"]); !strings.Contains(string(auth), `"pin":false`) {
		t.Fatalf("the schema's auth with no PIN: %s", auth)
	}
	// A signed-in customer with the PIN is the owner too, the owner first.
	app2 := newTest(t, f, Options{TestAuth: true, PIN: kit.NewPIN("4321", nil)})
	got = do(t, app2, "GET", "/api/me", nil, kit.PINHeader, "4321", TestUserHeader, `{"phone": "9876543210"}`).json(t)
	if roles, _ := json.Marshal(got["roles"]); string(roles) != `["owner","customer","anyone"]` {
		t.Fatalf("roles %s", roles)
	}

	for range kit.MaxWrongPINs {
		a := do(t, app, "GET", "/api/c/products", nil, kit.PINHeader, "0000")
		want(t, a, 401)
		if got := a.json(t); got["code"] != "wrong_pin" {
			t.Fatalf("a wrong PIN: %v", got)
		}
	}
	a = do(t, app, "GET", "/api/me", nil, kit.PINHeader, "4321")
	want(t, a, 429)
	if a.Header.Get("Retry-After") == "" || a.json(t)["code"] != "too_many" {
		t.Fatalf("too many: %v %s", a.Header, a.body)
	}
	// With no PIN set, none opens.
	a = do(t, newTest(t, f, Options{}), "GET", "/api/me", nil, kit.PINHeader, "4321")
	want(t, a, 401)
	if a.json(t)["code"] != "no_pin" {
		t.Fatalf("no PIN: %s", a.body)
	}
}

func TestAWriteFromAnotherSiteIsRefused(t *testing.T) {
	f := newFake()
	app := newTest(t, f, Options{})
	for _, c := range []struct {
		method  string
		headers []string
		status  int
	}{
		{"POST", []string{"Sec-Fetch-Site", "same-origin"}, 201},
		{"POST", nil, 201},
		{"POST", []string{"Origin", "http://example.com"}, 201},
		{"POST", []string{"Sec-Fetch-Site", "cross-site", "Origin", "https://evil.example"}, 403},
		{"POST", []string{"Sec-Fetch-Site", "same-site", "Origin", "https://other.example.com"}, 403},
		{"POST", []string{"Origin", "https://evil.example"}, 403},
	} {
		a := do(t, app, c.method, "/api/c/products", map[string]any{}, c.headers...)
		want(t, a, c.status)
		if c.status == 403 && a.json(t)["code"] != "forbidden" {
			t.Fatalf("%v: %s", c.headers, a.body)
		}
	}
	for _, path := range []string{"/api/c/products/p1", "/api/c/products/p1/flows/status/cancel"} {
		for _, m := range []string{"PATCH", "DELETE", "POST"} {
			a := do(t, app, m, path, map[string]any{}, "Sec-Fetch-Site", "cross-site")
			if a.StatusCode != 403 && a.StatusCode != 404 && a.StatusCode != 405 {
				t.Fatalf("%s %s from another site: %d", m, path, a.StatusCode)
			}
		}
	}
	// A read from another site goes on.
	want(t, do(t, app, "GET", "/api/c/products", nil, "Sec-Fetch-Site", "cross-site"), 200)
}

func TestTheSecurityHeaders(t *testing.T) {
	app := newTest(t, newFake(), Options{RAKOrigin: "https://rak.example", Kit: kit.New(kit.NewMemStore(),
		kit.Config{URL: "https://kit.example", Key: "k", Logger: quiet})})
	for _, path := range []string{"/api/health", "/", "/admin"} {
		a := do(t, app, "GET", path, nil)
		csp := a.Header.Get("Content-Security-Policy")
		if a.Header.Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(csp, "frame-ancestors https://rak.example") ||
			!strings.Contains(csp, "connect-src 'self' https://kit.example") {
			t.Fatalf("%s: %v", path, a.Header)
		}
	}
}

// frontend is a built frontend in a directory.
func frontend(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	write := func(name, body string) {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("index.html", "<!doctype html><title>Apni Dukaan</title>")
	write("assets/app-1a2b.js", "console.log("+strings.Repeat(`"x",`, 500)+`"x")`)
	write("favicon.svg", "<svg></svg>")
	write(".env", "SECRET=1")
	write("about/index.html", "<p>about</p>")
	return dir
}

func TestTheFrontend(t *testing.T) {
	app := newTest(t, newFake(), Options{FrontendDir: frontend(t)})
	a := do(t, app, "GET", "/", nil)
	want(t, a, 200)
	if string(a.body) != "<!doctype html><title>Apni Dukaan</title>" || a.Header.Get("Cache-Control") != "no-cache" ||
		!strings.HasPrefix(a.Header.Get("Content-Type"), "text/html") {
		t.Fatalf("index: %v %s", a.Header, a.body)
	}
	// A path of the app's own is the page, for its router.
	a = do(t, app, "GET", "/orders/AD-1001?tab=x", nil)
	want(t, a, 200)
	if !strings.Contains(string(a.body), "Apni Dukaan") || a.Header.Get("Cache-Control") != "no-cache" {
		t.Fatalf("an app path: %s", a.body)
	}
	if body := do(t, app, "GET", "/about", nil).body; string(body) != "<p>about</p>" {
		t.Fatalf("a folder's index: %s", body)
	}
	a = do(t, app, "GET", "/assets/app-1a2b.js", nil, "Accept-Encoding", "gzip, br")
	want(t, a, 200)
	if a.Header.Get("Cache-Control") != cacheBuilt || a.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("an asset: %v", a.Header)
	}
	zr, err := gzip.NewReader(bytes.NewReader(a.body))
	if err != nil {
		t.Fatal(err)
	}
	plain, _ := io.ReadAll(zr)
	if !strings.HasPrefix(string(plain), "console.log(") {
		t.Fatalf("the asset unzipped: %.40s", plain)
	}
	etag := a.Header.Get("ETag")
	want(t, do(t, app, "GET", "/assets/app-1a2b.js", nil, "If-None-Match", etag), 304)
	want(t, do(t, app, "GET", "/assets/gone.js", nil), 404)
	// A hidden file is no file of the site's: the page.
	if body := do(t, app, "GET", "/.env", nil).body; strings.Contains(string(body), "SECRET") {
		t.Fatal("a hidden file was served")
	}
	want(t, do(t, app, "POST", "/", "x"), 405)
	a = do(t, app, "HEAD", "/", nil)
	want(t, a, 200)
	if len(a.body) != 0 {
		t.Fatalf("a HEAD's body: %q", a.body)
	}
}

func TestNoFrontend(t *testing.T) {
	a := do(t, newTest(t, newFake(), Options{}), "GET", "/", nil)
	want(t, a, 503)
	if _, err := newServer(func() backend { return nil }, Options{FrontendDir: "/no/such/dir", Log: quiet}); err == nil {
		t.Fatal("a frontend that is not there")
	}
}

func TestTheAdmin(t *testing.T) {
	app := newTest(t, newFake(), Options{})
	for _, path := range []string{"/admin", "/admin/", "/admin/orders/12"} {
		a := do(t, app, "GET", path, nil)
		want(t, a, 200)
		if !strings.Contains(string(a.body), "without its admin") {
			t.Fatalf("%s: %s", path, a.body)
		}
	}
	built := fstest.MapFS{
		"index.html":        {Data: []byte("<div id=admin></div>")},
		"assets/admin-9.js": {Data: []byte("admin()")},
	}
	app = newTest(t, newFake(), Options{AdminFS: built, FrontendDir: frontend(t)})
	if body := do(t, app, "GET", "/admin/collections/orders", nil).body; string(body) != "<div id=admin></div>" {
		t.Fatalf("the admin's page: %s", body)
	}
	a := do(t, app, "GET", "/admin/assets/admin-9.js", nil)
	want(t, a, 200)
	if string(a.body) != "admin()" || a.Header.Get("Cache-Control") != cacheBuilt {
		t.Fatalf("the admin's asset: %v %s", a.Header, a.body)
	}
	// /administrator is the app's page, not the admin.
	if body := do(t, app, "GET", "/administrator", nil).body; !strings.Contains(string(body), "Apni Dukaan") {
		t.Fatalf("/administrator: %s", body)
	}
}

// TestHealthSaysAFailedBoot: a boot that stopped for good (the app's tables
// cannot be made to match its file) is "failed" with its error, so RAK
// fails the release and hands the error to its builder; one still trying
// is "starting", and says no error.
func TestHealthSaysAFailedBoot(t *testing.T) {
	var mu sync.Mutex
	state := BootState{}
	app, err := newServer(func() backend { return nil }, Options{Log: quiet, Boot: func() BootState {
		mu.Lock()
		defer mu.Unlock()
		return state
	}})
	if err != nil {
		t.Fatal(err)
	}
	a := do(t, app, "GET", "/api/health", nil)
	want(t, a, 200)
	if got := a.json(t); got["database"] != "starting" || got["error"] != nil {
		t.Fatalf("health while the boot tries: %v", got)
	}
	why := "core: migrating: store: the tables cannot be changed to match the app: collections.kitchens.flows.status: " +
		"the flow's state is a column named status, which is taken"
	mu.Lock()
	state = BootState{Failed: true, Error: why}
	mu.Unlock()
	a = do(t, app, "GET", "/api/health", nil)
	want(t, a, 200)
	if got := a.json(t); got["status"] != "ok" || got["database"] != "failed" || got["error"] != why {
		t.Fatalf("health once the boot failed: %v", got)
	}
	// The API still says the app is not there yet.
	want(t, do(t, app, "GET", "/api/c/kitchens", nil), 503)
	want(t, do(t, app, "GET", "/healthz", nil), 200)

	// A long error is cut.
	mu.Lock()
	state = BootState{Failed: true, Error: strings.Repeat("x", maxBootError+50)}
	mu.Unlock()
	if got := do(t, app, "GET", "/api/health", nil).json(t)["error"].(string); len([]rune(got)) != maxBootError+1 {
		t.Fatalf("a long error: %d runes", len([]rune(got)))
	}
}

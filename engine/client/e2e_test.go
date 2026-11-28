package client

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/og-inframan/rak/engine/api"
	"github.com/og-inframan/rak/engine/core"
	"github.com/og-inframan/rak/engine/store/mem"
)

// script drives Sidhpura's client, compiled, against the server.
const script = `
import api, { configure, EngineError } from './engine.js';
const base = process.argv[2];
const as = (who) => configure({ base, headers: { 'X-Test-User': JSON.stringify(who) } });
const out = {};
as({ email: 'asha@test.in', name: 'Asha', phone: '9123456789' });
out.me = await api.me();
const page = await api.products.list({ where: { stock_count: 48 } });
out.found = page.items.map((p) => p.name);
const thumsUp = page.items[0].id;
out.catalogRead = await api.views.catalog().then(() => 'ok', (e) => e.code);
out.placed = await api.orders.checkout({
  shop: 'tanya-agency', customer_name: 'Asha', customer_phone: '9123456789',
  fulfilment: 'pickup', payment_method: 'cod', items: [{ product: thumsUp, qty: 2 }],
});
out.lines = (await api.order_items.list({ where: { order: out.placed.id }, sort: '-id' })).items.map((i) => [i.name, i.quantity]);
try {
  await api.orders.checkout({ shop: 'tanya-agency', customer_name: 'Asha', customer_phone: '9123456789',
    fulfilment: 'pickup', payment_method: 'cod', items: [] });
  out.empty = 'placed';
} catch (e) {
  out.empty = e instanceof EngineError ? { status: e.status, code: e.code, message: e.message } : String(e);
}
try {
  await api.products.update(thumsUp, { price: 0 });
} catch (e) {
  out.notAllowed = { status: e.status, code: e.code };
}
as({ email: 'owner@test.in', name: 'Owner' });
out.confirmed = (await api.orders.flows.status.confirm(out.placed.order_code)).status;
out.cancelled = (await api.orders.flows.status.cancel(out.placed.order_code, { reason: 'no stock' })).cancel_reason;
try {
  await api.products.update(thumsUp, { price: 0 });
} catch (e) {
  out.badPrice = { status: e.status, field: e.field, message: e.message };
}
console.log(JSON.stringify(out));
`

// TestTheClientAgainstTheServer compiles Sidhpura's client with tsc and
// runs it under node against the engine's server over store/mem: the
// client's paths, bodies and refusals are the server's.
func TestTheClientAgainstTheServer(t *testing.T) {
	tsc, err := exec.LookPath("tsc")
	if err != nil {
		t.Skip("tsc is not on the PATH")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not on the PATH")
	}
	app := sidhpura(t)
	// The products' seed names each one's shop by its slug (as core's own
	// tests take it, until the seed or the engine says which).
	if f := app.Collection("products").Field("shop"); f != nil && f.By == "" {
		f.By = "slug"
	}
	clock := time.Date(2026, 11, 28, 4, 30, 0, 0, time.UTC) // 10:00 in Kasganj
	now := func() time.Time { clock = clock.Add(time.Millisecond); return clock }
	db := mem.New()
	db.Clock = now
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	e, err := core.New(app, db, core.Options{Staff: []string{"owner@test.in"}, Clock: now, Log: quiet})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Boot(context.Background()); err != nil {
		t.Fatal(err)
	}
	srv, err := api.New(e, api.Options{TestAuth: true, Log: quiet})
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Listener(ln, fiber.ListenConfig{DisableStartupMessage: true}) }()
	t.Cleanup(func() { _ = srv.ShutdownWithTimeout(time.Second) })

	src, err := Generate(app)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("engine.ts", string(src))
	write("run.mjs", script)
	write("package.json", `{"type": "module"}`)
	write("tsconfig.json", `{"compilerOptions":{"strict":true,"target":"ES2020","lib":["ES2020","DOM"],"module":"ES2020","outDir":"."},"files":["engine.ts"]}`)
	if out, err := exec.Command(tsc, "-p", dir).CombinedOutput(); err != nil {
		t.Fatalf("tsc: %v\n%s", err, out)
	}
	cmd := exec.Command(node, filepath.Join(dir, "run.mjs"), "http://"+ln.Addr().String())
	out, err := cmd.Output()
	if err != nil {
		var stderr []byte
		if ee, ok := err.(*exec.ExitError); ok {
			stderr = ee.Stderr
		}
		t.Fatalf("node: %v\n%s%s", err, out, stderr)
	}
	var got struct {
		Me struct {
			SignedIn bool     `json:"signed_in"`
			Roles    []string `json:"roles"`
		} `json:"me"`
		Found       []string `json:"found"`
		CatalogRead string   `json:"catalogRead"`
		Placed      struct {
			ID        string `json:"id"`
			OrderCode string `json:"order_code"`
		} `json:"placed"`
		Lines [][]any `json:"lines"`
		Empty struct {
			Status  int    `json:"status"`
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"empty"`
		NotAllowed struct {
			Status int `json:"status"`
		} `json:"notAllowed"`
		Confirmed string `json:"confirmed"`
		Cancelled string `json:"cancelled"`
		BadPrice  struct {
			Status  int    `json:"status"`
			Field   string `json:"field"`
			Message string `json:"message"`
		} `json:"badPrice"`
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	t.Logf("%s", out)
	if !got.Me.SignedIn || len(got.Me.Roles) == 0 || got.Me.Roles[0] != "customer" {
		t.Errorf("me %+v", got.Me)
	}
	if len(got.Found) != 1 || got.Found[0] != "Thums Up" {
		t.Errorf("found %v", got.Found)
	}
	if got.CatalogRead != "ok" && got.CatalogRead != "not_built" {
		t.Errorf("the catalog: %s", got.CatalogRead)
	}
	if got.Placed.OrderCode != "AD-1001" || got.Placed.ID == "" {
		t.Errorf("placed %+v", got.Placed)
	}
	if len(got.Lines) != 1 || got.Lines[0][0] != "Thums Up" || got.Lines[0][1] != float64(2) {
		t.Errorf("the order's lines, by ?order=: %v", got.Lines)
	}
	if got.Empty.Status != 409 || got.Empty.Message != "Your cart is empty." {
		t.Errorf("an empty cart %+v", got.Empty)
	}
	if got.NotAllowed.Status != 403 && got.NotAllowed.Status != 404 {
		t.Errorf("a customer's update: %+v", got.NotAllowed)
	}
	if got.Confirmed != "confirmed" || got.Cancelled != "no stock" {
		t.Errorf("the steps: %q %q", got.Confirmed, got.Cancelled)
	}
	if got.BadPrice.Status != 400 || got.BadPrice.Field != "price" || got.BadPrice.Message != "Enter a price above ₹0." {
		t.Errorf("a bad price %+v", got.BadPrice)
	}
}

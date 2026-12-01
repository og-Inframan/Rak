package client

import (
	"bytes"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/og-inframan/rak/engine/spec"
)

var update = flag.Bool("update", false, "write the goldens again")

func sidhpura(t *testing.T) *spec.App {
	t.Helper()
	app, err := spec.Load("../testdata/sidhpura.app.yaml")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return app
}

// TestSidhpurasClient is the client Sidhpura's app.yaml makes, as kept in
// testdata (go test ./client -update writes it again).
func TestSidhpurasClient(t *testing.T) {
	got, err := Generate(sidhpura(t))
	if err != nil {
		t.Fatal(err)
	}
	golden := filepath.Join("testdata", "sidhpura.ts")
	if *update {
		if err := os.WriteFile(golden, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("%v (go test ./client -update makes it)", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("the client differs from %s: go test ./client -update, and read the diff", golden)
	}
	again, _ := Generate(sidhpura(t))
	if !bytes.Equal(got, again) {
		t.Fatal("the client is not the same twice")
	}
	for _, want := range []string{
		"export interface Order {",
		"  shop: string | Shop | null;",
		"export type OrderStatus = 'pending' | 'confirmed' | 'packed' | 'out_for_delivery' | 'ready_for_pickup' | 'delivered' | 'cancelled';",
		"'upi_pending' | 'cod_due' |",
		"  pack: 'bottle' | 'carton';",
		"  open_now: boolean;",
		"  delivery_otp?: string;",
		"  order_items?: OrderItem[];",
		"export interface OrderCheckout {\n  items: OrderLine[];",
		"export type OrderPlaced = Pick<Order, 'id' | 'order_code'>;",
		"list: (query?: ListQuery<'new' | 'progress' | 'done' | 'cancelled',",
		"cancel: (id: string, input?: OrderStatusCancelInput): Promise<Order>",
		"adjust_stock: (id: string, input?: ProductAdjustStockInput): Promise<Product>",
		"dashboard: (input?: DashboardReportInput): Promise<DashboardReport>",
		"  shops?: Array<{",
		"url: (input: OrdersExportInput): string",
		"export type Role = 'owner' | 'shopkeeper' | 'customer' | 'anyone';",
		"  _can?: RowCan<'status.confirm' | 'status.pack' | 'status.dispatch' | 'status.ready' | 'status.deliver' | 'status.cancel' | 'payment_status.claim' | 'payment_status.mark_paid' | 'payment_status.refunded', 'bill_sent'>;",
		"  _can?: RowCan<never, 'adjust_stock'>;",
		"  staff: boolean;",
		"  auth: { sign_in: Array<'phone_otp' | 'google'>; pin: boolean };",
		"list_docs?: Array<{ name: string; from: string; key?: string; fields: ValueDoc[] }>;",
	} {
		if !strings.Contains(string(got), want) {
			t.Errorf("the client has no %q", want)
		}
	}
	// What no person may do has no function: the system's own step, a
	// create of order_items, a delete of orders.
	for _, not := range []string{"refund_due: (", "OrderItemCreate", "`/api/c/orders/${enc(id)}`),\n  /** DELETE"} {
		if strings.Contains(string(got), not) {
			t.Errorf("the client has %q", not)
		}
	}
	// A checkout sends no field a flow, an action or the checkout sets.
	co := between(string(got), "export interface OrderCheckout {", "}")
	for _, f := range []string{"cancelled_by", "promise_min", "upi_reference", "whatsapp_bill_sent_at", "order_code", "customer:", "address_text"} {
		if strings.Contains(co, f) {
			t.Errorf("a checkout sends %s:\n%s", f, co)
		}
	}
}

func between(s, from, to string) string {
	i := strings.Index(s, from)
	if i < 0 {
		return ""
	}
	s = s[i:]
	if j := strings.Index(s, to); j >= 0 {
		return s[:j]
	}
	return s
}

func TestNames(t *testing.T) {
	for in, want := range map[string]string{
		"categories": "category", "addresses": "address", "order_items": "order_item", "business": "business",
		"wishlist": "wishlist", "boxes": "box", "batches": "batch", "statuses": "status", "delivery_areas": "delivery_area",
	} {
		if got := singular(in); got != want {
			t.Errorf("singular(%q) = %q, want %q", in, got, want)
		}
	}
	if pascal("delivery_areas") != "DeliveryAreas" || camel("order_items") != "orderItems" {
		t.Fatal("pascal or camel")
	}
	if lit(`it's "x"`) != `'it\'s "x"'` || prop("a-b") != `'a-b'` || prop("ok_1") != "ok_1" {
		t.Fatalf("lit %s, prop %s", lit(`it's "x"`), prop("a-b"))
	}
	if comment("a */ b\n c") != "a * / b c" {
		t.Fatalf("comment %q", comment("a */ b\n c"))
	}
}

func TestExpressionTypes(t *testing.T) {
	app := sidhpura(t)
	g := &gen{app: app, rows: map[string]string{}}
	if err := g.names(); err != nil {
		t.Fatal(err)
	}
	orders := app.Collection("orders")
	for src, want := range map[string]string{
		"shop.slug":         "string",
		"shop.open_now":     "boolean",
		"address.area.kind": "'town' | 'village'",
		"grand_total":       "number",
		"status":            "OrderStatus",
		"status_since":      "Timestamp",
		"orders.size()":     "number",
		"a ? 'x' : 'y'":     "'x' | 'y'",
		"date(created_at)":  "string",
		"promise_min > 10":  "boolean",
		"whatever(x)":       "unknown",
		"shop.nothing":      "unknown",
		"42":                "number",
	} {
		if got := g.exprType(orders, src, 0); got != want {
			t.Errorf("exprType(%q) = %q, want %q", src, got, want)
		}
	}
}

// TestTheClientTypeChecks runs tsc, strict, on Sidhpura's client and a
// small app's, where tsc is on the PATH.
func TestTheClientTypeChecks(t *testing.T) {
	tsc, err := exec.LookPath("tsc")
	if err != nil {
		t.Skip("tsc is not on the PATH")
	}
	small, err := spec.Parse([]byte("app: notes\ntimezone: Asia/Kolkata\ncollections:\n  notes:\n    fields:\n      text: { type: text, required: true }\n    access: { get: anyone }\n"))
	if err != nil {
		t.Fatal(err)
	}
	partners, err := spec.Load("../testdata/partners.app.yaml")
	if err != nil {
		t.Fatal(err)
	}
	paying, err := spec.Load("../testdata/payments.app.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for name, app := range map[string]*spec.App{"sidhpura": sidhpura(t), "small": small, "partners": partners, "payments": paying} {
		src, err := Generate(app)
		if err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "engine.ts"), src, 0o644); err != nil {
			t.Fatal(err)
		}
		cfg := `{"compilerOptions":{"strict":true,"noEmit":true,"target":"ES2020","lib":["ES2020","DOM"],"module":"ESNext",
"moduleResolution":"bundler","noUnusedLocals":true,"noUnusedParameters":true,"isolatedModules":true},"files":["engine.ts"]}`
		if err := os.WriteFile(filepath.Join(dir, "tsconfig.json"), []byte(cfg), 0o644); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(tsc, "-p", dir)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: tsc: %v\n%s", name, err, out)
		}
	}
}

// TestTheClientSaysWhatNothingSentIs: an update, and an action that
// refuses a request sending none of its input, say so on their types.
func TestTheClientSaysWhatNothingSentIs(t *testing.T) {
	app, err := spec.Load("../testdata/refusals.app.yaml")
	if err != nil {
		t.Fatal(err)
	}
	got, err := Generate(app)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`One that sends none of the fields the person may change is refused: "Nothing to change." */` + "\nexport interface ProductUpdate {",
		`/** What the action quick_change of products takes. Send at least one: a request that sends none is refused: "Nothing to change." */`,
		"export interface ProductQuickChangeInput {\n  price?: number | null;",
		"deliver: (id: string, input: OrderStatusDeliverInput): Promise<Order>",
	} {
		if !strings.Contains(string(got), want) {
			t.Errorf("the client has no %q", want)
		}
	}
}

// TestThePartnersClient: a user field is the engine's to fill (no create
// or update sends it), and a step that makes rows is a step like another.
func TestThePartnersClient(t *testing.T) {
	app, err := spec.Load("../testdata/partners.app.yaml")
	if err != nil {
		t.Fatal(err)
	}
	got, err := Generate(app)
	if err != nil {
		t.Fatal(err)
	}
	golden := filepath.Join("testdata", "partners.ts")
	if *update {
		if err := os.WriteFile(golden, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if want, err := os.ReadFile(golden); err != nil {
		t.Fatalf("%v (go test ./client -update makes it)", err)
	} else if !bytes.Equal(got, want) {
		t.Fatalf("the client differs from %s: go test ./client -update, and read the diff", golden)
	}
	src := string(got)
	for _, want := range []string{
		"export interface PartnerAccount {\n  id: string;\n  created_at: Timestamp;\n  updated_at: Timestamp;\n  user: string;",
		"export type Role = 'owner' | 'shopkeeper' | 'delivery' | 'member' | 'anyone';",
		"approve: (id: string, input?: PartnerAccountStatusApproveInput): Promise<PartnerAccount>",
		"take: (id: string): Promise<Order>",
		"set_online: (id: string, input: PartnerAccountSetOnlineInput): Promise<PartnerAccount>",
		"partner_me: (",
		"delivery_board: (",
		"state: 'owner' | 'shopkeeper' | 'delivery' | 'new' | PartnerAccountStatus;", // who am I, as one type
	} {
		if !strings.Contains(src, want) {
			t.Errorf("the client has no %q", want)
		}
	}
	for _, iface := range []string{"export interface PartnerAccountCreate {", "export interface PartnerAccountUpdate {"} {
		if body := between(src, iface, "}"); body == "" || strings.Contains(body, "user") {
			t.Errorf("%s sends the user, which the engine fills:\n%s", iface, body)
		}
	}
}

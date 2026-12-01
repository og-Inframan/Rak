package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/og-inframan/rak/engine/store/pg/pgtest"
)

// Sidhpura's old backend, as its Go code kept it: its tables in public.
const sidhpuraOldTables = `
CREATE TABLE public.shops (id uuid PRIMARY KEY, slug text UNIQUE NOT NULL, name text NOT NULL, address text NOT NULL, area text NOT NULL,
  upi_id text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE public.orders (id uuid PRIMARY KEY, code text UNIQUE NOT NULL, shop_id uuid NOT NULL REFERENCES public.shops (id),
  customer_name text NOT NULL, customer_phone text NOT NULL, fulfilment text NOT NULL, payment_method text NOT NULL,
  status text NOT NULL, payment_status text NOT NULL, total_paise bigint NOT NULL, created_at timestamptz NOT NULL);
INSERT INTO public.shops (id, slug, name, address, area) VALUES
  ('5a0b0000-0000-0000-0000-000000000001', 'tanya-agency', 'Tanya Agency', 'Sidhpura — Main Bazaar, Kasganj 207246', 'Sidhpura — Main Bazaar');
INSERT INTO public.orders
  SELECT ('0d000000-0000-0000-0000-' || lpad(n::text, 12, '0'))::uuid, 'AD-' || (1000 + n), '5a0b0000-0000-0000-0000-000000000001',
    'Old customer ' || n, '+919876543210', 'pickup', 'cod', 'delivered', 'cod_due', 4000 * n, now() - n * interval '1 day'
  FROM generate_series(1, 42) n;
`

// sidhpuraImport is the move's backend/import.sql: the old rows into the
// engine's tables, keeping ids, times and the order codes' numbers.
const sidhpuraImport = `-- Sidhpura's rows, into the engine's tables.
INSERT INTO app.shops (id, slug, name, address, area, opens_at, closes_at, upi_id, created_at)
  SELECT id::text, slug, name, address, area, '00:00', '23:59', upi_id, created_at FROM public.shops;

INSERT INTO app.orders (id, order_code, shop, customer_name, customer_phone, fulfilment, payment_method,
    status, payment_status, items_total, delivery_fee, grand_total, created_at, updated_at)
  SELECT id::text, code, shop_id::text, customer_name, customer_phone, fulfilment, payment_method,
    status, payment_status, total_paise / 100.0, 0, total_paise / 100.0, created_at, created_at
  FROM public.orders ORDER BY created_at;
`

func execOn(t *testing.T, url, statements string) {
	t.Helper()
	conn, err := pgx.Connect(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	if _, err := conn.Exec(context.Background(), statements); err != nil {
		t.Fatalf("%v", err)
	}
}

func queryOn(t *testing.T, url, q string) string {
	t.Helper()
	conn, err := pgx.Connect(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	var s string
	if err := conn.QueryRow(context.Background(), q).Scan(&s); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return s
}

func postJSON(t *testing.T, url string, headers map[string]string, body any) (int, map[string]any) {
	t.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest("POST", url, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func writeImport(t *testing.T, sql string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "import.sql")
	if err := os.WriteFile(p, []byte(sql), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestServeImportsOnce(t *testing.T) {
	if now := time.Now().In(time.FixedZone("IST", 5*3600+1800)); now.Hour() == 23 && now.Minute() == 59 {
		t.Skip("the imported shop is closed in the last minute of Sidhpura's day")
	}
	url := pgtest.URL(t)
	execOn(t, url, sidhpuraOldTables)
	file := writeImport(t, sidhpuraImport)
	vars := map[string]string{"DATABASE_URL": url, "ENGINE_TEST_AUTH": "1", "ADMIN_STAFF": "owner@test.in",
		"ADMIN_PIN": "4321", "ENGINE_IMPORT_SQL": file}
	base := serveFor(t, vars)

	// The imported rows are the app's: the shop the seed's products name,
	// and the 42 orders, by their codes.
	driveSidhpura(t, base)
	owner := map[string]string{"X-Test-User": `{"email": "owner@test.in", "name": "Owner"}`}
	var order map[string]any
	if code, err := getJSON(base+"/api/c/orders/0d000000-0000-0000-0000-000000000042", owner, &order); err != nil || code != 200 ||
		order["order_code"] != "AD-1042" || order["status"] != "delivered" || order["grand_total"] != 1680.0 {
		t.Fatalf("an imported order: %d %v %v", code, err, order)
	}
	// The next order a customer places takes the code after the imported ones.
	var page struct {
		Items []map[string]any `json:"items"`
	}
	getJSON(base+"/api/c/products?limit=1", nil, &page)
	asha := map[string]string{"X-Test-User": `{"email": "asha@test.in", "name": "Asha", "phone": "9123456789"}`}
	code, placed := postJSON(t, base+"/api/c/orders/checkout", asha, map[string]any{
		"shop": "tanya-agency", "customer_name": "Asha", "customer_phone": "9123456789", "fulfilment": "pickup",
		"payment_method": "cod", "items": []map[string]any{{"product": page.Items[0]["id"], "qty": 1}},
	})
	if code != 201 || placed["order_code"] != "AD-1043" {
		t.Fatalf("the first order after the import: %d %v", code, placed)
	}

	// A second boot of the same file, as the release's next pod: nothing.
	serveFor(t, vars)
	if n := queryOn(t, url, `SELECT count(*)::text FROM app.orders`); n != "43" {
		t.Fatalf("%s orders after a second boot, want 43", n)
	}
	if n := queryOn(t, url, `SELECT count(*)::text FROM engine.migrations WHERE import_sha256 IS NOT NULL`); n != "1" {
		t.Fatalf("%s imports recorded, want 1", n)
	}
	if n := queryOn(t, url, `SELECT count(*)::text FROM public.orders`); n != "42" {
		t.Fatalf("the old orders: %s", n)
	}
}

func TestABrokenImportStopsTheBoot(t *testing.T) {
	url := pgtest.URL(t)
	execOn(t, url, sidhpuraOldTables)
	file := writeImport(t, sidhpuraImport+"\nINSERT INTO app.orders (id) SELECT id::text FROM public.orderz;\n")
	s, err := readSettings(sidhpura, env(map[string]string{"DATABASE_URL": url, "PORT": freePort(t), "ENGINE_IMPORT_SQL": file}))
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	done := make(chan error, 1)
	go func() { done <- serveUntil(context.Background(), s, slog.New(slog.NewTextHandler(&logs, nil))) }()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), file+", line 11: relation \"public.orderz\" does not exist") {
			t.Fatalf("the boot stopped with %v", err)
		}
	case <-time.After(60 * time.Second):
		t.Fatal("a broken import did not stop the boot")
	}
	if n := queryOn(t, url, `SELECT count(*)::text FROM app.orders`); n != "0" {
		t.Fatalf("%s orders after a broken import", n)
	}
	if strings.Contains(logs.String(), "trying again") {
		t.Fatalf("a broken import was tried again: %s", logs.String())
	}
}

func TestTheImportsSettings(t *testing.T) {
	file := writeImport(t, sidhpuraImport)
	s, err := readSettings(sidhpura, env(map[string]string{"DATABASE_URL": "postgres://x@127.0.0.1/x", "ENGINE_IMPORT_SQL": file}))
	if err != nil || string(s.importSQL) != sidhpuraImport || s.importMissing {
		t.Fatalf("an import: %v %v", err, s.importMissing)
	}
	// The image names /app/import.sql, there only while an app moves over.
	missing := filepath.Join(t.TempDir(), "import.sql")
	s, err = readSettings(sidhpura, env(map[string]string{"DATABASE_URL": "postgres://x@127.0.0.1/x", "ENGINE_IMPORT_SQL": missing}))
	if err != nil || s.importSQL != nil || !s.importMissing {
		t.Fatalf("no file: %v %+v", err, s)
	}
	if _, err := readSettings(sidhpura, env(map[string]string{"ENGINE_IMPORT_SQL": file})); err == nil ||
		!strings.Contains(err.Error(), "no DATABASE_URL") {
		t.Fatalf("an import with no database: %v", err)
	}
	if _, err := readSettings(sidhpura, env(map[string]string{"DATABASE_URL": "postgres://x@127.0.0.1/x", "ENGINE_IMPORT_SQL": t.TempDir()})); err == nil ||
		!strings.Contains(err.Error(), "cannot be read") {
		t.Fatalf("an import that is a directory: %v", err)
	}
	// With no file there, serve says so once and boots.
	var logs bytes.Buffer
	s, _ = readSettings(sidhpura, env(map[string]string{"PORT": freePort(t), "ENGINE_IMPORT_SQL": missing}))
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = serveUntil(ctx, s, slog.New(slog.NewTextHandler(&logs, nil)))
	if !strings.Contains(logs.String(), "no import") {
		t.Fatalf("no import was not said: %s", logs.String())
	}
}

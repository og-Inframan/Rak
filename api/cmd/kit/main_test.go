package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/og-inframan/rak/api/cmd/internal/serve"
	"github.com/og-inframan/rak/api/internal/kit"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func settings(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func kitSettings(dbURL string, port int) map[string]string {
	return map[string]string{
		"DATABASE_URL":         dbURL,
		"KIT_PUBLIC_URL":       "https://kit.example",
		"KIT_KEY_SECRET":       strings.Repeat("k", 40),
		"GOOGLE_CLIENT_ID":     "client.apps.googleusercontent.com",
		"GOOGLE_CLIENT_SECRET": "shh",
		"FAST2SMS_API_KEY":     "f2s",
		"PORT":                 fmt.Sprint(port),
	}
}

func TestTheKitRefusesToStartWithoutItsSettings(t *testing.T) {
	err := run(context.Background(), settings(nil), quiet)
	var bad *serve.SettingsError
	if !errors.As(err, &bad) {
		t.Fatalf("%v", err)
	}
	for _, name := range []string{"DATABASE_URL", "KIT_PUBLIC_URL", "KIT_KEY_SECRET", "GOOGLE_CLIENT_ID", "GOOGLE_CLIENT_SECRET", "FAST2SMS_API_KEY"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("does not say %s: %v", name, err)
		}
	}
	err = run(context.Background(), settings(kitSettings("::not a url::", 8080)), quiet)
	if !errors.As(err, &bad) || !strings.Contains(err.Error(), "DATABASE_URL") {
		t.Fatalf("a database URL that cannot be read: %v", err)
	}
	// A rate that is not a whole number of paise is a setting that is
	// wrong, said with the others.
	m := kitSettings("postgres://localhost/rak", 8080)
	m["RAK_SMS_PAISE"] = "0.25"
	m["RAK_PAISE_PER_CREDIT"] = "-1"
	delete(m, "FAST2SMS_API_KEY")
	err = run(context.Background(), settings(m), quiet)
	if !errors.As(err, &bad) {
		t.Fatalf("bad rates: %v", err)
	}
	for _, name := range []string{"RAK_SMS_PAISE", "RAK_PAISE_PER_CREDIT", "FAST2SMS_API_KEY"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("does not say %s: %v", name, err)
		}
	}
}

func TestTheKitsRates(t *testing.T) {
	r, err := ratesFrom(settings(nil))
	if err != nil || r != plans.DefaultRates {
		t.Fatalf("no settings: %+v %v, want the defaults", r, err)
	}
	r, err = ratesFrom(settings(map[string]string{"RAK_SMS_PAISE": " 40 ", "RAK_PAISE_PER_DOLLAR": "9000", "RAK_PAISE_PER_CREDIT": "500"}))
	if err != nil || r != (plans.Rates{SMSPaise: 40, PaisePerDollar: 9000, PaisePerCredit: 500}) {
		t.Fatalf("every rate: %+v %v", r, err)
	}
	r, err = ratesFrom(settings(map[string]string{"RAK_SMS_PAISE": "30"}))
	if err != nil || r.SMSPaise != 30 || r.PaisePerCredit != plans.DefaultRates.PaisePerCredit || r.PaisePerDollar != plans.DefaultRates.PaisePerDollar {
		t.Fatalf("one rate: %+v %v", r, err)
	}
	for _, bad := range []string{"0", "-5", "abc", "2.5"} {
		if _, err := ratesFrom(settings(map[string]string{"RAK_PAISE_PER_DOLLAR": bad})); err == nil || !strings.Contains(err.Error(), "RAK_PAISE_PER_DOLLAR") {
			t.Errorf("RAK_PAISE_PER_DOLLAR=%q: %v", bad, err)
		}
	}
}

func TestTheBillingPoolIsSmall(t *testing.T) {
	for in, want := range map[string]string{
		"postgres://rak:pw@db:5432/rak?sslmode=require": "postgres://rak:pw@db:5432/rak?pool_max_conns=2&sslmode=require",
		"postgresql://db/rak":                           "postgresql://db/rak?pool_max_conns=2",
		"postgres://db/rak?pool_max_conns=7":            "postgres://db/rak?pool_max_conns=7",
		"host=db dbname=rak sslmode=require":            "host=db dbname=rak sslmode=require pool_max_conns=2",
		"postgres://r%40k:p%2Fw@db/rak?sslmode=disable": "postgres://r%40k:p%2Fw@db/rak?pool_max_conns=2&sslmode=disable",
	} {
		got := withPoolMax(in, 2)
		if got != want {
			t.Errorf("withPoolMax(%q) = %q, want %q", in, got, want)
		}
		cfg, err := pgxpool.ParseConfig(got)
		if err != nil {
			t.Errorf("%q does not parse: %v", got, err)
			continue
		}
		if !strings.Contains(in, "pool_max_conns") && cfg.MaxConns != 2 {
			t.Errorf("%q keeps %d connections, want 2", got, cfg.MaxConns)
		}
	}
}

func TestTheKitMigratesAndServes(t *testing.T) {
	base := os.Getenv("RAK_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("RAK_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("rak_kit_cmd_test_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
		_ = admin.Close(context.Background())
	})
	u, _ := url.Parse(base)
	u.Path = "/" + name
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()

	runCtx, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- run(runCtx, settings(kitSettings(u.String(), port)), quiet) }()
	base = fmt.Sprintf("http://127.0.0.1:%d", port)
	deadline := time.Now().Add(30 * time.Second)
	for {
		resp, err := http.Get(base + "/healthz")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				break
			}
		}
		select {
		case err := <-done:
			t.Fatalf("the kit stopped: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("the kit did not answer: %v", err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	// Its tables are made.
	conn, err := pgx.Connect(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	var n int
	if err := conn.QueryRow(ctx, "SELECT count(*) FROM kit_migrations").Scan(&n); err != nil || n == 0 {
		t.Fatalf("migrations recorded: %d %v", n, err)
	}
	// One-time codes are wired: a send with no key is the key's refusal
	// (401), not 503.
	if status := post(t, base+"/v1/otp/send", "", `{"phone":"9876543210"}`); status != http.StatusUnauthorized {
		t.Fatalf("OTP with no key: %d", status)
	}
	// The kit opens RAK's store for its billing, as the mcp server does,
	// which migrates RAK's tables: the directory reads them at once, and an
	// app RAK has no project for is a key that is wrong (401).
	if err := conn.QueryRow(ctx, "SELECT count(*) FROM rak_schema_migrations").Scan(&n); err != nil || n == 0 {
		t.Fatalf("RAK's migrations recorded: %d %v", n, err)
	}
	key := kit.AppKey([]byte(strings.Repeat("k", 40)), "nobody")
	exchange := `{"code":"x","code_verifier":"y"}`
	if status := post(t, base+"/v1/auth/google/exchange", key, exchange); status != http.StatusUnauthorized {
		t.Fatalf("an app RAK has no project for: %d", status)
	}
	// A second store opened beside it (the api's) finds nothing to migrate.
	st, err := store.OpenPostgres(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	st.Close()

	stop()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("the kit shut down with %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the kit did not shut down")
	}
}

func post(t *testing.T, u, key, body string) int {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, u, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

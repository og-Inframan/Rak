package serve

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestAPoolKeepsFewConnectionsAndLetsIdleOnesGo(t *testing.T) {
	for in, want := range map[string]string{
		"postgres://rak:pw@db:5432/rak?sslmode=require": "postgres://rak:pw@db:5432/rak?pool_max_conn_idle_time=1m0s&pool_max_conns=2&sslmode=require",
		"postgresql://db/rak":                           "postgresql://db/rak?pool_max_conn_idle_time=1m0s&pool_max_conns=2",
		"postgres://db/rak?pool_max_conns=7":            "postgres://db/rak?pool_max_conn_idle_time=1m0s&pool_max_conns=7",
		"host=db dbname=rak sslmode=require":            "host=db dbname=rak sslmode=require pool_max_conns=2 pool_max_conn_idle_time=1m0s",
		"postgres://r%40k:p%2Fw@db/rak?sslmode=disable": "postgres://r%40k:p%2Fw@db/rak?pool_max_conn_idle_time=1m0s&pool_max_conns=2&sslmode=disable",
	} {
		got := Pool(in, 2)
		if got != want {
			t.Errorf("Pool(%q) = %q, want %q", in, got, want)
		}
		cfg, err := pgxpool.ParseConfig(got)
		if err != nil {
			t.Errorf("%q does not parse: %v", got, err)
			continue
		}
		if !strings.Contains(in, "pool_max_conns") && cfg.MaxConns != 2 {
			t.Errorf("%q keeps %d connections, want 2", got, cfg.MaxConns)
		}
		if cfg.MaxConnIdleTime != PoolIdle {
			t.Errorf("%q keeps an idle connection %s, want %s", got, cfg.MaxConnIdleTime, PoolIdle)
		}
	}
}

func TestAURLThatCannotBeReadIsLeftForItsOpeningToRefuse(t *testing.T) {
	for _, bad := range []string{"::not a url::", "postgres://db:notaport/rak"} {
		if got := Pool(bad, 2); got != bad {
			t.Errorf("Pool(%q) = %q, want it unchanged", bad, got)
		}
	}
}

func TestThePoolsFitTheSmallestDatabase(t *testing.T) {
	// Two replicas each of the api, the mcp server and the kit, on the
	// smallest tier's 20 connections, 3 of them the superuser's and 1 the
	// operator's.
	if got := 2 * (APIConns + MCPConns + KitConns + KitBillingConns); got > 20-3-1 {
		t.Fatalf("RAK's pods keep %d connections at most, more than the smallest database gives them", got)
	}
}

func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	return addr
}

func get(t *testing.T, url string) (int, string, http.Header) {
	t.Helper()
	var resp *http.Response
	var err error
	for i := 0; i < 50; i++ {
		resp, err = http.Get(url)
		if err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), resp.Header
}

func TestAServerIsAliveAtOnceAndReadyOnceItsHandlerIs(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	addr := freeAddr(t)
	srv := Start(ctx, addr, slog.New(slog.NewTextHandler(io.Discard, nil)), time.Second)
	base := "http://" + addr

	if code, _, _ := get(t, base+"/healthz"); code != http.StatusOK {
		t.Fatalf("starting: /healthz = %d, want 200: the liveness check must pass while the database is waited for", code)
	}
	if code, _, _ := get(t, base+"/readyz"); code != http.StatusServiceUnavailable {
		t.Fatalf("starting: /readyz = %d, want 503", code)
	}
	code, body, h := get(t, base+"/api/projects")
	if code != http.StatusServiceUnavailable || h.Get("Retry-After") == "" || !strings.Contains(body, `"starting"`) {
		t.Fatalf("starting: a request = %d %q (Retry-After %q), want 503 starting", code, body, h.Get("Retry-After"))
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/projects", func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "projects") })
	srv.Ready(mux)
	if code, _, _ := get(t, base+"/readyz"); code != http.StatusOK {
		t.Fatalf("ready: /readyz = %d, want 200", code)
	}
	if code, body, _ := get(t, base+"/api/projects"); code != http.StatusOK || body != "projects" {
		t.Fatalf("ready: a request = %d %q, want the handler's answer", code, body)
	}
	if code, _, _ := get(t, base+"/healthz"); code != http.StatusOK {
		t.Fatalf("ready: /healthz = %d, want 200", code)
	}

	cancel()
	if err := srv.Wait(); err != nil {
		t.Fatalf("stopped with its context: %v, want nil", err)
	}
}

func TestAFailedStartStopsTheServer(t *testing.T) {
	addr := freeAddr(t)
	srv := Start(context.Background(), addr, slog.New(slog.NewTextHandler(io.Discard, nil)), time.Second)
	get(t, "http://"+addr+"/healthz")
	want := errors.New("the database could not be opened")
	if err := srv.Fail(want); !errors.Is(err, want) {
		t.Fatalf("Fail = %v, want %v", err, want)
	}
	if srv.Context().Err() == nil {
		t.Fatal("the server's context is still open after Fail")
	}
}

func TestAServerThatCannotListenEndsWhatWaitsOnIt(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	srv := Start(context.Background(), l.Addr().String(), slog.New(slog.NewTextHandler(io.Discard, nil)), time.Second)
	select {
	case <-srv.Context().Done():
	case <-time.After(5 * time.Second):
		t.Fatal("a server that could not listen left its context open: the database would be waited for, for nothing")
	}
	if err := srv.Fail(context.Canceled); err == nil || errors.Is(err, context.Canceled) {
		t.Fatalf("Fail = %v, want the listen error", err)
	}
}

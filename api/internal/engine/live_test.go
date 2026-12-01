package engine

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The tools client against the real thing: rak-engine built from this
// repository's engine/ (the api module never imports it) and run as RAK's
// engine service runs it, rak-engine tools.
func TestTheClientSpeaksTheEnginesTools(t *testing.T) {
	tools := liveTools(t)
	ctx := t.Context()

	good := "app: bakery\ncollections:\n  cakes:\n    fields:\n      name: text\n"
	if ps, err := tools.Check(ctx, good); err != nil || len(ps) != 0 {
		t.Fatalf("a good file: %v, %v", ps, err)
	}
	bad := "app: bakery\ncollections:\n  cakes:\n    fields:\n      name: {type: nonsense}\n"
	ps, err := tools.Check(ctx, bad)
	if err != nil || len(ps) == 0 || ps[0].Message == "" || !strings.Contains(ps[0].Path, "cakes") {
		t.Fatalf("a bad file: %+v, %v", ps, err)
	}

	client, ps, err := tools.Client(ctx, good)
	if err != nil || len(ps) != 0 || !strings.Contains(client, "export class EngineError") {
		t.Fatalf("the client: %v, %v\n%.300s", ps, err, client)
	}
	if client, ps, err := tools.Client(ctx, bad); err != nil || client != "" || len(ps) == 0 {
		t.Fatalf("the client of a bad file: %q, %v, %v", client, ps, err)
	}

	format, err := tools.Format(ctx)
	want, rerr := os.ReadFile(filepath.Join(engineSource(t), "FORMAT.md"))
	if err != nil || rerr != nil || format != string(want) {
		t.Fatalf("the format: %v, %v (%d characters, FORMAT.md %d)", err, rerr, len(format), len(want))
	}

	// A file whose request the tools would refuse is refused here first.
	if _, err := tools.Check(ctx, strings.Repeat("\"\n", 300<<10)); err != ErrTooLarge {
		t.Fatalf("a file of 600 KiB of newlines and quotes: %v", err)
	}
}

func engineSource(t *testing.T) string {
	t.Helper()
	src, err := filepath.Abs(filepath.Join("..", "..", "..", "engine"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(src, "cmd", "rak-engine")); err != nil {
		t.Skip("no engine/cmd/rak-engine in this tree")
	}
	return src
}

// liveTools is a client of rak-engine tools, built and started for the test.
func liveTools(t *testing.T) *Tools {
	t.Helper()
	if testing.Short() {
		t.Skip("-short: the engine is not built")
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go")
	}
	src := engineSource(t)
	bin := filepath.Join(t.TempDir(), "rak-engine")
	build := exec.Command(goBin, "build", "-o", bin, "./cmd/rak-engine")
	build.Dir = src
	build.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0", "GOFLAGS=-mod=readonly")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building rak-engine: %v\n%s", err, out)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, bin, "tools")
	cmd.Env = append(os.Environ(), fmt.Sprintf("PORT=%d", port))
	if err := cmd.Start(); err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		_ = cmd.Wait()
	})
	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	deadline := time.Now().Add(20 * time.Second)
	for {
		resp, err := http.Get(base + "/healthz")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("rak-engine tools did not answer /healthz: %v", err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	tools, err := NewTools(base, nil)
	if err != nil {
		t.Fatal(err)
	}
	return tools
}

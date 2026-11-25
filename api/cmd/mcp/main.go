// Command mcp is the MCP server RAK's planner agent calls. It is a service of
// its own, from the api's image, so the planner (which the api calls) and the
// server it calls make no cycle of connections.
//
// The api binary runs it too where RAK_ROLE=mcp (serve.RoleEnv).
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/og-inframan/rak/api/cmd/internal/serve"
)

func main() {
	log := serve.Logger("rak-mcp")
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	serve.Exit(log, serve.MCP(ctx, os.Getenv, log))
}

#!/bin/sh
# The toolchain of RAK's own builder agent (builder/AGENT.md), as the
# template's .rak/tc.sh is a customer app's builder's. A run's container has
# no Node and no Go and cannot install packages, so this downloads them once
# into /workspace/.toolchain (git ignores it) and runs a command with them,
# its output plain and short:
#
#   sh builder/tc.sh setup                                   # once a run: Node, Go, web's npm ci, the Go modules
#   sh builder/tc.sh sh -c 'cd api && go test ./internal/store/'
#   sh builder/tc.sh sh -c 'cd web && npx vitest run src/pages/project/SpecCard.test.jsx'
#
# Node and Go are the versions RAK's images build with (web/Dockerfile's
# node:22, api/Dockerfile's golang:1.26.11) and the template's tc.sh
# downloads; planners_test.go holds the two scripts to the same ones.
set -eu
W=${TC_WORKSPACE:-/workspace} # the run's checkout; another only to try the script elsewhere
T=$W/.toolchain
mkdir -p "$T"
grep -qx '/.toolchain/' "$W/.git/info/exclude" 2>/dev/null || echo '/.toolchain/' >> "$W/.git/info/exclude"
[ -x "$T/node/bin/node" ] || { curl -fsSL https://unofficial-builds.nodejs.org/download/release/v22.23.5/node-v22.23.5-linux-x64-musl.tar.gz | tar -xz -C "$T" && mv "$T/node-v22.23.5-linux-x64-musl" "$T/node"; }
[ -x "$T/go/bin/go" ] || curl -fsSL https://dl.google.com/go/go1.26.11.linux-amd64.tar.gz | tar -xz -C "$T"
export PATH="$T/node/bin:$T/go/bin:$PATH" GOTOOLCHAIN=local GOWORK=off GOPATH="$T/gopath" GOCACHE="$T/gocache" GOFLAGS=-buildvcs=false CGO_ENABLED=0
export npm_config_cache="$T/npm-cache" npm_config_fund=false npm_config_audit=false npm_config_update_notifier=false npm_config_loglevel=error
# Test output without colours, spinners or watch mode, and Testing Library's
# DOM dumps cut short: every line of it is read, and paid for, again.
export NO_COLOR=1 FORCE_COLOR=0 CI=1 DEBUG_PRINT_LIMIT=1500
if [ "${1:-}" = setup ]; then
	[ -d "$W/web/node_modules" ] || (cd "$W/web" && npm ci)
	(cd "$W/api" && go mod download)
	(cd "$W/evals" && go mod download)
	echo "Node $(node --version), $(go version | cut -d' ' -f3), packages installed."
	exit 0
fi
[ "$#" -gt 0 ] || { echo "usage: sh builder/tc.sh setup | sh builder/tc.sh <command> [args…]" >&2; exit 2; }
exec "$@"

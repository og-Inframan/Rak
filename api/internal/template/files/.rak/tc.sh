#!/bin/sh
# The builder's toolchain, which RAK keeps. A run's container has no Node and
# no Go and cannot install packages, so this downloads them once into
# /workspace/.toolchain (git ignores it) and runs a command with them, its
# output plain and short:
#
#   sh .rak/tc.sh setup                              # once a run: downloads, npm ci, go mod download
#   sh .rak/tc.sh setup frontend                     # Node alone, for a step of the frontend alone
#   sh .rak/tc.sh sh -c 'cd backend && go test ./...'
set -eu
# Go is downloaded once a command needs it: never for `setup frontend`.
go_too=1
[ "${1:-} ${2:-}" != "setup frontend" ] || go_too=0
W=/workspace
# Nor for an app whose server is rak-engine: its backend is app.yaml alone.
[ -f "$W/backend/go.mod" ] || go_too=0
T=$W/.toolchain
mkdir -p "$T"
grep -qx '/.toolchain/' "$W/.git/info/exclude" 2>/dev/null || echo '/.toolchain/' >> "$W/.git/info/exclude"
[ -x "$T/node/bin/node" ] || { curl -fsSL https://unofficial-builds.nodejs.org/download/release/v22.23.5/node-v22.23.5-linux-x64-musl.tar.gz | tar -xz -C "$T" && mv "$T/node-v22.23.5-linux-x64-musl" "$T/node"; }
[ "$go_too" = 0 ] || [ -x "$T/go/bin/go" ] || curl -fsSL https://dl.google.com/go/go1.26.11.linux-amd64.tar.gz | tar -xz -C "$T"
export PATH="$T/node/bin:$T/go/bin:$PATH" GOTOOLCHAIN=local GOPATH="$T/gopath" GOCACHE="$T/gocache" GOFLAGS=-buildvcs=false CGO_ENABLED=0
export npm_config_cache="$T/npm-cache" npm_config_fund=false npm_config_audit=false npm_config_update_notifier=false npm_config_loglevel=error
export IMPECCABLE_HOME="$T/impeccable" IMPECCABLE_NO_TELEMETRY=1 IMPECCABLE_NO_UPDATE_CHECK=1
# Test output without colours, spinners or watch mode, and Testing Library's
# DOM dumps cut short: every line of it is read, and paid for, again.
export NO_COLOR=1 FORCE_COLOR=0 CI=1 DEBUG_PRINT_LIMIT=1500
if [ "${1:-}" = setup ]; then
	[ -d "$W/frontend/node_modules" ] || (cd "$W/frontend" && npm ci)
	if [ "$go_too" = 0 ]; then
		echo "Node $(node --version), the frontend's packages installed."
		exit 0
	fi
	(cd "$W/backend" && go mod download)
	echo "Node $(node --version), $(go version | cut -d' ' -f3), packages installed."
	exit 0
fi
[ "$#" -gt 0 ] || { echo "usage: sh .rak/tc.sh setup | sh .rak/tc.sh <command> [args…]" >&2; exit 2; }
exec "$@"

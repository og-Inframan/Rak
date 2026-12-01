#!/bin/sh
# The app's engine in your run, which RAK keeps: boots rak-engine on
# backend/app.yaml on this run's own loopback, so you can reproduce a bug
# and see your fix work before you publish it, signed in as test people.
#
#   sh .rak/engine.sh start             # boots it (Postgres where the run has it), waits until it is ready
#   sh .rak/engine.sh start --memory    # its data in memory: a fresh engine, a second faster
#   sh .rak/engine.sh start --frontend  # also serves frontend/dist, built first with the toolchain
#   sh .rak/engine.sh restart           # after an edit of app.yaml: boots it again (its rows kept on Postgres)
#   sh .rak/engine.sh signin owner      # prints a Cookie header signing in a test person
#   sh .rak/engine.sh header owner      # prints an X-Test-User header signing in a test person
#   sh .rak/engine.sh cookie owner      # prints the same sign-in as name=value (inframan-browser's -cookie)
#   sh .rak/engine.sh logs [n]          # the engine's last n lines (80)
#   sh .rak/engine.sh url | stop | status
#
# Test people (signin): customer, customer2, delivery, shopkeeper, and owner,
# who is the app's staff (ADMIN_STAFF). Each is a real sign-in of the app's,
# as a phone's code makes, never sent anywhere:
#
#   C=$(sh .rak/engine.sh signin delivery)
#   curl -sS -H "$C" -H 'Content-Type: application/json' -d '{"name": "Ravi"}' "$(sh .rak/engine.sh url)/api/c/partner_accounts"
#   inframan-browser screenshot "$(sh .rak/engine.sh url)/api/_local/signin?persona=owner&next=/admin/c/partners"
#   inframan-browser screenshot -header "$(sh .rak/engine.sh header owner)" "$(sh .rak/engine.sh url)/admin"
#
# The engine is RAK's (rak_engine_binary hands it over the run's own way to
# its tools, the pod's loopback: no credential is in the workspace), kept
# outside the workspace, and a test sign-in (its route, and the X-Test-User
# header of ENGINE_TEST_AUTH) is served on loopback alone: no released app has
# one, as the engine refuses either beyond loopback. It prints a line or two, and where the engine does
# not boot, why (its health's error and its log's tail).
set -eu
W=$(cd "$(dirname "$0")/.." && pwd)
Y=$W/backend/app.yaml
TOOLS=${RAK_TOOLS_URL:-http://127.0.0.1:7003/mcp/rak}
PORT=${ENGINE_PORT:-8787}
URL=http://127.0.0.1:$PORT
D=${TMPDIR:-/tmp}/rak-engine
CACHE=${XDG_CACHE_HOME:-${HOME:-/tmp}/.cache}/rak-engine
mkdir -p "$D" "$CACHE"
PID=$D/engine.pid
LOG=$D/engine.log

say() { echo "engine.sh: $*" >&2; }

running() { [ -f "$PID" ] && kill -0 "$(cat "$PID")" 2>/dev/null; }

# call name args.json → the tool's structuredContent, or exits saying why.
call() {
	req=$D/req.json ans=$D/answer.json
	jq -n --arg n "$1" --slurpfile a "$2" '{jsonrpc: "2.0", id: 1, method: "tools/call", params: {name: $n, arguments: $a[0]}}' > "$req"
	code=$(curl -sS --noproxy '*' -o "$ans" -w '%{http_code}' -H 'Content-Type: application/json' \
		-H 'Accept: application/json, text/event-stream' --data-binary "@$req" "$TOOLS") ||
		{ say "RAK's tools could not be reached, so the engine cannot be fetched"; exit 1; }
	if grep -q '^data: ' "$ans"; then
		sed -n 's/^data: //p' "$ans" | tail -n 1 > "$ans.one" && mv "$ans.one" "$ans"
	fi
	jq -e . "$ans" > /dev/null 2>&1 || { say "RAK's tools answered $code with no JSON"; head -c 400 "$ans" >&2; echo >&2; exit 1; }
	if jq -e '.error' "$ans" > /dev/null; then say "$(jq -r '.error.message' "$ans")"; exit 1; fi
	if jq -e '.result.isError == true' "$ans" > /dev/null; then say "$(jq -r '.result.content[]?.text' "$ans")"; exit 1; fi
	jq -c '.result.structuredContent // (.result.content[0].text | fromjson)' "$ans"
}

# binary is the engine's path, fetched once, a chunk at a time, and checked.
binary() {
	if [ -n "${RAK_ENGINE_BIN:-}" ]; then echo "$RAK_ENGINE_BIN"; return; fi
	for b in "$CACHE"/*/rak-engine; do [ -x "$b" ] && { echo "$b"; return; }; done
	gz=$D/rak-engine.gz.part
	: > "$gz"
	off=0 sum=
	while :; do
		echo "{\"offset\": $off}" > "$D/args.json"
		c=$(call engine_binary "$D/args.json")
		echo "$c" | jq -r '.data' | base64 -d >> "$gz"
		sum=$(echo "$c" | jq -r '.sha256')
		off=$(echo "$c" | jq -r '.offset + .length')
		[ "$(echo "$c" | jq -r '.done')" = true ] && break
	done
	[ "$(sha256sum "$gz" | cut -d' ' -f1)" = "$sum" ] || { say "the engine fetched does not match its checksum: run it again"; rm -f "$gz"; exit 1; }
	mkdir -p "$CACHE/$sum"
	gunzip -c "$gz" > "$CACHE/$sum/rak-engine.part" && chmod +x "$CACHE/$sum/rak-engine.part" && mv "$CACHE/$sum/rak-engine.part" "$CACHE/$sum/rak-engine"
	rm -f "$gz"
	echo "$CACHE/$sum/rak-engine"
}

health() { curl -sS --noproxy '*' --max-time 3 "$URL/api/health" 2>/dev/null || true; }

stop() {
	if running; then
		kill "$(cat "$PID")" 2>/dev/null || true
		i=0
		while running && [ $i -lt 50 ]; do sleep 0.2; i=$((i + 1)); done
		running && kill -9 "$(cat "$PID")" 2>/dev/null || true
	fi
	rm -f "$PID"
}

start() {
	memory=0 front=0
	for a in "$@"; do
		case $a in
		--memory) memory=1 ;;
		--frontend) front=1 ;;
		*) say "start takes --memory and --frontend, not $a"; exit 2 ;;
		esac
	done
	[ -f "$Y" ] || { say "there is no backend/app.yaml: this app's server is not rak-engine"; exit 1; }
	stop
	bin=$(binary)
	db=
	if [ $memory = 0 ] && command -v inframan-postgres > /dev/null 2>&1; then
		inframan-postgres start > /dev/null 2>&1 || true
		db=$(inframan-postgres url 2>/dev/null || true)
	fi
	if [ $memory = 1 ]; then : > "$D/memory"; else rm -f "$D/memory"; fi
	site=
	if [ $front = 1 ]; then
		sh "$W/.rak/tc.sh" quiet sh -c 'cd frontend && npm ci && npm run build' || { say "the frontend did not build"; exit 1; }
	fi
	[ -f "$W/frontend/dist/index.html" ] && site=$W/frontend/dist
	# Never a released app's Kit: the test people sign in here.
	env -u RAK_KIT_URL -u RAK_KIT_KEY PORT="$PORT" ENGINE_HOST=127.0.0.1 ENGINE_LOCAL_SIGNIN=1 ENGINE_TEST_AUTH=1 \
		DATABASE_URL="$db" ENGINE_FRONTEND_DIR="$site" APP_PUBLIC_URL="$URL" \
		nohup "$bin" serve "$Y" > "$LOG" 2>&1 &
	echo $! > "$PID"
	i=0
	while [ $i -lt 120 ]; do
		h=$(health)
		case $h in
		*'"database":"ready"'* | *'"database": "ready"'*)
			where="Postgres"
			[ -n "$db" ] || where="memory"
			echo "The engine is ready at $URL (its data in $where). Sign in: sh .rak/engine.sh signin <customer|customer2|delivery|shopkeeper|owner>."
			return 0 ;;
		*'"database":"failed"'* | *'"database": "failed"'*)
			say "the engine could not boot on backend/app.yaml:"
			echo "$h" | jq -r '.error // empty' >&2
			exit 1 ;;
		esac
		if ! running; then
			say "the engine stopped as it started:"
			tail -n 30 "$LOG" >&2
			exit 1
		fi
		sleep 0.5
		i=$((i + 1))
	done
	say "the engine was not ready within a minute; its log's last lines:"
	tail -n 30 "$LOG" >&2
	exit 1
}

signin() {
	running || { say "the engine is not running: sh .rak/engine.sh start"; exit 1; }
	p=${1:-customer}
	ans=$(curl -sS --noproxy '*' "$URL/api/_local/signin?persona=$p") || { say "the engine did not answer"; exit 1; }
	c=$(echo "$ans" | jq -r '.cookie // empty')
	[ -n "$c" ] || { say "$(echo "$ans" | jq -r '.error // "no sign-in"')"; exit 1; }
	if [ "${2:-}" = bare ]; then echo "$c"; else echo "Cookie: $c"; fi
}

# header prints an X-Test-User header that signs a test person in, as its
# sign-in does: for a browser's every request (inframan-browser's -header).
header() {
	running || { say "the engine is not running: sh .rak/engine.sh start"; exit 1; }
	p=${1:-customer}
	ans=$(curl -sS --noproxy '*' "$URL/api/_local/signin?persona=$p") || { say "the engine did not answer"; exit 1; }
	phone=$(echo "$ans" | jq -r '.phone // empty')
	[ -n "$phone" ] || { say "$(echo "$ans" | jq -r '.error // "no sign-in"')"; exit 1; }
	echo "X-Test-User: $(echo "$ans" | jq -c '{phone: .phone, name: .name}')"
}

case ${1:-} in
start) shift; start "$@" ;;
restart)
	shift
	if [ -f "$D/memory" ]; then start --memory "$@"; else start "$@"; fi ;;
stop) stop; echo "The engine is stopped." ;;
status) if running; then echo "running at $URL: $(health)"; else echo "not running"; fi ;;
url) echo "$URL" ;;
signin) shift; signin "${1:-customer}" ;;
cookie) shift; signin "${1:-customer}" bare ;;
header) shift; header "$@" ;;
logs) tail -n "${2:-80}" "$LOG" 2>/dev/null || say "the engine has not run yet" ;;
*) say "start [--memory] [--frontend], restart, signin <person>, cookie <person>, header <person>, logs [n], url, status or stop"; exit 2 ;;
esac

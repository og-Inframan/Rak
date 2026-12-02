#!/bin/sh
# The builder's toolchain, which RAK keeps. A run's container has no Node and
# no Go and cannot install packages, so this downloads them once into
# /workspace/.toolchain (git ignores it) and runs a command with them, its
# output plain and short:
#
#   sh .rak/tc.sh setup                              # once a run: downloads, npm ci, go mod download
#   sh .rak/tc.sh setup frontend                     # Node alone, for a step of the frontend alone
#   sh .rak/tc.sh check                              # every gate before a pull request, a line each (lint first)
#   sh .rak/tc.sh check frontend                     # the frontend's gates alone, no Go (an engine app's /admin routes among them)
#   sh .rak/tc.sh detect                             # Impeccable's detector over frontend/src
#   sh .rak/tc.sh quiet sh -c 'cd frontend && npx vitest run src/App.test.jsx'
#   sh .rak/tc.sh sh -c 'cd backend && go test ./...'
#
# check, detect and quiet write a command's whole output to .toolchain/logs/
# and print a line where it passes; where it fails, the lines that say what
# failed, and which lines of the log they leave out. A command's output past
# 300 lines reaches the builder as its last 300 alone, and every line it does
# reach is paid for again at every turn: read the log by range, or grep it,
# rather than run the command again.
set -eu
# Go is downloaded once a command needs it: never for the frontend alone, nor
# for the detector.
go_too=1
case "${1:-} ${2:-}" in "setup frontend" | "check frontend") go_too=0 ;; esac
[ "${1:-}" != detect ] || go_too=0
W=$(cd "$(dirname "$0")/.." && pwd)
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
# DOM dumps cut short and uncoloured (COLORS, which it reads in place of
# NO_COLOR): every line of it is read, and paid for, again.
export NO_COLOR=1 FORCE_COLOR=0 CI=1 DEBUG_PRINT_LIMIT=1500 COLORS=false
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
[ "$#" -gt 0 ] || { echo "usage: sh .rak/tc.sh setup [frontend] | check [frontend] | detect | quiet <command> [args…] | <command> [args…]" >&2; exit 2; }

LOGS=$T/logs
ESC=$(printf '\033')

# logged LOG DIR COMMAND…: COMMAND run in DIR, its output and errors in LOG
# without colours; rc is how it exited and secs how long it took.
logged() {
	log=$1 dir=$2
	shift 2
	mkdir -p "$LOGS"
	start=$(date +%s)
	if (cd "$dir" && "$@") < /dev/null > "$log.raw" 2>&1; then rc=0; else rc=$?; fi
	secs=$(($(date +%s) - start))
	sed "s/$ESC\[[0-9;]*[A-Za-z]//g" "$log.raw" > "$log"
	rm -f "$log.raw"
}

# brief: what a passing command's log says of it in a line: vitest's count of
# tests, vite's build, go test's packages, else its last line.
BRIEF='
/^ +Tests +[0-9]/ { tests = $0 }
/built in [0-9]/ { built = $0 }
/^ok[ \t]/ { ok++ }
/[[]no test files[]]/ { none++ }
NF { last = $0 }
END {
	if (tests != "") s = tests
	else if (built != "") s = built
	else if (ok) s = ok " packages ok" (none ? ", " none " with no tests" : "")
	else if (all) s = last
	gsub(/[ \t]+/, " ", s); sub(/^ /, "", s); sub(/^[^A-Za-z0-9( ]+ /, "", s)
	if (length(s) > 160) s = substr(s, 1, 157) "..."
	print s
}'

# excerpt: the lines of a failed command's log that say what failed, max at
# most. vitest's failures each by its header, its message's first lines,
# its own code's frames and their code (a DOM dump and node_modules'
# frames left out); go test's without what passed; else the log's end.
# What it leaves out is named by its lines in the log.
EXCERPT='
function keep(s, at) { k++; kl[k] = s; kn[k] = at }
function frame(t) { return index(t, "❯ ") == 1 || t ~ /^at / }
function flush(upto) {
	if (from) keep("  ... lines " from "-" upto " of the log left out", from)
	from = 0
}
{ line[NR] = $0 }
END {
	n = NR; start = 0; mode = "tail"
	for (i = 1; i <= n; i++) if (index(line[i], "⎯⎯") && line[i] ~ /(Failed|Unhandled) /) { start = i; mode = "vitest"; break }
	if (!start) for (i = 1; i <= n; i++) if (line[i] ~ /^(--- FAIL|FAIL[ \t]|panic: |# [A-Za-z])/) { mode = "go"; break }
	if (mode == "vitest") {
		state = ""
		for (i = start; i <= n; i++) {
			l = line[i]; t = l; sub(/^[ \t]+/, "", t)
			if (index(l, "⎯⎯")) {
				flush(i - 1); state = ""
				if (l ~ /[A-Za-z]/) { keep(l, i); state = "msg"; m = 0 }
				continue
			}
			if (l ~ /^ FAIL /) { flush(i - 1); keep(l, i); state = "msg"; m = 0; continue }
			if (l ~ /^ +(Test Files|Tests|Errors) /) { flush(i - 1); keep(l, i); continue }
			if (t == "" || l ~ /^ +(Start at|Duration) /) continue
			if (frame(t)) { flush(i - 1); state = "frames"; if (!index(l, "node_modules/")) keep(l, i); continue }
			if (l ~ /^ +[0-9]+[|] / || l ~ /^ +[|] /) { keep(l, i); continue }
			if (state == "msg" && ++m > 12) { if (!from) from = i; continue }
			keep(l, i)
		}
		flush(n)
	} else if (mode == "go") {
		g = 0
		for (i = 1; i <= n; i++) {
			l = line[i]
			if (l ~ /^(FAIL|ok)[ \t]/ || l == "FAIL") g = 0
			if (l == "" || l == "PASS" || l ~ /^(ok|\?)[ \t]/ || l ~ /^=== (RUN|PAUSE|CONT|NAME)/ || l ~ /^ *--- (PASS|SKIP)/) continue
			if (l ~ /^goroutine [0-9]+ [[]/) { g = 1; gn = 0; keep(l, i); continue }
			if (g && ++gn > 10) { if (!from) from = i; continue }
			flush(i - 1)
			keep(l, i)
		}
		flush(n)
	} else {
		for (i = 1; i <= n; i++) {
			l = line[i]; t = l; sub(/^[ \t]+/, "", t)
			if (t == "" || (frame(t) && index(l, "node_modules/"))) continue
			keep(l, i)
		}
	}
	if (k <= max) { for (i = 1; i <= k; i++) print kl[i]; exit }
	if (mode == "tail") {
		print "  ... lines 1-" (kn[k - max + 1] - 1) " of the log left out"
		for (i = k - max + 1; i <= k; i++) print kl[i]
		exit
	}
	head = max - 12
	for (i = 1; i <= head; i++) print kl[i]
	print "  ... lines " kn[head + 1] "-" (kn[k - 11] - 1) " of the log left out"
	for (i = k - 11; i <= k; i++) print kl[i]
}'

# FINDINGS: the detector's findings, each rule's fix said once, paths
# from /workspace, its note on what it could not check left out.
FINDINGS='
function rel(s,   p) { while ((p = index(s, pre)) > 0) s = substr(s, 1, p - 1) substr(s, p + length(pre)); return s }
/ files scanned with regex matching only/ || /^Rules that need a parsed page/ || /^For the full check, scan/ { next }
/^[ \t]*$/ { next }
/^  line [0-9]+: [[]/ { rule = $0; sub(/^[^[]*[[]/, "", rule); sub(/[]].*$/, "", rule) }
/^    / && index($0, "→") { if (rule in said) next; said[rule] = 1 }
/ anti-patterns? found\./ || / advisory notes?\./ { end[++ne] = $0; next }
{ if (++k <= max) print rel($0); else cut++ }
END {
	if (cut) print "  ... " cut " more lines in the log"
	for (i = 1; i <= ne; i++) print end[i]
}'

# lines LOG: how many lines LOG has.
lines() { wc -l < "$1" | tr -d ' '; }

# gate NAME LOG DIR COMMAND…: one of check's gates, a line where it passes,
# what failed where it does not.
gate() {
	name=$1 file=$LOGS/$2.log dir=$3
	shift 3
	gates=$((gates + 1))
	logged "$file" "$dir" "$@"
	if [ "$rc" = 0 ]; then
		said=$(awk "$BRIEF" "$file")
		echo "ok    $name${said:+: $said} (${secs}s)"
		return 0
	fi
	failed="$failed${failed:+, }$name"
	echo "FAIL  $name (exit $rc, ${secs}s); its log, $(lines "$file") lines: ${file#"$W"/}"
	awk -v max=60 "$EXCERPT" "$file"
}

# detector: Impeccable's detector over frontend/src, its findings; drc is
# how it exited: 0 found nothing, 2 found something, else it could not run.
detector() {
	file=$LOGS/detector.log
	logged "$file" "$W" sh .rak/skills/impeccable/scripts/impeccable detect frontend/src
	drc=$rc
	case $drc in
	0)
		echo "ok    detector: nothing found in frontend/src (${secs}s)"
		awk -v pre="$W/" -v max=40 "$FINDINGS" "$file"
		;;
	2)
		echo "FAIL  detector: what it found in frontend/src, each rule's fix said once; its log: ${file#"$W"/}"
		awk -v pre="$W/" -v max=80 "$FINDINGS" "$file"
		;;
	*)
		echo "--    detector could not run (exit $drc): say so in the pull request. Its last lines:"
		grep -v '^[[:space:]]*$' "$file" | tail -n 3 | sed 's/^/      /'
		;;
	esac
}

case $1 in
check)
	failed="" gates=0
	if [ -f "$W/frontend/package.json" ]; then
		[ -d "$W/frontend/node_modules" ] || gate "npm ci" npm-ci "$W/frontend" npm ci
		# Its lint first, errors alone (frontend/eslint.config.js): what passes
		# the build and the tests and still breaks a screen. An app made before
		# it has no lint script, and no such gate.
		if grep -q '"lint":' "$W/frontend/package.json"; then
			gate "npm run lint" npm-lint "$W/frontend" npm run lint -- --quiet
		fi
		gate "npm test" npm-test "$W/frontend" npm test
		gate "npm run build" npm-build "$W/frontend" npm run build
	fi
	# An engine app's pages at /admin, where the engine answers: one this run
	# added fails, one from before is named (.rak/admin-routes.sh).
	if [ -f "$W/backend/app.yaml" ] && [ -f "$W/.rak/admin-routes.sh" ]; then
		gates=$((gates + 1))
		if said=$(sh "$W/.rak/admin-routes.sh" check 2>&1); then
			echo "ok    admin routes: $(printf '%s\n' "$said" | head -n 1)"
		else
			failed="$failed${failed:+, }admin routes"
			echo "FAIL  admin routes: $(printf '%s\n' "$said" | head -n 1)"
		fi
		printf '%s\n' "$said" | sed -n '2,$p'
	fi
	if [ "$go_too" = 1 ]; then
		gate "go vet ./..." go-vet "$W/backend" go vet ./...
		gate "go build ./..." go-build "$W/backend" go build ./...
		gate "go test ./..." go-test "$W/backend" go test ./...
	fi
	if [ -d "$W/frontend/src" ] && [ -f "$W/.rak/skills/impeccable/scripts/impeccable" ]; then
		gates=$((gates + 1))
		detector
		[ "$drc" != 2 ] || failed="$failed${failed:+, }detector"
	fi
	if [ -z "$failed" ]; then
		echo "All $gates gates pass."
		exit 0
	fi
	echo "Failed: $failed. Fix each, run it again alone (sh .rak/tc.sh quiet …, sh .rak/tc.sh detect, or sh .rak/admin-routes.sh check), then check once more."
	exit 1
	;;
detect)
	detector
	exit "$drc"
	;;
quiet)
	shift
	[ "$#" -gt 0 ] || { echo "usage: sh .rak/tc.sh quiet <command> [args…]" >&2; exit 2; }
	file=$LOGS/quiet.log
	logged "$file" "$PWD" "$@"
	if [ "$rc" = 0 ]; then
		said=$(awk -v all=1 "$BRIEF" "$file")
		echo "ok (${secs}s)${said:+: $said}. Its log: ${file#"$W"/}"
		exit 0
	fi
	echo "FAIL (exit $rc, ${secs}s); its log, $(lines "$file") lines: ${file#"$W"/}"
	awk -v max=80 "$EXCERPT" "$file"
	exit "$rc"
	;;
esac
exec "$@"

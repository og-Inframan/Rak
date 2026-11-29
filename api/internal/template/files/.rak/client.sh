#!/bin/sh
# The engine's typed client, which RAK keeps: makes frontend/src/rak/engine.ts
# from backend/app.yaml with RAK's engine_client (rak_engine_client) and
# writes it as it comes, so it is never typed out by hand. It calls the tool
# through the run's own way to its tools (the pod's loopback, which adds the
# run's credential: none is in the workspace), and prints one line, or what
# the engine found wrong with the file:
#
#   sh .rak/client.sh
set -eu
W=$(cd "$(dirname "$0")/.." && pwd)
Y=$W/backend/app.yaml
OUT=$W/frontend/src/rak/engine.ts
TOOLS=${RAK_TOOLS_URL:-http://127.0.0.1:7003/mcp/rak}
[ -f "$Y" ] || { echo "client.sh: there is no backend/app.yaml to make the client of" >&2; exit 1; }
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
jq -n --rawfile y "$Y" \
	'{jsonrpc: "2.0", id: 1, method: "tools/call", params: {name: "engine_client", arguments: {app_yaml: $y}}}' > "$tmp/req.json"
code=$(curl -sS --noproxy '*' -o "$tmp/answer.json" -w '%{http_code}' \
	-H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' \
	--data-binary "@$tmp/req.json" "$TOOLS") || { echo "client.sh: RAK's tools could not be reached; call rak_engine_client and write its client by hand" >&2; exit 1; }
# A server that streams its answer sends it as one `data:` line.
if grep -q '^data: ' "$tmp/answer.json"; then
	sed -n 's/^data: //p' "$tmp/answer.json" | tail -n 1 > "$tmp/one.json"
	mv "$tmp/one.json" "$tmp/answer.json"
fi
if ! jq -e . "$tmp/answer.json" > /dev/null 2>&1; then
	echo "client.sh: RAK's tools answered $code with no JSON:" >&2
	head -c 600 "$tmp/answer.json" >&2
	echo >&2
	exit 1
fi
if jq -e '.error' "$tmp/answer.json" > /dev/null; then
	echo "client.sh: $(jq -r '.error.message' "$tmp/answer.json")" >&2
	exit 1
fi
if jq -e '.result.isError == true' "$tmp/answer.json" > /dev/null; then
	# The engine's refusal: each problem of app.yaml, a path and a sentence.
	jq -r '.result.content[]?.text' "$tmp/answer.json" >&2
	exit 1
fi
jq -j '.result.structuredContent.client // (.result.content[0].text | fromjson | .client) // empty' "$tmp/answer.json" > "$tmp/engine.ts"
[ -s "$tmp/engine.ts" ] || { echo "client.sh: RAK's answer held no client" >&2; exit 1; }
mkdir -p "$(dirname "$OUT")"
mv "$tmp/engine.ts" "$OUT"
echo "Wrote frontend/src/rak/engine.ts ($(wc -c < "$OUT") bytes) from backend/app.yaml."

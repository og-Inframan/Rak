#!/bin/sh
# Each app's icons, made from its logo: frontend/logos/<app>.svg, main.svg
# for the main app and one for each app frontend/src/rak/apps.json lists, as
# .rak/guide.md's Icons says. RAK keeps this file and .rak/icons.mjs, which
# does the work:
#
#   sh .rak/icons.sh          # checks every logo, then writes every app's icons: commit what it writes
#   sh .rak/icons.sh check    # says whether the icons are those the logos make, writing nothing
#
# It runs Node from .rak/tc.sh's toolchain, and draws with resvg (WebAssembly,
# no fonts), downloaded once into .toolchain/ from npm's registry and checked
# against the sha512 below: the same logo is always the same icons.
set -eu
W=$(cd "$(dirname "$0")/.." && pwd)
T=$W/.toolchain
RESVG_VERSION=2.6.2
RESVG_SHA512=16a00b98723c0f8a3a964fcb4560e7870f79cf978ef9e01ae8e463560d3d61147b06470cea83c753dbb20b482d406e6fa452ef829794e3ecc4033d87f003c737
R=${RAK_ICONS_RESVG:-$T/resvg-$RESVG_VERSION}
if [ ! -f "$R/index_bg.wasm" ]; then
	mkdir -p "$T"
	tgz=$T/resvg-$RESVG_VERSION.tgz
	curl -fsSL "https://registry.npmjs.org/@resvg/resvg-wasm/-/resvg-wasm-$RESVG_VERSION.tgz" -o "$tgz"
	if ! echo "$RESVG_SHA512  $tgz" | sha512sum -c - > /dev/null 2>&1; then
		rm -f "$tgz"
		echo "FAIL  resvg's download is not the one RAK pins: try again in a minute" >&2
		exit 1
	fi
	rm -rf "$R.part"
	mkdir -p "$R.part"
	tar -xzf "$tgz" -C "$R.part"
	mv "$R.part/package" "$R"
	rm -rf "$R.part" "$tgz"
fi
N=$T/node/bin/node
[ -x "$N" ] || sh "$W/.rak/tc.sh" setup frontend > /dev/null
RAK_ICONS_RESVG=$R exec "$N" "$W/.rak/icons.mjs" "$@"

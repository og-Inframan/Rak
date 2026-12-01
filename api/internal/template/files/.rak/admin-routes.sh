#!/bin/sh
# The app's own pages and router links at /admin, which RAK keeps. An app
# whose server is rak-engine (backend/app.yaml) has its admin at /admin: the
# engine answers /admin and every path under it, so a page of the app's own
# there (/admin/riders) is never what someone who opens its address sees,
# and a router link there draws the app's page in place of the admin. Run
# from /workspace:
#
#   sh .rak/admin-routes.sh          # each, a line: where, route or link, its path, and whether it is new
#   sh .rak/admin-routes.sh check    # a gate of .rak/tc.sh check: fails on one this run added
#   sh .rak/admin-routes.sh brief    # .rak/map.sh's line: each, where it is
#
# What the app had before is the commit the run began from (HEAD's first
# entry in git's reflog, else HEAD): one of those is listed, never failed
# on, and a change moves it under /owner/ (its task says so). Without git
# nothing is new. Without backend/app.yaml /admin is the app's own, and
# nothing is said. A part it cannot read is left out: no set -e.
set -u
cd "$(dirname "$0")/.." || exit 1
mode=${1:-list}
case $mode in list | check | brief) ;; *)
	echo "usage: sh .rak/admin-routes.sh [check | brief]" >&2
	exit 2
	;;
esac
[ -f backend/app.yaml ] || exit 0

# A file's routes and router links at /admin, a line each: its line, "route"
# or "link", its path. A route's path is /admin, admin or under either (a
# nested route under /admin's is listed at its parent); a link's is a router
# link's (to= or to:, navigate) to /admin or under it. A plain <a href> is
# the way to the admin, and a commented line is no route.
FIND='
function quoted(s,   q, i) { q = substr(s, 1, 1); s = substr(s, 2); i = index(s, q); return i ? substr(s, 1, i - 1) : "" }
function scan(kind, re, ok,   s, v) {
	s = $0
	while (match(s, re)) {
		v = quoted(substr(s, RSTART + RLENGTH - 1))
		s = substr(s, RSTART + RLENGTH)
		if (v ~ ok) print FNR "\t" kind "\t" v
	}
}
/^[ \t]*(\/\/|\/?\*|\{\/\*)/ { next }
{
	scan("route", "(^|[^A-Za-z0-9_])path[ \t]*[=:][ \t]*[{]?[ \t]*[\"\047`]", "^/?admin([/*?#]|$)")
	scan("link", "(^|[ \t{(,])to[ \t]*[=:][ \t]*[{]?[ \t]*[\"\047`]", "^/admin([/?#]|$)")
	scan("link", "navigate[(][ \t]*[\"\047`]", "^/admin([/?#]|$)")
}'

# skip says a path is none of the frontend's own code: RAK Kit's
# (src/rak/), a test, or not JavaScript.
skip() {
	case $1 in
	frontend/src/rak/* | frontend/src/test/* | *.test.jsx | *.test.js | *.test.tsx | *.test.ts) return 0 ;;
	*.jsx | *.js | *.tsx | *.ts) return 1 ;;
	esac
	return 0
}

# Now: file:line, kind, path, a line each.
now=""
for f in $( { git ls-files -co --exclude-standard -- frontend/src 2>/dev/null || find frontend/src -type f 2>/dev/null; } | sort -u); do
	skip "$f" && continue
	[ -f "$f" ] || continue
	got=$(awk "$FIND" "$f" 2>/dev/null) || continue
	[ -n "$got" ] || continue
	now="$now$(printf '%s\n' "$got" | sed "s|^|$f:|")
"
done
now=$(printf '%s' "$now" | grep -v '^$' || true)
[ -n "$now" ] || {
	[ "$mode" = check ] && echo "none of the app's own at /admin"
	exit 0
}

# What the commit the run began from had: kind and path, a line each. With
# no commit to read (no git, or none yet), every one is from before.
base=$(git reflog --format=%H HEAD 2>/dev/null | tail -n 1)
[ -n "$base" ] || base=$(git rev-parse -q --verify HEAD 2>/dev/null || true)
before=""
if [ -n "$base" ]; then
	for f in $(git grep -l -I -e admin "$base" -- frontend/src 2>/dev/null | sed "s|^$base:||"); do
		skip "$f" && continue
		before="$before$(git show "$base:$f" 2>/dev/null | awk "$FIND" 2>/dev/null | cut -f2-)
"
	done
fi

# Each line now, with whether it is new: file:line kind path new|before. As
# many of a kind and path as the commit had are from before (moved to
# another file, still), the rest new.
marked=$(printf '%s\n' "$now" | BEFORE="$before" HASBASE="${base:+1}" awk -F '\t' '
BEGIN { n = split(ENVIRON["BEFORE"], b, "\n"); for (i = 1; i <= n; i++) if (b[i] != "") had[b[i]]++ }
NF >= 3 {
	k = $2 "\t" $3
	if (ENVIRON["HASBASE"] == "" || had[k] > 0) { had[k]--; s = "before" } else s = "new"
	print $1 " " $2 " " $3 " " s
}')

why="the engine answers /admin and every path under it with its admin, made from backend/app.yaml"
case $mode in
list)
	printf '%s\n' "$marked" | awk '{ print $1 "  " $2 " " $3 ($4 == "new" ? "  (new: this run added it)" : "  (from before this run)") }'
	;;
brief)
	list=$(printf '%s\n' "$marked" | awk '{ sub(/^frontend\/src\//, "", $1); printf "%s%s %s %s", (NR > 1 ? ", " : ""), $1, $2, $3 }')
	echo "Pages and links of the app's own at /admin: $list. They never show: $why. A change moves them under /owner/ (its task says so; .rak/guide.md's The engine); a step or a fix leaves them."
	;;
check)
	new=$(printf '%s\n' "$marked" | grep ' new$' || true)
	old=$(printf '%s\n' "$marked" | grep ' before$' || true)
	if [ -n "$new" ]; then
		echo "$(printf '%s\n' "$new" | wc -l | tr -d ' ') added at /admin, where they never show: $why"
		printf '%s\n' "$new" | awk '{ print "  " $1 "  " $2 " " $3 }'
		echo "Put a page the owner asks for under /owner/ (/owner/riders), shown to the owner alone, or make the engine's admin show it (.rak/engine.md's The admin); link to the admin with a plain <a href=\"/admin\">, never the router's Link or navigate."
		if [ -n "$old" ]; then
			echo "From before this run, and never shown either:"
			printf '%s\n' "$old" | awk '{ print "  " $1 "  " $2 " " $3 }'
		fi
		exit 1
	fi
	echo "none added; from before this run, never shown ($why): a change moves them under /owner/"
	printf '%s\n' "$old" | awk '{ print "  " $1 "  " $2 " " $3 }'
	;;
esac
exit 0

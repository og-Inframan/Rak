#!/bin/sh
# The app's code map, which RAK keeps. A builder runs it first, from
# /workspace, in place of opening files to see what is where:
#
#   sh .rak/map.sh
#
# It prints, with their line numbers: SPEC.md's sections, CHANGES.md's
# entries, the backend's routes, handlers, functions and types by file, the
# frontend's routes and components by file (and an engine app's own pages at
# /admin, which never show), each stylesheet's sections and the classes they
# style, and which files have tests. A file of 100 lines or fewer
# is named alone, and a short function is left out: read either whole. Read
# the rest by range (sed -n 120,180p FILE). It reads the files as they are:
# run it again once a task has changed the code.
# A part it cannot read is left out, and the rest still printed: no set -e.
set -u
cd "$(dirname "$0")/.." || exit 1

# Every file of the app's own there is, the vendored and generated left out.
list=$( { git ls-files -co --exclude-standard 2>/dev/null || find . -type f | sed 's|^\./||'; } |
	grep -v -e '^\.git/' -e 'node_modules/' -e '^\.toolchain/' -e '^\.rak/skills/' -e '/dist/' \
		-e '^backend/internal/web/site/' -e 'package-lock\.json$' -e 'go\.sum$' |
	sort -u | while IFS= read -r f; do if [ -f "$f" ]; then printf '%s\n' "$f"; fi; done)
pick() { printf '%s\n' "$list" | grep -E "$1" | grep -v -E "${2:-^$}" || true; }
tests=$(pick '(_test\.go|\.test\.(jsx|js))$' '^backend/internal/rakkit/|^frontend/src/rak/')
# The tests beside the files, for the awk programs below: each test file's
# path with its suffix taken off.
tested=$(printf '%s\n' "$tests" | sed -E 's/(_test\.go|\.test\.(jsx|js))$//')

echo "Code map: name:line; [route], [METHOD] alone the path before; +t its tests beside it. Read by range: sed -n A,Bp FILE"

# The documents: SPEC.md's sections and CHANGES.md's entries by range, the
# others' sizes.
docs=""
for f in DESIGN.md PRODUCT.md .rak/design-notes.md design/home.html; do
	if [ -f "$f" ]; then docs="$docs $f $(wc -l < "$f" | tr -d ' '),"; fi
done
if [ -n "$docs" ]; then echo "Docs (lines):${docs%,}"; fi
for f in SPEC.md CHANGES.md; do
	[ -f "$f" ] || continue
	awk -v name="$f" '
	/^```/ { fence = !fence; next }
	fence { next }
	/^###? / {
		n++; lv[n] = (substr($0, 3, 1) == "#") ? 3 : 2; at[n] = NR
		t = $0; sub(/^#+[ \t]+/, "", t); gsub(/`/, "", t); gsub(/\*\*/, "", t)
		if (length(t) > 40) t = substr(t, 1, 38) ".."
		h[n] = t
	}
	END {
		printf "%s %d:", name, NR
		for (i = 1; i <= n; i++) {
			end = NR
			for (j = i + 1; j <= n; j++) if (lv[j] <= lv[i]) { end = at[j] - 1; break }
			if (lv[i] == 2) {
				kids = (i < n && lv[i + 1] == 3)
				printf "%s%d-%d %s%s", (kids || open || i == 1) ? "\n " : ", ", at[i], end, h[i], kids ? ":" : ""
				open = kids; sep = " "
			} else {
				printf "%s%d-%d %s", sep, at[i], end, h[i]; sep = ", "
			}
		}
		printf "\n"
	}' "$f"
done

# The backend: each Go file's routes (at the handler that serves them), and
# its functions, variables and struct types of some length. A package of
# internal/ shows what it exports; RAK Kit is its doc's to say.
gofiles=$(pick '^backend/.*\.go$' '_test\.go$|^backend/internal/rakkit/')
if [ -n "$gofiles" ]; then
	echo "Backend (backend/), /api left out of a route:"
	# shellcheck disable=SC2086
	awk -v tested="$tested" '
	function ident(s) { if (match(s, /^[A-Za-z_][A-Za-z0-9_]*/)) return substr(s, 1, RLENGTH); return "" }
	# A declaration, or (name "") a closing brace that ends one.
	function decl(name, type) {
		if (name != "" && internal[nf] && name !~ /^[A-Z]/) name = ""
		k++; kn[k] = name; kf[k] = nf; kl[k] = FNR; kt[k] = type
		if (name != "" && !type && !(name in def)) def[name] = k
		if (name != "" && $0 ~ /\{.*\}[ \t]*$/) { k++; kn[k] = ""; kf[k] = nf; kl[k] = FNR }
	}
	# The routes of a list of their indices, each [METHOD /path], or
	# [METHOD] where its path is the one before; with their lines, where
	# no handler shows them.
	function show(routes, line,   n, x, i, s, w) {
		n = split(routes, x, " "); s = ""
		for (i = 1; i <= n; i++) {
			w = rm[x[i]]
			if (rp[x[i]] != lastp || w == "") w = w (w == "" ? "" : " ") rp[x[i]]
			s = s " [" w "]" (line ? ":" rl[x[i]] : ""); lastp = rp[x[i]]
		}
		return s
	}
	BEGIN { n = split(tested, tl, "\n"); for (i = 1; i <= n; i++) if (tl[i] ~ /^backend\//) test[tl[i]] = 1 }
	FNR == 1 { nf++; file[nf] = FILENAME; internal[nf] = (FILENAME ~ /^backend\/internal\//) }
	{ len[nf] = FNR }
	/^[ \t]*\/\// { next }
	/^func / {
		s = $0; sub(/^func[ \t]+/, "", s)
		if (s ~ /^\(/) sub(/^\([^)]*\)[ \t]*/, "", s)
		decl(ident(s), 0); next
	}
	/^var [A-Za-z_]/ { decl(ident(substr($0, 5)), 0); next }
	/^type [A-Za-z_][A-Za-z0-9_]* (struct|interface)/ { decl(ident(substr($0, 6)), 1); next }
	/^[})]/ { decl("", 0); next }
	/(Handle|HandleFunc)\("/ {
		s = $0
		if (!match(s, /(Handle|HandleFunc)\("[^"]*"/)) next
		pat = substr(s, RSTART, RLENGTH); rest = substr(s, RSTART + RLENGTH)
		sub(/^[A-Za-z]*\("/, "", pat); sub(/"$/, "", pat)
		r++; rm[r] = ""; rp[r] = pat
		if (match(pat, /^[A-Z]+ /)) { rm[r] = substr(pat, 1, RLENGTH - 1); rp[r] = substr(pat, RLENGTH + 1) }
		sub(/^\/api\//, "/", rp[r])
		rf[r] = nf; rl[r] = FNR; rr[r] = rest
	}
	END {
		# A route is shown at its handler: the last name on its line that is
		# a function of the backend.
		for (i = 1; i <= r; i++) {
			s = rr[i]; h = 0
			if (s ~ /func[ \t]*\(/) s = ""
			while (match(s, /[A-Za-z_][A-Za-z0-9_]*/)) {
				w = substr(s, RSTART, RLENGTH); s = substr(s, RSTART + RLENGTH)
				if (w in def) h = def[w]
			}
			if (h) at[h] = at[h] " " i; else loose[rf[i]] = loose[rf[i]] " " i
		}
		for (f = 1; f <= nf; f++) {
			out = ""; types = ""; lastp = ""
			for (i = 1; i <= k; i++) {
				if (kf[i] != f || kn[i] == "") continue
				# Its length: to the closing brace at the start of a line.
				end = len[f]
				for (j = i + 1; j <= k && kf[j] == f; j++) if (kn[j] == "") { end = kl[j]; break }
				if (kt[i]) { if (end - kl[i] >= 6) types = types " " kn[i] ":" kl[i]; continue }
				if (at[i] == "" && end - kl[i] < (kn[i] ~ /^[A-Z]/ ? 7 : 19)) continue
				out = out " " kn[i] ":" kl[i] show(at[i], 0)
			}
			out = out show(loose[f], 1)
			name = file[f]; base = name; sub(/\.go$/, "", base); sub(/^backend\//, "", name)
			if (base in test) name = name "+t"
			if (len[f] <= 100 && out !~ /\[/) { small = small " " name ","; continue }
			printf " %s %d:%s%s\n", name, len[f], out, types == "" ? "" : " | types" types
		}
		if (small != "") { sub(/,$/, "", small); printf " small:%s\n", small }
	}' $gofiles
	if [ -d backend/internal/rakkit ]; then echo " internal/rakkit/: RAK Kit, its doc.go says how"; fi
fi

# An app whose server is rak-engine: backend/app.yaml's sections by their
# lines, each of their parts (a role, a collection, a view) by its own. A
# section of one line is named alone.
if [ -f backend/app.yaml ]; then
	awk '
	/^[ \t]*#/ || /^[ \t]*$/ { next }
	/^[a-z_]+:/ {
		n++; t = $0; sub(/:.*/, "", t); tn[n] = t; tl[n] = NR; kids[n] = ""; last[n] = NR; next
	}
	n { last[n] = NR }
	/^  [A-Za-z_][A-Za-z0-9_-]*:/ && n && tn[n] ~ /^(roles|collections|views|reports|exports|lookups|hooks)$/ {
		k = $0; sub(/^  /, "", k); sub(/:.*/, "", k); kids[n] = kids[n] " " k ":" NR
	}
	END {
		printf "Backend (backend/app.yaml %d, rak-engine; .rak/engine.md is its format):", NR
		for (i = 1; i <= n; i++) {
			if (last[i] == tl[i]) { one = one " " tn[i] ":" tl[i]; continue }
			printf "\n %s %d-%d%s", tn[i], tl[i], last[i], kids[i]
		}
		if (one != "") printf "\n settings:%s", one
		printf "\n"
	}' backend/app.yaml
fi

# The frontend: each file's routes (at the component they render), and its
# components and functions of some length.
jsfiles=$(pick '^frontend/src/.*\.(jsx|js)$' '\.test\.(jsx|js)$|^frontend/src/rak/|^frontend/src/test/')
if [ -n "$jsfiles" ]; then
	echo "Frontend (frontend/src/), a route's path as the file writes it:"
	# shellcheck disable=SC2086
	awk -v tested="$tested" '
	function ident(s) { if (match(s, /^[A-Za-z_$][A-Za-z0-9_$]*/)) return substr(s, 1, RLENGTH); return "" }
	function add(name) {
		if (name ~ /^[A-Z0-9_]+$/) name = ""
		k++; kn[k] = name; kf[k] = nf; kl[k] = FNR
		if (name != "" && !(name in def)) def[name] = k
	}
	BEGIN { n = split(tested, tl, "\n"); for (i = 1; i <= n; i++) if (tl[i] ~ /^frontend\//) test[tl[i]] = 1 }
	FNR == 1 { nf++; file[nf] = FILENAME }
	{ len[nf] = FNR }
	/^export default (async )?function[ \t*]+[A-Za-z_$]/ { s = $0; sub(/^export default (async )?function[ \t*]+/, "", s); add(ident(s)); next }
	/^export (async )?function[ \t*]+/ { s = $0; sub(/^export (async )?function[ \t*]+/, "", s); add(ident(s)); next }
	/^export (const|let|class) / { s = $0; sub(/^export (const|let|class) /, "", s); add(ident(s)); next }
	/^(async )?function / { s = $0; sub(/^(async )?function[ \t*]*/, "", s); add(ident(s)); next }
	/^const [A-Za-z_$][A-Za-z0-9_$]* = (async )?(\(|[a-z_$][A-Za-z0-9_$]* =>|function|React\.|memo|forwardRef)/ { add(ident(substr($0, 7))); next }
	/^[ \t]*(\/\/|\/?\*)/ { next }
	/<Route[ \t>]/ {
		s = $0; p = ""
		if (match(s, /path=["\047{][^"\047}]*/)) { p = substr(s, RSTART + 5, RLENGTH - 5); sub(/^\{/, "", p); sub(/^["\047]/, "", p) }
		else if (s ~ /<Route[ \t]+index/) p = "index"
		if (p == "") next
		c = ""; t = s
		while (match(t, /<[A-Z][A-Za-z0-9_]*/)) { w = substr(t, RSTART + 1, RLENGTH - 1); t = substr(t, RSTART + RLENGTH); if (w != "Route" && w != "Navigate") c = w }
		# A redirect is no page.
		if (c == "" && s ~ /<Navigate/) next
		r++; rp[r] = p; rc[r] = c; rf[r] = nf
	}
	END {
		for (i = 1; i <= r; i++) {
			c = rc[i]
			if (c in def) at[def[c]] = at[def[c]] " [" rp[i] "]"
			else loose[rf[i]] = loose[rf[i]] " [" rp[i] (c == "" ? "" : " " c) "]"
		}
		for (f = 1; f <= nf; f++) {
			out = ""; routes = ""
			for (i = 1; i <= k; i++) {
				if (kf[i] != f || kn[i] == "") continue
				end = len[f]
				for (j = i + 1; j <= k; j++) if (kf[j] == f) { end = kl[j] - 1; break }
				routes = routes at[i]
				if (at[i] == "" && end - kl[i] < (kn[i] ~ /^[A-Z]/ ? 7 : 19)) continue
				out = out " " kn[i] ":" kl[i] at[i]
			}
			name = file[f]; base = name; sub(/\.jsx?$/, "", base); sub(/^frontend\/src\//, "", name)
			if (base in test) name = name "+t"
			if (len[f] <= 100) {
				d = name; b = name; if (!sub(/\/[^\/]*$/, "", d)) d = "."; sub(/^.*\//, "", b)
				if (!(d in sd)) { nd++; dirs[nd] = d; sd[d] = "" }
				sd[d] = sd[d] " " b routes loose[f]
				continue
			}
			printf " %s %d:%s%s\n", name, len[f], out, loose[f]
		}
		if (nd) { printf " small:"; for (i = 1; i <= nd; i++) printf " %s/%s%s", dirs[i], sd[dirs[i]], i < nd ? ";" : ""; printf "\n" }
	}' $jsfiles
	if [ -d frontend/src/rak ]; then echo " rak/: RAK Kit, its index.js says how"; fi
	# An engine app's own pages and links at /admin, which never show: a
	# line, where it has any.
	if [ -f .rak/admin-routes.sh ]; then sh .rak/admin-routes.sh brief; fi
fi

# The stylesheets: each one's sections (a comment at the start of a line
# begins one), and the classes each section styles first, by their first word.
cssfiles=$(pick '^frontend/src/.*\.css$' '^frontend/src/rak/')
if [ -n "$cssfiles" ]; then
	echo "Styles (frontend/src/): a section's lines and title, the classes it is first to style (.word-*):"
	# shellcheck disable=SC2086
	awk '
	function flush(last) {
		if (sec != "" || cls != "") out = out "\n  " start "-" last (sec == "" ? "" : " " sec) (cls == "" ? "" : ":" cls)
		sec = ""; cls = ""
	}
	function done() {
		if (fname == "") return
		flush(len)
		name = fname; sub(/^frontend\/src\//, "", name)
		printf " %s %d:%s\n", name, len, out
		out = ""; split("", seen)
	}
	FNR == 1 { done(); fname = FILENAME; start = 1; incomment = 0 }
	{ len = FNR }
	/^\/\*/ && !incomment {
		if (sec != "" || cls != "") flush(FNR - 1)
		start = FNR
		t = $0; sub(/^\/\*+[ \t]*/, "", t); sub(/[ \t]*\*\/.*$/, "", t); sub(/(: |\. | - ).*$/, "", t)
		sub(/\.$/, "", t); gsub(/(components|pages|lib)\//, "", t)
		if (length(t) > 32) t = substr(t, 1, 30) ".."
		sec = t
	}
	{
		s = $0
		# The comments taken out, and what is inside a rule.
		if (incomment) { if (index(s, "*/")) { s = substr(s, index(s, "*/") + 2); incomment = 0 } else next }
		while (index(s, "/*")) {
			b = index(s, "/*"); rest = substr(s, b + 2)
			if (index(rest, "*/")) s = substr(s, 1, b - 1) substr(rest, index(rest, "*/") + 2)
			else { s = substr(s, 1, b - 1); incomment = 1 }
		}
		if (index(s, "{")) s = substr(s, 1, index(s, "{") - 1)
		else if (s !~ /,[ \t]*$/) next
		while (match(s, /\.[A-Za-z_][A-Za-z0-9_-]*/)) {
			w = substr(s, RSTART + 1, RLENGTH - 1); s = substr(s, RSTART + RLENGTH)
			sub(/[-_].*$/, "", w)
			if (w == "" || w == "is" || w == "has" || (w in seen)) continue
			seen[w] = 1; cls = cls " " w
		}
	}
	END { done() }' $cssfiles
fi

# The tests no file above is marked with (+t).
if [ -n "$tests" ]; then
	printf '%s\n' "$list" | awk -v tested="$tested" '
	BEGIN { n = split(tested, tl, "\n") }
	{ src[$0] = 1 }
	END {
		for (i = 1; i <= n; i++) {
			b = tl[i]
			if ((b ".go") in src || (b ".jsx") in src || (b ".js") in src) continue
			sub(/^backend\//, "", b); sub(/^frontend\/src\//, "", b); s = s " " b
		}
		if (s != "") printf "Other tests:%s\n", s
	}'
fi

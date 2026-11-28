package reference

import (
	"path"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// What a read takes of a tree: the files it reads, in the order of what
// says most of what the app does, and what the tree's paths alone say.

// fileKind is what a file is to a read.
type fileKind int

const (
	kindOther fileKind = iota
	kindReadme
	kindManifest
	kindRouter
	kindModel
	kindPage
	kindComponent
)

// plan is what a read takes of a tree.
type plan struct {
	// read are the files to read, in order: the README, manifests, routers,
	// models, then pages.
	read []string
	// kinds is what each path chosen is.
	kinds map[string]fileKind
	// listed are the paths the digest lists: what was chosen, then the
	// rest of the pages and components, in order.
	listed []string
	// considered is how many of the tree's files a read would take (its
	// code, pages and models, not its builds, packages, assets and tests).
	considered int
	// routes are what the tree's paths say of its pages (file-based
	// routing), each with its file.
	routes []route
	// tooLarge are files chosen but larger than a file read may be.
	tooLarge []string
}

// route is a page or an API path of the app, and the file that says it.
type route struct {
	path, file string
}

// MaxRoutes is the most routes the digest lists; MaxListed the most paths.
const (
	MaxRoutes = 80
	MaxListed = 150
)

// The most of each kind a read takes, before pages take the rest.
const (
	maxManifests = 4
	maxRouters   = 5
	maxModels    = 6
)

var skipDirs = map[string]bool{
	"node_modules": true, "vendor": true, "dist": true, "build": true, "out": true, "coverage": true,
	"__pycache__": true, "venv": true, "env": true, "target": true, "bin": true, "obj": true, "pods": true,
	"bower_components": true, "jspm_packages": true, "tmp": true, "temp": true, "storybook-static": true,
	"__tests__": true, "__mocks__": true, "test": true, "tests": true, "spec": true, "e2e": true, "cypress": true,
	"fixtures": true, "examples": true, "example": true, "deps": true, "third_party": true, "generated": true,
}

var lockFiles = map[string]bool{
	"package-lock.json": true, "yarn.lock": true, "pnpm-lock.yaml": true, "bun.lockb": true, "go.sum": true,
	"cargo.lock": true, "gemfile.lock": true, "composer.lock": true, "poetry.lock": true, "pipfile.lock": true,
	"pubspec.lock": true, "mix.lock": true,
}

var manifests = map[string]bool{
	"package.json": true, "go.mod": true, "requirements.txt": true, "pyproject.toml": true, "gemfile": true,
	"composer.json": true, "cargo.toml": true, "pubspec.yaml": true, "mix.exs": true, "pom.xml": true, "build.gradle": true,
	"build.gradle.kts": true,
}

// codeExts are the files a read may take: code, pages and their templates,
// schemas.
var codeExts = map[string]bool{
	".js": true, ".jsx": true, ".ts": true, ".tsx": true, ".mjs": true, ".cjs": true, ".vue": true, ".svelte": true,
	".astro": true, ".html": true, ".htm": true, ".md": true, ".mdx": true, ".py": true, ".rb": true, ".php": true,
	".go": true, ".java": true, ".kt": true, ".swift": true, ".dart": true, ".rs": true, ".cs": true, ".ex": true,
	".exs": true, ".erb": true, ".haml": true, ".slim": true, ".twig": true, ".ejs": true, ".hbs": true,
	".handlebars": true, ".njk": true, ".liquid": true, ".jinja": true, ".j2": true, ".prisma": true, ".sql": true,
	".graphql": true, ".gql": true,
}

// pageExts are the files a page may be.
var pageExts = map[string]bool{
	".js": true, ".jsx": true, ".ts": true, ".tsx": true, ".vue": true, ".svelte": true, ".astro": true, ".html": true,
	".htm": true, ".mdx": true, ".erb": true, ".haml": true, ".slim": true, ".twig": true, ".ejs": true, ".hbs": true,
	".njk": true, ".liquid": true, ".jinja": true, ".j2": true, ".dart": true, ".php": true, ".py": true, ".kt": true,
	".swift": true,
}

var routerNames = map[string]bool{
	"app.jsx": true, "app.tsx": true, "app.js": true, "app.ts": true, "router.js": true, "router.ts": true,
	"router.jsx": true, "router.tsx": true, "routes.js": true, "routes.ts": true, "routes.jsx": true, "routes.tsx": true,
	"urls.py": true, "routes.rb": true, "web.php": true, "app.py": true, "main.py": true, "server.js": true,
	"server.ts": true, "main.go": true, "routes.go": true, "router.go": true, "app.routes.ts": true,
	"app-routing.module.ts": true, "main.dart": true,
}

var modelNames = map[string]bool{
	"schema.prisma": true, "models.py": true, "schema.rb": true, "schema.sql": true, "schema.graphql": true,
	"models.go": true, "schema.ts": true, "schema.js": true,
}

// skipped says a path is no file a read takes: one too long or with a
// control character in it, in a folder of builds, packages or tests, a
// dot-folder, a lock file, minified, or not code.
func skipped(p string) bool {
	// A path git allows but a digest cannot hold as a line: never read or
	// listed.
	if len(p) > 300 || strings.ContainsFunc(p, unicode.IsControl) {
		return true
	}
	segs := strings.Split(p, "/")
	for _, s := range segs[:len(segs)-1] {
		l := strings.ToLower(s)
		if skipDirs[l] || strings.HasPrefix(s, ".") {
			return true
		}
	}
	file := strings.ToLower(segs[len(segs)-1])
	if lockFiles[file] || strings.Contains(file, ".min.") || strings.HasPrefix(file, ".") {
		return true
	}
	if strings.Contains(file, ".test.") || strings.Contains(file, ".spec.") || strings.Contains(file, ".stories.") ||
		strings.HasSuffix(file, "_test.go") || strings.HasPrefix(file, "test_") {
		return true
	}
	if manifests[file] || isReadme(p) {
		return false
	}
	return !codeExts[path.Ext(file)]
}

func isReadme(p string) bool {
	if strings.Contains(p, "/") {
		return false
	}
	l := strings.ToLower(p)
	return l == "readme" || strings.HasPrefix(l, "readme.")
}

func depth(p string) int { return strings.Count(p, "/") }

// kindOf is what a file is to a read.
func kindOf(p string) fileKind {
	file := strings.ToLower(path.Base(p))
	dirs := strings.Split(strings.ToLower(path.Dir(p)), "/")
	switch {
	case isReadme(p):
		return kindReadme
	case manifests[file] && depth(p) <= 1:
		return kindManifest
	case manifests[file]:
		return kindOther
	case routerNames[file] && depth(p) <= 3, strings.Contains(file, "routing"), strings.Contains(file, ".routes."),
		hasDir(dirs, "router") && strings.HasPrefix(file, "index."):
		return kindRouter
	case modelNames[file], (hasDir(dirs, "models") || hasDir(dirs, "entities") || hasDir(dirs, "schemas")) && codeExts[path.Ext(file)],
		path.Ext(file) == ".sql" && (hasDir(dirs, "migrations") || hasDir(dirs, "schema") || hasDir(dirs, "db")),
		hasDir(dirs, "migrate") && path.Ext(file) == ".rb":
		return kindModel
	}
	if _, ok := fileRoute(p); ok {
		return kindPage
	}
	if pageExts[path.Ext(file)] && (hasDir(dirs, "pages") || hasDir(dirs, "views") || hasDir(dirs, "screens") ||
		hasDir(dirs, "templates") || hasDir(dirs, "routes")) {
		return kindPage
	}
	if file == "views.py" || (codeExts[path.Ext(file)] && (hasDir(dirs, "controllers") || hasDir(dirs, "handlers"))) {
		return kindPage
	}
	if hasDir(dirs, "components") && pageExts[path.Ext(file)] {
		return kindComponent
	}
	return kindOther
}

func hasDir(dirs []string, name string) bool {
	for _, d := range dirs {
		if d == name {
			return true
		}
	}
	return false
}

// pageRank orders pages: the home page first, then the shallow before the
// deep, then by path.
func pageRank(p string) int {
	file := strings.ToLower(strings.TrimSuffix(path.Base(p), path.Ext(p)))
	r := depth(p) * 2
	switch file {
	case "index", "home", "page", "+page", "_index", "app":
		r--
	}
	return r
}

// choose is what a read takes of a tree's files, within lim.
func choose(blobs []treeEntry, lim Limits) plan {
	pl := plan{kinds: map[string]fileKind{}}
	byKind := map[fileKind][]treeEntry{}
	for _, e := range blobs {
		if skipped(e.Path) {
			continue
		}
		k := kindOf(e.Path)
		if k != kindReadme {
			pl.considered++
		}
		byKind[k] = append(byKind[k], e)
		if r, ok := fileRoute(e.Path); ok && len(pl.routes) < MaxRoutes {
			pl.routes = append(pl.routes, route{path: r, file: e.Path})
		}
	}
	for _, k := range []fileKind{kindReadme, kindManifest, kindRouter, kindModel, kindPage, kindComponent} {
		list := byKind[k]
		sort.SliceStable(list, func(i, j int) bool {
			if k == kindPage || k == kindComponent {
				if a, b := pageRank(list[i].Path), pageRank(list[j].Path); a != b {
					return a < b
				}
			} else if a, b := depth(list[i].Path), depth(list[j].Path); a != b {
				return a < b
			}
			return list[i].Path < list[j].Path
		})
		byKind[k] = list
	}
	take := func(k fileKind, most int) {
		n := 0
		for _, e := range byKind[k] {
			if len(pl.read) >= lim.Files || (most > 0 && n >= most) {
				return
			}
			if e.Size > lim.FileBytes {
				pl.tooLarge = append(pl.tooLarge, e.Path)
				continue
			}
			pl.read = append(pl.read, e.Path)
			pl.kinds[e.Path] = k
			n++
		}
	}
	take(kindReadme, 1)
	take(kindManifest, maxManifests)
	take(kindRouter, maxRouters)
	take(kindModel, maxModels)
	take(kindPage, 0)
	seen := map[string]bool{}
	for _, p := range pl.read {
		if pl.kinds[p] != kindReadme {
			pl.listed = append(pl.listed, p)
		}
		seen[p] = true
	}
	for _, k := range []fileKind{kindRouter, kindModel, kindPage, kindComponent} {
		for _, e := range byKind[k] {
			if !seen[e.Path] && len(pl.listed) < MaxListed {
				pl.listed = append(pl.listed, e.Path)
				seen[e.Path] = true
			}
		}
	}
	sort.Slice(pl.routes, func(i, j int) bool { return pl.routes[i].path < pl.routes[j].path })
	return pl
}

// File-based routing: the page a file is in the frameworks that make one
// from where a file is.
var (
	nextPagesRE = regexp.MustCompile(`^(?:src/)?pages/(.+)\.(?:jsx?|tsx?|mdx?|vue|astro|svelte)$`)
	nextAppRE   = regexp.MustCompile(`^(?:src/)?app/(?:(.+)/)?page\.(?:jsx?|tsx?|mdx?)$`)
	appRouteRE  = regexp.MustCompile(`^(?:src/)?app/(api/.+)/route\.(?:js|ts)$`)
	svelteRE    = regexp.MustCompile(`^src/routes/(?:(.+)/)?\+page\.svelte$`)
	remixRE     = regexp.MustCompile(`^app/routes/(.+?)(?:/route)?\.(?:jsx?|tsx?)$`)
	htmlRE      = regexp.MustCompile(`^(?:(?:public|static|src|docs|www|site)/)?(.+)\.html?$`)
)

// fileRoute is the route a file is under file-based routing, and whether it
// is one.
func fileRoute(p string) (string, bool) {
	if m := nextAppRE.FindStringSubmatch(p); m != nil {
		return routeOf(strings.Split(m[1], "/"), false), true
	}
	if m := appRouteRE.FindStringSubmatch(p); m != nil {
		return routeOf(strings.Split(m[1], "/"), false), true
	}
	if m := svelteRE.FindStringSubmatch(p); m != nil {
		return routeOf(strings.Split(m[1], "/"), false), true
	}
	if m := nextPagesRE.FindStringSubmatch(p); m != nil {
		segs := strings.Split(m[1], "/")
		last := segs[len(segs)-1]
		// A page component named as one (Home.jsx) is a single-page app's,
		// routed in its code: a file-routed page is named as its path.
		if strings.HasPrefix(last, "_") || last == "404" || last == "500" || (last != "" && unicode.IsUpper([]rune(last)[0])) {
			return "", false
		}
		return routeOf(segs, false), true
	}
	if m := remixRE.FindStringSubmatch(p); m != nil {
		return routeOf(strings.Split(strings.ReplaceAll(m[1], ".", "/"), "/"), true), true
	}
	if m := htmlRE.FindStringSubmatch(p); m != nil && depth(m[1]) <= 2 && !strings.Contains(p, "templates/") &&
		!strings.Contains(p, "components/") && !strings.Contains(p, ".component.") {
		segs := strings.Split(m[1], "/")
		if segs[len(segs)-1] == "index" {
			return routeOf(segs, false), true
		}
		return "/" + m[1] + path.Ext(p), true
	}
	return "", false
}

// routeOf is a route from its path's segments: index and route groups
// dropped, [id] and $id read as :id, [...all] as *; remix's pathless
// _layouts dropped.
func routeOf(segs []string, remix bool) string {
	var out []string
	for _, s := range segs {
		switch {
		case s == "" || s == "index" || s == "_index" || s == "route":
			continue
		case strings.HasPrefix(s, "(") && strings.HasSuffix(s, ")"), strings.HasPrefix(s, "@"):
			continue // a route group, or a parallel route's slot
		case remix && strings.HasPrefix(s, "_"):
			continue // a pathless layout
		case strings.HasPrefix(s, "[...") || strings.HasPrefix(s, "[[..."):
			out = append(out, "*")
		case strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]"):
			out = append(out, ":"+strings.Trim(s, "[]"))
		case remix && strings.HasPrefix(s, "$"):
			if s == "$" {
				out = append(out, "*")
			} else {
				out = append(out, ":"+strings.TrimPrefix(s, "$"))
			}
		default:
			out = append(out, strings.TrimSuffix(s, "_"))
		}
	}
	return "/" + strings.Join(out, "/")
}

// Routes in code: the lines of router files (and pages) that declare one.
var (
	routePathRE  = regexp.MustCompile("\\bpath\\s*[=:]\\s*\\{?\\s*[\"'`]([^\"'`\\n]{1,120})[\"'`]")
	routeIndexRE = regexp.MustCompile(`<Route\b[^>]*\bindex\b`)
	expressRE    = regexp.MustCompile("\\b(?:app|router|server|api|r|routes)\\.(get|post|put|patch|delete|all)\\(\\s*[\"'`](/[^\"'`\\n]{0,120})[\"'`]")
	flaskRE      = regexp.MustCompile(`@\w+\.(route|get|post|put|patch|delete)\(\s*["']([^"'\n]{1,120})["']`)
	djangoRE     = regexp.MustCompile(`\b(?:re_)?path\(\s*r?["']([^"'\n]{0,120})["']`)
	railsRE      = regexp.MustCompile(`^\s*(get|post|put|patch|delete|resources|resource|root)\b\s*\(?\s*["':]?([\w/:.-]*)`)
	laravelRE    = regexp.MustCompile(`Route::(get|post|put|patch|delete|any|resource|view)\(\s*["']([^"'\n]{1,120})["']`)
	goHandleRE   = regexp.MustCompile(`\b(?:HandleFunc|Handle)\(\s*"([^"\n]{1,120})"`)
	goMethodRE   = regexp.MustCompile(`\.(GET|POST|PUT|PATCH|DELETE|Get|Post|Put|Patch|Delete)\(\s*"(/[^"\n]{0,120})"`)
)

// codeRoutes are the routes a file's code declares.
func codeRoutes(file, text string) []route {
	ext := strings.ToLower(path.Ext(file))
	var out []route
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" || strings.HasPrefix(p, "./") || strings.HasPrefix(p, "../") || strings.Contains(p, "\\") {
			return
		}
		out = append(out, route{path: p, file: file})
	}
	switch ext {
	case ".py":
		for _, m := range flaskRE.FindAllStringSubmatch(text, -1) {
			add(methodWord(m[1]) + m[2])
		}
		for _, m := range djangoRE.FindAllStringSubmatch(text, -1) {
			add("/" + strings.TrimPrefix(strings.TrimPrefix(m[1], "^"), "/"))
		}
	case ".rb":
		for _, line := range strings.Split(text, "\n") {
			if m := railsRE.FindStringSubmatch(line); m != nil {
				switch m[1] {
				case "root":
					add("/")
				case "resources", "resource":
					add("/" + strings.Trim(m[2], ":/") + " (" + m[1] + ")")
				default:
					add(strings.ToUpper(m[1]) + " /" + strings.Trim(m[2], ":/"))
				}
			}
		}
	case ".php":
		for _, m := range laravelRE.FindAllStringSubmatch(text, -1) {
			add(methodWord(m[1]) + "/" + strings.TrimPrefix(m[2], "/"))
		}
	case ".go":
		for _, m := range goHandleRE.FindAllStringSubmatch(text, -1) {
			add(m[1])
		}
		for _, m := range goMethodRE.FindAllStringSubmatch(text, -1) {
			add(strings.ToUpper(m[1]) + " " + m[2])
		}
	default:
		if routeIndexRE.MatchString(text) {
			add("/")
		}
		for _, m := range routePathRE.FindAllStringSubmatch(text, -1) {
			p := m[1]
			if strings.Contains(path.Base(p), ".") && !strings.HasPrefix(p, "/") {
				continue // a file's path, not a route's
			}
			if !strings.HasPrefix(p, "/") && p != "*" {
				p = "/" + p
			}
			add(p)
		}
		for _, m := range expressRE.FindAllStringSubmatch(text, -1) {
			add(methodWord(m[1]) + m[2])
		}
	}
	return out
}

// methodWord is an HTTP method as a route's prefix ("POST "), "" for a page's
// (get, route, view).
func methodWord(m string) string {
	switch strings.ToLower(m) {
	case "post", "put", "patch", "delete":
		return strings.ToUpper(m) + " "
	}
	return ""
}

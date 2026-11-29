package orchestrator

import (
	"path"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/og-inframan/rak/api/internal/inframan"
	"github.com/og-inframan/rak/api/internal/store"
)

// The live feed (docs/plans/live-build.md, R2): what the builder does now,
// in the customer's words, a line for each meaningful thing it does —
// "Designing the Menu page", "Adding the cart", "Running the tests ✓". Each
// line is made here from the run's transcript, which the orchestrator reads
// once for every viewer. A path becomes the page or the part of the app it
// is, a command what it does (installing, building, testing), and the
// builder's own short sentences are taken where they say what it does in
// plain words. Nothing of a path, a command, code or a value is ever shown:
// a line is made of the words below and of names read from file names, or
// is the builder's sentence only where every word of it passes customerWords.

// feed is one run's feed as this process reads it.
type feed struct {
	runID string
	// since is the newest transcript event a process before fed (a build
	// resumed): the events up to it set what the feed knows, and make no
	// line.
	since int
	// lines are the lines read and not written yet.
	lines []store.Activity
	// last is the newest line's words, and lastDone whether it was a tick.
	last     string
	lastDone bool
	// checks are the tests and builds awaiting their results, by tool ID.
	checks map[string]check
	// touched are the pages and parts of the app the run has worked on.
	touched map[string]bool
	// task is the newest task the builder's task list said it is at, and
	// planned whether its planning has been said.
	task    string
	planned bool
}

// check is a test run or a build: its line, and what it is.
type check struct {
	words string
	kind  string // "tests", "build"
}

func newFeed(runID string) *feed {
	return &feed{runID: runID, checks: map[string]check{}, touched: map[string]bool{}}
}

// feedBurst is the most lines one read writes: a read that finds more (the
// first after a build was resumed) writes its newest.
const feedBurst = 12

// see takes an event of the transcript: it makes a line, a tick, or none.
func (f *feed) see(ev inframan.RunEvent, step int) {
	quiet := ev.N > 0 && ev.N <= f.since
	add := func(words string, done bool) {
		if quiet {
			f.last, f.lastDone = words, done
			return
		}
		f.add(ev, step, words, done)
	}
	switch ev.Kind {
	case "tool":
		name, subject, _ := strings.Cut(strings.TrimSpace(ev.Text), " ")
		words, kind := f.toolLine(name, strings.TrimSpace(subject), ev.Says)
		if words == "" {
			return
		}
		add(words, false)
		if kind != "" && ev.ToolID != "" {
			f.checks[ev.ToolID] = check{words: words, kind: kind}
		}
	case "result":
		c, ok := f.checks[ev.ToolID]
		if !ok {
			return
		}
		delete(f.checks, ev.ToolID)
		switch ev.Outcome {
		case inframan.OutcomePassed:
			add(c.words, true)
		case inframan.OutcomeFailed:
			if c.kind == "build" {
				add("The build found something to fix", false)
			} else {
				add("A test found something to fix", false)
			}
		}
	case "text":
		if words := narration(ev.Text); words != "" {
			add(words, false)
		}
	}
}

// add keeps a line, the same words as the last once: a tick of the line
// waiting to be written marks it in place.
func (f *feed) add(ev inframan.RunEvent, step int, words string, done bool) {
	if words == f.last && done == f.lastDone {
		return
	}
	if done && words == f.last && len(f.lines) > 0 {
		l := &f.lines[len(f.lines)-1]
		if l.Words == words && !l.Done {
			l.Done = true
			f.lastDone = true
			return
		}
	}
	f.lines = append(f.lines, store.Activity{RunID: f.runID, Seq: ev.N, At: ev.At, Step: step, Words: words, Done: done})
	f.last, f.lastDone = words, done
}

// take is the lines waiting to be written, at most feedBurst of them.
func (f *feed) take(now time.Time) []store.Activity {
	lines := f.lines
	f.lines = nil
	if len(lines) > feedBurst {
		lines = lines[len(lines)-feedBurst:]
	}
	for i := range lines {
		if lines[i].At.IsZero() || lines[i].At.After(now) {
			lines[i].At = now
		}
	}
	return lines
}

// toolLine is a tool call's line, and what it checks where it runs tests
// or a build; "" for a call that says nothing to the customer.
func (f *feed) toolLine(name, subject, says string) (string, string) {
	switch name {
	case "read", "write", "edit":
		return f.fileLine(name, subject), ""
	case "grep", "glob":
		return "Looking through the code", ""
	case "bash":
		return commandLine(subject, says)
	case "todo", "todowrite":
		if words := imperative(says); words != "" {
			if words == f.task {
				return "", ""
			}
			f.task = words
			return words, ""
		}
		if !f.planned {
			f.planned = true
			return "Planning the work", ""
		}
	case "subagents":
		return "Handing part of the work to a helper", ""
	case "web_fetch":
		return "Looking something up", ""
	case "platform_open_pull_request":
		return "Handing over what it built", ""
	case "rak_next_task":
		return "Asking what to build next", ""
	}
	return "", ""
}

// first says whether the run works on a page or part for the first time.
func (f *feed) first(key string) bool {
	if f.touched[key] {
		return false
	}
	f.touched[key] = true
	return true
}

// workspacePrefixes are what a path in the run's workspace begins with.
var workspacePrefixes = []string{"/workspace/", "./"}

// skippedPaths are where nothing the customer would know of happens.
var skippedPaths = []string{"node_modules/", ".toolchain/", "dist/", "build/", ".git/", "coverage/"}

// fileLine is a read, write or edit of a file of the app, in words.
func (f *feed) fileLine(tool, p string) string {
	for _, pre := range workspacePrefixes {
		p = strings.TrimPrefix(p, pre)
	}
	p = strings.TrimPrefix(path.Clean("/"+p), "/")
	lower := strings.ToLower(p)
	for _, s := range skippedPaths {
		if strings.HasPrefix(lower, s) || strings.Contains(lower, "/"+s) {
			return ""
		}
	}
	base := path.Base(lower)
	if base == "package-lock.json" || base == "go.sum" || base == "go.mod" || strings.HasSuffix(base, ".lock") {
		return ""
	}
	reading := tool == "read"
	switch {
	case lower == "spec.md":
		return when(reading, "Reading your plan")
	case lower == "changes.md":
		return when(reading, "Reading the change you asked for")
	case lower == "design.md" || lower == "product.md" || strings.HasPrefix(lower, "design/"):
		return when(reading, "Studying your design")
	case lower == ".rak/design-notes.md":
		if reading {
			return "Reading the design notes"
		}
		return "Writing down the design for the next steps"
	case strings.HasPrefix(lower, ".rak/skills/"):
		return when(reading, "Reading up on good design")
	case strings.HasPrefix(lower, ".rak/"):
		return ""
	case lower == "readme.md":
		return when(!reading, "Writing the app's guide")
	case lower == "inframan.yaml":
		return when(!reading, "Updating how the app runs")
	}
	if rel, ok := cutFolder(p, "frontend", "web"); ok {
		return f.frontendLine(tool, rel)
	}
	if rel, ok := cutFolder(p, "backend", "api"); ok {
		return f.backendLine(tool, rel)
	}
	return ""
}

// cutFolder is p within the first of folders it is in.
func cutFolder(p string, folders ...string) (string, bool) {
	for _, d := range folders {
		if rel, ok := strings.CutPrefix(p, d+"/"); ok {
			return rel, true
		}
	}
	return "", false
}

func when(ok bool, words string) string {
	if ok {
		return words
	}
	return ""
}

// frontendLine is a file of the app's web pages, in words.
func (f *feed) frontendLine(tool, rel string) string {
	lower := strings.ToLower(rel)
	writing := tool != "read"
	switch {
	case lower == "index.html":
		return when(writing, "Setting the app's title")
	case strings.HasPrefix(lower, "public/"):
		if strings.Contains(lower, "favicon") || strings.Contains(lower, "icon") {
			return when(writing, "Adding the app's icon")
		}
		return when(writing, "Adding pictures")
	case lower == "dockerfile" || strings.HasPrefix(lower, "nginx"):
		return when(writing, "Updating how the app is served")
	}
	src, ok := strings.CutPrefix(rel, "src/")
	if !ok {
		return ""
	}
	return f.sourceLine(tool, src)
}

// sourceLine is a file of the web pages' source (frontend/src/), in words.
func (f *feed) sourceLine(tool, src string) string {
	lower := strings.ToLower(src)
	writing := tool != "read"
	base := path.Base(src)
	ext := strings.ToLower(path.Ext(base))
	stem := strings.TrimSuffix(base, path.Ext(base))
	test := false
	for _, t := range []string{".test", ".spec"} {
		if s, ok := strings.CutSuffix(stem, t); ok {
			stem, test = s, true
		}
	}
	dir := strings.ToLower(path.Dir(src))
	switch {
	case strings.HasPrefix(lower, "test/") || strings.HasPrefix(lower, "main."):
		return ""
	case strings.EqualFold(stem, "app") && (ext == ".jsx" || ext == ".tsx"):
		switch {
		case test:
			return when(writing, "Writing tests for the app")
		case writing:
			return "Linking the pages together"
		}
		return "Looking at the app's pages"
	case stem == "app" && ext == ".js":
		return when(writing, "Naming the app")
	case ext == ".css":
		if strings.EqualFold(stem, "theme") {
			if !writing {
				return "Studying your colours and fonts"
			}
		}
		return when(writing, "Styling the app")
	case strings.HasPrefix(dir, "rak"):
		what := "sign-in"
		if l := strings.ToLower(stem); strings.Contains(l, "upload") || strings.Contains(l, "image") || strings.Contains(l, "photo") {
			what = "photo uploads"
		}
		if writing {
			return "Setting up " + what
		}
		return "Reading how " + what + " works"
	case dir == "pages" || strings.HasPrefix(dir, "pages/") || dir == "screens" || dir == "routes":
		page := pageName(stem)
		if page == "" {
			return ""
		}
		switch {
		case test:
			return when(writing, "Writing tests for the "+page+" page")
		case !writing:
			return "Looking at the " + page + " page"
		case f.first("page:" + page):
			return "Designing the " + page + " page"
		}
		return "Refining the " + page + " page"
	case isSample(dir, stem):
		if !writing {
			return ""
		}
		if name := featureName(trimWords(stem, "sample", "data", "content", "seed", "mock", "fixtures")); name != "" {
			return "Adding the sample " + name
		}
		return "Adding the sample content"
	case strings.EqualFold(stem, "api") || strings.EqualFold(stem, "useApi"):
		return when(writing, "Connecting the pages to the server")
	}
	if ext != ".jsx" && ext != ".tsx" && ext != ".js" && ext != ".ts" {
		return ""
	}
	part := partName(stem)
	if part == "" {
		return ""
	}
	switch {
	case test:
		return when(writing, "Writing tests for the "+part)
	case !writing:
		return "Looking at the " + part
	case f.first("part:" + part):
		if tool == "write" {
			return "Adding the " + part
		}
		return "Working on the " + part
	}
	return "Refining the " + part
}

// isSample says a file holds the app's sample content.
func isSample(dir, stem string) bool {
	for _, d := range strings.Split(dir, "/") {
		switch d {
		case "data", "content", "fixtures", "sample", "samples", "seed":
			return true
		}
	}
	l := strings.ToLower(stem)
	return strings.Contains(l, "sample") || strings.HasSuffix(l, "data") || strings.HasPrefix(l, "seed")
}

// backendLine is a file of the app's server, in words.
func (f *feed) backendLine(tool, rel string) string {
	lower := strings.ToLower(rel)
	writing := tool != "read"
	base := path.Base(lower)
	stem := strings.TrimSuffix(base, path.Ext(base))
	test := strings.HasSuffix(stem, "_test")
	stem = strings.TrimSuffix(stem, "_test")
	switch {
	case base == "dockerfile":
		return when(writing, "Updating how the server runs")
	case !strings.HasSuffix(base, ".go"):
		return ""
	case base == "main.go":
		return ""
	}
	seg := ""
	if r, ok := strings.CutPrefix(lower, "internal/"); ok {
		seg, _, _ = strings.Cut(r, "/")
	} else if !strings.Contains(lower, "/") && stem != "app" {
		seg = stem
	}
	switch seg {
	case "":
		switch {
		case test:
			return when(writing, "Writing tests for the server")
		case writing:
			return "Wiring up the server"
		}
		return "Looking at the server"
	case "db", "database", "store":
		return when(writing, "Setting up the database")
	case "admin":
		return when(writing, "Setting up the admin")
	case "rakkit":
		if writing {
			return "Setting up sign-in"
		}
		return "Reading how sign-in works"
	case "httpx", "http", "server", "util", "utils", "config":
		return ""
	}
	name := featureName(seg)
	if name == "" {
		return ""
	}
	switch {
	case test:
		return when(writing, "Writing tests for "+name+" on the server")
	case !writing:
		return "Looking at " + name + " on the server"
	case f.first("server:" + name):
		return "Adding " + name + " to the server"
	}
	return "Working on " + name + " on the server"
}

// commandLine is what a command does, in words, and what it checks; a
// command it does not know is the builder's own description of it where
// that is plain, else nothing.
func commandLine(cmd, says string) (string, string) {
	c := strings.ToLower(cmd)
	has := func(s ...string) bool {
		for _, x := range s {
			if strings.Contains(c, x) {
				return true
			}
		}
		return false
	}
	frontTests := has("vitest", "npm test", "npm run test", "npx jest", "jest ", "playwright test")
	goTests := has("go test")
	switch {
	case has("tc.sh setup"):
		return "Getting the tools ready", ""
	case has("tc.sh check"):
		// Every gate in one: the tests, the build and the design's check.
		return "Running the tests and the build", "tests"
	case has("impeccable") && has(" context"):
		return "Reading up on good design", ""
	case has("impeccable", "tc.sh detect"):
		return "Checking the design", ""
	case frontTests && goTests:
		return "Running the tests", "tests"
	case frontTests:
		if file := testFile(cmd); file != "" {
			// The page or part the test is of: Menu.test.jsx is the Menu page's.
			file = strings.Replace(strings.Replace(file, ".test.", ".", 1), ".spec.", ".", 1)
			if words := (newFeed("")).fileLine("read", "frontend/src/"+file); words != "" {
				if what, ok := strings.CutPrefix(words, "Looking at "); ok {
					return "Testing " + what, "tests"
				}
			}
		}
		return "Running the tests", "tests"
	case goTests:
		if pkg := goPackage(cmd, "go test"); pkg != "" {
			return "Testing " + pkg + " on the server", "tests"
		}
		return "Running the server's tests", "tests"
	case has("npm run build", "vite build"):
		return "Building the app", "build"
	case has("go build"):
		return "Building the server", "build"
	case has("go vet"):
		return "Checking the server's code", ""
	case has("eslint", "npm run lint"):
		return "Checking the code", ""
	case has("npm ci", "npm install", "npm i "):
		if fields := strings.Fields(c); len(fields) > 0 && installsPackage(fields) {
			return "Installing something the app needs", ""
		}
		return "Installing what the app needs", ""
	case has("go mod ", "go get "):
		return "Installing what the server needs", ""
	case has("git commit", "git add"):
		return "Saving its work", ""
	}
	return imperative(says), ""
}

// testFile is the test file a command runs, its path in frontend/src/.
var testFileRe = regexp.MustCompile(`(?:^|[\s/])((?:src/)?[A-Za-z0-9_./-]+\.(?:test|spec)\.[jt]sx?)\b`)

func testFile(cmd string) string {
	m := testFileRe.FindStringSubmatch(cmd)
	if m == nil {
		return ""
	}
	p := m[1]
	if i := strings.Index(p, "src/"); i >= 0 {
		p = p[i+len("src/"):]
	}
	return p
}

// goPackage is the one package of the app's server a go command names
// (./internal/orders/ is "orders"); "" for none, or all of them.
var goPackageRe = regexp.MustCompile(`\./internal/([a-z0-9_]+)`)

func goPackage(cmd, verb string) string {
	_, rest, ok := strings.Cut(cmd, verb)
	if !ok {
		return ""
	}
	rest, _, _ = strings.Cut(rest, "&&")
	m := goPackageRe.FindAllStringSubmatch(rest, -1)
	if len(m) != 1 {
		return ""
	}
	switch m[0][1] {
	case "db", "httpx", "admin", "rakkit":
		return ""
	}
	return featureName(m[0][1])
}

// installsPackage says an npm install names a package to add.
func installsPackage(fields []string) bool {
	for i, f := range fields {
		if (f == "install" || f == "i" || f == "add") && i > 0 && fields[i-1] == "npm" {
			for _, a := range fields[i+1:] {
				if a == "&&" || a == "|" || a == ";" {
					return false
				}
				if !strings.HasPrefix(a, "-") {
					return true
				}
			}
		}
	}
	return false
}

// The names a file's own name is read as. A page's name keeps its first
// letter capital ("the Menu page"), a part's is lower case ("the cart").
var (
	pageNames = map[string]string{"home": "home", "index": "home", "notfound": "not-found", "admin": "admin", "landing": "home"}
	partNames = map[string]string{
		"layout": "page layout", "states": "loading and error states", "admingate": "admin sign-in",
		"nav": "navigation", "navbar": "navigation", "navigation": "navigation",
		"index": "", "utils": "", "util": "", "helpers": "", "helper": "", "format": "", "constants": "",
		"config": "", "types": "", "common": "", "shared": "", "http": "", "api": "", "client": "",
	}
)

// pageName is a page's name from its file's: MenuPage is "Menu", Home "home".
func pageName(stem string) string {
	words := nameWords(stem)
	if len(words) > 1 && (words[len(words)-1] == "page" || words[len(words)-1] == "screen") {
		words = words[:len(words)-1]
	}
	if len(words) == 0 {
		return ""
	}
	joined := strings.Join(words, "")
	if n, ok := pageNames[joined]; ok {
		return n
	}
	name := strings.Join(words, " ")
	return strings.ToUpper(name[:1]) + name[1:]
}

// partName is a part's name from its file's: MenuItemCard is "menu item
// card", useCart "cart".
func partName(stem string) string {
	words := nameWords(stem)
	if len(words) > 1 && words[0] == "use" {
		words = words[1:]
	}
	if len(words) == 0 {
		return ""
	}
	if n, ok := partNames[strings.Join(words, "")]; ok {
		return n
	}
	return strings.Join(words, " ")
}

// featureName is a name made of a file's or folder's: menu_items is "menu
// items".
func featureName(s string) string {
	return strings.Join(nameWords(s), " ")
}

// trimWords is s without the given words of its name.
func trimWords(s string, drop ...string) string {
	var keep []string
	for _, w := range nameWords(s) {
		dropped := false
		for _, d := range drop {
			if w == d {
				dropped = true
			}
		}
		if !dropped {
			keep = append(keep, w)
		}
	}
	return strings.Join(keep, " ")
}

// nameWords are the words of an identifier, lower case: its camel case,
// hyphens and underscores split, and digits dropped. A name of no letters,
// or one too long to be a name, is none.
func nameWords(s string) []string {
	if len(s) > 40 {
		return nil
	}
	var words []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			words = append(words, strings.ToLower(string(cur)))
			cur = nil
		}
	}
	rs := []rune(s)
	for i, r := range rs {
		switch {
		case unicode.IsUpper(r) && r < unicode.MaxASCII:
			// A capital begins a word, but for one in a run of capitals.
			if i > 0 && (unicode.IsLower(rs[i-1]) || (i+1 < len(rs) && unicode.IsLower(rs[i+1]) && unicode.IsUpper(rs[i-1]))) {
				flush()
			}
			cur = append(cur, r)
		case unicode.IsLower(r) && r < unicode.MaxASCII:
			cur = append(cur, r)
		default:
			flush()
		}
	}
	flush()
	if len(words) > 5 {
		return nil
	}
	return words
}

// The verbs the builder's own words may begin with, and what each is as
// the feed says it.
var (
	phrasalVerbs = map[string]string{
		"set up": "Setting up", "hook up": "Hooking up", "wire up": "Wiring up", "clean up": "Cleaning up",
		"look at": "Looking at", "write down": "Writing down", "make sure": "Making sure",
		"fill in": "Filling in", "tidy up": "Tidying up", "double check": "Double-checking",
	}
	ingVerbs = map[string]string{
		"add": "Adding", "build": "Building", "create": "Creating", "make": "Making", "write": "Writing",
		"design": "Designing", "style": "Styling", "connect": "Connecting", "check": "Checking",
		"verify": "Checking", "test": "Testing", "run": "Running", "fix": "Fixing", "update": "Updating",
		"polish": "Polishing", "finish": "Finishing", "implement": "Building", "improve": "Improving",
		"refine": "Refining", "tidy": "Tidying", "install": "Installing", "review": "Reviewing",
		"read": "Reading", "explore": "Exploring", "plan": "Planning", "show": "Showing",
		"display": "Showing", "put": "Putting", "give": "Giving", "move": "Moving", "rename": "Renaming",
		"replace": "Replacing", "remove": "Removing", "translate": "Translating", "adjust": "Adjusting",
		"tweak": "Tweaking", "start": "Starting", "prepare": "Preparing", "extend": "Extending",
		"handle": "Handling", "keep": "Keeping", "ensure": "Making sure", "draw": "Drawing",
		"lay": "Laying", "arrange": "Arranging", "fill": "Filling", "list": "Listing", "save": "Saving",
		"wire": "Wiring", "price": "Pricing", "welcome": "Welcoming", "greet": "Greeting",
	}
	ingWords = func() map[string]bool {
		out := map[string]bool{}
		for _, v := range ingVerbs {
			out[strings.ToLower(v)] = true
		}
		for _, v := range phrasalVerbs {
			first, _, _ := strings.Cut(strings.ToLower(v), " ")
			out[first] = true
		}
		return out
	}()
)

// imperative is the builder's own few words for what it does ("Add the
// cart", "Building the Menu page") as the feed says them, "" where they are
// not a doing in plain words.
func imperative(s string) string {
	s = strings.TrimSpace(firstLine(s))
	s = strings.TrimRight(s, ".!:…")
	if s == "" {
		return ""
	}
	words := strings.Fields(s)
	first := strings.ToLower(words[0])
	var line string
	if len(words) > 1 {
		if v, ok := phrasalVerbs[first+" "+strings.ToLower(words[1])]; ok {
			line = strings.Join(append([]string{v}, words[2:]...), " ")
		}
	}
	if line == "" {
		if v, ok := ingVerbs[first]; ok {
			line = strings.Join(append([]string{v}, words[1:]...), " ")
		} else if ingWords[first] {
			line = strings.ToUpper(first[:1]) + first[1:] + strings.TrimPrefix(s, words[0])
		}
	}
	if line == "" || len(strings.Fields(line)) < 2 {
		return ""
	}
	return customerWords(line)
}

// What a sentence of the builder's begins with when it says what it does
// next.
var narrationStarts = []string{
	"now let me ", "let me ", "now i'll ", "now i will ", "i'll ", "i will ", "next, i'll ", "next i'll ",
	"next, let me ", "next let me ", "now i'm going to ", "i'm going to ", "i am going to ", "now i need to ",
	"i need to ", "time to ", "now ", "next, ", "next ",
}

// narration is the builder's own sentence of what it does next, as the
// feed says it: "Now let me add the cart." is "Adding the cart". A long
// text (its summary) is none.
func narration(text string) string {
	text = strings.TrimSpace(text)
	if text == "" || len(text) > 400 {
		return ""
	}
	sentences := strings.FieldsFunc(text, func(r rune) bool { return r == '.' || r == '!' || r == '?' || r == '\n' })
	for i, s := range sentences {
		if i >= 3 {
			break
		}
		l := strings.ToLower(strings.TrimSpace(s))
		for _, start := range narrationStarts {
			rest, ok := strings.CutPrefix(l, start)
			if !ok {
				continue
			}
			trimmed := strings.TrimSpace(s)
			if len(rest) > len(trimmed) {
				break
			}
			if words := imperative(trimmed[len(trimmed)-len(rest):]); words != "" {
				return words
			}
			break
		}
	}
	return ""
}

// jargon is the words a customer would not say: a line with one is none.
var jargon = map[string]bool{
	"api": true, "apis": true, "endpoint": true, "endpoints": true, "route": true, "routes": true,
	"router": true, "routing": true, "component": true, "components": true, "props": true, "prop": true,
	"hook": true, "hooks": true, "handler": true, "handlers": true, "schema": true, "migration": true,
	"migrations": true, "json": true, "yaml": true, "yml": true, "css": true, "html": true, "jsx": true,
	"tsx": true, "js": true, "ts": true, "go": true, "npm": true, "npx": true, "vite": true,
	"vitest": true, "jest": true, "eslint": true, "lint": true, "linter": true, "tsc": true,
	"typescript": true, "javascript": true, "react": true, "node": true, "golang": true,
	"module": true, "modules": true, "package": true, "packages": true, "dependency": true,
	"dependencies": true, "deps": true, "repo": true, "repository": true, "git": true, "commit": true,
	"commits": true, "branch": true, "merge": true, "pr": true, "pull": true, "config": true,
	"configuration": true, "env": true, "dockerfile": true, "docker": true, "nginx": true,
	"backend": true, "frontend": true, "sql": true, "query": true, "queries": true, "struct": true,
	"function": true, "functions": true, "func": true, "variable": true, "variables": true,
	"file": true, "files": true, "folder": true, "directory": true, "codebase": true, "spec": true,
	"md": true, "readme": true, "inframan": true, "toolchain": true, "impeccable": true,
	"detector": true, "mcp": true, "typecheck": true, "stub": true, "stubs": true, "mock": true,
	"mocks": true, "fixture": true, "fixtures": true, "refactor": true, "refactoring": true,
	"regex": true, "util": true, "utils": true, "token": true, "tokens": true, "secret": true,
	"secrets": true, "password": true, "passwords": true, "key": true, "keys": true, "localhost": true,
	"url": true, "urls": true, "http": true, "https": true, "handoff": true, "todo": true, "todos": true,
	"lockfile": true, "pipeline": true, "deploy": true, "deployment": true,
	"release": true, "staging": true, "prod": true, "db": true, "sdk": true, "cli": true,
}

// customerWords is a line as the feed shows it where every word of it is
// plain, else "": no path, no code, no value, no jargon, nothing long.
func customerWords(line string) string {
	line = strings.TrimSpace(line)
	line = mobile.ReplaceAllStringFunc(line, func(m string) string {
		if strings.HasPrefix(strings.ToLower(m), "on") {
			return "on a phone"
		}
		return "phone"
	})
	if line == "" || len([]rune(line)) > 60 {
		return ""
	}
	if strings.ContainsAny(line, "/\\`{}<>=$@#|_*[]();:\"~^%+") {
		return ""
	}
	for _, w := range strings.Fields(line) {
		bare := strings.Trim(w, ",.!?’'")
		if bare == "" {
			continue
		}
		lw := strings.ToLower(bare)
		if jargon[lw] || jargon[strings.TrimSuffix(strings.TrimSuffix(lw, "’s"), "'s")] {
			return ""
		}
		if strings.Contains(bare, ".") || len(bare) > 20 {
			return ""
		}
		letters, digits, inner := 0, 0, false
		for i, r := range bare {
			switch {
			case unicode.IsDigit(r):
				digits++
			case unicode.IsLetter(r):
				letters++
				if i > 0 && unicode.IsUpper(r) {
					inner = true
				}
			}
		}
		// A word of letters and digits, or with a capital inside (an
		// identifier), is no word of the customer's.
		if (letters > 0 && digits > 0) || inner {
			return ""
		}
		if upper := strings.ToUpper(bare); bare == upper && letters >= 3 && bare != "PIN" && bare != "SMS" {
			return ""
		}
	}
	return strings.ToUpper(line[:1]) + line[1:]
}

var mobile = regexp.MustCompile(`(?i)\b(on )?mobile\b`)

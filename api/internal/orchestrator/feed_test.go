package orchestrator

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/inframan"
	"github.com/og-inframan/rak/api/internal/orchestrator/storefake"
	"github.com/og-inframan/rak/api/internal/store"
)

func tool(n int, text string) inframan.RunEvent {
	return inframan.RunEvent{N: n, Kind: "tool", Text: text, ToolID: fmt.Sprintf("t%d", n)}
}

// feedOf is the words of the lines a fresh feed makes of the events.
func feedOf(events ...inframan.RunEvent) []string {
	f := newFeed("run-1")
	for _, ev := range events {
		f.see(ev, 1)
	}
	var out []string
	for _, l := range f.take(time.Now()) {
		w := l.Words
		if l.Done {
			w += " ✓"
		}
		out = append(out, w)
	}
	return out
}

func TestTheFeedSaysWhatTheBuilderDoesInTheCustomersWords(t *testing.T) {
	says := func(text, s string) inframan.RunEvent {
		ev := tool(1, text)
		ev.Says = s
		return ev
	}
	for _, c := range []struct {
		ev   inframan.RunEvent
		want string
	}{
		// Files, as the page or part of the app they are.
		{tool(1, "read SPEC.md"), "Reading your plan"},
		{tool(1, "read /workspace/DESIGN.md"), "Studying your design"},
		{tool(1, "read design/home.html"), "Studying your design"},
		{tool(1, "read .rak/skills/impeccable/SKILL.md"), "Reading up on good design"},
		{tool(1, "read CHANGES.md"), "Reading the change you asked for"},
		{tool(1, "write frontend/src/pages/Menu.jsx"), "Designing the Menu page"},
		{tool(1, "edit /workspace/frontend/src/pages/MenuPage.jsx"), "Designing the Menu page"},
		{tool(1, "edit frontend/src/pages/Home.jsx"), "Designing the home page"},
		{tool(1, "write frontend/src/pages/OrderHistory.jsx"), "Designing the Order history page"},
		{tool(1, "read frontend/src/pages/Menu.jsx"), "Looking at the Menu page"},
		{tool(1, "write frontend/src/pages/Menu.test.jsx"), "Writing tests for the Menu page"},
		{tool(1, "write frontend/src/components/Cart.jsx"), "Adding the cart"},
		{tool(1, "write frontend/src/components/MenuItemCard.jsx"), "Adding the menu item card"},
		{tool(1, "edit frontend/src/components/Layout.jsx"), "Working on the page layout"},
		{tool(1, "edit frontend/src/components/AdminGate.jsx"), "Working on the admin sign-in"},
		{tool(1, "write frontend/src/lib/useCart.js"), "Adding the cart"},
		{tool(1, "write frontend/src/data/menu.js"), "Adding the sample menu"},
		{tool(1, "write frontend/src/sampleData.js"), "Adding the sample content"},
		{tool(1, "edit frontend/src/App.jsx"), "Linking the pages together"},
		{tool(1, "edit frontend/src/app.js"), "Naming the app"},
		{tool(1, "edit frontend/src/styles.css"), "Styling the app"},
		{tool(1, "read frontend/src/theme.css"), "Studying your colours and fonts"},
		{tool(1, "edit frontend/src/lib/api.js"), "Connecting the pages to the server"},
		{tool(1, "read frontend/src/rak/PhoneSignIn.jsx"), "Reading how sign-in works"},
		{tool(1, "edit frontend/index.html"), "Setting the app's title"},
		{tool(1, "write frontend/public/hero.jpg"), "Adding pictures"},
		{tool(1, "write backend/internal/orders/orders.go"), "Adding orders to the server"},
		{tool(1, "write backend/internal/menu_items/handlers.go"), "Adding menu items to the server"},
		{tool(1, "write backend/internal/orders/orders_test.go"), "Writing tests for orders on the server"},
		{tool(1, "edit backend/internal/db/migrations.go"), "Setting up the database"},
		{tool(1, "edit backend/app.go"), "Wiring up the server"},
		{tool(1, "edit backend/internal/admin/admin.go"), "Setting up the admin"},
		{tool(1, "write .rak/design-notes.md"), "Writing down the design for the next steps"},
		{tool(1, "write README.md"), "Writing the app's guide"},
		{tool(1, "edit inframan.yaml"), "Updating how the app runs"},
		{tool(1, "grep useState"), "Looking through the code"},
		{tool(1, "glob frontend/src/**/*.jsx"), "Looking through the code"},
		// Commands, as what they do.
		{tool(1, "bash sh .rak/tc.sh setup"), "Getting the tools ready"},
		{tool(1, "bash sh .rak/tc.sh sh -c 'cd frontend && npm test 2>&1 | tail -30'"), "Running the tests"},
		{tool(1, "bash cd frontend && npx vitest run src/pages/Orders.test.jsx"), "Testing the Orders page"},
		{tool(1, "bash sh .rak/tc.sh sh -c 'cd backend && go test ./internal/orders/'"), "Testing orders on the server"},
		{tool(1, "bash sh .rak/tc.sh sh -c 'cd backend && go vet ./... && go test ./...'"), "Running the server's tests"},
		{tool(1, "bash sh .rak/tc.sh sh -c 'cd frontend && npm run build'"), "Building the app"},
		{tool(1, "bash sh .rak/tc.sh sh -c 'cd backend && go build ./...'"), "Building the server"},
		{tool(1, "bash sh .rak/tc.sh sh .rak/skills/impeccable/scripts/impeccable detect frontend/src"), "Checking the design"},
		// The toolchain's own: every gate at once, the detector, and a
		// command run quietly, read as the command it runs.
		{tool(1, "bash sh .rak/tc.sh check"), "Running the tests and the build"},
		{tool(1, "bash sh .rak/tc.sh check frontend"), "Running the tests and the build"},
		{tool(1, "bash sh .rak/tc.sh detect"), "Checking the design"},
		{tool(1, "bash sh .rak/tc.sh quiet sh -c 'cd frontend && npx vitest run src/pages/Orders.test.jsx'"), "Testing the Orders page"},
		{tool(1, "bash sh .rak/tc.sh quiet sh -c 'cd backend && go test ./internal/orders/'"), "Testing orders on the server"},
		{tool(1, "bash sh .rak/tc.sh sh .rak/skills/impeccable/scripts/impeccable context"), "Reading up on good design"},
		{tool(1, "bash sh .rak/tc.sh sh -c 'cd frontend && npm install date-fns'"), "Installing something the app needs"},
		{tool(1, "bash cd frontend && npm ci"), "Installing what the app needs"},
		{tool(1, "bash cd backend && go mod tidy"), "Installing what the server needs"},
		{tool(1, "bash git add -A && git commit -m wip"), "Saving its work"},
		// A command it does not know: the builder's own words, where plain.
		{says("bash curl -s localhost:8080/", "Check the page loads on mobile"), "Checking the page loads on a phone"},
		{says("bash ls -la frontend/src", "List the files"), ""},
		{says("bash echo $RAK_KIT_KEY", "Print the kit key"), ""},
		{tool(1, "bash cat frontend/src/App.jsx"), ""},
		// The builder's task list, its task in progress.
		{says("todo", "Build the Menu page with its sample dishes"), "Building the Menu page with its sample dishes"},
		{says("todo", "Read SPEC.md and DESIGN.md"), "Planning the work"},
		{tool(1, "todo"), "Planning the work"},
		// The rest.
		{tool(1, "platform_open_pull_request Step 1: Menu and ordering"), "Handing over what it built"},
		{tool(1, "rak_next_task"), "Asking what to build next"},
		{tool(1, "web_fetch https://example.com/x"), "Looking something up"},
		{tool(1, "inframan_get_logs"), ""},
		{tool(1, "platform_post_message"), ""},
		{tool(1, "mystery thing"), ""},
		// What says nothing to the customer.
		{tool(1, "read frontend/node_modules/react/index.js"), ""},
		{tool(1, "read frontend/package-lock.json"), ""},
		{tool(1, "write backend/main.go"), ""},
		{tool(1, "read .rak/platform.md"), ""},
		{tool(1, "read frontend/src/main.jsx"), ""},
	} {
		got := strings.Join(feedOf(c.ev), " | ")
		if got != c.want {
			t.Errorf("%q (%q) is %q, want %q", c.ev.Text, c.ev.Says, got, c.want)
		}
	}
}

func TestTheBuildersOwnSentencesAreTakenWhereTheySayWhatItDoes(t *testing.T) {
	for text, want := range map[string]string{
		"Now let me add the cart to the Menu page.":                           "Adding the cart to the Menu page",
		"I'll check how it looks on mobile.":                                  "Checking how it looks on a phone",
		"Good. Next, I'll set up the opening hours.":                          "Setting up the opening hours",
		"The menu is done. Now I'll write the order form.":                    "Writing the order form",
		"Let me read SPEC.md first.":                                          "",
		"Let me look at the existing components.":                             "",
		"Now let me fix the failing test in src/pages/Menu.test.jsx.":         "",
		"I'll wire the API route for orders.":                                 "",
		"The tests pass.":                                                     "",
		"Let me set the admin PIN.":                                           "",
		"I will style the hero with the palette's amber.":                     "Styling the hero with the palette's amber",
		"Now I need to make the cart remember what was added across a reload": "Making the cart remember what was added across a reload",
		strings.Repeat("A long summary of what was built. ", 20):              "",
	} {
		got := strings.Join(feedOf(inframan.RunEvent{N: 1, Kind: "text", Text: text}), " | ")
		if got != want {
			t.Errorf("%q is %q, want %q", text, got, want)
		}
	}
}

// Nothing of a path, a command, code or a value reaches a line, whatever
// the builder does.
func TestTheFeedNeverShowsAPathACommandOrASecret(t *testing.T) {
	var events []inframan.RunEvent
	hostile := []string{
		"write frontend/src/pages/sk_live_51H8xYz.jsx",
		"write frontend/src/components/AKIAIOSFODNN7EXAMPLE.jsx",
		"edit frontend/src/pages/Menu2024Special.jsx",
		"bash export RAK_KIT_KEY=rk_live_abc123 && npm test",
		"bash curl -H 'Authorization: Bearer ghp_abcdef1234567890' https://api.github.com",
		"bash psql postgres://user:hunter2@db:5432/app",
		"write backend/internal/x9f8e7d6c5b4a3/x.go",
		"read /etc/passwd",
		"edit ../../outside.js",
		"glob **/*.env",
	}
	for i, h := range hostile {
		ev := tool(i+1, h)
		ev.Says = []string{"Set KEY=abc123", "Use token ghp_abcdef", "Write the .env file", "Add `secret`",
			"Connect to postgres://u:p@h/db", "Add the sk_live_51H8xYz key", "Run tests", "Check", "Run npm test", "Fix it"}[i]
		events = append(events, ev)
		events = append(events, inframan.RunEvent{N: 100 + i, Kind: "text", Text: "Now let me add " + h + "."})
	}
	bad := regexp.MustCompile(`[/\\=.$@#:_` + "`" + `]|[0-9]|sk|ghp|AKIA|hunter|key|token|secret|npm|postgres|env`)
	for _, line := range feedOf(events...) {
		if bad.MatchString(strings.TrimSuffix(line, " ✓")) {
			t.Errorf("a line shows what it must not: %q", line)
		}
	}
}

func TestATestThatPassedGetsItsTick(t *testing.T) {
	passed := func(n int, id string) inframan.RunEvent {
		return inframan.RunEvent{N: n, Kind: "result", ToolID: id, Outcome: inframan.OutcomePassed}
	}
	// Read together: the line waiting is ticked where it is.
	if got := feedOf(tool(1, "bash npm test"), passed(2, "t1")); strings.Join(got, "|") != "Running the tests ✓" {
		t.Fatalf("lines %q", got)
	}
	// Read apart: the line written stays, and its tick follows it.
	f := newFeed("run-1")
	f.see(tool(1, "bash npm test"), 1)
	first := f.take(time.Now())
	f.see(passed(2, "t1"), 1)
	second := f.take(time.Now())
	if len(first) != 1 || first[0].Done || len(second) != 1 || !second[0].Done || second[0].Words != "Running the tests" {
		t.Fatalf("lines %+v then %+v", first, second)
	}
	// A failure says so; a result that says nothing, or of a call that
	// checked nothing, makes no line.
	failed := inframan.RunEvent{N: 2, Kind: "result", ToolID: "t1", Outcome: inframan.OutcomeFailed}
	if got := feedOf(tool(1, "bash npm test"), failed); strings.Join(got, "|") != "Running the tests|A test found something to fix" {
		t.Fatalf("lines %q", got)
	}
	built := inframan.RunEvent{N: 2, Kind: "result", ToolID: "t1", Outcome: inframan.OutcomeFailed}
	if got := feedOf(tool(1, "bash npm run build"), built); strings.Join(got, "|") != "Building the app|The build found something to fix" {
		t.Fatalf("lines %q", got)
	}
	if got := feedOf(tool(1, "bash npm test"), inframan.RunEvent{N: 2, Kind: "result", ToolID: "t1"}); len(got) != 1 {
		t.Fatalf("lines %q", got)
	}
	if got := feedOf(tool(1, "write frontend/src/pages/Menu.jsx"), passed(2, "t1")); len(got) != 1 || strings.HasSuffix(got[0], "✓") {
		t.Fatalf("lines %q", got)
	}
}

func TestTheFeedSaysEachThingOnce(t *testing.T) {
	got := feedOf(
		tool(1, "grep useState"), tool(2, "glob **/*.jsx"), tool(3, "grep Cart"),
		tool(4, "write frontend/src/pages/Menu.jsx"), tool(5, "edit frontend/src/pages/Menu.jsx"),
		tool(6, "edit frontend/src/pages/Menu.jsx"), tool(7, "bash cat x"), tool(8, "edit frontend/src/pages/Menu.jsx"),
	)
	want := "Looking through the code|Designing the Menu page|Refining the Menu page"
	if strings.Join(got, "|") != want {
		t.Fatalf("lines %q", got)
	}
	// A read that finds many lines at once (after the build was resumed)
	// writes its newest.
	var many []inframan.RunEvent
	for i := 0; i < 30; i++ {
		many = append(many, tool(i+1, fmt.Sprintf("write frontend/src/components/%s.jsx", strings.Repeat("Part", 1)+string(rune('A'+i%26))+string(rune('a'+i/26)))))
	}
	if got := feedOf(many...); len(got) != feedBurst {
		t.Fatalf("%d lines of one read", len(got))
	}
}

func TestAResumedFeedWritesNoLineTwice(t *testing.T) {
	f := newFeed("run-1")
	f.since = 2
	f.see(tool(1, "write frontend/src/pages/Menu.jsx"), 1)
	f.see(tool(2, "bash npm test"), 1)
	f.see(tool(3, "edit frontend/src/pages/Menu.jsx"), 1)
	f.see(inframan.RunEvent{N: 4, Kind: "result", ToolID: "t2", Outcome: inframan.OutcomePassed}, 1)
	var got []string
	for _, l := range f.take(time.Now()) {
		got = append(got, fmt.Sprintf("%d %s %v", l.Seq, l.Words, l.Done))
	}
	// What the process before saw sets what this one knows: the page is
	// worked on again, and the test it ran is ticked.
	if strings.Join(got, "|") != "3 Refining the Menu page false|4 Running the tests true" {
		t.Fatalf("lines %q", got)
	}
}

// timedPlatform is the fake platform with a transcript that grows as the
// clock does: each event is there from its time on, as Inframan's is once
// the runtime reports it.
type timedPlatform struct {
	*fakePlatform
	clock  *clock
	mu     sync.Mutex
	after  []time.Duration
	events []inframan.RunEvent
	start  time.Time
	reads  int
}

func (p *timedPlatform) RunEvents(_ context.Context, _ string, offset int) ([]inframan.RunEvent, int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.reads++
	now := p.clock.Now()
	if p.start.IsZero() {
		p.start = now
	}
	n := 0
	for n < len(p.events) && !p.start.Add(p.after[n]).After(now) {
		n++
	}
	if offset >= n {
		return nil, offset, nil
	}
	out := append([]inframan.RunEvent{}, p.events[offset:n]...)
	for i := range out {
		out[i].At = p.start.Add(p.after[offset+i])
	}
	return out, n, nil
}

// writes is the store, keeping when each line of a feed was written.
type writes struct {
	*storefake.Store
	clock   *clock
	mu      sync.Mutex
	written []store.Activity
	at      []time.Time
}

func (s *writes) AddActivity(ctx context.Context, buildID string, lines []store.Activity) error {
	s.mu.Lock()
	for _, l := range lines {
		s.written = append(s.written, l)
		s.at = append(s.at, s.clock.Now())
	}
	s.mu.Unlock()
	return s.Store.AddActivity(ctx, buildID, lines)
}

func TestTheFeedKeepsUpWithTheBuilder(t *testing.T) {
	e := newEnv(t)
	tp := &timedPlatform{fakePlatform: e.pf, clock: e.clock}
	// The builder does a meaningful thing every 1.5 s for half a minute.
	pages := strings.Fields("Menu Cart Orders About Contact Gallery Events Booking Reviews Offers " +
		"Team Story Hours Map Catering Gifts Delivery Pickup Rewards Careers")
	for i, page := range pages {
		tp.after = append(tp.after, time.Duration(1500*(i+1))*time.Millisecond)
		tp.events = append(tp.events, tool(i+1, "write frontend/src/pages/"+page+".jsx"))
	}
	e.pf.scripts = []runScript{{status: inframan.RunSucceeded, pr: true, files: 3, polls: 5, cost: 1}}
	ws := &writes{Store: e.st, clock: e.clock}
	cfg := e.config("w1")
	eng := New(cfg, ws, tp, e.gh)
	e.runAll(eng)
	_, b := e.reload()
	if b.Status != store.BuildSucceeded {
		t.Fatalf("build %+v", b)
	}
	if len(ws.written) != 20 {
		t.Fatalf("%d lines for 20 pages", len(ws.written))
	}
	for i, l := range ws.written {
		want := "Designing the " + pages[i] + " page"
		if l.Words != want || l.Step != 1 || l.RunID != "run-1" || l.Seq != i+1 {
			t.Fatalf("line %d is %+v", i, l)
		}
		// Each line is the time the builder did it, and is written within
		// a read of it: two seconds.
		if !l.At.Equal(tp.start.Add(tp.after[i])) {
			t.Fatalf("line %d at %s, done at %s", i, l.At, tp.start.Add(tp.after[i]))
		}
		if lag := ws.at[i].Sub(l.At); lag < 0 || lag > 2*time.Second {
			t.Fatalf("line %d written %s after it was done", i, lag)
		}
	}
	// The run's state is read once a poll still; its transcript every two
	// seconds between.
	if tp.reads < 20 {
		t.Fatalf("the transcript was read %d times", tp.reads)
	}
	// The build's stages keep their own lines: none of the feed's.
	for _, m := range e.messages(b.ID) {
		if strings.Contains(m, "Designing the") {
			t.Fatalf("the feed's line among the build's events: %q", m)
		}
	}
	// What the store keeps is what was written.
	kept, err := e.st.Activity(context.Background(), b.ID, 0, 0)
	if err != nil || len(kept) != 20 {
		t.Fatalf("kept %d lines: %v", len(kept), err)
	}
}

func TestAResumedBuildWritesNoLineTwice(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	// A process before wrote the run's first two lines, and stopped.
	if err := e.st.AddActivity(ctx, e.build.ID, []store.Activity{
		{RunID: "run-1", Seq: 1, Words: "Reading your plan"},
		{RunID: "run-1", Seq: 2, Words: "Designing the Menu page"},
	}); err != nil {
		t.Fatal(err)
	}
	e.pf.scripts = []runScript{{status: inframan.RunSucceeded, pr: true, files: 3, polls: 2, cost: 1, events: []inframan.RunEvent{
		tool(1, "read SPEC.md"), tool(2, "write frontend/src/pages/Menu.jsx"),
		tool(3, "edit frontend/src/pages/Menu.jsx"), tool(4, "bash npm test"),
	}}}
	e.runAll(e.engine("w2"))
	kept, _ := e.st.Activity(ctx, e.build.ID, 0, 0)
	var got []string
	for _, a := range kept {
		got = append(got, a.Words)
	}
	if strings.Join(got, "|") != "Reading your plan|Designing the Menu page|Refining the Menu page|Running the tests" {
		t.Fatalf("feed %q", got)
	}
}

// noFeed is a store that keeps no live feed.
type noFeed struct{ store.Store }

func TestAStoreWithNoFeedGetsTheNewestLineAmongItsEvents(t *testing.T) {
	e := newEnv(t)
	e.runAll(New(e.config("w1"), noFeed{e.st}, e.pf, e.gh))
	_, b := e.reload()
	lines := e.messages(b.ID)
	if !hasLine(lines, "run: Handing over what it built") {
		t.Fatalf("no progress line in\n%s", strings.Join(lines, "\n"))
	}
	for _, l := range lines {
		if strings.Contains(l, "npm") || strings.Contains(l, "api/main.go") {
			t.Fatalf("a raw tool line: %q", l)
		}
	}
}

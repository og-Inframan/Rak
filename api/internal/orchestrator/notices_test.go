package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/inframan"
	"github.com/og-inframan/rak/api/internal/orchestrator/storefake"
	"github.com/og-inframan/rak/api/internal/store"
)

// Notices: the customer is told in the conversation, by the orchestrator, as
// their build moves on (store/notice.go).

const liveURL = "https://web-bakery.prod-1234abcd.inframan.live"

type noticeOf struct {
	text string
	card store.NoticeCard
}

// notices is the project's notices, oldest first, each checked to be the
// assistant's with its card's sentence as its text.
func (e *env) notices() []noticeOf {
	e.t.Helper()
	var out []noticeOf
	for _, m := range e.st.Notices(e.project.ID) {
		var card store.NoticeCard
		if err := json.Unmarshal(m.Data, &card); err != nil {
			e.t.Fatalf("a notice's data %s: %v", m.Data, err)
		}
		if m.Role != store.RoleAssistant || m.Kind != store.KindNotice || m.Text != card.Sentence || m.Text == "" {
			e.t.Fatalf("a notice is %+v", m)
		}
		out = append(out, noticeOf{text: m.Text, card: card})
	}
	return out
}

func (e *env) noticeTexts() []string {
	var out []string
	for _, n := range e.notices() {
		out = append(out, n.text)
	}
	return out
}

func (e *env) wantNotices(want ...string) []noticeOf {
	e.t.Helper()
	got := e.notices()
	texts := e.noticeTexts()
	if strings.Join(texts, "\n") != strings.Join(want, "\n") {
		e.t.Fatalf("the notices are\n%s\nwant\n%s", strings.Join(texts, "\n"), strings.Join(want, "\n"))
	}
	return got
}

func TestStepOneLiveSaysStepTwoIsBeingBuilt(t *testing.T) {
	e := newBareEnv(t)
	e.proposeWithSteps(bakerySteps)
	e.build = e.buildWithDesign()
	if _, err := e.engine("w1").RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	ns := e.wantNotices("Step 1 of 3, Browse cakes, is live: " + liveURL + ". Now building step 2 of 3: Order a cake.")
	bs := e.builds()
	got := ns[0].card
	want := store.NoticeCard{Event: store.NoticeLive, BuildID: bs[0].ID, BuildKind: store.BuildInitial, Step: 1, Steps: 3,
		Title: "Browse cakes", URL: liveURL, Sentence: ns[0].text,
		Next: &store.NoticeNext{BuildID: bs[1].ID, BuildKind: store.BuildStep, Step: 2, Steps: 3, Title: "Order a cake"}}
	if gotJSON, wantJSON := mustJSON(t, got), mustJSON(t, want); gotJSON != wantJSON {
		t.Fatalf("the notice's card is\n%s\nwant\n%s", gotJSON, wantJSON)
	}
	// Written after the planner's words and the customer's: in time order.
	msgs, _ := e.st.Messages(context.Background(), e.project.ID, 0)
	if last := msgs[len(msgs)-1]; last.Kind != store.KindNotice {
		t.Fatalf("the newest message is %+v", last)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestEveryStepLiveIsToldOnceAndTheLastSaysAll(t *testing.T) {
	e := newBareEnv(t)
	e.proposeWithSteps(bakerySteps)
	e.build = e.buildWithDesign()
	e.runAll(e.engine("w1"))
	ns := e.wantNotices(
		"Step 1 of 3, Browse cakes, is live: "+liveURL+". Now building step 2 of 3: Order a cake.",
		"Step 2 of 3, Order a cake, is live: "+liveURL+". Now building step 3 of 3: See the orders.",
		"All 3 steps are live: "+liveURL+".",
	)
	if last := ns[2].card; last.Event != store.NoticeAllLive || last.Step != 3 || last.Steps != 3 || last.Next != nil || last.BuildKind != store.BuildStep {
		t.Fatalf("the last notice's card is %+v", last)
	}
}

func TestAnAppBuiltInOneIsLive(t *testing.T) {
	e := newEnv(t) // a spec from before steps
	e.runAll(e.engine("w1"))
	ns := e.wantNotices("Your app is live: " + liveURL + ".")
	if c := ns[0].card; c.Event != store.NoticeAllLive || c.Step != 1 || c.Steps != 1 || c.URL != liveURL {
		t.Fatalf("the notice's card is %+v", c)
	}
}

func TestAChangeLiveIsTold(t *testing.T) {
	e := newEnv(t)
	e.liveProject("Add a gallery of cakes to the home page.")
	e.runAll(e.engine("w1"))
	ns := e.wantNotices("Your app is live: "+liveURL+".", "Your change is live: "+liveURL+".")
	if c := ns[1].card; c.Event != store.NoticeChangeLive || c.BuildKind != store.BuildChange || c.Step != 0 || c.Next != nil {
		t.Fatalf("the change's notice's card is %+v", c)
	}
}

func TestAChangeThatWaitedIsToldAsItStarts(t *testing.T) {
	e := newBareEnv(t)
	ctx := context.Background()
	e.proposeWithSteps(bakerySteps)
	e.build = e.buildWithDesign()
	// The customer accepts a change while step 2 is being built: step 2's
	// notice says it is made next, and the change's that step 3 follows.
	e.pf.onAgent = func(looks int) {
		if looks == 4 {
			c, _ := e.st.ProposeChange(ctx, e.project.ID, "Show the cakes' sizes.\n\nUnder each cake's name, its sizes and their prices.")
			_, _ = e.st.AcceptChange(ctx, c.ID)
		}
	}
	e.runAll(e.engine("w1"))
	ns := e.wantNotices(
		"Step 1 of 3, Browse cakes, is live: "+liveURL+". Now building step 2 of 3: Order a cake.",
		"Step 2 of 3, Order a cake, is live: "+liveURL+". Now making your change: Show the cakes' sizes.",
		"Your change is live: "+liveURL+". Now building step 3 of 3: See the orders.",
		"All 3 steps are live: "+liveURL+".",
	)
	if n := ns[1].card.Next; n == nil || n.BuildKind != store.BuildChange || n.Change != "Show the cakes' sizes." || n.BuildID != e.builds()[2].ID {
		t.Fatalf("step 2's notice's next is %+v", n)
	}
}

func TestTwoChangesInARowSayTheNext(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.liveProject("Add a gallery.")
	// A second change accepted while the first is built waits for it.
	e.pf.onAgent = func(looks int) {
		if looks == 4 {
			c, _ := e.st.ProposeChange(ctx, e.project.ID, strings.Repeat("Make the prices bigger and bolder on every page ", 4))
			_, _ = e.st.AcceptChange(ctx, c.ID)
		}
	}
	e.runAll(e.engine("w1"))
	texts := e.noticeTexts()
	if len(texts) != 3 || !strings.HasPrefix(texts[1], "Your change is live: "+liveURL+". Now making your next change: Make the prices bigger") ||
		!strings.HasSuffix(texts[1], "…") || len([]rune(texts[1])) > 220 || texts[2] != "Your change is live: "+liveURL+"." {
		t.Fatalf("the notices are %q", texts)
	}
}

func TestAFirstBuildThatFailsIsTold(t *testing.T) {
	e := newEnv(t)
	e.pf.status, e.pf.statusWhy = "failing", "Its newest release failed: the image could not be pulled."
	e.runAll(e.engine("w1"))
	ns := e.wantNotices("Your app did not go live: The builder could not be released. Nothing is live yet; tell the planner, and it can help you try again.")
	if c := ns[0].card; c.Event != store.NoticeFailed || c.URL != "" || c.Next != nil {
		t.Fatalf("the notice's card is %+v", c)
	}
}

func TestAStepThatFailsForGoodIsToldWithTheAppStillLive(t *testing.T) {
	e := newBareEnv(t)
	e.proposeWithSteps(bakerySteps)
	e.build = e.buildWithDesign()
	// Step 2's release and both its fixes fail: the fixes are the same work,
	// and only the failure for good is told.
	e.pf.releases = []string{"succeeded", "failed", "failed", "failed"}
	e.runAll(e.engine("w1"))
	ns := e.wantNotices(
		"Step 1 of 3, Browse cakes, is live: "+liveURL+". Now building step 2 of 3: Order a cake.",
		"Step 2 of 3, Order a cake, did not go live: The app's release 4 failed, and RAK's 2 fixes did not mend it. Your app stays live with the steps before it: "+liveURL+". You can try again from step 2 on your project page.",
	)
	if c := ns[1].card; c.Event != store.NoticeFailed || c.BuildKind != store.BuildFix || c.Step != 2 || c.URL != liveURL {
		t.Fatalf("the failure's card is %+v", c)
	}
	// The project's error says the same, with the detail.
	if p := e.project1(); !strings.HasPrefix(p.Error, "Step 2 of 3, Order a cake, did not go live: The app's release 4 failed") {
		t.Fatalf("the project's error is %q", p.Error)
	}
}

func TestAChangeThatFailsIsTold(t *testing.T) {
	e := newEnv(t)
	e.liveProject("Add a gallery.")
	e.pf.scripts = []runScript{{status: inframan.RunFailed, polls: 1}, {status: inframan.RunFailed, err: "The model refused the request.", polls: 1}}
	e.runAll(e.engine("w1"))
	e.wantNotices("Your app is live: "+liveURL+".",
		"Your change did not go live: The builder could not finish the change. Your app stays live as it was: "+liveURL+".")
}

func TestAFailedChangeSaysTheStepThatFollows(t *testing.T) {
	e := newBareEnv(t)
	ctx := context.Background()
	e.proposeWithSteps(bakerySteps)
	e.build = e.buildWithDesign()
	e.pf.onAgent = func(looks int) {
		if looks == 4 {
			c, _ := e.st.ProposeChange(ctx, e.project.ID, "Show the cakes' sizes.")
			_, _ = e.st.AcceptChange(ctx, c.ID)
		}
	}
	// Step 1's run, step 2's, then the change's two that fail.
	e.pf.scripts = []runScript{success, success, {status: inframan.RunFailed, polls: 1}, {status: inframan.RunFailed, polls: 1}}
	e.runAll(e.engine("w1"))
	texts := e.noticeTexts()
	if len(texts) != 4 || texts[2] != "Your change did not go live: The builder could not finish the change. Your app stays live as it was: "+liveURL+". Now building step 3 of 3: See the orders." {
		t.Fatalf("the notices are %q", texts)
	}
}

func TestABackgroundBuildTellsNothing(t *testing.T) {
	e := newBareEnv(t)
	ctx := context.Background()
	e.proposeWithSteps(bakerySteps)
	bg, _, _ := e.st.PrewarmBuild(ctx, e.project.ID)
	e.build = bg
	e.runAll(e.engine("w1"))
	e.clock.Add(5 * time.Second)
	e.runAll(e.engine("w1")) // a second wait at go
	if got := e.noticeTexts(); len(got) != 0 {
		t.Fatalf("a background build waiting at go told %q", got)
	}
	// Cancelled after a day: still nothing.
	e.clock.Add(25 * time.Hour)
	e.runAll(e.engine("w1"))
	if b := e.build1(bg.ID); b.Status != store.BuildCancelled {
		t.Fatalf("the build is %+v", b)
	}
	if got := e.noticeTexts(); len(got) != 0 {
		t.Fatalf("a cancelled background build told %q", got)
	}
}

func TestABackgroundBuildThatFailsTellsNothing(t *testing.T) {
	e := newBareEnv(t)
	ctx := context.Background()
	e.proposeWithSteps(bakerySteps)
	e.pf.status, e.pf.statusWhy = "failing", "Its release failed."
	bg, _, _ := e.st.PrewarmBuild(ctx, e.project.ID)
	e.build = bg
	e.runAll(e.engine("w1"))
	if b := e.build1(bg.ID); b.Status != store.BuildFailed {
		t.Fatalf("the build is %+v", b)
	}
	if got := e.noticeTexts(); len(got) != 0 {
		t.Fatalf("a background build's failure told %q", got)
	}
}

// givenAsFailed is the store as Build with this design reaches it at the
// moment the background build's failure is said, before it is written.
type givenAsFailed struct {
	store.Store
	give func()
}

func (g *givenAsFailed) AddBuildEvent(ctx context.Context, buildID string, stage store.BuildStage, message string) error {
	if strings.HasPrefix(message, "The builder could not be released") && g.give != nil {
		g.give()
		g.give = nil
	}
	return g.Store.AddBuildEvent(ctx, buildID, stage, message)
}

func TestABackgroundBuildGivenItsSpecAsItFailsIsTold(t *testing.T) {
	e := newBareEnv(t)
	ctx := context.Background()
	e.proposeWithSteps(bakerySteps)
	e.pf.status, e.pf.statusWhy = "failing", "Its release failed."
	bg, _, _ := e.st.PrewarmBuild(ctx, e.project.ID)
	e.build = bg
	st := &givenAsFailed{Store: e.st, give: func() { e.buildWithDesign() }}
	if _, err := New(e.config("w1"), st, e.pf, e.gh).RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if p := e.project1(); p.Status != store.ProjectFailed {
		t.Fatalf("the project is %+v", p)
	}
	e.wantNotices("Your app did not go live: The builder could not be released. Nothing is live yet; tell the planner, and it can help you try again.")
}

// A build's end is told once, wherever the orchestrator stops and starts
// again.
func TestANoticeIsKeptOnceWhereverTheBuildStops(t *testing.T) {
	e := newEnv(t)
	writes := crashAt(e.st, 0)
	e.runAll(e.engine("w1"))
	total := *writes
	for n := 1; n <= total; n++ {
		e := newEnv(t)
		crashAt(e.st, n)
		if _, err := e.engine("w1").RunOnce(context.Background()); !errors.Is(err, storefake.ErrInjected) {
			t.Fatalf("write %d: %v", n, err)
		}
		e.st.Fail = nil
		e.clock.Add(3 * time.Minute)
		e.runAll(e.engine("w2"))
		if got := e.noticeTexts(); len(got) != 1 || got[0] != "Your app is live: "+liveURL+"." {
			t.Fatalf("write %d: the notices are %q", n, got)
		}
	}
}

func TestTheDoneStageTriedAgainKeepsOneNotice(t *testing.T) {
	e := newBareEnv(t)
	e.proposeWithSteps(bakerySteps[:2])
	e.build = e.buildWithDesign()
	ctx := context.Background()
	eng := e.engine("w1")
	if _, err := eng.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	// The done stage begun again (as by a claim that read the build before
	// it ended): the store keeps the end's notice once, by its key.
	again := e.builds()[0]
	again.Status = store.BuildRunning
	w := &work{e: eng, b: again, lastWrite: e.clock.Now(), started: map[string]time.Time{}}
	w.p = e.project1()
	d, err := w.liveNotice(ctx, liveURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	w.notify(ctx, d)
	e.wantNotices("Step 1 of 2, Browse cakes, is live: " + liveURL + ". Now building step 2 of 2: Order a cake.")
}

// conflictOnce is a store whose first end of a build finds another build of
// the project active.
type conflictOnce struct {
	store.Store
	done bool
}

func (c *conflictOnce) FinishBuildAndNotify(ctx context.Context, finished, next store.Build, notice store.NoticeFunc) (store.Build, error) {
	if !c.done {
		c.done = true
		return store.Build{}, store.ErrConflict
	}
	return c.Store.FinishBuildAndNotify(ctx, finished, next, notice)
}

func TestABuildThatEndsBesideAnotherIsToldWithNothingAfter(t *testing.T) {
	e := newBareEnv(t)
	e.proposeWithSteps(bakerySteps)
	e.build = e.buildWithDesign()
	st := &conflictOnce{Store: e.st}
	if _, err := New(e.config("w1"), st, e.pf, e.gh).RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if b := e.build1(e.build.ID); b.Status != store.BuildSucceeded {
		t.Fatalf("the build is %+v", b)
	}
	ns := e.wantNotices("Step 1 of 3, Browse cakes, is live: " + liveURL + ".")
	if ns[0].card.Next != nil {
		t.Fatalf("a notice says what comes next of a build it did not make: %+v", ns[0].card.Next)
	}
}

func TestTheNoticesWords(t *testing.T) {
	for in, want := range map[string]string{
		"The builder could not finish step 2: it ran out of time.":                                              "The builder could not finish step 2",
		"The builder was not ready after 20 minutes. No release of it has served.":                              "The builder was not ready after 20 minutes",
		"Release 4 failed, and RAK could not start its fix.":                                                    "Release 4 failed, and RAK could not start its fix",
		"The app was released, but after 5 minutes https://web.example/api/health still answered 500, not 200.": "The app was released, but after 5 minutes https://web.example/api/health still answered 500, not 200",
	} {
		if got := plainWords(in); got != want {
			t.Errorf("plainWords(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{
		"  Show the cakes' sizes.\nMore for the builder.":                              "Show the cakes' sizes.",
		"On the home page:\n- add each cake's **sizes** under its name\n- keep prices": "On the home page: add each cake's sizes under its name keep prices",
		"## Gallery\n\nA gallery of cakes. Twelve photos.":                             "Gallery: A gallery of cakes.",
		"Show `prices` in rupees":                                                      "Show prices in rupees",
	} {
		if got := changeWords(in); got != want {
			t.Errorf("changeWords(%q) = %q, want %q", in, got, want)
		}
	}
	long := changeWords(strings.Repeat("word ", 60))
	if !strings.HasSuffix(long, "…") || len([]rune(long)) > 121 || strings.Contains(long, "  ") {
		t.Errorf("a long change is %q", long)
	}
}

// withAndroid is a store with the project's Android apps: downloaded says
// whether the owner downloaded one.
type withAndroid struct {
	store.Store
	downloaded bool
}

func (s withAndroid) AndroidAppsOf(_ context.Context, projectID string) ([]store.AndroidApp, error) {
	a := store.AndroidApp{ProjectID: projectID, PackageID: "live.inframan.bakery"}
	if s.downloaded {
		at := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
		a.LockedAt = &at
	}
	return []store.AndroidApp{a}, nil
}

// A change that goes live tells an owner who downloaded the project's
// Android app that it has the change too, at once: it opens the live app.
// One who only opened the Android card, and a store with no Android apps,
// are told nothing of it.
func TestALiveNoticeSaysTheAndroidAppIsUpdatedToo(t *testing.T) {
	for _, tc := range []struct {
		name  string
		st    func(e *env) store.Store
		tells bool
	}{
		{"downloaded", func(e *env) store.Store { return withAndroid{Store: e.st, downloaded: true} }, true},
		{"never downloaded", func(e *env) store.Store { return withAndroid{Store: e.st} }, false},
		{"no Android apps kept", func(e *env) store.Store { return e.st }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			e.runAll(e.engine("w0"))
			ctx := context.Background()
			ch, _ := e.st.ProposeChange(ctx, e.project.ID, "Show prices in rupees.")
			ch, _ = e.st.AcceptChange(ctx, ch.ID)
			if _, err := e.st.CreateBuild(ctx, store.Build{ProjectID: e.project.ID, Kind: store.BuildChange, ChangeID: ch.ID}); err != nil {
				t.Fatal(err)
			}
			eng := New(e.config("w1"), tc.st(e), e.pf, e.gh)
			for i := 0; i < 20; i++ {
				ok, err := eng.RunOnce(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if !ok {
					break
				}
			}
			got := e.noticeTexts()
			want := "Your change is live: " + liveURL + "."
			if tc.tells {
				want += " " + androidUpdatedWords
			}
			if len(got) == 0 || got[len(got)-1] != want {
				t.Fatalf("the notices are %q", got)
			}
		})
	}
}

// RAK's own store has the projects' Android apps, so a live notice can tell
// their owners.
var _ androidAppsOf = (*store.Postgres)(nil)

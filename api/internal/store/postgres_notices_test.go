package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func noticeMessage(t *testing.T, buildID, sentence string) Message {
	t.Helper()
	data := must(json.Marshal(NoticeCard{Event: NoticeLive, BuildID: buildID, BuildKind: BuildInitial, Step: 1, Steps: 2,
		Title: "One", URL: "https://web.example", Sentence: sentence}))
	return Message{Role: RoleAssistant, Kind: KindNotice, Text: sentence, Data: data}
}

// TestTheNoticesMigrationReadsRowsFromBefore applies every migration before
// the notices', keeps rows as they kept them, then migrates: every message
// reads as it did, and a notice is taken.
func TestTheNoticesMigrationReadsRowsFromBefore(t *testing.T) {
	url := testDatabase(t)
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, `CREATE TABLE rak_schema_migrations (version integer PRIMARY KEY, name text NOT NULL,
		applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		t.Fatal(err)
	}
	for _, m := range must(loadMigrations()) {
		if strings.Contains(m.name, "notices") {
			break
		}
		if _, err := conn.Exec(ctx, m.sql); err != nil {
			t.Fatalf("%s: %v", m.name, err)
		}
		if _, err := conn.Exec(ctx, "INSERT INTO rak_schema_migrations (version, name) VALUES ($1, $2)", m.version, m.name); err != nil {
			t.Fatal(err)
		}
	}
	user, project := newID(), newID()
	if _, err := conn.Exec(ctx, "INSERT INTO users (id, email, google_sub) VALUES ($1, 'old@example.com', 'old')", user); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"INSERT INTO projects (id, user_id, name, slug, status) VALUES ($2, $1, 'Old', 'old-app', 'live')",
		`INSERT INTO messages (project_id, user_id, role, text) VALUES ($2, $1, 'user', 'I sell bread'), ($2, $1, 'assistant', 'Noted.')`,
		`INSERT INTO messages (project_id, user_id, role, kind, text, data) VALUES ($2, $1, 'assistant', 'questions', 'Questions', '{"questions":[]}')`,
	} {
		if _, err := conn.Exec(ctx, q, user, project); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}

	st := must(OpenPostgres(ctx, url))
	defer st.Close()
	msgs := must(st.Messages(ctx, project, 0))
	if len(msgs) != 3 || msgs[0].Text != "I sell bread" || msgs[1].Kind != KindText || msgs[2].Kind != KindQuestions ||
		string(msgs[2].Data) != `{"questions": []}` {
		t.Fatalf("messages from before %+v", msgs)
	}
	var keyed int
	if err := st.pool.QueryRow(ctx, "SELECT count(*) FROM messages WHERE notice_key IS NOT NULL").Scan(&keyed); err != nil || keyed != 0 {
		t.Fatalf("%d messages from before have a key: %v", keyed, err)
	}
	// A notice is taken now, once by its key; the kinds that are none are
	// still refused.
	n := Notice{Key: "end:" + newID(), Message: noticeMessage(t, newID(), "Step 1 of 2, One, is live: https://web.example.")}
	n.Message.ProjectID = project
	if _, made, err := st.AddNotice(ctx, n); err != nil || !made {
		t.Fatalf("a notice after the migration: %v, %v", made, err)
	}
	if _, err := st.pool.Exec(ctx, "UPDATE messages SET kind = 'poem' WHERE project_id = $1", project); err == nil {
		t.Fatal("a kind that is none was kept")
	}
	if _, err := st.pool.Exec(ctx, "UPDATE messages SET notice_key = 'x' WHERE kind = 'text'"); err == nil {
		t.Fatal("a message that is no notice took a key")
	}
}

func TestANoticeIsKeptOnce(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	pr := newProject(t, st, newUser(t, st, "notice@example.com"), "notice")
	other := newProject(t, st, newUser(t, st, "other@example.com"), "other")
	build := newID()
	n := Notice{Key: "end:" + build, Message: noticeMessage(t, build, "Step 1 of 2, One, is live: https://web.example.")}
	n.Message.ProjectID = pr.ID

	first, made, err := st.AddNotice(ctx, n)
	if err != nil || !made || first.ID == 0 || first.Kind != KindNotice || first.Role != RoleAssistant || first.Text != n.Message.Text {
		t.Fatalf("the notice %+v, made %v, %v", first, made, err)
	}
	var card NoticeCard
	if err := json.Unmarshal(first.Data, &card); err != nil || card.Sentence != n.Message.Text || card.BuildID != build {
		t.Fatalf("the notice's card %s: %v", first.Data, err)
	}
	// Kept again, by the same key: the one kept, once, even worded otherwise.
	again := n
	again.Message.Text = "Something else."
	got, made, err := st.AddNotice(ctx, again)
	if err != nil || made || got.ID != first.ID || got.Text != first.Text {
		t.Fatalf("the notice kept again %+v, made %v, %v", got, made, err)
	}
	// Many at once: one.
	var wg sync.WaitGroup
	twice := Notice{Key: "end:" + newID(), Message: n.Message}
	ids := make(chan int64, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			m, _, err := st.AddNotice(ctx, twice)
			if err != nil {
				t.Error(err)
				return
			}
			ids <- m.ID
		}()
	}
	wg.Wait()
	close(ids)
	seen := map[int64]bool{}
	for id := range ids {
		seen[id] = true
	}
	if len(seen) != 1 {
		t.Fatalf("notices kept at once: %v", seen)
	}
	// Another project's key is its own.
	elsewhere := n
	elsewhere.Message.ProjectID = other.ID
	if _, made, err := st.AddNotice(ctx, elsewhere); err != nil || !made {
		t.Fatalf("another project's notice of the key: %v, %v", made, err)
	}
	if notices := must(st.MessagesAfter(ctx, pr.ID, 0, KindNotice)); len(notices) != 2 {
		t.Fatalf("the project has %d notices", len(notices))
	}
	// What is not a notice.
	for name, bad := range map[string]Notice{
		"no key":      {Message: n.Message},
		"a long key":  {Key: strings.Repeat("k", MaxNoticeKey+1), Message: n.Message},
		"words":       {Key: "k1", Message: Message{ProjectID: pr.ID, Role: RoleAssistant, Kind: KindText, Text: "hi"}},
		"no card":     {Key: "k2", Message: Message{ProjectID: pr.ID, Role: RoleAssistant, Kind: KindNotice, Text: "hi"}},
		"the user's":  {Key: "k3", Message: Message{ProjectID: pr.ID, Role: RoleUser, Kind: KindNotice, Text: "hi", Data: n.Message.Data}},
		"no project":  {Key: "k4", Message: Message{ProjectID: newID(), Role: RoleAssistant, Kind: KindNotice, Text: "hi", Data: n.Message.Data}},
		"not an ID":   {Key: "k5", Message: Message{ProjectID: "nope", Role: RoleAssistant, Kind: KindNotice, Text: "hi", Data: n.Message.Data}},
		"a card's ID": {Key: "k6", Message: Message{ProjectID: pr.ID, Role: RoleAssistant, Kind: KindQuestions, Text: "q", Data: json.RawMessage(`{"questions":[]}`)}},
	} {
		if _, _, err := st.AddNotice(ctx, bad); err == nil {
			t.Errorf("%s: kept", name)
		}
	}
	// A notice kept as any message is (with no key) reads as one.
	plain := n.Message
	if m, err := st.AddMessage(ctx, plain); err != nil || m.Kind != KindNotice {
		t.Fatalf("a notice kept as a message: %+v, %v", m, err)
	}
}

func TestMessagesAfter(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	pr := newProject(t, st, newUser(t, st, "after-msgs@example.com"), "after")
	add := func(m Message) Message {
		m.ProjectID = pr.ID
		return must(st.AddMessage(ctx, m))
	}
	a := add(Message{Role: RoleUser, Text: "a"})
	b := add(Message{Role: RoleAssistant, Kind: KindDesign, Text: "d", Data: must(json.Marshal(DesignCard{Name: "D", HTML: "<html>secret</html>"}))})
	nt := add(noticeMessage(t, newID(), "Live."))
	c := add(Message{Role: RoleUser, Text: "c"})

	all := must(st.MessagesAfter(ctx, pr.ID, 0, ""))
	if len(all) != 4 || all[0].ID != a.ID || all[3].ID != c.ID {
		t.Fatalf("every message %+v", all)
	}
	after := must(st.MessagesAfter(ctx, pr.ID, a.ID, ""))
	if len(after) != 3 || after[0].ID != b.ID || strings.Contains(string(after[0].Data), "secret") {
		t.Fatalf("after the first %+v", after)
	}
	notices := must(st.MessagesAfter(ctx, pr.ID, 0, KindNotice))
	if len(notices) != 1 || notices[0].ID != nt.ID {
		t.Fatalf("the notices %+v", notices)
	}
	if none := must(st.MessagesAfter(ctx, pr.ID, nt.ID, KindNotice)); len(none) != 0 {
		t.Fatalf("after the newest notice %+v", none)
	}
	if none := must(st.MessagesAfter(ctx, "nope", 0, "")); len(none) != 0 {
		t.Fatalf("no project %+v", none)
	}
}

func TestFinishingABuildKeepsItsNoticeTogether(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	pr := newProject(t, st, newUser(t, st, "finish-notice@example.com"), "finish")
	spec := must(st.ProposeSpec(ctx, pr.ID, SpecWebApp, "t", "s", "m", []Step{{Title: "One"}, {Title: "Two"}}))
	must(st.CreateBuild(ctx, Build{ProjectID: pr.ID, Kind: BuildInitial, SpecID: spec.ID}))
	b, _, _ := st.ClaimBuild(ctx, "w1", time.Minute)
	held := WithLeaseHolder(ctx, "w1")
	b.Status, b.Stage = BuildSucceeded, StageDone

	var given []Build
	notice := func(made Build, change *ChangeRequest) *Notice {
		given = append(given, made)
		if change != nil {
			t.Errorf("a step's notice was given a change: %+v", change)
		}
		n := Notice{Key: "end:" + b.ID, Message: noticeMessage(t, b.ID, "Step 1 of 2, One, is live: https://web.example. Now building step 2 of 2: Two.")}
		return &n
	}
	// A stale holder: nothing is written, the notice neither.
	if _, err := st.FinishBuildAndNotify(WithLeaseHolder(ctx, "w9"), b, Build{Kind: BuildStep, SpecID: spec.ID, Step: 2}, notice); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("another worker's finish: %v", err)
	}
	// A notice that is none: nothing is written, the build still runs.
	bad := func(Build, *ChangeRequest) *Notice { return &Notice{Key: "", Message: noticeMessage(t, b.ID, "x")} }
	if _, err := st.FinishBuildAndNotify(held, b, Build{Kind: BuildStep, SpecID: spec.ID, Step: 2}, bad); err == nil {
		t.Fatal("a notice with no key was kept")
	}
	if got := must(st.Build(ctx, b.ID)); got.Status != BuildRunning {
		t.Fatalf("the build was written while its notice was not: %+v", got)
	}
	if _, err := st.ActiveBuild(ctx, pr.ID); err != nil {
		t.Fatal(err)
	}
	if n := must(st.MessagesAfter(ctx, pr.ID, 0, KindNotice)); len(n) != 0 {
		t.Fatalf("notices kept by finishes that were not: %+v", n)
	}

	step2, err := st.FinishBuildAndNotify(held, b, Build{Kind: BuildStep, SpecID: spec.ID, Step: 2}, notice)
	if err != nil {
		t.Fatal(err)
	}
	// The stale holder's finish never asked for its notice.
	if len(given) != 1 || given[0].ID != step2.ID || given[0].Step != 2 {
		t.Fatalf("the notice was given %+v, the build made is %+v", given, step2)
	}
	notices := must(st.MessagesAfter(ctx, pr.ID, 0, KindNotice))
	if len(notices) != 1 || !strings.Contains(notices[0].Text, "Now building step 2 of 2") {
		t.Fatalf("the notices %+v", notices)
	}

	// A change accepted while step 2 runs is made in step 3's place, and the
	// notice is given its change request.
	ch := must(st.ProposeChange(ctx, pr.ID, "a bigger logo"))
	if _, _, err := st.QueueChangeBuild(ctx, ch.ID); err != nil {
		t.Fatal(err)
	}
	s2, _, _ := st.ClaimBuild(ctx, "w1", time.Minute)
	s2.Status, s2.Stage = BuildSucceeded, StageDone
	var told *ChangeRequest
	var madeKind BuildKind
	change, err := st.FinishBuildAndNotify(held, s2, Build{}, func(made Build, c *ChangeRequest) *Notice {
		madeKind, told = made.Kind, c
		n := Notice{Key: "end:" + s2.ID, Message: noticeMessage(t, s2.ID, "Step 2 of 2, Two, is live. Now making your change: a bigger logo.")}
		return &n
	})
	if err != nil || change.Kind != BuildChange || madeKind != BuildChange || told == nil || told.ID != ch.ID || told.Description != "a bigger logo" {
		t.Fatalf("the change %+v, the notice told %s %+v, %v", change, madeKind, told, err)
	}
	// The last: nothing made, the notice given Build{}; no notice at all is
	// none kept.
	c, _, _ := st.ClaimBuild(ctx, "w1", time.Minute)
	c.Status, c.Stage = BuildSucceeded, StageDone
	var last Build
	if _, err := st.FinishBuildAndNotify(held, c, Build{}, func(made Build, _ *ChangeRequest) *Notice { last = made; return nil }); err != nil {
		t.Fatal(err)
	}
	if last.ID != "" {
		t.Fatalf("the last notice was given %+v", last)
	}
	if n := must(st.MessagesAfter(ctx, pr.ID, 0, KindNotice)); len(n) != 2 {
		t.Fatalf("%d notices", len(n))
	}
}

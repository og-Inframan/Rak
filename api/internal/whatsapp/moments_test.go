package whatsapp

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/notify"
	"github.com/og-inframan/rak/api/internal/store"
)

func TestMomentsAreToldInTheWindowAndByTemplateOutsideIt(t *testing.T) {
	r := newRig(t, func(c *Config) { c.MomentsPerHour = 1 })
	ctx := context.Background()
	r.say(rosie, "hi")
	r.f.take()
	_, u, _, _ := r.st.WhatsAppPerson(ctx, rosie, "")
	pr, err := r.st.CreateProject(ctx, u.ID, "Rosie's Cakes")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.st.SetWhatsAppProject(ctx, rosie, pr.ID); err != nil {
		t.Fatal(err)
	}
	live := "https://web-rosies-cakes.prod.inframan.live"
	moment := func(id int64, kind store.MomentKind, card *store.NoticeCard) notify.WhatsAppMoment {
		w := notify.WordsFor(kind, store.MomentSource{ProjectID: pr.ID}, card, pr.Name, publicURL)
		return notify.WhatsAppMoment{MessageID: id, ProjectID: pr.ID, UserID: u.ID, Kind: kind, Words: w, Card: card, ProjectName: pr.Name}
	}

	// She wrote just now: chatting about it, and the window is open.
	if !r.bot.Chatting(ctx, u.ID, pr.ID, r.clock.now()) {
		t.Fatal("not chatting")
	}
	if r.bot.Chatting(ctx, u.ID, "another-project", r.clock.now()) {
		t.Fatal("chatting about another project")
	}
	if !r.bot.Tell(ctx, moment(1, store.MomentAllLive, &store.NoticeCard{Event: store.NoticeAllLive, URL: live, Steps: 2})) {
		t.Fatal("the app live, not told")
	}
	sent := r.f.take()
	if len(sent) != 1 || sent[0].Interactive == nil || sent[0].Interactive.Type != "cta_url" {
		t.Fatalf("%+v", sent)
	}
	mustSay(t, sent, "Rosie's Cakes is live 🎉", "All 2 steps are done")
	if ids := sent[0].ButtonIDs(); len(ids) != 1 || ids[0] != live {
		t.Fatalf("its button opens %v", ids)
	}

	// A day on, the window is closed: templates.
	r.clock.add(25 * time.Hour)
	if r.bot.Chatting(ctx, u.ID, pr.ID, r.clock.now()) {
		t.Fatal("chatting a day on")
	}
	if !r.bot.Tell(ctx, moment(2, store.MomentLive, &store.NoticeCard{Event: store.NoticeLive, URL: live, Step: 2, Steps: 3, Title: "Order a cake"})) {
		t.Fatal("a step live, not told")
	}
	sent = r.f.take()
	if len(sent) != 1 || sent[0].Template == nil || sent[0].Body() != "rak_step_live(2 of 3 | Rosie's Cakes | "+live+")" ||
		sent[0].Template.Language.Code != "en" {
		t.Fatalf("%+v", bodies(sent))
	}
	// A second step this hour is held back; the app live never is.
	if r.bot.Tell(ctx, moment(3, store.MomentLive, &store.NoticeCard{Event: store.NoticeLive, URL: live, Step: 3, Steps: 3})) {
		t.Fatal("a second step this hour told")
	}
	if !r.bot.Tell(ctx, moment(4, store.MomentFailed, &store.NoticeCard{Event: store.NoticeFailed, Sentence: "The builder could not finish step 3."})) {
		t.Fatal("a failure, not told")
	}
	if got := bodies(r.f.take()); got != "rak_build_failed(Rosie's Cakes | The builder could not finish step 3.)" {
		t.Fatal(got)
	}
	if !r.bot.Tell(ctx, moment(5, store.MomentCredits, &store.NoticeCard{Event: store.NoticeFailed, Sentence: "It waits for credits."})) {
		t.Fatal("credits, not told")
	}
	if got := bodies(r.f.take()); got != "rak_credits_waiting(Rosie's Cakes | "+publicURL+"/pricing)" {
		t.Fatal(got)
	}

	// A template Meta has not approved: not told, and said why.
	r.f.set(func(f *fakeF2S) { f.refuseTemplates = true })
	if r.bot.Tell(ctx, moment(6, store.MomentAllLive, &store.NoticeCard{Event: store.NoticeAllLive, URL: live})) {
		t.Fatal("told with a template refused")
	}
	r.f.set(func(f *fakeF2S) { f.refuseTemplates = false })

	// Stopped: nothing.
	if err := r.st.SetWhatsAppOptOut(ctx, rosie, true); err != nil {
		t.Fatal(err)
	}
	if r.bot.Tell(ctx, moment(7, store.MomentAllLive, &store.NoticeCard{Event: store.NoticeAllLive, URL: live})) {
		t.Fatal("told after stop")
	}
	// No number: nothing.
	other, _ := r.st.UpsertGoogleUser(ctx, "sam@example.com", "Sam", "sub-sam")
	m := moment(8, store.MomentAllLive, nil)
	m.UserID = other.ID
	if r.bot.Tell(ctx, m) {
		t.Fatal("told with no number")
	}
	if len(r.f.take()) != 0 {
		t.Fatal("something sent")
	}
}

func TestEveryMomentHasATemplateWithItsVariables(t *testing.T) {
	seen := map[store.MomentKind]bool{}
	for _, tpl := range Templates {
		seen[tpl.Moment] = true
		vars := strings.Count(tpl.Body, "{{")
		if vars != len(tpl.Example) || tpl.Category != "UTILITY" {
			t.Fatalf("%s: %d variables, %d examples", tpl.Name, vars, len(tpl.Example))
		}
		// Meta refuses a template that starts or ends with a variable.
		if strings.HasPrefix(tpl.Body, "{{") || strings.HasSuffix(tpl.Body, "}}") {
			t.Fatalf("%s starts or ends with a variable", tpl.Name)
		}
		b := New(Config{PublicURL: publicURL}, nil)
		params := b.templateParams(notify.WhatsAppMoment{Kind: tpl.Moment, ProjectID: "p"}, "Rosie's Cakes")
		if len(params) != vars {
			t.Fatalf("%s: %d parameters for %d variables", tpl.Name, len(params), vars)
		}
	}
	for _, k := range []store.MomentKind{store.MomentLive, store.MomentAllLive, store.MomentChangeLive, store.MomentFailed,
		store.MomentCredits, store.MomentWaits} {
		if !seen[k] {
			t.Fatalf("no template for %s", k)
		}
	}
}

func TestATemplatesSubmissionIsFast2SMSs(t *testing.T) {
	got := Templates[0].Submission("")
	if got["name"] != "rak_step_live" || got["language"] != "en" || got["category"] != "UTILITY" {
		t.Fatalf("%v", got)
	}
	c := got["components"].([]map[string]any)[0]
	ex := c["example"].(map[string]any)["body_text"].([][]string)
	if c["type"] != "BODY" || c["text"] != Templates[0].Body || len(ex) != 1 || len(ex[0]) != 3 {
		t.Fatalf("%v", c)
	}
	if Templates[0].Submission("hi")["language"] != "hi" {
		t.Fatal("the language")
	}
}

// The plan's setup lists each template as it is submitted.
func TestThePlanListsEveryTemplateAsItIs(t *testing.T) {
	raw, err := os.ReadFile("../../../docs/plans/whatsapp.md")
	if err != nil {
		t.Fatal(err)
	}
	plan := string(raw)
	for _, tpl := range Templates {
		row := "| `" + tpl.Name + "` | " + strings.ReplaceAll(tpl.Body, "\n", "<br>") + " |"
		if !strings.Contains(plan, row) {
			t.Errorf("docs/plans/whatsapp.md does not list %s as it is:\n%s", tpl.Name, row)
		}
	}
}

package web

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/planner"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

var sunrise = store.Palette{Name: "Sunrise", Mood: "Warm, like a morning bakery.",
	Colors: store.PaletteColors{Background: "#fff8f0", Surface: "#ffffff", Text: "#2b1d14", Muted: "#7a6a5d",
		Primary: "#c2410c", Accent: "#0f766e"},
	Fonts: store.Fonts{Heading: "Fraunces", Body: "Inter"}}

var harbour = store.Palette{Name: "Harbour", Mood: "Calm and blue",
	Colors: store.PaletteColors{Background: "#0b1220", Surface: "#111827", Text: "#f9fafb", Muted: "#9ca3af",
		Primary: "#0369a1", Accent: "#f59e0b"},
	Fonts: store.Fonts{Heading: "Playfair Display", Body: "Source Sans 3"}}

var twoSteps = []store.Step{{Title: "Browse cakes", Description: "The home page and the cakes."},
	{Title: "Order a cake", Description: "An order form."}}

// card keeps a planner's card, as the MCP server does.
func card(t *testing.T, r *rig, projectID string, kind store.MessageKind, text string, data any) store.Message {
	t.Helper()
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	m, err := r.store.AddMessage(context.Background(), store.Message{ProjectID: projectID, Role: store.RoleAssistant,
		Kind: kind, Text: text, Data: raw})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func pageOf(name string) string {
	return "<!doctype html><html><head><meta charset=\"utf-8\"></head><body><h1>" + name + " · Café</h1></body></html>"
}

func designCard(t *testing.T, r *rig, projectID, name string, pal store.Palette) store.Message {
	t.Helper()
	return card(t, r, projectID, store.KindDesign, "Design: "+name,
		store.DesignCard{Name: name, Idea: "The idea of " + name, Palette: pal, HTML: pageOf(name)})
}

func palettesCard(t *testing.T, r *rig, projectID string) store.Message {
	t.Helper()
	other := sunrise
	other.Name = "Meadow"
	return card(t, r, projectID, store.KindPalettes, "Palettes: Sunrise, Harbour, Meadow",
		store.PalettesCard{Palettes: []store.Palette{sunrise, harbour, other}})
}

// chosen is a palette chosen as the web API keeps the choice, without its
// background build.
func chosen(t *testing.T, r *rig, projectID, specID string, pal store.Palette) store.Message {
	t.Helper()
	ctx := context.Background()
	if _, err := r.store.ChooseSpecPalette(ctx, specID, pal); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(store.ChoiceCard{MessageID: 1, Palette: pal})
	m, err := r.store.AddMessage(ctx, store.Message{ProjectID: projectID, Role: store.RoleUser, Kind: store.KindChoice,
		Text: "I choose " + pal.Name, Data: raw})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// send posts a message of any kind and reads the answer's events to its end.
func (c *customer) send(projectID string, body any) []event {
	c.rig.t.Helper()
	resp := c.request("POST", "/api/projects/"+projectID+"/messages", body, true)
	defer resp.Body.Close()
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		raw, _ := io.ReadAll(resp.Body)
		c.rig.t.Fatalf("send %d: %s", resp.StatusCode, raw)
	}
	return readEvents(c.rig.t, resp.Body)
}

func eventNamed(events []event, name string) (event, bool) {
	for _, e := range events {
		if e.name == name {
			return e, true
		}
	}
	return event{}, false
}

func questionsCard() store.QuestionsCard {
	return store.QuestionsCard{Intro: "A few things first.", Questions: []store.Question{
		{ID: "who", Text: "Who uses the app?", Options: []store.Option{{Label: "People in town"}, {Label: "Shopkeepers"}, {Label: "Both"}}},
		{ID: "look", Text: "How should it feel?", Multiple: true, Other: true,
			Options: []store.Option{{Label: "Warm"}, {Label: "Calm"}, {Label: "Bold"}}},
		{ID: "first", Text: "Phone or computer first?", Options: []store.Option{{Label: "Phone"}, {Label: "Computer"}}},
	}}
}

func TestAnswersAreCheckedAndWritten(t *testing.T) {
	r := newRig(t, options{})
	ctx := context.Background()
	c := r.customer("answers@example.com")
	pr := c.project("bakery")
	q := card(t, r, pr.ID, store.KindQuestions, "Questions", questionsCard())

	answers := func(id int64, a ...store.Answer) map[string]any {
		return map[string]any{"answers": map[string]any{"message_id": id, "answers": a}}
	}
	for name, c2 := range map[string]struct {
		body   any
		status int
		code   string
	}{
		"no such card":          {answers(q.ID + 100), 404, "card_not_found"},
		"text and answers":      {map[string]any{"text": "hi", "answers": map[string]any{"message_id": q.ID}}, 400, "invalid_message"},
		"a choice not offered":  {answers(q.ID, store.Answer{QuestionID: "who", Choices: []string{"Tourists"}}), 400, "invalid_answers"},
		"two for one":           {answers(q.ID, store.Answer{QuestionID: "who", Choices: []string{"Both", "Shopkeepers"}}), 400, "invalid_answers"},
		"the same twice":        {answers(q.ID, store.Answer{QuestionID: "look", Choices: []string{"Warm", "Warm"}}), 400, "invalid_answers"},
		"words where none":      {answers(q.ID, store.Answer{QuestionID: "who", Other: "My aunt"}), 400, "invalid_answers"},
		"words too long":        {answers(q.ID, store.Answer{QuestionID: "look", Other: strings.Repeat("é", MaxOtherAnswer+1)}), 400, "invalid_answers"},
		"no such question":      {answers(q.ID, store.Answer{QuestionID: "price", Choices: []string{"Cheap"}}), 400, "invalid_answers"},
		"a question twice":      {answers(q.ID, store.Answer{QuestionID: "who"}, store.Answer{QuestionID: "who"}), 400, "invalid_answers"},
		"an index for answers":  {map[string]any{"choose": map[string]any{"message_id": q.ID, "index": 0}}, 404, "card_not_found"},
		"nothing at all":        {map[string]any{}, 400, "empty_message"},
		"the planner's choices": {answers(-1), 404, "card_not_found"},
	} {
		if status, code := c.refused("POST", "/api/projects/"+pr.ID+"/messages", c2.body); status != c2.status || code != c2.code {
			t.Errorf("%s: %d %s", name, status, code)
		}
	}
	if len(r.planner.sentMessages()) != 0 {
		t.Fatal("a refused answer reached the planner")
	}
	// Another customer's project's card is not found.
	eve := r.customer("eve@example.com")
	evePr := eve.project("eve")
	if status, code := eve.refused("POST", "/api/projects/"+evePr.ID+"/messages", answers(q.ID)); status != 404 || code != "card_not_found" {
		t.Fatalf("another project's card: %d %s", status, code)
	}

	events := c.send(pr.ID, answers(q.ID,
		store.Answer{QuestionID: "look", Choices: []string{"Warm", " Calm "}, Other: "  like   grandma's kitchen "},
		store.Answer{QuestionID: "who", Choices: []string{"Both"}}))
	if names(events) != "message,text,done" {
		t.Fatalf("events %s", names(events))
	}
	want := "**Who uses the app?** Both\n**How should it feel?** Warm, Calm; something else: like grandma's kitchen\n" +
		"**Phone or computer first?** " + NoPreference
	// A new conversation is told what was said before (the card, here): the
	// answers come after it.
	if sent := r.planner.sentMessages(); len(sent) != 1 || !strings.HasSuffix(sent[0].text, "\n\n"+want) {
		t.Fatalf("the planner was sent %+v", sent)
	}
	msg := events[0].data["message"].(map[string]any)
	if msg["kind"] != "answers" || msg["role"] != "user" || msg["text"] != want {
		t.Fatalf("the reply %v", msg)
	}
	var reply store.AnswersCard
	raw, _ := json.Marshal(msg["data"])
	if err := json.Unmarshal(raw, &reply); err != nil || reply.MessageID != q.ID || len(reply.Answers) != 3 ||
		reply.Answers[0].QuestionID != "who" || reply.Answers[2].QuestionID != "first" || len(reply.Answers[2].Choices) != 0 ||
		reply.Answers[1].Other != "like grandma's kitchen" {
		t.Fatalf("the reply's data %s", raw)
	}

	// Answered, the card takes no other answers; newer questions are the ones
	// to answer.
	if status, code := c.refused("POST", "/api/projects/"+pr.ID+"/messages", answers(q.ID)); status != 409 || code != "already_answered" {
		t.Fatalf("answered again: %d %s", status, code)
	}
	q2 := card(t, r, pr.ID, store.KindQuestions, "Questions", questionsCard())
	_ = card(t, r, pr.ID, store.KindQuestions, "Questions", questionsCard())
	if status, code := c.refused("POST", "/api/projects/"+pr.ID+"/messages", answers(q2.ID)); status != 409 || code != "not_current" {
		t.Fatalf("older questions: %d %s", status, code)
	}
	_ = ctx
}

func TestChoosingAPalette(t *testing.T) {
	r := newRig(t, options{plan: plans.Pro})
	ctx := context.Background()
	c := r.customer("palette@example.com")
	pr := c.project("bakery")
	choose := func(id int64, index any) map[string]any {
		return map[string]any{"choose": map[string]any{"message_id": id, "index": index}}
	}
	early := palettesCard(t, r, pr.ID)
	time.Sleep(5 * time.Millisecond)
	spec, _ := r.store.ProposeSpec(ctx, pr.ID, store.SpecWebApp, "Bakery", "s", "m", twoSteps)
	time.Sleep(5 * time.Millisecond)
	pc := palettesCard(t, r, pr.ID)
	q := card(t, r, pr.ID, store.KindQuestions, "Questions", questionsCard())

	for name, c2 := range map[string]struct {
		body   any
		status int
		code   string
	}{
		"no index":                  {map[string]any{"choose": map[string]any{"message_id": pc.ID}}, 400, "invalid_choice"},
		"a fourth palette":          {choose(pc.ID, 3), 400, "invalid_choice"},
		"below the first":           {choose(pc.ID, -1), 400, "invalid_choice"},
		"a card that is no palette": {choose(q.ID, 0), 404, "card_not_found"},
		"palettes before the spec":  {choose(early.ID, 0), 409, "not_current"},
		"text and a choice":         {map[string]any{"text": "x", "choose": map[string]any{"message_id": pc.ID, "index": 0}}, 400, "invalid_message"},
	} {
		if status, code := c.refused("POST", "/api/projects/"+pr.ID+"/messages", c2.body); status != c2.status || code != c2.code {
			t.Errorf("%s: %d %s", name, status, code)
		}
	}

	events := c.send(pr.ID, choose(pc.ID, 1))
	if names(events) != "message,build,text,done" {
		t.Fatalf("events %s", names(events))
	}
	msg := events[0].data["message"].(map[string]any)
	text := msg["text"].(string)
	if msg["kind"] != "choice" || msg["role"] != "user" {
		t.Fatalf("the reply %v", msg)
	}
	for _, want := range []string{"Harbour", "#0b1220", "#111827", "#f9fafb", "#9ca3af", "#0369a1", "#f59e0b",
		"Playfair Display", "Source Sans 3", "three designs", "propose_design"} {
		if !strings.Contains(text, want) {
			t.Errorf("the choice's words have no %q: %s", want, text)
		}
	}
	if sent := r.planner.sentMessages(); len(sent) != 1 || !strings.HasSuffix(sent[0].text, "\n\n"+text) {
		t.Fatalf("the planner was sent %+v", sent)
	}
	var reply store.ChoiceCard
	raw, _ := json.Marshal(msg["data"])
	if err := json.Unmarshal(raw, &reply); err != nil || reply.MessageID != pc.ID || reply.Index != 1 || reply.Palette != harbour {
		t.Fatalf("the reply's data %s", raw)
	}
	if got, _ := r.store.Spec(ctx, spec.ID); got.Palette == nil || *got.Palette != harbour || got.Status != store.SpecProposed {
		t.Fatalf("the spec %+v", got)
	}
	b := events[1].data["build"].(map[string]any)
	active, err := r.store.ActiveBuild(ctx, pr.ID)
	if err != nil || b["id"] != active.ID || active.Kind != store.BuildInitial || active.SpecID != "" || active.Step != 1 {
		t.Fatalf("the background build %v, active %+v %v", b, active, err)
	}

	// Chosen again: the palette is the new one, and the build is the same.
	events = c.send(pr.ID, choose(pc.ID, 0))
	if names(events) != "message,text,done" {
		t.Fatalf("chosen again: %s", names(events))
	}
	if got, _ := r.store.Spec(ctx, spec.ID); *got.Palette != sunrise {
		t.Fatalf("the spec's palette %+v", got.Palette)
	}
	if bs, _ := r.store.BuildsOf(ctx, pr.ID); len(bs) != 1 {
		t.Fatalf("%d builds", len(bs))
	}
	// A GET of the project says so.
	var detail map[string]any
	c.do("GET", "/api/projects/"+pr.ID, nil, &detail)
	sp := detail["spec"].(map[string]any)
	if sp["palette"].(map[string]any)["name"] != "Sunrise" || len(sp["steps"].([]any)) != 2 ||
		detail["build"].(map[string]any)["spec_id"] != nil || detail["build"].(map[string]any)["step"] != 1.0 {
		t.Fatalf("detail %v", detail)
	}

	// A newer spec: the palettes before it are not its.
	time.Sleep(5 * time.Millisecond)
	_, _ = r.store.ProposeSpec(ctx, pr.ID, store.SpecWebApp, "Bakery 2", "s", "m", twoSteps)
	if status, code := c.refused("POST", "/api/projects/"+pr.ID+"/messages", choose(pc.ID, 0)); status != 409 || code != "not_current" {
		t.Fatalf("palettes of an older spec: %d %s", status, code)
	}

	// A newer spec that kept the look: the newest palettes are still its, so
	// the customer may change their mind among them; older ones are not.
	time.Sleep(5 * time.Millisecond)
	kept, _ := r.store.ProposeSpec(ctx, pr.ID, store.SpecWebApp, "Bakery 3", "s", "m", twoSteps)
	if _, err := r.store.ChooseSpecPalette(ctx, kept.ID, sunrise); err != nil {
		t.Fatal(err)
	}
	if status, code := c.refused("POST", "/api/projects/"+pr.ID+"/messages", choose(early.ID, 0)); status != 409 || code != "not_current" {
		t.Fatalf("palettes older than the newest: %d %s", status, code)
	}
	if events := c.send(pr.ID, choose(pc.ID, 1)); names(events) != "message,text,done" {
		t.Fatalf("a choice of the kept look's palettes: %s", names(events))
	}
	if got, _ := r.store.Spec(ctx, kept.ID); got.Palette == nil || *got.Palette != harbour {
		t.Fatalf("the kept spec's palette %+v", got.Palette)
	}
}

func TestAChoiceOfAProjectWithAHomeStartsNoBuild(t *testing.T) {
	r := newRig(t, options{})
	ctx := context.Background()
	c := r.customer("home@example.com")
	pr := c.project("bakery")
	p, _ := r.store.Project(ctx, pr.ID)
	p.RepoFullName = "og/bakery"
	_ = r.store.UpdateProject(ctx, p)
	_, _ = r.store.ProposeSpec(ctx, pr.ID, store.SpecWebApp, "Bakery", "s", "m", twoSteps)
	time.Sleep(5 * time.Millisecond)
	pc := palettesCard(t, r, pr.ID)
	if events := c.send(pr.ID, map[string]any{"choose": map[string]any{"message_id": pc.ID, "index": 0}}); names(events) != "message,text,done" {
		t.Fatalf("events %s", names(events))
	}
	if _, err := r.store.ActiveBuild(ctx, pr.ID); err == nil {
		t.Fatal("a build was started for a project with its repository")
	}
}

func TestCardsAreStreamedAsTheyAreKept(t *testing.T) {
	r := newRig(t, options{})
	c := r.customer("cards@example.com")
	pr := c.project("bakery")
	before := card(t, r, pr.ID, store.KindQuestions, "Questions from before", questionsCard())
	r.planner.then(func(_, _ string, emit func(planner.Event)) error {
		emit(planner.Event{Kind: "text", Delta: "A few questions."})
		emit(planner.Event{Kind: "tool", Tool: "rak_ask_questions", Summary: "Called rak_ask_questions"})
		card(t, r, pr.ID, store.KindQuestions, "Questions: who?", questionsCard())
		emit(planner.Event{Kind: "text", Delta: " And a design."})
		emit(planner.Event{Kind: "tool", Tool: "rak_propose_design", Summary: "Called rak_propose_design"})
		designCard(t, r, pr.ID, "Search first", sunrise)
		// Nothing more is said for a while: the card is shown all the same.
		time.Sleep(150 * time.Millisecond)
		emit(planner.Event{Kind: "text", Delta: " Done."})
		emit(planner.Event{Kind: "done"})
		return nil
	})
	events := c.chat(pr.ID, "I sell bread")
	var got []string
	for _, e := range events {
		switch e.name {
		case "card":
			m := e.data["message"].(map[string]any)
			if m["id"] == float64(before.ID) {
				t.Fatal("a card from before the message was sent")
			}
			got = append(got, m["kind"].(string))
			if m["kind"] == "design" {
				d := m["data"].(map[string]any)
				if _, ok := d["html"]; ok || d["has_html"] != true || d["name"] != "Search first" {
					t.Fatalf("a design card %v", d)
				}
			}
		case "text":
			got = append(got, "text:"+e.data["delta"].(string))
		}
	}
	if want := "text:A few questions.,questions,text: And a design.,design,text: Done."; strings.Join(got, ",") != want {
		t.Fatalf("events %s\nwant   %s", strings.Join(got, ","), want)
	}
	// No card is sent twice: once each, in the order kept.
	if strings.Count(names(events), "card") != 2 {
		t.Fatalf("events %s", names(events))
	}
}

func TestADesignsPage(t *testing.T) {
	r := newRig(t, options{plan: plans.Pro})
	c := r.customer("page@example.com")
	pr := c.project("bakery")
	d := designCard(t, r, pr.ID, "Search first", sunrise)
	q := card(t, r, pr.ID, store.KindQuestions, "Questions", questionsCard())

	resp := c.request("GET", fmt.Sprintf("/api/projects/%s/designs/%d", pr.ID, d.ID), nil, false)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || string(body) != pageOf("Search first") {
		t.Fatalf("the page %d %q", resp.StatusCode, body)
	}
	for header, want := range map[string]string{
		"Content-Type": "text/html; charset=utf-8",
		"Content-Security-Policy": "sandbox; default-src 'none'; style-src 'unsafe-inline' https://fonts.googleapis.com; " +
			"font-src https://fonts.gstatic.com; img-src data: https://images.unsplash.com; frame-ancestors 'self'",
		"X-Frame-Options":        "SAMEORIGIN",
		"Cache-Control":          "private, max-age=3600",
		"X-Content-Type-Options": "nosniff",
	} {
		if got := resp.Header.Get(header); got != want {
			t.Errorf("%s: %q, want %q", header, got, want)
		}
	}

	// Another project's design, a message that is no design, and none.
	other := c.project("other")
	eve := r.customer("eve@example.com")
	for _, path := range []struct {
		who  *customer
		path string
	}{
		{c, fmt.Sprintf("/api/projects/%s/designs/%d", other.ID, d.ID)},
		{c, fmt.Sprintf("/api/projects/%s/designs/%d", pr.ID, q.ID)},
		{c, fmt.Sprintf("/api/projects/%s/designs/%d", pr.ID, d.ID+1000)},
		{c, fmt.Sprintf("/api/projects/%s/designs/nope", pr.ID)},
		{eve, fmt.Sprintf("/api/projects/%s/designs/%d", pr.ID, d.ID)},
	} {
		resp := path.who.request("GET", path.path, nil, false)
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound || strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") {
			t.Errorf("%s: %d %s", path.path, resp.StatusCode, resp.Header.Get("Content-Type"))
		}
	}
	// The transcript reads the design without its page.
	var msgs struct{ Messages []store.Message }
	c.do("GET", "/api/projects/"+pr.ID+"/messages", nil, &msgs)
	if raw := string(msgs.Messages[0].Data); strings.Contains(raw, "Café") || !strings.Contains(raw, `"has_html":true`) {
		t.Fatalf("the transcript's design %s", raw)
	}
}

func TestBuildWithADesign(t *testing.T) {
	for _, plain := range []bool{false, true} {
		t.Run(fmt.Sprintf("plain=%v", plain), func(t *testing.T) {
			r := newRig(t, options{plain: plain, plan: plans.Pro})
			ctx := context.Background()
			c := r.customer("design@example.com")
			pr := c.project("bakery")
			spec, _ := r.store.ProposeSpec(ctx, pr.ID, store.SpecWebApp, "Bakery", "s", "m", twoSteps)
			time.Sleep(5 * time.Millisecond)
			pc := palettesCard(t, r, pr.ID)
			// A design before any palette was chosen is no design of the spec's.
			early := designCard(t, r, pr.ID, "Early", sunrise)
			if status, out := buildIt(c, pr.ID, spec.ID, early.ID); status != 409 || out["code"] != "design_not_current" {
				t.Fatalf("no palette chosen: %d %v", status, out)
			}
			events := c.send(pr.ID, map[string]any{"choose": map[string]any{"message_id": pc.ID, "index": 0}})
			background := events[1].data["build"].(map[string]any)["id"].(string)
			old := designCard(t, r, pr.ID, "Cards", sunrise)
			// Another palette chosen: the designs before it are earlier ones.
			_ = c.send(pr.ID, map[string]any{"choose": map[string]any{"message_id": pc.ID, "index": 1}})
			d := designCard(t, r, pr.ID, "Search first", harbour)
			stray := designCard(t, r, pr.ID, "Stray", sunrise)
			for name, c2 := range map[string]struct {
				design int64
				status int
				code   string
			}{
				"before the latest choice":    {old.ID, 409, "design_not_current"},
				"in another palette":          {stray.ID, 409, "design_not_current"},
				"a card that is no design":    {pc.ID, 404, "design_not_found"},
				"none of the project's":       {d.ID + 1000, 404, "design_not_found"},
				"the old body with no design": {0, 409, "no_design"},
			} {
				if status, out := buildIt(c, pr.ID, spec.ID, c2.design); status != c2.status || out["code"] != c2.code {
					t.Errorf("%s: %d %v", name, status, out)
				}
			}
			// While the background build waits, Build with this design gives it
			// the spec: the same build goes on.
			status, out := buildIt(c, pr.ID, spec.ID, d.ID)
			if status != 202 {
				t.Fatalf("build: %d %v", status, out)
			}
			b := out["build"].(map[string]any)
			if b["id"] != background || b["spec_id"] != spec.ID || b["kind"] != "initial" || b["step"] != 1.0 {
				t.Fatalf("the build %v, the background build %s", b, background)
			}
			got, _ := r.store.Spec(ctx, spec.ID)
			if got.Status != store.SpecAccepted || got.Design == nil || got.Design.MessageID != d.ID ||
				got.Design.Name != "Search first" || got.Design.HTML != pageOf("Search first") || *got.Palette != harbour {
				t.Fatalf("the spec %+v", got)
			}
			var detail map[string]any
			c.do("GET", "/api/projects/"+pr.ID, nil, &detail)
			sp := detail["spec"].(map[string]any)
			design := sp["design"].(map[string]any)
			if _, ok := design["html"]; ok || design["has_html"] != true || design["message_id"] != float64(d.ID) ||
				detail["project"].(map[string]any)["status"] != "building" {
				t.Fatalf("detail %v", detail)
			}

			// With no background build (it failed), a new initial build is
			// queued.
			pr2 := c.project("second")
			spec2, _ := r.store.ProposeSpec(ctx, pr2.ID, store.SpecWebApp, "Second", "s", "m", twoSteps)
			chosen(t, r, pr2.ID, spec2.ID, sunrise)
			d2 := designCard(t, r, pr2.ID, "Plain", sunrise)
			status, out = buildIt(c, pr2.ID, spec2.ID, d2.ID)
			if status != 202 || out["build"].(map[string]any)["spec_id"] != spec2.ID || out["build"].(map[string]any)["status"] != "queued" {
				t.Fatalf("with no background build: %d %v", status, out)
			}
			// A build of another kind running is one to wait for.
			pr3 := c.project("third")
			spec3, _ := r.store.ProposeSpec(ctx, pr3.ID, store.SpecWebApp, "Third", "s", "m", twoSteps)
			chosen(t, r, pr3.ID, spec3.ID, sunrise)
			d3 := designCard(t, r, pr3.ID, "Third", sunrise)
			_, _ = r.store.CreateBuild(ctx, store.Build{ProjectID: pr3.ID, Kind: store.BuildFix, Step: 1})
			if status, out := buildIt(c, pr3.ID, spec3.ID, d3.ID); status != 409 || out["code"] != "build_running" {
				t.Fatalf("another build running: %d %v", status, out)
			}
			if got, _ := r.store.Spec(ctx, spec3.ID); got.Status != store.SpecProposed {
				t.Fatalf("a refused build accepted the spec: %s", got.Status)
			}
		})
	}
}

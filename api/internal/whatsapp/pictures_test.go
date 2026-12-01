package whatsapp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/notify"
	"github.com/og-inframan/rak/api/internal/planner"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/shots"
	"github.com/og-inframan/rak/api/internal/store"
)

// shotSecret is the rig's session secret, which pictures' addresses are
// signed with.
var shotSecret = []byte("a session secret of thirty-two bytes or more")

// fakeShots is the shots service: POST /v1/shot with a page answered by a
// JPEG of it, and a page that says FAIL refused as the service refuses one
// it could not take.
type fakeShots struct {
	t    *testing.T
	srv  *httptest.Server
	jpeg []byte

	mu    sync.Mutex
	pages []string
	down  bool
}

func newFakeShots(t *testing.T) *fakeShots {
	img := image.NewRGBA(image.Rect(0, 0, 78, 168))
	for y := 0; y < 168; y++ {
		for x := 0; x < 78; x++ {
			img.Set(x, y, color.RGBA{R: 138, G: 59, B: 18, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatal(err)
	}
	f := &fakeShots{t: t, jpeg: buf.Bytes()}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/shot" {
			http.NotFound(w, r)
			return
		}
		var req struct {
			HTML string `json:"html"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.HTML == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		f.pages = append(f.pages, req.HTML)
		down := f.down
		f.mu.Unlock()
		if down || strings.Contains(req.HTML, "FAIL") {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, `{"error":"The picture could not be taken.","code":"render_failed"}`)
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write(f.jpeg)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeShots) taken() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.pages...)
}

func withShots(f *fakeShots) func(*Config) {
	return func(c *Config) {
		c.Shots, c.ShotSecret = shots.New(f.srv.URL), shotSecret
	}
}

// fetch is WhatsApp's fetcher asking RAK for a picture at link (an address
// of RAK's public URL, asked of the rig's server).
func (r *rig) fetch(link string) (int, string, []byte) {
	r.t.Helper()
	if !strings.HasPrefix(link, publicURL+ShotPath) && !strings.HasPrefix(link, publicURL+PalettePath) {
		r.t.Fatalf("a picture at %s, not RAK's", link)
	}
	resp, err := r.srv.Client().Get(r.srv.URL + strings.TrimPrefix(link, publicURL))
	if err != nil {
		r.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header.Get("Content-Type"), body
}

// pictures are the messages sent with a picture above them.
func pictures(sent []sentMessage) []sentMessage {
	var out []sentMessage
	for _, m := range sent {
		if m.Interactive != nil && m.Interactive.Header != nil && m.Interactive.Header.Type == "image" {
			out = append(out, m)
		}
	}
	return out
}

// designsOf keeps a spec, its palette chosen and designs in it, as the web
// flow leaves a project: the planner's plan, the person's choice, the
// designer's designs (each a page, whose HTML says what it is).
func (r *rig) designsOf(projectID string, pages ...string) (store.Spec, []store.Message) {
	r.t.Helper()
	ctx := context.Background()
	spec, err := r.st.ProposeSpec(ctx, projectID, store.SpecWebApp, "Tāla", "A dance studio's classes.", "# Tāla",
		[]store.Step{{Title: "Classes", Description: "The timetable."}})
	if err != nil {
		r.t.Fatal(err)
	}
	pal := r.card(projectID, store.KindPalettes, "Proposed 2 palettes", store.PalettesCard{Palettes: []store.Palette{harbour, bakehouse}})
	if spec, err = r.st.ChooseSpecPalette(ctx, spec.ID, bakehouse); err != nil {
		r.t.Fatal(err)
	}
	raw, _ := json.Marshal(store.ChoiceCard{MessageID: pal.ID, Index: 1, Palette: bakehouse})
	if _, err := r.st.AddMessage(ctx, store.Message{ProjectID: projectID, Role: store.RoleUser, Kind: store.KindChoice,
		Text: "I choose the palette Bakehouse", Data: raw}); err != nil {
		r.t.Fatal(err)
	}
	var designs []store.Message
	for i, page := range pages {
		designs = append(designs, r.card(projectID, store.KindDesign, "Design", store.DesignCard{
			Name: fmt.Sprintf("Idea %d", i+1), Idea: "Classes first, big and warm.", Palette: bakehouse,
			HTML: "<!doctype html><html><body>" + page + "</body></html>"}))
	}
	return spec, designs
}

func TestAShotTokenNamesItsDesignUntilItEnds(t *testing.T) {
	now := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	project := "0b6f3c3e-8f5a-4d7e-9c1b-2f4e6a8b0c1d"
	token, ok := ShotToken(shotSecret, project, 42, now.Add(7*24*time.Hour))
	if !ok || strings.ContainsAny(token, "/+=.") {
		t.Fatalf("%q %v", token, ok)
	}
	if p, id, ok := ReadShotToken(shotSecret, token, now.Add(6*24*time.Hour)); !ok || p != project || id != 42 {
		t.Fatalf("read %q %d %v", p, id, ok)
	}
	if _, _, ok := ReadShotToken(shotSecret, token, now.Add(7*24*time.Hour)); ok {
		t.Fatal("read once it ended")
	}
	if _, _, ok := ReadShotToken([]byte("another secret of thirty-two bytes or more"), token, now); ok {
		t.Fatal("read with another secret")
	}
	raw := []byte(token)
	for i := range raw {
		changed := append([]byte(nil), raw...)
		changed[i] ^= 0x01
		if _, _, ok := ReadShotToken(shotSecret, string(changed), now); ok {
			t.Fatalf("a token changed at %d read", i)
		}
	}
	for _, bad := range []string{"", "x", token + "A", token[:len(token)-2], strings.Repeat("A", 200)} {
		if _, _, ok := ReadShotToken(shotSecret, bad, now); ok {
			t.Fatalf("%q read", bad)
		}
	}
	if _, ok := ShotToken(shotSecret, "not-a-project", 42, now); ok {
		t.Fatal("a token for no project")
	}
	if _, ok := ShotToken(nil, project, 42, now); ok {
		t.Fatal("a token with no secret")
	}
}

// Designs made on WhatsApp are sent as pictures: each design its own
// message, its picture above its name and idea, Build with this under them,
// and no link anywhere. WhatsApp fetches each picture from RAK, taken
// already.
func TestDesignsAreSentAsPictures(t *testing.T) {
	shooter := newFakeShots(t)
	r := newRig(t, withShots(shooter))
	ctx := context.Background()
	r.say(rosie, "hi")

	var projectID string
	var spec store.Spec
	var palettes store.Message
	r.pl.then(func(conv, _ string, emit func(planner.Event)) error {
		projectID = r.projectOf(conv).ID
		var err error
		spec, err = r.st.ProposeSpec(ctx, projectID, store.SpecWebApp, "Rosie's Cakes", "Order a cake.", "# Rosie's Cakes",
			[]store.Step{{Title: "Browse cakes", Description: "The menu."}})
		if err != nil {
			return err
		}
		palettes = r.card(projectID, store.KindPalettes, "Proposed 2 palettes", store.PalettesCard{Palettes: []store.Palette{harbour, bakehouse}})
		emit(planner.Event{Kind: "text", Delta: "Here's the plan."})
		emit(planner.Event{Kind: "done"})
		return nil
	})
	r.say(rosie, "I want an app for my bakery in Pune")

	var designs []store.Message
	r.pl.then(func(_, _ string, emit func(planner.Event)) error {
		for i, name := range []string{"Cakes first", "Order first", "Story first"} {
			designs = append(designs, r.card(projectID, store.KindDesign, "Design: "+name, store.DesignCard{Name: name,
				Idea: "Idea " + fmt.Sprint(i+1) + ": the cakes, big.", Palette: bakehouse,
				HTML: "<!doctype html><html><body>" + name + "</body></html>"}))
		}
		emit(planner.Event{Kind: "text", Delta: "Here are three home screens."})
		emit(planner.Event{Kind: "done"})
		return nil
	})
	// The palettes were drawn too: two pictures before the designs'.
	if n := len(shooter.taken()); n != 2 {
		t.Fatalf("the palettes' pictures: %d", n)
	}
	sent := r.tap(rosie, fmt.Sprintf("pal:%s:%d:1", projectID, palettes.ID), "Bakehouse")
	pics := pictures(sent)
	if len(pics) != 3 || len(shooter.taken()) != 5 {
		t.Fatalf("%d pictures sent, %d taken:\n%s", len(pics), len(shooter.taken()), bodies(sent))
	}
	for i, m := range pics {
		in := m.Interactive
		if in.Type != "button" || len(in.Action.Buttons) != 1 || in.Action.Buttons[0].Reply.Title != "Build with this" {
			t.Fatalf("design %d: %+v", i, in)
		}
		if id := in.Action.Buttons[0].Reply.ID; id != fmt.Sprintf("b:%s:%s:%d", projectID, spec.ID, designs[i].ID) {
			t.Fatalf("design %d builds %q", i, id)
		}
		card, _ := decodeData[store.DesignCard](designs[i].Data)
		if want := "*" + card.Name + "*\n" + card.Idea; in.Body.Text != want {
			t.Fatalf("design %d says %q", i, in.Body.Text)
		}
		// WhatsApp fetches the picture: the one taken, kept, not taken again.
		status, kind, body := r.fetch(in.Header.Image.Link)
		if status != 200 || kind != "image/jpeg" || !bytes.Equal(body, shooter.jpeg) {
			t.Fatalf("design %d's picture: %d %s %d bytes", i, status, kind, len(body))
		}
		if _, err := jpeg.Decode(bytes.NewReader(body)); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(shooter.taken()); n != 5 {
		t.Fatalf("the pictures were taken again: %d", n)
	}
	// Each picture is of its design's own page, each once.
	of := map[string]int{}
	for _, page := range shooter.taken() {
		for _, name := range []string{"Cakes first", "Order first", "Story first"} {
			if strings.Contains(page, ">"+name+"<") {
				of[name]++
			}
		}
	}
	if len(of) != 3 || of["Cakes first"] != 1 || of["Order first"] != 1 || of["Story first"] != 1 {
		t.Fatalf("the pictures are of %v", of)
	}
	mustSay(t, sent, "Here are three home screens.", "Tap *Build with this* under the one you like, or tell me what to change.")
	if all := bodies(sent); strings.Contains(all, SignInPage) || strings.Contains(all, "/projects/") {
		t.Fatalf("a link to the web:\n%s", all)
	}
	// What a raw message to WhatsApp says: its picture by its link.
	raw, _ := json.Marshal(ImageButtonsMessage("https://rak.example/x.jpg", "b", "", []Button{{ID: "b:1", Title: "Build with this"}}))
	if !strings.Contains(string(raw), `"header":{"type":"image","image":{"link":"https://rak.example/x.jpg"}}`) {
		t.Fatalf("%s", raw)
	}

	// Another replica, or the api started again: the picture is taken again
	// for WhatsApp's fetch.
	r.bot.pics = newPictureCache(16 << 20)
	if status, _, body := r.fetch(pics[1].Interactive.Header.Image.Link); status != 200 || !bytes.Equal(body, shooter.jpeg) {
		t.Fatalf("not kept: %d", status)
	}
	if n := len(shooter.taken()); n != 6 {
		t.Fatalf("taken %d times", n)
	}

	// "build" shows them again, as pictures, their pictures kept.
	if again := pictures(r.say(rosie, "build")); len(again) != 3 {
		t.Fatalf("again: %d", len(again))
	}
	// Build with this starts the build.
	mustSay(t, r.tap(rosie, pics[0].Interactive.Action.Buttons[0].Reply.ID, "Build with this"), "Building has started 🚀")
}

// A picture's address answers only what RAK signed, until it ends.
func TestAPicturesAddressIsRefusedWhenItIsNotRAKs(t *testing.T) {
	shooter := newFakeShots(t)
	r := newRig(t, withShots(shooter))
	ctx := context.Background()
	r.say(rosie, "hi")
	_, u, _, _ := r.st.WhatsAppPerson(ctx, rosie, "")
	pr, _ := r.st.CreateProject(ctx, u.ID, "Tāla")
	_, designs := r.designsOf(pr.ID, "Classes")
	link, ok := r.bot.pictureLink(pr.ID, designs[0].ID)
	if !ok {
		t.Fatal("no link")
	}
	if status, _, _ := r.fetch(link); status != 200 {
		t.Fatalf("RAK's own: %d", status)
	}
	token := strings.TrimSuffix(strings.TrimPrefix(link, publicURL+ShotPath), ".jpg")
	other, _ := ShotToken([]byte("another secret of thirty-two bytes or more"), pr.ID, designs[0].ID, r.clock.now().Add(time.Hour))
	gone, _ := ShotToken(shotSecret, pr.ID, designs[0].ID+1000, r.clock.now().Add(time.Hour))
	notDesign, _ := ShotToken(shotSecret, pr.ID, designs[0].ID-1, r.clock.now().Add(time.Hour)) // the choice
	changed := []byte(token)
	changed[5] ^= 0x02
	for name, path := range map[string]string{
		"signed with another secret":  other + ".jpg",
		"a design that is not there":  gone + ".jpg",
		"a message that is no design": notDesign + ".jpg",
		"a changed token":             string(changed) + ".jpg",
		"no .jpg":                     token,
		"a .png":                      token + ".png",
		"nothing":                     ".jpg",
		"words":                       "secret.jpg",
	} {
		if status, _, _ := r.fetch(publicURL + ShotPath + path); status != http.StatusNotFound {
			t.Errorf("%s: %d", name, status)
		}
	}
	// A week on, the address has ended.
	r.clock.add(7*24*time.Hour + time.Minute)
	if status, _, _ := r.fetch(link); status != http.StatusNotFound {
		t.Fatalf("ended: %d", status)
	}
	// With pictures off, nothing is served.
	off := newRig(t)
	if status, _, _ := off.fetch(publicURL + ShotPath + token + ".jpg"); status != http.StatusNotFound {
		t.Fatalf("pictures off: %d", status)
	}
}

// Where a picture cannot be taken, its design is sent in words with its
// button; where none can be, the designs in words, as one message, with no
// link where their pictures would have been.
func TestDesignsAreSentInWordsWhereNoPictureIsTaken(t *testing.T) {
	shooter := newFakeShots(t)
	r := newRig(t, withShots(shooter))
	ctx := context.Background()
	r.say(rosie, "hi")
	_, u, _, _ := r.st.WhatsAppPerson(ctx, rosie, "")
	pr, _ := r.st.CreateProject(ctx, u.ID, "Tāla")
	p := person{phone: rosie, u: u, web: caller{web: r.bot.web, u: u}}
	spec, designs := r.designsOf(pr.ID, "Classes", "FAIL", "Teachers")

	// One of three fails: two pictures, one in words, each with its button.
	r.bot.sendDesigns(ctx, p, pr.ID, spec.ID, designs)
	sent := r.f.take()
	if len(pictures(sent)) != 2 || len(sent) != 4 {
		t.Fatalf("%d pictures of %d messages:\n%s", len(pictures(sent)), len(sent), bodies(sent))
	}
	words := sent[1]
	if words.Interactive == nil || words.Interactive.Header != nil || words.Interactive.Body.Text != "*Idea 2*\nClasses first, big and warm." ||
		words.ButtonIDs()[0] != fmt.Sprintf("b:%s:%s:%d", pr.ID, spec.ID, designs[1].ID) {
		t.Fatalf("the design in words: %+v", words.Interactive)
	}

	// The service down: every design in words, one message, its buttons, no
	// sign-in link.
	shooter.mu.Lock()
	shooter.down = true
	shooter.mu.Unlock()
	r.bot.pics = newPictureCache(16 << 20)
	r.bot.sendDesigns(ctx, p, pr.ID, spec.ID, designs)
	sent = r.f.take()
	if len(sent) != 1 || len(pictures(sent)) != 0 || len(sent[0].ButtonIDs()) != 3 {
		t.Fatalf("%s", bodies(sent))
	}
	mustSay(t, sent, "Here are your home screen designs", "1. *Idea 1*", "3. *Idea 3*", "Tap one to start building")
	if strings.Contains(bodies(sent), SignInPage) || strings.Contains(bodies(sent), "http") {
		t.Fatalf("a link in the words:\n%s", bodies(sent))
	}

	// No shots service at all: the same words.
	plain := newRig(t)
	plain.say(rosie, "hi")
	_, pu, _, _ := plain.st.WhatsAppPerson(ctx, rosie, "")
	ppr, _ := plain.st.CreateProject(ctx, pu.ID, "Tāla")
	pspec, pdesigns := plain.designsOf(ppr.ID, "Classes")
	plain.bot.sendDesigns(ctx, person{phone: rosie, u: pu, web: caller{web: plain.bot.web, u: pu}}, ppr.ID, pspec.ID, pdesigns)
	sent = plain.f.take()
	mustSay(t, sent, "Your home screen is ready", "*Idea 1*: Classes first", "Tap *Build it*")
	if len(pictures(sent)) != 0 || strings.Contains(bodies(sent), SignInPage) {
		t.Fatalf("%s", bodies(sent))
	}
}

// The planner waiting on an app started on the web is told on WhatsApp,
// inside the 24 hours, with what waits: its designs as pictures with their
// Build buttons, its palettes with theirs, and its questions where the chat
// is on that app or moves there.
func TestAWaitsMomentSendsWhatWaits(t *testing.T) {
	shooter := newFakeShots(t)
	r := newRig(t, withShots(shooter))
	ctx := context.Background()
	r.say(rosie, "hi")
	_, u, _, _ := r.st.WhatsAppPerson(ctx, rosie, "")
	until := r.clock.now().Add(30 * 24 * time.Hour)
	if _, _, err := r.st.SetPlan(ctx, u.ID, plans.Pro, &until, r.clock.now()); err != nil {
		t.Fatal(err)
	}
	dairy, _ := r.st.CreateProject(ctx, u.ID, "Shuddh Dairy")
	studio, _ := r.st.CreateProject(ctx, u.ID, "Tāla")
	if err := r.st.SetWhatsAppProject(ctx, rosie, dairy.ID); err != nil {
		t.Fatal(err)
	}
	waits := func(id int64, cards ...store.MessageKind) notify.WhatsAppMoment {
		src := store.MomentSource{ProjectID: studio.ID, Cards: cards}
		w := notify.WordsFor(store.MomentWaits, src, nil, studio.Name, publicURL)
		return notify.WhatsAppMoment{MessageID: id, ProjectID: studio.ID, UserID: u.ID, Kind: store.MomentWaits, Words: w,
			Cards: cards, ProjectName: studio.Name}
	}
	count := func() int {
		n, err := r.st.WhatsAppSentSince(ctx, rosie, "moment:", r.clock.now().Add(-time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		return n
	}

	// Its questions, while she talks about the dairy: words, and how to move
	// the chat; letters typed now would reach the dairy.
	q := r.card(studio.ID, store.KindQuestions, "Asked 2 questions", store.QuestionsCard{Questions: []store.Question{
		{ID: "who", Text: "Who books?", Options: []store.Option{{Label: "Students"}, {Label: "Parents"}}},
		{ID: "when", Text: "When?", Options: []store.Option{{Label: "Mornings"}, {Label: "Evenings"}}},
	}})
	if !r.bot.Tell(ctx, waits(1, store.KindQuestions)) {
		t.Fatal("not told")
	}
	sent := r.f.take()
	mustSay(t, sent, "The planner has a question 💬", "To carry on with *Tāla* here, send *apps* and pick it.")
	if len(sent) != 1 || strings.Contains(bodies(sent), "Who books?") {
		t.Fatalf("the questions sent where the chat is elsewhere:\n%s", bodies(sent))
	}

	// Later, the chat moves to Tāla: the questions themselves, to answer here.
	r.clock.add(busyWithin + time.Second)
	if !r.bot.Tell(ctx, waits(2, store.KindQuestions)) {
		t.Fatal("not told")
	}
	sent = r.f.take()
	mustSay(t, sent, "The planner has a few questions about *Tāla* 💬", "Your messages here now go to *Tāla*.",
		"*1. Who books?*", "b) Evenings", "*1a 2b*")
	if strings.Contains(bodies(sent), "http") {
		t.Fatalf("a link:\n%s", bodies(sent))
	}
	if n, _ := r.st.WhatsAppOf(ctx, u.ID); n.ProjectID != studio.ID {
		t.Fatalf("the chat is on %q", n.ProjectID)
	}
	// Letters answer them, in Tāla's chat.
	r.say(rosie, "1a 2b")
	if got := r.pl.last(); !strings.HasSuffix(got, "**Who books?** Students\n**When?** Evenings") {
		t.Fatalf("the planner was sent %q", got)
	}
	_ = q

	// Its palettes: their buttons, which name Tāla, wherever the chat is.
	if err := r.st.SetWhatsAppProject(ctx, rosie, dairy.ID); err != nil {
		t.Fatal(err)
	}
	r.clock.add(busyWithin + time.Second)
	pal := r.card(studio.ID, store.KindPalettes, "Proposed 2 palettes", store.PalettesCard{Palettes: []store.Palette{harbour, bakehouse}})
	r.f.take()
	if !r.bot.Tell(ctx, waits(3, store.KindPalettes)) {
		t.Fatal("not told")
	}
	sent = r.f.take()
	mustSay(t, sent, "Pick a look for *Tāla* 🎨", "*Harbour*\nCalm blues")
	if id := buttonOf(t, sent, "pal:"); id != fmt.Sprintf("pal:%s:%d:0", studio.ID, pal.ID) {
		t.Fatalf("the palette's button %q", id)
	}
	if pals := pictures(sent); len(pals) != 2 {
		t.Fatalf("the palettes as %d pictures:\n%s", len(pals), bodies(sent))
	} else if status, kind, _ := r.fetch(pals[1].Interactive.Header.Image.Link); status != 200 || kind != "image/jpeg" {
		t.Fatalf("a palette's picture: %d %s", status, kind)
	}

	// Its designs: pictures, each with Build with this, after a line.
	spec, designs := r.designsOf(studio.ID, "Classes", "Teachers")
	before := count()
	if !r.bot.Tell(ctx, waits(4, store.KindPalettes, store.KindDesign)) {
		t.Fatal("not told")
	}
	sent = r.f.take()
	if !strings.HasPrefix(sent[0].Body(), "Your designs for *Tāla* are ready 👀") {
		t.Fatalf("the line: %q", sent[0].Body())
	}
	pics := pictures(sent)
	if len(pics) != 2 || pics[1].Interactive.Action.Buttons[0].Reply.ID != fmt.Sprintf("b:%s:%s:%d", studio.ID, spec.ID, designs[1].ID) {
		t.Fatalf("%d pictures:\n%s", len(pics), bodies(sent))
	}
	if status, kind, _ := r.fetch(pics[0].Interactive.Header.Image.Link); status != 200 || kind != "image/jpeg" {
		t.Fatalf("the picture: %d %s", status, kind)
	}
	if strings.Contains(bodies(sent), "http") {
		t.Fatalf("a link:\n%s", bodies(sent))
	}
	// Counted as one moment, as it was.
	if n := count(); n != before+1 {
		t.Fatalf("counted %d moments for one", n-before)
	}
	// A tap of a design builds Tāla, whatever app the chat was on.
	mustSay(t, r.tap(rosie, pics[1].Interactive.Action.Buttons[0].Reply.ID, "Build with this"), "Building has started 🚀")
	if pr, _ := r.st.Project(ctx, studio.ID); pr.Status != store.ProjectBuilding {
		t.Fatalf("Tāla is %s", pr.Status)
	}

	// Nothing waits any more (the plan is accepted): the words of before.
	if !r.bot.Tell(ctx, waits(5, store.KindDesign)) {
		t.Fatal("not told")
	}
	sent = r.f.take()
	if len(sent) != 1 || sent[0].Interactive == nil || sent[0].Interactive.Type != "cta_url" {
		t.Fatalf("%s", bodies(sent))
	}

	// Outside the 24 hours: the template, which is all WhatsApp allows.
	r.clock.add(25 * time.Hour)
	if !r.bot.Tell(ctx, waits(6, store.KindDesign)) {
		t.Fatal("not told")
	}
	if got := bodies(r.f.take()); !strings.HasPrefix(got, "rak_planner_waiting(") {
		t.Fatal(got)
	}
}

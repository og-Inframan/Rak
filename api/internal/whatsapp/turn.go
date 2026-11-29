package whatsapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/og-inframan/rak/api/internal/store"
)

// A message to the planner goes through the web API's own chat
// (POST /api/projects/{id}/messages), whose answer is a stream of events:
// message (the person's, kept), text (the planner's words, a piece at a
// time), tool, spec and change (what it proposed), card (its questions,
// palettes and designs, each as it is kept), build, credits, and done or
// error. The bot reads the whole answer, then sends it on WhatsApp: the
// planner's words, the plan in short, and each card as buttons or a list.

// turn is what the planner said of one message.
type turn struct {
	mu      sync.Mutex
	text    strings.Builder
	done    *store.Message
	cards   []store.Message
	spec    *store.Spec
	change  *store.ChangeRequest
	balance *float64
	balWord string
	errCode string
	errText string
	ended   bool
}

func (t *turn) on(e event) {
	t.mu.Lock()
	defer t.mu.Unlock()
	switch e.Name {
	case "text":
		var d struct {
			Delta string `json:"delta"`
		}
		if json.Unmarshal(e.Data, &d) == nil && t.text.Len() < 1<<20 {
			t.text.WriteString(d.Delta)
		}
	case "card":
		var d struct {
			Message store.Message `json:"message"`
		}
		if json.Unmarshal(e.Data, &d) == nil {
			t.cards = append(t.cards, d.Message)
		}
	case "spec":
		var d struct {
			Spec store.Spec `json:"spec"`
		}
		if json.Unmarshal(e.Data, &d) == nil {
			t.spec = &d.Spec
		}
	case "change":
		var d struct {
			Change store.ChangeRequest `json:"change"`
		}
		if json.Unmarshal(e.Data, &d) == nil {
			t.change = &d.Change
		}
	case "credits":
		var d struct {
			Balance      float64 `json:"balance"`
			BalanceWords string  `json:"balance_words"`
		}
		if json.Unmarshal(e.Data, &d) == nil {
			t.balance, t.balWord = &d.Balance, d.BalanceWords
		}
	case "done":
		var d struct {
			Message store.Message `json:"message"`
		}
		if json.Unmarshal(e.Data, &d) == nil {
			t.done = &d.Message
		}
		t.ended = true
	case "error":
		var d struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		}
		_ = json.Unmarshal(e.Data, &d)
		t.errCode, t.errText, t.ended = d.Code, d.Message, true
	}
}

func (t *turn) finished() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.ended
}

// HoldOn is how long the planner may be quiet before the person is told it
// is still at work (designs take a minute or two).
const HoldOn = 45 * time.Second

// chat sends body to the project's planner and the answer to the person.
// refused says the web API refused the message before the planner was
// asked (an answer to a card that is no longer current, say), which a
// caller may send again some other way.
func (b *Bot) chat(ctx context.Context, p person, pr store.Project, body any, quietRefusal bool) (string, bool) {
	t := &turn{}
	stop := make(chan struct{})
	held := make(chan struct{})
	go func() {
		defer close(held)
		select {
		case <-stop:
		case <-time.After(HoldOn):
			if !t.finished() {
				b.sendText(ctx, p.phone, "Still working on it ⏳ This one takes a minute or two.", "hold")
			}
		}
	}()
	err := p.web.stream(ctx, http.MethodPost, "/api/projects/"+url.PathEscape(pr.ID)+"/messages", body, t.on)
	close(stop)
	<-held
	if err != nil {
		var ref *refusal
		if quietRefusal && errors.As(err, &ref) && ref.Status < 500 && ref.Status != http.StatusTooManyRequests &&
			ref.Status != http.StatusPaymentRequired {
			return "", true
		}
		b.failed(ctx, p, "a message could not be sent to the planner", err)
		return "refused", false
	}
	b.answer(ctx, p, pr, t)
	switch {
	case t.done != nil:
		return "answered", false
	case t.errCode != "":
		return "planner " + t.errCode, false
	}
	return "no answer", false
}

// answer sends the person what the planner said.
func (b *Bot) answer(ctx context.Context, p person, pr store.Project, t *turn) {
	words := t.text.String()
	if t.done != nil && strings.TrimSpace(t.done.Text) != "" {
		words = t.done.Text
	}
	sentSomething := false
	if words = ToWhatsApp(words); words != "" {
		parts := Split(words, MaxText-96)
		if len(parts) > maxParts {
			parts = parts[:maxParts]
			parts[maxParts-1] += "\n\n…the rest is on the page: " + b.projectPage(pr.ID)
		}
		for _, part := range parts {
			if _, err := b.send(ctx, p.phone, TextMessage(part), "answer"); err != nil {
				return
			}
			sentSomething = true
		}
	}
	if t.spec != nil && t.spec.Status == store.SpecProposed {
		b.sendText(ctx, p.phone, b.specWords(ctx, p, *t.spec), "spec")
		sentSomething = true
	}
	var designs []store.Message
	for _, c := range t.cards {
		switch c.Kind {
		case store.KindQuestions:
			b.sendQuestions(ctx, p, pr.ID, c)
			sentSomething = true
		case store.KindPalettes:
			b.sendPalettes(ctx, p, pr.ID, c)
			sentSomething = true
		case store.KindDesign:
			if card, ok := decodeData[store.DesignCard](c.Data); ok && card.Preview == "" {
				designs = append(designs, c)
			}
		}
	}
	if len(designs) > 0 {
		specID := ""
		if t.spec != nil {
			specID = t.spec.ID
		} else if spec, ok := b.latestSpec(ctx, p, pr.ID); ok {
			specID = spec.ID
		}
		if specID != "" {
			b.sendDesigns(ctx, p, pr.ID, specID, designs)
			sentSomething = true
		}
	}
	if t.change != nil && t.change.Status == store.ChangeProposed {
		b.sendChange(ctx, p, pr.ID, *t.change)
		sentSomething = true
	}
	if t.errCode != "" {
		w := strings.TrimSpace(t.errText)
		if w == "" {
			w = "The planner could not answer. Try again in a moment."
		}
		b.sendText(ctx, p.phone, w, "error")
		return
	}
	if !sentSomething {
		b.sendText(ctx, p.phone, "The planner had nothing to add. Tell me more, or ask again.", "empty")
	}
	if t.balance != nil && *t.balance <= LowCredits {
		b.warnCredits(ctx, p, t.balWord)
	}
}

// maxParts is the most messages one answer's words are sent in.
const maxParts = 5

// LowCredits is the balance, in credits, at which the person is told their
// credits are running out (once a day).
const LowCredits = 1.0

func (b *Bot) warnCredits(ctx context.Context, p person, words string) {
	ok, err := b.st.WarnWhatsAppCredits(ctx, p.phone, b.cfg.Now())
	if err != nil || !ok {
		return
	}
	if words == "" {
		words = "a few"
	}
	b.sendText(ctx, p.phone, fmt.Sprintf("Heads up: you have %s credits left this month. "+
		"Chatting and building spend them; new ones come each month. See the plans: %s/pricing", words, b.cfg.PublicURL), "credits")
}

// ---- The plan ----

func (b *Bot) latestSpec(ctx context.Context, p person, projectID string) (store.Spec, bool) {
	var out projectAnswer
	if err := p.web.json(ctx, http.MethodGet, "/api/projects/"+url.PathEscape(projectID), nil, &out); err != nil || out.Spec == nil {
		return store.Spec{}, false
	}
	return *out.Spec, true
}

// specWords is a plan proposed, in short: its title, its summary, its steps
// and where to read it in full.
func (b *Bot) specWords(ctx context.Context, p person, spec store.Spec) string {
	var w strings.Builder
	fmt.Fprintf(&w, "📋 *%s*\n%s", oneLine(spec.Title, 120), strings.TrimSpace(spec.Summary))
	if len(spec.Steps) > 0 {
		w.WriteString("\n\n*Built in steps*")
		for i, s := range spec.Steps {
			fmt.Fprintf(&w, "\n%d. %s", i+1, oneLine(s.Title, 80))
		}
	}
	fmt.Fprintf(&w, "\n\nThe whole plan: %s", b.signInLink(ctx, p.u.ID, "/projects/"+url.PathEscape(spec.ProjectID)))
	return w.String()
}

// ---- Questions ----

// sendQuestions sends the planner's questions: one question of one answer
// as a list to tap, any other as words to answer with letters ("1a 2b") or
// in the person's own words.
func (b *Bot) sendQuestions(ctx context.Context, p person, projectID string, card store.Message) {
	q, ok := decodeData[store.QuestionsCard](card.Data)
	if !ok || len(q.Questions) == 0 {
		return
	}
	if len(q.Questions) == 1 && !q.Questions[0].Multiple && len(q.Questions[0].Options) <= MaxListRows {
		question := q.Questions[0]
		var rows []Row
		for i, o := range question.Options {
			rows = append(rows, Row{ID: fmt.Sprintf("q:%s:%d:0:%d", projectID, card.ID, i), Title: o.Label, Description: o.Hint})
		}
		body := question.Text
		if intro := strings.TrimSpace(q.Intro); intro != "" {
			body = intro + "\n\n" + body
		}
		footer := ""
		if question.Other {
			footer = "Or type your own answer"
		}
		if b.sendList(ctx, p.phone, body, footer, "Choose", []Section{{Title: "Answers", Rows: rows}}, "questions") {
			return
		}
	}
	b.sendText(ctx, p.phone, QuestionsWords(q), "questions")
}

// QuestionsWords is a questions card as words: each question numbered, each
// option lettered.
func QuestionsWords(q store.QuestionsCard) string {
	var w strings.Builder
	if intro := strings.TrimSpace(q.Intro); intro != "" {
		w.WriteString(intro + "\n\n")
	}
	for i, question := range q.Questions {
		how := "pick one"
		if question.Multiple {
			how = "pick any"
		}
		fmt.Fprintf(&w, "*%d. %s* (%s)\n", i+1, strings.TrimSpace(question.Text), how)
		for j, o := range question.Options {
			fmt.Fprintf(&w, "   %c) %s", 'a'+j, strings.TrimSpace(o.Label))
			if hint := strings.TrimSpace(o.Hint); hint != "" {
				w.WriteString(" — " + hint)
			}
			w.WriteString("\n")
		}
		w.WriteString("\n")
	}
	if len(q.Questions) == 1 {
		w.WriteString("Reply with a letter, like *a*, or answer in your own words.")
	} else {
		w.WriteString("Reply with letters, like *1a 2b*, or answer in your own words.")
	}
	return w.String()
}

// ParseAnswers reads letters as answers to a questions card: "1a 2bc", "1: a,
// 2: b", or for a card of one question "a". false where the words are not
// letters for the card alone, and are the person's own words.
func ParseAnswers(text string, q store.QuestionsCard) ([]store.Answer, bool) {
	t := strings.ToLower(strings.TrimSpace(text))
	if t == "" || len([]rune(t)) > 80 {
		return nil, false
	}
	picked := map[int][]int{}
	current := -1
	if len(q.Questions) == 1 {
		current = 0
	}
	letters := 0
	for i := 0; i < len(t); {
		c := t[i]
		switch {
		case c >= '0' && c <= '9':
			j := i
			for j < len(t) && t[j] >= '0' && t[j] <= '9' {
				j++
			}
			n, _ := strconv.Atoi(t[i:j])
			if n < 1 || n > len(q.Questions) {
				return nil, false
			}
			current = n - 1
			i = j
		case c >= 'a' && c <= 'z':
			if current < 0 {
				return nil, false
			}
			o := int(c - 'a')
			if o >= len(q.Questions[current].Options) {
				return nil, false
			}
			picked[current] = append(picked[current], o)
			letters++
			i++
		case c == ' ' || c == ',' || c == '.' || c == ':' || c == ')' || c == '-' || c == ';' || c == '&' || c == '/':
			i++
		default:
			return nil, false
		}
	}
	if letters == 0 {
		return nil, false
	}
	var out []store.Answer
	for qi, opts := range picked {
		question := q.Questions[qi]
		seen := map[int]bool{}
		a := store.Answer{QuestionID: question.ID}
		for _, o := range opts {
			if seen[o] {
				return nil, false
			}
			seen[o] = true
			a.Choices = append(a.Choices, question.Options[o].Label)
		}
		if !question.Multiple && len(a.Choices) > 1 {
			return nil, false
		}
		out = append(out, a)
	}
	return out, true
}

// answersOf is a message of letters as the answers to the project's newest
// questions card not answered yet; false where it is not that.
func (b *Bot) answersOf(ctx context.Context, p person, projectID, text string) (any, bool) {
	if !looksLikeLetters(text) {
		return nil, false
	}
	card, q, ok := b.openQuestions(ctx, p, projectID)
	if !ok {
		return nil, false
	}
	answers, ok := ParseAnswers(text, q)
	if !ok {
		return nil, false
	}
	return map[string]any{"answers": map[string]any{"message_id": card.ID, "answers": answers}}, true
}

// looksLikeLetters says a message is short and has a digit or is a letter or
// two: only those are read as answers by letters.
func looksLikeLetters(text string) bool {
	t := strings.TrimSpace(text)
	if t == "" || len([]rune(t)) > 80 {
		return false
	}
	hasDigit := strings.IndexFunc(t, unicode.IsDigit) >= 0
	letters := 0
	for _, r := range t {
		if unicode.IsLetter(r) {
			letters++
		}
	}
	return hasDigit || letters <= 2
}

// openQuestions is the project's newest questions card, where no answers to
// it and no newer card follow it.
func (b *Bot) openQuestions(ctx context.Context, p person, projectID string) (store.Message, store.QuestionsCard, bool) {
	msgs, err := b.messages(ctx, p, projectID)
	if err != nil {
		return store.Message{}, store.QuestionsCard{}, false
	}
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		switch m.Kind {
		case store.KindAnswers, store.KindPalettes, store.KindDesign, store.KindChoice:
			return store.Message{}, store.QuestionsCard{}, false
		case store.KindQuestions:
			q, ok := decodeData[store.QuestionsCard](m.Data)
			return m, q, ok
		}
	}
	return store.Message{}, store.QuestionsCard{}, false
}

func (b *Bot) messages(ctx context.Context, p person, projectID string) ([]store.Message, error) {
	var out struct {
		Messages []store.Message `json:"messages"`
	}
	err := p.web.json(ctx, http.MethodGet, "/api/projects/"+url.PathEscape(projectID)+"/messages", nil, &out)
	return out.Messages, err
}

// answerTap is a tap of a question's list row: its option's answer.
func (b *Bot) answerTap(ctx context.Context, p person, parts []string) string {
	card, err1 := strconv.ParseInt(parts[2], 10, 64)
	qi, err2 := strconv.Atoi(parts[3])
	oi, err3 := strconv.Atoi(parts[4])
	pr, ok := b.ownProject(ctx, &p, parts[1])
	if err1 != nil || err2 != nil || err3 != nil || !ok {
		return "a question not found"
	}
	msgs, err := b.messages(ctx, p, pr.ID)
	if err != nil {
		b.failed(ctx, p, "the transcript could not be read", err)
		return "transcript not read"
	}
	var q store.QuestionsCard
	found := false
	for _, m := range msgs {
		if m.ID == card && m.Kind == store.KindQuestions {
			q, found = decodeData[store.QuestionsCard](m.Data)
		}
	}
	if !found || qi < 0 || qi >= len(q.Questions) || oi < 0 || oi >= len(q.Questions[qi].Options) {
		b.sendText(ctx, p.phone, "Those questions aren't here any more. Answer the newest ones, or tell me in your own words.", "questions")
		return "a question not found"
	}
	answers := []store.Answer{{QuestionID: q.Questions[qi].ID, Choices: []string{q.Questions[qi].Options[oi].Label}}}
	note, _ := b.chat(ctx, p, pr, map[string]any{"answers": map[string]any{"message_id": card, "answers": answers}}, false)
	return note
}

// ---- Palettes and designs ----

func (b *Bot) sendPalettes(ctx context.Context, p person, projectID string, card store.Message) {
	pc, ok := decodeData[store.PalettesCard](card.Data)
	if !ok || len(pc.Palettes) == 0 {
		return
	}
	pals := pc.Palettes
	if len(pals) > maxPalettes {
		pals = pals[:maxPalettes]
	}
	choose := func(i int) string { return fmt.Sprintf("pal:%s:%d:%d", projectID, card.ID, i) }
	// Each palette its own message, its picture above its name and mood and
	// its button under them, as a design is sent.
	pictures := b.palettePictures(ctx, projectID, card.ID, len(pals))
	drawn := 0
	for _, link := range pictures {
		if link != "" {
			drawn++
		}
	}
	if drawn > 0 {
		for i, pal := range pals {
			body := "*" + oneLine(pal.Name, 60) + "*"
			if mood := strings.TrimSpace(pal.Mood); mood != "" {
				body += "\n" + cutRunes(mood, MaxButtonsBody-80)
			}
			buttons := []Button{{ID: choose(i), Title: "Use these colours"}}
			if link := pictures[i]; link != "" {
				if _, err := b.send(ctx, p.phone, ImageButtonsMessage(link, body, "", buttons), "palettes"); err == nil {
					continue
				}
			}
			if !b.sendButtons(ctx, p.phone, body+"\n"+colorWords(pal), "", buttons, "palettes") {
				b.sendText(ctx, p.phone, body+"\n"+colorWords(pal)+"\n\nReply with its name to pick it.", "palettes")
			}
		}
		if len(pals) == 1 {
			b.sendText(ctx, p.phone, "Tap *Use these colours* to pick them, or tell me what to change.", "palettes")
			return
		}
		b.sendText(ctx, p.phone, "Tap *Use these colours* under the one you like, or tell me what to change.", "palettes")
		return
	}
	// No picture could be taken: the palettes in words, their colours with
	// them, one message with a button each.
	var w strings.Builder
	w.WriteString("🎨 Pick the colours you like:\n")
	for i, pal := range pals {
		fmt.Fprintf(&w, "\n%d. *%s*: %s\n%s\n", i+1, oneLine(pal.Name, 60), oneLine(pal.Mood, 140), colorWords(pal))
	}
	body := strings.TrimRight(w.String(), "\n")
	if len(pals) <= MaxButtons {
		var buttons []Button
		for i, pal := range pals {
			buttons = append(buttons, Button{ID: choose(i), Title: pal.Name})
		}
		if b.sendButtons(ctx, p.phone, body, "Or tell me what to change", buttons, "palettes") {
			return
		}
	} else {
		var rows []Row
		for i, pal := range pals {
			rows = append(rows, Row{ID: choose(i), Title: pal.Name, Description: pal.Mood})
		}
		if b.sendList(ctx, p.phone, body, "Or tell me what to change", "Pick a palette", []Section{{Title: "Palettes", Rows: rows}}, "palettes") {
			return
		}
	}
	b.sendText(ctx, p.phone, body+"\n\nReply with the palette's name.", "palettes")
}

// colorWords are a palette's main colours in words, where its picture is
// not sent: its background, its main colour and its accent.
func colorWords(pal store.Palette) string {
	return fmt.Sprintf("Background %s · Main %s · Accent %s",
		colorOr(pal.Colors.Background, "—"), colorOr(pal.Colors.Primary, "—"), colorOr(pal.Colors.Accent, "—"))
}

// sendDesigns sends the designs made: each its own message, its picture
// above its name and idea and a Build with this button under them, then a
// line of what to do. A design whose picture cannot be taken is sent in
// words, with its button; where no picture can be (RAK has no picture
// taker, or none was taken), the designs are sent in words as one message,
// a button each.
func (b *Bot) sendDesigns(ctx context.Context, p person, projectID, specID string, designs []store.Message) {
	if len(designs) > MaxButtons {
		// The newest: what Build it builds with now, as the web shows it.
		designs = designs[len(designs)-MaxButtons:]
	}
	pictures := b.designPictures(ctx, projectID, designs)
	drawn := 0
	for _, link := range pictures {
		if link != "" {
			drawn++
		}
	}
	if drawn == 0 {
		b.sendDesignWords(ctx, p, projectID, specID, designs)
		return
	}
	for i, d := range designs {
		card, _ := decodeData[store.DesignCard](d.Data)
		body := "*" + oneLine(card.Name, 60) + "*"
		if idea := strings.TrimSpace(card.Idea); idea != "" {
			body += "\n" + cutRunes(idea, MaxButtonsBody-80)
		}
		buttons := []Button{{ID: fmt.Sprintf("b:%s:%s:%d", projectID, specID, d.ID), Title: "Build with this"}}
		if link := pictures[i]; link != "" {
			if _, err := b.send(ctx, p.phone, ImageButtonsMessage(link, body, "", buttons), "designs"); err == nil {
				continue
			}
		}
		if !b.sendButtons(ctx, p.phone, body, "", buttons, "designs") {
			b.sendText(ctx, p.phone, body+"\n\nOr open the page to build: "+b.projectPage(projectID), "designs")
		}
	}
	if len(designs) == 1 {
		b.sendText(ctx, p.phone, "Tap *Build with this* to start building, or tell me what to change.", "designs")
		return
	}
	b.sendText(ctx, p.phone, "Tap *Build with this* under the one you like, or tell me what to change.", "designs")
}

// PicturesWithin is how long a message's designs' pictures may take.
const PicturesWithin = time.Minute

// designPictures is each design's picture's address, "" for one whose
// picture could not be taken: taken first, two at a time, so WhatsApp's
// fetch of each finds it at once.
func (b *Bot) designPictures(ctx context.Context, projectID string, designs []store.Message) []string {
	links := make([]string, len(designs))
	if !b.picturesOn() {
		return links
	}
	// A minute for them all, the picture taker's start from zero among it:
	// past it, a design is sent in words rather than kept waiting for.
	ctx, cancel := context.WithTimeout(ctx, PicturesWithin)
	defer cancel()
	sem := make(chan struct{}, 2)
	var wg sync.WaitGroup
	for i, d := range designs {
		link, ok := b.pictureLink(projectID, d.ID)
		if !ok {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if _, err := b.picture(ctx, projectID, d.ID, 0); err == nil {
				links[i] = link
			}
		}()
	}
	wg.Wait()
	return links
}

// sendDesignWords sends the designs in words, one message with a button
// each: where no picture of them could be taken.
func (b *Bot) sendDesignWords(ctx context.Context, p person, projectID, specID string, designs []store.Message) {
	var w strings.Builder
	if len(designs) == 1 {
		w.WriteString("✨ Your home screen is ready:\n")
	} else {
		w.WriteString("✨ Here are your home screen designs:\n")
	}
	var buttons []Button
	for i, d := range designs {
		card, _ := decodeData[store.DesignCard](d.Data)
		if len(designs) == 1 {
			fmt.Fprintf(&w, "\n*%s*: %s", oneLine(card.Name, 60), oneLine(card.Idea, 200))
		} else {
			fmt.Fprintf(&w, "\n%d. *%s*: %s", i+1, oneLine(card.Name, 60), oneLine(card.Idea, 150))
		}
		title := "Build it"
		if len(designs) > 1 {
			title = "Build with " + strconv.Itoa(i+1)
		}
		buttons = append(buttons, Button{ID: fmt.Sprintf("b:%s:%s:%d", projectID, specID, d.ID), Title: title})
	}
	if len(designs) > 1 {
		w.WriteString("\n\nTap one to start building, or tell me what to change.")
	} else {
		w.WriteString("\n\nTap *Build it* to start building, or tell me what to change.")
	}
	if !b.sendButtons(ctx, p.phone, w.String(), "", buttons, "designs") {
		b.sendText(ctx, p.phone, w.String()+"\n\nOr open the page to build: "+b.projectPage(projectID), "designs")
	}
}

// currentDesigns is what Build it would build with now: the project's newest
// proposed spec, and the designs made in its palette since it was last
// chosen, as the web API's Build checks them.
func (b *Bot) currentDesigns(ctx context.Context, p person, projectID string) (store.Spec, []store.Message, bool) {
	spec, ok := b.latestSpec(ctx, p, projectID)
	if !ok || spec.Status != store.SpecProposed || spec.Palette == nil {
		return store.Spec{}, nil, false
	}
	msgs, err := b.messages(ctx, p, projectID)
	if err != nil {
		return store.Spec{}, nil, false
	}
	var chosen int64
	for _, m := range msgs {
		if m.Kind == store.KindChoice && m.ID > chosen {
			chosen = m.ID
		}
	}
	var designs []store.Message
	for _, m := range msgs {
		if m.Kind != store.KindDesign || m.ID < chosen {
			continue
		}
		card, ok := decodeData[store.DesignCard](m.Data)
		if ok && card.Preview == "" && card.Palette == *spec.Palette {
			designs = append(designs, m)
		}
	}
	return spec, designs, len(designs) > 0
}

// buildAsked is the person typing "build": the Build it buttons of the
// designs that can be built now, or where things stand.
func (b *Bot) buildAsked(ctx context.Context, p person) string {
	pr, ok := b.currentProject(ctx, &p, false)
	if !ok {
		return "no project"
	}
	spec, designs, ok := b.currentDesigns(ctx, p, pr.ID)
	if !ok {
		b.sendText(ctx, p.phone, "There's nothing to build just yet. "+statusWords(pr, nil), "build")
		return "nothing to build"
	}
	b.sendDesigns(ctx, p, pr.ID, spec.ID, designs)
	return "designs again"
}

// build is a tap of Build it: the web API's Build with this design, its
// plan and credit checks and all.
func (b *Bot) build(ctx context.Context, p person, pr store.Project, specID string, designID int64) string {
	var out struct {
		Build store.Build `json:"build"`
	}
	err := p.web.json(ctx, http.MethodPost, "/api/projects/"+url.PathEscape(pr.ID)+"/build",
		map[string]any{"spec_id": specID, "design_id": designID}, &out)
	if err != nil {
		b.failed(ctx, p, "a build could not be started", err)
		return "build refused"
	}
	b.log.Info("whatsapp: Build it", "user", p.u.ID, "project", pr.ID, "build", out.Build.ID)
	b.sendCTA(ctx, p.phone, "Building has started 🚀\n\nRAK builds step 1 first and puts it live, then the rest one by one. "+
		"I'll message you here as each step goes live.", "", "Watch it being built",
		b.signInLink(ctx, p.u.ID, "/projects/"+url.PathEscape(pr.ID)), "build")
	return "build started"
}

// sendChange sends a change the planner proposed to a live app, with the
// button that makes it.
func (b *Bot) sendChange(ctx context.Context, p person, projectID string, ch store.ChangeRequest) {
	desc := ToWhatsApp(ch.Description)
	body := "🛠️ Here's the change:\n\n" + desc
	if len([]rune(body)) > MaxButtonsBody-120 {
		b.sendText(ctx, p.phone, body, "change")
		body = "That's the change."
	}
	body += "\n\nTap *Make this change* when it reads right, or tell me what to change."
	if !b.sendButtons(ctx, p.phone, body, "", []Button{{ID: "c:" + projectID + ":" + ch.ID, Title: "Make this change"}}, "change") {
		b.sendText(ctx, p.phone, body+"\n\nOr open the page: "+b.projectPage(projectID), "change")
	}
}

// acceptChange is a tap of Make this change: the web API's accept, its
// checks and all.
func (b *Bot) acceptChange(ctx context.Context, p person, pr store.Project, changeID string) string {
	var out struct {
		Build    *store.Build `json:"build"`
		WaitsFor *store.Build `json:"waits_for"`
	}
	err := p.web.json(ctx, http.MethodPost, "/api/projects/"+url.PathEscape(pr.ID)+"/changes/"+url.PathEscape(changeID)+"/accept", nil, &out)
	if err != nil {
		b.failed(ctx, p, "a change could not be started", err)
		return "change refused"
	}
	if out.WaitsFor != nil {
		b.sendText(ctx, p.phone, "Change accepted 👍 It starts once the step being built now is done. I'll tell you when it's live.", "change")
		return "change waits"
	}
	b.sendText(ctx, p.phone, "Your change has started 🛠️ I'll tell you here when it's live.", "change")
	return "change started"
}

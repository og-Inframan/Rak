package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/og-inframan/rak/api/internal/store"
)

// The planner's cards and the customer's replies to them
// (docs/plans/design-flow.md): answers to its questions, the choice of one of
// its palettes, the cards streamed as the planner makes them, and a design's
// page for the web app's frame.

// MaxOtherAnswer is the longest a customer's "Something else" may be, in
// characters.
const MaxOtherAnswer = 300

// NoPreference is what a question the customer skipped is answered with.
const NoPreference = "No preference"

// DesignCSP is the policy a design's page is served under: it runs nothing,
// loads nothing but its own styles, Google Fonts and Unsplash photos, and is
// framed by RAK's own page alone.
const DesignCSP = "sandbox; default-src 'none'; style-src 'unsafe-inline' https://fonts.googleapis.com; " +
	"font-src https://fonts.gstatic.com; img-src data: https://images.unsplash.com; frame-ancestors 'self'"

// answersBody is the customer's answers to a questions card.
type answersBody struct {
	MessageID int64          `json:"message_id"`
	Answers   []store.Answer `json:"answers"`
}

// chooseBody is the customer's choice of a palette of a palettes card.
type chooseBody struct {
	MessageID int64 `json:"message_id"`
	Index     *int  `json:"index"`
}

// refusal is a request refused: its status, code and sentence.
type refusal struct {
	status        int
	code, message string
}

func (r *refusal) write(w http.ResponseWriter) { writeError(w, r.status, r.code, r.message) }

func refused(status int, code, format string, args ...any) *refusal {
	return &refusal{status: status, code: code, message: fmt.Sprintf(format, args...)}
}

var errUnreadable = errors.New("web: a card could not be read")

// answersReply is the customer's answers to a questions card, checked against
// it, as the reply kept and the words the planner is sent: a question per
// line, in the card's order, one skipped answered with NoPreference.
func (s *Server) answersReply(ctx context.Context, pr store.Project, body answersBody) (store.Message, *refusal, error) {
	card, msgs, why, err := s.cardOf(ctx, pr.ID, body.MessageID, store.KindQuestions, "questions")
	if err != nil || why != nil {
		return store.Message{}, why, err
	}
	var q store.QuestionsCard
	if err := json.Unmarshal(card.Data, &q); err != nil {
		return store.Message{}, nil, fmt.Errorf("%w: %v", errUnreadable, err)
	}
	for _, m := range msgs {
		if m.ID <= card.ID {
			continue
		}
		switch m.Kind {
		case store.KindAnswers:
			var a store.AnswersCard
			if json.Unmarshal(m.Data, &a) == nil && a.MessageID == card.ID {
				return store.Message{}, refused(http.StatusConflict, "already_answered", "These questions have been answered already."), nil
			}
		case store.KindQuestions:
			return store.Message{}, refused(http.StatusConflict, "not_current", "The planner has asked newer questions: answer those."), nil
		}
	}

	given := map[string]store.Answer{}
	for i, a := range body.Answers {
		id := strings.TrimSpace(a.QuestionID)
		if _, dup := given[id]; dup {
			return store.Message{}, refused(http.StatusBadRequest, "invalid_answers", "Question %q is answered twice: answer each once.", cut(id, 40)), nil
		}
		if !hasQuestion(q, id) {
			return store.Message{}, refused(http.StatusBadRequest, "invalid_answers", "Answer %d is to question %q, which this card does not ask.", i+1, cut(id, 40)), nil
		}
		given[id] = a
	}
	reply := store.AnswersCard{MessageID: card.ID, Answers: make([]store.Answer, 0, len(q.Questions))}
	lines := make([]string, 0, len(q.Questions))
	for _, question := range q.Questions {
		a, why := checkAnswer(question, given[question.ID])
		if why != nil {
			return store.Message{}, why, nil
		}
		reply.Answers = append(reply.Answers, a)
		lines = append(lines, "**"+question.Text+"** "+answerWords(a))
	}
	data, err := json.Marshal(reply)
	if err != nil {
		return store.Message{}, nil, err
	}
	return store.Message{ProjectID: pr.ID, Role: store.RoleUser, Kind: store.KindAnswers,
		Text: strings.Join(lines, "\n"), Data: data}, nil, nil
}

func hasQuestion(q store.QuestionsCard, id string) bool {
	for _, question := range q.Questions {
		if question.ID == id {
			return true
		}
	}
	return false
}

// checkAnswer is an answer to question as it is kept: its choices each one of
// the question's options, one at most where the question takes one, and its
// "Something else" only where the question offers it.
func checkAnswer(question store.Question, a store.Answer) (store.Answer, *refusal) {
	out := store.Answer{QuestionID: question.ID, Choices: []string{}}
	picked := map[string]bool{}
	for _, c := range a.Choices {
		label, ok := optionLabel(question, c)
		if !ok {
			return out, refused(http.StatusBadRequest, "invalid_answers", "%q is not one of the options of %q.", cut(c, 60), question.Text)
		}
		if picked[label] {
			return out, refused(http.StatusBadRequest, "invalid_answers", "%q is picked twice for %q: pick it once.", label, question.Text)
		}
		picked[label] = true
		out.Choices = append(out.Choices, label)
	}
	if !question.Multiple && len(out.Choices) > 1 {
		return out, refused(http.StatusBadRequest, "invalid_answers", "%q takes one option, and %d are picked.", question.Text, len(out.Choices))
	}
	other := strings.TrimSpace(a.Other)
	switch {
	case other == "":
	case !question.Other:
		return out, refused(http.StatusBadRequest, "invalid_answers", "%q takes one of its options, not words of your own.", question.Text)
	case !utf8.ValidString(other):
		return out, refused(http.StatusBadRequest, "invalid_answers", "The answer to %q is not text.", question.Text)
	case utf8.RuneCountInString(other) > MaxOtherAnswer:
		return out, refused(http.StatusBadRequest, "invalid_answers", "The answer to %q can be %d characters at most.", question.Text, MaxOtherAnswer)
	}
	out.Other = strings.Join(strings.Fields(other), " ")
	return out, nil
}

// optionLabel is the question's option c names, as the card writes it.
func optionLabel(question store.Question, c string) (string, bool) {
	c = strings.TrimSpace(c)
	for _, o := range question.Options {
		if o.Label == c {
			return o.Label, true
		}
	}
	return "", false
}

// answerWords is an answer as the planner reads it.
func answerWords(a store.Answer) string {
	picked := strings.Join(a.Choices, ", ")
	switch {
	case picked != "" && a.Other != "":
		return picked + "; something else: " + a.Other
	case a.Other != "":
		return "Something else: " + a.Other
	case picked != "":
		return picked
	}
	return NoPreference
}

// choiceReply is the customer's choice of a palette, checked against its
// card and the spec it is for: the reply kept, the words the planner is sent
// (the palette in full, and the designs to make in it: as many as the plan
// gives, designs), and the spec whose palette it is.
func (s *Server) choiceReply(ctx context.Context, pr store.Project, body chooseBody, designs int) (store.Message, store.Spec, *refusal, error) {
	card, _, why, err := s.cardOf(ctx, pr.ID, body.MessageID, store.KindPalettes, "palettes")
	if err != nil || why != nil {
		return store.Message{}, store.Spec{}, why, err
	}
	var palettes store.PalettesCard
	if err := json.Unmarshal(card.Data, &palettes); err != nil {
		return store.Message{}, store.Spec{}, nil, fmt.Errorf("%w: %v", errUnreadable, err)
	}
	if body.Index == nil || *body.Index < 0 || *body.Index >= len(palettes.Palettes) {
		return store.Message{}, store.Spec{}, refused(http.StatusBadRequest, "invalid_choice",
			"index is the palette's place on the card, 0 to %d.", len(palettes.Palettes)-1), nil
	}
	if isLive(pr) {
		// A live app's palettes are its open redesign's (redesign.go): the
		// spec is none.
		if why, err := s.redesignChoice(ctx, pr, card); err != nil || why != nil {
			return store.Message{}, store.Spec{}, why, err
		}
		m, err := choiceMessage(pr, card, palettes, *body.Index, designs)
		return m, store.Spec{}, nil, err
	}
	spec, err := s.store.LatestSpec(ctx, pr.ID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return store.Message{}, store.Spec{}, notCurrentPalettes(), nil
	case err != nil:
		return store.Message{}, store.Spec{}, nil, err
	case spec.Status != store.SpecProposed:
		return store.Message{}, store.Spec{}, notCurrentPalettes(), nil
	case card.CreatedAt.Before(spec.CreatedAt):
		// The palettes are the newest proposed spec's when they came after it,
		// or when that spec kept the look (the palette chosen before carried
		// over) and they are the newest palettes.
		newest, err := s.newestPalettes(ctx, pr.ID)
		if err != nil {
			return store.Message{}, store.Spec{}, nil, err
		}
		if spec.Palette == nil || newest != card.ID {
			return store.Message{}, store.Spec{}, notCurrentPalettes(), nil
		}
	}
	m, err := choiceMessage(pr, card, palettes, *body.Index, designs)
	return m, spec, nil, err
}

// choiceMessage is the customer's choice of the palette at index of card,
// as it is kept.
func choiceMessage(pr store.Project, card store.Message, palettes store.PalettesCard, index, designs int) (store.Message, error) {
	pal := palettes.Palettes[index]
	data, err := json.Marshal(store.ChoiceCard{MessageID: card.ID, Index: index, Palette: pal})
	if err != nil {
		return store.Message{}, err
	}
	return store.Message{ProjectID: pr.ID, Role: store.RoleUser, Kind: store.KindChoice, Text: choiceWords(pal, designs), Data: data}, nil
}

// newestPalettes is the ID of the project's newest palettes card, 0 for none.
func (s *Server) newestPalettes(ctx context.Context, projectID string) (int64, error) {
	msgs, err := s.store.Messages(ctx, projectID, MaxTranscript)
	if err != nil {
		return 0, err
	}
	var newest int64
	for _, m := range msgs {
		if m.Kind == store.KindPalettes && m.ID > newest {
			newest = m.ID
		}
	}
	return newest, nil
}

func notCurrentPalettes() *refusal {
	return refused(http.StatusConflict, "not_current", "These palettes are not for the newest plan: choose from the newest palettes.")
}

// choiceWords is a palette choice as the planner reads it: the palette in
// full, and what to make of it: each app's logo, then designs designs, as
// many as the plan gives.
func choiceWords(p store.Palette, designs int) string {
	c := p.Colors
	logos := "First give each app of the plan a logo of its own that fits this palette: call propose_logos once.\n"
	ask := "Now make one design of the home screen in this palette: call propose_design once."
	if designs > 1 {
		n := numberWords(designs)
		ask = fmt.Sprintf("Now make %s designs of the home screen in this palette, each a different idea: call propose_design %s times.", n, n)
	}
	return fmt.Sprintf("I choose the palette %s (%s).\n"+
		"Colours: background %s, surface %s, text %s, muted %s, primary %s, accent %s.\n"+
		"Fonts: %s for headings, %s for body text.\n%s",
		p.Name, strings.TrimSuffix(p.Mood, "."), c.Background, c.Surface, c.Text, c.Muted, c.Primary, c.Accent,
		p.Fonts.Heading, p.Fonts.Body, logos+ask)
}

// numberWords is a small number in words: "two", "three".
func numberWords(n int) string {
	if words := []string{"no", "one", "two", "three", "four", "five", "six"}; n >= 0 && n < len(words) {
		return words[n]
	}
	return strconv.Itoa(n)
}

// cardOf is the project's card of kind at id, with the transcript it was read
// from, or why the request naming it is refused.
func (s *Server) cardOf(ctx context.Context, projectID string, id int64, kind store.MessageKind, words string) (store.Message, []store.Message, *refusal, error) {
	notFound := refused(http.StatusNotFound, "card_not_found", "This project has no such %s card.", words)
	if id <= 0 {
		return store.Message{}, nil, notFound, nil
	}
	card, err := s.store.MessageByID(ctx, projectID, id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return store.Message{}, nil, notFound, nil
	case err != nil:
		return store.Message{}, nil, nil, err
	case card.Kind != kind || card.Role != store.RoleAssistant:
		return store.Message{}, nil, notFound, nil
	}
	if kind != store.KindQuestions {
		return card, nil, nil, nil
	}
	msgs, err := s.store.Messages(ctx, projectID, MaxTranscript)
	if err != nil {
		return store.Message{}, nil, nil, err
	}
	return card, msgs, nil, nil
}

// cardKinds are the planner's cards, which an answer streams as they are kept.
var cardKinds = map[store.MessageKind]bool{store.KindQuestions: true, store.KindPalettes: true, store.KindDesign: true}

// isCardTool says a planner's tool keeps a card.
func isCardTool(tool string) bool {
	for _, name := range []string{"ask_questions", "propose_palettes", "propose_design"} {
		if strings.HasSuffix(tool, name) {
			return true
		}
	}
	return false
}

// cardStream sends the customer the cards the planner keeps while it answers,
// each once, as card events: on the planner's next event after a card tool,
// every so often while one may be kept, and at the answer's end.
type cardStream struct {
	s         *Server
	out       *stream
	projectID string
	since     int64 // the customer's message: the cards are those after it

	mu   sync.Mutex
	sent map[int64]bool
	// watching says a card tool was called, so a card may be kept now.
	watching bool
	pending  bool
}

func (s *Server) newCardStream(out *stream, projectID string, since int64) *cardStream {
	return &cardStream{s: s, out: out, projectID: projectID, since: since, sent: map[int64]bool{}}
}

// onEvent is the planner's event, before it is sent on: a card kept since a
// card tool was called is sent first (the tool has returned by the event
// after it), and after a card tool the cards are looked for from then on.
func (c *cardStream) onEvent(ctx context.Context, e string, tool string) {
	c.mu.Lock()
	pending := c.pending
	c.pending = false
	if e == "tool" && isCardTool(tool) {
		c.watching, c.pending = true, true
	}
	c.mu.Unlock()
	if pending {
		c.send(ctx)
	}
}

// poll looks for cards every so often once a card tool was called, until
// stop: a card is shown as it is kept, not when the planner next says
// something.
func (c *cardStream) poll(ctx context.Context, every time.Duration) (stop func()) {
	done := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-t.C:
				c.mu.Lock()
				watching := c.watching
				c.mu.Unlock()
				if watching {
					c.send(ctx)
				}
			}
		}
	}()
	var once sync.Once
	return func() { once.Do(func() { close(done); <-finished }) }
}

// send sends every card kept since the customer's message that has not been
// sent, oldest first; a design without its HTML, as every read gives it.
func (c *cardStream) send(ctx context.Context) {
	c.mu.Lock()
	defer c.mu.Unlock()
	msgs, err := c.s.store.Messages(ctx, c.projectID, 100)
	if err != nil {
		c.s.log.Warn("the planner's cards could not be read", "project", c.projectID, "error", err.Error())
		return
	}
	for _, m := range msgs {
		if m.ID <= c.since || c.sent[m.ID] || m.Role != store.RoleAssistant || !cardKinds[m.Kind] {
			continue
		}
		c.sent[m.ID] = true
		c.out.send("card", map[string]any{"message": m})
	}
}

// handleDesign is a design card's page, for the web app's frame: served under
// a policy that runs nothing and loads nothing but its fonts and photos.
func (s *Server) handleDesign(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("messageId"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusNotFound, "design_not_found", "This project has no such design.")
		return
	}
	page, err := s.store.DesignHTML(r.Context(), projectOf(r).ID, id)
	if errors.Is(err, store.ErrNotFound) || (err == nil && page == "") {
		writeError(w, http.StatusNotFound, "design_not_found", "This project has no such design.")
		return
	}
	if err != nil {
		s.failed(w, "a design could not be read", err)
		return
	}
	writeDesignPage(w, r, page)
}

// writeDesignPage answers a design's page: under a policy that runs nothing
// and loads nothing but its fonts and photos, framed by RAK's own page alone.
func writeDesignPage(w http.ResponseWriter, r *http.Request, page string) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", DesignCSP)
	h.Set("X-Frame-Options", "SAMEORIGIN")
	h.Set("Cache-Control", "private, max-age=3600")
	h.Set("Content-Length", strconv.Itoa(len(page)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write([]byte(page))
	}
}

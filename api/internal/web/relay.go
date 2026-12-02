package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/og-inframan/rak/api/internal/auth"
	"github.com/og-inframan/rak/api/internal/planner"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// MaxMessage is the longest a customer's message may be, in characters: room
// for a whole spec pasted in (a 20,000-character one is about 5,000 tokens,
// read from the model's cache after its first turn). The planners take a
// message of the seed below and this (inframan.yaml, message_chars).
const MaxMessage = 20000

// A conversation started again after the planner lost one is seeded with the
// newest messages of the transcript, as many as fit.
const (
	SeedMessages = 20
	SeedChars    = 6000
	SeedHeader   = "Earlier in this conversation (it ended):"
	// seedLine is the longest one message of the seed may be.
	seedLine = 1500
)

// handlePostMessage takes a customer's message to the planner and streams the
// answer as server-sent events: message (the customer's, kept), text and tool
// as the planner answers, spec, change and card for what it proposed
// meanwhile, credits (the balance once the answer is charged) and done (its
// answer, kept) or error.
//
// A message is refused before the planner is asked while RAK's cap on Free
// work is reached, for a Free account (503 rak_busy), and while the account
// has no credits left (402 out_of_credits; docs/plans/plans-and-credits.md).
//
// A message is one of: text, the customer's words; answers, their answers to
// a questions card, kept as an answers reply whose words RAK writes; choose,
// their choice of a palette of a palettes card, which sets the spec's
// palette, starts the app's background build (a build event where it is made
// now), and is kept as a choice reply giving the planner the palette in full;
// or reference, a GitHub repository of an app whose features they want
// adapted (a private one with the read-only token they made for it), which RAK reads before the planner is asked (a refusal of it
// answered before the stream) and keeps, with a reference message whose
// words RAK writes (references.go). A text may carry images the customer
// uploaded for it (images, by their IDs; chat_images.go), and be empty where
// it carries some.
func (s *Server) handlePostMessage(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	pr := projectOf(r)
	var body struct {
		Text      *string        `json:"text"`
		Answers   *answersBody   `json:"answers"`
		Choose    *chooseBody    `json:"choose"`
		Reference *referenceBody `json:"reference"`
		Images    imagesBody     `json:"images"`
	}
	// An upload of an app's code (references_upload.go) is a form, read
	// while a slot is held: the zip is in memory until it is read, then let
	// go.
	var upload *referenceAsked
	release := func() {}
	if isUpload(r) {
		slot, ok := s.takeUploadSlot()
		if !ok {
			uploadBusy(w)
			return
		}
		release = slot
		defer slot()
		a, why := readUploadForm(w, r)
		if why != nil {
			why.write(w)
			return
		}
		upload = &a
	} else if !readJSON(w, r, &body) {
		return
	}
	acct, err := s.accountOf(r.Context(), pr.UserID)
	if err != nil {
		s.failed(w, "the customer's plan could not be read", err)
		return
	}
	given := 0
	for _, set := range []bool{body.Text != nil, body.Answers != nil, body.Choose != nil, body.Reference != nil, upload != nil} {
		if set {
			given++
		}
	}
	if given > 1 {
		writeError(w, http.StatusBadRequest, "invalid_message", "A message is one of text, answers, choose or reference, not several.")
		return
	}
	if len(body.Images) > 0 && given == 1 && body.Text == nil {
		writeError(w, http.StatusBadRequest, "invalid_message", "Images are sent with the customer's words, not with a card's reply.")
		return
	}
	if why := checkImages(body.Images); why != nil {
		why.write(w)
		return
	}
	var msg store.Message
	var spec store.Spec
	var asked *referenceAsked
	switch {
	case upload != nil:
		// Read once the account may send it, as a repository is.
		asked = upload
		msg = store.Message{ProjectID: pr.ID, Role: store.RoleUser, Kind: store.KindReference}
	case body.Reference != nil:
		a, why := s.checkReference(*body.Reference)
		if why != nil {
			why.write(w)
			return
		}
		// Read once the account may send it: GitHub is asked nothing for a
		// message refused.
		asked = &a
		msg = store.Message{ProjectID: pr.ID, Role: store.RoleUser, Kind: store.KindReference}
	case body.Answers != nil:
		m, why, err := s.answersReply(r.Context(), pr, *body.Answers)
		if s.cardRefused(w, why, err) {
			return
		}
		msg = m
	case body.Choose != nil:
		m, sp, why, err := s.choiceReply(r.Context(), pr, *body.Choose, acct.Plan.Designs)
		if s.cardRefused(w, why, err) {
			return
		}
		msg, spec = m, sp
	default:
		text := ""
		if body.Text != nil {
			text = strings.TrimSpace(*body.Text)
		}
		switch {
		case !utf8.ValidString(text) || (text == "" && len(body.Images) == 0):
			writeError(w, http.StatusBadRequest, "empty_message", "A message needs some text.")
			return
		case utf8.RuneCountInString(text) > MaxMessage:
			writeError(w, http.StatusBadRequest, "message_too_long",
				fmt.Sprintf("A message can be %s characters at most. Send a longer one in two parts.", thousands(MaxMessage)))
			return
		}
		msg = store.Message{ProjectID: pr.ID, Role: store.RoleUser, Text: text}
	}
	// Its answers go where it was sent: a retry's too (retry.go).
	msg.ViaWhatsApp = servedOnWhatsApp(r.Context())
	if s.refuseWork(r.Context(), w, acct, plans.MinToChat) {
		return
	}
	// While the planner answers the last message again, a new one waits.
	if s.refuseWhileRetrying(r.Context(), w, pr) {
		return
	}
	ok, wait, err := s.limit.allow(r.Context(), u.ID)
	if err != nil {
		s.failed(w, "the customer's messages could not be counted", err)
		return
	}
	if !ok {
		w.Header().Set("Retry-After", strconv.Itoa(int((wait+time.Second-1)/time.Second)))
		writeError(w, http.StatusTooManyRequests, "rate_limited",
			fmt.Sprintf("You have sent %d messages in the last hour. Try again in %s.", s.cfg.MessagesPerHour, minutesWords(wait)))
		return
	}

	// A palette chosen is the spec's before the choice is kept, and the app's
	// home is begun while the customer picks a design.
	// A live app's palette is its open redesign's instead (redesign.go).
	var prewarmed *store.Build
	if msg.Kind == store.KindChoice && isLive(pr) {
		if why, err := s.chooseRedesignPalette(r.Context(), pr, choiceOf(msg).Palette); s.cardRefused(w, why, err) {
			return
		}
	} else if msg.Kind == store.KindChoice {
		var choice store.ChoiceCard
		_ = json.Unmarshal(msg.Data, &choice)
		if _, err := s.store.ChooseSpecPalette(r.Context(), spec.ID, choice.Palette); err != nil {
			if errors.Is(err, store.ErrConflict) {
				notCurrentPalettes().write(w)
				return
			}
			s.failed(w, "a palette could not be chosen", err)
			return
		}
		b, made, err := s.store.PrewarmBuild(r.Context(), pr.ID)
		switch {
		case err != nil:
			// The build at Build with this design is queued then instead.
			s.log.Warn("the background build could not be started", "project", pr.ID, "error", err.Error())
		case made:
			prewarmed = &b
			s.log.Info("background build queued", "project", pr.ID, "build", b.ID)
		}
	}
	if asked != nil {
		ref, m, why, wait, err := s.readReference(r.Context(), pr, *asked)
		// The zip is read: it is let go, and its slot given back, before the
		// planner answers.
		asked.upload = nil
		if upload != nil {
			upload.upload = nil
		}
		release()
		switch {
		case err != nil:
			s.failed(w, "a repository could not be read", err)
			return
		case why != nil:
			writeReferenceRefusal(w, why, wait)
			return
		}
		if ref, msg, err = s.store.AttachReference(r.Context(), ref, m); err != nil {
			s.failed(w, "a repository could not be kept", err)
			return
		}
		s.log.Info("a repository attached", "project", pr.ID, "reference", ref.ID, "source", ref.Source, "repo", ref.Repo, "commit", ref.Commit,
			"stage", ref.Stage, "private", ref.Private, "digest_chars", utf8.RuneCountInString(ref.Digest), "digest_cut", ref.DigestCut)
	} else if len(body.Images) > 0 {
		if msg, err = s.store.AddMessageWithImages(r.Context(), msg, body.Images); err != nil {
			if errors.Is(err, store.ErrConflict) {
				imagesGone().write(w)
				return
			}
			s.failed(w, "a message could not be kept", err)
			return
		}
	} else if msg, err = s.store.AddMessage(r.Context(), msg); err != nil {
		s.failed(w, "a message could not be kept", err)
		return
	}

	out := openStream(w)
	out.send("message", map[string]any{"message": msg})
	if prewarmed != nil {
		out.send("build", map[string]any{"build": *prewarmed})
	}
	// The answer is the planner's whether or not the customer stays to read
	// it: a closed tab does not end it, and its end is kept.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), s.cfg.AnswerTimeout)
	defer cancel()
	stop := out.keepAlive(s.cfg.Heartbeat)
	defer stop()
	s.relay(ctx, out, pr, msg, acct.Plan)
}

// cardRefused answers a reply to a card that is refused, or that could not
// be read.
func (s *Server) cardRefused(w http.ResponseWriter, why *refusal, err error) bool {
	switch {
	case err != nil:
		s.failed(w, "a card could not be read", err)
		return true
	case why != nil:
		why.write(w)
		return true
	}
	return false
}

func minutesWords(d time.Duration) string {
	m := int((d + time.Minute - 1) / time.Minute)
	if m <= 1 {
		return "a minute"
	}
	return fmt.Sprintf("%d minutes", m)
}

// answer is what the planner said of one message.
type answer struct {
	text     strings.Builder
	relayed  bool // a text or tool event was sent on
	done     bool
	cost     int64
	errCode  string
	errWords string
}

// relay sends the message to the project's conversation, and the answer on,
// charged to the project's owner as its done arrives. The conversation is
// with the planner of the owner's plan (plannerOf), or with the designer for
// a design turn (designPlanner): one with another planner (the plan changed
// since it began, or the turn before was a design's) is ended, and a fresh
// one with this turn's told in short what was said.
func (s *Server) relay(ctx context.Context, out *stream, pr store.Project, msg store.Message, plan plans.Plan) {
	s.relayTurn(ctx, out, pr, msg, plan, turnOpts{})
}

// turnOpts is how a turn is relayed other than as a customer's new message.
type turnOpts struct {
	// retry is the retry the turn is (retry.go): the message is the
	// customer's last, asked again in a conversation of its own, and its
	// charge is its own.
	retry *store.ChatRetry
	// free is an answer RAK pays for (an admin's retry): nothing is
	// charged to the customer.
	free bool
}

// turnEnd is what came of a turn: the planner's answer kept (its ID, 0 for
// none) and what it cost.
type turnEnd struct {
	replyID int64
	cost    int64
}

// relayTurn is relay, as o says. A retry's conversation is always a fresh
// one, told in short what was said before the message (Seed, which reads
// the transcript without the answer replaced), then the message: the planner
// sees the customer's message once, and never the answer it replaces.
func (s *Server) relayTurn(ctx context.Context, out *stream, pr store.Project, msg store.Message, plan plans.Plan, o turnOpts) turnEnd {
	props := s.proposalsNow(ctx, pr.ID)
	pl, which := s.plannerOf(plan)
	// liteDesign is a light plan's design turn sent to a planner of the full
	// agents, which RAK pays for above LiteDesignChargeMicros.
	liteDesign := false
	if pl2, which2, ok := s.designPlanner(msg, which); ok {
		liteDesign = which == store.PlannerLite
		s.log.Info("a design turn goes to the planner of designs", "project", pr.ID, "plan", plan.ID,
			"was", which, "now", which2)
		pl, which = pl2, which2
	}
	conv, fresh, err := s.conversation(ctx, pr.ID, pl, which)
	if err != nil {
		s.answerFailed(ctx, out, pr.ID, "planner_unavailable", "The planner could not be reached. Try again in a moment.", err)
		return turnEnd{}
	}
	switch {
	case fresh:
	case o.retry != nil:
		// A retry's conversation is its own (relayTurn).
		s.log.Info("a retry starts a fresh conversation", "project", pr.ID, "conversation", conv.ID, "retry", o.retry.ID)
		if err := s.store.EndConversation(ctx, conv.ID); err != nil {
			s.log.Warn("a conversation could not be ended", "conversation", conv.ID, "error", err.Error())
		}
		if conv, err = s.newConversation(ctx, pr.ID, pl, which); err != nil {
			s.answerFailed(ctx, out, pr.ID, "planner_unavailable", "The planner could not be reached. Try again in a moment.", err)
			return turnEnd{}
		}
		fresh = true
	case plannerOfConversation(conv) != which:
		// The plan's planner is not the one the conversation is with: the
		// other cannot carry it on, so a fresh one is told what was said.
		s.log.Info("the plan's planner is another; starting a fresh conversation", "project", pr.ID,
			"conversation", conv.ID, "was", plannerOfConversation(conv), "now", which)
		if err := s.store.EndConversation(ctx, conv.ID); err != nil {
			s.log.Warn("a conversation could not be ended", "conversation", conv.ID, "error", err.Error())
		}
		if conv, err = s.newConversation(ctx, pr.ID, pl, which); err != nil {
			s.answerFailed(ctx, out, pr.ID, "planner_unavailable", "The planner could not be reached. Try again in a moment.", err)
			return turnEnd{}
		}
		fresh = true
	case s.plannerQuiet(ctx, pr.ID, msg.ID):
		// After a pause the old conversation would be cached again whole:
		// another, told in short what was said, costs a fraction of it.
		s.log.Info("the planner was quiet; starting a fresh conversation", "project", pr.ID, "conversation", conv.ID)
		if err := s.store.EndConversation(ctx, conv.ID); err != nil {
			s.log.Warn("a conversation could not be ended", "conversation", conv.ID, "error", err.Error())
		}
		if conv, err = s.newConversation(ctx, pr.ID, pl, which); err != nil {
			s.answerFailed(ctx, out, pr.ID, "planner_unavailable", "The planner could not be reached. Try again in a moment.", err)
			return turnEnd{}
		}
		fresh = true
	}
	// The customer's words, and the images they carry by their IDs.
	asked := promptOf(msg, which)
	prompt, seeded := asked, false
	if fresh {
		prompt, seeded = s.seeded(ctx, pr.ID, msg, asked)
	}

	cards := s.newCardStream(out, pr.ID, msg.ID)
	stopCards := cards.poll(ctx, s.cfg.CardPoll)
	defer stopCards()
	var a *answer
	restarted := false
	for {
		a = &answer{}
		err = pl.Send(ctx, conv.ID, prompt, func(e planner.Event) {
			// A card kept since the last event is sent before this one.
			cards.onEvent(ctx, e.Kind, e.Tool)
			s.onEvent(ctx, out, pr.ID, a, props, e)
		})
		if a.relayed {
			break
		}
		if !restarted && lostConversation(err, a) {
			// The planner no longer has the conversation (released again, idle,
			// or full): another, told what was said.
			restarted = true
			s.log.Info("the planner's conversation is gone; starting another", "project", pr.ID, "conversation", conv.ID)
			if err := s.store.EndConversation(ctx, conv.ID); err != nil {
				s.log.Warn("a conversation could not be ended", "conversation", conv.ID, "error", err.Error())
			}
			if conv, err = s.newConversation(ctx, pr.ID, pl, which); err != nil {
				s.answerFailed(ctx, out, pr.ID, "planner_unavailable", "The planner could not be reached. Try again in a moment.", err)
				return turnEnd{}
			}
			prompt, seeded = s.seeded(ctx, pr.ID, msg, asked)
			continue
		}
		if seeded && (refusalCode(err) == "message_too_long" || a.errCode == "message_too_long") {
			// The planner takes no message as long as the history and the
			// message together: the message alone.
			s.log.Warn("the planner refused a seeded message as too long; sending it alone", "project", pr.ID)
			prompt, seeded = asked, false
			continue
		}
		break
	}

	s.sendProposals(ctx, out, pr.ID, props)
	stopCards()
	cards.send(ctx)
	switch {
	case a.done:
		// The turn is the owner's to pay for whether or not its words are
		// kept.
		charged := a.cost
		if liteDesign && charged > LiteDesignChargeMicros {
			// RAK pays for a light plan's design above what the light
			// planner's would have cost the customer. A Pro customer pays
			// what the designer's turn cost.
			s.log.Info("RAK pays for a light plan's design", "project", pr.ID, "cost_micros", a.cost,
				"charged_micros", LiteDesignChargeMicros)
			charged = LiteDesignChargeMicros
		}
		var retryID int64
		if o.retry != nil {
			retryID = o.retry.ID
		}
		if o.free {
			s.log.Info("RAK pays for the answer", "project", pr.ID, "retry", retryID, "cost_micros", a.cost)
		} else {
			s.chargeTurn(ctx, out, pr, conv.ID, msg.ID, retryID, charged)
		}
		saved, err := s.store.AddMessage(ctx, store.Message{ProjectID: pr.ID, Role: store.RoleAssistant, Text: a.text.String()})
		if err != nil {
			s.log.Error("the planner's answer could not be kept", "project", pr.ID, "error", err.Error())
			out.send("error", map[string]string{"code": "internal", "message": "The planner's answer could not be kept. Ask again in a moment."})
			return turnEnd{cost: a.cost}
		}
		s.log.Info("the planner answered", "project", pr.ID, "conversation", conv.ID, "planner", which, "cost_micros", a.cost,
			"retry", retryID)
		out.send("done", map[string]any{"message": saved})
		return turnEnd{replyID: saved.ID, cost: a.cost}
	case a.errCode != "":
		s.answerFailed(ctx, out, pr.ID, a.errCode, a.errWords, nil)
	case err != nil:
		code, words := plannerRefusal(err)
		s.answerFailed(ctx, out, pr.ID, code, words, err)
	default:
		s.answerFailed(ctx, out, pr.ID, "planner_unavailable", "The planner's answer ended before it was done. Ask again.", nil)
	}
	return turnEnd{cost: a.cost}
}

// lostConversation is a conversation the planner no longer has, or one that
// has had all its messages.
func lostConversation(err error, a *answer) bool {
	if errors.Is(err, planner.ErrConversationNotFound) {
		return true
	}
	switch refusalCode(err) {
	case planner.CodeConversationNotFound, planner.CodeConversationFull:
		return true
	}
	return a.errCode == planner.CodeConversationNotFound || a.errCode == planner.CodeConversationFull
}

func refusalCode(err error) string {
	var api *planner.APIError
	if errors.As(err, &api) {
		return api.Code
	}
	return ""
}

// plannerRefusal is the code and sentence the customer is shown for a
// planner that refused or could not be reached.
func plannerRefusal(err error) (string, string) {
	var api *planner.APIError
	if errors.As(err, &api) {
		code, words := api.Code, api.Message
		if code == "" {
			code = "planner_unavailable"
		}
		if words == "" || api.Code == "" {
			words = "The planner could not answer. Try again in a moment."
		}
		return code, words
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "answer_timeout", "The planner took too long to answer. Ask again."
	}
	return "planner_unavailable", "The planner could not be reached. Try again in a moment."
}

func (s *Server) onEvent(ctx context.Context, out *stream, projectID string, a *answer, props *proposals, e planner.Event) {
	// The planner went on after proposing: what it proposed is in the store.
	if props.pending {
		props.pending = false
		s.sendProposals(ctx, out, projectID, props)
	}
	switch e.Kind {
	case "text":
		a.relayed = true
		if a.text.Len() < 1<<20 {
			a.text.WriteString(e.Delta)
		}
		out.send("text", map[string]string{"delta": e.Delta})
	case "tool":
		a.relayed = true
		out.send("tool", map[string]string{"tool": e.Tool, "summary": e.Summary})
		step := e.Summary
		if step == "" {
			step = e.Tool
		}
		if _, err := s.store.AddMessage(ctx, store.Message{ProjectID: projectID, Role: store.RoleTool, Text: step}); err != nil {
			s.log.Warn("a planner's step could not be kept", "project", projectID, "error", err.Error())
		}
		if strings.HasSuffix(e.Tool, "propose_spec") || strings.HasSuffix(e.Tool, "propose_change") {
			props.pending = true
		}
	case "done":
		a.done, a.cost = true, e.CostMicros
	case "error":
		a.errCode, a.errWords = e.Code, e.Message
		if a.errCode == "" {
			a.errCode = "planner_failed"
		}
		if a.errWords == "" {
			a.errWords = "The planner could not answer. Try again in a moment."
		}
	}
}

// PlannerFailedNote begins RAK's note in the transcript that the planner
// could not answer a message: the end of its turn, as its answer would be
// (retry.go).
const PlannerFailedNote = "The planner could not answer: "

// answerFailed tells the customer why there is no answer, and keeps it in
// the transcript.
func (s *Server) answerFailed(ctx context.Context, out *stream, projectID, code, words string, err error) {
	if err != nil {
		s.log.Warn("the planner did not answer", "project", projectID, "code", code, "error", err.Error())
	} else {
		s.log.Info("the planner did not answer", "project", projectID, "code", code)
	}
	s.note(ctx, projectID, PlannerFailedNote+words)
	out.send("error", map[string]string{"code": code, "message": words})
}

// conversation is the project's current conversation, or a new one with pl,
// which is the planner which; fresh says it is new.
func (s *Server) conversation(ctx context.Context, projectID string, pl planner.Client, which string) (store.Conversation, bool, error) {
	c, err := s.store.CurrentConversation(ctx, projectID)
	if err == nil {
		return c, false, nil
	}
	if !errors.Is(err, store.ErrNotFound) {
		return store.Conversation{}, false, err
	}
	c, err = s.newConversation(ctx, projectID, pl, which)
	return c, true, err
}

// plannerOf is the planner a plan's projects are planned by, and which it is
// (store.PlannerFull or store.PlannerLite): the light one for a plan with the
// light agents, where RAK has one (Config.LitePlanner), else the full one.
func (s *Server) plannerOf(plan plans.Plan) (planner.Client, string) {
	if plan.Agents == plans.AgentsLite && s.cfg.LitePlanner != nil {
		return s.cfg.LitePlanner, store.PlannerLite
	}
	return s.planner, store.PlannerFull
}

// LiteDesignChargeMicros is the most a light plan's customer is charged for
// a design turn the designer or the full planner answers ($0.03, about what
// the light planner's design turn cost): RAK pays the rest.
const LiteDesignChargeMicros int64 = 30_000

// designPlanner is the planner of a design turn, the customer's choice of a
// palette, and which it is, where it is not the plan's own planner (which):
// the designer (Config.Designer, Opus, which RAK keeps for UI design) on a
// plan with the full agents; and on a light plan, where RAK sends its design
// turn on (Config.FullDesignsForLite), the designer, or the full planner
// where RAK has no designer. Its conversation is started fresh and told in
// short what was said, and the next message goes back to the plan's planner
// the same way. ok is false for every other turn, and for a design turn the
// plan's planner keeps.
func (s *Server) designPlanner(msg store.Message, which string) (planner.Client, string, bool) {
	if msg.Kind != store.KindChoice {
		return nil, "", false
	}
	switch {
	case which == store.PlannerLite && !s.cfg.FullDesignsForLite:
		return nil, "", false
	case s.cfg.Designer != nil:
		return s.cfg.Designer, store.PlannerDesign, true
	case which == store.PlannerLite:
		return s.planner, store.PlannerFull, true
	}
	return nil, "", false
}

// plannerOfConversation is which planner a conversation is with; one from
// before plans says none, and is the full one's.
func plannerOfConversation(c store.Conversation) string {
	if c.Planner == "" {
		return store.PlannerFull
	}
	return c.Planner
}

// chargeTurn charges the planner's answer to the project's owner, once a
// conversation and message (and retry, for a retry's: retryID, 0 for none),
// at what its done said it cost, and sends the customer the balance it
// leaves. A turn that cost nothing is not charged; one that cannot be
// charged now is logged, the answer going on.
func (s *Server) chargeTurn(ctx context.Context, out *stream, pr store.Project, conversationID string, messageID, retryID int64, costMicros int64) {
	milli := s.cfg.Rates.MilliOfMicros(costMicros)
	if milli <= 0 {
		return
	}
	now := s.cfg.Now()
	ref := fmt.Sprintf("%s/%d", conversationID, messageID)
	if retryID > 0 {
		ref += fmt.Sprintf("/retry-%d", retryID)
	}
	_, _, err := s.store.Charge(ctx, store.CreditEntry{
		UserID: pr.UserID, ProjectID: pr.ID, Milli: milli, Ref: store.RefPlannerTurn,
		RefID: ref, Note: "Planning chat",
	}, now)
	if err != nil {
		s.log.Error("the planner's turn could not be charged", "project", pr.ID, "conversation", conversationID,
			"cost_micros", costMicros, "error", err.Error())
		return
	}
	p, err := s.store.CurrentPeriod(ctx, pr.UserID, now)
	if err != nil {
		s.log.Warn("the balance could not be read after a charge", "project", pr.ID, "error", err.Error())
		return
	}
	out.send("credits", map[string]any{
		"balance": plans.CreditsFloat(p.BalanceMilli()), "balance_words": plans.Credits(p.BalanceMilli()),
	})
}

// plannerQuiet says the planner has said nothing in the project, before
// message before, for FreshAfter or longer: its last word (an answer or a
// step it took) is that old. A transcript that cannot be read keeps the
// conversation.
func (s *Server) plannerQuiet(ctx context.Context, projectID string, before int64) bool {
	msgs, err := s.store.Messages(ctx, projectID, 40)
	if err != nil {
		return false
	}
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		if m.ID >= before || (m.Role != store.RoleAssistant && m.Role != store.RoleTool) {
			continue
		}
		return s.cfg.Now().Sub(m.CreatedAt) >= s.cfg.FreshAfter
	}
	return false
}

// newConversation is a new conversation of the project's with pl, recorded
// as with which: the store makes it the full planner's, and one with the
// light planner is recorded so. A record that cannot be written is logged:
// the conversation goes on, and the next message finds it the other
// planner's and starts a fresh one.
func (s *Server) newConversation(ctx context.Context, projectID string, pl planner.Client, which string) (store.Conversation, error) {
	id, err := pl.NewConversation(ctx)
	if err != nil {
		return store.Conversation{}, err
	}
	c, err := s.store.AddConversation(ctx, projectID, id)
	if err != nil {
		return store.Conversation{}, err
	}
	if plannerOfConversation(c) != which {
		if err := s.store.SetConversationPlanner(ctx, c.ID, which); err != nil {
			s.log.Error("which planner a conversation is with could not be recorded", "conversation", c.ID,
				"planner", which, "error", err.Error())
			return c, nil
		}
	}
	c.Planner = which
	return c, nil
}

// seeded is the message as a new conversation is sent it (asked, its words
// and its images: promptOf): after what was said before it, where anything
// was.
func (s *Server) seeded(ctx context.Context, projectID string, msg store.Message, asked string) (string, bool) {
	msgs, err := s.store.Messages(ctx, projectID, 200)
	if err != nil {
		s.log.Warn("the transcript could not be read to seed a conversation", "project", projectID, "error", err.Error())
		return asked, false
	}
	seed := Seed(msgs, msg.ID)
	if seed == "" {
		return asked, false
	}
	return seed + "\n\n" + asked, true
}

// Seed is what a conversation started again is told of the one before: the
// customer's and the planner's newest messages before message before (and
// RAK's notices, said as RAK's), at
// most SeedMessages of them and SeedChars characters in all, the oldest left
// out first and a long one cut. Nothing was said, it is "".
func Seed(msgs []store.Message, before int64) string {
	var lines []string
	for _, m := range msgs {
		if before > 0 && m.ID >= before {
			continue
		}
		// The images a message carried are named in it (chat_images.go).
		text := seedText(m)
		if text == "" {
			continue
		}
		switch {
		case m.Kind == store.KindNotice:
			// RAK's own word to the customer, never theirs or the planner's.
			lines = append(lines, "RAK told the customer: "+cut(text, seedLine))
		case m.Role == store.RoleUser:
			lines = append(lines, "Customer: "+cut(text, seedLine))
		case m.Role == store.RoleAssistant:
			lines = append(lines, "Planner: "+cut(text, seedLine))
		}
	}
	if len(lines) > SeedMessages {
		lines = lines[len(lines)-SeedMessages:]
	}
	budget := SeedChars - utf8.RuneCountInString(SeedHeader)
	first := len(lines)
	for i := len(lines) - 1; i >= 0; i-- {
		n := utf8.RuneCountInString(lines[i]) + 2 // and the blank line before it
		if n > budget {
			break
		}
		budget -= n
		first = i
	}
	lines = lines[first:]
	if len(lines) == 0 {
		return ""
	}
	return SeedHeader + "\n\n" + strings.Join(lines, "\n\n")
}

func cut(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return string(r[:max-1]) + "…"
}

// proposals is the project's newest spec and change request as the customer
// has been shown them: one proposed while the planner answers is new.
type proposals struct {
	specID, changeID string
	// pending says the planner proposed something whose result is not read
	// yet.
	pending bool
}

func (s *Server) proposalsNow(ctx context.Context, projectID string) *proposals {
	p := &proposals{}
	if spec, err := s.store.LatestSpec(ctx, projectID); err == nil {
		p.specID = spec.ID
	}
	if change, err := s.store.LatestChange(ctx, projectID); err == nil {
		p.changeID = change.ID
	}
	return p
}

// sendProposals sends a spec or change the planner proposed since they were
// last read, the newest by when it was made.
func (s *Server) sendProposals(ctx context.Context, out *stream, projectID string, p *proposals) {
	if spec, err := s.store.LatestSpec(ctx, projectID); err == nil && spec.ID != p.specID {
		p.specID = spec.ID
		if spec.Status == store.SpecProposed {
			out.send("spec", map[string]any{"spec": spec})
		}
	}
	if change, err := s.store.LatestChange(ctx, projectID); err == nil && change.ID != p.changeID {
		p.changeID = change.ID
		if change.Status == store.ChangeProposed {
			agents := plans.AgentsLite
			if pr, err := s.store.Project(ctx, projectID); err == nil {
				agents = s.agentsOf(ctx, pr)
			}
			out.send("change", map[string]any{"change": changeView(change, agents)})
		}
	}
}

// stream writes server-sent events to the customer, each flushed as it is
// written. A customer who is gone is written to no more.
type stream struct {
	mu   sync.Mutex
	w    http.ResponseWriter
	rc   *http.ResponseController
	lost bool
	// keep says every event sent is kept (kept), written or not: a retry's,
	// for the channel its message came by (retry.go).
	keep bool
	kept []AnswerEvent
}

func openStream(w http.ResponseWriter) *stream {
	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-cache, no-transform")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	s := &stream{w: w, rc: http.NewResponseController(w)}
	s.write(": open\n\n")
	return s
}

func (s *stream) send(event string, data any) {
	encoded, err := json.Marshal(data)
	if err != nil {
		return
	}
	s.mu.Lock()
	if s.keep {
		s.kept = append(s.kept, AnswerEvent{Name: event, Data: encoded})
	}
	s.mu.Unlock()
	s.write("event: " + event + "\ndata: " + string(encoded) + "\n\n")
}

// keepEvents keeps every event sent from now on.
func (s *stream) keepEvents() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keep = true
}

// keptEvents is the events kept.
func (s *stream) keptEvents() []AnswerEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]AnswerEvent(nil), s.kept...)
}

func (s *stream) write(frame string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lost {
		return
	}
	_ = s.rc.SetWriteDeadline(time.Now().Add(10 * time.Second))
	_, err := io.WriteString(s.w, frame)
	if err == nil {
		err = s.rc.Flush()
	}
	if err != nil {
		s.lost = true
	}
}

// close ends the stream: nothing is written to the customer after it. The
// handler that opened the stream closes it before it returns, since writing
// to a response, or flushing it, once its handler has returned panics, and
// the panic of a goroutine of its own ends the process.
func (s *stream) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lost = true
}

// keepAlive writes a comment every so often until stop is called. stop
// waits for the writer to have stopped and closes the stream, so a tick
// that was under way when the handler returned writes nothing after it.
func (s *stream) keepAlive(every time.Duration) (stop func()) {
	done := make(chan struct{})
	exited := make(chan struct{})
	var once sync.Once
	go func() {
		defer close(exited)
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				s.write(": keep-alive\n\n")
			}
		}
	}()
	return func() {
		once.Do(func() {
			close(done)
			<-exited
			s.close()
		})
	}
}

// thousands is n with a comma between its thousands: 20,000.
func thousands(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

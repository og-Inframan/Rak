package whatsapp

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/og-inframan/rak/api/internal/store"
)

// A retry (the web API's retry.go) asks the planner again for its answer to
// the person's last message: from RAK's web app, or by RAK's staff on their
// behalf. Where that message was sent here, the new answer is told here as
// any answer of the planner's is (answer): the planner's words, the plan in
// short, each card as buttons or a list. The answer it replaced was told here
// already; its cards' buttons are refused from then on (the web API answers
// them not found, or not current), so the new answer's are the ones that
// work. Outside WhatsApp's 24-hour window RAK may send nothing but a
// template, so the answer is on the web app alone.

// RetriedIntro is what comes before a retry's answer, so the person knows
// why the planner answers again.
const RetriedIntro = "The planner answered your last message again:"

// TellAnswer tells the person the planner's answer to the message they sent
// here, given elsewhere (web.AnswerTeller): replay gives its events as the
// web API's stream sent them. An answer that did not end (an error) is not
// told: the person did not ask for it here.
func (b *Bot) TellAnswer(ctx context.Context, userID, projectID string, replay func(on func(name string, data json.RawMessage))) {
	if !b.On() || !b.Ready() || b.web == nil {
		return
	}
	t := &turn{}
	replay(func(name string, data json.RawMessage) { t.on(event{Name: name, Data: data}) })
	if t.done == nil {
		return
	}
	n, err := b.st.WhatsAppOf(ctx, userID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		b.log.Info("whatsapp: a retry's answer is not told: the account has no number", "user", userID, "project", projectID)
		return
	case err != nil:
		b.log.Warn("whatsapp: a retry's answer's number could not be read", "user", userID, "error", err.Error())
		return
	}
	if n.LastInboundAt == nil || b.cfg.Now().Sub(*n.LastInboundAt) >= Window {
		b.log.Info("whatsapp: a retry's answer is not told: outside the window", "user", userID, "project", projectID)
		return
	}
	u, err := b.st.User(ctx, userID)
	if err != nil {
		b.log.Warn("whatsapp: a retry's answer's account could not be read", "user", userID, "error", err.Error())
		return
	}
	p := person{phone: n.Phone, n: n, u: u, web: caller{web: b.web, u: u}}
	if !b.sendText(ctx, p.phone, RetriedIntro, "retry") {
		return
	}
	b.answer(ctx, p, store.Project{ID: projectID}, t)
	b.log.Info("whatsapp: a retry's answer told", "user", userID, "project", projectID, "number", maskNumber(n.Phone))
}

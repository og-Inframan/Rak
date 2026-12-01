package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/og-inframan/rak/api/internal/auth"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// Retry (store/retries.go): the customer asks the planner again for its
// answer to their last message, from the chat's Retry, or one of RAK's admins
// does on their behalf, from the admin console. Only the project's last
// exchange is retried, and never while its answer is being written, while
// another retry runs (the store's guard: one at a time), or once what it
// proposed was accepted (a build runs, or ran, from it).
//
// The customer's message is sent again as it was kept, with the images it
// carried; nothing of theirs is kept again. The planner answers it in a
// conversation of its own, told in short what was said before the message
// and then the message (relayTurn): it sees the message once, and never the
// answer it replaces. The answer streams as a message's does; the one before
// is kept, marked replaced, for the admin console alone, and what it
// proposed (a spec, a change; palettes and designs are its cards) is
// superseded as the retry begins, so no card of it can be built or applied.
//
// The customer's retry costs what a message costs: their credits, and a
// message of their hourly limit. An admin's is RAK's to pay for, and kept in
// the audit log with who asked.

// AnswerEvent is an event of a planner's answer, as its stream sent it: its
// name and its data's JSON.
type AnswerEvent struct {
	Name string
	Data json.RawMessage
}

// AnswerTeller tells a customer, on the channel their message came by, the
// planner's answer to it where it was given elsewhere: a retry's of a
// message they sent on WhatsApp, asked on the web or by RAK's staff, which
// whatsapp.Bot tells there as any answer of the planner's. replay calls on
// with each of the answer's events, in order.
type AnswerTeller interface {
	TellAnswer(ctx context.Context, userID, projectID string, replay func(on func(name string, data json.RawMessage)))
}

// TellAnswerFor is how long telling a retry's answer elsewhere may take.
const TellAnswerFor = 3 * time.Minute

// retryRoutes is the chat's Retry. The admin console's is adminRoutes'.
func (s *Server) retryRoutes(m *http.ServeMux) {
	user := s.auth.RequireUser
	m.Handle("GET /api/projects/{id}/retry", user(s.ownProject(s.handleRetryState)))
	m.Handle("POST /api/projects/{id}/messages/retry", user(s.ownProject(s.handleRetry)))
}

// retryStore is the store's retries, nil where it keeps none.
func (s *Server) retryStore() store.ChatRetries {
	r, _ := s.store.(store.ChatRetries)
	return r
}

// retryStaleBefore is when a retry still running began, at the latest, to be
// taken for lost: an answer takes AnswerTimeout at most, and its retry is
// ended right after.
func (s *Server) retryStaleBefore(now time.Time) time.Time {
	return now.Add(-s.cfg.AnswerTimeout - time.Minute)
}

// refuseWhileRetrying answers 409 retry_running while a retry of the project
// runs: a new message waits for its answer.
func (s *Server) refuseWhileRetrying(ctx context.Context, w http.ResponseWriter, pr store.Project) bool {
	rs := s.retryStore()
	if rs == nil {
		return false
	}
	_, running, err := rs.RunningRetry(ctx, pr.ID, s.retryStaleBefore(s.cfg.Now()))
	if err != nil {
		s.failed(w, "a retry running could not be read", err)
		return true
	}
	if running {
		writeError(w, http.StatusConflict, "retry_running",
			"The planner is answering your last message again. Wait for its answer, then send yours.")
	}
	return running
}

// retryPlan is a retry of the project's last message as its exchange reads
// now: the answer it replaces, and how far the exchange was read.
type retryPlan struct {
	ex store.Exchange
	// replace is the messages of the planner's answer: its steps, cards and
	// words, and RAK's note where it could not answer. RAK's notices and
	// its other notes (a change accepted) are not the answer's.
	replace []int64
	// through is the newest message of the exchange read, notices aside.
	through int64
	// replyID is the planner's answer, 0 where none came.
	replyID int64
}

// The codes of a retry refused; each a 409 but nothing_to_retry.
const (
	retryNothing  = "nothing_to_retry"
	retryRunning  = "retry_running"
	retryAnswer   = "answering"
	retryBuilding = "answer_building"
	retryBuilt    = "answer_built"
	retryNotLast  = "not_last"
)

// planRetry reads the project's last exchange and says whether it may be
// retried now, and why not.
func (s *Server) planRetry(ctx context.Context, rs store.ChatRetries, pr store.Project) (retryPlan, *refusal, error) {
	ex, err := rs.LastExchange(ctx, pr.ID)
	if errors.Is(err, store.ErrNotFound) {
		return retryPlan{}, refused(http.StatusConflict, retryNothing, "There is no message of yours to ask again yet."), nil
	}
	if err != nil {
		return retryPlan{}, nil, err
	}
	p := retryPlan{ex: ex, through: ex.Message.ID}
	answered := false
	for _, m := range ex.After {
		if m.Kind != store.KindNotice {
			p.through = m.ID
		}
		switch {
		case m.Role == store.RoleTool:
			p.replace = append(p.replace, m.ID)
		case m.Role == store.RoleAssistant && m.Kind == store.KindNotice:
			// RAK's own word of a build: not the planner's answer.
		case m.Role == store.RoleAssistant:
			p.replace = append(p.replace, m.ID)
			if m.Kind == store.KindText || m.Kind == "" {
				p.replyID, answered = m.ID, true
			}
		case m.Role == store.RoleSystem && strings.HasPrefix(m.Text, PlannerFailedNote):
			p.replace = append(p.replace, m.ID)
			answered = true
		}
	}
	now := s.cfg.Now()
	if r := ex.Retry; r != nil && r.Status == store.RetryRunning && !r.StartedAt.Before(s.retryStaleBefore(now)) {
		return p, refused(http.StatusConflict, retryRunning,
			"The planner is already answering your last message again. Wait for its answer."), nil
	}
	if !answered && ex.Retry == nil && ex.Message.CreatedAt.After(now.Add(-s.cfg.AnswerTimeout)) {
		return p, refused(http.StatusConflict, retryAnswer,
			"The planner is still answering your last message. Wait for its answer, then ask again if you need to."), nil
	}
	if why, err := s.answerAccepted(ctx, pr, ex); err != nil || why != nil {
		return p, why, err
	}
	return p, nil, nil
}

// answerAccepted is why the exchange is not retried where what its answer
// proposed was accepted: a build runs, or ran, from it. nil where nothing
// of it was.
func (s *Server) answerAccepted(ctx context.Context, pr store.Project, ex store.Exchange) (*refusal, error) {
	for _, c := range ex.Changes {
		switch c.Status {
		case store.ChangeAccepted:
			return refused(http.StatusConflict, retryBuilding, "Your change from this answer is being made, so the answer "+
				"can't be asked again. Once it's live, send a new message to change it."), nil
		case store.ChangeDone:
			return refused(http.StatusConflict, retryBuilt, "Your change from this answer is made, so the answer "+
				"can't be asked again. Send a new message to change it."), nil
		case store.ChangeFailed:
			return refused(http.StatusConflict, retryBuilt, "Your change from this answer was started, so the answer "+
				"can't be asked again. Send a new message, or try the change again."), nil
		}
	}
	for _, sp := range ex.Specs {
		if sp.Status != store.SpecAccepted {
			continue
		}
		active, err := s.store.ActiveBuild(ctx, pr.ID)
		switch {
		case err == nil && active.SpecID == sp.ID:
			return refused(http.StatusConflict, retryBuilding, "Your app is being built from this answer, so the answer "+
				"can't be asked again. Once it's built, send a new message to change it."), nil
		case err != nil && !errors.Is(err, store.ErrNotFound):
			return nil, err
		}
		return refused(http.StatusConflict, retryBuilt, "Your app was built from this answer, so the answer "+
			"can't be asked again. Send a new message to change it."), nil
	}
	return nil, nil
}

// retryState is the project's last message as the chat shows its Retry: the
// message, the planner's answer to it (0 for none), and whether it may be
// asked again now, and, where not, why.
type retryState struct {
	MessageID int64  `json:"message_id"`
	ReplyID   int64  `json:"reply_id,omitempty"`
	Allowed   bool   `json:"allowed"`
	Code      string `json:"code,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

// retryStateOf is the project's Retry now; nil where there is nothing to
// retry, or no retries are kept.
func (s *Server) retryStateOf(ctx context.Context, pr store.Project) (*retryState, error) {
	rs := s.retryStore()
	if rs == nil {
		return nil, nil
	}
	p, why, err := s.planRetry(ctx, rs, pr)
	if err != nil {
		return nil, err
	}
	if why != nil && why.code == retryNothing {
		return nil, nil
	}
	st := &retryState{MessageID: p.ex.Message.ID, ReplyID: p.replyID, Allowed: why == nil}
	if why != nil {
		st.Code, st.Reason = why.code, why.message
	}
	return st, nil
}

// handleRetryState is the project's Retry: {retry} (null where there is
// nothing to ask again).
func (s *Server) handleRetryState(w http.ResponseWriter, r *http.Request) {
	st, err := s.retryStateOf(r.Context(), projectOf(r))
	if err != nil {
		s.failed(w, "a project's last message could not be read", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"retry": st})
}

// retryBody is a retry asked for: the message asked again, which must be the
// customer's last (a page that was not told of a newer is refused).
type retryBody struct {
	MessageID int64 `json:"message_id"`
}

func checkRetryMessage(w http.ResponseWriter, p retryPlan, id int64) bool {
	if id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid_retry", "Say which message to ask again: message_id, your last message.")
		return false
	}
	if id != p.ex.Message.ID {
		writeError(w, http.StatusConflict, retryNotLast, "That is no longer your last message: only the last can be asked again.")
		return false
	}
	return true
}

// handleRetry is the customer's Retry of their last message: the planner's
// answer streamed as handlePostMessage streams one (retry, the retry begun
// and the messages of the answer it replaced, then text, tool, spec,
// change, card, credits and done or error), charged to them as a message
// is, and refused as one is where they have no credits left or have sent
// their hour's messages.
func (s *Server) handleRetry(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u, _ := auth.UserFrom(ctx)
	pr := projectOf(r)
	rs := s.retryStore()
	if rs == nil {
		writeError(w, http.StatusNotImplemented, "retry_unavailable", "Asking the planner again is not offered here.")
		return
	}
	var body retryBody
	if !readJSON(w, r, &body) {
		return
	}
	acct, err := s.accountOf(ctx, pr.UserID)
	if err != nil {
		s.failed(w, "the customer's plan could not be read", err)
		return
	}
	p, why, err := s.planRetry(ctx, rs, pr)
	switch {
	case err != nil:
		s.failed(w, "a project's last message could not be read", err)
		return
	case why != nil && why.code != retryNothing && body.MessageID > 0 && body.MessageID != p.ex.Message.ID:
		// A page behind is told so first: its message is not the last.
		checkRetryMessage(w, p, body.MessageID)
		return
	case why != nil:
		why.write(w)
		return
	}
	if !checkRetryMessage(w, p, body.MessageID) {
		return
	}
	if s.refuseWork(ctx, w, acct, plans.MinToChat) {
		return
	}
	ok, wait, err := s.limit.allow(ctx, u.ID)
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
	retry, ok := s.startRetry(ctx, w, rs, pr, p, store.RetryStart{})
	if !ok {
		return
	}
	s.log.Info("the customer asked again", "project", pr.ID, "message", p.ex.Message.ID, "retry", retry.ID,
		"replaced", len(p.replace))
	s.streamRetry(w, r, rs, pr, acct.Plan, p, retry, turnOpts{retry: &retry})
}

// startRetry begins the retry of the exchange p read, as in says who asks; a
// refusal of the store's (the exchange moved on, or a retry began meanwhile)
// is answered as the exchange reads then.
func (s *Server) startRetry(ctx context.Context, w http.ResponseWriter, rs store.ChatRetries, pr store.Project, p retryPlan, in store.RetryStart) (store.ChatRetry, bool) {
	in.ProjectID, in.MessageID, in.Through, in.Replace = pr.ID, p.ex.Message.ID, p.through, p.replace
	in.StaleBefore = s.retryStaleBefore(s.cfg.Now())
	retry, err := rs.StartRetry(ctx, in)
	switch {
	case err == nil:
		return retry, true
	case errors.Is(err, store.ErrRetryRunning):
		writeError(w, http.StatusConflict, retryRunning, "The planner is already answering your last message again. Wait for its answer.")
	case store.IsRetryRefusal(err):
		again, why, readErr := s.planRetry(ctx, rs, pr)
		switch {
		case readErr != nil:
			s.failed(w, "a project's last message could not be read", readErr)
		case why != nil:
			why.write(w)
		case again.ex.Message.ID != p.ex.Message.ID:
			writeError(w, http.StatusConflict, retryNotLast, "That is no longer your last message: only the last can be asked again.")
		default:
			writeError(w, http.StatusConflict, "conversation_moved", "The conversation moved on while you asked: look again, then retry.")
		}
	default:
		s.failed(w, "a retry could not be begun", err)
	}
	return store.ChatRetry{}, false
}

// streamRetry streams the retry's answer and ends the retry with it: retry
// (the retry, the message asked again, and the messages of the answer it
// replaced), then the planner's answer as relayTurn sends it.
func (s *Server) streamRetry(w http.ResponseWriter, r *http.Request, rs store.ChatRetries, pr store.Project, plan plans.Plan,
	p retryPlan, retry store.ChatRetry, o turnOpts) {
	replaced := p.replace
	if replaced == nil {
		replaced = []int64{}
	}
	out := openStream(w)
	// A message sent on WhatsApp has its answers there: the retry's is told
	// there too once it is kept.
	tell := p.ex.Message.ViaWhatsApp && s.cfg.Answers != nil
	if tell {
		out.keepEvents()
	}
	out.send("retry", map[string]any{"retry": retry, "message": p.ex.Message, "replaced": replaced})
	// The answer is the planner's whether or not whoever asked stays to read
	// it, as a message's is.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), s.cfg.AnswerTimeout)
	defer cancel()
	stop := out.keepAlive(s.cfg.Heartbeat)
	defer stop()
	end := turnEnd{}
	defer func() {
		// Ended however the turn ended, a panic's too, so the project's next
		// retry is not held back for it.
		status := store.RetryFailed
		if end.replyID > 0 {
			status = store.RetryAnswered
		}
		fctx, done := context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Second)
		defer done()
		if err := rs.FinishRetry(fctx, retry.ID, status, end.replyID, end.cost); err != nil {
			s.log.Error("a retry could not be ended", "project", pr.ID, "retry", retry.ID, "error", err.Error())
		}
	}()
	end = s.relayTurn(ctx, out, pr, p.ex.Message, plan, o)
	if tell && end.replyID > 0 {
		s.tellAnswer(r, pr, retry, out.keptEvents())
	}
}

// tellAnswer tells a retry's answer where the customer's message was sent,
// in the background: whoever asked has it already.
func (s *Server) tellAnswer(r *http.Request, pr store.Project, retry store.ChatRetry, events []AnswerEvent) {
	s.log.Info("a retry's answer is told on WhatsApp", "project", pr.ID, "retry", retry.ID)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), TellAnswerFor)
	go func() {
		defer cancel()
		defer func() {
			if v := recover(); v != nil {
				s.log.Error("telling a retry's answer panicked", "project", pr.ID, "retry", retry.ID, "panic", v)
			}
		}()
		s.cfg.Answers.TellAnswer(ctx, pr.UserID, pr.ID, func(on func(string, json.RawMessage)) {
			for _, e := range events {
				on(e.Name, e.Data)
			}
		})
	}()
}

// ---- The admin console's ----

// handleAdminRetry is an admin's Retry of a project's last message, on the
// customer's behalf: for a reason, kept in the audit log with who asked;
// streamed as the customer's is, and RAK's to pay for: nothing is charged
// to the customer, and nothing counts against their limits. The customer
// sees the answer as any of the planner's.
func (s *Server) handleAdminRetry(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	admin, _ := auth.UserFrom(ctx)
	var body struct {
		MessageID int64  `json:"message_id"`
		Reason    string `json:"reason"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	reason, ok := reasonOf(body.Reason)
	if !ok || utf8.RuneCountInString(reason) < 3 {
		writeError(w, http.StatusBadRequest, "reason_required",
			fmt.Sprintf("Say why you are asking the planner again for this customer, in 3 to %d characters.", store.MaxAuditReason))
		return
	}
	pr, err := s.store.Project(ctx, r.PathValue("projectId"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "There is no such project.")
		return
	}
	if err != nil {
		s.failed(w, "a project could not be read", err)
		return
	}
	rs := s.retryStore()
	if rs == nil {
		writeError(w, http.StatusNotImplemented, "retry_unavailable", "Asking the planner again is not offered here.")
		return
	}
	p, why, err := s.planRetry(ctx, rs, pr)
	switch {
	case err != nil:
		s.failed(w, "a project's last message could not be read", err)
		return
	case why != nil:
		writeError(w, why.status, why.code, adminRetryWords(why))
		return
	}
	if body.MessageID <= 0 {
		writeError(w, http.StatusBadRequest, "invalid_retry", "Say which message to ask again: message_id, the customer's last.")
		return
	}
	if body.MessageID != p.ex.Message.ID {
		writeError(w, http.StatusConflict, retryNotLast, "That is no longer the customer's last message: read the conversation again.")
		return
	}
	acct, err := s.accountOf(ctx, pr.UserID)
	if err != nil {
		s.failed(w, "the customer's plan could not be read", err)
		return
	}
	retry, ok := s.startRetry(ctx, w, rs, pr, p, store.RetryStart{ByAdmin: true, AdminID: admin.ID, AdminEmail: admin.Email})
	if !ok {
		return
	}
	details, _ := json.Marshal(map[string]any{"message_id": p.ex.Message.ID, "retry_id": retry.ID, "replaced": len(p.replace)})
	s.auditAfter(ctx, store.AuditEntry{Action: "conversation.retry", UserID: pr.UserID, ProjectID: pr.ID,
		Reason: reason, Details: details})
	s.log.Info("an admin asked again", "project", pr.ID, "message", p.ex.Message.ID, "retry", retry.ID,
		"replaced", len(p.replace))
	s.streamRetry(w, r, rs, pr, acct.Plan, p, retry, turnOpts{retry: &retry, free: true})
}

// adminRetryWords is a refusal of a retry as an admin reads it: of the
// customer's message, not theirs.
func adminRetryWords(why *refusal) string {
	switch why.code {
	case retryNothing:
		return "The customer has sent no message to ask again."
	case retryRunning:
		return "The planner is already answering the customer's last message again."
	case retryAnswer:
		return "The planner is still answering the customer's last message: wait for its answer."
	case retryBuilding:
		return "A build runs from the planner's last answer: it can't be asked again while it runs."
	case retryBuilt:
		return "The customer accepted what the planner's last answer proposed, and it was built: it can't be asked again."
	}
	return why.message
}

// adminRetry is a retry as the admin console shows it.
type adminRetry struct {
	ID             int64             `json:"id"`
	MessageID      int64             `json:"message_id"`
	ByAdmin        bool              `json:"by_admin"`
	AdminEmail     string            `json:"admin_email,omitempty"`
	AfterMessageID int64             `json:"after_message_id"`
	Status         store.RetryStatus `json:"status"`
	ReplyID        int64             `json:"reply_id,omitempty"`
	CostPaise      int64             `json:"cost_paise"`
	StartedAt      time.Time         `json:"started_at"`
	FinishedAt     *time.Time        `json:"finished_at,omitempty"`
}

func (s *Server) adminRetries(rows []store.ChatRetry) []adminRetry {
	out := make([]adminRetry, 0, len(rows))
	for _, r := range rows {
		out = append(out, adminRetry{ID: r.ID, MessageID: r.MessageID, ByAdmin: r.ByAdmin, AdminEmail: r.AdminEmail,
			AfterMessageID: r.AfterMessageID, Status: r.Status, ReplyID: r.ReplyID, CostPaise: costPaise(s.cfg.Rates, r.CostMicros),
			StartedAt: r.StartedAt, FinishedAt: r.FinishedAt})
	}
	return out
}

// adminRetryState is the conversation's Retry as an admin reads it; nil
// where there is nothing to retry.
func (s *Server) adminRetryState(ctx context.Context, pr store.Project) (*retryState, error) {
	rs := s.retryStore()
	if rs == nil {
		return nil, nil
	}
	p, why, err := s.planRetry(ctx, rs, pr)
	if err != nil {
		return nil, err
	}
	if why != nil && why.code == retryNothing {
		return nil, nil
	}
	st := &retryState{MessageID: p.ex.Message.ID, ReplyID: p.replyID, Allowed: why == nil}
	if why != nil {
		st.Code, st.Reason = why.code, adminRetryWords(why)
	}
	return st, nil
}

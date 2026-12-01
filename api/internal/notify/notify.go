package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/og-inframan/rak/api/internal/mail"
	"github.com/og-inframan/rak/api/internal/push"
	"github.com/og-inframan/rak/api/internal/store"
)

// Store is what the notifier reads and keeps.
type Store interface {
	store.Notifications
	User(ctx context.Context, id string) (store.User, error)
	Project(ctx context.Context, id string) (store.Project, error)
}

// Pusher sends a push (push.Sender).
type Pusher interface {
	Send(ctx context.Context, sub push.Subscription, m push.Message) (push.Result, error)
}

// Mailer sends an email (mail.Mailer).
type Mailer interface {
	Send(ctx context.Context, m mail.Message) error
}

// WhatsApp tells moments on WhatsApp (internal/whatsapp), where the customer
// has a number linked and has not turned its updates off.
type WhatsApp interface {
	// Chatting says the customer is chatting with RAK on WhatsApp about the
	// project now: the planner's answers reach them there already, and the
	// project's other moments are told there rather than pushed or emailed.
	Chatting(ctx context.Context, userID, projectID string, now time.Time) bool
	// Tell tells the moment on WhatsApp, keeping what came of it; true where
	// WhatsApp took it.
	Tell(ctx context.Context, m WhatsAppMoment) bool
}

// WhatsAppMoment is a moment as WhatsApp is told it.
type WhatsAppMoment struct {
	MessageID int64
	ProjectID string
	UserID    string
	Kind      store.MomentKind
	Words     Words
	// Card is the notice's, where the moment is one.
	Card *store.NoticeCard
	// Cards are the kinds of the planner's cards a MomentWaits ends its
	// turn with, in order (its questions, palettes or designs): what waits
	// for the customer, which WhatsApp sends itself.
	Cards       []store.MessageKind
	ProjectName string
}

// Config is the notifier's settings. Push, Mail and WhatsApp are each off
// where nil.
type Config struct {
	Push Pusher
	Mail Mailer
	// WhatsApp tells moments on WhatsApp too.
	WhatsApp WhatsApp
	// PublicURL is RAK's address, which the links name.
	PublicURL string
	// Secret signs the emails' unsubscribe links (RAK's session secret).
	Secret []byte

	// Poll is how often moments and due emails are looked for (5 s).
	Poll time.Duration
	// Lookback is how far back a moment is looked for (30 minutes): one
	// older, not told by then, is not told.
	Lookback time.Duration
	// WatchWithin is how recent a visible beat of the project's page says
	// the customer is looking at it (75 s; the page beats every 30 s).
	WatchWithin time.Duration
	// EmailDelay is how long a moment's email waits (2 minutes): a customer
	// who comes back to the page meanwhile has seen it, and gets none.
	EmailDelay time.Duration
	// EmailsPerHour is the most emails a project's moments send in an hour
	// (3); PushesPerHour the most pushes of its steps, changes and the
	// planner's questions (8). The app going live and a build failing for
	// good are always pushed.
	EmailsPerHour int
	PushesPerHour int
	// EmailAttempts is how many times an email is tried (3).
	EmailAttempts int

	Logger *slog.Logger
	Now    func() time.Time
}

// Notifier tells moments.
type Notifier struct {
	cfg   Config
	store Store
	log   *slog.Logger
}

// New is a notifier; with none of Push, Mail and WhatsApp it tells nothing,
// and Run returns at once.
func New(cfg Config, st Store) *Notifier {
	if cfg.Poll <= 0 {
		cfg.Poll = 5 * time.Second
	}
	if cfg.Lookback <= 0 {
		cfg.Lookback = 30 * time.Minute
	}
	if cfg.WatchWithin <= 0 {
		cfg.WatchWithin = 75 * time.Second
	}
	if cfg.EmailDelay <= 0 {
		cfg.EmailDelay = 2 * time.Minute
	}
	if cfg.EmailsPerHour <= 0 {
		cfg.EmailsPerHour = 3
	}
	if cfg.PushesPerHour <= 0 {
		cfg.PushesPerHour = 8
	}
	if cfg.EmailAttempts <= 0 {
		cfg.EmailAttempts = 3
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Notifier{cfg: cfg, store: st, log: cfg.Logger}
}

// On says the notifier tells anything.
func (n *Notifier) On() bool { return n.cfg.Push != nil || n.cfg.Mail != nil || n.cfg.WhatsApp != nil }

// Run tells moments until ctx ends.
func (n *Notifier) Run(ctx context.Context) error {
	if !n.On() {
		return nil
	}
	t := time.NewTicker(n.cfg.Poll)
	defer t.Stop()
	for {
		n.Tick(ctx)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
	}
}

// Tick tells the moments not told yet, and sends the emails due.
func (n *Notifier) Tick(ctx context.Context) {
	if err := n.moments(ctx); err != nil && ctx.Err() == nil {
		n.log.Error("notify: the moments could not be read", "error", err.Error())
	}
	if n.cfg.Mail != nil {
		if err := n.emails(ctx); err != nil && ctx.Err() == nil {
			n.log.Error("notify: the emails due could not be read", "error", err.Error())
		}
	}
}

// pushedAnyway are the moments pushed whatever the project's pushes this
// hour, and emailed even where a push reached the customer: the app live,
// a build stopped for good (failed, or waiting for credits), and the app
// moved onto RAK's engine, which happens once. A step or a change live, and
// the planner's question, are pushed or emailed, not both: the push is the
// ping, and the next email says it all.
func pushedAnyway(k store.MomentKind) bool {
	return k == store.MomentAllLive || k == store.MomentFailed || k == store.MomentCredits || k == store.MomentMoved
}

func (n *Notifier) moments(ctx context.Context) error {
	now := n.cfg.Now()
	srcs, err := n.store.MomentSources(ctx, now.Add(-n.cfg.Lookback), 50)
	if err != nil {
		return err
	}
	for _, src := range srcs {
		if ctx.Err() != nil {
			return nil
		}
		if err := n.moment(ctx, src, now); err != nil {
			n.log.Error("notify: a moment could not be told", "message", src.MessageID, "error", err.Error())
		}
	}
	return nil
}

func (n *Notifier) moment(ctx context.Context, src store.MomentSource, now time.Time) error {
	kind, card := Classify(src)
	m := store.Moment{MessageID: src.MessageID, ProjectID: src.ProjectID, UserID: src.UserID, Kind: kind, At: src.At}
	if kind == store.MomentNone {
		_, err := n.store.ClaimMoment(ctx, m)
		return err
	}
	pr, err := n.store.Project(ctx, src.ProjectID)
	if err != nil {
		return err
	}
	words := WordsFor(kind, src, card, pr.Name, n.cfg.PublicURL)
	if m.Words, err = json.Marshal(words); err != nil {
		return err
	}
	presence, err := n.store.PresenceOf(ctx, src.UserID, src.ProjectID)
	if err != nil {
		return err
	}
	watching := presence.Watching(now, n.cfg.WatchWithin)
	// A customer chatting with RAK on WhatsApp is told there.
	chatting := !watching && n.cfg.WhatsApp != nil && n.cfg.WhatsApp.Chatting(ctx, src.UserID, src.ProjectID, now)
	email := n.cfg.Mail != nil && !watching && !chatting
	if email {
		on, err := n.store.EmailNotices(ctx, src.UserID)
		if err != nil {
			return err
		}
		email = on
	}
	switch {
	case watching:
		m.PushNote, m.EmailState, m.EmailNote = "on the page", store.EmailSkipped, "on the page"
	case chatting:
		m.PushNote, m.EmailState, m.EmailNote = "on WhatsApp", store.EmailSkipped, "on WhatsApp"
	case email:
		due := src.At.Add(n.cfg.EmailDelay)
		m.EmailState, m.EmailDueAt = store.EmailDue, &due
	}
	// Claimed before anything is sent: a moment is told once, whichever
	// replica reads it.
	claimed, err := n.store.ClaimMoment(ctx, m)
	if err != nil || !claimed || watching {
		return err
	}
	told := WhatsAppMoment{MessageID: src.MessageID, ProjectID: src.ProjectID, UserID: src.UserID, Kind: kind,
		Words: words, Card: card, Cards: src.Cards, ProjectName: pr.Name}
	if chatting {
		// The planner's answer reached them on WhatsApp as they chatted.
		if kind != store.MomentWaits {
			n.cfg.WhatsApp.Tell(ctx, told)
		}
		return nil
	}
	pushed, note := n.push(ctx, src, kind, words, now)
	if err := n.store.SetMomentPush(ctx, src.MessageID, pushed, note); err != nil {
		return err
	}
	onWhatsApp := n.cfg.WhatsApp != nil && n.cfg.WhatsApp.Tell(ctx, told)
	if email && !pushedAnyway(kind) {
		switch {
		case pushed > 0:
			return n.store.SetMomentEmail(ctx, src.MessageID, store.EmailSkipped, "pushed", nil)
		case onWhatsApp:
			return n.store.SetMomentEmail(ctx, src.MessageID, store.EmailSkipped, "on WhatsApp", nil)
		}
	}
	return nil
}

// payload is what the service worker reads.
type payload struct {
	Title string           `json:"title"`
	Body  string           `json:"body"`
	URL   string           `json:"url"`
	Tag   string           `json:"tag"`
	Kind  store.MomentKind `json:"kind"`
}

// push sends the moment to each of the customer's browsers: how many took
// it, and why none did where none did.
func (n *Notifier) push(ctx context.Context, src store.MomentSource, kind store.MomentKind, w Words, now time.Time) (int, string) {
	if n.cfg.Push == nil {
		return 0, "push is off"
	}
	subs, err := n.store.PushSubscriptionsOf(ctx, src.UserID)
	if err != nil {
		n.log.Error("notify: the push subscriptions could not be read", "error", err.Error())
		return 0, "subscriptions not read"
	}
	if len(subs) == 0 {
		return 0, "no subscription"
	}
	if !pushedAnyway(kind) {
		sent, err := n.store.PushedSince(ctx, src.ProjectID, now.Add(-time.Hour))
		if err != nil {
			return 0, "pushes not counted"
		}
		if sent >= n.cfg.PushesPerHour {
			return 0, "throttled"
		}
	}
	body, err := json.Marshal(payload{
		Title: w.Title, Body: oneLine(w.Body, 220), URL: w.URL, Tag: "rak-project-" + src.ProjectID, Kind: kind,
	})
	if err != nil || len(body) > push.MaxPayload {
		return 0, "too long"
	}
	urgency := "normal"
	if pushedAnyway(kind) || kind == store.MomentWaits {
		urgency = "high"
	}
	msg := push.Message{Payload: body, Topic: push.Topic(src.ProjectID), Urgency: urgency}
	took, gone, failed := 0, 0, 0
	for _, sub := range subs {
		sctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		res, err := n.cfg.Push.Send(sctx, push.Subscription{Endpoint: sub.Endpoint, P256DH: sub.P256DH, Auth: sub.Auth}, msg)
		cancel()
		switch {
		case err != nil:
			failed++
			// The error never quotes the endpoint (push.Sender.Send).
			n.log.Warn("notify: a push did not go", "subscription", sub.ID, "error", err.Error())
		case res.Gone:
			gone++
			if err := n.store.ForgetPushSubscription(ctx, sub.ID); err != nil {
				n.log.Error("notify: a gone subscription could not be forgotten", "subscription", sub.ID, "error", err.Error())
			}
		case res.Accepted:
			took++
			_ = n.store.PushSent(ctx, sub.ID, now)
		}
	}
	if took > 0 {
		return took, ""
	}
	return 0, fmt.Sprintf("none took it (%d gone, %d failed)", gone, failed)
}

// emails sends the emails due.
func (n *Notifier) emails(ctx context.Context) error {
	now := n.cfg.Now()
	due, err := n.store.ClaimDueEmails(ctx, now, 2*time.Minute, 10)
	if err != nil {
		return err
	}
	for _, m := range due {
		if ctx.Err() != nil {
			return nil
		}
		if err := n.email(ctx, m, now); err != nil {
			n.log.Error("notify: an email could not be sent", "message", m.MessageID, "error", err.Error())
		}
	}
	return nil
}

func (n *Notifier) email(ctx context.Context, m store.Moment, now time.Time) error {
	skip := func(why string) error { return n.store.SetMomentEmail(ctx, m.MessageID, store.EmailSkipped, why, nil) }
	on, err := n.store.EmailNotices(ctx, m.UserID)
	if errors.Is(err, store.ErrNotFound) {
		return skip("no customer")
	} else if err != nil {
		return err
	}
	if !on {
		return skip("turned off")
	}
	u, err := n.store.User(ctx, m.UserID)
	if err != nil {
		return err
	}
	if !mail.ValidAddress(u.Email) {
		return skip("no address")
	}
	presence, err := n.store.PresenceOf(ctx, m.UserID, m.ProjectID)
	if err != nil {
		return err
	}
	if presence.Saw(m.At, n.cfg.WatchWithin) {
		return skip("seen on the page")
	}
	var w Words
	if json.Unmarshal(m.Words, &w) != nil || w.Subject == "" {
		return skip("no words")
	}
	pr, err := n.store.Project(ctx, m.ProjectID)
	if err != nil {
		return err
	}
	msg, err := Email(w, oneLine(pr.Name, 60), u.Email, n.cfg.PublicURL,
		UnsubscribeURL(n.cfg.PublicURL, n.cfg.Secret, m.UserID), fmt.Sprintf("moment-%d", m.MessageID))
	if err != nil {
		return err
	}
	// The last of the hour's emails is kept for the app going live or a
	// build stopped for good: a step's email never crowds out the one that
	// matters most.
	most := n.cfg.EmailsPerHour
	if !pushedAnyway(m.Kind) {
		most = max(1, most-1)
	}
	ok, err := n.store.ReserveEmail(ctx, m.MessageID, m.ProjectID, most, time.Hour, now)
	if err != nil || !ok {
		return err
	}
	sctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	if err := n.cfg.Mail.Send(sctx, msg); err != nil {
		// The error says what the server said, never the password
		// (mail.Mailer.Send).
		if m.EmailAttempts+1 >= n.cfg.EmailAttempts {
			return n.store.SetMomentEmail(ctx, m.MessageID, store.EmailFailed, err.Error(), nil)
		}
		again := now.Add(time.Duration(m.EmailAttempts+1) * 5 * time.Minute)
		return n.store.SetMomentEmail(ctx, m.MessageID, store.EmailDue, err.Error(), &again)
	}
	return nil
}

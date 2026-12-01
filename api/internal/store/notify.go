package store

import (
	"context"
	"encoding/json"
	"time"
)

// Notifications (docs/plans/live-build/R4.md): RAK tells a customer of the
// moments of their build where they are not looking — a step live, the app
// live, a build that failed for good, and the planner waiting on them — by a
// push to their phone or browser (Web Push) and by email.
//
// A moment is a message of the transcript: a notice the orchestrator wrote,
// or the planner's answer that ends a turn in which it made a card for the
// customer (questions, palettes, designs). Each is claimed once, by whichever
// replica reads it first (ClaimMoment), so it is told once.
//
// Notifications is not part of Store: the stores that are only for tests of
// other things (the evals') need none of it. Postgres and storefake have it.
type Notifications interface {
	// SavePushSubscription keeps a browser's subscription for its customer:
	// one by endpoint, so a browser subscribed again replaces its own (and
	// moves to whoever subscribed it last). A customer keeps their newest
	// MaxPushSubscriptions.
	SavePushSubscription(ctx context.Context, s PushSubscription) (PushSubscription, error)
	// DeletePushSubscription forgets the customer's subscription of
	// endpoint; false where they had none.
	DeletePushSubscription(ctx context.Context, userID, endpoint string) (bool, error)
	// ForgetPushSubscription forgets a subscription the push service said is
	// gone (404, 410).
	ForgetPushSubscription(ctx context.Context, id string) error
	// PushSubscriptionsOf is the customer's subscriptions, newest first.
	PushSubscriptionsOf(ctx context.Context, userID string) ([]PushSubscription, error)
	// PushSent notes that a push reached the push service for the
	// subscription.
	PushSent(ctx context.Context, id string, at time.Time) error

	// EmailNotices says whether the customer gets emails of their moments
	// (true unless they turned them off). SetEmailNotices turns them on or
	// off.
	EmailNotices(ctx context.Context, userID string) (bool, error)
	SetEmailNotices(ctx context.Context, userID string, on bool) error

	// SeenProject notes the customer's page of the project: visible (in
	// front of them) or hidden (left in the background, or closed).
	SeenProject(ctx context.Context, userID, projectID string, visible bool, at time.Time) error
	// PresenceOf is what SeenProject last noted for the customer and the
	// project; its zero value where nothing was.
	PresenceOf(ctx context.Context, userID, projectID string) (Presence, error)

	// MomentSources is what may be a moment: notices, and the planner's
	// answers that end a turn with a card, made after since (and after the
	// notifications began), not claimed yet, oldest first, limit at most.
	MomentSources(ctx context.Context, since time.Time, limit int) ([]MomentSource, error)
	// ClaimMoment keeps m as told by the caller: false where another has.
	ClaimMoment(ctx context.Context, m Moment) (bool, error)
	// SetMomentPush keeps what the moment's push came to: how many push
	// services took it, and why none was sent where none was.
	SetMomentPush(ctx context.Context, messageID int64, pushed int, note string) error
	// PushedSince is how many of the project's moments since were pushed.
	PushedSince(ctx context.Context, projectID string, since time.Time) (int, error)
	// ClaimDueEmails takes the moments whose email is due by now (and those
	// whose sending was let go of, their lease over), for lease, at most
	// limit; each is returned with EmailState sending.
	ClaimDueEmails(ctx context.Context, now time.Time, lease time.Duration, limit int) ([]Moment, error)
	// ReserveEmail marks the moment's email sent at now, its attempts
	// counted, where the project has had fewer than max sent since
	// now-window: one transaction a project at a time, so two replicas never
	// send past max. Past max the moment is skipped ("throttled") in the
	// same transaction. false where it is not to be sent: throttled, or
	// held by another replica now (its lease ran out under this one).
	ReserveEmail(ctx context.Context, messageID int64, projectID string, max int, window time.Duration, now time.Time) (bool, error)
	// SetMomentEmail keeps where the moment's email is: EmailDue at at (the
	// email planned, or tried again after a server that could not be
	// reached), or EmailSkipped or EmailFailed, with why.
	SetMomentEmail(ctx context.Context, messageID int64, state EmailState, note string, at *time.Time) error
}

// MaxPushSubscriptions is the most subscriptions a customer keeps: a phone,
// a laptop, a tablet and more.
const MaxPushSubscriptions = 10

// PushSubscription is a browser's push subscription (push.Subscription), the
// customer's.
type PushSubscription struct {
	ID         string     `json:"id"`
	UserID     string     `json:"user_id"`
	Endpoint   string     `json:"-"`
	P256DH     string     `json:"-"`
	Auth       string     `json:"-"`
	UserAgent  string     `json:"user_agent,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	LastSentAt *time.Time `json:"last_sent_at,omitempty"`
}

// Presence is what a customer's page of a project last said: when it was
// last in front of them, and when it last went to the background.
type Presence struct {
	VisibleAt *time.Time
	HiddenAt  *time.Time
}

// Watching says the customer has the project's page in front of them at
// now: a visible beat within within, and none hidden since.
func (p Presence) Watching(now time.Time, within time.Duration) bool {
	if p.VisibleAt == nil || now.Sub(*p.VisibleAt) > within {
		return false
	}
	return p.HiddenAt == nil || !p.HiddenAt.After(*p.VisibleAt)
}

// Saw says the customer saw what happened at at, by now: the page was in
// front of them then (a visible beat within before of it, and not hidden
// between that beat and at), or came back to it after.
func (p Presence) Saw(at time.Time, before time.Duration) bool {
	if p.VisibleAt == nil {
		return false
	}
	if !p.VisibleAt.Before(at) {
		return true // back on the page since
	}
	if at.Sub(*p.VisibleAt) > before {
		return false
	}
	// Hidden after that beat, but only after at: it was in front of them.
	return p.HiddenAt == nil || !p.HiddenAt.After(*p.VisibleAt) || !p.HiddenAt.Before(at)
}

// MomentSource is a message that may be a moment.
type MomentSource struct {
	MessageID int64
	ProjectID string
	UserID    string
	Kind      MessageKind
	Text      string
	Data      json.RawMessage
	At        time.Time
	// Cards are the kinds of the planner's cards in the turn a planner's
	// answer ends (KindText), in order; nil for a notice.
	Cards []MessageKind
}

// MomentKind is what a moment tells.
type MomentKind string

const (
	MomentLive       MomentKind = "live"        // a step live, steps to come
	MomentAllLive    MomentKind = "all_live"    // the app live
	MomentChangeLive MomentKind = "change_live" // a change live
	MomentFailed     MomentKind = "failed"      // a build failed for good
	MomentCredits    MomentKind = "credits"     // a build waits for credits
	MomentWaits      MomentKind = "waits"       // the planner waits on the customer
	MomentMoved      MomentKind = "moved"       // the app moved onto RAK's new engine
	// MomentNone is a source that tells nothing: claimed so it is not read
	// again.
	MomentNone MomentKind = "none"
)

// EmailState is where a moment's email is.
type EmailState string

const (
	EmailNone    EmailState = "none"    // no email is sent for it
	EmailDue     EmailState = "due"     // to be sent at EmailDueAt, unless the customer saw it
	EmailSending EmailState = "sending" // a replica holds it
	EmailSent    EmailState = "sent"
	EmailSkipped EmailState = "skipped" // not sent, and why in EmailNote
	EmailFailed  EmailState = "failed"
)

// Moment is a moment as it is kept.
type Moment struct {
	MessageID int64
	ProjectID string
	UserID    string
	Kind      MomentKind
	At        time.Time
	// Words are what it says (notify.Words), as JSON.
	Words json.RawMessage
	// Pushed is how many push services took its push; PushNote why none
	// was sent, where none was.
	Pushed   int
	PushNote string
	// The email.
	EmailState    EmailState
	EmailDueAt    *time.Time
	EmailAttempts int
	EmailSentAt   *time.Time
	EmailNote     string
}

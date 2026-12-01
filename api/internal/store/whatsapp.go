package store

import (
	"context"
	"time"
)

// RAK on WhatsApp (docs/plans/whatsapp.md): a WhatsApp number is a person,
// since WhatsApp verified it. A number RAK does not know is an account of
// its own, on Free; a web account links its number by sending a one-time
// code from it. The bot's messages are queued here, each once by WhatsApp's
// ID, for whichever replica takes them.
//
// WhatsApp is not part of Store, as Notifications is not: the stores only for
// tests of other things need none of it. Postgres has it.
type WhatsApp interface {
	// WhatsAppPerson is the number's link and the account it is. A number RAK
	// does not know is made an account of its own (on Free, its name the
	// WhatsApp profile's, no email), and made is true.
	WhatsAppPerson(ctx context.Context, phone, name string) (n WhatsAppNumber, u User, made bool, err error)
	// WhatsAppOf is the number the account has linked; ErrNotFound for none.
	WhatsAppOf(ctx context.Context, userID string) (WhatsAppNumber, error)
	// SetWhatsAppProject is the project the number's messages go to.
	SetWhatsAppProject(ctx context.Context, phone, projectID string) error
	// SetWhatsAppOptOut turns the number's updates off (out) or on.
	SetWhatsAppOptOut(ctx context.Context, phone string, out bool) error
	// HoldWhatsAppText keeps a message of the number's while RAK asks what
	// it is for (a new app, or the current one), replacing one held before.
	HoldWhatsAppText(ctx context.Context, phone, text string, now time.Time) error
	// TakeWhatsAppHeld is the message held for the number since since, and
	// forgets whatever is held; "" where none was held since.
	TakeWhatsAppHeld(ctx context.Context, phone string, since time.Time) (string, error)
	// WarnWhatsAppCredits notes that the number is told its credits are low,
	// at now; false where it was told within the day before, and is not to
	// be told again yet.
	WarnWhatsAppCredits(ctx context.Context, phone string, now time.Time) (bool, error)

	// NewWhatsAppLinkCode is a one-time code for the account to send from
	// WhatsApp, good until expires; it replaces the account's code before.
	NewWhatsAppLinkCode(ctx context.Context, userID string, ttl time.Duration, now time.Time) (code string, expires time.Time, err error)
	// LinkWhatsApp links the number to the account whose code it sent, and
	// the code is spent whatever comes of it.
	LinkWhatsApp(ctx context.Context, code, phone string, now time.Time) (LinkOutcome, User, error)
	// UnlinkWhatsApp forgets the account's number; false where it had none.
	UnlinkWhatsApp(ctx context.Context, userID string) (bool, error)

	// NewWhatsAppSignIn is a one-time sign-in token for the account, which
	// opens next (a path of RAK's site), good for ttl.
	NewWhatsAppSignIn(ctx context.Context, userID, next string, ttl time.Duration, now time.Time) (string, error)
	// UseWhatsAppSignIn spends a sign-in token: the account it signs in and
	// where it opens. ErrNotFound for a token unknown, used or expired.
	UseWhatsAppSignIn(ctx context.Context, token string, now time.Time) (userID, next string, err error)

	// EnqueueWhatsApp keeps a message received, once by its ID, and opens
	// the number's 24-hour window. One over the number's limits is kept as
	// dropped, its text not kept.
	EnqueueWhatsApp(ctx context.Context, m WhatsAppInbound, limits WhatsAppLimits) (EnqueueOutcome, error)
	// ClaimWhatsApp takes the oldest message queued whose number has none
	// being handled, for lease: messages of one number are handled one at a
	// time, in order, whichever replica takes them. A message whose handler
	// let its lease run out is queued again, once; one queued longer than
	// stale is dropped. ok is false when none is due.
	ClaimWhatsApp(ctx context.Context, lease, stale time.Duration, now time.Time) (m WhatsAppInbound, ok bool, err error)
	// FinishWhatsApp ends a message's handling (InboxDone or InboxFailed),
	// with a note, and forgets its text.
	FinishWhatsApp(ctx context.Context, id string, state InboxState, note string, now time.Time) error

	// KeepWhatsAppSent keeps a message RAK sent, by WhatsApp's ID.
	KeepWhatsAppSent(ctx context.Context, s WhatsAppSent) error
	// SetWhatsAppStatus keeps what the webhook said became of a message RAK
	// sent: false where RAK kept no such message.
	SetWhatsAppStatus(ctx context.Context, id, status, errText string) (bool, error)
	// WhatsAppSentSince is how many messages were sent to the number since,
	// of those whose ref begins with refPrefix.
	WhatsAppSentSince(ctx context.Context, phone, refPrefix string, since time.Time) (int, error)
	// SetMomentWhatsApp keeps whether a moment was told on WhatsApp, and why
	// not where it was not.
	SetMomentWhatsApp(ctx context.Context, messageID int64, sent bool, note string) error
	// PruneWhatsApp forgets what is done with by before: messages handled,
	// messages sent, and codes and sign-ins expired.
	PruneWhatsApp(ctx context.Context, before time.Time) error
}

// WhatsAppNumber is a number linked to an account.
type WhatsAppNumber struct {
	// Phone is digits alone, its country's code first (919876543210).
	Phone  string `json:"-"`
	UserID string `json:"user_id"`
	// ProjectID is the project its messages go to; "" for none chosen.
	ProjectID       string     `json:"project_id,omitempty"`
	OptedOut        bool       `json:"opted_out"`
	LastInboundAt   *time.Time `json:"last_inbound_at,omitempty"`
	CreditsWarnedAt *time.Time `json:"-"`
	LinkedAt        time.Time  `json:"linked_at"`
}

// WhatsAppOnlySub is the users.google_sub prefix of an account a WhatsApp
// number made: it has no Google sign-in, and its email is "".
const WhatsAppOnlySub = "whatsapp:"

// IsWhatsAppOnly says the account was made by a WhatsApp number, and has no
// other way in.
func (u User) IsWhatsAppOnly() bool {
	return len(u.GoogleSub) > len(WhatsAppOnlySub) && u.GoogleSub[:len(WhatsAppOnlySub)] == WhatsAppOnlySub
}

// LinkOutcome is what came of a link code sent from WhatsApp.
type LinkOutcome string

const (
	// LinkDone: the number is the account's now.
	LinkDone LinkOutcome = "linked"
	// LinkAlready: the number was the account's already.
	LinkAlready LinkOutcome = "already"
	// LinkTaken: the number is another account's, which has a way in of its
	// own (Google) or apps of its own: it is left as it is.
	LinkTaken LinkOutcome = "taken"
	// LinkBadCode: no such code, or it ran out.
	LinkBadCode LinkOutcome = "bad_code"
)

// InboundKind is what a message received is.
type InboundKind string

const (
	InboundText  InboundKind = "text"  // words
	InboundReply InboundKind = "reply" // a tap of one of RAK's buttons or list rows
	InboundOther InboundKind = "other" // anything else: a photo, a voice note, a location
)

// InboxState is where a message received is.
type InboxState string

const (
	InboxPending InboxState = "pending"
	InboxWorking InboxState = "working"
	InboxDone    InboxState = "done"
	// InboxDropped: over the number's limits, or queued too long.
	InboxDropped InboxState = "dropped"
	InboxFailed  InboxState = "failed"
)

// MaxWhatsAppText is the most of a WhatsApp message's words RAK keeps, in
// characters, received or held while RAK asks which app it is for: a whole
// spec pasted in, as long as the web takes (web.MaxMessage).
const MaxWhatsAppText = 20000

// WhatsAppInbound is a message received.
type WhatsAppInbound struct {
	// ID is WhatsApp's (wamid…).
	ID    string
	Phone string
	// Name is the person's WhatsApp profile name.
	Name string
	Kind InboundKind
	// Text is the words; a reply's is its button's title.
	Text string
	// ReplyID is the ID of the button or row tapped.
	ReplyID string
	// SentAt is when WhatsApp says it was sent; ReceivedAt when RAK had it.
	SentAt     *time.Time
	ReceivedAt time.Time
	State      InboxState
	Attempts   int
}

// WhatsAppLimits are how many messages a number may send before the rest are
// dropped.
type WhatsAppLimits struct {
	PerMinute int
	PerHour   int
}

// EnqueueOutcome is what came of a message received.
type EnqueueOutcome string

const (
	Enqueued  EnqueueOutcome = "queued"
	Duplicate EnqueueOutcome = "duplicate" // its ID was had before
	// Limited: over the number's limits, kept as dropped. FirstLimited is
	// the first so in the minute, which the person is told of.
	Limited      EnqueueOutcome = "limited"
	FirstLimited EnqueueOutcome = "first_limited"
)

// WhatsAppSent is a message RAK sent.
type WhatsAppSent struct {
	ID    string
	Phone string
	// Kind is the message's kind (text, buttons, list, cta, template).
	Kind string
	// Ref is what it was for: MomentRef's, "answer", "signin".
	Ref    string
	Status string
	// At is when it was sent; now where zero.
	At time.Time
}

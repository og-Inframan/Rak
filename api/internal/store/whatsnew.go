package store

import (
	"context"
	"time"
)

// What's new (api/internal/whatsnew): the customer-facing lines RAK ships,
// told to every customer once, by email and on WhatsApp, when the release
// that brings them is served.
//
// A release's new lines are one batch (TellWhatsNew): an entry is in the
// first batch of a release that has it, and in no later one. Each account
// and channel of a batch is claimed before its message is sent
// (KeepWhatsNew), so it goes once whichever replica sends it and however
// often the release's webhook comes.
//
// WhatsNew is not part of Store, as Notifications is not: the stores only for
// tests of other things need none of it. Postgres has it.
type WhatsNew interface {
	// TellWhatsNew keeps, as one batch, the entries given that no batch told
	// before, in the order given, with revision (0 for none known): the
	// batch, and false where every entry was told before (no batch is made).
	// Two callers at once make one batch of an entry.
	TellWhatsNew(ctx context.Context, entries []WhatsNewEntry, revision int, now time.Time) (WhatsNewBatch, bool, error)
	// WhatsNewBatchesSince is every batch started at or after since, oldest
	// first.
	WhatsNewBatchesSince(ctx context.Context, since time.Time) ([]WhatsNewBatch, error)
	// WhatsNewCandidates is up to limit accounts the batch has no row of on
	// channel yet, made by the batch's start: for email those with an
	// address, for WhatsApp those with a number linked. Oldest first.
	WhatsNewCandidates(ctx context.Context, batchID int64, channel WhatsNewChannel, limit int) ([]WhatsNewRecipient, error)
	// KeepWhatsNew keeps what the batch is for the account on channel:
	// WhatsNewSending (claimed, its first attempt counted) or WhatsNewSkipped,
	// with why. false where it has a row already, which is left as it is.
	KeepWhatsNew(ctx context.Context, batchID int64, userID string, channel WhatsNewChannel, state WhatsNewState, note string, now time.Time) (bool, error)
	// RetryWhatsNew claims up to limit of the batch's failed rows on channel
	// tried fewer than maxAttempts times and last tried at or before
	// triedBy, each claimed with its attempt counted, and returns them.
	RetryWhatsNew(ctx context.Context, batchID int64, channel WhatsNewChannel, maxAttempts int, triedBy, now time.Time, limit int) ([]WhatsNewRecipient, error)
	// FinishWhatsNew ends a claimed row: WhatsNewSent, WhatsNewSkipped or
	// WhatsNewFailed, with why.
	FinishWhatsNew(ctx context.Context, batchID int64, userID string, channel WhatsNewChannel, state WhatsNewState, note string, now time.Time) error
	// WhatsNewEmailsSince is how many emails of what's new were sent, or are
	// being sent, since.
	WhatsNewEmailsSince(ctx context.Context, since time.Time) (int, error)
	// WhatsNewTally is how many of the batch's rows there are, by channel and
	// state.
	WhatsNewTally(ctx context.Context, batchID int64) (map[WhatsNewChannel]map[WhatsNewState]int, error)
}

// WhatsNewEntry is one line of what's new, by its stable ID.
type WhatsNewEntry struct {
	ID   string
	Line string
}

// WhatsNewBatch is one release's news.
type WhatsNewBatch struct {
	ID int64
	// Entries are the entries' IDs; Lines their lines as they were told, in
	// the order the message lists them.
	Entries []string
	Lines   []string
	// Revision is Inframan's revision of the release that brought it; 0 for
	// none known.
	Revision  int
	StartedAt time.Time
}

// WhatsNewChannel is a way what's new reaches a customer.
type WhatsNewChannel string

const (
	WhatsNewEmail    WhatsNewChannel = "email"
	WhatsNewWhatsApp WhatsNewChannel = "whatsapp"
)

// WhatsNewState is where a batch is for an account on a channel.
type WhatsNewState string

const (
	WhatsNewSending WhatsNewState = "sending" // claimed: never sent again, whatever came of it
	WhatsNewSent    WhatsNewState = "sent"
	WhatsNewSkipped WhatsNewState = "skipped" // not sent, and why in its note
	WhatsNewFailed  WhatsNewState = "failed"  // tried again later, a few times
)

// WhatsNewRecipient is an account a batch may be sent to, with what decides
// whether it is.
type WhatsNewRecipient struct {
	UserID string
	// Email is the account's address ("" for a WhatsApp-only account), and
	// EmailNotices whether it gets RAK's emails (it turned them off, or
	// unsubscribed).
	Email        string
	EmailNotices bool
	// Phone is its WhatsApp number ("" for none); OptedOut says it sent
	// "stop"; LastInboundAt is its newest message, which opens WhatsApp's 24
	// hours.
	Phone         string
	OptedOut      bool
	LastInboundAt *time.Time
	// Attempts is how many times the batch was tried for it on the channel,
	// this one counted; 0 for a candidate not claimed yet.
	Attempts int
}

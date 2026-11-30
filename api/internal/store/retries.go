package store

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Retry: the customer, or RAK's staff on their behalf, asks the planner again
// for its answer to the project's last message: the customer's own words (or
// their answers, their palette choice, the app they attached) are sent again,
// never kept again, and the planner's new answer takes the place of the one
// before. Only the last exchange of a project is retried, one retry at a
// time, and never while its answer is being written or while a build runs
// from what it proposed.
//
// The answer replaced is kept, each of its messages marked replaced by the
// retry (Message.ReplacedAt, ReplacedBy), so RAK's admin console can show
// what it was; every other read of the transcript leaves it out, so neither
// the customer, nor the planner (its seed), nor the cards' rules see it. The
// specs and changes it proposed are superseded as the retry begins: no Build
// or Apply of a replaced answer's card can be pressed.
//
// Retries are not part of Store, as Admin is not: Postgres has them.

// RetryStatus is where a retry is.
type RetryStatus string

const (
	RetryRunning  RetryStatus = "running"  // the planner is answering again
	RetryAnswered RetryStatus = "answered" // its answer is kept (ReplyID)
	RetryFailed   RetryStatus = "failed"   // it ended with no answer, or ran out of time
)

// ChatRetry is a retry of a project's last message.
type ChatRetry struct {
	ID        int64  `json:"id"`
	ProjectID string `json:"project_id"`
	UserID    string `json:"-"`
	// MessageID is the customer's message asked again.
	MessageID int64 `json:"message_id"`
	// ByAdmin says one of RAK's admins asked, on the customer's behalf:
	// AdminEmail is who, and RAK pays for the answer.
	ByAdmin    bool   `json:"by_admin"`
	AdminID    string `json:"-"`
	AdminEmail string `json:"admin_email,omitempty"`
	// AfterMessageID is the newest message of the transcript as it began.
	AfterMessageID int64       `json:"after_message_id"`
	Status         RetryStatus `json:"status"`
	// ReplyID is the planner's answer it got; 0 for none.
	ReplyID    int64      `json:"reply_id,omitempty"`
	CostMicros int64      `json:"cost_micros"`
	StartedAt  time.Time  `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}

// Exchange is a project's last exchange: the customer's newest message, what
// came after it, and its newest retry.
type Exchange struct {
	// Message is the customer's newest message.
	Message Message
	// After is every message after it still in the transcript (replaced ones
	// left out), oldest first, at most MaxExchangeAfter.
	After []Message
	// Retry is the newest retry of Message; nil where it was never retried.
	Retry *ChatRetry
	// Proposals are the specs and changes proposed since Message was kept,
	// and the specs built with a design made since: what its answer
	// proposed, and what came of each.
	Specs   []Spec
	Changes []ChangeRequest
}

// MaxExchangeAfter is the most messages after the customer's last that
// LastExchange reads.
const MaxExchangeAfter = 500

// RetryStart is a retry as it begins, as the web API read the exchange.
type RetryStart struct {
	ProjectID string
	// MessageID is the customer's last message, and Through the newest
	// message read of the exchange (RAK's notices aside, which a build
	// writes whenever it moves on): anything kept since is the transcript
	// moving on, and the retry is refused (ErrRetryMoved).
	MessageID int64
	Through   int64
	// Replace is the messages of the answer the retry replaces: each is
	// marked replaced, where it is after MessageID and not replaced yet.
	Replace    []int64
	ByAdmin    bool
	AdminID    string
	AdminEmail string
	// StaleBefore: a retry of the project's still running that began before
	// it is taken for lost (its process stopped) and ended failed.
	StaleBefore time.Time
}

// The retries refused, each an ErrConflict.
var (
	// ErrRetryRunning: a retry of the project runs already.
	ErrRetryRunning = fmt.Errorf("%w: a retry of the project runs", ErrConflict)
	// ErrRetryMoved: the customer's last message is another, or the
	// transcript has moved on since it was read.
	ErrRetryMoved = fmt.Errorf("%w: the conversation moved on", ErrConflict)
	// ErrRetryAccepted: what the answer proposed was accepted, and is built
	// or being built.
	ErrRetryAccepted = fmt.Errorf("%w: the answer's proposal was accepted", ErrConflict)
)

// IsRetryRefusal says err is one of the refusals of StartRetry.
func IsRetryRefusal(err error) bool {
	return errors.Is(err, ErrRetryRunning) || errors.Is(err, ErrRetryMoved) || errors.Is(err, ErrRetryAccepted)
}

// ChatRetries is the store's retries.
type ChatRetries interface {
	// LastExchange is the project's last exchange; ErrNotFound where the
	// customer has said nothing yet.
	LastExchange(ctx context.Context, projectID string) (Exchange, error)
	// StartRetry begins a retry, in one transaction with the project's row
	// taken: a retry still running that began before StaleBefore is ended
	// failed; the retry is refused where another runs (ErrRetryRunning),
	// where the customer's last message is not MessageID or a message
	// newer than Through was kept (ErrRetryMoved), or where a spec or change
	// the answer proposed was accepted (ErrRetryAccepted); the answer's
	// messages (Replace) are marked replaced, the specs and changes it
	// proposed that are still proposed are superseded (a project whose spec
	// it proposed goes back to chatting where no spec is proposed after),
	// and the retry is kept, running.
	StartRetry(ctx context.Context, in RetryStart) (ChatRetry, error)
	// FinishRetry ends a retry: answered with the planner's answer (replyID)
	// or failed, and what the answer cost. One ended already is left.
	FinishRetry(ctx context.Context, id int64, status RetryStatus, replyID, costMicros int64) error
	// RunningRetry is the project's retry running, begun at or after since;
	// ok is false for none.
	RunningRetry(ctx context.Context, projectID string, since time.Time) (r ChatRetry, ok bool, err error)
	// RetriesOf is the project's retries, oldest first, its newest limit
	// (0 is all).
	RetriesOf(ctx context.Context, projectID string, limit int) ([]ChatRetry, error)
	// MessagesWithReplaced is Messages with the messages retries replaced
	// in their places, each marked: the admin console's read.
	MessagesWithReplaced(ctx context.Context, projectID string, limit int) ([]Message, error)
}

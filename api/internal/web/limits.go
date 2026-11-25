package web

import (
	"context"
	"sync"
	"time"

	"github.com/og-inframan/rak/api/internal/store"
)

// customerMessages counts what a customer has sent across replicas: the
// Postgres store's count of their messages.
type customerMessages interface {
	CustomerMessagesSince(ctx context.Context, userID string, since time.Time) (int, time.Time, error)
}

// messageLimit is a customer's messages an hour, counted from the store where
// it can, else in this process alone.
type messageLimit struct {
	store customerMessages
	max   int
	now   func() time.Time

	mu   sync.Mutex
	sent map[string][]time.Time
}

func newMessageLimit(st store.Store, max int, now func() time.Time) *messageLimit {
	l := &messageLimit{max: max, now: now, sent: map[string][]time.Time{}}
	if c, ok := st.(customerMessages); ok {
		l.store = c
	}
	return l
}

// allow says whether the customer may send a message now and, if not, how
// long until they may. An allowed message is counted when the store keeps it.
func (l *messageLimit) allow(ctx context.Context, userID string) (bool, time.Duration, error) {
	now := l.now()
	since := now.Add(-time.Hour)
	if l.store != nil {
		n, oldest, err := l.store.CustomerMessagesSince(ctx, userID, since)
		if err != nil {
			return false, 0, err
		}
		if n < l.max {
			return true, 0, nil
		}
		return false, waitFor(oldest.Add(time.Hour).Sub(now)), nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	kept := l.sent[userID][:0]
	for _, t := range l.sent[userID] {
		if t.After(since) {
			kept = append(kept, t)
		}
	}
	l.sent[userID] = kept
	if len(kept) >= l.max {
		return false, waitFor(kept[0].Add(time.Hour).Sub(now)), nil
	}
	l.sent[userID] = append(kept, now)
	return true, 0, nil
}

func waitFor(d time.Duration) time.Duration {
	if d < time.Second {
		return time.Second
	}
	return d
}

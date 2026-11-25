package kit

import (
	"context"
	"sync"
	"time"
)

// Quota counts what each app used a UTC day. Take adds n of kind to the
// app's count for day and says whether it stays within limit; one that would
// pass it adds nothing. The Postgres one is a row an app, kind and day
// (kit_usage), what billing will read.
type Quota interface {
	Take(ctx context.Context, slug, kind string, n, limit int64, day time.Time) (ok bool, err error)
}

// The kinds counted.
const (
	KindOTP    = "otp_sms"
	KindSignIn = "sign_in"
	KindUpload = "upload_bytes"
)

// MemoryQuota is Quota in memory, for tests.
type MemoryQuota struct {
	mu   sync.Mutex
	used map[string]int64
}

func (q *MemoryQuota) Take(_ context.Context, slug, kind string, n, limit int64, day time.Time) (bool, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.used == nil {
		q.used = map[string]int64{}
	}
	k := slug + "|" + kind + "|" + day.UTC().Format("2006-01-02")
	if q.used[k]+n > limit {
		return false, nil
	}
	q.used[k] += n
	return true, nil
}

// Used is what the app used of kind on day.
func (q *MemoryQuota) Used(slug, kind string, day time.Time) int64 {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.used[slug+"|"+kind+"|"+day.UTC().Format("2006-01-02")]
}

// limiter is a fixed-window count of tries a key (a phone, an address), in
// memory: the kit runs one replica, and a restart forgets at most a window.
type limiter struct {
	mu  sync.Mutex
	now func() time.Time
	hit map[string][]time.Time
}

func newLimiter(now func() time.Time) *limiter {
	return &limiter{now: now, hit: map[string][]time.Time{}}
}

// allow records a try of key and says whether it is within max a window;
// wait is how long until the oldest try leaves it.
func (l *limiter) allow(key string, max int, window time.Duration) (ok bool, wait time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	kept := l.hit[key][:0]
	for _, t := range l.hit[key] {
		if now.Sub(t) < window {
			kept = append(kept, t)
		}
	}
	if len(kept) >= max {
		l.hit[key] = kept
		return false, window - now.Sub(kept[0])
	}
	l.hit[key] = append(kept, now)
	return true, 0
}

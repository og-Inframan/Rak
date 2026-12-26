package kit

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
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
	KindVideo  = "video_bytes"
)

// dayOf is the UTC day a moment is in, as kit_usage writes it.
func dayOf(t time.Time) string { return t.UTC().Format("2006-01-02") }

// MemoryQuota is Quota in memory, for tests.
type MemoryQuota struct {
	mu   sync.Mutex
	used map[string]int64
}

func (q *MemoryQuota) Take(_ context.Context, slug, kind string, n, limit int64, day time.Time) (bool, error) {
	if n < 0 {
		return false, fmt.Errorf("kit: a quota cannot take %d", n)
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.used == nil {
		q.used = map[string]int64{}
	}
	k := slug + "|" + kind + "|" + dayOf(day)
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
	return q.used[slug+"|"+kind+"|"+dayOf(day)]
}

// PostgresQuota is Quota in kit_usage: a row an app, kind and UTC day.
type PostgresQuota struct {
	pool *pgxpool.Pool
}

// NewPostgresQuota counts in the database pool is of (migrated: Migrate).
func NewPostgresQuota(pool *pgxpool.Pool) *PostgresQuota { return &PostgresQuota{pool: pool} }

// Take adds n to the day's count in one statement: the row made, or added
// to only where the sum stays within limit, so two takes at once never pass
// it together.
func (q *PostgresQuota) Take(ctx context.Context, slug, kind string, n, limit int64, day time.Time) (bool, error) {
	switch {
	case n < 0:
		return false, fmt.Errorf("kit: a quota cannot take %d", n)
	case n > limit:
		return false, nil
	case n == 0:
		return true, nil
	}
	var total int64
	err := q.pool.QueryRow(ctx, `INSERT INTO kit_usage (slug, kind, day, n) VALUES ($1, $2, $3::date, $4)
		ON CONFLICT (slug, kind, day) DO UPDATE SET n = kit_usage.n + EXCLUDED.n, updated_at = now()
			WHERE kit_usage.n + EXCLUDED.n <= $5
		RETURNING n`, slug, kind, dayOf(day), n, limit).Scan(&total)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil // the row is there, and the sum would pass the limit
	}
	if err != nil {
		return false, fmt.Errorf("kit: the %s quota of %q could not be counted: %w", kind, slug, err)
	}
	return true, nil
}

// Used is what the app used of kind on day.
func (q *PostgresQuota) Used(ctx context.Context, slug, kind string, day time.Time) (int64, error) {
	var n int64
	err := q.pool.QueryRow(ctx, "SELECT n FROM kit_usage WHERE slug = $1 AND kind = $2 AND day = $3::date",
		slug, kind, dayOf(day)).Scan(&n)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	return n, err
}

// limitOf is an app's allowance a day of kind.
func (s *Server) limitOf(kind string) int64 {
	switch kind {
	case KindOTP:
		return s.cfg.Quotas.OTPs
	case KindSignIn:
		return s.cfg.Quotas.SignIns
	case KindUpload:
		return s.cfg.Quotas.UploadBytes
	case KindVideo:
		return s.cfg.Quotas.VideoBytes
	}
	return 0
}

// quotaRefusal is a take the quota refused: the sentence that says which
// allowance and when it starts again, and how long until then.
type quotaRefusal struct {
	words      string
	retryAfter time.Duration
}

// takeQuota counts n of kind against the app's allowance today: a refusal
// where it would pass it (nothing counted), an error where the count could
// not be kept.
func (s *Server) takeQuota(ctx context.Context, slug, kind string, n int64) (*quotaRefusal, error) {
	now := s.cfg.Now()
	limit := s.limitOf(kind)
	ok, err := s.quota.Take(ctx, slug, kind, n, limit, now)
	if err != nil {
		return nil, err
	}
	if ok {
		return nil, nil
	}
	midnight := time.Date(now.UTC().Year(), now.UTC().Month(), now.UTC().Day()+1, 0, 0, 0, 0, time.UTC)
	wait := midnight.Sub(now)
	again := "from midnight UTC, " + inWords(wait)
	var words string
	switch kind {
	case KindOTP:
		words = "This app has sent the " + commas(limit) + " one-time codes RAK Kit gives it a day. More can be sent " + again + "."
	case KindSignIn:
		words = "This app has started the " + commas(limit) + " sign-ins RAK Kit gives it a day. More can start " + again + "."
	case KindUpload, KindVideo:
		words = "This file would take this app past the " + sizeInWords(limit) + " of uploads RAK Kit gives it a day. More can be uploaded " + again + "."
	default:
		words = "This app has used what RAK Kit gives it a day. It starts again " + again + "."
	}
	return &quotaRefusal{words: words, retryAfter: wait}, nil
}

// useQuota counts n of kind against the app's allowance today, and is
// false once the refusal is written: 429 quota_reached, with the sentence
// and retry_after (seconds), where it would pass the allowance; 503
// unavailable where the count could not be kept.
func (s *Server) useQuota(w http.ResponseWriter, r *http.Request, slug, kind string, n int64) bool {
	refused, err := s.takeQuota(r.Context(), slug, kind, n)
	if err != nil {
		s.log.Error("kit: a quota could not be counted", "slug", slug, "kind", kind, "error", err.Error())
		writeError(w, http.StatusServiceUnavailable, "unavailable", "RAK Kit could not count this app's use just now. Try again in a moment.")
		return false
	}
	if refused != nil {
		secs := retryAfterSeconds(refused.retryAfter)
		w.Header().Set("Retry-After", secs)
		n, _ := strconv.ParseInt(secs, 10, 64)
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": refused.words, "code": "quota_reached", "retry_after": n})
		return false
	}
	return true
}

// retryAfterSeconds is a wait as a Retry-After header says it: whole
// seconds, rounded up, 1 at least.
func retryAfterSeconds(d time.Duration) string {
	secs := int64(math.Ceil(d.Seconds()))
	if secs < 1 {
		secs = 1
	}
	return strconv.FormatInt(secs, 10)
}

// inWords is how long d is, as a sentence ends: "in 3 minutes", "in about
// 5 hours".
func inWords(d time.Duration) string {
	minutes := int64(math.Ceil(d.Minutes()))
	switch {
	case minutes <= 1:
		return "in a minute"
	case minutes < 60:
		return "in " + strconv.FormatInt(minutes, 10) + " minutes"
	}
	hours := int64(math.Round(float64(minutes) / 60))
	if hours <= 1 {
		return "in about an hour"
	}
	return "in about " + strconv.FormatInt(hours, 10) + " hours"
}

// commas is n with a comma between each three digits: 2,000.
func commas(n int64) string {
	s := strconv.FormatInt(n, 10)
	neg := ""
	if n < 0 {
		neg, s = "-", s[1:]
	}
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return neg + s
}

// sizeInWords is a number of bytes as a person reads it: 200 MiB.
func sizeInWords(n int64) string {
	switch {
	case n >= 1<<20 && n%(1<<20) == 0:
		return commas(n>>20) + " MiB"
	case n >= 1<<10 && n%(1<<10) == 0:
		return commas(n>>10) + " KiB"
	}
	return commas(n) + " bytes"
}

// limiter is a fixed-window count of tries a key (a phone, an address), in
// this process alone: the memory Limits, for tests and a kit of one replica.
type limiter struct {
	mu  sync.Mutex
	now func() time.Time
	hit map[string][]time.Time
}

func newLimiter(now func() time.Time) *limiter {
	return &limiter{now: now, hit: map[string][]time.Time{}}
}

// tries is how many tries of key are within the window.
func (l *limiter) tries(key string, window time.Duration) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	n := 0
	for _, t := range l.hit[key] {
		if now.Sub(t) < window {
			n++
		}
	}
	return n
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

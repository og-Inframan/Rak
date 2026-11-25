package kit

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestTheMemoryQuota(t *testing.T) {
	q := &MemoryQuota{}
	testQuota(t, q, q.Used)
}

// testQuota is what every Quota does: it takes within the limit, refuses
// the take that would pass it (counting nothing of it), and counts each app,
// kind and UTC day apart.
func testQuota(t *testing.T, q Quota, used func(slug, kind string, day time.Time) int64) {
	t.Helper()
	ctx := context.Background()
	day := time.Date(2026, 11, 25, 23, 30, 0, 0, time.FixedZone("IST", 5*3600+1800)) // 18:00 UTC
	take := func(slug, kind string, n, limit int64, at time.Time) bool {
		t.Helper()
		ok, err := q.Take(ctx, slug, kind, n, limit, at)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	for i := 0; i < 3; i++ {
		if !take("bakery", KindSignIn, 1, 3, day) {
			t.Fatalf("take %d of 3 refused", i+1)
		}
	}
	if take("bakery", KindSignIn, 1, 3, day) {
		t.Fatal("the take that would pass the limit is allowed")
	}
	if n := used("bakery", KindSignIn, day); n != 3 {
		t.Fatalf("counted %d, want 3: a refused take counts nothing", n)
	}
	// Bytes: within, then one that would pass, which adds nothing, then one
	// that fits what is left.
	if !take("bakery", KindUpload, 150, 200, day) || take("bakery", KindUpload, 60, 200, day) || !take("bakery", KindUpload, 50, 200, day) {
		t.Fatal("upload bytes are not held to the limit exactly")
	}
	if n := used("bakery", KindUpload, day); n != 200 {
		t.Fatalf("bytes counted %d, want 200", n)
	}
	if take("bakery", KindUpload, 1, 200, day) {
		t.Fatal("a byte past the limit is allowed")
	}
	// A take larger than the whole limit, on a day with nothing yet.
	if take("cafe", KindUpload, 201, 200, day) || used("cafe", KindUpload, day) != 0 {
		t.Fatal("a take larger than the limit is counted")
	}
	// Another app, another kind, and the next UTC day are counted apart.
	if !take("cafe", KindSignIn, 1, 3, day) || !take("bakery", KindOTP, 1, 3, day) {
		t.Fatal("another app or kind shares the count")
	}
	tomorrow := day.Add(7 * time.Hour) // 01:00 UTC on the 26th
	if !take("bakery", KindSignIn, 1, 3, tomorrow) || used("bakery", KindSignIn, tomorrow) != 1 {
		t.Fatal("the next UTC day starts again")
	}
	if !take("bakery", KindSignIn, 0, 3, day) {
		t.Fatal("taking nothing is refused")
	}
	if _, err := q.Take(ctx, "bakery", KindSignIn, -1, 3, day); err == nil {
		t.Fatal("a negative take is not an error")
	}
}

func TestAQuotaReachedIsSaidInWords(t *testing.T) {
	at := time.Date(2026, 11, 25, 21, 0, 0, 0, time.UTC)
	s := New(Config{KeySecret: testSecret, Quotas: Quotas{OTPs: 1, SignIns: 2000, UploadBytes: 200 << 20}, Now: func() time.Time { return at }}, Deps{})
	use := func(kind string, n int64) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		ok := s.useQuota(rec, httptest.NewRequest(http.MethodPost, "/v1/x", nil), "bakery", kind, n)
		if ok != (rec.Code == http.StatusOK) {
			t.Fatalf("useQuota said %v and answered %d", ok, rec.Code)
		}
		return rec
	}
	if rec := use(KindOTP, 1); rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Fatalf("within the quota: %d %q", rec.Code, rec.Body.String())
	}
	rec := use(KindOTP, 1)
	var body map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if rec.Code != http.StatusTooManyRequests || body["code"] != "quota_reached" || rec.Header().Get("Retry-After") != "10800" || body["retry_after"] != float64(10800) {
		t.Fatalf("over the quota: %d %v %q", rec.Code, body, rec.Header().Get("Retry-After"))
	}
	if words := body["error"].(string); words != "This app has sent the 1 one-time codes RAK Kit gives it a day. More can be sent from midnight UTC, in about 3 hours." {
		t.Fatalf("said %q", words)
	}
	rec = use(KindUpload, 201<<20)
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if !strings.Contains(body["error"].(string), "past the 200 MiB of uploads") {
		t.Fatalf("said %q", body["error"])
	}
	s2 := New(Config{KeySecret: testSecret, Quotas: Quotas{SignIns: 1}, Now: func() time.Time { return at }}, Deps{})
	use2 := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		s2.useQuota(rec, httptest.NewRequest(http.MethodPost, "/v1/x", nil), "bakery", KindSignIn, 1)
		return rec
	}
	use2()
	_ = json.Unmarshal(use2().Body.Bytes(), &body)
	if !strings.Contains(body["error"].(string), "started the 1 sign-ins") {
		t.Fatalf("said %q", body["error"])
	}
	if s2.cfg.Quotas.OTPs != DefaultQuotas.OTPs || s2.cfg.Quotas.UploadBytes != DefaultQuotas.UploadBytes {
		t.Fatalf("a quota of 0 is not the default: %+v", s2.cfg.Quotas)
	}
}

type failingQuota struct{}

func (failingQuota) Take(context.Context, string, string, int64, int64, time.Time) (bool, error) {
	return false, context.DeadlineExceeded
}

func TestAQuotaThatCannotBeCountedIsUnavailable(t *testing.T) {
	s := New(Config{KeySecret: testSecret}, Deps{Quota: failingQuota{}})
	rec := httptest.NewRecorder()
	if s.useQuota(rec, httptest.NewRequest(http.MethodPost, "/v1/x", nil), "bakery", KindOTP, 1) || rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("%d", rec.Code)
	}
}

func TestWordsOfNumbersAndTimes(t *testing.T) {
	for n, want := range map[int64]string{0: "0", 7: "7", 999: "999", 1000: "1,000", 2000: "2,000", 1234567: "1,234,567", -1500: "-1,500"} {
		if got := commas(n); got != want {
			t.Errorf("commas(%d) = %q", n, got)
		}
	}
	for n, want := range map[int64]string{200 << 20: "200 MiB", 10 << 10: "10 KiB", 1500: "1,500 bytes", 1 << 20: "1 MiB"} {
		if got := sizeInWords(n); got != want {
			t.Errorf("sizeInWords(%d) = %q", n, got)
		}
	}
	for d, want := range map[time.Duration]string{
		10 * time.Second: "in a minute", 5 * time.Minute: "in 5 minutes", 59 * time.Minute: "in 59 minutes",
		61 * time.Minute: "in about an hour", 179 * time.Minute: "in about 3 hours", 23 * time.Hour: "in about 23 hours",
	} {
		if got := inWords(d); got != want {
			t.Errorf("inWords(%v) = %q, want %q", d, got, want)
		}
	}
	if retryAfterSeconds(0) != "1" || retryAfterSeconds(1500*time.Millisecond) != "2" {
		t.Fatal("Retry-After is whole seconds, rounded up, 1 at least")
	}
}

func TestTheLimiter(t *testing.T) {
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	l := newLimiter(func() time.Time { return now })
	if ok, _ := l.allow("p", 2, time.Minute); !ok {
		t.Fatal()
	}
	now = now.Add(10 * time.Second)
	if ok, _ := l.allow("p", 2, time.Minute); !ok {
		t.Fatal()
	}
	if ok, wait := l.allow("p", 2, time.Minute); ok || wait != 50*time.Second {
		t.Fatalf("the third try within the window: %v %v", ok, wait)
	}
	now = now.Add(51 * time.Second)
	if ok, _ := l.allow("p", 2, time.Minute); !ok {
		t.Fatal("the oldest try left the window")
	}
}

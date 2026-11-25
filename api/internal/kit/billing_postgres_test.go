package kit

import (
	"context"
	"log/slog"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/og-inframan/rak/api/internal/plans"
)

// Plans and credits in the kit, on Postgres: test numbers read from RAK's
// project_test_numbers, a code's row ID, and a test number's wrong tries
// counted by every replica together.

// addTestNumber keeps a test number of the project slug as RAK's api keeps
// it: the number's 10 digits, and the code's hash made with them.
func addTestNumber(t *testing.T, pool *pgxpool.Pool, slug, phone, code string) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), `INSERT INTO project_test_numbers (project_id, phone, code_hash)
		SELECT id, $2, $3 FROM projects WHERE slug = $1`, slug, phone, TestCodeHash(testKeySecret, slug, phone, code)); err != nil {
		t.Fatal(err)
	}
}

func TestThePostgresTestNumbers(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	addProject(t, pool, "bakery", "https://bakery.example")
	addProject(t, pool, "salon", "https://salon.example")
	// The api keeps a number as NormalizePhone gives it, its 10 digits.
	addTestNumber(t, pool, "bakery", "9876543210", "424242")
	addTestNumber(t, pool, "salon", "9876543210", "135790")
	numbers := NewPostgresTestNumbers(pool)

	n, ok, err := numbers.TestNumber(ctx, "bakery", "9876543210")
	if err != nil || !ok || !testCodeMatches(testKeySecret, "bakery", "9876543210", n, "424242") {
		t.Fatalf("bakery's test number: %+v %v %v", n, ok, err)
	}
	n, ok, err = numbers.TestNumber(ctx, "salon", "9876543210")
	if err != nil || !ok || !testCodeMatches(testKeySecret, "salon", "9876543210", n, "135790") {
		t.Fatalf("salon's test number: %+v %v %v", n, ok, err)
	}
	if testCodeMatches(testKeySecret, "salon", "9876543210", n, "424242") {
		t.Fatal("bakery's code opens salon's number")
	}
	for _, q := range [][2]string{{"bakery", "9123456789"}, {"nobody", "9876543210"}} {
		if _, ok, err := numbers.TestNumber(ctx, q[0], q[1]); err != nil || ok {
			t.Errorf("%s's %s: %v %v, want none", q[0], q[1], ok, err)
		}
	}
}

func TestPostgresKeepsACodesRowID(t *testing.T) {
	pool := testOTPPool(t)
	st := NewPostgresOTPStore(pool)
	ctx := context.Background()
	now := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)
	readID := func() *string {
		t.Helper()
		var id *string
		if err := pool.QueryRow(ctx, "SELECT id::text FROM kit_otp_codes WHERE app = 'bakery'").Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	code := OTPCode{ID: "0b8e8e1e-6f1c-4c1a-9d3e-2b7f5a1c9e01", Slug: "bakery", Phone: "+919876543210",
		Hash: codeHash(testKeySecret, "bakery", "+919876543210", "424242"), Sent: now, Expires: now.Add(otpLifetime)}
	if err := st.Put(ctx, code); err != nil {
		t.Fatal(err)
	}
	if id := readID(); id == nil || *id != code.ID {
		t.Fatalf("the row's ID: %v", id)
	}
	// A new send's code replaces the row's ID with its own.
	code.ID = "5f2d7c3a-1b4e-4a6f-8c9d-0e1f2a3b4c5d"
	if err := st.Put(ctx, code); err != nil {
		t.Fatal(err)
	}
	if id := readID(); id == nil || *id != code.ID {
		t.Fatalf("the row's ID after a new send: %v", id)
	}
	code.ID = ""
	if err := st.Put(ctx, code); err != nil {
		t.Fatal(err)
	}
	if id := readID(); id != nil {
		t.Fatalf("a code with no ID keeps %q", *id)
	}
}

func TestThePostgresLimitsCountTries(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	l := NewPostgresLimits(pool)
	rules := []limitRule{{key: "k", max: 5, window: 15 * time.Minute}}
	for i := 0; i < 3; i++ {
		if ok, _, _, _, err := l.AllowAll(ctx, rules, now.Add(time.Duration(i)*5*time.Minute)); err != nil || !ok {
			t.Fatal(ok, err)
		}
	}
	for at, want := range map[time.Duration]int{10 * time.Minute: 3, 15 * time.Minute: 2, 24 * time.Minute: 1, 25 * time.Minute: 0} {
		if n, err := l.Tries(ctx, "k", 15*time.Minute, now.Add(at)); err != nil || n != want {
			t.Errorf("tries at +%v: %d %v, want %d", at, n, err, want)
		}
	}
	if n, err := l.Tries(ctx, "other", time.Hour, now); err != nil || n != 0 {
		t.Errorf("another key: %d %v", n, err)
	}
	// The memory limits count alike.
	clock := &testClock{t: now}
	m := NewMemoryLimits(clock.Now)
	for i := 0; i < 3; i++ {
		_, _, _, _, _ = m.AllowAll(ctx, rules, clock.Now())
		clock.Advance(5 * time.Minute)
	}
	if n, _ := m.Tries(ctx, "k", 15*time.Minute, clock.Now()); n != 2 {
		t.Errorf("the memory limits at +15m: %d, want 2", n)
	}
}

// The kit as cmd/kit wires it, on Postgres: a test number signs in with its
// owner's code and is texted nothing, its wrong tries are held to five in 15
// minutes by both replicas together, and a Free app's other numbers are
// texted nothing.
func TestTestNumbersOnPostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	addProject(t, pool, "bakery", "https://bakery.example")
	addTestNumber(t, pool, "bakery", "9876543210", "424242")
	clock := &testClock{t: time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)}
	fast := newFakeFast2SMS(t)
	billing := newFakeBilling()
	replica := func() http.Handler {
		return New(Config{PublicURL: "https://kit.example", KeySecret: testKeySecret, Fast2SMSKey: testFast2SMSKey, Now: clock.Now},
			Deps{
				Apps:        NewPostgresApps(pool, billing, clock.Now),
				Quota:       NewPostgresQuota(pool),
				Limits:      NewPostgresLimits(pool),
				OTP:         NewPostgresOTPStore(pool),
				SMS:         fast.sender(0),
				Billing:     billing,
				TestNumbers: NewPostgresTestNumbers(pool),
				Log:         slog.New(slog.NewTextHandler(&lockedBuffer{}, nil)),
			}).Handler()
	}
	replicas := []*otpHarness{
		{t: t, h: replica(), clock: clock, fast: fast},
		{t: t, h: replica(), clock: clock, fast: fast},
	}
	if status, out := replicas[0].send("bakery", "", "+91 98765 43210"); status != http.StatusOK {
		t.Fatalf("send to the test number: %d %v", status, out)
	}
	if status, out := replicas[1].send("bakery", "", "9123456789"); status != http.StatusForbidden || out["code"] != "phone_codes_not_on_plan" {
		t.Fatalf("send to another number on Free: %d %v", status, out)
	}
	if n := len(fast.sent()); n != 0 {
		t.Fatalf("Fast2SMS was sent %d texts", n)
	}
	_, out := replicas[1].verify("bakery", "9876543210", "424242")
	wantJSON(t, out, map[string]any{"verified": true, "phone": "+919876543210"})

	// Wrong tries at once, across both replicas: five are tries, the rest
	// wait.
	var wg sync.WaitGroup
	var mu sync.Mutex
	statuses := map[int]int{}
	for i := 0; i < 9; i++ {
		wg.Add(1)
		go func(h *otpHarness) {
			defer wg.Done()
			status, _ := h.verify("bakery", "9876543210", "000000")
			mu.Lock()
			statuses[status]++
			mu.Unlock()
		}(replicas[i%2])
	}
	wg.Wait()
	if statuses[http.StatusOK] != 5 || statuses[http.StatusTooManyRequests] != 4 {
		t.Fatalf("nine wrong tries at once: %v, want five tries and four refused", statuses)
	}
	if status, _ := replicas[0].verify("bakery", "9876543210", "424242"); status != http.StatusTooManyRequests {
		t.Fatalf("the right code after five wrong: %d, want 429", status)
	}
	clock.Advance(testLockout)
	_, out = replicas[0].verify("bakery", "9876543210", "424242")
	wantJSON(t, out, map[string]any{"verified": true, "phone": "+919876543210"})

	// On a paid plan the owner's other numbers are texted, and charged.
	var owner string
	if err := pool.QueryRow(ctx, "SELECT user_id::text FROM projects WHERE slug = 'bakery'").Scan(&owner); err != nil {
		t.Fatal(err)
	}
	billing.setPlan(owner, plans.GoLive, clock.Now())
	clock.Advance(planLifetime)
	replicas[1].mustSend("bakery", "", "9123456789")
	var rowID string
	if err := pool.QueryRow(ctx, "SELECT id::text FROM kit_otp_codes WHERE app = 'bakery' AND phone = '+919123456789'").Scan(&rowID); err != nil {
		t.Fatal(err)
	}
	if c := billing.charged(); len(c) != 1 || c[0].UserID != owner || c[0].RefID != rowID {
		t.Fatalf("charged %+v, want the owner %s for the row %s", c, owner, rowID)
	}
}

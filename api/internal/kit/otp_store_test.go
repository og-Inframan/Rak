package kit

import (
	"bytes"
	"context"
	"fmt"
	"net/url"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// The OTP stores: one behaviour, tried on the memory store and on Postgres.

func TestTheMemoryOTPStore(t *testing.T) {
	testOTPStore(t, func(t *testing.T) OTPStore { return &MemoryOTPStore{} })
}

func TestThePostgresOTPStore(t *testing.T) {
	testOTPStore(t, func(t *testing.T) OTPStore { return NewPostgresOTPStore(testOTPPool(t)) })
}

func testOTPStore(t *testing.T, newStore func(t *testing.T) OTPStore) {
	ctx := context.Background()
	t0 := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)
	hash := func(code string) []byte { return codeHash(testKeySecret, "bakery", "+919876543210", code) }
	put := func(t *testing.T, st OTPStore, slug, phone, code string, sent time.Time) {
		t.Helper()
		if err := st.Put(ctx, OTPCode{Slug: slug, Phone: phone, Hash: codeHash(testKeySecret, slug, phone, code), Sent: sent, Expires: sent.Add(otpLifetime)}); err != nil {
			t.Fatal(err)
		}
	}
	try := func(t *testing.T, st OTPStore, slug, phone, code string, now time.Time) OTPTry {
		t.Helper()
		res, err := st.Try(ctx, slug, phone, codeHash(testKeySecret, slug, phone, code), now, otpMaxTries)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}

	t.Run("no code", func(t *testing.T) {
		st := newStore(t)
		if res := try(t, st, "bakery", "+919876543210", "123456", t0); res != (OTPTry{Expired: true}) {
			t.Errorf("a try at no code: %+v", res)
		}
	})
	t.Run("the right code, once", func(t *testing.T) {
		st := newStore(t)
		put(t, st, "bakery", "+919876543210", "123456", t0)
		if res := try(t, st, "bakery", "+919876543210", "123456", t0.Add(time.Minute)); res != (OTPTry{Verified: true}) {
			t.Errorf("the right code: %+v", res)
		}
		if res := try(t, st, "bakery", "+919876543210", "123456", t0.Add(time.Minute)); res != (OTPTry{Expired: true}) {
			t.Errorf("the right code again: %+v", res)
		}
	})
	t.Run("five tries", func(t *testing.T) {
		st := newStore(t)
		put(t, st, "bakery", "+919876543210", "123456", t0)
		for left := 4; left >= 0; left-- {
			if res := try(t, st, "bakery", "+919876543210", "654321", t0); res != (OTPTry{AttemptsLeft: left}) {
				t.Errorf("a wrong code with %d left: %+v", left, res)
			}
		}
		if res := try(t, st, "bakery", "+919876543210", "123456", t0); res != (OTPTry{Expired: true}) {
			t.Errorf("the right code after five wrong: %+v", res)
		}
	})
	t.Run("expiry", func(t *testing.T) {
		st := newStore(t)
		put(t, st, "bakery", "+919876543210", "123456", t0)
		if res := try(t, st, "bakery", "+919876543210", "123456", t0.Add(otpLifetime)); res != (OTPTry{Expired: true}) {
			t.Errorf("the right code at its expiry: %+v", res)
		}
		put(t, st, "bakery", "+919876543210", "123456", t0)
		if res := try(t, st, "bakery", "+919876543210", "123456", t0.Add(otpLifetime-time.Millisecond)); res != (OTPTry{Verified: true}) {
			t.Errorf("the right code just before its expiry: %+v", res)
		}
	})
	t.Run("a new code replaces the one before, its tries with it", func(t *testing.T) {
		st := newStore(t)
		put(t, st, "bakery", "+919876543210", "111111", t0)
		try(t, st, "bakery", "+919876543210", "000000", t0)
		try(t, st, "bakery", "+919876543210", "000000", t0)
		put(t, st, "bakery", "+919876543210", "222222", t0.Add(time.Minute))
		if res := try(t, st, "bakery", "+919876543210", "111111", t0.Add(time.Minute)); res != (OTPTry{AttemptsLeft: 4}) {
			t.Errorf("the code before: %+v", res)
		}
		if res := try(t, st, "bakery", "+919876543210", "222222", t0.Add(time.Minute)); res != (OTPTry{Verified: true}) {
			t.Errorf("the new code: %+v", res)
		}
	})
	t.Run("a code is an app's and a phone's", func(t *testing.T) {
		st := newStore(t)
		put(t, st, "bakery", "+919876543210", "123456", t0)
		put(t, st, "bakery", "+919876543211", "777777", t0)
		// Another app's try, with this app's very hash: no code of its own.
		if res, err := st.Try(ctx, "salon", "+919876543210", hash("123456"), t0, otpMaxTries); err != nil || res != (OTPTry{Expired: true}) {
			t.Errorf("another app: %+v %v", res, err)
		}
		if res := try(t, st, "bakery", "+919876543211", "123456", t0); res != (OTPTry{AttemptsLeft: 4}) {
			t.Errorf("another phone's code: %+v", res)
		}
		if res := try(t, st, "bakery", "+919876543210", "123456", t0); res != (OTPTry{Verified: true}) {
			t.Errorf("its own: %+v", res)
		}
	})
	t.Run("a send sweeps the codes that stopped working", func(t *testing.T) {
		st := newStore(t)
		put(t, st, "bakery", "+919876543210", "123456", t0)
		put(t, st, "salon", "+919876543210", "123456", t0.Add(time.Minute))
		put(t, st, "bakery", "+919876543299", "123456", t0.Add(otpLifetime))
		if n := otpRows(t, st); n != 2 {
			t.Errorf("%d codes are kept, want 2: the expired one swept", n)
		}
	})
}

// otpRows is how many codes the store keeps.
func otpRows(t *testing.T, st OTPStore) int {
	t.Helper()
	switch st := st.(type) {
	case *MemoryOTPStore:
		st.mu.Lock()
		defer st.mu.Unlock()
		return len(st.codes)
	case *postgresOTPStore:
		var n int
		if err := st.pool.QueryRow(context.Background(), "SELECT count(*) FROM kit_otp_codes").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	t.Fatalf("a store of no known kind: %T", st)
	return 0
}

func TestPostgresCountsTriesAtOnceOneByOne(t *testing.T) {
	st := NewPostgresOTPStore(testOTPPool(t))
	ctx := context.Background()
	now := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)
	phone := "+919876543210"
	if err := st.Put(ctx, OTPCode{Slug: "bakery", Phone: phone, Hash: codeHash(testKeySecret, "bakery", phone, "123456"), Sent: now, Expires: now.Add(otpLifetime)}); err != nil {
		t.Fatal(err)
	}
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		left    = map[int]int{}
		expired int
	)
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := st.Try(ctx, "bakery", phone, codeHash(testKeySecret, "bakery", phone, "000000"), now, otpMaxTries)
			if err != nil {
				t.Error(err)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			if res.Expired {
				expired++
			} else {
				left[res.AttemptsLeft]++
			}
		}()
	}
	wg.Wait()
	if expired != 15 || len(left) != 5 {
		t.Errorf("20 tries at once: %d expired and %v tries left, want 15 expired and 4, 3, 2, 1, 0 once each", expired, left)
	}
	for n := 0; n < otpMaxTries; n++ {
		if left[n] != 1 {
			t.Errorf("%d tries left was answered %d times, want once", n, left[n])
		}
	}
}

func TestPostgresKeepsTheHashAndNotTheCode(t *testing.T) {
	pool := testOTPPool(t)
	st := NewPostgresOTPStore(pool)
	ctx := context.Background()
	now := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)
	want := codeHash(testKeySecret, "bakery", "+919876543210", "424242")
	if err := st.Put(ctx, OTPCode{Slug: "bakery", Phone: "+919876543210", Hash: want, Sent: now, Expires: now.Add(otpLifetime)}); err != nil {
		t.Fatal(err)
	}
	var (
		row             string
		hash            []byte
		expires, sentAt time.Time
		attempts        int
	)
	if err := pool.QueryRow(ctx, "SELECT kit_otp_codes::text, code_hash, expires_at, sent_at, attempts FROM kit_otp_codes").Scan(&row, &hash, &expires, &sentAt, &attempts); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(hash, want) || bytes.Contains([]byte(row), []byte("424242")) {
		t.Errorf("the row is %s", row)
	}
	if !expires.Equal(now.Add(otpLifetime)) || !sentAt.Equal(now) || attempts != 0 {
		t.Errorf("the row keeps expiry %v, sent %v and %d tries", expires, sentAt, attempts)
	}
}

func TestACodeIsSentThenVerifiedOnPostgres(t *testing.T) {
	h := newOTPHarness(t, otpOptions{store: NewPostgresOTPStore(testOTPPool(t))})
	code := h.mustSend("bakery", "", "+91 98765 43210")
	_, out := h.verify("bakery", "9876543210", wrongCode(code))
	wantJSON(t, out, map[string]any{"verified": false, "attempts_left": 4})
	_, out = h.verify("salon", "9876543210", code)
	wantJSON(t, out, map[string]any{"verified": false, "expired": true})
	_, out = h.verify("bakery", "9876543210", code)
	wantJSON(t, out, map[string]any{"verified": true, "phone": "+919876543210"})
	_, out = h.verify("bakery", "9876543210", code)
	wantJSON(t, out, map[string]any{"verified": false, "expired": true})
}

// testOTPPool is a pool on a database of the test's own on the server
// RAK_TEST_DATABASE_URL names, with the codes' migrations applied
// (0002_otp.sql, then 0005_otp_id.sql, each twice: they are idempotent);
// dropped afterwards. Without it the test is skipped.
func testOTPPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	base := os.Getenv("RAK_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("RAK_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatalf("the test database server: %v", err)
	}
	name := fmt.Sprintf("rak_kit_test_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
		_ = admin.Close(context.Background())
	})
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	pool, err := pgxpool.New(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	for _, name := range []string{"migrations/0002_otp.sql", "migrations/0005_otp_id.sql"} {
		migration, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 2; i++ {
			if _, err := pool.Exec(ctx, string(migration)); err != nil {
				t.Fatalf("%s, applied %d times: %v", name, i+1, err)
			}
		}
	}
	return pool
}

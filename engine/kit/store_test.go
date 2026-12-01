package kit

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/og-inframan/rak/engine/store/pg/pgtest"
)

func TestMain(m *testing.M) { pgtest.Main(m) }

// testDB is what a test reads of a store beside its interface.
type testDB interface {
	users() int
	sessions() int
	hasSession(hash []byte) bool
	googleSub(id string) string
	insertUser(email, phone string) string
	// onlySession is the one session kept: its hash and when it ends.
	onlySession() ([]byte, time.Time)
}

// testStore is a store for a test: Postgres where RAK_TEST_DATABASE_URL
// names one, or with ENGINE_TEST_PG=1 (store/pg/pgtest's throwaway server),
// a database of the test's own each; else memory.
func testStore(t *testing.T) (Store, testDB) {
	t.Helper()
	if os.Getenv("RAK_TEST_DATABASE_URL") != "" || pgtest.Enabled() {
		pool := testPool(t)
		return NewPGStore(pool), pgDB{t: t, pool: pool}
	}
	s := NewMemStore()
	return s, memDB{s}
}

type memDB struct{ s *MemStore }

func (m memDB) users() int    { return len(m.s.Users()) }
func (m memDB) sessions() int { return m.s.Sessions() }
func (m memDB) hasSession(hash []byte) bool {
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	_, ok := m.s.sessions[string(hash)]
	return ok
}
func (m memDB) googleSub(id string) string {
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	for sub, uid := range m.s.google {
		if uid == id {
			return sub
		}
	}
	return ""
}
func (m memDB) insertUser(email, phone string) string {
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	return m.s.add(User{Email: email, Phone: phone}).ID
}
func (m memDB) onlySession() ([]byte, time.Time) {
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	for h, ss := range m.s.sessions {
		return []byte(h), ss.expires
	}
	return nil, time.Time{}
}

type pgDB struct {
	t    *testing.T
	pool *pgxpool.Pool
}

func (p pgDB) count(query string, args ...any) int {
	p.t.Helper()
	var n int
	if err := p.pool.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		p.t.Fatalf("%s: %v", query, err)
	}
	return n
}
func (p pgDB) users() int    { return p.count(`SELECT count(*) FROM users`) }
func (p pgDB) sessions() int { return p.count(`SELECT count(*) FROM sessions`) }
func (p pgDB) hasSession(hash []byte) bool {
	return p.count(`SELECT count(*) FROM sessions WHERE token_hash = $1`, hash) > 0
}
func (p pgDB) googleSub(id string) string {
	var sub *string
	if err := p.pool.QueryRow(context.Background(), `SELECT google_sub FROM users WHERE id = $1::uuid`, id).Scan(&sub); err != nil {
		p.t.Fatal(err)
	}
	if sub == nil {
		return ""
	}
	return *sub
}
func (p pgDB) insertUser(email, phone string) string {
	var id string
	if err := p.pool.QueryRow(context.Background(),
		`INSERT INTO users (email, phone) VALUES (NULLIF($1, ''), NULLIF($2, '')) RETURNING id::text`, email, phone).Scan(&id); err != nil {
		p.t.Fatal(err)
	}
	return id
}
func (p pgDB) onlySession() ([]byte, time.Time) {
	var kept []byte
	var expires time.Time
	if err := p.pool.QueryRow(context.Background(), `SELECT token_hash, expires_at FROM sessions`).Scan(&kept, &expires); err != nil {
		p.t.Fatal(err)
	}
	return kept, expires
}

// testPool is a pool on a new database of the test's own, dropped after it.
func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	base := os.Getenv("RAK_TEST_DATABASE_URL")
	if base == "" {
		if !pgtest.Enabled() {
			t.Skip("RAK_TEST_DATABASE_URL is not set, nor ENGINE_TEST_PG=1")
		}
		pool, err := pgxpool.New(context.Background(), pgtest.URL(t))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(pool.Close)
		return pool
	}
	ctx := context.Background()
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	name := "kit_test_" + hex.EncodeToString(b)
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatalf("connecting to RAK_TEST_DATABASE_URL: %v", err)
	}
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatalf("CREATE DATABASE: %v", err)
	}
	_ = admin.Close(ctx)
	cfg, err := pgxpool.ParseConfig(base)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.Database = name
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pool.Close()
		admin, err := pgx.Connect(ctx, base)
		if err != nil {
			return
		}
		_, _ = admin.Exec(ctx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
		_ = admin.Close(ctx)
	})
	return pool
}

// TestTheStoreKeepsUsersAsRAKKitDoes drives a store through its interface:
// the same answers from MemStore and PGStore.
func TestTheStoreKeepsUsersAsRAKKitDoes(t *testing.T) {
	ctx := context.Background()
	s, db := testStore(t)
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Migrate(ctx); err != nil {
		t.Fatalf("a second Migrate: %v", err)
	}
	asha, err := s.SignInPhone(ctx, nil, "+919876543210")
	if err != nil || asha.ID == "" || asha.Phone != "+919876543210" {
		t.Fatalf("phone sign-in: %+v %v", asha, err)
	}
	again, _ := s.SignInPhone(ctx, nil, "+919876543210")
	if again.ID != asha.ID {
		t.Fatal("the same phone is another user")
	}
	g := GoogleIdentity{Sub: "g1", Email: "Asha@Example.com", EmailVerified: true, Name: "Asha", Picture: "https://p"}
	viaGoogle, err := s.SignInGoogle(ctx, &asha, g)
	if err != nil || viaGoogle.ID != asha.ID || viaGoogle.Email != "asha@example.com" || viaGoogle.Name != "Asha" {
		t.Fatalf("google while signed in by phone: %+v %v", viaGoogle, err)
	}
	if db.googleSub(asha.ID) != "g1" {
		t.Fatal("the Google account was not kept")
	}
	// Another Google account with the same verified email is the same user.
	other, _ := s.SignInGoogle(ctx, nil, GoogleIdentity{Sub: "g2", Email: "asha@example.com", EmailVerified: true})
	if other.ID != asha.ID {
		t.Fatalf("the verified email is user %s, want %s", other.ID, asha.ID)
	}
	// An unverified email is not matched.
	stranger, _ := s.SignInGoogle(ctx, nil, GoogleIdentity{Sub: "g3", Email: "asha@example.com", EmailVerified: false})
	if stranger.ID == asha.ID || stranger.Email != "" {
		t.Fatalf("an unverified email matched: %+v", stranger)
	}
	if n := db.users(); n != 2 {
		t.Fatalf("%d users, want 2", n)
	}

	now := time.Now()
	h := tokenHash(randomToken())
	if err := s.NewSession(ctx, asha.ID, h, now.Add(time.Hour), now); err != nil {
		t.Fatal(err)
	}
	if u, ok, err := s.UserOfSession(ctx, h, now); err != nil || !ok || u.ID != asha.ID {
		t.Fatalf("session: %+v %v %v", u, ok, err)
	}
	if _, ok, _ := s.UserOfSession(ctx, h, now.Add(2*time.Hour)); ok {
		t.Fatal("an ended session signs in")
	}
	kept, _ := db.onlySession()
	if !bytes.Equal(kept, h) {
		t.Fatal("the session is not kept by its hash")
	}
	if err := s.EndSession(ctx, h); err != nil || db.sessions() != 0 {
		t.Fatalf("EndSession: %v, %d kept", err, db.sessions())
	}

	tu, err := s.TestUser(ctx, "Ravi", "ravi@example.com", "+919123456789")
	if err != nil || tu.ID == "" || tu.Name != "Ravi" || tu.Phone != "+919123456789" {
		t.Fatalf("TestUser: %+v %v", tu, err)
	}
	if again, _ := s.TestUser(ctx, "", "ravi@example.com", ""); again.ID != tu.ID {
		t.Fatal("a test user named again is another user")
	}
	if byPhone, _ := s.TestUser(ctx, "", "", "+919876543210"); byPhone.ID != asha.ID {
		t.Fatal("a test user by phone is not the user with it")
	}
}

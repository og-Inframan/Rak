package kit

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// mediaTestDatabase is a database of the test's own on the server
// RAK_TEST_DATABASE_URL names, with migrations/0003_media.sql and
// 0006_video.sql applied (twice: each must stand being run again), dropped
// afterwards. Without the
// variable the test is skipped.
func mediaTestDatabase(t *testing.T) *pgxpool.Pool {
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
	name := fmt.Sprintf("rak_kit_media_test_%d", time.Now().UnixNano())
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
	for _, name := range []string{"0003_media.sql", "0006_video.sql"} {
		migration, err := os.ReadFile("migrations/" + name)
		if err != nil {
			t.Fatal(err)
		}
		for i := range 2 {
			if _, err := pool.Exec(ctx, string(migration)); err != nil {
				t.Fatalf("%s, run %d: %v", name, i+1, err)
			}
		}
	}
	return pool
}

// mediaStores is each MediaStore, for the tests both must pass.
func mediaStores(t *testing.T) map[string]MediaStore {
	stores := map[string]MediaStore{"memory": NewMemoryMediaStore()}
	if os.Getenv("RAK_TEST_DATABASE_URL") != "" {
		stores["postgres"] = NewPostgresMediaStore(mediaTestDatabase(t))
	}
	return stores
}

func TestATicketIsUsedOnceInEachStore(t *testing.T) {
	now := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)
	for name, st := range mediaStores(t) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			a := MediaTicket{Slug: "bakery", Nonce: "nonce-a", Expires: now.Add(10 * time.Minute), MaxBytes: 1}
			if fresh, err := st.UseTicket(ctx, a, now); err != nil || !fresh {
				t.Fatalf("first use: %v, %v", fresh, err)
			}
			if fresh, err := st.UseTicket(ctx, a, now.Add(time.Minute)); err != nil || fresh {
				t.Fatalf("second use: %v, %v", fresh, err)
			}
			// Ten at once with one nonce: one of them is first.
			var wg sync.WaitGroup
			var mu sync.Mutex
			firsts := 0
			b := MediaTicket{Slug: "bakery", Nonce: "nonce-b", Expires: now.Add(10 * time.Minute), MaxBytes: 1}
			for i := 0; i < 10; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					fresh, err := st.UseTicket(ctx, b, now)
					if err != nil {
						t.Error(err)
					}
					if fresh {
						mu.Lock()
						firsts++
						mu.Unlock()
					}
				}()
			}
			wg.Wait()
			if firsts != 1 {
				t.Errorf("%d of ten uses were first", firsts)
			}
			// A sweep forgets the nonces of tickets that expired before what it
			// is given, and none other.
			sw := st.(interface {
				Sweep(ctx context.Context, before time.Time) error
			})
			if err := sw.Sweep(ctx, a.Expires); err != nil {
				t.Fatal(err)
			}
			if fresh, _ := st.UseTicket(ctx, a, now); fresh {
				t.Error("a ticket's nonce was swept at its expiry")
			}
			c := MediaTicket{Slug: "bakery", Nonce: "nonce-c", Expires: now.Add(3 * time.Hour), MaxBytes: 1}
			if _, err := st.UseTicket(ctx, c, now); err != nil {
				t.Fatal(err)
			}
			if err := sw.Sweep(ctx, a.Expires.Add(time.Second)); err != nil {
				t.Fatal(err)
			}
			if fresh, _ := st.UseTicket(ctx, a, now); !fresh {
				t.Error("an expired ticket's nonce was kept after a sweep")
			}
			if fresh, _ := st.UseTicket(ctx, c, now); fresh {
				t.Error("a ticket that had not expired was swept")
			}
		})
	}
}

func TestAnUploadIsRecordedInEachStore(t *testing.T) {
	now := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)
	for name, st := range mediaStores(t) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			m := Media{Object: "apps/bakery/abc.jpg", Slug: "bakery", ContentType: "image/jpeg",
				Width: 2000, Height: 1500, Bytes: 123456, CreatedAt: now}
			if err := st.AddMedia(ctx, m); err != nil {
				t.Fatal(err)
			}
			got, err := st.Media(ctx, m.Object)
			if err != nil || got.Object != m.Object || got.Slug != m.Slug || got.ContentType != m.ContentType ||
				got.Width != m.Width || got.Height != m.Height || got.Bytes != m.Bytes || !got.CreatedAt.Equal(now) {
				t.Errorf("read back %+v, %v", got, err)
			}
			if err := st.AddMedia(ctx, m); err == nil {
				t.Error("one object was recorded twice")
			}
			video := m
			video.Object, video.ContentType = "apps/bakery/abc.mp4", "video/mp4"
			if err := st.AddMedia(ctx, video); err != nil {
				t.Errorf("a video: %v", err)
			}
			for range 2 {
				if err := st.RemoveMedia(ctx, m.Object); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := st.Media(ctx, m.Object); !errors.Is(err, ErrNoMedia) {
				t.Errorf("a removed upload: %v", err)
			}
			if _, err := st.Media(ctx, "apps/bakery/none.jpg"); !errors.Is(err, ErrNoMedia) {
				t.Errorf("a missing upload: %v", err)
			}
		})
	}
}

func TestThePostgresStoreIsTried(t *testing.T) {
	// The tests above run the Postgres store only where a database is given;
	// say so where it is not, rather than pass on the memory one alone.
	if os.Getenv("RAK_TEST_DATABASE_URL") == "" {
		t.Skip("RAK_TEST_DATABASE_URL not set: the Postgres media store is not tried")
	}
}

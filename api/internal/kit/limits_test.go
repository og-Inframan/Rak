package kit

import (
	"context"
	"sync"
	"testing"
	"time"
)

// The Postgres limits hold every replica to one count: two kits, given one
// database, asked at once, allow exactly a limit's max between them, and a
// try one rule refuses counts against none.
func TestThePostgresLimitsAreEveryReplicasCount(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	replicas := []Limits{NewPostgresLimits(pool), NewPostgresLimits(pool)}
	rules := []limitRule{
		{key: "phone:+919876543210", max: 5, window: time.Hour},
		{key: "visitor:bakery:203.0.113.5", max: 20, window: time.Hour},
	}

	var wg sync.WaitGroup
	var mu sync.Mutex
	allowed := 0
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(l Limits) {
			defer wg.Done()
			ok, _, _, _, err := l.AllowAll(ctx, rules, now)
			if err != nil {
				t.Error(err)
				return
			}
			if ok {
				mu.Lock()
				allowed++
				mu.Unlock()
			}
		}(replicas[i%2])
	}
	wg.Wait()
	if allowed != 5 {
		t.Fatalf("%d tries allowed across two replicas, want 5", allowed)
	}

	// The refusal names the rule and how long until its oldest try leaves.
	ok, wait, refusing, _, err := replicas[0].AllowAll(ctx, rules, now.Add(10*time.Minute))
	if err != nil || ok || refusing != 0 || wait != 50*time.Minute {
		t.Fatalf("after five: ok=%v wait=%v refusing=%d err=%v, want refused by rule 0 for 50m", ok, wait, refusing, err)
	}
	// The refused tries counted against the visitor's rule neither: five
	// recorded, not twelve.
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM kit_rate_hits WHERE key = $1`, rules[1].key).Scan(&n); err != nil || n != 5 {
		t.Fatalf("the visitor's tries: %d %v, want 5", n, err)
	}

	// An hour on, the window has passed.
	later := now.Add(time.Hour + time.Second)
	ok, _, _, undo, err := replicas[1].AllowAll(ctx, rules, later)
	if err != nil || !ok {
		t.Fatalf("an hour later: %v %v", ok, err)
	}
	// Taken back, a try counts against no rule.
	undo()
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM kit_rate_hits WHERE at = $1`, later).Scan(&n); err != nil || n != 0 {
		t.Fatalf("tries left after undo: %d %v, want 0", n, err)
	}

	// The sweep deletes what no window still counts.
	if err := replicas[0].(*PostgresLimits).Sweep(ctx, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM kit_rate_hits`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("tries left after the sweep: %d %v, want 0", n, err)
	}
}

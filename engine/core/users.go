package core

import (
	"context"
	"hash/fnv"
	"time"

	"github.com/og-inframan/rak/engine/store"
)

// A RAK Kit user as an app's rows name them: a field of type user is the
// person who made the row (me.id, filled at create), a role may be matched
// by it (match: [user]), and a collection owned by it (owner: { field:
// user, is: me.id }) is every signed-in person's own rows alone.

// userLockKey is the advisory lock of one person's rows of coll, where
// the rows are owned by the RAK Kit user (there is no profile row to lock).
func userLockKey(coll, user string) int64 {
	h := fnv.New64a()
	h.Write([]byte("rak-engine user rows " + coll + " " + user))
	return int64(h.Sum64() &^ (1 << 63))
}

// waitLock takes an advisory lock for the transaction, waiting while
// another transaction holds it (the store has TryLock alone).
func waitLock(ctx context.Context, tx store.Tx, key int64) error {
	for attempt := 0; ; attempt++ {
		ok, err := tx.TryLock(ctx, key)
		if err != nil || ok {
			return err
		}
		if attempt >= 400 {
			return Refuse(503, CodeStarting, "Please try again in a moment.")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Millisecond):
		}
	}
}

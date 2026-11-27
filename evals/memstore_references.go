package main

import (
	"context"

	"github.com/og-inframan/rak/api/internal/store"
)

// References in the evals: none is attached. An eval begins at Build it, with
// its brief's spec, so no customer attaches an app to adapt
// (rak/docs/plans/adapt-existing-app.md), which RAK's own tests hold.

func (s *memStore) AttachReference(context.Context, store.Reference, store.Message) (store.Reference, store.Message, error) {
	return store.Reference{}, store.Message{}, store.ErrConflict
}

func (s *memStore) CurrentReference(context.Context, string) (store.Reference, error) {
	return store.Reference{}, store.ErrNotFound
}

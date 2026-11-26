package main

import (
	"context"
	"time"

	"github.com/og-inframan/rak/api/internal/store"
)

// Pro previews in the evals: none is made. Every customer here is on Pro,
// whose projects get none, and the evals start no previews' runner
// (rak/docs/plans/design-flow.md, Pro previews), which RAK's own tests hold.

func (s *memStore) ClaimProPreview(context.Context, store.ProPreview, int) (store.ProPreview, store.PreviewClaim, error) {
	return store.ProPreview{}, store.PreviewCapped, nil
}

func (s *memStore) SetProPreviewConversation(context.Context, int64, string) error {
	return store.ErrNotFound
}

func (s *memStore) ProPreviewOfConversation(context.Context, string) (store.ProPreview, store.Project, error) {
	return store.ProPreview{}, store.Project{}, store.ErrNotFound
}

func (s *memStore) AddProPreviewDesign(context.Context, int64, store.DesignCard) (int, error) {
	return 0, store.ErrNotFound
}

func (s *memStore) EndProPreview(context.Context, int64, string, int64, string) (store.ProPreview, error) {
	return store.ProPreview{}, store.ErrNotFound
}

func (s *memStore) RetryProPreview(context.Context, int64, time.Duration) (store.ProPreview, bool, error) {
	return store.ProPreview{}, false, nil
}

func (s *memStore) ProPreviewsToRetry(context.Context, time.Duration, int) ([]store.ProPreview, error) {
	return nil, nil
}

func (s *memStore) ProPreviewOf(context.Context, string) (store.ProPreview, error) {
	return store.ProPreview{}, store.ErrNotFound
}

func (s *memStore) ProPreviewCount(context.Context) (int, error) { return 0, nil }

func (s *memStore) ProPreviewDesignHTML(context.Context, string, int) (string, error) {
	return "", store.ErrNotFound
}

package storefake

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/og-inframan/rak/api/internal/store"
)

// The chat's images (store/images.go) in memory, under the store's lock,
// with the rules Postgres keeps: an image is a message's once, an asset's
// path is given once and is the project's alone.

func withoutBytes(c store.ChatImage) store.ChatImage {
	c.Data, c.Thumb, c.ThumbType = nil, nil, ""
	return c
}

func (s *Store) imageAt(projectID, id string) int {
	for i := range s.images {
		if s.images[i].ProjectID == projectID && s.images[i].ID == id {
			return i
		}
	}
	return -1
}

func (s *Store) AddChatImage(_ context.Context, img store.ChatImage) (store.ChatImage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("AddChatImage"); err != nil {
		return store.ChatImage{}, err
	}
	if _, ok := s.projects[img.ProjectID]; !ok {
		return store.ChatImage{}, store.ErrNotFound
	}
	if len(img.Data) == 0 || len(img.Thumb) == 0 || img.Width <= 0 || img.Height <= 0 || img.Name == "" {
		return store.ChatImage{}, errors.New("storefake: an image needs its bytes, its thumbnail, its size and its name")
	}
	if img.ID == "" {
		id, err := store.NewImageID()
		if err != nil {
			return store.ChatImage{}, err
		}
		img.ID = id
	}
	if !store.ValidImageID(img.ID) {
		return store.ChatImage{}, fmt.Errorf("storefake: %q is no image's ID", img.ID)
	}
	img.MessageID, img.AssetUse, img.AssetPath, img.AssetAt, img.CommittedAt = nil, "", "", nil, nil
	img.Bytes, img.CreatedAt = len(img.Data), s.now()
	s.images = append(s.images, img)
	return withoutBytes(img), nil
}

func (s *Store) ChatImage(_ context.Context, projectID, id string) (store.ChatImage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.imageAt(projectID, id)
	if i < 0 {
		return store.ChatImage{}, store.ErrNotFound
	}
	return withoutBytes(s.images[i]), nil
}

func (s *Store) ChatImageData(_ context.Context, projectID, id string) (store.ChatImage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.imageAt(projectID, id)
	if i < 0 {
		return store.ChatImage{}, store.ErrNotFound
	}
	return s.images[i], nil
}

func (s *Store) ChatImages(_ context.Context, projectID string) ([]store.ChatImage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []store.ChatImage{}
	for _, c := range s.images {
		if c.ProjectID == projectID && c.MessageID != nil {
			out = append(out, withoutBytes(c))
		}
	}
	return out, nil
}

func (s *Store) AddMessageWithImages(_ context.Context, m store.Message, ids []string) (store.Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("AddMessageWithImages"); err != nil {
		return store.Message{}, err
	}
	if _, ok := s.projects[m.ProjectID]; !ok {
		return store.Message{}, store.ErrNotFound
	}
	if m.Role != store.RoleUser || (m.Kind != "" && m.Kind != store.KindText) {
		return store.Message{}, fmt.Errorf("storefake: images are carried by the customer's words")
	}
	if len(ids) == 0 || len(ids) > store.MaxImagesPerMessage {
		return store.Message{}, fmt.Errorf("storefake: a message carries 1 to %d images", store.MaxImagesPerMessage)
	}
	seen := map[string]bool{}
	mi := store.MessageImages{}
	var at []int
	for _, id := range ids {
		i := s.imageAt(m.ProjectID, id)
		if seen[id] || i < 0 || s.images[i].MessageID != nil {
			return store.Message{}, fmt.Errorf("%w: the image %s is not one of the project's waiting to be sent", store.ErrConflict, id)
		}
		seen[id] = true
		c := s.images[i]
		mi.Images = append(mi.Images, store.MessageImage{ID: c.ID, Name: c.Name, ContentType: c.ContentType, Width: c.Width, Height: c.Height})
		at = append(at, i)
	}
	m.Kind = store.KindText
	m.Data, _ = json.Marshal(mi)
	s.seq++
	m.ID, m.CreatedAt = s.seq, s.now()
	s.messages = append(s.messages, m)
	for _, i := range at {
		id := m.ID
		s.images[i].MessageID = &id
	}
	return m, nil
}

func (s *Store) MarkImageAsset(_ context.Context, projectID, id, use string) (store.ChatImage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("MarkImageAsset"); err != nil {
		return store.ChatImage{}, err
	}
	use = strings.Join(strings.Fields(use), " ")
	if use == "" || utf8.RuneCountInString(use) > store.MaxAssetUse {
		return store.ChatImage{}, fmt.Errorf("storefake: an asset's use is 1 to %d characters", store.MaxAssetUse)
	}
	i := s.imageAt(projectID, id)
	if i < 0 || s.images[i].MessageID == nil {
		return store.ChatImage{}, store.ErrNotFound
	}
	c := &s.images[i]
	if c.AssetPath == "" {
		taken := map[string]bool{}
		for _, o := range s.images {
			if o.ProjectID == projectID && o.AssetPath != "" {
				taken[o.AssetPath] = true
			}
		}
		for n := 1; ; n++ {
			if p := store.AssetFileName(use, c.Name, c.ContentType, n); !taken[p] {
				c.AssetPath = p
				break
			}
		}
	}
	now := s.now()
	c.AssetUse, c.AssetAt = use, &now
	return withoutBytes(*c), nil
}

func (s *Store) UnmarkImageAsset(_ context.Context, projectID, id string) (store.ChatImage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.imageAt(projectID, id)
	if i < 0 || s.images[i].MessageID == nil {
		return store.ChatImage{}, store.ErrNotFound
	}
	s.images[i].AssetUse, s.images[i].AssetAt = "", nil
	return withoutBytes(s.images[i]), nil
}

func (s *Store) ProjectAssets(_ context.Context, projectID string) ([]store.ChatImage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []store.ChatImage{}
	for _, c := range s.images {
		if c.ProjectID != projectID || c.AssetUse == "" {
			continue
		}
		a := withoutBytes(c)
		if c.CommittedAt == nil {
			a.Data = c.Data
		}
		out = append(out, a)
	}
	return out, nil
}

func (s *Store) MarkAssetsCommitted(_ context.Context, projectID string, ids []string, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("MarkAssetsCommitted"); err != nil {
		return err
	}
	for _, id := range ids {
		if i := s.imageAt(projectID, id); i >= 0 && s.images[i].CommittedAt == nil {
			t := at
			s.images[i].CommittedAt = &t
		}
	}
	return nil
}

func (s *Store) ChatImageCounts(_ context.Context, userID, projectID string, since time.Time) (int, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	byUser, inProject := 0, 0
	for _, c := range s.images {
		if c.UserID == userID && !c.CreatedAt.Before(since) {
			byUser++
		}
		if c.ProjectID == projectID {
			inProject++
		}
	}
	return byUser, inProject, nil
}

func (s *Store) SweepChatImages(_ context.Context, projectID string, before time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := s.images[:0]
	for _, c := range s.images {
		if c.ProjectID == projectID && c.MessageID == nil && c.CreatedAt.Before(before) {
			continue
		}
		kept = append(kept, c)
	}
	s.images = kept
	return nil
}

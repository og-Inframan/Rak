package storefake

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/og-inframan/rak/api/internal/store"
)

// Walkthroughs (store.Walkthroughs) in memory, as Postgres keeps them: a
// version each time a project's walkthrough changed, the newest
// store.MaxWalkthroughVersions kept, and each picture once per project and
// blob.

var _ store.Walkthroughs = (*Store)(nil)

type walkthroughFake struct {
	versions map[string][]store.Walkthrough // by project, oldest first
	images   map[string]map[string]*store.WalkthroughImage
	seq      int64
}

func (s *Store) walks() *walkthroughFake {
	if s.walkthroughs == nil {
		s.walkthroughs = &walkthroughFake{versions: map[string][]store.Walkthrough{},
			images: map[string]map[string]*store.WalkthroughImage{}}
	}
	return s.walkthroughs
}

// WalkthroughImageIDs is the pictures the project keeps of blobs, by blob.
func (s *Store) WalkthroughImageIDs(_ context.Context, projectID string, blobs []string) (map[string]int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]int64{}
	for _, b := range blobs {
		if img, ok := s.walks().images[projectID][b]; ok {
			out[b] = img.ID
		}
	}
	return out, nil
}

// SaveWalkthrough keeps the pictures not kept yet and a new version where
// the walkthrough changed.
func (s *Store) SaveWalkthrough(_ context.Context, in store.WalkthroughSave) (store.Walkthrough, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("SaveWalkthrough"); err != nil {
		return store.Walkthrough{}, false, err
	}
	if _, ok := s.projects[in.ProjectID]; !ok {
		return store.Walkthrough{}, false, store.ErrNotFound
	}
	if in.CommitSHA == "" {
		return store.Walkthrough{}, false, errors.New("storefake: a walkthrough is read at a commit")
	}
	f := s.walks()
	imgs := f.images[in.ProjectID]
	if imgs == nil {
		imgs = map[string]*store.WalkthroughImage{}
		f.images[in.ProjectID] = imgs
	}
	ids := map[string]int64{}
	for id, shot := range in.Shots {
		if len(shot.BlobSHA) != 40 {
			return store.Walkthrough{}, false, fmt.Errorf("storefake: screen %s's picture names no blob", id)
		}
		if have, ok := imgs[shot.BlobSHA]; ok {
			ids[shot.BlobSHA] = have.ID
			continue
		}
		if shot.Image == nil {
			continue
		}
		f.seq++
		img := *shot.Image
		img.ID, img.ProjectID, img.BlobSHA = f.seq, in.ProjectID, shot.BlobSHA
		imgs[shot.BlobSHA] = &img
		ids[shot.BlobSHA] = img.ID
	}
	manifest := in.Manifest.WithImages(in.Shots, ids)
	vs := f.versions[in.ProjectID]
	if n := len(vs); n > 0 && store.SameWalkthrough(vs[n-1].Manifest, manifest) {
		return vs[n-1], false, nil
	}
	version := 1
	if n := len(vs); n > 0 {
		version = vs[n-1].Version + 1
	}
	w := store.Walkthrough{ID: newID(), ProjectID: in.ProjectID, Version: version, CommitSHA: in.CommitSHA,
		BuildID: in.BuildID, Manifest: manifest, CreatedAt: s.now()}
	vs = append(vs, w)
	if len(vs) > store.MaxWalkthroughVersions {
		vs = vs[len(vs)-store.MaxWalkthroughVersions:]
	}
	f.versions[in.ProjectID] = vs
	used := map[int64]bool{}
	for _, v := range vs {
		for _, sc := range v.Manifest.Screens {
			used[sc.ImageID] = true
		}
	}
	for blob, img := range imgs {
		if !used[img.ID] {
			delete(imgs, blob)
		}
	}
	return w, true, nil
}

// LatestWalkthrough is the project's newest version.
func (s *Store) LatestWalkthrough(_ context.Context, projectID string) (store.Walkthrough, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	vs := s.walks().versions[projectID]
	if len(vs) == 0 {
		return store.Walkthrough{}, store.ErrNotFound
	}
	return vs[len(vs)-1], nil
}

// WalkthroughImage is one of the project's pictures, with its data.
func (s *Store) WalkthroughImage(_ context.Context, projectID string, id int64) (store.WalkthroughImage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, img := range s.walks().images[projectID] {
		if img.ID == id {
			return *img, nil
		}
	}
	return store.WalkthroughImage{}, store.ErrNotFound
}

// Walkthroughs is every version of the project's walkthrough kept, oldest
// first: for tests.
func (s *Store) Walkthroughs(projectID string) []store.Walkthrough {
	s.mu.Lock()
	defer s.mu.Unlock()
	vs := append([]store.Walkthrough(nil), s.walks().versions[projectID]...)
	sort.SliceStable(vs, func(i, j int) bool { return vs[i].Version < vs[j].Version })
	return vs
}

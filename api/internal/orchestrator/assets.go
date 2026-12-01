package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/og-inframan/rak/api/internal/store"
)

// The owner's images in the app (store/images.go): an image the customer
// attached in the chat and the planner marked as part of the app (their
// logo, a product's photo) is put in the app's repository, under
// store.AssetDir, before the builder's next run starts, with
// store.AssetsManifest listing each and what it is for. The run's checkout
// has them, and its input names them. One marked while a run of several
// tasks goes on is put there as the run moves to its next task: on the
// repository's main branch, which that task's pull request is opened on,
// though not in the run's own checkout (the builder's instructions say so).
// A commit of them releases nothing ([skip ci]): the builder's pull request
// that uses them does.

// assetsMessage is the commit's message.
const assetsMessage = "RAK: the owner's images" + skipCI

// commitAssets puts the project's assets not in its repository yet there,
// and the manifest of all of them, in one commit. A refusal of GitHub's is
// said in the build's progress and the build goes on: the next run's start
// tries again, and the builder builds without the image. Only a store that
// cannot be read, or a stopped build, is an error.
func (w *work) commitAssets(ctx context.Context) error {
	if w.p.RepoFullName == "" || w.moving() || w.shooting() {
		return nil
	}
	assets, err := w.e.store.ProjectAssets(ctx, w.p.ID)
	if err != nil {
		return err
	}
	files := map[string][]byte{}
	var ids, names []string
	for _, a := range assets {
		if a.CommittedAt != nil || !a.IsAsset() || len(a.Data) == 0 {
			continue
		}
		files[a.AssetPath] = a.Data
		ids = append(ids, a.ID)
		names = append(names, strings.TrimPrefix(a.AssetPath, store.AssetDir+"/"))
	}
	if len(ids) == 0 {
		return nil
	}
	files[store.AssetsManifest] = []byte(store.AssetsManifestText(assets))
	log := w.e.cfg.Log.With("build", w.b.ID, "repository", w.p.RepoFullName)
	refused, err := w.try(ctx, func() error {
		_, err := w.e.github.PutFiles(ctx, w.p.RepoFullName, w.e.cfg.Branch, files, assetsMessage)
		return err
	})
	switch {
	case errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded):
		return err
	case refused != nil || err != nil:
		why := refused
		if why == nil {
			why = err
		}
		log.Warn("orchestrator: could not put the owner's images in the repository", "files", len(ids), "err", why)
		return w.eventOnce(ctx, fmt.Sprintf("RAK could not put your images in the app just now (%s): it tries again before the next build.",
			cause(why)))
	}
	if err := w.e.store.MarkAssetsCommitted(ctx, w.p.ID, ids, w.now()); err != nil {
		return err
	}
	log.Info("orchestrator: put the owner's images in the repository", "files", len(ids))
	return w.event(ctx, "Put your images in the app: %s.", strings.Join(names, ", "))
}

// assetsSection is what a run's input says of the owner's images in the
// repository (store.AssetsBrief); "" where there are none, or they cannot be
// read (the manifest in the repository says the same).
func (w *work) assetsSection(ctx context.Context) string {
	assets, err := w.e.store.ProjectAssets(ctx, w.p.ID)
	if err != nil {
		w.e.cfg.Log.Warn("orchestrator: could not read the owner's images for the run's input", "build", w.b.ID, "err", err)
		return ""
	}
	in := assets[:0]
	for _, a := range assets {
		if a.CommittedAt != nil {
			in = append(in, a)
		}
	}
	return store.AssetsBrief(in)
}

// withAssets is a run's input with what it says of the owner's images.
func withAssets(input, section string) string {
	if section == "" {
		return input
	}
	return strings.TrimRight(input, "\n") + "\n\n" + section
}

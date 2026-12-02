package orchestrator

import (
	"context"
	"errors"
	"strings"

	"github.com/og-inframan/rak/api/internal/store"
)

// redesignFiles is what a change that builds a redesign commits with
// CHANGES.md, at its first step: the design the customer chose, as a first
// build commits its own at go (DESIGN.md, frontend/src/theme.css and
// design/home.html, goFiles), the spec's words with the redesign's palette
// and design. Nothing for another change, for its later steps (the builder
// has worked on them since), or for a store that keeps no redesigns.
func (w *work) redesignFiles(ctx context.Context) (map[string][]byte, error) {
	rs, ok := w.e.store.(store.Redesigns)
	if !ok || w.b.ChangeID == "" || w.b.ChangeStep > 1 {
		return nil, nil
	}
	r, err := rs.RedesignOfChange(ctx, w.b.ChangeID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && r.Design == nil) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	sp, err := w.spec(ctx)
	if err != nil {
		return nil, err
	}
	d := *r.Design
	sp.Design, sp.Palette = &d, &d.Palette
	files := map[string][]byte{
		"DESIGN.md":              []byte(designFile(sp, d.Palette)),
		"frontend/src/theme.css": []byte(themeCSS(d.Palette)),
	}
	if html := strings.TrimSpace(d.HTML); html != "" {
		files["design/home.html"] = []byte(html + "\n")
	}
	return files, nil
}

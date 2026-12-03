package orchestrator

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/og-inframan/rak/api/internal/store"
)

const chosenHomePath = "design/home.html"

func chosenHomeHTML(d *store.ChosenDesign) []byte {
	if d != nil {
		if html := strings.TrimSpace(d.HTML); html != "" {
			return []byte(html + "\n")
		}
	}
	return nil
}

// designForCheck is the selected home mockup for the step that introduces it.
// Subsequent steps can change an existing home screen as their own spec allows.
func (w *work) designForCheck(ctx context.Context) (*store.ChosenDesign, error) {
	changeID := w.b.ChangeID
	if w.b.Kind == store.BuildSteps {
		changeID = w.b.TaskChangeID
	}
	var design *store.ChosenDesign
	if changeID != "" {
		rs, ok := w.e.store.(store.Redesigns)
		if !ok || store.StepOfChange(w.b) != 1 {
			return nil, nil
		}
		r, err := rs.RedesignOfChange(ctx, changeID)
		if errors.Is(err, store.ErrNotFound) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		design = r.Design
	} else if w.b.SpecID != "" && stepOf(w.b) == 1 {
		sp, err := w.spec(ctx)
		if err != nil {
			return nil, err
		}
		design = sp.Design
	}
	if len(chosenHomeHTML(design)) == 0 {
		return nil, nil
	}
	return design, nil
}

func (w *work) verifyChosenHome(ctx context.Context, ref string, design *store.ChosenDesign) error {
	if design == nil {
		return nil
	}
	got, err := w.e.github.File(ctx, w.p.RepoFullName, ref, chosenHomePath)
	if err != nil && !isNotFound(err) {
		return err
	}
	if !bytes.Equal(got, chosenHomeHTML(design)) {
		return fail("The build is missing or changed the owner's selected design at %s.", chosenHomePath)
	}
	return nil
}

func designReviewReference(design *store.ChosenDesign) string {
	return fmt.Sprintf("The owner selected %q. Use %s and DESIGN.md as the reference for the main app's home (/). "+
		"Check its sections and their order, visual hierarchy, palette and type, and important visible actions. "+
		"Allow for real data and for changes or deferred behavior explicitly called for by the current step. "+
		"Flag an omitted or reordered visible element unless the approved scope calls for that difference.",
		oneLine(design.Name), chosenHomePath)
}

package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/og-inframan/rak/api/internal/store"
)

// A Pro preview's conversation (store/previews.go): one RAK starts with the
// Pro planner when the customer of a Free project whose first version is live
// asks for it, for two designs
// of the app's home screen in the palette and spec it was built with, which
// the customer is shown locked. Its tools are get_project, which says what
// the preview asks for, and propose_design, which keeps a design as the
// preview's; every other is refused. It is never the customer's
// conversation: nothing it makes is a card of theirs, counted against their
// plan's one design, or built with.

// PreviewOnly is every other tool's answer in a preview's conversation.
const PreviewOnly = "This conversation is RAK's own, not a customer's: it makes Pro's designs of the app's home " +
	"screen, which the customer is shown locked. Its tools are rak_get_project and rak_propose_design alone: make " +
	"the designs rak_get_project's preview asks for, then end your turn."

// PreviewWhole is propose_design's answer once the preview has every design.
const PreviewWhole = "The preview has both of Pro's designs already. End your turn now, saying nothing more: nobody " +
	"reads this conversation."

// PreviewTooLong is propose_design's answer to a preview's design of n
// characters of HTML, past store.MaxPreviewDesignHTML: half what a
// customer's design may be, as a preview is shown, never built from.
func PreviewTooLong(n int) string {
	return fmt.Sprintf("A Pro preview's design is at most %s characters of HTML; this one is %s. Make it shorter and "+
		"call rak_propose_design again: the home screen and what is just below it, not every page, with its CSS short "+
		"and in one <style>, and no block repeated where one shows the idea.",
		thousands(store.MaxPreviewDesignHTML), thousands(n))
}

// thousands is n written with a comma between its thousands: 15,000.
func thousands(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0 && s[i-1] != '-'; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// previewView is what a preview asks for, as get_project says it.
type previewView struct {
	// Designs is how many it makes, Left how many it still needs.
	Designs int `json:"designs"`
	Left    int `json:"designs_left"`
	// Kept are the designs it has, by name and idea: the ones left are
	// different ideas.
	Kept    []designView  `json:"kept"`
	Palette store.Palette `json:"palette"`
	// BuiltWith is the design the customer's app was built with: the Pro
	// designs are other ideas, not a copy of it.
	BuiltWith *designView `json:"built_with,omitempty"`
	Note      string      `json:"note"`
}

type designView struct {
	Name string `json:"name"`
	Idea string `json:"idea"`
}

// previewSpecView is the spec the preview is made for, in full: the planner
// of a preview did not write it.
type previewSpecView struct {
	Kind     string     `json:"kind"`
	Title    string     `json:"title"`
	Summary  string     `json:"summary"`
	Markdown string     `json:"markdown"`
	Steps    []stepView `json:"steps"`
	// Apps are the apps the spec gives the project besides its main one:
	// the home screen designed is the main app's.
	Apps []appView `json:"apps,omitempty"`
}

// previewCall answers a tool call of a preview's conversation.
func (s *server) previewCall(ctx context.Context, pv store.ProPreview, p store.Project, t tool, args map[string]any) map[string]any {
	switch t.Name {
	case "get_project":
		return s.previewProject(ctx, pv, p)
	case "propose_design":
		return s.proposePreviewDesign(ctx, pv, args)
	}
	return refusal(PreviewOnly)
}

func (s *server) previewProject(ctx context.Context, pv store.ProPreview, p store.Project) map[string]any {
	view := previewView{Designs: pv.Wanted, Left: max(0, pv.Wanted-len(pv.Designs)), Kept: []designView{}, Palette: pv.Palette}
	for _, d := range pv.Designs {
		view.Kept = append(view.Kept, designView{Name: d.Name, Idea: d.Idea})
	}
	out := map[string]any{
		"project": projectView{Name: p.Name, Status: string(p.Status), LiveURL: p.LiveURL},
		"preview": &view,
	}
	// mainApp says the spec gives the project more apps, whose home screen
	// is not designed: the preview's is the main app's.
	mainApp := ""
	if pv.SpecID != "" {
		spec, err := s.store.Spec(ctx, pv.SpecID)
		switch {
		case errors.Is(err, store.ErrNotFound):
		case err != nil:
			s.log.Error("mcp: a preview's spec could not be read", "preview", pv.ID, "err", err)
			return refusal(unreadable)
		default:
			sv := previewSpecView{Kind: string(spec.Kind.OrDefault()), Title: spec.Title, Summary: spec.Summary,
				Markdown: spec.Markdown, Steps: make([]stepView, 0, len(spec.Steps)), Apps: appViews(spec.Apps)}
			for _, st := range spec.Steps {
				sv.Steps = append(sv.Steps, stepView{Title: st.Title, Description: st.Description, Backend: st.Backend})
			}
			out["spec"] = sv
			switch len(spec.Apps) {
			case 0:
			case 1:
				mainApp = " The home screen is the main app's, the one most people use: the app " + appsWords(spec.Apps) +
					" is an entry point of its own for other people, and is not designed here."
			default:
				mainApp = " The home screen is the main app's, the one most people use: the apps " + appsWords(spec.Apps) +
					" are entry points of their own for other people, and are not designed here."
			}
			if spec.Design != nil {
				view.BuiltWith = &designView{Name: spec.Design.Name, Idea: spec.Design.Idea}
			}
		}
	}
	switch {
	case view.Left == 0:
		view.Note = PreviewWhole
	default:
		view.Note = fmt.Sprintf("RAK shows the customer, locked, what Pro would make of their app: make %s of the "+
			"app's home screen in this palette, for the whole app the spec plans (every step's, not only the first's), "+
			"each a different idea from the others and from built_with, and each at most %s characters of HTML: call "+
			"propose_design %s. Read only the design guide RAK's request names, and search for nothing. Ask nothing, "+
			"propose nothing else, and end your turn once they are kept.", designWords(view.Left),
			thousands(store.MaxPreviewDesignHTML), timesWords(view.Left)) + mainApp
	}
	return result(out)
}

// timesWords is how many calls: "once", "twice", "three times".
func timesWords(n int) string {
	switch n {
	case 1:
		return "once"
	case 2:
		return "twice"
	}
	return numberWords(n) + " times"
}

func (s *server) proposePreviewDesign(ctx context.Context, pv store.ProPreview, args map[string]any) map[string]any {
	if why := unexpected(args, "name", "idea", "html"); why != "" {
		return refusal(why)
	}
	if !pv.Short() {
		return refusal(PreviewWhole)
	}
	if page, ok := args["html"].(string); ok {
		if n := utf8.RuneCountInString(strings.TrimSpace(page)); n > store.MaxPreviewDesignHTML {
			return refusal(PreviewTooLong(n))
		}
	}
	card, why := designOf(args, pv.Palette)
	if why != "" {
		return refusal(why)
	}
	n, err := s.store.AddProPreviewDesign(ctx, pv.ID, card)
	switch {
	case errors.Is(err, store.ErrConflict):
		return refusal(PreviewWhole)
	case err != nil:
		s.log.Error("mcp: a preview's design could not be kept", "preview", pv.ID, "err", err)
		return refusal("RAK could not keep the design just now. Try again in a moment.")
	}
	note := fmt.Sprintf("Pro's design %d of %d is kept, to be shown to the customer locked. Make the next one now "+
		"with propose_design: a different idea, in the same palette.", n, pv.Wanted)
	if n >= pv.Wanted {
		all := "Both"
		if pv.Wanted != 2 {
			all = "All " + numberWords(pv.Wanted)
		}
		note = all + " of Pro's designs are kept, and the customer is shown them locked. End your turn now, saying " +
			"nothing more: nobody reads this conversation."
	}
	return result(map[string]any{"designs_kept": n, "note": note})
}

package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// The planner's cards (docs/plans/design-flow.md): its questions as options
// to tap, three palettes to choose from, and three designs of the home screen
// in the palette chosen. Each is kept as a message of the project's, which
// the web API sends the customer as the planner makes it; none builds
// anything.

// The limits of the cards' inputs, in characters and items.
const (
	MaxIntro        = 300
	MaxQuestions    = 4
	MaxQuestionID   = 32
	MaxQuestionText = 200
	MinOptions      = 2
	MaxOptions      = 6
	MaxOptionLabel  = 60
	MaxOptionHint   = 120
	// MinSteps and MaxSteps are a spec's steps on every plan: the whole app,
	// frontend first. The plan's own MaxSteps is how many of them are built
	// (plans.Plan.MaxSteps).
	MinSteps       = 1
	MaxSteps       = 6
	MaxStepTitle   = 80
	MaxStepText    = 600
	Palettes       = 3
	MaxPaletteName = 40
	MaxMood        = 160
	MaxFontName    = 40
	MaxDesignName  = 40
	MaxIdea        = 300
	MaxDesignHTML  = 30000
	// DesignsPerPalette is the most designs any plan shows a palette; the
	// customer's plan says how many theirs does (plans.Plan.Designs).
	DesignsPerPalette = 3
)

var (
	questionID = regexp.MustCompile(`^[a-z0-9_]+$`)
	// fontFamily is a Google Fonts family's name: letters, digits and spaces.
	fontFamily = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ]*$`)
)

// keepCard keeps a card as the planner's message, its text the summary on
// one line, or says why it could not.
func (s *server) keepCard(ctx context.Context, p store.Project, kind store.MessageKind, summary string, card any) (store.Message, map[string]any) {
	data, err := json.Marshal(card)
	if err != nil {
		return store.Message{}, refusal("RAK could not write the card.")
	}
	m, err := s.store.AddMessage(ctx, store.Message{ProjectID: p.ID, Role: store.RoleAssistant, Kind: kind,
		Text: cut(strings.Join(strings.Fields(summary), " "), 300), Data: data})
	if err != nil {
		s.log.Error("mcp: a card could not be kept", "kind", kind, "err", err)
		return store.Message{}, refusal("RAK could not keep the card just now. Try again in a moment.")
	}
	return m, nil
}

func (s *server) askQuestions(ctx context.Context, p store.Project, args map[string]any) map[string]any {
	if p.Status == store.ProjectBuilding {
		return refusal("The app's first version is being built now, so there is nothing to ask before it is live. Call get_build_status to follow it.")
	}
	if why := unexpected(args, "intro", "questions"); why != "" {
		return refusal(why)
	}
	intro, why := field(args, "intro", "intro", MaxIntro, false)
	if why != "" {
		return refusal(why)
	}
	items, why := list(args, "questions", "questions", 1, MaxQuestions)
	if why != "" {
		return refusal(why)
	}
	card := store.QuestionsCard{Intro: intro, Questions: make([]store.Question, 0, len(items))}
	ids := map[string]bool{}
	for i, raw := range items {
		q, why := question(raw, fmt.Sprintf("questions[%d]", i))
		if why != "" {
			return refusal(why)
		}
		if ids[q.ID] {
			return refusal(fmt.Sprintf("questions[%d].id %q is another question's too: give each question an id of its own.", i, q.ID))
		}
		ids[q.ID] = true
		card.Questions = append(card.Questions, q)
	}
	texts := make([]string, 0, len(card.Questions))
	for _, q := range card.Questions {
		texts = append(texts, q.Text)
	}
	if _, refused := s.keepCard(ctx, p, store.KindQuestions, "Questions: "+strings.Join(texts, " · "), card); refused != nil {
		return refused
	}
	return result(map[string]any{
		"note": "The questions are shown to the customer as options to tap. End your turn now; their answer comes as their next message.",
	})
}

// question reads one of ask_questions' questions at path.
func question(raw any, path string) (store.Question, string) {
	m, why := object(raw, path)
	if why != "" {
		return store.Question{}, why
	}
	if why := unexpectedAt(m, path, "id", "text", "multiple", "options", "other"); why != "" {
		return store.Question{}, why
	}
	var q store.Question
	if q.ID, why = field(m, "id", path+".id", MaxQuestionID, true); why != "" {
		return q, why
	}
	if !questionID.MatchString(q.ID) {
		return q, path + ".id is lower-case letters, digits and _ only, as who or first_screen."
	}
	if q.Text, why = field(m, "text", path+".text", MaxQuestionText, true); why != "" {
		return q, why
	}
	if q.Multiple, why = flag(m, "multiple", path+".multiple"); why != "" {
		return q, why
	}
	// Something else is on unless the planner turns it off, so the customer
	// can always type an answer of their own but to a fixed choice.
	if q.Other, why = flagOr(m, "other", path+".other", true); why != "" {
		return q, why
	}
	options, why := list(m, "options", path+".options", MinOptions, MaxOptions)
	if why != "" {
		return q, why
	}
	labels := map[string]bool{}
	for j, rawOption := range options {
		at := fmt.Sprintf("%s.options[%d]", path, j)
		o, why := object(rawOption, at)
		if why != "" {
			return q, why
		}
		if why := unexpectedAt(o, at, "label", "hint"); why != "" {
			return q, why
		}
		var opt store.Option
		if opt.Label, why = field(o, "label", at+".label", MaxOptionLabel, true); why != "" {
			return q, why
		}
		if opt.Hint, why = field(o, "hint", at+".hint", MaxOptionHint, false); why != "" {
			return q, why
		}
		key := strings.ToLower(opt.Label)
		if labels[key] {
			return q, fmt.Sprintf("%s.label %q is another option's too: give each option a label of its own.", at, opt.Label)
		}
		labels[key] = true
		q.Options = append(q.Options, opt)
	}
	return q, ""
}

// steps reads propose_spec's steps: MinSteps to MaxSteps of them on every
// plan, each a title, a description, and whether it needs the app's server
// (backend), held to the plan's rules (stepsProblem).
func steps(args map[string]any, plan plans.Plan) ([]store.Step, string) {
	items, why := list(args, "steps", "steps", MinSteps, MaxSteps)
	if why != "" {
		return nil, why
	}
	out := make([]store.Step, 0, len(items))
	for i, raw := range items {
		path := fmt.Sprintf("steps[%d]", i)
		m, why := object(raw, path)
		if why != "" {
			return nil, why
		}
		if why := unexpectedAt(m, path, "title", "description", "backend"); why != "" {
			return nil, why
		}
		var st store.Step
		if st.Title, why = field(m, "title", path+".title", MaxStepTitle, true); why != "" {
			return nil, why
		}
		if st.Description, why = field(m, "description", path+".description", MaxStepText, true); why != "" {
			return nil, why
		}
		if st.Backend, why = flag(m, "backend", path+".backend"); why != "" {
			return nil, why
		}
		out = append(out, st)
	}
	if why := stepsProblem(out, plan, false); why != "" {
		return nil, why
	}
	return out, ""
}

// stepsProblem is why a spec's steps are refused on plan, "" where they are
// not: step 1 is the frontend alone, its content in the pages themselves,
// the fastest working thing, on a plan that builds several steps. On a plan
// of one, step 1 is all that is built, and it needs the server where the
// app's smallest version must save what people send. proposed says the
// steps are the spec proposed now's.
func stepsProblem(planned []store.Step, plan plans.Plan, proposed bool) string {
	if len(planned) == 0 || !planned[0].Backend || plan.MaxSteps <= 1 {
		return ""
	}
	what := "steps[0].backend is true"
	if proposed {
		what = "The spec proposed now has a step 1 that needs the server (backend true)"
	}
	return fmt.Sprintf("%s, and on the customer's %s plan step 1 is the frontend alone (backend false), its sample "+
		"content in the pages themselves, so it goes live fast. Move what needs the server to a later step, with "+
		"backend true, and send steps again.", what, plan.Name)
}

// designWords is n designs in words: "one design", "three designs".
func designWords(n int) string {
	if n == 1 {
		return "one design"
	}
	return numberWords(n) + " designs"
}

// numberWords is a small number in words: "two", "three".
func numberWords(n int) string {
	if words := []string{"no", "one", "two", "three", "four", "five", "six"}; n >= 0 && n < len(words) {
		return words[n]
	}
	return fmt.Sprint(n)
}

// ordinalWords is the nth in words: "second", "fourth".
func ordinalWords(n int) string {
	if words := []string{"", "first", "second", "third", "fourth", "fifth", "sixth", "seventh"}; n > 0 && n < len(words) {
		return words[n]
	}
	return fmt.Sprintf("%dth", n)
}

// proposedSpec is the project's newest spec if it is proposed, or why a card
// that needs one is refused.
func (s *server) proposedSpec(ctx context.Context, p store.Project) (store.Spec, map[string]any) {
	spec, err := s.store.LatestSpec(ctx, p.ID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return spec, refusal("There is no spec yet. Propose it first with propose_spec, then palettes with propose_palettes.")
	case err != nil:
		return spec, refusal(unreadable)
	case spec.Status != store.SpecProposed:
		return spec, refusal("The customer has built the app from its spec already, with the palette and design they chose. " +
			"To change the live app's look, propose a change with propose_change.")
	}
	return spec, nil
}

func (s *server) proposePalettes(ctx context.Context, p store.Project, plan plans.Plan, args map[string]any) map[string]any {
	if _, refused := s.proposedSpec(ctx, p); refused != nil {
		return refused
	}
	if why := unexpected(args, "palettes"); why != "" {
		return refusal(why)
	}
	items, why := list(args, "palettes", "palettes", Palettes, Palettes)
	if why != "" {
		return refusal(why)
	}
	card := store.PalettesCard{Palettes: make([]store.Palette, 0, len(items))}
	names := map[string]bool{}
	for i, raw := range items {
		pal, why := palette(raw, fmt.Sprintf("palettes[%d]", i))
		if why != "" {
			return refusal(why)
		}
		if why := paletteContrast(pal.Colors); why != "" {
			return refusal(fmt.Sprintf("Palette %d (%s): %s", i+1, pal.Name, why))
		}
		key := strings.ToLower(pal.Name)
		if names[key] {
			return refusal(fmt.Sprintf("palettes[%d].name %q is another palette's too: give each palette a name of its own.", i, pal.Name))
		}
		names[key] = true
		card.Palettes = append(card.Palettes, pal)
	}
	summary := "Palettes: " + card.Palettes[0].Name + ", " + card.Palettes[1].Name + ", " + card.Palettes[2].Name
	if _, refused := s.keepCard(ctx, p, store.KindPalettes, summary, card); refused != nil {
		return refused
	}
	return result(map[string]any{
		"note": "The three palettes are shown to the customer as swatches to tap. End your turn now; their choice comes as " +
			"their next message, with the palette in full, and then you propose " + designWords(plan.Designs) + " in it.",
	})
}

// palette reads one of propose_palettes' palettes at path, its colours
// lower-cased.
func palette(raw any, path string) (store.Palette, string) {
	m, why := object(raw, path)
	if why != "" {
		return store.Palette{}, why
	}
	if why := unexpectedAt(m, path, "name", "mood", "colors", "fonts"); why != "" {
		return store.Palette{}, why
	}
	var pal store.Palette
	if pal.Name, why = field(m, "name", path+".name", MaxPaletteName, true); why != "" {
		return pal, why
	}
	if pal.Mood, why = field(m, "mood", path+".mood", MaxMood, true); why != "" {
		return pal, why
	}
	colorsRaw, ok := m["colors"]
	if !ok || colorsRaw == nil {
		return pal, path + ".colors is required."
	}
	colors, why := object(colorsRaw, path+".colors")
	if why != "" {
		return pal, why
	}
	if why := unexpectedAt(colors, path+".colors", "background", "surface", "text", "muted", "primary", "accent"); why != "" {
		return pal, why
	}
	for _, c := range []struct {
		name string
		to   *string
	}{
		{"background", &pal.Colors.Background}, {"surface", &pal.Colors.Surface}, {"text", &pal.Colors.Text},
		{"muted", &pal.Colors.Muted}, {"primary", &pal.Colors.Primary}, {"accent", &pal.Colors.Accent},
	} {
		at := path + ".colors." + c.name
		v, why := field(colors, c.name, at, MaxFontName, true)
		if why != "" {
			return pal, why
		}
		if !hexColor.MatchString(v) {
			return pal, at + " is a colour written #rrggbb, as #1f2937; this one is " + fmt.Sprintf("%q", v) + "."
		}
		*c.to = strings.ToLower(v)
	}
	fontsRaw, ok := m["fonts"]
	if !ok || fontsRaw == nil {
		return pal, path + ".fonts is required."
	}
	fonts, why := object(fontsRaw, path+".fonts")
	if why != "" {
		return pal, why
	}
	if why := unexpectedAt(fonts, path+".fonts", "heading", "body"); why != "" {
		return pal, why
	}
	for _, f := range []struct {
		name string
		to   *string
	}{{"heading", &pal.Fonts.Heading}, {"body", &pal.Fonts.Body}} {
		at := path + ".fonts." + f.name
		v, why := field(fonts, f.name, at, MaxFontName, true)
		if why != "" {
			return pal, why
		}
		if !fontFamily.MatchString(v) {
			return pal, at + " is a Google Fonts family's name, as Inter or Playfair Display: letters, digits and spaces."
		}
		*f.to = v
	}
	return pal, ""
}

// designsSinceChoice is how many designs the planner has proposed in palette
// since the customer last chose a palette.
func (s *server) designsSinceChoice(ctx context.Context, projectID string, pal store.Palette) (int, error) {
	msgs, err := s.store.Messages(ctx, projectID, 0)
	if err != nil {
		return 0, err
	}
	var since int64
	for _, m := range msgs {
		if m.Kind == store.KindChoice && m.ID > since {
			since = m.ID
		}
	}
	n := 0
	for _, m := range msgs {
		if m.Kind != store.KindDesign || m.ID <= since {
			continue
		}
		var d store.DesignCard
		if json.Unmarshal(m.Data, &d) == nil && d.Palette == pal {
			n++
		}
	}
	return n, nil
}

// designOf is propose_design's design in palette, or why it is refused: its
// name, its idea, and its page, one HTML document that runs nothing and
// loads nothing but its fonts and photos (checkDesignHTML).
func designOf(args map[string]any, palette store.Palette) (store.DesignCard, string) {
	name, why := field(args, "name", "name", MaxDesignName, true)
	if why != "" {
		return store.DesignCard{}, why
	}
	idea, why := field(args, "idea", "idea", MaxIdea, true)
	if why != "" {
		return store.DesignCard{}, why
	}
	page, why := field(args, "html", "html", MaxDesignHTML, true)
	if why != "" {
		return store.DesignCard{}, why
	}
	if !utf8.ValidString(page) {
		return store.DesignCard{}, "html is not valid UTF-8 text."
	}
	if why := checkDesignHTML(page); why != "" {
		return store.DesignCard{}, why
	}
	return store.DesignCard{Name: name, Idea: idea, Palette: palette, HTML: page}, ""
}

func (s *server) proposeDesign(ctx context.Context, p store.Project, plan plans.Plan, args map[string]any) map[string]any {
	spec, refused := s.proposedSpec(ctx, p)
	if refused != nil {
		return refused
	}
	if spec.Palette == nil {
		return refusal("The customer has not chosen a palette yet, and designs are made in the palette they choose. " +
			"Propose three with propose_palettes and end your turn; their choice comes as their next message.")
	}
	if why := unexpected(args, "name", "idea", "html"); why != "" {
		return refusal(why)
	}
	shown, err := s.designsSinceChoice(ctx, p.ID, *spec.Palette)
	if err != nil {
		s.log.Error("mcp: propose_design", "err", err)
		return refusal(unreadable)
	}
	if most := min(DesignsPerPalette, plan.Designs); shown >= most {
		why := fmt.Sprintf("The customer has %d designs in the palette %s already, and a %s is not taken", shown, spec.Palette.Name, ordinalWords(shown+1))
		with := "one"
		if shown == 1 {
			why = fmt.Sprintf("The customer has a design in the palette %s already, and a second is not taken", spec.Palette.Name)
			with = "it"
		}
		if most < DesignsPerPalette {
			why += fmt.Sprintf(": their %s plan shows %s a palette", plan.Name, designWords(most))
		}
		return refusal(fmt.Sprintf("%s. End your turn: they build with %s, or tell you what to change, or choose another palette.", why, with))
	}
	card, why := designOf(args, *spec.Palette)
	if why != "" {
		return refusal(why)
	}
	if _, refused := s.keepCard(ctx, p, store.KindDesign, "Design: "+card.Name+". "+card.Idea, card); refused != nil {
		return refused
	}
	shown++
	most := min(DesignsPerPalette, plan.Designs)
	note := fmt.Sprintf("Design %d of %d is shown to the customer. Propose the next one now with propose_design: "+
		"a different idea, in the same palette.", shown, most)
	switch {
	case shown >= most && most == 1:
		note = fmt.Sprintf("The design is shown to the customer, with a Build with this design button: their %s plan shows "+
			"one design a palette. End your turn now: the build starts when they choose it.", plan.Name)
	case shown >= most:
		note = fmt.Sprintf("All %s designs are shown to the customer, each with a Build with this design button. End your "+
			"turn now: the build starts when they choose one.", numberWords(most))
	}
	return result(map[string]any{"designs_shown": shown, "note": note})
}

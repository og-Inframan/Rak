package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/og-inframan/rak/api/internal/store"
)

// Each app's own logo, settled in the design round: once the customer has
// chosen a palette, the turn that makes the designs first gives each of the
// project's apps (its main app and every app of its spec) a logo of its
// own, an idea and two colours, kept with the spec (store.AppLogo). The
// builder draws each app's from it, and each app's icons, splash and
// Android app are made from that: no app ever shows another's, and its
// owner never pays for icons as a change.

// mainAppName is the main app as the tool names it ("" in the store).
const mainAppName = "main"

// minMarkContrast is how far a logo's mark stands from its colour, as
// WCAG asks of a graphic.
const minMarkContrast = 3.0

// sameColour is how near two apps' colours may not be: no channel more
// than this apart reads as one colour (.rak/icons.sh holds the logos drawn
// to the same).
const sameColour = 40

var logoTools = []tool{{
	Name: "propose_logos",
	Description: "Gives each of the project's apps a logo of its own: its main app and every app of the spec, one each, " +
		"never one shared, as a home screen shows them side by side. Each is the app's name (main for the main app), the " +
		"idea of its mark in a line (a simple symbol for what its people do there, never letters or words: \"a shopping " +
		"bag with a leaf\", \"a scooter with a parcel\"), its colour (background, which fills its square) and its mark's " +
		"(foreground), each #rrggbb: colours that fit the palette the customer chose, the mark at 3:1 or more on its colour, " +
		"and each app's colour its own. Call it once in the turn after the customer chooses a palette, before the designs; " +
		"again only to change them. The builder draws each logo from it, and each app's icons, splash and Android app are " +
		"made from its logo.",
	InputSchema: json.RawMessage(`{"type":"object","properties":{
"logos":{"type":"array","minItems":1,"maxItems":` + strconv.Itoa(store.MaxApps+1) + `,"items":{"type":"object","properties":{
"app":{"type":"string","minLength":1,"maxLength":12,"description":"The app's name: main, or one of the spec's apps' names."},
"idea":{"type":"string","minLength":1,"maxLength":` + strconv.Itoa(store.MaxLogoIdea) + `,"description":"What its mark shows, in a line: a simple symbol, no letters or words."},
"background":` + colorSchema + `,
"foreground":` + colorSchema + `},
"required":["app","idea","background","foreground"],"additionalProperties":false}}},
"required":["logos"],"additionalProperties":false}`),
}}

func init() { tools = append(tools, logoTools...) }

// logoApps are the apps a spec's logos are of, in order: the main app, then
// the project's apps and the spec's (a project whose first build failed
// keeps those it was built with), each once.
func logoApps(p store.Project, spec store.Spec) []store.App {
	return append([]store.App{{Name: mainAppName, Title: p.Name}}, store.MergeApps(p.Apps, spec.Apps)...)
}

func (s *server) proposeLogos(ctx context.Context, p store.Project, args map[string]any) map[string]any {
	spec, refused := s.proposedSpec(ctx, p)
	if refused != nil {
		return refused
	}
	if spec.Palette == nil {
		return refusal("The customer has not chosen a palette yet, and each app's logo is in colours that fit the one they " +
			"choose. Propose logos in the turn after they choose it, before the designs.")
	}
	if why := unexpected(args, "logos"); why != "" {
		return refusal(why)
	}
	apps := logoApps(p, spec)
	items, why := list(args, "logos", "logos", 1, store.MaxApps+1)
	if why != "" {
		return refusal(why)
	}
	logos, why := logosOf(items, apps)
	if why != "" {
		return refusal(why)
	}
	if _, err := s.store.SetSpecLogos(ctx, spec.ID, logos); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return refusal("The spec changed while the logos were kept: read get_project, then propose the logos again.")
		}
		s.log.Error("mcp: propose_logos", "err", err)
		return refusal("RAK could not keep the logos just now. Try again in a moment.")
	}
	return result(map[string]any{
		"logos": logoViews(logos),
		"note": "Each app's logo is kept with the plan: the builder draws it, and the app's icons, splash and Android app " +
			"are made from it. Go on with the designs now, in the chosen palette; the main app's logo may show in them.",
	})
}

// logosOf reads propose_logos' logos: one of each of apps, each its own.
func logosOf(items []any, apps []store.App) ([]store.AppLogo, string) {
	known := map[string]store.App{}
	for _, a := range apps {
		known[a.Name] = a
	}
	byApp := map[string]store.AppLogo{}
	for i, raw := range items {
		path := fmt.Sprintf("logos[%d]", i)
		m, why := object(raw, path)
		if why != "" {
			return nil, why
		}
		if why := unexpectedAt(m, path, "app", "idea", "background", "foreground"); why != "" {
			return nil, why
		}
		name, why := field(m, "app", path+".app", 12, true)
		if why != "" {
			return nil, why
		}
		name = strings.ToLower(name)
		if _, ok := known[name]; !ok {
			return nil, fmt.Sprintf("%s.app is %q, which is none of this project's apps: %s.", path, name, appNamesWords(apps))
		}
		if _, twice := byApp[name]; twice {
			return nil, fmt.Sprintf("%s.app is %q, whose logo is given already: give each app one logo.", path, name)
		}
		var l store.AppLogo
		if l.Idea, why = field(m, "idea", path+".idea", store.MaxLogoIdea, true); why != "" {
			return nil, why
		}
		for _, c := range []struct {
			name string
			to   *string
		}{{"background", &l.Background}, {"foreground", &l.Foreground}} {
			at := path + "." + c.name
			v, why := field(m, c.name, at, 7, true)
			if why != "" {
				return nil, why
			}
			if !hexColor.MatchString(v) {
				return nil, at + " is a colour written #rrggbb, as #1f2937; this one is " + fmt.Sprintf("%q", v) + "."
			}
			*c.to = strings.ToLower(v)
		}
		if r := contrast(l.Foreground, l.Background); r < minMarkContrast {
			return nil, fmt.Sprintf("%s: its mark %s on its colour %s is %s, below the 3:1 a mark needs to show at a phone's "+
				"icon size: move them further apart in lightness.", path, l.Foreground, l.Background, ratio(r))
		}
		if name != mainAppName {
			l.App = name
		}
		byApp[name] = l
	}
	out := make([]store.AppLogo, 0, len(apps))
	var missing []string
	for _, a := range apps {
		l, ok := byApp[a.Name]
		if !ok {
			missing = append(missing, appWords(a))
			continue
		}
		for _, other := range out {
			key := other.App
			if key == "" {
				key = mainAppName
			}
			switch {
			case strings.EqualFold(other.Idea, l.Idea):
				return nil, fmt.Sprintf("%s and %s have one idea, %q: give each app a mark of its own.", key, a.Name, l.Idea)
			case nearColours(other.Background, l.Background):
				return nil, fmt.Sprintf("%s and %s have one colour (%s and %s): give each app a colour of its own, so their "+
					"icons never look alike on a home screen.", key, a.Name, other.Background, l.Background)
			}
		}
		out = append(out, l)
	}
	if len(missing) > 0 {
		return nil, "logos has no logo of " + strings.Join(missing, " or ") + ": give every app one of its own."
	}
	return out, ""
}

// keptLogos are those of logos of the apps a spec has.
func keptLogos(logos []store.AppLogo, apps []store.App) []store.AppLogo {
	var out []store.AppLogo
	for _, l := range logos {
		name := l.App
		if name == "" {
			name = mainAppName
		}
		if _, ok := store.AppNamed(apps, name); ok {
			out = append(out, l)
		}
	}
	return out
}

// nearColours says two #rrggbb colours read as one: no channel more than
// sameColour apart.
func nearColours(a, b string) bool {
	for i := 1; i < 7; i += 2 {
		x, _ := strconv.ParseUint(a[i:i+2], 16, 8)
		y, _ := strconv.ParseUint(b[i:i+2], 16, 8)
		if d := int(x) - int(y); d > sameColour || d < -sameColour {
			return false
		}
	}
	return true
}

// appWords is an app as the tool names it: main (the project's name), or
// its name and title.
func appWords(a store.App) string {
	if a.Name == mainAppName {
		return "main (the main app)"
	}
	return fmt.Sprintf("%s (%s)", a.Name, a.Title)
}

func appNamesWords(apps []store.App) string {
	words := make([]string, len(apps))
	for i, a := range apps {
		words[i] = appWords(a)
	}
	return strings.Join(words, ", ")
}

// logoView is an app's logo as the planner reads it.
type logoView struct {
	App        string `json:"app"`
	Idea       string `json:"idea"`
	Background string `json:"background"`
	Foreground string `json:"foreground"`
}

// logoViews are logos as the planner reads them; nil for none.
func logoViews(logos []store.AppLogo) []logoView {
	if len(logos) == 0 {
		return nil
	}
	out := make([]logoView, len(logos))
	for i, l := range logos {
		app := l.App
		if app == "" {
			app = mainAppName
		}
		out[i] = logoView{App: app, Idea: l.Idea, Background: l.Background, Foreground: l.Foreground}
	}
	return out
}

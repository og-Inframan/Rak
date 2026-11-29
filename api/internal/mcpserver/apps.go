package mcpserver

import (
	"context"
	"fmt"
	"math"
	"strings"

	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// Several apps in one project (docs/plans/several-apps.md): rak_propose_spec
// and rak_propose_change take apps, each a separate entry point into the
// project for a different group of people doing a different job (a shop's
// partners, its riders, its staff), at its own address and with its own
// Android app, sharing the main app's backend, database and sign-in. A spec
// gives them to the project, a change adds them or renames them, and neither
// takes one away. get_project, get_build_status and project_now show the
// project's apps with their addresses, and each spec and change its own.

// appView is one of the project's apps besides its main one, as the planner
// reads it: its name, its title, who it is for, and its address once a
// release gave it one.
type appView struct {
	Name  string `json:"name"`
	Title string `json:"title"`
	For   string `json:"for"`
	URL   string `json:"url,omitempty"`
}

// appViews are apps as the planner reads them; nil for none, so a view of a
// project of one app leaves them out.
func appViews(apps []store.App) []appView {
	if len(apps) == 0 {
		return nil
	}
	out := make([]appView, 0, len(apps))
	for _, a := range apps {
		out = append(out, appView{Name: a.Name, Title: a.Title, For: a.For, URL: a.URL})
	}
	return out
}

// appItemSchema is one of the apps propose_spec and propose_change take.
const appItemSchema = `{"type":"object","properties":{
"name":{"type":"string","pattern":"^[a-z][a-z0-9]*$","minLength":2,"maxLength":12,"description":"The app's word in its address and its code: 2 to 12 lower-case letters and digits, a letter first, no hyphen, as partner, seller, rider, staff or admin; never web, www, api, rak, main or app. The app is served at its own address, which begins with it (https://partner-…)."},
"title":{"type":"string","minLength":1,"maxLength":30,"description":"The app's name as people read it, at most 30 characters: Partner app."},
"for":{"type":"string","minLength":1,"maxLength":200,"description":"Who it is for and what they do in it, in a sentence of at most 200 characters: Shopkeepers list their stock and prices, and riders take the deliveries."}},
"required":["name","title","for"],"additionalProperties":false}`

// appsOf reads propose_spec's or propose_change's apps: given is false where
// the call names none (absent or null); else they are at most store.MaxApps,
// each a name, a title and who it is for, held to store.AppsProblem. why is
// the refusal of apps that are not.
func appsOf(args map[string]any) (apps []store.App, given bool, why string) {
	if v, ok := args["apps"]; !ok || v == nil {
		return nil, false, ""
	}
	items, why := list(args, "apps", "apps", 0, math.MaxInt)
	if why != "" {
		return nil, true, why
	}
	if len(items) > store.MaxApps {
		return nil, true, fmt.Sprintf("A project has at most %d apps besides its main one; these are %d. An app is an entry "+
			"point of its own for a different group of people doing a different job (a shop's partners, its riders, its "+
			"staff): a page or a section is never an app, but a route of the app it belongs to. Send at most %d.",
			store.MaxApps, len(items), store.MaxApps)
	}
	apps = make([]store.App, 0, len(items))
	for i, raw := range items {
		path := fmt.Sprintf("apps[%d]", i)
		m, why := object(raw, path)
		if why == "" {
			why = unexpectedAt(m, path, "name", "title", "for")
		}
		if why != "" {
			return nil, true, why
		}
		// The name's length is store.AppNameProblem's to say, with its rules.
		name, why := field(m, "name", path+".name", 200, true)
		if why != "" {
			return nil, true, why
		}
		title, why := field(m, "title", path+".title", store.MaxAppTitle, true)
		if why != "" {
			return nil, true, why
		}
		forWhom, why := field(m, "for", path+".for", store.MaxAppFor, true)
		if why != "" {
			return nil, true, why + " Say who the app is for and what they do in it."
		}
		apps = append(apps, store.App{Name: name, Title: title, For: forWhom})
	}
	if why := store.AppsProblem(apps); why != "" {
		return nil, true, why + "."
	}
	return apps, true, ""
}

// appsWithProject is the refusal of apps that, merged with the project's own
// (store.MergeApps: an app of the same name is renamed), make more than
// store.MaxApps, or are not a project's apps; "" where they are.
func appsWithProject(have, more []store.App) string {
	merged := store.MergeApps(have, more)
	if len(merged) > store.MaxApps {
		has := fmt.Sprintf("%d apps", len(have))
		if len(have) == 1 {
			has = "an app"
		}
		return fmt.Sprintf("The project has %s besides its main one already (%s), and a project has at most %d: with these it "+
			"would have %d. An app that already has the name of one of the project's renames it; give a new group's pages "+
			"to the app whose people use them, or say which of the new apps matter most and send only those.",
			has, strings.Join(store.AppNames(have), ", "), store.MaxApps, len(merged))
	}
	if why := store.AppsProblem(merged); why != "" {
		return why + "."
	}
	return ""
}

// unnamedApp is the refusal of an app new to the project (not one of have)
// that none of texts names, by its name or its title: the steps that build
// an app's pages name the app, so the builder knows which app they are in.
// "" where each is named.
func unnamedApp(have, more []store.App, texts []string, what string) string {
	for _, a := range more {
		if _, ok := store.AppNamed(have, a.Name); ok {
			continue
		}
		named := false
		for _, t := range texts {
			t = strings.ToLower(t)
			if strings.Contains(t, a.Name) || strings.Contains(t, strings.ToLower(a.Title)) {
				named = true
				break
			}
		}
		if !named {
			return fmt.Sprintf("No %s names the app %s (%s). Name it, by its name or its title, in the title or description of "+
				"each %s that builds its pages (%q), so the builder knows which app the pages are in; or leave the app out "+
				"until a %s builds it.", what, a.Name, a.Title, what, a.Title+": …", what)
		}
	}
	return ""
}

// appsWords is apps in words: "Partner app (partner)", "Partner app (partner)
// and Staff (staff)".
func appsWords(apps []store.App) string {
	words := make([]string, 0, len(apps))
	for _, a := range apps {
		words = append(words, a.Title+" ("+a.Name+")")
	}
	switch len(words) {
	case 0:
		return ""
	case 1:
		return words[0]
	}
	return strings.Join(words[:len(words)-1], ", ") + " and " + words[len(words)-1]
}

// theApps is "the app" or "the apps", for n of them.
func theApps(n int) string {
	if n == 1 {
		return "the app"
	}
	return "the apps"
}

// appsTexts are apps' titles and sentences, for the checks a proposal's
// words are held to.
func appsTexts(apps []store.App) []string {
	out := make([]string, 0, 2*len(apps))
	for _, a := range apps {
		out = append(out, a.Title, a.For)
	}
	return out
}

// appsOfOwner is how many apps the project's owner has across their projects,
// each project's main app among them: what their plan's limit counts.
func (s *server) appsOfOwner(ctx context.Context, p store.Project) (int, error) {
	mine, err := s.store.ProjectsOf(ctx, p.UserID)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, pr := range mine {
		n += 1 + len(pr.Apps)
	}
	return n, nil
}

// appRoomProblem is the refusal of apps the owner's plan has no room for:
// a plan's limit counts the apps of every project of theirs (plan.MaxApps),
// and the customer accepting these would be refused. An app of a name the
// project has renames it and takes no room. "" where there is room.
func (s *server) appRoomProblem(ctx context.Context, p store.Project, plan plans.Plan, more []store.App) (string, error) {
	add := 0
	for _, a := range more {
		if _, ok := store.AppNamed(p.Apps, a.Name); !ok {
			add++
		}
	}
	if add == 0 {
		return "", nil
	}
	have, err := s.appsOfOwner(ctx, p)
	if err != nil {
		return "", err
	}
	if have+add <= plan.MaxApps {
		return "", nil
	}
	room := plan.MaxApps - have
	what := "Propose no new app: give the new people's pages to an app the project has, as routes of it"
	if room > 0 {
		what = fmt.Sprintf("Propose at most %d new app%s, the one%s that matter most, and the rest as routes of an app the project has",
			room, plural(room), plural(room))
	}
	return fmt.Sprintf("The customer's %s plan has room for %d app%s across all their projects, each project's main app "+
		"among them; they have %d, and these would add %d, so they could not accept it. %s, and tell the customer a "+
		"bigger plan has room for more apps: they can upgrade on RAK's Plans page, then ask again.",
		plan.Name, plan.MaxApps, plural(plan.MaxApps), have, add, what), nil
}

// plural is "s" for a count that is not one.
func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

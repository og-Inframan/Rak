package store

import (
	"fmt"
	"regexp"
	"strings"
)

// Several apps in one project (docs/plans/several-apps.md). A project is
// one app (its main app) until its spec or a change gives it more: each a
// separate entry point into the same project, for its own people (the
// shop's partners, its delivery riders, its staff), sharing the project's
// backend, database and sign-in, at an address of its own and with an
// Android app of its own. The main app is not one of Apps: it is the
// project's own (its name, LiveURL); Apps are the others.

// App is one of a project's apps besides its main app.
type App struct {
	// Name is the app's word in addresses and code: "partner" is served at
	// https://partner-<slug>.<infra>.<domain> (Inframan's auto_domain_names
	// on the web service), and the frontend picks it from that address's
	// first word. Lower-case letters and digits, a letter first (AppNameRe).
	Name string `json:"name"`
	// Title is the app's name as people read it ("Partner app"), at most
	// MaxAppTitle characters.
	Title string `json:"title"`
	// For is who it is for and what they do in it, in a sentence (at most
	// MaxAppFor characters): "Shopkeepers register their shop, list stock
	// and prices; delivery riders take orders."
	For string `json:"for"`
	// URL is where the app is served once a release gave it its address
	// ("https://partner-…"); "" before.
	URL string `json:"url,omitempty"`
}

const (
	// MaxApps is the most apps a project has besides its main one:
	// Inframan gives a web service five more automatic addresses at most,
	// and RAK keeps one spare.
	MaxApps = 4
	// MaxAppTitle and MaxAppFor are the longest an app's title and its
	// sentence of who it is for are.
	MaxAppTitle = 30
	MaxAppFor   = 200
	// MinAppName and MaxAppName are an app's name's shortest and longest.
	MinAppName = 2
	MaxAppName = 12
)

// AppNameRe is an app's name: lower-case letters and digits, a letter
// first. No hyphen, so the frontend reads the name back as its address's
// first word up to the first hyphen.
var AppNameRe = regexp.MustCompile(`^[a-z][a-z0-9]*$`)

// reservedAppNames are names no app takes: web is the main app's (its
// address is web-<slug>), and the rest read as RAK's or the platform's.
var reservedAppNames = map[string]bool{"web": true, "www": true, "api": true, "rak": true, "main": true, "app": true}

// AppNameProblem is why name is not an app's name, "" where it is.
func AppNameProblem(name string) string {
	switch {
	case len(name) < MinAppName || len(name) > MaxAppName:
		return fmt.Sprintf("an app's name is %d to %d characters; %q is %d", MinAppName, MaxAppName, name, len(name))
	case !AppNameRe.MatchString(name):
		return fmt.Sprintf("an app's name is lower-case letters and digits, a letter first; %q is not", name)
	case reservedAppNames[name]:
		return fmt.Sprintf("%q is a name RAK keeps for itself; give the app another (partner, seller, rider, staff…)", name)
	}
	return ""
}

// AppsProblem is why apps are not a project's apps, "" where they are: each
// name an app's (AppNameProblem) and its own, each a title and a sentence of
// who it is for, MaxApps at most.
func AppsProblem(apps []App) string {
	if len(apps) > MaxApps {
		return fmt.Sprintf("a project has %d apps besides its main one at most; these are %d", MaxApps, len(apps))
	}
	seen := map[string]bool{}
	for i, a := range apps {
		if why := AppNameProblem(a.Name); why != "" {
			return fmt.Sprintf("apps[%d]: %s", i, why)
		}
		if seen[a.Name] {
			return fmt.Sprintf("apps[%d]: %q is another app's name too: give each app a name of its own", i, a.Name)
		}
		seen[a.Name] = true
		if t := strings.TrimSpace(a.Title); t == "" || len([]rune(t)) > MaxAppTitle {
			return fmt.Sprintf("apps[%d].title is 1 to %d characters", i, MaxAppTitle)
		}
		if f := strings.TrimSpace(a.For); f == "" || len([]rune(f)) > MaxAppFor {
			return fmt.Sprintf("apps[%d].for is 1 to %d characters: who the app is for and what they do in it", i, MaxAppFor)
		}
	}
	return ""
}

// MergeApps is the project's apps once more are accepted: each of more
// added, or, where the project has an app of its name, its title and its
// sentence replaced (its URL kept); the project's other apps kept, in
// their order, the new ones after. An app is never taken away by a spec or
// a change: its address may be in people's hands.
func MergeApps(have, more []App) []App {
	out := make([]App, 0, len(have)+len(more))
	at := map[string]int{}
	for _, a := range have {
		at[a.Name] = len(out)
		out = append(out, a)
	}
	for _, a := range more {
		a.Title, a.For = strings.TrimSpace(a.Title), strings.TrimSpace(a.For)
		if i, ok := at[a.Name]; ok {
			out[i].Title, out[i].For = a.Title, a.For
			continue
		}
		a.URL = ""
		at[a.Name] = len(out)
		out = append(out, a)
	}
	return out
}

// AppNames are the apps' names, in their order.
func AppNames(apps []App) []string {
	out := make([]string, len(apps))
	for i, a := range apps {
		out[i] = a.Name
	}
	return out
}

// AppNamed is the app of name, ok false where there is none.
func AppNamed(apps []App, name string) (App, bool) {
	for _, a := range apps {
		if a.Name == name {
			return a, true
		}
	}
	return App{}, false
}

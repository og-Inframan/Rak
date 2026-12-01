package api

import (
	"encoding/json"
	"html"
	"regexp"
	"strings"
)

// A project's apps (RAK's several apps): each is served at an address of its
// own, https://<name>-<slug>…, the main app's word web, and every address
// reaches this one server and this one build. Each app has its own logo,
// icons and manifest, which the app's frontend builds into icons/<app>/
// (RAK's .rak/icons.sh: "main" for the main app), so the server answers
// each address with its own app's: the site's /manifest.webmanifest,
// /favicon.svg and /apple-touch-icon.png are the app's own, and its page
// (index.html) carries the app's own theme-color, and, but for the main
// app's, its own title. A phone adding the page to its home screen, a
// browser's tab and RAK's Android builds read them as the page loads, so
// nothing is swapped in by a script after. A host that is no app's (an
// owner's own domain, an address of none of the apps) and a site with no
// icons/<app>/ are answered as before: the site's own files.

// appIcons are the site's paths an app answers with a file of its own
// icons/<app>/, by that file's name.
var appIcons = map[string]string{
	"manifest.webmanifest": "manifest.webmanifest",
	"favicon.svg":          "logo.svg",
	"apple-touch-icon.png": "apple-touch-icon.png",
}

// mainApp is the main app's name among the site's icons/; its address's
// first word is mainWord.
const (
	mainApp  = "main"
	mainWord = "web"
)

// appWordRe is an app's name: an address's first word, as RAK names apps.
var appWordRe = regexp.MustCompile(`^[a-z][a-z0-9]*$`)

// appSite is what an app of the project answers with of its own.
type appSite struct {
	// files are the site's paths whose file is the app's own (appIcons).
	files map[string]*file
	// index is the page with the app's own head; nil where the site has no
	// page.
	index *file
}

// appManifest is what of an app's manifest its page carries.
type appManifest struct {
	Name      string `json:"name"`
	ShortName string `json:"short_name"`
	Theme     string `json:"theme_color"`
}

// appSites are the apps of files that have icons of their own, by name: each
// whose icons/<app>/manifest.webmanifest reads as a manifest.
func appSites(files map[string]*file, index *file) map[string]*appSite {
	out := map[string]*appSite{}
	for name, f := range files {
		dir, ok := strings.CutSuffix(name, "/manifest.webmanifest")
		app, inIcons := strings.CutPrefix(dir, "icons/")
		if !ok || !inIcons || !appWordRe.MatchString(app) {
			continue
		}
		var m appManifest
		if json.Unmarshal(f.body, &m) != nil {
			continue
		}
		a := &appSite{files: map[string]*file{}}
		for site, own := range appIcons {
			if g := files["icons/"+app+"/"+own]; g != nil {
				a.files[site] = g
			}
		}
		if index != nil {
			a.index = newFile("index.html", appHead(index.body, app == mainApp, m))
		}
		out[app] = a
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// appOf is the app a request's host is: its first label's first word, up to
// its first hyphen (partner of partner-shop.….live; web, the main app's, is
// mainApp), where the site has that app's icons; nil otherwise.
func (s *site) appOf(host string) *appSite {
	if len(s.apps) == 0 {
		return nil
	}
	first, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(host)), ".")
	word, _, _ := strings.Cut(first, "-")
	if word == mainWord {
		word = mainApp
	}
	return s.apps[word]
}

var (
	headEndRe    = regexp.MustCompile(`(?i)</head\s*>`)
	titleRe      = regexp.MustCompile(`(?is)(<title[^>]*>).*?(</title\s*>)`)
	themeColorRe = regexp.MustCompile(`(?i)<meta\s[^>]*name\s*=\s*["']theme-color["'][^>]*>`)
	appTitleRe   = regexp.MustCompile(`(?i)<meta\s[^>]*name\s*=\s*["']apple-mobile-web-app-title["'][^>]*>`)
	hexColorRe   = regexp.MustCompile(`^#[0-9a-fA-F]{3}([0-9a-fA-F]{3})?$`)
)

// appHead is page with the app's own head: its theme-color the manifest's,
// and, for an app but the main one (whose title is the page's own), its
// title and its name under a home screen's icon the manifest's. A tag the
// page lacks is added at its head's end.
func appHead(page []byte, main bool, m appManifest) []byte {
	out := string(page)
	set := func(re *regexp.Regexp, tag string) {
		if re.MatchString(out) {
			out = re.ReplaceAllLiteralString(out, tag)
			return
		}
		if loc := headEndRe.FindStringIndex(out); loc != nil {
			out = out[:loc[0]] + tag + "\n  " + out[loc[0]:]
		}
	}
	if hexColorRe.MatchString(m.Theme) {
		set(themeColorRe, `<meta name="theme-color" content="`+html.EscapeString(m.Theme)+`" />`)
	}
	if main {
		return []byte(out)
	}
	if name := strings.TrimSpace(m.Name); name != "" && titleRe.MatchString(out) {
		out = titleRe.ReplaceAllString(out, "${1}"+strings.ReplaceAll(html.EscapeString(name), "$", "$$")+"${2}")
	}
	if short := strings.TrimSpace(m.ShortName); short != "" {
		set(appTitleRe, `<meta name="apple-mobile-web-app-title" content="`+html.EscapeString(short)+`" />`)
	}
	return []byte(out)
}

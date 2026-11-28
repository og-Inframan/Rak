package reference

import (
	"context"
	"errors"
	"regexp"
	"strings"
)

// The project's own app, in the middle of a project: what its code says of
// its pages, read from its repository through RAK's GitHub App as a
// reference is attached, for the planner to compare journeys with.

// FileReader reads a file of a repository on a branch: RAK's GitHub App
// (githubapp.GitHub's File).
type FileReader interface {
	File(ctx context.Context, repo, branch, path string) ([]byte, error)
}

// The files of a RAK app that say what it has: its routes, and the code map
// its first builder writes.
const (
	AppRoutesFile = "frontend/src/App.jsx"
	AppNotesFile  = ".rak/design-notes.md"
	// MaxAppNotes is the most of the design notes kept, in characters: the
	// builder writes 4 KB at most.
	MaxAppNotes = 4000
)

// AppNow is a RAK app as its repository says it is.
type AppNow struct {
	// Routes are the paths its frontend's routes declare, in order, "/" for
	// an index route; the catch-all (*) left out.
	Routes []string
	// Notes is its builder's design notes, cut to MaxAppNotes.
	Notes string
}

var (
	routeTagRE  = regexp.MustCompile(`<Route\b[^>]*>`)
	routeAttrRE = regexp.MustCompile("\\bpath\\s*=\\s*\\{?\\s*[\"'`]([^\"'`]{1,120})[\"'`]")
	indexAttrRE = regexp.MustCompile(`\bindex\b`)
)

// ReadApp reads the app's routes and its design notes from repo's branch. A
// file that is not there is none; another failure is returned with what
// was read of the other.
func ReadApp(ctx context.Context, f FileReader, repo, branch string) (AppNow, error) {
	var now AppNow
	var firstErr error
	keep := func(err error) {
		if err != nil && !notThere(err) && firstErr == nil {
			firstErr = err
		}
	}
	if src, err := f.File(ctx, repo, branch, AppRoutesFile); err == nil {
		now.Routes = AppRoutes(string(src))
	} else {
		keep(err)
	}
	if notes, err := f.File(ctx, repo, branch, AppNotesFile); err == nil {
		now.Notes, _ = clip(cleanText(string(notes)), MaxAppNotes)
	} else {
		keep(err)
	}
	if now.Routes == nil {
		now.Routes = []string{}
	}
	return now, firstErr
}

// AppRoutes are the paths a React Router file's <Route> elements declare,
// each once, in order: "/" for an index route, "/" put before a relative
// path, the catch-all left out.
func AppRoutes(src string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, tag := range routeTagRE.FindAllString(src, -1) {
		p := ""
		if m := routeAttrRE.FindStringSubmatch(tag); m != nil {
			p = strings.TrimSpace(m[1])
		} else if indexAttrRE.MatchString(tag) {
			p = "/"
		}
		if p == "" || p == "*" || p == "/*" {
			continue
		}
		if !strings.HasPrefix(p, "/") {
			p = "/" + p
		}
		p = cleanLine(p, 120)
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}

// notThere says err is GitHub's 404: the file is not in the repository.
func notThere(err error) bool {
	var s interface{ HTTPStatus() int }
	if errors.As(err, &s) {
		return s.HTTPStatus() == 404
	}
	return false
}

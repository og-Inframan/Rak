// Package template is the files RAK commits to a new project's repository
// (docs/plans/design-flow.md, "Template, starter app and skills"):
// inframan.yaml, two Inframan applications in one file (the app, __APP__:
// the starter app's api and web and its database; and the builder agents
// alone, BuilderApplication(__APP__) in RAK's namespace, released without
// waiting for the app: BuilderAgent for step 1, StepsAgent for the rest),
// the starter app itself (frontend/ and backend/), the design skills the
// builder follows (.rak/skills/), a README and the .gitignore files. Their
// content is files/.
//
// A file named *.tmpl is a template: its placeholders are filled and the
// suffix taken off. __APP__ is the project's slug, and __NAME__ is the
// variable NAME of Vars (RAK_KIT_URL and RAK_KIT_KEY, which RAK Kit gives the
// app's api). Every other file is committed byte for byte, so nothing
// vendored or generated (Impeccable's skill, package-lock.json) is ever
// changed by a fill. Go's own files are templates too, for another reason: a
// go.mod, or a .go file the api module would compile, cannot be embedded as
// it is, so the starter's backend is go.mod.tmpl and *.go.tmpl here.
package template

import (
	"embed"
	"fmt"
	"io/fs"
	"regexp"
	"sort"
	"strings"
)

//go:embed all:files
var files embed.FS

// Vars are the values a template's placeholders take, by name: Vars{
// "RAK_KIT_URL": "https://kit-…"} fills __RAK_KIT_URL__.
type Vars map[string]string

// BuilderSuffix is what the builder's application's name adds to the app's:
// inframan.yaml declares the app as the section __APP__ and RAK's builder
// agent, alone, as the section __APP__-builder, so the builder is released
// on its own (a minute: nothing to build) while the app's first release
// installs its database and builds its images.
const BuilderSuffix = "-builder"

// BuilderApplication is the name of the builder's application, and of its
// section of inframan.yaml, for the app's slug.
func BuilderApplication(app string) string { return app + BuilderSuffix }

// BuilderNamespace is the namespace the builder's application deploys into:
// RAK's own, where RAK's MCP server is, which an agent calls only in its own
// namespace (docs/plans/builder-loop.md). A service's name is one
// application's in a namespace, so each project's agents carry its slug.
const BuilderNamespace = "rak"

// The builder application's two agents, by the prefix of their names.
const (
	// BuilderAgentPrefix names the agent that builds step 1, and a fix of it.
	BuilderAgentPrefix = "builder-"
	// StepsAgentPrefix names the agent that builds every later step in one
	// run, and each change and fix.
	StepsAgentPrefix = "steps-"
)

// BuilderAgent and StepsAgent are the builder application's agents for the
// app's slug.
func BuilderAgent(app string) string { return BuilderAgentPrefix + app }
func StepsAgent(app string) string   { return StepsAgentPrefix + app }

// AgentOf reads an agent's service name back: the app's slug it builds, and
// whether it is the steps agent; ok is false for a name that is neither.
func AgentOf(service string) (app string, steps, ok bool) {
	if a, found := strings.CutPrefix(service, BuilderAgentPrefix); found && slugRe.MatchString(a) {
		return a, false, true
	}
	if a, found := strings.CutPrefix(service, StepsAgentPrefix); found && slugRe.MatchString(a) {
		return a, true, true
	}
	return "", false, false
}

// maxVersionSuffix is the most Inframan adds to a service's name for one
// of its versions, "-v<revision>", allowing five digits: a version's name is
// a Kubernetes label value and a container's name, 63 characters at most.
const maxVersionSuffix = len("-v99999")

// labelMax is a DNS label's and a label value's length.
const labelMax = 63

// The variables every template file may name besides __APP__.
const (
	VarKitURL = "RAK_KIT_URL" // RAK Kit's public address, an https origin
	VarKitKey = "RAK_KIT_KEY" // the app's RAK Kit key, kit.AppKey of its slug
	// VarRAKOrigin is RAK's own origin (RAK_PUBLIC_URL's), which may frame
	// the app's pages: RAK's live view shows the app as it is built.
	VarRAKOrigin = "RAK_ORIGIN"
)

var (
	slugRe        = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	varNameRe     = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)
	placeholderRe = regexp.MustCompile(`__[A-Z][A-Z0-9_]*__`)
)

// Render is the template's files for app, path → content, ".tmpl" taken off
// and each placeholder filled. It refuses an app that is not a slug, a value
// a file could not hold as it is (a quote, a backslash, a dollar, a control
// character: the values go into YAML strings and nginx's configuration), and
// a template file that names a placeholder no variable fills.
func Render(app string, vars Vars) (map[string][]byte, error) {
	return render(files, "files", app, vars)
}

// checkVar refuses a variable that is not a name, or a value a file could
// not hold as it is.
func checkVar(name, value string) error {
	if !varNameRe.MatchString(name) || name == "APP" {
		return fmt.Errorf("template: %q is not a variable's name", name)
	}
	if value == "" || strings.ContainsAny(value, "\"\\'`$") || strings.ContainsFunc(value, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return fmt.Errorf("template: %s is %q: a variable is one line with no quote, backslash, dollar or control character", name, value)
	}
	return nil
}

func render(fsys fs.FS, root, app string, vars Vars) (map[string][]byte, error) {
	if !slugRe.MatchString(app) {
		return nil, fmt.Errorf("template: %q is not an app's slug (lower-case letters, digits and hyphens)", app)
	}
	if b := BuilderApplication(app); !slugRe.MatchString(b) {
		// The builder's application is a DNS label too.
		return nil, fmt.Errorf("template: %q is too long an app's slug: its builder's application %q is over 63 characters", app, b)
	}
	for _, agent := range []string{BuilderAgent(app), StepsAgent(app)} {
		// Each version of an agent is <agent>-v<revision>: its pods' label
		// and its container's name.
		if len(agent)+maxVersionSuffix > labelMax {
			return nil, fmt.Errorf("template: %q is too long an app's slug: its agent %s's versions would be over %d characters", app, agent, labelMax)
		}
	}
	fill := []string{"__APP__", app}
	known := map[string]bool{"__APP__": true}
	names := make([]string, 0, len(vars))
	for name := range vars {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		value := vars[name]
		if err := checkVar(name, value); err != nil {
			return nil, err
		}
		fill = append(fill, "__"+name+"__", value)
		known["__"+name+"__"] = true
	}
	replacer := strings.NewReplacer(fill...)

	out := map[string][]byte{}
	err := fs.WalkDir(fsys, root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := fs.ReadFile(fsys, path)
		if err != nil {
			return err
		}
		name := strings.TrimPrefix(path, root+"/")
		if !strings.HasSuffix(name, ".tmpl") {
			out[name] = raw
			return nil
		}
		name = strings.TrimSuffix(name, ".tmpl")
		// The placeholders are read from the file as written, not as filled:
		// a value may hold what looks like one.
		for _, p := range placeholderRe.FindAllString(string(raw), -1) {
			if _, ok := known[p]; !ok {
				return fmt.Errorf("template: %s names %s, which no variable fills", name, p)
			}
		}
		out[name] = []byte(replacer.Replace(string(raw)))
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

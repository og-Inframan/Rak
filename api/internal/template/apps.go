package template

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"reflect"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Several apps in one project (docs/plans/several-apps.md): a project is
// its main app and, once its spec or a change gives it more, other apps,
// each an entry point of its own into the same repository's pages and
// backend, at an address of its own. Inframan serves the app's web service
// at each of them (its auto_domain_names, ApplyAppNames), and the frontend
// tells the apps apart by the address it was asked at (frontend/src/rak/
// apps.js, which reads the list RAK writes in apps.json). RAK writes all
// three; the builder reads them and never edits them.

// The frontend's two files of the project's apps.
const (
	// AppsJSONFile is the list of the project's apps besides its main one
	// (AppsJSON), which RAK writes whenever they change.
	AppsJSONFile = "frontend/src/rak/apps.json"
	// AppsJSFile reads it: which app a page is in, and an app's address.
	// It is the template's own (AppsJS), the same in every repository.
	AppsJSFile = "frontend/src/rak/apps.js"
)

// AppNamesKey is the web service's key of its more automatic addresses: each
// name is served at https://<name>-<slug>.<infra>.<domain> too.
const AppNamesKey = "auto_domain_names"

// App is one of a project's apps besides its main one, as apps.json lists
// it: its name (its address's first word), its title, who it is for, and
// its address, "" before a release gives it one.
type App struct {
	Name  string `json:"name"`
	Title string `json:"title"`
	For   string `json:"for"`
	URL   string `json:"url"`
}

// AppsJSON is apps.json for apps: {"apps": [...]}, indented, in the apps'
// order, ending with a line break, so the same apps are always the same
// bytes. No apps is {"apps": []}, the template's own.
func AppsJSON(apps []App) []byte {
	if apps == nil {
		apps = []App{}
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(struct {
		Apps []App `json:"apps"`
	}{apps}); err != nil {
		panic(fmt.Sprintf("template: apps.json: %v", err)) // strings alone never fail
	}
	return b.Bytes()
}

// AppsJS is apps.js as the template has it: every repository's is these
// bytes, so the orchestrator writes it where a repository's differs.
func AppsJS() []byte {
	raw, err := fs.ReadFile(files, "files/"+AppsJSFile)
	if err != nil {
		panic(fmt.Sprintf("template: %s is not embedded: %v", AppsJSFile, err))
	}
	return raw
}

// appNameRe is a name ApplyAppNames writes: store.AppNameProblem's names,
// which are DNS labels' first words.
var appNameRe = regexp.MustCompile(`^[a-z][a-z0-9]*$`)

// appNamesComment is what RAK writes after the names it adds.
const appNamesComment = "# the project's other apps, each at its own address: RAK writes these"

// ApplyAppNames makes the app's web service (the service web, of type web,
// in the app's section) served at the addresses of names too: its
// auto_domain_names exactly names, on one line ([partner, admin]), added
// after its auto_domain where it has none, or written over the list there;
// taken out, its line and all, where names is empty. Every other byte of the
// file is kept, and the result is read back and compared with the file
// before it is returned. changed is false where the file says names
// already. It reads both forms of the file: the app's section under
// applications:, or one application.
func ApplyAppNames(file []byte, app string, names []string) (out []byte, changed bool, err error) {
	seen := map[string]bool{}
	for _, n := range names {
		if !appNameRe.MatchString(n) || seen[n] {
			return nil, false, fmt.Errorf("template: %q is not an app's name, or is another's too", n)
		}
		seen[n] = true
	}
	return applyWebList(file, app, webList{key: AppNamesKey, comment: appNamesComment,
		what: "give the app's web service its apps' addresses"}, names)
}

// webList is a list RAK writes on the app's web service, one value a word:
// its key, the comment RAK writes after it, and what writing it is, for a
// refusal ("give the app's web service its apps' addresses").
type webList struct {
	key, comment, what string
	// refuseBeside are keys of web the list cannot be written beside.
	refuseBeside []string
}

// applyWebList makes the app's web service's list l exactly values, as
// ApplyAppNames says of auto_domain_names.
func applyWebList(file []byte, app string, l webList, values []string) (out []byte, changed bool, err error) {
	if !slugRe.MatchString(app) {
		return nil, false, fmt.Errorf("template: %q is not an app's slug", app)
	}
	refuse := func(format string, args ...any) error {
		return fmt.Errorf("template: cannot "+l.what+": "+format, args...)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(file, &doc); err != nil {
		return nil, false, refuse("inframan.yaml does not read as YAML: %v", err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, false, refuse("inframan.yaml is not a mapping")
	}
	root := doc.Content[0]
	sec, path := root, []string{}
	if apps := valueOf(root, "applications"); apps != nil {
		if sec = valueOf(apps, app); sec == nil || sec.Kind != yaml.MappingNode {
			return nil, false, refuse("it has no section %s under applications:", app)
		}
		path = []string{"applications", app}
	} else if a := valueOf(root, "application"); a != nil && a.Value != app {
		return nil, false, refuse("it is the application %q, not %s", a.Value, app)
	}
	web := valueOf(valueOf(sec, "services"), "web")
	if web == nil || web.Kind != yaml.MappingNode {
		if len(values) == 0 {
			return file, false, nil
		}
		return nil, false, refuse("the app has no service web")
	}
	if t := valueOf(web, "type"); t == nil || t.Kind != yaml.ScalarNode || t.Value != "web" {
		if len(values) == 0 {
			return file, false, nil
		}
		return nil, false, refuse("the app's service web is not of type web")
	}
	if len(values) > 0 {
		for _, k := range l.refuseBeside {
			if kk, _ := pairOf(web, k); kk != nil {
				return nil, false, refuse("the service web has a %s of its own, which %s cannot be written beside", k, l.key)
			}
		}
	}
	path = append(path, "services", "web")
	e := newEditor(file)
	if err := e.setList(web, l, values); err != nil {
		return nil, false, err
	}
	if len(e.edits) == 0 {
		return file, false, nil
	}
	if out, err = e.apply(); err != nil {
		return nil, false, err
	}
	// Read back: the same file, but for the list.
	var before, after any
	if err := yaml.Unmarshal(file, &before); err != nil {
		return nil, false, err
	}
	if err := yaml.Unmarshal(out, &after); err != nil {
		return nil, false, refuse("the rewritten file does not read as YAML: %v", err)
	}
	svc, _ := dig(before, path...).(map[string]any)
	if svc == nil {
		return nil, false, refuse("the service web is not a mapping")
	}
	if len(values) == 0 {
		delete(svc, l.key)
	} else {
		list := make([]any, len(values))
		for i, n := range values {
			list[i] = n
		}
		svc[l.key] = list
	}
	if !reflect.DeepEqual(before, after) {
		return nil, false, refuse("the rewritten file differs from the file in more than web's %s", l.key)
	}
	return out, true, nil
}

// setList is applyWebList's edit of the service web.
func (e *editor) setList(web *yaml.Node, l webList, names []string) error {
	refuse := func(format string, args ...any) error {
		return fmt.Errorf("template: cannot "+l.what+": "+format, args...)
	}
	if web.Style&yaml.FlowStyle != 0 {
		return refuse("the service web is written on one line; RAK writes its %s into one written as a block", l.key)
	}
	k, v := pairOf(web, l.key)
	if k == nil {
		if len(names) == 0 {
			return nil
		}
		after := []string{"auto_domain"}
		if kk, _ := pairOf(web, "auto_domain"); kk == nil {
			after = []string{"port", "path", "type"}
		}
		return e.insert(web, after, l.key+": "+flowNames(names)+"   "+l.comment+e.nl, "the service web", l.key)
	}
	if len(names) > 0 && sameNames(v, names) {
		return nil
	}
	name := "web's " + l.key
	if v.Anchor != "" || v.Kind == yaml.AliasNode {
		return refuse("%s is an anchor or an alias", name)
	}
	if v.Kind == yaml.SequenceNode && v.Style&yaml.FlowStyle != 0 && len(names) > 0 {
		// Written on one line: the list alone written over, a comment after
		// it kept.
		return e.replaceFlow(v, flowNames(names), name)
	}
	if v.Kind != yaml.SequenceNode && !(v.Kind == yaml.ScalarNode && v.ShortTag() == "!!null") {
		return refuse("%s is not a list", name)
	}
	// The key's lines, from its own to its value's last, written again (one
	// line) or taken out.
	start, err := e.offset(k)
	if err != nil {
		return refuse("%s: %v", name, err)
	}
	if strings.TrimSpace(string(e.file[e.lines[k.Line-1]:start])) != "" {
		return refuse("%s is not written on a line of its own", name)
	}
	last := max(k.Line, lastLine(v))
	if v.Kind == yaml.ScalarNode {
		// null, or nothing: the key's line alone.
		last = k.Line
	}
	if v.Kind == yaml.SequenceNode && v.Style&yaml.FlowStyle != 0 && v.Line != last {
		return refuse("%s is written in brackets across lines", name)
	}
	for _, item := range v.Content {
		if item.Kind != yaml.ScalarNode || item.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0 {
			return refuse("%s holds more than names", name)
		}
	}
	if v.Kind == yaml.SequenceNode && v.Style&yaml.FlowStyle == 0 {
		// A block list: its items' lines too, and the comments among them.
		for i := last; i < e.lineCount(); i++ {
			t := e.text(i)
			if strings.TrimSpace(t) == "" || indentOf(t) < k.Column-1 || (indentOf(t) == k.Column-1 && !strings.HasPrefix(strings.TrimSpace(t), "-")) {
				break
			}
			last = i + 1
		}
	}
	text := ""
	if len(names) > 0 {
		text = strings.Repeat(" ", k.Column-1) + l.key + ": " + flowNames(names) + "   " + l.comment + e.nl
	}
	e.edits = append(e.edits, edit{start: e.lines[k.Line-1], end: e.lines[last], text: text})
	return nil
}

// sameNames says a node is the list of names, however each is written.
func sameNames(v *yaml.Node, names []string) bool {
	if v == nil || v.Kind != yaml.SequenceNode || len(v.Content) != len(names) {
		return false
	}
	for i, n := range v.Content {
		if n.Kind != yaml.ScalarNode || n.ShortTag() != "!!str" || n.Value != names[i] {
			return false
		}
	}
	return true
}

// flowNames is names as a list on one line: each plain, but a word YAML
// would read as other than a string (off, true, null…), which is quoted.
func flowNames(names []string) string {
	parts := make([]string, len(names))
	for i, n := range names {
		parts[i] = n
		if !plainString(n) {
			parts[i] = strconv.Quote(n)
		}
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

// plainString says a word is a string written plain: YAML 1.2 reads it so,
// and so do readers of YAML 1.1, whose yes, no, on and off are booleans.
func plainString(s string) bool {
	switch strings.ToLower(s) {
	case "y", "n", "yes", "no", "on", "off", "true", "false", "null":
		return false
	}
	var n yaml.Node
	return yaml.Unmarshal([]byte(s), &n) == nil && len(n.Content) == 1 && n.Content[0].ShortTag() == "!!str"
}

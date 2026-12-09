package template

import (
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// An app begins as the frontend alone (docs/plans/live-build.md): one web
// service, web, built from frontend/ and served by nginx, with no server and
// no database. Once a step needs the server, RAK writes the backend's
// declaration into the app's section of its inframan.yaml before the
// builder runs (ApplyBackend), and web becomes the app's one server: built
// by the Dockerfile at the repository's root, the backend with the
// frontend's build in it, serving /api/, the pages and /healthz on its one
// port, given RAK Kit's settings and its database. An app is one service
// either way, so its address (web-<app>…) never changes; a file adds, and
// never takes out, so nothing is ever removed of it.

// Backend is what an app's server is given as RAK declares it.
type Backend struct {
	// Vars are the template's variables: RAK Kit's address and the app's
	// key there (VarKitURL, VarKitKey), which web's env is given.
	Vars Vars
	// SharedDatabase is the install of a Postgres shared with other apps
	// (RAK_FREE_DB_INSTALL's), which web connects to as DATABASE_URL:
	// postgres/<install>; empty, the app is given a database of its own,
	// AppDatabase of its slug, in its section's appstore (appDatabase).
	SharedDatabase string
}

// AppDatabase is the name of an app's own database: its install's in the
// infrastructure, shared with every other app there, so it carries the
// app's slug.
func AppDatabase(app string) string { return app + "-db" }

// The app's own database, declared by its app alone: on an infrastructure
// with a shared Postgres (Inframan's, on nonprod GKE, as Prod is) a database
// and a login of its own in it, with no pod, disk or backup bucket of its
// own; on one without, a Postgres of Inframan's default size. A size, a
// version or a backup hour would make it a Postgres of its own on Prod too.
var appDatabase = fields("app", "postgres")

// What web is built and runs with as the frontend alone, and as the app's
// one server.
var (
	frontendPath      = "frontend"
	serverPath        = "."
	frontendResources = fields("cpu_request", `"20m"`, "memory_request", `"32Mi"`, "cpu_limit", `"250m"`, "memory_limit", `"128Mi"`)
	serverResources   = fields("cpu_request", `"50m"`, "memory_request", `"64Mi"`, "cpu_limit", `"500m"`, "memory_limit", `"256Mi"`)
)

// serverBuild is web's build as the one server, in YAML's flow style.
const serverBuild = "{method: docker, dockerfile: ./Dockerfile, watch_paths: [frontend, backend]}"

// The service names of an app's section RAK reads: the one service of a new
// project's app, and the api of a project made before, which has one.
const (
	webService = "web"
	apiService = "api"
)

// HasServer says the app's section of a project's inframan.yaml declares a
// server: web as the app's one server, or the api of a project made before
// (or the one application of one made before the builder's own); false while
// web is the frontend alone.
func HasServer(file []byte, app string) (bool, error) {
	a, err := readApp(file, app)
	if err != nil {
		return false, err
	}
	return a.server(), nil
}

// ApplyBackend writes the backend's declaration into a project's
// inframan.yaml, in the app's section, where web is still the frontend
// alone: web's path becomes the repository's root and its build the root's
// Dockerfile, watching frontend/ and backend/; its resources a server's
// (where they are the frontend's still); its env gains RAK_KIT_URL and
// RAK_KIT_KEY, and its connections DATABASE_URL, to the app's own database
// (added to the section's appstore) or to b.SharedDatabase. changed is false
// where the app has its server already, or an api of a project made before,
// so a stage begun again declares nothing twice. Every other line is kept
// byte for byte, comments included, and the result is read back as the file
// with exactly those changes before it is returned.
func ApplyBackend(file []byte, app string, b Backend) (out []byte, changed bool, err error) {
	for _, name := range []string{VarKitURL, VarKitKey} {
		if err := checkVar(name, b.Vars[name]); err != nil {
			return nil, false, err
		}
	}
	return applyServer(file, app, b, kitEnv(b))
}

// kitEnv is RAK Kit's settings as web's env is given them.
func kitEnv(b Backend) []field {
	return []field{
		{key: "RAK_KIT_URL", token: strconv.Quote(b.Vars[VarKitURL])},
		{key: "RAK_KIT_KEY", token: strconv.Quote(b.Vars[VarKitKey])},
	}
}

// applyServer makes web the app's one server, its env given env: what
// ApplyBackend says, for either form of the server.
func applyServer(file []byte, app string, b Backend, env []field) (out []byte, changed bool, err error) {
	if !slugRe.MatchString(app) {
		return nil, false, fmt.Errorf("template: %q is not an app's slug", app)
	}
	if b.SharedDatabase != "" && !slugRe.MatchString(b.SharedDatabase) {
		return nil, false, fmt.Errorf("template: %q is not an install's name", b.SharedDatabase)
	}
	a, err := readApp(file, app)
	if err != nil {
		return nil, false, err
	}
	if a.server() {
		return file, false, nil
	}
	refuse := func(format string, args ...any) error {
		return fmt.Errorf("template: cannot declare the app's server in inframan.yaml: "+format, args...)
	}
	web := a.web
	if web.Style&yaml.FlowStyle != 0 || len(web.Content) == 0 {
		return nil, false, refuse("web is written on one line; RAK declares the server in a web written as a block")
	}
	e := newEditor(file)
	what := "the service web"
	if err := e.setScalar(web, "path", serverPath, what, nil); err != nil {
		return nil, false, err
	}
	switch k, v := pairOf(web, "build"); {
	case k == nil:
		if err := e.insert(web, []string{"path", "port", "type"}, "build: "+serverBuild+e.nl, what, "build"); err != nil {
			return nil, false, err
		}
	case v.Kind == yaml.MappingNode && v.Style&yaml.FlowStyle != 0 && v.Anchor == "":
		if err := e.replaceFlow(v, serverBuild, what+"'s build"); err != nil {
			return nil, false, err
		}
	case v.Kind == yaml.MappingNode && len(v.Content) > 0 && v.Anchor == "":
		lines := "method: docker" + e.nl + "dockerfile: ./Dockerfile" + e.nl + "watch_paths: [frontend, backend]" + e.nl
		if err := e.replaceBlock(k, v, indentLines(lines, v.Column-1, e.nl), what+"'s build"); err != nil {
			return nil, false, err
		}
	default:
		return nil, false, refuse("web's build is not a mapping RAK can write over")
	}
	resized := equal(valueOf(web, "resources"), frontendResources)
	if resized {
		if err := e.setMapping(web, "resources", serverResources, false, what, nil); err != nil {
			return nil, false, err
		}
	}
	if err := e.addEntries(web, "env", env, what); err != nil {
		return nil, false, err
	}
	database := b.SharedDatabase
	if database == "" {
		database = AppDatabase(app)
	}
	conn := []field{{key: "DATABASE_URL", token: "postgres/" + database}}
	if err := e.addEntries(web, "connections", conn, what); err != nil {
		return nil, false, err
	}
	if b.SharedDatabase == "" {
		if err := e.addDatabase(a.section, a.services, app); err != nil {
			return nil, false, err
		}
	}
	out, err = e.apply()
	if err != nil {
		return nil, false, err
	}
	if err := checkBackend(file, out, app, b, database, resized, env); err != nil {
		return nil, false, fmt.Errorf("template: inframan.yaml could not be given its server in place: %v", err)
	}
	return out, true, nil
}

// appOf is the app's section of a project's inframan.yaml, as far as its
// server goes.
type appOf struct {
	// legacy is a file of one application, the app and its builder in one:
	// a project made before, whose app has its api.
	legacy   bool
	section  *yaml.Node
	services *yaml.Node
	api, web *yaml.Node
}

// server says the app has its server: an api, or web built as one.
func (a appOf) server() bool {
	if a.legacy || a.api != nil {
		return true
	}
	path := valueOf(a.web, "path")
	return path == nil || path.Kind != yaml.ScalarNode || path.Value != frontendPath
}

func readApp(file []byte, app string) (appOf, error) {
	refuse := func(format string, args ...any) (appOf, error) {
		return appOf{}, fmt.Errorf("template: cannot read the app's server in inframan.yaml: "+format, args...)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(file, &doc); err != nil {
		return refuse("it does not read as YAML: %v", err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return refuse("it is not a mapping")
	}
	apps := valueOf(doc.Content[0], "applications")
	if apps == nil {
		// One application, the app and its builder in one: a project made
		// before the builder had a section of its own, with its api.
		return appOf{legacy: true}, nil
	}
	if apps.Kind != yaml.MappingNode {
		return refuse("its applications: is not a mapping")
	}
	sec := valueOf(apps, app)
	if sec == nil || sec.Kind != yaml.MappingNode {
		return refuse("it has no section %s under applications:", app)
	}
	services := valueOf(sec, "services")
	if services == nil || services.Kind != yaml.MappingNode {
		return refuse("the section %s has no services: mapping", app)
	}
	a := appOf{section: sec, services: services, api: valueOf(services, apiService), web: valueOf(services, webService)}
	if a.api != nil {
		return a, nil
	}
	if a.web == nil || a.web.Kind != yaml.MappingNode {
		return refuse("the section %s declares no web service", app)
	}
	return a, nil
}

// indentLines is lines (each ending in a break) each indented by indent,
// but for a blank one.
func indentLines(lines string, indent int, nl string) string {
	var b strings.Builder
	for _, l := range strings.SplitAfter(lines, nl) {
		switch {
		case l == "":
		case strings.TrimSpace(l) == "":
			b.WriteString(l)
		default:
			b.WriteString(strings.Repeat(" ", indent) + l)
		}
	}
	return b.String()
}

// end is the offset of the line after the last of the block mapping m: its
// last key's value, and any line indented as far as m's keys after it (a
// value or a comment of m's), blank lines between them kept inside.
func (e *editor) end(m *yaml.Node) int {
	indent := m.Content[0].Column - 1
	last := lastLine(m) - 1 // 0-based
	for i := last + 1; i < e.lineCount(); i++ {
		t := e.text(i)
		if strings.TrimSpace(t) == "" {
			continue
		}
		if indentOf(t) < indent {
			break
		}
		last = i
	}
	return e.lines[last+1]
}

// appendTo adds lines (each ending in a break) at the end of the block
// mapping m, indented as m's keys.
func (e *editor) appendTo(m *yaml.Node, lines string) {
	at := e.end(m)
	e.edits = append(e.edits, edit{start: at, end: at, text: e.breakBefore(at) + indentLines(lines, m.Content[0].Column-1, e.nl)})
}

// addEntries makes key of the block mapping m a mapping that holds each of
// want's keys: added at m's end as a block where m has no key, and each it
// lacks added at the end of the one there. A key there already keeps its
// value.
func (e *editor) addEntries(m *yaml.Node, key string, want []field, what string) error {
	k, v := pairOf(m, key)
	name := what + "'s " + key
	switch {
	case k == nil:
		e.appendTo(m, key+":"+e.nl+blockText(want, 2, e.nl))
		return nil
	case v.Anchor != "" || v.Kind == yaml.AliasNode:
		return fmt.Errorf("template: cannot declare the app's server in inframan.yaml: %s is an anchor or an alias", name)
	case v.Kind == yaml.ScalarNode && v.ShortTag() == "!!null" && v.Value == "":
		// Written as nothing: the block goes under the key.
		at := e.lines[k.Line]
		e.edits = append(e.edits, edit{start: at, end: at, text: e.breakBefore(at) + blockText(want, k.Column-1+2, e.nl)})
		return nil
	case v.Kind == yaml.MappingNode && v.Style&yaml.FlowStyle != 0 && len(v.Content) == 0:
		return e.replaceFlow(v, flowText(want), name)
	case v.Kind == yaml.MappingNode && v.Style&yaml.FlowStyle == 0 && len(v.Content) > 0:
		var add []field
		for _, f := range want {
			if valueOf(v, f.key) == nil {
				add = append(add, f)
			}
		}
		if len(add) > 0 {
			e.appendTo(v, blockText(add, 0, e.nl))
		}
		return nil
	}
	return fmt.Errorf("template: cannot declare the app's server in inframan.yaml: %s is not a mapping written as a block", name)
}

// addDatabase gives the app's section its own database: an appstore entry,
// in a block of its own before services: where it has no appstore, and at
// the end of the one there otherwise.
func (e *editor) addDatabase(sec, services *yaml.Node, app string) error {
	return e.addDatabaseSaying(sec, app, []string{
		"The app's database, given as a step first needed the server: a",
		"database of its own in the infrastructure's shared Postgres. Its",
		"name is the infrastructure's, shared with every other app there.",
	})
}

// addDatabaseSaying is addDatabase with the comment lines above an appstore
// it adds.
func (e *editor) addDatabaseSaying(sec *yaml.Node, app string, why []string) error {
	db := AppDatabase(app)
	entry := db + ":" + e.nl + blockText(appDatabase, 2, e.nl)
	k, v := pairOf(sec, "appstore")
	switch {
	case k == nil:
		sk, _ := pairOf(sec, "services")
		if sk == nil {
			return errors.New("template: cannot declare the app's database in inframan.yaml: its section has no services")
		}
		at := e.lines[sk.Line-1]
		text := ""
		for _, l := range why {
			text += "# " + l + e.nl
		}
		text += "appstore:" + e.nl + indentLines(entry, 2, e.nl) + e.nl
		e.edits = append(e.edits, edit{start: at, end: at, text: indentLines(text, sk.Column-1, e.nl)})
		return nil
	case v.Kind == yaml.MappingNode && v.Style&yaml.FlowStyle == 0 && len(v.Content) > 0 && v.Anchor == "":
		if valueOf(v, db) == nil {
			e.appendTo(v, entry)
		}
		return nil
	}
	return errors.New("template: cannot declare the app's server in inframan.yaml: its appstore is not a mapping written as a block")
}

// checkBackend reads out back: the file with web made the app's one server
// and nothing else of it changed.
func checkBackend(file, out []byte, app string, b Backend, database string, resized bool, envFields []field) error {
	var want, got map[string]any
	if err := yaml.Unmarshal(file, &want); err != nil {
		return err
	}
	if err := yaml.Unmarshal(out, &got); err != nil {
		return fmt.Errorf("it no longer reads as YAML: %v", err)
	}
	sec, _ := dig(want, "applications", app).(map[string]any)
	web, _ := dig(sec, "services", webService).(map[string]any)
	if web == nil {
		return errors.New("its web service is gone")
	}
	web["path"] = serverPath
	web["build"] = map[string]any{"method": "docker", "dockerfile": "./Dockerfile", "watch_paths": []any{"frontend", "backend"}}
	if resized {
		web["resources"] = decodedFields(serverResources)
	}
	env := ensureMap(web, "env")
	for name, value := range decodedFields(envFields) {
		if _, ok := env[name]; !ok {
			env[name] = value
		}
	}
	conns := ensureMap(web, "connections")
	if _, ok := conns["DATABASE_URL"]; !ok {
		conns["DATABASE_URL"] = "postgres/" + database
	}
	if b.SharedDatabase == "" {
		store := ensureMap(sec, "appstore")
		if _, ok := store[AppDatabase(app)]; !ok {
			store[AppDatabase(app)] = decodedFields(appDatabase)
		}
	}
	if !reflect.DeepEqual(want, got) {
		return errors.New("more of it changed than web and the app's database")
	}
	a, err := readApp(out, app)
	if err != nil {
		return err
	}
	if !a.server() {
		return errors.New("web is still the frontend alone")
	}
	return nil
}

// dig is the value at path in a decoded document, or nil.
func dig(doc any, path ...string) any {
	for _, p := range path {
		m, ok := doc.(map[string]any)
		if !ok {
			return nil
		}
		doc = m[p]
	}
	return doc
}

// ensureMap is m[key] as a mapping, made where it is nothing.
func ensureMap(m map[string]any, key string) map[string]any {
	if v, ok := m[key].(map[string]any); ok {
		return v
	}
	v := map[string]any{}
	m[key] = v
	return v
}

// decodedFields is fs as YAML decodes them.
func decodedFields(fs []field) map[string]any {
	out := map[string]any{}
	for _, f := range fs {
		var v any
		_ = yaml.Unmarshal([]byte(f.token), &v)
		out[f.key] = v
	}
	return out
}

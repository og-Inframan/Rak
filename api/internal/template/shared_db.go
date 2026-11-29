package template

import (
	"fmt"
	"reflect"
	"strings"

	"gopkg.in/yaml.v3"
)

// A Free app's server shares the Postgres every Free app shares
// (RAK_FREE_DB_INSTALL), a database of its own on it. An app given its own
// database before (AppDatabase of its slug, as every app was once) is moved
// there by ApplySharedDatabase: the DATABASE_URL of each of its services
// that connects to its own database is pointed at the shared install. Its
// own database stays declared in its section's appstore, so the release
// deletes nothing; it is deleted with Inframan's deletion, by a person.
// Nothing of its data is copied: the server makes its tables again. An app on
// rak-engine that moved onto the engine with an import (backend/import.sql,
// which copies the Go app's tables into the engine's) is told not to run it
// there (ApplyNoEngineImport): those tables are only in its own database.

// ApplySharedDatabase points the app's services from its own database to
// install. changed is false where none connects to its own database. Every
// other byte is kept, and the result is read back before it is returned.
func ApplySharedDatabase(file []byte, app, install string) (out []byte, changed bool, err error) {
	if !slugRe.MatchString(app) {
		return nil, false, fmt.Errorf("template: %q is not an app's slug", app)
	}
	if !slugRe.MatchString(install) {
		return nil, false, fmt.Errorf("template: %q is not an install's name", install)
	}
	own, shared := "postgres/"+AppDatabase(app), "postgres/"+install
	refuse := func(format string, args ...any) error {
		return fmt.Errorf("template: cannot move the app to the shared database: "+format, args...)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(file, &doc); err != nil {
		return nil, false, refuse("inframan.yaml does not read as YAML: %v", err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, false, refuse("inframan.yaml is not a mapping")
	}
	sec := doc.Content[0]
	if apps := valueOf(sec, "applications"); apps != nil {
		if sec = valueOf(apps, app); sec == nil || sec.Kind != yaml.MappingNode {
			return nil, false, refuse("it has no section %s under applications:", app)
		}
	}
	services := valueOf(sec, "services")
	if services == nil || services.Kind != yaml.MappingNode {
		return nil, false, refuse("the app declares no services: mapping")
	}
	e := newEditor(file)
	var moved []string
	for i := 0; i+1 < len(services.Content); i += 2 {
		name, svc := services.Content[i].Value, services.Content[i+1]
		conns := valueOf(svc, "connections")
		url := valueOf(conns, "DATABASE_URL")
		if url == nil || url.Kind != yaml.ScalarNode || url.Value != own {
			continue
		}
		// The value is written as it reads, plain or quoted: replaced exactly,
		// so a flow mapping's , or } after it stays.
		start, err := e.offset(url)
		if err != nil {
			return nil, false, refuse("the service %s's DATABASE_URL: %v", name, err)
		}
		written := own
		switch {
		case strings.HasPrefix(string(file[start:]), own):
		case strings.HasPrefix(string(file[start:]), `"`+own+`"`), strings.HasPrefix(string(file[start:]), "'"+own+"'"):
			written = string(file[start]) + own + string(file[start])
		default:
			return nil, false, refuse("the service %s's DATABASE_URL is not written as one value", name)
		}
		e.edits = append(e.edits, edit{start: start, end: start + len(written), text: shared})
		moved = append(moved, name)
	}
	if len(moved) == 0 {
		return file, false, nil
	}
	out, err = e.apply()
	if err != nil {
		return nil, false, err
	}
	// Read back: the same file, but for the moved connections.
	var before, after map[string]any
	if err := yaml.Unmarshal(file, &before); err != nil {
		return nil, false, err
	}
	if err := yaml.Unmarshal(out, &after); err != nil {
		return nil, false, refuse("the rewritten file does not read as YAML: %v", err)
	}
	path := []string{}
	if valueOf(doc.Content[0], "applications") != nil {
		path = []string{"applications", app}
	}
	for _, name := range moved {
		conns, _ := dig(before, append(append([]string{}, path...), "services", name, "connections")...).(map[string]any)
		if conns == nil {
			return nil, false, refuse("the service %s's connections are not a mapping", name)
		}
		conns["DATABASE_URL"] = shared
	}
	if !reflect.DeepEqual(before, after) {
		return nil, false, refuse("the rewritten file differs from the file in more than DATABASE_URL")
	}
	return out, true, nil
}

// DropOwnDatabase takes the app's own database (AppDatabase of its slug) out
// of its section's appstore, and appstore: with it where that was its one
// entry, with the comment lines just above what goes: for an app moved to a
// shared database that never served, so its own holds nothing. changed is
// false where the section declares none. A file adds and never takes out on
// Inframan, so the release that reads it waits for the install's deletion to
// be approved, where one was made (Inframan's RELEASE_WOULD_DELETE); the
// commit says so. Every other byte is kept, and the result is read back.
func DropOwnDatabase(file []byte, app string) (out []byte, changed bool, err error) {
	if !slugRe.MatchString(app) {
		return nil, false, fmt.Errorf("template: %q is not an app's slug", app)
	}
	db := AppDatabase(app)
	refuse := func(format string, args ...any) error {
		return fmt.Errorf("template: cannot take the app's own database out of inframan.yaml: "+format, args...)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(file, &doc); err != nil {
		return nil, false, refuse("inframan.yaml does not read as YAML: %v", err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, false, refuse("inframan.yaml is not a mapping")
	}
	root := doc.Content[0]
	sec, apps := root, valueOf(root, "applications")
	if apps != nil {
		if sec = valueOf(apps, app); sec == nil || sec.Kind != yaml.MappingNode {
			return nil, false, refuse("it has no section %s under applications:", app)
		}
	}
	k, v := pairOf(sec, "appstore")
	if k == nil {
		return file, false, nil
	}
	if v.Kind != yaml.MappingNode || v.Style&yaml.FlowStyle != 0 || v.Anchor != "" {
		return nil, false, refuse("its appstore is not a mapping written as a block")
	}
	at := -1
	for i := 0; i+1 < len(v.Content); i += 2 {
		if v.Content[i].Value == db {
			at = i
		}
	}
	if at < 0 {
		return file, false, nil
	}
	e := newEditor(file)
	// What goes: the entry, or appstore: whole where the entry is its one.
	from, within := v.Content[at], v
	if len(v.Content) == 2 {
		from, within = k, sec
	}
	// It ends where the next key at its level, or a level out, begins.
	end := e.lineCount()
	for _, n := range []*yaml.Node{nextKey(within, from), nextKey(sec, k), nextKey(apps, valueKey(apps, sec))} {
		if n != nil && n.Line > from.Line {
			end = n.Line - 1
			// The comment lines just above the next key are its own.
			for end > from.Line && isComment(e.text(end-1)) {
				end--
			}
			break
		}
	}
	start := from.Line - 1
	for start > 0 && isComment(e.text(start-1)) && indentOf(e.text(start-1)) == from.Column-1 {
		start--
	}
	e.edits = append(e.edits, edit{start: e.lines[start], end: e.lines[end], text: ""})
	out, err = e.apply()
	if err != nil {
		return nil, false, err
	}
	// Read back: the same file, but for the entry taken out.
	var before, after map[string]any
	if err := yaml.Unmarshal(file, &before); err != nil {
		return nil, false, err
	}
	if err := yaml.Unmarshal(out, &after); err != nil {
		return nil, false, refuse("the rewritten file does not read as YAML: %v", err)
	}
	path := []string{}
	if apps != nil {
		path = []string{"applications", app}
	}
	section, _ := dig(before, path...).(map[string]any)
	if section == nil {
		section = before
	}
	store, _ := section["appstore"].(map[string]any)
	delete(store, db)
	if len(store) == 0 {
		delete(section, "appstore")
	}
	if !reflect.DeepEqual(before, after) {
		return nil, false, refuse("the rewritten file differs from the file in more than its own database")
	}
	return out, true, nil
}

// nextKey is the key after key in the mapping m, nil for the last or none.
func nextKey(m, key *yaml.Node) *yaml.Node {
	if m == nil || key == nil {
		return nil
	}
	for i := 0; i+2 < len(m.Content); i += 2 {
		if m.Content[i] == key {
			return m.Content[i+2]
		}
	}
	return nil
}

// valueKey is the key of the mapping m whose value is v.
func valueKey(m, v *yaml.Node) *yaml.Node {
	if m == nil {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i+1] == v {
			return m.Content[i]
		}
	}
	return nil
}

func isComment(line string) bool { return strings.HasPrefix(strings.TrimSpace(line), "#") }

// EngineImportEnv is the engine's import setting (rak-engine's
// ENGINE_IMPORT_SQL, /app/import.sql in its image), and NoEngineImport a
// value that names no file: the engine then runs no import, as every engine
// image does where the file is not there.
const (
	EngineImportEnv = "ENGINE_IMPORT_SQL"
	NoEngineImport  = "none"
)

// ApplyNoEngineImport turns the engine's import off (EngineImportEnv:
// NoEngineImport, in the service's env) for each of the app's services that
// connects to install, the shared database: the import copies the old Go
// app's tables, which a database on the shared install never has, so there
// it stops the engine from starting. The engine makes its own tables there,
// empty but for its seeds. It is set in inframan.yaml, not taken out of the
// image: a release whose watched files did not change runs the image it ran
// before, import and all. changed is false where every such service has it
// off already, or none connects to install. Every other byte is kept, and the
// result is read back before it is returned.
func ApplyNoEngineImport(file []byte, app, install string) (out []byte, changed bool, err error) {
	if !slugRe.MatchString(app) {
		return nil, false, fmt.Errorf("template: %q is not an app's slug", app)
	}
	if !slugRe.MatchString(install) {
		return nil, false, fmt.Errorf("template: %q is not an install's name", install)
	}
	shared := "postgres/" + install
	refuse := func(format string, args ...any) error {
		return fmt.Errorf("template: cannot turn the engine's import off: "+format, args...)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(file, &doc); err != nil {
		return nil, false, refuse("inframan.yaml does not read as YAML: %v", err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, false, refuse("inframan.yaml is not a mapping")
	}
	sec := doc.Content[0]
	path := []string{}
	if apps := valueOf(sec, "applications"); apps != nil {
		if sec = valueOf(apps, app); sec == nil || sec.Kind != yaml.MappingNode {
			return nil, false, refuse("it has no section %s under applications:", app)
		}
		path = []string{"applications", app}
	}
	services := valueOf(sec, "services")
	if services == nil || services.Kind != yaml.MappingNode {
		return nil, false, refuse("the app declares no services: mapping")
	}
	e := newEditor(file)
	var turned []string
	for i := 0; i+1 < len(services.Content); i += 2 {
		name, svc := services.Content[i].Value, services.Content[i+1]
		if svc.Kind != yaml.MappingNode {
			continue
		}
		url := valueOf(valueOf(svc, "connections"), "DATABASE_URL")
		if url == nil || url.Kind != yaml.ScalarNode || url.Value != shared {
			continue
		}
		what := "the service " + name
		env := valueOf(svc, "env")
		if v := valueOf(env, EngineImportEnv); v != nil && v.Kind == yaml.ScalarNode && v.Value == NoEngineImport {
			continue
		}
		if svc.Style&yaml.FlowStyle != 0 {
			return nil, false, refuse("%s is written on one line; RAK adds to a service written as a block", what)
		}
		switch {
		case env == nil:
			// After the service's last key written as one word on its line.
			after := make([]string, 0, len(svc.Content)/2)
			for j := 0; j+1 < len(svc.Content); j += 2 {
				after = append(after, svc.Content[j].Value)
			}
			if err := e.setMapping(svc, "env", fields(EngineImportEnv, NoEngineImport), true, what, after); err != nil {
				return nil, false, err
			}
		case env.Kind == yaml.MappingNode && env.Style&yaml.FlowStyle == 0 && len(env.Content) > 0:
			after := make([]string, 0, len(env.Content)/2)
			for j := 0; j+1 < len(env.Content); j += 2 {
				after = append(after, env.Content[j].Value)
			}
			if err := e.setScalar(env, EngineImportEnv, NoEngineImport, what+"'s env", after); err != nil {
				return nil, false, err
			}
		default:
			return nil, false, refuse("%s's env is not a mapping written as a block", what)
		}
		turned = append(turned, name)
	}
	if len(turned) == 0 {
		return file, false, nil
	}
	out, err = e.apply()
	if err != nil {
		return nil, false, err
	}
	// Read back: the same file, but for the import turned off.
	var before, after map[string]any
	if err := yaml.Unmarshal(file, &before); err != nil {
		return nil, false, err
	}
	if err := yaml.Unmarshal(out, &after); err != nil {
		return nil, false, refuse("the rewritten file does not read as YAML: %v", err)
	}
	for _, name := range turned {
		svc, _ := dig(before, append(append([]string{}, path...), "services", name)...).(map[string]any)
		if svc == nil {
			return nil, false, refuse("the service %s is not a mapping", name)
		}
		env, _ := svc["env"].(map[string]any)
		if env == nil {
			env = map[string]any{}
			svc["env"] = env
		}
		env[EngineImportEnv] = NoEngineImport
	}
	if !reflect.DeepEqual(before, after) {
		return nil, false, refuse("the rewritten file differs from the file in more than %s", EngineImportEnv)
	}
	return out, true, nil
}

// DeclaresOwnDatabase says the app's section of file declares the app's own
// database (AppDatabase of its slug) under appstore:, as an app given one
// does until a person deletes it.
func DeclaresOwnDatabase(file []byte, app string) bool {
	var doc yaml.Node
	if yaml.Unmarshal(file, &doc) != nil || doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 {
		return false
	}
	sec := doc.Content[0]
	if apps := valueOf(sec, "applications"); apps != nil {
		sec = valueOf(apps, app)
	}
	return valueOf(valueOf(sec, "appstore"), AppDatabase(app)) != nil
}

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
// Nothing of its data is copied: the server makes its tables again.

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

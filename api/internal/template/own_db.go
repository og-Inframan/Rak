package template

import (
	"errors"
	"fmt"
	"reflect"
	"strings"

	"gopkg.in/yaml.v3"
)

// An app whose server shares the Free apps' Postgres (RAK_FREE_DB_INSTALL),
// a database of its own on it, is moved to a database of its own in the
// infrastructure's shared Postgres, where every new app's is
// (RAK_OWN_APP_DATABASES), in two changes, each a pull request a person
// merges:
//
//   - ApplyOwnDatabase: the app's own database declared (AppDatabase of its
//     slug), each service's DATABASE_URL pointed at it, and the old one kept
//     as OldDatabaseEnv beside it. The release copies the old database into
//     the new one before the new version starts: the step of the Inframan
//     pipeline RAK's apps are released by that reads both (the copy runs
//     once, and makes the old database read-only).
//   - DropOldDatabase, once that release has served: OldDatabaseEnv taken
//     out, so nothing connects to the shared Postgres any more.

// OldDatabaseEnv is the connection to the database an app moves from, which
// the release's copy step reads.
const OldDatabaseEnv = "RAK_OLD_DATABASE_URL"

// oldDatabaseNote is the comment on OldDatabaseEnv's line, which goes with it.
const oldDatabaseNote = "# RAK: copied from once, by the release; taken out after"

// FreeDatabase is where an app's section stands on the Free apps' Postgres.
type FreeDatabase struct {
	// On names the services whose DATABASE_URL is it: to be moved.
	On []string
	// Moving names the services moved, whose OldDatabaseEnv is still it.
	Moving []string
}

// FreeDatabaseOf reads where the app's section of file stands on install.
func FreeDatabaseOf(file []byte, app, install string) (FreeDatabase, error) {
	_, _, services, err := appServices(file, app)
	if err != nil {
		return FreeDatabase{}, err
	}
	free := "postgres/" + install
	var out FreeDatabase
	for i := 0; i+1 < len(services.Content); i += 2 {
		name, conns := services.Content[i].Value, valueOf(services.Content[i+1], "connections")
		if url := valueOf(conns, "DATABASE_URL"); url != nil && url.Kind == yaml.ScalarNode && url.Value == free {
			out.On = append(out.On, name)
		}
		if old := valueOf(conns, OldDatabaseEnv); old != nil && old.Kind == yaml.ScalarNode && old.Value == free {
			out.Moving = append(out.Moving, name)
		}
	}
	return out, nil
}

// ApplyOwnDatabase moves the app's services from install to the app's own
// database: it declared in the section's appstore, each service whose
// DATABASE_URL is install pointed at it, with OldDatabaseEnv: install
// added after it. changed is false where no service connects to install.
// Every other byte is kept, and the result is read back before it is
// returned.
func ApplyOwnDatabase(file []byte, app, install string) (out []byte, changed bool, err error) {
	if !slugRe.MatchString(app) {
		return nil, false, fmt.Errorf("template: %q is not an app's slug", app)
	}
	if !slugRe.MatchString(install) {
		return nil, false, fmt.Errorf("template: %q is not an install's name", install)
	}
	refuse := func(format string, args ...any) error {
		return fmt.Errorf("template: cannot move the app to a database of its own: "+format, args...)
	}
	doc, sec, services, err := appServices(file, app)
	if err != nil {
		return nil, false, refuse("%v", err)
	}
	free, own := "postgres/"+install, "postgres/"+AppDatabase(app)
	e := newEditor(file)
	var moved []string
	for i := 0; i+1 < len(services.Content); i += 2 {
		name, svc := services.Content[i].Value, services.Content[i+1]
		conns := valueOf(svc, "connections")
		url := valueOf(conns, "DATABASE_URL")
		if url == nil || url.Kind != yaml.ScalarNode || url.Value != free {
			continue
		}
		what := "the service " + name + "'s connections"
		if conns.Style&yaml.FlowStyle != 0 || conns.Anchor != "" {
			return nil, false, refuse("%s are not a mapping written as a block", what)
		}
		if valueOf(conns, OldDatabaseEnv) != nil {
			return nil, false, refuse("%s have %s already", what, OldDatabaseEnv)
		}
		token := own
		switch {
		case url.Style&yaml.DoubleQuotedStyle != 0:
			token = `"` + own + `"`
		case url.Style&yaml.SingleQuotedStyle != 0:
			token = "'" + own + "'"
		}
		if err := e.replaceToken(url, token, what+"' DATABASE_URL"); err != nil {
			return nil, false, err
		}
		if err := e.insert(conns, []string{"DATABASE_URL"}, OldDatabaseEnv+": "+free+"  "+oldDatabaseNote+e.nl, what, OldDatabaseEnv); err != nil {
			return nil, false, err
		}
		moved = append(moved, name)
	}
	if len(moved) == 0 {
		return file, false, nil
	}
	if store := valueOf(sec, "appstore"); valueOf(store, AppDatabase(app)) != nil {
		return nil, false, refuse("its appstore declares %s already", AppDatabase(app))
	}
	if err := e.addDatabaseSaying(sec, app, []string{
		"The app's database: a database of its own in the infrastructure's",
		"shared Postgres, moved there from the Postgres the Free apps shared.",
	}); err != nil {
		return nil, false, refuse("%v", err)
	}
	out, err = e.apply()
	if err != nil {
		return nil, false, err
	}
	// Read back: the same file, but for the moved connections and the
	// database declared.
	before, after, section, err := readBack(file, out, doc, app)
	if err != nil {
		return nil, false, refuse("%v", err)
	}
	for _, name := range moved {
		conns, _ := dig(section, "services", name, "connections").(map[string]any)
		if conns == nil {
			return nil, false, refuse("the service %s's connections are not a mapping", name)
		}
		conns["DATABASE_URL"] = own
		conns[OldDatabaseEnv] = free
	}
	store := ensureMap(section, "appstore")
	store[AppDatabase(app)] = decodedFields(appDatabase)
	if !reflect.DeepEqual(before, after) {
		return nil, false, refuse("the rewritten file differs from the file in more than its database")
	}
	return out, true, nil
}

// DropOldDatabase takes OldDatabaseEnv out of each of the app's services
// whose OldDatabaseEnv is install, with its line: once the release that
// copied it has served. changed is false where none has it. Every other byte
// is kept, and the result is read back before it is returned.
func DropOldDatabase(file []byte, app, install string) (out []byte, changed bool, err error) {
	if !slugRe.MatchString(app) {
		return nil, false, fmt.Errorf("template: %q is not an app's slug", app)
	}
	refuse := func(format string, args ...any) error {
		return fmt.Errorf("template: cannot take the old database out of inframan.yaml: "+format, args...)
	}
	doc, _, services, err := appServices(file, app)
	if err != nil {
		return nil, false, refuse("%v", err)
	}
	free := "postgres/" + install
	e := newEditor(file)
	var dropped []string
	for i := 0; i+1 < len(services.Content); i += 2 {
		name, conns := services.Content[i].Value, valueOf(services.Content[i+1], "connections")
		if conns == nil || conns.Kind != yaml.MappingNode {
			continue
		}
		k, v := pairOf(conns, OldDatabaseEnv)
		if k == nil || v.Kind != yaml.ScalarNode || v.Value != free {
			continue
		}
		what := "the service " + name + "'s " + OldDatabaseEnv
		if conns.Style&yaml.FlowStyle != 0 || len(conns.Content) < 4 {
			return nil, false, refuse("%s is not one line of a block of its connections", what)
		}
		if k.Line != v.Line || lastLineOf(v) != v.Line {
			return nil, false, refuse("%s is not on a line of its own", what)
		}
		e.edits = append(e.edits, edit{start: e.lines[k.Line-1], end: e.lines[k.Line], text: ""})
		dropped = append(dropped, name)
	}
	if len(dropped) == 0 {
		return file, false, nil
	}
	out, err = e.apply()
	if err != nil {
		return nil, false, err
	}
	before, after, section, err := readBack(file, out, doc, app)
	if err != nil {
		return nil, false, refuse("%v", err)
	}
	for _, name := range dropped {
		conns, _ := dig(section, "services", name, "connections").(map[string]any)
		delete(conns, OldDatabaseEnv)
	}
	if !reflect.DeepEqual(before, after) {
		return nil, false, refuse("the rewritten file differs from the file in more than %s", OldDatabaseEnv)
	}
	return out, true, nil
}

// appServices reads file and finds the app's section (under applications:
// where the file has them) and its services: mapping.
func appServices(file []byte, app string) (doc, sec, services *yaml.Node, err error) {
	var d yaml.Node
	if err := yaml.Unmarshal(file, &d); err != nil {
		return nil, nil, nil, fmt.Errorf("inframan.yaml does not read as YAML: %v", err)
	}
	if d.Kind != yaml.DocumentNode || len(d.Content) != 1 || d.Content[0].Kind != yaml.MappingNode {
		return nil, nil, nil, errors.New("inframan.yaml is not a mapping")
	}
	sec = d.Content[0]
	if apps := valueOf(sec, "applications"); apps != nil {
		if sec = valueOf(apps, app); sec == nil || sec.Kind != yaml.MappingNode {
			return nil, nil, nil, fmt.Errorf("it has no section %s under applications:", app)
		}
	}
	services = valueOf(sec, "services")
	if services == nil || services.Kind != yaml.MappingNode {
		return nil, nil, nil, errors.New("the app declares no services: mapping")
	}
	return &d, sec, services, nil
}

// readBack decodes the file and its rewrite, and finds the app's section in
// the file's, for the caller to make what the rewrite should be.
func readBack(file, out []byte, doc *yaml.Node, app string) (before, after, section map[string]any, err error) {
	if err := yaml.Unmarshal(file, &before); err != nil {
		return nil, nil, nil, err
	}
	if err := yaml.Unmarshal(out, &after); err != nil {
		return nil, nil, nil, fmt.Errorf("the rewritten file does not read as YAML: %v", err)
	}
	section = before
	if valueOf(doc.Content[0], "applications") != nil {
		section, _ = dig(before, "applications", app).(map[string]any)
	}
	if section == nil {
		return nil, nil, nil, errors.New("the app's section is not a mapping")
	}
	return before, after, section, nil
}

// lastLineOf is the last line a scalar's text reaches: a quoted one may run
// over lines.
func lastLineOf(v *yaml.Node) int {
	if v.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0 {
		return v.Line + 1
	}
	return v.Line + strings.Count(v.Value, "\n")
}

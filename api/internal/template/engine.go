package template

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/og-inframan/rak/api/internal/engine"
)

// An app's server is rak-engine where RAK gives it one now
// (docs/plans/engine-switch.md): web becomes the app's one server as
// ApplyBackend makes it, given the same settings and database, but built by
// a root Dockerfile that makes its image FROM the engine's, its backend the
// one file backend/app.yaml, and its frontend built against the typed client
// the engine makes from that file. The builders write app.yaml and the UI,
// and no server code: the Go starter's backend/ is taken out in the same
// commit. A project whose app has a Go backend keeps it (ApplyBackend).

//go:embed all:engineform
var engineForm embed.FS

// The files of an engine app's server, by their paths in its repository.
const (
	// DockerfilePath is the root Dockerfile: the app's image, FROM the
	// engine's.
	DockerfilePath = "Dockerfile"
	// AppYAMLPath is the app's whole backend.
	AppYAMLPath = "backend/app.yaml"
	// EngineFormatPath is the app.yaml format the builders write it from
	// (engine/FORMAT.md, as the engine has it).
	EngineFormatPath = ".rak/engine.md"
	// EngineClientPath is the typed client made from app.yaml, which the UI
	// calls the server through; the image's build makes it again.
	EngineClientPath = "frontend/src/rak/engine.ts"
	// ImportSQLPath is the SQL an app moving onto the engine imports its
	// data with, once: the image's /app/import.sql (ENGINE_IMPORT_SQL),
	// present only while it moves over.
	ImportSQLPath = "backend/import.sql"
)

// engineImagePlaceholder is where EngineDockerfile writes the engine's image.
const engineImagePlaceholder = "__ENGINE_IMAGE__"

// engineDBMaxConns is the engine's pool, as the Go starter's (its
// internal/db's MaxConns): a Free app's database is one of many on a shared
// Postgres.
const engineDBMaxConns = "4"

// EngineDockerfile is an engine app's root Dockerfile, its image FROM image,
// which must be pinned by its digest.
func EngineDockerfile(image string) ([]byte, error) {
	if !engine.Pinned(image) {
		return nil, fmt.Errorf("template: %q is not an image pinned by its digest, which an app's image is made FROM", image)
	}
	raw, err := fs.ReadFile(engineForm, "engineform/Dockerfile.tmpl")
	if err != nil {
		return nil, err
	}
	return []byte(strings.ReplaceAll(string(raw), engineImagePlaceholder, image)), nil
}

// engineAppYAMLCopy is the line of the engine form's last stage that puts
// app.yaml where the engine reads it.
const engineAppYAMLCopy = "COPY backend/app.yaml /app/app.yaml\n"

// EngineDockerfileImporting is EngineDockerfile for an app moving onto the
// engine: its image also carries ImportSQLPath as /app/import.sql, which the
// engine runs once as it first boots. Once the app has moved, its Dockerfile
// is EngineDockerfile's again.
func EngineDockerfileImporting(image string) ([]byte, error) {
	raw, err := EngineDockerfile(image)
	if err != nil {
		return nil, err
	}
	s := string(raw)
	if strings.Count(s, engineAppYAMLCopy) != 1 {
		return nil, fmt.Errorf("template: the engine form's Dockerfile does not copy app.yaml once")
	}
	return []byte(strings.Replace(s, engineAppYAMLCopy,
		engineAppYAMLCopy+"COPY "+ImportSQLPath+" /app/import.sql\n", 1)), nil
}

// StartingAppYAML is the app.yaml an engine app begins with: its name, its
// sign-in and its owner, which rak-engine check passes as it is.
func StartingAppYAML(app string) ([]byte, error) {
	if !slugRe.MatchString(app) {
		return nil, fmt.Errorf("template: %q is not an app's slug", app)
	}
	raw, err := fs.ReadFile(engineForm, "engineform/app.yaml.tmpl")
	if err != nil {
		return nil, err
	}
	return []byte(strings.ReplaceAll(string(raw), "__APP__", app)), nil
}

// EngineFiles are the files of .rak/ RAK keeps for an engine app's builders,
// as the template has them: the format they write app.yaml from.
func EngineFiles() (map[string][]byte, error) {
	raw, err := fs.ReadFile(engineForm, "engineform/engine.md")
	if err != nil {
		return nil, err
	}
	return map[string][]byte{EngineFormatPath: raw}, nil
}

// GoStarterPaths are the paths of the starter's Go backend, as Render gives
// them: what an engine app's server takes out of its repository.
func GoStarterPaths() ([]string, error) {
	var out []string
	err := fs.WalkDir(files, "files/backend", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		out = append(out, strings.TrimSuffix(strings.TrimPrefix(path, "files/"), ".tmpl"))
		return nil
	})
	sort.Strings(out)
	return out, err
}

// GoStarterAdminDoor are the Go starter's door to its admin page in the
// frontend (AdminGate, which asks the Go backend who gets in), taken out
// with its backend: an engine app's /admin is the engine's, which answers
// /admin and every path under it, so a page behind the door never shows.
var GoStarterAdminDoor = []string{"frontend/src/components/AdminGate.jsx", "frontend/src/components/AdminGate.test.jsx"}

// engineEnv is web's env as the engine's server: RAK Kit's settings, RAK's
// origin (which may frame the pages; the Go starter compiles it in) and the
// engine's pool.
func engineEnv(b Backend) []field {
	return append(kitEnv(b),
		field{key: "RAK_ORIGIN", token: strconv.Quote(b.Vars[VarRAKOrigin])},
		field{key: "ENGINE_DB_MAX_CONNS", token: strconv.Quote(engineDBMaxConns)})
}

// EngineServer is what ApplyEngineBackend commits: files to put, path →
// content, and paths to take out.
type EngineServer struct {
	Files  map[string][]byte
	Remove []string
}

// ApplyEngineBackend gives an app its server as rak-engine where web is
// still the frontend alone: inframan.yaml written as ApplyBackend writes it
// (the same settings, connections and database, and RAK's origin and the
// engine's pool beside them), the root Dockerfile FROM image (the engine's,
// pinned by its digest), the starting backend/app.yaml and .rak/engine.md;
// the Go starter's backend/ taken out, and its door to the admin page
// (GoStarterAdminDoor). changed is false where the app has its server
// already, so a stage begun again gives it nothing twice.
func ApplyEngineBackend(file []byte, app string, b Backend, image string) (srv EngineServer, changed bool, err error) {
	for _, name := range []string{VarKitURL, VarKitKey, VarRAKOrigin} {
		if err := checkVar(name, b.Vars[name]); err != nil {
			return EngineServer{}, false, err
		}
	}
	dockerfile, err := EngineDockerfile(image)
	if err != nil {
		return EngineServer{}, false, err
	}
	out, changed, err := applyServer(file, app, b, engineEnv(b))
	if err != nil || !changed {
		return EngineServer{}, false, err
	}
	appYAML, err := StartingAppYAML(app)
	if err != nil {
		return EngineServer{}, false, err
	}
	format, err := EngineFiles()
	if err != nil {
		return EngineServer{}, false, err
	}
	gone, err := GoStarterPaths()
	if err != nil {
		return EngineServer{}, false, err
	}
	srv = EngineServer{Files: map[string][]byte{
		shapeFileName:  out,
		DockerfilePath: dockerfile,
		AppYAMLPath:    appYAML,
	}}
	for name, raw := range format {
		srv.Files[name] = raw
	}
	for _, p := range append(gone, GoStarterAdminDoor...) {
		if _, put := srv.Files[p]; !put {
			srv.Remove = append(srv.Remove, p)
		}
	}
	return srv, true, nil
}

// shapeFileName is inframan.yaml, at the repository's root.
const shapeFileName = "inframan.yaml"

// ErrNotMovable is an app whose inframan.yaml is not one RAK moves onto the
// engine: web is not the app's one server (an api of a project made before
// beside it, a file of one application, or the frontend alone), so the
// engine's image at the root would not be what web builds.
var ErrNotMovable = errors.New("template: the app's web is not its one server")

// MoveEngineEnv is a moved app's inframan.yaml: web, the app's one server
// with its Go backend, given the env the engine's server is given beside
// what it has (RAK's origin, which may frame the pages and which the Go
// starter compiles in, and the engine's pool). Every other line is kept byte
// for byte, and the result is read back as the file with exactly those keys
// added. changed is false where web has both already, so a move begun again
// changes nothing twice. A file whose web is not the app's one server is
// ErrNotMovable.
func MoveEngineEnv(file []byte, app, rakOrigin string) (out []byte, changed bool, err error) {
	if !slugRe.MatchString(app) {
		return nil, false, fmt.Errorf("template: %q is not an app's slug", app)
	}
	if err := checkVar(VarRAKOrigin, rakOrigin); err != nil {
		return nil, false, err
	}
	a, err := readApp(file, app)
	if err != nil {
		return nil, false, err
	}
	if a.legacy || a.api != nil || !a.server() {
		return nil, false, ErrNotMovable
	}
	// Built from the repository's root, as ApplyBackend makes it: the root
	// Dockerfile the move replaces is what web builds.
	if path := valueOf(a.web, "path"); path != nil && (path.Kind != yaml.ScalarNode || path.Value != serverPath) {
		return nil, false, ErrNotMovable
	}
	want := []field{
		{key: "RAK_ORIGIN", token: strconv.Quote(rakOrigin)},
		{key: "ENGINE_DB_MAX_CONNS", token: strconv.Quote(engineDBMaxConns)},
	}
	if env := valueOf(a.web, "env"); env != nil && env.Kind == yaml.MappingNode &&
		valueOf(env, "RAK_ORIGIN") != nil && valueOf(env, "ENGINE_DB_MAX_CONNS") != nil {
		return file, false, nil
	}
	e := newEditor(file)
	if err := e.addEntries(a.web, "env", want, "the service web"); err != nil {
		return nil, false, err
	}
	out, err = e.apply()
	if err != nil {
		return nil, false, err
	}
	if err := checkMoveEnv(file, out, app, want); err != nil {
		return nil, false, fmt.Errorf("template: inframan.yaml could not be given the engine's env in place: %v", err)
	}
	return out, true, nil
}

// checkMoveEnv reads out back: file with web's env given each of want it
// lacked, and nothing else of it changed.
func checkMoveEnv(file, out []byte, app string, want []field) error {
	var before, after map[string]any
	if err := yaml.Unmarshal(file, &before); err != nil {
		return err
	}
	if err := yaml.Unmarshal(out, &after); err != nil {
		return fmt.Errorf("it no longer reads as YAML: %v", err)
	}
	web, _ := dig(before, "applications", app, "services", webService).(map[string]any)
	if web == nil {
		return errors.New("its web service is gone")
	}
	env := ensureMap(web, "env")
	for name, value := range decodedFields(want) {
		if _, ok := env[name]; !ok {
			env[name] = value
		}
	}
	if !reflect.DeepEqual(before, after) {
		return errors.New("more of it changed than web's env")
	}
	return nil
}

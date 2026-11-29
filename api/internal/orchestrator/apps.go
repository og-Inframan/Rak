package orchestrator

import (
	"bytes"
	"context"
	"strings"

	"github.com/og-inframan/rak/api/internal/buildtask"
	"github.com/og-inframan/rak/api/internal/inframan"
	"github.com/og-inframan/rak/api/internal/store"
	"github.com/og-inframan/rak/api/internal/template"
)

// A project of several apps (docs/plans/several-apps.md): each of its apps
// besides the main one is served at an address of its own by the same web
// service. Its repository says which there are in three files RAK writes,
// the builder reading them and never editing them: inframan.yaml's
// auto_domain_names on web, which Inframan serves each app's address for,
// and the frontend's list of them and its reader of it (apps.json, apps.js),
// which tell a page which app it is in. A first build renders them with the
// template (repoFiles), or writes them at go where the project was given its
// apps after its template was committed (a background build's); every later
// build brings them to the project's before its builder runs
// (refreshBuilders). After each release, the address Inframan gave each app
// is kept on the project (recordAppURLs).

// appsMessage is the message of a commit of the project's apps alone.
const appsMessage = "RAK: the project's apps"

// projectApps are the project's apps besides its main one, read again: a
// spec or a change accepted while this process held the build gives it more.
func (w *work) projectApps(ctx context.Context) ([]store.App, error) {
	p, err := w.e.store.Project(ctx, w.b.ProjectID)
	if err != nil {
		return nil, err
	}
	w.p.Apps, w.p.LiveURL = p.Apps, p.LiveURL
	return p.Apps, nil
}

// templateApps are the apps as apps.json lists them.
func templateApps(apps []store.App) []template.App {
	out := make([]template.App, len(apps))
	for i, a := range apps {
		out[i] = template.App{Name: a.Name, Title: a.Title, For: a.For, URL: a.URL}
	}
	return out
}

// withApps is a new repository's template given the project's apps: its
// apps.json theirs, and web served at their addresses too.
func withApps(files map[string][]byte, slug string, apps []store.App) error {
	if len(apps) == 0 {
		return nil
	}
	out, _, err := template.ApplyAppNames(files[shapeFile], slug, store.AppNames(apps))
	if err != nil {
		return err
	}
	files[shapeFile] = out
	files[template.AppsJSONFile] = template.AppsJSON(templateApps(apps))
	return nil
}

// appsFiles is what the repository needs of the project's apps: file
// (its inframan.yaml as the commit will write it, nil where it could not be
// read) with web's auto_domain_names the apps' names, and apps.json and
// apps.js where the repository's differ from the project's. A project with
// no apps whose repository has no apps.json (one made before several apps)
// is given nothing. What cannot be read or rewritten is logged and left: a
// build goes on with what the repository has.
func (w *work) appsFiles(ctx context.Context, file []byte, apps []store.App) (out []byte, changed bool, files map[string][]byte, err error) {
	log := w.e.cfg.Log.With("build", w.b.ID, "repository", w.p.RepoFullName)
	repo, branch := w.p.RepoFullName, w.e.cfg.Branch
	files = map[string][]byte{}
	list, err := w.e.github.File(ctx, repo, branch, template.AppsJSONFile)
	switch {
	case err != nil && ctx.Err() != nil:
		return nil, false, nil, ctx.Err()
	case err != nil && !isNotFound(err):
		log.Warn("orchestrator: could not read the project's apps in the repository", "file", template.AppsJSONFile, "err", err)
		return file, false, nil, nil
	case err != nil && len(apps) == 0:
		// A repository from before several apps, and a project of one app.
		return file, false, nil, nil
	}
	if want := template.AppsJSON(templateApps(apps)); !bytes.Equal(list, want) {
		files[template.AppsJSONFile] = want
	}
	js, err := w.e.github.File(ctx, repo, branch, template.AppsJSFile)
	switch {
	case err != nil && ctx.Err() != nil:
		return nil, false, nil, ctx.Err()
	case err != nil && !isNotFound(err):
		log.Warn("orchestrator: could not read the project's apps in the repository", "file", template.AppsJSFile, "err", err)
	case !bytes.Equal(js, template.AppsJS()):
		files[template.AppsJSFile] = template.AppsJS()
	}
	if file == nil {
		return nil, false, files, nil
	}
	named, changed, err := template.ApplyAppNames(file, w.p.Slug, store.AppNames(apps))
	if err != nil {
		log.Warn("orchestrator: could not give the app's web service its apps' addresses", "err", err)
		return file, false, files, nil
	}
	return named, changed, files, nil
}

// appsWords is "partner and admin": the apps' names in a sentence.
func appsWords(apps []store.App) string {
	names := store.AppNames(apps)
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// appsEvent is the event of a commit that gave the repository its apps.
func (w *work) appsEvent(ctx context.Context, apps []store.App) error {
	if len(apps) == 0 {
		return w.event(ctx, "Brought the repository's files of the project's apps up to date.")
	}
	return w.event(ctx, "Gave the app's repository the project's other apps, each at its own address: %s.", appsWords(apps))
}

// goAppsFiles is what a first build's go commit adds of the project's apps:
// a background build committed its template before Build with this design
// gave the project its spec, and its apps with it.
func (w *work) goAppsFiles(ctx context.Context) (map[string][]byte, []store.App, error) {
	apps, err := w.projectApps(ctx)
	if err != nil || len(apps) == 0 {
		return nil, nil, err
	}
	file, err := w.e.github.File(ctx, w.p.RepoFullName, w.e.cfg.Branch, shapeFile)
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		w.e.cfg.Log.Warn("orchestrator: could not read inframan.yaml to give the app's web service its apps' addresses",
			"build", w.b.ID, "err", err)
		file = nil
	}
	out, changed, files, err := w.appsFiles(ctx, file, apps)
	if err != nil {
		return nil, nil, err
	}
	if changed {
		files[shapeFile] = out
	}
	return files, apps, nil
}

// webHosts are the app's web service's more automatic addresses, by the
// name of the project's app each is.
func webHosts(app inframan.Application) map[string]string {
	for _, s := range app.Services {
		if s.Name == "web" {
			return s.AutoDomainHosts
		}
	}
	return nil
}

// recordAppURLs keeps the address the release gave each of the project's
// apps (the web service's auto_domain_hosts), where the project, read
// again, does not have it already. One not kept is logged, and the build
// goes on: the next release keeps it.
func (w *work) recordAppURLs(ctx context.Context, app inframan.Application) {
	hosts := webHosts(app)
	if len(hosts) == 0 {
		return
	}
	apps, err := w.projectApps(ctx)
	if err != nil {
		w.e.cfg.Log.Warn("orchestrator: could not read the project's apps to keep their addresses", "build", w.b.ID, "err", err)
		return
	}
	urls := map[string]string{}
	for name, host := range hosts {
		url := "https://" + host
		if a, ok := store.AppNamed(apps, name); ok && a.URL != url {
			urls[name] = url
		}
	}
	if len(urls) == 0 {
		return
	}
	p, err := w.e.store.SetProjectAppURLs(ctx, w.p.ID, urls)
	if err != nil {
		w.e.cfg.Log.Warn("orchestrator: could not keep the addresses of the project's apps", "build", w.b.ID, "err", err)
		return
	}
	w.p.Apps = p.Apps
}

// appsSection is what a task of the project says of its apps, read again:
// "" for a project of one app.
func (w *work) appsSection(ctx context.Context) (string, error) {
	if _, err := w.projectApps(ctx); err != nil {
		return "", err
	}
	return buildtask.AppsOf(w.p).Section(), nil
}

// withAppsSection is a run's input with what it says of the project's
// apps: after the task, before a fix's failure.
func withAppsSection(input, section string, fix bool) string {
	if section == "" {
		return input
	}
	if fix {
		if i := strings.Index(input, "\n\n"); i >= 0 {
			return input[:i] + "\n\n" + section + input[i:]
		}
	}
	return input + "\n\n" + section
}

package web

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/android"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// The Android app of a live app (docs/plans/android-app.md): its card, its
// settings, its version and its downloads, against a fake of RAK's Android
// service (its contract), a fake of RAK's GitHub App and a live app of its
// own, all on Postgres.

var androidSecret = []byte(strings.Repeat("k", 40))

// fakeAndroid is RAK's Android service as its contract says: a new key at
// each keystore, and a build that answers a file, or the refusal it is told
// to give next.
type fakeAndroid struct {
	mu        sync.Mutex
	keystores int
	builds    []map[string]any
	refuse    []androidRefusal
	// gate, where a test sets it, holds every build until it is closed.
	gateMu sync.Mutex
	gate   chan struct{}
}

// hold makes every build wait until the answer is called.
func (f *fakeAndroid) hold() (release func()) {
	f.gateMu.Lock()
	defer f.gateMu.Unlock()
	g := make(chan struct{})
	f.gate = g
	return func() { close(g) }
}

func (f *fakeAndroid) waitAtGate(path string) {
	if path != "/v1/build" {
		return
	}
	f.gateMu.Lock()
	g := f.gate
	f.gateMu.Unlock()
	if g != nil {
		<-g
	}
}

type androidRefusal struct {
	status              int
	code, message, logs string
}

// fingerprintOf is the n-th key's certificate's SHA-256.
func fingerprintOf(n int) string {
	return strings.TrimSuffix(strings.Repeat(fmt.Sprintf("%02X:", n), 32), ":")
}

func newFakeAndroid(t *testing.T) (*fakeAndroid, *android.Client) {
	t.Helper()
	f := &fakeAndroid{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.waitAtGate(r.URL.Path)
		f.mu.Lock()
		defer f.mu.Unlock()
		refuse := func(e androidRefusal) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(e.status)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": e.code, "message": e.message, "log": e.logs}})
		}
		switch r.URL.Path {
		case "/v1/keystore":
			var body map[string]string
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["common_name"] == "" {
				refuse(androidRefusal{400, "invalid", "common_name is needed", ""})
				return
			}
			f.keystores++
			_ = json.NewEncoder(w).Encode(map[string]string{
				"p12":      base64.StdEncoding.EncodeToString([]byte(fmt.Sprintf("P12-%d", f.keystores))),
				"password": fmt.Sprintf("password-%d", f.keystores), "alias": "upload", "sha256": fingerprintOf(f.keystores),
			})
		case "/v1/build":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.builds = append(f.builds, body)
			if len(f.refuse) > 0 {
				e := f.refuse[0]
				f.refuse = f.refuse[1:]
				refuse(e)
				return
			}
			kind := android.Kind(fmt.Sprint(body["kind"]))
			signing, _ := body["signing"].(map[string]any)
			p12, _ := base64.StdEncoding.DecodeString(fmt.Sprint(signing["p12"]))
			w.Header().Set("Content-Type", kind.ContentType())
			w.Header().Set("X-Upload-SHA256", fingerprintOf(int(p12[len(p12)-1]-'0')))
			_, _ = fmt.Fprintf(w, "%s of %s signed with %s", strings.ToUpper(string(kind)), body["package_id"], p12)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	c, err := android.NewClient(srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	return f, c
}

func (f *fakeAndroid) lastBuild(t *testing.T) map[string]any {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.builds) == 0 {
		t.Fatal("no build was asked for")
	}
	return f.builds[len(f.builds)-1]
}

func (f *fakeAndroid) counts() (keystores, builds int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.keystores, len(f.builds)
}

// fakeAppRepo is RAK's GitHub App as the web API uses it: each repository's
// files on its one branch, a commit made only where a file changes.
type fakeAppRepo struct {
	mu      sync.Mutex
	files   map[string]map[string][]byte
	heads   map[string]string
	commits int
	fail    error
}

func newFakeAppRepo() *fakeAppRepo {
	return &fakeAppRepo{files: map[string]map[string][]byte{}, heads: map[string]string{}}
}

func (g *fakeAppRepo) File(_ context.Context, repo, branch, path string) ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if branch != "main" {
		return nil, errors.New("no such branch")
	}
	f, ok := g.files[repo][path]
	if !ok {
		return nil, errors.New("404: no such file")
	}
	return append([]byte{}, f...), nil
}

func (g *fakeAppRepo) PutFiles(_ context.Context, repo, branch string, files map[string][]byte, _ string) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.fail != nil {
		return "", g.fail
	}
	if branch != "main" {
		return "", errors.New("no such branch")
	}
	if g.files[repo] == nil {
		g.files[repo] = map[string][]byte{}
		g.heads[repo] = "init"
	}
	changed := false
	for p, c := range files {
		if string(g.files[repo][p]) != string(c) {
			g.files[repo][p], changed = append([]byte{}, c...), true
		}
	}
	if changed {
		g.commits++
		h := sha1.Sum([]byte(fmt.Sprintf("%s %d", repo, g.commits)))
		g.heads[repo] = hex.EncodeToString(h[:])
	}
	return g.heads[repo], nil
}

func (g *fakeAppRepo) committed() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.commits
}

// liveApp is a project's live app: its files, and its page for any other
// path, as an app's nginx answers one it does not have.
type liveApp struct {
	mu    sync.Mutex
	files map[string]string
	asked []string
	srv   *httptest.Server
}

func newLiveApp(t *testing.T) *liveApp {
	t.Helper()
	l := &liveApp{files: map[string]string{
		android.ManifestServed: `{"name": "Apni Dukaan · Sidhpura", "short_name": "Apni Dukaan", "theme_color": "#136C3A", "background_color": "#fbf8f1"}`,
		android.IconServed:     `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><rect width="32" height="32" fill="#136c3a"/></svg>`,
	}}
	l.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.asked = append(l.asked, r.URL.Path)
		if f, ok := l.files[r.URL.Path]; ok {
			_, _ = io.WriteString(w, f)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "<!doctype html><html><body><div id=root></div></body></html>")
	}))
	t.Cleanup(l.srv.Close)
	return l
}

func (l *liveApp) set(path, content string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if content == "" {
		delete(l.files, path)
		return
	}
	l.files[path] = content
}

// release serves what the repository has of the site's assetlinks.json, as
// the app's release of RAK's commit does.
func (l *liveApp) release(t *testing.T, gh *fakeAppRepo, repo string) {
	t.Helper()
	f, err := gh.File(context.Background(), repo, "main", android.AssetLinksPath)
	if err != nil {
		t.Fatal(err)
	}
	l.set(android.AssetLinksServed, string(f))
}

type androidRig struct {
	*rig
	svc   *fakeAndroid
	gh    *fakeAppRepo
	live  *liveApp
	clock *clock
	logs  *syncBuffer
}

// newAndroidRig is the web API with Android apps set up, every customer on
// plan.
func newAndroidRig(t *testing.T, plan plans.ID, more ...func(*options)) *androidRig {
	t.Helper()
	svc, client := newFakeAndroid(t)
	gh := newFakeAppRepo()
	live := newLiveApp(t)
	ck := &clock{t: time.Now()}
	logs := &syncBuffer{}
	o := options{plan: plan, now: ck.now, logger: slog.New(slog.NewTextHandler(logs, nil)),
		android: AndroidConfig{Service: client, Secret: androidSecret, GitHub: gh, Client: live.srv.Client()}}
	for _, f := range more {
		f(&o)
	}
	r := newRig(t, o)
	return &androidRig{rig: r, svc: svc, gh: gh, live: live, clock: ck, logs: logs}
}

func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// liveProject is a project of c's whose app is live at the rig's live app.
func (r *androidRig) liveProject(c *customer, name string) store.Project {
	r.t.Helper()
	pr := c.project(name)
	pr.Status, pr.LiveURL, pr.RepoFullName = store.ProjectLive, r.live.srv.URL, "rak-apps/"+pr.Slug
	if err := r.store.UpdateProject(context.Background(), pr); err != nil {
		r.t.Fatal(err)
	}
	return pr
}

type androidAnswerJSON struct {
	Android androidView `json:"android"`
}

func (c *customer) androidCard(projectID string) androidView {
	c.rig.t.Helper()
	var out androidAnswerJSON
	if status := c.do("GET", "/api/projects/"+projectID+"/android", nil, &out); status != 200 {
		c.rig.t.Fatalf("the card answered %d", status)
	}
	return out.Android
}

// download asks for a build, and answers the response with its body read.
func (c *customer) download(projectID, kind string) (*http.Response, string) {
	c.rig.t.Helper()
	resp := c.request("POST", "/api/projects/"+projectID+"/android/build", map[string]string{"kind": kind}, true)
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp, string(body)
}

func TestTheAndroidCardsDefaults(t *testing.T) {
	r := newAndroidRig(t, plans.Pro)
	c := r.customer("rosa@example.com")
	pr := r.liveProject(c, "Apni Dukaan")
	v := c.androidCard(pr.ID)
	host := strings.TrimPrefix(r.live.srv.URL, "https://")
	want := androidView{
		App: "", Apps: []androidAppChoice{{Name: "", Title: "Apni Dukaan", URL: r.live.srv.URL}},
		Available: true, PackageID: "live.inframan." + strings.ReplaceAll(pr.Slug, "-", ""),
		AppName: "Apni Dukaan · Sidhpura", LauncherName: "Apni Dukaan", VersionCode: 1, VersionName: "1.0.0",
		Host: host, AssetLinks: assetLinksView{State: "none", URL: r.live.srv.URL + "/.well-known/assetlinks.json"},
		Builds: []androidBuildView{},
	}
	if !reflect.DeepEqual(v, want) {
		t.Fatalf("the defaults:\n%+v\nwant\n%+v", v, want)
	}
	// Answering the defaults keeps nothing.
	if _, err := r.pg.AndroidApp(context.Background(), pr.ID, ""); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("a GET kept the app: %v", err)
	}

	// An app with no manifest (its page answered for it) is named for its
	// project (read again once manifestRecheck has passed).
	r.live.set(android.ManifestServed, "")
	r.clock.add(manifestRecheck + time.Second)
	other := r.liveProject(c, "Rosa's Bakery Sidhpura Road Branch, Pune")
	v = c.androidCard(other.ID)
	if v.AppName != "Rosa's Bakery Sidhpura Road Branch, Pune" || v.LauncherName != "Rosa's Bakery Sidhpura Road Br" {
		t.Fatalf("named %q and %q", v.AppName, v.LauncherName)
	}
	// The raw JSON is the contract's.
	var raw map[string]map[string]any
	c.do("GET", "/api/projects/"+other.ID+"/android", nil, &raw)
	for _, key := range []string{"app", "apps", "available", "reason", "package_id", "app_name", "launcher_name", "version_code", "version_name",
		"host", "locked", "upload_sha256", "play_sha256", "asset_links", "builds"} {
		if _, ok := raw["android"][key]; !ok {
			t.Errorf("the card has no %s: %v", key, raw["android"])
		}
	}
	if _, ok := raw["android"]["plan"]; ok {
		t.Error("an available card names a plan")
	}
	if _, ok := raw["android"]["other_build"]; ok {
		t.Error("a project of one app says another's build")
	}
}

func TestTheAndroidCardIsRefusedWhereItCannotBeMade(t *testing.T) {
	r := newAndroidRig(t, "")
	free := r.customer("free@example.com")
	pr := r.liveProject(free, "Free Shop")
	v := free.androidCard(pr.ID)
	if v.Available || v.Reason != "plan" || v.Plan != plans.GoLive || v.PackageID == "" || v.AssetLinks.State != "none" {
		t.Fatalf("a Free app's card: %+v", v)
	}
	for _, route := range []struct {
		method, path string
		body         any
	}{
		{"PUT", "/android", map[string]string{"app_name": "Shop"}},
		{"POST", "/android/version", nil},
		{"POST", "/android/build", map[string]string{"kind": "apk"}},
	} {
		var out map[string]any
		status := free.do(route.method, "/api/projects/"+pr.ID+route.path, route.body, &out)
		if status != http.StatusPaymentRequired || out["code"] != "plan" || out["plan"] != "go_live" || out["upgrade"] != true {
			t.Errorf("%s %s on Free: %d %v", route.method, route.path, status, out)
		}
	}
	if k, b := r.svc.counts(); k != 0 || b != 0 {
		t.Fatalf("the service was asked %d keystores and %d builds", k, b)
	}

	// Not live: no card.
	free.onPlan(plans.Pro)
	draft := free.project("Draft")
	if v := free.androidCard(draft.ID); v.Available || v.Reason != "not_live" || v.Host != "" || v.AssetLinks.URL != "" {
		t.Fatalf("a draft's card: %+v", v)
	}
	if status, code := free.refused("POST", "/api/projects/"+draft.ID+"/android/build", map[string]string{"kind": "apk"}); status != http.StatusConflict || code != "not_live" {
		t.Fatalf("a draft's build: %d %s", status, code)
	}
	// Another customer's project is not there.
	eve := r.customer("eve@example.com")
	if status, code := eve.refused("GET", "/api/projects/"+pr.ID+"/android", nil); status != 404 || code != "not_found" {
		t.Fatalf("another's card: %d %s", status, code)
	}
	if status, _ := eve.refused("POST", "/api/projects/"+pr.ID+"/android/build", map[string]string{"kind": "apk"}); status != 404 {
		t.Fatalf("another's build: %d", status)
	}

	// No Android service: not set up.
	bare := newRig(t, options{plan: plans.Pro})
	c := bare.customer("rosa@example.com")
	live := c.project("Live")
	live.Status, live.LiveURL = store.ProjectLive, "https://live.example"
	if err := bare.store.UpdateProject(context.Background(), live); err != nil {
		t.Fatal(err)
	}
	if v := c.androidCard(live.ID); v.Available || v.Reason != "not_set_up" {
		t.Fatalf("not set up: %+v", v)
	}
	if status, code := c.refused("POST", "/api/projects/"+live.ID+"/android/build", map[string]string{"kind": "aab"}); status != http.StatusServiceUnavailable || code != "not_set_up" {
		t.Fatalf("a build where none is set up: %d %s", status, code)
	}
	// And a kind of none.
	pro := r.customer("pro@example.com")
	pro.onPlan(plans.Pro)
	p := r.liveProject(pro, "Pro Shop")
	if status, code := pro.refused("POST", "/api/projects/"+p.ID+"/android/build", map[string]string{"kind": "ipa"}); status != 400 || code != "invalid_kind" {
		t.Fatalf("an ipa: %d %s", status, code)
	}
}

func TestTheFirstDownloadMakesTheKeyAndWritesTheSitesFile(t *testing.T) {
	r := newAndroidRig(t, plans.GoLive)
	c := r.customer("rosa@example.com")
	pr := r.liveProject(c, "Apni Dukaan")
	pkg := "live.inframan." + strings.ReplaceAll(pr.Slug, "-", "")

	resp, body := c.download(pr.ID, "apk")
	if resp.StatusCode != 200 {
		t.Fatalf("the first download: %d %s", resp.StatusCode, body)
	}
	if body != "APK of "+pkg+" signed with P12-1" {
		t.Fatalf("the file: %q", body)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/vnd.android.package-archive" {
		t.Errorf("Content-Type %q", ct)
	}
	if cd := resp.Header.Get("Content-Disposition"); cd != `attachment; filename="`+pr.Slug+`-1.0.0.apk"` {
		t.Errorf("Content-Disposition %q", cd)
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control %q", cc)
	}
	sent := r.svc.lastBuild(t)
	host := strings.TrimPrefix(r.live.srv.URL, "https://")
	signing, _ := sent["signing"].(map[string]any)
	for k, want := range map[string]any{
		"kind": "apk", "package_id": pkg, "app_name": "Apni Dukaan · Sidhpura", "launcher_name": "Apni Dukaan",
		"host": host, "start_path": "/", "theme_color": "#136c3a", "background_color": "#fbf8f1",
		"version_code": 1.0, "version_name": "1.0.0",
	} {
		if sent[k] != want {
			t.Errorf("the build's %s is %v, not %v", k, sent[k], want)
		}
	}
	if !strings.HasPrefix(fmt.Sprint(sent["icon_svg"]), "<svg") {
		t.Errorf("the build's icon: %v", sent["icon_svg"])
	}
	if signing["password"] != "password-1" || signing["alias"] != "upload" || signing["p12"] != base64.StdEncoding.EncodeToString([]byte("P12-1")) {
		t.Errorf("the build's signing: %v", signing)
	}

	// The key is kept sealed, and opens for this project to what the
	// service made.
	app, err := r.pg.AndroidApp(context.Background(), pr.ID, "")
	if err != nil || !app.Locked() || app.UploadSHA256 != fingerprintOf(1) {
		t.Fatalf("kept %+v %v", app, err)
	}
	if strings.Contains(string(app.Keystore), "P12-1") || strings.Contains(string(app.KeystorePassword), "password-1") {
		t.Fatal("the key is kept in the clear")
	}
	sealer, _ := android.NewSealer(androidSecret)
	if key, err := sealer.Open(pr.ID, app.Keystore); err != nil || string(key) != "P12-1" {
		t.Fatalf("the sealed key opens to %q %v", key, err)
	}
	if pw, err := sealer.Open(pr.ID, app.KeystorePassword); err != nil || string(pw) != "password-1" {
		t.Fatalf("the sealed password opens to %q %v", pw, err)
	}

	// The site's assetlinks.json, committed once, names the package and the
	// upload key.
	if n := r.gh.committed(); n != 1 {
		t.Fatalf("%d commits", n)
	}
	file, err := r.gh.File(context.Background(), pr.RepoFullName, "main", "frontend/public/.well-known/assetlinks.json")
	if err != nil || !android.AssetLinksName(file, pkg, []string{fingerprintOf(1)}) {
		t.Fatalf("the file %s %v", file, err)
	}
	// Of a project of one Android app, the file is that app's alone.
	if string(file) != string(android.AssetLinks(pkg, []string{fingerprintOf(1)})) {
		t.Fatalf("the file of one app:\n%s", file)
	}
	if app.AssetLinksSHA == "" {
		t.Fatal("the commit is not kept")
	}
	v := c.androidCard(pr.ID)
	if !v.Locked || v.UploadSHA256 != fingerprintOf(1) || v.AssetLinks.State != "committed" || v.PackageID != pkg {
		t.Fatalf("the card after: %+v", v)
	}
	// Released, the site serves it: live, once read again.
	r.live.release(t, r.gh, pr.RepoFullName)
	if v := c.androidCard(pr.ID); v.AssetLinks.State != "committed" {
		t.Fatalf("read again before servedRecheck: %s", v.AssetLinks.State)
	}
	r.clock.add(servedRecheck + time.Second)
	if v := c.androidCard(pr.ID); v.AssetLinks.State != "live" {
		t.Fatalf("served: %s", v.AssetLinks.State)
	}

	// The second download makes no key and commits nothing.
	resp, body = c.download(pr.ID, "aab")
	if resp.StatusCode != 200 || body != "AAB of "+pkg+" signed with P12-1" {
		t.Fatalf("the second: %d %q", resp.StatusCode, body)
	}
	if ct, cd := resp.Header.Get("Content-Type"), resp.Header.Get("Content-Disposition"); ct != "application/octet-stream" ||
		cd != `attachment; filename="`+pr.Slug+`-1.0.0.aab"` {
		t.Fatalf("the bundle's headers: %q %q", ct, cd)
	}
	if k, b := r.svc.counts(); k != 1 || b != 2 {
		t.Fatalf("%d keystores, %d builds", k, b)
	}
	if n := r.gh.committed(); n != 1 {
		t.Fatalf("the second download committed: %d", n)
	}

	// The package is fixed for good; the same one is no change.
	if status, code := c.refused("PUT", "/api/projects/"+pr.ID+"/android", map[string]string{"package_id": "live.inframan.other"}); status != 409 || code != "package_locked" {
		t.Fatalf("a locked package changed: %d %s", status, code)
	}
	var out androidAnswerJSON
	if status := c.do("PUT", "/api/projects/"+pr.ID+"/android", map[string]string{"package_id": pkg, "launcher_name": " Dukaan "}, &out); status != 200 ||
		out.Android.LauncherName != "Dukaan" || out.Android.PackageID != pkg {
		t.Fatalf("the same package: %d %+v", status, out.Android)
	}
}

func TestPlaysFingerprintIsCheckedAndWrittenToTheSite(t *testing.T) {
	r := newAndroidRig(t, plans.Pro)
	c := r.customer("rosa@example.com")
	pr := r.liveProject(c, "Apni Dukaan")
	pkg := "live.inframan." + strings.ReplaceAll(pr.Slug, "-", "")
	path := "/api/projects/" + pr.ID + "/android"

	for _, bad := range []string{"AB:CD", strings.Repeat("Z", 64), strings.Repeat("ab", 33)} {
		if status, code := c.refused("PUT", path, map[string]string{"play_sha256": bad}); status != 400 || code != "invalid_play_sha256" {
			t.Errorf("%q: %d %s", bad, status, code)
		}
	}
	// Before the first download it is kept, and written with it.
	play := strings.ToLower(strings.ReplaceAll(fingerprintOf(0xAA), ":", ""))
	var out androidAnswerJSON
	if status := c.do("PUT", path, map[string]string{"play_sha256": play}, &out); status != 200 || out.Android.PlaySHA256 != fingerprintOf(0xAA) {
		t.Fatalf("play before a download: %d %+v", status, out.Android)
	}
	if r.gh.committed() != 0 {
		t.Fatal("a file was committed before the app had a key")
	}
	if resp, body := c.download(pr.ID, "aab"); resp.StatusCode != 200 {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	file, _ := r.gh.File(context.Background(), pr.RepoFullName, "main", android.AssetLinksPath)
	if r.gh.committed() != 1 || !android.AssetLinksName(file, pkg, []string{fingerprintOf(1), fingerprintOf(0xAA)}) {
		t.Fatalf("%d commits: %s", r.gh.committed(), file)
	}

	// A new one is written at once.
	if status := c.do("PUT", path, map[string]string{"play_sha256": fingerprintOf(0xBB)}, &out); status != 200 ||
		out.Android.PlaySHA256 != fingerprintOf(0xBB) || out.Android.AssetLinks.State != "committed" || out.Android.AssetLinks.Error != "" {
		t.Fatalf("a new play: %d %+v", status, out.Android)
	}
	file, _ = r.gh.File(context.Background(), pr.RepoFullName, "main", android.AssetLinksPath)
	if r.gh.committed() != 2 || !android.AssetLinksName(file, pkg, []string{fingerprintOf(1), fingerprintOf(0xBB)}) ||
		strings.Contains(string(file), fingerprintOf(0xAA)) {
		t.Fatalf("%d commits: %s", r.gh.committed(), file)
	}
	// The same one again commits nothing.
	if status := c.do("PUT", path, map[string]string{"play_sha256": fingerprintOf(0xBB)}, &out); status != 200 || r.gh.committed() != 2 {
		t.Fatalf("the same play: %d, %d commits", status, r.gh.committed())
	}
	// A write that fails is said, and made at the next download.
	r.gh.mu.Lock()
	r.gh.fail = errors.New("GitHub is down")
	r.gh.mu.Unlock()
	if status := c.do("PUT", path, map[string]string{"play_sha256": ""}, &out); status != 200 || out.Android.PlaySHA256 != "" ||
		out.Android.AssetLinks.State != "none" || out.Android.AssetLinks.Error == "" {
		t.Fatalf("a failed write: %d %+v", status, out.Android)
	}
	r.gh.mu.Lock()
	r.gh.fail = nil
	r.gh.mu.Unlock()
	if resp, body := c.download(pr.ID, "apk"); resp.StatusCode != 200 {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	file, _ = r.gh.File(context.Background(), pr.RepoFullName, "main", android.AssetLinksPath)
	if r.gh.committed() != 3 || strings.Contains(string(file), fingerprintOf(0xBB)) || !android.AssetLinksName(file, pkg, []string{fingerprintOf(1)}) {
		t.Fatalf("%d commits: %s", r.gh.committed(), file)
	}
	if v := c.androidCard(pr.ID); v.AssetLinks.State != "committed" {
		t.Fatalf("after: %+v", v)
	}
}

func TestTheAndroidAppsSettingsAndVersion(t *testing.T) {
	r := newAndroidRig(t, plans.Pro)
	c := r.customer("rosa@example.com")
	pr := r.liveProject(c, "Apni Dukaan")
	path := "/api/projects/" + pr.ID + "/android"
	for _, bad := range []struct {
		body map[string]string
		code string
	}{
		{map[string]string{"package_id": "shop"}, "invalid_package_id"},
		{map[string]string{"package_id": "live.inframan.my-shop"}, "invalid_package_id"},
		{map[string]string{"app_name": " "}, "invalid_app_name"},
		{map[string]string{"app_name": strings.Repeat("a", 51)}, "invalid_app_name"},
		{map[string]string{"launcher_name": strings.Repeat("a", 31)}, "invalid_launcher_name"},
	} {
		if status, code := c.refused("PUT", path, bad.body); status != 400 || code != bad.code {
			t.Errorf("%v: %d %s", bad.body, status, code)
		}
	}
	var out androidAnswerJSON
	if status := c.do("PUT", path, map[string]string{"package_id": "in.apnidukaan.app", "app_name": "Apni Dukaan"}, &out); status != 200 ||
		out.Android.PackageID != "in.apnidukaan.app" || out.Android.AppName != "Apni Dukaan" || out.Android.LauncherName != "Apni Dukaan" || out.Android.Locked {
		t.Fatalf("saved: %d %+v", status, out.Android)
	}
	// Another project's app may not take it.
	other := r.liveProject(c, "Other")
	if status, code := c.refused("PUT", "/api/projects/"+other.ID+"/android", map[string]string{"package_id": "in.apnidukaan.app"}); status != 409 || code != "package_taken" {
		t.Fatalf("a package taken: %d %s", status, code)
	}

	// New version: the code one up, the name's last part one up.
	if status := c.do("POST", path+"/version", nil, &out); status != 200 || out.Android.VersionCode != 2 || out.Android.VersionName != "1.0.1" {
		t.Fatalf("a new version: %d %+v", status, out.Android)
	}
	if status := c.do("POST", path+"/version", nil, &out); status != 200 || out.Android.VersionCode != 3 || out.Android.VersionName != "1.0.2" {
		t.Fatalf("again: %d %+v", status, out.Android)
	}
	resp, _ := c.download(pr.ID, "apk")
	if resp.StatusCode != 200 || resp.Header.Get("Content-Disposition") != `attachment; filename="`+pr.Slug+`-1.0.2.apk"` {
		t.Fatalf("%d %q", resp.StatusCode, resp.Header.Get("Content-Disposition"))
	}
	if sent := r.svc.lastBuild(t); sent["version_code"] != 3.0 || sent["version_name"] != "1.0.2" || sent["package_id"] != "in.apnidukaan.app" {
		t.Fatalf("built %v", sent)
	}
	// A mutation needs X-RAK.
	resp = c.request("POST", path+"/version", nil, false)
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("no X-RAK: %d", resp.StatusCode)
	}
}

func TestABuildThatFailsSaysWhyAndKeepsItsLogToRAK(t *testing.T) {
	r := newAndroidRig(t, plans.GoLive)
	c := r.customer("rosa@example.com")
	pr := r.liveProject(c, "Apni Dukaan")
	const secretLog = "> Task :app:packageRelease FAILED at /home/gradle/secret-path"
	r.svc.mu.Lock()
	r.svc.refuse = []androidRefusal{
		{500, "build_failed", "Gradle could not package the app", secretLog},
		{429, "busy", "one build at a time", ""},
	}
	r.svc.mu.Unlock()
	resp, body := c.download(pr.ID, "apk")
	var e apiError
	_ = json.Unmarshal([]byte(body), &e)
	if resp.StatusCode != http.StatusBadGateway || e.Code != "build_failed" || !strings.Contains(e.Error, "Gradle could not package the app") ||
		strings.Contains(body, "secret-path") {
		t.Fatalf("a failed build: %d %s", resp.StatusCode, body)
	}
	if !strings.Contains(r.logs.String(), "secret-path") {
		t.Error("the build's log is not in RAK's log")
	}
	// The key it made is kept; the package is not fixed, and nothing was
	// committed.
	app, _ := r.pg.AndroidApp(context.Background(), pr.ID, "")
	if app.Keystore == nil || app.Locked() || r.gh.committed() != 0 {
		t.Fatalf("after a failed build: %+v, %d commits", app, r.gh.committed())
	}
	resp, body = c.download(pr.ID, "apk")
	_ = json.Unmarshal([]byte(body), &e)
	if resp.StatusCode != http.StatusServiceUnavailable || e.Code != "busy" || resp.Header.Get("Retry-After") == "" {
		t.Fatalf("busy: %d %s", resp.StatusCode, body)
	}
	if resp, body := c.download(pr.ID, "apk"); resp.StatusCode != 200 || !strings.HasSuffix(body, "P12-1") {
		t.Fatalf("then: %d %s", resp.StatusCode, body)
	}
	if k, _ := r.svc.counts(); k != 1 {
		t.Fatalf("%d keys made", k)
	}
}

// An app whose manifest says no colours has its palette's, and one of no
// palette a neutral pair; one with no SVG icon is sent none.
func TestTheAppsColoursAndIcon(t *testing.T) {
	r := newAndroidRig(t, plans.Pro)
	c := r.customer("rosa@example.com")
	r.live.set(android.ManifestServed, `{"name": "Shop"}`)
	r.live.set(android.IconServed, "")
	pr := r.liveProject(c, "Shop")
	if resp, body := c.download(pr.ID, "apk"); resp.StatusCode != 200 {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	sent := r.svc.lastBuild(t)
	if sent["theme_color"] != android.NeutralTheme || sent["background_color"] != android.NeutralBackground {
		t.Fatalf("no palette: %v %v", sent["theme_color"], sent["background_color"])
	}
	if _, has := sent["icon_svg"]; has {
		t.Fatalf("an icon of the app's page: %v", sent["icon_svg"])
	}

	ctx := context.Background()
	other := r.liveProject(c, "Bakery")
	spec, err := r.store.ProposeSpec(ctx, other.ID, store.SpecWebApp, "Bakery", "s", "m", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.ChooseSpecPalette(ctx, spec.ID, store.Palette{Name: "Leaf", Colors: store.PaletteColors{Primary: "#2E7D32", Background: "#f1f8e9"}}); err != nil {
		t.Fatal(err)
	}
	if resp, body := c.download(other.ID, "apk"); resp.StatusCode != 200 {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	if sent := r.svc.lastBuild(t); sent["theme_color"] != "#2e7d32" || sent["background_color"] != "#f1f8e9" {
		t.Fatalf("the palette's: %v %v", sent["theme_color"], sent["background_color"])
	}
	// Only the live app's own host was asked.
	r.live.mu.Lock()
	asked := append([]string{}, r.live.asked...)
	r.live.mu.Unlock()
	for _, p := range asked {
		if p != android.ManifestServed && p != android.IconServed && p != android.AssetLinksServed &&
			p != android.AppManifestServed("") && p != android.AppIconServed("") {
			t.Errorf("the live app was asked for %s", p)
		}
	}
}

// A default package another project's app has already is given a number.
func TestADefaultPackageTakenIsGivenANumber(t *testing.T) {
	r := newAndroidRig(t, plans.Pro)
	c := r.customer("rosa@example.com")
	pr := r.liveProject(c, "Apni Dukaan")
	first := r.liveProject(c, "First")
	pkg := android.DefaultPackage(pr.Slug)
	if _, _, err := r.pg.CreateAndroidApp(context.Background(), store.AndroidApp{ProjectID: first.ID, PackageID: pkg, AppName: "F", LauncherName: "F"}); err != nil {
		t.Fatal(err)
	}
	var out androidAnswerJSON
	if status := c.do("POST", "/api/projects/"+pr.ID+"/android/version", nil, &out); status != 200 || out.Android.PackageID != pkg+"2" {
		t.Fatalf("%d %+v", status, out.Android)
	}
}

// A live app's redirect to another host is not followed.
func TestALiveAppsFilesComeFromItsOwnHost(t *testing.T) {
	r := newAndroidRig(t, plans.GoLive)
	elsewhere := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"name": "Elsewhere", "short_name": "Elsewhere"}`)
	}))
	defer elsewhere.Close()
	redirect := newLiveApp(t)
	redirect.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		http.Redirect(w, req, elsewhere.URL+req.URL.Path, http.StatusFound)
	})
	c := r.customer("rosa@example.com")
	pr := c.project("Redirects")
	pr.Status, pr.LiveURL = store.ProjectLive, redirect.srv.URL
	if err := r.store.UpdateProject(context.Background(), pr); err != nil {
		t.Fatal(err)
	}
	if v := c.androidCard(pr.ID); v.AppName != "Redirects" {
		t.Fatalf("named from another host: %+v", v)
	}
}

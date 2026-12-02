package web

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/og-inframan/rak/api/internal/android"
	"github.com/og-inframan/rak/api/internal/auth"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// An Android app of every live app (docs/plans/android-app.md): the web app
// opened full screen by Chrome, a Trusted Web Activity, packaged by RAK's
// Android service (ANDROID_URL) and published by the business from its own
// Google Play account. The api keeps each project's names, version and
// upload key (sealed), writes the site's assetlinks.json to the app's
// repository, and packages each build on its own, keeping its file a day
// for its owner to download (android_builds.go).
//
// A project of several apps (docs/plans/several-apps.md) has an Android app
// of each that is live at its address: every route takes ?app=<name> (none,
// or empty, for the main app), and the site's assetlinks.json, which every
// address serves, names them all.

// AndroidConfig is how the web API makes Android apps; its zero value makes
// none, and the card says Android apps are not set up here.
type AndroidConfig struct {
	// Service is RAK's Android service (ANDROID_URL); nil, none is made.
	Service AndroidService
	// Secret is what the upload keys are sealed with a key made from: RAK's
	// session secret (android.SealLabel). Empty, none is made.
	Secret []byte
	// GitHub writes an app's assetlinks.json to its repository (RAK's GitHub
	// App); nil writes none, and the Play Store's copy of an app opens with
	// an address bar.
	GitHub AndroidRepo
	// Branch is the repositories' default branch, which the file is written
	// to ("main" where "").
	Branch string
	// Client reads a live app's manifest, icon and assetlinks.json (5 s
	// each where nil); never followed to another host than the app's.
	Client *http.Client
}

// AndroidService is RAK's Android service (android.Client).
type AndroidService interface {
	Keystore(ctx context.Context, commonName string) (android.Keystore, error)
	Build(ctx context.Context, req android.BuildRequest) (*android.File, error)
}

// AndroidRepo is what writes an app's assetlinks.json (githubapp.GitHub).
type AndroidRepo interface {
	File(ctx context.Context, repo, branch, path string) ([]byte, error)
	PutFiles(ctx context.Context, repo, branch string, files map[string][]byte, message string) (string, error)
}

// Why a project's Android app cannot be made: GET answers it as the card's
// reason, and the other routes refuse with it.
const (
	androidNotLive  = "not_live"
	androidNotSetUp = "not_set_up"
	androidPlan     = "plan"
)

// androidFetchTimeout is how long a live app's file is waited for.
const androidFetchTimeout = 5 * time.Second

// The most of a live app's files that is read: its manifest and its
// assetlinks.json are a few hundred bytes.
const (
	maxManifest   = 64 << 10
	maxAssetLinks = 64 << 10
)

// The live app's files are read again after these: its manifest (the
// card's defaults) and whether it serves its assetlinks.json (the card
// polls while a commit is released).
const (
	manifestRecheck = time.Minute
	servedRecheck   = 30 * time.Second
)

// assetLinksCommit is the commit message of an app's assetlinks.json. The
// push releases the app: Chrome reads the file from the live site.
const assetLinksCommit = "RAK: the Android app's assetlinks.json"

// androidKit is the routes' parts: the store's Android apps, the sealer,
// the live apps' client and what it last read.
type androidKit struct {
	cfg    AndroidConfig
	store  store.AndroidApps
	builds store.AndroidBuilds
	sealer *android.Sealer
	client *http.Client
	now    func() time.Time

	mu        sync.Mutex
	manifests map[string]manifestRead
	served    map[string]servedRead
	icons     map[string]iconRead

	// turn is held by the build this process packages: the service packages
	// one app at a time, so the others wait their turn here. jobs are the
	// builds under way, beatEvery and busyWait their beat and their wait
	// while the service is busy (androidBeatEvery, androidBusyWait; shorter
	// in tests).
	turn      chan struct{}
	jobs      sync.WaitGroup
	beatEvery time.Duration
	busyWait  time.Duration
}

type manifestRead struct {
	m  android.Manifest
	ok bool
	at time.Time
}

type servedRead struct {
	live bool
	at   time.Time
}

// iconRead is what a live app's icon was, as last read: its fingerprint
// (android.IconFingerprint), and known false where the app could not be
// asked.
type iconRead struct {
	fingerprint string
	known       bool
	at          time.Time
}

func newAndroidKit(cfg AndroidConfig, st store.Store, now func() time.Time) *androidKit {
	k := &androidKit{cfg: cfg, now: now, manifests: map[string]manifestRead{}, served: map[string]servedRead{}, icons: map[string]iconRead{},
		turn: make(chan struct{}, 1), beatEvery: androidBeatEvery, busyWait: androidBusyWait}
	k.store, _ = st.(store.AndroidApps)
	k.builds, _ = st.(store.AndroidBuilds)
	if len(cfg.Secret) > 0 {
		k.sealer, _ = android.NewSealer(cfg.Secret)
	}
	if k.cfg.Branch == "" {
		k.cfg.Branch = "main"
	}
	client := cfg.Client
	if client == nil {
		client = &http.Client{Timeout: androidFetchTimeout}
	}
	c := *client
	// A live app's files come from its own host alone.
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 || req.URL.Host != via[0].URL.Host || req.URL.Scheme != via[0].URL.Scheme {
			return http.ErrUseLastResponse
		}
		return nil
	}
	k.client = &c
	return k
}

// setUp says Android apps can be made here.
func (k *androidKit) setUp() bool {
	return k.cfg.Service != nil && k.sealer != nil && k.store != nil && k.builds != nil
}

func (s *Server) androidRoutes(m *http.ServeMux) {
	user := s.auth.RequireUser
	of := s.androidOfApp
	m.Handle("GET /api/projects/{id}/android", user(s.ownProject(of(s.handleGetAndroid))))
	m.Handle("PUT /api/projects/{id}/android", user(s.ownProject(of(s.handlePutAndroid))))
	m.Handle("POST /api/projects/{id}/android/version", user(s.ownProject(of(s.handleAndroidVersion))))
	m.Handle("POST /api/projects/{id}/android/build", user(s.ownProject(of(s.handleAndroidBuild))))
	m.Handle("POST /api/projects/{id}/android/builds", user(s.ownProject(of(s.handleAndroidBuildStart))))
	m.Handle("GET /api/projects/{id}/android/builds/{build}/file", user(s.ownProject(of(s.handleAndroidBuildFile))))
}

// androidTarget is the app of the project an Android route is about: its
// main app (Name ""), at the project's own address, or one of its apps, at
// the app's (docs/plans/several-apps.md).
type androidTarget struct {
	// Name is the app's name, "" for the main app.
	Name string
	// Title is how people read its name: the project's for the main app.
	Title string
	// URL is where it is live; "" before a release gives it an address.
	URL string
}

// main says the target is the project's main app.
func (t androidTarget) main() bool { return t.Name == "" }

type androidTargetKey struct{}

// androidTargetsOf are the project's apps an Android app can be of: its main
// app, then each of its apps, in their order.
func androidTargetsOf(pr store.Project) []androidTarget {
	out := []androidTarget{{Title: pr.Name, URL: pr.LiveURL}}
	for _, a := range pr.Apps {
		out = append(out, androidTarget{Name: a.Name, Title: a.Title, URL: a.URL})
	}
	return out
}

// androidOfApp reads which of the request's project's apps an Android route
// is about from ?app=: none, or empty, is its main app, a name one of its
// apps; any other name is not there.
func (s *Server) androidOfApp(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.URL.Query().Get("app")
		for _, t := range androidTargetsOf(projectOf(r)) {
			if t.Name == name {
				next(w, r.WithContext(context.WithValue(r.Context(), androidTargetKey{}, t)))
				return
			}
		}
		writeError(w, http.StatusNotFound, "not_found", "This project has no app of that name.")
	}
}

// targetOf is the app the request's Android route is about.
func targetOf(r *http.Request) androidTarget {
	t, _ := r.Context().Value(androidTargetKey{}).(androidTarget)
	return t
}

// sealedFor is what an app's upload key is sealed for: the project's ID for
// its main app (as every key was before a project had more than one), and
// the project's and the app's for another, so one app's key never opens as
// another's.
func sealedFor(projectID, app string) string {
	if app == "" {
		return projectID
	}
	return projectID + "/" + app
}

// androidView is the card: GET's answer, and every change's.
type androidView struct {
	// App is the app whose Android app it is: "" for the project's main app.
	// Apps are the project's apps the card can show the Android app of: its
	// main app first, then each of its others.
	App       string             `json:"app"`
	Apps      []androidAppChoice `json:"apps"`
	Available bool               `json:"available"`
	// Reason is why it is not: androidNotLive, androidNotSetUp or
	// androidPlan; "" where it is. Plan is, for androidPlan, the cheapest
	// plan that has Android apps.
	Reason       string         `json:"reason"`
	Plan         plans.ID       `json:"plan,omitempty"`
	PackageID    string         `json:"package_id"`
	AppName      string         `json:"app_name"`
	LauncherName string         `json:"launcher_name"`
	VersionCode  int            `json:"version_code"`
	VersionName  string         `json:"version_name"`
	Host         string         `json:"host"`
	Locked       bool           `json:"locked"`
	UploadSHA256 string         `json:"upload_sha256"`
	PlaySHA256   string         `json:"play_sha256"`
	AssetLinks   assetLinksView `json:"asset_links"`
	// Builds are its newest build of each kind (android_builds.go): one
	// under way, the file of one ready, or why one failed. OtherBuild is
	// the project's build under way of another of its apps, while one is:
	// the project builds one at a time.
	Builds     []androidBuildView `json:"builds"`
	OtherBuild *androidBuildView  `json:"other_build,omitempty"`
	// IconChanged says the app's icon is another than the one its newest
	// build was made with: a new build is needed for phones to show it.
	IconChanged bool `json:"icon_changed"`
}

// androidAppChoice is one of the project's apps the card can show the
// Android app of: Name "" is the main app, its title the project's name.
// URL is where it is live; "" before a release gives it an address, and
// it has no Android app until then.
type androidAppChoice struct {
	Name  string `json:"name"`
	Title string `json:"title"`
	URL   string `json:"url"`
}

// assetLinksView is the site's assetlinks.json: none (RAK has committed no
// file naming the fingerprints it has), committed (committed, not yet
// served) or live (served, naming every fingerprint RAK has). Error says
// why a write of it asked for now failed; it is tried again at the next
// download.
type assetLinksView struct {
	State string `json:"state"`
	URL   string `json:"url"`
	Error string `json:"error,omitempty"`
}

// liveBase is the origin of an app live at liveURL, and its host as the
// build is given it; nil and "" for an app not live.
func liveBase(liveURL string) (*url.URL, string) {
	if liveURL == "" {
		return nil, ""
	}
	u, err := url.Parse(liveURL)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, ""
	}
	return &url.URL{Scheme: u.Scheme, Host: u.Host}, u.Host
}

// projectLive says the project's main app is live at its address.
func projectLive(pr store.Project) bool {
	base, _ := liveBase(pr.LiveURL)
	return base != nil && (pr.Status == store.ProjectLive || pr.Status == store.ProjectChanging)
}

// androidReason is why the Android app of the project's app t cannot be
// made now, "" where it can: an app not live (the project, or the app at
// its address) has no card at all, one where RAK makes none says so, and
// one on a plan without it says what has it.
func (s *Server) androidReason(ctx context.Context, pr store.Project, t androidTarget) (string, error) {
	if base, _ := liveBase(t.URL); base == nil || !projectLive(pr) {
		return androidNotLive, nil
	}
	if !s.android.setUp() {
		return androidNotSetUp, nil
	}
	if adminActing(ctx) {
		// An admin builds any live app's, whatever its owner's plan.
		return "", nil
	}
	a, err := s.store.Account(ctx, pr.UserID, s.cfg.Now())
	if err != nil {
		return "", err
	}
	if !plans.Of(a.Plan).Android {
		return androidPlan, nil
	}
	return "", nil
}

// refuseAndroid answers why the Android app of the project's app t cannot
// be made or changed now, and says whether it did.
func (s *Server) refuseAndroid(ctx context.Context, w http.ResponseWriter, pr store.Project, t androidTarget) bool {
	reason, err := s.androidReason(ctx, pr, t)
	if err != nil {
		s.failed(w, "the customer's plan could not be read", err)
		return true
	}
	switch reason {
	case "":
		return false
	case androidNotLive:
		if !t.main() && projectLive(pr) {
			writeError(w, http.StatusConflict, androidNotLive, fmt.Sprintf("%s is not live at its address yet: "+
				"its Android app can be made once it is, after your app's next release.", t.Title))
			break
		}
		writeError(w, http.StatusConflict, androidNotLive, "Your app is not live yet: its Android app can be made once it is.")
	case androidNotSetUp:
		writeError(w, http.StatusServiceUnavailable, androidNotSetUp, "Android apps are not set up here yet.")
	case androidPlan:
		p := androidPlanOf()
		writeJSON(w, http.StatusPaymentRequired, map[string]any{
			"error": fmt.Sprintf("Android apps come with %s: upgrade to make one of your app.", p.Name),
			"code":  androidPlan, "plan": p.ID, "upgrade": true,
		})
	}
	return true
}

// androidPlanOf is the cheapest plan with Android apps.
func androidPlanOf() plans.Plan {
	p, _ := plans.CheapestWith(func(p plans.Plan) bool { return p.Android })
	return p
}

func (s *Server) handleGetAndroid(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	pr, t := projectOf(r), targetOf(r)
	reason, err := s.androidReason(ctx, pr, t)
	if err != nil {
		s.failed(w, "the customer's plan could not be read", err)
		return
	}
	app, saved, err := s.androidAppOf(ctx, pr, t.Name)
	if err != nil {
		s.failed(w, "a project's Android app could not be read", err)
		return
	}
	if !saved {
		// What a first download would keep; the live app is asked only where
		// one can be made.
		base, _ := liveBase(t.URL)
		if reason != "" {
			base = nil
		}
		if app, err = s.androidDefaults(ctx, pr, t, base); err != nil {
			s.failed(w, "a project's Android app could not be read", err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"android": s.androidAnswer(ctx, pr, t, reason, app, "")})
}

// androidAnswer is the card of the Android app of the project's app t.
func (s *Server) androidAnswer(ctx context.Context, pr store.Project, t androidTarget, reason string, app store.AndroidApp, assetErr string) androidView {
	base, host := liveBase(t.URL)
	choices := []androidAppChoice{}
	for _, c := range androidTargetsOf(pr) {
		choices = append(choices, androidAppChoice{Name: c.Name, Title: c.Title, URL: c.URL})
	}
	v := androidView{
		App: t.Name, Apps: choices,
		Available: reason == "", Reason: reason,
		PackageID: app.PackageID, AppName: app.AppName, LauncherName: app.LauncherName,
		VersionCode: app.VersionCode, VersionName: app.VersionName, Host: host, Locked: app.Locked(),
		UploadSHA256: app.UploadSHA256, PlaySHA256: app.PlaySHA256,
		AssetLinks: assetLinksView{State: "none", Error: assetErr},
		Builds:     []androidBuildView{},
	}
	if reason == "" {
		v.Builds = s.androidBuildsOf(ctx, pr, t)
		v.OtherBuild = s.androidOtherBuildOf(ctx, pr, t)
		if app.Icon != "" && base != nil {
			now := s.android.iconNow(ctx, base, t.Name)
			v.IconChanged = now != "" && now != app.Icon
		}
	}
	if reason == androidPlan {
		v.Plan = androidPlanOf().ID
	}
	if base != nil {
		v.AssetLinks.URL = base.String() + android.AssetLinksServed
	}
	switch {
	case reason == "" && base != nil && s.android.servesAssetLinks(ctx, base, app):
		v.AssetLinks.State = "live"
	case app.AssetLinksSHA != "":
		v.AssetLinks.State = "committed"
	}
	return v
}

// androidAppOf is the Android app of the project's app ("" its main app)
// as kept; saved false where none is.
func (s *Server) androidAppOf(ctx context.Context, pr store.Project, name string) (store.AndroidApp, bool, error) {
	if s.android.store == nil {
		return store.AndroidApp{}, false, nil
	}
	app, err := s.android.store.AndroidApp(ctx, pr.ID, name)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return store.AndroidApp{}, false, nil
	case err != nil:
		return store.AndroidApp{}, false, err
	}
	return app, true, nil
}

// androidDefaults is the Android app of the project's app t before anything
// is kept. The main app's: its package from the project's slug, and its
// names from the live app's manifest at base (nil reads none), else the
// project's name. Another app's: the main app's package (as kept, or as it
// would be kept) with the app's name after it, and its names the project's
// with the app's title, and the title under its icon; not its manifest's,
// which every address of the project serves alike.
func (s *Server) androidDefaults(ctx context.Context, pr store.Project, t androidTarget, base *url.URL) (store.AndroidApp, error) {
	if !t.main() {
		return s.appAndroidDefaults(ctx, pr, t)
	}
	a := store.AndroidApp{
		ProjectID: pr.ID, PackageID: android.DefaultPackage(pr.Slug),
		AppName: android.Name(pr.Name, android.MaxAppName), LauncherName: android.Name(pr.Name, android.MaxLauncherName),
		VersionCode: 1, VersionName: android.FirstVersionName,
	}
	if base != nil {
		if m, ok := s.android.appManifest(ctx, base, ""); ok {
			if n := android.Name(m.Name, android.MaxAppName); n != "" {
				a.AppName, a.LauncherName = n, android.Name(m.Name, android.MaxLauncherName)
			}
			if n := android.Name(m.ShortName, android.MaxLauncherName); n != "" {
				a.LauncherName = n
			}
		}
	}
	if a.AppName == "" {
		a.AppName = "My app"
	}
	if a.LauncherName == "" {
		a.LauncherName = a.AppName
	}
	return a, nil
}

// appAndroidDefaults is androidDefaults of one of the project's apps besides
// its main one.
func (s *Server) appAndroidDefaults(ctx context.Context, pr store.Project, t androidTarget) (store.AndroidApp, error) {
	mainPackage := android.DefaultPackage(pr.Slug)
	main, saved, err := s.androidAppOf(ctx, pr, "")
	if err != nil {
		return store.AndroidApp{}, err
	}
	if saved {
		mainPackage = main.PackageID
	}
	title := android.Name(t.Title, android.MaxAppName)
	name := pr.Name + " " + title
	if strings.Contains(strings.ToLower(title), strings.ToLower(strings.TrimSpace(pr.Name))) {
		// The title says the project's name already ("Apni Dukaan Partner").
		name = title
	}
	a := store.AndroidApp{
		ProjectID: pr.ID, App: t.Name, PackageID: android.AppPackage(mainPackage, t.Name),
		AppName: android.Name(name, android.MaxAppName), LauncherName: android.Name(t.Title, android.MaxLauncherName),
		VersionCode: 1, VersionName: android.FirstVersionName,
	}
	if a.AppName == "" {
		a.AppName = android.Name(pr.Name, android.MaxAppName)
	}
	if a.AppName == "" {
		a.AppName = "My app"
	}
	if a.LauncherName == "" {
		a.LauncherName = android.Name(a.AppName, android.MaxLauncherName)
	}
	return a, nil
}

// androidAppMade is the Android app of the project's app t, kept now with
// its defaults where none is: a default package another Android app has is
// given a number after it.
func (s *Server) androidAppMade(ctx context.Context, pr store.Project, t androidTarget) (store.AndroidApp, error) {
	app, saved, err := s.androidAppOf(ctx, pr, t.Name)
	if err != nil || saved {
		return app, err
	}
	base, _ := liveBase(t.URL)
	d, err := s.androidDefaults(ctx, pr, t, base)
	if err != nil {
		return store.AndroidApp{}, err
	}
	pkg := d.PackageID
	for n := 2; ; n++ {
		app, _, err = s.android.store.CreateAndroidApp(ctx, d)
		if !errors.Is(err, store.ErrPackageTaken) || n > 20 {
			return app, err
		}
		suffix := strconv.Itoa(n)
		d.PackageID = pkg[:min(len(pkg), android.MaxPackage-len(suffix))] + suffix
	}
}

func (s *Server) handlePutAndroid(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	pr, t := projectOf(r), targetOf(r)
	var body struct {
		PackageID    *string `json:"package_id"`
		AppName      *string `json:"app_name"`
		LauncherName *string `json:"launcher_name"`
		PlaySHA256   *string `json:"play_sha256"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if s.refuseAndroid(ctx, w, pr, t) {
		return
	}
	var e store.AndroidEdit
	if body.PackageID != nil {
		p := strings.TrimSpace(*body.PackageID)
		if why := android.PackageProblem(p); why != "" {
			writeError(w, http.StatusBadRequest, "invalid_package_id", why)
			return
		}
		e.PackageID = &p
	}
	for _, n := range []struct {
		given *string
		to    **string
		max   int
		what  string
		code  string
	}{
		{body.AppName, &e.AppName, android.MaxAppName, "app's name", "invalid_app_name"},
		{body.LauncherName, &e.LauncherName, android.MaxLauncherName, "name under the app's icon", "invalid_launcher_name"},
	} {
		if n.given == nil {
			continue
		}
		if why := android.NameProblem(*n.given, n.max, n.what); why != "" {
			writeError(w, http.StatusBadRequest, n.code, why)
			return
		}
		name := android.Name(*n.given, n.max)
		*n.to = &name
	}
	if body.PlaySHA256 != nil {
		f, err := android.NormalizeFingerprint(*body.PlaySHA256)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_play_sha256", "Play's app signing key's SHA-256 is 32 bytes in hex, "+
				"as Play Console shows it under Setup, App signing: AB:CD:… (64 digits, with colons or without).")
			return
		}
		e.PlaySHA256 = &f
	}
	if _, err := s.androidAppMade(ctx, pr, t); err != nil {
		s.failed(w, "a project's Android app could not be kept", err)
		return
	}
	app, err := s.android.store.UpdateAndroidApp(ctx, pr.ID, t.Name, e)
	switch {
	case errors.Is(err, store.ErrPackageLocked):
		writeError(w, http.StatusConflict, "package_locked", "The package name is fixed once the app has been downloaded: "+
			"Google Play never takes another for an app.")
		return
	case errors.Is(err, store.ErrPackageTaken):
		writeError(w, http.StatusConflict, "package_taken", "Another app on RAK has this package name: choose another.")
		return
	case err != nil:
		s.failed(w, "a project's Android app could not be kept", err)
		return
	}
	// A new Play fingerprint is written to the site at once, once the app
	// has been downloaded (before, the first download writes both).
	var assetErr string
	if app.Locked() && app.AssetLinksSHA == "" {
		if app, err = s.writeAssetLinks(ctx, pr, app); err != nil {
			s.log.Warn("an Android app's assetlinks.json could not be written", "project", pr.ID, "app", t.Name, "error", err.Error())
			assetErr = "RAK could not write your site's assetlinks.json just now: it tries again at the next download."
		}
	}
	s.log.Info("android app saved", "project", pr.ID, "app", t.Name, "package", app.PackageID)
	writeJSON(w, http.StatusOK, map[string]any{"android": s.androidAnswer(ctx, pr, t, "", app, assetErr)})
}

func (s *Server) handleAndroidVersion(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	pr, t := projectOf(r), targetOf(r)
	if s.refuseAndroid(ctx, w, pr, t) {
		return
	}
	if _, err := s.androidAppMade(ctx, pr, t); err != nil {
		s.failed(w, "a project's Android app could not be kept", err)
		return
	}
	var limit error
	app, err := s.android.store.BumpAndroidVersion(ctx, pr.ID, t.Name, func(code int, name string) (int, string, error) {
		c, n, err := android.NextVersion(code, name)
		limit = err
		return c, n, err
	})
	if limit != nil {
		writeError(w, http.StatusConflict, "version_limit", "The app's version is the highest Google Play takes.")
		return
	}
	if err != nil {
		s.failed(w, "a project's Android app's version could not be raised", err)
		return
	}
	s.log.Info("android version raised", "project", pr.ID, "app", t.Name, "version_code", app.VersionCode, "version_name", app.VersionName)
	writeJSON(w, http.StatusOK, map[string]any{"android": s.androidAnswer(ctx, pr, t, "", app, "")})
}

// versionFileRe is what of a version's name may be in a file's name.
var versionFileRe = regexp.MustCompile(`[^0-9A-Za-z._-]+`)

// handleAndroidBuild is the download of before builds were kept
// (android_builds.go): the file packaged now and answered whole by this
// request. A page that goes away while it builds loses it: the card starts
// a kept build instead.
func (s *Server) handleAndroidBuild(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	pr, t := projectOf(r), targetOf(r)
	var body struct {
		Kind android.Kind `json:"kind"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if !body.Kind.Valid() {
		writeError(w, http.StatusBadRequest, "invalid_kind", "kind is apk, to try the app on a phone, or aab, for Google Play.")
		return
	}
	if s.refuseAndroid(ctx, w, pr, t) {
		return
	}
	started := s.cfg.Now()
	out, err := s.packageAndroid(ctx, pr, t, body.Kind)
	if err != nil {
		s.androidFailed(w, err)
		return
	}
	w.Header().Set("Content-Type", out.file.ContentType)
	w.Header().Set("Content-Disposition", `attachment; filename="`+out.file.Name+`"`)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.Itoa(len(out.file.Data)))
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(out.file.Data); err != nil {
		s.log.Warn("an Android app's file was cut off", "project", pr.ID, "app", t.Name, "kind", body.Kind, "error", err.Error())
		return
	}
	u, _ := auth.UserFrom(ctx)
	s.log.Info("android app built", "project", pr.ID, "app", t.Name, "user", u.ID, "kind", body.Kind, "package", out.app.PackageID,
		"version_code", out.app.VersionCode, "bytes", len(out.file.Data), "took", s.cfg.Now().Sub(started).String())
}

// androidOutput is a build's file, and the app as it is once built.
type androidOutput struct {
	file store.AndroidFile
	app  store.AndroidApp
}

// maxAndroidFile is the most of a built file that is read and kept: a
// Trusted Web Activity's APK or AAB is a few megabytes.
const maxAndroidFile = 64 << 20

// packageAndroid builds the Android app of the project's app t of kind and
// reads its file whole. The first build makes the app's upload key; every
// one fixes the package and writes the site's assetlinks.json where it says
// otherwise. A refusal its owner reads is an *androidProblem.
func (s *Server) packageAndroid(ctx context.Context, pr store.Project, t androidTarget, kind android.Kind) (androidOutput, error) {
	app, err := s.androidAppMade(ctx, pr, t)
	if err != nil {
		return androidOutput{}, fmt.Errorf("a project's Android app could not be kept: %w", err)
	}
	if app.Keystore == nil {
		if app, err = s.makeUploadKey(ctx, pr, app); err != nil {
			return androidOutput{}, s.androidProblemOf(pr, "The app's signing key could not be made", err)
		}
	}
	p12, err := s.android.sealer.Open(sealedFor(pr.ID, app.App), app.Keystore)
	if err != nil {
		return androidOutput{}, fmt.Errorf("a project's Android upload key does not open: %w", err)
	}
	password, err := s.android.sealer.Open(sealedFor(pr.ID, app.App), app.KeystorePassword)
	if err != nil {
		return androidOutput{}, fmt.Errorf("a project's Android upload key's password does not open: %w", err)
	}
	base, host := liveBase(t.URL)
	theme, background := s.androidColors(ctx, pr, t.Name, base)
	icon, _ := s.android.liveIcon(ctx, base, t.Name)
	req := android.BuildRequest{
		Kind: kind, PackageID: app.PackageID, AppName: app.AppName, LauncherName: app.LauncherName,
		Host: host, StartPath: "/", ThemeColor: theme, BackgroundColor: background,
		IconSVG:     icon,
		VersionCode: app.VersionCode, VersionName: app.VersionName,
		Signing: android.Signing{P12: p12, Password: string(password), Alias: android.UploadAlias},
	}
	file, err := s.android.cfg.Service.Build(ctx, req)
	if err != nil {
		return androidOutput{}, s.androidProblemOf(pr, "The Android app could not be built", err)
	}
	defer file.Body.Close()
	data, err := io.ReadAll(io.LimitReader(file.Body, maxAndroidFile+1))
	if err != nil {
		return androidOutput{}, &androidProblem{status: http.StatusBadGateway, code: "build_failed",
			message: "The Android app could not be built: its file was cut off on its way. Try again in a minute."}
	}
	if len(data) > maxAndroidFile || len(data) == 0 {
		return androidOutput{}, fmt.Errorf("an Android build's file is %d bytes", len(data))
	}
	if got, err := android.NormalizeFingerprint(file.UploadSHA256); err == nil && got != "" && got != app.UploadSHA256 {
		s.log.Warn("an Android build was signed with another certificate than the app's upload key", "project", pr.ID,
			"app", app.App, "said", got, "kept", app.UploadSHA256)
	}
	if app, err = s.android.store.LockAndroidPackage(ctx, pr.ID, app.App, s.cfg.Now()); err != nil {
		return androidOutput{}, fmt.Errorf("a project's Android package could not be fixed: %w", err)
	}
	if kept, err := s.android.store.SetAndroidIcon(ctx, pr.ID, app.App, android.IconFingerprint(icon)); err != nil {
		// The file is good: the card only cannot say when its icon changes.
		s.log.Warn("an Android app's icon could not be kept", "project", pr.ID, "app", app.App, "error", err.Error())
	} else {
		app = kept
	}
	if app, err = s.writeAssetLinks(ctx, pr, app); err != nil {
		// The file is good: the site says it is its app at the next
		// download, or when Play's fingerprint is pasted.
		s.log.Warn("an Android app's assetlinks.json could not be written", "project", pr.ID, "app", app.App, "error", err.Error())
	}
	stem := pr.Slug
	if app.App != "" {
		stem += "-" + app.App
	}
	name := fmt.Sprintf("%s-%s.%s", stem, versionFileRe.ReplaceAllString(app.VersionName, "-"), kind)
	return androidOutput{file: store.AndroidFile{Name: name, ContentType: file.ContentType, Data: data}, app: app}, nil
}

// makeUploadKey asks the service for the app's upload key and keeps it
// sealed, where none was kept meanwhile; the app with the key it has.
func (s *Server) makeUploadKey(ctx context.Context, pr store.Project, app store.AndroidApp) (store.AndroidApp, error) {
	ks, err := s.android.cfg.Service.Keystore(ctx, app.LauncherName)
	if err != nil {
		return app, err
	}
	sealedKey := s.android.sealer.Seal(sealedFor(pr.ID, app.App), ks.P12)
	sealedPassword := s.android.sealer.Seal(sealedFor(pr.ID, app.App), []byte(ks.Password))
	app, set, err := s.android.store.SetAndroidKeystore(ctx, pr.ID, app.App, sealedKey, sealedPassword, ks.SHA256)
	if err != nil {
		return app, err
	}
	if set {
		s.log.Info("android upload key made", "project", pr.ID, "app", app.App, "sha256", ks.SHA256)
	}
	return app, nil
}

// androidProblem is a build refused for a reason its owner reads: what
// the Android service refused (busy while it builds another app), or a file
// cut off on its way.
type androidProblem struct {
	status  int
	code    string
	message string
}

func (p *androidProblem) Error() string { return p.message }

// busy says the service builds another app just now.
func (p *androidProblem) busy() bool { return p.code == "busy" }

// androidProblemOf is err as its owner reads it where the Android service
// refused (its build log logged, never answered), else err.
func (s *Server) androidProblemOf(pr store.Project, what string, err error) error {
	var e *android.Error
	if !errors.As(err, &e) {
		return err
	}
	s.log.Warn("the Android service refused", "project", pr.ID, "status", e.Status, "code", e.Code,
		"message", e.Message, "log", e.Log)
	if e.Busy() {
		return &androidProblem{status: http.StatusServiceUnavailable, code: "busy",
			message: "RAK is making another Android app just now: try again in a minute."}
	}
	why := strings.TrimSuffix(strings.TrimSpace(e.Message), ".")
	if r := []rune(why); len(r) > 300 {
		why = string(r[:300])
	}
	if e.Status == 0 || why == "" {
		why = "RAK's Android service did not answer in time; try again in a minute"
	}
	return &androidProblem{status: http.StatusBadGateway, code: "build_failed", message: what + ": " + why + "."}
}

// androidFailed answers a build that failed: 503 busy while the service
// builds another app, 502 build_failed with what it said, else 500.
func (s *Server) androidFailed(w http.ResponseWriter, err error) {
	var p *androidProblem
	if !errors.As(err, &p) {
		s.failed(w, "a project's Android app could not be made", err)
		return
	}
	if p.busy() {
		w.Header().Set("Retry-After", "60")
	}
	writeError(w, p.status, p.code, p.message)
}

// writeAssetLinks writes the site's assetlinks.json to its repository, and
// keeps the commit: a file that says the same already is not committed
// again. It names every Android app of the project with fingerprints (every
// address of the project serves the same frontend, so the one file is each
// app's site's), app as it is now; of a project of one Android app, the
// app's package and fingerprints alone.
func (s *Server) writeAssetLinks(ctx context.Context, pr store.Project, app store.AndroidApp) (store.AndroidApp, error) {
	gh := s.android.cfg.GitHub
	switch {
	case gh == nil:
		return app, errors.New("RAK's GitHub App is not configured")
	case pr.RepoFullName == "":
		return app, errors.New("the project has no repository")
	case len(app.Fingerprints()) == 0:
		return app, nil
	}
	apps, err := s.assetLinksApps(ctx, pr, app)
	if err != nil {
		return app, err
	}
	named := make([]android.AssetLinksApp, len(apps))
	kept := true
	for i, a := range apps {
		named[i] = android.AssetLinksApp{PackageID: a.PackageID, Fingerprints: a.Fingerprints()}
		kept = kept && a.AssetLinksSHA != ""
	}
	want := android.AssetLinksOf(named)
	branch := s.android.cfg.Branch
	if have, err := gh.File(ctx, pr.RepoFullName, branch, android.AssetLinksPath); err == nil && bytes.Equal(have, want) && kept {
		return app, nil
	}
	// PutFiles leaves a file that says the same, and answers the branch's
	// head then.
	sha, err := gh.PutFiles(ctx, pr.RepoFullName, branch, map[string][]byte{android.AssetLinksPath: want}, assetLinksCommit)
	if err != nil {
		return app, fmt.Errorf("commit %s: %w", android.AssetLinksPath, err)
	}
	for _, a := range apps {
		ok, err := s.android.store.SetAndroidAssetLinks(ctx, pr.ID, a.App, sha, a.AssetLinksKey())
		switch {
		case err != nil && a.App == app.App:
			return app, err
		case err != nil:
			// Another app's: its card says so until its next download.
			s.log.Warn("an Android app's assetlinks.json commit could not be kept", "project", pr.ID, "app", a.App, "error", err.Error())
		case ok && a.App == app.App:
			app.AssetLinksSHA = sha
			s.log.Info("android assetlinks.json written", "project", pr.ID, "app", app.App, "commit", sha, "package", app.PackageID,
				"apps", len(apps))
		}
	}
	return app, nil
}

// assetLinksApps are the project's Android apps its assetlinks.json names:
// each with fingerprints, app as given in place of its kept self; the main
// app's first, then its others in the project's order, then any the project
// no longer has an app of, by name.
func (s *Server) assetLinksApps(ctx context.Context, pr store.Project, app store.AndroidApp) ([]store.AndroidApp, error) {
	all, err := s.android.store.AndroidAppsOf(ctx, pr.ID)
	if err != nil {
		return nil, err
	}
	rank := map[string]int{"": 0}
	for i, a := range pr.Apps {
		rank[a.Name] = i + 1
	}
	var out []store.AndroidApp
	given := false
	for _, a := range all {
		if a.App == app.App {
			a, given = app, true
		}
		if len(a.Fingerprints()) > 0 {
			out = append(out, a)
		}
	}
	if !given {
		out = append(out, app)
	}
	sort.SliceStable(out, func(i, j int) bool {
		ri, iKnown := rank[out[i].App]
		rj, jKnown := rank[out[j].App]
		switch {
		case iKnown && jKnown:
			return ri < rj
		case iKnown != jKnown:
			return iKnown
		}
		return out[i].App < out[j].App
	})
	return out, nil
}

// androidColors are the theme and splash colours of the project's app (""
// its main app): its own manifest's (each app's colour is its logo's, which
// the icon is drawn on), else its palette's (the one its spec was built
// in), else a neutral pair.
func (s *Server) androidColors(ctx context.Context, pr store.Project, app string, base *url.URL) (theme, background string) {
	var m android.Manifest
	if base != nil {
		m, _ = s.android.appManifest(ctx, base, app)
	}
	theme, okTheme := android.Color(m.ThemeColor)
	background, okBackground := android.Color(m.BackgroundColor)
	if !okTheme || !okBackground {
		if spec, err := s.store.LatestSpec(ctx, pr.ID); err == nil && spec.Palette != nil {
			if !okTheme {
				theme, okTheme = android.Color(spec.Palette.Colors.Primary)
			}
			if !okBackground {
				background, okBackground = android.Color(spec.Palette.Colors.Background)
			}
		}
	}
	if !okTheme {
		theme = android.NeutralTheme
	}
	if !okBackground {
		background = android.NeutralBackground
	}
	return theme, background
}

// fetch is a file of the live app at base, at most max bytes: a 200's alone.
func (k *androidKit) fetch(ctx context.Context, base *url.URL, path string, max int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, androidFetchTimeout)
	defer cancel()
	u := url.URL{Scheme: base.Scheme, Host: base.Host, Path: path}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "rak-android")
	resp, err := k.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, &answeredError{url: u.String(), status: resp.StatusCode}
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > max {
		return nil, fmt.Errorf("%s is larger than %d bytes", u.String(), max)
	}
	return raw, nil
}

// answeredError is a live app's answer to a file it does not serve as asked.
type answeredError struct {
	url    string
	status int
}

func (e *answeredError) Error() string { return fmt.Sprintf("%s answered %d", e.url, e.status) }

// appManifest is the manifest of the project's app ("" its main app) live
// at base, as last read: its own (android.AppManifestServed, which every
// address serves), else, for the main app, the site's own
// /manifest.webmanifest; ok false where it has none. Another app never
// takes the site's own, which is the main app's wherever the server does
// not serve each address its own.
func (k *androidKit) appManifest(ctx context.Context, base *url.URL, app string) (android.Manifest, bool) {
	if m, ok := k.manifest(ctx, base, android.AppManifestServed(app)); ok || app != "" {
		return m, ok
	}
	return k.manifest(ctx, base, android.ManifestServed)
}

// manifest is the live app's manifest at path, as last read (once a minute
// at most); ok false where it has none.
func (k *androidKit) manifest(ctx context.Context, base *url.URL, path string) (android.Manifest, bool) {
	key := base.String() + path
	now := k.now()
	k.mu.Lock()
	read, ok := k.manifests[key]
	k.mu.Unlock()
	if ok && now.Sub(read.at) < manifestRecheck {
		return read.m, read.ok
	}
	var m android.Manifest
	found := false
	if raw, err := k.fetch(ctx, base, path, maxManifest); err == nil {
		m, found = android.ParseManifest(raw)
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	k.forgetOld(now)
	k.manifests[key] = manifestRead{m: m, ok: found, at: now}
	return m, found
}

// liveIcon is the logo the Android app of the project's app ("" its main
// app) live at base is made from, read now: its own (android.AppIconServed,
// which every address serves), else, for the main app alone, the site's
// favicon.svg; "" where it has none that is an SVG the service takes, which
// draws the app's first letter in its place. Another app never takes the
// site's favicon, the main app's wherever the server does not serve each
// address its own: two apps never get one icon. known is false where the
// live app could not be asked at all.
func (k *androidKit) liveIcon(ctx context.Context, base *url.URL, app string) (svg string, known bool) {
	if base == nil {
		return "", false
	}
	paths := []string{android.AppIconServed(app)}
	if app == "" {
		paths = append(paths, android.IconServed)
	}
	known = true
	for _, p := range paths {
		raw, err := k.fetch(ctx, base, p, android.MaxIcon)
		if err == nil && android.IsSVG(raw) {
			return string(raw), true
		}
		var answered *answeredError
		if err != nil && !errors.As(err, &answered) {
			known = false
		}
	}
	return "", known
}

// iconNow is the fingerprint of the icon the Android app of the project's
// app would be made from now (liveIcon), as last read (once a minute at
// most); "" where the live app could not be asked.
func (k *androidKit) iconNow(ctx context.Context, base *url.URL, app string) string {
	key := base.String() + " " + app
	now := k.now()
	k.mu.Lock()
	read, ok := k.icons[key]
	k.mu.Unlock()
	if ok && now.Sub(read.at) < manifestRecheck {
		if !read.known {
			return ""
		}
		return read.fingerprint
	}
	svg, known := k.liveIcon(ctx, base, app)
	k.mu.Lock()
	defer k.mu.Unlock()
	k.forgetOld(now)
	k.icons[key] = iconRead{fingerprint: android.IconFingerprint(svg), known: known, at: now}
	if !known {
		return ""
	}
	return android.IconFingerprint(svg)
}

// servesAssetLinks says the live app at base serves an assetlinks.json that
// names the app's package with every fingerprint RAK has, as last read
// (every servedRecheck at most).
func (k *androidKit) servesAssetLinks(ctx context.Context, base *url.URL, app store.AndroidApp) bool {
	fps := app.Fingerprints()
	if len(fps) == 0 {
		return false
	}
	key := base.String() + " " + app.AssetLinksKey()
	now := k.now()
	k.mu.Lock()
	read, ok := k.served[key]
	k.mu.Unlock()
	if ok && now.Sub(read.at) < servedRecheck {
		return read.live
	}
	live := false
	if raw, err := k.fetch(ctx, base, android.AssetLinksServed, maxAssetLinks); err == nil {
		live = android.AssetLinksName(raw, app.PackageID, fps)
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	k.forgetOld(now)
	k.served[key] = servedRead{live: live, at: now}
	return live
}

// forgetOld forgets what was read long ago, once the reads kept are many;
// k.mu is held.
func (k *androidKit) forgetOld(now time.Time) {
	if len(k.manifests) > 1000 {
		for key, r := range k.manifests {
			if now.Sub(r.at) >= manifestRecheck {
				delete(k.manifests, key)
			}
		}
	}
	if len(k.icons) > 1000 {
		for key, r := range k.icons {
			if now.Sub(r.at) >= manifestRecheck {
				delete(k.icons, key)
			}
		}
	}
	if len(k.served) > 1000 {
		for key, r := range k.served {
			if now.Sub(r.at) >= servedRecheck {
				delete(k.served, key)
			}
		}
	}
}

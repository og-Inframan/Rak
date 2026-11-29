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

func newAndroidKit(cfg AndroidConfig, st store.Store, now func() time.Time) *androidKit {
	k := &androidKit{cfg: cfg, now: now, manifests: map[string]manifestRead{}, served: map[string]servedRead{},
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
	m.Handle("GET /api/projects/{id}/android", user(s.ownProject(s.handleGetAndroid)))
	m.Handle("PUT /api/projects/{id}/android", user(s.ownProject(s.handlePutAndroid)))
	m.Handle("POST /api/projects/{id}/android/version", user(s.ownProject(s.handleAndroidVersion)))
	m.Handle("POST /api/projects/{id}/android/build", user(s.ownProject(s.handleAndroidBuild)))
	m.Handle("POST /api/projects/{id}/android/builds", user(s.ownProject(s.handleAndroidBuildStart)))
	m.Handle("GET /api/projects/{id}/android/builds/{build}/file", user(s.ownProject(s.handleAndroidBuildFile)))
}

// androidView is the card: GET's answer, and every change's.
type androidView struct {
	Available bool `json:"available"`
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
	// under way, the file of one ready, or why one failed.
	Builds []androidBuildView `json:"builds"`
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

// liveBase is the project's live app's origin, and its host as the build
// is given it; nil and "" for an app not live.
func liveBase(pr store.Project) (*url.URL, string) {
	if pr.LiveURL == "" {
		return nil, ""
	}
	u, err := url.Parse(pr.LiveURL)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, ""
	}
	return &url.URL{Scheme: u.Scheme, Host: u.Host}, u.Host
}

// androidReason is why the project's Android app cannot be made now, ""
// where it can: an app not live has no card at all, one where RAK makes none
// says so, and one on a plan without it says what has it.
func (s *Server) androidReason(ctx context.Context, pr store.Project) (string, error) {
	if base, _ := liveBase(pr); base == nil || (pr.Status != store.ProjectLive && pr.Status != store.ProjectChanging) {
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

// refuseAndroid answers why the project's Android app cannot be made or
// changed now, and says whether it did.
func (s *Server) refuseAndroid(ctx context.Context, w http.ResponseWriter, pr store.Project) bool {
	reason, err := s.androidReason(ctx, pr)
	if err != nil {
		s.failed(w, "the customer's plan could not be read", err)
		return true
	}
	switch reason {
	case "":
		return false
	case androidNotLive:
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
	pr := projectOf(r)
	reason, err := s.androidReason(ctx, pr)
	if err != nil {
		s.failed(w, "the customer's plan could not be read", err)
		return
	}
	app, saved, err := s.androidAppOf(ctx, pr)
	if err != nil {
		s.failed(w, "a project's Android app could not be read", err)
		return
	}
	if !saved {
		// What a first download would keep; the live app is asked only where
		// one can be made.
		base, _ := liveBase(pr)
		if reason != "" {
			base = nil
		}
		app = s.androidDefaults(ctx, pr, base)
	}
	writeJSON(w, http.StatusOK, map[string]any{"android": s.androidAnswer(ctx, pr, reason, app, "")})
}

// androidAnswer is the card of the project's app.
func (s *Server) androidAnswer(ctx context.Context, pr store.Project, reason string, app store.AndroidApp, assetErr string) androidView {
	base, host := liveBase(pr)
	v := androidView{
		Available: reason == "", Reason: reason,
		PackageID: app.PackageID, AppName: app.AppName, LauncherName: app.LauncherName,
		VersionCode: app.VersionCode, VersionName: app.VersionName, Host: host, Locked: app.Locked(),
		UploadSHA256: app.UploadSHA256, PlaySHA256: app.PlaySHA256,
		AssetLinks: assetLinksView{State: "none", Error: assetErr},
		Builds:     []androidBuildView{},
	}
	if reason == "" {
		v.Builds = s.androidBuildsOf(ctx, pr)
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

// androidAppOf is the project's Android app as kept; saved false where none
// is.
func (s *Server) androidAppOf(ctx context.Context, pr store.Project) (store.AndroidApp, bool, error) {
	if s.android.store == nil {
		return store.AndroidApp{}, false, nil
	}
	app, err := s.android.store.AndroidApp(ctx, pr.ID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return store.AndroidApp{}, false, nil
	case err != nil:
		return store.AndroidApp{}, false, err
	}
	return app, true, nil
}

// androidDefaults is the project's Android app before anything is kept: its
// package from its slug, and its names from the live app's manifest at base
// (nil reads none), else the project's name.
func (s *Server) androidDefaults(ctx context.Context, pr store.Project, base *url.URL) store.AndroidApp {
	a := store.AndroidApp{
		ProjectID: pr.ID, PackageID: android.DefaultPackage(pr.Slug),
		AppName: android.Name(pr.Name, android.MaxAppName), LauncherName: android.Name(pr.Name, android.MaxLauncherName),
		VersionCode: 1, VersionName: android.FirstVersionName,
	}
	if base != nil {
		if m, ok := s.android.manifest(ctx, base); ok {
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
	return a
}

// androidAppMade is the project's Android app, kept now with its defaults
// where none is: a default package another project's app has is given a
// number after it.
func (s *Server) androidAppMade(ctx context.Context, pr store.Project) (store.AndroidApp, error) {
	app, saved, err := s.androidAppOf(ctx, pr)
	if err != nil || saved {
		return app, err
	}
	base, _ := liveBase(pr)
	d := s.androidDefaults(ctx, pr, base)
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
	pr := projectOf(r)
	var body struct {
		PackageID    *string `json:"package_id"`
		AppName      *string `json:"app_name"`
		LauncherName *string `json:"launcher_name"`
		PlaySHA256   *string `json:"play_sha256"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if s.refuseAndroid(ctx, w, pr) {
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
	if _, err := s.androidAppMade(ctx, pr); err != nil {
		s.failed(w, "a project's Android app could not be kept", err)
		return
	}
	app, err := s.android.store.UpdateAndroidApp(ctx, pr.ID, e)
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
			s.log.Warn("an Android app's assetlinks.json could not be written", "project", pr.ID, "error", err.Error())
			assetErr = "RAK could not write your site's assetlinks.json just now: it tries again at the next download."
		}
	}
	s.log.Info("android app saved", "project", pr.ID, "package", app.PackageID)
	writeJSON(w, http.StatusOK, map[string]any{"android": s.androidAnswer(ctx, pr, "", app, assetErr)})
}

func (s *Server) handleAndroidVersion(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	pr := projectOf(r)
	if s.refuseAndroid(ctx, w, pr) {
		return
	}
	if _, err := s.androidAppMade(ctx, pr); err != nil {
		s.failed(w, "a project's Android app could not be kept", err)
		return
	}
	var limit error
	app, err := s.android.store.BumpAndroidVersion(ctx, pr.ID, func(code int, name string) (int, string, error) {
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
	s.log.Info("android version raised", "project", pr.ID, "version_code", app.VersionCode, "version_name", app.VersionName)
	writeJSON(w, http.StatusOK, map[string]any{"android": s.androidAnswer(ctx, pr, "", app, "")})
}

// versionFileRe is what of a version's name may be in a file's name.
var versionFileRe = regexp.MustCompile(`[^0-9A-Za-z._-]+`)

// handleAndroidBuild is the download of before builds were kept
// (android_builds.go): the file packaged now and answered whole by this
// request. A page that goes away while it builds loses it: the card starts
// a kept build instead.
func (s *Server) handleAndroidBuild(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	pr := projectOf(r)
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
	if s.refuseAndroid(ctx, w, pr) {
		return
	}
	started := s.cfg.Now()
	out, err := s.packageAndroid(ctx, pr, body.Kind)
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
		s.log.Warn("an Android app's file was cut off", "project", pr.ID, "kind", body.Kind, "error", err.Error())
		return
	}
	u, _ := auth.UserFrom(ctx)
	s.log.Info("android app built", "project", pr.ID, "user", u.ID, "kind", body.Kind, "package", out.app.PackageID,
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

// packageAndroid builds the project's Android app of kind and reads its
// file whole. The first build makes the app's upload key; every one fixes
// the package and writes the site's assetlinks.json where it says
// otherwise. A refusal its owner reads is an *androidProblem.
func (s *Server) packageAndroid(ctx context.Context, pr store.Project, kind android.Kind) (androidOutput, error) {
	app, err := s.androidAppMade(ctx, pr)
	if err != nil {
		return androidOutput{}, fmt.Errorf("a project's Android app could not be kept: %w", err)
	}
	if app.Keystore == nil {
		if app, err = s.makeUploadKey(ctx, pr, app); err != nil {
			return androidOutput{}, s.androidProblemOf(pr, "The app's signing key could not be made", err)
		}
	}
	p12, err := s.android.sealer.Open(pr.ID, app.Keystore)
	if err != nil {
		return androidOutput{}, fmt.Errorf("a project's Android upload key does not open: %w", err)
	}
	password, err := s.android.sealer.Open(pr.ID, app.KeystorePassword)
	if err != nil {
		return androidOutput{}, fmt.Errorf("a project's Android upload key's password does not open: %w", err)
	}
	base, host := liveBase(pr)
	theme, background := s.androidColors(ctx, pr, base)
	req := android.BuildRequest{
		Kind: kind, PackageID: app.PackageID, AppName: app.AppName, LauncherName: app.LauncherName,
		Host: host, StartPath: "/", ThemeColor: theme, BackgroundColor: background,
		IconSVG:     s.android.icon(ctx, base),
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
			"said", got, "kept", app.UploadSHA256)
	}
	if app, err = s.android.store.LockAndroidPackage(ctx, pr.ID, s.cfg.Now()); err != nil {
		return androidOutput{}, fmt.Errorf("a project's Android package could not be fixed: %w", err)
	}
	if app, err = s.writeAssetLinks(ctx, pr, app); err != nil {
		// The file is good: the site says it is its app at the next
		// download, or when Play's fingerprint is pasted.
		s.log.Warn("an Android app's assetlinks.json could not be written", "project", pr.ID, "error", err.Error())
	}
	name := fmt.Sprintf("%s-%s.%s", pr.Slug, versionFileRe.ReplaceAllString(app.VersionName, "-"), kind)
	return androidOutput{file: store.AndroidFile{Name: name, ContentType: file.ContentType, Data: data}, app: app}, nil
}

// makeUploadKey asks the service for the app's upload key and keeps it
// sealed, where none was kept meanwhile; the app with the key it has.
func (s *Server) makeUploadKey(ctx context.Context, pr store.Project, app store.AndroidApp) (store.AndroidApp, error) {
	ks, err := s.android.cfg.Service.Keystore(ctx, app.LauncherName)
	if err != nil {
		return app, err
	}
	sealedKey := s.android.sealer.Seal(pr.ID, ks.P12)
	sealedPassword := s.android.sealer.Seal(pr.ID, []byte(ks.Password))
	app, set, err := s.android.store.SetAndroidKeystore(ctx, pr.ID, sealedKey, sealedPassword, ks.SHA256)
	if err != nil {
		return app, err
	}
	if set {
		s.log.Info("android upload key made", "project", pr.ID, "sha256", ks.SHA256)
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

// writeAssetLinks writes the site's assetlinks.json for the app's package
// and fingerprints to its repository, and keeps the commit: a file that
// says the same already is not committed again.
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
	want := android.AssetLinks(app.PackageID, app.Fingerprints())
	branch := s.android.cfg.Branch
	if have, err := gh.File(ctx, pr.RepoFullName, branch, android.AssetLinksPath); err == nil && bytes.Equal(have, want) && app.AssetLinksSHA != "" {
		return app, nil
	}
	// PutFiles leaves a file that says the same, and answers the branch's
	// head then.
	sha, err := gh.PutFiles(ctx, pr.RepoFullName, branch, map[string][]byte{android.AssetLinksPath: want}, assetLinksCommit)
	if err != nil {
		return app, fmt.Errorf("commit %s: %w", android.AssetLinksPath, err)
	}
	kept, err := s.android.store.SetAndroidAssetLinks(ctx, pr.ID, sha, app.AssetLinksKey())
	if err != nil {
		return app, err
	}
	if kept {
		app.AssetLinksSHA = sha
		s.log.Info("android assetlinks.json written", "project", pr.ID, "commit", sha, "package", app.PackageID)
	}
	return app, nil
}

// androidColors are the app's theme and splash colours: its manifest's,
// else its palette's (the one its spec was built in), else a neutral pair.
func (s *Server) androidColors(ctx context.Context, pr store.Project, base *url.URL) (theme, background string) {
	var m android.Manifest
	if base != nil {
		m, _ = s.android.manifest(ctx, base)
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
		return nil, fmt.Errorf("%s answered %d", u.String(), resp.StatusCode)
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

// manifest is the live app's manifest.webmanifest, as last read (once a
// minute at most); ok false where it has none.
func (k *androidKit) manifest(ctx context.Context, base *url.URL) (android.Manifest, bool) {
	key := base.String()
	now := k.now()
	k.mu.Lock()
	read, ok := k.manifests[key]
	k.mu.Unlock()
	if ok && now.Sub(read.at) < manifestRecheck {
		return read.m, read.ok
	}
	var m android.Manifest
	found := false
	if raw, err := k.fetch(ctx, base, android.ManifestServed, maxManifest); err == nil {
		m, found = android.ParseManifest(raw)
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	k.forgetOld(now)
	k.manifests[key] = manifestRead{m: m, ok: found, at: now}
	return m, found
}

// icon is the live app's favicon.svg, read now; "" where it has none that
// is an SVG the service takes.
func (k *androidKit) icon(ctx context.Context, base *url.URL) string {
	if base == nil {
		return ""
	}
	raw, err := k.fetch(ctx, base, android.IconServed, android.MaxIcon)
	if err != nil || !android.IsSVG(raw) {
		return ""
	}
	return string(raw)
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
	if len(k.served) > 1000 {
		for key, r := range k.served {
			if now.Sub(r.at) >= servedRecheck {
				delete(k.served, key)
			}
		}
	}
}

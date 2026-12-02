package web

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/android"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// A project of several apps (docs/plans/several-apps.md) has an Android app
// of each that is live at its address: the card and every route take
// ?app=<name>, each app's Android app has its own package, names, key,
// version and builds, and the site's assetlinks.json names every one.

var (
	partnerApp = store.App{Name: "partner", Title: "Partner app", For: "Shopkeepers list their stock and riders take orders."}
	staffApp   = store.App{Name: "staff", Title: "Staff app", For: "The shop's staff run orders and refunds."}
)

// liveProjectWithApps is a live project of c's with apps besides its main
// one, as a spec accepted gives them; each with a URL is live there.
func (r *androidRig) liveProjectWithApps(c *customer, name string, apps ...store.App) store.Project {
	r.t.Helper()
	ctx := context.Background()
	pr := r.liveProject(c, name)
	spec := must(r.pg.ProposeSpec(ctx, pr.ID, store.SpecWebApp, name, "s", "m", nil))
	given := make([]store.App, len(apps))
	urls := map[string]string{}
	for i, a := range apps {
		given[i] = a
		given[i].URL = ""
		if a.URL != "" {
			urls[a.Name] = a.URL
		}
	}
	must(r.pg.SetSpecApps(ctx, spec.ID, given))
	must(r.pg.AcceptSpec(ctx, spec.ID))
	return must(r.pg.SetProjectAppURLs(ctx, pr.ID, urls))
}

// appCard is the card of the project's app (its main app's for "").
func (c *customer) appCard(projectID, app string) androidView {
	c.rig.t.Helper()
	var out androidAnswerJSON
	if status := c.do("GET", "/api/projects/"+projectID+"/android"+appQuery(app), nil, &out); status != 200 {
		c.rig.t.Fatalf("the card of %q answered %d", app, status)
	}
	return out.Android
}

func appQuery(app string) string {
	if app == "" {
		return ""
	}
	return "?app=" + app
}

// partnerLive is the partner app's address: a live app of its own, its own
// manifest (.rak/icons.sh's, under /icons/partner/) saying colours of its
// own, and the site's own manifest the main app's, as one build serves at
// every address.
func partnerLive(t *testing.T) *liveApp {
	t.Helper()
	l := newLiveApp(t)
	l.set(android.AppManifestServed("partner"), `{"name": "Not the partner app's name", "short_name": "Nope", "theme_color": "#112233", "background_color": "#445566"}`)
	return l
}

func TestAnAppsAndroidCardHasItsOwnDefaults(t *testing.T) {
	r := newAndroidRig(t, plans.Pro)
	c := r.customer("rosa@example.com")
	partner := partnerLive(t)
	p := partnerApp
	p.URL = partner.srv.URL
	pr := r.liveProjectWithApps(c, "Apni Dukaan", p, staffApp)
	mainPkg := android.DefaultPackage(pr.Slug)
	partnerHost := strings.TrimPrefix(partner.srv.URL, "https://")

	// Every card lists the apps to pick from, the main app first.
	choices := []androidAppChoice{
		{Name: "", Title: "Apni Dukaan", URL: r.live.srv.URL},
		{Name: "partner", Title: "Partner app", URL: partner.srv.URL},
		{Name: "staff", Title: "Staff app", URL: ""},
	}
	main := c.appCard(pr.ID, "")
	if main.App != "" || !main.Available || main.PackageID != mainPkg || fmt.Sprint(main.Apps) != fmt.Sprint(choices) {
		t.Fatalf("the main app's card: %+v", main)
	}
	v := c.appCard(pr.ID, "partner")
	if v.App != "partner" || !v.Available || v.Reason != "" || fmt.Sprint(v.Apps) != fmt.Sprint(choices) {
		t.Fatalf("the partner app's card: %+v", v)
	}
	// Its package is the main app's with its name after it, its names the
	// project's with its title (not its address's manifest's, which every
	// address serves alike), and its host its own address's.
	if v.PackageID != mainPkg+".partner" || v.AppName != "Apni Dukaan Partner app" || v.LauncherName != "Partner app" ||
		v.Host != partnerHost || v.AssetLinks.URL != partner.srv.URL+"/.well-known/assetlinks.json" || v.VersionName != "1.0.0" || v.Locked {
		t.Fatalf("the partner app's defaults: %+v", v)
	}
	if _, err := r.pg.AndroidApp(context.Background(), pr.ID, "partner"); err == nil {
		t.Fatal("a GET kept the partner app's Android app")
	}

	// The main app's package saved, the partner app's follows it until its
	// own is kept.
	var out androidAnswerJSON
	if status := c.do("PUT", "/api/projects/"+pr.ID+"/android", map[string]string{"package_id": "in.apnidukaan.app"}, &out); status != 200 || out.Android.App != "" {
		t.Fatalf("the main app's package: %d %+v", status, out.Android)
	}
	if v := c.appCard(pr.ID, "partner"); v.PackageID != "in.apnidukaan.app.partner" {
		t.Fatalf("after the main app's package: %s", v.PackageID)
	}
	if status := c.do("PUT", "/api/projects/"+pr.ID+"/android?app=partner", map[string]string{"launcher_name": "Dukaan Partner"}, &out); status != 200 ||
		out.Android.App != "partner" || out.Android.LauncherName != "Dukaan Partner" || out.Android.PackageID != "in.apnidukaan.app.partner" {
		t.Fatalf("the partner app's saved: %d %+v", status, out.Android)
	}
	// Each its own version.
	if status := c.do("POST", "/api/projects/"+pr.ID+"/android/version?app=partner", nil, &out); status != 200 || out.Android.VersionName != "1.0.1" {
		t.Fatalf("the partner app's version: %d %+v", status, out.Android)
	}
	if v := c.appCard(pr.ID, ""); v.VersionName != "1.0.0" || v.LauncherName != "Apni Dukaan" {
		t.Fatalf("the main app's after the partner app's: %+v", v)
	}
	// Taken by another of the project's apps, a package is refused.
	if status, code := c.refused("PUT", "/api/projects/"+pr.ID+"/android?app=partner", map[string]string{"package_id": "in.apnidukaan.app"}); status != 409 || code != "package_taken" {
		t.Fatalf("the main app's package for the partner app: %d %s", status, code)
	}

	// An app with no address yet has no Android app yet.
	staff := c.appCard(pr.ID, "staff")
	if staff.App != "staff" || staff.Available || staff.Reason != androidNotLive || staff.Host != "" || staff.AssetLinks.URL != "" {
		t.Fatalf("the staff app's card: %+v", staff)
	}
	var e apiError
	if status := c.do("POST", "/api/projects/"+pr.ID+"/android/builds?app=staff", map[string]string{"kind": "apk"}, &e); status != 409 ||
		e.Code != androidNotLive || !strings.Contains(e.Error, "Staff app is not live at its address yet") {
		t.Fatalf("the staff app's build: %d %+v", status, e)
	}

	// An app the project does not have is not there, on every route.
	for _, route := range []struct{ method, path string }{
		{"GET", "/android?app=ghost"},
		{"GET", "/android?app=main"},
		{"PUT", "/android?app=ghost"},
		{"POST", "/android/version?app=ghost"},
		{"POST", "/android/build?app=ghost"},
		{"POST", "/android/builds?app=ghost"},
		{"GET", "/android/builds/00000000-0000-0000-0000-000000000000/file?app=ghost"},
	} {
		var e apiError
		status := c.do(route.method, "/api/projects/"+pr.ID+route.path, map[string]string{"kind": "apk"}, &e)
		if status != 404 || e.Code != "not_found" || e.Error != "This project has no app of that name." {
			t.Errorf("%s %s: %d %+v", route.method, route.path, status, e)
		}
	}
	// Another customer's project is not there, whatever its apps.
	eve := r.customer("eve@example.com")
	if status, code := eve.refused("GET", "/api/projects/"+pr.ID+"/android?app=partner", nil); status != 404 || code != "not_found" {
		t.Fatalf("another's app's card: %d %s", status, code)
	}
	if k, b := r.svc.counts(); k != 0 || b != 0 {
		t.Fatalf("the service was asked %d keystores and %d builds", k, b)
	}
}

func TestAnAppsAndroidAppIsBuiltOnItsOwnAndTheSiteNamesEvery(t *testing.T) {
	r := newAndroidRig(t, plans.GoLive)
	c := r.customer("rosa@example.com")
	partner := partnerLive(t)
	p := partnerApp
	p.URL = partner.srv.URL
	pr := r.liveProjectWithApps(c, "Apni Dukaan", p)
	ctx := context.Background()
	mainPkg := android.DefaultPackage(pr.Slug)
	partnerPkg := mainPkg + ".partner"
	partnerHost := strings.TrimPrefix(partner.srv.URL, "https://")

	release := r.svc.hold()
	var out androidStartJSON
	status := c.do("POST", "/api/projects/"+pr.ID+"/android/builds?app=partner", map[string]string{"kind": "apk"}, &out)
	if status != 202 || !out.Started || out.Build.App != "partner" || out.Android.App != "partner" {
		t.Fatalf("the partner app's build: %d %+v", status, out)
	}
	// One at a time in the project: while the partner app's builds, the
	// main app's card says so, and its ask is the partner app's build.
	main := c.appCard(pr.ID, "")
	if len(main.Builds) != 0 || main.OtherBuild == nil || main.OtherBuild.ID != out.Build.ID || main.OtherBuild.App != "partner" ||
		main.OtherBuild.Status != "building" {
		t.Fatalf("the main app's card while the partner app's builds: %+v", main)
	}
	if v := c.appCard(pr.ID, "partner"); v.OtherBuild != nil || len(v.Builds) != 1 || v.Builds[0].ID != out.Build.ID {
		t.Fatalf("the partner app's card while it builds: %+v", v)
	}
	var again androidStartJSON
	if status := c.do("POST", "/api/projects/"+pr.ID+"/android/builds", map[string]string{"kind": "aab"}, &again); status != 200 ||
		again.Started || again.Build.ID != out.Build.ID || again.Build.App != "partner" || again.Android.OtherBuild == nil {
		t.Fatalf("the main app's ask while the partner app's builds: %d %+v", status, again)
	}
	release()
	r.waitJobs()

	// The partner app is built from its own address, with its own package,
	// names and key.
	sent := r.svc.lastBuild(t)
	for k, want := range map[string]any{
		"kind": "apk", "package_id": partnerPkg, "app_name": "Apni Dukaan Partner app", "launcher_name": "Partner app",
		"host": partnerHost, "theme_color": "#112233", "background_color": "#445566",
	} {
		if sent[k] != want {
			t.Errorf("the partner build's %s is %v, not %v", k, sent[k], want)
		}
	}
	v := c.appCard(pr.ID, "partner")
	b, ok := buildOf(v, "apk")
	if !ok || b.Status != "ready" || b.App != "partner" || b.Filename != pr.Slug+"-partner-1.0.0.apk" ||
		b.DownloadURL != "/api/projects/"+pr.ID+"/android/builds/"+b.ID+"/file?app=partner" {
		t.Fatalf("the partner app's build ready: %+v", b)
	}
	if !v.Locked || v.UploadSHA256 != fingerprintOf(1) || v.AssetLinks.State != "committed" {
		t.Fatalf("the partner app's card after: %+v", v)
	}
	if main := c.appCard(pr.ID, ""); main.Locked || len(main.Builds) != 0 || main.OtherBuild != nil || main.UploadSHA256 != "" {
		t.Fatalf("the main app's card after the partner app's build: %+v", main)
	}
	resp := c.request("GET", b.DownloadURL, nil, false)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || string(body) != "APK of "+partnerPkg+" signed with P12-1" ||
		resp.Header.Get("Content-Disposition") != `attachment; filename="`+pr.Slug+`-partner-1.0.0.apk"` {
		t.Fatalf("the partner app's file: %d %q", resp.StatusCode, body)
	}
	// Its file is its own app's alone.
	if resp := c.request("GET", "/api/projects/"+pr.ID+"/android/builds/"+b.ID+"/file", nil, false); resp.StatusCode != 404 {
		resp.Body.Close()
		t.Fatalf("the partner app's file as the main app's: %d", resp.StatusCode)
	}
	// Its key is sealed for its app alone.
	kept, err := r.pg.AndroidApp(ctx, pr.ID, "partner")
	if err != nil {
		t.Fatal(err)
	}
	sealer, _ := android.NewSealer(androidSecret)
	if key, err := sealer.Open(pr.ID+"/partner", kept.Keystore); err != nil || string(key) != "P12-1" {
		t.Fatalf("the partner app's key opens to %q %v", key, err)
	}
	if _, err := sealer.Open(pr.ID, kept.Keystore); err == nil {
		t.Fatal("the partner app's key opens as the main app's")
	}
	// The site's file names the partner app alone: the main app has no key.
	file := must(r.gh.File(ctx, pr.RepoFullName, "main", android.AssetLinksPath))
	if string(file) != string(android.AssetLinks(partnerPkg, []string{fingerprintOf(1)})) {
		t.Fatalf("the file after the partner app's build:\n%s", file)
	}

	// The main app's first build makes its own key, and the file then names
	// both, the main app first.
	if resp, body := c.download(pr.ID, "aab"); resp.StatusCode != 200 || body != "AAB of "+mainPkg+" signed with P12-2" {
		t.Fatalf("the main app's: %d %s", resp.StatusCode, body)
	}
	if sent := r.svc.lastBuild(t); sent["host"] != strings.TrimPrefix(r.live.srv.URL, "https://") || sent["app_name"] != "Apni Dukaan · Sidhpura" {
		t.Fatalf("the main app's build: %v", sent)
	}
	both := android.AssetLinksOf([]android.AssetLinksApp{
		{PackageID: mainPkg, Fingerprints: []string{fingerprintOf(2)}},
		{PackageID: partnerPkg, Fingerprints: []string{fingerprintOf(1)}},
	})
	file = must(r.gh.File(ctx, pr.RepoFullName, "main", android.AssetLinksPath))
	if string(file) != string(both) || r.gh.committed() != 2 {
		t.Fatalf("%d commits; the file:\n%s", r.gh.committed(), file)
	}
	mainKept := must(r.pg.AndroidApp(ctx, pr.ID, ""))
	partnerKept := must(r.pg.AndroidApp(ctx, pr.ID, "partner"))
	if mainKept.AssetLinksSHA == "" || partnerKept.AssetLinksSHA != mainKept.AssetLinksSHA {
		t.Fatalf("the commits kept: %q %q", mainKept.AssetLinksSHA, partnerKept.AssetLinksSHA)
	}
	// Served at each address, each app's card reads it live.
	r.live.release(t, r.gh, pr.RepoFullName)
	partner.release(t, r.gh, pr.RepoFullName)
	r.clock.add(servedRecheck * 2)
	if v := c.appCard(pr.ID, "partner"); v.AssetLinks.State != "live" {
		t.Fatalf("the partner app's link: %s", v.AssetLinks.State)
	}
	if v := c.appCard(pr.ID, ""); v.AssetLinks.State != "live" {
		t.Fatalf("the main app's link: %s", v.AssetLinks.State)
	}

	// Play's fingerprint of the partner app is written at once, beside the
	// main app's entry.
	var put androidAnswerJSON
	if status := c.do("PUT", "/api/projects/"+pr.ID+"/android?app=partner", map[string]string{"play_sha256": fingerprintOf(0xAA)}, &put); status != 200 ||
		put.Android.PlaySHA256 != fingerprintOf(0xAA) || put.Android.AssetLinks.State != "committed" {
		t.Fatalf("the partner app's Play key: %d %+v", status, put.Android)
	}
	file = must(r.gh.File(ctx, pr.RepoFullName, "main", android.AssetLinksPath))
	if r.gh.committed() != 3 || !android.AssetLinksName(file, mainPkg, []string{fingerprintOf(2)}) ||
		!android.AssetLinksName(file, partnerPkg, []string{fingerprintOf(1), fingerprintOf(0xAA)}) {
		t.Fatalf("%d commits; the file:\n%s", r.gh.committed(), file)
	}
	var sts []map[string]any
	if err := json.Unmarshal(file, &sts); err != nil || len(sts) != 2 {
		t.Fatalf("the file names %d apps: %v", len(sts), err)
	}
	// The same file again commits nothing.
	if resp, _ := c.download(pr.ID, "apk"); resp.StatusCode != 200 || r.gh.committed() != 3 {
		t.Fatalf("a download that changes nothing: %d, %d commits", resp.StatusCode, r.gh.committed())
	}
	if k, _ := r.svc.counts(); k != 2 {
		t.Fatalf("%d keys made", k)
	}
	signing, _ := r.svc.lastBuild(t)["signing"].(map[string]any)
	if signing["p12"] != base64.StdEncoding.EncodeToString([]byte("P12-2")) {
		t.Fatalf("the main app built with another key: %v", signing)
	}
}

// The admin console builds an app's Android app at ?app= as its owner does.
func TestAnAdminBuildsAnAppsAndroidApp(t *testing.T) {
	r := newAndroidRig(t, plans.Free, func(o *options) { o.admins = []string{"boss@rak.example"} })
	rosa := r.customer("rosa@example.com")
	boss := r.customer("boss@rak.example")
	partner := partnerLive(t)
	p := partnerApp
	p.URL = partner.srv.URL
	pr := r.liveProjectWithApps(rosa, "Apni Dukaan", p)
	partnerPkg := android.DefaultPackage(pr.Slug) + ".partner"

	var card androidAnswerJSON
	if status := boss.do("GET", "/api/admin/projects/"+pr.ID+"/android?app=partner", nil, &card); status != 200 || !card.Android.Available ||
		card.Android.App != "partner" || card.Android.PackageID != partnerPkg || len(card.Android.Apps) != 2 {
		t.Fatalf("the admin's card of the partner app: %d %+v", status, card.Android)
	}
	if status, code := boss.refused("GET", "/api/admin/projects/"+pr.ID+"/android?app=ghost", nil); status != 404 || code != "not_found" {
		t.Fatalf("an app the project has none of: %d %s", status, code)
	}
	var out androidStartJSON
	if status := boss.do("POST", "/api/admin/projects/"+pr.ID+"/android/builds?app=partner", map[string]string{"kind": "aab"}, &out); status != 202 ||
		!out.Started || out.Build.App != "partner" {
		t.Fatalf("started: %d %+v", status, out)
	}
	r.waitJobs()
	if status := boss.do("GET", "/api/admin/projects/"+pr.ID+"/android?app=partner", nil, &card); status != 200 {
		t.Fatalf("the admin's card after: %d", status)
	}
	b, ok := buildOf(card.Android, "aab")
	if !ok || b.Status != "ready" || b.DownloadURL != "/api/admin/projects/"+pr.ID+"/android/builds/"+b.ID+"/file?app=partner" {
		t.Fatalf("ready: %+v", b)
	}
	resp := boss.request("GET", b.DownloadURL, nil, false)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(string(body), "AAB of "+partnerPkg) {
		t.Fatalf("the file: %d %q", resp.StatusCode, body)
	}
	if status, _ := rosa.refused("GET", b.DownloadURL, nil); status != 404 {
		t.Fatalf("the customer read the admin's address: %d", status)
	}
	// Kept in the audit log with its app.
	rows := auditRows(t, boss, "?action=android&project="+pr.ID)
	if len(rows) != 2 || rows[0]["action"] != "android.download" || rows[1]["action"] != "android.build" {
		t.Fatalf("the audit %+v", rows)
	}
	for _, row := range rows {
		if d, _ := row["details"].(map[string]any); d["app"] != "partner" {
			t.Errorf("%s names no app: %+v", row["action"], row)
		}
	}
}

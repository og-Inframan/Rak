package web

import (
	"context"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/android"
	"github.com/og-inframan/rak/api/internal/plans"
)

// Each app's Android app is made from that app's own icon and colours
// (.rak/icons.sh's frontend/public/icons/<app>/, served at every address),
// never another app's: the site's own favicon.svg is the main app's alone.
// The icon each was built with is kept, and the card says when the live
// app's icon is another, so a new build is needed for phones to show it.

const (
	mainLogo    = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 512 512"><rect width="512" height="512" fill="#136c3a"/><circle cx="256" cy="256" r="90" fill="#fff"/></svg>`
	partnerLogo = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 512 512"><rect width="512" height="512" fill="#1f2a44"/><rect x="170" y="170" width="172" height="172" fill="#f2a516"/></svg>`
)

func TestEachAppsAndroidAppHasItsOwnIcon(t *testing.T) {
	r := newAndroidRig(t, plans.Pro)
	c := r.customer("rosa@example.com")
	partner := partnerLive(t)
	// As one build serves every address: the site's favicon is the main
	// app's at the partner app's address too.
	partner.set(android.IconServed, mainLogo)
	p := partnerApp
	p.URL = partner.srv.URL
	pr := r.liveProjectWithApps(c, "Apni Dukaan", p)
	ctx := context.Background()

	// The partner app has no icon of its own yet: it is drawn its letter,
	// never given the main app's favicon.
	build := func(app string) map[string]any {
		t.Helper()
		var out androidStartJSON
		if status := c.do("POST", "/api/projects/"+pr.ID+"/android/builds"+appQuery(app), map[string]string{"kind": "aab"}, &out); status != 202 {
			t.Fatalf("a build of %q: %d %+v", app, status, out)
		}
		r.waitJobs()
		return r.svc.lastBuild(t)
	}
	sent := build("partner")
	if _, has := sent["icon_svg"]; has {
		t.Fatalf("the partner app was given another app's icon: %v", sent["icon_svg"])
	}
	if sent["background_color"] != "#445566" {
		t.Errorf("the partner app's colour is %v, not its own", sent["background_color"])
	}
	if kept, err := r.pg.AndroidApp(ctx, pr.ID, "partner"); err != nil || kept.Icon != "letter" {
		t.Fatalf("the partner app's icon kept: %q %v", kept.Icon, err)
	}
	if v := c.appCard(pr.ID, "partner"); v.IconChanged {
		t.Fatalf("the card says the icon changed: %+v", v)
	}

	// Its own logo, once its icons are made: the card says a new build is
	// needed, once the live app is read again, and the build is given it.
	partner.set(android.AppIconServed("partner"), partnerLogo)
	r.clock.add(manifestRecheck + time.Second)
	if v := c.appCard(pr.ID, "partner"); !v.IconChanged {
		t.Fatalf("the card does not say the partner app's icon changed: %+v", v)
	}
	sent = build("partner")
	if sent["icon_svg"] != partnerLogo {
		t.Fatalf("the partner app's build was given %v, not its own logo", sent["icon_svg"])
	}
	if v := c.appCard(pr.ID, "partner"); v.IconChanged {
		t.Fatalf("the card still says the icon changed after a build with it: %+v", v)
	}
	if kept, _ := r.pg.AndroidApp(ctx, pr.ID, "partner"); kept.Icon != android.IconFingerprint(partnerLogo) {
		t.Fatalf("the partner app's icon kept: %q", kept.Icon)
	}

	// The main app's own logo is taken before the site's favicon.
	r.live.set(android.AppIconServed(""), mainLogo)
	sent = build("")
	if sent["icon_svg"] != mainLogo {
		t.Fatalf("the main app's build was given %v", sent["icon_svg"])
	}
	// A page answered for a logo the app does not have (its router's page)
	// is no icon.
	r.live.set(android.AppIconServed(""), "")
	r.live.set(android.IconServed, "")
	r.clock.add(manifestRecheck + time.Second)
	if v := c.appCard(pr.ID, ""); !v.IconChanged {
		t.Fatalf("the main app's card after its icon went: %+v", v)
	}
	sent = build("")
	if _, has := sent["icon_svg"]; has {
		t.Fatalf("the main app with no icon was given %v", sent["icon_svg"])
	}
}

// An Android app kept but not built since RAK keeps its icon says nothing
// of its icon changing: what it was built with is not known.
func TestAnAndroidAppNotBuiltSaysNothingOfItsIcon(t *testing.T) {
	r := newAndroidRig(t, plans.Pro)
	c := r.customer("rosa@example.com")
	pr := r.liveProject(c, "Apni Dukaan")
	var out androidAnswerJSON
	if status := c.do("PUT", "/api/projects/"+pr.ID+"/android", map[string]string{"app_name": "Apni Dukaan"}, &out); status != 200 {
		t.Fatalf("saving the app's names: %d", status)
	}
	if kept, err := r.pg.AndroidApp(context.Background(), pr.ID, ""); err != nil || kept.Icon != "" {
		t.Fatalf("an app kept with no build: %q %v", kept.Icon, err)
	}
	r.live.set(android.IconServed, mainLogo)
	r.clock.add(manifestRecheck + time.Second)
	if v := c.androidCard(pr.ID); v.IconChanged {
		t.Fatalf("an app never built says its icon changed: %+v", v)
	}
}

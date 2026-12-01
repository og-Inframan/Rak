package web

import (
	"io"
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/plans"
)

// An admin builds a customer's live app's Android app from the admin
// console, whatever the customer's plan, and downloads it there; each build
// and download is kept in the audit log, and a customer gets none of it.
func TestAnAdminBuildsACustomersAndroidApp(t *testing.T) {
	r := newAndroidRig(t, plans.Free, func(o *options) { o.admins = []string{"boss@rak.example"} })
	rosa := r.customer("rosa@example.com")
	boss := r.customer("boss@rak.example")
	pr := r.liveProject(rosa, "Apni Dukaan")
	pkg := "live.inframan." + strings.ReplaceAll(pr.Slug, "-", "")

	// The customer's plan has no Android app; the admin's card does.
	if v := rosa.androidCard(pr.ID); v.Available || v.Reason != androidPlan {
		t.Fatalf("the customer's card: %+v", v)
	}
	var card androidAnswerJSON
	if status := boss.do("GET", "/api/admin/projects/"+pr.ID+"/android", nil, &card); status != 200 || !card.Android.Available ||
		card.Android.PackageID != pkg {
		t.Fatalf("the admin's card: %d %+v", status, card.Android)
	}

	var out androidStartJSON
	if status := boss.do("POST", "/api/admin/projects/"+pr.ID+"/android/builds", map[string]string{"kind": "apk"}, &out); status != 202 ||
		!out.Started || out.Build.Status != "building" {
		t.Fatalf("started: %d %+v", status, out)
	}
	r.waitJobs()

	// Ready: the admin's card offers it at the admin's address, to send to
	// the customer, whose card, on a plan without Android apps, shows none.
	if status := boss.do("GET", "/api/admin/projects/"+pr.ID+"/android", nil, &card); status != 200 {
		t.Fatalf("the admin's card after: %d", status)
	}
	b, ok := buildOf(card.Android, "apk")
	if !ok || b.Status != "ready" || b.DownloadURL != "/api/admin/projects/"+pr.ID+"/android/builds/"+b.ID+"/file" {
		t.Fatalf("ready: %+v", b)
	}
	if v := rosa.androidCard(pr.ID); len(v.Builds) != 0 {
		t.Fatalf("the customer's card shows %+v", v.Builds)
	}
	resp := boss.request("GET", b.DownloadURL, nil, false)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || string(body) != "APK of "+pkg+" signed with P12-1" ||
		resp.Header.Get("Content-Disposition") != `attachment; filename="`+pr.Slug+`-1.0.0.apk"` {
		t.Fatalf("the file: %d %q", resp.StatusCode, body)
	}

	// A customer reaches none of the admin's routes, their own project's
	// neither.
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/admin/projects/" + pr.ID + "/android"},
		{"POST", "/api/admin/projects/" + pr.ID + "/android/builds"},
		{"GET", b.DownloadURL},
	} {
		if status, code := rosa.refused(c.method, c.path, map[string]string{"kind": "apk"}); status != 404 || code != "not_found" {
			t.Fatalf("the customer %s %s: %d %s", c.method, c.path, status, code)
		}
	}
	// A project that is none is not there.
	if status, code := boss.refused("GET", "/api/admin/projects/00000000-0000-0000-0000-000000000000/android", nil); status != 404 || code != "not_found" {
		t.Fatalf("no such project: %d %s", status, code)
	}

	// Kept in the audit log, the build and the download, each naming the
	// project and its owner.
	rows := auditRows(t, boss, "?action=android&project="+pr.ID)
	if len(rows) != 2 || rows[0]["action"] != "android.download" || rows[1]["action"] != "android.build" ||
		rows[1]["user_id"] != rosa.user.ID || rows[1]["admin_email"] != "boss@rak.example" {
		t.Fatalf("the audit %+v", rows)
	}
}

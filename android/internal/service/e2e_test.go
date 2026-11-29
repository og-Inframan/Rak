package service

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"log"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/og-inframan/rak/android/internal/keystore"
	"github.com/og-inframan/rak/android/internal/twa"
)

// TestBuildsAnAPKAndAnAABEndToEnd makes an upload key and builds an APK and an AAB
// through the HTTP handler with the real keytool, rsvg-convert and Gradle, offline,
// then reads them with the SDK's own tools. It runs only where ANDROID_HOME names
// an SDK with build-tools and Gradle's cache is warm (run `android warm` first);
// GRADLE names the gradle command where it is not on the PATH.
func TestBuildsAnAPKAndAnAABEndToEnd(t *testing.T) {
	sdk := os.Getenv("ANDROID_HOME")
	if sdk == "" {
		t.Skip("ANDROID_HOME is not set")
	}
	gradle := os.Getenv("GRADLE")
	if gradle == "" {
		gradle = "gradle"
	}
	for _, tool := range []string{gradle, "keytool", "rsvg-convert", "jarsigner"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Fatalf("%s is not installed: %v", tool, err)
		}
	}
	buildTools := latestBuildTools(t, sdk)
	aapt2, apksigner := filepath.Join(buildTools, "aapt2"), filepath.Join(buildTools, "apksigner")

	work := t.TempDir()
	s := &Server{
		Keys:    keystore.Tool{TempDir: work},
		Builder: &twa.Builder{Gradle: gradle, AndroidHome: sdk},
		WorkDir: work,
		Log:     log.New(testWriter{t}, "", 0),
	}
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()

	// The upload key.
	resp, data := post(t, ts.URL+"/v1/keystore", []byte(`{"common_name": "Apni Dukaan · Sidhpura"}`))
	if resp.StatusCode != 200 {
		t.Fatalf("keystore: %d %s", resp.StatusCode, data)
	}
	var ks struct{ P12, Password, Alias, SHA256 string }
	if err := json.Unmarshal(data, &ks); err != nil {
		t.Fatal(err)
	}
	if ks.Alias != "upload" || len(ks.Password) != 32 ||
		!regexp.MustCompile(`^([0-9A-F]{2}:){31}[0-9A-F]{2}$`).MatchString(ks.SHA256) {
		t.Fatalf("keystore %+v", ks)
	}
	if p12, err := base64.StdEncoding.DecodeString(ks.P12); err != nil || len(p12) == 0 {
		t.Fatalf("p12: %v", err)
	}
	certHex := strings.ToLower(strings.ReplaceAll(ks.SHA256, ":", ""))

	host := "web-apni-dukaan-sidhpura-s-bpx7z.prod-f498af8b.alpha.inframan.live"
	build := func(kind string, edit func(m map[string]any)) []byte {
		t.Helper()
		body := buildBody(t, func(m map[string]any) {
			m["kind"] = kind
			m["host"] = host
			m["version_code"] = 7
			m["version_name"] = "1.2.3"
			m["signing"] = map[string]any{"p12": ks.P12, "password": ks.Password, "alias": ks.Alias}
			if edit != nil {
				edit(m)
			}
		})
		start := time.Now()
		resp, data := post(t, ts.URL+"/v1/build", body)
		if resp.StatusCode != 200 {
			t.Fatalf("%s: %d %s", kind, resp.StatusCode, data)
		}
		t.Logf("%s: %d bytes in %s", kind, len(data), time.Since(start).Round(100*time.Millisecond))
		if got := resp.Header.Get("X-Upload-SHA256"); got != ks.SHA256 {
			t.Errorf("%s: X-Upload-SHA256 %q, want the keystore's %q", kind, got, ks.SHA256)
		}
		return data
	}

	// The APK, with RAK's favicon as its icon.
	out := t.TempDir()
	apk := filepath.Join(out, "app.apk")
	if err := os.WriteFile(apk, build("apk", nil), 0o600); err != nil {
		t.Fatal(err)
	}
	badging := run(t, aapt2, "dump", "badging", apk)
	for _, want := range []string{
		"package: name='live.inframan.apnidukaan' versionCode='7' versionName='1.2.3'",
		"application-label:'Apni Dukaan · Sidhpura'",
		"launchable-activity: name='com.google.androidbrowserhelper.trusted.LauncherActivity'  label='Apni Dukaan'",
		"targetSdkVersion:'36'",
		"minSdkVersion:'24'",
		"application-icon-640:",
	} {
		if !strings.Contains(badging, want) {
			t.Errorf("aapt2 dump badging lacks %q:\n%s", want, badging)
		}
	}
	verify := run(t, apksigner, "verify", "--verbose", "--print-certs", apk)
	for _, want := range []string{"Verifies", "Verified using v2 scheme (APK Signature Scheme v2): true",
		"certificate SHA-256 digest: " + certHex} {
		if !strings.Contains(verify, want) {
			t.Errorf("apksigner verify lacks %q:\n%s", want, verify)
		}
	}
	// The site it may open with no address bar, and the address it opens.
	strs := run(t, aapt2, "dump", "strings", apk)
	for _, want := range []string{
		`"site":"https://` + host + `"`,
		"delegate_permission/common.handle_all_urls",
		"https://" + host + "/",
	} {
		if !strings.Contains(strs, want) {
			t.Errorf("the APK's strings lack %q", want)
		}
	}
	manifest := run(t, aapt2, "dump", "xmltree", "--file", "AndroidManifest.xml", apk)
	for _, want := range []string{`(Raw: "` + host + `")`, `asset_statements`, `android.support.customtabs.trusted.DEFAULT_URL`} {
		if !strings.Contains(manifest, want) {
			t.Errorf("the manifest lacks %q", want)
		}
	}

	// The AAB, with a letter icon: signed by the same key, its manifest the same app.
	aabData := build("aab", func(m map[string]any) { delete(m, "icon_svg") })
	aab := filepath.Join(out, "app.aab")
	if err := os.WriteFile(aab, aabData, 0o600); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(aabData), int64(len(aabData)))
	if err != nil {
		t.Fatalf("the AAB is not a zip: %v", err)
	}
	names := map[string]bool{}
	for _, f := range zr.File {
		names[f.Name] = true
	}
	for _, want := range []string{"BundleConfig.pb", "base/manifest/AndroidManifest.xml", "base/dex/classes.dex",
		"base/res/mipmap-xxxhdpi-v4/ic_launcher.png", "base/res/mipmap-anydpi-v26/ic_launcher.xml"} {
		if !names[want] {
			t.Errorf("the AAB lacks %s", want)
		}
	}
	if out := run(t, "jarsigner", "-verify", aab); !strings.Contains(out, "jar verified.") {
		t.Errorf("jarsigner -verify:\n%s", out)
	}
	if out := run(t, "keytool", "-printcert", "-jarfile", aab); !strings.Contains(out, "SHA256: "+ks.SHA256) {
		t.Errorf("the AAB is not signed by the upload key:\n%s", out)
	}

	// Nothing of either request is left.
	if entries, _ := os.ReadDir(work); len(entries) != 0 {
		var left []string
		for _, e := range entries {
			left = append(left, e.Name())
		}
		t.Errorf("left in the work directory: %v", left)
	}
}

func latestBuildTools(t *testing.T, sdk string) string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(sdk, "build-tools"))
	if err != nil || len(entries) == 0 {
		t.Fatalf("no build-tools in %s: %v", sdk, err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return filepath.Join(sdk, "build-tools", names[len(names)-1])
}

func run(t *testing.T, name string, args ...string) string {
	t.Helper()
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
	return string(out)
}

type testWriter struct{ t *testing.T }

func (w testWriter) Write(p []byte) (int, error) {
	w.t.Log(strings.TrimRight(string(p), "\n"))
	return len(p), nil
}

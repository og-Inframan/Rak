package android

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

var secret = []byte(strings.Repeat("s", 40))

// The upload key is sealed with AES-256-GCM under HMAC-SHA256(the session
// secret, "rak android keystore v1"), the project's ID its additional data.
func TestASealedKeyOpensForItsProjectAlone(t *testing.T) {
	s, err := NewSealer(secret)
	if err != nil {
		t.Fatal(err)
	}
	const project = "11111111-1111-4111-8111-111111111111"
	plain := []byte("a PKCS#12 keystore")
	sealed := s.Seal(project, plain)
	if bytes.Contains(sealed, plain) {
		t.Fatal("the sealed value holds the plain one")
	}
	if again := s.Seal(project, plain); bytes.Equal(again, sealed) {
		t.Fatal("two seals of one value are alike: the nonce is not random")
	}
	got, err := s.Open(project, sealed)
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("open: %q %v", got, err)
	}

	// The key is the label's HMAC, as the plan says: a reader of the plan
	// alone opens it.
	m := hmac.New(sha256.New, secret)
	m.Write([]byte("rak android keystore v1"))
	block, _ := aes.NewCipher(m.Sum(nil))
	aead, _ := cipher.NewGCM(block)
	if got, err := aead.Open(nil, sealed[:12], sealed[12:], []byte(project)); err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("opened with the plan's key: %q %v", got, err)
	}

	if _, err := s.Open("22222222-2222-4222-8222-222222222222", sealed); err == nil {
		t.Fatal("another project's sealed key opened")
	}
	other, _ := NewSealer([]byte(strings.Repeat("o", 40)))
	if _, err := other.Open(project, sealed); err == nil {
		t.Fatal("another secret opened it")
	}
	bad := append([]byte{}, sealed...)
	bad[len(bad)-1] ^= 1
	if _, err := s.Open(project, bad); err == nil {
		t.Fatal("a changed value opened")
	}
	if _, err := s.Open(project, sealed[:5]); err == nil {
		t.Fatal("a short value opened")
	}
	if _, err := NewSealer(nil); err == nil {
		t.Fatal("a sealer of no secret")
	}
}

func TestFingerprintsAreKeptUpperCaseWithColons(t *testing.T) {
	want := strings.TrimSuffix(strings.Repeat("AB:", 31)+"CD", ":")
	for _, in := range []string{want, strings.ToLower(want), strings.ReplaceAll(want, ":", ""), " " + strings.ToLower(strings.ReplaceAll(want, ":", "")) + " "} {
		if got, err := NormalizeFingerprint(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	if got, err := NormalizeFingerprint(""); err != nil || got != "" {
		t.Errorf("none: %q %v", got, err)
	}
	for _, bad := range []string{"AB:CD", strings.Repeat("AB", 31), strings.Repeat("ZZ", 32), strings.Repeat("AB", 33)} {
		if _, err := NormalizeFingerprint(bad); err == nil {
			t.Errorf("%q was taken", bad)
		}
	}
}

func TestPackagesAreAsPlayTakesThem(t *testing.T) {
	for slug, want := range map[string]string{
		"apni-dukaan-sidhpura-s-bpx7z": "live.inframan.apnidukaansidhpurasbpx7z",
		"rosa":                         "live.inframan.rosa",
		"new":                          "live.inframan.appnew", // a word of Java's
	} {
		got := DefaultPackage(slug)
		if got != want || PackageProblem(got) != "" {
			t.Errorf("%s: %q (%s)", slug, got, PackageProblem(got))
		}
	}
	if long := DefaultPackage(strings.Repeat("a", 300)); len(long) != MaxPackage || PackageProblem(long) != "" {
		t.Errorf("a long slug's package is %d long", len(long))
	}
	for _, ok := range []string{"live.inframan.shop", "in.apnidukaan.App_2"} {
		if why := PackageProblem(ok); why != "" {
			t.Errorf("%s: %s", ok, why)
		}
	}
	for _, bad := range []string{"", "shop", "live.inframan.", "live..shop", "live.2shop", "live.inframan.my-shop",
		"live.inframan.class", "com.example.shop", "android.shop", "live.inframan." + strings.Repeat("a", 150)} {
		if PackageProblem(bad) == "" {
			t.Errorf("%q was taken", bad)
		}
	}
}

func TestNames(t *testing.T) {
	if got := Name("  Apni\tDukaan \n· Sidhpura ", MaxAppName); got != "Apni Dukaan · Sidhpura" {
		t.Errorf("%q", got)
	}
	if got := Name(strings.Repeat("दुकान ", 10), MaxLauncherName); len([]rune(got)) > MaxLauncherName || strings.HasSuffix(got, " ") {
		t.Errorf("cut: %q", got)
	}
	if NameProblem("  ", 30, "name") == "" || NameProblem(strings.Repeat("a", 31), 30, "name") == "" || NameProblem("Shop", 30, "name") != "" {
		t.Error("name problems")
	}
}

func TestNextVersion(t *testing.T) {
	for _, c := range []struct {
		code     int
		name     string
		wantCode int
		wantName string
	}{
		{1, "1.0.0", 2, "1.0.1"},
		{9, "1.0.9", 10, "1.0.10"},
		{3, "2", 4, "3"},
		{4, "1.0.0-beta", 5, "1.0.0-beta.1"},
		{0, "", 1, "1.0.0"},
	} {
		code, name, err := NextVersion(c.code, c.name)
		if err != nil || code != c.wantCode || name != c.wantName {
			t.Errorf("%d %q: %d %q %v", c.code, c.name, code, name, err)
		}
	}
	if _, _, err := NextVersion(MaxVersionCode, "9.9.9"); err == nil {
		t.Error("a version past Play's highest")
	}
}

func TestAssetLinks(t *testing.T) {
	up := strings.TrimSuffix(strings.Repeat("AB:", 32), ":")
	play := strings.TrimSuffix(strings.Repeat("CD:", 32), ":")
	raw := AssetLinks("live.inframan.shop", []string{up, play})
	var sts []map[string]any
	if err := json.Unmarshal(raw, &sts); err != nil || len(sts) != 1 || !bytes.HasSuffix(raw, []byte("]\n")) {
		t.Fatalf("%s: %v", raw, err)
	}
	if !strings.Contains(string(raw), `"delegate_permission/common.handle_all_urls"`) || !strings.Contains(string(raw), `"android_app"`) {
		t.Fatalf("%s", raw)
	}
	if !AssetLinksName(raw, "live.inframan.shop", []string{up, play}) || !AssetLinksName(raw, "live.inframan.shop", []string{play}) {
		t.Error("the file does not name what it names")
	}
	if AssetLinksName(raw, "live.inframan.other", []string{up}) || AssetLinksName(AssetLinks("live.inframan.shop", []string{up}), "live.inframan.shop", []string{up, play}) ||
		AssetLinksName(raw, "live.inframan.shop", nil) || AssetLinksName([]byte("<!doctype html>"), "live.inframan.shop", []string{up}) {
		t.Error("the file names what it does not")
	}
	// Chrome reads fingerprints in any case.
	if !AssetLinksName([]byte(strings.ReplaceAll(string(raw), up, strings.ToLower(up))), "live.inframan.shop", []string{up}) {
		t.Error("a lower-case fingerprint is not read")
	}
}

// A project of several apps names every one of its Android apps in the one
// file every address serves; of one app the file is as it always was.
func TestAssetLinksOfSeveralApps(t *testing.T) {
	up := strings.TrimSuffix(strings.Repeat("AB:", 32), ":")
	play := strings.TrimSuffix(strings.Repeat("CD:", 32), ":")
	other := strings.TrimSuffix(strings.Repeat("EF:", 32), ":")
	one := `[
  {
    "relation": [
      "delegate_permission/common.handle_all_urls"
    ],
    "target": {
      "namespace": "android_app",
      "package_name": "live.inframan.shop",
      "sha256_cert_fingerprints": [
        "` + up + `",
        "` + play + `"
      ]
    }
  }
]
`
	if got := string(AssetLinks("live.inframan.shop", []string{up, play})); got != one {
		t.Fatalf("one app's file:\n%s\nwant\n%s", got, one)
	}
	if got := string(AssetLinksOf([]AssetLinksApp{{PackageID: "live.inframan.shop", Fingerprints: []string{up, play}}})); got != one {
		t.Fatalf("one app's, of AssetLinksOf:\n%s", got)
	}
	raw := AssetLinksOf([]AssetLinksApp{
		{PackageID: "live.inframan.shop", Fingerprints: []string{up, play}},
		{PackageID: "live.inframan.shop.partner", Fingerprints: []string{other}},
	})
	var sts []statement
	if err := json.Unmarshal(raw, &sts); err != nil || len(sts) != 2 || sts[0].Target.PackageName != "live.inframan.shop" ||
		sts[1].Target.PackageName != "live.inframan.shop.partner" || !bytes.HasSuffix(raw, []byte("]\n")) {
		t.Fatalf("%s: %v", raw, err)
	}
	if !AssetLinksName(raw, "live.inframan.shop", []string{up, play}) || !AssetLinksName(raw, "live.inframan.shop.partner", []string{other}) {
		t.Error("the file does not name each app")
	}
	// Each app with its own fingerprints alone.
	if AssetLinksName(raw, "live.inframan.shop.partner", []string{up}) || AssetLinksName(raw, "live.inframan.shop", []string{other}) {
		t.Error("an app is named with another's fingerprints")
	}
}

// An app's Android app is the main app's package with its name after it.
func TestAnAppsPackage(t *testing.T) {
	for _, c := range []struct{ main, app, want string }{
		{"live.inframan.apnidukaan", "partner", "live.inframan.apnidukaan.partner"},
		{"in.apnidukaan.App_2", "staff", "in.apnidukaan.App_2.staff"},
		{"live.inframan.apnidukaan", "public", "live.inframan.apnidukaan.publicapp"}, // a word of Java's
		{"live.inframan.apnidukaan", "do", "live.inframan.apnidukaan.doapp"},
		{"live.inframan.apnidukaan", "rider2", "live.inframan.apnidukaan.rider2"},
	} {
		got := AppPackage(c.main, c.app)
		if got != c.want || PackageProblem(got) != "" {
			t.Errorf("%s and %s: %q (%s)", c.main, c.app, got, PackageProblem(got))
		}
	}
	// Longer than Play takes, the main app's package is cut.
	long := DefaultPackage(strings.Repeat("a", 300))
	if got := AppPackage(long, "partner"); len(got) != MaxPackage || !strings.HasSuffix(got, ".partner") || PackageProblem(got) != "" {
		t.Errorf("a long package's app: %q (%d, %s)", got, len(got), PackageProblem(got))
	}
	// Cut to end in a dot, the dot goes.
	dotted := "live.inframan." + strings.Repeat("a", MaxPackage-len("live.inframan.")-len(".partner")-1) + ".bb"
	if got := AppPackage(dotted, "partner"); got != dotted[:MaxPackage-len(".partner")-1]+".partner" || PackageProblem(got) != "" {
		t.Errorf("a cut at a dot: %q (%s)", got, PackageProblem(got))
	}
	// Cut to a word of Java's, the app's package is RAK's own of its name.
	java := "live.inframan." + strings.Repeat("a", MaxPackage-len("live.inframan.")-len(".int")-len(".partner")) + ".interface"
	if got := AppPackage(java, "partner"); got != "live.inframan.partner" {
		t.Errorf("a cut to a word of Java's: %q", got)
	}
}

func TestWhatALiveAppSaysOfItself(t *testing.T) {
	m, ok := ParseManifest([]byte("\xef\xbb\xbf{\"name\":\"Apni Dukaan\",\"short_name\":\"Dukaan\",\"theme_color\":\"#136C3A\",\"background_color\":\"#fff\"}"))
	if !ok || m.Name != "Apni Dukaan" || m.ShortName != "Dukaan" {
		t.Fatalf("%+v %v", m, ok)
	}
	if c, ok := Color(m.ThemeColor); !ok || c != "#136c3a" {
		t.Errorf("%q", c)
	}
	if c, ok := Color(m.BackgroundColor); !ok || c != "#ffffff" {
		t.Errorf("%q", c)
	}
	for _, bad := range []string{"", "red", "#12345", "#gggggg", "rgb(1,2,3)"} {
		if _, ok := Color(bad); ok {
			t.Errorf("%q was a colour", bad)
		}
	}
	if _, ok := ParseManifest([]byte("<!doctype html><html></html>")); ok {
		t.Error("an app's page read as its manifest")
	}
	if !IsSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`)) || !IsSVG([]byte("<?xml version=\"1.0\"?>\n<svg/>")) {
		t.Error("an SVG")
	}
	if IsSVG([]byte("<!doctype html><html><svg/></html>")) || IsSVG(nil) || IsSVG([]byte("\x89PNG")) ||
		IsSVG([]byte("<svg>"+strings.Repeat("a", MaxIcon)+"</svg>")) {
		t.Error("no SVG")
	}
}

// fakeService is the Android service as its contract says.
func fakeService(t *testing.T, build http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/keystore":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["common_name"] != "Apni Dukaan" {
				http.Error(w, `{"error":{"code":"invalid","message":"no name"}}`, 400)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"p12": base64.StdEncoding.EncodeToString([]byte("P12")),
				"password": "pw", "alias": "upload", "sha256": strings.Repeat("ab", 32)})
		case "/v1/build":
			build(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestTheClientAsksTheService(t *testing.T) {
	var sent map[string]any
	srv := fakeService(t, func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&sent)
		w.Header().Set("Content-Type", "application/vnd.android.package-archive")
		w.Header().Set("X-Upload-SHA256", "AB:CD")
		_, _ = io.WriteString(w, "APK")
	})
	c, err := NewClient(srv.URL+"/", nil)
	if err != nil {
		t.Fatal(err)
	}
	ks, err := c.Keystore(context.Background(), "Apni Dukaan")
	if err != nil || string(ks.P12) != "P12" || ks.Password != "pw" || ks.Alias != "upload" || ks.SHA256 != strings.TrimSuffix(strings.Repeat("AB:", 32), ":") {
		t.Fatalf("%+v %v", ks, err)
	}
	f, err := c.Build(context.Background(), BuildRequest{Kind: APK, PackageID: "live.inframan.shop", AppName: "Shop", LauncherName: "Shop",
		Host: "shop.example", StartPath: "/", ThemeColor: "#000000", BackgroundColor: "#ffffff", VersionCode: 1, VersionName: "1.0.0",
		Signing: Signing{P12: []byte("P12"), Password: "pw", Alias: "upload"}})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(f.Body)
	f.Body.Close()
	if string(body) != "APK" || f.ContentType != "application/vnd.android.package-archive" || f.UploadSHA256 != "AB:CD" {
		t.Fatalf("%q %+v", body, f)
	}
	signing, _ := sent["signing"].(map[string]any)
	if sent["kind"] != "apk" || sent["package_id"] != "live.inframan.shop" || sent["host"] != "shop.example" ||
		sent["version_code"] != 1.0 || signing["p12"] != base64.StdEncoding.EncodeToString([]byte("P12")) ||
		signing["password"] != "pw" || signing["alias"] != "upload" {
		t.Fatalf("sent %v", sent)
	}
	if _, has := sent["icon_svg"]; has {
		t.Error("an icon of none was sent")
	}
	if _, has := sent["Signing"]; has {
		t.Error("the signing was sent twice")
	}
	if _, err := NewClient("android:8080", nil); err == nil {
		t.Error("an address of no scheme")
	}
}

func TestTheServicesRefusalsAreRead(t *testing.T) {
	for _, c := range []struct {
		status    int
		body      string
		code, log string
		busy      bool
	}{
		{500, `{"error":{"code":"build_failed","message":"Gradle failed","log":"> Task :app:bundle FAILED"}}`, "build_failed", "> Task :app:bundle FAILED", false},
		{400, `{"error":{"code":"invalid","message":"host is not a host name"}}`, "invalid", "", false},
		{429, `{"error":{"code":"busy","message":"one build at a time"}}`, "busy", "", true},
		{502, `bad gateway`, "status_502", "", false},
	} {
		srv := fakeService(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(c.status)
			_, _ = io.WriteString(w, c.body)
		})
		cl, _ := NewClient(srv.URL, nil)
		_, err := cl.Build(context.Background(), BuildRequest{Kind: AAB})
		var e *Error
		if !errors.As(err, &e) || e.Status != c.status || e.Code != c.code || e.Log != c.log || e.Busy() != c.busy {
			t.Errorf("%d: %#v", c.status, err)
		}
	}
	srv := fakeService(t, nil)
	srv.Close()
	cl, _ := NewClient(srv.URL, nil)
	_, err := cl.Keystore(context.Background(), "Apni Dukaan")
	var e *Error
	if !errors.As(err, &e) || e.Status != 0 {
		t.Errorf("a service not there: %#v", err)
	}
}

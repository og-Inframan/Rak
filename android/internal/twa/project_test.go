package twa

import (
	"encoding/json"
	"encoding/xml"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteProjectFillsTheTemplate(t *testing.T) {
	r := sample(t)
	r.AppName = `Ram's "Kirana" & Co · सिद्धपुर`
	r.StartPath = "/shop?from=android"
	r.VersionCode = 7
	r.VersionName = "1.2.3"
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := WriteProject(dir, &r); err != nil {
		t.Fatal(err)
	}

	// Every file of the fixed project, as it is.
	err := fs.WalkDir(projectFS, "project", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		want, _ := projectFS.ReadFile(path)
		got, err := os.ReadFile(filepath.Join(dir, strings.TrimPrefix(path, "project/")))
		if err != nil {
			t.Errorf("%s not written: %v", path, err)
		} else if string(got) != string(want) {
			t.Errorf("%s changed", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	props := readFile(t, dir, TWAProperties)
	for _, want := range []string{
		"applicationId=live.inframan.apnidukaan\n",
		"versionCode=7\n",
		"versionName=1.2.3\n",
		"hostName=web-apni-dukaan-sidhpura-s-bpx7z.prod-f498af8b.alpha.inframan.live\n",
	} {
		if !strings.Contains(props, want) {
			t.Errorf("twa.properties lacks %q:\n%s", want, props)
		}
	}

	signing := readFile(t, dir, SigningProperties)
	keystore := filepath.Join(dir, KeystoreFile)
	for _, want := range []string{"storeFile=" + propertiesEscape(keystore, false), "password=a-password", "alias=upload"} {
		if !strings.Contains(signing, want+"\n") {
			t.Errorf("signing.properties lacks %q:\n%s", want, signing)
		}
	}
	if got := readFile(t, dir, KeystoreFile); got != "a keystore's bytes" {
		t.Errorf("upload.p12 is %q", got)
	}
	for _, f := range []string{SigningProperties, KeystoreFile} {
		fi, err := os.Stat(filepath.Join(dir, f))
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != 0o600 {
			t.Errorf("%s is %v, want readable by its owner alone", f, fi.Mode().Perm())
		}
	}

	// twa.xml is XML whose strings are the request's, written as aapt2 reads them.
	var res struct {
		Strings []struct {
			Name  string `xml:"name,attr"`
			Value string `xml:",chardata"`
		} `xml:"string"`
		Colors []struct {
			Name  string `xml:"name,attr"`
			Value string `xml:",chardata"`
		} `xml:"color"`
	}
	if err := xml.Unmarshal([]byte(readFile(t, dir, ValuesXML)), &res); err != nil {
		t.Fatal(err)
	}
	strs := map[string]string{}
	for _, s := range res.Strings {
		strs[s.Name] = unescapeAndroid(s.Value)
	}
	colors := map[string]string{}
	for _, c := range res.Colors {
		colors[c.Name] = c.Value
	}
	if strs["appName"] != r.AppName || strs["launcherName"] != r.LauncherName {
		t.Errorf("names %q, %q", strs["appName"], strs["launcherName"])
	}
	if want := "https://" + r.Host + "/shop?from=android"; strs["launchUrl"] != want {
		t.Errorf("launchUrl %q, want %q", strs["launchUrl"], want)
	}
	var statements []struct {
		Relation []string
		Target   struct{ Namespace, Site string }
	}
	if err := json.Unmarshal([]byte(strs["assetStatements"]), &statements); err != nil {
		t.Fatalf("assetStatements %q: %v", strs["assetStatements"], err)
	}
	if len(statements) != 1 || statements[0].Target.Site != "https://"+r.Host ||
		statements[0].Target.Namespace != "web" ||
		statements[0].Relation[0] != "delegate_permission/common.handle_all_urls" {
		t.Errorf("assetStatements %+v", statements)
	}
	for name, want := range map[string]string{
		"statusBarColor":        "#136c3a",
		"navigationBarColor":    "#fbf8f1",
		"splashBackgroundColor": "#fbf8f1",
		"iconBackground":        "#fbf8f1", // a given icon is drawn on the background colour
	} {
		if colors[name] != want {
			t.Errorf("colour %s is %q, want %q", name, colors[name], want)
		}
	}
}

func TestALetterIconsBackgroundIsTheThemeColour(t *testing.T) {
	r := sample(t)
	r.IconSVG = ""
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(ValuesResource(&r)), `<color name="iconBackground">#136c3a</color>`) {
		t.Errorf("%s", ValuesResource(&r))
	}
}

func TestTheManifestNamesTheHostAndTheAssetStatements(t *testing.T) {
	manifest, err := projectFS.ReadFile("project/app/src/main/AndroidManifest.xml")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`android:name="asset_statements"`,
		`android:resource="@string/assetStatements"`,
		`android:name="com.google.androidbrowserhelper.trusted.LauncherActivity"`,
		`android.support.customtabs.trusted.DEFAULT_URL`,
		`android.support.customtabs.trusted.STATUS_BAR_COLOR`,
		`android.support.customtabs.trusted.NAVIGATION_BAR_COLOR`,
		`android.support.customtabs.trusted.SPLASH_IMAGE_DRAWABLE`,
		`android:host="${hostName}"`,
		`android:autoVerify="true"`,
	} {
		if !strings.Contains(string(manifest), want) {
			t.Errorf("the manifest lacks %s", want)
		}
	}
	gradle, _ := projectFS.ReadFile("project/app/build.gradle")
	for _, want := range []string{"targetSdk = 36", "compileSdk = 36", "androidbrowserhelper:2.8.0", "manifestPlaceholders = [hostName:"} {
		if !strings.Contains(string(gradle), want) {
			t.Errorf("app/build.gradle lacks %s", want)
		}
	}
}

func TestAndroidString(t *testing.T) {
	for in, want := range map[string]string{
		"Apni Dukaan":    "Apni Dukaan",
		`Ram's "Kirana"`: `Ram\&#39;s \&#34;Kirana\&#34;`,
		"<b> & co":       "&lt;b&gt; &amp; co",
		"@home":          `\@home`,
		"?shop":          `\?shop`,
		"a@b?":           "a@b?",
		`back\slash`:     `back\\slash`,
		"two  spaces":    `two \u0020spaces`,
		"दुकान · सिद्धपुर": "दुकान · सिद्धपुर",
	} {
		if got := AndroidString(in); got != want {
			t.Errorf("AndroidString(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPropertiesAreASCIIAndEscaped(t *testing.T) {
	got := string(properties([][2]string{
		{"name", "Apni Dukaan · Sidhpura"},
		{"path", `C:\keys\upload.p12`},
		{"tricky", " a=b:c#d!e"},
		{"emoji", "🛒"},
	}))
	for _, want := range []string{
		`name=Apni Dukaan \u00B7 Sidhpura`,
		`path=C\:\\keys\\upload.p12`,
		`tricky=\ a\=b\:c\#d\!e`,
		`emoji=\uD83D\uDED2`,
	} {
		if !strings.Contains(got, want+"\n") {
			t.Errorf("properties lack %q:\n%s", want, got)
		}
	}
	for _, c := range got {
		if c > 0x7e {
			t.Fatalf("properties hold %q, past ASCII", c)
		}
	}
}

func readFile(t *testing.T, dir, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// unescapeAndroid reads a string resource's text as aapt2 does, for the escapes
// AndroidString writes.
func unescapeAndroid(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 == len(s) {
			b.WriteByte(s[i])
			continue
		}
		i++
		switch s[i] {
		case 'n':
			b.WriteByte('\n')
		case 't':
			b.WriteByte('\t')
		case 'u':
			if s[i+1:i+5] == "0020" {
				b.WriteByte(' ')
			}
			i += 4
		default:
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

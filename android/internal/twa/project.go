package twa

import (
	"embed"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// The fixed project, copied as it is into every build's directory.
//
//go:embed project
var projectFS embed.FS

// Files a build writes beside the fixed project.
const (
	TWAProperties     = "twa.properties"
	SigningProperties = "signing.properties"
	KeystoreFile      = "upload.p12"
	ValuesXML         = "app/src/main/res/values/twa.xml"
	ResDir            = "app/src/main/res"
	// Where Android Studio keeps the 512 px icon of the Play Store listing: in the
	// project, never in the app.
	PlayStoreIcon = "app/src/main/ic_launcher-playstore.png"
)

// SplashFadeOutMillis is how long the splash screen takes to fade into the site.
const SplashFadeOutMillis = 300

// WriteProject copies the fixed project into dir and writes the request's own
// values beside it: its package, version and host (twa.properties), its key and
// how to open it (signing.properties, upload.p12, both readable by the owner
// alone), and its names, address and colours (twa.xml). The icons are written by
// WriteIcons. The request must have passed Validate.
func WriteProject(dir string, r *Request) error {
	if err := copyProject(dir); err != nil {
		return err
	}
	props := properties([][2]string{
		{"applicationId", r.PackageID},
		{"versionCode", strconv.FormatInt(r.VersionCode, 10)},
		{"versionName", r.VersionName},
		{"hostName", r.Host},
	})
	if err := os.WriteFile(filepath.Join(dir, TWAProperties), props, 0o600); err != nil {
		return err
	}
	keystore := filepath.Join(dir, KeystoreFile)
	if err := os.WriteFile(keystore, r.keystore, 0o600); err != nil {
		return err
	}
	signing := properties([][2]string{
		{"storeFile", keystore},
		{"password", r.Signing.Password},
		{"alias", r.Signing.Alias},
	})
	if err := os.WriteFile(filepath.Join(dir, SigningProperties), signing, 0o600); err != nil {
		return err
	}
	values := filepath.Join(dir, ValuesXML)
	if err := os.MkdirAll(filepath.Dir(values), 0o700); err != nil {
		return err
	}
	return os.WriteFile(values, ValuesResource(r), 0o600)
}

func copyProject(dir string) error {
	return fs.WalkDir(projectFS, "project", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(strings.TrimPrefix(path, "project"), "/")
		dst := filepath.Join(dir, filepath.FromSlash(rel))
		if d.IsDir() {
			return os.MkdirAll(dst, 0o700)
		}
		data, err := projectFS.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, data, 0o600)
	})
}

// AssetStatements is the asset_statements resource: the one site this app may
// open with no address bar, https://<host>.
func AssetStatements(host string) string {
	type target struct {
		Namespace string `json:"namespace"`
		Site      string `json:"site"`
	}
	type statement struct {
		Relation []string `json:"relation"`
		Target   target   `json:"target"`
	}
	b, _ := json.Marshal([]statement{{
		Relation: []string{"delegate_permission/common.handle_all_urls"},
		Target:   target{Namespace: "web", Site: "https://" + host},
	}})
	return string(b)
}

// LaunchURL is the address the app opens.
func LaunchURL(r *Request) string { return "https://" + r.Host + r.StartPath }

// ValuesResource is res/values/twa.xml: the app's names, its address and the
// colours of its bars, its splash screen and its icon's background.
func ValuesResource(r *Request) []byte {
	var b strings.Builder
	b.WriteString("<?xml version=\"1.0\" encoding=\"utf-8\"?>\n")
	b.WriteString("<!-- Written by RAK's Android service for this one app. -->\n<resources>\n")
	str := func(name, value string) {
		fmt.Fprintf(&b, "    <string name=\"%s\" translatable=\"false\">%s</string>\n", name, AndroidString(value))
	}
	color := func(name, value string) {
		fmt.Fprintf(&b, "    <color name=\"%s\">%s</color>\n", name, value)
	}
	str("appName", r.AppName)
	str("launcherName", r.LauncherName)
	str("launchUrl", LaunchURL(r))
	str("assetStatements", AssetStatements(r.Host))
	color("statusBarColor", r.ThemeColor)
	color("statusBarColorDark", r.ThemeColor)
	color("navigationBarColor", r.NavigationColor)
	color("navigationBarColorDark", r.NavigationColor)
	color("navigationBarDividerColor", "#00000000")
	color("splashBackgroundColor", r.BackgroundColor)
	color("iconBackground", iconBackground(r))
	fmt.Fprintf(&b, "    <integer name=\"splashScreenFadeOutDuration\">%d</integer>\n", SplashFadeOutMillis)
	b.WriteString("</resources>\n")
	return []byte(b.String())
}

// AndroidString writes a value as an Android string resource reads it back:
// aapt2 takes a backslash, a quote or an apostrophe as an escape or a quote of its
// own, a leading @ or ? as a reference, and collapses runs of spaces; and the file
// is XML.
func AndroidString(s string) string {
	var b strings.Builder
	for i, c := range s {
		switch c {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\'':
			b.WriteString(`\'`)
		case '\n':
			b.WriteString(`\n`)
		case '\t':
			b.WriteString(`\t`)
		case '@', '?':
			if i == 0 {
				b.WriteByte('\\')
			}
			b.WriteRune(c)
		case ' ':
			// Only one space in a row survives aapt2; the others are written as
			// escapes, which it keeps.
			if i > 0 && s[i-1] == ' ' {
				b.WriteString(`\u0020`)
			} else {
				b.WriteByte(' ')
			}
		default:
			b.WriteRune(c)
		}
	}
	var x strings.Builder
	_ = xml.EscapeText(&x, []byte(b.String()))
	return x.String()
}

// properties writes Java properties every reader takes alike: ASCII only, each
// character a properties file reads as its own syntax escaped.
func properties(kv [][2]string) []byte {
	var b strings.Builder
	b.WriteString("# Written by RAK's Android service for this one build.\n")
	for _, p := range kv {
		b.WriteString(propertiesEscape(p[0], true))
		b.WriteByte('=')
		b.WriteString(propertiesEscape(p[1], false))
		b.WriteByte('\n')
	}
	return []byte(b.String())
}

func propertiesEscape(s string, key bool) string {
	var b strings.Builder
	for i, c := range s {
		switch {
		case c == '\\':
			b.WriteString(`\\`)
		case c == '\n':
			b.WriteString(`\n`)
		case c == '\r':
			b.WriteString(`\r`)
		case c == '\t':
			b.WriteString(`\t`)
		case c == '\f':
			b.WriteString(`\f`)
		case c == '=' || c == ':' || c == '#' || c == '!':
			b.WriteByte('\\')
			b.WriteRune(c)
		case c == ' ' && (key || i == 0):
			b.WriteString(`\ `)
		case c < 0x20 || c > 0x7e:
			for _, u := range utf16Units(c) {
				fmt.Fprintf(&b, `\u%04X`, u)
			}
		default:
			b.WriteRune(c)
		}
	}
	return b.String()
}

func utf16Units(c rune) []uint16 {
	if c < 0x10000 {
		return []uint16{uint16(c)}
	}
	c -= 0x10000
	return []uint16{uint16(0xD800 + (c >> 10)), uint16(0xDC00 + (c & 0x3FF))}
}

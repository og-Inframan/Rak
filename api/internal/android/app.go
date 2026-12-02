package android

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// What an app is named, and the limits the Android service and Play hold
// names to.
const (
	// PackagePrefix begins every package RAK names an app (the customer may
	// name another until the first download).
	PackagePrefix = "live.inframan."
	// MaxPackage is the longest package Play takes.
	MaxPackage = 150
	// MaxAppName is the longest store and system name, MaxLauncherName the
	// longest name under the icon, in characters.
	MaxAppName      = 50
	MaxLauncherName = 30
	// MaxVersionCode is the highest version code Play takes.
	MaxVersionCode = 2100000000
	// FirstVersionName is an app's first version's name.
	FirstVersionName = "1.0.0"
	// MaxIcon is the largest icon passed to the service, which takes an SVG
	// under 1 MiB.
	MaxIcon = 1<<20 - 1
)

// The site's file that says the app is its own, as committed to the app's
// repository and as Chrome reads it.
const (
	AssetLinksPath   = "frontend/public/.well-known/assetlinks.json"
	AssetLinksServed = "/.well-known/assetlinks.json"
	// The live app's files an Android app is made from.
	ManifestServed = "/manifest.webmanifest"
	IconServed     = "/favicon.svg"
	// MainAppIcons is the main app's folder of its own icons on the site,
	// which every address serves: an app's are under its name.
	MainAppIcons = "main"
)

// AppManifestServed and AppIconServed are the manifest and the logo of one
// of a project's apps on its site (the template's .rak/icons.sh writes
// them, one folder an app: MainAppIcons for the main app, else the app's
// name), served at every address of the project, whichever app's it is.
func AppManifestServed(app string) string { return "/icons/" + appIcons(app) + "/manifest.webmanifest" }
func AppIconServed(app string) string     { return "/icons/" + appIcons(app) + "/logo.svg" }

func appIcons(app string) string {
	if app == "" {
		return MainAppIcons
	}
	return app
}

// IconFingerprint is what an Android app's icon is kept as (store's
// AndroidApp.Icon): the first 16 hex of the sha256 of the logo it was
// given, or "letter" for none, which the service draws a letter for.
func IconFingerprint(svg string) string {
	if svg == "" {
		return "letter"
	}
	sum := sha256.Sum256([]byte(svg))
	return hex.EncodeToString(sum[:8])
}

// Neutral colours, for an app whose manifest and palette say none.
const (
	NeutralTheme      = "#1c1917"
	NeutralBackground = "#ffffff"
)

var packageRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*(\.[A-Za-z][A-Za-z0-9_]*)+$`)

// javaWords are Java's keywords and literals, which no segment of a package
// may be: the app's code is built in its package.
var javaWords = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`abstract assert boolean break byte case catch char class const continue
		default do double else enum extends final finally float for goto if implements import instanceof int
		interface long native new package private protected public return short static strictfp super switch
		synchronized this throw throws transient try void volatile while true false null`) {
		javaWords[w] = true
	}
}

// reservedPackages begin packages Play takes from no one.
var reservedPackages = []string{"com.example", "com.android", "com.google", "android"}

// PackageProblem is why id is no package Play takes, "" where it is one:
// two segments or more, each a letter then letters, digits or underscores,
// none of Java's words, 150 characters at most.
func PackageProblem(id string) string {
	switch {
	case id == "":
		return "A package name is needed, such as live.inframan.yourapp."
	case len(id) > MaxPackage:
		return fmt.Sprintf("A package name is %d characters at most.", MaxPackage)
	case !packageRe.MatchString(id):
		return "A package name is two words or more, each a letter then letters, digits or underscores, " +
			"with a dot between, such as live.inframan.yourapp."
	}
	for _, seg := range strings.Split(id, ".") {
		if javaWords[seg] {
			return fmt.Sprintf("%q cannot be part of a package name: Android apps are built in their package, and it is a word of Java's.", seg)
		}
	}
	for _, r := range reservedPackages {
		if id == r || strings.HasPrefix(id, r+".") {
			return fmt.Sprintf("Google Play takes no package that begins with %s.", r)
		}
	}
	return ""
}

// DefaultPackage is the package RAK names a project's app: PackagePrefix and
// its slug with the hyphens taken out.
func DefaultPackage(slug string) string {
	seg := strings.ReplaceAll(strings.ToLower(slug), "-", "")
	var b strings.Builder
	for _, r := range seg {
		if r < 128 && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
			b.WriteRune(r)
		}
	}
	seg = b.String()
	if seg == "" || !unicode.IsLetter(rune(seg[0])) || javaWords[seg] {
		seg = "app" + seg
	}
	if max := MaxPackage - len(PackagePrefix); len(seg) > max {
		seg = seg[:max]
	}
	return PackagePrefix + seg
}

// AppPackage is the package RAK names the Android app of one of a project's
// apps besides its main one (docs/plans/several-apps.md): the main app's
// package and the app's name after it (live.inframan.apnidukaan.partner),
// the name given "app" after it where it is one of Java's words, and the
// main app's package cut where the two together are longer than Play takes.
// An app's name is lower-case letters and digits, a letter first.
func AppPackage(mainPackage, app string) string {
	seg := strings.ToLower(app)
	if javaWords[seg] {
		seg += "app"
	}
	base := mainPackage
	if max := MaxPackage - len(seg) - 1; len(base) > max {
		base = strings.TrimRight(base[:max], ".")
	}
	pkg := base + "." + seg
	if PackageProblem(pkg) != "" {
		// What the main app's was cut to is no package (it ends in a word of
		// Java's): RAK's own, of the app alone.
		return DefaultPackage(seg)
	}
	return pkg
}

// Name is s as an app's name: its whitespace one space, no control
// character, cut to max characters.
func Name(s string, max int) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case unicode.IsSpace(r):
			b.WriteRune(' ')
		case unicode.IsControl(r) || r == utf8.RuneError:
		default:
			b.WriteRune(r)
		}
	}
	s = strings.Join(strings.Fields(b.String()), " ")
	if r := []rune(s); len(r) > max {
		s = strings.TrimSpace(string(r[:max]))
	}
	return s
}

// NameProblem is why name, as given, is no app's name of at most max
// characters; "" where it is one.
func NameProblem(name string, max int, what string) string {
	clean := Name(name, max+1)
	switch {
	case clean == "":
		return fmt.Sprintf("The %s is needed.", what)
	case utf8.RuneCountInString(clean) > max:
		return fmt.Sprintf("The %s is %d characters at most.", what, max)
	}
	return ""
}

// NormalizeFingerprint is a certificate's SHA-256 as RAK keeps it: 32 bytes
// of upper-case hex with a colon between each. It is read with colons or
// without, in either case; "" is "" (none).
func NormalizeFingerprint(s string) (string, error) {
	s = strings.NewReplacer(":", "", " ", "", "\t", "").Replace(strings.TrimSpace(s))
	if s == "" {
		return "", nil
	}
	raw, err := hex.DecodeString(s)
	if err != nil || len(raw) != 32 {
		return "", fmt.Errorf("a SHA-256 fingerprint is 32 bytes in hex, such as AB:CD:… (64 digits)")
	}
	parts := make([]string, len(raw))
	for i, b := range raw {
		parts[i] = fmt.Sprintf("%02X", b)
	}
	return strings.Join(parts, ":"), nil
}

// NextVersion is the version after code and name: the code one up, and the
// name's last number one up ("1.0.9" → "1.0.10"). An error where the code is
// Play's highest.
func NextVersion(code int, name string) (int, string, error) {
	if code >= MaxVersionCode {
		return 0, "", fmt.Errorf("the version code is %d, the highest Google Play takes", code)
	}
	if code < 1 {
		code = 0
	}
	parts := strings.Split(name, ".")
	last, err := strconv.Atoi(parts[len(parts)-1])
	switch {
	case name == "":
		name = FirstVersionName
	case err != nil || last < 0:
		name += ".1"
	default:
		parts[len(parts)-1] = strconv.Itoa(last + 1)
		name = strings.Join(parts, ".")
	}
	return code + 1, name, nil
}

// statement is a Digital Asset Links statement of an Android app.
type statement struct {
	Relation []string `json:"relation"`
	Target   struct {
		Namespace    string   `json:"namespace"`
		PackageName  string   `json:"package_name"`
		Fingerprints []string `json:"sha256_cert_fingerprints"`
	} `json:"target"`
}

// handleAllURLs is the relation that lets an app open the site's pages as
// its own, as a TWA does.
const handleAllURLs = "delegate_permission/common.handle_all_urls"

// AssetLinks is the site's assetlinks.json: the app of packageID, signed by
// any of fingerprints, is the site's own.
func AssetLinks(packageID string, fingerprints []string) []byte {
	return AssetLinksOf([]AssetLinksApp{{PackageID: packageID, Fingerprints: fingerprints}})
}

// AssetLinksApp is an Android app a site's assetlinks.json names: its
// package, and the certificates it is signed by.
type AssetLinksApp struct {
	PackageID    string
	Fingerprints []string
}

// AssetLinksOf is the site's assetlinks.json naming each of apps as the
// site's own, in their order: every Android app of a project of several
// apps, whose addresses all serve the same frontend
// (docs/plans/several-apps.md). Of one app it is AssetLinks.
func AssetLinksOf(apps []AssetLinksApp) []byte {
	sts := make([]statement, 0, len(apps))
	for _, a := range apps {
		var st statement
		st.Relation = []string{handleAllURLs}
		st.Target.Namespace = "android_app"
		st.Target.PackageName = a.PackageID
		st.Target.Fingerprints = append([]string{}, a.Fingerprints...)
		sts = append(sts, st)
	}
	raw, err := json.MarshalIndent(sts, "", "  ")
	if err != nil {
		panic(err)
	}
	return append(raw, '\n')
}

// AssetLinksName says the assetlinks.json raw names the app of packageID
// with every one of fingerprints, as Chrome reads it.
func AssetLinksName(raw []byte, packageID string, fingerprints []string) bool {
	if len(fingerprints) == 0 {
		return false
	}
	var sts []statement
	if err := json.Unmarshal(raw, &sts); err != nil {
		return false
	}
	have := map[string]bool{}
	for _, st := range sts {
		if st.Target.Namespace != "android_app" || st.Target.PackageName != packageID || !contains(st.Relation, handleAllURLs) {
			continue
		}
		for _, f := range st.Target.Fingerprints {
			if n, err := NormalizeFingerprint(f); err == nil {
				have[n] = true
			}
		}
	}
	for _, f := range fingerprints {
		if !have[f] {
			return false
		}
	}
	return true
}

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

// Manifest is what a web app's manifest.webmanifest says of it.
type Manifest struct {
	Name            string `json:"name"`
	ShortName       string `json:"short_name"`
	ThemeColor      string `json:"theme_color"`
	BackgroundColor string `json:"background_color"`
}

// ParseManifest reads a web app's manifest; ok false for anything that is no
// JSON object (a missing file the app answers with its page).
func ParseManifest(raw []byte) (Manifest, bool) {
	var m Manifest
	raw = bytes.TrimPrefix(bytes.TrimSpace(raw), []byte("\xef\xbb\xbf"))
	if len(raw) == 0 || raw[0] != '{' || json.Unmarshal(raw, &m) != nil {
		return Manifest{}, false
	}
	return m, true
}

var colorRe = regexp.MustCompile(`^#([0-9a-fA-F]{3}|[0-9a-fA-F]{6})$`)

// Color is a colour as the service takes it, #rrggbb in lower case: read
// from #rgb or #rrggbb; ok false for anything else.
func Color(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if !colorRe.MatchString(s) {
		return "", false
	}
	s = strings.ToLower(s)
	if len(s) == 4 {
		s = "#" + string([]byte{s[1], s[1], s[2], s[2], s[3], s[3]})
	}
	return s, true
}

// IsSVG says raw is an SVG image, not a page an app answers for a file it
// does not have.
func IsSVG(raw []byte) bool {
	raw = bytes.TrimPrefix(bytes.TrimSpace(raw), []byte("\xef\xbb\xbf"))
	if len(raw) == 0 || len(raw) > MaxIcon || !utf8.Valid(raw) {
		return false
	}
	head := strings.ToLower(string(raw[:min(len(raw), 512)]))
	if !strings.HasPrefix(head, "<svg") && !strings.HasPrefix(head, "<?xml") && !strings.HasPrefix(head, "<!--") {
		return false
	}
	return bytes.Contains(bytes.ToLower(raw), []byte("<svg")) && !strings.Contains(head, "<html")
}

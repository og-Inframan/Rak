// Package twa packages a live web app as a Trusted Web Activity: a fixed Android
// project (the one Google's Bubblewrap generates, with androidbrowserhelper's
// LauncherActivity) filled with one app's name, address, colours, version and icons,
// built by Gradle offline and signed with the app's upload key.
package twa

import (
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"image/png"
	"io"
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Kinds of file a build makes.
const (
	KindAPK = "apk" // an APK, to install on a phone
	KindAAB = "aab" // an Android App Bundle, for the Play Console
)

// Limits of a request's fields.
const (
	MaxAppName      = 50
	MaxLauncherName = 30
	MaxVersionName  = 50
	MaxVersionCode  = 2100000000 // Play's own maximum
	MaxIconBytes    = 1 << 20    // an SVG or a PNG, as given
	MaxKeystore     = 64 << 10
	MaxStartPath    = 1000
	MinIconPixels   = 48
	MaxIconPixels   = 4096
	MaxPackageID    = 150
)

// Request is one build: POST /v1/build's body.
type Request struct {
	Kind            string  `json:"kind"`
	PackageID       string  `json:"package_id"`
	AppName         string  `json:"app_name"`
	LauncherName    string  `json:"launcher_name"`
	Host            string  `json:"host"`
	StartPath       string  `json:"start_path"`
	ThemeColor      string  `json:"theme_color"`
	BackgroundColor string  `json:"background_color"`
	NavigationColor string  `json:"navigation_color,omitempty"` // the background colour unless given
	IconSVG         string  `json:"icon_svg,omitempty"`
	IconPNG         string  `json:"icon_png,omitempty"` // base64
	VersionCode     int64   `json:"version_code"`
	VersionName     string  `json:"version_name"`
	Signing         Signing `json:"signing"`

	// Decoded by Validate.
	iconPNG  []byte
	keystore []byte
}

// Signing is the upload key a build is signed with.
type Signing struct {
	P12      string `json:"p12"` // a PKCS#12 keystore, base64
	Password string `json:"password"`
	Alias    string `json:"alias"`
}

// Keystore is the request's keystore, decoded. Validate must have passed.
func (r *Request) Keystore() []byte { return r.keystore }

// FieldError is one field a request has wrong.
type FieldError struct {
	Field   string
	Message string
}

// InvalidError is every field a request has wrong: a 400 invalid.
type InvalidError struct{ Fields []FieldError }

func (e *InvalidError) Error() string {
	parts := make([]string, len(e.Fields))
	for i, f := range e.Fields {
		parts[i] = f.Field + ": " + f.Message
	}
	return strings.Join(parts, "; ")
}

// Invalid is an InvalidError of one field.
func Invalid(field, format string, args ...any) *InvalidError {
	return &InvalidError{Fields: []FieldError{{Field: field, Message: fmt.Sprintf(format, args...)}}}
}

// Validate checks every field and puts the request in the form the build writes:
// the host and colours in lower case, an empty start path as "/", the navigation
// colour the background's where none is given, the PNG and keystore decoded. Its
// error is an *InvalidError naming every field it refuses.
func (r *Request) Validate() error {
	var fields []FieldError
	bad := func(field, format string, args ...any) {
		fields = append(fields, FieldError{Field: field, Message: fmt.Sprintf(format, args...)})
	}

	switch r.Kind {
	case KindAPK, KindAAB:
	case "":
		bad("kind", `is required: "apk" or "aab"`)
	default:
		bad("kind", `must be "apk" or "aab"`)
	}

	if msg := PackageIDProblem(r.PackageID); msg != "" {
		bad("package_id", "%s", msg)
	}
	if msg := nameProblem(r.AppName, MaxAppName); msg != "" {
		bad("app_name", "%s", msg)
	}
	if msg := nameProblem(r.LauncherName, MaxLauncherName); msg != "" {
		bad("launcher_name", "%s", msg)
	}

	r.Host = strings.ToLower(r.Host)
	if msg := HostProblem(r.Host); msg != "" {
		bad("host", "%s", msg)
	}
	if r.StartPath == "" {
		r.StartPath = "/"
	}
	if msg := startPathProblem(r.StartPath); msg != "" {
		bad("start_path", "%s", msg)
	}

	for _, c := range []struct {
		field string
		value *string
	}{
		{"theme_color", &r.ThemeColor},
		{"background_color", &r.BackgroundColor},
		{"navigation_color", &r.NavigationColor},
	} {
		if c.field == "navigation_color" && *c.value == "" {
			continue
		}
		*c.value = strings.ToLower(*c.value)
		if !colorRE.MatchString(*c.value) {
			bad(c.field, "must be a colour written #rrggbb")
		}
	}
	if r.NavigationColor == "" {
		r.NavigationColor = r.BackgroundColor
	}

	switch {
	case r.IconSVG != "" && r.IconPNG != "":
		bad("icon_svg", "give icon_svg or icon_png, not both")
	case r.IconSVG != "":
		if msg := svgProblem(r.IconSVG); msg != "" {
			bad("icon_svg", "%s", msg)
		}
	case r.IconPNG != "":
		data, msg := pngIcon(r.IconPNG)
		if msg != "" {
			bad("icon_png", "%s", msg)
		}
		r.iconPNG = data
	}

	if r.VersionCode < 1 || r.VersionCode > MaxVersionCode {
		bad("version_code", "must be a whole number from 1 to %d", MaxVersionCode)
	}
	if msg := versionNameProblem(r.VersionName); msg != "" {
		bad("version_name", "%s", msg)
	}

	if r.Signing.P12 == "" {
		bad("signing.p12", "is required: the upload key's PKCS#12 keystore, base64")
	} else if data, err := decodeBase64(r.Signing.P12); err != nil {
		bad("signing.p12", "is not base64")
	} else if len(data) == 0 || len(data) > MaxKeystore {
		bad("signing.p12", "must be a keystore of at most %d KiB", MaxKeystore>>10)
	} else {
		r.keystore = data
	}
	if msg := PasswordProblem(r.Signing.Password); msg != "" {
		bad("signing.password", "%s", msg)
	}
	if r.Signing.Alias == "" {
		bad("signing.alias", "is required")
	} else if !aliasRE.MatchString(r.Signing.Alias) {
		bad("signing.alias", "must be 1 to 64 letters, digits, dots, hyphens or underscores")
	}

	if len(fields) > 0 {
		return &InvalidError{Fields: fields}
	}
	return nil
}

var (
	colorRE   = regexp.MustCompile(`^#[0-9a-f]{6}$`)
	aliasRE   = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
	segmentRE = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*$`)
	labelRE   = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
)

// javaKeywords cannot be a segment of a package name: Java's reserved words and its
// literals.
var javaKeywords = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`abstract assert boolean break byte case catch char class
		const continue default do double else enum extends final finally float for goto if
		implements import instanceof int interface long native new package private protected
		public return short static strictfp super switch synchronized this throw throws
		transient try void volatile while true false null _`) {
		javaKeywords[w] = true
	}
}

// PackageIDProblem says what is wrong with a package name as Google Play takes one,
// or "" for none: two segments or more, each a letter then letters, digits or
// underscores, none a Java keyword, at most 150 characters, and none of the prefixes
// Play refuses.
func PackageIDProblem(id string) string {
	if id == "" {
		return "is required, written like live.inframan.apnidukaan"
	}
	if len(id) > MaxPackageID {
		return fmt.Sprintf("must be at most %d characters", MaxPackageID)
	}
	segments := strings.Split(id, ".")
	if len(segments) < 2 {
		return "must have two parts or more, joined by dots, like live.inframan.apnidukaan"
	}
	for _, s := range segments {
		switch {
		case s == "":
			return "has an empty part between dots"
		case !segmentRE.MatchString(s):
			return fmt.Sprintf("part %q must start with a letter and hold only letters, digits and underscores", s)
		case javaKeywords[s]:
			return fmt.Sprintf("part %q is a Java keyword, which no package may hold", s)
		}
	}
	lower := strings.ToLower(id)
	for _, p := range []string{"com.example", "android", "com.android"} {
		if lower == p || strings.HasPrefix(lower, p+".") {
			return fmt.Sprintf("may not start with %s, which Google Play refuses", p)
		}
	}
	return ""
}

// HostProblem says what is wrong with a host name, or "" for none: lower-case DNS
// labels of letters, digits and hyphens, two or more, its last not all digits (an
// address is no site Digital Asset Links can name), no port.
func HostProblem(host string) string {
	if host == "" {
		return "is required: the live app's host name, with no scheme or path"
	}
	if strings.ContainsAny(host, ":/?#@ ") {
		return "must be a host name alone, with no scheme, port or path"
	}
	if len(host) > 253 {
		return "must be at most 253 characters"
	}
	labels := strings.Split(host, ".")
	if len(labels) < 2 {
		return "must be a full host name, like web-shop.example.com"
	}
	for _, l := range labels {
		if !labelRE.MatchString(l) {
			return fmt.Sprintf("part %q must be 1 to 63 letters, digits or hyphens, not starting or ending with a hyphen", l)
		}
	}
	if strings.Trim(labels[len(labels)-1], "0123456789") == "" {
		return "must be a host name, not an address"
	}
	return ""
}

func startPathProblem(p string) string {
	if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") {
		return `must be a path on the host, starting with one "/"`
	}
	if len(p) > MaxStartPath {
		return fmt.Sprintf("must be at most %d characters", MaxStartPath)
	}
	for _, c := range p {
		if c <= ' ' || c == 0x7f || c == '\\' || c > unicode.MaxASCII {
			return "must be written as a URL path, its spaces and other characters escaped"
		}
	}
	u, err := url.Parse("https://h.invalid" + p)
	if err != nil || u.Host != "h.invalid" {
		return "is not a URL path"
	}
	return ""
}

func nameProblem(name string, max int) string {
	if strings.TrimSpace(name) == "" {
		return "is required"
	}
	if !utf8.ValidString(name) {
		return "is not UTF-8"
	}
	if name != strings.TrimSpace(name) {
		return "must not start or end with a space"
	}
	if n := utf8.RuneCountInString(name); n > max {
		return fmt.Sprintf("must be at most %d characters (it is %d)", max, n)
	}
	for _, c := range name {
		if unicode.IsControl(c) || c == ' ' || c == ' ' {
			return "must be one line, with no control characters"
		}
	}
	return ""
}

func versionNameProblem(v string) string {
	if v == "" {
		return "is required, like 1.0.0"
	}
	if msg := nameProblem(v, MaxVersionName); msg != "" {
		return msg
	}
	return ""
}

// PasswordProblem says what is wrong with a keystore's password, or "" for none.
// keytool takes none shorter than 6 characters.
func PasswordProblem(p string) string {
	switch {
	case p == "":
		return "is required"
	case len(p) < 6 || len(p) > 128:
		return "must be 6 to 128 characters"
	}
	for _, c := range p {
		if c < ' ' || c == 0x7f || c > unicode.MaxASCII {
			return "must be printable ASCII"
		}
	}
	return ""
}

// svgProblem checks an SVG well enough to hand it to rsvg-convert: at most 1 MiB,
// XML whose root is <svg>, no entity declarations. rsvg-convert itself refuses
// what it cannot draw.
func svgProblem(s string) string {
	if len(s) > MaxIconBytes {
		return fmt.Sprintf("must be at most %d KiB", MaxIconBytes>>10)
	}
	if !utf8.ValidString(s) {
		return "is not UTF-8"
	}
	if strings.Contains(s, "<!ENTITY") {
		return "must not declare entities"
	}
	d := xml.NewDecoder(strings.NewReader(s))
	d.Strict = true
	root := false
	for {
		tok, err := d.Token()
		if err == io.EOF {
			if !root {
				return "has no <svg> element"
			}
			return ""
		}
		if err != nil {
			return "is not well-formed XML: " + err.Error()
		}
		if el, ok := tok.(xml.StartElement); ok && !root {
			root = true
			if el.Name.Local != "svg" {
				return fmt.Sprintf("must be an SVG: its root element is <%s>", el.Name.Local)
			}
			if el.Name.Space != "http://www.w3.org/2000/svg" {
				return `its <svg> must declare xmlns="http://www.w3.org/2000/svg"`
			}
		}
	}
}

func pngIcon(b64 string) ([]byte, string) {
	data, err := decodeBase64(b64)
	if err != nil {
		return nil, "is not base64"
	}
	if len(data) > MaxIconBytes {
		return nil, fmt.Sprintf("must be at most %d KiB", MaxIconBytes>>10)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, "is not a PNG"
	}
	if cfg.Width < MinIconPixels || cfg.Height < MinIconPixels {
		return nil, fmt.Sprintf("must be at least %d×%d pixels (it is %d×%d)", MinIconPixels, MinIconPixels, cfg.Width, cfg.Height)
	}
	if cfg.Width > MaxIconPixels || cfg.Height > MaxIconPixels {
		return nil, fmt.Sprintf("must be at most %d×%d pixels", MaxIconPixels, MaxIconPixels)
	}
	// Its pixels are read by rsvg-convert, which refuses a PNG it cannot draw.
	return data, ""
}

// decodeBase64 reads standard base64, padded or not, and ignores line breaks.
func decodeBase64(s string) ([]byte, error) {
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == ' ' || r == '\t' {
			return -1
		}
		return r
	}, s)
	if data, err := base64.StdEncoding.DecodeString(s); err == nil {
		return data, nil
	}
	return base64.RawStdEncoding.DecodeString(strings.TrimRight(s, "="))
}

package twa

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
)

func sample(t *testing.T) Request {
	t.Helper()
	return SampleRequest(KindAPK, []byte("a keystore's bytes"), "a-password", "upload")
}

func pngOf(t *testing.T, w, h int) string {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.NRGBA{R: 0x13, G: 0x6c, B: 0x3a, A: 0xff})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

func TestASampleRequestIsValidAndPutInForm(t *testing.T) {
	r := sample(t)
	r.Host = "Web-Shop.Example.COM"
	r.StartPath = ""
	r.ThemeColor = "#136C3A"
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	if r.Host != "web-shop.example.com" {
		t.Errorf("host %q, want it in lower case", r.Host)
	}
	if r.StartPath != "/" {
		t.Errorf("start path %q, want /", r.StartPath)
	}
	if r.ThemeColor != "#136c3a" {
		t.Errorf("theme colour %q, want it in lower case", r.ThemeColor)
	}
	if r.NavigationColor != r.BackgroundColor {
		t.Errorf("navigation colour %q, want the background's %q", r.NavigationColor, r.BackgroundColor)
	}
	if string(r.Keystore()) != "a keystore's bytes" {
		t.Errorf("keystore %q", r.Keystore())
	}
}

func TestValidateNamesEveryFieldItRefuses(t *testing.T) {
	r := Request{} // nothing at all
	err := r.Validate()
	var invalid *InvalidError
	if !errors.As(err, &invalid) {
		t.Fatalf("error %v, want an *InvalidError", err)
	}
	got := map[string]bool{}
	for _, f := range invalid.Fields {
		got[f.Field] = true
	}
	for _, want := range []string{"kind", "package_id", "app_name", "launcher_name", "host",
		"theme_color", "background_color", "version_code", "version_name",
		"signing.p12", "signing.password", "signing.alias"} {
		if !got[want] {
			t.Errorf("%s is not refused: %v", want, err)
		}
	}
	if got["start_path"] || got["icon_svg"] || got["navigation_color"] {
		t.Errorf("an optional field is refused: %v", err)
	}
}

func TestValidateRefuses(t *testing.T) {
	for _, tc := range []struct {
		name  string
		edit  func(*Request)
		field string
	}{
		{"kind", func(r *Request) { r.Kind = "ipa" }, "kind"},
		{"a one-part package", func(r *Request) { r.PackageID = "apnidukaan" }, "package_id"},
		{"a package part starting with a digit", func(r *Request) { r.PackageID = "live.inframan.24x7store" }, "package_id"},
		{"a hyphen in a package", func(r *Request) { r.PackageID = "live.inframan.apni-dukaan" }, "package_id"},
		{"a Java keyword in a package", func(r *Request) { r.PackageID = "live.inframan.new" }, "package_id"},
		{"com.example", func(r *Request) { r.PackageID = "com.example.shop" }, "package_id"},
		{"an empty package part", func(r *Request) { r.PackageID = "live..shop" }, "package_id"},
		{"a package too long", func(r *Request) { r.PackageID = "live.inframan." + strings.Repeat("a", 140) }, "package_id"},
		{"an app name too long", func(r *Request) { r.AppName = strings.Repeat("ऄ", 51) }, "app_name"},
		{"an app name of spaces", func(r *Request) { r.AppName = "   " }, "app_name"},
		{"an app name on two lines", func(r *Request) { r.AppName = "Apni\nDukaan" }, "app_name"},
		{"a launcher name too long", func(r *Request) { r.LauncherName = strings.Repeat("a", 31) }, "launcher_name"},
		{"a host with a scheme", func(r *Request) { r.Host = "https://shop.example.com" }, "host"},
		{"a host with a port", func(r *Request) { r.Host = "shop.example.com:8443" }, "host"},
		{"a host of one label", func(r *Request) { r.Host = "localhost" }, "host"},
		{"an address", func(r *Request) { r.Host = "10.1.2.3" }, "host"},
		{"a label starting with a hyphen", func(r *Request) { r.Host = "-shop.example.com" }, "host"},
		{"an underscore in a host", func(r *Request) { r.Host = "my_shop.example.com" }, "host"},
		{"a start path with no slash", func(r *Request) { r.StartPath = "home" }, "start_path"},
		{"a start path naming another host", func(r *Request) { r.StartPath = "//evil.example.com/" }, "start_path"},
		{"a start path with a space", func(r *Request) { r.StartPath = "/a b" }, "start_path"},
		{"a colour of three digits", func(r *Request) { r.ThemeColor = "#fff" }, "theme_color"},
		{"a colour by name", func(r *Request) { r.BackgroundColor = "white" }, "background_color"},
		{"a navigation colour", func(r *Request) { r.NavigationColor = "#12345g" }, "navigation_color"},
		{"both icons", func(r *Request) { r.IconPNG = pngOf(t, 64, 64) }, "icon_svg"},
		{"an SVG that is HTML", func(r *Request) { r.IconSVG = "<html><body/></html>" }, "icon_svg"},
		{"an SVG of no namespace", func(r *Request) { r.IconSVG = `<svg viewBox="0 0 1 1"/>` }, "icon_svg"},
		{"an SVG that is not XML", func(r *Request) { r.IconSVG = `<svg xmlns="http://www.w3.org/2000/svg"><g></svg>` }, "icon_svg"},
		{"an SVG declaring entities", func(r *Request) {
			r.IconSVG = `<!DOCTYPE svg [<!ENTITY a "aaaa">]><svg xmlns="http://www.w3.org/2000/svg">&a;</svg>`
		}, "icon_svg"},
		{"an SVG over 1 MiB", func(r *Request) {
			r.IconSVG = `<svg xmlns="http://www.w3.org/2000/svg">` + strings.Repeat(" ", MaxIconBytes) + `</svg>`
		}, "icon_svg"},
		{"a PNG not base64", func(r *Request) { r.IconSVG, r.IconPNG = "", "not base64!" }, "icon_png"},
		{"a PNG that is a JPEG", func(r *Request) {
			r.IconSVG, r.IconPNG = "", base64.StdEncoding.EncodeToString([]byte("\xff\xd8\xff\xe0 a JPEG"))
		}, "icon_png"},
		{"a PNG too small", func(r *Request) { r.IconSVG, r.IconPNG = "", pngOf(t, 32, 32) }, "icon_png"},
		{"version code 0", func(r *Request) { r.VersionCode = 0 }, "version_code"},
		{"version code past Play's", func(r *Request) { r.VersionCode = MaxVersionCode + 1 }, "version_code"},
		{"no version name", func(r *Request) { r.VersionName = "" }, "version_name"},
		{"no keystore", func(r *Request) { r.Signing.P12 = "" }, "signing.p12"},
		{"a keystore not base64", func(r *Request) { r.Signing.P12 = "%%%" }, "signing.p12"},
		{"a keystore too big", func(r *Request) {
			r.Signing.P12 = base64.StdEncoding.EncodeToString(make([]byte, MaxKeystore+1))
		}, "signing.p12"},
		{"a short password", func(r *Request) { r.Signing.Password = "12345" }, "signing.password"},
		{"a password past ASCII", func(r *Request) { r.Signing.Password = "pässwörd" }, "signing.password"},
		{"an alias with a space", func(r *Request) { r.Signing.Alias = "my key" }, "signing.alias"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := sample(t)
			tc.edit(&r)
			err := r.Validate()
			var invalid *InvalidError
			if !errors.As(err, &invalid) {
				t.Fatalf("error %v, want an *InvalidError", err)
			}
			if len(invalid.Fields) != 1 || invalid.Fields[0].Field != tc.field {
				t.Fatalf("refused %v, want %s alone", invalid, tc.field)
			}
		})
	}
}

func TestValidateTakes(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*Request)
	}{
		{"an AAB", func(r *Request) { r.Kind = KindAAB }},
		{"capitals and underscores in a package", func(r *Request) { r.PackageID = "Live.Inframan.Apni_Dukaan2" }},
		{"a package of 150 characters", func(r *Request) { r.PackageID = "live.inframan." + strings.Repeat("a", 136) }},
		{"a name of 50 characters past ASCII", func(r *Request) { r.AppName = strings.Repeat("दु", 25) }},
		{"a name with quotes and an ampersand", func(r *Request) { r.AppName = `Ram's "Kirana" & Co` }},
		{"a start path with a query", func(r *Request) { r.StartPath = "/shop?utm_source=android#top" }},
		{"a host of digits but its last label", func(r *Request) { r.Host = "123.example.in" }},
		{"version code 1", func(r *Request) { r.VersionCode = 1 }},
		{"version code at Play's maximum", func(r *Request) { r.VersionCode = MaxVersionCode }},
		{"a PNG icon", func(r *Request) { r.IconSVG, r.IconPNG = "", pngOf(t, 192, 192) }},
		{"no icon at all", func(r *Request) { r.IconSVG = "" }},
		{"an SVG with an XML declaration and a doctype", func(r *Request) {
			r.IconSVG = `<?xml version="1.0"?><!DOCTYPE svg PUBLIC "-//W3C//DTD SVG 1.1//EN" ` +
				`"http://www.w3.org/Graphics/SVG/1.1/DTD/svg11.dtd"><svg xmlns="http://www.w3.org/2000/svg"/>`
		}},
		{"a keystore in unpadded base64 with line breaks", func(r *Request) {
			r.Signing.P12 = strings.TrimRight(base64.StdEncoding.EncodeToString([]byte("0123456789")), "=")[:8] + "\n" +
				strings.TrimRight(base64.StdEncoding.EncodeToString([]byte("0123456789")), "=")[8:]
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := sample(t)
			tc.edit(&r)
			if err := r.Validate(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestInvalidErrorReadsAsOneMessage(t *testing.T) {
	err := &InvalidError{Fields: []FieldError{{"host", "is required"}, {"kind", "must be apk"}}}
	if got, want := err.Error(), "host: is required; kind: must be apk"; got != want {
		t.Errorf("%q, want %q", got, want)
	}
}

func TestAPNGPastTheLargestIconIsRefused(t *testing.T) {
	r := sample(t)
	r.IconSVG, r.IconPNG = "", pngOf(t, MaxIconPixels+1, 48)
	var invalid *InvalidError
	if err := r.Validate(); !errors.As(err, &invalid) || invalid.Fields[0].Field != "icon_png" {
		t.Fatalf("%v", err)
	}
}

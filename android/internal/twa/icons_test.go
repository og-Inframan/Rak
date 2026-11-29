package twa

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestFirstLetter(t *testing.T) {
	for in, want := range map[string]string{
		"Apni Dukaan":   "A",
		"apni dukaan":   "A",
		"  9to5 Mart":   "9",
		"· Sidhpura":    "S",
		"दुकान":         "दु", // the consonant with its vowel sign
		"ěšťastná":      "Ě",
		"'Ram's' Store": "R",
		"!!!":           "",
		"":              "",
	} {
		if got := FirstLetter(in); got != want {
			t.Errorf("FirstLetter(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestInkOn(t *testing.T) {
	for bg, want := range map[string]string{
		"#136c3a": "#ffffff",
		"#000000": "#ffffff",
		"#1c1917": "#ffffff",
		"#fbf8f1": "#1f1f1f",
		"#ffff00": "#1f1f1f",
		"#ffffff": "#1f1f1f",
	} {
		if got := InkOn(bg); got != want {
			t.Errorf("InkOn(%s) = %s, want %s", bg, got, want)
		}
	}
}

func TestLetterIcon(t *testing.T) {
	icon := LetterIcon("!!", "<b> Shop", "#136c3a")
	if icon.Source != nil || icon.Background != "#136c3a" {
		t.Fatalf("%+v", icon)
	}
	full, fg := string(icon.Full), string(icon.Foreground)
	if !strings.Contains(full, `fill="#136c3a"`) || !strings.Contains(full, `>B</text>`) {
		t.Errorf("full icon %s", full)
	}
	if strings.Contains(fg, "<rect") || !strings.Contains(fg, `>B</text>`) || !strings.Contains(fg, `viewBox="0 0 108 108"`) {
		t.Errorf("foreground %s", fg)
	}
	if got := FirstLetter(""); got != "" {
		t.Fatal(got)
	}
	if !strings.Contains(string(LetterIcon("", "", "#000000").Full), ">A</text>") {
		t.Error("a name with no letter is not drawn as A")
	}
}

func TestAPNGIconIsDrawnAsAnSVGOfItsOwnSize(t *testing.T) {
	r := sample(t)
	r.IconSVG, r.IconPNG = "", pngOf(t, 96, 64)
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	src := string(IconFor(&r).Source)
	if !strings.Contains(src, `viewBox="0 0 96 64"`) || !strings.Contains(src, "data:image/png;base64,") {
		t.Errorf("%.200s", src)
	}
}

func renderer(t *testing.T) Renderer {
	t.Helper()
	if _, err := exec.LookPath("rsvg-convert"); err != nil {
		t.Skip("rsvg-convert is not installed")
	}
	return Renderer{}
}

func TestWriteIconsDrawsEveryDensity(t *testing.T) {
	rd := renderer(t)
	for _, tc := range []struct {
		name string
		edit func(*Request)
	}{
		{"svg", func(*Request) {}},
		{"png", func(r *Request) { r.IconSVG, r.IconPNG = "", pngOf(t, 100, 100) }},
		{"letter", func(r *Request) { r.IconSVG = "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := sample(t)
			tc.edit(&r)
			if err := r.Validate(); err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			if err := rd.WriteIcons(context.Background(), dir, &r); err != nil {
				t.Fatal(err)
			}
			want := map[string]int{PlayStoreIcon: 512}
			for _, d := range []struct {
				name                 string
				launcher, fg, splash int
			}{
				{"mdpi", 48, 108, 200}, {"hdpi", 72, 162, 300}, {"xhdpi", 96, 216, 400},
				{"xxhdpi", 144, 324, 600}, {"xxxhdpi", 192, 432, 800},
			} {
				want[filepath.Join(ResDir, "mipmap-"+d.name, "ic_launcher.png")] = d.launcher
				want[filepath.Join(ResDir, "mipmap-"+d.name, "ic_launcher_foreground.png")] = d.fg
				want[filepath.Join(ResDir, "drawable-"+d.name, "splash.png")] = d.splash
			}
			for path, size := range want {
				img := decodePNG(t, filepath.Join(dir, path))
				if b := img.Bounds(); b.Dx() != size || b.Dy() != size {
					t.Errorf("%s is %dx%d, want %d", path, b.Dx(), b.Dy(), size)
				}
			}

			fg := decodePNG(t, filepath.Join(dir, ResDir, "mipmap-xxxhdpi", "ic_launcher_foreground.png"))
			if _, _, _, a := fg.At(4, 4).RGBA(); a != 0 {
				t.Error("the adaptive foreground's corner is not transparent: the icon is not inside the safe circle")
			}
			if _, _, _, a := fg.At(216, 216).RGBA(); a == 0 && tc.name != "letter" {
				t.Error("the adaptive foreground's middle is transparent")
			}
			store := decodePNG(t, filepath.Join(dir, PlayStoreIcon))
			if _, _, _, a := store.At(2, 2).RGBA(); a != 0xffff {
				t.Error("the Play Store icon is not full bleed")
			}
		})
	}
}

func TestCheckRefusesAnIconThatDrawsNothing(t *testing.T) {
	rd := renderer(t)
	for name, svg := range map[string]string{
		"only a file it links to": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10">` +
			`<image href="file:///etc/hostname" width="10" height="10"/></svg>`,
		"all transparent": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10">` +
			`<rect width="10" height="10" fill="none"/></svg>`,
		"no size": `<svg xmlns="http://www.w3.org/2000/svg" width="0" height="0"/>`,
	} {
		t.Run(name, func(t *testing.T) {
			r := sample(t)
			r.IconSVG = svg
			if err := r.Validate(); err != nil {
				t.Fatal(err)
			}
			err := rd.Check(context.Background(), &r)
			var invalid *InvalidError
			if !errors.As(err, &invalid) || invalid.Fields[0].Field != "icon_svg" {
				t.Fatalf("Check = %v, want icon_svg refused", err)
			}
		})
	}
	r := sample(t)
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	if err := rd.Check(context.Background(), &r); err != nil {
		t.Errorf("RAK's favicon refused: %v", err)
	}
}

func decodePNG(t *testing.T, path string) image.Image {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return img
}

func TestCheckRefusesABrokenPNG(t *testing.T) {
	rd := renderer(t)
	data, _ := base64.StdEncoding.DecodeString(pngOf(t, 64, 64))
	r := sample(t)
	r.IconSVG, r.IconPNG = "", base64.StdEncoding.EncodeToString(data[:len(data)/2]) // its header, half its pixels
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	var invalid *InvalidError
	if err := rd.Check(context.Background(), &r); !errors.As(err, &invalid) || invalid.Fields[0].Field != "icon_png" {
		t.Fatalf("Check = %v, want icon_png refused", err)
	}
}

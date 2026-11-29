package twa

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
)

// Density is one of Android's screen densities and its pixels per dp.
type Density struct {
	Name  string
	Scale float64
}

// Densities are the ones every icon is drawn for.
var Densities = []Density{
	{"mdpi", 1}, {"hdpi", 1.5}, {"xhdpi", 2}, {"xxhdpi", 3}, {"xxxhdpi", 4},
}

// Sizes, in dp, of what is drawn from the icon.
const (
	LauncherDP  = 48  // the icon of Android 7, ic_launcher.png
	AdaptiveDP  = 108 // an adaptive icon's layers, of which a launcher shows the middle 72 dp
	SplashDP    = 200 // the image of the splash screen
	PlayStorePx = 512 // the Play Store listing's icon

	// A given icon is drawn on the adaptive foreground in a square of half its
	// side, 54 of 108 dp: a rounded square of that size stays inside the circle of
	// 66 dp that no launcher's mask cuts into.
	adaptiveContent = 0.5
)

// Icon is what a build's icons are drawn from.
type Icon struct {
	// Source is the request's own icon: its SVG, or an SVG of its PNG. It is drawn
	// whole for the launcher icon of Android 7 and the splash screen, and in the
	// middle of the adaptive icon's foreground.
	Source []byte
	// A letter icon has no source but two SVGs of its own: the letter on the theme
	// colour (Full), and the letter alone on a 108 dp canvas (Foreground).
	Full, Foreground []byte
	// Background is the adaptive icon's background colour, #rrggbb.
	Background string
}

// IconFor is the icon a request is drawn from: its SVG, its PNG, or the first
// letter of its launcher name on its theme colour.
func IconFor(r *Request) Icon {
	switch {
	case r.IconSVG != "":
		return Icon{Source: []byte(r.IconSVG), Background: r.BackgroundColor}
	case len(r.iconPNG) > 0:
		return Icon{Source: pngSVG(r.iconPNG), Background: r.BackgroundColor}
	default:
		return LetterIcon(r.LauncherName, r.AppName, r.ThemeColor)
	}
}

func iconBackground(r *Request) string { return IconFor(r).Background }

// pngSVG is an SVG of a PNG at its own size, so rsvg-convert scales it as it
// scales an SVG.
func pngSVG(data []byte) []byte {
	cfg, _ := png.DecodeConfig(bytes.NewReader(data))
	return []byte(fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d">`+
		`<image href="data:image/png;base64,%s" x="0" y="0" width="%d" height="%d"/></svg>`,
		cfg.Width, cfg.Height, base64.StdEncoding.EncodeToString(data), cfg.Width, cfg.Height))
}

// LetterIcon is an icon of a name's first letter: white or near-black, whichever
// reads better, on the theme colour. Its adaptive foreground is the letter alone.
func LetterIcon(name, fallback, theme string) Icon {
	letter := FirstLetter(name)
	if letter == "" {
		letter = FirstLetter(fallback)
	}
	if letter == "" {
		letter = "A"
	}
	ink := InkOn(theme)
	text := func(size, center float64) string {
		// y is the baseline: a capital is about 0.73 em high in DejaVu Sans Bold.
		return fmt.Sprintf(`<text x="%s" y="%s" text-anchor="middle" font-family="DejaVu Sans, sans-serif" `+
			`font-weight="bold" font-size="%s" fill="%s">%s</text>`,
			num(center), num(center+0.365*size), num(size), ink, xmlText(letter))
	}
	full := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100">` +
		fmt.Sprintf(`<rect width="100" height="100" rx="22" fill="%s"/>`, theme) +
		text(56, 50) + `</svg>`
	fg := fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d">`, AdaptiveDP, AdaptiveDP) +
		text(52, AdaptiveDP/2) + `</svg>`
	return Icon{Full: []byte(full), Foreground: []byte(fg), Background: theme}
}

// FirstLetter is a name's first letter or digit, in capitals where its script
// has them, with the marks written over or under it (a Devanagari vowel sign).
func FirstLetter(name string) string {
	runes := []rune(name)
	for i, c := range runes {
		if !unicode.IsLetter(c) && !unicode.IsDigit(c) {
			continue
		}
		var b strings.Builder
		b.WriteRune(unicode.ToUpper(c))
		for _, m := range runes[i+1:] {
			if !unicode.In(m, unicode.Mn, unicode.Mc) {
				break
			}
			b.WriteRune(m)
		}
		return b.String()
	}
	return ""
}

// InkOn is the colour a letter is written in on a background: white, or
// near-black where that has the higher contrast (WCAG's ratio).
func InkOn(background string) string {
	const dark = "#1f1f1f"
	bg := luminance(background)
	onWhite := 1.05 / (bg + 0.05)
	onDark := (bg + 0.05) / (luminance(dark) + 0.05)
	if onWhite >= onDark {
		return "#ffffff"
	}
	return dark
}

func luminance(hex string) float64 {
	v, err := strconv.ParseUint(strings.TrimPrefix(hex, "#"), 16, 32)
	if err != nil {
		return 0
	}
	channel := func(c uint64) float64 {
		s := float64(c) / 255
		if s <= 0.04045 {
			return s / 12.92
		}
		return math.Pow((s+0.055)/1.055, 2.4)
	}
	return 0.2126*channel(v>>16&0xff) + 0.7152*channel(v>>8&0xff) + 0.0722*channel(v&0xff)
}

func parseColor(hex string) color.NRGBA {
	v, _ := strconv.ParseUint(strings.TrimPrefix(hex, "#"), 16, 32)
	return color.NRGBA{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 0xff}
}

func num(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

func xmlText(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

// Renderer draws icons with rsvg-convert.
type Renderer struct {
	Command string // rsvg-convert, unless set
}

func (rd Renderer) command() string {
	if rd.Command != "" {
		return rd.Command
	}
	return "rsvg-convert"
}

// Render draws an SVG within a size×size square, keeping its aspect: a square
// SVG fills it. The SVG comes on standard input, so it has no base file and
// rsvg-convert loads nothing it names but data: URIs.
func (rd Renderer) Render(ctx context.Context, svg []byte, size int) (image.Image, error) {
	cmd := exec.CommandContext(ctx, rd.command(), "--format=png", "--keep-aspect-ratio",
		"--width="+strconv.Itoa(size), "--height="+strconv.Itoa(size), "-")
	cmd.Stdin = bytes.NewReader(svg)
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		if i := strings.IndexByte(msg, '\n'); i > 0 {
			msg = msg[:i]
		}
		return nil, errors.New(msg)
	}
	img, err := png.Decode(&out)
	if err != nil {
		return nil, fmt.Errorf("rsvg-convert's PNG: %w", err)
	}
	return img, nil
}

// Check draws a request's own SVG or PNG once, small, and refuses one that
// rsvg-convert cannot draw or that draws nothing: an *InvalidError.
func (rd Renderer) Check(ctx context.Context, r *Request) error {
	field := "icon_svg"
	if r.IconSVG == "" {
		if len(r.iconPNG) == 0 {
			return nil
		}
		field = "icon_png"
	}
	img, err := rd.Render(ctx, IconFor(r).Source, 64)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return Invalid(field, "could not be drawn: %s", err)
	}
	if !drawsAnything(img) {
		return Invalid(field, "draws nothing: everything in it is transparent, or in a file it links to")
	}
	return nil
}

func drawsAnything(img image.Image) bool {
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if _, _, _, a := img.At(x, y).RGBA(); a != 0 {
				return true
			}
		}
	}
	return false
}

// Full draws the icon whole on a transparent size×size square.
func (rd Renderer) Full(ctx context.Context, icon Icon, size int) (image.Image, error) {
	if icon.Source == nil {
		return rd.Render(ctx, icon.Full, size)
	}
	return rd.place(ctx, icon.Source, size, size)
}

// AdaptiveForeground draws the adaptive icon's foreground, size×size for 108 dp.
func (rd Renderer) AdaptiveForeground(ctx context.Context, icon Icon, size int) (image.Image, error) {
	if icon.Source == nil {
		return rd.Render(ctx, icon.Foreground, size)
	}
	return rd.place(ctx, icon.Source, size, int(math.Round(float64(size)*adaptiveContent)))
}

// PlayStore draws the adaptive icon flattened, full bleed, as Android Studio
// makes the Play Store's icon: Play rounds its corners itself.
func (rd Renderer) PlayStore(ctx context.Context, icon Icon, size int) (image.Image, error) {
	fg, err := rd.AdaptiveForeground(ctx, icon, size)
	if err != nil {
		return nil, err
	}
	bg := parseColor(icon.Background)
	canvas := image.NewNRGBA(image.Rect(0, 0, size, size))
	draw.Draw(canvas, canvas.Bounds(), &image.Uniform{C: bg}, image.Point{}, draw.Src)
	draw.Draw(canvas, canvas.Bounds(), fg, fg.Bounds().Min, draw.Over)
	return canvas, nil
}

// place draws an SVG within a box×box square in the middle of a size×size canvas,
// at the box's own size, so nothing is scaled after it is drawn.
func (rd Renderer) place(ctx context.Context, svg []byte, size, box int) (image.Image, error) {
	img, err := rd.Render(ctx, svg, box)
	if err != nil {
		return nil, err
	}
	canvas := image.NewNRGBA(image.Rect(0, 0, size, size))
	b := img.Bounds()
	at := image.Pt((size-b.Dx())/2, (size-b.Dy())/2)
	draw.Draw(canvas, image.Rectangle{Min: at, Max: at.Add(b.Size())}, img, b.Min, draw.Over)
	return canvas, nil
}

// WriteIcons draws the request's icon into the project at dir: the launcher icon
// and the adaptive icon's foreground at every density, the splash image, and the
// Play Store's 512 px icon (kept in the project, as Android Studio keeps it, not
// in the app).
func (rd Renderer) WriteIcons(ctx context.Context, dir string, r *Request) error {
	icon := IconFor(r)
	type job struct {
		path string
		draw func(context.Context, Icon, int) (image.Image, error)
		size int
	}
	var jobs []job
	for _, d := range Densities {
		px := func(dp int) int { return int(math.Round(float64(dp) * d.Scale)) }
		jobs = append(jobs,
			job{filepath.Join(ResDir, "mipmap-"+d.Name, "ic_launcher.png"), rd.Full, px(LauncherDP)},
			job{filepath.Join(ResDir, "mipmap-"+d.Name, "ic_launcher_foreground.png"), rd.AdaptiveForeground, px(AdaptiveDP)},
			job{filepath.Join(ResDir, "drawable-"+d.Name, "splash.png"), rd.Full, px(SplashDP)},
		)
	}
	jobs = append(jobs, job{PlayStoreIcon, rd.PlayStore, PlayStorePx})

	for _, j := range jobs {
		img, err := j.draw(ctx, icon, j.size)
		if err != nil {
			return fmt.Errorf("drawing %s: %w", j.path, err)
		}
		var buf bytes.Buffer
		if err := (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&buf, img); err != nil {
			return err
		}
		path := filepath.Join(dir, j.path)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
			return err
		}
	}
	return nil
}

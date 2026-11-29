package whatsapp

import (
	"context"
	"fmt"
	"html"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/og-inframan/rak/api/internal/store"
)

// A palette is shown on WhatsApp as a picture, as a design is: a phone's
// screen of an app in its colours and fonts, above its swatches, taken by
// the shots service from the page PalettePage writes. So the customer picks
// the colours they see in the chat, with no page of RAK's to open.

var (
	hexColorRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	fontRe     = regexp.MustCompile(`^[A-Za-z0-9 ]{1,40}$`)
)

// colorOr is c where it is a #rrggbb colour, else fallback.
func colorOr(c, fallback string) string {
	c = strings.TrimSpace(c)
	if hexColorRe.MatchString(c) {
		return strings.ToLower(c)
	}
	return fallback
}

// onColor is the text colour that reads on c: near-black on a light one,
// white on a dark one (WCAG's relative luminance).
func onColor(c string) string {
	lum := 0.0
	for i, w := range []float64{0.2126, 0.7152, 0.0722} {
		v, _ := strconv.ParseUint(c[1+2*i:3+2*i], 16, 8)
		s := float64(v) / 255
		if s <= 0.03928 {
			s /= 12.92
		} else {
			s = math.Pow((s+0.055)/1.055, 2.4)
		}
		lum += w * s
	}
	if lum > 0.4 {
		return "#141414"
	}
	return "#ffffff"
}

// fontOr is f where it is a Google Fonts family's name, else "".
func fontOr(f string) string {
	f = strings.TrimSpace(f)
	if fontRe.MatchString(f) {
		return f
	}
	return ""
}

// PalettePage is the page a palette's picture is taken of: 390 by 844 CSS
// pixels, a phone's screen, like a design's.
func PalettePage(p store.Palette) string {
	bg := colorOr(p.Colors.Background, "#faf8f5")
	surface := colorOr(p.Colors.Surface, "#ffffff")
	text := colorOr(p.Colors.Text, "#1b1b1b")
	muted := colorOr(p.Colors.Muted, "#6b6b6b")
	primary := colorOr(p.Colors.Primary, "#2f5d50")
	accent := colorOr(p.Colors.Accent, "#d98b3a")
	heading, body := fontOr(p.Fonts.Heading), fontOr(p.Fonts.Body)

	var fonts []string
	for _, f := range []string{heading, body} {
		if f != "" && (len(fonts) == 0 || fonts[0] != f) {
			fonts = append(fonts, "family="+url.QueryEscape(f))
		}
	}
	link := ""
	if len(fonts) > 0 {
		link = `<link rel="stylesheet" href="https://fonts.googleapis.com/css2?` + strings.Join(fonts, "&") + `&display=swap">`
	}
	family := func(f, generic string) string {
		if f == "" {
			return generic
		}
		return "'" + f + "', " + generic
	}
	name := html.EscapeString(oneLine(p.Name, 40))
	mood := html.EscapeString(oneLine(p.Mood, 140))
	fontNote := ""
	if heading != "" || body != "" {
		var parts []string
		if heading != "" {
			parts = append(parts, "Headings: "+html.EscapeString(heading))
		}
		if body != "" && body != heading {
			parts = append(parts, "Text: "+html.EscapeString(body))
		}
		fontNote = `<p class="fonts">` + strings.Join(parts, " · ") + `</p>`
	}
	swatch := func(label, c string) string {
		return fmt.Sprintf(`<div class="sw"><div class="chip" style="background:%s"></div><b>%s</b><span>%s</span></div>`,
			c, label, c)
	}
	return `<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">` + link + `<style>
*{box-sizing:border-box}
html,body{margin:0;height:100%}
body{background:` + bg + `;color:` + text + `;font-family:` + family(body, "system-ui, sans-serif") + `;padding:26px 22px}
h1,h2{font-family:` + family(heading, "Georgia, serif") + `;margin:0;letter-spacing:-.01em}
.eyebrow{font-size:12px;letter-spacing:.14em;text-transform:uppercase;color:` + muted + `;margin:0 0 6px;font-weight:600}
h1{font-size:34px;line-height:1.1}
.mood{color:` + muted + `;font-size:16px;line-height:1.45;margin:8px 0 18px}
.app{background:` + surface + `;border-radius:22px;overflow:hidden;box-shadow:0 10px 30px rgba(0,0,0,.12)}
.bar{background:` + primary + `;color:` + onColor(primary) + `;padding:14px 18px;font-weight:600;font-size:15px}
.inner{padding:18px}
h2{font-size:24px;line-height:1.2}
.inner p{margin:8px 0 0;font-size:15px;line-height:1.45}
.inner .quiet{color:` + muted + `;font-size:13px}
.row{display:flex;gap:10px;align-items:center;margin-top:16px}
.btn{background:` + primary + `;color:` + onColor(primary) + `;border-radius:999px;padding:12px 20px;font-weight:600;font-size:15px}
.tag{background:` + accent + `;color:` + onColor(accent) + `;border-radius:999px;padding:6px 12px;font-weight:600;font-size:13px}
.grid{display:grid;grid-template-columns:repeat(3,1fr);gap:12px;margin-top:22px}
.sw{font-size:12px;line-height:1.3}
.sw .chip{height:64px;border-radius:14px;border:1px solid rgba(0,0,0,.08);margin-bottom:6px}
.sw b{display:block;font-weight:600}
.sw span{color:` + muted + `;font-family:ui-monospace, monospace}
.fonts{color:` + muted + `;font-size:13px;margin:18px 0 0}
</style></head><body>
<p class="eyebrow">Colours</p>
<h1>` + name + `</h1>
<p class="mood">` + mood + `</p>
<div class="app"><div class="bar">Your app</div><div class="inner">
<h2>Welcome in</h2>
<p>This is how your app's words and buttons look in these colours.</p>
<p class="quiet">Open today, 9 am to 7 pm</p>
<div class="row"><span class="btn">Book now</span><span class="tag">New</span></div>
</div></div>
<div class="grid">` +
		swatch("Background", bg) + swatch("Surface", surface) + swatch("Text", text) +
		swatch("Muted", muted) + swatch("Primary", primary) + swatch("Accent", accent) +
		`</div>` + fontNote + `
</body></html>`
}

// palettePictures is each palette's picture's address, "" for one whose
// picture could not be taken: taken first, two at a time, so WhatsApp's
// fetch of each finds it at once.
func (b *Bot) palettePictures(ctx context.Context, projectID string, messageID int64, n int) []string {
	links := make([]string, n)
	if !b.picturesOn() {
		return links
	}
	ctx, cancel := context.WithTimeout(ctx, PicturesWithin)
	defer cancel()
	sem := make(chan struct{}, 2)
	var wg sync.WaitGroup
	for i := range links {
		link, ok := b.paletteLink(projectID, messageID, i)
		if !ok {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if _, err := b.picture(ctx, projectID, messageID, i+1); err == nil {
				links[i] = link
			}
		}()
	}
	wg.Wait()
	return links
}

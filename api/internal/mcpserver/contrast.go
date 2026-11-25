package mcpserver

import (
	"fmt"
	"math"
	"regexp"
	"strconv"

	"github.com/og-inframan/rak/api/internal/store"
)

// The contrast a palette must have (WCAG 2.2): body text at 4.5:1 on the
// background and on the surface, and a button's label, white or the text
// colour, at 3:1 on the primary.
const (
	minTextContrast   = 4.5
	minButtonContrast = 3.0
)

var hexColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// luminance is a #rrggbb colour's relative luminance, as WCAG defines it.
func luminance(hex string) float64 {
	channel := func(i int) float64 {
		v, _ := strconv.ParseUint(hex[i:i+2], 16, 8)
		c := float64(v) / 255
		if c <= 0.04045 {
			return c / 12.92
		}
		return math.Pow((c+0.055)/1.055, 2.4)
	}
	return 0.2126*channel(1) + 0.7152*channel(3) + 0.0722*channel(5)
}

// contrast is the contrast ratio of two #rrggbb colours, 1 to 21.
func contrast(a, b string) float64 {
	la, lb := luminance(a), luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// ratio writes a contrast as 4.48:1, never rounded up past what it is, so a
// ratio refused never reads as one that would pass.
func ratio(r float64) string {
	return strconv.FormatFloat(math.Floor(r*100)/100, 'f', -1, 64) + ":1"
}

// paletteContrast says why a palette's colours do not read, or "": its
// colours are #rrggbb already.
func paletteContrast(c store.PaletteColors) string {
	for _, pair := range []struct{ fg, bg, name string }{
		{c.Text, c.Background, "background"},
		{c.Text, c.Surface, "surface"},
	} {
		if r := contrast(pair.fg, pair.bg); r < minTextContrast {
			return fmt.Sprintf("its text %s on its %s %s is %s, below the %s:1 that text needs: move the text and the %s further apart in lightness.",
				pair.fg, pair.name, pair.bg, ratio(r), strconv.FormatFloat(minTextContrast, 'f', -1, 64), pair.name)
		}
	}
	white, text := contrast("#ffffff", c.Primary), contrast(c.Text, c.Primary)
	if white < minButtonContrast && text < minButtonContrast {
		return fmt.Sprintf("neither white (%s) nor its text %s (%s) reaches 3:1 on its primary %s, so a button's label would be hard to read: make the primary darker or lighter.",
			ratio(white), c.Text, ratio(text), c.Primary)
	}
	return ""
}

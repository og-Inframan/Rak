package orchestrator

import (
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"

	"github.com/og-inframan/rak/api/internal/store"
)

// goFiles is what a first build commits at go, worked out from the spec
// alone, so a commit made again is the same commit: SPEC.md (the spec's
// Markdown, then its steps), PRODUCT.md (Impeccable's product brief, from the
// spec's Overview and Users), and, where the customer chose them, DESIGN.md
// (the palette as tokens, the fonts, the design), frontend/src/theme.css (the
// palette and fonts as CSS custom properties, in place of the starter's
// neutral one) and design/home.html (the design's home screen).
func goFiles(sp store.Spec) map[string][]byte {
	files := map[string][]byte{
		"SPEC.md":    []byte(specFile(sp)),
		"PRODUCT.md": []byte(productFile(sp)),
	}
	pal := sp.Palette
	if pal == nil && sp.Design != nil {
		pal = &sp.Design.Palette
	}
	if pal != nil {
		files["DESIGN.md"] = []byte(designFile(sp, *pal))
		files["frontend/src/theme.css"] = []byte(themeCSS(*pal))
	}
	if sp.Design != nil && strings.TrimSpace(sp.Design.HTML) != "" {
		files["design/home.html"] = []byte(strings.TrimSpace(sp.Design.HTML) + "\n")
	}
	return files
}

// oneLine is s with its runs of white space one space.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// specFile is SPEC.md: the spec, then its steps, numbered. A spec from
// before steps is its Markdown alone.
func specFile(sp store.Spec) string {
	md := strings.TrimSpace(sp.Markdown) + "\n"
	steps := stepsOf(sp)
	if len(steps) == 0 {
		return md
	}
	var b strings.Builder
	b.WriteString(md)
	b.WriteString("\n## Steps\n\nThe app is built in these steps, one at a time, each live before the next is begun. A build is given its step; the later steps are for later builds.\n\n")
	for i, st := range steps {
		fmt.Fprintf(&b, "%d. **%s**", i+1, oneLine(st.Title))
		if d := oneLine(st.Description); d != "" {
			b.WriteString(" " + d)
		}
		b.WriteString("\n")
	}
	return b.String()
}

// specSection is the body of the spec's "## name" section, "" where it has
// none.
func specSection(md, name string) string {
	lines := strings.Split(md, "\n")
	var out []string
	in := false
	for _, l := range lines {
		if strings.HasPrefix(l, "## ") {
			if in {
				break
			}
			in = strings.EqualFold(strings.TrimSpace(strings.TrimPrefix(l, "## ")), name)
			continue
		}
		if in {
			out = append(out, l)
		}
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// productFile is PRODUCT.md as Impeccable's init writes it, from what the
// spec says of the business and its users.
func productFile(sp store.Spec) string {
	or := func(s, none string) string {
		if s == "" {
			return none
		}
		return s
	}
	overview := or(specSection(sp.Markdown, "Overview"), or(strings.TrimSpace(sp.Summary), "See SPEC.md."))
	users := or(specSection(sp.Markdown, "Users"), "See SPEC.md.")
	var b strings.Builder
	b.WriteString("# Product\n\n<!-- impeccable:product-schema 1 -->\n\n")
	b.WriteString("<!-- RAK writes this file from the spec its owner agreed (SPEC.md). Leave it as it is. -->\n\n")
	b.WriteString("## Platform\n\nweb\n\n")
	b.WriteString("## Stack\n\nRAK's starter app: React with Vite in frontend/, Go with Postgres in backend/, released by Inframan from inframan.yaml.\n\n")
	fmt.Fprintf(&b, "## Users\n\n%s\n\n", users)
	fmt.Fprintf(&b, "## Product Purpose\n\n%s\n\n", overview)
	b.WriteString("## Capabilities and Constraints\n\nWhat the app does is SPEC.md's Pages, Data and Admin, built in the steps under its Steps. ")
	b.WriteString("People's accounts (sign-in with Google, or with a code sent to a phone) and photo uploads come through RAK Kit, as the starter app has them (backend/internal/rakkit, frontend/src/rak). ")
	b.WriteString("There are no card payments, emails or other outside services, and nothing SPEC.md puts out of scope.\n\n")
	b.WriteString("## Evidence on Hand\n\nSPEC.md's Sample content is the content there is. There are no testimonials, reviews, ratings, customer counts or other claims: never invent them.\n")
	return b.String()
}

// fontStack is a Google Fonts family with a fallback.
func fontStack(family string) string {
	return strconv.Quote(strings.TrimSpace(family)) + ", system-ui, sans-serif"
}

// designFile is DESIGN.md in the format Impeccable reads (Google
// Stitch's: the tokens in its frontmatter, then the prose).
func designFile(sp store.Spec, pal store.Palette) string {
	c := pal.Colors
	var b strings.Builder
	b.WriteString("---\n")
	fmt.Fprintf(&b, "name: %s\n", strconv.Quote(oneLine(sp.Title)))
	fmt.Fprintf(&b, "description: %s\n", strconv.Quote(oneLine(sp.Summary)))
	b.WriteString("colors:\n")
	for _, kv := range paletteTokens(c) {
		fmt.Fprintf(&b, "  %s: %s\n", kv[0], strconv.Quote(kv[1]))
	}
	b.WriteString("typography:\n")
	fmt.Fprintf(&b, "  heading:\n    fontFamily: %s\n", strconv.Quote(fontStack(pal.Fonts.Heading)))
	fmt.Fprintf(&b, "  body:\n    fontFamily: %s\n", strconv.Quote(fontStack(pal.Fonts.Body)))
	b.WriteString("---\n\n")
	fmt.Fprintf(&b, "# Design System: %s\n\n", oneLine(sp.Title))
	b.WriteString("<!-- RAK writes this file from what the app's owner chose in RAK. Leave it as it is. -->\n\n")
	b.WriteString("## Overview\n\n")
	fmt.Fprintf(&b, "The owner chose the palette **%s**: %s\n\n", oneLine(pal.Name), sentence(oneLine(pal.Mood)))
	if d := sp.Design; d != nil {
		fmt.Fprintf(&b, "And the design **%s**: %s\n\n", oneLine(d.Name), sentence(oneLine(d.Idea)))
		b.WriteString("The home screen follows design/home.html, the page the owner picked it by: build it as that page shows it (its layout, its hierarchy, its components and its words), in React, with the app's real data and routes and the tokens below. It is a picture of the screen, not a file the app serves. Every other screen speaks the same language.\n\n")
	}
	b.WriteString("Where SPEC.md's Look and feel and this file differ, this file wins: it is the owner's later choice.\n\n")
	b.WriteString("Surface mode (Impeccable): **Operate** for every screen. The visitor comes to get something done (find, order, book, look up), and the home screen orients them and leads to it; the admin page is Operate too. Persuade is for marketing pages, which this app is not.\n\n")
	b.WriteString("## Colors\n\nfrontend/src/theme.css defines each as a CSS custom property. Take every colour from them; add none of your own.\n\n")
	b.WriteString("| Token | Custom property | Value | Use |\n|---|---|---|---|\n")
	uses := map[string]string{
		"background": "the page",
		"surface":    "cards, panels and inputs on the page",
		"text":       "body text and headings",
		"muted":      "secondary text, hints and borders",
		"primary":    "the main action on a screen, links, the selected state",
		"accent":     "highlights, sparingly",
	}
	for _, kv := range paletteTokens(c) {
		fmt.Fprintf(&b, "| %s | `--color-%s` | `%s` | %s |\n", kv[0], kv[0], kv[1], uses[kv[0]])
	}
	fmt.Fprintf(&b, "| on-primary | `--color-on-primary` | `%s` | text and icons on primary |\n\n", onPrimary(c))
	b.WriteString("Text on background and on surface reads at 4.5:1 or more, and on-primary on primary at 3:1 or more: keep text on those pairings.\n\n")
	b.WriteString("## Typography\n\n")
	fmt.Fprintf(&b, "- Headings: **%s**, from Google Fonts (`--font-heading`).\n", oneLine(pal.Fonts.Heading))
	fmt.Fprintf(&b, "- Body: **%s**, from Google Fonts (`--font-body`).\n\n", oneLine(pal.Fonts.Body))
	b.WriteString("theme.css loads both at their regular weight. To use another weight, add it to theme.css's @import (`family=Name:wght@400;700`), after checking on fonts.google.com that the family has it: a weight it lacks fails the whole stylesheet.\n\n")
	b.WriteString("## Do's and Don'ts\n\n")
	b.WriteString("- Do design for a phone first, then let it grow.\n")
	if sp.Design != nil {
		b.WriteString("- Do build the home screen as design/home.html shows it.\n")
	}
	b.WriteString("- Do take every colour and font from theme.css.\n")
	b.WriteString("- Don't add colours, gradients or fonts the palette does not have.\n")
	b.WriteString("- Don't change theme.css's values: they are the owner's choice.\n")
	return b.String()
}

// paletteTokens is the palette's colours as token and value, in order.
func paletteTokens(c store.PaletteColors) [][2]string {
	return [][2]string{
		{"background", c.Background}, {"surface", c.Surface}, {"text", c.Text},
		{"muted", c.Muted}, {"primary", c.Primary}, {"accent", c.Accent},
	}
}

// themeCSS is frontend/src/theme.css for the palette: the starter's custom
// properties, the owner's values, and the fonts from Google Fonts.
func themeCSS(pal store.Palette) string {
	c := pal.Colors
	families := []string{pal.Fonts.Heading}
	if !strings.EqualFold(strings.TrimSpace(pal.Fonts.Body), strings.TrimSpace(pal.Fonts.Heading)) {
		families = append(families, pal.Fonts.Body)
	}
	var q []string
	for _, f := range families {
		q = append(q, "family="+url.QueryEscape(strings.TrimSpace(f)))
	}
	var b strings.Builder
	fmt.Fprintf(&b, "/* The app's palette and fonts, as its owner chose them in RAK: %s (DESIGN.md).\n", strings.ReplaceAll(oneLine(pal.Name), "*/", "* /"))
	b.WriteString("   RAK writes this file. Take every colour and font of the app from these\n   custom properties, and leave their values as they are. */\n")
	fmt.Fprintf(&b, "@import url(\"https://fonts.googleapis.com/css2?%s&display=swap\");\n\n", strings.Join(q, "&"))
	b.WriteString(":root {\n")
	for _, kv := range paletteTokens(c) {
		fmt.Fprintf(&b, "  --color-%s: %s;\n", kv[0], cssColor(kv[1]))
	}
	fmt.Fprintf(&b, "  --color-on-primary: %s;\n", cssColor(onPrimary(c)))
	fmt.Fprintf(&b, "  --font-heading: %s;\n", fontStack(pal.Fonts.Heading))
	fmt.Fprintf(&b, "  --font-body: %s;\n", fontStack(pal.Fonts.Body))
	b.WriteString("}\n")
	return b.String()
}

// cssColor is a #rrggbb colour as theme.css writes it; anything else (which
// the planner's tool refuses) is the text's own colour.
func cssColor(s string) string {
	if _, ok := luminance(s); ok && strings.HasPrefix(strings.TrimSpace(s), "#") {
		return strings.ToLower(strings.TrimSpace(s))
	}
	return "currentColor"
}

// onPrimary is what reads on the primary colour: white, or the palette's
// text colour where that contrasts more.
func onPrimary(c store.PaletteColors) string {
	if contrast("#ffffff", c.Primary) >= contrast(c.Text, c.Primary) {
		return "#ffffff"
	}
	return c.Text
}

// contrast is WCAG 2's contrast ratio of two #rrggbb colours; 1 where one is
// no colour.
func contrast(a, b string) float64 {
	la, oka := luminance(a)
	lb, okb := luminance(b)
	if !oka || !okb {
		return 1
	}
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

func luminance(hex string) (float64, bool) {
	hex = strings.TrimPrefix(strings.TrimSpace(hex), "#")
	if len(hex) != 6 {
		return 0, false
	}
	v, err := strconv.ParseUint(hex, 16, 32)
	if err != nil {
		return 0, false
	}
	ch := func(x uint64) float64 {
		s := float64(x) / 255
		if s <= 0.03928 {
			return s / 12.92
		}
		return math.Pow((s+0.055)/1.055, 2.4)
	}
	return 0.2126*ch(v>>16&0xff) + 0.7152*ch(v>>8&0xff) + 0.0722*ch(v&0xff), true
}

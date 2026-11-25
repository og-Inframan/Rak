package mcpserver

import (
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// What a design's page may be (docs/plans/design-flow.md): one HTML document,
// a picture of the app's home screen. It runs no script, frames nothing,
// sends no form, and loads nothing but Google Fonts and Unsplash photos.
// What is not so is refused with why, never cleaned up: the planner fixes it.
// The web API serves the page under a CSP that blocks the same things, so
// these checks are the planner's way of learning what would not show, and
// the CSP the guard if a check misses something a browser reads otherwise.

// allowedHosts are the hosts a design may load from, all over https.
var allowedHosts = map[string]bool{
	"fonts.googleapis.com": true, // Google Fonts' stylesheets
	"fonts.gstatic.com":    true, // and their fonts
	"images.unsplash.com":  true, // photos
}

const loadsOnly = "a design loads nothing but Google Fonts (https://fonts.googleapis.com and https://fonts.gstatic.com) " +
	"and Unsplash photos (https://images.unsplash.com)"

const onePage = "a design is one page, so its links point at #, its pictures are Unsplash photos, inline <svg> or " +
	"data:image URLs, and its styles are in a <style> of its own"

var (
	doctypeStart = regexp.MustCompile(`(?i)^<!doctype\s+html\s*>`)
	// A handler written anywhere, even where the tag reader would not see
	// it as an attribute.
	handlerAnywhere = regexp.MustCompile(`(?i)[\s"'/]on[a-z]+\s*=`)
	urlScheme       = regexp.MustCompile(`^[a-z][a-z0-9+.-]*:`)
)

// forbiddenTags are the elements a design never has.
var forbiddenTags = map[string]string{
	"script":   "a design is a picture of the home screen and runs no script: take the <script> out, and show as it looks what it would change",
	"iframe":   "a design frames nothing: take the <iframe> out",
	"frame":    "a design frames nothing: take the <frame> out",
	"frameset": "a design frames nothing: take the <frameset> out",
	"object":   "a design embeds nothing: take the <object> out",
	"embed":    "a design embeds nothing: take the <embed> out",
	"applet":   "a design embeds nothing: take the <applet> out",
	"portal":   "a design frames nothing: take the <portal> out",
	"base":     "a design sets no <base>, which changes where every link points: take it out",
}

// rawTextTags are the elements whose content is text, not markup, up to
// their end tag (in HTML; inside <svg> or <math> they hold markup).
var rawTextTags = map[string]bool{"style": true, "textarea": true, "title": true, "xmp": true, "noembed": true, "noframes": true}

// urlAttrs are the attributes whose value is a URL a page loads or links to.
var urlAttrs = map[string]bool{
	"href": true, "src": true, "srcset": true, "imagesrcset": true, "poster": true, "background": true,
	"manifest": true, "ping": true, "xlink:href": true, "lowsrc": true, "dynsrc": true, "codebase": true, "data": true,
}

// checkDesignHTML says why a design's page is refused, or "" where it is one
// a design may be.
func checkDesignHTML(page string) string {
	doc := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(page), "\ufeff"))
	lower := strings.ToLower(doc)
	switch {
	case !doctypeStart.MatchString(doc):
		return "The design's HTML must begin with <!doctype html>: send the whole page as one document."
	case !strings.HasSuffix(lower, "</html>"):
		return "The design's HTML must end with </html>: send the whole page as one document."
	case strings.Count(lower, "<!doctype") != 1 || countTags(lower, "html") != 1 || strings.Count(lower, "</html>") != 1:
		return "The design's HTML is one document: one <!doctype html>, one <html> and one </html>."
	case countTags(lower, "script") > 0:
		return "The design's HTML has a <script>, and " + forbiddenTags["script"] + "."
	case strings.Contains(lower, "javascript:"):
		return "The design's HTML has a javascript: URL, and a design runs no script: point its links at #."
	}
	if m := handlerAnywhere.FindString(doc); m != "" {
		return fmt.Sprintf("The design's HTML has an event handler (%s), and a design runs no script: take it out.",
			strings.TrimSpace(strings.Trim(m, `"'/`)))
	}
	return walkTags(doc)
}

// countTags is how many start tags of name the lower-cased document has.
func countTags(lower, name string) int {
	n := 0
	for i := 0; ; {
		j := strings.Index(lower[i:], "<"+name)
		if j < 0 {
			return n
		}
		i += j + 1 + len(name)
		if i >= len(lower) || isSpace(lower[i]) || lower[i] == '>' || lower[i] == '/' {
			n++
		}
	}
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' }

func isLetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

type attr struct{ name, value string } // name lower-case, value as written

// walkTags reads the document's tags as a browser would, near enough, and
// says why the first one a design may not have is refused.
func walkTags(doc string) string {
	foreign := 0 // how deep inside <svg> or <math>
	for i := 0; i < len(doc); {
		lt := strings.IndexByte(doc[i:], '<')
		if lt < 0 {
			return ""
		}
		i += lt
		rest := doc[i:]
		switch {
		case strings.HasPrefix(rest, "<!--"):
			i = commentEnd(doc, i+4)
		case strings.HasPrefix(rest, "<!"), strings.HasPrefix(rest, "<?"):
			if j := strings.IndexByte(rest, '>'); j >= 0 {
				i += j + 1
			} else {
				return ""
			}
		case strings.HasPrefix(rest, "</") && len(rest) > 2 && isLetter(rest[2]):
			name, next := tagName(doc, i+2)
			if (name == "svg" || name == "math") && foreign > 0 {
				foreign--
			}
			j := strings.IndexByte(doc[next:], '>')
			if j < 0 {
				return ""
			}
			i = next + j + 1
		case len(rest) > 1 && isLetter(rest[1]):
			name, attrs, selfClosing, next := readTag(doc, i+1)
			if why := checkTag(name, attrs); why != "" {
				return why
			}
			i = next
			if (name == "svg" || name == "math") && !selfClosing {
				foreign++
			}
			if name == "plaintext" {
				return ""
			}
			if rawTextTags[name] && !selfClosing {
				end := endTag(doc, i, name)
				if name == "style" {
					if why := checkCSS(doc[i:end], "its <style>"); why != "" {
						return why
					}
				}
				// In HTML its content is text; inside <svg> or <math> it is
				// markup, read on.
				if foreign == 0 {
					i = end
				}
			}
		default:
			i++
		}
	}
	return ""
}

// commentEnd is where a comment begun before i ends: after -->, or --!>, or
// at once for <!--> and <!--->.
func commentEnd(doc string, i int) int {
	rest := doc[i:]
	switch {
	case strings.HasPrefix(rest, ">"):
		return i + 1
	case strings.HasPrefix(rest, "->"):
		return i + 2
	}
	end := len(doc)
	if j := strings.Index(rest, "-->"); j >= 0 {
		end = i + j + 3
	}
	if j := strings.Index(rest, "--!>"); j >= 0 && i+j+4 < end {
		end = i + j + 4
	}
	return end
}

// endTag is where the raw text of a name element begun at i ends: at its
// end tag, or the end of the document.
func endTag(doc string, i int, name string) int {
	lower := strings.ToLower(doc[i:])
	for from := 0; ; {
		j := strings.Index(lower[from:], "</"+name)
		if j < 0 {
			return len(doc)
		}
		k := from + j + 2 + len(name)
		if k >= len(lower) || isSpace(lower[k]) || lower[k] == '>' || lower[k] == '/' {
			return i + from + j
		}
		from = k
	}
}

// tagName is the lower-cased tag name that starts at i, and where it ends.
func tagName(doc string, i int) (string, int) {
	j := i
	for j < len(doc) && !isSpace(doc[j]) && doc[j] != '/' && doc[j] != '>' {
		j++
	}
	return strings.ToLower(doc[i:j]), j
}

// readTag reads a start tag whose name starts at i: its name, attributes,
// whether it closes itself, and where it ends.
func readTag(doc string, i int) (string, []attr, bool, int) {
	name, j := tagName(doc, i)
	var attrs []attr
	n := len(doc)
	for {
		selfClosing := false
		for j < n && (isSpace(doc[j]) || doc[j] == '/') {
			selfClosing = doc[j] == '/'
			j++
		}
		if j >= n {
			return name, attrs, false, n
		}
		if doc[j] == '>' {
			return name, attrs, selfClosing, j + 1
		}
		k := j + 1 // an attribute's name may begin with '='
		for k < n && !isSpace(doc[k]) && doc[k] != '/' && doc[k] != '>' && doc[k] != '=' {
			k++
		}
		a := attr{name: strings.ToLower(doc[j:k])}
		j = k
		for j < n && isSpace(doc[j]) {
			j++
		}
		if j < n && doc[j] == '=' {
			j++
			for j < n && isSpace(doc[j]) {
				j++
			}
			if j < n && (doc[j] == '"' || doc[j] == '\'') {
				q := doc[j]
				if e := strings.IndexByte(doc[j+1:], q); e >= 0 {
					a.value, j = doc[j+1:j+1+e], j+e+2
				} else {
					a.value, j = doc[j+1:], n
				}
			} else {
				e := j
				for e < n && !isSpace(doc[e]) && doc[e] != '>' {
					e++
				}
				a.value, j = doc[j:e], e
			}
		}
		attrs = append(attrs, a)
	}
}

// checkTag says why a tag a design may not have is refused, or "".
func checkTag(name string, attrs []attr) string {
	if why, ok := forbiddenTags[name]; ok {
		return "The design's HTML has a <" + name + ">, and " + why + "."
	}
	if name == "animate" || name == "set" {
		// An animation of a link's address points it where no attribute says.
		for _, a := range attrs {
			if v := strings.ToLower(strings.TrimSpace(html.UnescapeString(a.value))); a.name == "attributename" &&
				(v == "href" || v == "xlink:href" || v == "src") {
				return "The design's HTML has an <" + name + "> of " + v + ", and a design's links stay as they are written: take it out."
			}
		}
	}
	for _, a := range attrs {
		value := html.UnescapeString(a.value)
		where := "<" + name + " " + a.name + ">"
		switch {
		case strings.HasPrefix(a.name, "on"):
			return fmt.Sprintf("The design's HTML has an %s handler on <%s>, and a design runs no script: take it out.", cleanName(a.name), name)
		case scriptURL(value):
			return "The design's HTML has a javascript: URL in " + where + ", and a design runs no script: point its links at #."
		case a.name == "srcdoc":
			return "The design's HTML has a srcdoc on <" + name + ">, and a design frames nothing: take it out."
		case a.name == "style":
			if why := checkCSS(value, "a style attribute on <"+name+">"); why != "" {
				return why
			}
		case a.name == "formaction", name == "form" && a.name == "action":
			if v := strings.TrimSpace(value); v != "" && !strings.HasPrefix(v, "#") {
				return fmt.Sprintf("The design's HTML has <%s %s=\"%s\">, and a form in a design sends nothing: take the %s out.",
					name, a.name, short(v), a.name)
			}
		case name == "meta" && a.name == "http-equiv" && strings.EqualFold(strings.TrimSpace(value), "refresh"):
			return "The design's HTML has a <meta http-equiv=\"refresh\">, and a design goes nowhere: take it out."
		case urlAttrs[a.name]:
			for _, u := range urlsOf(a.name, value) {
				if why := checkURL(u, where); why != "" {
					return why
				}
			}
		}
	}
	return ""
}

// scriptURL says whether a value holds a javascript: or vbscript: URL, read
// as a browser reads one: its tabs, newlines and spaces dropped.
func scriptURL(v string) bool {
	squeezed := strings.ToLower(strings.Map(func(r rune) rune {
		if r <= ' ' {
			return -1
		}
		return r
	}, v))
	return strings.Contains(squeezed, "javascript:") || strings.Contains(squeezed, "vbscript:")
}

// urlsOf is the URLs an attribute's value holds: a srcset's candidates, a
// ping's list, or the value.
func urlsOf(name, value string) []string {
	switch name {
	case "srcset", "imagesrcset":
		return srcsetURLs(value)
	case "ping":
		return strings.Fields(value)
	}
	return []string{value}
}

// srcsetURLs are a srcset's URLs, as HTML reads them: each up to the
// whitespace after it, a comma it ends with dropped, and its descriptors up
// to the next comma passed over.
func srcsetURLs(v string) []string {
	var out []string
	for i := 0; i < len(v); {
		for i < len(v) && (isSpace(v[i]) || v[i] == ',') {
			i++
		}
		j := i
		for j < len(v) && !isSpace(v[j]) {
			j++
		}
		if j == i {
			break
		}
		u := v[i:j]
		if trimmed := strings.TrimRight(u, ","); trimmed != u {
			out, i = append(out, trimmed), j
			continue
		}
		out, i = append(out, u), descriptorsEnd(v, j)
	}
	return out
}

// descriptorsEnd is where a srcset candidate's descriptors, begun at i, end:
// after the next comma outside parentheses.
func descriptorsEnd(v string, i int) int {
	depth := 0
	for ; i < len(v); i++ {
		switch v[i] {
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth <= 0 {
				return i + 1
			}
		}
	}
	return i
}

// checkURL says why a URL a design has is refused, or "": a fragment, an
// https URL of an allowed host, a data:image URL, or mailto: and tel:.
func checkURL(raw, where string) string {
	u := strings.TrimSpace(raw)
	if u == "" || strings.HasPrefix(u, "#") {
		return ""
	}
	// A browser drops tabs and newlines anywhere in a URL.
	u = strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' || r == '\r' {
			return -1
		}
		return r
	}, u)
	lower := strings.ToLower(u)
	switch {
	case strings.HasPrefix(lower, "https://"):
		parsed, err := url.Parse(u)
		if err != nil || parsed.User != nil || (parsed.Port() != "" && parsed.Port() != "443") || !allowedHosts[strings.ToLower(parsed.Hostname())] {
			return fmt.Sprintf("The design's HTML has %s pointing at %s, and %s.", where, short(u), loadsOnly)
		}
		return ""
	case strings.HasPrefix(lower, "data:image/"), strings.HasPrefix(lower, "mailto:"), strings.HasPrefix(lower, "tel:"):
		return ""
	case strings.HasPrefix(lower, "http://"):
		return fmt.Sprintf("The design's HTML has %s pointing at %s: a design loads over https only, and %s.", where, short(u), loadsOnly)
	case strings.HasPrefix(lower, "//"), strings.HasPrefix(lower, `\\`), strings.HasPrefix(lower, `/\`):
		return fmt.Sprintf("The design's HTML has %s pointing at %s: write the URL in full, with https://; %s.", where, short(u), loadsOnly)
	case urlScheme.MatchString(lower):
		return fmt.Sprintf("The design's HTML has %s pointing at %s, and %s; links point at #.", where, short(u), loadsOnly)
	}
	return fmt.Sprintf("The design's HTML has %s pointing at %s, which is not in the design: %s.", where, short(u), onePage)
}

// checkCSS says why a style a design has is refused, or "": what it loads
// must be what a page may load. It is read with its escapes decoded, as a
// browser reads it, so u\72l( is read as the url( it is.
func checkCSS(css, where string) string {
	css = cssUnescape(stripCSSComments(css))
	lower := strings.ToLower(css)
	for _, bad := range []string{"expression(", "-moz-binding", "behavior:"} {
		if strings.Contains(lower, bad) {
			return "The design's HTML has " + bad + " in " + where + ", and a design runs no script: take it out."
		}
	}
	for _, u := range cssURLs(css, lower) {
		if why := checkURL(u, "url("+short(u)+") in "+where); why != "" {
			return why
		}
	}
	return ""
}

// cssUnescape is css with its escapes decoded: a backslash and one to six
// hex digits (and a space after them) is that character, a backslash and a
// line break is nothing, and a backslash and any other character is that
// character.
func cssUnescape(css string) string {
	if !strings.Contains(css, `\`) {
		return css
	}
	var b strings.Builder
	for i := 0; i < len(css); i++ {
		if css[i] != '\\' {
			b.WriteByte(css[i])
			continue
		}
		j := i + 1
		for j < len(css) && j-i <= 6 && isHex(css[j]) {
			j++
		}
		switch {
		case j > i+1:
			v, _ := strconv.ParseUint(css[i+1:j], 16, 32)
			r := rune(v)
			if v == 0 || v > unicode.MaxRune || (v >= 0xd800 && v <= 0xdfff) {
				r = unicode.ReplacementChar
			}
			b.WriteRune(r)
			if j < len(css) && isSpace(css[j]) {
				j++
			}
			i = j - 1
		case j < len(css) && (css[j] == '\n' || css[j] == '\r' || css[j] == '\f'):
			i = j
		case j < len(css):
			b.WriteByte(css[j])
			i = j
		}
	}
	return b.String()
}

func isHex(c byte) bool { return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' }

func stripCSSComments(css string) string {
	var b strings.Builder
	for {
		i := strings.Index(css, "/*")
		if i < 0 {
			b.WriteString(css)
			return b.String()
		}
		b.WriteString(css[:i])
		j := strings.Index(css[i+2:], "*/")
		if j < 0 {
			return b.String()
		}
		b.WriteByte(' ')
		css = css[i+2+j+2:]
	}
}

// cssURLs are the URLs a style loads: each url( … ) and @import "…".
func cssURLs(css, lower string) []string {
	var out []string
	read := func(i int) (string, int) {
		for i < len(css) && isSpace(css[i]) {
			i++
		}
		if i < len(css) && (css[i] == '"' || css[i] == '\'') {
			q := css[i]
			if e := strings.IndexByte(css[i+1:], q); e >= 0 {
				return css[i+1 : i+1+e], i + e + 2
			}
			return css[i+1:], len(css)
		}
		e := strings.IndexByte(css[i:], ')')
		if e < 0 {
			return css[i:], len(css)
		}
		return css[i : i+e], i + e
	}
	for i := 0; ; {
		j := strings.Index(lower[i:], "url(")
		if j < 0 {
			break
		}
		u, next := read(i + j + 4)
		out = append(out, u)
		i = next
	}
	// image-set( and -webkit-image-set( take their URLs as strings too.
	for i := 0; ; {
		j := strings.Index(lower[i:], "image-set(")
		if j < 0 {
			break
		}
		k := i + j + len("image-set(")
		depth := 0
		for k < len(css) {
			c := css[k]
			switch {
			case c == '"' || c == '\'':
				u, next := read(k)
				if depth == 0 {
					out = append(out, u)
				}
				k = next
				continue
			case c == '(':
				depth++
			case c == ')':
				depth--
			}
			k++
			if depth < 0 {
				break
			}
		}
		i = k
	}
	for i := 0; ; {
		j := strings.Index(lower[i:], "@import")
		if j < 0 {
			break
		}
		k := i + j + len("@import")
		for k < len(css) && isSpace(css[k]) {
			k++
		}
		if k < len(css) && (css[k] == '"' || css[k] == '\'') {
			u, next := read(k)
			out = append(out, u)
			i = next
		} else {
			i = k
		}
	}
	return out
}

// short is a URL as a refusal quotes it: at most 100 characters.
func short(s string) string { return cut(s, 100) }

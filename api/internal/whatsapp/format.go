package whatsapp

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// The planner writes Markdown; WhatsApp formats its own way, as its help
// pages say (faq.whatsapp.com, "How to format your messages", read
// 2026-11-28): *bold*, _italic_, ~strikethrough~, ```monospace```, `inline
// code`, "- " or "* " a bulleted list, "1. " a numbered one, "> " a quote.
// It has no headings, no links with words of their own and no tables.

var (
	reFence      = regexp.MustCompile("(?s)```[a-zA-Z0-9_+-]*\\n?(.*?)```")
	reInlineCode = regexp.MustCompile("`([^`\n]+)`")
	reImage      = regexp.MustCompile(`!\[([^\]]*)\]\(([^)\s]+)(?:\s+"[^"]*")?\)`)
	reLink       = regexp.MustCompile(`\[([^\]]+)\]\(([^)\s]+)(?:\s+"[^"]*")?\)`)
	reAutolink   = regexp.MustCompile(`<(https?://[^>\s]+)>`)
	reHeading    = regexp.MustCompile(`(?m)^ {0,3}#{1,6}[ \t]+(.+?)[ \t]*#*[ \t]*$`)
	reRule       = regexp.MustCompile(`(?m)^ {0,3}(?:(?:-[ \t]*){3,}|(?:\*[ \t]*){3,}|(?:_[ \t]*){3,})$`)
	reBullet     = regexp.MustCompile(`(?m)^([ \t]*)[*+][ \t]+`)
	reBold       = regexp.MustCompile(`\*\*([^*\n]+?)\*\*|__([^_\n]+?)__`)
	reItalic     = regexp.MustCompile(`(^|[^\w*])\*([^*\s][^*\n]*?)\*($|[^\w*])`)
	reStrike     = regexp.MustCompile(`~~([^~\n]+?)~~`)
	reTableSep   = regexp.MustCompile(`(?m)^[ \t]*\|?[ \t]*:?-{2,}:?[ \t]*(\|[ \t]*:?-{2,}:?[ \t]*)*\|?[ \t]*$\n?`)
	reTableRow   = regexp.MustCompile(`(?m)^[ \t]*\|(.+)\|[ \t]*$`)
	reBreak      = regexp.MustCompile(`(?i)<br\s*/?>`)
	reBlank      = regexp.MustCompile(`\n{3,}`)
)

// placeholders keep what is not to be touched (code, and bold's asterisks)
// out of the way of the rules that follow, in the private-use area.
const (
	phBold = ""
	phCode = ""
)

// ToWhatsApp is Markdown as WhatsApp shows it.
func ToWhatsApp(md string) string {
	s := strings.ReplaceAll(md, "\r\n", "\n")
	s = strings.NewReplacer(phBold, "", phCode, "").Replace(s)
	var codes []string
	keep := func(code string) string {
		codes = append(codes, code)
		return phCode + itoa(len(codes)-1) + phCode
	}
	s = reFence.ReplaceAllStringFunc(s, func(m string) string {
		body := reFence.FindStringSubmatch(m)[1]
		return keep("```" + strings.TrimRight(body, "\n") + "```")
	})
	s = reInlineCode.ReplaceAllStringFunc(s, func(m string) string { return keep(m) })

	s = reBreak.ReplaceAllString(s, "\n")
	s = reImage.ReplaceAllStringFunc(s, func(m string) string {
		p := reImage.FindStringSubmatch(m)
		if strings.TrimSpace(p[1]) == "" {
			return p[2]
		}
		return p[1] + ": " + p[2]
	})
	s = reLink.ReplaceAllStringFunc(s, func(m string) string {
		p := reLink.FindStringSubmatch(m)
		text, link := strings.TrimSpace(p[1]), p[2]
		if text == link || strings.TrimPrefix(strings.TrimPrefix(link, "https://"), "http://") == text {
			return link
		}
		return text + " (" + link + ")"
	})
	s = reAutolink.ReplaceAllString(s, "$1")
	s = reRule.ReplaceAllString(s, "")
	s = reBullet.ReplaceAllString(s, "$1- ")
	s = reHeading.ReplaceAllString(s, phBold+"$1"+phBold)
	s = reBold.ReplaceAllStringFunc(s, func(m string) string {
		p := reBold.FindStringSubmatch(m)
		inner := p[1]
		if inner == "" {
			inner = p[2]
		}
		return phBold + inner + phBold
	})
	// A heading that was bold already is bold once.
	s = strings.ReplaceAll(s, phBold+phBold, phBold)
	s = reItalic.ReplaceAllString(s, "${1}_${2}_${3}")
	s = reStrike.ReplaceAllString(s, "~$1~")
	s = tables(s)
	s = strings.ReplaceAll(s, phBold, "*")
	for i, c := range codes {
		s = strings.Replace(s, phCode+itoa(i)+phCode, c, 1)
	}
	s = reBlank.ReplaceAllString(s, "\n\n")
	return strings.TrimSpace(s)
}

// tables writes a Markdown table's rows as lines, its cells joined by " · ",
// and drops its separator row.
func tables(s string) string {
	s = reTableSep.ReplaceAllString(s, "")
	return reTableRow.ReplaceAllStringFunc(s, func(m string) string {
		p := reTableRow.FindStringSubmatch(m)
		var cells []string
		for _, c := range strings.Split(p[1], "|") {
			if c = strings.TrimSpace(c); c != "" {
				cells = append(cells, c)
			}
		}
		return strings.Join(cells, " · ")
	})
}

// Split is text in parts of at most max runes each: at a blank line where it
// can, else at a line's end, else at a space, else anywhere.
func Split(text string, max int) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	var parts []string
	for utf8.RuneCountInString(text) > max {
		r := []rune(text)
		head := string(r[:max])
		cut := -1
		for _, sep := range []string{"\n\n", "\n", " "} {
			if i := strings.LastIndex(head, sep); i > len(head)/3 {
				cut = i
				break
			}
		}
		if cut < 0 {
			cut = len(head)
		}
		parts = append(parts, strings.TrimSpace(text[:cut]))
		text = strings.TrimSpace(text[cut:])
	}
	if text != "" {
		parts = append(parts, text)
	}
	return parts
}

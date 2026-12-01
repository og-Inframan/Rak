package expr

import (
	"fmt"
	"strings"
)

// templatePart is a message's literal text or one {expression} piece.
type templatePart struct {
	text string
	expr bool
}

// splitTemplate cuts a message into its text and its {expression} pieces,
// as spec.SplitTemplate does: a piece ends at the brace that closes it,
// quotes and nested braces (a map literal) read as CEL reads them; a }
// with no { is text; a { never closed, and an empty {}, are errors.
func splitTemplate(msg string) ([]templatePart, error) {
	var parts []templatePart
	var text []byte
	flush := func() {
		if len(text) > 0 {
			parts = append(parts, templatePart{text: string(text)})
			text = nil
		}
	}
	for i := 0; i < len(msg); i++ {
		c := msg[i]
		if c != '{' {
			text = append(text, c)
			continue
		}
		end, err := closingBrace(msg, i)
		if err != nil {
			return nil, err
		}
		piece := strings.TrimSpace(msg[i+1 : end])
		if piece == "" {
			return nil, fmt.Errorf("the message %q has an empty {}", msg)
		}
		flush()
		parts = append(parts, templatePart{text: piece, expr: true})
		i = end
	}
	flush()
	return parts, nil
}

// closingBrace is the index of the brace that closes the one at open.
func closingBrace(s string, open int) (int, error) {
	depth := 0
	var quote byte
	for i := open; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			switch {
			case c == '\\':
				i++
			case c == quote:
				quote = 0
			}
			continue
		}
		switch c {
		case '\'', '"':
			quote = c
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i, nil
			}
		}
	}
	return 0, fmt.Errorf("the message %q has a { with no } to close it", s)
}

// TemplatePieces is a message's {expression} pieces, for a check to
// compile each.
func TemplatePieces(msg string) ([]string, error) {
	parts, err := splitTemplate(msg)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, p := range parts {
		if p.expr {
			out = append(out, p.text)
		}
	}
	return out, nil
}

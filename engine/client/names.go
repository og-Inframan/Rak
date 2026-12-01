package client

import (
	"strconv"
	"strings"
	"unicode"
)

// pascal is a snake_case name in PascalCase: delivery_areas, DeliveryAreas.
func pascal(s string) string {
	var b strings.Builder
	up := true
	for _, r := range s {
		if r == '_' || r == '-' || r == ' ' {
			up = true
			continue
		}
		if up {
			b.WriteRune(unicode.ToUpper(r))
			up = false
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// camel is a snake_case name in camelCase.
func camel(s string) string {
	p := pascal(s)
	if p == "" {
		return p
	}
	r := []rune(p)
	r[0] = unicode.ToLower(r[0])
	return string(r)
}

// singular is a collection's name for one of its rows, by English's
// common rules: categories, category; addresses, address; order_items,
// order_item; business stays business.
func singular(name string) string {
	head, last := "", name
	if i := strings.LastIndex(name, "_"); i >= 0 {
		head, last = name[:i+1], name[i+1:]
	}
	switch {
	case strings.HasSuffix(last, "ies") && len(last) > 3:
		last = last[:len(last)-3] + "y"
	case strings.HasSuffix(last, "sses"), strings.HasSuffix(last, "shes"), strings.HasSuffix(last, "ches"),
		strings.HasSuffix(last, "xes"), strings.HasSuffix(last, "zes"):
		last = last[:len(last)-2]
	case strings.HasSuffix(last, "uses") && len(last) > 4:
		last = last[:len(last)-2]
	case strings.HasSuffix(last, "ss"), strings.HasSuffix(last, "us"), strings.HasSuffix(last, "is"):
	case strings.HasSuffix(last, "s") && len(last) > 1:
		last = last[:len(last)-1]
	}
	return head + last
}

// lit is s as a TypeScript string literal.
func lit(s string) string {
	q := strconv.Quote(s)
	// strconv's quoting is JSON's but for \x escapes, which TS reads too;
	// single quotes read as the rest of the file is written.
	inner := q[1 : len(q)-1]
	inner = strings.ReplaceAll(inner, `\"`, `"`)
	inner = strings.ReplaceAll(inner, `'`, `\'`)
	return "'" + inner + "'"
}

// prop is a property's name, quoted where it is not an identifier.
func prop(s string) string {
	if identRe.MatchString(s) {
		return s
	}
	return lit(s)
}

// comment is s fit for a /** */ comment on one line.
func comment(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	return strings.ReplaceAll(s, "*/", "* /")
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

package mcpserver

import (
	"fmt"
	"regexp"
	"strings"
)

// Tool-call markup in a model's text: a call whose arguments ran into one
// another, so that one argument's text holds the next's tags, such as a
// cause that ends `…hide it.</cause> <parameter name="evidence">[…]`. Kept,
// it reaches the admin console and the builder as it is, so a text holding
// it is refused, saying how to send it again; the console strips what was
// kept before (web/src/lib/markup.js).

// toolMarkup is a tag of a tool call: invoke, parameter(s), function_calls
// or function_results, opening or closing, with or without a namespace.
var toolMarkup = regexp.MustCompile(`(?i)</?(?:[a-z][a-z0-9_-]*:)?(?:invoke|parameters?|function_calls|function_results)\b`)

// htmlNames are the arguments' names that are also HTML elements' (a fix may
// hold `<details><summary>…</summary>`): their closing tags are no sign of a
// call's markup.
var htmlNames = map[string]bool{"summary": true, "title": true}

// leakedMarkup is the first tool-call markup text holds, as it stands in
// it, "" for none: a tool call's tag, or the closing tag of one of the
// tool's own arguments (own) that is not also an HTML element's.
func leakedMarkup(text string, own ...string) string {
	at, end := -1, -1
	if loc := toolMarkup.FindStringIndex(text); loc != nil {
		at, end = loc[0], loc[1]
	}
	lower := strings.ToLower(text)
	for _, name := range own {
		if htmlNames[name] {
			continue
		}
		tag := "</" + name + ">"
		if i := strings.Index(lower, tag); i >= 0 && (at < 0 || i < at) {
			at, end = i, i+len(tag)
		}
	}
	if at < 0 {
		return ""
	}
	return text[at:end]
}

// markupProblem is why path's text is refused for the tool-call markup it
// holds, "" where it holds none: what to send instead, so the model can.
func markupProblem(path, text string, own ...string) string {
	tag := leakedMarkup(text, own...)
	if tag == "" {
		return ""
	}
	return fmt.Sprintf("%s holds tool-call markup (%s): the call's arguments ran into one another, so one argument's "+
		"text holds the next's tags. Send the call again with each argument its own JSON field, and %s only its own text, "+
		"with no tags.", path, tag, path)
}

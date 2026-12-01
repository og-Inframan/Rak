package template

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// The tools a project's builders may call of RAK's MCP server are the
// template's, which grows as RAK gives them more: rak_engine_binary, which
// .rak/engine.sh fetches the engine with to run the app in their run, came
// after most projects were made. The Inframan agent gateway lets an agent
// call only the tools its inframan.yaml lists, and it reads them from the
// release that serves, so a run going on can call one as soon as a release
// lists it. ApplyInstructions writes the template's list over a builder's
// before each build, with the builders' instructions; ApplyBuilderTools adds
// what a builder's list lacks of it, and nothing else, which RAK does with
// the checker (ApplyChecker) and before a builder's run, or a run's next
// task, starts.

// EngineBinaryTool is the tool of RAK's MCP server .rak/engine.sh fetches
// the engine with (rak_engine_binary).
const EngineBinaryTool = "engine_binary"

// templateTools are the tools of RAK's MCP server the template gives the
// builder name, in its order: nil for a builder the template has none of
// (the one builder of a project from before), or that it gives no list.
func templateTools(want located, name string) []string {
	if name == legacyBuilder {
		return nil
	}
	for _, t := range want.builders {
		if t.name != name {
			continue
		}
		_, v := rakTools(t.agent)
		names, _ := toolNames(v)
		return names
	}
	return nil
}

// missingTools are want's names have lacks, in want's order.
func missingTools(have, want []string) []string {
	var out []string
	for _, n := range want {
		if !slices.Contains(have, n) {
			out = append(out, n)
		}
	}
	return out
}

// lacking is the tools of RAK's MCP server a builder's list lacks of the
// template's: nil where it lacks none, and for a builder that calls no rak
// server, lists no tools of it (every tool the server lists, as the
// gateway reads it) or lists none ([], none on purpose).
func lacking(b builderRef, want located) ([]string, error) {
	wanted := templateTools(want, b.name)
	if len(wanted) == 0 {
		return nil, nil
	}
	entry, v := rakTools(b.agent)
	if entry == nil || v == nil {
		return nil, nil
	}
	have, ok := toolNames(v)
	if !ok {
		return nil, fmt.Errorf("template: cannot rewrite inframan.yaml: the agent %s's tools of RAK's MCP server are not a list of names", b.name)
	}
	if len(have) == 0 {
		return nil, nil
	}
	return missingTools(have, wanted), nil
}

// addBuilderTools adds to each builder of before the tools of RAK's MCP
// server it lacks of the template's (want's), after its own.
func (e *editor) addBuilderTools(before, want located) error {
	for _, b := range before.builders {
		names, err := lacking(b, want)
		if err != nil {
			return err
		}
		if len(names) == 0 {
			continue
		}
		_, v := rakTools(b.agent)
		if err := e.appendTools(v, names, "the agent "+b.name+"'s tools of RAK's MCP server"); err != nil {
			return err
		}
	}
	return nil
}

// appendTools adds names after the last of the list of names v, as it is
// written: in brackets, after its last name on that name's line; or a
// line each, written as its last line is, after it.
func (e *editor) appendTools(v *yaml.Node, names []string, what string) error {
	refuse := func(why string) error {
		return fmt.Errorf("template: cannot rewrite inframan.yaml: %s %s", what, why)
	}
	if v.Kind != yaml.SequenceNode || v.Anchor != "" || len(v.Content) == 0 {
		return refuse("are not a list RAK can add to")
	}
	last := v.Content[len(v.Content)-1]
	if last.Kind != yaml.ScalarNode || last.Anchor != "" || last.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0 {
		return refuse("do not end in a name")
	}
	start, err := e.offset(last)
	if err != nil {
		return refuse(err.Error())
	}
	line := e.text(last.Line - 1)
	from := start - e.lines[last.Line-1]
	end := scalarEnd(line, from)
	if v.Style&yaml.FlowStyle != 0 && last.Style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle) == 0 {
		// A plain name in brackets ends where its name does, before the
		// comma or bracket after it.
		end = -1
		if n := from + len(last.Value); n <= len(line) && line[from:n] == last.Value {
			end = n
		}
	}
	if end < 0 {
		return refuse("do not end in a name on one line")
	}
	if v.Style&yaml.FlowStyle != 0 {
		e.edits = append(e.edits, edit{start: e.lines[last.Line-1] + end, end: e.lines[last.Line-1] + end,
			text: ", " + strings.Join(names, ", ")})
		return nil
	}
	// A list a line each: its last line, its dash and the spaces after it,
	// is how each name is written.
	prefix := line[:from]
	if strings.TrimSpace(prefix) != "-" {
		return refuse("are not written a name a line")
	}
	if rest := strings.TrimSpace(line[end:]); rest != "" && !strings.HasPrefix(rest, "#") {
		return refuse("do not end in a name on a line of its own")
	}
	at := e.lines[last.Line]
	var b strings.Builder
	b.WriteString(e.breakBefore(at))
	for _, n := range names {
		b.WriteString(prefix + n + e.nl)
	}
	e.edits = append(e.edits, edit{start: at, end: at, text: b.String()})
	return nil
}

// BuilderToolsMissing are the tools of RAK's MCP server the template gives
// the project's builders (builder-<app> and steps-<app>) that each lacks in
// file, by its name: a builder that lacks none is not in it.
func BuilderToolsMissing(file []byte, app string) (map[string][]string, error) {
	if !slugRe.MatchString(app) {
		return nil, fmt.Errorf("template: %q is not an app's slug", app)
	}
	_, want, err := templateBuilders(app)
	if err != nil {
		return nil, err
	}
	l, err := locate(file, app)
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for _, b := range l.builders {
		missing, err := lacking(b, want)
		if err != nil {
			return nil, err
		}
		if len(missing) > 0 {
			out[b.name] = missing
		}
	}
	return out, nil
}

// ApplyBuilderTools adds to each builder agent of file, builder-<app> and
// steps-<app>, the tools of RAK's MCP server the template gives it that its
// list lacks (rak_engine_binary among them, which .rak/engine.sh fetches
// the engine with), after its own, as the list is written: in brackets or
// a line each. Every other line is left as it is, the tools it lists
// included; a builder that calls no rak server, or lists no tools of it,
// and the one builder of a project from before, are left as they are. A
// file whose builders lack none is returned unchanged; the result is read
// back and compared with the file.
func ApplyBuilderTools(file []byte, app string) (out []byte, changed bool, err error) {
	if !slugRe.MatchString(app) {
		return nil, false, fmt.Errorf("template: %q is not an app's slug", app)
	}
	_, want, err := templateBuilders(app)
	if err != nil {
		return nil, false, err
	}
	before, err := locate(file, app)
	if err != nil {
		return nil, false, err
	}
	e := newEditor(file)
	if err := e.addBuilderTools(before, want); err != nil {
		return nil, false, err
	}
	if len(e.edits) == 0 {
		return file, false, nil
	}
	if out, err = e.apply(); err != nil {
		return nil, false, err
	}
	if err := checkBuilderTools(file, out, app, before, want); err != nil {
		return nil, false, fmt.Errorf("template: inframan.yaml's builders' tools could not be added in place: %v", err)
	}
	return out, true, nil
}

// checkBuilderTools reads out back: each builder lists what it listed and
// then what it lacked of the template's, and nothing else of it differs
// from file.
func checkBuilderTools(file, out []byte, app string, before, want located) error {
	var was, is any
	if err := yaml.Unmarshal(file, &was); err != nil {
		return err
	}
	if err := yaml.Unmarshal(out, &is); err != nil {
		return err
	}
	if err := toolsAdded(out, is, app, before, want); err != nil {
		return err
	}
	if !reflect.DeepEqual(was, is) {
		return errors.New("more of it changed than the builders' tools of RAK's MCP server")
	}
	return nil
}

// toolsAdded reads back what addBuilderTools wrote: in out, each builder's
// tools of RAK's MCP server are those it had in the file (before) and then
// what it lacked of the template's (want). It takes those added out of is,
// out decoded, so that what else of the file changed can be compared.
func toolsAdded(out []byte, is any, app string, before, want located) error {
	after, err := locate(out, app)
	if err != nil {
		return errors.New(strings.TrimPrefix(err.Error(), "template: cannot rewrite inframan.yaml: "))
	}
	if len(after.builders) != len(before.builders) {
		return errors.New("its builders changed")
	}
	for i, b := range before.builders {
		a := after.builders[i]
		if a.name != b.name {
			return fmt.Errorf("its builder %s became %s", b.name, a.name)
		}
		added, err := lacking(b, want)
		if err != nil {
			return err
		}
		_, bv := rakTools(b.agent)
		had, _ := toolNames(bv)
		_, av := rakTools(a.agent)
		got, _ := toolNames(av)
		if missing, _ := lacking(a, want); len(missing) > 0 {
			return fmt.Errorf("the agent %s still lacks %s of RAK's MCP server", b.name, strings.Join(missing, ", "))
		}
		if len(added) == 0 {
			continue
		}
		if !slices.Equal(got, append(append([]string{}, had...), added...)) {
			return fmt.Errorf("the agent %s calls %v of RAK's MCP server, not %v and then %v", b.name, got, had, added)
		}
		// The names added, out of the decoded list.
		agent, _ := dig(is, b.path...).(map[string]any)
		list, _ := agent[mcpKey].([]any)
		for _, e := range list {
			if m, ok := e.(map[string]any); ok && m["name"] == rakMCPServer {
				if tools, ok := m[toolsKey].([]any); ok && len(tools) == len(got) {
					m[toolsKey] = tools[:len(had)]
				}
			}
		}
	}
	return nil
}

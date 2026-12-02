package template

import (
	"errors"
	"fmt"
	"io/fs"
	"reflect"
	"strings"

	"gopkg.in/yaml.v3"
)

// A project's builders read what RAK writes of them in its repository: their
// instructions and limits in the builder section of inframan.yaml, and their
// tools and guides under .rak/. Those are committed with the template, once,
// and RAK changes them since: before each build after the first, the
// orchestrator brings them to the template's as it is now (ApplyInstructions,
// BuilderFiles), so a project built before has the new instructions and the
// code map at its next build.

// BuilderFiles are the files of .rak/ RAK keeps for the builders, as the
// template has them, for the app's slug: path → content. The design skills
// are vendored once and left as they were; the design notes are the first
// builder's.
var BuilderFiles = func(app string) (map[string][]byte, error) {
	if !slugRe.MatchString(app) {
		return nil, fmt.Errorf("template: %q is not an app's slug", app)
	}
	out := map[string][]byte{}
	for _, name := range builderFiles {
		raw, err := fs.ReadFile(files, "files/"+name)
		if errors.Is(err, fs.ErrNotExist) {
			if raw, err = fs.ReadFile(files, "files/"+name+".tmpl"); err == nil {
				raw = []byte(strings.ReplaceAll(string(raw), "__APP__", app))
			}
		}
		if err != nil {
			return nil, fmt.Errorf("template: %s: %w", name, err)
		}
		out[name] = raw
	}
	return out, nil
}

// builderFiles are the paths BuilderFiles keeps.
var builderFiles = []string{".rak/tc.sh", ".rak/map.sh", ".rak/admin-routes.sh", ".rak/client.sh", ".rak/engine.sh", ".rak/guide.md", ".rak/platform.md", ".rak/walkthrough.md", ".rak/frontend.md",
	".rak/icons.sh", ".rak/icons.mjs"}

// The keys of a builder agent ApplyInstructions keeps the template's: its
// instructions, and where its context is compacted.
const (
	promptKey    = "prompt"
	limitsKey    = "limits"
	compactAtKey = "compact_at"
	mcpKey       = "mcp"
	toolsKey     = "tools"
	cacheKey     = "cache"
	repoKey      = "repository"
	egressKey    = "egress"
)

// rakMCPServer is the name of RAK's own MCP server among a builder's.
const rakMCPServer = "rak"

// templateBuilders is the template's inframan.yaml for the app, and its
// builders as locate reads them.
func templateBuilders(app string) ([]byte, located, error) {
	raw, err := fs.ReadFile(files, "files/inframan.yaml.tmpl")
	if err != nil {
		return nil, located{}, err
	}
	file := []byte(strings.ReplaceAll(string(raw), "__APP__", app))
	l, err := locate(file, app)
	return file, l, err
}

// ApplyInstructions brings file's builder agents, builder-<app> and
// steps-<app>, to the template's instructions (their prompt), their
// limits' compact_at, their cache and the tools they may call of RAK's MCP
// server (its rak entry's tools, written on one line), editing those lines
// alone:
// everything else of the file is left as it is, its other limits included,
// and a file in the template's already is returned unchanged. The one builder of a project
// made before the steps agent is left as it is: no prompt of the template's
// is its. The result is read back and compared with the file.
func ApplyInstructions(file []byte, app string) (out []byte, changed bool, err error) {
	if !slugRe.MatchString(app) {
		return nil, false, fmt.Errorf("template: %q is not an app's slug", app)
	}
	tmpl, want, err := templateBuilders(app)
	if err != nil {
		return nil, false, err
	}
	before, err := locate(file, app)
	if err != nil {
		return nil, false, err
	}
	te, e := newEditor(tmpl), newEditor(file)
	for _, b := range before.builders {
		if b.name == legacyBuilder {
			continue
		}
		var t *builderRef
		for i := range want.builders {
			if want.builders[i].name == b.name {
				t = &want.builders[i]
			}
		}
		if t == nil {
			continue
		}
		what := "the agent " + b.name
		// Limits added go before the prompt that follows them: an edit at
		// the prompt's first line comes first.
		if err := e.setCompactAt(b.agent, te, t.agent, what); err != nil {
			return nil, false, err
		}
		if err := e.setMCPTools(b.agent, t.agent, what); err != nil {
			return nil, false, err
		}
		if err := e.setCache(b.agent, t.agent, what); err != nil {
			return nil, false, err
		}
		if err := e.addEgress(b.agent, te, t.agent, what); err != nil {
			return nil, false, err
		}
		if err := e.setPrompt(b.agent, te, t.agent, what); err != nil {
			return nil, false, err
		}
	}
	if len(e.edits) == 0 {
		return file, false, nil
	}
	if out, err = e.apply(); err != nil {
		return nil, false, err
	}
	if err := checkInstructions(file, out, app, before, want); err != nil {
		return nil, false, fmt.Errorf("template: inframan.yaml's builders could not be rewritten in place: %v", err)
	}
	return out, true, nil
}

// blockLines are the lines (0-based, first to last) of the block under key
// k: k's own, then every line indented past it, blank lines between them
// included and those after the last left out.
func (e *editor) blockLines(k *yaml.Node) (first, last int) {
	first, last = k.Line-1, k.Line-1
	indent := k.Column - 1
	for i := first + 1; i < e.lineCount(); i++ {
		t := e.text(i)
		if strings.TrimSpace(t) == "" {
			continue
		}
		if indentOf(t) <= indent {
			break
		}
		last = i
	}
	return first, last
}

// reindented is lines (each ending in a break) indented by delta more
// spaces, fewer where delta is negative, written with nl.
func reindented(lines []string, delta int, nl string) string {
	var b strings.Builder
	for _, l := range lines {
		switch {
		case strings.TrimSpace(l) == "":
		case delta > 0:
			l = strings.Repeat(" ", delta) + l
		case delta < 0:
			l = l[min(-delta, indentOf(l)):]
		}
		b.WriteString(l + nl)
	}
	return b.String()
}

// setPrompt writes the template's prompt, key and block, over the agent's
// where they differ, at the agent's indent.
func (e *editor) setPrompt(agent *yaml.Node, te *editor, tAgent *yaml.Node, what string) error {
	tk, tv := pairOf(tAgent, promptKey)
	if tk == nil {
		return fmt.Errorf("template: the template's %s has no prompt", what)
	}
	k, v := pairOf(agent, promptKey)
	if k == nil {
		return fmt.Errorf("template: cannot rewrite inframan.yaml: %s has no prompt", what)
	}
	if v.Kind == yaml.ScalarNode && v.Value == tv.Value {
		return nil
	}
	if v.Kind != yaml.ScalarNode || v.Anchor != "" || k.Line < 1 {
		return fmt.Errorf("template: cannot rewrite inframan.yaml: %s's prompt is not one block of text", what)
	}
	tFirst, tLast := te.blockLines(tk)
	var lines []string
	for i := tFirst; i <= tLast; i++ {
		lines = append(lines, te.text(i))
	}
	first, last := e.blockLines(k)
	// A line of spaces alone after the block is the block's text too, as
	// YAML reads it: it goes with the prompt it ends.
	for last+1 < e.lineCount() && e.text(last+1) != "" && strings.TrimSpace(e.text(last+1)) == "" {
		last++
	}
	if v.Style&(yaml.LiteralStyle|yaml.FoldedStyle) == 0 {
		// Written on its key's line, quoted: the key's line alone, and the
		// lines a quoted scalar runs on to.
		last = max(last, v.Line-1)
	}
	e.edits = append(e.edits, edit{start: e.lines[first], end: e.lines[last+1],
		text: e.breakBefore(e.lines[last+1]) + reindented(lines, (k.Column-1)-(tk.Column-1), e.nl)})
	return nil
}

// setCompactAt makes the agent's limits' compact_at the template's: its
// limits added, with the template's comment, after the agent's turns where it
// has none; its compact_at added to its limits, or written over the one
// there. Any other limit is kept.
func (e *editor) setCompactAt(agent *yaml.Node, te *editor, tAgent *yaml.Node, what string) error {
	tlk, tl := pairOf(tAgent, limitsKey)
	if tlk == nil {
		return nil
	}
	_, tc := pairOf(tl, compactAtKey)
	if tc == nil {
		return nil
	}
	lk, l := pairOf(agent, limitsKey)
	if lk == nil {
		// The template's limits, with the comment above them, after the
		// agent's last limit of a run.
		first, last := te.blockLines(tlk)
		for first > 0 && strings.HasPrefix(strings.TrimSpace(te.text(first-1)), "#") {
			first--
		}
		var lines []string
		for i := first; i <= last; i++ {
			lines = append(lines, strings.TrimPrefix(te.text(i), strings.Repeat(" ", tlk.Column-1)))
		}
		return e.insert(agent, []string{"max_turns", "timeout_minutes", "repository", "run"}, reindented(lines, 0, e.nl), what, limitsKey)
	}
	name := what + "'s limits"
	if l.Kind != yaml.MappingNode || l.Style&yaml.FlowStyle != 0 || l.Anchor != "" || len(l.Content) == 0 {
		return fmt.Errorf("template: cannot rewrite inframan.yaml: %s are not written as a block", name)
	}
	_, c := pairOf(l, compactAtKey)
	if c == nil {
		var keys []string
		for i := 0; i+1 < len(l.Content); i += 2 {
			keys = append(keys, l.Content[i].Value)
		}
		return e.insert(l, keys, compactAtKey+": "+tc.Value+e.nl, name, compactAtKey)
	}
	if c.Kind == yaml.ScalarNode && c.Value == tc.Value {
		return nil
	}
	return e.replaceToken(c, tc.Value, name+"' "+compactAtKey)
}

// setCache makes the agent's cache: the template's (false: its runs have no
// cache disk of Inframan's), written over the one there or added after its
// repository: line (its run: line where it has none). A template agent that
// says nothing of its cache leaves the agent's as it is.
func (e *editor) setCache(agent, tAgent *yaml.Node, what string) error {
	_, tc := pairOf(tAgent, cacheKey)
	if tc == nil {
		return nil
	}
	k, c := pairOf(agent, cacheKey)
	if k == nil {
		after := []string{repoKey}
		if rk, _ := pairOf(agent, repoKey); rk == nil {
			after = []string{"run"}
		}
		return e.insert(agent, after, cacheKey+": "+tc.Value+e.nl, what, cacheKey)
	}
	if c.Kind == yaml.ScalarNode && c.Value == tc.Value {
		return nil
	}
	if c.Kind != yaml.ScalarNode || c.Anchor != "" {
		return fmt.Errorf("template: cannot rewrite inframan.yaml: %s's %s is not written as one value on its line", what, cacheKey)
	}
	return e.replaceToken(c, tc.Value, what+"'s "+cacheKey)
}

// hostsOf are an egress: sequence's hosts, ok false where it is not a block
// sequence of one-word hosts RAK can add a line to.
func hostsOf(v *yaml.Node) (hosts []string, ok bool) {
	if v == nil || v.Kind != yaml.SequenceNode || v.Style&yaml.FlowStyle != 0 || v.Anchor != "" || len(v.Content) == 0 {
		return nil, false
	}
	for _, n := range v.Content {
		if n.Kind != yaml.ScalarNode || n.Anchor != "" || n.Alias != nil || strings.ContainsAny(n.Value, " \t\n") {
			return nil, false
		}
		hosts = append(hosts, n.Value)
	}
	return hosts, true
}

// missingHosts are the template's egress hosts the agent's lacks, in the
// template's order.
func missingHosts(have, want []string) []string {
	seen := map[string]bool{}
	for _, h := range have {
		seen[h] = true
	}
	var out []string
	for _, h := range want {
		if !seen[h] {
			out = append(out, h)
			seen[h] = true
		}
	}
	return out
}

// addEgress gives the agent's egress: the hosts the template's has and it
// lacks, each its template's line (and comment) after the agent's last host.
// A host it has, the template's or one written by hand, is kept: a host is
// only ever added. An agent with no egress: list, or one written other than
// as a block of one host a line, is left as it is.
func (e *editor) addEgress(agent *yaml.Node, te *editor, tAgent *yaml.Node, what string) error {
	tv := valueOf(tAgent, egressKey)
	want, ok := hostsOf(tv)
	if !ok {
		return nil
	}
	v := valueOf(agent, egressKey)
	have, ok := hostsOf(v)
	if !ok {
		return nil
	}
	add := missingHosts(have, want)
	if len(add) == 0 {
		return nil
	}
	last := v.Content[len(v.Content)-1]
	if last.Line < 1 || last.Line > e.lineCount() {
		return nil
	}
	indent := indentOf(e.text(last.Line - 1))
	var b strings.Builder
	for _, h := range add {
		line := "- " + h
		for _, n := range tv.Content {
			if n.Value == h {
				line = strings.TrimSpace(te.text(n.Line - 1))
			}
		}
		b.WriteString(strings.Repeat(" ", indent) + line + e.nl)
	}
	at := e.lines[last.Line]
	e.edits = append(e.edits, edit{start: at, end: at, text: e.breakBefore(at) + b.String()})
	return nil
}

// rakTools is the tools: value of the rak entry of an agent's mcp: list,
// and that entry; nil where it has none.
func rakTools(agent *yaml.Node) (entry, tools *yaml.Node) {
	list := valueOf(agent, mcpKey)
	if list == nil || list.Kind != yaml.SequenceNode {
		return nil, nil
	}
	for _, e := range list.Content {
		if e.Kind != yaml.MappingNode {
			continue
		}
		if n := valueOf(e, "name"); n != nil && n.Kind == yaml.ScalarNode && n.Value == rakMCPServer {
			return e, valueOf(e, toolsKey)
		}
	}
	return nil, nil
}

// toolNames are a tools: sequence's names, ok false where it is not a
// sequence of names.
func toolNames(v *yaml.Node) (names []string, ok bool) {
	if v == nil || v.Kind != yaml.SequenceNode {
		return nil, false
	}
	for _, n := range v.Content {
		if n.Kind != yaml.ScalarNode {
			return nil, false
		}
		names = append(names, n.Value)
	}
	return names, true
}

// setMCPTools makes the tools the agent may call of RAK's MCP server the
// template's, where it calls the server: the one line of them written over.
// An agent that names no rak server, or names its tools other than on one
// line, is left as it is.
func (e *editor) setMCPTools(agent, tAgent *yaml.Node, what string) error {
	_, tv := rakTools(tAgent)
	want, ok := toolNames(tv)
	if !ok {
		return nil
	}
	entry, v := rakTools(agent)
	if entry == nil || v == nil {
		return nil
	}
	have, ok := toolNames(v)
	if ok && strings.Join(have, ",") == strings.Join(want, ",") {
		return nil
	}
	if !ok || v.Style&yaml.FlowStyle == 0 || v.Anchor != "" {
		return fmt.Errorf("template: cannot rewrite inframan.yaml: %s's tools of RAK's MCP server are not written on one line", what)
	}
	return e.replaceFlow(v, "["+strings.Join(want, ", ")+"]", what+"'s tools of RAK's MCP server")
}

// checkInstructions reads out back: each builder the template has is in
// its instructions and compacts where it does, and nothing else of the file
// differs.
func checkInstructions(file, out []byte, app string, before, want located) error {
	after, err := locate(out, app)
	if err != nil {
		return errors.New(strings.TrimPrefix(err.Error(), "template: cannot rewrite inframan.yaml: "))
	}
	if len(after.builders) != len(before.builders) {
		return fmt.Errorf("its builders changed")
	}
	for i, b := range after.builders {
		if b.name != before.builders[i].name {
			return fmt.Errorf("its builder %s became %s", before.builders[i].name, b.name)
		}
		for _, t := range want.builders {
			if t.name != b.name || b.name == legacyBuilder {
				continue
			}
			if p, tp := valueOf(b.agent, promptKey), valueOf(t.agent, promptKey); p == nil || p.Value != tp.Value {
				return fmt.Errorf("the agent %s's prompt is not the template's", b.name)
			}
			if c, tc := valueOf(valueOf(b.agent, limitsKey), compactAtKey), valueOf(valueOf(t.agent, limitsKey), compactAtKey); tc != nil && (c == nil || c.Value != tc.Value) {
				return fmt.Errorf("the agent %s does not compact at %s", b.name, tc.Value)
			}
			if c, tc := valueOf(b.agent, cacheKey), valueOf(t.agent, cacheKey); tc != nil && (c == nil || c.Value != tc.Value) {
				return fmt.Errorf("the agent %s's cache is not the template's", b.name)
			}
			if have, ok := hostsOf(valueOf(b.agent, egressKey)); ok {
				if want, ok := hostsOf(valueOf(t.agent, egressKey)); ok && len(missingHosts(have, want)) > 0 {
					return fmt.Errorf("the agent %s's egress lacks the template's %s", b.name, strings.Join(missingHosts(have, want), ", "))
				}
			}
			if entry, v := rakTools(b.agent); entry != nil {
				_, tv := rakTools(t.agent)
				have, _ := toolNames(v)
				want, _ := toolNames(tv)
				if strings.Join(have, ",") != strings.Join(want, ",") {
					return fmt.Errorf("the agent %s's tools of RAK's MCP server are not the template's", b.name)
				}
			}
		}
	}
	var was, is any
	if err := yaml.Unmarshal(file, &was); err != nil {
		return err
	}
	if err := yaml.Unmarshal(out, &is); err != nil {
		return err
	}
	for _, doc := range []any{was, is} {
		for _, b := range before.builders {
			if b.name == legacyBuilder {
				continue
			}
			drop(doc, b.path, promptKey)
			drop(doc, b.path, cacheKey)
			dropRAKTools(doc, b.path)
			dropAddedHosts(doc, was, b.path)
			drop(doc, append(append([]string{}, b.path...), limitsKey), compactAtKey)
			// Limits that held compact_at alone go with it.
			if l := dig(doc, append(append([]string{}, b.path...), limitsKey)...); l != nil {
				if m, ok := l.(map[string]any); ok && len(m) == 0 {
					drop(doc, b.path, limitsKey)
				}
			}
		}
	}
	if !reflect.DeepEqual(was, is) {
		return fmt.Errorf("more of it changed than the builders' prompts, limits and hosts")
	}
	return nil
}

// dropAddedHosts takes out of the egress: of the agent at path of a decoded
// document the hosts the agent's egress in was lacks: those addEgress added,
// for comparing what else of it changed.
func dropAddedHosts(doc, was any, path []string) {
	agent, _ := dig(doc, path...).(map[string]any)
	list, ok := agent[egressKey].([]any)
	if !ok {
		return
	}
	before, _ := dig(was, append(append([]string{}, path...), egressKey)...).([]any)
	had := map[any]bool{}
	for _, h := range before {
		had[h] = true
	}
	kept := make([]any, 0, len(list))
	for _, h := range list {
		if had[h] {
			kept = append(kept, h)
		}
	}
	agent[egressKey] = kept
}

// dropRAKTools takes the tools of RAK's MCP server out of the agent at path
// of a decoded document, for comparing what else of it changed.
func dropRAKTools(doc any, path []string) {
	agent, _ := dig(doc, path...).(map[string]any)
	list, _ := agent[mcpKey].([]any)
	for _, e := range list {
		if m, ok := e.(map[string]any); ok && m["name"] == rakMCPServer {
			delete(m, toolsKey)
		}
	}
}

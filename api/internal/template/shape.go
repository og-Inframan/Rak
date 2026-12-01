package template

import (
	"bytes"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/og-inframan/rak/api/internal/plans"
)

// A project's repository is written in its owner's plan's shape
// (docs/plans/plans-and-credits.md, Template): the light agents or the full
// ones, and an app that scales to zero or is always on. Both are in
// inframan.yaml alone, in the lines a shape changes: the builder agents'
// model, effort and budget, and the scaling of each of the app's web
// services. Everything else of a repository is the same in every shape.
//
// RenderShape is Render with its inframan.yaml put in the shape by
// ApplyShape, so a new repository and one the plan sync rewrote read alike,
// line for line.

// FullShape is the shape every repository had before plans, which Render
// writes.
var FullShape = plans.Shape{Agents: plans.AgentsFull, Hosting: plans.HostingAlwaysOn}

// RenderShape is Render in a shape.
func RenderShape(app string, vars Vars, shape plans.Shape) (map[string][]byte, error) {
	if _, ok := plans.ParseShape(shape.String()); !ok {
		return nil, fmt.Errorf("template: %q is not a shape", shape.String())
	}
	files, err := Render(app, vars)
	if err != nil || shape == FullShape {
		return files, err
	}
	out, _, err := ApplyShape(files["inframan.yaml"], app, shape)
	if err != nil {
		return nil, err
	}
	files["inframan.yaml"] = out
	return files, nil
}

// field is one key of a mapping a shape writes, and its value as YAML
// writes it.
type field struct {
	key, token string
	// value and tag are the token as YAML reads it: what a file's own value
	// is compared with, however it is quoted.
	value, tag string
}

func fields(kv ...string) []field {
	out := make([]field, 0, len(kv)/2)
	for i := 0; i+1 < len(kv); i += 2 {
		var n yaml.Node
		if err := yaml.Unmarshal([]byte(kv[i+1]), &n); err != nil || len(n.Content) != 1 || n.Content[0].Kind != yaml.ScalarNode {
			panic(fmt.Sprintf("template: %s: %s is not a scalar", kv[i], kv[i+1]))
		}
		out = append(out, field{key: kv[i], token: kv[i+1], value: n.Content[0].Value, tag: n.Content[0].ShortTag()})
	}
	return out
}

// agentShape is what a builder agent runs with. An effort of "" is none:
// the agent has no effort key, which ApplyShape takes out where it is.
type agentShape struct {
	model, effort string
	budget        []field
}

var (
	// The full builders are the template's own, which
	// TestTheFullShapeIsTheTemplates holds these to. A project made before
	// the steps agent has one builder, named builder, which builds every
	// step: in the full shape it is the first builder. Both are Sonnet:
	// RAK keeps Opus for UI design, the designer's
	// (docs/plans/opus-for-designs.md).
	//
	// The plan sync knows a repository's shape by its name alone
	// (plans.Shape.String), which says nothing of these: a release that
	// changes them clears the applied shape of the projects in theirs, as
	// migration 0015 did for the full shape, so the plan sync writes each
	// project's inframan.yaml again.
	fullFirst = agentShape{model: "anthropic/claude-sonnet-5-5", effort: "medium", budget: fields("run", `"$8"`, "month", `"$40"`)}
	fullSteps = agentShape{model: "anthropic/claude-sonnet-5-5", effort: "medium", budget: fields("run", `"$20"`, "month", `"$40"`)}
	// The Haiku builders are the full ones on Haiku, the same effort and
	// budget: Showcase's (plans.AgentsHaiku, docs/plans/haiku-builders.md).
	haikuFirst = agentShape{model: "anthropic/claude-haiku-5-5", effort: "medium", budget: fullFirst.budget}
	haikuSteps = agentShape{model: "anthropic/claude-haiku-5-5", effort: "medium", budget: fullSteps.budget}
	// The light builders are both DeepSeek's flash model, through Prod's
	// OpenRouter connection, held to a run's budget. It has no effort: an
	// effort is an OpenCode variant, which this model does not have.
	liteAgent = agentShape{model: "openrouter/deepseek/deepseek-v4.1-flash", budget: fields("run", `"$0.60"`)}

	// An always-on web service runs one copy; one that scales to zero runs
	// on Knative with at most one, and none while nobody visits.
	alwaysOnScaling    = fields("type", `"off"`, "min_replicas", "1")
	scaleToZeroScaling = fields("type", "concurrency", "min_replicas", "0", "max_replicas", "1")
)

// legacyBuilder is the one builder agent of a project made before the steps
// agent: step 1, every later step, each change and each fix.
const legacyBuilder = "builder"

// role is which of a shape's builders an agent of the file is.
type role int

const (
	roleFirst role = iota
	roleSteps
)

func (s agentShape) String() string {
	if s.effort == "" {
		return s.model + " with no effort"
	}
	return s.model + " at " + s.effort
}

func agentsFor(a plans.Agents, r role) agentShape {
	switch {
	case a == plans.AgentsLite:
		return liteAgent
	case a == plans.AgentsHaiku && r == roleSteps:
		return haikuSteps
	case a == plans.AgentsHaiku:
		return haikuFirst
	case r == roleSteps:
		return fullSteps
	default:
		return fullFirst
	}
}

func scalingFor(h plans.Hosting) []field {
	if h == plans.HostingScaleToZero {
		return scaleToZeroScaling
	}
	return alwaysOnScaling
}

// ApplyShape rewrites a project's inframan.yaml (the file as its repository
// holds it, builders' changes and all) to shape: the builders' models,
// efforts and budgets, and the scaling of the app's web services. Everything
// else is left as it is, comments included. changed is false when the file
// is in the shape already.
//
// The file is read with yaml.v3 to find what a shape changes, and each of
// those values is written over where it stands, in the style it is written
// (on one line, or as a block), so every other line stays byte for byte. A
// value written so that it cannot be is refused, saying which, and so is a
// file the edits would change in any other way: the result is read back
// and compared with the file before it is returned.
//
// It reads every form the template has had: the app and its builders in two
// sections under applications:, or in one application; the builders
// builder-<app> and steps-<app>, or the one builder of a project made
// before the steps agent. It never adds or removes a service: a release
// refuses a file that drops one, and a builder may have added any.
func ApplyShape(file []byte, app string, shape plans.Shape) (out []byte, changed bool, err error) {
	if _, ok := plans.ParseShape(shape.String()); !ok {
		return nil, false, fmt.Errorf("template: %q is not a shape", shape.String())
	}
	if !slugRe.MatchString(app) {
		return nil, false, fmt.Errorf("template: %q is not an app's slug", app)
	}
	before, err := locate(file, app)
	if err != nil {
		return nil, false, err
	}
	e := newEditor(file)
	for _, b := range before.builders {
		want := agentsFor(shape.Agents, b.role)
		what := "the agent " + b.name
		if err := e.setScalar(b.agent, "model", want.model, what, []string{"run"}); err != nil {
			return nil, false, err
		}
		if want.effort == "" {
			if err := e.removeScalar(b.agent, "effort", what); err != nil {
				return nil, false, err
			}
		} else if err := e.setScalar(b.agent, "effort", want.effort, what, []string{"model", "run"}); err != nil {
			return nil, false, err
		}
		if err := e.setMapping(b.agent, "budget", want.budget, true, what, []string{"effort", "model", "run"}); err != nil {
			return nil, false, err
		}
	}
	scaling := scalingFor(shape.Hosting)
	for _, w := range before.web {
		if err := e.setMapping(w.service, "scaling", scaling, false, "the service "+w.name, []string{"type", "port", "auto_domain"}); err != nil {
			return nil, false, err
		}
	}
	if len(e.edits) == 0 {
		return file, false, nil
	}
	out, err = e.apply()
	if err != nil {
		return nil, false, err
	}
	if err := checkApplied(file, out, app, shape, before); err != nil {
		return nil, false, fmt.Errorf("template: inframan.yaml could not be rewritten in place: %v", err)
	}
	return out, true, nil
}

// builderRef is a builder agent of the file: its service's name, its agent:
// mapping, and which builder it is.
type builderRef struct {
	name  string
	agent *yaml.Node
	role  role
	path  []string // the agent: mapping's keys from the file's top
}

// webRef is a web service of the app's section.
type webRef struct {
	name    string
	service *yaml.Node
	path    []string
}

type located struct {
	builders []builderRef
	web      []webRef
}

// locate finds the builders and the app's web services in file.
func locate(file []byte, app string) (located, error) {
	refuse := func(format string, a ...any) (located, error) {
		return located{}, fmt.Errorf("template: cannot rewrite inframan.yaml: "+format, a...)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(file, &doc); err != nil {
		return refuse("it does not read as YAML: %v", err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return refuse("it is not a mapping")
	}
	root := doc.Content[0]
	var appSec, builderSec *yaml.Node
	var appPath, builderPath []string
	if apps := valueOf(root, "applications"); apps != nil {
		if apps.Kind != yaml.MappingNode {
			return refuse("its applications: is not a mapping")
		}
		if appSec = valueOf(apps, app); appSec == nil || appSec.Kind != yaml.MappingNode {
			return refuse("it has no section %s under applications:", app)
		}
		appPath = []string{"applications", app}
		if builderSec = valueOf(apps, BuilderApplication(app)); builderSec != nil {
			if builderSec.Kind != yaml.MappingNode {
				return refuse("its section %s is not a mapping", BuilderApplication(app))
			}
			builderPath = []string{"applications", BuilderApplication(app)}
		}
	} else {
		// One application: the app and its builder are its services.
		if a := valueOf(root, "application"); a != nil && a.Value != app {
			return refuse("it is the application %q, not %s", a.Value, app)
		}
		appSec = root
	}
	if builderSec == nil {
		builderSec, builderPath = appSec, appPath
	}

	services := func(sec *yaml.Node, path []string) (*yaml.Node, error) {
		s := valueOf(sec, "services")
		if s == nil || s.Kind != yaml.MappingNode {
			name := "the file"
			if len(path) > 0 {
				name = "the section " + path[len(path)-1]
			}
			return nil, fmt.Errorf("template: cannot rewrite inframan.yaml: %s has no services: mapping", name)
		}
		return s, nil
	}
	appServices, err := services(appSec, appPath)
	if err != nil {
		return located{}, err
	}
	builderServices, err := services(builderSec, builderPath)
	if err != nil {
		return located{}, err
	}

	var l located
	roles := map[string]role{BuilderAgent(app): roleFirst, StepsAgent(app): roleSteps, legacyBuilder: roleFirst}
	for i := 0; i+1 < len(builderServices.Content); i += 2 {
		name, svc := builderServices.Content[i].Value, builderServices.Content[i+1]
		r, ok := roles[name]
		if !ok {
			continue
		}
		if svc.Kind != yaml.MappingNode {
			continue
		}
		if t := valueOf(svc, "type"); t == nil || t.Value != "agent" {
			continue
		}
		if svc.Style&yaml.FlowStyle != 0 {
			return refuse("the agent %s is written on one line; RAK rewrites a builder written as a block", name)
		}
		agent := valueOf(svc, "agent")
		if agent == nil || agent.Kind != yaml.MappingNode {
			return refuse("the agent %s has no agent: mapping", name)
		}
		if agent.Style&yaml.FlowStyle != 0 || len(agent.Content) == 0 {
			return refuse("the agent %s's agent: is written on one line; RAK rewrites it written as a block", name)
		}
		l.builders = append(l.builders, builderRef{name: name, agent: agent, role: r, path: append(append([]string{}, builderPath...), "services", name, "agent")})
	}
	if len(l.builders) == 0 {
		return refuse("it declares no builder agent (%s, %s or %s)", BuilderAgent(app), StepsAgent(app), legacyBuilder)
	}
	for i := 0; i+1 < len(appServices.Content); i += 2 {
		name, svc := appServices.Content[i].Value, appServices.Content[i+1]
		if svc.Kind != yaml.MappingNode {
			continue
		}
		if t := valueOf(svc, "type"); t == nil || t.Kind != yaml.ScalarNode || t.Value != "web" {
			continue
		}
		if svc.Style&yaml.FlowStyle != 0 {
			return refuse("the service %s is written on one line; RAK rewrites a web service written as a block", name)
		}
		l.web = append(l.web, webRef{name: name, service: svc, path: append(append([]string{}, appPath...), "services", name)})
	}
	return l, nil
}

// valueOf is the value of key in a mapping, or nil.
func valueOf(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

func pairOf(m *yaml.Node, key string) (k, v *yaml.Node) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i], m.Content[i+1]
		}
	}
	return nil, nil
}

// equal says a node holds exactly want's fields, however each is written.
func equal(v *yaml.Node, want []field) bool {
	if v == nil || v.Kind != yaml.MappingNode || len(v.Content) != 2*len(want) {
		return false
	}
	for _, f := range want {
		got := valueOf(v, f.key)
		if got == nil || got.Kind != yaml.ScalarNode || got.Value != f.value || got.ShortTag() != f.tag {
			return false
		}
	}
	return true
}

func flowText(fs []field) string {
	parts := make([]string, len(fs))
	for i, f := range fs {
		parts[i] = f.key + ": " + f.token
	}
	return "{" + strings.Join(parts, ", ") + "}"
}

func blockText(fs []field, indent int, nl string) string {
	var b strings.Builder
	for _, f := range fs {
		b.WriteString(strings.Repeat(" ", indent) + f.key + ": " + f.token + nl)
	}
	return b.String()
}

// edit replaces file[start:end] with text; start == end inserts it.
type edit struct {
	start, end int
	text       string
}

// editor collects edits to a file at its nodes' places.
type editor struct {
	file  []byte
	lines []int // the offset each line starts at, and len(file) last
	nl    string
	edits []edit
}

func newEditor(file []byte) *editor {
	e := &editor{file: file, nl: "\n", lines: []int{0}}
	if bytes.Contains(file, []byte("\r\n")) {
		e.nl = "\r\n"
	}
	for i, c := range file {
		if c == '\n' {
			e.lines = append(e.lines, i+1)
		}
	}
	if e.lines[len(e.lines)-1] != len(file) {
		e.lines = append(e.lines, len(file))
	}
	return e
}

// lineCount is how many lines the file has.
func (e *editor) lineCount() int { return len(e.lines) - 1 }

// text is line i (0-based) without its line break.
func (e *editor) text(i int) string {
	return strings.TrimRight(string(e.file[e.lines[i]:e.lines[i+1]]), "\r\n")
}

// offset is where a node starts in the file: yaml.v3's lines and columns
// count from 1, its columns in characters.
func (e *editor) offset(n *yaml.Node) (int, error) {
	if n.Line < 1 || n.Line > e.lineCount() {
		return 0, fmt.Errorf("line %d is not in the file", n.Line)
	}
	line := e.text(n.Line - 1)
	at := 0
	for col := 1; col < n.Column; col++ {
		if at >= len(line) {
			return 0, fmt.Errorf("column %d of line %d is past its end", n.Column, n.Line)
		}
		_, w := utf8.DecodeRuneInString(line[at:])
		at += w
	}
	return e.lines[n.Line-1] + at, nil
}

func indentOf(line string) int { return len(line) - len(strings.TrimLeft(line, " ")) }

// setScalar makes key of the mapping m the string value, writing over the
// one there in its quoting, or adding it after whichever of after's keys
// comes last in m.
func (e *editor) setScalar(m *yaml.Node, key, value, what string, after []string) error {
	k, v := pairOf(m, key)
	if k == nil {
		return e.insert(m, after, key+": "+value+e.nl, what, key)
	}
	if v.Kind == yaml.ScalarNode && v.Value == value && v.ShortTag() == "!!str" {
		return nil
	}
	if v.Kind != yaml.ScalarNode || v.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0 || v.Anchor != "" {
		return fmt.Errorf("template: cannot rewrite inframan.yaml: %s's %s is not written as one value on its line", what, key)
	}
	token := value
	switch {
	case v.Style&yaml.DoubleQuotedStyle != 0:
		token = strconv.Quote(value)
	case v.Style&yaml.SingleQuotedStyle != 0:
		token = "'" + strings.ReplaceAll(value, "'", "''") + "'"
	}
	return e.replaceToken(v, token, what+"'s "+key)
}

// setMapping makes key of the mapping m hold exactly want: written over the
// mapping there on its line or as its block, as it is written; or added
// after whichever of after's keys comes last in m, as a block where block
// says and on one line otherwise.
func (e *editor) setMapping(m *yaml.Node, key string, want []field, block bool, what string, after []string) error {
	k, v := pairOf(m, key)
	if k == nil {
		text := key + ": " + flowText(want) + e.nl
		if block {
			text = key + ":" + e.nl + blockText(want, 2, e.nl) // indented again by insert
		}
		return e.insert(m, after, text, what, key)
	}
	if equal(v, want) {
		return nil
	}
	name := what + "'s " + key
	if v.Anchor != "" || v.Kind == yaml.AliasNode {
		return fmt.Errorf("template: cannot rewrite inframan.yaml: %s is an anchor or an alias", name)
	}
	switch {
	case v.Kind == yaml.MappingNode && v.Style&yaml.FlowStyle != 0:
		return e.replaceFlow(v, flowText(want), name)
	case v.Kind == yaml.MappingNode && len(v.Content) > 0:
		return e.replaceBlock(k, v, blockText(want, v.Column-1, e.nl), name)
	case v.Kind == yaml.ScalarNode && v.ShortTag() == "!!null" && v.Value == "":
		// Written as nothing: the block goes under the key.
		at := e.lines[k.Line]
		e.edits = append(e.edits, edit{start: at, end: at, text: e.breakBefore(at) + blockText(want, k.Column-1+2, e.nl)})
		return nil
	case v.Kind == yaml.ScalarNode && v.ShortTag() == "!!null":
		return e.replaceToken(v, flowText(want), name)
	}
	return fmt.Errorf("template: cannot rewrite inframan.yaml: %s is not a mapping", name)
}

// breakBefore is the line break text inserted at offset at needs first: at
// the end of a file whose last line has none.
func (e *editor) breakBefore(at int) string {
	if at == len(e.file) && at > 0 && e.file[at-1] != '\n' {
		return e.nl
	}
	return ""
}

// removeScalar takes key out of the block mapping m, where m has it: the
// line it is written on, which must hold that key and its one value alone
// (a comment after it goes with it). A comment on the lines above it stays.
func (e *editor) removeScalar(m *yaml.Node, key, what string) error {
	k, v := pairOf(m, key)
	if k == nil {
		return nil
	}
	name := what + "'s " + key
	if m.Style&yaml.FlowStyle != 0 || v.Kind != yaml.ScalarNode || v.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0 ||
		v.Anchor != "" || k.Line != v.Line {
		return fmt.Errorf("template: cannot rewrite inframan.yaml: %s is not written as one value on its line", name)
	}
	start, err := e.offset(k)
	if err != nil {
		return fmt.Errorf("template: cannot rewrite inframan.yaml: %s: %v", name, err)
	}
	line := e.text(k.Line - 1)
	// The line's text after the key's value: after its colon where it is
	// written as nothing.
	end := strings.Index(line[start-e.lines[k.Line-1]:], ":") + start - e.lines[k.Line-1] + 1
	if v.Value != "" || v.ShortTag() != "!!null" {
		from, err := e.offset(v)
		if err != nil {
			return fmt.Errorf("template: cannot rewrite inframan.yaml: %s: %v", name, err)
		}
		end = scalarEnd(line, from-e.lines[k.Line-1])
	}
	if end < 0 || strings.TrimSpace(line[:start-e.lines[k.Line-1]]) != "" {
		return fmt.Errorf("template: cannot rewrite inframan.yaml: %s is not written on a line of its own", name)
	}
	if rest := strings.TrimSpace(line[end:]); rest != "" && !strings.HasPrefix(rest, "#") {
		return fmt.Errorf("template: cannot rewrite inframan.yaml: %s shares its line", name)
	}
	e.edits = append(e.edits, edit{start: e.lines[k.Line-1], end: e.lines[k.Line]})
	return nil
}

// insert adds lines (indented as m's keys, each ending in a break) after
// the line that ends whichever of after's keys in m comes last.
func (e *editor) insert(m *yaml.Node, after []string, lines, what, key string) error {
	if m.Style&yaml.FlowStyle != 0 || len(m.Content) == 0 {
		return fmt.Errorf("template: cannot rewrite inframan.yaml: %s has no %s, and is not a block RAK can add it to", what, key)
	}
	line := 0
	for _, a := range after {
		k, v := pairOf(m, a)
		if k == nil || v.Kind != yaml.ScalarNode || v.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0 || strings.ContainsAny(v.Value, " \t\n") {
			// Only a one-word value is surely on one line.
			continue
		}
		line = max(line, v.Line)
	}
	if line == 0 {
		return fmt.Errorf("template: cannot rewrite inframan.yaml: %s has no %s, and no %s on a line of its own to add it after", what, key, strings.Join(after, " or "))
	}
	indent := strings.Repeat(" ", m.Content[0].Column-1)
	at := e.lines[line]
	var b strings.Builder
	b.WriteString(e.breakBefore(at))
	for _, l := range strings.SplitAfter(lines, e.nl) {
		if l != "" {
			b.WriteString(indent + l)
		}
	}
	e.edits = append(e.edits, edit{start: at, end: at, text: b.String()})
	return nil
}

// replaceToken writes token over the scalar v, on its line.
func (e *editor) replaceToken(v *yaml.Node, token, name string) error {
	start, err := e.offset(v)
	if err != nil {
		return fmt.Errorf("template: cannot rewrite inframan.yaml: %s: %v", name, err)
	}
	line := e.text(v.Line - 1)
	from := start - e.lines[v.Line-1]
	end := scalarEnd(line, from)
	if end < 0 {
		return fmt.Errorf("template: cannot rewrite inframan.yaml: %s is not written on one line", name)
	}
	e.edits = append(e.edits, edit{start: start, end: e.lines[v.Line-1] + end, text: token})
	return nil
}

// replaceFlow writes text over the mapping v written on one line.
func (e *editor) replaceFlow(v *yaml.Node, text, name string) error {
	start, err := e.offset(v)
	if err != nil {
		return fmt.Errorf("template: cannot rewrite inframan.yaml: %s: %v", name, err)
	}
	line := e.text(v.Line - 1)
	end := flowEnd(line, start-e.lines[v.Line-1])
	if end < 0 {
		return fmt.Errorf("template: cannot rewrite inframan.yaml: %s is written in braces across lines", name)
	}
	e.edits = append(e.edits, edit{start: start, end: e.lines[v.Line-1] + end, text: text})
	return nil
}

// replaceBlock writes lines over the block mapping v under its key k: every
// line after k's down to v's last, a line of v's being one indented as far
// as its keys, or a blank one between such lines.
func (e *editor) replaceBlock(k, v *yaml.Node, lines, name string) error {
	childIndent := v.Column - 1
	last := lastLine(v) - 1 // 0-based
	for i := last + 1; i < e.lineCount(); i++ {
		t := e.text(i)
		if strings.TrimSpace(t) == "" {
			continue
		}
		if indentOf(t) < childIndent {
			break
		}
		last = i
	}
	if k.Line-1 >= last || indentOf(e.text(v.Line-1)) != childIndent {
		return fmt.Errorf("template: cannot rewrite inframan.yaml: %s is not a block under its key", name)
	}
	e.edits = append(e.edits, edit{start: e.lines[k.Line], end: e.lines[last+1], text: e.breakBefore(e.lines[last+1]) + lines})
	return nil
}

// lastLine is the last line any node under n starts on.
func lastLine(n *yaml.Node) int {
	last := n.Line
	for _, c := range n.Content {
		if l := lastLine(c); l > last {
			last = l
		}
	}
	return last
}

// scalarEnd is where the scalar starting at line[i] ends on its line, or -1.
func scalarEnd(line string, i int) int {
	if i >= len(line) {
		return -1
	}
	switch line[i] {
	case '"':
		for j := i + 1; j < len(line); j++ {
			switch line[j] {
			case '\\':
				j++
			case '"':
				return j + 1
			}
		}
		return -1
	case '\'':
		for j := i + 1; j < len(line); j++ {
			if line[j] == '\'' {
				if j+1 < len(line) && line[j+1] == '\'' {
					j++
					continue
				}
				return j + 1
			}
		}
		return -1
	}
	end := len(line)
	for j := i + 1; j < len(line); j++ {
		if line[j] == '#' && (line[j-1] == ' ' || line[j-1] == '\t') {
			end = j
			break
		}
	}
	return i + len(strings.TrimRight(line[i:end], " \t"))
}

// flowEnd is where the flow collection starting at line[i] ends on its line,
// or -1.
func flowEnd(line string, i int) int {
	depth := 0
	for j := i; j < len(line); j++ {
		switch c := line[j]; c {
		case '{', '[':
			depth++
		case '}', ']':
			depth--
			if depth == 0 {
				return j + 1
			}
		case '"', '\'':
			end := scalarEnd(line, j)
			if end < 0 {
				return -1
			}
			j = end - 1
		case '#':
			if j > i && (line[j-1] == ' ' || line[j-1] == '\t') {
				return -1
			}
		}
	}
	return -1
}

// apply is the file with every edit made.
func (e *editor) apply() ([]byte, error) {
	edits := append([]edit{}, e.edits...)
	sort.SliceStable(edits, func(i, j int) bool { return edits[i].start < edits[j].start })
	var out bytes.Buffer
	at := 0
	for _, ed := range edits {
		if ed.start < at {
			return nil, fmt.Errorf("template: cannot rewrite inframan.yaml: two of its edits overlap")
		}
		out.Write(e.file[at:ed.start])
		out.WriteString(ed.text)
		at = ed.end
	}
	out.Write(e.file[at:])
	return out.Bytes(), nil
}

// checkApplied reads out back: its builders and web services are the
// file's, in shape, and nothing else of it differs from the file.
func checkApplied(file, out []byte, app string, shape plans.Shape, before located) error {
	after, err := locate(out, app)
	if err != nil {
		return errors.New(strings.TrimPrefix(err.Error(), "template: cannot rewrite inframan.yaml: "))
	}
	if len(after.builders) != len(before.builders) || len(after.web) != len(before.web) {
		return fmt.Errorf("its builders or web services changed")
	}
	for i, b := range after.builders {
		want := agentsFor(shape.Agents, b.role)
		if b.name != before.builders[i].name {
			return fmt.Errorf("its builder %s became %s", before.builders[i].name, b.name)
		}
		model, effort := valueOf(b.agent, "model"), valueOf(b.agent, "effort")
		effortOK := effort == nil && want.effort == "" || effort != nil && want.effort != "" && effort.Value == want.effort
		if model == nil || model.Value != want.model || !effortOK || !equal(valueOf(b.agent, "budget"), want.budget) {
			return fmt.Errorf("the agent %s did not become %s", b.name, want)
		}
	}
	for i, w := range after.web {
		if w.name != before.web[i].name || !equal(valueOf(w.service, "scaling"), scalingFor(shape.Hosting)) {
			return fmt.Errorf("the service %s's scaling did not become %s", w.name, flowText(scalingFor(shape.Hosting)))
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
			for _, key := range []string{"model", "effort", "budget"} {
				drop(doc, b.path, key)
			}
		}
		for _, w := range before.web {
			drop(doc, w.path, "scaling")
		}
	}
	if !reflect.DeepEqual(was, is) {
		return fmt.Errorf("more of it changed than the builders' agents and the web services' scaling")
	}
	return nil
}

// drop deletes key of the mapping at path in a decoded document.
func drop(doc any, path []string, key string) {
	for _, p := range path {
		m, ok := doc.(map[string]any)
		if !ok {
			return
		}
		doc = m[p]
	}
	if m, ok := doc.(map[string]any); ok {
		delete(m, key)
	}
}

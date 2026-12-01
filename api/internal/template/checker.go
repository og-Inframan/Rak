package template

import (
	"embed"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// RAK's checker (docs/plans/haiku-checker.md): an agent of the builder
// application, checker-<app>, which RAK runs once a step's release is live
// and the app answers, on a plan with a checker. Its egress is the app's own
// addresses alone, which a release gives, so it is not in the template: RAK
// adds it to a repository's inframan.yaml the first time it checks a step
// of it (ApplyChecker), with the addresses the app has then, and writes them
// again when the app has more (an app of the project given its address).
// The commit releases the builder application alone, which RAK waits for
// before the check. A repository of a plan without a checker is never
// written one; a checker written before stays where a plan stops having one
// (a release refuses a file that drops a service), and RAK runs it no more.

//go:embed checker/agent.yaml.tmpl
var checkerFiles embed.FS

// CheckerAgentPrefix names the checker agent.
const CheckerAgentPrefix = "checker-"

// CheckerAgent is the checker's service name for the app's slug.
func CheckerAgent(app string) string { return CheckerAgentPrefix + app }

// CheckerOf reads a checker's service name back: the app's slug it checks;
// ok is false for any other name.
func CheckerOf(service string) (app string, ok bool) {
	a, found := strings.CutPrefix(service, CheckerAgentPrefix)
	if !found || !slugRe.MatchString(a) {
		return "", false
	}
	return a, true
}

// CheckerToolchainHosts are the hosts the checker reaches besides the app's
// own: Node's downloads, for .rak/engine.sh start --frontend, which builds
// the app's pages in its run (.rak/tc.sh), and Google Fonts, which the app's
// pages load, so what it sees of them is in their real fonts.
var CheckerToolchainHosts = []string{"unofficial-builds.nodejs.org", "registry.npmjs.org", "fonts.googleapis.com", "fonts.gstatic.com"}

// egressComment is the line the checker's egress is written under.
const egressComment = "egress:   # the app's own addresses, Node's downloads and Google Fonts, written by RAK"

// hostRe is a host the checker may reach: a DNS name, no wildcard.
var hostRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)

// checkerText is the checker's service as the builder section's services
// hold it, its key at indent spaces, its egress hosts.
func checkerText(app string, hosts []string, indent int) (string, error) {
	raw, err := checkerFiles.ReadFile("checker/agent.yaml.tmpl")
	if err != nil {
		return "", err
	}
	text := strings.ReplaceAll(string(raw), "__APP__", app)
	const placeholder = "          __EGRESS__\n"
	if strings.Count(text, placeholder) != 1 {
		return "", errors.New("template: the checker's template does not say where its egress goes once")
	}
	egress := "          egress: []\n"
	if len(hosts) > 0 {
		var b strings.Builder
		b.WriteString("          " + egressComment + "\n")
		for _, h := range hosts {
			b.WriteString("            - " + h + "\n")
		}
		egress = b.String()
	}
	text = strings.Replace(text, placeholder, egress, 1)
	lines := strings.SplitAfter(text, "\n")
	return reindented(trimEmpty(lines), indent-6, "\n"), nil
}

// trimEmpty is lines without their breaks, and the last empty one dropped.
func trimEmpty(lines []string) []string {
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		if l == "" {
			continue
		}
		out = append(out, strings.TrimRight(l, "\n"))
	}
	return out
}

// checkerHosts are the app's hosts as the checker's egress lists them, after
// the toolchain's: each a DNS name, lower-case, once, in their order.
func checkerHosts(hosts []string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, h := range append(append([]string{}, CheckerToolchainHosts...), hosts...) {
		h = strings.ToLower(strings.TrimSpace(h))
		if h == "" || seen[h] {
			continue
		}
		if !hostRe.MatchString(h) {
			return nil, fmt.Errorf("template: %q is not a host the checker can be let reach", h)
		}
		seen[h] = true
		out = append(out, h)
	}
	return out, nil
}

// checkerRef is the builder section's services mapping and the checker in
// it (nil where it has none).
type checkerRef struct {
	services *yaml.Node
	key      *yaml.Node // the checker's key
	agent    *yaml.Node // its agent: mapping
	path     []string   // the services mapping's keys from the file's top
}

func locateChecker(file []byte, app string) (checkerRef, error) {
	refuse := func(format string, a ...any) (checkerRef, error) {
		return checkerRef{}, fmt.Errorf("template: cannot add the checker to inframan.yaml: "+format, a...)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(file, &doc); err != nil {
		return refuse("it does not read as YAML: %v", err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return refuse("it is not a mapping")
	}
	apps := valueOf(doc.Content[0], "applications")
	sec := valueOf(apps, BuilderApplication(app))
	if sec == nil || sec.Kind != yaml.MappingNode {
		// A project from before the builder had an application of its own
		// has no section to put it in.
		return refuse("it has no section %s, the builders' own", BuilderApplication(app))
	}
	services := valueOf(sec, "services")
	if services == nil || services.Kind != yaml.MappingNode || services.Style&yaml.FlowStyle != 0 || len(services.Content) == 0 {
		return refuse("the section %s has no services written as a block", BuilderApplication(app))
	}
	ref := checkerRef{services: services, path: []string{"applications", BuilderApplication(app), "services"}}
	k, v := pairOf(services, CheckerAgent(app))
	if k == nil {
		return ref, nil
	}
	if v.Kind != yaml.MappingNode || v.Style&yaml.FlowStyle != 0 {
		return refuse("its %s is not written as a block", CheckerAgent(app))
	}
	agent := valueOf(v, "agent")
	if agent == nil || agent.Kind != yaml.MappingNode || agent.Style&yaml.FlowStyle != 0 {
		return refuse("its %s has no agent: block", CheckerAgent(app))
	}
	ref.key, ref.agent = k, agent
	return ref, nil
}

// HasChecker says the repository's inframan.yaml declares the checker.
func HasChecker(file []byte, app string) bool {
	ref, err := locateChecker(file, app)
	return err == nil && ref.key != nil
}

// ApplyChecker gives a project's inframan.yaml its checker, checker-<app>, in
// the builders' section, its egress hosts (the app's own addresses) after
// CheckerToolchainHosts: added
// after the section's last service where the file has none, or its egress
// and its prompt written over where it has one. With it, each builder agent
// is given the tools of RAK's MCP server the template gives it that its
// list lacks (rak_engine_binary, which the checker's .rak/engine.sh fetches
// the engine with), as ApplyBuilderTools gives them. Every other line is
// left as it is; a file that has it so already is returned unchanged, and
// the result is read back and compared with the file.
func ApplyChecker(file []byte, app string, hosts []string) (out []byte, changed bool, err error) {
	if !slugRe.MatchString(app) {
		return nil, false, fmt.Errorf("template: %q is not an app's slug", app)
	}
	hosts, err = checkerHosts(hosts)
	if err != nil {
		return nil, false, err
	}
	ref, err := locateChecker(file, app)
	if err != nil {
		return nil, false, err
	}
	e := newEditor(file)
	// The builders' tools of RAK's MCP server the template gives them,
	// added where a builder's list lacks one (rak_engine_binary, which
	// .rak/engine.sh, committed with the checker, fetches the engine with):
	// the gateway lets a builder call only what its file lists. A file
	// whose builders cannot be read so is given the checker alone.
	builders, berr := locate(file, app)
	var want located
	if berr == nil {
		if _, want, err = templateBuilders(app); err != nil {
			return nil, false, err
		}
		if err := e.addBuilderTools(builders, want); err != nil {
			return nil, false, err
		}
	}
	indent := ref.services.Content[0].Column - 1
	if ref.key == nil {
		text, err := checkerText(app, hosts, indent)
		if err != nil {
			return nil, false, err
		}
		// After the services' last line: the last line of the last service,
		// and the lines of its block after it.
		_, last := e.blockLines(ref.services.Content[len(ref.services.Content)-2])
		at := e.lines[last+1]
		e.edits = append(e.edits, edit{start: at, end: at, text: e.breakBefore(at) + e.nl + strings.ReplaceAll(text, "\n", e.nl)})
	} else {
		// The template's checker, to write its egress and prompt from.
		text, err := checkerText(app, hosts, 6)
		if err != nil {
			return nil, false, err
		}
		tmpl := []byte("applications:\n  " + BuilderApplication(app) + ":\n    services:\n" + text)
		tref, err := locateChecker(tmpl, app)
		if err != nil || tref.key == nil {
			return nil, false, fmt.Errorf("template: the checker's template does not read back: %v", err)
		}
		te := newEditor(tmpl)
		if err := e.setEgress(ref.agent, hosts, "the agent "+CheckerAgent(app)); err != nil {
			return nil, false, err
		}
		if err := e.setPrompt(ref.agent, te, tref.agent, "the agent "+CheckerAgent(app)); err != nil {
			return nil, false, err
		}
	}
	if len(e.edits) == 0 {
		return file, false, nil
	}
	if out, err = e.apply(); err != nil {
		return nil, false, err
	}
	var tools *builderTools
	if berr == nil {
		tools = &builderTools{before: builders, want: want}
	}
	if err := checkChecker(file, out, app, hosts, ref, tools); err != nil {
		return nil, false, fmt.Errorf("template: inframan.yaml's checker could not be written in place: %v", err)
	}
	return out, true, nil
}

// setEgress makes the agent's egress exactly hosts, written as a block list
// under its key (or [] for none), over the list there.
func (e *editor) setEgress(agent *yaml.Node, hosts []string, what string) error {
	k, v := pairOf(agent, "egress")
	if k == nil {
		return fmt.Errorf("template: cannot rewrite inframan.yaml: %s has no egress", what)
	}
	if names, ok := toolNames(v); ok && strings.Join(names, ",") == strings.Join(hosts, ",") {
		return nil
	}
	if v.Kind != yaml.SequenceNode || v.Anchor != "" {
		return fmt.Errorf("template: cannot rewrite inframan.yaml: %s's egress is not a list", what)
	}
	first, last := e.blockLines(k)
	keyIndent := k.Column - 1
	text := strings.Repeat(" ", keyIndent) + "egress: []" + e.nl
	if len(hosts) > 0 {
		var b strings.Builder
		b.WriteString(strings.Repeat(" ", keyIndent) + egressComment + e.nl)
		for _, h := range hosts {
			b.WriteString(strings.Repeat(" ", keyIndent+2) + "- " + h + e.nl)
		}
		text = b.String()
	}
	if v.Style&yaml.FlowStyle != 0 && v.Line == k.Line {
		last = first
	}
	e.edits = append(e.edits, edit{start: e.lines[first], end: e.lines[last+1], text: e.breakBefore(e.lines[last+1]) + text})
	return nil
}

// builderTools are the builders of a file ApplyChecker added the template's
// tools of RAK's MCP server to, and the template's.
type builderTools struct {
	before, want located
}

// checkChecker reads out back: it declares the checker, its egress hosts,
// its builders (tools, where ApplyChecker read them) the tools of RAK's MCP
// server they had and then what they lacked of the template's, and nothing
// else of it differs from file but the checker and those tools.
func checkChecker(file, out []byte, app string, hosts []string, before checkerRef, tools *builderTools) error {
	after, err := locateChecker(out, app)
	if err != nil {
		return errors.New(strings.TrimPrefix(err.Error(), "template: cannot add the checker to inframan.yaml: "))
	}
	if after.key == nil {
		return errors.New("it has no checker")
	}
	names, _ := toolNames(valueOf(after.agent, "egress"))
	if strings.Join(names, ",") != strings.Join(hosts, ",") {
		return fmt.Errorf("its checker reaches %v, not %v", names, hosts)
	}
	if _, err := locate(out, app); err != nil {
		if _, was := locate(file, app); was == nil {
			return errors.New(strings.TrimPrefix(err.Error(), "template: cannot rewrite inframan.yaml: "))
		}
	}
	var was, is any
	if err := yaml.Unmarshal(file, &was); err != nil {
		return err
	}
	if err := yaml.Unmarshal(out, &is); err != nil {
		return err
	}
	if tools != nil {
		if err := toolsAdded(out, is, app, tools.before, tools.want); err != nil {
			return err
		}
	}
	for _, doc := range []any{was, is} {
		drop(doc, before.path, CheckerAgent(app))
	}
	if !reflect.DeepEqual(was, is) {
		return errors.New("more of it changed than the checker and the builders' tools")
	}
	return nil
}
